// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// roundtripErrorIndication encodes an empty ErrorIndication and
// verifies the OCU handler decodes it cleanly. Compile-time check
// that the codec wiring (UnmarshalAPER + dispatch path) survives.
func TestHandleErrorIndication_RoundTrip(t *testing.T) {
	ei := &ngapgen.ErrorIndication{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcErrorIndication, CriticalityIgnore, ei)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	// EncodePDU returns a full NGAP-PDU wrapper; strip down to the
	// inner body. Easiest path: decode back via the dispatcher's
	// wire helper.
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if dec.ProcedureCode != ProcErrorIndication {
		t.Errorf("proc=%d, want %d", dec.ProcedureCode, ProcErrorIndication)
	}

	mgr := newTestManager()
	if err := mgr.HandleErrorIndication(0, dec.Body); err != nil {
		t.Errorf("HandleErrorIndication: %v", err)
	}
}

func TestHandleAMFStatusIndication_RoundTrip(t *testing.T) {
	pdu := &ngapgen.AMFStatusIndication{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcAMFStatusIndication, CriticalityReject, pdu)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleAMFStatusIndication(0, dec.Body); err != nil {
		t.Errorf("HandleAMFStatusIndication: %v", err)
	}
}

func TestHandleRANConfigurationUpdateAck_RoundTrip(t *testing.T) {
	ack := &ngapgen.RANConfigurationUpdateAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcRANConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleRANConfigurationUpdateAcknowledge(0, dec.Body); err != nil {
		t.Errorf("HandleRANConfigurationUpdateAcknowledge: %v", err)
	}
}

func TestHandleRANConfigurationUpdateFailure_RoundTrip(t *testing.T) {
	f := &ngapgen.RANConfigurationUpdateFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcRANConfigurationUpdate, CriticalityReject, f)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleRANConfigurationUpdateFailure(0, dec.Body); err != nil {
		t.Errorf("HandleRANConfigurationUpdateFailure: %v", err)
	}
}

// newTestManager returns a Manager wired with no SCTP and a
// no-op logger, suitable for handler unit tests.
func newTestManager() *Manager {
	return &Manager{log: discardLog{}, ues: newUETable()}
}

type discardLog struct{}

func (discardLog) Infof(string, ...any)      {}
func (discardLog) Warnf(string, ...any)      {}
func (discardLog) Errorf(string, ...any)     {}
func (discardLog) Debugf(string, ...any)     {}
func (discardLog) With(...any) logpkg.Logger { return logpkg.Discard() }
