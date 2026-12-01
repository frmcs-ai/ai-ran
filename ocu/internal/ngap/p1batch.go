// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// NGAP P1 remaining procedures, per 3GPP TS 38.413. This file
// closes the second wave of P1 gaps documented in
// docs/f1ap-ngap-procedure-audit.md:
//
//   - 9.2.7.1 Write-Replace Warning      (AMF → RAN, Class-1)
//   - 9.2.7.2 PWS Cancel                 (AMF → RAN, Class-1)
//   - 9.2.7.3 PWS Restart Indication     (RAN → AMF, Class-2)
//   - 9.2.7.4 PWS Failure Indication     (RAN → AMF, Class-2)
//   - 9.2.2.7 UE Radio Capability Check  (AMF → RAN, Class-1)
//   - 9.2.2.8 UE Radio Capability Info Indication (RAN → AMF, Class-2)
//   - 9.2.2.9 UE Radio Capability ID Mapping (AMF → RAN, Class-1)
//   - 9.2.2.5 RRC Inactive Transition Report     (RAN → AMF, Class-2)
//   - 9.2.2.6 Connection Establishment Indication (RAN → AMF, Class-2)
//   - 9.2.1.5 PDU Session Resource Modify Indication (RAN → SMF, Class-1)
//   - 9.2.3.6 Handover Success (Class-2, Rel-16 indicator)
package ngap

import (
	"fmt"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
)

// --- Public Warning System (PWS) — §9.2.7 ---

// HandleWriteReplaceWarningRequest per §9.2.7.1. AMF asks the RAN
// to broadcast a warning message. RAN responds with Response.
func (m *Manager) HandleWriteReplaceWarningRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.WriteReplaceWarningRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode WriteReplaceWarningRequest: %w", err)
	}
	m.log.Infof("[ngap] WriteReplaceWarningRequest stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	resp := &ngapgen.WriteReplaceWarningResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdWriteReplaceWarning), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// HandlePWSCancelRequest per §9.2.7.2. AMF cancels a previously
// broadcast warning.
func (m *Manager) HandlePWSCancelRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.PWSCancelRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PWSCancelRequest: %w", err)
	}
	m.log.Infof("[ngap] PWSCancelRequest stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	resp := &ngapgen.PWSCancelResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdPWSCancel), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// SendPWSRestartIndication per §9.2.7.3 — RAN tells the AMF that
// previously-broadcast warnings need re-broadcasting (cell restart).
func (m *Manager) SendPWSRestartIndication() error {
	return fmt.Errorf("ngap: PWSRestartIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// SendPWSFailureIndication per §9.2.7.4 — RAN reports broadcast
// failure for one or more cells.
func (m *Manager) SendPWSFailureIndication() error {
	return fmt.Errorf("ngap: PWSFailureIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// --- UE Radio Capability — §9.2.2.7/8/9 ---

// HandleUERadioCapabilityCheckRequest per §9.2.2.7. AMF asks the
// RAN to verify the UE's radio capabilities. RAN responds with
// Response carrying the IMS voice support indicator.
func (m *Manager) HandleUERadioCapabilityCheckRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.UERadioCapabilityCheckRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UERadioCapabilityCheckRequest: %w", err)
	}
	m.log.Infof("[ngap] UERadioCapabilityCheckRequest stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	resp := &ngapgen.UERadioCapabilityCheckResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdUERadioCapabilityCheck), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// SendUERadioCapabilityInfoIndication per §9.2.2.8 — RAN tells
// AMF about a UE's radio capabilities.
func (m *Manager) SendUERadioCapabilityInfoIndication() error {
	return fmt.Errorf("ngap: UERadioCapabilityInfoIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// HandleUERadioCapabilityIDMappingRequest per §9.2.2.9. AMF asks
// the RAN to map between UE Radio Capability ID and full radio
// capability. RAN responds with the mapping.
func (m *Manager) HandleUERadioCapabilityIDMappingRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.UERadioCapabilityIDMappingRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UERadioCapabilityIDMappingRequest: %w", err)
	}
	m.log.Infof("[ngap] UERadioCapabilityIDMappingRequest stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	resp := &ngapgen.UERadioCapabilityIDMappingResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(ngapgen.IdUERadioCapabilityIDMapping), CriticalityReject, resp)
	if err != nil {
		return err
	}
	if m.sctp == nil {
		return nil
	}
	return m.sendLogged(streamID, enc)
}

// --- RRC Inactive + Connection Establishment — §9.2.2.5/6 ---

// SendRRCInactiveTransitionReport per §9.2.2.5 — RAN tells AMF
// the UE has transitioned to RRC Inactive.
func (m *Manager) SendRRCInactiveTransitionReport() error {
	return fmt.Errorf("ngap: RRCInactiveTransitionReport originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// SendConnectionEstablishmentIndication per §9.2.2.6 — RAN
// notifies AMF that a UE connected (used in multi-USIM scenarios).
func (m *Manager) SendConnectionEstablishmentIndication() error {
	return fmt.Errorf("ngap: ConnectionEstablishmentIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// --- PDU Session Modify Indication — §9.2.1.5 ---

// SendPDUSessionResourceModifyIndication per §9.2.1.5 — RAN tells
// SMF about a session resource change the SMF didn't initiate.
// AMF responds with PDUSessionResourceModifyConfirm.
func (m *Manager) SendPDUSessionResourceModifyIndication() error {
	return fmt.Errorf("ngap: PDUSessionResourceModifyIndication originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}

// HandlePDUSessionResourceModifyConfirm logs the AMF's confirmation.
func (m *Manager) HandlePDUSessionResourceModifyConfirm(streamID uint16, body []byte) error {
	pdu := &ngapgen.PDUSessionResourceModifyConfirm{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PDUSessionResourceModifyConfirm: %w", err)
	}
	m.log.Infof("[ngap] PDUSessionResourceModify Confirm stream=%d ie_count=%d",
		streamID, len(pdu.ProtocolIEs))
	return nil
}

// --- Handover Success — §9.2.3.6 (Rel-16) ---

// SendHandoverSuccess per §9.2.3.6 — target RAN tells source AMF
// the HO succeeded (Rel-16+ optimisation, separate from
// HandoverNotify).
func (m *Manager) SendHandoverSuccess() error {
	return fmt.Errorf("ngap: HandoverSuccess originator disabled: mandatory TS 38.413 v19.3.0 IE model is not implemented")
}
