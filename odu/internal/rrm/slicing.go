// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import (
	"fmt"
	"sync"
	"sync/atomic"
)

// SliceKey identifies one S-NSSAI (TS 23.501 §5.15.2).
type SliceKey struct {
	SST       uint8  // Slice/Service Type
	SDPresent bool   // false means the S-NSSAI contains SST only
	SD        uint32 // Slice Differentiator (24-bit); 0 is valid when present
}

// Validate enforces the S-NSSAI representation without conflating an
// absent SD with the valid encoded value 0x000000. No invalid value is
// truncated into the 24-bit domain.
func (k SliceKey) Validate() error {
	if k.SST == 0 {
		return fmt.Errorf("rrm: slice SST must be non-zero")
	}
	// TS 23.003 V19.6.0 clause 28.4.2 reserves 0..127 for
	// standardized SSTs; local TS 23.501 V19.8.0 Table 5.15.2.2-1
	// defines 1..7. Values 8..127 therefore have no standardized meaning.
	if k.SST > 7 && k.SST < 128 {
		return fmt.Errorf("rrm: slice SST %d is undefined in the standardized range", k.SST)
	}
	if k.SD > 0xFFFFFF {
		return fmt.Errorf("rrm: slice SD %#x exceeds 24 bits", k.SD)
	}
	// 3GPP TS 23.003 V19.6.0, clause 28.4.2 reserves hexadecimal
	// FFFFFF to mean "no SD value associated with the SST". Internally an
	// absent SD is represented only by SDPresent=false; accepting FFFFFF as
	// a concrete differentiator would create a second encoding of absence.
	if k.SDPresent && k.SD == 0xFFFFFF {
		return fmt.Errorf("rrm: slice SD FFFFFF is reserved for no SD (TS 23.003 clause 28.4.2)")
	}
	if !k.SDPresent && k.SD != 0 {
		return fmt.Errorf("rrm: slice SD %#x has a value but is marked absent", k.SD)
	}
	return nil
}

// SetSlicePRBRatio applies an RC percentage to the configured cell PRB
// ceiling. The base capacity comes from SMO/local configuration; this
// method contains no bandwidth-specific reference-cell constant.
func (c *Cell) SetSlicePRBRatio(sst uint8, sd uint32, ratio uint8) error {
	if sst == 0 || sd >= 0xFFFFFF || ratio == 0 || ratio > 100 {
		return fmt.Errorf("rrm: invalid slice PRB policy sst=%d sd=%d ratio=%d", sst, sd, ratio)
	}
	c.mu.RLock()
	cellCeiling := c.prbCeiling
	c.mu.RUnlock()
	if cellCeiling <= 0 {
		return fmt.Errorf("rrm: configured cell PRB ceiling is unavailable")
	}
	ceiling := cellCeiling * int(ratio) / 100
	if ceiling < 1 {
		ceiling = 1
	}
	key := SliceKey{SST: sst, SDPresent: true, SD: sd}
	budget, ok := c.slices.SliceBudget(key)
	if !ok {
		return fmt.Errorf("rrm: slice %d/%06X has no configured admission budget", sst, sd)
	}
	budget.PRBCeiling = LimitedSliceLimit(ceiling)
	return c.slices.SetSliceBudget(key, budget)
}

// SliceLimitMode makes unlimited operation an explicit policy selection.
// Numeric zero never carries the overloaded meaning "unlimited".
type SliceLimitMode uint8

const (
	SliceLimitInvalid SliceLimitMode = iota
	SliceLimitLimited
	SliceLimitUnlimited
)

// SliceLimit is one independently configured admission dimension.
type SliceLimit struct {
	Mode  SliceLimitMode
	Value int64
}

func LimitedSliceLimit(value int) SliceLimit {
	return SliceLimit{Mode: SliceLimitLimited, Value: int64(value)}
}

func UnlimitedSliceLimit() SliceLimit { return SliceLimit{Mode: SliceLimitUnlimited} }

func (l SliceLimit) validate(name string) error {
	switch l.Mode {
	case SliceLimitLimited:
		if l.Value <= 0 {
			return fmt.Errorf("rrm: limited slice %s must be greater than zero", name)
		}
	case SliceLimitUnlimited:
		if l.Value != 0 {
			return fmt.Errorf("rrm: unlimited slice %s must not carry a numeric value", name)
		}
	default:
		return fmt.Errorf("rrm: slice %s mode must be explicitly limited or unlimited", name)
	}
	return nil
}

func (l SliceLimit) allows(used, requested int64) bool {
	return l.Mode == SliceLimitUnlimited || used+requested <= l.Value
}

// SliceBudget pins explicit per-slice admission limits independent of the
// global cell budget. Each dimension must select limited or unlimited.
type SliceBudget struct {
	MaxUEs     SliceLimit
	DRBBudget  SliceLimit
	PRBCeiling SliceLimit
}

func (b SliceBudget) validate() error {
	if err := b.MaxUEs.validate("max UEs"); err != nil {
		return err
	}
	if err := b.DRBBudget.validate("DRB budget"); err != nil {
		return err
	}
	return b.PRBCeiling.validate("PRB ceiling")
}

// UnknownSlicePolicy defines admission for an S-NSSAI not registered in the
// per-slice budget map. The zero value is intentionally invalid.
type UnknownSlicePolicy uint8

const (
	UnknownSliceInvalid UnknownSlicePolicy = iota
	UnknownSliceReject
	UnknownSliceUseDefault
)

type SliceAdmissionPolicy struct {
	Unknown       UnknownSlicePolicy
	DefaultBudget *SliceBudget
	Budgets       map[SliceKey]SliceBudget
}

// SliceState is the per-slice running counts.
type SliceState struct {
	activeUEs atomic.Int32

	mu          sync.RWMutex
	drbInUse    int
	prbEstimate int
}

// SliceTable holds per-S-NSSAI budgets and state. Embedded in Cell.
type SliceTable struct {
	mu            sync.RWMutex
	unknownPolicy UnknownSlicePolicy
	defaultBudget *SliceBudget
	budgets       map[SliceKey]SliceBudget
	state         map[SliceKey]*SliceState
}

func newSliceTable() *SliceTable {
	return &SliceTable{
		budgets: make(map[SliceKey]SliceBudget),
		state:   make(map[SliceKey]*SliceState),
	}
}

// ConfigurePolicy atomically installs the startup/local-or-SMO-owned slice
// admission policy. Missing or ambiguous policy fails closed.
func (t *SliceTable) ConfigurePolicy(p SliceAdmissionPolicy) error {
	if p.Unknown != UnknownSliceReject && p.Unknown != UnknownSliceUseDefault {
		return fmt.Errorf("rrm: unknown-slice policy must be explicitly reject or use-default")
	}
	if p.Unknown == UnknownSliceUseDefault {
		if p.DefaultBudget == nil {
			return fmt.Errorf("rrm: use-default unknown-slice policy requires a default budget")
		}
		if err := p.DefaultBudget.validate(); err != nil {
			return fmt.Errorf("rrm: default slice budget: %w", err)
		}
	} else if p.DefaultBudget != nil {
		return fmt.Errorf("rrm: default slice budget is only valid with use-default policy")
	}
	budgets := make(map[SliceKey]SliceBudget, len(p.Budgets))
	states := make(map[SliceKey]*SliceState, len(p.Budgets))
	for k, b := range p.Budgets {
		if err := k.Validate(); err != nil {
			return err
		}
		if err := b.validate(); err != nil {
			return fmt.Errorf("rrm: slice %d/%06X: %w", k.SST, k.SD, err)
		}
		budgets[k] = b
		states[k] = &SliceState{}
	}
	t.mu.Lock()
	t.unknownPolicy = p.Unknown
	t.defaultBudget = p.DefaultBudget
	t.budgets = budgets
	t.state = states
	t.mu.Unlock()
	return nil
}

// SetSliceBudget installs or overrides a fully explicit per-slice limit.
func (t *SliceTable) SetSliceBudget(k SliceKey, b SliceBudget) error {
	if err := k.Validate(); err != nil {
		return err
	}
	if err := b.validate(); err != nil {
		return err
	}
	t.mu.Lock()
	t.budgets[k] = b
	if _, ok := t.state[k]; !ok {
		t.state[k] = &SliceState{}
	}
	t.mu.Unlock()
	return nil
}

// SliceBudget resolves an explicit registered budget or the explicitly
// configured default. The boolean is false when unknown slices are rejected.
func (t *SliceTable) SliceBudget(k SliceKey) (SliceBudget, bool) {
	if k.Validate() != nil {
		return SliceBudget{}, false
	}
	t.mu.RLock()
	defer t.mu.RUnlock()
	if b, ok := t.budgets[k]; ok {
		return b, true
	}
	if t.unknownPolicy == UnknownSliceUseDefault && t.defaultBudget != nil {
		return *t.defaultBudget, true
	}
	return SliceBudget{}, false
}

func (t *SliceTable) ensureState(k SliceKey) *SliceState {
	t.mu.Lock()
	defer t.mu.Unlock()
	if s, ok := t.state[k]; ok {
		return s
	}
	s := &SliceState{}
	t.state[k] = s
	return s
}

// AdmitSliceUE applies the configured budget. Unknown slices are either
// rejected or use an explicit default budget; omission never means admit.
func (t *SliceTable) AdmitSliceUE(k SliceKey) Verdict {
	if k.Validate() != nil {
		return VerdictReject
	}
	b, ok := t.SliceBudget(k)
	if !ok {
		return VerdictReject
	}
	s := t.ensureState(k)
	for {
		n := s.activeUEs.Load()
		if !b.MaxUEs.allows(int64(n), 1) {
			return VerdictReject
		}
		if s.activeUEs.CompareAndSwap(n, n+1) {
			return VerdictAccept
		}
	}
}

// ReleaseSliceUE undoes an earlier AdmitSliceUE.
func (t *SliceTable) ReleaseSliceUE(k SliceKey) {
	if k.Validate() != nil {
		return
	}
	t.mu.RLock()
	s, ok := t.state[k]
	t.mu.RUnlock()
	if ok {
		s.activeUEs.Add(-1)
	}
}

// AdmitSliceDRB applies per-slice DRB budget + PRB ceiling.
func (t *SliceTable) AdmitSliceDRB(k SliceKey, prbEstimate int) Verdict {
	if k.Validate() != nil {
		return VerdictReject
	}
	b, ok := t.SliceBudget(k)
	if !ok {
		return VerdictReject
	}
	if prbEstimate < 0 {
		return VerdictReject
	}
	s := t.ensureState(k)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !b.DRBBudget.allows(int64(s.drbInUse), 1) {
		return VerdictReject
	}
	if !b.PRBCeiling.allows(int64(s.prbEstimate), int64(prbEstimate)) {
		return VerdictReject
	}
	s.drbInUse++
	s.prbEstimate += prbEstimate
	return VerdictAccept
}

// ReleaseSliceDRB undoes an earlier AdmitSliceDRB.
func (t *SliceTable) ReleaseSliceDRB(k SliceKey, prbEstimate int) {
	if k.Validate() != nil {
		return
	}
	t.mu.RLock()
	s, ok := t.state[k]
	t.mu.RUnlock()
	if !ok {
		return
	}
	s.mu.Lock()
	if s.drbInUse > 0 {
		s.drbInUse--
	}
	s.prbEstimate -= prbEstimate
	if s.prbEstimate < 0 {
		s.prbEstimate = 0
	}
	s.mu.Unlock()
}

// SliceSnapshot is the read-only view PM/webservice consumes.
type SliceSnapshot struct {
	Slice       SliceKey
	Budget      SliceBudget
	ActiveUEs   int32
	DRBInUse    int
	PRBEstimate int
}

// SnapshotSlices returns a snapshot of every configured slice.
func (t *SliceTable) SnapshotSlices() []SliceSnapshot {
	t.mu.RLock()
	out := make([]SliceSnapshot, 0, len(t.budgets))
	keys := make([]SliceKey, 0, len(t.budgets))
	for k := range t.budgets {
		keys = append(keys, k)
	}
	t.mu.RUnlock()
	for _, k := range keys {
		t.mu.RLock()
		b := t.budgets[k]
		s := t.state[k]
		t.mu.RUnlock()
		var snap SliceSnapshot
		snap.Slice = k
		snap.Budget = b
		if s != nil {
			snap.ActiveUEs = s.activeUEs.Load()
			s.mu.RLock()
			snap.DRBInUse = s.drbInUse
			snap.PRBEstimate = s.prbEstimate
			s.mu.RUnlock()
		}
		out = append(out, snap)
	}
	return out
}
