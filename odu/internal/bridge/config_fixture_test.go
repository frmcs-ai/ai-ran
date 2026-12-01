package bridge

import (
	"github.com/mmt/mmt-studio-gnb/odu/internal/sib"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// testBridgeConfig is explicit test-only policy. Production values always
// arrive from validated SMO/local YAML through cmd/odu.
func testBridgeConfig(cmdSlots, eventSlots uint32) Config {
	return Config{
		MaxUEs:                    64,
		HARQProcesses:             16,
		RALoadWindowMS:            200,
		CmdRingSlots:              cmdSlots,
		EventRingSlots:            eventSlots,
		F1URxRingSlots:            256,
		L2MaxCatchupSlots:         4,
		WorkerIdleSleepUS:         100,
		ShutdownDrainTimeoutMS:    50,
		ShutdownDrainPollUS:       1000,
		F1UDDDSPeriodMS:           32,
		F1UDesiredBufferBytes:     256 * 1024,
		NFAPIPhyID:                1,
		NFAPIInternalMu:           1,
		NFAPITimingWindow:         30,
		NFAPIInternalULK2Min:      1,
		NFAPISlotAdvance:          16,
		NFAPIInternalPendingSlots: 64,
		OAIStatsLogPeriodFrames:   200,
		EmitTimingLogEveryErrors:  64,
	}
}

// configureTestScheduler installs the complete, explicit policies used by
// integration tests. Production obtains the corresponding maps from validated
// SMO/local YAML; the tests reuse the qualified fixtures rather than relying on
// removed C defaults.
func configureTestScheduler(t *testing.T) {
	t.Helper()
	cfg, err := loadTestDeployment()
	if err != nil {
		t.Fatalf("load qualified O-DU test config: %v", err)
	}
	resolved, err := cell.Resolve(cfg)
	if err != nil {
		t.Fatalf("resolve qualified O-DU test cell: %v", err)
	}
	radio := radioResourcesToUE()
	ApplyRadioConfig(radio)
	if !SchedulerRadioReady() {
		t.Fatal("qualified test radio policy was rejected")
	}
	policy := referencePolicy()
	ApplySchedulerPolicy(policy)
	if bad := CheckSchedulerPolicy(policy); len(bad) != 0 {
		t.Fatalf("qualified test scheduler policy mismatch: %v", bad)
	}
	// The SRB1 LCP the UE is told in RRCSetup, the scheduler's copy of the
	// one configured value (production installs it from the same source).
	rrc, err := sib.RRCSetupConfigFrom(cfg.RRCDedicated)
	if err != nil {
		t.Fatalf("resolve qualified RRCSetup: %v", err)
	}
	if rrc, err = rrc.WithDLDataToULACKList([]int64{6, 7, 8, 9, 10, 11, 12, 13}); err != nil { // the dl-DataToUL-ACK of the captured Msg4 the pinned bytes come from
		t.Fatal(err)
	}
	if err := SetSRBLCP(rrc.LCPPriority, rrc.LCPPrioritisedBitRate, rrc.LCPBucketSizeDuration); err != nil {
		t.Fatalf("install qualified SRB1 LCP: %v", err)
	}
	// CellRadio constructs the per-cell scheduler and snapshots the already
	// accepted global policies. Installing the cell first leaves that object
	// deliberately unconfigured even if flags are set afterward.
	if err := CellRadio(uint32(resolved.PhysCellID), resolved); err != nil {
		t.Fatalf("install qualified O-DU test cell: %v", err)
	}
}

// establishTestUE models the two distinct production lifecycle events: CU-UP
// context allocation and RRC-to-MAC establishment with the C-RNTI. A queued UE
// table entry alone is not a schedulable radio context.
func establishTestUE(t *testing.T, ueID uint32) {
	t.Helper()
	if ueID == 0 || ueID > 0xffff {
		t.Fatalf("test UE ID %d cannot be used as its explicit C-RNTI", ueID)
	}
	if err := UEContextSetup(ueID, nil); err != nil {
		t.Fatalf("UEContextSetup(%d): %v", ueID, err)
	}
	if err := RRCMACEstablish(ueID, uint16(ueID)); err != nil {
		t.Fatalf("RRCMACEstablish(%d): %v", ueID, err)
	}
}

// establishTestDRB models the F1/RRC bearer-establishment step after the UE's
// MAC context exists. It loads the same qualified local policy as production;
// tests must not recreate the old implicit UM profile with literals.
func establishTestDRB(t *testing.T, ueID uint32, drbID uint8) uint8 {
	t.Helper()
	establishTestUE(t, ueID)
	lcid, err := establishTestRLC(ueID, drbID)
	if err != nil {
		t.Fatalf("establish test DRB %d for UE %d: %v", drbID, ueID, err)
	}
	return lcid
}

func establishTestRLC(ueID uint32, drbID uint8) (uint8, error) {
	cfg, err := loadTestDeployment()
	if err != nil {
		return 0, err
	}
	lcid, err := cfg.Access.DRBLogicalChannel.ResolveLCID(drbID)
	if err != nil {
		return 0, err
	}
	rlc, err := cfg.Access.DRBRLC.Resolve(config.DRBRLCModeUMBidirectional)
	if err != nil {
		return 0, err
	}
	if err := RRCRLCEstablish(ueID, lcid, RLCModeUM, rlc.SNFieldLength,
		rlc.TReassemblyMS, rlc.TPollRetransmitMS, rlc.TStatusProhibitMS,
		rlc.PollPDU, rlc.PollByteBytes, rlc.MaxRetxThreshold); err != nil {
		return 0, err
	}
	// 5QI 9 is the qualified non-GBR test bearer. Applying the resolved LCH
	// policy mirrors the production DRB transaction; the scheduler must never
	// infer an LCG or priority merely because an RLC entity exists.
	qos, err := cfg.Access.DRBLogicalChannel.Resolve(drbID, 9, 0)
	if err != nil {
		_ = RRCRLCRelease(ueID, lcid)
		return 0, err
	}
	if err := LCHQoS(ueID, uint16(ueID), qos.LCID, qos.LCG, qos.Priority, qos.PBRKbps,
		qos.BucketSizeDurationMS, 9, 0, 0, false, 0); err != nil {
		_ = RRCRLCRelease(ueID, lcid)
		return 0, err
	}
	return lcid, nil
}

func TestBridgeRejectsOutOfRangeOAIStatsCadence(t *testing.T) {
	cfg := testBridgeConfig(64, 256)
	cfg.OAIStatsLogPeriodFrames = 1025
	if err := Init(cfg); err == nil {
		t.Fatal("bridge accepted OAI stats log period above 1024 frames")
	}
}
