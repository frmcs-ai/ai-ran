// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// F1AP P2 remainder, per 3GPP TS 38.473 v19.3.0
// (specs/3gpp/ran/ts_138473v190300p__F1AP.pdf). Closes the P2 rows in
// docs/f1ap-ngap-procedure-audit.md.
//
// Spec §-numbers verified against the v19.3.0 ToC:
//
//   - §8.2.6  gNB-DU Resource Coordination (DC bearer-split coord)
//   - §8.2.10 Resource Status Reporting Initiation (CU originator)
//   - §8.2.11 Resource Status Reporting (CU receives from DU)
//   - §8.12.2 Reference Time Information Report (TSN time sync)
//     — under §8.12 Reference Time Information Reporting procedures
//   - §8.11.1 Access And Mobility Indication (NES / mobility)
//     — under §8.11 NES procedures
//   - §8.2.9  Network Access Rate Reduction
package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// SendGNBDUResourceCoordinationRequest originates the Class-1
// DC bearer-split coordination request toward the DU.
func (m *Manager) SendGNBDUResourceCoordinationRequest(assoc sctp.AssocID) error {
	pdu := &f1apgen.GNBDUResourceCoordinationRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(f1apgen.IdGNBDUResourceCoordination), CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// HandleGNBDUResourceCoordinationResponse logs the DU's reply.
func (m *Manager) HandleGNBDUResourceCoordinationResponse(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.GNBDUResourceCoordinationResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode GNBDUResourceCoordinationResponse: %w", err)
	}
	m.log.Infof("[f1ap] GNBDUResourceCoordination Response assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleResourceStatusUpdate per §8.2.11 Resource Status Reporting — periodic resource
// utilisation report from the DU after Resource Status Reporting
// Initiation was accepted.
func (m *Manager) HandleResourceStatusUpdate(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.ResourceStatusUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode ResourceStatusUpdate: %w", err)
	}
	m.log.Infof("[f1ap] ResourceStatusUpdate assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleReferenceTimeInformationReport per §8.12.2 — TSN time
// sync report from the DU.
func (m *Manager) HandleReferenceTimeInformationReport(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.ReferenceTimeInformationReport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode ReferenceTimeInformationReport: %w", err)
	}
	m.log.Infof("[f1ap] ReferenceTimeInformationReport assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendReferenceTimeInformationReportingControl per §8.2.15 — CU
// asks DU to start/stop reference time reporting.
func (m *Manager) SendReferenceTimeInformationReportingControl(assoc sctp.AssocID) error {
	pdu := &f1apgen.ReferenceTimeInformationReportingControl{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(f1apgen.IdReferenceTimeInformationReportingControl), CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// HandleAccessAndMobilityIndication per §8.11.1 — NES / mobility
// load info from the DU.
func (m *Manager) HandleAccessAndMobilityIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.AccessAndMobilityIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode AccessAndMobilityIndication: %w", err)
	}
	m.log.Infof("[f1ap] AccessAndMobilityIndication assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendNetworkAccessRateReduction per §8.2.9 — CU asks DU to
// throttle access (access control under congestion).
func (m *Manager) SendNetworkAccessRateReduction(assoc sctp.AssocID) error {
	pdu := &f1apgen.NetworkAccessRateReduction{}
	enc, err := EncodePDU(PresentInitiatingMessage, int64(f1apgen.IdNetworkAccessRateReduction), CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}
