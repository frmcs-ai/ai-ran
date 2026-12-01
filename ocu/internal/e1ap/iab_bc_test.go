// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"testing"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

func TestHandleIABUPTNLAddressUpdate_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdIABUPTNLAddressUpdate),
		&e1apgen.IABUPTNLAddressUpdate{})
	if err := newTestMgr().HandleIABUPTNLAddressUpdate(0, body); err == nil {
		t.Fatal("handler silently succeeded without an initialized CU-UP transport")
	}
}

func TestHandleIABPSKNotification_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdIABPSKNotification),
		&e1apgen.IABPSKNotification{})
	if err := newTestMgr().HandleIABPSKNotification(0, body); err != nil {
		t.Errorf("HandleIABPSKNotification: %v", err)
	}
}

func TestHandleBCBearerContextSetupRequest_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdBCBearerContextSetup),
		&e1apgen.BCBearerContextSetupRequest{})
	if err := newTestMgr().HandleBCBearerContextSetupRequest(0, body); err == nil {
		t.Fatal("handler silently succeeded without an initialized CU-UP transport")
	}
}

func TestHandleBCBearerContextModificationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdBCBearerContextModification),
		&e1apgen.BCBearerContextModificationRequest{})
	if err := newTestMgr().HandleBCBearerContextModificationRequest(0, body); err == nil {
		t.Fatal("handler silently succeeded without an initialized CU-UP transport")
	}
}

func TestHandleBCBearerContextModificationRequired_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdBCBearerContextModificationRequired),
		&e1apgen.BCBearerContextModificationRequired{})
	if err := newTestMgr().HandleBCBearerContextModificationRequired(0, 0, body); err == nil {
		t.Fatal("handler silently succeeded without an explicit CU-UP association")
	}
}

func TestHandleBCBearerContextReleaseCommand_RoundTrip(t *testing.T) {
	body := roundtripDecodeE1(t, PresentInitiatingMessage,
		int64(e1apgen.IdBCBearerContextRelease),
		&e1apgen.BCBearerContextReleaseCommand{})
	if err := newTestMgr().HandleBCBearerContextReleaseCommand(0, body); err == nil {
		t.Fatal("handler silently succeeded without an initialized CU-UP transport")
	}
}
