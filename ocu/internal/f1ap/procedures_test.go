// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestHandleErrorIndication_DecodesBody(t *testing.T) {
	ei := &f1apgen.ErrorIndication{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcErrorIndication, CriticalityIgnore, ei)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if dec.ProcedureCode != ProcErrorIndication {
		t.Errorf("proc=%d, want %d", dec.ProcedureCode, ProcErrorIndication)
	}
	mgr := newTestManager()
	if err := mgr.HandleErrorIndication(1, 0, dec.Body); err != nil {
		t.Errorf("HandleErrorIndication: %v", err)
	}
}

func TestHandleGNBCUConfigUpdateAck_RoundTrip(t *testing.T) {
	ack := &f1apgen.GNBCUConfigurationUpdateAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBCUConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleGNBCUConfigurationUpdateAcknowledge(1, 0, dec.Body); err != nil {
		t.Errorf("HandleGNBCUConfigurationUpdateAcknowledge: %v", err)
	}
}

func TestHandleGNBCUConfigUpdateFailure_RoundTrip(t *testing.T) {
	f := &f1apgen.GNBCUConfigurationUpdateFailure{}
	enc, err := EncodePDU(PresentUnsuccessfulOutcome, ProcGNBCUConfigurationUpdate, CriticalityReject, f)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}
	dec, err := DecodePDU(enc)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	mgr := newTestManager()
	if err := mgr.HandleGNBCUConfigurationUpdateFailure(1, 0, dec.Body); err != nil {
		t.Errorf("HandleGNBCUConfigurationUpdateFailure: %v", err)
	}
}

// newTestManager returns a Manager wired with no SCTP and a
// no-op logger, suitable for handler unit tests.
func newTestManager() *Manager {
	return &Manager{log: discardLog{}}
}

type discardLog struct{}

func (discardLog) Infof(string, ...any)      {}
func (discardLog) Warnf(string, ...any)      {}
func (discardLog) Errorf(string, ...any)     {}
func (discardLog) Debugf(string, ...any)     {}
func (discardLog) With(...any) logpkg.Logger { return logpkg.Discard() }
