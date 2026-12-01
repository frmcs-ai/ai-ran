// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package sliceadm is the CU-CP-side per-slice admission table.
//
// Mirrors the DU's odu/internal/rrm.SliceTable shape but tracks
// what the CU naturally sees: per-S-NSSAI UE counts, bearer
// counts, and flow counts derived from NGAP PDU Session Resource
// Setup. The orchestrator calls AdmitUE / AdmitFlows on PDU
// session setup and ReleaseUE on bearer FSM release.
//
// Spec reference: TS 23.501 §5.15.2 (S-NSSAI) + TS 38.300 §16.2
// (admission control).
package sliceadm

import (
	"sync"
	"sync/atomic"

	"github.com/mmt/mmt-studio-gnb/libs/slice"
)

// Verdict mirrors the rrm verdict shape so callers can swap APIs
// without translating.
type Verdict int

const (
	VerdictAccept Verdict = iota
	VerdictReject
)

// Cause categorises a rejection so upstream protocol layers can
// translate to NGAP / F1AP Cause IEs.
type Cause int

const (
	CauseNone Cause = iota
	CauseSliceMaxUEs
	CauseSliceMaxBearers
	CauseSliceMaxFlows
	CauseSliceNotConfigured
	CauseSliceMaxGBR
	CauseSliceMaxPRBs
)

// state is the per-slice running counts.
type state struct {
	ues      atomic.Int32
	bearers  atomic.Int32
	flows    atomic.Int32
	prbsUsed atomic.Int32
	gbrDL    atomic.Int64 // aggregate admitted GBR DL, kbit/s
	gbrUL    atomic.Int64 // aggregate admitted GBR UL, kbit/s
}

// BudgetPolicy makes every unbounded dimension explicit. A zero limit is a
// real zero-capacity ceiling; it never means unlimited.
type BudgetPolicy struct {
	Limits           slice.Budget
	UnlimitedUEs     bool
	UnlimitedBearers bool
	UnlimitedFlows   bool
	UnlimitedPRBs    bool
	UnlimitedGBRDL   bool
	UnlimitedGBRUL   bool
}

// Table owns per-S-NSSAI budgets + running counts. Safe for
// concurrent use.
type Table struct {
	mu      sync.RWMutex
	budgets map[slice.Key]BudgetPolicy
	states  map[slice.Key]*state

	// rejectUnknownSlice is supplied explicitly at construction.
	rejectUnknownSlice bool
}

// NewTable returns an empty table with explicit unknown-slice policy.
func NewTable(rejectUnknownSlice bool) *Table {
	return &Table{
		budgets:            make(map[slice.Key]BudgetPolicy),
		states:             make(map[slice.Key]*state),
		rejectUnknownSlice: rejectUnknownSlice,
	}
}

// SetBudget installs / overrides the per-slice limit. Re-creates
// the running-counter slot lazily.
func (t *Table) SetBudget(k slice.Key, b BudgetPolicy) {
	t.mu.Lock()
	t.budgets[k] = b
	if _, ok := t.states[k]; !ok {
		t.states[k] = &state{}
	}
	t.mu.Unlock()
}

// Budget returns the configured budget policy. The zero value means no entry
// was found and must not be interpreted as an unlimited budget.
func (t *Table) Budget(k slice.Key) BudgetPolicy {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.budgets[k]
}

func (t *Table) ensureState(k slice.Key) *state {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.states[k]; ok {
		return s
	}
	s := &state{}
	t.states[k] = s
	return s
}

// AdmitUE admits one UE on the given slice. Returns
// (VerdictAccept, CauseNone) on success; (Reject, ...) when the
// per-slice MaxUEs is reached or the slice is unknown in strict
// mode.
func (t *Table) AdmitUE(k slice.Key) (Verdict, Cause) {
	t.mu.RLock()
	b, configured := t.budgets[k]
	strict := t.rejectUnknownSlice
	t.mu.RUnlock()
	if !configured && strict {
		return VerdictReject, CauseSliceNotConfigured
	}
	s := t.ensureState(k)
	if configured && !b.UnlimitedUEs {
		for {
			n := s.ues.Load()
			if n >= b.Limits.MaxUEs {
				return VerdictReject, CauseSliceMaxUEs
			}
			if s.ues.CompareAndSwap(n, n+1) {
				return VerdictAccept, CauseNone
			}
		}
	}
	s.ues.Add(1)
	return VerdictAccept, CauseNone
}

// ReleaseUE drops a UE's reservation.
func (t *Table) ReleaseUE(k slice.Key) {
	t.mu.RLock()
	s, ok := t.states[k]
	t.mu.RUnlock()
	if !ok {
		return
	}
	if cur := s.ues.Load(); cur > 0 {
		s.ues.Add(-1)
	}
}

// AdmitBearers admits N bearers on the slice atomically (per-call,
// not per-N). Returns Reject if the slice's MaxBearers would be
// exceeded.
func (t *Table) AdmitBearers(k slice.Key, n int32) (Verdict, Cause) {
	if n <= 0 {
		return VerdictAccept, CauseNone
	}
	t.mu.RLock()
	b, configured := t.budgets[k]
	strict := t.rejectUnknownSlice
	t.mu.RUnlock()
	if !configured {
		if strict {
			return VerdictReject, CauseSliceNotConfigured
		}
		return VerdictAccept, CauseNone
	}
	s := t.ensureState(k)
	if !b.UnlimitedBearers {
		for {
			cur := s.bearers.Load()
			if cur+n > b.Limits.MaxBearers {
				return VerdictReject, CauseSliceMaxBearers
			}
			if s.bearers.CompareAndSwap(cur, cur+n) {
				return VerdictAccept, CauseNone
			}
		}
	}
	s.bearers.Add(n)
	return VerdictAccept, CauseNone
}

// ReleaseBearers undoes AdmitBearers.
func (t *Table) ReleaseBearers(k slice.Key, n int32) {
	if n <= 0 {
		return
	}
	t.mu.RLock()
	s, ok := t.states[k]
	t.mu.RUnlock()
	if !ok {
		return
	}
	for {
		cur := s.bearers.Load()
		if cur <= 0 {
			return
		}
		next := cur - n
		if next < 0 {
			next = 0
		}
		if s.bearers.CompareAndSwap(cur, next) {
			return
		}
	}
}

// AdmitFlows admits N flows on the slice. Per-flow accounting is
// monotonic + budgeted.
func (t *Table) AdmitFlows(k slice.Key, n int32) (Verdict, Cause) {
	if n <= 0 {
		return VerdictAccept, CauseNone
	}
	t.mu.RLock()
	b, configured := t.budgets[k]
	strict := t.rejectUnknownSlice
	t.mu.RUnlock()
	if !configured {
		if strict {
			return VerdictReject, CauseSliceNotConfigured
		}
		return VerdictAccept, CauseNone
	}
	s := t.ensureState(k)
	if !b.UnlimitedFlows {
		for {
			cur := s.flows.Load()
			if cur+n > b.Limits.MaxFlows {
				return VerdictReject, CauseSliceMaxFlows
			}
			if s.flows.CompareAndSwap(cur, cur+n) {
				return VerdictAccept, CauseNone
			}
		}
	}
	s.flows.Add(n)
	return VerdictAccept, CauseNone
}

// ReleaseFlows undoes AdmitFlows.
func (t *Table) ReleaseFlows(k slice.Key, n int32) {
	if n <= 0 {
		return
	}
	t.mu.RLock()
	s, ok := t.states[k]
	t.mu.RUnlock()
	if !ok {
		return
	}
	for {
		cur := s.flows.Load()
		if cur <= 0 {
			return
		}
		next := cur - n
		if next < 0 {
			next = 0
		}
		if s.flows.CompareAndSwap(cur, next) {
			return
		}
	}
}

// admitInt64 CAS-adds `n` to `ctr` if it keeps `ctr <= max`.
func admitInt64(ctr *atomic.Int64, n, max int64) bool {
	if n <= 0 {
		return true
	}
	for {
		cur := ctr.Load()
		if cur+n > max {
			return false
		}
		if ctr.CompareAndSwap(cur, cur+n) {
			return true
		}
	}
}

func releaseInt64(ctr *atomic.Int64, n int64) {
	if n <= 0 {
		return
	}
	for {
		cur := ctr.Load()
		if cur <= 0 {
			return
		}
		next := cur - n
		if next < 0 {
			next = 0
		}
		if ctr.CompareAndSwap(cur, next) {
			return
		}
	}
}

// AdmitGBR reserves aggregate guaranteed bit-rate on the slice in both
// directions (kbit/s), enforcing the slice's MaxGBRDLKbps / MaxGBRULKbps
// (TS 23.501 §5.7.2). Both directions are reserved together: if the UL
// reservation fails, the DL reservation is rolled back so the call is
// all-or-nothing. Unconfigured slices follow the constructor policy.
func (t *Table) AdmitGBR(k slice.Key, dlKbps, ulKbps int64) (Verdict, Cause) {
	if dlKbps <= 0 && ulKbps <= 0 {
		return VerdictAccept, CauseNone
	}
	t.mu.RLock()
	b, configured := t.budgets[k]
	strict := t.rejectUnknownSlice
	t.mu.RUnlock()
	if !configured {
		if strict {
			return VerdictReject, CauseSliceNotConfigured
		}
		return VerdictAccept, CauseNone
	}
	s := t.ensureState(k)
	if b.UnlimitedGBRDL {
		s.gbrDL.Add(dlKbps)
	} else if !admitInt64(&s.gbrDL, dlKbps, b.Limits.MaxGBRDLKbps) {
		return VerdictReject, CauseSliceMaxGBR
	}
	if b.UnlimitedGBRUL {
		s.gbrUL.Add(ulKbps)
	} else if !admitInt64(&s.gbrUL, ulKbps, b.Limits.MaxGBRULKbps) {
		releaseInt64(&s.gbrDL, dlKbps) // roll back DL
		return VerdictReject, CauseSliceMaxGBR
	}
	return VerdictAccept, CauseNone
}

// ReleaseGBR frees a prior AdmitGBR reservation.
func (t *Table) ReleaseGBR(k slice.Key, dlKbps, ulKbps int64) {
	t.mu.RLock()
	s, ok := t.states[k]
	t.mu.RUnlock()
	if !ok {
		return
	}
	releaseInt64(&s.gbrDL, dlKbps)
	releaseInt64(&s.gbrUL, ulKbps)
}

// AdmitPRBs reserves N air-interface PRBs against the slice's MaxPRBs
// (TS 38.300 §16.2). The CU tracks the CU-view reservation the DU
// mirrors; unconfigured slices follow the constructor policy.
func (t *Table) AdmitPRBs(k slice.Key, n int32) (Verdict, Cause) {
	if n <= 0 {
		return VerdictAccept, CauseNone
	}
	t.mu.RLock()
	b, configured := t.budgets[k]
	strict := t.rejectUnknownSlice
	t.mu.RUnlock()
	if !configured {
		if strict {
			return VerdictReject, CauseSliceNotConfigured
		}
		return VerdictAccept, CauseNone
	}
	s := t.ensureState(k)
	if !b.UnlimitedPRBs {
		for {
			cur := s.prbsUsed.Load()
			if cur+n > b.Limits.MaxPRBs {
				return VerdictReject, CauseSliceMaxPRBs
			}
			if s.prbsUsed.CompareAndSwap(cur, cur+n) {
				return VerdictAccept, CauseNone
			}
		}
	}
	s.prbsUsed.Add(n)
	return VerdictAccept, CauseNone
}

// ReleasePRBs frees a prior AdmitPRBs reservation.
func (t *Table) ReleasePRBs(k slice.Key, n int32) {
	if n <= 0 {
		return
	}
	t.mu.RLock()
	s, ok := t.states[k]
	t.mu.RUnlock()
	if !ok {
		return
	}
	for {
		cur := s.prbsUsed.Load()
		if cur <= 0 {
			return
		}
		next := cur - n
		if next < 0 {
			next = 0
		}
		if s.prbsUsed.CompareAndSwap(cur, next) {
			return
		}
	}
}

// Snapshot returns the running view of every configured slice plus any slice
// explicitly admitted by a permissive unknown-slice policy.
func (t *Table) Snapshot() []slice.Snapshot {
	t.mu.RLock()
	keys := make([]slice.Key, 0, len(t.budgets)+len(t.states))
	seen := make(map[slice.Key]struct{}, len(t.budgets)+len(t.states))
	for k := range t.budgets {
		if _, ok := seen[k]; !ok {
			keys = append(keys, k)
			seen[k] = struct{}{}
		}
	}
	for k := range t.states {
		if _, ok := seen[k]; !ok {
			keys = append(keys, k)
			seen[k] = struct{}{}
		}
	}
	t.mu.RUnlock()

	out := make([]slice.Snapshot, 0, len(keys))
	for _, k := range keys {
		t.mu.RLock()
		b := t.budgets[k]
		s := t.states[k]
		t.mu.RUnlock()
		snap := slice.Snapshot{Key: k, Budget: b.Limits}
		if s != nil {
			snap.UEs = s.ues.Load()
			snap.Bearers = s.bearers.Load()
			snap.Flows = s.flows.Load()
			snap.PRBsUsed = s.prbsUsed.Load()
			snap.GBRDLKbpsUsed = s.gbrDL.Load()
			snap.GBRULKbpsUsed = s.gbrUL.Load()
		}
		out = append(out, snap)
	}
	return out
}
