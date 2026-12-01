// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

func TestHandlePositioningMeasurementRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcPositioningMeasurementExchange,
		&f1apgen.PositioningMeasurementRequest{})
	if err := newTestManager().HandlePositioningMeasurementRequest(1, 0, body); err != nil {
		t.Errorf("HandlePositioningMeasurementRequest: %v", err)
	}
}

func TestHandlePositioningMeasurementReport_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcPositioningMeasurementReport,
		&f1apgen.PositioningMeasurementReport{})
	if err := newTestManager().HandlePositioningMeasurementReport(1, 0, body); err != nil {
		t.Errorf("HandlePositioningMeasurementReport: %v", err)
	}
}

func TestHandleTRPInformationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcTRPInformationExchange,
		&f1apgen.TRPInformationRequest{})
	if err := newTestManager().HandleTRPInformationRequest(1, 0, body); err != nil {
		t.Errorf("HandleTRPInformationRequest: %v", err)
	}
}

func TestHandlePositioningActivationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcPositioningActivation,
		&f1apgen.PositioningActivationRequest{})
	if err := newTestManager().HandlePositioningActivationRequest(1, 0, body); err != nil {
		t.Errorf("HandlePositioningActivationRequest: %v", err)
	}
}

func TestHandleECIDMeasurementInitiationRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcECIDMeasurementInitiation,
		&f1apgen.ECIDMeasurementInitiationRequest{})
	if err := newTestManager().HandleECIDMeasurementInitiationRequest(1, 0, body); err != nil {
		t.Errorf("HandleECIDMeasurementInitiationRequest: %v", err)
	}
}

func TestHandleBAPMappingConfiguration_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcBAPMappingConfiguration,
		&f1apgen.BAPMappingConfiguration{})
	if err := newTestManager().HandleBAPMappingConfiguration(1, 0, body); err != nil {
		t.Errorf("HandleBAPMappingConfiguration: %v", err)
	}
}

func TestHandleIABTNLAddressRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcIABTNLAddressAllocation,
		&f1apgen.IABTNLAddressRequest{})
	if err := newTestManager().HandleIABTNLAddressRequest(1, 0, body); err != nil {
		t.Errorf("HandleIABTNLAddressRequest: %v", err)
	}
}

func TestHandleIABUPConfigurationUpdateRequest_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcIABUPConfigurationUpdate,
		&f1apgen.IABUPConfigurationUpdateRequest{})
	if err := newTestManager().HandleIABUPConfigurationUpdateRequest(1, 0, body); err != nil {
		t.Errorf("HandleIABUPConfigurationUpdateRequest: %v", err)
	}
}
