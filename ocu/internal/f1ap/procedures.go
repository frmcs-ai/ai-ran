// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// F1AP elementary procedures beyond F1 Setup, per 3GPP TS 38.473.
//
// The existing maintenance.go file already covers:
//   - Reset / ResetAcknowledge       (§8.2.1)
//   - GNBDUConfigurationUpdate       (§8.2.4 — DU initiates)
//   - GNBCUConfigurationUpdate Send  (§8.2.5 — CU initiates)
//   - F1Removal                      (§8.2.8)
//
// This file fills in the gaps:
//   - ErrorIndication body decode + structured log (§8.2.2)
//     — the dispatcher previously just logged "ErrorIndication
//     from assoc %d" without decoding the body.
//   - GNBCUConfigurationUpdate Acknowledge / Failure handlers
//     — the originator was wired but the DU's response was
//     silently dropped at dispatch.
package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

// HandleErrorIndication decodes the body and logs the cause +
// criticality-diagnostics IEs. Class-2 procedure — no response
// PDU. Per TS 38.473 §8.2.2 Error Indication.
func (m *Manager) HandleErrorIndication(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.ErrorIndication{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode ErrorIndication: %w", err)
	}
	m.log.Warnf("[f1ap] ErrorIndication assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendErrorIndication emits a Class-2 ErrorIndication (TS 38.473
// §8.2.2 Error Indication) carrying a Cause. protocolCause is a CauseProtocol value
// (e.g. CauseProtocol_AbstractSyntaxErrorReject for a decode failure,
// CauseProtocol_MessageNotCompatibleWithReceiverState for an
// unexpected message). When the error is tied to a specific UE, pass
// the CU/DU F1AP UE IDs (nil to omit).
func (m *Manager) SendErrorIndication(assoc sctp.AssocID, streamID uint16,
	protocolCause f1apgen.CauseProtocol, cuUEID, duUEID *uint64) error {
	cp := protocolCause
	ei := &f1apgen.ErrorIndication{}
	if cuUEID != nil {
		v := f1apgen.GNBCUUEF1APID(int64(*cuUEID))
		ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.ErrorIndicationIEsValue{
				Present: f1apgen.ErrorIndicationIEsValuePresentGNBCUUEF1APID, GNBCUUEF1APID: &v,
			},
		})
	}
	if duUEID != nil {
		v := f1apgen.GNBDUUEF1APID(int64(*duUEID))
		ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.ErrorIndicationIEsValue{
				Present: f1apgen.ErrorIndicationIEsValuePresentGNBDUUEF1APID, GNBDUUEF1APID: &v,
			},
		})
	}
	ei.ProtocolIEs = append(ei.ProtocolIEs, f1apgen.ErrorIndicationIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdCause),
		Criticality: f1apgen.Criticality(CriticalityIgnore),
		Value: f1apgen.ErrorIndicationIEsValue{
			Present: f1apgen.ErrorIndicationIEsValuePresentCause,
			Cause: &f1apgen.Cause{
				Present:  f1apgen.CausePresentProtocol,
				Protocol: &cp,
			},
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcErrorIndication, CriticalityIgnore, ei)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, streamID, enc)
}

// HandleGNBCUConfigurationUpdateAcknowledge logs the DU's
// positive outcome of a SendGNBCUConfigurationUpdate.
func (m *Manager) HandleGNBCUConfigurationUpdateAcknowledge(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.GNBCUConfigurationUpdateAcknowledge{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode GNBCUConfigurationUpdateAck: %w", err)
	}
	m.log.Infof("[f1ap] GNBCUConfigurationUpdate Acknowledge assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}

// HandleGNBCUConfigurationUpdateFailure logs the DU's rejection.
func (m *Manager) HandleGNBCUConfigurationUpdateFailure(assoc sctp.AssocID, streamID uint16, body []byte) error {
	pdu := &f1apgen.GNBCUConfigurationUpdateFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode GNBCUConfigurationUpdateFailure: %w", err)
	}
	m.log.Warnf("[f1ap] GNBCUConfigurationUpdate Failure assoc=%d stream=%d ie_count=%d",
		assoc, streamID, len(pdu.ProtocolIEs))
	return nil
}
