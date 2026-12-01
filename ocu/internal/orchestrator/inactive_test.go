// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"testing"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
)

// connectRRCUE drives a minimal on-air RRC Setup so the StandardLayer
// has a per-UE FSM + bookkeeping for cuue (needed by SuspendUE's
// RRCRelease encode).
func connectRRCUE(t *testing.T, l *rrc.StandardLayer, cuue uint32) {
	t.Helper()
	req := &rrcgen.RRCSetupRequest{RrcSetupRequest: rrcgen.RRCSetupRequestIEs{
		UeIdentity: rrcgen.InitialUEIdentity{
			Present:     rrcgen.InitialUEIdentityPresentRandomValue,
			RandomValue: &runtime.BitString{Bytes: []byte{1, 2, 3, 4, 0xF8}, BitLength: 39},
		},
		EstablishmentCause: rrcgen.EstablishmentCause_MoData,
		Spare:              runtime.BitString{Bytes: []byte{0}, BitLength: 1},
	}}
	raw, err := req.MarshalUPER()
	if err != nil {
		t.Fatalf("marshal RRCSetupRequest: %v", err)
	}
	if !l.HandleULMessage(cuue, 0, raw) {
		t.Fatal("HandleULMessage did not accept RRCSetupRequest")
	}
}

// TestOrch_SuspendUE_ThenDLDataTriggersPaging covers the Ph 59 loop:
// SuspendUE parks the UE in RRC_INACTIVE with an I-RNTI, the E1AP DL
// Data Notification (TS 37.483 §8.3.7) then fans out F1AP Paging
// (TS 38.473 §8.7) carrying that I-RNTI.
func TestOrch_SuspendUE_ThenDLDataTriggersPaging(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)
	rrcLayer := newRRCStub()
	o.SetRRC(rrcLayer)

	const ran, cuue, cucp = uint64(100), uint32(7), e1ap.UEID(9)
	o.mu.Lock()
	rec := o.byRAN[ran]
	rec.CUUEF1ID = f1ap.UEID(cuue)
	rec.CUCPUEE1ID = cucp
	rec.Sec = &SecurityContext{NCC: 0}
	o.mu.Unlock()
	connectRRCUE(t, rrcLayer, cuue)

	if err := o.SuspendUE(ran); err != nil {
		t.Fatalf("SuspendUE: %v", err)
	}
	o.mu.RLock()
	inactive, irnti := rec.Inactive, rec.FullIRNTI
	o.mu.RUnlock()
	if !inactive {
		t.Fatal("UE not marked INACTIVE after SuspendUE")
	}
	if irnti == 0 {
		t.Fatal("no I-RNTI allocated")
	}
	f1.mu.Lock()
	rel, dl := f1.releaseCmds, f1.dlRRCSends
	f1.mu.Unlock()
	if rel != 1 {
		t.Errorf("F1 UE Context Release commands: got %d, want 1", rel)
	}
	if dl < 1 {
		t.Errorf("DL RRC sends: got %d, want >=1 (RRCRelease)", dl)
	}

	var pagingBumps int
	o.SetCounters(Counters{RANPagingSent: func() { pagingBumps++ }})

	// CU-UP reports buffered DL data → RAN paging.
	o.OnDLDataNotification(uint64(cucp), 2)
	f1.mu.Lock()
	pages, pi := f1.pageCalls, f1.lastPagingID
	f1.mu.Unlock()
	if pages != 1 {
		t.Fatalf("PageAllDUs calls: got %d, want 1", pages)
	}
	if pi == nil || pi.RANUEPagingIdentity == nil {
		t.Fatal("paging identity missing RANUEPagingIdentity")
	}
	var got uint64
	for _, b := range pi.RANUEPagingIdentity.IRNTI.Bytes {
		got = got<<8 | uint64(b)
	}
	if got != irnti {
		t.Errorf("paged I-RNTI: got %010x, want %010x", got, irnti)
	}
	if pagingBumps != 1 {
		t.Errorf("RANPagingSent counter: got %d, want 1", pagingBumps)
	}

	// Resume clears the INACTIVE bookkeeping.
	o.onUEResumed(cuue)
	o.mu.RLock()
	inactive, irnti = rec.Inactive, rec.FullIRNTI
	o.mu.RUnlock()
	if inactive || irnti != 0 {
		t.Errorf("resume did not clear INACTIVE bookkeeping: inactive=%v irnti=%x", inactive, irnti)
	}
}

func TestOrch_SuspendUEWithoutSecurityFailsClosed(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(7)
	o.mu.Unlock()
	if err := o.SuspendUE(100); err == nil {
		t.Fatal("SuspendUE accepted a UE without an AS security context")
	}
}

// TestOrch_DLDataNotification_ConnectedUE_NoPaging pins that a DL
// Data Notification for a UE that is not INACTIVE does not page.
func TestOrch_DLDataNotification_ConnectedUE_NoPaging(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)
	const ran, cucp = uint64(100), e1ap.UEID(9)
	o.mu.Lock()
	o.byRAN[ran].CUCPUEE1ID = cucp
	o.mu.Unlock()

	o.OnDLDataNotification(uint64(cucp), 1)
	f1.mu.Lock()
	pages := f1.pageCalls
	f1.mu.Unlock()
	if pages != 0 {
		t.Errorf("PageAllDUs calls for CONNECTED UE: got %d, want 0", pages)
	}
}
