// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// E1AP IAB + Broadcast Bearer Context procedures, per
// 3GPP TS 37.483 v19.3.0 §8.5 (IAB) and §8.6.1 (MBS Broadcast).
// Source: checked-in specs/3gpp/e1/ts_137483v190300p__E1AP.pdf.
//
// IAB (§8.5):
//   - §8.5.1 IAB UP TNL Address Update — Class-1, CP-init
//   - §8.5.2 IAB PSK Notification — Class-2, UP-init
//
// Broadcast Bearer Context (§8.6.1 MBS Procedures for Broadcast):
//   - §8.6.1.1 BC Bearer Context Setup            (Class-1, CP→UP)
//   - §8.6.1.2 BC Bearer Context Modification     (Class-1, CP→UP)
//   - §8.6.1.3 BC Bearer Context Modification Required (Class-1, UP→CP)
//   - §8.6.1.4 BC Bearer Context Release          (Class-1, CP→UP)
//   - §8.6.1.5 BC Bearer Context Release Request  (Class-2, UP→CP)
package e1ap

import (
	"fmt"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// HandleIABUPTNLAddressUpdate (§8.5.1) — Class-1 CP-init.
func (m *Manager) HandleIABUPTNLAddressUpdate(streamID uint16, body []byte) error {
	pdu := &e1apgen.IABUPTNLAddressUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode IABUPTNLAddressUpdate: %w", err)
	}
	m.log.Infof("[e1ap] IABUPTNLAddressUpdate stream=%d", streamID)
	ack := &e1apgen.IABUPTNLAddressUpdateAcknowledge{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(e1apgen.IdIABUPTNLAddressUpdate), CriticalityReject, ack)
	if err != nil {
		return err
	}
	return m.send(streamID, enc)
}

// HandleIABPSKNotification (§8.5.2) — Class-2 UP-init.
func (m *Manager) HandleIABPSKNotification(streamID uint16, body []byte) error {
	pdu := &e1apgen.IABPSKNotification{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode IABPSKNotification: %w", err)
	}
	m.log.Infof("[e1ap] IABPSKNotification stream=%d", streamID)
	return nil
}

// HandleBCBearerContextSetupRequest (§8.6.1.1) — Class-1.
func (m *Manager) HandleBCBearerContextSetupRequest(streamID uint16, body []byte) error {
	pdu := &e1apgen.BCBearerContextSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode BCBearerContextSetupRequest: %w", err)
	}
	m.log.Infof("[e1ap] BCBearerContextSetupRequest stream=%d", streamID)
	resp := &e1apgen.BCBearerContextSetupResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(e1apgen.IdBCBearerContextSetup), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.send(streamID, enc)
}

// HandleBCBearerContextModificationRequest (§8.6.1.2).
func (m *Manager) HandleBCBearerContextModificationRequest(streamID uint16, body []byte) error {
	pdu := &e1apgen.BCBearerContextModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode BCBearerContextModificationRequest: %w", err)
	}
	m.log.Infof("[e1ap] BCBearerContextModificationRequest stream=%d", streamID)
	resp := &e1apgen.BCBearerContextModificationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(e1apgen.IdBCBearerContextModification), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.send(streamID, enc)
}

// HandleBCBearerContextModificationRequired (§8.6.1.3) — UP-init.
func (m *Manager) HandleBCBearerContextModificationRequired(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &e1apgen.BCBearerContextModificationRequired{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode BCBearerContextModificationRequired: %w", err)
	}
	m.log.Infof("[e1ap] BCBearerContextModificationRequired stream=%d", streamID)
	confirm := &e1apgen.BCBearerContextModificationConfirm{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(e1apgen.IdBCBearerContextModificationRequired), CriticalityReject, confirm)
	if err != nil {
		return err
	}
	return m.replyTo(assoc, streamID, enc)
}

// HandleBCBearerContextReleaseCommand (§8.6.1.4) — Class-1 CP-init.
func (m *Manager) HandleBCBearerContextReleaseCommand(streamID uint16, body []byte) error {
	pdu := &e1apgen.BCBearerContextReleaseCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode BCBearerContextReleaseCommand: %w", err)
	}
	m.log.Infof("[e1ap] BCBearerContextReleaseCommand stream=%d", streamID)
	resp := &e1apgen.BCBearerContextReleaseComplete{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(e1apgen.IdBCBearerContextRelease), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.send(streamID, enc)
}

// HandleBCBearerContextReleaseRequest (§8.6.1.5) — Class-2 UP-init.
func (m *Manager) HandleBCBearerContextReleaseRequest(streamID uint16, body []byte) error {
	pdu := &e1apgen.BCBearerContextReleaseRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("e1ap: decode BCBearerContextReleaseRequest: %w", err)
	}
	m.log.Infof("[e1ap] BCBearerContextReleaseRequest stream=%d", streamID)
	return nil
}
