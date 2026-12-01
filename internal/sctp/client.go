// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	sctplib "github.com/ishidawataru/sctp"
)

// Config knobs for a single SCTP association. The peer may be
// multi-homed (local TS 38.472 v19.0.0 clause 7) in two composable ways:
//
//   - one Remote entry with comma-joined IPs ("ip1,ip2:port") is one
//     association whose kernel-level address set carries every IP —
//     the kernel's own heartbeat/RTO machinery fails over inside it;
//   - multiple Remote entries form an ordered path list the socket
//     manager fails over across: when a dial fails or an established
//     association is lost, the supervisor rotates to the next entry in the
//     exact operator-configured order. TS 38.472 does not prescribe that
//     application retry order.
//
// The PPID is the 32-bit Payload Protocol Identifier published in
// each DATA chunk and is what IANA-registered protocols use to demux.
type Config struct {
	Name                 string
	LocalAddr            string
	Remote               []string
	PPID                 uint32
	Streams              uint16
	DSCP                 *uint8
	ReceiveFragmentBytes int
	MaxMessageBytes      int
	ReceiveQueueEntries  int
	SendQueueEntries     int
	DialTimeout          time.Duration
	Backoff              BackoffConfig
}

// BackoffConfig drives the explicitly configured reconnect cadence. No value
// is defaulted by the transport.
type BackoffConfig struct {
	Min             time.Duration
	Max             time.Duration
	Factor          float64
	JitterMinFactor float64
	ResetAfter      time.Duration
}

// Frame is one DATA chunk read off the association. StreamID +
// PPID surface so callers can route by stream where 3GPP/O-RAN
// designates per-stream semantics (F1AP: stream 0 = non-UE, others =
// UE-associated).
type Frame struct {
	StreamID uint16
	PPID     uint32
	Payload  []byte
}

// Logger is the minimal interface we ask of the caller's logger.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

type debugLogger interface {
	Debugf(format string, args ...any)
}

func debugf(log Logger, format string, args ...any) {
	if detailed, ok := log.(debugLogger); ok {
		detailed.Debugf(format, args...)
	}
}

// nopLogger lets callers omit logging.
type nopLogger struct{}

func (nopLogger) Infof(string, ...any)  {}
func (nopLogger) Warnf(string, ...any)  {}
func (nopLogger) Errorf(string, ...any) {}

// Client is one supervised SCTP association.
type Client struct {
	cfg    Config
	log    Logger
	frames chan Frame
	send   chan Frame
	state  atomic.Int32 // 0=disconnected, 1=connecting, 2=up

	mu        sync.Mutex
	conn      *sctplib.SCTPConn
	endpoints EndpointObservation

	stop   chan struct{}
	wg     sync.WaitGroup
	closed atomic.Bool

	metrics Metrics

	// paths is the ordered, configured peer-path table; dialFn is
	// injectable so failover tests can observe rotation without real
	// sockets. See paths.go.
	paths  *pathSet
	dialFn func(ctx context.Context, remoteSpec string) (*sctplib.SCTPConn, error)

	cbMu    sync.RWMutex
	upCBs   []func()
	downCBs []func(error)
}

// State enumeration mirrored for caller inspection.
const (
	stateDown = int32(iota)
	stateConnecting
	stateUp
)

// New constructs an unstarted Client. Validation runs before channel or
// path-table allocation so incomplete local policy fails closed.
func New(cfg Config, log Logger) (*Client, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = nopLogger{}
	}
	c := &Client{
		cfg:    cfg,
		log:    log,
		frames: make(chan Frame, cfg.ReceiveQueueEntries),
		send:   make(chan Frame, cfg.SendQueueEntries),
		stop:   make(chan struct{}),
		paths:  newPathSet(cfg.Remote),
	}
	c.dialFn = c.dialPath
	return c, nil
}

// Frames returns the read-side stream. The channel is closed when the
// Client is permanently torn down via Close.
func (c *Client) Frames() <-chan Frame { return c.frames }

// IsUp returns true while an SCTP association is currently established.
func (c *Client) IsUp() bool { return c.state.Load() == stateUp }

// Metrics returns a snapshot of the counters for PM/dashboard.
func (c *Client) Metrics() MetricsSnapshot { return c.metrics.Snapshot() }

// Paths exposes the configured multi-homing path table so
// callers can surface which peer address set carries the association
// and which alternates have failed.
func (c *Client) Paths() []PathInfo { return c.paths.snapshot() }

// OnUp registers a callback fired each time the SCTP association
// transitions from down to up. Multiple callbacks may be registered;
// they fire serially in registration order.
func (c *Client) OnUp(fn func()) {
	c.cbMu.Lock()
	c.upCBs = append(c.upCBs, fn)
	c.cbMu.Unlock()
}

// OnDown registers a callback fired each time the SCTP association
// transitions from up to down. The error argument carries the cause
// (nil when Close() was called explicitly).
func (c *Client) OnDown(fn func(err error)) {
	c.cbMu.Lock()
	c.downCBs = append(c.downCBs, fn)
	c.cbMu.Unlock()
}

func (c *Client) fireUp() {
	c.cbMu.RLock()
	cbs := append([]func(){}, c.upCBs...)
	c.cbMu.RUnlock()
	for _, fn := range cbs {
		fn()
	}
}

func (c *Client) fireDown(err error) {
	c.cbMu.RLock()
	cbs := append([]func(error){}, c.downCBs...)
	c.cbMu.RUnlock()
	for _, fn := range cbs {
		fn(err)
	}
}

// Send queues a frame for transmission. Returns ErrNotConnected if the
// association is currently down and the send buffer is full; otherwise
// non-blocking against the send buffer (drop-on-full policy lets us
// avoid back-pressuring caller FSMs that should treat the wire as
// best-effort).
func (c *Client) Send(streamID uint16, payload []byte) error {
	if c.closed.Load() {
		return ErrClosed
	}
	if streamID >= c.cfg.Streams {
		return fmt.Errorf("%w: stream=%d configured=%d", ErrStreamOutOfRange, streamID, c.cfg.Streams)
	}
	if !c.IsUp() {
		c.metrics.TxBufferDrops.Add(1)
		c.log.Warnf("[%s] SCTP frame rejected: state=not-connected stream=%d ppid=%d payload_bytes=%d",
			c.cfg.Name, streamID, c.cfg.PPID, len(payload))
		return ErrNotConnected
	}
	f := Frame{StreamID: streamID, PPID: c.cfg.PPID, Payload: payload}
	select {
	case c.send <- f:
		return nil
	default:
		c.metrics.TxBufferDrops.Add(1)
		c.log.Warnf("[%s] SCTP frame dropped: reason=send-queue-full stream=%d ppid=%d payload_bytes=%d queue_capacity=%d",
			c.cfg.Name, streamID, c.cfg.PPID, len(payload), c.cfg.SendQueueEntries)
		return ErrSendBufferFull
	}
}

// Start launches the supervised dial + I/O goroutines. Returns once
// the supervisor is running; the actual SCTP dial is asynchronous so
// callers can observe IsUp() or simply call Send and watch errors.
func (c *Client) Start(ctx context.Context) {
	c.wg.Add(1)
	go c.supervise(ctx)
}

// Close terminates the supervisor and any live association. Safe to
// call multiple times.
func (c *Client) Close() {
	if !c.closed.CompareAndSwap(false, true) {
		return
	}
	close(c.stop)
	c.wg.Wait()
	close(c.frames)
}

// ───── supervisor ────────────────────────────────────────────────

func (c *Client) supervise(ctx context.Context) {
	defer c.wg.Done()
	bo := newBackoff(c.cfg.Backoff)
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.stop:
			return
		default:
		}

		c.state.Store(stateConnecting)
		pathIdx, pathSpec := c.paths.current()
		c.log.Infof("[%s] association attempt: local=%s remote_path=%s path_index=%d/%d ppid=%d streams=%d dial_timeout=%s",
			c.cfg.Name, endpointOrAutomatic(c.cfg.LocalAddr), pathSpec, pathIdx+1, c.paths.size(), c.cfg.PPID, c.cfg.Streams, c.cfg.DialTimeout)
		conn, err := c.dialCurrent(ctx, pathSpec)
		if err != nil {
			// Local TS 38.472 clause 7 permits redundant multi-homed
			// transport but leaves retry order to the implementation. Use the
			// exact configured order and fail over to the next candidate.
			// Rotate immediately — backoff only applies once a full
			// cycle through every path has failed, so an alternate is
			// tried without reconnect delay.
			c.paths.markFailed(pathIdx)
			wrapped := c.paths.advance()
			if c.paths.size() > 1 {
				c.metrics.PathFailovers.Add(1)
				_, next := c.paths.current()
				c.log.Warnf("[%s] association attempt failed: local=%s remote_path=%s path_index=%d/%d cause=%v; failover_remote=%s",
					c.cfg.Name, endpointOrAutomatic(c.cfg.LocalAddr), pathSpec, pathIdx+1, c.paths.size(), err, next)
			} else {
				c.log.Warnf("[%s] association attempt failed: local=%s remote_path=%s cause=%v retry_in=%s reconnect_min=%s reconnect_max=%s",
					c.cfg.Name, endpointOrAutomatic(c.cfg.LocalAddr), pathSpec, err, bo.peek(), c.cfg.Backoff.Min, c.cfg.Backoff.Max)
			}
			if wrapped {
				if !c.sleep(ctx, bo.next()) {
					return
				}
			}
			continue
		}
		c.paths.markActive(pathIdx)
		// Subscribe only to DATA_IO so notifications never land in
		// the recv path as ghost frames. ECONNRESET / SHUTDOWN_EVENT
		// still surface as read errors which the supervisor handles.
		if err := conn.SubscribeEvents(sctplib.SCTP_EVENT_DATA_IO); err != nil {
			_ = conn.Close()
			c.paths.markFailed(pathIdx)
			wrapped := c.paths.advance()
			c.metrics.AssociationRejects.Add(1)
			c.log.Warnf("[%s] SCTP association rejected: local=%s remote_path=%s reason=data-io-event-subscription cause=%v",
				c.cfg.Name, endpointOrAutomatic(c.cfg.LocalAddr), pathSpec, err)
			if wrapped && !c.sleep(ctx, bo.next()) {
				return
			}
			continue
		}
		c.mu.Lock()
		c.conn = conn
		c.endpoints = EndpointObservation{Local: fmt.Sprint(conn.LocalAddr()), Remote: fmt.Sprint(conn.RemoteAddr())}
		c.mu.Unlock()
		c.state.Store(stateUp)
		c.log.Infof("[%s] SCTP association established: local=%v remote=%v configured_remote_paths=%v active_path_index=%d ppid=%d streams=%d dscp=%s rx_fragment_bytes=%d max_message_bytes=%d rx_queue_entries=%d tx_queue_entries=%d",
			c.cfg.Name, conn.LocalAddr(), conn.RemoteAddr(), c.remoteSummary(), pathIdx,
			c.cfg.PPID, c.cfg.Streams, dscpSummary(c.cfg.DSCP), c.cfg.ReceiveFragmentBytes,
			c.cfg.MaxMessageBytes, c.cfg.ReceiveQueueEntries, c.cfg.SendQueueEntries)
		c.fireUp()
		liveStart := time.Now()
		runErr := c.runLoops(ctx, conn)
		c.state.Store(stateDown)
		c.fireDown(runErr)
		_ = conn.Close()
		c.mu.Lock()
		c.conn = nil
		c.mu.Unlock()
		if time.Since(liveStart) > c.cfg.Backoff.ResetAfter {
			bo.reset()
		}
		c.metrics.Reconnects.Add(1)
		if runErr != nil && c.paths.size() > 1 {
			// Established-association loss detected by the read loop: record
			// the failed supervisor attempt and prefer the next explicitly
			// configured candidate for reconnect.
			c.paths.markFailed(pathIdx)
			c.paths.advance()
			c.metrics.PathFailovers.Add(1)
			_, next := c.paths.current()
			c.log.Warnf("[%s] SCTP association lost: remote_path=%s lifetime=%s cause=%v; reconnecting_via=%s",
				c.cfg.Name, pathSpec, time.Since(liveStart).Round(time.Millisecond), runErr, next)
		} else {
			c.log.Warnf("[%s] SCTP association lost: remote_path=%s lifetime=%s cause=%v; reconnecting with policy min=%s max=%s factor=%.2f",
				c.cfg.Name, pathSpec, time.Since(liveStart).Round(time.Millisecond), runErr,
				c.cfg.Backoff.Min, c.cfg.Backoff.Max, c.cfg.Backoff.Factor)
		}
	}
}

func endpointOrAutomatic(value string) string {
	if strings.TrimSpace(value) == "" {
		return "automatic"
	}
	return value
}

func dscpSummary(value *uint8) string {
	if value == nil {
		return "not-configured"
	}
	return strconv.FormatUint(uint64(*value), 10)
}

func (c *Client) runLoops(ctx context.Context, conn *sctplib.SCTPConn) error {
	gate, err := newRecvGate(conn)
	if err != nil {
		_ = conn.Close()
		return err
	}
	rxDone := make(chan error, 1)
	txDone := make(chan error, 1)
	// assocDone ends the write loop when this association is over for any
	// reason; it otherwise only watches the client-wide stop and would
	// outlive a peer-closed association.
	assocDone := make(chan struct{})

	go func() { rxDone <- c.readLoop(ctx, gate) }()
	go func() { txDone <- c.writeLoop(ctx, conn, assocDone) }()

	// Each done channel delivers exactly one value. A loop that ended first
	// is consumed here, so the wait below must skip it: waiting on it again
	// blocked forever, which kept the supervisor from reconnecting after
	// the peer closed (E2 after a Near-RT RIC restart, 2026-09-10) and kept
	// Close from returning.
	var cause error
	rxSeen, txSeen := false, false
	select {
	case <-ctx.Done():
		cause = ctx.Err()
	case <-c.stop:
	case err := <-rxDone:
		cause, rxSeen = err, true
	case err := <-txDone:
		cause, txSeen = err, true
	}
	// Wake the receiver first: conn.Close alone does not return a receive
	// parked on an association whose peer cannot answer (recvgate_linux.go).
	gate.close()
	_ = conn.Close()
	close(assocDone)
	if !rxSeen {
		<-rxDone
	}
	if !txSeen {
		<-txDone
	}
	gate.release()
	return cause
}

func (c *Client) readLoop(ctx context.Context, gate *recvGate) error {
	for {
		payload, info, err := readMessage(
			func(buf []byte) (int, *sctplib.SndRcvInfo, bool, error) {
				return recvFragment(gate, buf)
			},
			c.cfg.ReceiveFragmentBytes,
			c.cfg.MaxMessageBytes,
		)
		if err != nil {
			if errors.Is(err, errRecvInterrupted) {
				// The owner is stopping; not a transport fault.
				return err
			}
			c.log.Warnf("[%s] read error: %v", c.cfg.Name, err)
			c.metrics.ReadErrors.Add(1)
			return err
		}
		if info == nil || info.PPID != c.cfg.PPID {
			observed := uint32(0)
			if info != nil {
				observed = info.PPID
			}
			err := fmt.Errorf("sctp: inbound PPID %d does not match configured PPID %d", observed, c.cfg.PPID)
			c.metrics.PPIDMismatches.Add(1)
			c.log.Warnf("[%s] SCTP DATA rejected and association closing: %s reason=ppid-mismatch configured_ppid=%d observed_ppid=%d",
				c.cfg.Name, c.Endpoints(), c.cfg.PPID, observed)
			return err
		}
		stream := info.Stream
		ppid := info.PPID

		c.metrics.FramesIn.Add(1)
		c.metrics.BytesIn.Add(uint64(len(payload)))
		debugf(c.log, "[%s] SCTP RX received: %s direction=peer-to-local stream=%d ppid=%d payload_bytes=%d frames_in=%d bytes_in=%d next=protocol-decode",
			c.cfg.Name, c.Endpoints(), stream, ppid, len(payload), c.metrics.FramesIn.Load(), c.metrics.BytesIn.Load())
		// TS 38.472 clause 4.1 relies on SCTP's reliable transfer. Once the
		// kernel accepts an F1AP message, silently dropping it here would
		// defeat that property. Backpressure until the consumer advances or
		// association shutdown is requested.
		select {
		case c.frames <- Frame{StreamID: stream, PPID: ppid, Payload: payload}:
		case <-ctx.Done():
			return ctx.Err()
		case <-c.stop:
			return nil
		}
	}
}

func (c *Client) writeLoop(ctx context.Context, conn *sctplib.SCTPConn, assocDone <-chan struct{}) error {
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.stop:
			return nil
		case <-assocDone:
			return nil
		case f := <-c.send:
			info := &sctplib.SndRcvInfo{
				Stream: f.StreamID,
				PPID:   f.PPID,
			}
			n, err := conn.SCTPWrite(f.Payload, info)
			if err != nil {
				c.log.Warnf("[%s] write error: %v", c.cfg.Name, err)
				c.metrics.WriteErrors.Add(1)
				return err
			}
			c.metrics.FramesOut.Add(1)
			c.metrics.BytesOut.Add(uint64(n))
			debugf(c.log, "[%s] SCTP TX written: %s direction=local-to-peer stream=%d ppid=%d payload_bytes=%d frames_out=%d bytes_out=%d peer_acknowledgement=not-observed",
				c.cfg.Name, c.Endpoints(), f.StreamID, f.PPID, n, c.metrics.FramesOut.Load(), c.metrics.BytesOut.Load())
		}
	}
}

// dialCurrent dials one peer path via the injectable dialFn.
func (c *Client) dialCurrent(ctx context.Context, remoteSpec string) (*sctplib.SCTPConn, error) {
	if remoteSpec == "" {
		return nil, fmt.Errorf("sctp: no remote endpoints configured")
	}
	return c.dialFn(ctx, remoteSpec)
}

// dialPath dials a single remote path spec ("ip[,ip...]:port" — a
// comma list is one kernel-level multi-homed address set as required by
// local TS 38.472 clause 7). Failover across separately configured path
// entries happens in supervise().
func (c *Client) dialPath(ctx context.Context, remoteSpec string) (*sctplib.SCTPConn, error) {
	if c.cfg.Streams == 0 {
		return nil, fmt.Errorf("sctp: configured stream count is required")
	}
	remote, err := parseAddrs([]string{remoteSpec})
	if err != nil {
		return nil, err
	}
	var local *sctplib.SCTPAddr
	if c.cfg.LocalAddr != "" {
		local, err = parseLocalBind(c.cfg.LocalAddr)
		if err != nil {
			return nil, fmt.Errorf("sctp: bad local addr: %w", err)
		}
	}
	// Apply the configured dial deadline so a stuck remote cannot wedge the
	// supervisor indefinitely. The configured supervisor policy controls retry.
	dialCtx, cancel := context.WithTimeout(ctx, c.cfg.DialTimeout)
	defer cancel()
	type dialResult struct {
		conn *sctplib.SCTPConn
		err  error
	}
	ch := make(chan dialResult, 1)
	go func() {
		socketCfg := sctplib.SocketConfig{
			Control: dscpSocketControl(c.cfg.DSCP),
			InitMsg: sctplib.InitMsg{
				NumOstreams:  c.cfg.Streams,
				MaxInstreams: c.cfg.Streams,
			},
		}
		conn, err := socketCfg.Dial("sctp", local, remote)
		if err == nil {
			err = requireNegotiatedStreams(conn, c.cfg.Streams)
			if err != nil {
				_ = conn.Close()
				conn = nil
			}
		}
		ch <- dialResult{conn, err}
	}()
	select {
	case <-dialCtx.Done():
		return nil, dialCtx.Err()
	case r := <-ch:
		return r.conn, r.err
	}
}

func (c *Client) remoteSummary() string {
	if _, spec := c.paths.current(); spec != "" {
		return spec
	}
	return "<none>"
}

func (c *Client) sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-c.stop:
		return false
	case <-t.C:
		return true
	}
}

// ───── helpers ────────────────────────────────────────────────────

// parseAddrs accepts spec strings of the forms:
//
//   - "1.2.3.4:62"        — IPv4 single
//   - "1.2.3.4,5.6.7.8:62" — IPv4 multi-homed (single port)
//   - "[2001:db8::1]:62"   — IPv6 single (bracketed)
//   - "[::1],[fe80::1]:62" — IPv6 multi-homed
//
// Every entry must reference the same port; mismatches return an
// error so multi-spec misconfigurations don't silently elide.
func parseAddrs(specs []string) (*sctplib.SCTPAddr, error) {
	ips := make([]net.IPAddr, 0, len(specs))
	var port int
	for i, s := range specs {
		host, p, err := net.SplitHostPort(s)
		if err != nil {
			return nil, fmt.Errorf("sctp: %q: %w", s, err)
		}
		// Multi-homed form: "ip1,ip2[,...]:port".
		for _, h := range splitComma(host) {
			ip := net.ParseIP(h)
			if ip == nil {
				return nil, fmt.Errorf("sctp: %q: bad IP %q", s, h)
			}
			ips = append(ips, net.IPAddr{IP: ip})
		}
		thisPort, perr := parsePort(p)
		if perr != nil {
			return nil, fmt.Errorf("sctp: %q: %w", s, perr)
		}
		if i == 0 {
			port = thisPort
			continue
		}
		if thisPort != port {
			return nil, fmt.Errorf("sctp: %q: port %d differs from %d in first spec", s, thisPort, port)
		}
	}
	return &sctplib.SCTPAddr{IPAddrs: ips, Port: port}, nil
}

// parseLocalBind parses an optional local bind spec ("ip[,ip...]:port").
// Unlike a peer endpoint, the port may be 0 — a kernel-chosen ephemeral
// source port. Binding one explicit IP single-homes the association: the
// INIT then advertises only that address, instead of the wildcard bind's
// every-local-IP list, whose alternate paths fail SCTP heartbeats through
// NAT (e.g. a k3d/klipper LoadBalancer) and abort the association.
func parseLocalBind(spec string) (*sctplib.SCTPAddr, error) {
	host, p, err := net.SplitHostPort(spec)
	if err != nil {
		return nil, fmt.Errorf("sctp: %q: %w", spec, err)
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 0 || port > 65535 {
		return nil, fmt.Errorf("sctp: %q: bad local port %q", spec, p)
	}
	ips := make([]net.IPAddr, 0, 1)
	for _, h := range splitComma(host) {
		ip := net.ParseIP(h)
		if ip == nil {
			return nil, fmt.Errorf("sctp: %q: bad IP %q", spec, h)
		}
		ips = append(ips, net.IPAddr{IP: ip})
	}
	return &sctplib.SCTPAddr{IPAddrs: ips, Port: port}, nil
}

func splitComma(s string) []string {
	if !strings.ContainsRune(s, ',') {
		return []string{s}
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		// IPv6 entries inside a list may carry brackets per the
		// "[ip1],[ip2]:port" shape — strip them here.
		p = strings.TrimPrefix(p, "[")
		p = strings.TrimSuffix(p, "]")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, err
	}
	if n < 1 || n > 65535 {
		return 0, fmt.Errorf("port %d out of range", n)
	}
	return n, nil
}

// ───── errors ─────────────────────────────────────────────────────

// ErrNotConnected is returned by Send when the association is down
// and the send buffer is full.
var ErrNotConnected = errors.New("sctp: not connected")

// ErrSendBufferFull is returned by Send when the send buffer is full
// even though the association is up. Callers may drop or retry.
var ErrSendBufferFull = errors.New("sctp: send buffer full")

// ErrClosed is returned by Send after Close.
var ErrClosed = errors.New("sctp: client closed")

// ErrStreamOutOfRange means the caller selected a stream that cannot exist in
// the explicitly configured association stream set.
var ErrStreamOutOfRange = errors.New("sctp: stream outside configured range")

func requireNegotiatedStreams(conn *sctplib.SCTPConn, required uint16) error {
	status, err := conn.GetStatus()
	if err != nil {
		return fmt.Errorf("sctp: read negotiated stream status: %w", err)
	}
	if status.Ostreams < required || status.Instreams < required {
		return fmt.Errorf("sctp: negotiated streams in=%d out=%d, require at least %d", status.Instreams, status.Ostreams, required)
	}
	return nil
}
