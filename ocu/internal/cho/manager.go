// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cho

import (
	"fmt"
	"sync"
	"time"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// XnAPDispatcher is what the Manager needs from the XnAP layer to
// initiate per-candidate handover preparation. xnap.PeerManager
// satisfies this via PeerByName().
type XnAPDispatcher interface {
	// PeerByName returns the peer with the given name. Returns
	// nil for an unknown / not-configured peer.
	PeerByName(name string) HandoverPeer
}

// HandoverPeer is the narrow surface the cho.Manager uses on each
// per-target peer. xnap.Peer satisfies it directly.
type HandoverPeer interface {
	SendHandoverRequest(srcXnUEID int64, snap xnap.HOFlowSnapshot) error
}

// CancellablePeer is the optional extension HandoverPeer
// implementations satisfy when they support §8.2.3 Handover Cancel
// PDU emission. xnap.Peer implements this via SendHandoverCancel
// (TS 38.423 clause 8.2.3). cho.Manager checks for this via a type assertion so
// peers without cancel support (test fakes) still build cleanly.
type CancellablePeer interface {
	SendHandoverCancel(srcXnUEID, tgtXnUEID int64, cause *xnapgen.Cause) error
}

// Counters is the upper-layer observer for CHO lifecycle events.
// All fields are optional; nil is treated as no-op.
type Counters struct {
	PrepStarted        func(n int) // sum of candidates per Prepare call
	CandidateReady     func()      // each individual MarkReady
	CandidateError     func()      // each individual MarkError
	ExecutionTriggered func()      // single execution per UE
	SiblingCancelled   func()      // each sibling cancel issued
	Expired            func(n int) // SweepExpired batches
	AllReady           func()      // TS 38.331 clause 5.3.5.13 candidate set ready
}

// Target identifies one candidate cell the upper layer wants
// prepared via CHO. The Manager allocates the XnAP UE ID and
// drives the per-target XnAP HandoverRequest via the dispatcher.
type Target struct {
	PeerName  string
	GNBID     int64
	URLLCSnap xnap.HOFlowSnapshot
}

// Logger is the minimal contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
}

type nopLogger struct{}

func (nopLogger) Infof(string, ...any) {}
func (nopLogger) Warnf(string, ...any) {}

// AllReadyHandler is the upper-layer hook invoked when every
// candidate for a UE transitions to READY. The TS 38.331 clause 5.3.5.13
// orchestrator binds this to encode + deliver the §5.3.5.13.3
// RRCReconfiguration carrying the conditionalReconfiguration IE.
type AllReadyHandler func(ueID uint64, ctx *Context)

// Manager owns the cross-peer CHO preparation. One per CU-CP.
type Manager struct {
	table *Table
	disp  XnAPDispatcher
	log   Logger

	mu          sync.Mutex
	counters    Counters
	allReady    AllReadyHandler
	allReadyFor map[uint64]bool // de-dup: fire once per UE

	// nextXnUEID monotonically allocates per-candidate XnAP UE
	// IDs. We keep the CHO-allocated IDs in a high range so they
	// don't collide with normal (non-CHO) HOs.
	nextXnUEID uint32
}

// NewManager constructs a Manager bound to a Table + XnAP
// dispatcher. log is optional.
func NewManager(table *Table, disp XnAPDispatcher, log Logger) *Manager {
	if log == nil {
		log = nopLogger{}
	}
	return &Manager{
		table:       table,
		disp:        disp,
		log:         log,
		allReadyFor: make(map[uint64]bool),
		nextXnUEID:  1_000_000, // CHO range to avoid collision with normal HOs
	}
}

// SetAllReadyHandler binds the upper-layer hook fired exactly once
// per UE when AllReady() flips true. Safe to call before Prepare.
func (m *Manager) SetAllReadyHandler(h AllReadyHandler) {
	m.mu.Lock()
	m.allReady = h
	m.mu.Unlock()
}

// SetCounters installs the counter observers. Safe to call after
// Prepare.
func (m *Manager) SetCounters(c Counters) {
	m.mu.Lock()
	m.counters = c
	m.mu.Unlock()
}

func (m *Manager) snapshotCounters() Counters {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.counters
}

// allocXnUEID returns a fresh XnAP UE ID for one CHO candidate.
func (m *Manager) allocXnUEID() int64 {
	m.mu.Lock()
	m.nextXnUEID++
	id := m.nextXnUEID
	m.mu.Unlock()
	return int64(id)
}

// Prepare initiates §5.3.5.13.3 conditional reconfiguration
// addition for ueID against `targets`. Each target gets its own
// XnAP UE ID and HandoverRequest in parallel.
//
// `ttl` is the per-candidate expiry — when reached, the candidate
// is force-transitioned to ERROR via SweepExpired (if the upper
// layer ticks the sweep).
//
// Returns the list of CandidateIDs in the same order as targets.
// Errors from individual XnAP sends are logged + the candidate
// state stays Pending so the orchestrator can decide whether to
// retry; nil from the dispatcher means no peer configured and
// the candidate is marked Error immediately.
func (m *Manager) Prepare(ueID uint64, targets []Target, ttl time.Duration) []CandidateID {
	ids := make([]CandidateID, 0, len(targets))
	for _, tgt := range targets {
		srcXnUEID := m.allocXnUEID()
		id := m.table.AddCandidate(ueID, srcXnUEID, tgt.PeerName, tgt.GNBID, ttl)
		ids = append(ids, id)
		peer := m.disp.PeerByName(tgt.PeerName)
		if peer == nil {
			m.log.Warnf("[cho] Prepare ue=%d candidate=%d peer=%q not configured",
				ueID, id, tgt.PeerName)
			m.table.MarkError(ueID, srcXnUEID)
			if cb := m.snapshotCounters().CandidateError; cb != nil {
				cb()
			}
			continue
		}
		if err := peer.SendHandoverRequest(srcXnUEID, tgt.URLLCSnap); err != nil {
			m.log.Warnf("[cho] Prepare ue=%d candidate=%d send HORequest: %v",
				ueID, id, err)
			m.table.MarkError(ueID, srcXnUEID)
			if cb := m.snapshotCounters().CandidateError; cb != nil {
				cb()
			}
			continue
		}
		m.log.Infof("[cho] Prepare ue=%d candidate=%d peer=%s srcXn=%d",
			ueID, id, tgt.PeerName, srcXnUEID)
	}
	if cb := m.snapshotCounters().PrepStarted; cb != nil {
		cb(len(targets))
	}
	return ids
}

// OnHandoverAck is the bridge from XnAP's per-UE HOFSM Ack event
// into the CHO table. Called by the upper layer when the
// HandoverRequestAcknowledge arrives — the upper layer extracts
// the candidate's per-UE RRC config from the Ack and passes it
// here.
//
// When all candidates are ready, fires the TS 38.331 clause 5.3.5.13
// SetAllReadyHandler hook exactly once so the orchestrator can
// encode + deliver §5.3.5.13.3 RRCReconfiguration.
func (m *Manager) OnHandoverAck(ueID uint64, srcXnUEID int64, rrcConfig []byte) *Context {
	ctx := m.table.MarkReady(ueID, srcXnUEID, rrcConfig)
	if ctx == nil {
		return nil
	}
	c := m.snapshotCounters()
	if c.CandidateReady != nil {
		c.CandidateReady()
	}
	if ctx.AllReady() {
		m.mu.Lock()
		fired := m.allReadyFor[ueID]
		handler := m.allReady
		if !fired {
			m.allReadyFor[ueID] = true
		}
		m.mu.Unlock()
		if !fired && handler != nil {
			handler(ueID, m.table.Snapshot(ueID))
			if c.AllReady != nil {
				c.AllReady()
			}
		}
	}
	return ctx
}

// OnHandoverFailure marks a candidate as ERROR after
// HandoverPreparationFailure from the target.
func (m *Manager) OnHandoverFailure(ueID uint64, srcXnUEID int64) {
	m.table.MarkError(ueID, srcXnUEID)
	if cb := m.snapshotCounters().CandidateError; cb != nil {
		cb()
	}
}

// clearAllReadyDedup forgets the "already fired" marker for a UE
// so a future CHO round can fire AllReady again. Called from
// Execute (UE attached at one candidate) and from Drop.
func (m *Manager) clearAllReadyDedup(ueID uint64) {
	m.mu.Lock()
	delete(m.allReadyFor, ueID)
	m.mu.Unlock()
}

// OnHandoverSuccess is the XnAP-side bridge. The xnap.Peer fires
// this when §8.2.8 HandoverSuccess arrives; the CHO Manager looks
// up the UE owning the srcXnUEID and invokes Execute. Returns the
// UE ID it found (zero if unknown — useful for logs).
func (m *Manager) OnHandoverSuccess(srcXnUEID, tgtXnUEID int64) uint64 {
	ueID := m.table.findUEBySrcXn(srcXnUEID)
	if ueID == 0 {
		return 0
	}
	if err := m.Execute(ueID, srcXnUEID); err != nil {
		m.log.Warnf("[cho] OnHandoverSuccess Execute ue=%d srcXn=%d: %v",
			ueID, srcXnUEID, err)
	}
	return ueID
}

// Execute is the §5.3.5.13.5 trigger — invoked when the UE attaches
// to one of the candidate cells. The Manager transitions that
// candidate to EXECUTED, sends HandoverCancel to every other
// (Pending/Ready) candidate, and bumps counters.
//
// Returns a descriptive error when no matching candidate exists
// (the UE was never prepared, or the XnAP ID is stale).
func (m *Manager) Execute(ueID uint64, srcXnUEID int64) error {
	siblings := m.table.MarkExecuted(ueID, srcXnUEID)
	if siblings == nil {
		// MarkExecuted returns nil both for "UE not tracked" and
		// "no candidate matched". Disambiguate via Get.
		if m.table.Get(ueID) == nil {
			return fmt.Errorf("cho: ue %d not tracked", ueID)
		}
		return fmt.Errorf("cho: no candidate matched srcXnUEID %d for ue %d", srcXnUEID, ueID)
	}
	c := m.snapshotCounters()
	if c.ExecutionTriggered != nil {
		c.ExecutionTriggered()
	}
	m.clearAllReadyDedup(ueID)
	for _, sib := range siblings {
		peer := m.disp.PeerByName(sib.TargetPeerID)
		if peer == nil {
			continue
		}
		// Send TS 38.423 clause 8.2.3 HandoverCancel for
		// peers that support it; nil cause keeps the PDU minimal.
		if cp, ok := peer.(CancellablePeer); ok {
			if err := cp.SendHandoverCancel(sib.SrcXnUEID, 0, nil); err != nil {
				m.log.Warnf("[cho] sibling cancel candidate=%d peer=%s: %v",
					sib.ID, sib.TargetPeerID, err)
			}
		} else {
			m.log.Infof("[cho] Cancel sibling candidate=%d peer=%s srcXn=%d (no PDU support)",
				sib.ID, sib.TargetPeerID, sib.SrcXnUEID)
		}
		if cb := c.SiblingCancelled; cb != nil {
			cb()
		}
	}
	return nil
}

// TickExpiry runs the expiry sweep and bumps counters. Caller
// schedules this on whatever cadence makes sense (typically every
// few hundred ms; the candidate TTL is on the order of seconds).
func (m *Manager) TickExpiry(now time.Time) int {
	n := m.table.SweepExpired(now)
	if n > 0 {
		if cb := m.snapshotCounters().Expired; cb != nil {
			cb(n)
		}
	}
	return n
}
