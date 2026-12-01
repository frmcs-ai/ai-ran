// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"testing"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

func TestHandleGNBDUResourceCoordinationResponse_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentSuccessfulOutcome,
		ProcGNBDUResourceCoordination,
		&f1apgen.GNBDUResourceCoordinationResponse{})
	if err := newTestManager().HandleGNBDUResourceCoordinationResponse(1, 0, body); err != nil {
		t.Errorf("HandleGNBDUResourceCoordinationResponse: %v", err)
	}
}

func TestHandleResourceStatusUpdate_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcResourceStatusReporting,
		&f1apgen.ResourceStatusUpdate{})
	if err := newTestManager().HandleResourceStatusUpdate(1, 0, body); err != nil {
		t.Errorf("HandleResourceStatusUpdate: %v", err)
	}
}

func TestHandleReferenceTimeInformationReport_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcReferenceTimeInformationReport,
		&f1apgen.ReferenceTimeInformationReport{})
	if err := newTestManager().HandleReferenceTimeInformationReport(1, 0, body); err != nil {
		t.Errorf("HandleReferenceTimeInformationReport: %v", err)
	}
}

func TestHandleAccessAndMobilityIndication_RoundTrip(t *testing.T) {
	body := roundtripDecode(t, PresentInitiatingMessage,
		ProcAccessAndMobilityIndication,
		&f1apgen.AccessAndMobilityIndication{})
	if err := newTestManager().HandleAccessAndMobilityIndication(1, 0, body); err != nil {
		t.Errorf("HandleAccessAndMobilityIndication: %v", err)
	}
}
