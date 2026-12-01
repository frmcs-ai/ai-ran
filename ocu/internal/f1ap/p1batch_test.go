// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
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

func TestHandleWriteReplaceWarningResponse_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentSuccessfulOutcome,
		ProcWriteReplaceWarning,
		&f1apgen.WriteReplaceWarningResponse{})
	if err := newTestManager().HandleWriteReplaceWarningResponse(1, 0, body); err != nil {
		t.Errorf("HandleWriteReplaceWarningResponse: %v", err)
	}
}

func TestHandlePWSCancelResponse_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentSuccessfulOutcome,
		ProcPWSCancel,
		&f1apgen.PWSCancelResponse{})
	if err := newTestManager().HandlePWSCancelResponse(1, 0, body); err != nil {
		t.Errorf("HandlePWSCancelResponse: %v", err)
	}
}

func TestHandlePWSRestartIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcPWSRestartIndication,
		&f1apgen.PWSRestartIndication{})
	if err := newTestManager().HandlePWSRestartIndication(1, 0, body); err != nil {
		t.Errorf("HandlePWSRestartIndication: %v", err)
	}
}

func TestHandlePWSFailureIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcPWSFailureIndication,
		&f1apgen.PWSFailureIndication{})
	if err := newTestManager().HandlePWSFailureIndication(1, 0, body); err != nil {
		t.Errorf("HandlePWSFailureIndication: %v", err)
	}
}

func TestHandleCellTrafficTrace_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcCellTrafficTrace,
		&f1apgen.CellTrafficTrace{})
	if err := newTestManager().HandleCellTrafficTrace(1, 0, body); err != nil {
		t.Errorf("HandleCellTrafficTrace: %v", err)
	}
}
