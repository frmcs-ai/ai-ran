// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdap

// FlowMap is the QFI → DRB binding table of one SDAP entity
// direction (TS 37.324 §5.3 "QoS flow to DRB mapping").
//
// §5.2.1: "if there is no stored QoS flow to DRB mapping rule for
// the QoS flow [...] map the SDAP SDU to the default DRB". The
// default DRB is configured by RRC per PDU session (sdap-Config,
// TS 38.331 §6.3.2 defaultDRB) and is captured here so Resolve can
// apply the fallback uniformly.
//
// FlowMap is not goroutine-safe on its own; the owning Entity
// serializes access.
type FlowMap struct {
	byQFI      map[uint8]uint8
	defaultDRB uint8 // 0 = no default DRB configured
}

// NewFlowMap builds an empty table with the given default DRB
// (0 disables the §5.2.1 default-DRB fallback).
func NewFlowMap(defaultDRB uint8) *FlowMap {
	return &FlowMap{byQFI: make(map[uint8]uint8), defaultDRB: defaultDRB}
}

// SetDefaultDRB updates the default DRB (bearer modification may
// re-point it, TS 38.331 sdap-Config).
func (f *FlowMap) SetDefaultDRB(drbID uint8) { f.defaultDRB = drbID }

// DefaultDRB returns the configured default DRB (0 = none).
func (f *FlowMap) DefaultDRB() uint8 { return f.defaultDRB }

// Bind stores a mapping rule for qfi (§5.3.1 configured or §5.3.2
// reflective). Returns the DRB previously *in effect* for the flow
// — the stored rule if one existed, else the default DRB — and
// whether that differs from the new binding. The caller uses
// changed==true to drive end-marker emission (§5.3.1/§5.3.2: "if
// the stored QoS flow to DRB mapping rule is different from the
// [new] one [...] construct an end-marker control PDU").
func (f *FlowMap) Bind(qfi, drbID uint8) (prevDRB uint8, changed bool) {
	prev, had := f.byQFI[qfi]
	if !had {
		prev = f.defaultDRB
	}
	f.byQFI[qfi] = drbID
	return prev, prev != 0 && prev != drbID
}

// Release removes the mapping rule for qfi (§5.3.1: release of a
// QoS flow to DRB mapping rule). The flow falls back to the
// default DRB.
func (f *FlowMap) Release(qfi uint8) { delete(f.byQFI, qfi) }

// ReleaseDRB removes every rule pointing at drbID (§5.3.3 "DRB
// release": "remove all QoS flow to DRB mappings of the released
// DRB"). Returns the QFIs that were unmapped.
func (f *FlowMap) ReleaseDRB(drbID uint8) []uint8 {
	var freed []uint8
	for qfi, d := range f.byQFI {
		if d == drbID {
			delete(f.byQFI, qfi)
			freed = append(freed, qfi)
		}
	}
	return freed
}

// Lookup returns the stored rule only (no default fallback).
func (f *FlowMap) Lookup(qfi uint8) (drbID uint8, ok bool) {
	d, ok := f.byQFI[qfi]
	return d, ok
}

// Resolve returns the DRB in effect for qfi: the stored rule when
// present, else the default DRB per §5.2.1. ok is false when
// neither exists (no rule and no default DRB configured — the SDU
// cannot be mapped).
func (f *FlowMap) Resolve(qfi uint8) (drbID uint8, ok bool) {
	if d, has := f.byQFI[qfi]; has {
		return d, true
	}
	if f.defaultDRB != 0 {
		return f.defaultDRB, true
	}
	return 0, false
}

// Snapshot returns a copy of the stored rules — OAM/PM surface.
func (f *FlowMap) Snapshot() map[uint8]uint8 {
	out := make(map[uint8]uint8, len(f.byQFI))
	for k, v := range f.byQFI {
		out[k] = v
	}
	return out
}
