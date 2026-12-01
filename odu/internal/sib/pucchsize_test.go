// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TS 38.213 §9.2.5.2 fixes every term of the PUCCH format-2 capacity but
// nrofPRBs, so the width is arithmetic, not judgement. These cases walk
// that arithmetic, including the one the rig caught.
func TestPUCCHFormat2MinPRBs(t *testing.T) {
	const zeroDot15 = pucchMaxCodeRateZeroDot15
	for _, c := range []struct {
		name            string
		oACK, oSR, oCSI int64
		symbols, rate   int64
		want            int64
		why             string
	}{
		{
			name: "rig payload", oACK: 1, oSR: 1, oCSI: 4,
			symbols: 1, rate: zeroDot15, want: 3,
			// One PRB carries 8*1*2*0.15 = 2.4 bits. Six bits need
			// three. Two PRBs give 4.8, which is what the UE refused.
			why: "O_ACK 1 + O_SR 1 + O_CSI 4 as logged by the rig UE",
		},
		{
			name: "CSI alone still fits two", oACK: 0, oSR: 0, oCSI: 4,
			symbols: 1, rate: zeroDot15, want: 2,
			why: "4 <= 2*2.4; this is the case the old literal 2 was sized for",
		},
		{
			name: "two HARQ-ACK bits still fit three", oACK: 2, oSR: 1, oCSI: 4,
			symbols: 1, rate: zeroDot15, want: 3,
			why: "7 <= 3*2.4 = 7.2, the headroom the derived width happens to leave",
		},
		{
			name: "three HARQ-ACK bits do not", oACK: 3, oSR: 1, oCSI: 4,
			symbols: 1, rate: zeroDot15, want: 4,
			why: "8 > 7.2, so the resource has to grow",
		},
		{
			name: "a second symbol halves the width", oACK: 1, oSR: 1, oCSI: 4,
			symbols: 2, rate: zeroDot15, want: 2,
			why: "N_symb multiplies capacity: 2*8*2*2*0.15 = 9.6 >= 6",
		},
		{
			name: "a higher code rate does too", oACK: 1, oSR: 1, oCSI: 4,
			symbols: 1, rate: 5 /* zeroDot60 */, want: 1,
			why: "Table 9.2.5.2-1 index 5 is 0.60: 1*8*1*2*0.60 = 9.6 >= 6",
		},
		{
			// TS 38.212 6.3.1.2.1 attaches 6 CRC bits from A = 12, so
			// the payload the resource must carry jumps by six at that
			// boundary rather than by one.
			name: "CRC attaches at twelve bits", oACK: 7, oSR: 1, oCSI: 4,
			symbols: 1, rate: zeroDot15, want: 8,
			why: "O_UCI 12 -> O_CRC 6 -> 18 bits, and 18/2.4 rounds to 8",
		},
		{
			name: "reserved code rate has no answer", oACK: 1, oSR: 1, oCSI: 4,
			symbols: 1, rate: 7, want: 0,
			why: "Table 9.2.5.2-1 index 7 is Reserved",
		},
		{
			name: "illegal nrofSymbols has no answer", oACK: 1, oSR: 1, oCSI: 4,
			symbols: 3, rate: zeroDot15, want: 0,
			why: "PUCCH-format2 nrofSymbols is INTEGER (1..2)",
		},
	} {
		got := pucchFormat2MinPRBs(c.oACK, c.oSR, c.oCSI, c.symbols, c.rate)
		if got != c.want {
			t.Errorf("%s: got %d PRBs, want %d (%s)", c.name, got, c.want, c.why)
		}
	}
}

// O_CRC is a step function, and getting its boundaries wrong changes the
// width. TS 38.212 §6.3.1.2.2: "If the payload size A <= 11, CRC bits are
// not attached."; §6.3.1.2.1 sets L to 6 for 12..19 and to 11 from 20.
func TestUCICRCBits(t *testing.T) {
	for _, c := range []struct{ a, want int64 }{
		{0, 0}, {11, 0}, {12, 6}, {19, 6}, {20, 11}, {64, 11},
	} {
		if got := uciCRCBits(c.a); got != c.want {
			t.Errorf("uciCRCBits(%d) = %d, want %d", c.a, got, c.want)
		}
	}
}

// The width the CONFIGURED block yields must be the width the
// derivation produces -- the failure this replaced was a hand-written
// number that stopped matching its own payload. nrofPRBs has no key in
// rrc_dedicated: precisely so it cannot be written by hand again.
func TestConfiguredCSIWidthIsDerived(t *testing.T) {
	c := oracleRRCSetupConfig(t)
	want := pucchFormat2MinPRBs(c.HARQACKBits,
		srBits(c.NrofSRConfigs),
		csiReportTotal(c),
		c.CSINrofSymbols, c.CSIMaxCodeRate)
	if c.CSINrofPRBs != want {
		t.Errorf("CSINrofPRBs = %d, derivation says %d", c.CSINrofPRBs, want)
	}
	if want == 0 {
		t.Fatal("derivation refused the default config outright")
	}
}

// O_CSI and O_SR are derived, so their derivations need their own
// cases -- otherwise the PRB count is "derived" from two numbers that
// were still written by hand, which is the fault one level up.
func TestCSIReportWidths(t *testing.T) {
	// TS 38.212 Table 6.3.1.1.2-3: the "1 antenna port" column gives RI 0,
	// LI 0, wideband CQI first TB 4, second TB 0, CRI ceil(log2 K); two
	// ports add the single RI bit; more ports need the codebook, and the
	// rank-8 report with the (4,1) codebook pads to its widest rank.
	for _, c := range []struct {
		portsIdx, resources, layers, n1, n2, want int64
		why                                       string
	}{
		{0, 1, 1, 0, 0, 4, "p1, one resource: wideband CQI alone"},
		{0, 2, 1, 0, 0, 5, "CRI needs one bit at two resources"},
		{0, 4, 1, 0, 0, 6, "ceil(log2 4) = 2, not one bit per extra resource"},
		{0, 5, 1, 0, 0, 7, "ceil(log2 5) = 3"},
		{1, 1, 2, 0, 0, 5, "p2 adds the Rank Indicator"},
		{3, 1, 8, 4, 1, 16, "p8, (4,1), ranks 1..8: RI 3 + widest rank 13"},
	} {
		cfg := RRCSetupConfig{CSIRSNrofPorts: c.portsIdx, CSIRSNrofResources: c.resources, DLMaxLayers: c.layers,
			CSICodebookMode: 1, CSICodebookN1: c.n1, CSICodebookN2: c.n2}
		w, err := csiReportWidths(cfg)
		if err != nil || w.total != c.want {
			t.Errorf("csiReportWidths(ports=%d, K=%d, layers=%d) = %d (%v), want %d (%s)",
				c.portsIdx, c.resources, c.layers, w.total, err, c.want, c.why)
		}
	}
	// Eight ports without a Table 5.2.2.2.1-2 codebook are refused.
	if _, err := csiReportWidths(RRCSetupConfig{CSIRSNrofPorts: 3, CSIRSNrofResources: 1, DLMaxLayers: 8, CSICodebookMode: 1}); err == nil {
		t.Errorf("p8 without a codebook configuration derived a width")
	}
}

// TS 38.213 9.2.5.2: "O_SR = 0 if there is no scheduling request bit;
// otherwise, O_SR = log2(K + 1)" -- with the ceiling the extraction
// drops.
func TestSRBits(t *testing.T) {
	for _, c := range []struct{ k, want int64 }{
		{0, 0}, {1, 1}, {2, 2}, {3, 2}, {4, 3}, {7, 3}, {8, 4},
	} {
		if got := srBits(c.k); got != c.want {
			t.Errorf("srBits(%d) = %d, want %d", c.k, got, c.want)
		}
	}
}

// The counts the derivation is fed must be the counts the builder
// emits. Nothing else ties csi_rs_nrof_resources / nrof_sr_configs in
// the configuration to the list each is supposed to describe.
func TestCSIResourceCountMatchesConfig(t *testing.T) {
	c := oracleRRCSetupConfig(t)
	raw, err := buildSetupCellGroup(c)
	if err != nil {
		t.Fatalf("buildSetupCellGroup: %v", err)
	}
	var cg rrcgen.CellGroupConfig
	if err := cg.UnmarshalUPER(raw); err != nil {
		t.Fatalf("UnmarshalUPER: %v", err)
	}
	sp := cg.SpCellConfig
	if sp == nil || sp.SpCellConfigDedicated == nil {
		t.Fatal("no dedicated SpCell config")
	}
	csi := sp.SpCellConfigDedicated.CsiMeasConfig
	if csi == nil || csi.Setup == nil {
		t.Fatal("no CSI-MeasConfig")
	}
	if got := int64(len(csi.Setup.NzpCSIRSResourceToAddModList)); got != c.CSIRSNrofResources {
		t.Errorf("builder emits %d NZP-CSI-RS resources, config says %d",
			got, c.CSIRSNrofResources)
	}
	mac := cg.MacCellGroupConfig
	if mac == nil || mac.SchedulingRequestConfig == nil {
		t.Fatal("no SchedulingRequestConfig")
	}
	if got := int64(len(mac.SchedulingRequestConfig.SchedulingRequestToAddModList)); got != c.NrofSRConfigs {
		t.Errorf("builder emits %d SR configurations, config says %d",
			got, c.NrofSRConfigs)
	}
}
