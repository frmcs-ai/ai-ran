// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	sctplib "github.com/ishidawataru/sctp"
)

// ServerConfig describes one listening SCTP endpoint. The RIC uses
// this for E2AP (accepts E2 Setup from gNB-DU + gNB-CU-CP); the OCU
// will use it for F1AP (accepts F1 Setup from DUs).
type ServerConfig struct {
	Name                 string
	BindAddr             string
	PPID                 uint32
	Streams              uint16
	DSCP                 *uint8
	ReceiveFragmentBytes int
	MaxMessageBytes      int
	ReceiveQueueEntries  int
	SendQueueEntries     int
	MaxAssociations      int
}

// AssocID identifies one accepted SCTP association on a Server. The
// dispatcher gives the Server back to SendTo a specific peer.
type AssocID uint64

// AssocFrame wraps an inbound frame with its association ID so the
// Server's reader can demux peers off a single channel.
type AssocFrame struct {
	Assoc AssocID
	Frame Frame
}

// Server is the passive side of an SCTP endpoint: it binds, accepts,
// and runs one read goroutine per association. Dispatcher reads from
// Frames() and routes by AssocID; calls SendTo(assoc, ...) for replies.
//
// Lifecycle: Start launches the accept loop; Close terminates it and
// drains all per-assoc goroutines.
type Server struct {
	cfg ServerConfig
	log Logger

	ln     *sctplib.SCTPListener
	frames chan AssocFrame

	mu     sync.RWMutex
	assocs map[AssocID]*serverAssoc
	nextID atomic.Uint64

	dropCBs []func(AssocID)
	upCBs   []func(AssocID)

	metrics Metrics

	gate   *acceptGate
	stop   chan struct{}
	wg     sync.WaitGroup
	closed atomic.Bool
}

type serverAssoc struct {
	id        AssocID
	conn      *sctplib.SCTPConn
	gate      *recvGate
	send      chan Frame
	endpoints EndpointObservation
}

// NewServer builds an unstarted Server.
func NewServer(cfg ServerConfig, log Logger) (*Server, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = nopLogger{}
	}
	return &Server{
		cfg:    cfg,
		log:    log,
		frames: make(chan AssocFrame, cfg.ReceiveQueueEntries),
		assocs: make(map[AssocID]*serverAssoc),
		stop:   make(chan struct{}),
	}, nil
}

// Frames returns the demuxed read channel. Closed when the Server is
// permanently torn down via Close.
func (s *Server) Frames() <-chan AssocFrame { return s.frames }

// OnDrop registers a callback fired (asynchronously, on a fresh
// goroutine) when an association goes away. Multiple callbacks can be
// registered; they fire concurrently — order is not guaranteed.
func (s *Server) OnDrop(fn func(AssocID)) {
	s.mu.Lock()
	s.dropCBs = append(s.dropCBs, fn)
	s.mu.Unlock()
}

// OnUp registers a callback fired when a new association is accepted.
// Multiple callbacks may be registered; they fire concurrently.
func (s *Server) OnUp(fn func(AssocID)) {
	s.mu.Lock()
	s.upCBs = append(s.upCBs, fn)
	s.mu.Unlock()
}

// Metrics returns a snapshot of the counters for PM/dashboard.
func (s *Server) Metrics() MetricsSnapshot { return s.metrics.Snapshot() }

// Start binds the listen socket and accepts connections in the
// background.
func (s *Server) Start(ctx context.Context) error {
	addr, err := parseAddrs([]string{s.cfg.BindAddr})
	if err != nil {
		return fmt.Errorf("sctp: server: %w", err)
	}
	socketCfg := sctplib.SocketConfig{
		Control: dscpSocketControl(s.cfg.DSCP),
		InitMsg: sctplib.InitMsg{
			NumOstreams:  s.cfg.Streams,
			MaxInstreams: s.cfg.Streams,
		},
	}
	ln, err := socketCfg.Listen("sctp", addr)
	if err != nil {
		return fmt.Errorf("sctp: listen %s: %w", s.cfg.BindAddr, err)
	}
	gate, err := newAcceptGate(ln)
	if err != nil {
		_ = ln.Close()
		return err
	}
	s.ln = ln
	s.gate = gate
	s.log.Infof("[%s] SCTP listener ready: local=%s ppid=%d streams=%d dscp=%s rx_fragment_bytes=%d max_message_bytes=%d rx_queue_entries=%d tx_queue_entries=%d max_associations=%d",
		s.cfg.Name, s.cfg.BindAddr, s.cfg.PPID, s.cfg.Streams, dscpSummary(s.cfg.DSCP),
		s.cfg.ReceiveFragmentBytes, s.cfg.MaxMessageBytes, s.cfg.ReceiveQueueEntries, s.cfg.SendQueueEntries, s.cfg.MaxAssociations)
	s.wg.Add(1)
	go s.acceptLoop(ctx)
	return nil
}

// Close stops the listener and tears down every association.
func (s *Server) Close() {
	if !s.closed.CompareAndSwap(false, true) {
		return
	}
	close(s.stop)
	if s.gate != nil {
		s.gate.close()
	}
	if s.ln != nil {
		_ = s.ln.Close()
	}
	s.mu.Lock()
	for _, a := range s.assocs {
		a.gate.close()
		_ = a.conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
	if s.gate != nil {
		s.gate.release()
	}
	close(s.frames)
}

// SendTo writes one frame to the named association.
func (s *Server) SendTo(id AssocID, streamID uint16, payload []byte) error {
	if s.closed.Load() {
		return ErrClosed
	}
	if streamID >= s.cfg.Streams {
		return fmt.Errorf("%w: stream=%d configured=%d", ErrStreamOutOfRange, streamID, s.cfg.Streams)
	}
	s.mu.RLock()
	a, ok := s.assocs[id]
	s.mu.RUnlock()
	if !ok {
		return fmt.Errorf("sctp: unknown association %d", id)
	}
	f := Frame{StreamID: streamID, PPID: s.cfg.PPID, Payload: payload}
	select {
	case a.send <- f:
		return nil
	default:
		s.metrics.TxBufferDrops.Add(1)
		s.log.Warnf("[%s] SCTP frame dropped: reason=send-queue-full association_id=%d stream=%d ppid=%d payload_bytes=%d queue_capacity=%d",
			s.cfg.Name, id, streamID, s.cfg.PPID, len(payload), s.cfg.SendQueueEntries)
		return ErrSendBufferFull
	}
}

// Assocs returns the current set of association IDs for observability.
func (s *Server) Assocs() []AssocID {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AssocID, 0, len(s.assocs))
	for id := range s.assocs {
		out = append(out, id)
	}
	return out
}

// ───── accept + per-assoc loops ──────────────────────────────────

func (s *Server) acceptLoop(ctx context.Context) {
	defer s.wg.Done()
	for {
		if err := s.gate.wait(); err != nil {
			if s.closed.Load() || errors.Is(err, errAcceptGateClosed) {
				return
			}
			s.log.Errorf("[%s] SCTP listener stopped: local=%s reason=poll-failed cause=%v", s.cfg.Name, s.cfg.BindAddr, err)
			return
		}
		conn, err := s.ln.AcceptSCTP()
		if err != nil {
			if s.closed.Load() {
				return
			}
			if retryAccept(err) {
				continue
			}
			s.log.Errorf("[%s] SCTP listener stopped: local=%s reason=accept-failed cause=%v", s.cfg.Name, s.cfg.BindAddr, err)
			return
		}
		s.mu.RLock()
		activeAssociations := len(s.assocs)
		s.mu.RUnlock()
		if activeAssociations >= s.cfg.MaxAssociations {
			s.metrics.AssociationRejects.Add(1)
			s.log.Warnf("[%s] SCTP association rejected: local=%s remote=%v reason=association-capacity active_associations=%d configured_max_associations=%d",
				s.cfg.Name, s.cfg.BindAddr, conn.RemoteAddr(), activeAssociations, s.cfg.MaxAssociations)
			_ = conn.Close()
			continue
		}
		id := AssocID(s.nextID.Add(1))
		if err := requireNegotiatedStreams(conn, s.cfg.Streams); err != nil {
			s.metrics.AssociationRejects.Add(1)
			s.log.Warnf("[%s] SCTP association rejected: local=%s remote=%v reason=negotiated-stream-policy cause=%v",
				s.cfg.Name, s.cfg.BindAddr, conn.RemoteAddr(), err)
			_ = conn.Close()
			continue
		}

		if err := applyDSCPToConn(conn, s.cfg.DSCP); err != nil {
			s.metrics.AssociationRejects.Add(1)
			s.log.Warnf("[%s] SCTP association rejected: local=%s remote=%v reason=dscp-policy cause=%v",
				s.cfg.Name, s.cfg.BindAddr, conn.RemoteAddr(), err)
			_ = conn.Close()
			continue
		}
		// Subscribe only to DATA_IO so SCTP notifications never land
		// in the recv path as ghost frames.
		if err := conn.SubscribeEvents(sctplib.SCTP_EVENT_DATA_IO); err != nil {
			s.metrics.AssociationRejects.Add(1)
			s.log.Warnf("[%s] SCTP association rejected: local=%s remote=%v reason=data-io-event-subscription cause=%v",
				s.cfg.Name, s.cfg.BindAddr, conn.RemoteAddr(), err)
			_ = conn.Close()
			continue
		}
		gate, err := newRecvGate(conn)
		if err != nil {
			s.metrics.AssociationRejects.Add(1)
			s.log.Warnf("[%s] SCTP association rejected: local=%s remote=%v reason=receive-gate cause=%v",
				s.cfg.Name, s.cfg.BindAddr, conn.RemoteAddr(), err)
			_ = conn.Close()
			continue
		}
		a := &serverAssoc{
			id:        id,
			conn:      conn,
			gate:      gate,
			send:      make(chan Frame, s.cfg.SendQueueEntries),
			endpoints: EndpointObservation{Local: fmt.Sprint(conn.LocalAddr()), Remote: fmt.Sprint(conn.RemoteAddr())},
		}
		s.mu.Lock()
		s.assocs[id] = a
		upCBs := append([]func(AssocID){}, s.upCBs...)
		s.mu.Unlock()
		s.log.Infof("[%s] SCTP association accepted: association_id=%d local=%v remote=%v ppid=%d configured_streams=%d active_associations=%d",
			s.cfg.Name, id, conn.LocalAddr(), conn.RemoteAddr(), s.cfg.PPID, s.cfg.Streams, len(s.Assocs()))
		for _, fn := range upCBs {
			fn := fn
			go fn(id)
		}
		s.wg.Add(2)
		go func() { defer s.wg.Done(); defer a.gate.release(); s.readLoop(ctx, a) }()
		go func() { defer s.wg.Done(); s.writeLoop(ctx, a) }()
	}
}

func (s *Server) readLoop(ctx context.Context, a *serverAssoc) {
	for {
		payload, info, err := readMessage(
			func(buf []byte) (int, *sctplib.SndRcvInfo, bool, error) {
				return recvFragment(a.gate, buf)
			},
			s.cfg.ReceiveFragmentBytes,
			s.cfg.MaxMessageBytes,
		)
		if err != nil {
			if errors.Is(err, errRecvInterrupted) {
				// The association was dropped or the server is closing.
				s.dropAssoc(a)
				return
			}
			s.log.Warnf("[%s] SCTP receive failed: association_id=%d local=%v remote=%v cause=%v",
				s.cfg.Name, a.id, a.conn.LocalAddr(), a.conn.RemoteAddr(), err)
			s.metrics.ReadErrors.Add(1)
			s.dropAssoc(a)
			return
		}
		if info == nil || info.PPID != s.cfg.PPID {
			observed := uint32(0)
			if info != nil {
				observed = info.PPID
			}
			s.metrics.PPIDMismatches.Add(1)
			s.log.Warnf("[%s] SCTP DATA rejected and association closing: association_id=%d local=%v remote=%v reason=ppid-mismatch configured_ppid=%d observed_ppid=%d",
				s.cfg.Name, a.id, a.conn.LocalAddr(), a.conn.RemoteAddr(), s.cfg.PPID, observed)
			s.dropAssoc(a)
			return
		}
		stream := info.Stream
		ppid := info.PPID
		s.metrics.FramesIn.Add(1)
		s.metrics.BytesIn.Add(uint64(len(payload)))
		debugf(s.log, "[%s] SCTP RX received: %s direction=peer-to-local association_id=%d stream=%d ppid=%d payload_bytes=%d frames_in=%d bytes_in=%d next=protocol-decode",
			s.cfg.Name, a.endpoints, a.id, stream, ppid, len(payload), s.metrics.FramesIn.Load(), s.metrics.BytesIn.Load())
		select {
		case s.frames <- AssocFrame{
			Assoc: a.id,
			Frame: Frame{StreamID: stream, PPID: ppid, Payload: payload},
		}:
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		}
	}
}

func (s *Server) writeLoop(ctx context.Context, a *serverAssoc) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.stop:
			return
		case f := <-a.send:
			info := &sctplib.SndRcvInfo{Stream: f.StreamID, PPID: f.PPID}
			n, err := a.conn.SCTPWrite(f.Payload, info)
			if err != nil {
				s.log.Warnf("[%s] SCTP send failed: association_id=%d stream=%d ppid=%d payload_bytes=%d local=%v remote=%v cause=%v",
					s.cfg.Name, a.id, f.StreamID, f.PPID, len(f.Payload), a.conn.LocalAddr(), a.conn.RemoteAddr(), err)
				s.metrics.WriteErrors.Add(1)
				s.dropAssoc(a)
				return
			}
			s.metrics.FramesOut.Add(1)
			s.metrics.BytesOut.Add(uint64(n))
			debugf(s.log, "[%s] SCTP TX written: %s direction=local-to-peer association_id=%d stream=%d ppid=%d payload_bytes=%d frames_out=%d bytes_out=%d peer_acknowledgement=not-observed",
				s.cfg.Name, a.endpoints, a.id, f.StreamID, f.PPID, n, s.metrics.FramesOut.Load(), s.metrics.BytesOut.Load())
		}
	}
}

func (s *Server) dropAssoc(a *serverAssoc) {
	s.mu.Lock()
	_, present := s.assocs[a.id]
	if present {
		delete(s.assocs, a.id)
	}
	cbs := make([]func(AssocID), len(s.dropCBs))
	copy(cbs, s.dropCBs)
	s.mu.Unlock()
	if !present {
		return
	}
	a.gate.close()
	_ = a.conn.Close()
	s.log.Infof("[%s] SCTP association removed: association_id=%d local=%v remote=%v active_associations=%d",
		s.cfg.Name, a.id, a.conn.LocalAddr(), a.conn.RemoteAddr(), len(s.Assocs()))
	for _, fn := range cbs {
		fn := fn
		go fn(a.id)
	}
}
