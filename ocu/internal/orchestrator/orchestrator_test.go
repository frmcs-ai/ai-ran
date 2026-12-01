// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	e1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/e1ap"
	f1apgen "github.com/mmt/mmt-studio-gnb/codecs/gen/f1ap"
	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/cho"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/sliceadm"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

// ───── CHO test stubs ─────────────────────────────────────────────

func newRRCStub() *rrc.StandardLayer {
	l, err := rrc.NewWithConfig(rrc.TimerConfig{
		T300: time.Second, T301: time.Second,
		T304: time.Second, T319: time.Second,
		FSMQueueEntries: 64,
	}, nil)
	if err != nil {
		panic(err)
	}
	return l
}

func newCHOTable() *cho.Table { return cho.NewTable() }

type choTarget = cho.Target

func newCHOManager(t *cho.Table, d cho.XnAPDispatcher) *cho.Manager {
	return cho.NewManager(t, d, nil)
}

type emptyChoDispatcher struct{}

func (emptyChoDispatcher) PeerByName(string) cho.HandoverPeer { return noopChoPeer{} }

type noopChoPeer struct{}

func (noopChoPeer) SendHandoverRequest(int64, xnap.HOFlowSnapshot) error { return nil }

var _ = time.Second // placeholder if time is unused later

// ───── stub managers ──────────────────────────────────────────────

type stubE1 struct {
	mu             sync.Mutex
	bearerSetups   int
	bearerReleases int
	lastFlows      []e1ap.FlowConfig
	releaseCB      func(e1ap.UEID)
	bearers        *e1ap.BearerTable
	failSetupOnce  atomic.Bool
	qosModCalls    int
	lastQoSUpdate  e1ap.QoSFlowUpdate
}

func newStubE1() *stubE1 { return &stubE1{bearers: newBearerTable()} }

func newBearerTable() *e1ap.BearerTable {
	// Use the package's BearerTable from a stub managed-handle —
	// avoid e1ap-internal newBearerTable() which is unexported.
	// We construct via the public Manager.Bearers() pattern but
	// that needs a Manager. For tests we use a dedicated tiny
	// table — the orchestrator only calls AllocateCUCP on it.
	return &e1ap.BearerTable{}
}

func (s *stubE1) Bearers() *e1ap.BearerTable { return s.bearers }
func (s *stubE1) SendBearerContextSetupWithFlows(cucp e1ap.UEID, setup e1ap.BearerSetup) error {
	if s.failSetupOnce.Swap(false) {
		return errStubFailed
	}
	s.mu.Lock()
	s.bearerSetups++
	s.lastFlows = append([]e1ap.FlowConfig(nil), setup.Flows...)
	s.mu.Unlock()
	return nil
}
func (s *stubE1) SendBearerContextModificationWithF1DLTunnels(e1ap.UEID, []e1ap.F1DLTunnel) error {
	return nil
}
func (s *stubE1) SendBearerContextModificationWithQoS(cucp e1ap.UEID, upd e1ap.QoSFlowUpdate) error {
	s.mu.Lock()
	s.qosModCalls++
	s.lastQoSUpdate = upd
	s.mu.Unlock()
	return nil
}
func (s *stubE1) SendBearerContextRelease(_ e1ap.UEID, _ *e1apgen.Cause) error {
	s.mu.Lock()
	s.bearerReleases++
	s.mu.Unlock()
	return nil
}
func (s *stubE1) OnBearerReleased(cb func(e1ap.UEID)) { s.releaseCB = cb }

type stubF1 struct {
	mu                  sync.Mutex
	releaseCmds         int
	modForFlowsCalls    int
	dlRRCSends          int
	ueCtxSetupSends     int
	lastFlows           []f1ap.FlowConfig
	pageCalls           int
	lastPagingID        *f1apgen.PagingIdentity
	modWithTunnelsCalls int
	lastTunnels         []f1ap.DRBTunnel
}

func (s *stubF1) SendUEContextReleaseCommand(_ f1ap.UEID, _ *f1apgen.Cause) error {
	s.mu.Lock()
	s.releaseCmds++
	s.mu.Unlock()
	return nil
}
func (s *stubF1) SendUEContextModificationForFlows(_ f1ap.UEID, flows []f1ap.FlowConfig) error {
	s.mu.Lock()
	s.modForFlowsCalls++
	s.lastFlows = append([]f1ap.FlowConfig(nil), flows...)
	s.mu.Unlock()
	return nil
}
func (s *stubF1) SendDLRRCMessageTransfer(_ f1ap.UEID, _ uint8, _ []byte) error {
	s.mu.Lock()
	s.dlRRCSends++
	s.mu.Unlock()
	return nil
}
func (s *stubF1) SendUEContextSetupRequest(_ f1ap.UEID, _ []f1apgen.UEContextSetupRequestIEsEntry) error {
	s.mu.Lock()
	s.ueCtxSetupSends++
	s.mu.Unlock()
	return nil
}
func (s *stubF1) PageAllDUs(pi *f1apgen.PagingIdentity, _ *f1apgen.PagingCellList) (int, error) {
	s.mu.Lock()
	s.pageCalls++
	s.lastPagingID = pi
	s.mu.Unlock()
	return 1, nil
}
func (s *stubF1) SendUEContextModificationWithTunnels(_ f1ap.UEID, flows []f1ap.FlowConfig, tunnels []f1ap.DRBTunnel) error {
	s.mu.Lock()
	s.modWithTunnelsCalls++
	s.lastFlows = append([]f1ap.FlowConfig(nil), flows...)
	s.lastTunnels = append([]f1ap.DRBTunnel(nil), tunnels...)
	s.mu.Unlock()
	return nil
}

type stubNG struct {
	mu              sync.Mutex
	releaseRequests int
	uplinkNASCount  int
	initialUECount  int
	orchSet         ngap.Orchestrator
	setupResponses  [][]ngap.PDUSessionResult
}

func (s *stubNG) SendInitialUEMessage(_ []byte, _ ngap.EstablishmentCause) (uint64, error) {
	s.mu.Lock()
	s.initialUECount++
	ran := uint64(s.initialUECount)
	s.mu.Unlock()
	return ran, nil
}
func (s *stubNG) SendUEContextReleaseRequest(_ uint64, _ *ngapgen.Cause) error {
	s.mu.Lock()
	s.releaseRequests++
	s.mu.Unlock()
	return nil
}
func (s *stubNG) SendUplinkNASTransport(_ uint64, _ []byte) error {
	s.mu.Lock()
	s.uplinkNASCount++
	s.mu.Unlock()
	return nil
}
func (s *stubNG) SendPDUSessionResourceSetupResponse(_ uint64, results []ngap.PDUSessionResult) error {
	s.mu.Lock()
	s.setupResponses = append(s.setupResponses, append([]ngap.PDUSessionResult(nil), results...))
	s.mu.Unlock()
	return nil
}
func (s *stubNG) SetOrchestrator(o ngap.Orchestrator) { s.orchSet = o }

type discardLog struct{}

func (discardLog) Infof(string, ...any)      {}
func (discardLog) Warnf(string, ...any)      {}
func (discardLog) Errorf(string, ...any)     {}
func (discardLog) Debugf(string, ...any)     {}
func (discardLog) With(...any) logpkg.Logger { return logpkg.Discard() }

var errStubFailed = stubErr("stub failure")

type stubErr string

func (e stubErr) Error() string { return string(e) }

// ───── helpers ────────────────────────────────────────────────────

func newTestOrch(t *testing.T) (*Orchestrator, *stubE1, *stubF1, *stubNG) {
	t.Helper()
	ng, e1, f1 := &stubNG{}, newStubE1(), &stubF1{}
	o, err := New(Config{
		AlgorithmPolicy: testAlgorithmPolicy(),
		ServingPLMN:     [3]byte{0, 0xf1, 0x10}, ActivityNotificationLevel: 2,
		PDCPSNSizeUL: 18, PDCPSNSizeDL: 18, PDCPDiscardTimerMS: 100, PDCPTReorderingMS: 100,
		SDAPHeaderUL: true, SDAPHeaderDL: true,
	}, ng, e1, f1, discardLog{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	// The mobility policy is the O1 mmtMobilityPolicy container; main
	// installs it from the running tree before serving.
	if err := o.SetMobilityPolicy(MobilityPolicy{CHOCandidateTTL: time.Second, RANPagingCycle: rrcgen.PagingCycle_Rf128}); err != nil {
		t.Fatalf("SetMobilityPolicy: %v", err)
	}

	if ng.orchSet == nil {
		t.Fatal("New should call SetOrchestrator on NGAP")
	}
	// Seed an existing UE record so we don't depend on
	// PDUSessionResourceSetupRequest IE decode (the stub avoids
	// needing the full NGAP transfer container).
	o.mu.Lock()
	o.byRAN[100] = &UERecord{RANUENGAPID: 100, AMFUENGAPID: 200}
	o.mu.Unlock()
	return o, e1, f1, ng
}

// emulatePDUSetupWithFlows simulates the post-decode path —
// stashes flows + invokes the same downstream logic
// OnPDUSessionResourceSetup runs without requiring a full NGAP
// PDU. Cleaner than ASN.1-encoding fixtures for unit testing.
func (o *Orchestrator) emulatePDUSetupWithFlows(ran uint64, sessions []ngap.SessionFlowProfiles) {
	o.mu.Lock()
	rec, ok := o.byRAN[ran]
	if !ok {
		rec = &UERecord{RANUENGAPID: ran}
		o.byRAN[ran] = rec
	}
	rec.Flows = sessions
	cucp := e1ap.UEID(1) // stub stub Bearers().AllocateCUCP() returns 0; force 1
	rec.CUCPUEE1ID = cucp
	o.mu.Unlock()

	admitted, admittedGBR, err := o.admitSlices(sessions)
	if err != nil {
		return
	}
	o.mu.Lock()
	if r, ok := o.byRAN[ran]; ok {
		r.AdmittedSlices = append(r.AdmittedSlices, admitted...)
		r.AdmittedGBR = append(r.AdmittedGBR, admittedGBR...)
	}
	o.mu.Unlock()

	_ = o.e1m.SendBearerContextSetupWithFlows(cucp, e1ap.BearerSetup{Flows: o.flowSummary(sessions)})

	c := o.snapshotCounters()
	urllc := anyURLLC(sessions)
	miot := anyMIoT(sessions)
	if urllc && c.URLLCBearerActive != nil {
		c.URLLCBearerActive()
	}
	if miot && c.MIoTBearerActive != nil {
		c.MIoTBearerActive()
	}
}

// ───── tests ──────────────────────────────────────────────────────

// TestOrch_PDUSetup_eMBB drives an eMBB PDU session through the
// emulated setup path and asserts bearer setup + slice admit.
func TestOrch_PDUSetup_eMBB(t *testing.T) {
	o, e1, _, _ := newTestOrch(t)
	sessions := []ngap.SessionFlowProfiles{
		{
			PDUSessionID: 5, SliceSST: slicepkg.SSTEMBB,
			Flows: []ngap.FlowProfile{{QFI: 1, Behavior: mustQoS(t, 9)}},
		},
	}
	o.emulatePDUSetupWithFlows(100, sessions)
	if e1.bearerSetups != 1 {
		t.Errorf("bearer setups: got %d, want 1", e1.bearerSetups)
	}
	snap := o.Slices().Snapshot()
	if len(snap) == 0 {
		t.Fatal("no slice snapshots after eMBB admit")
	}
	var found bool
	for _, s := range snap {
		if s.Key.SST == slicepkg.SSTEMBB {
			found = true
			if s.UEs != 1 {
				t.Errorf("eMBB UEs: got %d, want 1", s.UEs)
			}
		}
	}
	if !found {
		t.Errorf("eMBB slice missing from snapshot")
	}
}

// TestOrch_PDUSetup_URLLC: URLLC flow bumps the URLLCBearerActive
// counter observer.
func TestOrch_PDUSetup_URLLC(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	var urllcBumps int
	o.SetCounters(Counters{URLLCBearerActive: func() { urllcBumps++ }})

	sessions := []ngap.SessionFlowProfiles{
		{
			PDUSessionID: 1, SliceSST: slicepkg.SSTURLLC,
			Flows: []ngap.FlowProfile{{QFI: 2, Behavior: mustQoS(t, 82)}}, // 5QI 82 = URLLC
		},
	}
	o.emulatePDUSetupWithFlows(100, sessions)
	if urllcBumps != 1 {
		t.Errorf("URLLCBearerActive bumps: got %d, want 1", urllcBumps)
	}
}

// TestOrch_PDUSetup_MIoT: MIoT slice flow bumps the MIoTBearerActive
// counter observer.
func TestOrch_PDUSetup_MIoT(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	var miotBumps int
	o.SetCounters(Counters{MIoTBearerActive: func() { miotBumps++ }})

	sessions := []ngap.SessionFlowProfiles{
		{
			PDUSessionID: 1, SliceSST: slicepkg.SSTMIoT,
			Flows: []ngap.FlowProfile{{QFI: 1, Behavior: mustQoS(t, 87)}}, // 5QI 87 = MIoT
		},
	}
	o.emulatePDUSetupWithFlows(100, sessions)
	if miotBumps != 1 {
		t.Errorf("MIoTBearerActive bumps: got %d, want 1", miotBumps)
	}
}

// TestOrch_SliceRejectWhenOverBudget: when the URLLC slice's MaxUEs
// is configured to 1, the second UE is rejected.
func TestOrch_SliceRejectWhenOverBudget(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	var rejects int
	o.SetCounters(Counters{SliceUERejected: func() { rejects++ }})
	o.Slices().SetBudget(slicepkg.Key{SST: slicepkg.SSTURLLC},
		sliceadm.BudgetPolicy{Limits: slicepkg.Budget{MaxUEs: 1}})

	sessions := []ngap.SessionFlowProfiles{
		{PDUSessionID: 1, SliceSST: slicepkg.SSTURLLC,
			Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 82)}}},
	}
	o.emulatePDUSetupWithFlows(100, sessions)
	// Setup a second UE — second admit hits the cap.
	o.mu.Lock()
	o.byRAN[101] = &UERecord{RANUENGAPID: 101}
	o.mu.Unlock()
	o.emulatePDUSetupWithFlows(101, sessions)

	if rejects != 1 {
		t.Errorf("expected 1 slice reject, got %d", rejects)
	}
}

// Opaque capability bytes are not classified without the TS 38.331 ASN.1
// capability decoder; a private byte signature must leave category unknown.
func TestOrch_OnUECapability_OpaqueBytesRemainUnknown(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	var redcaps int
	o.SetCounters(Counters{RedCapAdmitted: func() { redcaps++ }})
	// Bind the UE to an F1 ID so findByF1 works.
	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(42)
	o.mu.Unlock()

	o.OnUECapability(42, []byte{'R', 'C', 'P', 0x01, 0x00})
	rec := o.findByRAN(100)
	if rec.Category != f1ap.UECategoryUnknown {
		t.Errorf("category: got %s, want unknown", rec.Category)
	}
	if redcaps != 0 {
		t.Errorf("RedCapAdmitted: got %d, want 0", redcaps)
	}
}

// TestOrch_OnUECapability_MMTCSliceDominates: capability bytes
// without the RedCap signature still classify as MIoT when the
// staged flows include an MIoT session.
func TestOrch_OnUECapability_MMTCSliceDominates(t *testing.T) {
	o, _, _, _ := newTestOrch(t)
	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(42)
	o.byRAN[100].Flows = []ngap.SessionFlowProfiles{
		{SliceSST: slicepkg.SSTMIoT,
			Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 87)}}},
	}
	o.mu.Unlock()

	o.OnUECapability(42, []byte{0xAA, 0xBB})
	rec := o.findByRAN(100)
	if rec.Category != f1ap.UECategoryMIoT {
		t.Errorf("category: got %s, want MIoT", rec.Category)
	}
}

// TestOrch_AnyURLLCHelpers: pure helpers correctly recognise tiered
// flows.
func TestOrch_AnyURLLCHelpers(t *testing.T) {
	sessions := []ngap.SessionFlowProfiles{
		{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 82)}}},
		{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 9)}}},
	}
	if !anyURLLC(sessions) {
		t.Error("anyURLLC: missed 5QI 82")
	}
	if anyMIoT(sessions) {
		t.Error("anyMIoT: false positive for non-MIoT mix")
	}
	sessions[1].Flows[0].Behavior = mustQoS(t, 87)
	if !anyMIoT(sessions) {
		t.Error("anyMIoT: missed 5QI 87")
	}
}

// TestOrch_CHO_AllReadyDeliversRRCReconfiguration: when all CHO
// candidates land READY, the orchestrator encodes the §5.3.5.13.3
// RRCReconfiguration and delivers it via F1AP DL RRC Message
// Transfer on SRB1.
func TestOrch_CHO_AllReadyDeliversRRCReconfiguration(t *testing.T) {
	o, _, f1, _ := newTestOrch(t)

	// Bind RRC + cho.Manager. Reuse the stub XnAP via emptyDispatcher.
	rrcLayer := newRRCStub()
	o.SetRRC(rrcLayer)
	choTable := newCHOTable()
	choMgr := newCHOManager(choTable, emptyChoDispatcher{})
	o.SetCHOManager(choMgr)

	// Bind the UE to an F1 ID so the delivery path can find it.
	o.mu.Lock()
	o.byRAN[100].CUUEF1ID = f1ap.UEID(42)
	o.mu.Unlock()

	// Prepare 2 CHO candidates + ack both.
	choMgr.Prepare(100, []choTarget{{PeerName: "noop"}, {PeerName: "noop"}}, 0)
	ctx := choTable.Get(100)
	if ctx == nil || len(ctx.Candidates) != 2 {
		t.Fatalf("CHO setup: %+v", ctx)
	}
	choMgr.OnHandoverAck(100, ctx.Candidates[0].SrcXnUEID, []byte{0xAB, 0xCD})
	if f1.dlRRCSends != 0 {
		t.Errorf("CHO delivered before AllReady: dlRRCSends=%d", f1.dlRRCSends)
	}
	choMgr.OnHandoverAck(100, ctx.Candidates[1].SrcXnUEID, []byte{0xDE, 0xAD})

	if f1.dlRRCSends != 1 {
		t.Errorf("expected 1 DL RRC send after AllReady, got %d", f1.dlRRCSends)
	}
}

// TestOrch_DominantSliceSST: MIoT > URLLC > eMBB.
func TestOrch_DominantSliceSST(t *testing.T) {
	cases := []struct {
		flows []ngap.SessionFlowProfiles
		want  uint8
	}{
		{[]ngap.SessionFlowProfiles{
			{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 9)}}},
		}, slicepkg.SSTEMBB},
		{[]ngap.SessionFlowProfiles{
			{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 82)}}},
			{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 9)}}},
		}, slicepkg.SSTURLLC},
		{[]ngap.SessionFlowProfiles{
			{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 82)}}},
			{Flows: []ngap.FlowProfile{{Behavior: mustQoS(t, 87)}}},
		}, slicepkg.SSTMIoT}, // MIoT dominates
	}
	for i, tc := range cases {
		got := dominantSliceSST(tc.flows)
		if got != tc.want {
			t.Errorf("case %d: got SST=%d, want %d", i, got, tc.want)
		}
	}
}
