// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"testing"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

func TestHandleDownlinkRANStatusTransfer_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdDownlinkRANStatusTransfer),
		&ngapgen.DownlinkRANStatusTransfer{})
	if err := newTestManager().HandleDownlinkRANStatusTransfer(0, body); err != nil {
		t.Errorf("HandleDownlinkRANStatusTransfer: %v", err)
	}
}

func TestHandleUEContextResumeResponse_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentSuccessfulOutcome,
		int64(ngapgen.IdUEContextResume),
		&ngapgen.UEContextResumeResponse{})
	if err := newTestManager().HandleUEContextResumeResponse(0, body); err != nil {
		t.Errorf("HandleUEContextResumeResponse: %v", err)
	}
}

func TestHandleRetrieveUEInformation_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdRetrieveUEInformation),
		&ngapgen.RetrieveUEInformation{})
	if err := newTestManager().HandleRetrieveUEInformation(0, body); err != nil {
		t.Errorf("HandleRetrieveUEInformation: %v", err)
	}
}

func TestHandleUETNLABindingReleaseRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdUETNLABindingRelease),
		&ngapgen.UETNLABindingReleaseRequest{})
	if err := newTestManager().HandleUETNLABindingReleaseRequest(0, body); err != nil {
		t.Errorf("HandleUETNLABindingReleaseRequest: %v", err)
	}
}

func TestHandleAMFCPRelocationIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdAMFCPRelocationIndication),
		&ngapgen.AMFCPRelocationIndication{})
	if err := newTestManager().HandleAMFCPRelocationIndication(0, body); err != nil {
		t.Errorf("HandleAMFCPRelocationIndication: %v", err)
	}
}

func TestHandleLocationReportingControl_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdLocationReportingControl),
		&ngapgen.LocationReportingControl{})
	if err := newTestManager().HandleLocationReportingControl(0, body); err != nil {
		t.Errorf("HandleLocationReportingControl: %v", err)
	}
}

func TestHandleDownlinkUEAssociatedNRPPaTransport_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdDownlinkUEAssociatedNRPPaTransport),
		&ngapgen.DownlinkUEAssociatedNRPPaTransport{})
	if err := newTestManager().HandleDownlinkUEAssociatedNRPPaTransport(0, body); err != nil {
		t.Errorf("HandleDownlinkUEAssociatedNRPPaTransport: %v", err)
	}
}

func TestHandleBroadcastSessionSetupRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdBroadcastSessionSetup),
		&ngapgen.BroadcastSessionSetupRequest{})
	if err := newTestManager().HandleBroadcastSessionSetupRequest(0, body); err != nil {
		t.Errorf("HandleBroadcastSessionSetupRequest: %v", err)
	}
}

func TestHandleMulticastSessionActivationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdMulticastSessionActivation),
		&ngapgen.MulticastSessionActivationRequest{})
	if err := newTestManager().HandleMulticastSessionActivationRequest(0, body); err != nil {
		t.Errorf("HandleMulticastSessionActivationRequest: %v", err)
	}
}

func TestHandleMulticastGroupPaging_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		int64(ngapgen.IdMulticastGroupPaging),
		&ngapgen.MulticastGroupPaging{})
	if err := newTestManager().HandleMulticastGroupPaging(0, body); err != nil {
		t.Errorf("HandleMulticastGroupPaging: %v", err)
	}
}
