// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"testing"

	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
)

// TestOrch_ModifyFlowQoS_DrivesE1AndF1 covers the Ph 62 Style-2
// backend: the retarget updates the inventory and fans out to the
// CU-UP (E1 modification) and the DU (F1 modification).
func TestOrch_ModifyFlowQoS_DrivesE1AndF1(t *testing.T) {
	o, e1, f1, _ := newTestOrch(t)
	const ran = uint64(100)
	o.mu.Lock()
	rec := o.byRAN[ran]
	rec.CUCPUEE1ID = e1ap.UEID(9)
	rec.CUUEF1ID = f1ap.UEID(7)
	rec.Flows = []ngap.SessionFlowProfiles{{
		PDUSessionID: 5, SliceSST: slicepkg.SSTEMBB,
		Flows: []ngap.FlowProfile{{QFI: 1, Behavior: mustQoS(t, 9)}},
	}}
	o.mu.Unlock()

	// xnUEID convention: == CU UE F1AP ID.
	if err := o.ModifyFlowQoS(7, 1, 5); err != nil {
		t.Fatalf("ModifyFlowQoS: %v", err)
	}

	e1.mu.Lock()
	calls, upd := e1.qosModCalls, e1.lastQoSUpdate
	e1.mu.Unlock()
	if calls != 1 {
		t.Fatalf("E1 QoS modifications: got %d, want 1", calls)
	}
	if upd.PDUSessionID != 5 || upd.DRBID != 1 || upd.QFI != 1 || upd.FiveQI != 5 {
		t.Errorf("QoSFlowUpdate wrong: %+v", upd)
	}
	f1.mu.Lock()
	f1calls, flows := f1.modForFlowsCalls, f1.lastFlows
	f1.mu.Unlock()
	if f1calls != 1 {
		t.Fatalf("F1 modifications: got %d, want 1", f1calls)
	}
	if len(flows) != 1 || flows[0].FiveQI != 5 {
		t.Errorf("F1 flows not retargeted: %+v", flows)
	}
	o.mu.RLock()
	got5QI := rec.Flows[0].Flows[0].Behavior.FiveQI
	o.mu.RUnlock()
	if got5QI != 5 {
		t.Errorf("inventory 5QI: got %d, want 5", got5QI)
	}
}

// TestOrch_ModifyFlowQoS_UnknownFlowRejects pins that an unknown QFI
// is rejected and leaves E1/F1 untouched.
func TestOrch_ModifyFlowQoS_UnknownFlow_NoOp(t *testing.T) {
	o, e1, f1, _ := newTestOrch(t)
	o.mu.Lock()
	rec := o.byRAN[100]
	rec.CUCPUEE1ID = e1ap.UEID(9)
	rec.CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()

	if err := o.ModifyFlowQoS(7, 63, 5); err == nil {
		t.Fatal("ModifyFlowQoS accepted an unknown QFI")
	}

	e1.mu.Lock()
	calls := e1.qosModCalls
	e1.mu.Unlock()
	f1.mu.Lock()
	f1calls := f1.modForFlowsCalls
	f1.mu.Unlock()
	if calls != 0 || f1calls != 0 {
		t.Errorf("unknown flow should be a no-op: e1=%d f1=%d", calls, f1calls)
	}
}
