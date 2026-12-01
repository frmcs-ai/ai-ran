// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"encoding/binary"
	"fmt"
	"net"
	"sync"
	"sync/atomic"

	runtime "github.com/makemytechnology/asn1go/pkg/runtime"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
)

// UEID is the gNB-DU-assigned UE identity used to multiplex UE-associated
// F1AP signalling onto this implementation's configured UE streams.
type UEID uint32

// UEContext is the per-UE state the F1AP layer keeps.
type UEContext struct {
	UEID  UEID   // gNB-DU UE F1AP ID
	CUUE  UEID   // gNB-CU UE F1AP ID (assigned by CU after setup)
	CRNTI uint16 // the UE's C-RNTI (from the RA'd radio side); used to
	//              target DL (Msg4) on nFAPI once the C MAC has a context
	StreamID uint16 // SCTP stream the CU has bound this UE to
	State    uint8  // see UECtx* below

	// Exact configured per-UE container sent in Initial UL RRC. It is kept
	// so UE Context Setup Response returns the same radio allocation.
	CellGroupConfig []byte

	// SCGID is the secondary cell group this UE is bound to when
	// the RIC commands dual connectivity (E2SM-RC Style-5,
	// Ph 66). Zero = no SCG.
	SCGID uint32
}

const (
	UECtxIdle uint8 = iota
	UECtxSetupSent
	UECtxConfigured
	UECtxModifying
	UECtxReleasing
	UECtxReleased
)

// UETable is the per-Manager UE catalogue.
type UETable struct {
	mu     sync.RWMutex
	all    map[UEID]*UEContext
	byCUUE map[UEID]*UEContext
	nextID uint32
}

func newUETable() *UETable {
	return &UETable{all: make(map[UEID]*UEContext), byCUUE: make(map[UEID]*UEContext)}
}

// AllocateUEID returns a fresh gNB-DU UE F1AP ID. Allocation is
// monotonic (32-bit) and not reused for the lifetime of the table.
func (t *UETable) AllocateUEID() UEID {
	return UEID(atomic.AddUint32(&t.nextID, 1))
}

func (t *UETable) Insert(c *UEContext) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.all[c.UEID]; ok {
		return false
	}
	t.all[c.UEID] = c
	if c.CUUE != 0 {
		t.byCUUE[c.CUUE] = c
	}
	return true
}

func (t *UETable) BindCUID(duID, cuID UEID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.all[duID]
	if !ok {
		return false
	}
	c.CUUE = cuID
	t.byCUUE[cuID] = c
	return true
}

func (t *UETable) Get(id UEID) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.all[id]
}

func (t *UETable) ByCUID(cuID UEID) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byCUUE[cuID]
}

// ByCRNTI returns the UE context bound to a given C-RNTI, or nil. Used
// by the nFAPI drain to route UL DCCH (SRB1/2) traffic — which arrives
// keyed on the radio C-RNTI — back to the F1AP UE it belongs to. The
// C-RNTI was captured when Initial UL RRC allocated the context.
func (t *UETable) ByCRNTI(cRNTI uint16) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for _, c := range t.all {
		if c.CRNTI == cRNTI {
			return c
		}
	}
	return nil
}

func (t *UETable) Remove(id UEID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.all[id]; ok {
		delete(t.byCUUE, c.CUUE)
		delete(t.all, id)
	}
}

// Reset drops every UE context. Used by Reset (TS 38.473 §8.2.1)
// when the spec mandates wiping all UE state.
func (t *UETable) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.all = make(map[UEID]*UEContext)
	t.byCUUE = make(map[UEID]*UEContext)
}

func (t *UETable) Snapshot() []*UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]*UEContext, 0, len(t.all))
	for _, c := range t.all {
		cc := *c
		cc.CellGroupConfig = append([]byte(nil), c.CellGroupConfig...)
		out = append(out, &cc)
	}
	return out
}

func (t *UETable) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.all)
}

// ───── handlers (TS 38.473 §8.3) ──────────────────────────────────

// HandleInitialULRRCMessage rejects the invalid CU→DU direction while preserving
// the former internal API for callers. Local TS 38.473 v19.3.0 clause 8.4.1
// defines Initial UL RRC Message Transfer as a DU-initiated procedure toward the CU.
func (m *Manager) HandleInitialULRRCMessage(streamID uint16, _ []byte) (*UEContext, error) {
	return nil, fmt.Errorf("f1ap: reject CU-to-DU InitialULRRCMessageTransfer on stream %d (TS 38.473 clause 8.4.1)", streamID)
}

// HandleUEContextSetup processes UE Context Setup Request from the
// CU. We bind gNB-CU UE F1AP ID, mark Configured, and reply with a
// UEContextSetupResponse.
func (m *Manager) HandleUEContextSetup(streamID uint16, body []byte) error {
	pdu := &f1apgen.UEContextSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode UEContextSetupRequest: %w", err)
	}
	var (
		duUEID, cuUEID UEID
	)
	for _, ie := range pdu.ProtocolIEs {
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
	ctx := m.ues.Get(duUEID)
	if ctx == nil {
		/* This implementation has not decoded the CU-to-DU RRC Information
		   needed to construct a CU-initiated UE's dedicated DU resources.
		   Local TS 38.473 V19.3.0 clause 8.3.1 requires the DU to establish
		   the requested context and return its exact CellGroupConfig. Refuse
		   rather than allocate an empty context and acknowledge resources that
		   were never configured. */
		return fmt.Errorf("f1ap: UE Context Setup for unknown gNB-DU UE F1AP ID %d is unsupported without an established per-UE CellGroupConfig", duUEID)
	}
	m.ues.BindCUID(ctx.UEID, cuUEID)
	ueLog := m.ueLogger(ctx, nil, nil)
	ueLog.Debugf("[f1ap] RX UE Context Setup Request: stream=%d body_bytes=%d existing_cell_group_bytes=%d",
		streamID, len(body), len(ctx.CellGroupConfig))
	// Drive FSM IDLE/INIT_SENT → CONFIGURED via Request → Response.
	m.ueFSM(ctx.UEID).Send(fsm.Event{Type: EvUeCtxSetupRequest})
	if err := m.sendUEContextSetupResponse(streamID, ctx); err != nil {
		ueLog.Errorf("[f1ap] UE Context Setup Response failed: stream=%d error=%v", streamID, err)
		return err
	}
	m.ueFSM(ctx.UEID).Send(fsm.Event{Type: EvUeCtxSetupResponse})
	ueLog.Infof("[f1ap] UE Context Setup completed: stream=%d cell_group_bytes=%d state=CONFIGURED",
		streamID, len(ctx.CellGroupConfig))
	return nil
}

func (m *Manager) sendUEContextSetupResponse(streamID uint16, ctx *UEContext) error {
	resp := &f1apgen.UEContextSetupResponse{}
	duID := f1apgen.GNBDUUEF1APID(int64(ctx.UEID))
	cuID := f1apgen.GNBCUUEF1APID(int64(ctx.CUUE))
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextSetupResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextSetupResponseIEsValue{
			Present:       f1apgen.UEContextSetupResponseIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextSetupResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextSetupResponseIEsValue{
			Present:       f1apgen.UEContextSetupResponseIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	// TS 38.473 8.3.1: "the CellGroupConfig IE shall transparently be
	// signaled to the UE". Preserve the exact configured per-UE bytes;
	// substituting the cell-wide template would change dedicated PUCCH/SR
	// resources after the Initial UL RRC transaction.
	cgc := append([]byte(nil), ctx.CellGroupConfig...)
	if len(cgc) == 0 {
		return fmt.Errorf("f1ap: per-UE CellGroupConfig is required for UE Context Setup Response")
	}
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextSetupResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdDUtoCURRCInformation),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextSetupResponseIEsValue{
			Present: f1apgen.UEContextSetupResponseIEsValuePresentDUtoCURRCInformation,
			DUtoCURRCInformation: &f1apgen.DUtoCURRCInformation{
				CellGroupConfig: f1apgen.CellGroupConfig(cgc),
			},
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcUEContextSetup, CriticalityReject, resp)
	if err != nil {
		return err
	}
	m.ueLogger(ctx, nil, nil).Debugf("[f1ap] TX UE Context Setup Response: stream=%d bytes=%d cell_group_bytes=%d",
		streamID, len(enc), len(cgc))
	return m.sendLogged(streamID, enc)
}

// HandleUEContextRelease processes UE Context Release Command and
// emits Release Complete.
func (m *Manager) HandleUEContextRelease(streamID uint16, body []byte) error {
	pdu := &f1apgen.UEContextReleaseCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode UEContextReleaseCommand: %w", err)
	}
	var duUEID UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(f1apgen.IdGNBDUUEF1APID) && ie.Value.GNBDUUEF1APID != nil {
			duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
		}
	}
	ctx := m.ues.Get(duUEID)
	ueLog := m.ueLoggerByID(duUEID, nil, nil)
	ueLog.Debugf("[f1ap] RX UE Context Release Command: stream=%d body_bytes=%d", streamID, len(body))
	mc := m.ueFSM(duUEID)
	mc.Send(fsm.Event{Type: EvUeCtxReleaseCommand})
	m.mu.Lock()
	gate := m.gate
	m.mu.Unlock()
	if gate != nil {
		gate.ReleaseUE()
	}
	if err := m.sendUEContextReleaseComplete(streamID, duUEID); err != nil {
		ueLog.Errorf("[f1ap] UE Context Release Complete failed: stream=%d error=%v", streamID, err)
		return err
	}
	// FSM transitions REL_SENT → RELEASED via onUeReleased, which
	// removes the UE from m.ues and tears down the FSM.
	mc.Send(fsm.Event{Type: EvUeCtxReleaseComplete})
	ueLog.Infof("[f1ap] UE Context Release completed: stream=%d previous_state=%d", streamID, func() uint8 {
		if ctx == nil {
			return 0
		}
		return ctx.State
	}())
	return nil
}

func (m *Manager) sendUEContextReleaseComplete(streamID uint16, duUEID UEID) error {
	resp := &f1apgen.UEContextReleaseComplete{}
	duID := f1apgen.GNBDUUEF1APID(int64(duUEID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextReleaseCompleteIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextReleaseCompleteIEsValue{
			Present:       f1apgen.UEContextReleaseCompleteIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcUEContextRelease, CriticalityReject, resp)
	if err != nil {
		return err
	}
	m.ueLoggerByID(duUEID, nil, nil).Debugf("[f1ap] TX UE Context Release Complete: stream=%d bytes=%d", streamID, len(enc))
	return m.sendLogged(streamID, enc)
}

// HandleUEContextModification processes UE Context Modification Request.
// Skeletons the response — full IE catalogue work is still TBD;
// success outcome with just the two F1AP IDs is enough for handshake
// conformance.
func (m *Manager) HandleUEContextModification(streamID uint16, body []byte) error {
	pdu := &f1apgen.UEContextModificationRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("f1ap: decode UEContextModificationRequest: %w", err)
	}
	var duUEID, cuUEID UEID
	var drbList *f1apgen.DRBsToBeSetupModList
	var releaseList *f1apgen.DRBsToBeReleasedList
	for _, ie := range pdu.ProtocolIEs {
		switch int64(ie.Id) {
		case int64(f1apgen.IdGNBDUUEF1APID):
			if ie.Value.GNBDUUEF1APID != nil {
				duUEID = UEID(int64(*ie.Value.GNBDUUEF1APID))
			}
		case int64(f1apgen.IdGNBCUUEF1APID):
			if ie.Value.GNBCUUEF1APID != nil {
				cuUEID = UEID(int64(*ie.Value.GNBCUUEF1APID))
			}
		case int64(f1apgen.IdDRBsToBeSetupModList):
			drbList = ie.Value.DRBsToBeSetupModList
		case int64(f1apgen.IdDRBsToBeReleasedList):
			releaseList = ie.Value.DRBsToBeReleasedList
		}
	}
	ueLog := m.ueLoggerByID(duUEID, nil, nil)
	ueLog.Debugf("[f1ap] RX UE Context Modification Request: stream=%d body_bytes=%d drbs_to_setup=%d",
		streamID, len(body), func() int {
			if drbList == nil {
				return 0
			}
			return len(*drbList)
		}())
	// DRB(s) being set up carry the CU-UP's F1-U UL tunnel: hand each to the
	// DRB tunnel sink so the DU allocates a local F1-U TEID + binds the
	// remote, enabling UL F1-U egress of the reassembled DRB SDUs.
	var drbResults []DRBSetupResult
	if drbList != nil {
		var err error
		drbResults, err = m.bindDRBTunnels(duUEID, *drbList)
		if err != nil {
			ueLog.Errorf("[f1ap] UE Context Modification DRB setup failed: error=%v", err)
			return fmt.Errorf("f1ap: configure DRBs for DU UE %d: %w", duUEID, err)
		}
	}
	// DRBs to Be Released (TS 38.473 8.3.4): each one's RLC entity, its
	// logical channel in the scheduler and its F1-U tunnel go; the UE is
	// told to release the RLC bearer in the DU's CellGroupConfig.
	var releasedLCIDs []rrcgen.LogicalChannelIdentity
	if releaseList != nil {
		m.mu.Lock()
		sink := m.drbTunnelSink
		m.mu.Unlock()
		if sink == nil {
			return fmt.Errorf("f1ap: DRB release handler is not configured")
		}
		for i, entry := range *releaseList {
			item := entry.Value.DRBsToBeReleasedItem
			if item == nil {
				return fmt.Errorf("f1ap: DRBs-ToBeReleased item %d is empty", i)
			}
			lcid, err := sink.OnDRBRelease(duUEID, uint8(item.DRBID))
			if err != nil {
				ueLog.Errorf("[f1ap] UE Context Modification DRB %d release failed: error=%v", item.DRBID, err)
				return fmt.Errorf("f1ap: release DRB %d of DU UE %d: %w", item.DRBID, duUEID, err)
			}
			releasedLCIDs = append(releasedLCIDs, rrcgen.LogicalChannelIdentity(lcid))
		}
	}
	m.ueFSM(duUEID).Send(fsm.Event{Type: EvUeCtxModRequest})
	resp := &f1apgen.UEContextModificationResponse{}
	duID := f1apgen.GNBDUUEF1APID(int64(duUEID))
	cuID := f1apgen.GNBCUUEF1APID(int64(cuUEID))
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextModificationResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBDUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationResponseIEsValue{
			Present:       f1apgen.UEContextModificationResponseIEsValuePresentGNBDUUEF1APID,
			GNBDUUEF1APID: &duID,
		},
	})
	if len(drbResults) > 0 || len(releasedLCIDs) > 0 {
		// The DU owns CellGroupConfig. Local TS 38.473 v19.3.0 clauses
		// 8.3.4 and 9.3.1.26 carry the DU-generated delta transparently to
		// the CU; local TS 38.331 v19.3.0 clause 5.3.5.6 requires the UE to
		// establish the matching RLC bearer from this configuration.
		rlcBearers := make([]rrcgen.RLCBearerConfig, 0, len(drbResults))
		for _, result := range drbResults {
			rlcBearers = append(rlcBearers, result.RLCBearer)
		}
		cgc := rrcgen.CellGroupConfig{CellGroupId: 0, RlcBearerToReleaseList: releasedLCIDs}
		if len(rlcBearers) > 0 {
			cgc.RlcBearerToAddModList = rlcBearers
		}
		cellGroup, err := cgc.MarshalUPER()
		if err != nil {
			return fmt.Errorf("f1ap: encode DRB CellGroupConfig: %w", err)
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextModificationResponseIEsEntry{
			Id:          f1apgen.ProtocolIEID(f1apgen.IdDUtoCURRCInformation),
			Criticality: f1apgen.Criticality(CriticalityReject),
			Value: f1apgen.UEContextModificationResponseIEsValue{
				Present: f1apgen.UEContextModificationResponseIEsValuePresentDUtoCURRCInformation,
				DUtoCURRCInformation: &f1apgen.DUtoCURRCInformation{
					CellGroupConfig: f1apgen.CellGroupConfig(cellGroup),
				},
			},
		})
		setupList := make(f1apgen.DRBsSetupModList, 0, len(drbResults))
		for _, result := range drbResults {
			teid := []byte{byte(result.LocalTEID >> 24), byte(result.LocalTEID >> 16), byte(result.LocalTEID >> 8), byte(result.LocalTEID)}
			item := &f1apgen.DRBsSetupModItem{DRBID: f1apgen.DRBID(result.RLCBearer.LogicalChannelIdentity), DLUPTNLInformationToBeSetupList: f1apgen.DLUPTNLInformationToBeSetupList{{DLUPTNLInformation: f1apgen.UPTransportLayerInformation{Present: f1apgen.UPTransportLayerInformationPresentGTPTunnel, GTPTunnel: &f1apgen.GTPTunnel{TransportLayerAddress: f1apgen.TransportLayerAddress(runtime.BitString{Bytes: result.LocalAddr, BitLength: uint64(len(result.LocalAddr) * 8)}), GTPTEID: f1apgen.GTPTEID(teid)}}}}}
			// DRB-ID is not the LCID. Recover it from the corresponding request,
			// whose order is preserved through bindDRBTunnels.
			item.DRBID = (*drbList)[len(setupList)].Value.DRBsToBeSetupModItem.DRBID
			setupList = append(setupList, f1apgen.DRBsSetupModItemIEsEntry{Id: f1apgen.ProtocolIEID(f1apgen.IdDRBsSetupModItem), Criticality: f1apgen.Criticality(CriticalityReject), Value: f1apgen.DRBsSetupModItemIEsValue{Present: f1apgen.DRBsSetupModItemIEsValuePresentDRBsSetupModItem, DRBsSetupModItem: item}})
		}
		if len(setupList) > 0 { // DRBs-SetupMod-List is SIZE (1..maxnoofDRBs)
			resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextModificationResponseIEsEntry{Id: f1apgen.ProtocolIEID(f1apgen.IdDRBsSetupModList), Criticality: f1apgen.Criticality(CriticalityIgnore), Value: f1apgen.UEContextModificationResponseIEsValue{Present: f1apgen.UEContextModificationResponseIEsValuePresentDRBsSetupModList, DRBsSetupModList: &setupList}})
		}
	}
	resp.ProtocolIEs = append(resp.ProtocolIEs, f1apgen.UEContextModificationResponseIEsEntry{
		Id:          f1apgen.ProtocolIEID(f1apgen.IdGNBCUUEF1APID),
		Criticality: f1apgen.Criticality(CriticalityReject),
		Value: f1apgen.UEContextModificationResponseIEsValue{
			Present:       f1apgen.UEContextModificationResponseIEsValuePresentGNBCUUEF1APID,
			GNBCUUEF1APID: &cuID,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcUEContextModification, CriticalityReject, resp)
	if err != nil {
		return err
	}
	if err := m.sendLogged(streamID, enc); err != nil {
		ueLog.Errorf("[f1ap] UE Context Modification Response send failed: stream=%d bytes=%d error=%v",
			streamID, len(enc), err)
		return err
	}
	ueLog.Debugf("[f1ap] TX UE Context Modification Response: stream=%d bytes=%d", streamID, len(enc))
	// Drive FSM MOD_RECEIVED → CONFIGURED.
	m.ueFSM(duUEID).Send(fsm.Event{Type: EvUeCtxModResponse})
	ueLog.Infof("[f1ap] UE Context Modification completed: stream=%d drbs_configured=%d state=CONFIGURED",
		streamID, func() int {
			if drbList == nil {
				return 0
			}
			return len(*drbList)
		}())
	return nil
}

// bindDRBTunnels extracts, per DRB, the CU-UP's F1-U UL GTP-U tunnel
// (transport address + TEID) from the DRBs-ToBeSetupMod list and delivers
// it to the DRB tunnel sink (TS 38.473 §9.3.1.20 / §9.3.2.1).
func (m *Manager) bindDRBTunnels(duUEID UEID, list f1apgen.DRBsToBeSetupModList) ([]DRBSetupResult, error) {
	m.mu.Lock()
	sink := m.drbTunnelSink
	m.mu.Unlock()
	if sink == nil {
		return nil, fmt.Errorf("DRB setup handler is not configured")
	}
	configured := make([]DRBSetupResult, 0, len(list))
	for i, entry := range list {
		item := entry.Value.DRBsToBeSetupModItem
		if item == nil {
			return nil, fmt.Errorf("item %d has no DRBs-ToBeSetupModItem", i)
		}
		drbID := uint8(item.DRBID)
		setup := DRBSetup{DUUEID: duUEID, DRBID: drbID, RLCMode: item.RLCMode}
		// QoS: NR DRB-Information rides the QoSInformation choice extension.
		ext := item.QoSInformation.ChoiceExtension
		if ext == nil || ext.Value.DRBInformation == nil {
			return nil, fmt.Errorf("DRB %d has unsupported or absent NR DRB-Information", drbID)
		}
		di := ext.Value.DRBInformation
		fiveQI, arp, err := drbQoSClass(di)
		if err != nil {
			// The checked-in F1AP ASN.1 makes allocation/retention priority
			// mandatory. Never substitute local QoS for malformed F1 input.
			return nil, fmt.Errorf("DRB %d QoS: %w", drbID, err)
		}
		setup.FiveQI = fiveQI
		setup.ARPPriority = arp
		// The S-NSSAI of the DRB Information: one SST octet, an optional
		// three-octet SD (codecs/api/asn1/f1ap: SNSSAI ::= SEQUENCE { sST
		// OCTET STRING (SIZE(1)), sD OCTET STRING (SIZE(3)) OPTIONAL }).
		if len(di.SNSSAI.SST) != 1 {
			return nil, fmt.Errorf("DRB %d S-NSSAI carries %d SST octets, not 1", drbID, len(di.SNSSAI.SST))
		}
		setup.SST = di.SNSSAI.SST[0]
		if di.SNSSAI.SD != nil {
			if len(di.SNSSAI.SD) != 3 {
				return nil, fmt.Errorf("DRB %d S-NSSAI carries %d SD octets, not 3", drbID, len(di.SNSSAI.SD))
			}
			setup.SDPresent = true
			setup.SD = uint32(di.SNSSAI.SD[0])<<16 | uint32(di.SNSSAI.SD[1])<<8 | uint32(di.SNSSAI.SD[2])
		}
		if g := di.DRBQoS.GBRQoSFlowInformation; g != nil {
			setup.GBRDLKbps = uint32(int64(g.GuaranteedFlowBitRateDownlink) / 1000) // bps -> kbps
		}
		if len(di.FlowsMappedToDRBList) > 0 {
			setup.QFI = uint32(di.FlowsMappedToDRBList[0].QoSFlowIdentifier)
		}
		for _, ul := range item.ULUPTNLInformationToBeSetupList {
			gt := ul.ULUPTNLInformation.GTPTunnel
			if ul.ULUPTNLInformation.Present != f1apgen.UPTransportLayerInformationPresentGTPTunnel || gt == nil {
				return nil, fmt.Errorf("DRB %d contains unsupported UL UP tunnel information", drbID)
			}
			addr := transportAddrToIP(gt.TransportLayerAddress.Bytes)
			if addr == "" || len(gt.GTPTEID) < 4 {
				return nil, fmt.Errorf("DRB %d contains an invalid GTP-U address or TEID", drbID)
			}
			setup.Tunnels = append(setup.Tunnels, DRBTunnel{
				RemoteTEID: binary.BigEndian.Uint32(gt.GTPTEID[:4]),
				PeerAddr:   addr,
			})
		}
		if len(setup.Tunnels) == 0 {
			return nil, fmt.Errorf("DRB %d contains no usable UL F1-U tunnel", drbID)
		}
		result, err := sink.OnDRBSetup(setup)
		if err != nil {
			return nil, fmt.Errorf("DRB %d setup: %w", drbID, err)
		}
		if result == nil || result.LocalTEID == 0 || (len(result.LocalAddr) != 4 && len(result.LocalAddr) != 16) {
			return nil, fmt.Errorf("DRB %d setup returned no UE RLC configuration", drbID)
		}
		configured = append(configured, *result)
		drbLog := m.ueLoggerByID(duUEID, nil, &drbID)
		drbLog.Debugf("[f1ap] DRB tunnel binding applied: rlc_mode=%s five_qi=%d qfi=%d arp_priority=%d gbr_dl_kbps=%d tunnels=%d",
			item.RLCMode.String(), setup.FiveQI, setup.QFI, setup.ARPPriority, setup.GBRDLKbps, len(setup.Tunnels))
		drbLog.Infof("[f1ap] DRB configured: rlc_mode=%s five_qi=%d qfi=%d tunnels=%d",
			item.RLCMode.String(), setup.FiveQI, setup.QFI, len(setup.Tunnels))
	}
	return configured, nil
}

// drbQoSClass extracts only a 5QI representation that the local scheduler can
// classify. codecs/api/asn1/f1ap/F1AP-IEs.asn makes NR allocation/retention
// priority mandatory and constrains it to 0..15, so there is no fallback ARP.
func drbQoSClass(di *f1apgen.DRBInformation) (uint8, uint8, error) {
	if di == nil {
		return 0, 0, fmt.Errorf("DRB-Information is missing")
	}
	qos := di.DRBQoS.QoSCharacteristics
	var rawFiveQI int64
	switch qos.Present {
	case f1apgen.QoSCharacteristicsPresentNonDynamic5QI:
		if qos.NonDynamic5QI == nil {
			return 0, 0, fmt.Errorf("non-dynamic 5QI descriptor is missing")
		}
		rawFiveQI = qos.NonDynamic5QI.FiveQI
	case f1apgen.QoSCharacteristicsPresentDynamic5QI:
		if qos.Dynamic5QI == nil {
			return 0, 0, fmt.Errorf("dynamic 5QI descriptor is missing")
		}
		if qos.Dynamic5QI.FiveQI == nil {
			return 0, 0, fmt.Errorf("dynamic descriptor has no 5QI for local classification")
		}
		rawFiveQI = *qos.Dynamic5QI.FiveQI
	default:
		return 0, 0, fmt.Errorf("unsupported QoSCharacteristics choice %d", qos.Present)
	}
	if rawFiveQI < 0 || rawFiveQI > 255 {
		return 0, 0, fmt.Errorf("5QI %d is outside ASN.1 range 0..255", rawFiveQI)
	}
	rawARP := int64(di.DRBQoS.NGRANallocationRetentionPriority.PriorityLevel)
	if rawARP < 0 || rawARP > 15 {
		return 0, 0, fmt.Errorf("allocation/retention priority %d is outside ASN.1 range 0..15", rawARP)
	}
	return uint8(rawFiveQI), uint8(rawARP), nil
}

// transportAddrToIP renders the F1AP TransportLayerAddress BIT STRING from
// checked-in codecs/api/asn1/f1ap/F1AP-IEs.asn as an IPv4 or IPv6 string.
func transportAddrToIP(b []byte) string {
	switch len(b) {
	case 4, 16:
		return net.IP(b).String()
	default:
		return ""
	}
}
