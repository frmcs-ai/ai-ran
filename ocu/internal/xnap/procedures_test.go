// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xnap

import (
	"testing"

	xnapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/xnap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func roundtripDecode(t *testing.T, present int, code int64, pdu APERMarshaler) []byte {
	t.Helper()
	enc, err := EncodePDU(present, code, CriticalityIgnore, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	return dec.Body
}

func newTestPeer() *Peer {
	return &Peer{
		cfg:             PeerConfig{Name: "t"},
		log:             logpkg.Discard(),
		upTransportAddr: []byte{127, 0, 0, 1},
		dc:              newDCTable(),
	}
}

func TestHandleReset_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcReset, &xnapgen.ResetRequest{})
	if err := newTestPeer().HandleReset(0, body); err != nil {
		t.Errorf("HandleReset: %v", err)
	}
}

func TestHandleResetResponse_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentSuccessfulOutcome,
		ProcReset, &xnapgen.ResetResponse{})
	if err := newTestPeer().HandleResetResponse(0, body); err != nil {
		t.Errorf("HandleResetResponse: %v", err)
	}
}

func TestHandleErrorIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcErrorIndication, &xnapgen.ErrorIndication{})
	if err := newTestPeer().HandleErrorIndication(0, body); err != nil {
		t.Errorf("HandleErrorIndication: %v", err)
	}
}

func TestHandleCellActivationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcCellActivation, &xnapgen.CellActivationRequest{})
	if err := newTestPeer().HandleCellActivationRequest(0, body); err != nil {
		t.Errorf("HandleCellActivationRequest: %v", err)
	}
}

func TestHandleNotificationControlIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcNotificationControl, &xnapgen.NotificationControlIndication{})
	if err := newTestPeer().HandleNotificationControlIndication(0, body); err != nil {
		t.Errorf("HandleNotificationControlIndication: %v", err)
	}
}
