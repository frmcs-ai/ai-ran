// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"strings"
)

// Config is the YAML slice the NETCONF server needs.
type Config struct {
	Enable                   bool          `yaml:"enable"`
	BindAddr                 string        `yaml:"bind_addr"`
	HostKey                  string        `yaml:"host_key_path"`
	UsersFile                string        `yaml:"users_file"`
	StorePath                string        `yaml:"store_path"`
	AcceptRetryDelay         time.Duration `yaml:"accept_retry_delay"`
	HandshakeTimeout         time.Duration `yaml:"handshake_timeout"`
	NotificationQueueEntries int           `yaml:"notification_queue_entries"`
	ShutdownTimeout          time.Duration `yaml:"shutdown_timeout"`
	MaxSessions              int           `yaml:"max_sessions"`
}

// Validate treats NETCONF endpoint, security material, timing, and resource
// bounds as required local configuration. The local O1 authority is recorded
// under specs/oran/wg3/ric; durations and capacities remain deployment policy.
func (c Config) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.BindAddr == "" {
		return errors.New("netconf: bind_addr required when enabled")
	}
	if c.HostKey == "" {
		return errors.New("netconf: host_key_path required when enabled")
	}
	if c.UsersFile == "" {
		return errors.New("netconf: users_file required when enabled")
	}
	if c.StorePath == "" {
		return errors.New("netconf: store_path required when enabled")
	}
	if c.AcceptRetryDelay <= 0 || c.HandshakeTimeout <= 0 || c.ShutdownTimeout <= 0 {
		return errors.New("netconf: accept_retry_delay, handshake_timeout and shutdown_timeout must be > 0")
	}
	if c.NotificationQueueEntries <= 0 || c.MaxSessions <= 0 {
		return errors.New("netconf: notification_queue_entries and max_sessions must be > 0")
	}
	return nil
}

// Logger is the same minimal contract used elsewhere.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Server is one listening NETCONF/SSH endpoint.
type Server struct {
	cfg      Config
	log      Logger
	ds       *Datastore
	dispatch *Dispatcher
	notifier *Notifier

	sshCfg *ssh.ServerConfig
	ln     net.Listener
	wg     sync.WaitGroup
	done   atomic.Bool

	sessIDs      uint32
	sessionSlots chan struct{}
}

// Notifier returns the server-side notification multiplexer. Callers
// (the oam FM/PM layer) Publish() to it to push <notification> frames
// to every active <create-subscription> session (RFC 5277).
func (s *Server) Notifier() *Notifier { return s.notifier }

// NewServer builds an unstarted Server.
func NewServer(cfg Config, ds *Datastore, log Logger) (*Server, error) {
	if !cfg.Enable {
		return nil, errors.New("netconf: disabled in config")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	hostKey, err := loadHostKey(cfg.HostKey)
	if err != nil {
		return nil, fmt.Errorf("netconf: host key: %w", err)
	}
	users, err := loadUsers(cfg.UsersFile)
	if err != nil {
		return nil, fmt.Errorf("netconf: users: %w", err)
	}
	sshCfg := &ssh.ServerConfig{
		PasswordCallback: func(c ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if users.Check(c.User(), string(pw)) {
				return &ssh.Permissions{Extensions: map[string]string{"user": c.User()}}, nil
			}
			return nil, fmt.Errorf("auth failed for %s", c.User())
		},
	}
	sshCfg.AddHostKey(hostKey)

	notifier := NewNotifier()
	s := &Server{
		cfg:          cfg,
		log:          log,
		ds:           ds,
		dispatch:     NewDispatcher(ds, log),
		notifier:     notifier,
		sshCfg:       sshCfg,
		sessionSlots: make(chan struct{}, cfg.MaxSessions),
	}
	s.dispatch.notifier = notifier
	return s, nil
}

// Start binds the listen socket and accepts in a goroutine. Returns
// once the listener is established.
func (s *Server) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", s.cfg.BindAddr)
	if err != nil {
		return fmt.Errorf("netconf: listen %s: %w", s.cfg.BindAddr, err)
	}
	s.ln = ln
	s.log.Infof("[netconf] listening on %s", s.cfg.BindAddr)
	s.wg.Add(1)
	go s.acceptLoop(ctx)
	return nil
}

// Stop closes the listener and waits for active sessions to drain.
func (s *Server) Stop() {
	if !s.done.CompareAndSwap(false, true) {
		return
	}
	if s.ln != nil {
		_ = s.ln.Close()
	}
	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(s.cfg.ShutdownTimeout):
		s.log.Warnf("[netconf] shutdown deadline reached with active sessions")
	}
}

func (s *Server) acceptLoop(ctx context.Context) {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			if s.done.Load() {
				return
			}
			s.log.Warnf("[netconf] accept: %v", err)
			time.Sleep(s.cfg.AcceptRetryDelay)
			continue
		}
		select {
		case s.sessionSlots <- struct{}{}:
			s.wg.Add(1)
			go func(c net.Conn) {
				defer s.wg.Done()
				defer func() { <-s.sessionSlots }()
				s.handleConn(ctx, c)
			}(conn)
		default:
			s.log.Warnf("[netconf] max_sessions reached; rejecting %v", conn.RemoteAddr())
			_ = conn.Close()
		}
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(s.cfg.HandshakeTimeout))
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, s.sshCfg)
	if err != nil {
		s.log.Warnf("[netconf] ssh handshake from %v: %v", conn.RemoteAddr(), err)
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	_ = conn.SetDeadline(time.Time{})

	sessionOpened := false
	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "only session channels supported")
			continue
		}
		// Local resource policy: one NETCONF session channel per bounded SSH
		// connection, so max_sessions is an actual session bound.
		if sessionOpened {
			_ = newChan.Reject(ssh.ResourceShortage, "one NETCONF session per connection")
			continue
		}
		ch, chReqs, err := newChan.Accept()
		if err != nil {
			s.log.Warnf("[netconf] channel accept: %v", err)
			continue
		}
		sessionOpened = true
		// NETCONF arrives as a "subsystem" request named "netconf".
		go func() {
			for r := range chReqs {
				if r.Type == "subsystem" {
					name := decodeStringPayload(r.Payload)
					ok := name == "netconf"
					_ = r.Reply(ok, nil)
					if !ok {
						_ = ch.Close()
						return
					}
				} else {
					_ = r.Reply(false, nil)
				}
			}
		}()
		sessID := atomic.AddUint32(&s.sessIDs, 1)
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			defer ch.Close()
			sess := newSession(sessID, sshConn.User(), ch, s.dispatch, s.log, s.cfg.NotificationQueueEntries)
			sess.notifier = s.notifier
			sess.serve(ctx)
		}()
	}
}

// decodeStringPayload extracts a length-prefixed string from an SSH
// channel request payload — that's the wire format for subsystem
// names (RFC 4254 §6.5).
func decodeStringPayload(p []byte) string {
	if len(p) < 4 {
		return ""
	}
	n := uint32(p[0])<<24 | uint32(p[1])<<16 | uint32(p[2])<<8 | uint32(p[3])
	if int(n) > len(p)-4 {
		return ""
	}
	return string(p[4 : 4+n])
}

// loadHostKey reads the explicitly configured persistent PEM host key.
// Missing paths fail closed; no key is generated in-process.
func loadHostKey(path string) (ssh.Signer, error) {
	if path == "" {
		return nil, errors.New("host_key_path is required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(b)
}

// HostPublicKey returns the NETCONF SSH host public key in OpenSSH
// authorized-key form, so the RIC can announce the key an SMO must pin.
func HostPublicKey(path string) (string, error) {
	signer, err := loadHostKey(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}
