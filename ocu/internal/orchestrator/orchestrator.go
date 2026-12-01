// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package orchestrator chains NGAP, E1AP, and F1AP procedures inside
// the CU-CP so a single PDU Session Resource Setup from the AMF
// triggers the matching E1 BearerContextSetup toward the CU-UP and
// the matching F1 UEContextSetup toward the DU. It also fans
// UEContextRelease back through both interfaces when the AMF
// releases.
//
// The package intentionally has no protocol knowledge of its own —
// it sits between Manager objects, mapping NGAP RAN UE IDs onto
// E1 / F1 UE IDs and tracking the cross-protocol UE record.
package orchestrator

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/slice"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/cho"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/pdcp"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/sliceadm"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// Logger is the minimal logger contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
	Debugf(format string, args ...any)
	With(kv ...any) logpkg.Logger
}

// Config contains mandatory local policy; none of these values is fixed by
// the cited 3GPP procedures.
type Config struct {
	AlgorithmPolicy             AlgorithmPolicy
	UPIntegrityProtection       uint8
	UPConfidentialityProtection uint8
	ServingPLMN                 [3]byte
	ActivityNotificationLevel   uint8
	PDCPSNSizeUL                uint8
	PDCPSNSizeDL                uint8
	PDCPDiscardTimerMS          uint32
	PDCPTReorderingMS           uint32
	RLCMode                     string
	PDCPDuplication             bool
	RejectUnknownSlices         bool
	SDAPHeaderUL                bool
	SDAPHeaderDL                bool
}

// SecurityContext is the AS-key material the AMF delivered via
// InitialContextSetup. The orchestrator forwards it to RRC for
// SecurityModeCommand and to PDCP for cipher/integ keys.
type SecurityContext struct {
	KgNB      [32]byte
	KRRCEnc   [16]byte
	KRRCInt   [16]byte
	KUPEnc    [16]byte
	KUPInt    [16]byte
	CipherAlg pdcp.CipherAlg
	IntegAlg  pdcp.IntegAlg
	NCC       int64
}

// UERecord ties one UE's identities across the three protocols.
type UERecord struct {
	RANUENGAPID                 uint64
	AMFUENGAPID                 uint64
	CUCPUEE1ID                  e1ap.UEID
	CUUEF1ID                    f1ap.UEID
	Sec                         *SecurityContext
	UEDLAggregateMaximumBitRate uint64

	// Per-UE QoS flow inventory derived from the most recent NGAP
	// PDU Session Resource Setup. The orchestrator consults this when
	// driving E1/F1 setup. RLC mode and PDCP duplication are not inferred
	// from 5QI; they come from Config's explicit local bearer policy.
	Flows []ngap.SessionFlowProfiles

	// PendingPDUSession holds the AMF request until both the CU-UP and DU
	// have confirmed their bearer work. Local TS 38.413 v19.3.0 clauses
	// 8.2.1 and 9.3.4.2 require the response to describe the resources that
	// were actually established; it must not precede E1/F1 completion.
	PendingPDUSession *PendingPDUSessionSetup

	// PendingInitialContextNAS is the optional NAS-PDU from NGAP Initial
	// Context Setup Request. TS 38.331 v19.3.0 clause 5.3.4 requires AS
	// security activation first; onSecurityModeComplete drains this exact
	// payload through DLInformationTransfer without synthesising a fallback.
	PendingInitialContextNAS []byte

	// Category populated by SetUECategory after UE Radio
	// Capability and S-NSSAI evidence retained without private signatures.
	Category f1ap.UECategory

	// AdmittedSlices is the per-S-NSSAI reservations the
	// Per-slice admission reservations held for this UE. Released
	// when the bearer FSM transitions RELEASED.
	AdmittedSlices []SliceReservation

	// AdmittedGBR is the per-slice aggregate GBR (kbit/s) this UE
	// reserved (TS 23.501 §5.7.2). Released alongside AdmittedSlices.
	AdmittedGBR []SliceGBRReservation

	// PDCPCounts is the per-DRB COUNT cache fed by the CU-UP's E1
	// gNB-CU-UP Counter Check (TS 37.483 §8.3.9) — the live
	// data-path values the Xn DC counter check verifies against.
	PDCPCounts map[uint8]e1ap.DRBCount

	// RRC_INACTIVE bookkeeping (TS 38.331 §5.3.8.3). Inactive is set
	// when the CU suspends the UE with an RRCRelease carrying
	// suspendConfig; FullIRNTI (40-bit) / ShortIRNTI (24-bit) are the
	// I-RNTI pair allocated at suspension (§6.3.2). Cleared on resume.
	Inactive   bool
	FullIRNTI  uint64
	ShortIRNTI uint32
}

// PendingPDUSessionSetup is the cross-interface transaction state for one
// NGAP PDU Session Resource Setup procedure.
type PendingPDUSessionSetup struct {
	NASPDUs                [][]byte
	Tunnels                []e1ap.F1UTunnel
	RRCReconfigurationSent bool
}

// SliceGBRReservation records the GBR a UE reserved on a slice so the
// exact amount can be released on bearer teardown.
type SliceGBRReservation struct {
	Key    slice.Key
	DLKbps int64
	ULKbps int64
}

type SliceReservation struct {
	Key   slice.Key
	Flows int32
}

// E1Handler is the narrow surface the orchestrator drives on the
// CU-UP-facing E1AP manager. e1ap.Manager satisfies this set
// implicitly; tests use a stub.
type E1Handler interface {
	Bearers() *e1ap.BearerTable
	SendBearerContextSetupWithFlows(cucp e1ap.UEID, setup e1ap.BearerSetup) error
	SendBearerContextRelease(cucp e1ap.UEID, cause *e1apgen.Cause) error
	// SendBearerContextModificationWithQoS retargets one QoS flow's
	// 5QI/GBR on the CU-UP (local TS 37.483 v19.3.0 clause 8.3.2)
	// Style-2 backend.
	SendBearerContextModificationWithQoS(cucp e1ap.UEID, upd e1ap.QoSFlowUpdate) error
	SendBearerContextModificationWithF1DLTunnels(cucp e1ap.UEID, tunnels []e1ap.F1DLTunnel) error
	OnBearerReleased(cb func(e1ap.UEID))
}

// F1Handler is the narrow surface for the F1AP manager.
type F1Handler interface {
	SendUEContextReleaseCommand(cuUEID f1ap.UEID, cause *f1apgen.Cause) error
	SendUEContextModificationForFlows(cuUEID f1ap.UEID, flows []f1ap.FlowConfig) error
	// SendUEContextModificationWithTunnels carries the E1→F1
	// handoff: DRB setup carrying the CU-UP's UL F1-U tunnels.
	SendUEContextModificationWithTunnels(cuUEID f1ap.UEID, flows []f1ap.FlowConfig, tunnels []f1ap.DRBTunnel) error
	SendDLRRCMessageTransfer(cuUEID f1ap.UEID, srbID uint8, pdu []byte) error
	// SendUEContextSetupRequest establishes the DU-side UE context +
	// SRB1 (TS 38.473 §8.3.1) so downlink DCCH (DL NAS on SRB1) can be
	// scheduled and the DU's T_UeCtxSetup guard is cancelled. In this
	// AMF-less/test path there is no InitialContextSetup to trigger it,
	// so the orchestrator drives it right after RRCSetupComplete.
	SendUEContextSetupRequest(cuUEID f1ap.UEID, extraIEs []f1apgen.UEContextSetupRequestIEsEntry) error
	// PageAllDUs broadcasts an F1AP Paging (TS 38.473 §8.7) to every
	// associated DU; used for RAN paging of RRC_INACTIVE UEs.
	PageAllDUs(pi *f1apgen.PagingIdentity, cells *f1apgen.PagingCellList) (int, error)
}

// NGAPClient is the narrow NGAP surface.
type NGAPClient interface {
	SendInitialUEMessage(nasPDU []byte, cause ngap.EstablishmentCause) (uint64, error)
	SendUEContextReleaseRequest(ranUE uint64, cause *ngapgen.Cause) error
	SendUplinkNASTransport(ranUE uint64, nasPDU []byte) error
	SendPDUSessionResourceSetupResponse(ranUE uint64, results []ngap.PDUSessionResult) error
	SetOrchestrator(o ngap.Orchestrator)
}

// Orchestrator owns the cross-manager UE table.
type Orchestrator struct {
	cfg    Config
	ngm    NGAPClient
	e1m    E1Handler
	f1m    F1Handler
	rrc    *rrc.StandardLayer
	slices *sliceadm.Table
	log    Logger

	choMu sync.Mutex
	cho   *cho.Manager

	// mobility policy: the vendor-mmt-ocu-extension mmtMobilityPolicy
	// container, installed by SetMobilityPolicy at start and on every
	// O1 commit; read by the next CHO preparation and RRC_INACTIVE
	// suspension.
	policyMu    sync.RWMutex
	choTTL      time.Duration
	pagingCycle rrcgen.PagingCycle
	choTrigger  *rrc.CHOTriggerParams

	mu    sync.RWMutex
	byRAN map[uint64]*UERecord

	// algPolicy is the operator's prioritised list of permitted AS
	// algorithms (TS 33.501 §6.7.3.0). New rejects an empty policy.
	secMu                       sync.RWMutex
	algPolicy                   AlgorithmPolicy
	upIntegrityProtection       uint8
	upConfidentialityProtection uint8

	// irntiCtr feeds the per-suspension I-RNTI allocator (see
	// SuspendUE in inactive.go). Monotonic; never reused within a
	// CU-CP lifetime.
	irntiCtr atomic.Uint64

	// Counter observers set by main.go to publish
	// cpcounters on URLLC events. All fields are nil-safe.
	counterMu sync.Mutex
	counters  Counters

	// dcCounterCheck fans fresh CU-UP COUNTs out to Xn DC peers
	// Guarded by counterMu and set by main.
	dcCounterCheck func(xnUE uint32, bearers []xnap.BearerCount)
}

// Counters is the upper-layer observer for URLLC / MIoT /
// preemption / RedCap events. main.go binds these to cpcounters.
// On* helpers. All fields are optional; nil functions are no-ops.
type Counters struct {
	URLLCBearerActive    func()
	URLLCBearerReleased  func()
	URLLCFlowAdmitted    func(n int)
	MIoTBearerActive     func()
	MIoTBearerReleased   func()
	MIoTFlowAdmitted     func(n int)
	RedCapAdmitted       func()
	RedCapReleased       func()
	SliceUERejected      func()
	SliceFlowsRejected   func()
	SliceBearersRejected func()
	SliceGBRRejected     func()
	PDCPDupArmed         func()
	PDCPDupCleared       func()
	ARPPreemption        func()
	// RANPagingSent fires once per F1AP Paging fan-out triggered by
	// an E1AP DL Data Notification for an INACTIVE UE (TS 38.473
	// §8.7 / TS 37.483 §8.3.7).
	RANPagingSent func()
}

// SetCounters installs the per-event counter observers. Safe to
// call after New.
func (o *Orchestrator) SetCounters(c Counters) {
	o.counterMu.Lock()
	o.counters = c
	o.counterMu.Unlock()
}

func (o *Orchestrator) snapshotCounters() Counters {
	o.counterMu.Lock()
	defer o.counterMu.Unlock()
	return o.counters
}

// SetRRC binds the RRC layer so the orchestrator can drive Security
// Mode Command + Reconfiguration after E1 bearer setup completes.
// It also registers the resume observer that clears RRC_INACTIVE
// bookkeeping when the UE comes back (TS 38.331 §5.3.13.4).
func (o *Orchestrator) SetRRC(r *rrc.StandardLayer) {
	o.rrc = r
	if r != nil {
		// StandardLayer owns the single RRC -> SRB PDCP -> F1 send path.
		// Production may install the same hook during F1 construction;
		// bind it here when absent so no orchestrator call site bypasses
		// PDCP by writing an RRC SDU directly into the F1 container.
		if r.SendDL == nil && o.f1m != nil {
			r.SendDL = func(ueID uint32, srbID uint8, pdu []byte) {
				if err := o.f1m.SendDLRRCMessageTransfer(f1ap.UEID(ueID), srbID, pdu); err != nil {
					o.ueLog(0, f1ap.UEID(ueID)).Errorf("[orch] RRC PDCP/F1 send failed srb=%d bytes=%d: %v", srbID, len(pdu), err)
				}
			}
		}
		r.OnResumed(o.onUEResumed)
		r.OnSecurityModeComplete(o.onSecurityModeComplete)
	}
}

// SetCHOManager binds the conditional-handover manager so the orchestrator
// can deliver §5.3.5.13.3 RRCReconfiguration when all candidates
// transition to READY.
//
// The orchestrator installs an AllReadyHandler that encodes the
// candidate list via rrc.EncodeCHOReconfiguration and ships the
// PDU via F1AP SendDLRRCMessageTransfer on SRB1.
func (o *Orchestrator) SetCHOManager(cm *cho.Manager) {
	o.choMu.Lock()
	o.cho = cm
	o.choMu.Unlock()
	if cm == nil {
		return
	}
	cm.SetAllReadyHandler(o.onCHOAllReady)
}

// PrepareCHOFromPeerNames is the entry the RIC RC dispatcher
// drives via rcMobilityAdapter.TriggerCHOPrep. It maps the XnAP
// UE ID and peer-name list into cho.Manager.Prepare.
//
// peerNames is the comma-separated list the RIC sends in
// ParamCHOPeerNames; the orchestrator allocates per-candidate
// XnAP UE IDs + drives the per-target HandoverRequest.
//
// Candidate TTL is the mmtMobilityPolicy/choCandidateTtlMs leaf of the
// GNBCUCPFunction, managed over O1 and installed by SetMobilityPolicy.
func (o *Orchestrator) PrepareCHOFromPeerNames(xnUEID int64, peerNames []string, cause string) error {
	o.choMu.Lock()
	mgr := o.cho
	o.choMu.Unlock()
	if mgr == nil {
		return fmt.Errorf("CHO manager is unavailable for UE %d", xnUEID)
	}
	rec := o.findByXnUEID(xnUEID)
	if rec == nil {
		return fmt.Errorf("no UE record for Xn UE ID %d", xnUEID)
	}
	if len(peerNames) == 0 {
		return fmt.Errorf("CHO peer list is empty for UE %d", xnUEID)
	}
	snap := o.urllcSnapForCHO(rec.Flows)
	targets := make([]cho.Target, 0, len(peerNames))
	for _, name := range peerNames {
		targets = append(targets, cho.Target{
			PeerName:  name,
			URLLCSnap: snap,
		})
	}
	mgr.Prepare(rec.RANUENGAPID, targets, o.choCandidateTTL())
	o.log.Infof("[orch] CHO prep requested ue=%d ran=%d peers=%d cause=%s",
		xnUEID, rec.RANUENGAPID, len(targets), cause)
	return nil
}

// findByXnUEID returns the UERecord whose XnAP UE ID matches.
// UE records do not currently store XnAP IDs explicitly, so this adapter
// maps through the documented F1 UE ID integration contract.
// HOFSM (xnUEID == CU UE F1AP ID for normal HOs). For CHO-allocated
// IDs (range 1_000_000+), the lookup is best-effort.
func (o *Orchestrator) findByXnUEID(xnUEID int64) *UERecord {
	if xnUEID == 0 {
		return nil
	}
	o.mu.RLock()
	defer o.mu.RUnlock()
	for _, rec := range o.byRAN {
		if int64(rec.CUUEF1ID) == xnUEID {
			return rec
		}
	}
	return nil
}

// urllcSnapForCHO derives an XnAP HOFlowSnapshot from a UE's
// staged flow inventory so the target gNB receives the URLLC
// posture in HandoverRequest.
func (o *Orchestrator) urllcSnapForCHO(sessions []ngap.SessionFlowProfiles) xnap.HOFlowSnapshot {
	for _, s := range sessions {
		if s.SliceSST == slice.SSTURLLC {
			for _, f := range s.Flows {
				return xnap.HOFlowSnapshot{
					FiveQI:               f.Behavior.FiveQI,
					URLLC:                true,
					PDCPDuplication:      o.cfg.PDCPDuplication,
					ARPPriority:          f.ARPPriority,
					PreemptCapability:    f.PreemptCapability,
					PreemptVulnerability: f.PreemptVulnerability,
				}
			}
		}
	}
	return xnap.HOFlowSnapshot{}
}

// onCHOAllReady is the orchestrator's response to all CHO
// candidates being prepared. We map the cho UE ID (== RAN UE
// NGAP ID by convention) to the CU UE F1AP ID, encode the
// RRCReconfiguration carrying the conditionalReconfiguration IE,
// and deliver via F1AP DL RRC Message Transfer on SRB1.
func (o *Orchestrator) onCHOAllReady(ueID uint64, ctx *cho.Context) {
	rec := o.findByRAN(ueID)
	if rec == nil {
		o.log.Warnf("[orch] CHO AllReady: no UERecord for ran=%d", ueID)
		return
	}
	cuue := rec.CUUEF1ID
	if cuue == 0 {
		o.log.Warnf("[orch] CHO AllReady ran=%d: no F1 UE ID bound; cannot deliver", ueID)
		return
	}
	if o.rrc == nil {
		o.log.Warnf("[orch] CHO AllReady ran=%d: RRC layer unbound", ueID)
		return
	}
	cands := make([]rrc.CHOCandidateConfig, 0, len(ctx.Candidates))
	for i, c := range ctx.Candidates {
		if c.State != cho.StateReady {
			continue
		}
		// CondReconfigID is 1..8 per TS 38.331 §6.3.2; use the
		// candidate's position in the list (1-indexed).
		id := uint8(i + 1)
		if id > 8 {
			break // spec sizeUB:8 — drop overflow candidates
		}
		cands = append(cands, rrc.CHOCandidateConfig{
			CondReconfigID: id,
			RRCConfig:      c.RRCConfig,
		})
	}
	if len(cands) == 0 {
		o.log.Warnf("[orch] CHO AllReady ran=%d: zero ready candidates", ueID)
		return
	}
	// The execution condition (TS 38.331 5.3.5.13.2: the condExecutionCond
	// names measIds of the UE's measurement configuration): its MeasConfig
	// goes first in its own RRCReconfiguration, then every candidate names
	// the measId.
	if trig := o.choTriggerParams(); trig != nil {
		mc, measID, err := rrc.BuildCHOTriggerMeasConfig(*trig)
		if err != nil {
			o.log.Warnf("[orch] CHO AllReady ran=%d trigger: %v", ueID, err)
			return
		}
		mpdu, err := o.rrc.EncodeMeasConfigReconfiguration(uint32(cuue), mc)
		if err != nil {
			o.log.Warnf("[orch] CHO AllReady ran=%d trigger encode: %v", ueID, err)
			return
		}
		if err := o.f1m.SendDLRRCMessageTransfer(cuue, 1, mpdu); err != nil {
			o.log.Warnf("[orch] CHO AllReady ran=%d trigger DL RRC: %v", ueID, err)
			return
		}
		for i := range cands {
			cands[i].ExecutionCond = []uint8{measID}
		}
	}
	pdu, err := o.rrc.EncodeCHOReconfiguration(uint32(cuue), cands)
	if err != nil {
		o.log.Warnf("[orch] CHO AllReady ran=%d encode: %v", ueID, err)
		return
	}
	if len(pdu) == 0 {
		// Same failure mode as a returned error: nothing reaches the
		// UE, so it must not pass silently.
		o.log.Warnf("[orch] CHO AllReady ran=%d: RRCReconfiguration encoded to zero bytes — nothing sent", ueID)
		return
	}
	if err := o.f1m.SendDLRRCMessageTransfer(cuue, 1, pdu); err != nil {
		o.log.Warnf("[orch] CHO AllReady ran=%d DL RRC: %v", ueID, err)
		return
	}
	o.log.Infof("[orch] CHO delivered ran=%d cuue=%d candidates=%d bytes=%d",
		ueID, cuue, len(cands), len(pdu))
}

// Slices returns the live per-S-NSSAI admission table used by the dashboard
// and the configured per-slice VES publisher.
func (o *Orchestrator) Slices() *sliceadm.Table { return o.slices }

func New(cfg Config, ngm NGAPClient, e1m E1Handler, f1m F1Handler, log Logger) (*Orchestrator, error) {
	if err := cfg.AlgorithmPolicy.Validate(); err != nil {
		return nil, fmt.Errorf("orchestrator: algorithm policy: %w", err)
	}
	if cfg.UPIntegrityProtection > 2 || cfg.UPConfidentialityProtection > 2 {
		return nil, fmt.Errorf("orchestrator: invalid user-plane security policy integrity=%d confidentiality=%d", cfg.UPIntegrityProtection, cfg.UPConfidentialityProtection)
	}
	if cfg.ServingPLMN == [3]byte{} || cfg.ActivityNotificationLevel > 2 ||
		(cfg.PDCPSNSizeUL != 12 && cfg.PDCPSNSizeUL != 18) ||
		(cfg.PDCPSNSizeDL != 12 && cfg.PDCPSNSizeDL != 18) ||
		cfg.PDCPDiscardTimerMS == 0 {
		return nil, fmt.Errorf("orchestrator: explicit E1 Serving PLMN, activity level and PDCP policy are required")
	}
	if cfg.RLCMode != "AM" && cfg.RLCMode != "UM" {
		return nil, fmt.Errorf("orchestrator: explicit RLC mode must be AM or UM")
	}
	o := &Orchestrator{
		cfg:                         cfg,
		ngm:                         ngm,
		e1m:                         e1m,
		f1m:                         f1m,
		slices:                      sliceadm.NewTable(cfg.RejectUnknownSlices),
		log:                         log,
		byRAN:                       make(map[uint64]*UERecord),
		algPolicy:                   cfg.AlgorithmPolicy,
		upIntegrityProtection:       cfg.UPIntegrityProtection,
		upConfidentialityProtection: cfg.UPConfidentialityProtection,
	}
	ngm.SetOrchestrator(o)
	// Wire bearer-release cleanup so PDCP duplication policy
	// entries armed for URLLC don't outlive the bearer.
	e1m.OnBearerReleased(func(cucp e1ap.UEID) {
		o.onBearerReleased(cucp)
	})
	return o, nil
}

// onBearerReleased clears per-UE bookkeeping when a bearer FSM
// reaches RELEASED. The PDCP duplication-policy entries armed for
// URLLC flows (auto-arm in AddDRB) are cleared here so they don't
// leak across UE lifecycles.
func (o *Orchestrator) onBearerReleased(cucp e1ap.UEID) {
	rec := o.findByE1(cucp)
	if rec == nil || rec.CUUEF1ID == 0 {
		return
	}
	pdcp.ClearDuplication(uint32(rec.CUUEF1ID))

	// Bearer-lifecycle counter observers. Bump the duplication-cleared gauge
	// once per flow for which the configured bearer policy armed
	// duplication; MIoT is derived from the signalled S-NSSAI SST.
	c := o.snapshotCounters()
	hasURLLC := false
	hasMIoT := false
	dupCount := 0
	for _, s := range rec.Flows {
		if s.SliceSST == slice.SSTMIoT {
			hasMIoT = true
		}
		if s.SliceSST == slice.SSTURLLC {
			hasURLLC = true
		}
		for range s.Flows {
			if o.cfg.PDCPDuplication {
				dupCount++
			}
		}
	}
	if hasURLLC && c.URLLCBearerReleased != nil {
		c.URLLCBearerReleased()
	}
	if hasMIoT && c.MIoTBearerReleased != nil {
		c.MIoTBearerReleased()
	}
	// Release the per-slice reservations the
	// orchestrator stashed on the UERecord.
	o.releaseSlices(rec.AdmittedSlices)
	o.releaseGBR(rec.AdmittedGBR)
	if c.PDCPDupCleared != nil {
		for i := 0; i < dupCount; i++ {
			c.PDCPDupCleared()
		}
	}
}

// findByE1 looks up a UERecord by CU-CP UE E1AP ID.
func (o *Orchestrator) findByE1(cucp e1ap.UEID) *UERecord {
	o.mu.RLock()
	defer o.mu.RUnlock()
	for _, rec := range o.byRAN {
		if rec.CUCPUEE1ID == cucp {
			return rec
		}
	}
	return nil
}

// OnInitialContextSetup is invoked from ngap.HandleInitialContextSetup
// after the NGAP UE record is bound. We could trigger F1 UEContextSetup
// here, but in practice the DU has already issued Initial UL RRC so
// F1 UE state exists.
//
// This is also where AS security starts. TS 33.501 §6.7.3.0 "Initial AS
// security context establishment": "When AS security context is to be
// established in the gNB/ng-eNB, the AMF shall send the UE 5G security
// capabilities to the gNB/ng-eNB." The request therefore has to be
// read, not discarded: activateASSecurity selects the algorithms,
// derives the AS keys from the Security Key IE and drives the RRC
// SecurityModeCommand of TS 38.331 §5.3.4. Previously the PDU was
// bound to `_` and SetSecurityContext had no caller at all, so no
// SecurityModeCommand was ever sent and AS security was never
// activated.
func (o *Orchestrator) OnInitialContextSetup(ran, amf uint64, pdu *ngapgen.InitialContextSetupRequest) {
	var nas []byte
	if pdu != nil {
		for _, ie := range pdu.ProtocolIEs {
			if int64(ie.Id) == int64(ngapgen.IdNASPDU) && ie.Value.NASPDU != nil {
				nas = append([]byte(nil), []byte(*ie.Value.NASPDU)...)
				break
			}
		}
	}
	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		rec = &UERecord{RANUENGAPID: ran}
		o.byRAN[ran] = rec
	}
	rec.AMFUENGAPID = amf
	rec.PendingInitialContextNAS = nas
	if ambr := ueDLAMBRFromInitialContext(pdu); ambr != 0 {
		rec.UEDLAggregateMaximumBitRate = ambr
	}
	o.mu.Unlock()
	o.ueLog(ran, 0).Infof("[orch] InitialContextSetup accepted amf_ue_ngap_id=%d", amf)
	o.activateASSecurity(ran, pdu)
}

// onSecurityModeComplete resumes Initial Context Setup after the UE, rather
// than merely the CU encoder, has completed TS 38.331 clause 5.3.4. The
// optional Registration Accept NAS-PDU from TS 38.413 clause 9.2.2.1 is then
// delivered exactly once over the now-secured SRB1.
func (o *Orchestrator) onSecurityModeComplete(ueID uint32) {
	rec := o.findByF1(f1ap.UEID(ueID))
	if rec == nil {
		o.log.Warnf("[orch] SecurityModeComplete has no UE record cu_ue_f1ap_id=%d", ueID)
		return
	}
	o.mu.Lock()
	nas := append([]byte(nil), rec.PendingInitialContextNAS...)
	rec.PendingInitialContextNAS = nil
	ran := rec.RANUENGAPID
	o.mu.Unlock()
	o.ueLog(ran, f1ap.UEID(ueID)).Infof("[orch] AS security activated; pending_initial_context_nas_bytes=%d", len(nas))
	if len(nas) > 0 {
		o.OnDownlinkNAS(ran, nas)
	}
}

// OnPDUSessionResourceSetup triggers E1AP BearerContextSetup. The
// follow-on F1 UEContextSetup happens once the CU-UP returns the
// matching Response (handled in OnBearerContextSetupResponse — wired
// via e1ap manager events in a follow-up commit).
func (o *Orchestrator) OnPDUSessionResourceSetup(ran, amf uint64, pdu *ngapgen.PDUSessionResourceSetupRequest) {
	o.ueLog(ran, 0).Debugf("[orch] PDUSessionResourceSetup processing amf_ue_ngap_id=%d ie_count=%d",
		amf, len(pdu.ProtocolIEs))
	// Decode per-flow QoS up front so URLLC routes pick up PDCP
	// duplication + low-latency RLC config in the downstream setup.
	flows, err := ngap.FlowProfilesFromRequest(pdu)
	if err != nil {
		o.log.Warnf("[orch] reject PDU Session Resource Setup ran=%d: %v", ran, err)
		return
	}
	for i := range flows {
		if flows[i].SecurityIndicationPresent {
			continue
		}
		flows[i].IntegrityProtection = o.upIntegrityProtection
		flows[i].ConfidentialityProtection = o.upConfidentialityProtection
		o.ueLog(ran, 0).Infof("[orch] PDU session %d NGAP Security Indication absent (optional per local TS 38.413 v19.3.0 clause 9.3.4.1); applying configured E1 user-plane policy integrity=%d confidentiality=%d",
			flows[i].PDUSessionID, flows[i].IntegrityProtection, flows[i].ConfidentialityProtection)
	}
	nasPDUs := pduSessionNASPDUs(pdu)

	// Extract the UPF's UL N3 (NG-U) tunnel the AMF advertised
	// (NGAP UL-NGU-UP-TNL-Information). The CU-UP forwards uplink user
	// data here; in this build the CU-UP learns the endpoint via config,
	// so this decode is logged as the discovery step (its E1 conveyance to
	// the CU-UP is a follow-on).
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) != int64(ngapgen.IdPDUSessionResourceSetupListSUReq) ||
			ie.Value.PDUSessionResourceSetupListSUReq == nil {
			continue
		}
		for _, item := range *ie.Value.PDUSessionResourceSetupListSUReq {
			if addr, teid, ok := ngap.UPFTunnelFromTransfer(item.PDUSessionResourceSetupRequestTransfer); ok {
				o.log.Infof("[orch] PDU session %d UPF N3 tunnel %s teid=%#x (NGAP UL-NGU-UP-TNL)",
					int64(item.PDUSessionID), addr, teid)
			}
		}
	}

	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		rec = &UERecord{RANUENGAPID: ran, AMFUENGAPID: amf}
		o.byRAN[ran] = rec
	}
	rec.Flows = flows
	if ambr := ueDLAMBRFromPDUSessionSetup(pdu); ambr != 0 {
		rec.UEDLAggregateMaximumBitRate = ambr
	}
	rec.PendingPDUSession = &PendingPDUSessionSetup{NASPDUs: nasPDUs}
	if rec.CUCPUEE1ID == 0 {
		rec.CUCPUEE1ID = o.e1m.Bearers().AllocateCUCP()
	}
	cucp := rec.CUCPUEE1ID
	ambr := rec.UEDLAggregateMaximumBitRate
	sec := rec.Sec
	o.mu.Unlock()

	urllc := anyURLLC(flows)
	miot := anyMIoT(flows)
	// Slice admission is atomic for the whole request: local TS 38.413 v19.3.0
	// clause 8.2.1 requires failed PDU sessions to be represented in the PDU
	// Session Resource Setup Response. Until that mandatory failed-item
	// transfer model is implemented, forwarding a subset would create a false
	// partial success, so any local rejection blocks the complete procedure.
	admittedSlices, admittedGBR, admissionErr := o.admitSlices(flows)
	if admissionErr != nil {
		o.ueLog(ran, 0).Errorf("[orch] complete PDU Session Resource Setup rejected before E1/F1 propagation: %v; no partial success emitted because the mandatory TS 38.413 v19.3.0 clause 8.2.1 failed-session response model is not implemented", admissionErr)
		o.mu.Lock()
		if r := o.byRAN[ran]; r != nil {
			r.Flows = nil
			r.PendingPDUSession = nil
		}
		o.mu.Unlock()
		return
	}
	o.mu.Lock()
	if r, ok := o.byRAN[ran]; ok {
		r.AdmittedSlices = append(r.AdmittedSlices, admittedSlices...)
		r.AdmittedGBR = append(r.AdmittedGBR, admittedGBR...)
	}
	o.mu.Unlock()
	if sec == nil || ambr == 0 {
		o.ueLog(ran, 0).Errorf("[orch] E1 BearerContextSetup blocked: NGAP security context and UE DL Aggregate Maximum Bit Rate are mandatory")
		o.releaseSlices(admittedSlices)
		o.releaseGBR(admittedGBR)
		return
	}
	e1Security := e1ap.SecuritySetup{}
	if o.upConfidentialityProtection != uint8(e1apgen.ConfidentialityProtectionIndication_NotNeeded) {
		e1Security.CipherAlgorithm = uint8(sec.CipherAlg)
		e1Security.EncryptionKey = sec.KUPEnc
	}
	if o.upIntegrityProtection != uint8(e1apgen.IntegrityProtectionIndication_NotNeeded) {
		e1Security.IntegrityPresent = true
		e1Security.IntegrityAlgorithm = uint8(sec.IntegAlg)
		e1Security.IntegrityKey = sec.KUPInt
	}
	setup := e1ap.BearerSetup{
		Flows: o.flowSummary(flows), Security: e1Security,
		UEDLAggregateMaximumBitRate: ambr, ServingPLMN: o.cfg.ServingPLMN,
		ActivityNotificationLevel: o.cfg.ActivityNotificationLevel,
		PDCPSNSizeUL:              o.cfg.PDCPSNSizeUL, PDCPSNSizeDL: o.cfg.PDCPSNSizeDL,
		DiscardTimerMS: o.cfg.PDCPDiscardTimerMS, TReorderingMS: o.cfg.PDCPTReorderingMS,
		SDAPHeaderUL: o.cfg.SDAPHeaderUL, SDAPHeaderDL: o.cfg.SDAPHeaderDL,
	}
	if err := o.e1m.SendBearerContextSetupWithFlows(cucp, setup); err != nil {
		o.ueLog(ran, 0).Errorf("[orch] E1 BearerContextSetup send failed cu_cp_ue_e1ap_id=%d: %v", cucp, err)
		o.releaseSlices(admittedSlices)
		o.releaseGBR(admittedGBR)
		o.mu.Lock()
		if r := o.byRAN[ran]; r != nil {
			r.PendingPDUSession = nil
		}
		o.mu.Unlock()
		return
	}
	o.ueLog(ran, 0).Infof("[orch] PDU Session setup advanced to E1 BearerContextSetup cu_cp_ue_e1ap_id=%d urllc=%t miot=%t sessions=%d flows=%d",
		cucp, urllc, miot, len(flows), flowCount(flows))

	// Bearer and service counter observers.
	c := o.snapshotCounters()
	if urllc && c.URLLCBearerActive != nil {
		c.URLLCBearerActive()
	}
	if miot && c.MIoTBearerActive != nil {
		c.MIoTBearerActive()
	}
	if c.URLLCFlowAdmitted != nil {
		n := 0
		for _, s := range flows {
			if s.SliceSST == slice.SSTURLLC {
				n += len(s.Flows)
			}
		}
		if n > 0 {
			c.URLLCFlowAdmitted(n)
		}
	}
	if c.MIoTFlowAdmitted != nil {
		n := 0
		for _, s := range flows {
			if s.SliceSST != slice.SSTMIoT {
				continue
			}
			for _, f := range s.Flows {
				_ = f
				n++
			}
		}
		if n > 0 {
			c.MIoTFlowAdmitted(n)
		}
	}
}

func ueDLAMBRFromInitialContext(pdu *ngapgen.InitialContextSetupRequest) uint64 {
	if pdu == nil {
		return 0
	}
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(ngapgen.IdUEAggregateMaximumBitRate) && ie.Value.UEAggregateMaximumBitRate != nil {
			v := int64(ie.Value.UEAggregateMaximumBitRate.UEAggregateMaximumBitRateDL)
			if v > 0 {
				return uint64(v)
			}
		}
	}
	return 0
}

func ueDLAMBRFromPDUSessionSetup(pdu *ngapgen.PDUSessionResourceSetupRequest) uint64 {
	if pdu == nil {
		return 0
	}
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(ngapgen.IdUEAggregateMaximumBitRate) && ie.Value.UEAggregateMaximumBitRate != nil {
			v := int64(ie.Value.UEAggregateMaximumBitRate.UEAggregateMaximumBitRateDL)
			if v > 0 {
				return uint64(v)
			}
		}
	}
	return 0
}

func pduSessionNASPDUs(pdu *ngapgen.PDUSessionResourceSetupRequest) [][]byte {
	var nasPDUs [][]byte
	for _, ie := range pdu.ProtocolIEs {
		if int64(ie.Id) == int64(ngapgen.IdNASPDU) && ie.Value.NASPDU != nil {
			nasPDUs = append(nasPDUs, append([]byte(nil), []byte(*ie.Value.NASPDU)...))
		}
		if int64(ie.Id) == int64(ngapgen.IdPDUSessionResourceSetupListSUReq) &&
			ie.Value.PDUSessionResourceSetupListSUReq != nil {
			// Local TS 38.413 v19.3.0 clause 9.2.1.1 defines PDU Session
			// NAS-PDU as an optional field of each Setup Request Item. Keep
			// each item payload distinct so multi-session requests are relayed
			// without inventing an association or discarding a NAS container.
			for _, item := range *ie.Value.PDUSessionResourceSetupListSUReq {
				if item.PDUSessionNASPDU != nil {
					nasPDUs = append(nasPDUs, append([]byte(nil), []byte(*item.PDUSessionNASPDU)...))
				}
			}
		}
	}
	return nasPDUs
}

// admitSlices reserves every requested session atomically. Any rejected slice
// rolls back earlier reservations and prevents the original session set from
// reaching E1/F1.
func (o *Orchestrator) admitSlices(sessions []ngap.SessionFlowProfiles) ([]SliceReservation, []SliceGBRReservation, error) {
	if o.slices == nil {
		return nil, nil, fmt.Errorf("slice admission table is unavailable")
	}
	c := o.snapshotCounters()
	admitted := make([]SliceReservation, 0, len(sessions))
	var gbr []SliceGBRReservation
	rollback := func() {
		o.releaseGBR(gbr)
		o.releaseSlices(admitted)
	}
	for _, s := range sessions {
		k := slice.Key{SST: s.SliceSST, SD: s.SliceSD, SDPresent: s.SliceSDPresent}
		v, cause := o.slices.AdmitUE(k)
		if v != sliceadm.VerdictAccept {
			o.log.Warnf("[orch] slice admit reject sst=%d sd=%06x cause=%d",
				k.SST, k.SD, cause)
			if c.SliceUERejected != nil {
				c.SliceUERejected()
			}
			rollback()
			return nil, nil, fmt.Errorf("S-NSSAI %s UE admission rejected cause=%d", k, cause)
		}
		nflows := int32(len(s.Flows))
		if vf, fc := o.slices.AdmitFlows(k, nflows); vf != sliceadm.VerdictAccept {
			o.log.Warnf("[orch] slice flow-admit reject sst=%d sd=%06x cause=%d",
				k.SST, k.SD, fc)
			o.slices.ReleaseUE(k)
			if c.SliceFlowsRejected != nil {
				c.SliceFlowsRejected()
			}
			rollback()
			return nil, nil, fmt.Errorf("S-NSSAI %s flow admission rejected cause=%d", k, fc)
		}
		// Aggregate GBR reservation for the session's GBR flows
		// (TS 23.501 §5.7.2 GFBR summed over the slice).
		var dl, ul int64
		for _, f := range s.Flows {
			dl += f.GFBRDLKbps
			ul += f.GFBRULKbps
		}
		if dl > 0 || ul > 0 {
			if vg, gc := o.slices.AdmitGBR(k, dl, ul); vg != sliceadm.VerdictAccept {
				o.log.Warnf("[orch] slice gbr-admit reject sst=%d sd=%06x dl=%dkbps ul=%dkbps cause=%d",
					k.SST, k.SD, dl, ul, gc)
				o.slices.ReleaseFlows(k, nflows)
				o.slices.ReleaseUE(k)
				if c.SliceGBRRejected != nil {
					c.SliceGBRRejected()
				}
				rollback()
				return nil, nil, fmt.Errorf("S-NSSAI %s GBR admission rejected cause=%d", k, gc)
			}
			gbr = append(gbr, SliceGBRReservation{Key: k, DLKbps: dl, ULKbps: ul})
		}
		admitted = append(admitted, SliceReservation{Key: k, Flows: nflows})
	}
	return admitted, gbr, nil
}

// releaseGBR frees the per-slice GBR reservations a UE held.
func (o *Orchestrator) releaseGBR(res []SliceGBRReservation) {
	if o.slices == nil {
		return
	}
	for _, r := range res {
		o.slices.ReleaseGBR(r.Key, r.DLKbps, r.ULKbps)
	}
}

// releaseSlices undoes admitSlices. Called when a downstream
// E1/F1 setup fails or when the UE is released.
func (o *Orchestrator) releaseSlices(reservations []SliceReservation) {
	if o.slices == nil {
		return
	}
	for _, reservation := range reservations {
		o.slices.ReleaseFlows(reservation.Key, reservation.Flows)
		o.slices.ReleaseUE(reservation.Key)
	}
}

// anyMIoT reports whether NGAP signalled an S-NSSAI with standardized SST 3
// (MIoT). It deliberately does not infer a service type from 5QI.
func anyMIoT(sessions []ngap.SessionFlowProfiles) bool {
	for _, s := range sessions {
		if s.SliceSST == slice.SSTMIoT {
			return true
		}
	}
	return false
}

// anyURLLC reports whether any flow in any session is URLLC.
// OnUECapability satisfies rrc.CapabilityConsumer. The RRC layer
// calls this when §5.6.1 UECapabilityInformation arrives. We look
// up the UE's record + its dominant slice SST (from the most
// recent PDU Session Resource Setup) and invoke the classifier.
func (o *Orchestrator) OnUECapability(ueID uint32, capability []byte) {
	rec := o.findByF1(f1ap.UEID(ueID))
	if rec == nil {
		o.log.Warnf("[orch] OnUECapability: no record for F1 UE %d", ueID)
		return
	}
	sst := dominantSliceSST(rec.Flows)
	o.SetUECategory(rec.RANUENGAPID, capability, sst)
}

// dominantSliceSST chooses from the S-NSSAIs signalled by NGAP. Standardized
// Checked-in TS 23.501 v19.8.0 Table 5.15.2.2-1 names the standardized
// SST values used below. MIoT then URLLC take precedence over eMBB for the
// single-category observability projection. No 5QI-to-service shortcut is
// used here.
func dominantSliceSST(sessions []ngap.SessionFlowProfiles) uint8 {
	var hasURLLC, hasMIoT, hasEMBB bool
	for _, s := range sessions {
		switch s.SliceSST {
		case slice.SSTMIoT:
			hasMIoT = true
		case slice.SSTURLLC:
			hasURLLC = true
		case slice.SSTEMBB:
			hasEMBB = true
		}
	}
	if hasMIoT {
		return slice.SSTMIoT
	}
	if hasURLLC {
		return slice.SSTURLLC
	}
	if hasEMBB {
		return slice.SSTEMBB
	}
	return 0
}

// SetUECategory projects only the standardized SST signalled in the NGAP
// S-NSSAI. The opaque UE capability container is not pattern-matched: local
// TS 38.331 v19.3.0 defines RedCap/eRedCap through ASN.1 capability fields,
// and this layer has no decoder for those fields. Until decoded capability is
// supplied, it must not invent RedCap from a private byte signature.
func (o *Orchestrator) SetUECategory(ran uint64, _ []byte, sliceSST uint8) {
	mapped := f1ap.UECategoryUnknown
	switch sliceSST {
	case slice.SSTEMBB:
		mapped = f1ap.UECategoryEMBB
	case slice.SSTURLLC:
		mapped = f1ap.UECategoryURLLC
	case slice.SSTMIoT:
		mapped = f1ap.UECategoryMIoT
	default:
		// The current F1 category model has no representation for the other
		// standardized SST values. Preserve the unknown state; never collapse
		// a signalled V2X/HMTC/HDLLC/GBRSS slice into eMBB.
		return
	}

	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		o.mu.Unlock()
		return
	}
	prev := rec.Category
	rec.Category = mapped
	o.mu.Unlock()

	if prev == mapped {
		return
	}
	o.log.Infof("[orch] UE category ran=%d %s → %s (slice SST=%d)",
		ran, prev, mapped, sliceSST)
}

// PreemptUE drives §8.3.2 UE Context Release Request toward the
// AMF with CauseRadioNetwork=ReleaseDueToPreEmption. Called from
// RRM AdmitUEWithARP when a UE is evicted to make room for a
// higher-ARP URLLC arrival.
//
// duUEID maps to F1AP CU UE F1AP ID by convention; we look up the
// corresponding RAN UE NGAP ID via the orchestrator's UE table
// and post the release request.
func (o *Orchestrator) PreemptUE(duUEID uint32) {
	rec := o.findByF1(f1ap.UEID(duUEID))
	if rec == nil {
		o.log.Warnf("[orch] PreemptUE: no UE record for DU UE %d", duUEID)
		return
	}
	if err := o.ngm.SendUEContextReleaseRequest(rec.RANUENGAPID, ngap.CausePreemption()); err != nil {
		o.log.Warnf("[orch] PreemptUE ran=%d: %v", rec.RANUENGAPID, err)
		return
	}
	o.log.Infof("[orch] PreemptUE ran=%d duUE=%d (CauseRadioNetwork=46)", rec.RANUENGAPID, duUEID)
	if c := o.snapshotCounters(); c.ARPPreemption != nil {
		c.ARPPreemption()
	}
}

func anyURLLC(sessions []ngap.SessionFlowProfiles) bool {
	for _, s := range sessions {
		if s.SliceSST == slice.SSTURLLC {
			return true
		}
	}
	return false
}

// flowSummary flattens the per-session list into the E1AP-side
// helper struct used by SendBearerContextSetupWithFlows.
func (o *Orchestrator) flowSummary(sessions []ngap.SessionFlowProfiles) []e1ap.FlowConfig {
	var out []e1ap.FlowConfig
	for _, s := range sessions {
		for _, f := range s.Flows {
			out = append(out, e1ap.FlowConfig{
				PDUSessionID:              s.PDUSessionID,
				PDUSessionType:            s.PDUSessionType,
				SliceSST:                  s.SliceSST,
				SliceSD:                   s.SliceSD,
				SliceSDPresent:            s.SliceSDPresent,
				IntegrityProtection:       s.IntegrityProtection,
				ConfidentialityProtection: s.ConfidentialityProtection,
				NGULAddr:                  append([]byte(nil), s.NGULAddr...),
				NGULTEID:                  s.NGULTEID,
				QFI:                       f.QFI,
				FiveQI:                    f.Behavior.FiveQI,
				URLLC:                     s.SliceSST == slice.SSTURLLC,
				RLCMode:                   o.cfg.RLCMode,
				PDCPDuplication:           o.cfg.PDCPDuplication,
				ARPPriority:               f.ARPPriority,
				PreemptCapability:         f.PreemptCapability,
				PreemptVulnerability:      f.PreemptVulnerability,
				PDB:                       f.Behavior.PacketDelayBudgetMs,
			})
		}
	}
	return out
}

// OnUEContextRelease fans the release across E1 + F1.
func (o *Orchestrator) OnUEContextRelease(ran, amf uint64) {
	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		o.mu.Unlock()
		return
	}
	delete(o.byRAN, ran)
	o.mu.Unlock()
	if rec.CUCPUEE1ID != 0 {
		if err := o.e1m.SendBearerContextRelease(rec.CUCPUEE1ID, nil); err != nil {
			o.ueLog(ran, rec.CUUEF1ID).Errorf("[orch] E1 BearerContextRelease send failed cu_cp_ue_e1ap_id=%d: %v",
				rec.CUCPUEE1ID, err)
		}
	}
	if rec.CUUEF1ID != 0 {
		if err := o.f1m.SendUEContextReleaseCommand(rec.CUUEF1ID, nil); err != nil {
			o.ueLog(ran, rec.CUUEF1ID).Errorf("[orch] F1 UEContextRelease send failed: %v", err)
		}
	}
	o.ueLog(ran, rec.CUUEF1ID).Infof("[orch] UE release fan-out completed amf_ue_ngap_id=%d cu_cp_ue_e1ap_id=%d",
		amf, rec.CUCPUEE1ID)
}

// OnULNAS satisfies rrc.NASConsumer. RRC dispatches every UL NAS PDU
// it sees on SRB1+ here; we route to NGAP UplinkNASTransport using
// the orchestrator's RAN UE NGAP ID mapping.
func (o *Orchestrator) OnULNAS(ueID uint32, nasPDU []byte) {
	rec := o.findByF1(f1ap.UEID(ueID))
	if rec == nil {
		// First NAS from this UE (the Registration Request carried in
		// Msg5): no N2 association exists yet, so open one with an
		// Initial UE Message (TS 38.413 §8.6.2). The AMF allocates its
		// AMF UE NGAP ID and drives authentication from here.
		ranID, err := o.ngm.SendInitialUEMessage(nasPDU, ngap.CauseMOSignalling)
		if err != nil {
			o.log.Warnf("[orch] OnULNAS: InitialUEMessage for F1 UE %d: %v", ueID, err)
			return
		}
		o.mu.Lock()
		o.byRAN[ranID] = &UERecord{RANUENGAPID: ranID, CUUEF1ID: f1ap.UEID(ueID)}
		o.mu.Unlock()
		// Never log NAS contents: Registration, authentication, and security
		// messages can contain subscriber-sensitive signalling. Correlate with
		// protocol IDs and payload length only.
		o.ueLog(ranID, f1ap.UEID(ueID)).Infof("[orch] InitialUEMessage sent to AMF nas_bytes=%d", len(nasPDU))
		// Establish the DU-side UE context + SRB1 now (TS 38.473 §8.3.1).
		// Without an AMF InitialContextSetup to trigger it, this is what
		// keeps the DU's F1 UE FSM out of the T_UeCtxSetup timeout and
		// lets downlink DCCH (the AMF's Auth Request / Registration
		// Accept on SRB1) be scheduled toward the UE.
		if err := o.f1m.SendUEContextSetupRequest(f1ap.UEID(ueID), nil); err != nil {
			o.ueLog(ranID, f1ap.UEID(ueID)).Errorf("[orch] F1 UEContextSetupRequest send failed: %v", err)
		} else {
			o.ueLog(ranID, f1ap.UEID(ueID)).Debugf("[orch] F1 UEContextSetupRequest sent to DU srb=1")
		}
		return
	}
	if err := o.ngm.SendUplinkNASTransport(rec.RANUENGAPID, nasPDU); err != nil {
		o.ueLog(rec.RANUENGAPID, rec.CUUEF1ID).Errorf("[orch] NGAP UplinkNASTransport send failed nas_bytes=%d: %v",
			len(nasPDU), err)
		return
	}
	o.ueLog(rec.RANUENGAPID, rec.CUUEF1ID).Debugf("[orch] NGAP UplinkNASTransport sent nas_bytes=%d", len(nasPDU))
}

// OnDownlinkNAS satisfies ngap.Orchestrator. The AMF sent a NAS PDU for
// a UE (e.g. the Authentication Request that follows the Registration
// Request); relay it down as an RRC DLInformationTransfer on SRB1 over
// F1 DL RRC (TS 38.331 §5.7.1 / TS 38.413 §8.6.2.2).
func (o *Orchestrator) OnDownlinkNAS(ran uint64, nasPDU []byte) {
	rec := o.findByRAN(ran)
	if rec == nil || rec.CUUEF1ID == 0 {
		o.log.Warnf("[orch] OnDownlinkNAS: no F1 UE for ran=%d", ran)
		return
	}
	if o.rrc == nil {
		o.ueLog(ran, rec.CUUEF1ID).Errorf("[orch] DownlinkNASTransport cannot continue: RRC layer is not bound")
		return
	}
	cuue := rec.CUUEF1ID
	o.rrc.SetDLNAS(uint32(cuue), nasPDU)
	if err := o.rrc.SendDLInformationTransfer(uint32(cuue)); err != nil {
		o.ueLog(ran, cuue).Errorf("[orch] F1 DLRRCMessageTransfer send failed srb=1 nas_bytes=%d: %v", len(nasPDU), err)
		return
	}
	o.ueLog(ran, cuue).Debugf("[orch] DL NAS forwarded to UE message=DLInformationTransfer srb=1 nas_bytes=%d",
		len(nasPDU))
}

// OnPaging satisfies ngap.Orchestrator. An N2 Paging arrived from the
// AMF; relay it toward the RAN as F1AP Paging (TS 38.413 §8.5 → TS
// 38.473 §8.7) by fanning a CN UE Paging Identity to every associated
// DU. tmsi48 is the 6-octet 5G-S-TMSI.
func (o *Orchestrator) OnPaging(tmsi48 []byte) {
	pi := f1ap.BuildCNUEPagingIdentity(tmsi48)
	n, err := o.f1m.PageAllDUs(pi, nil)
	if err != nil {
		o.log.Warnf("[orch] Paging → F1: %v", err)
		return
	}
	o.log.Infof("[orch] Paging → F1AP Paging fanned to %d DU(s) (5g-s-tmsi=%x)",
		n, tmsi48)
	if c := o.snapshotCounters(); c.RANPagingSent != nil {
		c.RANPagingSent()
	}
}

// SetSecurityContext is called once InitialContextSetup arrives from
// the AMF. We persist the keys and drive RRC SecurityModeCommand +
// PDCP key install before the first DRB lands.
func (o *Orchestrator) SetSecurityContext(ran uint64, sc SecurityContext) {
	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		o.mu.Unlock()
		return
	}
	rec.Sec = &sc
	cuue := rec.CUUEF1ID
	o.mu.Unlock()
	if cuue == 0 {
		return
	}
	// Drive RRC SecurityModeCommand on SRB1.
	if o.rrc != nil {
		if err := o.rrc.StartSecurityModeCommand(uint32(cuue)); err != nil {
			o.ueLog(ran, cuue).Errorf("[orch] start SecurityModeCommand failed: %v", err)
		}
	}
}

// encodeDL wraps rrc.EncodeDLMessage so no call site can lose an encode
// error or an empty PDU. An encoder that returns zero bytes is a
// message that was never sent, which is indistinguishable at the UE
// from the CU never running the procedure — so it is reported as an
// error, not as success with nothing to send.
func (o *Orchestrator) encodeDL(cuue f1ap.UEID, kind rrc.DLMessage, name string) ([]byte, error) {
	pdu, err := o.rrc.EncodeDLPDCPMessage(uint32(cuue), kind)
	if err != nil {
		o.ueLog(0, cuue).Errorf("[orch] encode RRC message=%s failed: %v; nothing sent", name, err)
		return nil, err
	}
	if len(pdu) == 0 {
		err := fmt.Errorf("rrc: %s encoded to zero bytes", name)
		o.ueLog(0, cuue).Errorf("[orch] encode RRC message=%s failed: %v; nothing sent", name, err)
		return nil, err
	}
	return pdu, nil
}

func (o *Orchestrator) ueLog(ran uint64, cuue f1ap.UEID) logpkg.Logger {
	ctx := logpkg.EventContext{}
	if ran != 0 {
		ctx.RANUENGAPID = &ran
	}
	if cuue != 0 {
		id := uint32(cuue)
		ctx.CUUEF1APID = &id
	}
	child, err := logpkg.WithContext(logpkg.Module(o.log, "orchestrator.ue"), ctx)
	if err != nil {
		o.log.Errorf("[orch] build UE log context: %v", err)
		return o.log.With("context_error", "ue")
	}
	return child
}

func flowCount(sessions []ngap.SessionFlowProfiles) int {
	n := 0
	for _, session := range sessions {
		n += len(session.Flows)
	}
	return n
}

// AddDRB issues the F1 UE Context Modification (the orchestrator's
// "add DRB" step). Called after E1 BearerContextSetupResponse arrives
// with the gNB-DU UP F1-U TEIDs the DU needs.
//
// The QoS picture for this UE was captured during
// OnPDUSessionResourceSetup; here we translate it into the F1AP
// DRB-To-Be-Setup IEs with URLLC-aware RLC mode.
func (o *Orchestrator) AddDRB(ran uint64, drbID uint8) error {
	rec := o.findByRAN(ran)
	if rec == nil || rec.CUUEF1ID == 0 {
		return nil
	}
	// Drive RRC Reconfiguration on SRB1 to commit the DRB.
	if o.rrc != nil {
		if pdu, err := o.encodeDL(rec.CUUEF1ID, rrc.DLReconfiguration, "RRCReconfiguration"); err == nil {
			if err := o.f1m.SendDLRRCMessageTransfer(rec.CUUEF1ID, 1, pdu); err != nil {
				o.log.Warnf("[orch] DL Reconfiguration: %v", err)
			}
		}
	}
	flows := o.f1FlowsFor(rec)
	// Pre-declare PDCP duplication policy for URLLC flows. PDCP
	// entities haven't been Established() yet at this point; the
	// policy lookup happens on Establish. TS 38.323 §5.2.1.2.
	c := o.snapshotCounters()
	for i, f := range flows {
		if f.PDCPDuplication {
			pdcp.RequestDuplication(uint32(rec.CUUEF1ID), uint8(i+1), true)
			if c.PDCPDupArmed != nil {
				c.PDCPDupArmed()
			}
		}
	}
	if err := o.f1m.SendUEContextModificationForFlows(rec.CUUEF1ID, flows); err != nil {
		o.log.Warnf("[orch] F1 UEContextModification ran=%d drb=%d: %v", ran, drbID, err)
		return err
	}
	if f1apAnyURLLC(flows) {
		o.log.Infof("[orch] F1 UEContextModification ran=%d cuue=%d URLLC=true flows=%d",
			ran, rec.CUUEF1ID, len(flows))
	}
	return nil
}

// f1FlowsFor projects the orchestrator's QoS flow inventory into
// the f1ap.FlowConfig shape the F1AP helper consumes.
func (o *Orchestrator) f1FlowsFor(rec *UERecord) []f1ap.FlowConfig {
	var out []f1ap.FlowConfig
	for _, s := range rec.Flows {
		for _, f := range s.Flows {
			out = append(out, f1ap.FlowConfig{
				PDUSessionID:    s.PDUSessionID,
				QFI:             f.QFI,
				FiveQI:          f.Behavior.FiveQI,
				URLLC:           s.SliceSST == slice.SSTURLLC,
				RLCMode:         o.cfg.RLCMode,
				PDCPDuplication: o.cfg.PDCPDuplication,
				// The AMF's ARP reaches the CU-UP through
				// flowSummary; carry the same three values to the
				// DU so the two ends of the bearer agree.
				ARPPriority:          f.ARPPriority,
				PreemptCapability:    f.PreemptCapability,
				PreemptVulnerability: f.PreemptVulnerability,
			})
		}
	}
	return out
}

func f1apAnyURLLC(flows []f1ap.FlowConfig) bool {
	for _, f := range flows {
		if f.URLLC {
			return true
		}
	}
	return false
}

func (o *Orchestrator) findByRAN(ran uint64) *UERecord {
	o.mu.RLock()
	defer o.mu.RUnlock()
	return o.byRAN[ran]
}

func (o *Orchestrator) findByF1(f1ID f1ap.UEID) *UERecord {
	o.mu.RLock()
	defer o.mu.RUnlock()
	for _, r := range o.byRAN {
		if r.CUUEF1ID == f1ID {
			return r
		}
	}
	return nil
}

// Snapshot returns a copy of the live record table.
func (o *Orchestrator) Snapshot() []UERecord {
	o.mu.RLock()
	defer o.mu.RUnlock()
	out := make([]UERecord, 0, len(o.byRAN))
	for _, r := range o.byRAN {
		out = append(out, *r)
	}
	return out
}

// MobilityPolicy is the vendor-mmt-ocu-extension mmtMobilityPolicy
// container of the GNBCUCPFunction as the O-CU-CP consumes it.
type MobilityPolicy struct {
	CHOCandidateTTL time.Duration
	RANPagingCycle  rrcgen.PagingCycle
	// CHOTrigger is the execution condition sent with the conditional
	// reconfiguration (condEventD1 / condEventT1, TS 38.331 6.3.2); nil
	// sends the candidates without one.
	CHOTrigger *rrc.CHOTriggerParams
}

// SetMobilityPolicy installs the committed mmtMobilityPolicy. The next
// conditional-handover preparation and the next RRC_INACTIVE
// suspension use the new values; prepared candidates keep the TTL
// they were armed with.
func (o *Orchestrator) SetMobilityPolicy(p MobilityPolicy) error {
	if p.CHOCandidateTTL <= 0 {
		return fmt.Errorf("orchestrator: CHO candidate TTL must be positive")
	}
	if p.RANPagingCycle < rrcgen.PagingCycle_Rf32 || p.RANPagingCycle > rrcgen.PagingCycle_Rf256 {
		return fmt.Errorf("orchestrator: invalid RAN paging cycle %d", p.RANPagingCycle)
	}
	if p.CHOTrigger != nil {
		if err := p.CHOTrigger.Validate(); err != nil {
			return fmt.Errorf("orchestrator: %w", err)
		}
	}
	o.policyMu.Lock()
	o.choTTL = p.CHOCandidateTTL
	o.pagingCycle = p.RANPagingCycle
	o.choTrigger = nil
	if p.CHOTrigger != nil && p.CHOTrigger.Event != rrc.CHOTriggerNone {
		t := *p.CHOTrigger
		o.choTrigger = &t
	}
	o.policyMu.Unlock()
	return nil
}

func (o *Orchestrator) choTriggerParams() *rrc.CHOTriggerParams {
	o.policyMu.RLock()
	defer o.policyMu.RUnlock()
	return o.choTrigger
}

// MobilityPolicyInstalled reports whether SetMobilityPolicy has
// accepted a policy; the O-CU-CP refuses to serve without one.
func (o *Orchestrator) MobilityPolicyInstalled() bool {
	o.policyMu.RLock()
	defer o.policyMu.RUnlock()
	return o.choTTL > 0
}

func (o *Orchestrator) choCandidateTTL() time.Duration {
	o.policyMu.RLock()
	defer o.policyMu.RUnlock()
	return o.choTTL
}

func (o *Orchestrator) ranPagingCycle() rrcgen.PagingCycle {
	o.policyMu.RLock()
	defer o.policyMu.RUnlock()
	return o.pagingCycle
}
