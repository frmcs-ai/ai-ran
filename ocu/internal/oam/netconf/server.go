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
	BindAddr                 string        `yaml:"bind"`          // e.g. "0.0.0.0:830"
	HostKey                  string        `yaml:"host_key_path"` // PEM private key file
	UsersFile                string        `yaml:"users_file"`    // username:bcrypt-hash records
	AcceptRetryDelay         time.Duration `yaml:"accept_retry_delay"`
	NotificationQueueEntries int           `yaml:"notification_queue_entries"`
	// StorePath persists the running tier on every Commit. Caller
	// wires it onto the Datastore via SetStorePath. Empty disables.
	StorePath string `yaml:"store_path"`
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
	// conns are the accepted transport connections. Stop closes them so
	// a session blocked reading its SSH channel (an SMO holding a
	// notification subscription open, typically) unwinds instead of
	// holding the WaitGroup until the supervisor kills the process.
	connMu sync.Mutex
	conns  map[net.Conn]struct{}

	sessIDs uint32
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
	if cfg.BindAddr == "" {
		return nil, errors.New("netconf: bind is required when enabled")
	}
	if cfg.HostKey == "" {
		return nil, errors.New("netconf: host_key_path is required when enabled")
	}
	if cfg.UsersFile == "" {
		return nil, errors.New("netconf: users_file is required when enabled")
	}
	if cfg.AcceptRetryDelay <= 0 {
		return nil, errors.New("netconf: accept_retry_delay must be positive")
	}
	if cfg.NotificationQueueEntries <= 0 {
		return nil, errors.New("netconf: notification_queue_entries must be positive")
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
		cfg:      cfg,
		log:      log,
		ds:       ds,
		dispatch: NewDispatcher(ds, log),
		notifier: notifier,
		sshCfg:   sshCfg,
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
	s.connMu.Lock()
	for c := range s.conns {
		_ = c.Close()
	}
	s.connMu.Unlock()
	s.wg.Wait()
}

func (s *Server) track(c net.Conn) {
	s.connMu.Lock()
	if s.conns == nil {
		s.conns = make(map[net.Conn]struct{})
	}
	s.conns[c] = struct{}{}
	s.connMu.Unlock()
}

func (s *Server) untrack(c net.Conn) {
	s.connMu.Lock()
	delete(s.conns, c)
	s.connMu.Unlock()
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
		s.wg.Add(1)
		s.track(conn)
		go func(c net.Conn) {
			defer s.wg.Done()
			defer s.untrack(c)
			s.handleConn(ctx, c)
		}(conn)
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, s.sshCfg)
	if err != nil {
		s.log.Warnf("[netconf] ssh handshake from %v: %v", conn.RemoteAddr(), err)
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "only session channels supported")
			continue
		}
		ch, chReqs, err := newChan.Accept()
		if err != nil {
			s.log.Warnf("[netconf] channel accept: %v", err)
			continue
		}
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
			sess := newSession(sessID, sshConn.User(), ch, s.dispatch, s.cfg.NotificationQueueEntries, s.log)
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

// loadHostKey reads the explicitly configured persistent SSH host key.
// Requiring a stable key is local deployment policy: operators must be
// able to pin the NETCONF endpoint identity across process restarts.
func loadHostKey(path string) (ssh.Signer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(b)
}

// HostPublicKey returns the NETCONF SSH host public key in OpenSSH
// authorized-key form, so the CU can announce the key an SMO must pin.
func HostPublicKey(path string) (string, error) {
	signer, err := loadHostKey(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}
