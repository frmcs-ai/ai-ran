// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// SendInitialULRRC originates F1AP Initial UL RRC Message Transfer
// (TS 38.473 §8.4.1 / §9.2.3.1) toward the CU-CP. It is the DU→CU leg of
// the attach: after the MAC completes Random Access and receives the
// UE's Msg3 (an UL-CCCH RRCSetupRequest) on nFAPI, the drain dispatcher
// hands the RRC container + the UE's C-RNTI here.
//
// We allocate a gNB-DU UE F1AP ID, register a UEContext keyed on it
// (carrying the C-RNTI so the eventual Msg4 can be scheduled to the right
// radio identity). Local TS 38.473 v19.3.0 clause 8.4.1 states that this
// procedure uses non-UE-associated signalling, so the initial message is sent
// on stream 0. The context already records the deterministic nonzero stream
// used once the UE-associated logical F1 connection exists. The CU replies
// with DL RRC Message Transfer (Msg4), which the existing DL-RRC handler routes
// back to the MAC.
// SendInitialULRRCFor sends the Initial UL RRC Message Transfer for a UE.
// duToCU is THIS UE's CellGroupConfig. Local TS 38.473 V19.3.0 clauses
// 9.2.3.1 and 9.3.1.26 define the DU-to-CU RRC Container carried by this
// procedure; the dedicated radio resources in that container make a
// manager-wide replacement unsafe. The caller must supply it explicitly.
func (m *Manager) SendInitialULRRCFor(cRNTI uint16, container, duToCU []byte) (UEID, error) {
	if len(container) == 0 {
		return 0, fmt.Errorf("f1ap: empty RRC container")
	}
	duID := m.ues.AllocateUEID()
	cg := append([]byte(nil), duToCU...)
	if len(cg) == 0 {
		return 0, fmt.Errorf("f1ap: per-UE DU-to-CU CellGroupConfig is required")
	}
	// Local TS 38.472 v19.0.0 clause 7 keeps a UE on one stream until
	// association failure, removal, or an explicit TNL binding update.
	// Preselect that later UE-associated stream from the configured 1..N-1
	// pool, but send this clause 8.4.1 initial/non-UE procedure on stream 0.
	streamID := ueAssociatedStream(duID, m.cfg.SCTPStreams)

	ctx := &UEContext{
		UEID:            duID,
		CRNTI:           cRNTI,
		StreamID:        streamID,
		State:           UECtxSetupSent,
		CellGroupConfig: cg,
	}
	if !m.ues.Insert(ctx) {
		return 0, fmt.Errorf("f1ap: duplicate UE ID %d", duID)
	}
	ueLog := m.ueLogger(ctx, nil, nil)
	ueLog.Debugf("[f1ap] building Initial UL RRC Message Transfer: non_ue_stream=0 assigned_ue_stream=%d rrc_bytes=%d cell_group_bytes=%d",
		streamID, len(container), len(cg))

	pdu, err := m.buildInitialULRRC(duID, cRNTI, container, cg)
	if err != nil {
		ueLog.Errorf("[f1ap] Initial UL RRC encode failed: error=%v", err)
		return 0, err
	}
	if err := m.sendLogged(0, pdu); err != nil {
		ueLog.Errorf("[f1ap] Initial UL RRC send failed: stream=0 bytes=%d error=%v", len(pdu), err)
		return 0, err
	}
	m.ueFSM(duID).Send(fsm.Event{Type: EvInitialULRRCSent})
	ueLog.Infof("[f1ap] Initial UL RRC TX queued from=DU to=CU-CP: stream=0 assigned_ue_stream=%d rrc_bytes=%d cell_group_bytes=%d",
		streamID, len(container), len(cg))
	return duID, nil
}

func ueAssociatedStream(ueID UEID, streams uint16) uint16 {
	if streams < 2 || ueID == 0 {
		return 0
	}
	return 1 + uint16((uint32(ueID)-1)%uint32(streams-1))
}

func (m *Manager) buildInitialULRRC(duID UEID, cRNTI uint16, container, duToCU []byte) ([]byte, error) {
	req := &f1apgen.InitialULRRCMessageTransfer{}
	add := func(id int64, v f1apgen.InitialULRRCMessageTransferIEsValue) {
		req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.InitialULRRCMessageTransferIEsEntry{
			Id:          f1apgen.ProtocolIEID(id),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value:       v,
		})
	}

	duUE := f1apgen.GNBDUUEF1APID(int64(duID))
	add(int64(f1apgen.IdGNBDUUEF1APID), f1apgen.InitialULRRCMessageTransferIEsValue{
		Present:       f1apgen.InitialULRRCMessageTransferIEsValuePresentGNBDUUEF1APID,
		GNBDUUEF1APID: &duUE,
	})

	nrcgi, err := m.initialNRCGI()
	if err != nil {
		return nil, err
	}
	add(int64(f1apgen.IdNRCGI), f1apgen.InitialULRRCMessageTransferIEsValue{
		Present: f1apgen.InitialULRRCMessageTransferIEsValuePresentNRCGI,
		NRCGI:   &nrcgi,
	})

	crnti := f1apgen.CRNTI(int64(cRNTI))
	add(int64(f1apgen.IdCRNTI), f1apgen.InitialULRRCMessageTransferIEsValue{
		Present: f1apgen.InitialULRRCMessageTransferIEsValuePresentCRNTI,
		CRNTI:   &crnti,
	})

	rc := f1apgen.RRCContainer(container)
	add(int64(f1apgen.IdRRCContainer), f1apgen.InitialULRRCMessageTransferIEsValue{
		Present:      f1apgen.InitialULRRCMessageTransferIEsValuePresentRRCContainer,
		RRCContainer: &rc,
	})

	// DU-to-CU RRC Container (TS 38.473 §9.2.3.1 / §9.3.1.26): the DU's
	// CellGroupConfig for this UE. The CU carries it as the RRCSetup's
	// masterCellGroup — the DU owns the radio configuration, the CU owns
	// the RRC message that delivers it.
	if len(duToCU) == 0 {
		return nil, fmt.Errorf("f1ap: per-UE DU-to-CU RRC Container is required")
	}
	du2cu := f1apgen.DUtoCURRCContainer(duToCU)
	add(int64(f1apgen.IdDUtoCURRCContainer), f1apgen.InitialULRRCMessageTransferIEsValue{
		Present:            f1apgen.InitialULRRCMessageTransferIEsValuePresentDUtoCURRCContainer,
		DUtoCURRCContainer: &du2cu,
	})

	return EncodePDU(PresentInitiatingMessage, ProcInitialULRRCMessage, CriticalityReject, req)
}

// initialNRCGI returns the NR Cell Global Identity for the DU's configured
// served cell. It fails closed instead of synthesizing a PLMN or cell ID.
func (m *Manager) initialNRCGI() (f1apgen.NRCGI, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.servedCells == nil || len(*m.servedCells) == 0 {
		return f1apgen.NRCGI{}, fmt.Errorf("f1ap: configured served cell is required for Initial UL RRC")
	}
	item := (*m.servedCells)[0].Value.GNBDUServedCellsItem
	if item == nil {
		return f1apgen.NRCGI{}, fmt.Errorf("f1ap: served-cell item is missing")
	}
	return item.ServedCellInformation.NRCGI, nil
}
