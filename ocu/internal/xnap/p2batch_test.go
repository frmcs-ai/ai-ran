// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"testing"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
)

func TestHandleRetrieveUEContextRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcRetrieveUEContext,
		&xnapgen.RetrieveUEContextRequest{})
	if err := newTestPeer().HandleRetrieveUEContextRequest(0, body); err != nil {
		t.Errorf("HandleRetrieveUEContextRequest: %v", err)
	}
}

func TestHandleXnUAddressIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcXnUAddressIndication,
		&xnapgen.XnUAddressIndication{})
	if err := newTestPeer().HandleXnUAddressIndication(0, body); err != nil {
		t.Errorf("HandleXnUAddressIndication: %v", err)
	}
}

func TestHandleRRCTransfer_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcRRCTransfer,
		&xnapgen.RRCTransfer{})
	if err := newTestPeer().HandleRRCTransfer(0, body); err != nil {
		t.Errorf("HandleRRCTransfer: %v", err)
	}
}
