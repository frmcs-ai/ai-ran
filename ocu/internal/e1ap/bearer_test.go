// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import "testing"

func TestBearerTableLifecycle(t *testing.T) {
	tbl := newBearerTable()
	cucp := tbl.AllocateCUCP()
	if cucp == 0 {
		t.Fatal("AllocateCUCP returned 0")
	}
	c := &BearerContext{CUCPUEID: cucp, State: BCSetupSent}
	if !tbl.Insert(c) {
		t.Fatal("Insert failed")
	}
	if tbl.Get(cucp) == nil {
		t.Errorf("Get after Insert returned nil")
	}
	if !tbl.BindCUUP(cucp, 0xdeadbeef) {
		t.Errorf("BindCUUP failed")
	}
	if tbl.Get(cucp).CUUPUEID != 0xdeadbeef {
		t.Errorf("CUUPUEID not bound")
	}
	tbl.Remove(cucp)
	if tbl.Get(cucp) != nil {
		t.Errorf("Get after Remove returned non-nil")
	}
}
