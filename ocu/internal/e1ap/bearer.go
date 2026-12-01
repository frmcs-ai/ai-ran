// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e1ap

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
)

// UEID is one E1 UE identity (CU-CP side allocates GNBCUCPUEE1APID;
// CU-UP returns the matching GNBCUUPUEE1APID).
type UEID uint32

// BearerContext tracks one E1 bearer context between CU-CP and CU-UP.
type BearerContext struct {
	CUCPUEID UEID         // GNBCUCPUEE1APID — allocated by us
	CUUPUEID UEID         // GNBCUUPUEE1APID — returned by CU-UP
	CUUP     sctp.AssocID // owning CU-UP association (multi-CU-UP routing)
	State    uint8        // BCState* below

	// URLLC / QoS picture for this bearer, derived from the NGAP
	// QoS flow profiles at setup time, derived from signalled NGAP evidence
	// wiring — see libs/qos for the 5QI behavior table.
	URLLC           bool
	PDCPDuplication bool
	Flows           []FlowConfig
	Setup           BearerSetup
}

const (
	BCIdle uint8 = iota
	BCSetupSent
	BCActive
	BCModifying
	BCReleasing
)

// BearerTable tracks live bearer contexts keyed by CU-CP UE ID.
type BearerTable struct {
	mu       sync.RWMutex
	byCUCP   map[UEID]*BearerContext
	byCUUP   map[UEID]*BearerContext
	nextCUCP uint32
}

func newBearerTable() *BearerTable {
	return &BearerTable{
		byCUCP: make(map[UEID]*BearerContext),
		byCUUP: make(map[UEID]*BearerContext),
	}
}

// AllocateCUCP returns a fresh monotonic GNBCUCPUEE1APID.
func (t *BearerTable) AllocateCUCP() UEID {
	return UEID(atomic.AddUint32(&t.nextCUCP, 1))
}

func (t *BearerTable) Insert(c *BearerContext) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.byCUCP[c.CUCPUEID]; ok {
		return false
	}
	t.byCUCP[c.CUCPUEID] = c
	if c.CUUPUEID != 0 {
		t.byCUUP[c.CUUPUEID] = c
	}
	return true
}

func (t *BearerTable) BindCUUP(cucp, cuup UEID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.byCUCP[cucp]
	if !ok {
		return false
	}
	c.CUUPUEID = cuup
	t.byCUUP[cuup] = c
	return true
}

func (t *BearerTable) Get(cucp UEID) *BearerContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byCUCP[cucp]
}

func (t *BearerTable) Remove(cucp UEID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.byCUCP[cucp]; ok {
		delete(t.byCUUP, c.CUUPUEID)
		delete(t.byCUCP, cucp)
	}
}

// SetCUUP records the owning CU-UP association for a bearer so later
// Modify/Release messages route to the CU-UP that holds the context.
func (t *BearerTable) SetCUUP(cucp UEID, assoc sctp.AssocID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.byCUCP[cucp]; ok {
		c.CUUP = assoc
	}
}

// RemoveByCUUP drops every bearer owned by a CU-UP association (that
// CU-UP's E1 link went down) and returns their CU-CP UE IDs so the
// caller can drive per-bearer FSM cleanup. Bearers on other CU-UPs
// are untouched.
func (t *BearerTable) RemoveByCUUP(assoc sctp.AssocID) []UEID {
	t.mu.Lock()
	defer t.mu.Unlock()
	var dropped []UEID
	for cucp, c := range t.byCUCP {
		if c.CUUP == assoc {
			delete(t.byCUUP, c.CUUPUEID)
			delete(t.byCUCP, cucp)
			dropped = append(dropped, cucp)
		}
	}
	return dropped
}

// ───── handlers (CU-CP side receives Response/Failure/Complete) ───

func (m *Manager) handleBearerContextSetupResponse(_ uint16, body []byte) {
	pdu := &e1apgen.BearerContextSetupResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[e1ap] decode BearerContextSetupResponse bytes=%d: %v", len(body), err)
		return
	}
	cucp, cuup := readE1UEIDs(pdu.ProtocolIEs)
	if c := m.bearers.Get(cucp); c != nil {
		m.bearers.BindCUUP(cucp, cuup)
	}
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerSetupResponse})
	// §9.3.3.2 — extract the CU-UP's per-DRB F1-U UL tunnels and
	// hand them to the orchestrator for the F1 DRB-setup handoff.
	var tunnels []F1UTunnel
	for _, ie := range pdu.ProtocolIEs {
		if ie.Value.Present == e1apgen.BearerContextSetupResponseIEsValuePresentSystemBearerContextSetupResponse {
			tunnels = parseSystemBCSetupResponse(ie.Value.SystemBearerContextSetupResponse)
		}
	}
	if c := m.bearers.Get(cucp); c != nil {
		for i := range tunnels {
			tunnels[i].PDCPSNSizeUL = c.Setup.PDCPSNSizeUL
			tunnels[i].PDCPSNSizeDL = c.Setup.PDCPSNSizeDL
			tunnels[i].DiscardTimerMS = c.Setup.DiscardTimerMS
			tunnels[i].TReorderingMS = c.Setup.TReorderingMS
			tunnels[i].SDAPHeaderUL = c.Setup.SDAPHeaderUL
			tunnels[i].SDAPHeaderDL = c.Setup.SDAPHeaderDL
		}
	}
	m.e1BearerLog(cucp, cuup).Infof("[e1ap] BearerContextSetup completed drbs=%d", len(tunnels))
	for _, tunnel := range tunnels {
		m.e1BearerLog(cucp, cuup).Debugf("[e1ap] F1-U tunnel reported pdu_session_id=%d drb_id=%d teid=%#x qfis=%d",
			tunnel.PDUSessionID, tunnel.DRBID, tunnel.TEID, len(tunnel.QFIs))
	}
	if len(tunnels) > 0 {
		if cb := m.snapshotBearerSetupCB(); cb != nil {
			cb(cucp, tunnels)
		}
	}
}

func (m *Manager) handleBearerContextSetupFailure(_ uint16, body []byte) {
	pdu := &e1apgen.BearerContextSetupFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[e1ap] decode BearerContextSetupFailure bytes=%d: %v", len(body), err)
		return
	}
	var cucp UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdGNBCUCPUEE1APID) && ie.Value.GNBCUCPUEE1APID != nil {
			cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
		}
	}
	// FSM transitions to ERROR + onBearerError drops the bearer
	// from the table.
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerSetupFailure})
	m.e1BearerLog(cucp, 0).Warnf("[e1ap] BearerContextSetup rejected")
}

func (m *Manager) handleBearerContextModificationResponse(_ uint16, body []byte) {
	pdu := &e1apgen.BearerContextModificationResponse{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[e1ap] decode BearerContextModificationResponse bytes=%d: %v", len(body), err)
		return
	}
	cucp, _ := readE1UEIDsModResp(pdu.ProtocolIEs)
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerModResponse})
	m.e1BearerLog(cucp, 0).Infof("[e1ap] BearerContextModification completed")
	if cb := m.snapshotBearerModificationCB(); cb != nil {
		cb(cucp)
	}
}

func (m *Manager) handleBearerContextModificationFailure(_ uint16, body []byte) {
	pdu := &e1apgen.BearerContextModificationFailure{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[e1ap] decode BearerContextModificationFailure bytes=%d: %v", len(body), err)
		return
	}
	var cucp UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdGNBCUCPUEE1APID) && ie.Value.GNBCUCPUEE1APID != nil {
			cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
		}
	}
	if cucp != 0 {
		m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerModFailure})
	}
	m.e1BearerLog(cucp, 0).Warnf("[e1ap] BearerContextModification rejected")
}

func (m *Manager) handleBearerContextReleaseComplete(_ uint16, body []byte) {
	pdu := &e1apgen.BearerContextReleaseComplete{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[e1ap] decode BearerContextReleaseComplete bytes=%d: %v", len(body), err)
		return
	}
	cucp, _ := readE1UEIDsRelComplete(pdu.ProtocolIEs)
	// FSM transitions to RELEASED + onBearerReleased removes from table.
	ueLog := m.e1BearerLog(cucp, 0)
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerReleaseComplete})
	ueLog.Infof("[e1ap] BearerContextRelease completed")
}

// handleBearerContextReleaseRequest — the CU-UP can ask CU-CP to
// release. We log; the CU-CP application chooses whether to honour
// it via SendBearerContextRelease.
func (m *Manager) handleBearerContextReleaseRequest(_ uint16, body []byte) {
	pdu := &e1apgen.BearerContextReleaseRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		m.log.Errorf("[e1ap] decode BearerContextReleaseRequest bytes=%d: %v", len(body), err)
		return
	}
	var cucp UEID
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(e1apgen.IdGNBCUCPUEE1APID) && ie.Value.GNBCUCPUEE1APID != nil {
			cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
		}
	}
	if cucp != 0 {
		m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerReleaseRequest})
	}
	m.e1BearerLog(cucp, 0).Debugf("[e1ap] BearerContextReleaseRequest received")
}

// ───── outbound originators (CU-CP → CU-UP) ───────────────────────

// SendBearerContextSetupNGRAN is the rich-content variant of
// SendBearerContextSetup. It accepts a SystemBearerContextSetupRequest
// pre-built by the orchestrator from NGAP PDU Session Resource Setup
// IEs (PLMN, NSSAI, per-flow QoS, NG-U TEIDs, security).
func (m *Manager) SendBearerContextSetupNGRAN(cucp UEID, system *e1apgen.SystemBearerContextSetupRequest, extras []e1apgen.BearerContextSetupRequestIEsEntry) error {
	return m.SendBearerContextSetupNGRANVia(0, cucp, system, extras)
}

// SendBearerContextSetupNGRANVia is the multi-CU-UP form: cuupID
// names which connected CU-UP the bearer context is set up on (0 =
// the sole CU-UP). The chosen association is stamped on the bearer
// so Modify/Release route back to the same CU-UP.
func (m *Manager) SendBearerContextSetupNGRANVia(cuupID uint64, cucp UEID, system *e1apgen.SystemBearerContextSetupRequest, extras []e1apgen.BearerContextSetupRequestIEsEntry) error {
	target, err := m.pickSetupTarget(cuupID)
	if err != nil {
		return err
	}
	req := &e1apgen.BearerContextSetupRequest{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.BearerContextSetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextSetupRequestIEsValue{
			Present:         e1apgen.BearerContextSetupRequestIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	if system != nil {
		req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.BearerContextSetupRequestIEsEntry{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdSystemBearerContextSetupRequest),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value: e1apgen.BearerContextSetupRequestIEsValue{
				Present:                         e1apgen.BearerContextSetupRequestIEsValuePresentSystemBearerContextSetupRequest,
				SystemBearerContextSetupRequest: system,
			},
		})
	}
	req.ProtocolIEs = append(req.ProtocolIEs, extras...)
	if !m.bearers.Insert(&BearerContext{CUCPUEID: cucp, CUUP: target, State: BCSetupSent}) {
		return fmt.Errorf("e1ap: duplicate CUCP UE ID %d", cucp)
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcBearerContextSetup, CriticalityReject, req)
	if err != nil {
		m.e1BearerLog(cucp, 0).Errorf("[e1ap] encode BearerContextSetupRequest: %v", err)
		return err
	}
	if err := m.sendTo(target, 0, enc); err != nil {
		m.e1BearerLog(cucp, 0).Errorf("[e1ap] send BearerContextSetupRequest assoc=%d stream=0 bytes=%d: %v", target, len(enc), err)
		return err
	}
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerSetupSend})
	m.e1BearerLog(cucp, 0).Debugf("[e1ap] BearerContextSetupRequest TX queued from=CU-CP to=CU-UP assoc=%d stream=0 bytes=%d ie_count=%d",
		target, len(enc), len(req.ProtocolIEs))
	return nil
}

// BuildNGRANSystemRequest is a helper for the orchestrator: given a
// list of PDU sessions (sessionID + raw NG-U transfer container) it
// returns the SystemBearerContextSetupRequest CHOICE the CU-CP
// passes to SendBearerContextSetupNGRAN.
func BuildNGRANSystemRequest(items []e1apgen.PDUSessionResourceToSetupItem) *e1apgen.SystemBearerContextSetupRequest {
	list := make(e1apgen.PDUSessionResourceToSetupList, len(items))
	copy(list, items)
	value := &e1apgen.NGRANBearerContextSetupRequestValue{
		Present:                       e1apgen.NGRANBearerContextSetupRequestValuePresentPDUSessionResourceToSetupList,
		PDUSessionResourceToSetupList: &list,
	}
	entries := []e1apgen.NGRANBearerContextSetupRequestEntry{
		{
			Id:          e1apgen.ProtocolIEID(e1apgen.IdPDUSessionResourceToSetupList),
			Criticality: e1apgen.Criticality(CriticalityReject),
			Value:       *value,
		},
	}
	return &e1apgen.SystemBearerContextSetupRequest{
		Present:                        e1apgen.SystemBearerContextSetupRequestPresentNGRANBearerContextSetupRequest,
		NGRANBearerContextSetupRequest: &entries,
	}
}

// SendBearerContextSetup originates a BearerContextSetupRequest with
// a minimal envelope (just the CU-CP UE ID). Real callers add a
// SystemBearerContextSetupRequest (containing per-DRB info) via
// extraIEs once the upper-layer maps from PDU Session Resource Setup
// IEs into E1 IEs.
func (m *Manager) SendBearerContextSetup(cucp UEID, extraIEs []e1apgen.BearerContextSetupRequestIEsEntry) error {
	return fmt.Errorf("e1ap: partial BearerContextSetup is disabled; mandatory TS 37.483 setup context is required")
}

// SendBearerContextSetupWithFlows carries the explicit bearer policy. It
// stamps the BearerContext bookkeeping with the per-flow profile
// summary (signalled S-NSSAI, AMF ARP, and configured PDCP policy) so the
// CU-UP, F1AP DRB Setup, and RRC DRB-ToAddMod paths all see the
// same QoS picture.
//
// The caller must supply the complete SystemBearerContextSetupRequest;
// there is no partial/default setup path.
func (m *Manager) SendBearerContextSetupWithFlows(cucp UEID, setup BearerSetup) error {
	target, err := m.pickSetupTarget(0)
	if err != nil {
		return err
	}
	req := &e1apgen.BearerContextSetupRequest{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(cucp))
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.BearerContextSetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextSetupRequestIEsValue{
			Present:         e1apgen.BearerContextSetupRequestIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	if setup.UEDLAggregateMaximumBitRate == 0 || setup.UEDLAggregateMaximumBitRate > 4_000_000_000_000 {
		return fmt.Errorf("e1ap: UE DL Aggregate Maximum Bit Rate is required and must be within the ASN.1 range")
	}
	if setup.ActivityNotificationLevel > uint8(e1apgen.ActivityNotificationLevel_Ue) {
		return fmt.Errorf("e1ap: unsupported Activity Notification Level %d", setup.ActivityNotificationLevel)
	}
	if setup.Security.CipherAlgorithm > 3 || setup.Security.IntegrityAlgorithm > 3 {
		return fmt.Errorf("e1ap: unsupported security algorithm identity")
	}
	if setup.ServingPLMN == [3]byte{} {
		return fmt.Errorf("e1ap: Serving PLMN is required")
	}
	security := e1apgen.SecurityInformation{
		SecurityAlgorithm: e1apgen.SecurityAlgorithm{CipheringAlgorithm: e1apgen.CipheringAlgorithm(setup.Security.CipherAlgorithm)},
		UPSecuritykey:     e1apgen.UPSecuritykey{EncryptionKey: e1apgen.EncryptionKey(setup.Security.EncryptionKey[:])},
	}
	if setup.Security.IntegrityPresent {
		algorithm := e1apgen.IntegrityProtectionAlgorithm(setup.Security.IntegrityAlgorithm)
		key := e1apgen.IntegrityProtectionKey(setup.Security.IntegrityKey[:])
		security.SecurityAlgorithm.IntegrityProtectionAlgorithm = &algorithm
		security.UPSecuritykey.IntegrityProtectionKey = &key
	}
	bitRate := e1apgen.BitRate(setup.UEDLAggregateMaximumBitRate)
	plmn := e1apgen.PLMNIdentity(setup.ServingPLMN[:])
	activity := e1apgen.ActivityNotificationLevel(setup.ActivityNotificationLevel)
	req.ProtocolIEs = append(req.ProtocolIEs,
		e1apgen.BearerContextSetupRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdSecurityInformation), Criticality: e1apgen.Criticality(CriticalityReject), Value: e1apgen.BearerContextSetupRequestIEsValue{Present: e1apgen.BearerContextSetupRequestIEsValuePresentSecurityInformation, SecurityInformation: &security}},
		e1apgen.BearerContextSetupRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdUEDLAggregateMaximumBitRate), Criticality: e1apgen.Criticality(CriticalityReject), Value: e1apgen.BearerContextSetupRequestIEsValue{Present: e1apgen.BearerContextSetupRequestIEsValuePresentBitRate, BitRate: &bitRate}},
		e1apgen.BearerContextSetupRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdServingPLMN), Criticality: e1apgen.Criticality(CriticalityIgnore), Value: e1apgen.BearerContextSetupRequestIEsValue{Present: e1apgen.BearerContextSetupRequestIEsValuePresentPLMNIdentity, PLMNIdentity: &plmn}},
		e1apgen.BearerContextSetupRequestIEsEntry{Id: e1apgen.ProtocolIEID(e1apgen.IdActivityNotificationLevel), Criticality: e1apgen.Criticality(CriticalityReject), Value: e1apgen.BearerContextSetupRequestIEsValue{Present: e1apgen.BearerContextSetupRequestIEsValuePresentActivityNotificationLevel, ActivityNotificationLevel: &activity}},
	)
	system, err := buildSystemBCSetupRequest(setup)
	if err != nil {
		return err
	}
	req.ProtocolIEs = append(req.ProtocolIEs, e1apgen.BearerContextSetupRequestIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdSystemBearerContextSetupRequest),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextSetupRequestIEsValue{
			Present:                         e1apgen.BearerContextSetupRequestIEsValuePresentSystemBearerContextSetupRequest,
			SystemBearerContextSetupRequest: system,
		},
	})
	bc := &BearerContext{
		CUCPUEID:        cucp,
		CUUP:            target,
		State:           BCSetupSent,
		URLLC:           AnyURLLC(setup.Flows),
		PDCPDuplication: anyPDCPDuplication(setup.Flows),
		Flows:           append([]FlowConfig(nil), setup.Flows...),
		Setup:           setup,
	}
	if !m.bearers.Insert(bc) {
		return fmt.Errorf("e1ap: duplicate CUCP UE ID %d", cucp)
	}
	enc, err := EncodePDU(PresentInitiatingMessage, ProcBearerContextSetup, CriticalityReject, req)
	if err != nil {
		m.e1BearerLog(cucp, 0).Errorf("[e1ap] encode BearerContextSetupRequest flows=%d: %v", len(setup.Flows), err)
		return err
	}
	if err := m.sendTo(target, 0, enc); err != nil {
		m.e1BearerLog(cucp, 0).Errorf("[e1ap] send BearerContextSetupRequest assoc=%d stream=0 flows=%d bytes=%d: %v",
			target, len(setup.Flows), len(enc), err)
		return err
	}
	m.bearerFSM(cucp).Send(fsm.Event{Type: EvBearerSetupSend})
	m.e1BearerLog(cucp, 0).Debugf("[e1ap] BearerContextSetupRequest TX queued from=CU-CP to=CU-UP assoc=%d stream=0 flows=%d urllc=%t pdcp_duplication=%t bytes=%d",
		target, len(setup.Flows), bc.URLLC, bc.PDCPDuplication, len(enc))
	return nil
}

func anyPDCPDuplication(flows []FlowConfig) bool {
	for _, f := range flows {
		if f.PDCPDuplication {
			return true
		}
	}
	return false
}

// SendBearerContextRelease originates a Release Command.
//
// `cause` is caller-supplied, but the IE itself is NOT optional:
// TS 37.483 §9.2.2.9 BEARER CONTEXT RELEASE COMMAND lists
// "Cause  M  9.3.1.2  YES  ignore". A nil argument therefore means
// "no particular reason", not "omit the IE" — it is filled in with
// normal-release rather than dropped, which is what the builder used
// to do.
func (m *Manager) SendBearerContextRelease(cucp UEID, cause *e1apgen.Cause) error {
	c := m.bearers.Get(cucp)
	if c == nil {
		return fmt.Errorf("e1ap: unknown CUCP UE %d", cucp)
	}
	cmd := &e1apgen.BearerContextReleaseCommand{}
	cucpV := e1apgen.GNBCUCPUEE1APID(int64(c.CUCPUEID))
	cuupV := e1apgen.GNBCUUPUEE1APID(int64(c.CUUPUEID))
	cmd.ProtocolIEs = append(cmd.ProtocolIEs, e1apgen.BearerContextReleaseCommandIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUCPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextReleaseCommandIEsValue{
			Present:         e1apgen.BearerContextReleaseCommandIEsValuePresentGNBCUCPUEE1APID,
			GNBCUCPUEE1APID: &cucpV,
		},
	})
	cmd.ProtocolIEs = append(cmd.ProtocolIEs, e1apgen.BearerContextReleaseCommandIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdGNBCUUPUEE1APID),
		Criticality: e1apgen.Criticality(CriticalityReject),
		Value: e1apgen.BearerContextReleaseCommandIEsValue{
			Present:         e1apgen.BearerContextReleaseCommandIEsValuePresentGNBCUUPUEE1APID,
			GNBCUUPUEE1APID: &cuupV,
		},
	})
	if cause == nil {
		cause = NormalReleaseCause()
	}
	cmd.ProtocolIEs = append(cmd.ProtocolIEs, e1apgen.BearerContextReleaseCommandIEsEntry{
		Id:          e1apgen.ProtocolIEID(e1apgen.IdCause),
		Criticality: e1apgen.Criticality(CriticalityIgnore),
		Value: e1apgen.BearerContextReleaseCommandIEsValue{
			Present: e1apgen.BearerContextReleaseCommandIEsValuePresentCause,
			Cause:   cause,
		},
	})
	enc, err := EncodePDU(PresentInitiatingMessage, ProcBearerContextRelease, CriticalityReject, cmd)
	if err != nil {
		m.e1BearerLog(c.CUCPUEID, c.CUUPUEID).Errorf("[e1ap] encode BearerContextReleaseCommand: %v", err)
		return err
	}
	// Drive FSM: ACTIVE → REL_SENT (T_E1BearerRel armed).
	defer m.bearerFSM(c.CUCPUEID).Send(fsm.Event{Type: EvBearerReleaseSend})
	// Route to the CU-UP that owns this bearer context.
	if err := m.sendTo(c.CUUP, 0, enc); err != nil {
		m.e1BearerLog(c.CUCPUEID, c.CUUPUEID).Errorf("[e1ap] send BearerContextReleaseCommand assoc=%d stream=0 bytes=%d: %v",
			c.CUUP, len(enc), err)
		return err
	}
	m.e1BearerLog(c.CUCPUEID, c.CUUPUEID).Debugf("[e1ap] BearerContextReleaseCommand TX queued from=CU-CP to=CU-UP assoc=%d stream=0 bytes=%d",
		c.CUUP, len(enc))
	return nil
}

func (m *Manager) e1BearerLog(cucp, cuup UEID) interface {
	Infof(string, ...any)
	Warnf(string, ...any)
	Errorf(string, ...any)
	Debugf(string, ...any)
} {
	kv := make([]any, 0, 4)
	if cucp != 0 {
		kv = append(kv, "cu_cp_ue_e1ap_id", fmt.Sprint(uint32(cucp)))
	}
	if cuup != 0 {
		kv = append(kv, "cu_up_ue_e1ap_id", fmt.Sprint(uint32(cuup)))
	}
	return logpkg.Module(m.log, "e1ap.bearer").With(kv...)
}

// ───── IE helpers ────────────────────────────────────────────────

func readE1UEIDs(ies []e1apgen.BearerContextSetupResponseIEsEntry) (cucp, cuup UEID) {
	for _, ie := range ies {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			if ie.Value.GNBCUUPUEE1APID != nil {
				cuup = UEID(int64(*ie.Value.GNBCUUPUEE1APID))
			}
		}
	}
	return
}

func readE1UEIDsModResp(ies []e1apgen.BearerContextModificationResponseIEsEntry) (cucp, cuup UEID) {
	for _, ie := range ies {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			if ie.Value.GNBCUUPUEE1APID != nil {
				cuup = UEID(int64(*ie.Value.GNBCUUPUEE1APID))
			}
		}
	}
	return
}

func readE1UEIDsRelComplete(ies []e1apgen.BearerContextReleaseCompleteIEsEntry) (cucp, cuup UEID) {
	for _, ie := range ies {
		switch int64(ie.Id) {
		case int64(e1apgen.IdGNBCUCPUEE1APID):
			if ie.Value.GNBCUCPUEE1APID != nil {
				cucp = UEID(int64(*ie.Value.GNBCUCPUEE1APID))
			}
		case int64(e1apgen.IdGNBCUUPUEE1APID):
			if ie.Value.GNBCUUPUEE1APID != nil {
				cuup = UEID(int64(*ie.Value.GNBCUUPUEE1APID))
			}
		}
	}
	return
}
