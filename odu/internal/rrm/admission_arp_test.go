// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrm

import "testing"

// TestAdmitUEWithARP_NoPreemption_PassesThrough: when the cell is
// not full, AdmitUEWithARP should behave like AdmitUE.
func TestAdmitUEWithARP_NoPreemption_PassesThrough(t *testing.T) {
	c := NewCell(4, 100, 1000)
	v, victim, err := c.AdmitUEWithARP(1, ARPRequest{Priority: 5, PreemptVulnerability: true})
	if v != VerdictAccept || victim != 0 || err != nil {
		t.Fatalf("expected accept with no victim, got v=%v victim=%d err=%v", v, victim, err)
	}
	if c.ActiveUEs() != 1 {
		t.Fatalf("activeUEs=%d, want 1", c.ActiveUEs())
	}
}

// TestAdmitUEWithARP_PreemptsLowerPriority: cell at cap; URLLC
// request with ARP 1 + preempt-capability=true should evict an
// eMBB UE registered with ARP 8 + vulnerability=true.
func TestAdmitUEWithARP_PreemptsLowerPriority(t *testing.T) {
	c := NewCell(2, 100, 1000)
	// Fill the cell with two vulnerable eMBB UEs.
	for i, prio := range []uint8{8, 10} {
		v, _, err := c.AdmitUEWithARP(uint32(i+1), ARPRequest{Priority: prio, PreemptVulnerability: true})
		if v != VerdictAccept || err != nil {
			t.Fatalf("setup admit i=%d failed: %v", i, err)
		}
	}
	if c.ActiveUEs() != 2 {
		t.Fatalf("setup activeUEs=%d, want 2", c.ActiveUEs())
	}
	// URLLC arrival with ARP 1, preempt-capability.
	v, victim, err := c.AdmitUEWithARP(99, ARPRequest{Priority: 1, PreemptCapability: true})
	if v != VerdictAccept {
		t.Fatalf("URLLC should have preempted, got %v err=%v", v, err)
	}
	if victim != 2 { // ARP 10 is the worst, should be evicted first
		t.Fatalf("expected victim UE=2 (ARP 10), got %d", victim)
	}
	if c.ActiveUEs() != 2 {
		t.Fatalf("activeUEs after preemption=%d, want 2", c.ActiveUEs())
	}
}

// TestAdmitUEWithARP_RejectsWhenNoCapability: cell full + incoming
// has no preempt-capability → reject even if higher priority.
func TestAdmitUEWithARP_RejectsWhenNoCapability(t *testing.T) {
	c := NewCell(1, 100, 1000)
	v, _, err := c.AdmitUEWithARP(1, ARPRequest{Priority: 10, PreemptVulnerability: true})
	if v != VerdictAccept || err != nil {
		t.Fatalf("setup: %v", err)
	}
	v, victim, err := c.AdmitUEWithARP(2, ARPRequest{Priority: 1 /* preempt-capability: false */})
	if v != VerdictReject {
		t.Fatalf("expected reject when capability absent, got %v victim=%d", v, victim)
	}
	if err != ErrCellFull {
		t.Fatalf("expected ErrCellFull, got %v", err)
	}
}

// TestAdmitUEWithARP_NoEqualOrHigherPrio: cell full of high-prio
// non-vulnerable URLLC UEs; new request can't find a victim.
func TestAdmitUEWithARP_NoEqualOrHigherPrio(t *testing.T) {
	c := NewCell(2, 100, 1000)
	for i := uint32(1); i <= 2; i++ {
		c.AdmitUEWithARP(i, ARPRequest{Priority: 1, PreemptCapability: true /* not vulnerable */})
	}
	v, victim, _ := c.AdmitUEWithARP(99, ARPRequest{Priority: 2, PreemptCapability: true})
	if v != VerdictReject || victim != 0 {
		t.Fatalf("expected reject (no vulnerable victims), got v=%v victim=%d", v, victim)
	}
}
