// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package rrm — Radio Resource Management.
//
// Scope: admission control at RRC setup time + bearer management
// across the connected UE lifecycle. TS 38.300 §8/§9.
//
// Every decision is a pure function that takes the current resource
// snapshot (from oam/pm counters + per-UE context) and returns a
// verdict. Side effects — DRB rows, timer arms — happen elsewhere.
package rrm

import (
	"errors"
	"sync"
	"sync/atomic"
)

// Verdict from the admission controller.
type Verdict int

const (
	VerdictAccept Verdict = iota
	VerdictReject
)

// RejectCause categorises an admission failure for upstream protocol
// layers (F1AP/E1AP Cause IE).
type RejectCause int

const (
	RejectNone        RejectCause = iota
	RejectCellFull                // UE table at MaxUEs
	RejectDRBBudget               // per-cell DRBBudget exhausted
	RejectPRBCeiling              // per-cell PRBCeiling would be exceeded
	RejectSliceQuota              // per-slice budget exhausted
	RejectQoSPriority             // QoS class denied per policy
)

// ErrCellFull is the canonical admission-control rejection reason.
var (
	ErrCellFull   = errors.New("rrm: cell full")
	ErrDRBBudget  = errors.New("rrm: DRB budget exhausted")
	ErrPRBCeiling = errors.New("rrm: PRB ceiling exceeded")
	ErrSliceQuota = errors.New("rrm: per-slice budget exhausted")
	ErrQoSDenied  = errors.New("rrm: QoS priority denied")
	// ErrCellLocked is the checked-in NRCellDU YANG administrativeState
	// LOCKED, which prohibits the cell from providing service.
	ErrCellLocked = errors.New("rrm: cell administratively locked")
)

// RejectCauseFor translates an admission error to a RejectCause.
func RejectCauseFor(err error) RejectCause {
	switch err {
	case nil:
		return RejectNone
	case ErrCellFull:
		return RejectCellFull
	case ErrDRBBudget:
		return RejectDRBBudget
	case ErrPRBCeiling:
		return RejectPRBCeiling
	case ErrSliceQuota:
		return RejectSliceQuota
	case ErrQoSDenied:
		return RejectQoSPriority
	}
	return RejectNone
}

// Cell holds the running admission-control state for one NR cell.
// Safe for concurrent use.
type Cell struct {
	maxUEs    atomic.Int32 // hard limit on simultaneous RRC_CONNECTED UEs
	activeUEs atomic.Int32

	mu          sync.RWMutex
	drbBudget   int // total DRBs available per cell (rough aggregate)
	drbInUse    int
	prbCeiling  int // admissible PRB budget; seeded by OAM CM
	prbEstimate int // running EWMA estimate of PRB demand

	prbMeasured atomic.Int32 // measured PRB usage published by the L1 bridge
	slices      *SliceTable

	qosMinPriority atomic.Int32 // accept QoS requests with priority >= this

	// log is optional: a Cell built without one stays silent rather
	// than panicking, which keeps the tests free of plumbing. The
	// Manager sets it.
	log Logger
	// refusing tracks whether the previous decision was a rejection,
	// so a saturated cell logs the EDGE rather than a line per
	// attempt. A cell that refuses 10000 UEs should say so once, not
	// 10000 times, but it must still say so.
	refusing atomic.Bool

	// Preemption-vulnerable UE registry — populated when a flow
	// with preempt-vulnerability=true is admitted. AdmitUEWithARP
	// consults this list to find a victim when the cell is full
	// and the incoming request has preempt-capability=true and a
	// higher ARP priority (lower numeric value).
	//
	// Spec: TS 23.501 §5.7.2.2 Allocation-and-Retention Priority.
	preemptMu      sync.Mutex
	preemptVictims []arpVictim

	// Ph 66 — checked-in NRCellDU YANG administrative lock plus
	// E2SM-RC Style-1 QoS hint table. See hints.go.
	adminLocked atomic.Int32
	qosHints    qosHintTable
}

// arpVictim is one row in the preemption-vulnerable registry.
type arpVictim struct {
	UEID     uint32
	Priority uint8 // ARP priority (lower = higher priority)
}

// ARPRequest captures the new flow's preemption posture for
// AdmitUEWithARP / AdmitDRBWithARP.
type ARPRequest struct {
	Priority             uint8 // 1=highest, 15=lowest
	PreemptCapability    bool  // may displace vulnerable UEs
	PreemptVulnerability bool  // may be displaced later
}

func NewCell(maxUEs int32, drbBudget, prbCeiling int) *Cell {
	c := &Cell{drbBudget: drbBudget, prbCeiling: prbCeiling, slices: newSliceTable()}
	c.maxUEs.Store(maxUEs)
	return c
}

// Slices returns the slice-level admission table for OAM / RC config.
func (c *Cell) Slices() *SliceTable { return c.slices }

// SetQoSMinPriority installs the 5QI-priority gate used by AdmitQoS.
// 0 disables the gate (default).
func (c *Cell) SetQoSMinPriority(minPriority uint8) {
	c.qosMinPriority.Store(int32(minPriority))
}

// PublishPRBUsage receives a measured PRB usage update from the L1
// bridge. Updates the running estimate for snapshots/Indications.
func (c *Cell) PublishPRBUsage(prbUsed int) {
	if prbUsed < 0 {
		prbUsed = 0
	}
	c.prbMeasured.Store(int32(prbUsed))
}

// MaxUEs returns the current hard cap.
func (c *Cell) MaxUEs() int32 { return c.maxUEs.Load() }

// Reconfigure updates the cell's admission limits atomically. If the
// new limits are smaller than the current in-use counts, the cell
// stays over-committed until UEs / DRBs naturally release — no
// existing UE is evicted by reconfiguration. Returns the previous
// budget so OAM can log the delta.
type CellConfig struct {
	MaxUEs     int32
	DRBBudget  int
	PRBCeiling int
}

func (c *Cell) Reconfigure(cfg CellConfig) CellConfig {
	prev := CellConfig{
		MaxUEs:     c.maxUEs.Load(),
		DRBBudget:  c.drbBudget,
		PRBCeiling: c.prbCeiling,
	}
	if cfg.MaxUEs > 0 {
		if prev.MaxUEs != cfg.MaxUEs && c.log != nil {
			// Capacity changing under a running cell changes what it
			// accepts from this moment, so it is not a debug detail.
			c.log.Infof("[rrm] cell capacity %d -> %d UEs (%d currently admitted)",
				prev.MaxUEs, cfg.MaxUEs, c.activeUEs.Load())
		}
		c.maxUEs.Store(cfg.MaxUEs)
	}
	c.mu.Lock()
	if cfg.DRBBudget > 0 {
		c.drbBudget = cfg.DRBBudget
	}
	if cfg.PRBCeiling > 0 {
		c.prbCeiling = cfg.PRBCeiling
	}
	c.mu.Unlock()
	return prev
}

// AdmitUE decides whether a new UE may transition into
// RRC_CONNECTED. Returns the verdict plus the reservation handle
// the caller must release on detach.
func (c *Cell) AdmitUE() (Verdict, error) {
	// The checked-in AdministrativeState YANG defines LOCKED as
	// administratively prohibiting the resource from providing service.
	if c.adminLocked.Load() != 0 {
		return c.reject(ErrCellLocked)
	}
	for {
		n := c.activeUEs.Load()
		cap := c.maxUEs.Load()
		if n >= cap {
			return c.reject(ErrCellFull)
		}
		if c.activeUEs.CompareAndSwap(n, n+1) {
			if c.refusing.Swap(false) && c.log != nil {
				c.log.Infof("[rrm] admitting UEs again: %d of %d in use",
					n+1, cap)
			}
			return VerdictAccept, nil
		}
	}
}

// SetLogger attaches a logger. Optional: a Cell without one is silent,
// which keeps tests from having to supply plumbing.
func (c *Cell) SetLogger(l Logger) { c.log = l }

// reject records the refusal and announces it on the edge -- the first
// one after a period of accepting. A cell at its limit refuses every
// attempt, and a line per attempt is noise; a cell that refuses without
// ever saying so is worse, and is what this code did.
func (c *Cell) reject(err error) (Verdict, error) {
	if !c.refusing.Swap(true) && c.log != nil {
		c.log.Warnf("[rrm] REFUSING new UEs: %v (%d of %d admitted, "+
			"%d of %d DRBs). Every UE from here on is turned away at F1 "+
			"UE Context Setup and never reaches RRC_CONNECTED",
			err, c.activeUEs.Load(), c.maxUEs.Load(),
			c.drbInUse, c.drbBudget)
	}
	return VerdictReject, err
}

// AdmitUEWithARP is the URLLC-aware admission path. It first tries
// the normal AdmitUE; if that rejects with ErrCellFull, the
// incoming request's preempt-capability is consulted, and if it
// can preempt a registered victim (lower-priority +
// preempt-vulnerable), the victim is evicted and the new request
// admitted in its place.
//
// Returns:
//   - VerdictAccept, victim != 0  → admitted by preempting victim
//   - VerdictAccept, victim == 0  → admitted without preemption
//   - VerdictReject               → no room and nothing to preempt
//
// Spec: TS 23.501 §5.7.2.2; TS 38.300 §16.2 NG-RAN admission
// control.
func (c *Cell) AdmitUEWithARP(ueID uint32, req ARPRequest) (Verdict, uint32, error) {
	v, err := c.AdmitUE()
	if v == VerdictAccept {
		if req.PreemptVulnerability {
			c.registerVulnerable(ueID, req.Priority)
		}
		return v, 0, nil
	}
	if !req.PreemptCapability {
		return VerdictReject, 0, err
	}
	victim, ok := c.evictLowerPriorityVictim(req.Priority)
	if !ok {
		return VerdictReject, 0, err
	}
	// Slot freed; the caller is expected to drive UE Context
	// Release for victim out-of-band (e.g. NGAP UEContextRelease
	// Request with cause=preemption).
	if vv, _ := c.AdmitUE(); vv == VerdictAccept {
		if req.PreemptVulnerability {
			c.registerVulnerable(ueID, req.Priority)
		}
		return VerdictAccept, victim, nil
	}
	return VerdictReject, 0, ErrCellFull
}

// ReleaseUE drops a UE's reservation.
func (c *Cell) ReleaseUE() {
	c.activeUEs.Add(-1)
}

// ReleaseUEByID drops a UE reservation + removes any preemption
// registry entry for that UE. Use this when the caller knows the
// UE ID (URLLC bookkeeping path).
func (c *Cell) ReleaseUEByID(ueID uint32) {
	c.activeUEs.Add(-1)
	c.preemptMu.Lock()
	for i, v := range c.preemptVictims {
		if v.UEID == ueID {
			c.preemptVictims = append(c.preemptVictims[:i], c.preemptVictims[i+1:]...)
			break
		}
	}
	c.preemptMu.Unlock()
}

func (c *Cell) registerVulnerable(ueID uint32, priority uint8) {
	c.preemptMu.Lock()
	c.preemptVictims = append(c.preemptVictims, arpVictim{UEID: ueID, Priority: priority})
	c.preemptMu.Unlock()
}

// evictLowerPriorityVictim returns a UE ID whose ARP priority is
// strictly lower (numerically higher) than incomingPrio and was
// registered as preempt-vulnerable. The picked victim is removed
// from the registry (caller must release the UE via ReleaseUEByID
// after issuing the release procedure).
func (c *Cell) evictLowerPriorityVictim(incomingPrio uint8) (uint32, bool) {
	if incomingPrio == 0 {
		return 0, false
	}
	c.preemptMu.Lock()
	defer c.preemptMu.Unlock()
	worstIdx := -1
	for i, v := range c.preemptVictims {
		if v.Priority > incomingPrio &&
			(worstIdx == -1 || v.Priority > c.preemptVictims[worstIdx].Priority) {
			worstIdx = i
		}
	}
	if worstIdx == -1 {
		return 0, false
	}
	v := c.preemptVictims[worstIdx]
	c.preemptVictims = append(c.preemptVictims[:worstIdx], c.preemptVictims[worstIdx+1:]...)
	// Decrement activeUEs to free the slot for the preempting UE.
	c.activeUEs.Add(-1)
	return v.UEID, true
}

// ActiveUEs returns the current count.
func (c *Cell) ActiveUEs() int32 { return c.activeUEs.Load() }

// AdmitDRB accounts for a new DRB's notional PRB footprint and
// increments the in-use counter.
//
// prbEstimate is the expected slot-average PRB demand for the DRB
// derived from the 5QI's guaranteed-bit-rate (GBR) requirement. Non-
// GBR flows pass 0 and are always admitted subject to drbBudget.
func (c *Cell) AdmitDRB(prbEstimate int) (Verdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.drbInUse >= c.drbBudget {
		return VerdictReject, ErrCellFull
	}
	if c.prbEstimate+prbEstimate > c.prbCeiling {
		return VerdictReject, ErrCellFull
	}
	c.drbInUse++
	c.prbEstimate += prbEstimate
	return VerdictAccept, nil
}

// AdmitDRBForSlice combines the cell- and slice-level DRB admission.
// Returns RejectCause along with the verdict so callers can map to
// the F1AP/E1AP Cause IE.
func (c *Cell) AdmitDRBForSlice(slice SliceKey, prbEstimate int) (Verdict, RejectCause, error) {
	if err := slice.Validate(); err != nil {
		return VerdictReject, RejectSliceQuota, err
	}
	if v := c.slices.AdmitSliceDRB(slice, prbEstimate); v == VerdictReject {
		return VerdictReject, RejectSliceQuota, ErrSliceQuota
	}
	v, err := c.AdmitDRB(prbEstimate)
	if v == VerdictAccept {
		return VerdictAccept, RejectNone, nil
	}
	// Roll back slice reservation since cell rejected.
	c.slices.ReleaseSliceDRB(slice, prbEstimate)
	// Decide which dimension blew up.
	c.mu.RLock()
	cause := RejectDRBBudget
	if c.prbEstimate+prbEstimate > c.prbCeiling {
		cause = RejectPRBCeiling
	}
	c.mu.RUnlock()
	return VerdictReject, cause, err
}

// AdmitQoS gates a UE / DRB on 5QI priority. Priority semantics
// follow TS 23.501 §5.7.2 — lower numeric value == higher priority,
// so qosMinPriority caps the *worst* (highest-numbered) priority the
// cell will accept.
func (c *Cell) AdmitQoS(qos5QIPriority uint8) (Verdict, RejectCause, error) {
	gate := uint8(c.qosMinPriority.Load())
	if gate == 0 {
		return VerdictAccept, RejectNone, nil
	}
	if qos5QIPriority > gate {
		return VerdictReject, RejectQoSPriority, ErrQoSDenied
	}
	return VerdictAccept, RejectNone, nil
}

// ReleaseDRB reverses an earlier AdmitDRB. prbEstimate must match the
// value passed to AdmitDRB.
func (c *Cell) ReleaseDRB(prbEstimate int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.drbInUse > 0 {
		c.drbInUse--
	}
	c.prbEstimate -= prbEstimate
	if c.prbEstimate < 0 {
		c.prbEstimate = 0
	}
}

// Snapshot returns an atomic snapshot of the cell's load state.
type Snapshot struct {
	ActiveUEs   int32
	DRBInUse    int
	DRBBudget   int
	PRBEstimate int
	PRBCeiling  int
	PRBMeasured int32
	Slices      []SliceSnapshot
}

// ReconfigurePRBCeiling adjusts only the PRB ceiling — the narrow
// surface RC's Style-2 SliceLevelPRBQuota wants to mutate. Use
// Reconfigure() for the full update path.
func (c *Cell) ReconfigurePRBCeiling(prbCeiling int) {
	c.mu.Lock()
	if prbCeiling > 0 {
		c.prbCeiling = prbCeiling
	}
	c.mu.Unlock()
}

func (c *Cell) Snapshot() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return Snapshot{
		ActiveUEs:   c.activeUEs.Load(),
		DRBInUse:    c.drbInUse,
		DRBBudget:   c.drbBudget,
		PRBEstimate: c.prbEstimate,
		PRBCeiling:  c.prbCeiling,
		PRBMeasured: c.prbMeasured.Load(),
		Slices:      c.slices.SnapshotSlices(),
	}
}
