// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pdcp

import "testing"

// TestRequestDuplication_Lifecycle: Request/Clear lifecycle for one UE.
func TestRequestDuplication_Lifecycle(t *testing.T) {
	const ue = 42
	RequestDuplication(ue, 1, true)
	RequestDuplication(ue, 2, true)
	if !dupActive(ue, 1) || !dupActive(ue, 2) {
		t.Fatal("expected both RBs to be active")
	}
	// Toggle one off.
	RequestDuplication(ue, 1, false)
	if dupActive(ue, 1) {
		t.Fatal("RB 1 should be inactive after toggle off")
	}
	if !dupActive(ue, 2) {
		t.Fatal("RB 2 should still be active")
	}
	// Clear sweeps all RBs for the UE.
	ClearDuplication(ue)
	if dupActive(ue, 2) {
		t.Fatal("ClearDuplication should remove every RB for the UE")
	}
}

// TestClearDuplication_ScopedToUE: clearing one UE doesn't touch others.
func TestClearDuplication_ScopedToUE(t *testing.T) {
	RequestDuplication(100, 1, true)
	RequestDuplication(200, 1, true)
	ClearDuplication(100)
	if dupActive(100, 1) {
		t.Fatal("UE 100 should be cleared")
	}
	if !dupActive(200, 1) {
		t.Fatal("UE 200 should still be active")
	}
	ClearDuplication(200)
}
