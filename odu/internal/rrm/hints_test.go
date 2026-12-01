// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import "testing"

const testQoSHintEntries = 3

func newHintTestCell() *Cell {
	c := &Cell{}
	c.configureQoSHintCapacity(testQoSHintEntries)
	c.maxUEs.Store(4)
	return c
}

// TestAdminLock covers the checked-in NRCellDU YANG administrativeState:
// LOCKED rejects new admissions and UNLOCKED restores them.
func TestAdminLock(t *testing.T) {
	c := newHintTestCell()
	if v, err := c.AdmitUE(); v != VerdictAccept || err != nil {
		t.Fatalf("baseline admit: %v %v", v, err)
	}
	c.SetAdminLocked(true)
	if !c.AdminLocked() {
		t.Fatal("lock not observed")
	}
	if v, err := c.AdmitUE(); v != VerdictReject || err != ErrCellLocked {
		t.Fatalf("locked admit: got %v %v, want reject/ErrCellLocked", v, err)
	}
	c.SetAdminLocked(false)
	if v, err := c.AdmitUE(); v != VerdictAccept || err != nil {
		t.Fatalf("unlocked admit: %v %v", v, err)
	}
}

// TestQoSHints covers the E2SM-RC Style-1 hint table: record,
// replace, lookup, bounded eviction.
func TestQoSHints(t *testing.T) {
	c := newHintTestCell()
	c.RecordQoSHint(1, 2, 7)
	if p, ok := c.QoSHintFor(1, 2); !ok || p != 7 {
		t.Fatalf("hint lookup: got %d %t", p, ok)
	}
	// Replace in place.
	c.RecordQoSHint(1, 2, 3)
	if p, _ := c.QoSHintFor(1, 2); p != 3 {
		t.Fatalf("hint replace: got %d, want 3", p)
	}
	if n := len(c.QoSHints()); n != 1 {
		t.Fatalf("hint count after replace: %d", n)
	}
	// Bounded: filling past the cap evicts the oldest.
	for i := 0; i < testQoSHintEntries+5; i++ {
		c.RecordQoSHint(uint32(100+i), 1, 1)
	}
	if n := len(c.QoSHints()); n != testQoSHintEntries {
		t.Fatalf("hint table size: got %d, want %d", n, testQoSHintEntries)
	}
	if _, ok := c.QoSHintFor(1, 2); ok {
		t.Error("oldest hint should have been evicted")
	}
}
