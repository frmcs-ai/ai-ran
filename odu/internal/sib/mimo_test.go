// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
)

// The reference deployment reconfigured for eight layers: dmrs-Type 1
// with maxLength len2 (ports 1000-1007), an 8-port CSI-RS on row 6 with
// the typeI-SinglePanel (4,1) codebook. The projection then carries two
// codewords, the wider DCI 1_1 and the rank-8 CSI report; the RRCSetup
// encodes the codebook and the n2/len2 fields.
func TestEightLayerCellProjectsTwoCodewords(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	base, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project the reference cell: %v", err)
	}
	if base["pdsch-max-codewords"] != 1 || base["dci-1-1-tb2-bits"] != 0 || base["dci-1-1-ap-bits"] != 4 ||
		base["dl-data-dedicated-dmrs2-symb-pos"] != 0 {
		t.Fatalf("reference cell: one codeword on single-symbol type-1 DM-RS expected, got %v", base)
	}
	// Two ports, one resource, no codebook: [RI 1][CQI 4].
	if base["csi-cri-bits"] != 0 || base["csi-ri-bits"] != 1 || base["csi-max-rank"] != 2 || base["csi-report-bits"] != 5 {
		t.Fatalf("reference cell CSI report: cri %d ri %d rank %d total %d", base["csi-cri-bits"], base["csi-ri-bits"],
			base["csi-max-rank"], base["csi-report-bits"])
	}

	rrc.DLMaxLayers = 8
	rrc.PDSCHDMRSType = 1
	rrc.PDSCHDMRSMaxLength = 2
	rrc.CSIRSNrofPorts = 3 // p8
	rrc.CSIRSCdmType = 1   // fd-CDM2
	rrc.CSIRSFreqDomainRow = 0
	rrc.CSIRSFreqDomainBitmap = 0x0f // four CDM groups: row 6
	rrc.CSICodebookMode = 1
	rrc.CSICodebookN1 = 4
	rrc.CSICodebookN2 = 1
	got, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project the eight-layer cell: %v", err)
	}
	if got["pdsch-max-codewords"] != 2 || got["dci-1-1-tb2-bits"] != 8 || got["dci-1-1-ap-bits"] != 5 {
		t.Errorf("two codewords on a 5-bit antenna-port field expected: codewords %d tb2 %d ap %d",
			got["pdsch-max-codewords"], got["dci-1-1-tb2-bits"], got["dci-1-1-ap-bits"])
	}
	// TS 38.212 7.3.1.2.2: 8 bits for transport block 2, one more for the
	// antenna-port field of Table 7.3.1.2.2-2 over Table 7.3.1.2.2-1.
	if got["dci-1-1-bits"] != base["dci-1-1-bits"]+9 {
		t.Errorf("DCI 1_1 width %d, want %d + 9", got["dci-1-1-bits"], base["dci-1-1-bits"])
	}
	// TS 38.211 Table 7.4.1.1.2-4, type A, l0 = 2, pos1, l_d 14: symbols
	// 2, 3 and 10, 11.
	want, ok := pdschDMRSSymbolMaskDouble(policy.Cell.DMRSTypeAPosition, got["dl-data-start-symbol"], got["dl-data-num-symbols"], rrc.PDSCHDMRSAdditionalPosition)
	if !ok || got["dl-data-dedicated-dmrs2-symb-pos"] != want || want != 1<<2|1<<3|1<<10|1<<11 {
		t.Errorf("double-symbol DM-RS mask %#x, want %#x (%v)", got["dl-data-dedicated-dmrs2-symb-pos"], want, ok)
	}
	// TS 38.212 Table 6.3.1.1.2-3 (8 ports): RI 3 bits for ranks 1..8;
	// Table 6.3.1.1.2-1, (N1, N2) = (4, 1), codebookMode 1: the widest
	// rank is 5/6 with i1,1 4 bits, i2 1 bit and two 4-bit CQIs = 13, so
	// the report is 3 + 13 = 16 bits.
	if got["csi-cri-bits"] != 0 || got["csi-ri-bits"] != 3 || got["csi-max-rank"] != 8 || got["csi-report-bits"] != 16 {
		t.Errorf("rank-8 CSI report: cri %d ri %d rank %d total %d, want 0/3/8/16", got["csi-cri-bits"], got["csi-ri-bits"],
			got["csi-max-rank"], got["csi-report-bits"])
	}
	if _, err := BuildRRCSetup(rrc); err != nil {
		t.Fatalf("RRCSetup with the codebook, n2 and len2: %v", err)
	}
	// A rank the DM-RS cannot carry is refused, not clipped in silence.
	bad := rrc
	bad.PDSCHDMRSMaxLength = 1
	if _, err := RadioResourcesToUEConfig(bad, broadcast, policy); err == nil {
		t.Errorf("eight layers on single-symbol type-1 DM-RS (four ports) projected without error")
	}
	// A double-symbol DM-RS has no pos2 (Table 7.4.1.1.2-4).
	bad = rrc
	bad.PDSCHDMRSAdditionalPosition = 2
	if _, err := RadioResourcesToUEConfig(bad, broadcast, policy); err == nil {
		t.Errorf("dmrs-AdditionalPosition pos2 with maxLength len2 projected without error")
	}
	// A (N1, N2) outside Table 5.2.2.2.1-2 for the port count is refused.
	bad = rrc
	bad.CSICodebookN1, bad.CSICodebookN2 = 2, 1
	if _, err := RadioResourcesToUEConfig(bad, broadcast, policy); err == nil {
		t.Errorf("(2,1) codebook for 8 ports projected without error")
	}
}

// Four layers on single-symbol type-1 DM-RS (a 4x4 cell): still one
// codeword, the 4-bit antenna-port field, and the 4-port CSI report
// with the (2,1) codebook.
func TestFourLayerCellProjectsOneCodeword(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	rrc.DLMaxLayers = 4
	rrc.CSIRSNrofPorts = 2 // p4
	rrc.CSIRSCdmType = 1
	rrc.CSIRSFreqDomainRow = 4
	rrc.CSIRSFreqDomainBitmap = 0x1
	rrc.CSICodebookMode = 1
	rrc.CSICodebookN1 = 2
	rrc.CSICodebookN2 = 1
	got, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project the four-layer cell: %v", err)
	}
	if got["pdsch-max-codewords"] != 1 || got["dci-1-1-tb2-bits"] != 0 || got["dci-1-1-ap-bits"] != 4 {
		t.Errorf("one codeword on a 4-bit antenna-port field expected, got codewords %d tb2 %d ap %d",
			got["pdsch-max-codewords"], got["dci-1-1-tb2-bits"], got["dci-1-1-ap-bits"])
	}
	// 4 ports: RI min(2, ceil log2 4) = 2 bits; (2,1) mode 1: rank 1 is
	// i1,1 3 bits + i2 2 bits + CQI 4 = 9, rank 2 is 3 + i1,3 1 + i2 1 + 4
	// = 9, ranks 3-4 are 3 + 1 + 4 = 8: 2 + 9 = 11 bits.
	if got["csi-ri-bits"] != 2 || got["csi-max-rank"] != 4 || got["csi-report-bits"] != 11 {
		t.Errorf("rank-4 CSI report: ri %d rank %d total %d, want 2/4/11", got["csi-ri-bits"], got["csi-max-rank"], got["csi-report-bits"])
	}
	if _, err := BuildRRCSetup(rrc); err != nil {
		t.Fatalf("RRCSetup with the (2,1) codebook: %v", err)
	}
}

// Four SRS ports with maxRank 4 (a 4x4 uplink): the 6-bit precoding
// field of TS 38.212 Table 7.3.1.1.2-2 for the full codebook subset, 4
// bits nonCoherent; maxRank 1 takes Table 7.3.1.1.2-3 (5 / 4 / 2 bits).
// The uplink stays one codeword (TS 38.211 6.3.1.3).
func TestFourPortUplinkPrecodingWidths(t *testing.T) {
	rrc, broadcast, policy := deployedRadioInputs(t)
	base, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project the reference cell: %v", err)
	}
	rrc.SRSNrofPorts = 2 // ports4
	rrc.PUSCHMaxRank = 4
	rrc.PUSCHCodebookSubset = 0
	got, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("project four SRS ports, maxRank 4: %v", err)
	}
	if got["dci-0-1-prec-bits"] != 6 || got["pusch-max-rank"] != 4 || got["pusch-codebook-subset"] != 0 {
		t.Errorf("precoding field %d bits, maxRank %d, subset %d; want 6/4/0", got["dci-0-1-prec-bits"], got["pusch-max-rank"], got["pusch-codebook-subset"])
	}
	if got["dci-0-1-bits"] != base["dci-0-1-bits"]-base["dci-0-1-prec-bits"]+6 {
		t.Errorf("DCI 0_1 width %d, want %d", got["dci-0-1-bits"], base["dci-0-1-bits"]-base["dci-0-1-prec-bits"]+6)
	}
	rrc.PUSCHCodebookSubset = 2
	if got, err = RadioResourcesToUEConfig(rrc, broadcast, policy); err != nil || got["dci-0-1-prec-bits"] != 4 {
		t.Errorf("nonCoherent, four ports, maxRank 4: %d bits (%v), want 4", got["dci-0-1-prec-bits"], err)
	}
	rrc.PUSCHMaxRank = 1
	rrc.PUSCHCodebookSubset = 1
	if got, err = RadioResourcesToUEConfig(rrc, broadcast, policy); err != nil || got["dci-0-1-prec-bits"] != 4 {
		t.Errorf("partialAndNonCoherent, four ports, maxRank 1: %d bits (%v), want 4", got["dci-0-1-prec-bits"], err)
	}
	// partialAndNonCoherent has no two-port table.
	rrc.SRSNrofPorts = 1
	if _, err = RadioResourcesToUEConfig(rrc, broadcast, policy); err == nil {
		t.Errorf("partialAndNonCoherent with two SRS ports projected without error")
	}
}

// The special slot's PDSCH row: of the mapping type A rows of the
// broadcast list that end inside the slot's downlink symbols (TS 38.213
// 11.1), the longest, with the DM-RS of its own duration (TS 38.211 Tables
// 7.4.1.1.2-3 / -4).
func TestSpecialSlotPDSCHRow(t *testing.T) {
	// SLIV 40 = S1 L13, 81 = S2 L10, 100 = S2 L8 (TS 38.214 5.1.2.1).
	rows := []TimeDomainAlloc{{MappingType: 0, StartSymbolAndLength: 40}, {MappingType: 0, StartSymbolAndLength: 81},
		{MappingType: 0, StartSymbolAndLength: 100}}
	dir := []uint8{cell.SlotDL, cell.SlotDL, cell.SlotDL, cell.SlotFlexible, cell.SlotUL}
	for _, tc := range []struct {
		dlSymbols         uint8
		maxLength         int64
		row, start, count int64
		common, ded, ded2 int64
		why               string
	}{
		{10, 1, 2, 2, 8, 1<<2 | 1<<6 | 1<<9, 1<<2 | 1<<9, 0, "10 DL symbols hold S2 L8; l_d 10: pos2 l0,6,9; pos1 l0,9"},
		{12, 1, 1, 2, 10, 1<<2 | 1<<6 | 1<<9, 1<<2 | 1<<9, 0, "12 DL symbols hold S2 L10; l_d 12"},
		{10, 2, 2, 2, 8, 1<<2 | 1<<6 | 1<<9, 1<<2 | 1<<9, 1<<2 | 1<<3 | 1<<8 | 1<<9, "double-symbol pos1, l_d 10: l0 and 8"},
		{6, 1, 0, 0, 0, 0, 0, 0, "no row ends inside six symbols: no PDSCH in the special slot"},
	} {
		c := cell.Params{SlotDir: dir, SlotsPerPeriod: uint8(len(dir)), SlotDLSymbols: []uint8{14, 14, 14, tc.dlSymbols, 0}}
		out := map[string]int64{}
		cfg := RRCSetupConfig{PDSCHDMRSAdditionalPosition: 1, PDSCHDMRSMaxLength: tc.maxLength}
		if err := specialSlotPDSCHRow(out, rows, c, cfg); err != nil {
			t.Fatalf("%s: %v", tc.why, err)
		}
		if out["dl-special-num-symbols"] != tc.count || out["dl-special-start-symbol"] != tc.start ||
			out["dl-special-time-domain-assignment"] != tc.row || out["dl-special-dmrs-symb-pos"] != tc.common ||
			out["dl-special-dedicated-dmrs-symb-pos"] != tc.ded || out["dl-special-dedicated-dmrs2-symb-pos"] != tc.ded2 {
			t.Errorf("%s: got %v", tc.why, out)
		}
	}
}
