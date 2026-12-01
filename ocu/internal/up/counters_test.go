// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

import (
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"testing"
)

func TestBearerHandler_UpdatesCounters(t *testing.T) {
	c := &Counters{}
	h := NewBearerHandler()
	h.Counters = c
	h.F1UAddr = []byte{127, 0, 0, 4}
	h.N3Addr = []byte{127, 0, 0, 4}
	h.N3PeerPort = 2152
	h.AllocTEIDFn = func(ue uint32, drb uint8) uint32 { return ue<<8 | uint32(drb+1) }
	h.BindRemoteTEIDFn = func(local, remote uint32, addr string, port uint16) error { return nil }
	h.ReleaseTEIDFn = func(uint32) error { return nil }
	configureBearerLifecycleStubs(h)
	setup := bearerSetupFixture(1)

	// Setup three bearers — active = 3, total = 3.
	for i := 0; i < 3; i++ {
		_, ok := h.OnBearerContextSetup(e1ap.UEID(uint32(i+1)), setup)
		if !ok {
			t.Fatalf("setup #%d failed", i)
		}
	}
	s := c.Snapshot()
	if got := s["BearersActive"]; got != 3 {
		t.Errorf("BearersActive=%d, want 3", got)
	}
	if got := s["BearersAddedTotal"]; got != 3 {
		t.Errorf("BearersAddedTotal=%d, want 3", got)
	}
	if got := s["BearersReleasedTotal"]; got != 0 {
		t.Errorf("BearersReleasedTotal=%d, want 0", got)
	}

	// Release the first two — active drops, total released = 2.
	h.OnBearerContextRelease(e1ap.UEID(1), e1ap.UEID(1))
	h.OnBearerContextRelease(e1ap.UEID(2), e1ap.UEID(2))
	s = c.Snapshot()
	if got := s["BearersActive"]; got != 1 {
		t.Errorf("BearersActive after release=%d, want 1", got)
	}
	if got := s["BearersReleasedTotal"]; got != 2 {
		t.Errorf("BearersReleasedTotal=%d, want 2", got)
	}
	if got := s["BearersAddedTotal"]; got != 3 {
		t.Errorf("BearersAddedTotal must not move on release: got %d, want 3", got)
	}
}

func TestSnapshot_MatchesKPMContract(t *testing.T) {
	// kpm.CounterSource is `Snapshot() map[string]uint64`. The
	// counters' return type must be assignable to that contract.
	var src interface {
		Snapshot() map[string]uint64
	} = (&Counters{})
	if src.Snapshot() == nil {
		t.Fatal("Snapshot returned nil")
	}
}
