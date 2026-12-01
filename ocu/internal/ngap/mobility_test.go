// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

func TestHandleHandoverCommand_RoundTrip(t *testing.T) {
	hc := &ngapgen.HandoverCommand{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdHandoverPreparation), CriticalityReject, hc)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleHandoverCommand(0, dec.Body); err != nil {
		t.Errorf("HandleHandoverCommand: %v", err)
	}
}

func TestHandleHandoverPreparationFailure_RoundTrip(t *testing.T) {
	f := &ngapgen.HandoverPreparationFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(ngapgen.IdHandoverPreparation), CriticalityReject, f)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleHandoverPreparationFailure(0, dec.Body); err != nil {
		t.Errorf("HandleHandoverPreparationFailure: %v", err)
	}
}

func TestHandleHandoverNotify_RoundTrip(t *testing.T) {
	hn := &ngapgen.HandoverNotify{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdHandoverNotification), CriticalityIgnore, hn)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleHandoverNotify(0, dec.Body); err != nil {
		t.Errorf("HandleHandoverNotify: %v", err)
	}
}

func TestHandlePathSwitchRequestAck_RoundTrip(t *testing.T) {
	ack := &ngapgen.PathSwitchRequestAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdPathSwitchRequest), CriticalityReject, ack)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandlePathSwitchRequestAcknowledge(0, dec.Body); err != nil {
		t.Errorf("HandlePathSwitchRequestAcknowledge: %v", err)
	}
}

func TestHandlePathSwitchRequestFailure_RoundTrip(t *testing.T) {
	f := &ngapgen.PathSwitchRequestFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, int64(ngapgen.IdPathSwitchRequest), CriticalityReject, f)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandlePathSwitchRequestFailure(0, dec.Body); err != nil {
		t.Errorf("HandlePathSwitchRequestFailure: %v", err)
	}
}

func TestHandleHandoverCancelAcknowledge_RoundTrip(t *testing.T) {
	ack := &ngapgen.HandoverCancelAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdHandoverCancel), CriticalityReject, ack)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleHandoverCancelAcknowledge(0, dec.Body); err != nil {
		t.Errorf("HandleHandoverCancelAcknowledge: %v", err)
	}
}
