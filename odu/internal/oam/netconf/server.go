// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package netconf

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
)

// Config is the YAML slice the NETCONF server needs.
type Config struct {
	Enable              bool          `yaml:"enable"`
	BindAddr            string        `yaml:"bind"`
	HostKey             string        `yaml:"host_key_path"`
	UsersFile           string        `yaml:"users_file"`
	AcceptRetryDelay    time.Duration `yaml:"accept_retry_delay"`
	SSHHandshakeTimeout time.Duration `yaml:"ssh_handshake_timeout"`
	// MaxFrameBytes bounds the unframed XML payload accepted from a peer.
	// It is local denial-of-service policy, not a NETCONF schema value.
	MaxFrameBytes int `yaml:"max_frame_bytes"`
	// SessionNotificationQueueEntries bounds each subscriber backlog. It is
	// local back-pressure policy; a full inbox drops notifications.
	SessionNotificationQueueEntries int `yaml:"session_notification_queue_entries"`
	// StorePath persists the running tier to this file on every
	// Commit (IETF-JSON, RFC 7951). Caller wires it onto the
	// Datastore via SetStorePath. Empty disables persistence.
	StorePath string `yaml:"store_path"`

	// Registration is the O-RAN WG10 notifyO1Registration policy: once the
	// NETCONF listener is up the DU announces itself to the SMO's
	// notificationRecipientAddress (libs/o1registration).
	Registration o1registration.SenderConfig `yaml:"registration"`

	// The REST sibling is optional even when NETCONF O1 is enabled. When it is
	// selected, every transport and authentication value is explicit policy.
	RESTEnable              bool          `yaml:"rest_enable"`
	RESTBindAddr            string        `yaml:"rest_bind"`
	RESTBearerTokenFile     string        `yaml:"rest_bearer_token_file"`
	RESTReadHeaderTimeout   time.Duration `yaml:"rest_read_header_timeout"`
	RESTReadTimeout         time.Duration `yaml:"rest_read_timeout"`
	RESTWriteTimeout        time.Duration `yaml:"rest_write_timeout"`
	RESTIdleTimeout         time.Duration `yaml:"rest_idle_timeout"`
	RESTShutdownTimeout     time.Duration `yaml:"rest_shutdown_timeout"`
	RESTMaxHeaderBytes      int           `yaml:"rest_max_header_bytes"`
	RESTMetricsNodeIdentity string        `yaml:"rest_metrics_node_identity"`

	// Fault forwarding is optional local O1 egress policy.
	FMForwarderEnable   bool          `yaml:"fm_forwarder_enable"`
	FMUpstreamURL       string        `yaml:"fm_upstream_url"`
	FMHTTPTimeout       time.Duration `yaml:"fm_http_timeout"`
	FMEventQueueEntries int           `yaml:"fm_event_queue_entries"`
}

// Validate checks local O1 transport/security policy without opening files or
// sockets. This checkout has YANG artifacts but no local normative RFC text,
// so these are fail-closed deployment rules rather than a compliance claim.
func (cfg Config) Validate() error {
	if !cfg.Enable {
		if cfg.RESTEnable || cfg.FMForwarderEnable {
			return errors.New("netconf: REST/FM subfeatures require enable")
		}
		return nil
	}
	var problems []error
	require := func(ok bool, message string) {
		if !ok {
			problems = append(problems, errors.New(message))
		}
	}
	require(explicitAddress(cfg.BindAddr), "netconf: bind must be an explicit host:port")
	require(strings.TrimSpace(cfg.HostKey) != "", "netconf: host_key_path is required")
	if err := cfg.Registration.Validate(); err != nil {
		require(false, "netconf: registration: "+err.Error())
	}
	require(!cfg.Registration.Enable || cfg.Enable, "netconf: registration.enable requires enable (there is no O1 endpoint to announce)")
	require(strings.TrimSpace(cfg.UsersFile) != "", "netconf: users_file is required")
	require(cfg.AcceptRetryDelay > 0, "netconf: accept_retry_delay must be greater than zero")
	require(cfg.SSHHandshakeTimeout > 0, "netconf: ssh_handshake_timeout must be greater than zero")
	require(cfg.MaxFrameBytes > 0, "netconf: max_frame_bytes must be greater than zero")
	require(cfg.SessionNotificationQueueEntries > 0, "netconf: session_notification_queue_entries must be greater than zero")
	if cfg.FMForwarderEnable {
		require(cfg.FMHTTPTimeout > 0, "fmfwd: fm_http_timeout must be greater than zero")
		require(cfg.FMEventQueueEntries > 0, "fmfwd: fm_event_queue_entries must be greater than zero")
	}
	if cfg.RESTEnable {
		require(explicitAddress(cfg.RESTBindAddr), "o1rpc: rest_bind must be an explicit host:port")
		require(strings.TrimSpace(cfg.RESTBearerTokenFile) != "", "o1rpc: rest_bearer_token_file is required")
		require(cfg.RESTReadHeaderTimeout > 0, "o1rpc: rest_read_header_timeout must be greater than zero")
		require(cfg.RESTReadTimeout > 0, "o1rpc: rest_read_timeout must be greater than zero")
		require(cfg.RESTWriteTimeout > 0, "o1rpc: rest_write_timeout must be greater than zero")
		require(cfg.RESTIdleTimeout > 0, "o1rpc: rest_idle_timeout must be greater than zero")
		require(cfg.RESTShutdownTimeout > 0, "o1rpc: rest_shutdown_timeout must be greater than zero")
		require(cfg.RESTMaxHeaderBytes > 0, "o1rpc: rest_max_header_bytes must be greater than zero")
		require(strings.TrimSpace(cfg.RESTMetricsNodeIdentity) != "", "o1rpc: rest_metrics_node_identity is required")
	}
	return errors.Join(problems...)
}

func explicitAddress(value string) bool {
	host, port, err := net.SplitHostPort(strings.TrimSpace(value))
	if err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return false
	}
	_, err = strconv.ParseUint(port, 10, 16)
	return err == nil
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
// (FM forwarder, PM collector subscriber) Publish() to it to push
// <notification> frames to every active subscription.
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
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.cfg.AcceptRetryDelay):
			}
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
	if err := conn.SetDeadline(time.Now().Add(s.cfg.SSHHandshakeTimeout)); err != nil {
		s.log.Warnf("[netconf] set SSH handshake deadline for %v: %v", conn.RemoteAddr(), err)
		return
	}
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, s.sshCfg)
	if err == nil {
		_ = conn.SetDeadline(time.Time{})
	}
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
			sess := newSession(sessID, sshConn.User(), ch, s.dispatch, s.log,
				s.cfg.MaxFrameBytes, s.cfg.SessionNotificationQueueEntries)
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

// loadHostKey reads the explicitly configured, stable SSH private host key.
func loadHostKey(path string) (ssh.Signer, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(b)
}

// HostPublicKey returns the NETCONF SSH host public key in OpenSSH
// authorized-key form, so the DU can announce the key an SMO must pin.
func HostPublicKey(path string) (string, error) {
	signer, err := loadHostKey(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey()))), nil
}
