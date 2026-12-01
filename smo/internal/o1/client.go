// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
)

// Client is one NETCONF/SSH session toward a single managed function.
// Frame layout per RFC 6242 §4.2 (end-of-message marker for :base:1.0).
// Chunked framing (§4.3) lands once we negotiate :base:1.1 in Hello.
type Client struct {
	target Target
	log    Logger

	dialTimeout     time.Duration
	readBufferBytes int

	mu        sync.Mutex
	sshConn   *ssh.Client
	session   *ssh.Session
	stdin     io.WriteCloser
	stdout    io.Reader
	stderr    io.Reader
	closed    atomic.Bool
	nextMsgID atomic.Uint64

	// readyMu guards `ready` and `done`. Both are recreated on every
	// Dial so the client can be reused across reconnects. RPC entry
	// points (GetConfig / EditConfig / Subscribe / …) await `ready`
	// before writing; they also abort if `done` fires first so a
	// torn-down session doesn't block consumers forever.
	readyMu sync.Mutex
	ready   chan struct{} // closed when Dial completes successfully
	done    chan struct{} // closed when Close runs

	caps []string // peer capabilities from Hello

	// RPCs in flight, keyed by message-id.
	rpcMu sync.Mutex
	rpcs  map[string]chan rpcReply
}

type rpcReply struct {
	body []byte
	err  error
}

// NewClient wires an unconnected client. Call Dial to connect.
func NewClient(t Target, dialTimeout time.Duration, readBufferBytes int, log Logger) *Client {
	return &Client{
		target:          t,
		log:             log,
		dialTimeout:     dialTimeout,
		readBufferBytes: readBufferBytes,
		rpcs:            make(map[string]chan rpcReply),
		ready:           make(chan struct{}),
		done:            make(chan struct{}),
	}
}

// awaitReady blocks until Dial completes, the client is closed, or
// ctx expires. Every RPC entry point calls this first so consumers
// that fire during the boot race (cmstore + intent reconciler kick
// off before runTarget has dialed) get a clean wait instead of
// "stdin closed".
func (c *Client) awaitReady(ctx context.Context) error {
	c.readyMu.Lock()
	ready := c.ready
	done := c.done
	c.readyMu.Unlock()
	if c.closed.Load() {
		return errors.New("o1/client: closed")
	}
	select {
	case <-ready:
		return nil
	case <-done:
		return errors.New("o1/client: closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

// resetForDial reinitialises the per-connection state so the same
// Client value can be Dialed again after a Close (mirrors how
// `runTarget` reuses the same *Client across redial cycles).
func (c *Client) resetForDial() {
	c.closed.Store(false)
	c.mu.Lock()
	c.session = nil
	c.sshConn = nil
	c.stdin = nil
	c.stdout = nil
	c.stderr = nil
	c.caps = nil
	c.mu.Unlock()
	c.rpcMu.Lock()
	c.rpcs = make(map[string]chan rpcReply)
	c.rpcMu.Unlock()
	c.readyMu.Lock()
	c.ready = make(chan struct{})
	c.done = make(chan struct{})
	c.readyMu.Unlock()
}

// Target returns the configured target.
func (c *Client) Target() Target { return c.target }

// Caps returns the peer-advertised capabilities. Populated by Dial.
func (c *Client) Caps() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.caps...)
}

// Dial opens the SSH transport, opens the `netconf` subsystem, and
// performs the Hello exchange. AuthMode must explicitly select either a
// password file or a private-key file through CredentialRef; inline and empty
// credentials are rejected. HostKey is mandatory and pins the peer's OpenSSH
// public key; there is no insecure host-key fallback.
//
// Safe to call again after a Close — resetForDial wipes the
// per-connection state so the redial loop in o1.Manager.runTarget
// can reuse the same *Client across reconnects.
func (c *Client) Dial(ctx context.Context) error {
	c.resetForDial()
	started := time.Now()
	c.log.Debugf("[o1/netconf] dial starting target=%s addr=%s auth_mode=%s timeout=%s",
		c.target.Name, c.target.Addr, c.target.AuthMode, c.dialTimeout)
	auth, err := c.buildAuth()
	if err != nil {
		return fmt.Errorf("auth: %w", err)
	}
	hkcb, err := c.buildHostKeyCallback()
	if err != nil {
		return fmt.Errorf("host key: %w", err)
	}
	cfg := &ssh.ClientConfig{
		User:            c.target.User,
		Auth:            auth,
		HostKeyCallback: hkcb,
		Timeout:         c.dialTimeout,
	}
	d := net.Dialer{Timeout: c.dialTimeout}
	conn, err := d.DialContext(ctx, "tcp", c.target.Addr)
	if err != nil {
		return fmt.Errorf("tcp dial: %w", err)
	}
	sc, chans, reqs, err := ssh.NewClientConn(conn, c.target.Addr, cfg)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("ssh handshake: %w", err)
	}
	sshClient := ssh.NewClient(sc, chans, reqs)

	sess, err := sshClient.NewSession()
	if err != nil {
		_ = sshClient.Close()
		return fmt.Errorf("ssh session: %w", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		_ = sess.Close()
		_ = sshClient.Close()
		return fmt.Errorf("ssh stdin: %w", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		_ = sess.Close()
		_ = sshClient.Close()
		return fmt.Errorf("ssh stdout: %w", err)
	}
	stderr, _ := sess.StderrPipe()
	if err := sess.RequestSubsystem("netconf"); err != nil {
		_ = sess.Close()
		_ = sshClient.Close()
		return fmt.Errorf("subsystem netconf: %w", err)
	}

	c.mu.Lock()
	c.sshConn = sshClient
	c.session = sess
	c.stdin = stdin
	c.stdout = stdout
	c.stderr = stderr
	c.mu.Unlock()

	caps, err := c.helloExchange()
	if err != nil {
		c.Close()
		return fmt.Errorf("hello: %w", err)
	}
	c.mu.Lock()
	c.caps = caps
	c.mu.Unlock()
	c.log.Debugf("[o1/netconf] hello complete target=%s addr=%s elapsed=%s peer_capabilities=%d",
		c.target.Name, c.target.Addr, time.Since(started), len(caps))

	go c.runReader()

	// Signal RPC consumers that the session is ready. Must happen
	// AFTER stdin/stdout/caps are set so the first GetConfig /
	// EditConfig sees a fully-initialised client.
	c.readyMu.Lock()
	ready := c.ready
	c.readyMu.Unlock()
	select {
	case <-ready:
		// already closed — re-dial path; nothing to do
	default:
		close(ready)
	}
	return nil
}

// Close tears the session down. Idempotent — and Dial can be
// called again afterwards (resetForDial restores per-connection
// state).
func (c *Client) Close() {
	if c.closed.Swap(true) {
		return
	}
	// Fire `done` so any waiter blocked in awaitReady wakes up.
	c.readyMu.Lock()
	done := c.done
	c.readyMu.Unlock()
	select {
	case <-done:
	default:
		close(done)
	}
	c.mu.Lock()
	if c.session != nil {
		_ = c.session.Close()
		c.session = nil
	}
	if c.sshConn != nil {
		_ = c.sshConn.Close()
		c.sshConn = nil
	}
	// Nil the pipe references so any post-close writeFrame returns
	// the correct "stdin closed" error instead of writing into a
	// dead descriptor and seeing a generic I/O error.
	c.stdin = nil
	c.stdout = nil
	c.stderr = nil
	c.mu.Unlock()
	// Cancel pending RPCs.
	c.rpcMu.Lock()
	pending := len(c.rpcs)
	for id, ch := range c.rpcs {
		select {
		case ch <- rpcReply{err: errors.New("session closed")}:
		default:
		}
		delete(c.rpcs, id)
	}
	c.rpcMu.Unlock()
	c.log.Debugf("[o1/netconf] session closed target=%s addr=%s canceled_rpcs=%d", c.target.Name, c.target.Addr, pending)
}

// nextID returns the next RPC message-id, monotonic per session.
func (c *Client) nextID() string {
	return fmt.Sprintf("%d", c.nextMsgID.Add(1))
}

// sendRPC writes one outer <rpc> frame and parks a reply channel.
// `inner` is the body (without the outer <rpc> wrapper). Caller
// uses the returned id to either await rpcs[id] or cancel.
func (c *Client) sendRPC(inner string) (string, chan rpcReply, error) {
	id := c.nextID()
	payload := fmt.Sprintf(
		`<rpc message-id="%s" xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">%s</rpc>`,
		id, inner)
	ch := make(chan rpcReply, 1)
	c.rpcMu.Lock()
	c.rpcs[id] = ch
	c.rpcMu.Unlock()
	if err := c.writeFrame(payload); err != nil {
		c.rpcMu.Lock()
		delete(c.rpcs, id)
		c.rpcMu.Unlock()
		c.log.Warnf("[o1/netconf] rpc write failed target=%s addr=%s message_id=%s operation=%s error=%v",
			c.target.Name, c.target.Addr, id, rpcOperation(inner), err)
		return id, nil, err
	}
	c.log.Debugf("[o1/netconf] RPC TX written from=SMO to=managed-component target=%s addr=%s message_id=%s operation=%s request_bytes=%d next=await-rpc-reply",
		c.target.Name, c.target.Addr, id, rpcOperation(inner), len(payload))
	return id, ch, nil
}

// writeFrame writes one :base:1.0 framed message (end-of-message
// marker `]]>]]>`). :base:1.1 chunked framing is an upgrade path.
func (c *Client) writeFrame(s string) error {
	c.mu.Lock()
	w := c.stdin
	c.mu.Unlock()
	if w == nil {
		return errors.New("o1/client: stdin closed")
	}
	if _, err := io.WriteString(w, s); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n]]>]]>\n")
	return err
}

// runReader pumps incoming frames into rpcs[id] (or to the
// notification handler, see subscribe.go).
func (c *Client) runReader() {
	defer c.Close()
	r := c.stdout
	if r == nil {
		return
	}
	const eom = "]]>]]>"
	var buf strings.Builder
	tmp := make([]byte, c.readBufferBytes)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
			s := buf.String()
			for {
				i := strings.Index(s, eom)
				if i < 0 {
					break
				}
				frame := strings.TrimSpace(s[:i])
				s = s[i+len(eom):]
				c.dispatch(frame)
			}
			buf.Reset()
			buf.WriteString(s)
		}
		if err != nil {
			if !c.closed.Load() {
				c.log.Warnf("[o1/netconf] reader ended target=%s addr=%s buffered_bytes=%d error=%v",
					c.target.Name, c.target.Addr, buf.Len(), err)
			}
			return
		}
	}
}

// dispatch routes a frame to the matching RPC channel or to the
// notification handler.
//
// We must be careful with the notification detection: a get-config
// reply can legitimately carry `<notificationProtocols>`,
// `<notificationTypes>`, or `<notificationList>` elements when the
// peer's tree exposes the SupportedNotifications list from the checked-in
// _3gpp-common-subscription-control.yang model.
// A naive `strings.Contains(frame, "<notification")` match misroutes
// the whole reply to the notify handler — observed as the reply
// silently disappearing and waitRPC timing out, even though the
// bytes were on the wire and parsed.
//
// RFC 5277 §4 notifications carry the namespace
// `urn:ietf:params:xml:ns:netconf:notification:1.0` on the root
// `<notification>` element. Match on that namespace string instead
// of the bare element name.
func (c *Client) dispatch(frame string) {
	const notifyNS = "urn:ietf:params:xml:ns:netconf:notification:1.0"
	if strings.Contains(frame, "<notification ") &&
		strings.Contains(frame, notifyNS) {
		c.onNotification(frame)
		return
	}
	id := extractMessageID(frame)
	if id == "" {
		c.log.Warnf("[o1/netconf] uncorrelated frame dropped target=%s addr=%s response_bytes=%d reason=missing-message-id",
			c.target.Name, c.target.Addr, len(frame))
		return
	}
	c.rpcMu.Lock()
	ch, ok := c.rpcs[id]
	delete(c.rpcs, id)
	c.rpcMu.Unlock()
	if !ok {
		c.log.Debugf("[o1/netconf] late rpc reply dropped target=%s addr=%s message_id=%s response_bytes=%d",
			c.target.Name, c.target.Addr, id, len(frame))
		return
	}
	c.log.Debugf("[o1/netconf] RPC reply RX from=managed-component to=SMO target=%s addr=%s message_id=%s response_bytes=%d rpc_error=%t",
		c.target.Name, c.target.Addr, id, len(frame), isRPCError([]byte(frame)))
	if isRPCError([]byte(frame)) {
		c.log.Warnf("[o1/netconf] RPC rejected from=managed-component to=SMO target=%s addr=%s message_id=%s %s", c.target.Name, c.target.Addr, id, rpcErrorSummary([]byte(frame)))
	}
	select {
	case ch <- rpcReply{body: []byte(frame)}:
	default:
	}
}

// rpcOperation returns only the NETCONF operation name. It deliberately does
// not return or log the XML body because edit-config may carry operator data.
func rpcOperation(inner string) string {
	inner = strings.TrimSpace(inner)
	if !strings.HasPrefix(inner, "<") {
		return "unknown"
	}
	inner = strings.TrimPrefix(inner, "<")
	for i, r := range inner {
		if r == '>' || r == '/' || r == ' ' || r == '\t' || r == '\r' || r == '\n' {
			if i == 0 {
				return "unknown"
			}
			return inner[:i]
		}
	}
	return "unknown"
}

// extractMessageID pulls the message-id="…" attr out of an <rpc-reply>.
// Cheap string scan — avoids a full XML decode hot path.
func extractMessageID(frame string) string {
	const key = `message-id="`
	i := strings.Index(frame, key)
	if i < 0 {
		return ""
	}
	rest := frame[i+len(key):]
	j := strings.IndexByte(rest, '"')
	if j < 0 {
		return ""
	}
	return rest[:j]
}

// waitRPC awaits a reply with a context-bound deadline.
func (c *Client) waitRPC(ctx context.Context, ch chan rpcReply) ([]byte, error) {
	select {
	case r := <-ch:
		return r.body, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// buildAuth chooses the auth method per Target config.
func (c *Client) buildAuth() ([]ssh.AuthMethod, error) {
	if strings.TrimSpace(c.target.CredentialRef) == "" {
		return nil, errors.New("o1/client: credential_ref is required")
	}
	switch c.target.AuthMode {
	case "private-key-file":
		key, err := os.ReadFile(c.target.CredentialRef)
		if err != nil {
			return nil, fmt.Errorf("read private-key credential_ref %s: %w", c.target.CredentialRef, err)
		}
		signer, err := ssh.ParsePrivateKey(key)
		if err != nil {
			return nil, fmt.Errorf("parse key: %w", err)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, nil
	case "password-file":
		password, err := os.ReadFile(c.target.CredentialRef)
		if err != nil {
			return nil, fmt.Errorf("read password credential_ref %s: %w", c.target.CredentialRef, err)
		}
		value := strings.TrimSpace(string(password))
		if value == "" {
			return nil, errors.New("o1/client: password credential_ref is empty")
		}
		return []ssh.AuthMethod{ssh.Password(value)}, nil
	default:
		return nil, fmt.Errorf("o1/client: unsupported auth_mode %q", c.target.AuthMode)
	}
}

// buildHostKeyCallback returns a strict comparator for the required pinned
// OpenSSH public key.
func (c *Client) buildHostKeyCallback() (ssh.HostKeyCallback, error) {
	if c.target.HostKey == "" {
		return nil, errors.New("host_key is required")
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(c.target.HostKey))
	if err != nil {
		return nil, fmt.Errorf("parse host_key: %w", err)
	}
	expected := pub.Marshal()
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		got := key.Marshal()
		if !bytesEqual(got, expected) {
			return fmt.Errorf("host key mismatch for %s", hostname)
		}
		return nil
	}, nil
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
