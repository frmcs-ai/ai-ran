// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

func TestHandleOverloadStartStop(t *testing.T) {
	mgr := newTestManager()
	if mgr.OverloadActive() {
		t.Error("manager starts overloaded")
	}

	// Start.
	start := &ngapgen.OverloadStart{}
	enc, _ := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdOverloadStart), CriticalityIgnore, start)
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode start: %v", err)
	}
	if err := mgr.HandleOverloadStart(0, dec.Body); err != nil {
		t.Fatalf("HandleOverloadStart: %v", err)
	}
	if !mgr.OverloadActive() {
		t.Error("OverloadActive=false after Start")
	}

	// Stop.
	stop := &ngapgen.OverloadStop{}
	enc, _ = EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdOverloadStop), CriticalityIgnore, stop)
	dec, err = DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode stop: %v", err)
	}
	if err := mgr.HandleOverloadStop(0, dec.Body); err != nil {
		t.Fatalf("HandleOverloadStop: %v", err)
	}
	if mgr.OverloadActive() {
		t.Error("OverloadActive=true after Stop")
	}
}

func TestHandleRerouteNASRequest_RoundTrip(t *testing.T) {
	p := &ngapgen.RerouteNASRequest{}
	enc, _ := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdRerouteNASRequest), CriticalityIgnore, p)
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleRerouteNASRequest(0, dec.Body); err != nil {
		t.Errorf("HandleRerouteNASRequest: %v", err)
	}
}

func TestHandleDownlinkRANConfigurationTransfer_RoundTrip(t *testing.T) {
	p := &ngapgen.DownlinkRANConfigurationTransfer{}
	enc, _ := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdDownlinkRANConfigurationTransfer), CriticalityIgnore, p)
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleDownlinkRANConfigurationTransfer(0, dec.Body); err != nil {
		t.Errorf("HandleDownlinkRANConfigurationTransfer: %v", err)
	}
}

func TestHandleTraceStart_RoundTrip(t *testing.T) {
	p := &ngapgen.TraceStart{}
	enc, _ := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdTraceStart), CriticalityIgnore, p)
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleTraceStart(0, dec.Body); err != nil {
		t.Errorf("HandleTraceStart: %v", err)
	}
}

func TestHandleDeactivateTrace_RoundTrip(t *testing.T) {
	p := &ngapgen.DeactivateTrace{}
	enc, _ := EncodePDU(PresentInitiatingMessage, int64(ngapgen.IdDeactivateTrace), CriticalityIgnore, p)
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleDeactivateTrace(0, dec.Body); err != nil {
		t.Errorf("HandleDeactivateTrace: %v", err)
	}
}
