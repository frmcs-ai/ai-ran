// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sdap

import (
	"sort"
	"testing"
)

// ───── header codec (TS 37.324 §6.2/§6.3) ─────────────────────────

func TestDLHeaderRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		qfi      uint8
		rdi, rqi bool
	}{
		{0, false, false},
		{1, true, false},
		{9, false, true},
		{MaxQFI, true, true},
	} {
		b, err := EncodeDLHeader(tc.qfi, tc.rdi, tc.rqi)
		if err != nil {
			t.Fatalf("EncodeDLHeader(%+v): %v", tc, err)
		}
		qfi, rdi, rqi := DecodeDLHeader(b)
		if qfi != tc.qfi || rdi != tc.rdi || rqi != tc.rqi {
			t.Errorf("roundtrip %+v: got qfi=%d rdi=%v rqi=%v", tc, qfi, rdi, rqi)
		}
	}
}

func TestULHeaderDataAndEndMarker(t *testing.T) {
	b, err := EncodeULHeader(5)
	if err != nil {
		t.Fatalf("EncodeULHeader: %v", err)
	}
	if qfi, data := DecodeULHeader(b); qfi != 5 || !data {
		t.Errorf("UL data: qfi=%d data=%v", qfi, data)
	}
	em, err := EncodeEndMarker(5)
	if err != nil {
		t.Fatalf("EncodeEndMarker: %v", err)
	}
	if len(em) != HeaderLen {
		t.Fatalf("end-marker len=%d, §6.2.3 mandates header-only", len(em))
	}
	if qfi, data := DecodeULHeader(em[0]); qfi != 5 || data {
		t.Errorf("end-marker: qfi=%d data=%v", qfi, data)
	}
}

func TestHeaderQFIRangeEnforced(t *testing.T) {
	if _, err := EncodeDLHeader(MaxQFI+1, false, false); err == nil {
		t.Error("EncodeDLHeader: QFI 64 must be rejected (§6.3.4)")
	}
	if _, err := EncodeULHeader(MaxQFI + 1); err == nil {
		t.Error("EncodeULHeader: QFI 64 must be rejected")
	}
	if _, err := EncodeEndMarker(MaxQFI + 1); err == nil {
		t.Error("EncodeEndMarker: QFI 64 must be rejected")
	}
}

func TestULDecodeIgnoresRBit(t *testing.T) {
	// §6.3.5: receiver ignores R. Set it artificially on both formats.
	if qfi, data := DecodeULHeader(dcBit | 0x40 | 7); qfi != 7 || !data {
		t.Errorf("R-bit set data PDU: qfi=%d data=%v", qfi, data)
	}
	if qfi, data := DecodeULHeader(0x40 | 7); qfi != 7 || data {
		t.Errorf("R-bit set end-marker: qfi=%d data=%v", qfi, data)
	}
}

// ───── FlowMap (TS 37.324 §5.2.1/§5.3) ────────────────────────────

func TestFlowMapResolveDefaultFallback(t *testing.T) {
	f := NewFlowMap(4)
	// §5.2.1: no stored rule → default DRB.
	if drb, ok := f.Resolve(9); !ok || drb != 4 {
		t.Fatalf("Resolve without rule: drb=%d ok=%v", drb, ok)
	}
	f.Bind(9, 2)
	if drb, ok := f.Resolve(9); !ok || drb != 2 {
		t.Fatalf("Resolve with rule: drb=%d ok=%v", drb, ok)
	}
	// Lookup never falls back.
	if _, ok := f.Lookup(10); ok {
		t.Fatal("Lookup must not apply the default fallback")
	}
}

func TestFlowMapNoDefaultNoRule(t *testing.T) {
	f := NewFlowMap(0)
	if _, ok := f.Resolve(1); ok {
		t.Fatal("Resolve with no rule and no default must fail")
	}
}

func TestFlowMapBindChangeDrivesEndMarker(t *testing.T) {
	f := NewFlowMap(4)
	// First bind moves the flow off the default DRB → changed
	// (§5.3.2: SDU already flowed on the default; remap needs an
	// end-marker there).
	if prev, changed := f.Bind(9, 2); prev != 4 || !changed {
		t.Fatalf("first Bind: prev=%d changed=%v", prev, changed)
	}
	// Rebinding to the same DRB is a no-op.
	if _, changed := f.Bind(9, 2); changed {
		t.Fatal("same-DRB rebind must not signal change")
	}
	// Remap to another DRB reports the old one.
	if prev, changed := f.Bind(9, 3); prev != 2 || !changed {
		t.Fatalf("remap: prev=%d changed=%v", prev, changed)
	}
	// With no default and no prior rule there is nowhere to send an
	// end-marker → not a change.
	g := NewFlowMap(0)
	if prev, changed := g.Bind(1, 5); prev != 0 || changed {
		t.Fatalf("bind with no default: prev=%d changed=%v", prev, changed)
	}
}

func TestFlowMapReleaseAndReleaseDRB(t *testing.T) {
	f := NewFlowMap(4)
	f.Bind(1, 2)
	f.Bind(2, 2)
	f.Bind(3, 5)
	f.Release(3)
	if drb, ok := f.Resolve(3); !ok || drb != 4 {
		t.Fatalf("after Release: drb=%d ok=%v (want default fallback)", drb, ok)
	}
	freed := f.ReleaseDRB(2)
	sort.Slice(freed, func(i, j int) bool { return freed[i] < freed[j] })
	if len(freed) != 2 || freed[0] != 1 || freed[1] != 2 {
		t.Fatalf("ReleaseDRB freed=%v", freed)
	}
	if len(f.Snapshot()) != 0 {
		t.Fatalf("Snapshot=%v, want empty", f.Snapshot())
	}
}
