// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	oduconfig "github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func requirePanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatalf("%s did not reject missing or invalid configuration", name)
		}
	}()
	f()
}

func deployedRadioInputs(t *testing.T) (RRCSetupConfig, Config, RadioResourcePolicy) {
	t.Helper()
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	runtimeCfg, _, err := oduconfig.LoadDeployment(filepath.Join(root, "deployments", "dev-loopback", "odu.yaml"),
		filepath.Join(root, "deployments", "oai-pnf", "nf-deployment-packages", "aws-oai-rfsim-2x2", "o-du-1", "o1-datastore.json"))
	if err != nil {
		t.Fatalf("load deployment radio policy: %v", err)
	}
	broadcast, err := ConfigFrom(runtimeCfg.SIB1)
	if err != nil {
		t.Fatalf("resolve SIB1: %v", err)
	}
	rrc, err := RRCSetupConfigFrom(runtimeCfg.RRCDedicated)
	if err != nil {
		t.Fatalf("resolve RRC dedicated: %v", err)
	}
	if rrc, err = rrc.WithDLDataToULACKList([]int64{6, 7, 8, 9, 10, 11, 12, 13}); err != nil { // the dl-DataToUL-ACK of the captured Msg4 the pinned bytes come from
		t.Fatal(err)
	}
	resolved, err := cell.Resolve(runtimeCfg)
	if err != nil {
		t.Fatalf("resolve cell: %v", err)
	}
	local, err := runtimeCfg.SchedulerRadio.ToPolicy()
	if err != nil {
		t.Fatalf("resolve scheduler radio policy: %v", err)
	}
	return rrc, broadcast, RadioResourcePolicy{
		Local: local, Cell: resolved,
		DRBLCIDOffset: *runtimeCfg.Access.DRBLogicalChannel.LCIDOffset,
	}
}

func TestResourceProjectionRejectsMissingConfiguration(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	requirePanic(t, "RACH projection without SIB1", func() {
		RACHResourcesToUEConfig(Config{})
	})
	if _, err := RadioResourcesToUEConfig(RRCSetupConfig{}, broadcast, policy); err == nil {
		t.Fatal("radio projection accepted missing dedicated RRC")
	}
	if _, err := RadioResourcesToUEConfig(rrc, Config{}, policy); err == nil {
		t.Fatal("radio projection accepted missing SIB1")
	}
	if _, err := BuildCellGroupConfig(RRCSetupConfig{}); err == nil {
		t.Fatal("zero-value RRCSetupConfig built a CellGroupConfig")
	}
}

func TestRadioProjectionRejectsRARTimingOutsideTDDDirections(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)

	// One broadcast row whose k2 plus the mu=1 delta 3 lands Msg3 from
	// the RAR slot 8 in slot 12, a DL slot of the DDDSUUDDDD pattern:
	// no row reaches an UL slot, so the projection refuses.
	broadcast.PUSCHTimeDomainAlloc = []TimeDomainAlloc{
		{MappingType: 0, StartSymbolAndLength: 27, K2: 1},
	}
	if _, err := RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil ||
		!strings.Contains(err.Error(), "broadcast PUSCH row") {
		t.Fatalf("invalid Msg3 TDD target error = %v, want broadcast K2/TDD rejection", err)
	}

	rrc, broadcast, policy = deployedRadioInputs(t)
	if _, err := RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil ||
		!strings.Contains(err.Error(), "Msg4 slot") {
		t.Fatalf("invalid Msg4 HARQ target error = %v, want K1/TDD rejection", err)
	}
}

func TestRACHEnumerationsRejectOutOfSpecValues(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	broadcast.RaResponseWindow = 8
	requirePanic(t, "ra-ResponseWindow outside TS 38.331", func() {
		RadioResourcesToUEConfig(rrc, broadcast, policy)
	})
	_, broadcast, policy = deployedRadioInputs(t)
	broadcast.RaContResolTimer = 8
	requirePanic(t, "ra-ContentionResolutionTimer outside TS 38.331", func() {
		RadioResourcesToUEConfig(rrc, broadcast, policy)
	})
}

func TestSIB1RejectsOutOfSpecSSBPerRACHChoice(t *testing.T) {
	cfg := referenceCell(t)
	cfg.SsbPerRachOcc = 8
	if _, err := BuildSIB1(cfg); err == nil {
		t.Fatal("SSB-per-RACH branch 8 was accepted; TS 38.331 defines branches 0..7")
	}
}

func TestRACHResourcesUseExplicitSIB1(t *testing.T) {
	cfg := referenceCell(t)
	cfg.PrachConfigIndex = 106
	cfg.ZeroCorrZoneConfig = 6
	cfg.PrachRootSeqL139 = 17
	cfg.Msg1FDM = 0
	cfg.Msg1FrequencyStart = 9
	cfg.RestrictedSetConfig = 0
	cfg.SCS = 2

	got := RACHResourcesToUEConfig(cfg)
	want := map[string]int64{
		"prach-config-index": 106, "zero-corr-zone": 6,
		"root-sequence-index": 17, "msg1-fdm": 0,
		"msg1-frequency-start": 9, "restricted-set-config": 0,
		"msg1-scs": 2,
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("%s=%d, want %d from explicit SIB1", key, got[key], value)
		}
	}
}

func TestRadioResourcesUseExplicitRRCAndSIB1(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	rrc.SRPRB = 41
	// Occasion offsets have to land in slots the deployed TDD pattern gives
	// to that direction (UL for the report, DL for the CSI-RS), so these
	// are explicit values that are also placeable, not arbitrary ones.
	rrc.CSIReportPeriodSlots = 20
	rrc.CSIReportOffsetSlots = 15
	rrc.CSIRSPeriodSlots = 40
	rrc.CSIRSOffsetSlots = 2
	rrc.CSIRSSymbol = 7
	broadcast.PUSCHTimeDomainAlloc = append([]TimeDomainAlloc(nil), broadcast.PUSCHTimeDomainAlloc...)
	broadcast.PUSCHTimeDomainAlloc[0].K2 = 4
	broadcast.PucchResourceCommon = 4
	broadcast.RaResponseWindow = 7
	broadcast.RaContResolTimer = 6

	got, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project radio resources: %v", err)
	}
	for key, want := range map[string]int64{
		"pucch-dedicated-prb":      41,
		"csi-report-period":        20,
		"csi-report-offset":        15,
		"csi-rs-period-slots":      40,
		"csi-rs-offset-slots":      2,
		"csi-rs-symbol":            7,
		"pusch-k2-0":               4,
		"pucch-resource-common":    4,
		"ra-response-window-slots": 80,
		"ra-cont-resol-timer-ms":   56,
	} {
		if got[key] != want {
			t.Errorf("%s=%d, want %d from explicit config", key, got[key], want)
		}
	}
}

func TestRadioProjectionUsesExistingOwnerEncodings(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)

	rrc.SRSUsage = 0
	rrc.CSIRSPowerControlOffset = -8
	got, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project lower-bound encodings: %v", err)
	}
	if got["srs-usage"] != 1 {
		t.Errorf("SRS usage enum 0 projected as bitmap %#x, want bit 0", got["srs-usage"])
	}
	if got["csi-rs-power-control-offset"] != 0 {
		t.Errorf("CSI-RS -8 dB projected as wire %d, want 0", got["csi-rs-power-control-offset"])
	}

	rrc.SRSUsage = 3
	rrc.CSIRSPowerControlOffset = 15
	got, err = RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project upper-bound encodings: %v", err)
	}
	if got["srs-usage"] != 8 {
		t.Errorf("SRS usage enum 3 projected as bitmap %#x, want bit 3", got["srs-usage"])
	}
	if got["csi-rs-power-control-offset"] != 23 {
		t.Errorf("CSI-RS +15 dB projected as wire %d, want 23", got["csi-rs-power-control-offset"])
	}
	// TS 38.211 Table 7.4.1.1.2-3, mapping type A, l0 = 2: pos1 on l_d 14
	// is {2, 11}; pos2 {2, 7, 11}; pos3 {2, 5, 8, 11}; pos0 {2}; pos1 on
	// l_d 12 is {2, 9}; pos3 on l_d 11 is {2, 6, 9}.
	for _, tc := range []struct {
		start, count, addPos, want int64
	}{
		{2, 12, 1, 1<<2 | 1<<11}, {2, 12, 2, 1<<2 | 1<<7 | 1<<11}, {2, 12, 3, 1<<2 | 1<<5 | 1<<8 | 1<<11},
		{2, 12, 0, 1 << 2}, {2, 10, 1, 1<<2 | 1<<9}, {2, 9, 3, 1<<2 | 1<<6 | 1<<9}, {2, 5, 3, 1 << 2},
	} {
		if m, ok := pdschDMRSSymbolMaskAddPos(0, tc.start, tc.count, tc.addPos); !ok || m != tc.want {
			t.Fatalf("DM-RS mask S%d L%d pos%d = %#x (%v), want %#x", tc.start, tc.count, tc.addPos, m, ok, tc.want)
		}
	}
	if ded, _ := pdschDMRSSymbolMaskAddPos(0, got["dl-data-start-symbol"], got["dl-data-num-symbols"],
		rrc.PDSCHDMRSAdditionalPosition); got["dl-data-dedicated-dmrs-symb-pos"] != ded {
		t.Fatalf("dedicated DM-RS mask %#x, want %#x", got["dl-data-dedicated-dmrs-symb-pos"], ded)
	}
	if got["srs-nrof-ports"] != int64(1)<<uint(rrc.SRSNrofPorts) ||
		got["srs-aperiodic-trigger"] != rrc.SRSAperiodicTrigger ||
		got["srs-slot-offset"] != rrc.SRSSlotOffset ||
		got["srs-l0"] != 14-1-srsResourceStartPosition ||
		got["srs-nrof-symbols"] != 1 || got["srs-repetition"] != 1 ||
		got["srs-comb"] != 2 || got["srs-resource-type"] != 0 {
		t.Fatalf("SRS resource projection: %v", got)
	}
	// c-SRS 25, B_SRS 0: m_SRS,0 = 104 RB from RB 0 (Table 6.4.1.4.3-1).
	if start, size, err := srsBandwidth(25, 0, 0, 0, 0); err != nil || start != 0 || size != 104 {
		t.Fatalf("srsBandwidth(25) = %d, %d, %v", start, size, err)
	}
	// c-SRS 61, B_SRS 2, n_RRC 3: n_0 = 0, n_1 = floor(12/136) mod 2 = 0,
	// n_2 = floor(12/68) mod 2 = 0: 68 RB from RB 0; n_RRC 20: n_2 = 1.
	if start, size, err := srsBandwidth(61, 2, 3, 20, 0); err != nil || start != 68 || size != 68 {
		t.Fatalf("srsBandwidth(61, B 2, nRRC 20) = %d, %d, %v", start, size, err)
	}
	if got["srs-config-index"] != rrc.SRSCSRS ||
		got["sr-period-slots"] != rrc.SRPeriodSlots ||
		got["sr-uci-bits"] != srBits(rrc.NrofSRConfigs) ||
		got["common-pdcch-candidates"] != nrofCandidatesCount(rrc.SearchSpaceAL4Candidates) ||
		got["ss5-al2-candidates"] != nrofCandidatesCount(rrc.SS5AL2Candidates) ||
		got["dl-data-to-ul-ack-count"] != int64(len(rrc.DLDataToULACK)) ||
		got["pucch-csi-start-symbol"] != rrc.SRSym ||
		got["pucch-max-code-rate"] != rrc.CSIMaxCodeRate ||
		got["pucch-csi-num-symbols"] != rrc.CSINrofSymbols {
		t.Fatal("RRC-owned SRS/SR/PUCCH values were not projected from the active RRC config")
	}
	if got["drb-lcid-offset"] != int64(policy.DRBLCIDOffset) {
		t.Fatal("DRB LCID offset was not projected from access policy")
	}
}

func TestRadioProjectionRejectsOutOfRangeOwnerEncodings(t *testing.T) {
	for _, usage := range []int64{-1, 4} {
		rrc, broadcast, policy := deployedRadioInputs(t)
		rrc.SRSUsage = usage
		if _, err := RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil {
			t.Errorf("accepted RRC SRS usage enum %d outside 0..3", usage)
		}
	}
	for _, powerDB := range []int64{-9, 16} {
		rrc, broadcast, policy := deployedRadioInputs(t)
		rrc.CSIRSPowerControlOffset = powerDB
		if _, err := RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil {
			t.Errorf("accepted CSI-RS power offset %d dB outside -8..15", powerDB)
		}
	}

	rrc, broadcast, policy := deployedRadioInputs(t)
	policy.Local["srs-usage"] = 1
	if _, err := RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil {
		t.Error("accepted a duplicate local value for RRC-owned srs_usage")
	}
}

func TestQualifiedTimeDomainSLIVsResolveToFixtureShapes(t *testing.T) {
	for _, tc := range []struct {
		sliv, start, count int64
	}{
		{40, 1, 13},
		{81, 2, 10},
		{41, 0, 13},
	} {
		start, count, err := decodeTimeDomainSLIV(tc.sliv)
		if err != nil {
			t.Fatalf("decode SLIV %d: %v", tc.sliv, err)
		}
		if start != tc.start || count != tc.count {
			t.Errorf("SLIV %d -> start=%d count=%d, want %d/%d",
				tc.sliv, start, count, tc.start, tc.count)
		}
	}
	for _, bad := range []int64{-1, 196} {
		if _, _, err := decodeTimeDomainSLIV(bad); err == nil {
			t.Errorf("accepted invalid normal-CP SLIV %d", bad)
		}
	}
}

func TestRadioProjectionRejectsMsg3DMRSMaskDrift(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	policy.Local["ul-data-dmrs-symb-pos"] = 0x0421
	if _, err := RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil ||
		!strings.Contains(err.Error(), "TS 38.211 Table 6.4.1.1.3-3") {
		t.Fatalf("DMRS drift error = %v, want local TS 38.211 table rejection", err)
	}
}
