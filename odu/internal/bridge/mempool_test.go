// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import "testing"

// DP-3: the worked example in gnb_mempool_sizing.h — keep Go +
// C + doc in sync.
func TestDimensionMempoolWorkedExample(t *testing.T) {
	got := DimensionMempool(CellSizing{MaxUEs: 32, DRBBudget: 64, PRBCeiling: 273})
	want := MempoolBreakdown{
		RLCInflight: 4096,
		PDCPReorder: 4096,
		SchedRings:  4096,
		NFAPIRings:  8192,
		Margin:      2048,
		Total:       22528,
	}
	if got != want {
		t.Errorf("got=%+v want=%+v", got, want)
	}
}

// DP-3: byte budget lands in the expected envelope (~360 MB for the
// 22 528-mbuf worked example).
func TestMempoolByteBudgetRange(t *testing.T) {
	b := MempoolByteBudget(22528)
	if b < 300*1024*1024 || b > 512*1024*1024 {
		t.Errorf("budget=%d want 300..512 MB", b)
	}
}

// DP-3: the pool holds no per-UE stage. The scheduler keeps its HARQ
// images in the UE context, so MaxUEs does not move the breakdown;
// the DRB budget scales the RLC and PDCP stages and nothing else.
func TestDimensionMempoolScalesWithDRBs(t *testing.T) {
	a := DimensionMempool(CellSizing{MaxUEs: 16, DRBBudget: 32})
	b := DimensionMempool(CellSizing{MaxUEs: 64, DRBBudget: 32})
	if a != b {
		t.Errorf("MaxUEs moved the pool: a=%+v b=%+v", a, b)
	}
	c := DimensionMempool(CellSizing{MaxUEs: 16, DRBBudget: 64})
	if c.RLCInflight != 2*a.RLCInflight || c.PDCPReorder != 2*a.PDCPReorder {
		t.Errorf("DRB scaling: a=%+v c=%+v", a, c)
	}
	// Scheduler / nFAPI rings are fixed — they're per-cell, not per-UE.
	if a.SchedRings != c.SchedRings || a.NFAPIRings != c.NFAPIRings {
		t.Errorf("fixed rings drifted: a=%+v c=%+v", a, c)
	}
}

// DP-3: zero input produces the fixed-cost floor (scheduler +
// nFAPI rings + margin), never NaN / negative.
func TestDimensionMempoolZeroInput(t *testing.T) {
	got := DimensionMempool(CellSizing{})
	if got.Total == 0 {
		t.Error("zero cell sizing should still provision rings")
	}
	if got.RLCInflight != 0 || got.PDCPReorder != 0 {
		t.Errorf("per-UE stages should be zero: %+v", got)
	}
}
