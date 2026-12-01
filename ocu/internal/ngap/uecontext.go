// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"fmt"
	"sync"
	"sync/atomic"

	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// UEID is one NGAP UE identity tuple. The CU-CP allocates RANUENGAPID;
// the AMF assigns AMFUENGAPID on InitialContextSetupResponse and
// thereafter both keys identify the same UE.
type UEID struct {
	RAN uint64
	AMF uint64
}

// UEContext tracks one NG UE between CU-CP and AMF.
type UEContext struct {
	ID       UEID
	StreamID uint16 // UE-associated SCTP stream binding for this NG connection
	State    uint8
}

const (
	NGUEIdle    uint8 = iota
	NGUEInitial       // InitialUEMessage sent, awaiting InitialContextSetup
	NGUEConnected
	NGUEReleasing
)

// UETable is the per-Manager UE catalogue.
type UETable struct {
	mu      sync.RWMutex
	byRAN   map[uint64]*UEContext
	byAMF   map[uint64]*UEContext
	nextRAN uint32
}

func newUETable() *UETable {
	return &UETable{
		byRAN: make(map[uint64]*UEContext),
		byAMF: make(map[uint64]*UEContext),
	}
}

// AllocateRANID returns a fresh monotonic RANUENGAPID. TS 38.413
// allows 0..2^32-1; we use the lower 32 bits and never re-use within
// process lifetime.
func (t *UETable) AllocateRANID() uint64 {
	return uint64(atomic.AddUint32(&t.nextRAN, 1))
}

func (t *UETable) Insert(c *UEContext) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, ok := t.byRAN[c.ID.RAN]; ok {
		return false
	}
	t.byRAN[c.ID.RAN] = c
	if c.ID.AMF != 0 {
		t.byAMF[c.ID.AMF] = c
	}
	return true
}

func (t *UETable) BindAMF(ranID, amfID uint64) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	c, ok := t.byRAN[ranID]
	if !ok {
		return false
	}
	c.ID.AMF = amfID
	t.byAMF[amfID] = c
	return true
}

func (t *UETable) GetByRAN(ranID uint64) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byRAN[ranID]
}

func (t *UETable) GetByAMF(amfID uint64) *UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.byAMF[amfID]
}

func (t *UETable) Remove(ranID uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if c, ok := t.byRAN[ranID]; ok {
		delete(t.byAMF, c.ID.AMF)
		delete(t.byRAN, ranID)
	}
}

func (t *UETable) Count() int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return len(t.byRAN)
}

// Snapshot returns a copy of every UE record. Useful for cleanup
// during NG Reset.
func (t *UETable) Snapshot() []UEContext {
	t.mu.RLock()
	defer t.mu.RUnlock()
	out := make([]UEContext, 0, len(t.byRAN))
	for _, c := range t.byRAN {
		out = append(out, *c)
	}
	return out
}

// ───── inbound (AMF → CU-CP) handlers ─────────────────────────────

// HandleInitialContextSetupRequest binds AMFUENGAPID to a UE that
// previously sent InitialUEMessage and emits InitialContextSetupResponse.
func (m *Manager) HandleInitialContextSetupRequest(streamID uint16, body []byte) error {
	pdu := &ngapgen.InitialContextSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode InitialContextSetupRequest: %w", err)
	}
	ran, amf := readNGUEIDsICS(pdu.ProtocolIEs)
	if c := m.ues.GetByRAN(ran); c != nil {
		c.StreamID = streamID
		m.ues.BindAMF(ran, amf)
	} else {
		return fmt.Errorf("ngap: InitialContextSetupRequest references unknown RAN UE NGAP ID %d", ran)
	}
	// Drive the per-UE FSM: INITIAL_SENT → INIT_CTX_SENT → CONNECTED.
	// The Manager's response-send is currently a no-op here (the
	// real reply happens elsewhere), so we post the Response event
	// immediately after the Request event.
	m.ueFSM(ran).Send(fsm.Event{Type: EvInitialCtxSetupRequest})
	m.ueFSM(ran).Send(fsm.Event{Type: EvInitialCtxSetupResponse})
	m.ranUELog(ran).Debugf("[ngap] InitialContextSetupRequest received amf_ue_ngap_id=%d stream=%d ie_count=%d",
		amf, streamID, len(pdu.ProtocolIEs))
	// Local TS 38.413 v19.3.0 clause 8.3.1 makes Initial Context Setup a
	// RAN procedure, not a transport-only acknowledgement. Hand the complete
	// request to the CU-CP orchestrator so it consumes Security Key, UE
	// Security Capabilities, UE-AMBR and the optional NAS-PDU before we report
	// the NGAP outcome. The orchestrator starts TS 38.331 clause 5.3.4 AS
	// security and releases the NAS-PDU only after SecurityModeComplete.
	if m.orch == nil {
		return fmt.Errorf("ngap: Initial Context Setup has no CU-CP orchestrator")
	}
	m.orch.OnInitialContextSetup(ran, amf, pdu)
	return m.sendInitialContextSetupResponse(streamID, ran, amf)
}

// sendInitialContextSetupResponse emits the minimal SuccessfulOutcome
// with both UE IDs. Per-PDU-Session result lists land when the bearer
// orchestration plugs into the response builder.
func (m *Manager) sendInitialContextSetupResponse(streamID uint16, ran, amf uint64) error {
	resp := &ngapgen.InitialContextSetupResponse{}
	ranV := ngapgen.RANUENGAPID(int64(ran))
	amfV := ngapgen.AMFUENGAPID(int64(amf))
	resp.ProtocolIEs = append(resp.ProtocolIEs, ngapgen.InitialContextSetupResponseIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.InitialContextSetupResponseIEsValue{
			Present:     ngapgen.InitialContextSetupResponseIEsValuePresentAMFUENGAPID,
			AMFUENGAPID: &amfV,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, ngapgen.InitialContextSetupResponseIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.InitialContextSetupResponseIEsValue{
			Present:     ngapgen.InitialContextSetupResponseIEsValuePresentRANUENGAPID,
			RANUENGAPID: &ranV,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcInitialContextSetup, CriticalityReject, resp)
	if err != nil {
		m.ranUELog(ran).Errorf("[ngap] encode InitialContextSetupResponse amf_ue_ngap_id=%d: %v", amf, err)
		return err
	}
	if err := m.sendLogged(streamID, enc); err != nil {
		m.ranUELog(ran).Errorf("[ngap] send InitialContextSetupResponse amf_ue_ngap_id=%d stream=%d bytes=%d: %v",
			amf, streamID, len(enc), err)
		return err
	}
	m.ranUELog(ran).Infof("[ngap] InitialContextSetupResponse TX queued from=CU-CP to=AMF amf_ue_ngap_id=%d stream=%d response_bytes=%d",
		amf, streamID, len(enc))
	return nil
}

// HandleDownlinkNASTransport routes a NAS PDU from the AMF (TS 38.413
// §8.6.2.2 — e.g. the Authentication Request that follows Registration)
// down toward the UE. We hand it to the orchestrator, which drives the
// RRC DLInformationTransfer over F1 DL RRC to the air.
func (m *Manager) HandleDownlinkNASTransport(streamID uint16, body []byte) error {
	pdu := &ngapgen.DownlinkNASTransport{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode DownlinkNASTransport: %w", err)
	}
	ran, amf := readNGUEIDsDLNAS(pdu.ProtocolIEs)
	var nas []byte
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(ngapgen.IdNASPDU) && ie.Value.NASPDU != nil {
			nas = []byte(*ie.Value.NASPDU)
			break
		}
	}
	// TS 38.413 §8.6.2.2: DownlinkNASTransport is where the gNB first
	// learns the AMF-UE-NGAP-ID the AMF allocated for this UE (there is no
	// response to InitialUEMessage). Bind it now — every subsequent
	// UE-associated message we originate (UplinkNASTransport carrying the
	// Authentication Response, UEContextReleaseRequest, ...) must carry it,
	// and the AMF rejects them with "missing mandatory IE" when it is 0.
	if amf != 0 && ran != 0 {
		m.ues.BindAMF(ran, amf)
	}
	// NAS payload contents are intentionally never logged. Length and routing
	// identifiers are sufficient to correlate the transfer without exposing
	// subscriber signalling or authentication material.
	m.ranUELog(ran).Debugf("[ngap] DownlinkNASTransport received amf_ue_ngap_id=%d stream=%d nas_bytes=%d",
		amf, streamID, len(nas))
	if m.orch != nil && len(nas) > 0 {
		m.orch.OnDownlinkNAS(ran, nas)
	}
	return nil
}

// HandlePDUSessionResourceSetup parses the AMF's session list and hands the
// request to the CU-CP orchestrator. The Successful Outcome is deliberately
// asynchronous: local TS 38.413 v19.3.0 clause 8.2.1 requires the NG-RAN node
// to report the result for every requested PDU session, and clause 9.3.4.2
// makes DL QoS Flow per TNL Information mandatory in each successful transfer.
// Consequently an empty early response is not a valid acknowledgement of work
// that E1 and F1 have not completed.
func (m *Manager) HandlePDUSessionResourceSetup(streamID uint16, body []byte) error {
	pdu := &ngapgen.PDUSessionResourceSetupRequest{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode PDUSessionResourceSetupRequest: %w", err)
	}
	ran, amf := readNGUEIDsPDUSession(pdu.ProtocolIEs)
	if m.orch == nil {
		return fmt.Errorf("ngap: PDU Session Resource Setup has no CU-CP orchestrator")
	}
	m.orch.OnPDUSessionResourceSetup(ran, amf, pdu)
	m.ranUELog(ran).Debugf("[ngap] PDUSessionResourceSetupRequest received amf_ue_ngap_id=%d stream=%d ie_count=%d",
		amf, streamID, len(pdu.ProtocolIEs))
	return nil
}

// SendPDUSessionResourceSetupResponse is the public path the
// orchestrator drives after the corresponding E1 BearerContext
// completes — at that point we have the per-session transfer
// containers ready.
func (m *Manager) SendPDUSessionResourceSetupResponse(ranUE uint64, results []PDUSessionResult) error {
	if !m.Connected() {
		return ErrNotConnected
	}
	ctx := m.ues.GetByRAN(ranUE)
	if ctx == nil {
		return fmt.Errorf("ngap: unknown RAN UE NGAP ID %d", ranUE)
	}
	return m.sendPDUSessionResourceSetupResponse(ctx.StreamID, ranUE, ctx.ID.AMF, results)
}

// PDUSessionResult is what the CU-CP application returns to NGAP for
// inclusion in the SuccessfulOutcome of PDUSessionResourceSetupResponse.
// `Transfer` is the per-PDU-session transfer container the upper
// layer built from the matching E1 BearerContextSetupResponse.
type PDUSessionResult struct {
	PDUSessionID uint8
	Transfer     []byte // PDUSessionResourceSetupResponseTransfer (APER-encoded)
}

func (m *Manager) sendPDUSessionResourceSetupResponse(streamID uint16, ran, amf uint64, results []PDUSessionResult) error {
	resp := &ngapgen.PDUSessionResourceSetupResponse{}
	ranV := ngapgen.RANUENGAPID(int64(ran))
	amfV := ngapgen.AMFUENGAPID(int64(amf))
	resp.ProtocolIEs = append(resp.ProtocolIEs, ngapgen.PDUSessionResourceSetupResponseIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.PDUSessionResourceSetupResponseIEsValue{
			Present:     ngapgen.PDUSessionResourceSetupResponseIEsValuePresentAMFUENGAPID,
			AMFUENGAPID: &amfV,
		},
	})
	resp.ProtocolIEs = append(resp.ProtocolIEs, ngapgen.PDUSessionResourceSetupResponseIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.PDUSessionResourceSetupResponseIEsValue{
			Present:     ngapgen.PDUSessionResourceSetupResponseIEsValuePresentRANUENGAPID,
			RANUENGAPID: &ranV,
		},
	})
	if len(results) > 0 {
		list := make(ngapgen.PDUSessionResourceSetupListSURes, 0, len(results))
		for _, r := range results {
			list = append(list, ngapgen.PDUSessionResourceSetupItemSURes{
				PDUSessionID:                            ngapgen.PDUSessionID(int64(r.PDUSessionID)),
				PDUSessionResourceSetupResponseTransfer: r.Transfer,
			})
		}
		resp.ProtocolIEs = append(resp.ProtocolIEs, ngapgen.PDUSessionResourceSetupResponseIEsEntry{
			Id:          ngapgen.ProtocolIEID(ngapgen.IdPDUSessionResourceSetupListSURes),
			Criticality: ngapgen.Criticality(CriticalityIgnore),
			Value: ngapgen.PDUSessionResourceSetupResponseIEsValue{
				Present:                          ngapgen.PDUSessionResourceSetupResponseIEsValuePresentPDUSessionResourceSetupListSURes,
				PDUSessionResourceSetupListSURes: &list,
			},
		})
	}
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcPDUSessionResourceSetup, CriticalityReject, resp)
	if err != nil {
		m.ranUELog(ran).Errorf("[ngap] encode PDUSessionResourceSetupResponse amf_ue_ngap_id=%d sessions=%d: %v",
			amf, len(results), err)
		return err
	}
	if err := m.sendLogged(streamID, enc); err != nil {
		m.ranUELog(ran).Errorf("[ngap] send PDUSessionResourceSetupResponse amf_ue_ngap_id=%d stream=%d sessions=%d bytes=%d: %v",
			amf, streamID, len(results), len(enc), err)
		return err
	}
	m.ranUELog(ran).Infof("[ngap] PDUSessionResourceSetup response TX queued from=CU-CP to=AMF amf_ue_ngap_id=%d stream=%d admitted_sessions=%d",
		amf, streamID, len(results))
	return nil
}

// HandleUEContextReleaseCommand tears down the UE record + emits
// UEContextReleaseComplete.
func (m *Manager) HandleUEContextReleaseCommand(streamID uint16, body []byte) error {
	pdu := &ngapgen.UEContextReleaseCommand{}
	if err := pdu.UnmarshalAPER(body); err != nil {
		return fmt.Errorf("ngap: decode UEContextReleaseCommand: %w", err)
	}
	ran, amf := readNGUEIDsRelease(pdu.ProtocolIEs)
	if m.orch != nil {
		m.orch.OnUEContextRelease(ran, amf)
	}
	// Drive FSM: CONNECTED → REL_REQUESTED → RELEASED. The Manager
	// emits the Release Complete PDU below; the FSM's onUeReleased
	// callback removes the UE + tears down the FSM, so the explicit
	// m.ues.Remove(ran) is now redundant — kept only for the case
	// where the FSM doesn't exist yet (orchestrator-driven release
	// before any inbound from AMF).
	mc := m.ueFSM(ran)
	mc.Send(fsm.Event{Type: EvUeCtxReleaseCommand})
	mc.Send(fsm.Event{Type: EvUeCtxReleaseComplete})
	m.ranUELog(ran).Debugf("[ngap] UEContextReleaseCommand received amf_ue_ngap_id=%d stream=%d",
		amf, streamID)
	return m.sendUEContextReleaseComplete(streamID, ran, amf)
}

func (m *Manager) sendUEContextReleaseComplete(streamID uint16, ran, amf uint64) error {
	rc := &ngapgen.UEContextReleaseComplete{}
	ranV := ngapgen.RANUENGAPID(int64(ran))
	amfV := ngapgen.AMFUENGAPID(int64(amf))
	rc.ProtocolIEs = append(rc.ProtocolIEs, ngapgen.UEContextReleaseCompleteIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdAMFUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.UEContextReleaseCompleteIEsValue{
			Present:     ngapgen.UEContextReleaseCompleteIEsValuePresentAMFUENGAPID,
			AMFUENGAPID: &amfV,
		},
	})
	rc.ProtocolIEs = append(rc.ProtocolIEs, ngapgen.UEContextReleaseCompleteIEsEntry{
		Id:          ngapgen.ProtocolIEID(ngapgen.IdRANUENGAPID),
		Criticality: ngapgen.Criticality(CriticalityIgnore),
		Value: ngapgen.UEContextReleaseCompleteIEsValue{
			Present:     ngapgen.UEContextReleaseCompleteIEsValuePresentRANUENGAPID,
			RANUENGAPID: &ranV,
		},
	})
	enc, err := EncodePDU(PresentSuccessfulOutcome, ProcUEContextRelease, CriticalityReject, rc)
	if err != nil {
		m.ranUELog(ran).Errorf("[ngap] encode UEContextReleaseComplete amf_ue_ngap_id=%d: %v", amf, err)
		return err
	}
	if err := m.sendLogged(streamID, enc); err != nil {
		m.ranUELog(ran).Errorf("[ngap] send UEContextReleaseComplete amf_ue_ngap_id=%d stream=%d bytes=%d: %v",
			amf, streamID, len(enc), err)
		return err
	}
	m.ranUELog(ran).Infof("[ngap] UEContextReleaseComplete TX queued from=CU-CP to=AMF amf_ue_ngap_id=%d stream=%d", amf, streamID)
	return nil
}

// ranUELog annotates every UE-associated NGAP record with the stable RAN UE
// NGAP ID. Subscriber identities and NAS/security material are deliberately
// outside this context.
func (m *Manager) ranUELog(ran uint64) logpkg.Logger {
	child, err := logpkg.WithContext(logpkg.Module(m.log, "ngap.ue"), logpkg.EventContext{RANUENGAPID: &ran})
	if err != nil {
		m.log.Errorf("[ngap] build UE log context: %v", err)
		return m.log.With("context_error", "ran_ue_ngap_id")
	}
	return child
}

// Orchestrator is the contract ocu-cp implements to chain NGAP into
// E1AP + F1AP. Each callback fires synchronously from the dispatch
// loop; long-running work should be queued.
type Orchestrator interface {
	OnInitialContextSetup(ran, amf uint64, pdu *ngapgen.InitialContextSetupRequest)
	OnPDUSessionResourceSetup(ran, amf uint64, pdu *ngapgen.PDUSessionResourceSetupRequest)
	OnUEContextRelease(ran, amf uint64)
	// OnDownlinkNAS delivers a NAS PDU received from the AMF toward the
	// UE (RRC DLInformationTransfer over F1 DL RRC).
	OnDownlinkNAS(ran uint64, nasPDU []byte)
	// OnPaging relays an N2 Paging toward the RAN as F1AP Paging. tmsi48
	// is the 6-octet 5G-S-TMSI the AMF paged.
	OnPaging(tmsi48 []byte)
}

// SetOrchestrator binds the cross-manager orchestrator. Optional.
func (m *Manager) SetOrchestrator(o Orchestrator) { m.orch = o }

func readNGUEIDsRelease(ies []ngapgen.UEContextReleaseCommandIEsEntry) (ran, amf uint64) {
	for _, ie := range ies {
		if int64(ie.Id) != int64(ngapgen.IdUENGAPIDs) || ie.Value.UENGAPIDs == nil {
			continue
		}
		ids := ie.Value.UENGAPIDs
		switch ids.Present {
		case ngapgen.UENGAPIDsPresentUENGAPIDPair:
			if ids.UENGAPIDPair != nil {
				amf = uint64(int64(ids.UENGAPIDPair.AMFUENGAPID))
				ran = uint64(int64(ids.UENGAPIDPair.RANUENGAPID))
			}
		case ngapgen.UENGAPIDsPresentAMFUENGAPID:
			if ids.AMFUENGAPID != nil {
				amf = uint64(int64(*ids.AMFUENGAPID))
			}
		}
	}
	return
}

// ───── IE helpers ────────────────────────────────────────────────

func readNGUEIDsICS(ies []ngapgen.InitialContextSetupRequestIEsEntry) (ran, amf uint64) {
	for _, ie := range ies {
		switch int64(ie.Id) {
		case int64(ngapgen.IdRANUENGAPID):
			if ie.Value.RANUENGAPID != nil {
				ran = uint64(int64(*ie.Value.RANUENGAPID))
			}
		case int64(ngapgen.IdAMFUENGAPID):
			if ie.Value.AMFUENGAPID != nil {
				amf = uint64(int64(*ie.Value.AMFUENGAPID))
			}
		}
	}
	return
}

func readNGUEIDsDLNAS(ies []ngapgen.DownlinkNASTransportIEsEntry) (ran, amf uint64) {
	for _, ie := range ies {
		switch int64(ie.Id) {
		case int64(ngapgen.IdRANUENGAPID):
			if ie.Value.RANUENGAPID != nil {
				ran = uint64(int64(*ie.Value.RANUENGAPID))
			}
		case int64(ngapgen.IdAMFUENGAPID):
			if ie.Value.AMFUENGAPID != nil {
				amf = uint64(int64(*ie.Value.AMFUENGAPID))
			}
		}
	}
	return
}

func readNGUEIDsPDUSession(ies []ngapgen.PDUSessionResourceSetupRequestIEsEntry) (ran, amf uint64) {
	for _, ie := range ies {
		switch int64(ie.Id) {
		case int64(ngapgen.IdRANUENGAPID):
			if ie.Value.RANUENGAPID != nil {
				ran = uint64(int64(*ie.Value.RANUENGAPID))
			}
		case int64(ngapgen.IdAMFUENGAPID):
			if ie.Value.AMFUENGAPID != nil {
				amf = uint64(int64(*ie.Value.AMFUENGAPID))
			}
		}
	}
	return
}
