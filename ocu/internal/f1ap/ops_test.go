// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

func TestHandleUEInactivityNotification_RoundTrip(t *testing.T) {
	n := &f1apgen.UEInactivityNotification{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEInactivityNotification, CriticalityIgnore, n)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleUEInactivityNotification(1, 0, dec.Body); err != nil {
		t.Errorf("HandleUEInactivityNotification: %v", err)
	}
}

func TestHandleNotify_RoundTrip(t *testing.T) {
	n := &f1apgen.Notify{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcNotify, CriticalityIgnore, n)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleNotify(1, 0, dec.Body); err != nil {
		t.Errorf("HandleNotify: %v", err)
	}
}

func TestHandleRRCDeliveryReport_RoundTrip(t *testing.T) {
	r := &f1apgen.RRCDeliveryReport{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcRRCDeliveryReport, CriticalityIgnore, r)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleRRCDeliveryReport(1, 0, dec.Body); err != nil {
		t.Errorf("HandleRRCDeliveryReport: %v", err)
	}
}

func TestHandleGNBDUStatusIndication_RoundTrip(t *testing.T) {
	s := &f1apgen.GNBDUStatusIndication{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBDUStatusIndication, CriticalityIgnore, s)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleGNBDUStatusIndication(1, 0, dec.Body); err != nil {
		t.Errorf("HandleGNBDUStatusIndication: %v", err)
	}
}
