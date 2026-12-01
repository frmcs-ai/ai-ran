// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"encoding/binary"
	"fmt"

	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

type DLTunnel struct {
	DRBID uint8
	Addr  []byte
	TEID  uint32
}

// ───── inbound (DU→CU) ────────────────────────────────────────────

// handleInitialULRRCMessage processes Initial UL RRC Message Transfer
// (TS 38.473 §9.2.3.1). The DU allocates a GNBDUUEF1APID and sends the
// UE's RRC Setup Request UL container. We allocate a fresh
// GNBCUUEF1APID, bind it, and register a UEContext.
func (m *Manager) handleInitialULRRCMessage(assoc sctp.AssocID, streamID uint16, body []byte) {
	// Local TS 38.473 v19.3.0 clause 8.4.1 explicitly assigns Initial UL
	// RRC Message Transfer to non-UE-associated signalling. TS 38.472 clause
	// 7 reserves a stream pair solely for that class; this implementation's
	// non-UE pair is stream 0.
	if streamID != 0 {
		m.log.Warnf("[f1ap] reject InitialULRRCMessageTransfer on UE stream %d (TS 38.473 clause 8.4.1)", streamID)
		return
	}
	pdu := &f1apgen.InitialULRRCMessageTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode InitialULRRCMessageTransfer assoc=%d stream=%d bytes=%d: %v",
			assoc, streamID, len(body), err)
		return
	}
	var (
		duUEID   UEID
		hasCRNTI bool
		cRNTI    uint16
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdCRNTI):
			hasCRNTI = ie.Value.CRNTI != nil
			if hasCRNTI {
				cRNTI = uint16(int64(*ie.Value.CRNTI))
			}
		}
	}
	if duUEID == 0 {
		m.log.Warnf("[f1ap] InitialULRRC from assoc %d: missing GNBDUUEF1APID", assoc)
		return
	}
	// Track the DU association even absent a full F1 Setup exchange (the
	// dev-loopback O-DU goes straight to Initial UL RRC), so the CU can
	// target it for DU-addressed procedures like F1AP Paging.
	m.dus.Track(assoc)
	cuUEID := m.ues.AllocateCUUEID()
	ctx := &UEContext{
		CUUE:  cuUEID,
		DUUE:  duUEID,
		Assoc: assoc,
		// Initial UL itself is non-UE-associated. Both in-tree peers derive
		// the stable later UE stream from the DU UE identity and the explicitly
		// configured/negotiated stream pool, allowing the immediate DL RRC
		// response to use a UE-associated stream.
		StreamID: ueAssociatedStream(duUEID, m.cfg.SCTPStreams),
		State:    UECtxIdle,
	}
	if hasCRNTI {
		ctx.logCRNTI = &cRNTI
	}
	if !m.ues.Insert(ctx) {
		m.log.Warnf("[f1ap] duplicate CU UE ID %d", cuUEID)
		return
	}
	duID, cuID := uint32(duUEID), uint32(cuUEID)
	eventContext := logpkg.EventContext{DUUEF1APID: &duID, CUUEF1APID: &cuID}
	if hasCRNTI {
		eventContext.RNTI = &cRNTI
	}
	ueLog, err := logpkg.WithContext(logpkg.Module(m.log, "f1ap.ue"), eventContext)
	if err != nil {
		m.log.Errorf("[f1ap] Initial UL RRC context: %v", err)
		return
	}
	ueLog.Infof("[f1ap] InitialULRRCMessageTransfer accepted assoc=%d stream=%d rrc_bytes=%d du_to_cu_bytes=%d",
		assoc, streamID, rrcContainerLength(pdu.ProtocolIEs), duToCURRCContainerLength(pdu.ProtocolIEs))
	if m.rrc != nil {
		if sink, ok := m.rrc.(interface{ SetUELogIdentity(uint32, uint32, *uint16) }); ok {
			sink.SetUELogIdentity(cuID, duID, eventContext.RNTI)
		}
		var container, duToCU []byte
		for _, ie := range pdu.ProtocolIEs {
			switch int64(ie.Id) {
			case int64(f1apgen.IdRRCContainer):
				if ie.Value.RRCContainer != nil {
					container = []byte(*ie.Value.RRCContainer)
				}
			case int64(f1apgen.IdDUtoCURRCContainer):
				if ie.Value.DUtoCURRCContainer != nil {
					duToCU = []byte(*ie.Value.DUtoCURRCContainer)
				}
			}
		}
		// TS 38.473 §9.3.1.26: the DU-to-CU RRC Container carries the
		// DU's CellGroupConfig — record it BEFORE the setup event so the
		// RRCSetup this triggers carries it as masterCellGroup.
		if len(duToCU) > 0 {
			if s, ok := m.rrc.(interface{ SetCellGroupConfig(uint32, []byte) }); ok {
				s.SetCellGroupConfig(uint32(cuUEID), duToCU)
			}
		}
		m.rrc.HandleULMessage(uint32(cuUEID), 0, container)
	}
}

func ueAssociatedStream(ueID UEID, streams uint16) uint16 {
	if streams < 2 || ueID == 0 {
		return 0
	}
	return 1 + uint16((uint32(ueID)-1)%uint32(streams-1))
}

// handleULRRCMessageTransfer processes UL RRC Message Transfer (TS 38.473
// clause 9.2.3.3). Local TS 38.472 v19.0.0 clause 7 keeps one UE on one
// SCTP association/stream until failure/removal or an explicit TNL binding
// update; this implementation has no implicit rebind.
func (m *Manager) handleULRRCMessageTransfer(assoc sctp.AssocID, streamID uint16, body []byte) {
	if streamID == 0 {
		m.log.Warnf("[f1ap] reject ULRRCMessageTransfer on non-UE stream 0 (TS 38.472 clause 7)")
		return
	}
	pdu := &f1apgen.ULRRCMessageTransfer{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode ULRRCMessageTransfer assoc=%d stream=%d bytes=%d: %v",
			assoc, streamID, len(body), err)
		return
	}
	var (
		duUEID UEID
		srbID  uint8
		nBytes int
	)
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdSRBID):
			if ie.Value.SRBID != nil {
				srbID = uint8(int64(*ie.Value.SRBID))
			}
		case int64(f1apgen.IdRRCContainer):
			if ie.Value.RRCContainer != nil {
				nBytes = len(*ie.Value.RRCContainer)
			}
		}
	}
	if ctx := m.ues.ByDU(assoc, duUEID); ctx != nil && ctx.StreamID != streamID {
		m.log.Warnf("[f1ap] reject DU-UEID=%d stream move %d to %d on assoc %d without TNL binding update",
			duUEID, ctx.StreamID, streamID, assoc)
		return
	}
	if ctx := m.ues.ByDU(assoc, duUEID); ctx != nil {
		cuID, duID := uint32(ctx.CUUE), uint32(ctx.DUUE)
		ueLog, err := logpkg.WithContext(logpkg.Module(m.log, "f1ap.ue"), logpkg.EventContext{
			CUUEF1APID: &cuID, DUUEF1APID: &duID, SRBID: &srbID, RNTI: ctx.logCRNTI,
		})
		if err != nil {
			m.log.Errorf("[f1ap] build UL RRC log context: %v", err)
		} else {
			ueLog.Debugf("[f1ap] ULRRCMessageTransfer received assoc=%d stream=%d rrc_bytes=%d",
				assoc, streamID, nBytes)
		}
	} else {
		m.log.Warnf("[f1ap] ULRRCMessageTransfer for unknown UE assoc=%d stream=%d du_ue_f1ap_id=%d",
			assoc, streamID, duUEID)
	}
	if m.rrc != nil {
		ctx := m.ues.ByDU(assoc, duUEID)
		if ctx != nil {
			var container []byte
			for _, ie := range pdu.ProtocolIEs {
				if int64(ie.Id) == int64(f1apgen.IdRRCContainer) && ie.Value.RRCContainer != nil {
					container = []byte(*ie.Value.RRCContainer)
					break
				}
			}
			if p, ok := m.rrc.(interface {
				HandleULPDCPMessage(uint32, uint8, []byte) bool
			}); ok {
				p.HandleULPDCPMessage(uint32(ctx.CUUE), srbID, container)
			} else {
				m.rrc.HandleULMessage(uint32(ctx.CUUE), srbID, container)
			}
		}
	}
}

// handleUEContextSetupResponse confirms the UE Context Setup we sent.
func (m *Manager) handleUEContextSetupResponse(assoc sctp.AssocID, body []byte) {
	pdu := &f1apgen.UEContextSetupResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode UEContextSetupResponse assoc=%d bytes=%d: %v", assoc, len(body), err)
		return
	}
	var cuUEID UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdGNBCUUEF1APID) && ie.Value.GNBCUUEF1APID != nil {
			cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
		}
	}
	// Drive the per-UE FSM so it cancels T_UeCtxSetup + transitions
	// to CONFIGURED. The FSM's onUeConfigured callback logs the
	// transition; we keep the existing direct log for context.
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxSetupResponse})
	m.ueLog(cuUEID).Infof("[f1ap] UEContextSetup completed assoc=%d", assoc)
}

func (m *Manager) handleUEContextSetupFailure(assoc sctp.AssocID, body []byte) {
	pdu := &f1apgen.UEContextSetupFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode UEContextSetupFailure assoc=%d bytes=%d: %v", assoc, len(body), err)
		return
	}
	var cuUEID UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdGNBCUUEF1APID) && ie.Value.GNBCUUEF1APID != nil {
			cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
		}
	}
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxSetupFailure})
	m.ueLog(cuUEID).Warnf("[f1ap] UEContextSetup rejected assoc=%d", assoc)
}

func (m *Manager) handleUEContextReleaseComplete(assoc sctp.AssocID, body []byte) {
	pdu := &f1apgen.UEContextReleaseComplete{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode UEContextReleaseComplete assoc=%d bytes=%d: %v", assoc, len(body), err)
		return
	}
	var cuUEID UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdGNBCUUEF1APID) && ie.Value.GNBCUUEF1APID != nil {
			cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
		}
	}
	// FSM transitions to RELEASED + fires onUeReleased which calls
	// m.ues.Remove + drops the FSM. Don't double-remove here.
	ueLog := m.ueLog(cuUEID)
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxReleaseComplete})
	ueLog.Infof("[f1ap] UEContextRelease completed assoc=%d", assoc)
}

func (m *Manager) handleUEContextModificationResponse(assoc sctp.AssocID, body []byte) {
	pdu := &f1apgen.UEContextModificationResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode UEContextModificationResponse assoc=%d bytes=%d: %v", assoc, len(body), err)
		return
	}
	var cuUEID UEID
	var duCellGroup []byte
	var dlTunnels []DLTunnel
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdGNBCUUEF1APID) && ie.Value.GNBCUUEF1APID != nil {
			cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
		} else if int64(ie.Id) == int64(f1apgen.IdDUtoCURRCInformation) && ie.Value.DUtoCURRCInformation != nil {
			duCellGroup = append([]byte(nil), ie.Value.DUtoCURRCInformation.CellGroupConfig...)
		} else if int64(ie.Id) == int64(f1apgen.IdDRBsSetupModList) && ie.Value.DRBsSetupModList != nil {
			for _, entry := range *ie.Value.DRBsSetupModList {
				item := entry.Value.DRBsSetupModItem
				if item == nil || len(item.DLUPTNLInformationToBeSetupList) == 0 {
					continue
				}
				gt := item.DLUPTNLInformationToBeSetupList[0].DLUPTNLInformation.GTPTunnel
				if gt == nil || len(gt.GTPTEID) != 4 || (len(gt.TransportLayerAddress.Bytes) != 4 && len(gt.TransportLayerAddress.Bytes) != 16) {
					continue
				}
				dlTunnels = append(dlTunnels, DLTunnel{DRBID: uint8(item.DRBID), Addr: append([]byte(nil), gt.TransportLayerAddress.Bytes...), TEID: binary.BigEndian.Uint32(gt.GTPTEID)})
			}
		}
	}
	if len(duCellGroup) == 0 {
		m.ueLog(cuUEID).Errorf("[f1ap] UEContextModificationResponse rejected: DU-to-CU CellGroupConfig is missing")
		m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxModFailure})
		return
	}
	if s, ok := m.rrc.(interface{ SetPendingCellGroupConfig(uint32, []byte) }); ok {
		s.SetPendingCellGroupConfig(uint32(cuUEID), duCellGroup)
	} else {
		m.ueLog(cuUEID).Errorf("[f1ap] UEContextModificationResponse rejected: RRC does not accept DU CellGroupConfig updates")
		m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxModFailure})
		return
	}
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxModResponse})
	m.ueLog(cuUEID).Infof("[f1ap] UEContextModification completed assoc=%d cell_group_bytes=%d", assoc, len(duCellGroup))
	if cb := m.snapshotUEContextModificationComplete(); cb != nil {
		cb(cuUEID, dlTunnels)
	}
}

func (m *Manager) handleUEContextModificationFailure(assoc sctp.AssocID, body []byte) {
	pdu := &f1apgen.UEContextModificationFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[f1ap] decode UEContextModificationFailure assoc=%d bytes=%d: %v", assoc, len(body), err)
		return
	}
	var cuUEID UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdGNBCUUEF1APID) && ie.Value.GNBCUUEF1APID != nil {
			cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
		}
	}
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxModFailure})
	m.ueLog(cuUEID).Warnf("[f1ap] UEContextModification rejected assoc=%d", assoc)
}

// ───── outbound (CU→DU) ────────────────────────────────────────────

// SendUEContextSetupRequest sends a UEContextSetupRequest for the given
// CU UE ID. `body` IEs beyond the two F1AP IDs (SRBs, DRBs, RRC
// container) are added by callers in service-specific helpers when
// they exist; this minimal form is good enough for handshake test.
func (m *Manager) SendUEContextSetupRequest(cuUEID UEID, extraIEs []f1apgen.UEContextSetupRequestIEsEntry) error {
	ctx := m.ues.Get(cuUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: unknown CU UE ID %d", cuUEID)
	}
	req := &f1apgen.UEContextSetupRequest{}
	cuID := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextSetupRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextSetupRequestIEsValue{
			Present:       f1apgen.UEContextSetupRequestIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	if ctx.DUUE != 0 {
		duID := f1apgen.GNBDUUEF1APID(int64(ctx.DUUE))
		req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextSetupRequestIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.UEContextSetupRequestIEsValue{
				Present:       f1apgen.UEContextSetupRequestIEsValuePresentGNBDUUEF1APID,
				GNBDUUEF1APID: &duID,
			},
		})
	}
	req.ProtocolIEs = append(req.ProtocolIEs, extraIEs...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEContextSetup, CriticalityReject, req)
	if err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] encode UEContextSetupRequest: %v", err)
		return err
	}
	if err := m.sendLogged(ctx.Assoc, ctx.StreamID, enc); err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] send UEContextSetupRequest assoc=%d stream=%d bytes=%d: %v",
			ctx.Assoc, ctx.StreamID, len(enc), err)
		return err
	}
	// Post EvUeCtxSetupSend to drive IDLE → SETUP_SENT + arm
	// T_UeCtxSetup. The FSM's onUeError fires if the response
	// doesn't arrive in time.
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxSetupSend})
	m.ueLog(cuUEID).Debugf("[f1ap] UEContextSetupRequest TX queued from=CU-CP to=DU assoc=%d stream=%d bytes=%d ie_count=%d",
		ctx.Assoc, ctx.StreamID, len(enc), len(req.ProtocolIEs))
	return nil
}

// SendUEContextReleaseCommand emits Release Command toward the DU.
func (m *Manager) SendUEContextReleaseCommand(cuUEID UEID, cause *f1apgen.Cause) error {
	ctx := m.ues.Get(cuUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: unknown CU UE ID %d", cuUEID)
	}
	cmd := &f1apgen.UEContextReleaseCommand{}
	cuID := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	duID := f1apgen.GNBDUUEF1APID(int64(ctx.DUUE))
	cmd.ProtocolIEs = append(cmd.ProtocolIEs, f1apgen.UEContextReleaseCommandIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextReleaseCommandIEsValue{
			Present:       f1apgen.UEContextReleaseCommandIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	cmd.ProtocolIEs = append(cmd.ProtocolIEs, f1apgen.UEContextReleaseCommandIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextReleaseCommandIEsValue{
			Present:       f1apgen.UEContextReleaseCommandIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	if cause != nil {
		cmd.ProtocolIEs = append(cmd.ProtocolIEs, f1apgen.UEContextReleaseCommandIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdCause),
			Criticality: f1apgen.Criticality(CriticalityIgnore),
			Value: f1apgen.UEContextReleaseCommandIEsValue{
				Present: f1apgen.UEContextReleaseCommandIEsValuePresentCause,
				Cause:   cause,
			},
		})
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEContextRelease, CriticalityReject, cmd)
	if err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] encode UEContextReleaseCommand: %v", err)
		return err
	}
	if err := m.sendLogged(ctx.Assoc, ctx.StreamID, enc); err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] send UEContextReleaseCommand assoc=%d stream=%d bytes=%d: %v",
			ctx.Assoc, ctx.StreamID, len(enc), err)
		return err
	}
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxReleaseSend})
	m.ueLog(cuUEID).Debugf("[f1ap] UEContextReleaseCommand TX queued from=CU-CP to=DU assoc=%d stream=%d bytes=%d cause_present=%t",
		ctx.Assoc, ctx.StreamID, len(enc), cause != nil)
	return nil
}

// SendUEContextModificationRequest emits Modification Request toward
// the DU. Extra IEs (DRBs to add/release, RRC reconfiguration, etc.)
// are supplied by callers.
func (m *Manager) SendUEContextModificationRequest(cuUEID UEID, extraIEs []f1apgen.UEContextModificationRequestIEsEntry) error {
	ctx := m.ues.Get(cuUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: unknown CU UE ID %d", cuUEID)
	}
	req := &f1apgen.UEContextModificationRequest{}
	cuID := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	duID := f1apgen.GNBDUUEF1APID(int64(ctx.DUUE))
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextModificationRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationRequestIEsValue{
			Present:       f1apgen.UEContextModificationRequestIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	req.ProtocolIEs = append(req.ProtocolIEs, f1apgen.UEContextModificationRequestIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationRequestIEsValue{
			Present:       f1apgen.UEContextModificationRequestIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	req.ProtocolIEs = append(req.ProtocolIEs, extraIEs...)
	enc, err := EncodePDU(PresentInitiatingMessage, ProcUEContextModification, CriticalityReject, req)
	if err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] encode UEContextModificationRequest: %v", err)
		return err
	}
	if err := m.sendLogged(ctx.Assoc, ctx.StreamID, enc); err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] send UEContextModificationRequest assoc=%d stream=%d bytes=%d: %v",
			ctx.Assoc, ctx.StreamID, len(enc), err)
		return err
	}
	m.ueFSM(cuUEID).Send(fsm.Event{Type: EvUeCtxModSend})
	m.ueLog(cuUEID).Debugf("[f1ap] UEContextModificationRequest TX queued from=CU-CP to=DU assoc=%d stream=%d bytes=%d ie_count=%d",
		ctx.Assoc, ctx.StreamID, len(enc), len(req.ProtocolIEs))
	return nil
}

// SendDLRRCMessageTransfer pushes one RRC PDU on a given SRB toward
// the DU for delivery to the UE.
func (m *Manager) SendDLRRCMessageTransfer(cuUEID UEID, srbID uint8, rrcPDU []byte) error {
	ctx := m.ues.Get(cuUEID)
	if ctx == nil {
		return fmt.Errorf("f1ap: unknown CU UE ID %d", cuUEID)
	}
	if ctx.DUUE == 0 {
		return fmt.Errorf("f1ap: CU-UEID %d has no bound DU-UEID yet", cuUEID)
	}
	dl := &f1apgen.DLRRCMessageTransfer{}
	cuID := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	duID := f1apgen.GNBDUUEF1APID(int64(ctx.DUUE))
	srb := f1apgen.SRBID(int64(srbID))
	cont := f1apgen.RRCContainer(rrcPDU)
	dl.ProtocolIEs = append(dl.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present:       f1apgen.DLRRCMessageTransferIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	dl.ProtocolIEs = append(dl.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present:       f1apgen.DLRRCMessageTransferIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	dl.ProtocolIEs = append(dl.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdSRBID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present: f1apgen.DLRRCMessageTransferIEsValuePresentSRBID,
			SRBID:   &srb,
		},
	})
	dl.ProtocolIEs = append(dl.ProtocolIEs, f1apgen.DLRRCMessageTransferIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdRRCContainer),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.DLRRCMessageTransferIEsValue{
			Present:      f1apgen.DLRRCMessageTransferIEsValuePresentRRCContainer,
			RRCContainer: &cont,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcDLRRCMessageTransfer, CriticalityReject, dl)
	if err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] encode DLRRCMessageTransfer srb=%d rrc_bytes=%d: %v", srbID, len(rrcPDU), err)
		return err
	}
	if err := m.sendLogged(ctx.Assoc, ctx.StreamID, enc); err != nil {
		m.ueLog(cuUEID).Errorf("[f1ap] send DLRRCMessageTransfer assoc=%d stream=%d srb=%d bytes=%d: %v",
			ctx.Assoc, ctx.StreamID, srbID, len(enc), err)
		return err
	}
	logSRBID := srbID
	logCUID, logDUID := uint32(ctx.CUUE), uint32(ctx.DUUE)
	ueLog, err := logpkg.WithContext(logpkg.Module(m.log, "f1ap.ue"), logpkg.EventContext{
		CUUEF1APID: &logCUID, DUUEF1APID: &logDUID, SRBID: &logSRBID,
	})
	if err != nil {
		m.log.Errorf("[f1ap] build DL RRC log context: %v", err)
	} else {
		ueLog.Debugf("[f1ap] DLRRCMessageTransfer TX queued from=CU-CP to=DU assoc=%d stream=%d rrc_bytes=%d wire_bytes=%d",
			ctx.Assoc, ctx.StreamID, len(rrcPDU), len(enc))
	}
	return nil
}

// dropAssoc tears down all UEs bound to an SCTP association. Wired
// to sctp.Server.OnDrop so DU disconnects don't leak UE context.
//
// Routes via the per-UE FSM (EvF1AssocLost) so any in-flight
// procedure cancels its guard timer cleanly before the UE record
// is dropped from m.ues. onUeReleased then removes the UE + tears
// down the FSM.
func (m *Manager) dropAssoc(assoc sctp.AssocID) {
	droppedUEs := 0
	for _, ue := range m.ues.Snapshot() {
		if ue.Assoc == assoc {
			droppedUEs++
		}
	}
	m.dropUEsOnAssoc(assoc)
	m.dus.Drop(assoc)
	m.connected.Store(m.dus.Count() > 0)
	m.log.Warnf("[f1ap] association lost assoc=%d released_ues=%d remaining_dus=%d",
		assoc, droppedUEs, m.dus.Count())
	m.fireDUDisconnected(assoc)
}

func (m *Manager) ueLog(cuUEID UEID) logpkg.Logger {
	ctx := m.ues.Get(cuUEID)
	cuID := uint32(cuUEID)
	eventContext := logpkg.EventContext{CUUEF1APID: &cuID}
	if ctx != nil {
		duID := uint32(ctx.DUUE)
		eventContext.DUUEF1APID = &duID
		eventContext.RNTI = ctx.logCRNTI
	}
	child, err := logpkg.WithContext(logpkg.Module(m.log, "f1ap.ue"), eventContext)
	if err != nil {
		m.log.Errorf("[f1ap] build UE log context: %v", err)
		return m.log.With("context_error", "ue")
	}
	return child
}

func rrcContainerLength(ies []f1apgen.InitialULRRCMessageTransferIEsEntry) int {
	for _, ie := range ies {
		if int64(ie.Id) == int64(f1apgen.IdRRCContainer) && ie.Value.RRCContainer != nil {
			return len(*ie.Value.RRCContainer)
		}
	}
	return 0
}

func duToCURRCContainerLength(ies []f1apgen.InitialULRRCMessageTransferIEsEntry) int {
	for _, ie := range ies {
		if int64(ie.Id) == int64(f1apgen.IdDUtoCURRCContainer) && ie.Value.DUtoCURRCContainer != nil {
			return len(*ie.Value.DUtoCURRCContainer)
		}
	}
	return 0
}
