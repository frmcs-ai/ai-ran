// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import "testing"

func TestNGUETableLifecycle(t *testing.T) {
	tbl := newUETable()
	ran := tbl.AllocateRANID()
	if ran == 0 {
		t.Fatal("AllocateRANID returned 0")
	}
	if !tbl.Insert(&UEContext{ID: UEID{RAN: ran}, State: NGUEInitial}) {
		t.Fatal("Insert failed")
	}
	if tbl.GetByRAN(ran) == nil {
		t.Errorf("GetByRAN returned nil")
	}
	if !tbl.BindAMF(ran, 0xcafef00d) {
		t.Errorf("BindAMF failed")
	}
	if tbl.GetByAMF(0xcafef00d) == nil {
		t.Errorf("GetByAMF returned nil")
	}
	tbl.Remove(ran)
	if tbl.Count() != 0 {
		t.Errorf("Count after Remove = %d, want 0", tbl.Count())
	}
}
