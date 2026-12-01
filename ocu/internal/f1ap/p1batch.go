// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// F1AP P1 remaining procedures, per 3GPP TS 38.473. CU-side
// originators for the procedures the DU receives:
//
//   - §8.5.1 Write-Replace Warning  (Class-1)
//   - §8.5.2 PWS Cancel             (Class-1)
//   - §8.5.3 PWS Restart Indication (Class-2 — DU originates)
//   - §8.5.4 PWS Failure Indication (Class-2 — DU originates)
//   - §8.8.1 Trace Start            (Class-2 — CU originates)
//   - §8.8.2 Deactivate Trace       (Class-2 — CU originates)
//   - §8.8.3 Cell Traffic Trace     (Class-2 — DU originates)
//
// The four warning procedures sit under §8.5 "Warning Message
// Transmission Procedures" and the three trace ones under §8.8
// "Trace Procedures" — NOT under §8.2 Interface Management, where
// §8.2.8 is F1 Removal and §8.2.9..§8.2.11 are Network Access Rate
// Reduction and the two Resource Status Reporting procedures.
//
// CU-side handlers for the DU-originated Class-2 events:
//   - HandlePWSRestartIndication
//   - HandlePWSFailureIndication
//   - HandleCellTrafficTrace
package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// SendWriteReplaceWarningRequest per §8.5.1 — CU asks DU to
// broadcast a warning message in cells. DU returns Response.
func (m *Manager) SendWriteReplaceWarningRequest(assoc sctp.AssocID) error {
	pdu := &f1apgen.WriteReplaceWarningRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcWriteReplaceWarning, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// HandleWriteReplaceWarningResponse logs the DU's confirmation.
func (m *Manager) HandleWriteReplaceWarningResponse(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.WriteReplaceWarningResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode WriteReplaceWarningResponse: %w", err)
	}
	m.log.Infof("[f1ap] WriteReplaceWarning Response assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendPWSCancelRequest per §8.5.2 — CU cancels a previously
// broadcast warning. DU returns Response.
func (m *Manager) SendPWSCancelRequest(assoc sctp.AssocID) error {
	pdu := &f1apgen.PWSCancelRequest{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcPWSCancel, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// HandlePWSCancelResponse logs the DU's confirmation.
func (m *Manager) HandlePWSCancelResponse(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PWSCancelResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PWSCancelResponse: %w", err)
	}
	m.log.Infof("[f1ap] PWSCancel Response assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandlePWSRestartIndication per §8.5.3 — DU tells CU some
// cells restarted and their PWS state needs re-broadcasting.
func (m *Manager) HandlePWSRestartIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PWSRestartIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PWSRestartIndication: %w", err)
	}
	m.log.Infof("[f1ap] PWSRestartIndication assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandlePWSFailureIndication per §8.5.4 — DU reports broadcast
// failure for one or more cells.
func (m *Manager) HandlePWSFailureIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.PWSFailureIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode PWSFailureIndication: %w", err)
	}
	m.log.Warnf("[f1ap] PWSFailureIndication assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendTraceStart per §8.8.1 — CU asks DU to start tracing.
func (m *Manager) SendTraceStart(assoc sctp.AssocID) error {
	pdu := &f1apgen.TraceStart{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcTraceStart, CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// SendDeactivateTrace per §8.8.2 — CU asks DU to stop tracing.
func (m *Manager) SendDeactivateTrace(assoc sctp.AssocID) error {
	pdu := &f1apgen.DeactivateTrace{}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcDeactivateTrace, CriticalityIgnore, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// HandleCellTrafficTrace per §8.8.3 — DU reports cell-level
// trace data.
func (m *Manager) HandleCellTrafficTrace(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.CellTrafficTrace{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode CellTrafficTrace: %w", err)
	}
	m.log.Infof("[f1ap] CellTrafficTrace assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}
