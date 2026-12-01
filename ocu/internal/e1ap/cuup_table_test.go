// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func TestCUUPTableLifecycle(t *testing.T) {
	tbl := newCUUPTable()
	if tbl.Count() != 0 {
		t.Fatal("fresh table not empty")
	}
	tbl.Register(&CUUP{Assoc: 10, ID: 1, Name: "cuup-a"})
	tbl.Register(&CUUP{Assoc: 20, ID: 2, Name: "cuup-b"})
	if tbl.Count() != 2 {
		t.Fatalf("count=%d, want 2", tbl.Count())
	}
	if c := tbl.Get(10); c == nil || c.ID != 1 {
		t.Errorf("Get(10)=%+v", c)
	}
	if c := tbl.FindByID(2); c == nil || c.Assoc != 20 {
		t.Errorf("FindByID(2)=%+v", c)
	}
	if _, ok := tbl.Sole(); ok {
		t.Error("Sole should be false with 2 CU-UPs")
	}
	if c := tbl.Drop(10); c == nil || c.ID != 1 {
		t.Errorf("Drop(10)=%+v", c)
	}
	if c, ok := tbl.Sole(); !ok || c.ID != 2 {
		t.Errorf("Sole after drop=%+v ok=%v", c, ok)
	}
	if tbl.Drop(999) != nil {
		t.Error("Drop of unknown assoc should return nil")
	}
}

func TestBearerRemoveByCUUP(t *testing.T) {
	tbl := newBearerTable()
	// Two bearers on CU-UP assoc 10, one on assoc 20.
	tbl.Insert(&BearerContext{CUCPUEID: 1, CUUP: 10})
	tbl.Insert(&BearerContext{CUCPUEID: 2, CUUP: 10})
	tbl.Insert(&BearerContext{CUCPUEID: 3, CUUP: 20})

	dropped := tbl.RemoveByCUUP(10)
	if len(dropped) != 2 {
		t.Fatalf("dropped %d bearers, want 2", len(dropped))
	}
	if tbl.Get(1) != nil || tbl.Get(2) != nil {
		t.Error("CU-UP 10 bearers should be gone")
	}
	if tbl.Get(3) == nil {
		t.Error("CU-UP 20 bearer must survive")
	}
}

func TestBearerSetCUUP(t *testing.T) {
	tbl := newBearerTable()
	tbl.Insert(&BearerContext{CUCPUEID: 5})
	tbl.SetCUUP(5, sctp.AssocID(42))
	if c := tbl.Get(5); c == nil || c.CUUP != 42 {
		t.Errorf("SetCUUP not applied: %+v", c)
	}
}

func TestPickSetupTarget(t *testing.T) {
	m := &Manager{cfg: Config{Role: RoleCUCP}, cuups: newCUUPTable()}

	// No CU-UP, no active assoc → error.
	if _, err := m.pickSetupTarget(0); err == nil {
		t.Error("expected error with no CU-UP available")
	}

	// Sole CU-UP auto-selected.
	m.cuups.Register(&CUUP{Assoc: 11, ID: 1})
	if a, err := m.pickSetupTarget(0); err != nil || a != 11 {
		t.Errorf("sole target = %d err=%v, want 11", a, err)
	}

	// Two CU-UPs → auto is ambiguous, explicit id required.
	m.cuups.Register(&CUUP{Assoc: 22, ID: 2})
	if _, err := m.pickSetupTarget(0); err == nil {
		t.Error("expected ambiguity error with 2 CU-UPs")
	}
	if a, err := m.pickSetupTarget(2); err != nil || a != 22 {
		t.Errorf("explicit target = %d err=%v, want 22", a, err)
	}
	if _, err := m.pickSetupTarget(99); err == nil {
		t.Error("unknown cuupID should error")
	}
}

func TestPickSetupTargetClientRole(t *testing.T) {
	m := &Manager{cfg: Config{Role: RoleCUUP}, cuups: newCUUPTable()}
	if a, err := m.pickSetupTarget(0); err != nil || a != 0 {
		t.Errorf("client role should return (0,nil), got (%d,%v)", a, err)
	}
}
