// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func TestDUTableTrackBindDrop(t *testing.T) {
	tbl := newDUTable()
	a := sctp.AssocID(1)
	tbl.Track(a)
	if d := tbl.Get(a); d == nil || d.Assoc != a {
		t.Fatalf("Track failed: %+v", d)
	}
	tbl.Bind(a, 42, "du-1", 4)
	d := tbl.Get(a)
	if d == nil || d.GNBDUID != 42 || d.GNBDUName != "du-1" || d.ServedCells != 4 || !d.Connected {
		t.Errorf("Bind failed: %+v", d)
	}
	if tbl.ByDUID(42) == nil {
		t.Errorf("ByDUID(42) returned nil")
	}
	tbl.Drop(a)
	if tbl.Get(a) != nil || tbl.ByDUID(42) != nil {
		t.Errorf("Drop didn't fully clean up")
	}
}

func TestUETableLifecycle(t *testing.T) {
	tbl := newUETable()
	cu := tbl.AllocateCUUEID()
	if cu == 0 {
		t.Fatal("AllocateCUUEID returned 0")
	}
	ctx := &UEContext{CUUE: cu, Assoc: sctp.AssocID(7), StreamID: 3, State: UECtxIdle}
	if !tbl.Insert(ctx) {
		t.Fatal("Insert failed")
	}
	if tbl.Get(cu) == nil {
		t.Errorf("Get returned nil after Insert")
	}
	if !tbl.BindDUID(cu, 99) {
		t.Errorf("BindDUID failed")
	}
	if got := tbl.ByDU(sctp.AssocID(7), 99); got == nil || got.CUUE != cu {
		t.Errorf("ByDU returned %+v", got)
	}
	tbl.Remove(cu)
	if tbl.Get(cu) != nil {
		t.Errorf("Get after Remove returned non-nil")
	}
	if tbl.Count() != 0 {
		t.Errorf("Count after Remove = %d, want 0", tbl.Count())
	}
}
