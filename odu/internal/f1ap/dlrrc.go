// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
)

// SendDLRRCMessage builds and transmits a DL RRC Message Transfer
// (TS 38.473 §9.2.3.2) for the given DU UE F1AP ID. The PDU is sent
// on the UE-associated SCTP stream the F1 Setup procedure bound for
// this UE; SRB ID is the target SRB (0/1/2 for SRB0/1/2, 3 for SRB3).
//
// Used by:
//
//   - the CU-side DL RRC push path (initiated by the Manager
//     reflecting a CU-CP DL RRC delivery downward to the air)
//   - test harnesses that need to inject DL RRC at the F1 layer
//
// Returns ErrNotConnected if the F1 Setup procedure hasn't completed.
func (m *Manager) SendDLRRCMessage(duUEID UEID, srbID uint8, rrcContainer []byte) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: unknown DU UE F1AP ID %d", duUEID)
	}

	duID := f1apgen.GNBDUUEF1APID(int64(duUEID))
	cuID := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	srb := f1apgen.SRBID(int64(srbID))
	container := f1apgen.RRCContainer(rrcContainer)

	pdu := &f1apgen.DLRRCMessageTransfer{}
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present:       f1apgen.DLRRCMessageTransferIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present:       f1apgen.DLRRCMessageTransferIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdSRBID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present: f1apgen.DLRRCMessageTransferIEsValuePresentSRBID,
			SRBID:   &srb,
		},
	})
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdRRCContainer),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present:      f1apgen.DLRRCMessageTransferIEsValuePresentRRCContainer,
			RRCContainer: &container,
		},
	})

	enc, err := EncodePDU(PresentInitiatingMessage, ProcDLRRCMessageTransfer, CriticalityReject, pdu)
	if err != nil {
		m.ueLogger(ctx, &srbID, nil).Errorf("[f1ap] DL RRC Message Transfer encode failed: rrc_bytes=%d error=%v",
			len(rrcContainer), err)
		return err
	}
	ueLog := m.ueLogger(ctx, &srbID, nil)
	if err := m.sendLogged(ctx.StreamID, enc); err != nil {
		ueLog.Errorf("[f1ap] DL RRC Message Transfer send failed: stream=%d pdu_bytes=%d rrc_bytes=%d error=%v",
			ctx.StreamID, len(enc), len(rrcContainer), err)
		return err
	}
	ueLog.Debugf("[f1ap] TX DL RRC Message Transfer: stream=%d pdu_bytes=%d rrc_bytes=%d",
		ctx.StreamID, len(enc), len(rrcContainer))
	return nil
}
