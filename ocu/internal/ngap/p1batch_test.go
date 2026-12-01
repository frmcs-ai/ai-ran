// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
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

func TestHandleWriteReplaceWarningRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdWriteReplaceWarning),
		&ngapgen.WriteReplaceWarningRequest{})
	if err := newTestManager().HandleWriteReplaceWarningRequest(0, body); err != nil {
		t.Errorf("HandleWriteReplaceWarningRequest: %v", err)
	}
}

func TestHandlePWSCancelRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdPWSCancel),
		&ngapgen.PWSCancelRequest{})
	if err := newTestManager().HandlePWSCancelRequest(0, body); err != nil {
		t.Errorf("HandlePWSCancelRequest: %v", err)
	}
}

func TestHandleUERadioCapabilityCheckRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdUERadioCapabilityCheck),
		&ngapgen.UERadioCapabilityCheckRequest{})
	if err := newTestManager().HandleUERadioCapabilityCheckRequest(0, body); err != nil {
		t.Errorf("HandleUERadioCapabilityCheckRequest: %v", err)
	}
}

func TestHandleUERadioCapabilityIDMappingRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdUERadioCapabilityIDMapping),
		&ngapgen.UERadioCapabilityIDMappingRequest{})
	if err := newTestManager().HandleUERadioCapabilityIDMappingRequest(0, body); err != nil {
		t.Errorf("HandleUERadioCapabilityIDMappingRequest: %v", err)
	}
}

func TestHandlePDUSessionResourceModifyConfirm_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentSuccessfulOutcome,
		int64(ngapgen.IdPDUSessionResourceModifyIndication),
		&ngapgen.PDUSessionResourceModifyConfirm{})
	if err := newTestManager().HandlePDUSessionResourceModifyConfirm(0, body); err != nil {
		t.Errorf("HandlePDUSessionResourceModifyConfirm: %v", err)
	}
}
