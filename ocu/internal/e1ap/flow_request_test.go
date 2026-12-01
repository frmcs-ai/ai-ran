// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import "testing"

func TestSystemBearerSetupPreservesNegotiatedIdentities(t *testing.T) {
	flows := []FlowConfig{{
		PDUSessionID: 10, PDUSessionType: 0, SliceSST: 1,
		IntegrityProtection: 2, ConfidentialityProtection: 2,
		NGULAddr: []byte{10, 0, 0, 9}, NGULTEID: 0x11223344,
		QFI: 9, FiveQI: 9, RLCMode: "AM", ARPPriority: 8,
	}}
	system, err := buildSystemBCSetupRequest(BearerSetup{Flows: flows, PDCPSNSizeUL: 18, PDCPSNSizeDL: 18, DiscardTimerMS: 100, TReorderingMS: 100, SDAPHeaderUL: true, SDAPHeaderDL: true})
	if err != nil {
		t.Fatal(err)
	}
	wire, err := system.MarshalAPER()
	if err != nil {
		t.Fatalf("marshal System-BearerContextSetupRequest: %v", err)
	}
	var decoded = *system
	decoded.NGRANBearerContextSetupRequest = nil
	if err := decoded.UnmarshalAPER(wire); err != nil {
		t.Fatalf("unmarshal System-BearerContextSetupRequest: %v", err)
	}
	setup, err := parseSystemBCSetupRequest(&decoded)
	if err != nil {
		t.Fatal(err)
	}
	if len(setup.DRBs) != 1 {
		t.Fatalf("DRBs=%d, want 1", len(setup.DRBs))
	}
	drb := setup.DRBs[0]
	if drb.PDUSessionID != 10 || drb.DRBID != 1 || len(drb.QFIs) != 1 || drb.QFIs[0] != 9 ||
		drb.NGULTEID != 0x11223344 || string(drb.NGULAddr) != string([]byte{10, 0, 0, 9}) {
		t.Fatalf("identity changed across E1 APER: %+v", drb)
	}
}
