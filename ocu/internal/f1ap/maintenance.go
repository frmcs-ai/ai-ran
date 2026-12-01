// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// ───── Reset (TS 38.473 §8.2.1) ──────────────────────────────────

// handleResetRequest sweeps UE context and emits Reset Acknowledge.
func (m *Manager) handleResetRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &f1apgen.Reset{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[f1ap] decode Reset: %v", err)
		return
	}
	var txID int64
	for _, ie := range req.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	// Sweep every UE bound to this assoc.
	for _, ue := range m.ues.Snapshot() {
		if ue.Assoc == assoc {
			m.ues.Remove(ue.CUUE)
		}
	}
	m.log.Infof("[f1ap] Reset Request assoc=%d txID=%d", assoc, txID)

	ack := &f1apgen.ResetAcknowledge{}
	tx := f1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, f1apgen.ResetAcknowledgeIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.ResetAcknowledgeIEsValue{
			Present:       f1apgen.ResetAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcReset, CriticalityReject, ack)
	if err != nil {
		m.log.Warnf("[f1ap] encode Reset Acknowledge: %v", err)
		return
	}
	if err := m.sendLogged(assoc, streamID, enc); err != nil {
		m.log.Warnf("[f1ap] send Reset Acknowledge: %v", err)
	}
}

// ───── UE Context Release Request (DU-initiated, §8.3.2) ──────────

func (m *Manager) handleUEContextReleaseRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &f1apgen.UEContextReleaseRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[f1ap] decode UEContextReleaseRequest: %v", err)
		return
	}
	var (
		duUEID UEID
		cuUEID UEID
	)
	for _, ie := range req.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdGNBCUUEF1APID):
			if ie.Value.GNBCUUEF1APID != nil {
				cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
			}
		}
	}
	m.log.Infof("[f1ap] UE Context Release Request assoc=%d DU-UEID=%d CU-UEID=%d", assoc, duUEID, cuUEID)
	// CU-side application is expected to honour by issuing
	// SendUEContextReleaseCommand. We surface via the existing
	// disconnect callback so orchestrators can chain a teardown.
	if cuUEID != 0 {
		if err := m.SendUEContextReleaseCommand(cuUEID, nil); err != nil {
			m.log.Warnf("[f1ap] auto-release after DU request: %v", err)
		}
	}
	_ = streamID
}

// ───── UE Context Modification Required (DU-initiated, §8.3.5) ────

func (m *Manager) handleUEContextModificationRequired(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &f1apgen.UEContextModificationRequired{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[f1ap] decode UEContextModificationRequired: %v", err)
		return
	}
	var duUEID, cuUEID UEID
	for _, ie := range req.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdGNBCUUEF1APID):
			if ie.Value.GNBCUUEF1APID != nil {
				cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
			}
		}
	}
	m.log.Infof("[f1ap] UE Context Modification Required assoc=%d DU-UEID=%d CU-UEID=%d", assoc, duUEID, cuUEID)
	_ = streamID
	// FSM bookkeeping — §8.3.5 is a DU-initiated request that the
	// CU evaluates; no state change here, just an observation
	// event so the FSM log shows the procedure happened.
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxModRequired})

	// §8.3.5: the CU confirms the DU-initiated modification. We accept
	// the DU's proposed lower-layer changes (they are already applied
	// DU-side) and echo the UE F1AP ID pair. A richer policy could
	// instead answer with UE Context Modification Refuse.
	cu := f1apgen.GNBCUUEF1APID(int64(cuUEID))
	du := f1apgen.GNBDUUEF1APID(int64(duUEID))
	confirm := &f1apgen.UEContextModificationConfirm{
		ProtocolIEs: []f1apgen.UEContextModificationConfirmIEsEntry{
			{
				Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
				Criticality: f1apgen.Criticality(CriticalityReject),
				Value: f1apgen.UEContextModificationConfirmIEsValue{
					Present:       f1apgen.UEContextModificationConfirmIEsValuePresentGNBCUUEF1APID,
					GNBCUUEF1APID: &cu,
				},
			},
			{
				Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
				Criticality: f1apgen.Criticality(CriticalityReject),
				Value: f1apgen.UEContextModificationConfirmIEsValue{
					Present:       f1apgen.UEContextModificationConfirmIEsValuePresentGNBDUUEF1APID,
					GNBDUUEF1APID: &du,
				},
			},
		},
	}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcUEContextModificationRequired, CriticalityReject, confirm)
	if err != nil {
		m.log.Warnf("[f1ap] encode UE Context Modification Confirm: %v", err)
		return
	}
	if err := m.sendLogged(assoc, streamID, enc); err != nil {
		m.log.Warnf("[f1ap] send UE Context Modification Confirm: %v", err)
	}
}

// ───── gNB-DU Configuration Update (§8.2.4) ───────────────────────

func (m *Manager) handleGNBDUConfigurationUpdate(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &f1apgen.GNBDUConfigurationUpdate{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[f1ap] decode GNBDUConfigurationUpdate: %v", err)
		return
	}
	var txID int64
	var addedCells, modifiedCells, deletedCells int
	for _, ie := range req.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdTransactionID):
			if ie.Value.TransactionID != nil {
				txID = int64(*ie.Value.TransactionID)
			}
		case int64(f1apgen.IdServedCellsToAddList):
			if ie.Value.ServedCellsToAddList != nil {
				addedCells = len(*ie.Value.ServedCellsToAddList)
			}
		case int64(f1apgen.IdServedCellsToModifyList):
			if ie.Value.ServedCellsToModifyList != nil {
				modifiedCells = len(*ie.Value.ServedCellsToModifyList)
			}
		case int64(f1apgen.IdServedCellsToDeleteList):
			if ie.Value.ServedCellsToDeleteList != nil {
				deletedCells = len(*ie.Value.ServedCellsToDeleteList)
			}
		}
	}
	m.log.Infof("[f1ap] gNB-DU Configuration Update assoc=%d txID=%d add=%d mod=%d del=%d",
		assoc, txID, addedCells, modifiedCells, deletedCells)

	ack := &f1apgen.GNBDUConfigurationUpdateAcknowledge{}
	tx := f1apgen.TransactionID(txID)
	ack.ProtocolIEs = append(ack.ProtocolIEs, f1apgen.GNBDUConfigurationUpdateAcknowledgeIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.GNBDUConfigurationUpdateAcknowledgeIEsValue{
			Present:       f1apgen.GNBDUConfigurationUpdateAcknowledgeIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcGNBDUConfigurationUpdate, CriticalityReject, ack)
	if err != nil {
		m.log.Warnf("[f1ap] encode GNBDUConfigurationUpdateAcknowledge: %v", err)
		return
	}
	if err := m.sendLogged(assoc, streamID, enc); err != nil {
		m.log.Warnf("[f1ap] send GNBDUConfigurationUpdateAcknowledge: %v", err)
	}
}

// ───── F1 Removal (§8.2.8) ───────────────────────────────────────

func (m *Manager) handleF1RemovalRequest(assoc sctp.AssocID, streamID uint16, body []byte) {
	req := &f1apgen.F1RemovalRequest{}
	if err := req.UnmarshalAPER(body); err != nil {
		m.log.Warnf("[f1ap] decode F1RemovalRequest: %v", err)
		return
	}
	var txID int64
	for _, ie := range req.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdTransactionID) && ie.Value.TransactionID != nil {
			txID = int64(*ie.Value.TransactionID)
		}
	}
	m.log.Infof("[f1ap] F1 Removal Request assoc=%d txID=%d", assoc, txID)

	resp := &f1apgen.F1RemovalResponse{}
	tx := f1apgen.TransactionID(txID)
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.F1RemovalResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.F1RemovalResponseIEsValue{
			Present:       f1apgen.F1RemovalResponseIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcF1Removal, CriticalityReject, resp)
	if err != nil {
		m.log.Warnf("[f1ap] encode F1 Removal Response: %v", err)
		return
	}
	if err := m.sendLogged(assoc, streamID, enc); err != nil {
		m.log.Warnf("[f1ap] send F1 Removal Response: %v", err)
	}
}

// ───── Originators (CU → DU) ──────────────────────────────────────

// SendGNBCUConfigurationUpdate emits a gNB-CU Configuration Update
// with a fresh transaction ID. Currently a minimal envelope; cell-
// list IEs are added by callers in service-specific helpers.
func (m *Manager) SendGNBCUConfigurationUpdate(assoc sctp.AssocID, extras []f1apgen.GNBCUConfigurationUpdateIEsEntry) error {
	if m.dus.Get(assoc) == nil {
		return ErrNoDU
	}
	upd := &f1apgen.GNBCUConfigurationUpdate{}
	tx := f1apgen.TransactionID(int64(m.nextTxID()))
	upd.ProtocolIEs = append(upd.ProtocolIEs, f1apgen.GNBCUConfigurationUpdateIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.GNBCUConfigurationUpdateIEsValue{
			Present:       f1apgen.GNBCUConfigurationUpdateIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	upd.ProtocolIEs = append(upd.ProtocolIEs, extras...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcGNBCUConfigurationUpdate, CriticalityReject, upd)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// SendPaging emits a Paging command toward the DU. `uePagingID` is
// the I-RNTI/5G-S-TMSI carried in the PagingIdentity IE; callers
// build the full struct from NAS context.
func (m *Manager) SendPaging(assoc sctp.AssocID, ueID *f1apgen.PagingIdentity, cellList *f1apgen.PagingCellList) error {
	pdu := &f1apgen.Paging{}
	if ueID != nil {
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.PagingIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdPagingIdentity),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.PagingIEsValue{
				Present:        f1apgen.PagingIEsValuePresentPagingIdentity,
				PagingIdentity: ueID,
			},
		})
	}
	if cellList != nil {
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.PagingIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdPagingCellList),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.PagingIEsValue{
				Present:        f1apgen.PagingIEsValuePresentPagingCellList,
				PagingCellList: cellList,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcPaging, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}

// SendSystemInformationDeliveryCommand commands the DU to broadcast
// the named other-SI (TS 38.473 §8.6.1). Per spec the command names
// WHICH SItype to broadcast; the SI payload itself is DU-resident and
// there is no content IE in §9.2.10.
func (m *Manager) SendSystemInformationDeliveryCommand(assoc sctp.AssocID, cellID *f1apgen.NRCGI, sibType uint8) error {
	pdu := &f1apgen.SystemInformationDeliveryCommand{}
	tx := f1apgen.TransactionID(int64(m.nextTxID()))
	pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.SystemInformationDeliveryCommandIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdTransactionID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.SystemInformationDeliveryCommandIEsValue{
			Present:       f1apgen.SystemInformationDeliveryCommandIEsValuePresentTransactionID,
			TransactionID: &tx,
		},
	})
	if cellID != nil {
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.SystemInformationDeliveryCommandIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdNRCGI),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.SystemInformationDeliveryCommandIEsValue{
				Present: f1apgen.SystemInformationDeliveryCommandIEsValuePresentNRCGI,
				NRCGI:   cellID,
			},
		})
	}
	if sibType >= 1 && sibType <= 32 {
		list := f1apgen.SItypeList{{SItype: f1apgen.SItype(sibType)}}
		pdu.ProtocolIEs = append(pdu.ProtocolIEs, f1apgen.SystemInformationDeliveryCommandIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdSItypeList),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.SystemInformationDeliveryCommandIEsValue{
				Present:    f1apgen.SystemInformationDeliveryCommandIEsValuePresentSItypeList,
				SItypeList: &list,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcSystemInfoDelivery, CriticalityReject, pdu)
	if err != nil {
		return err
	}
	return m.sendLogged(assoc, 0, enc)
}
