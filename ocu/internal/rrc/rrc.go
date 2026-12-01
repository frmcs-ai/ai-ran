// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rrc implements TS 38.331 Radio Resource Control on the
// gNB-CU-CP.
//
// Public surface (kept stable for F1AP integration):
//
//   - Layer interface — HandleULMessage / EncodeDLMessage.
//   - StandardLayer — per-UE FSM-backed implementation.
//   - Snapshot / Release / SetNASConsumer / SetDLNAS.
//
// Internals are built around libs/fsm so every per-UE state
// transition runs on a single goroutine with race-free timers
// (T300, T301, T304, T319 per TS 38.331 §7.1.1). See fsm.go for
// the transition table and §-by-§ spec citations.
//
// Spec coverage in this package (all citations refer to
// TS 38.331 v19.3.0, specs/3gpp/rrc/ts_138331v190300p__NR-RRC.pdf)
//
//   - §4.2.1  RRC states (IDLE/INACTIVE/CONNECTED)
//   - §5.3.3  RRC connection establishment
//   - §5.3.4  Initial AS security activation
//   - §5.3.5  RRC reconfiguration
//   - §5.3.7  RRC connection re-establishment
//   - §5.3.8  RRC connection release
//   - §5.3.13 RRC connection resume
//   - §5.6.1  UE capability transfer
//   - §5.7.1  DL information transfer (DL NAS bearer)
//   - §5.7.2  UL information transfer (UL NAS bearer)
//   - §7.1.1  Timers T300 / T301 / T304 / T319
//
// Cross-protocol integration (specs available locally under
// /specs/3gpp/ and /specs/oran/):
//
//   - TS 38.473 §8.4.1 — F1AP Initial UL RRC Message Transfer (SRB0)
//   - TS 38.473 §8.4.2 — F1AP DL RRC Message Transfer
//   - TS 38.473 §8.4.3 — F1AP UL RRC Message Transfer (SRB1+)
//   - TS 38.473 §8.3.3 — F1AP UE Context Release (gNB-CU initiated)
//   - TS 38.413 §8.6   — NAS Transport (NGAP)
//   - TS 38.413 §8.3.3 — UE Context Release (NGAP)
//   - TS 37.483 §8     — Bearer Context procedures (E1AP)
package rrc

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/libs/fsm"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/pdcp"
)

// Layer is the contract F1AP / E1AP / orchestrator code uses to talk
// to RRC.
type Layer interface {
	HandleULMessage(ueID uint32, srbID uint8, container []byte) bool
	EncodeDLMessage(ueID uint32, kind DLMessage) ([]byte, error)
}

// DLMessage names the DL RRC procedure to trigger from the upper
// layer (NGAP/E1AP). Each value maps to an EvSend* event posted to
// the per-UE FSM.
type DLMessage uint8

const (
	DLRRCSetup DLMessage = iota
	DLSecurityModeCommand
	DLReconfiguration
	DLRelease
	DLResume
	DLReestablishment
	DLUECapabilityEnquiry
	DLInformationTransfer
)

// UEContext is the dashboard-friendly view of a UE's RRC state. The
// real state lives in the per-UE FSM (StandardLayer.fsms[ueID]).
// Snapshot rebuilds these records under a read lock.
type UEContext struct {
	UEID          uint32
	TransactionID uint8
	State         State
}

// NASConsumer is what an upper layer (the NGAP integration) provides
// so the RRC layer can hand UL NAS PDUs up. TS 38.413 §8.6.2.1
// Uplink NAS Transport is what the consumer wraps it in.
type NASConsumer interface {
	OnULNAS(ueID uint32, nasPDU []byte)
}

// CapabilityConsumer is what an upper layer (the orchestrator)
// provides so the RRC layer can hand the decoded
// UECapabilityInformation container up after the TS 38.331 v19.3.0
// clause 5.6.1 procedure. Service and RedCap categories may be set only
// from decoded ASN.1 capability/configuration evidence, never a private
// payload signature.
type CapabilityConsumer interface {
	OnUECapability(ueID uint32, capability []byte)
}

// StandardLayer is the default Layer implementation.
//
// # Concurrency
//
// Each UE has its own *fsm.Machine — that goroutine is the sole
// mutator of that UE's State. StandardLayer.mu serializes only the
// fsms map and per-UE bookkeeping (transactionID, NASBuf). All
// inbound calls (HandleULMessage from F1AP) post events to the
// appropriate FSM and return — there's no lock held across encode
// or send.
//
// SendDL must be set by the caller before any UE arrives. It's the
// F1AP DL RRC Message Transfer plumbing (TS 38.473 §8.4.2).
type StandardLayer struct {
	mu     sync.RWMutex
	fsms   map[uint32]*fsm.Machine
	bk     map[uint32]*ueBook
	nextID atomic.Uint32
	// cellGroup holds each UE's DU CellGroupConfig, from the F1AP
	// DU-to-CU RRC Container (TS 38.473 §9.3.1.26); RRCSetup carries it
	// as masterCellGroup.
	cellGroup     map[uint32][]byte
	srbPDCP       map[uint32]*pdcp.SRBEntity
	logIdentity   map[uint32]logpkg.EventContext
	logIdentityMu sync.RWMutex

	nasMu sync.RWMutex
	nas   NASConsumer
	cap   CapabilityConsumer

	// onResumed fires when a UE completes RRC connection resume
	// (TS 38.331 §5.3.13.4 RRCResumeComplete). The upper layer uses
	// it to clear its RRC_INACTIVE bookkeeping (I-RNTI, paging).
	resumeMu           sync.RWMutex
	onResumed          func(ueID uint32)
	securityMu         sync.RWMutex
	onSecurityComplete func(ueID uint32)
	reconfigMu         sync.RWMutex
	onReconfigComplete func(ueID uint32)

	timers TimerConfig
	log    Logger

	// SendDL is the F1AP DL hook. Signature mirrors F1AP UL/DL RRC
	// Message Transfer (TS 38.473 §8.4.1 Initial UL / §8.4.2 DL /
	// §8.4.3 UL).
	SendDL func(ueID uint32, srbID uint8, pdu []byte)
}

// OnSecurityModeComplete registers the CU-CP continuation invoked only after
// the UE confirms TS 38.331 v19.3.0 clause 5.3.4 AS security activation.
// Initial Context Setup NAS signalling is held behind this boundary so it is
// not delivered under the pre-security SRB1 context.
func (l *StandardLayer) OnSecurityModeComplete(fn func(ueID uint32)) {
	l.securityMu.Lock()
	l.onSecurityComplete = fn
	l.securityMu.Unlock()
}

func (l *StandardLayer) notifySecurityModeComplete(ueID uint32) {
	l.securityMu.RLock()
	fn := l.onSecurityComplete
	l.securityMu.RUnlock()
	if fn != nil {
		fn(ueID)
	}
}

// OnReconfigurationComplete registers the CU-CP continuation invoked when
// the UE confirms that it applied an RRCReconfiguration. A DU context
// response alone does not prove that the UE created its PDCP/SDAP entities.
func (l *StandardLayer) OnReconfigurationComplete(fn func(ueID uint32)) {
	l.reconfigMu.Lock()
	l.onReconfigComplete = fn
	l.reconfigMu.Unlock()
}

func (l *StandardLayer) notifyReconfigurationComplete(ueID uint32) {
	l.reconfigMu.RLock()
	fn := l.onReconfigComplete
	l.reconfigMu.RUnlock()
	if fn != nil {
		fn(ueID)
	}
}

// ueBook is the per-UE record StandardLayer maintains alongside the
// FSM. State lives in the FSM; non-state details live here.
type ueBook struct {
	transactionID uint8
	nasBuf        []byte // pending DL NAS PDU (drained by DLInformationTransfer)
	// measCfg is a pending measurement configuration the next
	// RRCReconfiguration carries to the UE (TS 38.331 §5.5). Set by
	// SetMeasConfig; cleared once encoded.
	measCfg *rrcgen.MeasConfig
	// rbCfg is a pending radio bearer configuration the next
	// RRCReconfiguration carries to the UE (TS 38.331 §5.3.5.6). Set
	// by SetRadioBearerConfig; cleared once encoded.
	rbCfg *rrcgen.RadioBearerConfig
	// masterCellGroup is the pending DU-generated CellGroupConfig delta
	// paired with rbCfg. It carries the RLC bearer the UE must establish.
	masterCellGroup []byte
	// suspendCfg is a pending suspend configuration the next
	// RRCRelease carries (TS 38.331 §5.3.8.3 — release with
	// suspendConfig sends the UE to RRC_INACTIVE). Set by
	// SetSuspendConfig; cleared once encoded.
	suspendCfg *rrcgen.SuspendConfig
	// sec is the AS security context this UE's SecurityModeCommand and
	// RRCReestablishment carry (TS 38.331 §6.3.2 SecurityAlgorithmConfig,
	// §6.3.2 NextHopChainingCount). Set by SetSecurityContext; unlike
	// the staged configurations above it is NOT cleared once encoded,
	// because a reestablishment after the security mode procedure has
	// to reuse the same selection.
	sec SecurityContext
}

// SecurityContext is the AS security selection the CU signals to a UE.
// One record, because the same two values appear in two different DL
// messages: securityAlgorithmConfig in SecurityModeCommand
// (TS 38.331 §6.2.2 SecurityConfigSMC) and in the RadioBearerConfig of
// an RRCReconfiguration, and nextHopChainingCount in RRCReestablishment.
type SecurityContext struct {
	// Ciphering / Integrity are the AS algorithms. The zero values are
	// nea0 / nia0 — legal ENUMERATED members, not "unset" — so Set
	// reports which of them the caller actually chose via Chosen.
	Ciphering rrcgen.CipheringAlgorithm
	Integrity rrcgen.IntegrityProtAlgorithm
	// NextHopChainingCount (TS 38.331 §6.3.2, INTEGER (0..7)) is the
	// NCC from the AMF's NGAP security context. RRCReestablishment
	// carries it so the UE derives the same K_gNB* the CU did.
	NextHopChainingCount int64
	KRRCEnc              [16]byte
	KRRCInt              [16]byte
	// Chosen distinguishes a configured context from the zero value.
	Chosen bool
}

// SetSecurityContext records the AS algorithms and NCC for a UE. Call it
// before DLSecurityModeCommand; encoding fails if it was not called.
func (l *StandardLayer) SetSecurityContext(ueID uint32, sc SecurityContext) {
	sc.Chosen = true
	l.mu.Lock()
	if b, ok := l.bk[ueID]; ok {
		b.sec = sc
	}
	entity := l.srbPDCP[ueID]
	l.mu.Unlock()
	if entity != nil {
		_ = entity.SetSecurity(pdcp.CipherAlg(sc.Ciphering), pdcp.IntegAlg(sc.Integrity), sc.KRRCEnc, sc.KRRCInt)
	}
}

// securityContext returns the UE's configured context or an error.
func (l *StandardLayer) securityContext(ueID uint32) (SecurityContext, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if b, ok := l.bk[ueID]; ok && b.sec.Chosen {
		return b.sec, nil
	}
	return SecurityContext{}, fmt.Errorf("RRC security context is not configured for UE %d", ueID)
}

// NewWithConfig builds a StandardLayer from explicit CU guard durations and
// FSM queue capacity. Non-positive policy is rejected; nil logger is a no-op.
func NewWithConfig(tc TimerConfig, log Logger) (*StandardLayer, error) {
	if err := tc.Validate(); err != nil {
		return nil, fmt.Errorf("rrc: %w", err)
	}
	if log == nil {
		log = nopLogger{}
	}
	return &StandardLayer{
		fsms:        make(map[uint32]*fsm.Machine),
		bk:          make(map[uint32]*ueBook),
		srbPDCP:     make(map[uint32]*pdcp.SRBEntity),
		logIdentity: make(map[uint32]logpkg.EventContext),
		timers:      tc,
		log:         log,
	}, nil
}

// SetCapabilityConsumer binds the UE Capability forwarding target.
// Safe to call once before UE traffic.
func (l *StandardLayer) SetCapabilityConsumer(c CapabilityConsumer) {
	l.mu.Lock()
	l.cap = c
	l.mu.Unlock()
}

// SetNASConsumer binds the UL NAS forwarding target.
func (l *StandardLayer) SetNASConsumer(c NASConsumer) {
	l.nasMu.Lock()
	l.nas = c
	l.nasMu.Unlock()
}

// SetDLNAS queues a DL NAS PDU for a UE; the next DLInformationTransfer
// drains it.
func (l *StandardLayer) SetDLNAS(ueID uint32, nasPDU []byte) {
	l.mu.Lock()
	if b, ok := l.bk[ueID]; ok {
		b.nasBuf = append([]byte(nil), nasPDU...)
	}
	l.mu.Unlock()
}

// ───── inbound (UL CCCH / DCCH) ───────────────────────────────────

// HandleULMessage is called by F1AP for each UL RRC Message Transfer.
// srbID==0 means UL CCCH carried in F1AP Initial UL RRC Message
// Transfer (TS 38.473 §8.4.1); srbID>=1 means UL DCCH carried in
// F1AP UL RRC Message Transfer (TS 38.473 §8.4.3).
func (l *StandardLayer) HandleULMessage(ueID uint32, srbID uint8, container []byte) bool {
	l.ueModuleLog("transport", ueID).With(logpkg.AttrSRBID, fmt.Sprint(srbID)).Debugf("RRC UL received from=UE via=DU/F1-C to=CU-CP srb_id=%d rrc_bytes=%d next=RRC-decode", srbID, len(container))
	if srbID == 0 {
		return l.handleCCCH(ueID, container)
	}
	return l.handleDCCH(ueID, srbID, container)
}

// HandleULPDCPMessage consumes the UL PDCP-PDU carried by F1AP before the
// RRC decoder sees it (local TS 38.473 v19.3.0 clause 8.4.3).
func (l *StandardLayer) HandleULPDCPMessage(ueID uint32, srbID uint8, pdu []byte) bool {
	l.mu.Lock()
	entity := l.srbPDCP[ueID]
	if entity == nil {
		var err error
		entity, err = pdcp.NewSRBEntity(srbID)
		if err != nil {
			l.mu.Unlock()
			l.ueModuleLog("pdcp", ueID).Warnf("[rrc] UL PDCP rejected srb=%d bytes=%d: %v", srbID, len(pdu), err)
			return false
		}
		l.srbPDCP[ueID] = entity
	}
	l.mu.Unlock()
	raw, err := entity.DecodeUL(pdu)
	if err != nil {
		l.ueModuleLog("pdcp", ueID).Warnf("[rrc] UL PDCP rejected srb=%d bytes=%d: %v", srbID, len(pdu), err)
		return false
	}
	l.ueModuleLog("pdcp", ueID).With(logpkg.AttrSRBID, fmt.Sprint(srbID)).Debugf("PDCP UL accepted from=UE via=DU/F1-C to=CU-CP srb_id=%d pdu_bytes=%d rrc_bytes=%d next=RRC-decode", srbID, len(pdu), len(raw))
	return l.HandleULMessage(ueID, srbID, raw)
}

// SetUELogIdentity copies observed radio/F1 identities before the first RRC
// event. It never derives an RNTI from an unrelated UE identifier. Local
// TS 38.473 v19.3.0 clause 8.4.1 carries these in Initial UL RRC transfer.
func (l *StandardLayer) SetUELogIdentity(ueID uint32, duID uint32, rnti *uint16) {
	ctx := logpkg.EventContext{CUUEF1APID: &ueID, DUUEF1APID: &duID}
	if rnti != nil {
		copyRNTI := *rnti
		ctx.RNTI = &copyRNTI
	}
	l.logIdentityMu.Lock()
	if l.logIdentity == nil {
		l.logIdentity = make(map[uint32]logpkg.EventContext)
	}
	l.logIdentity[ueID] = ctx
	l.logIdentityMu.Unlock()
}

func (l *StandardLayer) ueModuleLog(module string, ueID uint32) logpkg.Logger {
	base := logpkg.Module(l.log, "rrc."+module)
	if module == "pdcp" {
		base = logpkg.Module(l.log, "pdcp.srb")
	}
	l.logIdentityMu.RLock()
	ctx := l.logIdentity[ueID]
	l.logIdentityMu.RUnlock()
	ctx.CUUEF1APID = &ueID
	child, err := logpkg.WithContext(base, ctx)
	if err != nil {
		base.Errorf("[rrc] build UE log context ue_id=%d: %v", ueID, err)
		return base
	}
	return child
}

// handleCCCH classifies the UL CCCH PDU and posts the right Setup /
// Reestablishment / Resume event to the FSM.
func (l *StandardLayer) handleCCCH(ueID uint32, raw []byte) bool {
	// Try RRCSetupRequest first — most common.
	if req := (&rrcgen.RRCSetupRequest{}); req.UnmarshalUPER(raw) == nil {
		// Local TS 38.331 v19.3.0, RRCSetupRequest message definition:
		// the establishment cause is signalled by the UE. Log the cause and
		// identity CHOICE only; never expose the S-TMSI or random identity bits.
		l.ueModuleLog("ccch", ueID).Infof("RRCSetupRequest RX received from=UE via=DU/F1-C to=CU-CP srb_id=0 rrc_bytes=%d establishment_cause=%s(%d) initial_identity_choice=%d next=RRC-setup-state-machine", len(raw), req.RrcSetupRequest.EstablishmentCause.String(), req.RrcSetupRequest.EstablishmentCause, req.RrcSetupRequest.UeIdentity.Present)
		m := l.ensureFSM(ueID)
		m.Send(fsm.Event{Type: EvRRCSetupRequest, Data: map[string]any{"raw": raw}})
		return true
	}
	if req := (&rrcgen.RRCReestablishmentRequest{}); req.UnmarshalUPER(raw) == nil {
		l.ueModuleLog("mobility", ueID).Infof("RRCReestablishmentRequest RX received from=UE via=DU/F1-C to=CU-CP srb_id=0 rrc_bytes=%d cause=%s(%d) next=RRC-reestablishment-state-machine", len(raw), req.RrcReestablishmentRequest.ReestablishmentCause.String(), req.RrcReestablishmentRequest.ReestablishmentCause)
		m := l.ensureFSM(ueID)
		m.Send(fsm.Event{Type: EvRRCReestablishmentReq, Data: map[string]any{"raw": raw}})
		return true
	}
	if req := (&rrcgen.RRCResumeRequest{}); req.UnmarshalUPER(raw) == nil {
		l.ueModuleLog("mobility", ueID).Infof("RRCResumeRequest RX received from=UE via=DU/F1-C to=CU-CP srb_id=0 rrc_bytes=%d resume_cause=%s(%d) next=RRC-resume-state-machine", len(raw), req.RrcResumeRequest.ResumeCause.String(), req.RrcResumeRequest.ResumeCause)
		m := l.ensureFSM(ueID)
		m.Send(fsm.Event{Type: EvRRCResumeRequest, Data: map[string]any{"raw": raw}})
		return true
	}
	l.ueModuleLog("ccch", ueID).Warnf("[rrc] UL CCCH decode rejected srb=0 bytes=%d: unsupported or malformed message", len(raw))
	return false
}

// dispatchULDCCH routes an UL-DCCH-Message c1 CHOICE to the same FSM
// events the bare-message chain in handleDCCH produces, extracting the
// dedicatedNASMessage where the message carries one. Returns (handled,
// recognised); recognised=false means the CHOICE arm is one this layer
// does not model, and the caller falls back to the bare chain.
func (l *StandardLayer) dispatchULDCCH(m *fsm.Machine, ueID uint32, c1 *rrcgen.ULDCCHMessageTypeC1) (bool, bool) {
	switch {
	case c1.RrcSetupComplete != nil:
		var nas []byte
		if ies := c1.RrcSetupComplete.CriticalExtensions.RrcSetupComplete; ies != nil {
			nas = []byte(ies.DedicatedNASMessage)
		}
		l.ueModuleLog("dcch", ueID).Infof("RRCSetupComplete RX received from=UE via=DU/F1-C to=CU-CP %s next=RRC-setup-complete-event", setupCompleteLogSummary(c1.RrcSetupComplete))
		m.Send(fsm.Event{Type: EvRRCSetupComplete, Data: map[string]any{"nas": nas}})
		return true, true
	case c1.UlInformationTransfer != nil:
		var nas []byte
		if ies := c1.UlInformationTransfer.CriticalExtensions.UlInformationTransfer; ies != nil && ies.DedicatedNASMessage != nil {
			nas = []byte(*ies.DedicatedNASMessage)
		}
		l.ueModuleLog("dcch", ueID).Debugf("[rrc] ULInformationTransfer received nas_bytes=%d", len(nas))
		m.Send(fsm.Event{Type: EvULInformationTransfer, Data: map[string]any{"nas": nas}})
		return true, true
	case c1.SecurityModeComplete != nil:
		l.ueModuleLog("security", ueID).Infof("[rrc] SecurityMode procedure completed")
		m.Send(fsm.Event{Type: EvSecurityModeComplete})
		l.activateSRBPDCP(ueID)
		l.notifySecurityModeComplete(ueID)
		return true, true
	case c1.RrcReconfigurationComplete != nil:
		l.ueModuleLog("mobility", ueID).Infof("[rrc] RRCReconfiguration completed")
		m.Send(fsm.Event{Type: EvReconfigurationComplete})
		l.notifyReconfigurationComplete(ueID)
		return true, true
	case c1.RrcReestablishmentComplete != nil:
		l.ueModuleLog("mobility", ueID).Infof("[rrc] RRCReestablishment completed")
		m.Send(fsm.Event{Type: EvRRCReestablishmentComp})
		return true, true
	case c1.RrcResumeComplete != nil:
		l.ueModuleLog("mobility", ueID).Infof("[rrc] RRCResume completed")
		m.Send(fsm.Event{Type: EvRRCResumeComplete})
		l.resumeMu.RLock()
		cb := l.onResumed
		l.resumeMu.RUnlock()
		if cb != nil {
			cb(ueID)
		}
		return true, true
	}
	return false, false
}

// handleDCCH classifies DCCH messages. SRB1 carries
// RRCSetupComplete / RRCReconfigurationComplete /
// RRCReestablishmentComplete / RRCResumeComplete /
// SecurityModeComplete / ULInformationTransfer / etc.
func (l *StandardLayer) handleDCCH(ueID uint32, srbID uint8, container []byte) bool {
	m := l.lookupFSM(ueID)
	if m == nil {
		l.ueModuleLog("dcch", ueID).Warnf("[rrc] UL DCCH rejected srb=%d bytes=%d: no UE state machine", srbID, len(container))
		return false
	}
	// TS 38.331 §6.2.1: a real UE frames every SRB1/SRB2 uplink RRC PDU as
	// an UL-DCCH-Message — a CHOICE wrapper (c1 -> rrcSetupComplete /
	// ulInformationTransfer / ...) whose leading bits precede the message
	// body. Decoding that container as a BARE message (below) shifts every
	// field by those bits; because the bare UPER codecs are permissive it
	// still "decodes", but e.g. Msg5's dedicatedNASMessage comes out as a
	// few bytes of garbage instead of the ~30B Registration Request. Try
	// the wrapper first: when c1 decodes the CHOICE tag is unambiguous, so
	// dispatch on it directly. Bare messages (the in-tree UE simulator's
	// framing) fall through to the trial-decode chain unchanged.
	if ul := (&rrcgen.ULDCCHMessage{}); ul.UnmarshalUPER(container) == nil && ul.Message.C1 != nil {
		if handled, ok := l.dispatchULDCCH(m, ueID, ul.Message.C1); ok {
			return handled
		}
	}
	// Try the specific typed procedure messages BEFORE the generic
	// ULInformationTransfer NAS bearer. The bare-message UPER codecs are
	// permissive — an RRCSetupComplete container also round-trips as a
	// ULInformationTransfer — so the generic form must be the last-resort
	// fallback, otherwise Msg5's dedicatedNASMessage would be mistaken
	// for a raw UL NAS PDU (and the whole RRC PDU shipped to the AMF).
	if cmp := (&rrcgen.RRCSetupComplete{}); cmp.UnmarshalUPER(container) == nil {
		// RRCSetupComplete (Msg5, TS 38.331 §5.3.3) carries the initial
		// NAS message (Registration Request) in dedicatedNASMessage.
		// Surface it so the FSM forwards it to NGAP as the Initial UE
		// Message that opens the UE's N2 association with the AMF.
		var nas []byte
		if ies := cmp.CriticalExtensions.RrcSetupComplete; ies != nil {
			nas = []byte(ies.DedicatedNASMessage)
		}
		l.ueModuleLog("dcch", ueID).Infof("RRCSetupComplete RX received from=UE via=DU/F1-C to=CU-CP %s next=RRC-setup-complete-event", setupCompleteLogSummary(cmp))
		m.Send(fsm.Event{Type: EvRRCSetupComplete, Data: map[string]any{"nas": nas}})
		return true
	}
	// A UL NAS bearer (e.g. the Authentication Response carrying RES*)
	// round-trips as several permissive bare-message codecs — notably
	// SecurityModeComplete — so a pure position-based trial-decode would
	// swallow it. Disambiguate by content: if it decodes as an
	// ULInformationTransfer whose dedicatedNASMessage begins with the 5GS
	// extended protocol discriminator (0x7E, TS 24.501 §9.2), it IS a UL
	// NAS bearer. Check it before the typed procedure-complete messages
	// (but after RRCSetupComplete, which owns Msg5's own NAS).
	if ult := (&rrcgen.ULInformationTransfer{}); ult.UnmarshalUPER(container) == nil {
		if ies := ult.CriticalExtensions.UlInformationTransfer; ies != nil && ies.DedicatedNASMessage != nil {
			if nas := []byte(*ies.DedicatedNASMessage); len(nas) >= 2 && nas[0] == 0x7E {
				l.ueModuleLog("dcch", ueID).Debugf("[rrc] ULInformationTransfer received srb=%d nas_bytes=%d", srbID, len(nas))
				m.Send(fsm.Event{Type: EvULInformationTransfer, Data: map[string]any{"nas": nas}})
				return true
			}
		}
	}
	if cmp := (&rrcgen.SecurityModeComplete{}); cmp.UnmarshalUPER(container) == nil {
		m.Send(fsm.Event{Type: EvSecurityModeComplete})
		l.activateSRBPDCP(ueID)
		l.ueModuleLog("security", ueID).Infof("[rrc] SecurityMode procedure completed")
		l.notifySecurityModeComplete(ueID)
		return true
	}
	if cmp := (&rrcgen.RRCReconfigurationComplete{}); cmp.UnmarshalUPER(container) == nil {
		m.Send(fsm.Event{Type: EvReconfigurationComplete})
		l.notifyReconfigurationComplete(ueID)
		return true
	}
	if cmp := (&rrcgen.RRCReestablishmentComplete{}); cmp.UnmarshalUPER(container) == nil {
		m.Send(fsm.Event{Type: EvRRCReestablishmentComp})
		return true
	}
	if cmp := (&rrcgen.RRCResumeComplete{}); cmp.UnmarshalUPER(container) == nil {
		m.Send(fsm.Event{Type: EvRRCResumeComplete})
		l.resumeMu.RLock()
		cb := l.onResumed
		l.resumeMu.RUnlock()
		if cb != nil {
			cb(ueID)
		}
		return true
	}
	if cmp := (&rrcgen.UECapabilityInformation{}); cmp.UnmarshalUPER(container) == nil {
		m.Send(fsm.Event{Type: EvUECapabilityInformation})
		// Surface an owned copy of the successfully decoded
		// UECapabilityInformation container. The upper layer may retain
		// it as evidence, but must not infer a category from an opaque
		// byte prefix; TS 38.331 exposes category evidence as ASN.1 fields.
		l.mu.RLock()
		consumer := l.cap
		l.mu.RUnlock()
		if consumer != nil {
			consumer.OnUECapability(ueID, append([]byte(nil), container...))
		}
		return true
	}
	// Generic UL NAS bearer (TS 38.331 v19.3.0 §5.7.2 UL information
	// transfer; §5.7.1 is the DL leg), tried only after every typed
	// message above fails to decode. Extract
	// the dedicatedNASMessage (e.g. an Authentication Response) — not the
	// whole RRC PDU — so NGAP relays the real NAS to the AMF.
	if ult := (&rrcgen.ULInformationTransfer{}); ult.UnmarshalUPER(container) == nil {
		var nas []byte
		if ies := ult.CriticalExtensions.UlInformationTransfer; ies != nil && ies.DedicatedNASMessage != nil {
			nas = []byte(*ies.DedicatedNASMessage)
		}
		if len(nas) == 0 {
			return false
		}
		m.Send(fsm.Event{Type: EvULInformationTransfer, Data: map[string]any{"nas": nas}})
		return true
	}
	_ = srbID
	return false
}

// ───── outbound (DL CCCH / DCCH) ──────────────────────────────────

// EncodeDLMessage triggers a DL RRC procedure and returns the
// resulting PDU (if any) so the caller can ship it via F1AP.
// Compared to the previous synchronous shape, the FSM now owns the
// timer + state for each procedure; this method posts the
// appropriate EvSend* event.
func (l *StandardLayer) EncodeDLMessage(ueID uint32, kind DLMessage) ([]byte, error) {
	switch kind {
	case DLRRCSetup:
		// Setup is UE-initiated — the FSM already fires sendDL when
		// it processes RRCSetupRequest. Expose a "force encode" path
		// so a unit test or admin RPC can build a Setup without going
		// through the UL leg.
		return l.encodeSetup(ueID)
	case DLSecurityModeCommand:
		if l.lookupFSM(ueID) == nil {
			return nil, errors.New("rrc: no UE context")
		}
		return l.encodeSecurityCommand(ueID)
	case DLReconfiguration:
		if l.lookupFSM(ueID) == nil {
			return nil, errors.New("rrc: no UE context")
		}
		return l.encodeReconfiguration(ueID)
	case DLRelease:
		if l.lookupFSM(ueID) == nil {
			return nil, errors.New("rrc: no UE context")
		}
		return l.encodeRelease(ueID)
	case DLResume:
		return l.encodeResume(ueID)
	case DLReestablishment:
		return l.encodeReestablishment(ueID)
	case DLUECapabilityEnquiry:
		return l.encodeUECapabilityEnquiry(ueID)
	case DLInformationTransfer:
		return l.encodeDLInformationTransfer(ueID)
	}
	return nil, errors.New("rrc: unknown DL kind")
}

// EncodeDLPDCPMessage returns the F1 RRC-Container payload required by local
// TS 38.473 v19.3.0: a DL-DCCH message encapsulated in a PDCP PDU.
func (l *StandardLayer) EncodeDLPDCPMessage(ueID uint32, kind DLMessage) ([]byte, error) {
	raw, err := l.EncodeDLMessage(ueID, kind)
	if err != nil {
		return nil, err
	}
	return l.encodeSRBPDCP(ueID, 1, raw, kind == DLSecurityModeCommand)
}

func (l *StandardLayer) encodeSRBPDCP(ueID uint32, srbID uint8, raw []byte, securityCommand bool) ([]byte, error) {
	l.mu.Lock()
	entity := l.srbPDCP[ueID]
	var err error
	if entity == nil {
		entity, err = pdcp.NewSRBEntity(srbID)
		if err == nil {
			l.srbPDCP[ueID] = entity
		}
	}
	l.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return entity.EncodeDL(raw, securityCommand)
}

func (l *StandardLayer) activateSRBPDCP(ueID uint32) {
	l.mu.RLock()
	entity := l.srbPDCP[ueID]
	l.mu.RUnlock()
	if entity != nil {
		entity.Activate()
	}
}

// ───── effects implementation ─────────────────────────────────────
//
// The FSM calls these via the effects interface. They run on the
// FSM's single goroutine, so no extra synchronization beyond the
// long-lived locks already present on StandardLayer is needed.

func (l *StandardLayer) sendDL(ueID uint32, srbID uint8, payload []byte) error {
	log := l.ueModuleLog("transport", ueID).With(logpkg.AttrSRBID, fmt.Sprint(srbID))
	if l.SendDL == nil {
		log.Errorf("RRC DL blocked from=CU-CP to=UE via=F1-C srb_id=%d rrc_bytes=%d reason=F1-delivery-hook-unavailable", srbID, len(payload))
		return errors.New("rrc: SendDL not wired")
	}
	if srbID != 0 {
		protected, err := l.encodeSRBPDCP(ueID, srbID, payload, false)
		if err != nil {
			log.Warnf("RRC DL blocked from=CU-CP to=UE srb_id=%d rrc_bytes=%d stage=PDCP-encode cause=%v", srbID, len(payload), err)
			return fmt.Errorf("rrc: PDCP encode ue=%d srb=%d: %w", ueID, srbID, err)
		}
		payload = protected
	}
	l.SendDL(ueID, srbID, payload)
	log.Debugf("RRC DL handed-off from=CU-CP to=DU/F1-C for=UE srb_id=%d container_bytes=%d delivery_confirmation=not-observed", srbID, len(payload))
	return nil
}

// StartSecurityModeCommand lets the per-UE FSM own the procedure and sends
// the encoded message through sendDL, the single SRB PDCP/F1 boundary.
func (l *StandardLayer) StartSecurityModeCommand(ueID uint32) error {
	m := l.lookupFSM(ueID)
	if m == nil {
		return errors.New("rrc: no UE context")
	}
	m.Send(fsm.Event{Type: EvSendSecurityMode})
	return nil
}

// SendDLInformationTransfer transports one queued NAS PDU through the same
// SRB PDCP entity used by every other DL-DCCH message. DL information transfer
// has no persistent RRC FSM state of its own (TS 38.331 clause 5.7.1).
func (l *StandardLayer) SendDLInformationTransfer(ueID uint32) error {
	raw, err := l.encodeDLInformationTransfer(ueID)
	if err != nil {
		return err
	}
	return l.sendDL(ueID, 1, raw)
}

func (l *StandardLayer) emitULNAS(ueID uint32, nasPDU []byte) {
	l.nasMu.RLock()
	c := l.nas
	l.nasMu.RUnlock()
	if c != nil {
		c.OnULNAS(ueID, nasPDU)
	}
}

// ───── PDU encoders (UPER from codecs/gen/rrc) ────────────────────

func (l *StandardLayer) txID(ueID uint32) uint8 {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if b, ok := l.bk[ueID]; ok {
		return b.transactionID
	}
	return 0
}

// dlDCCH wraps a DL DCCH message in the TS 38.331 §6.2.1 DL-DCCH-Message
// CHOICE (c1 -> <message>) that a real UE expects on SRB1/SRB2. The
// per-message encoders below used to marshal the BARE message; the
// in-tree UE simulator tolerated that, but a real UE cannot decode a
// bare DLInformationTransfer (byte-diffed on the wire against the
// reference gNB: ours began d0 a9 ..., the reference 2c 85 ... = the c1
// wrapper). RRCSetup (CCCH / SRB0) is not wrapped here — it rides
// DL-CCCH-Message and is handled separately.
func dlDCCH(present int, fill func(c1 *rrcgen.DLDCCHMessageTypeC1)) ([]byte, error) {
	c1 := &rrcgen.DLDCCHMessageTypeC1{Present: present}
	fill(c1)
	msg := &rrcgen.DLDCCHMessage{Message: rrcgen.DLDCCHMessageType{
		Present: rrcgen.DLDCCHMessageTypePresentC1,
		C1:      c1,
	}}
	return msg.MarshalUPER()
}

// SetCellGroupConfig records the DU's CellGroupConfig for a UE, taken
// from the F1AP DU-to-CU RRC Container (TS 38.473 §9.3.1.26). The next
// RRCSetup carries it as masterCellGroup, so the UE applies the radio
// configuration the DU's scheduler actually serves.
func (l *StandardLayer) SetCellGroupConfig(ueID uint32, cg []byte) {
	if len(cg) == 0 {
		return
	}
	l.mu.Lock()
	if l.cellGroup == nil {
		l.cellGroup = map[uint32][]byte{}
	}
	l.cellGroup[ueID] = append([]byte(nil), cg...)
	l.mu.Unlock()
}

func (l *StandardLayer) encodeSetup(ueID uint32) ([]byte, error) {
	// masterCellGroup carries a CellGroupConfig (TS 38.331 §6.3.2) as an
	// OCTET STRING. The DU's own CellGroupConfig arrives in the F1AP
	// DU-to-CU RRC Container (TS 38.473 §9.3.1.26) and is what the UE
	// must apply — the CU owns the RRC message, the DU owns the radio
	// configuration inside it. This implementation requires that DU-owned
	// input before emitting RRCSetup: fabricating a minimal CellGroupConfig
	// would acknowledge establishment without a schedulable radio setup.
	l.mu.Lock()
	mcg := l.cellGroup[ueID]
	l.mu.Unlock()
	if len(mcg) == 0 {
		return nil, fmt.Errorf("rrc setup ue=%d: DU-to-CU RRC Container has no CellGroupConfig", ueID)
	}
	l.ueModuleLog("ccch", ueID).Debugf("[rrc] RRCSetup uses DU CellGroupConfig bytes=%d", len(mcg))
	// SRB1 (TS 38.331 §5.3.5.6.3): add SRB1 with default config.
	srb1 := rrcgen.SRBToAddModList{{SrbIdentity: rrcgen.SRBIdentity(1)}}
	setup := &rrcgen.RRCSetup{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.RRCSetupCriticalExtensions{
			Present: rrcgen.RRCSetupCriticalExtensionsPresentRrcSetup,
			RrcSetup: &rrcgen.RRCSetupIEs{
				RadioBearerConfig: rrcgen.RadioBearerConfig{SrbToAddModList: &srb1},
				MasterCellGroup:   mcg,
			},
		},
	}
	// RRCSetup rides DL-CCCH-Message (TS 38.331 §6.2.1): SRB0 carries the
	// c1 CHOICE wrapper, not a bare RRCSetup. Without it the UE decodes
	// the PDU as the neighbouring choice (rrcReject) and drops the
	// connection at T300 — "waitTime should be always included in
	// RRCReject message" is exactly that mis-decode.
	msg := &rrcgen.DLCCCHMessage{
		Message: rrcgen.DLCCCHMessageType{
			Present: rrcgen.DLCCCHMessageTypePresentC1,
			C1: &rrcgen.DLCCCHMessageTypeC1{
				Present:  rrcgen.DLCCCHMessageTypeC1PresentRrcSetup,
				RrcSetup: setup,
			},
		},
	}
	return msg.MarshalUPER()
}

// encodeSecurityCommand builds the SecurityModeCommand (TS 38.331
// §5.3.4 Initial AS security activation).
//
// criticalExtensions has to select its securityModeCommand arm and fill
// the body: TS 38.331 declares SecurityModeCommand-IEs with
// "securityConfigSMC SecurityConfigSMC" and SecurityConfigSMC with
// "securityAlgorithmConfig SecurityAlgorithmConfig" — neither OPTIONAL.
// Leaving criticalExtensions at its zero value selected no alternative
// at all, and the encoder rejected the message ("CHOICE: no alternative
// selected"), so this procedure produced no PDU: the CU could never
// activate AS security. The same held for RRCResume, RRCReestablishment
// and UECapabilityEnquiry below.
func (l *StandardLayer) encodeSecurityCommand(ueID uint32) ([]byte, error) {
	sec, err := l.securityContext(ueID)
	if err != nil {
		return nil, err
	}
	integ := sec.Integrity
	cmd := &rrcgen.SecurityModeCommand{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.SecurityModeCommandCriticalExtensions{
			Present: rrcgen.SecurityModeCommandCriticalExtensionsPresentSecurityModeCommand,
			SecurityModeCommand: &rrcgen.SecurityModeCommandIEs{
				SecurityConfigSMC: rrcgen.SecurityConfigSMC{
					SecurityAlgorithmConfig: rrcgen.SecurityAlgorithmConfig{
						CipheringAlgorithm:     sec.Ciphering,
						IntegrityProtAlgorithm: &integ,
					},
				},
			},
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentSecurityModeCommand, func(c *rrcgen.DLDCCHMessageTypeC1) { c.SecurityModeCommand = cmd })
}

// SetMeasConfig stages a measurement configuration (TS 38.331 §5.5)
// for the UE; the next RRCReconfiguration carries it and clears the
// pending slot. Use BuildA3MeasConfig to construct one. A nil params
// pointer is ignored.
func (l *StandardLayer) SetMeasConfig(ueID uint32, mc *rrcgen.MeasConfig) {
	if mc == nil {
		return
	}
	l.mu.Lock()
	if b, ok := l.bk[ueID]; ok {
		b.measCfg = mc
	}
	l.mu.Unlock()
}

// SetRadioBearerConfig stages a radio bearer configuration (TS 38.331
// §5.3.5.6) for the UE; the next RRCReconfiguration carries it and
// clears the pending slot. Use BuildRadioBearerConfig to construct one.
// A nil pointer is ignored.
func (l *StandardLayer) SetRadioBearerConfig(ueID uint32, rbc *rrcgen.RadioBearerConfig) {
	if rbc == nil {
		return
	}
	l.mu.Lock()
	if b, ok := l.bk[ueID]; ok {
		b.rbCfg = rbc
	}
	l.mu.Unlock()
}

// SetPendingCellGroupConfig stages the DU-generated CellGroupConfig received
// in F1 UE Context Modification Response. The CU transports these bytes
// unchanged in RRCReconfiguration.masterCellGroup.
func (l *StandardLayer) SetPendingCellGroupConfig(ueID uint32, cg []byte) {
	if len(cg) == 0 {
		return
	}
	l.mu.Lock()
	if b, ok := l.bk[ueID]; ok {
		b.masterCellGroup = append([]byte(nil), cg...)
	}
	l.mu.Unlock()
}

// StartRadioBearerReconfiguration stages a RadioBearerConfig and lets the
// RRC FSM originate exactly one RRCReconfiguration through its F1 SendDL
// hook. Local TS 38.331 v19.3.0 clauses 5.3.5.2, 5.3.5.3 and 5.3.5.6
// require the UE to apply the bearer configuration and answer with
// RRCReconfigurationComplete; the caller waits for that callback.
func (l *StandardLayer) StartRadioBearerReconfiguration(ueID uint32, rbc *rrcgen.RadioBearerConfig) error {
	if rbc == nil {
		return errors.New("rrc: RadioBearerConfig is required")
	}
	m := l.lookupFSM(ueID)
	if m == nil {
		return errors.New("rrc: no UE context")
	}
	l.SetRadioBearerConfig(ueID, rbc)
	m.Send(fsm.Event{Type: EvSendReconfiguration})
	return nil
}

func (l *StandardLayer) encodeReconfiguration(ueID uint32) ([]byte, error) {
	// Drain any pending measurement + radio bearer config for this UE.
	l.mu.Lock()
	var mc *rrcgen.MeasConfig
	var rbc *rrcgen.RadioBearerConfig
	var masterCellGroup []byte
	if b, ok := l.bk[ueID]; ok {
		mc = b.measCfg
		b.measCfg = nil
		rbc = b.rbCfg
		b.rbCfg = nil
		masterCellGroup = append([]byte(nil), b.masterCellGroup...)
		b.masterCellGroup = nil
	}
	l.mu.Unlock()

	// Always select the rrcReconfiguration critical-extension arm
	// (TS 38.331 §6.2.2 c1 → rrcReconfiguration); the IEs body
	// carries the RadioBearerConfig and/or MeasConfig when staged,
	// else an empty body.
	ies := &rrcgen.RRCReconfigurationIEs{
		RadioBearerConfig: rbc,
		MeasConfig:        mc,
	}
	if len(masterCellGroup) > 0 {
		// masterCellGroup was added in RRCReconfiguration-v1530-IEs and is
		// carried through the nonCriticalExtension chain in the checked-in
		// TS 38.331 ASN.1. The contained CellGroupConfig remains DU-owned.
		ies.NonCriticalExtension = &rrcgen.RRCReconfigurationV1530IEs{
			MasterCellGroup: masterCellGroup,
		}
	}
	cfg := &rrcgen.RRCReconfiguration{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.RRCReconfigurationCriticalExtensions{
			Present:            rrcgen.RRCReconfigurationCriticalExtensionsPresentRrcReconfiguration,
			RrcReconfiguration: ies,
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentRrcReconfiguration, func(c *rrcgen.DLDCCHMessageTypeC1) { c.RrcReconfiguration = cfg })
}

func (l *StandardLayer) encodeRelease(ueID uint32) ([]byte, error) {
	// Drain any staged suspend configuration (TS 38.331 §5.3.8.3 —
	// an RRCRelease carrying suspendConfig moves the UE to
	// RRC_INACTIVE instead of RRC_IDLE).
	l.mu.Lock()
	var sc *rrcgen.SuspendConfig
	if b, ok := l.bk[ueID]; ok {
		sc = b.suspendCfg
		b.suspendCfg = nil
	}
	l.mu.Unlock()

	// The criticalExtensions CHOICE always selects the c1 →
	// rrcRelease arm (TS 38.331 §6.2.2); suspendConfig rides in the
	// IEs body only when staged.
	rel := &rrcgen.RRCRelease{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.RRCReleaseCriticalExtensions{
			Present: rrcgen.RRCReleaseCriticalExtensionsPresentRrcRelease,
			RrcRelease: &rrcgen.RRCReleaseIEs{
				SuspendConfig: sc,
			},
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentRrcRelease, func(c *rrcgen.DLDCCHMessageTypeC1) { c.RrcRelease = rel })
}

// encodeResume builds the RRCResume (TS 38.331 §5.3.13). Every field of
// RRCResume-IEs is OPTIONAL, so the body is empty here, but the
// criticalExtensions CHOICE still has to select the rrcResume arm.
func (l *StandardLayer) encodeResume(ueID uint32) ([]byte, error) {
	r := &rrcgen.RRCResume{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.RRCResumeCriticalExtensions{
			Present:   rrcgen.RRCResumeCriticalExtensionsPresentRrcResume,
			RrcResume: &rrcgen.RRCResumeIEs{},
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentRrcResume, func(c *rrcgen.DLDCCHMessageTypeC1) { c.RrcResume = r })
}

// encodeReestablishment builds the RRCReestablishment (TS 38.331
// §5.3.7). TS 38.331 declares RRCReestablishment-IEs with
// "nextHopChainingCount NextHopChainingCount" — mandatory — and the UE
// uses it to derive the same K_gNB* the CU did, so it comes from the
// UE's security context rather than being written here.
func (l *StandardLayer) encodeReestablishment(ueID uint32) ([]byte, error) {
	sec, err := l.securityContext(ueID)
	if err != nil {
		return nil, err
	}
	r := &rrcgen.RRCReestablishment{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.RRCReestablishmentCriticalExtensions{
			Present: rrcgen.RRCReestablishmentCriticalExtensionsPresentRrcReestablishment,
			RrcReestablishment: &rrcgen.RRCReestablishmentIEs{
				NextHopChainingCount: rrcgen.NextHopChainingCount(sec.NextHopChainingCount),
			},
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentRrcReestablishment, func(c *rrcgen.DLDCCHMessageTypeC1) { c.RrcReestablishment = r })
}

// encodeUECapabilityEnquiry builds the UECapabilityEnquiry (TS 38.331
// §5.6.1). TS 38.331 declares UECapabilityEnquiry-IEs with
// "ue-CapabilityRAT-RequestList UE-CapabilityRAT-RequestList" —
// mandatory, SIZE (1..maxRAT-CapabilityContainers) — so an empty body
// is not encodable. One entry, rat-Type nr (index 0 of RAT-Type
// ENUMERATED {nr, eutra-nr, eutra, utra-fdd-v1610, ...}): this is an
// NR-only gNB, and asking for E-UTRA capabilities it cannot use would
// only make the UE build a container nothing reads.
func (l *StandardLayer) encodeUECapabilityEnquiry(ueID uint32) ([]byte, error) {
	e := &rrcgen.UECapabilityEnquiry{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.UECapabilityEnquiryCriticalExtensions{
			Present: rrcgen.UECapabilityEnquiryCriticalExtensionsPresentUeCapabilityEnquiry,
			UeCapabilityEnquiry: &rrcgen.UECapabilityEnquiryIEs{
				UeCapabilityRATRequestList: rrcgen.UECapabilityRATRequestList{
					{RatType: rrcgen.RATType_Nr},
				},
			},
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentUeCapabilityEnquiry, func(c *rrcgen.DLDCCHMessageTypeC1) { c.UeCapabilityEnquiry = e })
}

func (l *StandardLayer) encodeDLInformationTransfer(ueID uint32) ([]byte, error) {
	// Drain the queued DL NAS PDU (set by SetDLNAS from the NGAP
	// DownlinkNASTransport, e.g. the AMF's Authentication Request) and
	// carry it in dedicatedNASMessage — TS 38.331 §5.7.1.
	l.mu.Lock()
	var nas []byte
	if b, ok := l.bk[ueID]; ok {
		nas = b.nasBuf
		b.nasBuf = nil
	}
	l.mu.Unlock()

	ies := &rrcgen.DLInformationTransferIEs{}
	if len(nas) > 0 {
		d := rrcgen.DedicatedNASMessage(nas)
		ies.DedicatedNASMessage = &d
	}
	pdu := &rrcgen.DLInformationTransfer{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(int64(l.txID(ueID))),
		CriticalExtensions: rrcgen.DLInformationTransferCriticalExtensions{
			Present:               rrcgen.DLInformationTransferCriticalExtensionsPresentDlInformationTransfer,
			DlInformationTransfer: ies,
		},
	}
	return dlDCCH(rrcgen.DLDCCHMessageTypeC1PresentDlInformationTransfer, func(c *rrcgen.DLDCCHMessageTypeC1) { c.DlInformationTransfer = pdu })
}

// ───── FSM lifecycle ──────────────────────────────────────────────

// ensureFSM gets or creates the per-UE FSM. First-call: allocates a
// fresh transaction ID, starts the FSM goroutine, registers the
// bookkeeping record. Idempotent on subsequent calls.
func (l *StandardLayer) ensureFSM(ueID uint32) *fsm.Machine {
	l.mu.RLock()
	m, ok := l.fsms[ueID]
	l.mu.RUnlock()
	if ok {
		return m
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if m, ok := l.fsms[ueID]; ok {
		return m
	}
	m = newUEMachine(ueID, l, l.timers, l.log)
	m.Start()
	l.fsms[ueID] = m
	l.bk[ueID] = &ueBook{transactionID: uint8(l.nextID.Add(1) % 4)}
	return m
}

func (l *StandardLayer) lookupFSM(ueID uint32) *fsm.Machine {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.fsms[ueID]
}

// Snapshot returns a copy of every UE record (UEID, transaction ID,
// current FSM state). Safe to call from any goroutine.
func (l *StandardLayer) Snapshot() []UEContext {
	l.mu.RLock()
	defer l.mu.RUnlock()
	out := make([]UEContext, 0, len(l.fsms))
	for id, m := range l.fsms {
		st, _ := m.State().(State)
		tx := uint8(0)
		if b, ok := l.bk[id]; ok {
			tx = b.transactionID
		}
		out = append(out, UEContext{UEID: id, TransactionID: tx, State: st})
	}
	return out
}

// Release tears down the per-UE FSM and drops the bookkeeping
// record. Idempotent. Use this from the F1AP UE Context Release
// Complete path (TS 38.473 §8.3.3 gNB-CU-initiated UE Context
// Release) — alternatively, post
// EvF1UEContextReleased to the FSM to transition state but keep
// the context for resume.
func (l *StandardLayer) Release(ueID uint32) {
	log := l.ueModuleLog("lifecycle", ueID)
	l.mu.Lock()
	m, ok := l.fsms[ueID]
	delete(l.fsms, ueID)
	delete(l.bk, ueID)
	l.logIdentityMu.Lock()
	delete(l.logIdentity, ueID)
	l.logIdentityMu.Unlock()
	l.mu.Unlock()
	if ok {
		m.Stop()
		log.Infof("RRC UE context released component=CU-CP action=stop-UE-state-machine correlation=retained-on-this-record")
	}
}

// State returns the current FSM state for a UE, or StateIdle if no
// context exists.
func (l *StandardLayer) State(ueID uint32) State {
	m := l.lookupFSM(ueID)
	if m == nil {
		return StateIdle
	}
	st, _ := m.State().(State)
	return st
}

// Nop satisfies Layer with no-op semantics — useful in unit tests
// for upper layers that need a Layer but don't care about its
// behaviour.
type Nop struct{}

// HandleULMessage discards the call.
func (Nop) HandleULMessage(uint32, uint8, []byte) bool { return false }

// EncodeDLMessage returns nil, nil.
func (Nop) EncodeDLMessage(uint32, DLMessage) ([]byte, error) {
	return nil, nil
}

// Compile-time check: StandardLayer satisfies the effects interface
// the FSM uses internally.
var _ effects = (*StandardLayer)(nil)
