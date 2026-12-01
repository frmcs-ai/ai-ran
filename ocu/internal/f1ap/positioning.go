// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// F1AP positioning procedures, per 3GPP TS 38.473 §8.13.
// All Class-1 procedures auto-Ack with successful Response;
// Class-2 procedures decode + log. LMF integration lands when
// the SMO exposes hooks; until then these complete the dispatch
// tree so positioning PDUs aren't silently dropped.
package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// HandlePositioningMeasurementRequest (§8.13.3 Positioning Measurement) — Class-1.
func (m *Manager) HandlePositioningMeasurementRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningMeasurementRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningMeasurementRequest: %w", err)
	}
	m.log.Infof("[f1ap] PositioningMeasurementRequest assoc=%d", assoc)
	resp := &f1apgen.PositioningMeasurementResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdPositioningMeasurementExchange), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandlePositioningAssistanceInformationControl (§8.13.1) — Class-2.
func (m *Manager) HandlePositioningAssistanceInformationControl(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningAssistanceInformationControl{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningAssistanceInformationControl: %w", err)
	}
	m.log.Infof("[f1ap] PositioningAssistanceInformationControl assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandlePositioningAssistanceInformationFeedback (§8.13.2).
func (m *Manager) HandlePositioningAssistanceInformationFeedback(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningAssistanceInformationFeedback{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningAssistanceInformationFeedback: %w", err)
	}
	m.log.Infof("[f1ap] PositioningAssistanceInformationFeedback assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandlePositioningMeasurementReport (§8.13.4) — Class-2.
func (m *Manager) HandlePositioningMeasurementReport(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningMeasurementReport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningMeasurementReport: %w", err)
	}
	m.log.Infof("[f1ap] PositioningMeasurementReport assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandlePositioningMeasurementAbort (§8.13.5) — Class-2.
func (m *Manager) HandlePositioningMeasurementAbort(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningMeasurementAbort{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningMeasurementAbort: %w", err)
	}
	m.log.Infof("[f1ap] PositioningMeasurementAbort assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandlePositioningMeasurementFailureIndication (§8.13.6) — Class-2.
func (m *Manager) HandlePositioningMeasurementFailureIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningMeasurementFailureIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningMeasurementFailureIndication: %w", err)
	}
	m.log.Warnf("[f1ap] PositioningMeasurementFailureIndication assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandlePositioningMeasurementUpdate (§8.13.7) — Class-2.
func (m *Manager) HandlePositioningMeasurementUpdate(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningMeasurementUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningMeasurementUpdate: %w", err)
	}
	m.log.Infof("[f1ap] PositioningMeasurementUpdate assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandleTRPInformationRequest (§8.13.8) — Class-1.
func (m *Manager) HandleTRPInformationRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.TRPInformationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode TRPInformationRequest: %w", err)
	}
	m.log.Infof("[f1ap] TRPInformationRequest assoc=%d", assoc)
	resp := &f1apgen.TRPInformationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdTRPInformationExchange), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandlePositioningInformationRequest (§8.13.9) — Class-1.
func (m *Manager) HandlePositioningInformationRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningInformationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningInformationRequest: %w", err)
	}
	m.log.Infof("[f1ap] PositioningInformationRequest assoc=%d", assoc)
	resp := &f1apgen.PositioningInformationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdPositioningInformationExchange), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandlePositioningActivationRequest (§8.13.10) — Class-1.
func (m *Manager) HandlePositioningActivationRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningActivationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningActivationRequest: %w", err)
	}
	m.log.Infof("[f1ap] PositioningActivationRequest assoc=%d", assoc)
	resp := &f1apgen.PositioningActivationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdPositioningActivation), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandlePositioningDeactivation (§8.13.11) — Class-2.
func (m *Manager) HandlePositioningDeactivation(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningDeactivation{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningDeactivation: %w", err)
	}
	m.log.Infof("[f1ap] PositioningDeactivation assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandlePositioningInformationUpdate (§8.13.16) — Class-2.
func (m *Manager) HandlePositioningInformationUpdate(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PositioningInformationUpdate{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PositioningInformationUpdate: %w", err)
	}
	m.log.Infof("[f1ap] PositioningInformationUpdate assoc=%d stream=%d", assoc, streamID)
	return nil
}

// HandleECIDMeasurementInitiationRequest (§8.13.12 E-CID Measurement Initiation) — Class-1.
func (m *Manager) HandleECIDMeasurementInitiationRequest(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.ECIDMeasurementInitiationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode ECIDMeasurementInitiationRequest: %w", err)
	}
	m.log.Infof("[f1ap] ECIDMeasurementInitiationRequest assoc=%d", assoc)
	resp := &f1apgen.ECIDMeasurementInitiationResponse{}
	enc, err := EncodePDU(PresentSuccessfulOutcome, int64(f1apgen.IdECIDMeasurementInitiation), CriticalityReject, resp)
	if err != nil {
		return err
	}
	return m.sendTo(assoc, streamID, enc)
}

// HandleECIDMeasurementFailureIndication (§8.13.13) — Class-2.
func (m *Manager) HandleECIDMeasurementFailureIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.ECIDMeasurementFailureIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode ECIDMeasurementFailureIndication: %w", err)
	}
	m.log.Warnf("[f1ap] ECIDMeasurementFailureIndication assoc=%d stream=%d", assoc, streamID)
	return nil
}
