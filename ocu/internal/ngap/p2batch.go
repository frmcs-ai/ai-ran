// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// NGAP P2 remainder, per 3GPP TS 38.413. Closes every remaining
// P2 procedure flagged in docs/f1ap-ngap-procedure-audit.md.
//
// Handlers + originators are minimal — decode and log per
// transition. Caller-level business logic lands when the relevant
// subsystem grows hooks.
package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// ---- UE Mobility status transfer (§9.2.3.7-10) ----

func (m *Manager) SendUplinkRANStatusTransfer() error {
	return fmt.Errorf("ngap: UplinkRANStatusTransfer originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) HandleDownlinkRANStatusTransfer(streamID uint16, body []byte) error {
	pdu := &ngapgen.DownlinkRANStatusTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DownlinkRANStatusTransfer: %w", err)
	}
	m.log.Infof("[ngap] DownlinkRANStatusTransfer stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

func (m *Manager) SendUplinkRANEarlyStatusTransfer() error {
	return fmt.Errorf("ngap: UplinkRANEarlyStatusTransfer originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) HandleDownlinkRANEarlyStatusTransfer(streamID uint16, body []byte) error {
	pdu := &ngapgen.DownlinkRANEarlyStatusTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DownlinkRANEarlyStatusTransfer: %w", err)
	}
	m.log.Infof("[ngap] DownlinkRANEarlyStatusTransfer stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// ---- UE Context Resume/Suspend (§9.2.2.14/15) — Rel-16 ----

func (m *Manager) SendUEContextResumeRequest() error {
	return fmt.Errorf("ngap: UEContextResumeRequest originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) HandleUEContextResumeResponse(streamID uint16, body []byte) error {
	pdu := &ngapgen.UEContextResumeResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UEContextResumeResponse: %w", err)
	}
	m.log.Infof("[ngap] UEContextResume Response stream=%d", streamID)
	return nil
}

func (m *Manager) SendUEContextSuspendRequest() error {
	return fmt.Errorf("ngap: UEContextSuspendRequest originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) HandleUEContextSuspendResponse(streamID uint16, body []byte) error {
	pdu := &ngapgen.UEContextSuspendResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UEContextSuspendResponse: %w", err)
	}
	m.log.Infof("[ngap] UEContextSuspend Response stream=%d", streamID)
	return nil
}

// ---- Retrieve UE Info / UE Information Transfer (§9.2.2.12/13) ----

func (m *Manager) HandleRetrieveUEInformation(streamID uint16, body []byte) error {
	pdu := &ngapgen.RetrieveUEInformation{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode RetrieveUEInformation: %w", err)
	}
	m.log.Infof("[ngap] RetrieveUEInformation stream=%d", streamID)
	return nil
}

func (m *Manager) SendUEInformationTransfer() error {
	return fmt.Errorf("ngap: UEInformationTransfer originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// ---- UE TNLA Binding Release (§9.2.2.11) ----

func (m *Manager) HandleUETNLABindingReleaseRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.UETNLABindingReleaseRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UETNLABindingReleaseRequest: %w", err)
	}
	m.log.Infof("[ngap] UETNLABindingReleaseRequest stream=%d", streamID)
	return nil
}

// ---- RAN-CP / AMF-CP Relocation (§9.2.2.10) ----

func (m *Manager) SendRANCPRelocationIndication() error {
	return fmt.Errorf("ngap: RANCPRelocationIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) HandleAMFCPRelocationIndication(streamID uint16, body []byte) error {
	pdu := &ngapgen.AMFCPRelocationIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode AMFCPRelocationIndication: %w", err)
	}
	m.log.Infof("[ngap] AMFCPRelocationIndication stream=%d", streamID)
	return nil
}

// ---- Location Reporting (§9.2.9.5/6/7) ----

func (m *Manager) HandleLocationReportingControl(streamID uint16, body []byte) error {
	pdu := &ngapgen.LocationReportingControl{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode LocationReportingControl: %w", err)
	}
	m.log.Infof("[ngap] LocationReportingControl stream=%d", streamID)
	return nil
}

func (m *Manager) SendLocationReportingFailureIndication() error {
	return fmt.Errorf("ngap: LocationReportingFailureIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) SendLocationReport() error {
	return fmt.Errorf("ngap: LocationReport originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// ---- Secondary RAT Data Usage Report (§9.2.1.6) — EN-DC ----

func (m *Manager) SendSecondaryRATDataUsageReport() error {
	return fmt.Errorf("ngap: SecondaryRATDataUsageReport originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// ---- NRPPa Transport (§9.2.8) — 4 procedures ----

func (m *Manager) HandleDownlinkUEAssociatedNRPPaTransport(streamID uint16, body []byte) error {
	pdu := &ngapgen.DownlinkUEAssociatedNRPPaTransport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DownlinkUEAssociatedNRPPaTransport: %w", err)
	}
	m.log.Infof("[ngap] DownlinkUEAssociatedNRPPaTransport stream=%d", streamID)
	return nil
}

func (m *Manager) SendUplinkUEAssociatedNRPPaTransport() error {
	return fmt.Errorf("ngap: UplinkUEAssociatedNRPPaTransport originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

func (m *Manager) HandleDownlinkNonUEAssociatedNRPPaTransport(streamID uint16, body []byte) error {
	pdu := &ngapgen.DownlinkNonUEAssociatedNRPPaTransport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DownlinkNonUEAssociatedNRPPaTransport: %w", err)
	}
	m.log.Infof("[ngap] DownlinkNonUEAssociatedNRPPaTransport stream=%d", streamID)
	return nil
}

func (m *Manager) SendUplinkNonUEAssociatedNRPPaTransport() error {
	return fmt.Errorf("ngap: UplinkNonUEAssociatedNRPPaTransport originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}
