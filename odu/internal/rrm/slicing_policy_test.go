// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import "testing"

func TestSetSlicePRBRatioUsesConfiguredCellCeiling(t *testing.T) {
	cell := NewCell(32, 64, 106)
	key := SliceKey{SST: 1, SDPresent: true, SD: 0x010203}
	cell.Slices().SetSliceBudget(key, SliceBudget{
		MaxUEs: LimitedSliceLimit(8), DRBBudget: LimitedSliceLimit(12), PRBCeiling: LimitedSliceLimit(7),
	})

	if err := cell.SetSlicePRBRatio(key.SST, key.SD, 50); err != nil {
		t.Fatalf("SetSlicePRBRatio: %v", err)
	}
	got, ok := cell.Slices().SliceBudget(key)
	if !ok || got.PRBCeiling.Value != 53 {
		t.Fatalf("PRB ceiling=%+v, want 53 from configured 106 PRBs", got.PRBCeiling)
	}
	if got.MaxUEs.Value != 8 || got.DRBBudget.Value != 12 {
		t.Fatalf("unrelated slice limits changed: %+v", got)
	}
}

func TestSetSlicePRBRatioRejectsMissingOrInvalidPolicy(t *testing.T) {
	cell := NewCell(32, 64, 106)
	for _, ratio := range []uint8{0, 101} {
		if err := cell.SetSlicePRBRatio(1, 1, ratio); err == nil {
			t.Fatalf("accepted ratio %d", ratio)
		}
	}
	if err := cell.SetSlicePRBRatio(0, 1, 50); err == nil {
		t.Fatal("accepted missing SST")
	}
}
