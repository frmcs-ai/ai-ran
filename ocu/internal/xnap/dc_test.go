// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"testing"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

func TestHandleSNodeAdditionRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNAdditionPreparation,
		&xnapgen.SNodeAdditionRequest{})
	if err := newTestPeer().HandleSNodeAdditionRequest(0, body); err != nil {
		t.Errorf("HandleSNodeAdditionRequest: %v", err)
	}
}

func TestHandleSNodeReconfigurationComplete_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNReconfigurationCompletion,
		&xnapgen.SNodeReconfigurationComplete{})
	if err := newTestPeer().HandleSNodeReconfigurationComplete(0, body); err != nil {
		t.Errorf("HandleSNodeReconfigurationComplete: %v", err)
	}
}

func TestHandleSNodeModificationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcMNInitSNModificationPrep,
		&xnapgen.SNodeModificationRequest{})
	if err := newTestPeer().HandleSNodeModificationRequest(0, body); err != nil {
		t.Errorf("HandleSNodeModificationRequest: %v", err)
	}
}

func TestHandleSNodeModificationRequired_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNInitSNModificationPrep,
		&xnapgen.SNodeModificationRequired{})
	if err := newTestPeer().HandleSNodeModificationRequired(0, body); err != nil {
		t.Errorf("HandleSNodeModificationRequired: %v", err)
	}
}

func TestHandleSNodeReleaseRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcMNInitSNRelease,
		&xnapgen.SNodeReleaseRequest{})
	if err := newTestPeer().HandleSNodeReleaseRequest(0, body); err != nil {
		t.Errorf("HandleSNodeReleaseRequest: %v", err)
	}
}

func TestHandleSNodeReleaseRequired_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNInitSNRelease,
		&xnapgen.SNodeReleaseRequired{})
	if err := newTestPeer().HandleSNodeReleaseRequired(0, body); err != nil {
		t.Errorf("HandleSNodeReleaseRequired: %v", err)
	}
}

func TestHandleSNodeCounterCheckRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNCounterCheck,
		&xnapgen.SNodeCounterCheckRequest{})
	if err := newTestPeer().HandleSNodeCounterCheckRequest(0, body); err != nil {
		t.Errorf("HandleSNodeCounterCheckRequest: %v", err)
	}
}

func TestHandleSNodeChangeRequired_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcSNChange,
		&xnapgen.SNodeChangeRequired{})
	if err := newTestPeer().HandleSNodeChangeRequired(0, body); err != nil {
		t.Errorf("HandleSNodeChangeRequired: %v", err)
	}
}

func TestHandleRetrieveUEContextConfirm_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcRetrieveUEContextConfirm,
		&xnapgen.RetrieveUEContextConfirm{})
	if err := newTestPeer().HandleRetrieveUEContextConfirm(0, body); err != nil {
		t.Errorf("HandleRetrieveUEContextConfirm: %v", err)
	}
}
