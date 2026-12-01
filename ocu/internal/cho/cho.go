// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package cho implements Conditional Handover (CHO) per
// TS 38.331 §5.3.5.13 and TS 38.300 §9.2.3.2.
//
// CHO lets the UE autonomously trigger a handover when a measurement
// condition (typically A3 / A5) is met against one of N pre-prepared
// candidate cells. The gNB-CU prepares each candidate via the
// TS 38.423 clause 8.2 XnAP HandoverRequest path, collects the candidate-specific
// RRC configs, and delivers all N to the UE in a single
// RRCReconfiguration with `conditionalReconfiguration` IE. The UE
// stores the configs; when any candidate's trigger fires, it
// attaches there without further gNB-CU intervention — critical for
// URLLC latency-sensitive handovers where a normal HO's ~50 ms
// signalling roundtrip is unacceptable.
//
// Scope of this package:
//   - Per-UE Context tracking the candidate cells
//   - Prep / Ready / Execute / Cancel lifecycle
//   - Expiry timer per candidate (TS 38.331 §5.3.5.13.4)
//   - Integration with the TS 38.423 clause 8.2 XnAP HOFSM via callbacks
//
// Spec citations are inline against checked-in TS 38.331 v19.3.0.
package cho

import (
	"sync"
	"time"
)

// CandidateID is the gNB-CU-local identifier for one CHO candidate.
// Allocated monotonically per UE.
type CandidateID uint32

// State is the per-candidate prep + execution state.
type State uint8

const (
	StatePending   State = iota // §5.3.5.13.3 Addition; HORequest in flight
	StateReady                  // §5.3.5.13.3 HORequest Ack received; config staged
	StateExecuted               // §5.3.5.13.5 Execution; UE attached at this candidate
	StateCancelled              // §5.3.5.13.2 Removal — peer config or expiry
	StateError                  // HO Preparation Failure / timeout
)

// String implements fmt.Stringer.
func (s State) String() string {
	switch s {
	case StatePending:
		return "PENDING"
	case StateReady:
		return "READY"
	case StateExecuted:
		return "EXECUTED"
	case StateCancelled:
		return "CANCELLED"
	case StateError:
		return "ERROR"
	}
	return "?"
}

// Candidate is one CHO target — captures the source-side state
// the CU-CP needs to reconcile parallel XnAP Handover Preparations
// and emit the §5.3.5.13.3 conditional reconfiguration.
type Candidate struct {
	ID            CandidateID
	SrcXnUEID     int64  // gNB-CU-allocated XnAP UE ID for this preparation
	TargetPeerID  string // configured peer name (xnap.PeerConfig.Name)
	TargetGNBID   int64  // optional logging hint
	State         State
	PrepStartedAt time.Time
	ReadyAt       time.Time // populated when StateReady
	ExpiresAt     time.Time // configurable per candidate
	// RRCConfig is the candidate's per-UE RRC config blob returned
	// from the target via HandoverRequestAcknowledge — opaque to
	// the source side; the CU embeds it in the
	// conditionalReconfiguration list as-is.
	RRCConfig []byte
}

// Context is the per-UE CHO bookkeeping.
type Context struct {
	UEID       uint64 // CU-CP-local UE identifier (RAN UE NGAP ID convention)
	Candidates []*Candidate
	// Once a candidate transitions to StateExecuted, executedID
	// pins it so siblings can be cancelled without races. Zero
	// means no execution yet.
	executedID CandidateID
}

// ExecutedCandidate returns the Candidate that won execution, or
// nil if no execution has occurred.
func (c *Context) ExecutedCandidate() *Candidate {
	if c.executedID == 0 {
		return nil
	}
	for _, cand := range c.Candidates {
		if cand.ID == c.executedID {
			return cand
		}
	}
	return nil
}

// PendingCount counts candidates still awaiting HORequestAck.
func (c *Context) PendingCount() int {
	n := 0
	for _, cand := range c.Candidates {
		if cand.State == StatePending {
			n++
		}
	}
	return n
}

// ReadyCount counts candidates that have HORequestAck and a config.
func (c *Context) ReadyCount() int {
	n := 0
	for _, cand := range c.Candidates {
		if cand.State == StateReady {
			n++
		}
	}
	return n
}

// AllReady reports whether the context has at least one Ready
// candidate and no Pending ones — the moment the CU-CP can send
// the conditionalReconfiguration to the UE.
func (c *Context) AllReady() bool {
	return c.PendingCount() == 0 && c.ReadyCount() > 0
}

// Table holds per-UE Contexts on the CU-CP. Safe for concurrent use.
type Table struct {
	mu     sync.RWMutex
	byUE   map[uint64]*Context
	nextID CandidateID
}

// NewTable constructs an empty Table.
func NewTable() *Table {
	return &Table{byUE: make(map[uint64]*Context)}
}

// AllocateCandidateID returns a fresh CandidateID. Monotonic across
// the Table lifetime; never zero (zero = "none / unset").
func (t *Table) AllocateCandidateID() CandidateID {
	t.mu.Lock()
	t.nextID++
	if t.nextID == 0 { // wrap-safe (won't realistically happen)
		t.nextID = 1
	}
	id := t.nextID
	t.mu.Unlock()
	return id
}

// AddCandidate adds a candidate to the UE's CHO context, creating
// the Context on first use. Returns the allocated CandidateID.
func (t *Table) AddCandidate(ueID uint64, srcXnUEID int64, peerName string, targetGNBID int64, ttl time.Duration) CandidateID {
	id := t.AllocateCandidateID()
	now := withClock(time.Now())
	cand := &Candidate{
		ID:            id,
		SrcXnUEID:     srcXnUEID,
		TargetPeerID:  peerName,
		TargetGNBID:   targetGNBID,
		State:         StatePending,
		PrepStartedAt: now,
		ExpiresAt:     now.Add(ttl),
	}
	t.mu.Lock()
	ctx, ok := t.byUE[ueID]
	if !ok {
		ctx = &Context{UEID: ueID}
		t.byUE[ueID] = ctx
	}
	ctx.Candidates = append(ctx.Candidates, cand)
	t.mu.Unlock()
	return id
}

// MarkReady transitions a candidate to StateReady when its
// HandoverRequestAcknowledge arrives. Returns the parent context
// (or nil if the UE / candidate isn't tracked).
func (t *Table) MarkReady(ueID uint64, srcXnUEID int64, rrcConfig []byte) *Context {
	t.mu.Lock()
	defer t.mu.Unlock()
	ctx, ok := t.byUE[ueID]
	if !ok {
		return nil
	}
	for _, cand := range ctx.Candidates {
		if cand.SrcXnUEID == srcXnUEID && cand.State == StatePending {
			cand.State = StateReady
			cand.ReadyAt = withClock(time.Now())
			cand.RRCConfig = append([]byte(nil), rrcConfig...)
			return ctx
		}
	}
	return nil
}

// MarkError transitions a candidate to StateError when its
// HandoverPreparationFailure or expiry timer fires.
func (t *Table) MarkError(ueID uint64, srcXnUEID int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	ctx, ok := t.byUE[ueID]
	if !ok {
		return
	}
	for _, cand := range ctx.Candidates {
		if cand.SrcXnUEID == srcXnUEID {
			cand.State = StateError
			return
		}
	}
}

// MarkExecuted transitions one candidate to StateExecuted and
// returns the list of *sibling* candidates (every other one) so
// the caller can cancel them via TS 38.423 clause 8.2.3 HandoverCancel.
//
// If srcXnUEID doesn't match any candidate, returns nil.
func (t *Table) MarkExecuted(ueID uint64, srcXnUEID int64) []*Candidate {
	t.mu.Lock()
	defer t.mu.Unlock()
	ctx, ok := t.byUE[ueID]
	if !ok {
		return nil
	}
	var executed *Candidate
	for _, cand := range ctx.Candidates {
		if cand.SrcXnUEID == srcXnUEID {
			executed = cand
			break
		}
	}
	if executed == nil {
		return nil
	}
	executed.State = StateExecuted
	ctx.executedID = executed.ID
	siblings := make([]*Candidate, 0, len(ctx.Candidates)-1)
	for _, cand := range ctx.Candidates {
		if cand.ID == executed.ID {
			continue
		}
		if cand.State == StatePending || cand.State == StateReady {
			cand.State = StateCancelled
			siblings = append(siblings, cand)
		}
	}
	return siblings
}

// findUEBySrcXn returns the UE ID whose context owns the given
// source XnAP UE ID, or 0 if none.
func (t *Table) findUEBySrcXn(srcXnUEID int64) uint64 {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for ueID, ctx := range t.byUE {
		for _, cand := range ctx.Candidates {
			if cand.SrcXnUEID == srcXnUEID {
				return ueID
			}
		}
	}
	return 0
}

// Get returns the per-UE Context (or nil). The returned pointer is
// safe to read for fields that don't mutate (UEID), but Candidates
// is shared — callers needing a stable view should call Snapshot.
func (t *Table) Get(ueID uint64) *Context {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byUE[ueID]
}

// Snapshot returns a deep copy of one UE's context. Returns nil
// when the UE isn't tracked.
func (t *Table) Snapshot(ueID uint64) *Context {
	t.mu.RLock()
	defer t.mu.RUnlock()
	ctx, ok := t.byUE[ueID]
	if !ok {
		return nil
	}
	out := &Context{UEID: ctx.UEID, executedID: ctx.executedID}
	for _, c := range ctx.Candidates {
		copyC := *c
		copyC.RRCConfig = append([]byte(nil), c.RRCConfig...)
		out.Candidates = append(out.Candidates, &copyC)
	}
	return out
}

// Drop removes a UE's CHO context. Called after the §5.3.5.13.5
// execution completes or every candidate fails / cancels.
func (t *Table) Drop(ueID uint64) {
	t.mu.Lock()
	delete(t.byUE, ueID)
	t.mu.Unlock()
}

// SweepExpired walks every candidate and transitions ones whose
// ExpiresAt has passed (and which are still Pending or Ready) to
// StateError. Returns the count of newly-expired candidates so the
// caller can bump CHOExpired counters.
//
// Called from a periodic goroutine; the upper layer owns the
// schedule.
func (t *Table) SweepExpired(now time.Time) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	expired := 0
	for _, ctx := range t.byUE {
		for _, cand := range ctx.Candidates {
			if cand.State != StatePending && cand.State != StateReady {
				continue
			}
			if !cand.ExpiresAt.IsZero() && !now.Before(cand.ExpiresAt) {
				cand.State = StateError
				expired++
			}
		}
	}
	return expired
}

// withClock indirects time.Now() through a package-level hook so
// tests can pin time without monkey-patching the standard library.
var withClock = func(t time.Time) time.Time { return t }
