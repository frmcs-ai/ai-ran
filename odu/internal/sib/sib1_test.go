// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package sib

import (
	"bytes"
	"strings"
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"gopkg.in/yaml.v3"
)

// referenceCell is the configuration this test pins, stated here rather
// than reached for through DefaultConfig(): the point of the exercise
// was that the builder must not carry a cell of its own, and a test that
// asks the builder what its cell is cannot notice when it starts
// carrying one again.
func referenceCell(t *testing.T) Config {
	t.Helper()
	cfg, err := ConfigFrom(referenceCellSIB1Config())
	if err != nil {
		t.Fatalf("the reference sib1 block is not a complete cell: %v", err)
	}
	return cfg
}

// refCellSIB1 is the SIB1 this generator produces for the REFERENCE
// DEPLOYMENT's cell.
//
// PROVENANCE, because this constant was regenerated and the reader is
// owed the reason. It used to be refSIB1, a captured PDU from one lab
// cell whose parameters had been sitting inside the builder as
// defaults; reproducing it byte-for-byte proved the encoder correct and
// proved nothing at all about the configuration, because the
// configuration WAS the builder. The cell has now been replaced by a
// real band-78 deployment's -- 273 PRB, prach-ConfigurationIndex 85,
// ra-ContentionResolutionTimer sf40, a 3 ms + 2 ms TDD pattern, every
// UE timer at ms1000, ten PUSCH rows with the k2 ladder 3..12 -- read
// out of gnb_log.pcap, so these bytes are this encoder's rendering of
// somebody else's cell.
//
// That makes the byte comparison a CHANGE DETECTOR, not an oracle, and
// it is not left standing alone: TestReferenceCellMatchesTheCapturedIEs
// below decodes these same bytes and checks each IE against the value
// the capture carries, which is the part an external source can settle.
// And the codec itself still has a genuine oracle in oracle_test.go,
// where the captured PDU is decoded and re-encoded untouched.
var refCellSIB1 = []byte{
	0x64, 0xc3, 0x14, 0xa3, 0x40, 0x61, 0x00, 0x10, 0x08, 0x00, 0x00, 0x08,
	0x08, 0x00, 0x00, 0x02, 0xe0, 0xd2, 0x10, 0x9a, 0x00, 0x00, 0x00, 0x06,
	0x20, 0xc0, 0x89, 0x66, 0xbf, 0x02, 0x37, 0x04, 0x02, 0x00, 0x00, 0x10,
	0x08, 0x00, 0x04, 0x00, 0x69, 0x40, 0x35, 0x80, 0x87, 0x01, 0x90, 0x29,
	0x48, 0x00, 0x04, 0x00, 0x00, 0x62, 0x1a, 0xb8, 0x11, 0x2c, 0xca, 0x8a,
	0xa0, 0x17, 0x9c, 0x1b, 0xae, 0xe0, 0x08, 0x01, 0x27, 0x98, 0x63, 0x71,
	0x06, 0xe2, 0x8d, 0xc6, 0x1b, 0x8e, 0x37, 0x20, 0x6e, 0x48, 0xdc, 0xa1,
	0xb9, 0x63, 0x73, 0x06, 0xcb, 0xb5, 0x44, 0x70, 0xe2, 0x04, 0x98, 0x01,
	0xd0, 0x08, 0x80, 0xc0, 0x30, 0x08, 0x04, 0x00, 0x00, 0x21, 0x5b, 0x70,
	0x17, 0x80, 0x20, 0x08, 0x40, 0x10, 0x0f, 0x00, 0x00,
}

// The generator must produce the reference cell's SIB1 BYTE-FOR-BYTE
// from pure configuration, so that a change to the builder that alters
// what a UE is told cannot pass unnoticed.
func TestBuildSIB1ReproducesReference(t *testing.T) {
	raw, err := BuildSIB1(referenceCell(t))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	want := refCellSIB1
	if !bytes.Equal(raw, want) {
		n := len(raw)
		if len(want) < n {
			n = len(want)
		}
		diff := -1
		for i := 0; i < n; i++ {
			if raw[i] != want[i] {
				diff = i
				break
			}
		}
		t.Fatalf("not byte-exact (len %d vs %d, first diff at byte %d)\n got: %x\nwant: %x",
			len(raw), len(want), diff, raw, want)
	}
}

// Every IE this builder emits must carry the value the CAPTURE carries.
//
// This is the half of the oracle an outside source can settle. The
// numbers on the right come from the wireshark decode of the band-78
// cell's SIB1, not from this repository, so a value that drifts here is
// a value that no longer describes the deployment it was taken from.
func TestReferenceCellMatchesTheCapturedIEs(t *testing.T) {
	var m rrcgen.BCCHDLSCHMessage
	if err := m.UnmarshalUPER(refCellSIB1); err != nil {
		t.Fatalf("decode: %v", err)
	}
	s := m.Message.C1.SystemInformationBlockType1
	scc := s.ServingCellConfigCommon
	dl := scc.DownlinkConfigCommon
	ul := scc.UplinkConfigCommon
	rach := ul.InitialUplinkBWP.RachConfigCommon.Setup
	g := rach.RachConfigGeneric

	for _, c := range []struct {
		name      string
		got, want int64
	}{
		{"q-RxLevMin", int64(s.CellSelectionInfo.QRxLevMin), -60},
		{"q-QualMin", int64(*s.CellSelectionInfo.QQualMin), -30},
		{"q-RxLevMinSUL", int64(*s.CellSelectionInfo.QRxLevMinSUL), -50},
		{"ranac", int64(*s.CellAccessRelatedInfo.PlmnIdentityInfoList[0].Ranac), 1},
		{"carrierBandwidth", dl.FrequencyInfoDL.ScsSpecificCarrierList[0].CarrierBandwidth, 273},
		{"offsetToPointA", dl.FrequencyInfoDL.OffsetToPointA, 0},
		{"locationAndBandwidth", dl.InitialDownlinkBWP.GenericParameters.LocationAndBandwidth, 1099},
		{"controlResourceSetZero", int64(*dl.InitialDownlinkBWP.PdcchConfigCommon.Setup.ControlResourceSetZero), 0},
		{"searchSpaceZero", int64(*dl.InitialDownlinkBWP.PdcchConfigCommon.Setup.SearchSpaceZero), 2},
		{"defaultPagingCycle", int64(dl.PcchConfig.DefaultPagingCycle), 1},
		{"ns", dl.PcchConfig.Ns, 2},
		{"prach-ConfigurationIndex", g.PrachConfigurationIndex, 85},
		{"msg1-FDM", g.Msg1FDM, 0},
		{"msg1-FrequencyStart", g.Msg1FrequencyStart, 5},
		{"zeroCorrelationZoneConfig", g.ZeroCorrelationZoneConfig, 14},
		{"preambleReceivedTargetPower", g.PreambleReceivedTargetPower, -90},
		{"preambleTransMax", g.PreambleTransMax, 6},
		{"powerRampingStep", g.PowerRampingStep, 3},
		{"ra-ResponseWindow", g.RaResponseWindow, 5},
		{"ra-ContentionResolutionTimer", rach.RaContentionResolutionTimer, 4},
		{"cb-PreamblesPerSSB", *rach.SsbPerRACHOccasionAndCBPreamblesPerSSB.One, 11},
		{"prach-RootSequenceIndex l139", *rach.PrachRootSequenceIndex.L139, 0},
		{"rsrp-ThresholdSSB", int64(*rach.RsrpThresholdSSB), 0},
		{"p-Max", int64(*ul.FrequencyInfoUL.PMax), 23},
		{"p0-NominalWithGrant", *ul.InitialUplinkBWP.PuschConfigCommon.Setup.P0NominalWithGrant, -84},
		{"msg3-DeltaPreamble", *ul.InitialUplinkBWP.PuschConfigCommon.Setup.Msg3DeltaPreamble, 0},
		{"pucch-ResourceCommon", *ul.InitialUplinkBWP.PucchConfigCommon.Setup.PucchResourceCommon, 1},
		{"PUCCH p0-nominal", *ul.InitialUplinkBWP.PucchConfigCommon.Setup.P0Nominal, -90},
		{"pagingSearchSpace", int64(*dl.InitialDownlinkBWP.PdcchConfigCommon.Setup.PagingSearchSpace), 0},
		{"PDSCH row 0 k0", *(*dl.InitialDownlinkBWP.PdschConfigCommon.Setup.PdschTimeDomainAllocationList)[0].K0, 0},
		{"uac-BarringInfoSetList[0] factor", s.UacBarringInfo.UacBarringInfoSetList[0].UacBarringFactor, 15},
		{"uac-BarringInfoSetList[0] time", s.UacBarringInfo.UacBarringInfoSetList[0].UacBarringTime, 0},
		{"uac-BarringForCommon[0] category", (*s.UacBarringInfo.UacBarringForCommon)[0].AccessCategory, 5},
		{"uac-BarringPerPLMN-List[0] plmn", (*s.UacBarringInfo.UacBarringPerPLMNList)[0].PlmnIdentityIndex, 1},
		{"uac-AccessCategory1-SelectionAssistanceInfo", int64(*s.UacBarringInfo.UacAccessCategory1SelectionAssistanceInfo.PlmnCommon), 0},
		{"timeAlignmentTimerCommon", int64(ul.TimeAlignmentTimerCommon), 7},
		{"ssb-PeriodicityServingCell", scc.SsbPeriodicityServingCell, 2},
		{"ss-PBCH-BlockPower", scc.SsPBCHBlockPower, -27},
		{"t300", s.UeTimersAndConstants.T300, 5},
		{"t301", s.UeTimersAndConstants.T301, 5},
		{"t310", s.UeTimersAndConstants.T310, 5},
		{"n310", s.UeTimersAndConstants.N310, 6},
		{"t311", s.UeTimersAndConstants.T311, 0},
		{"n311", s.UeTimersAndConstants.N311, 0},
		{"t319", s.UeTimersAndConstants.T319, 5},
		{"pattern1 nrofDownlinkSlots", scc.TddULDLConfigurationCommon.Pattern1.NrofDownlinkSlots, 3},
		{"pattern1 nrofDownlinkSymbols", scc.TddULDLConfigurationCommon.Pattern1.NrofDownlinkSymbols, 10},
		{"pattern1 nrofUplinkSlots", scc.TddULDLConfigurationCommon.Pattern1.NrofUplinkSlots, 2},
		{"pattern1 nrofUplinkSymbols", scc.TddULDLConfigurationCommon.Pattern1.NrofUplinkSymbols, 2},
		{"pattern1 periodicity-v1530", *scc.TddULDLConfigurationCommon.Pattern1.DlULTransmissionPeriodicityV1530, 0},
		{"pattern2 periodicity", scc.TddULDLConfigurationCommon.Pattern2.DlULTransmissionPeriodicity, 4},
		{"pattern2 nrofDownlinkSlots", scc.TddULDLConfigurationCommon.Pattern2.NrofDownlinkSlots, 4},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, the capture says %d", c.name, c.got, c.want)
		}
	}
	// The capture's commonSearchSpaceList holds exactly one entry,
	// searchSpaceId 1, because the cell points SIB1 at searchSpaceZero
	// and everything else at search space 1. This builder derives the
	// list from those ids, so it arrives at the same single entry.
	css := dl.InitialDownlinkBWP.PdcchConfigCommon.Setup.CommonSearchSpaceList
	if len(css) != 1 || int64(css[0].SearchSpaceId) != 1 {
		t.Errorf("commonSearchSpaceList = %d entries, the capture has one (id 1)",
			len(css))
	}
	if scc.SsbPositionsInBurst.InOneGroup.Bytes[0] != 0x20 {
		t.Errorf("ssb-PositionsInBurst inOneGroup = %#x, the capture says 0x20",
			scc.SsbPositionsInBurst.InOneGroup.Bytes[0])
	}
	// The capture omits hoppingId and ims-EmergencySupport.
	if ul.InitialUplinkBWP.PucchConfigCommon.Setup.HoppingId != nil {
		t.Error("hoppingId was signalled; the capture omits it and the UE hops on the PCI")
	}
	if s.ImsEmergencySupport != nil {
		t.Error("ims-EmergencySupport was signalled; the reference file states false")
	}
}

// A SIB1 carrying si-SchedulingInfo for SIB2/3/4 (Rel-15 list) and SIB19
// (v1700 extension) must round-trip with the schedule intact.
func TestBuildSIB1WithOtherSI(t *testing.T) {
	cfg := referenceCell(t)
	var err error
	cfg.OtherSI, err = ResolveOtherSI([]config.SIEntry{
		{SIBs: []int64{2, 3}, PeriodicityRF: 16},
		{SIBs: []int64{4}, PeriodicityRF: 64},
		{SIBs: []int64{19}, PeriodicityRF: 128},
	}, cfg.SIWindowLength, 20)
	if err != nil {
		t.Fatalf("resolve schedule: %v", err)
	}
	raw, err := BuildSIB1(cfg)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var m rrcgen.BCCHDLSCHMessage
	if err := m.UnmarshalUPER(raw); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
	s := m.Message.C1.SystemInformationBlockType1
	if s.SiSchedulingInfo == nil || len(s.SiSchedulingInfo.SchedulingInfoList) != 2 {
		t.Fatalf("Rel-15 si-SchedulingInfo wrong: %+v", s.SiSchedulingInfo)
	}
	if got := s.SiSchedulingInfo.SchedulingInfoList[0].SiPeriodicity; got != 1 {
		t.Fatalf("physical rf16 encoded as si-Periodicity index %d, want 1", got)
	}
	if got := s.SiSchedulingInfo.SchedulingInfoList[1].SiPeriodicity; got != 3 {
		t.Fatalf("physical rf64 encoded as si-Periodicity index %d, want 3", got)
	}
	m0 := s.SiSchedulingInfo.SchedulingInfoList[0].SibMappingInfo
	if len(m0) != 2 || m0[0].Type != 0 || m0[1].Type != 1 { // sibType2, sibType3
		t.Fatalf("SI-1 mapping wrong: %+v", m0)
	}
	if s.NonCriticalExtension == nil ||
		s.NonCriticalExtension.NonCriticalExtension == nil ||
		s.NonCriticalExtension.NonCriticalExtension.NonCriticalExtension == nil {
		t.Fatal("v1700 extension chain missing")
	}
	v17 := s.NonCriticalExtension.NonCriticalExtension.NonCriticalExtension.SiSchedulingInfoV1700
	if v17 == nil || len(v17.SchedulingInfoList2R17) != 1 {
		t.Fatalf("v1700 si scheduling wrong: %+v", v17)
	}
	if got := v17.SchedulingInfoList2R17[0].SiWindowPositionR17; got != 3 {
		t.Fatalf("SIB19 si-WindowPosition-r17 = %d, want 3 after two Rel-15 messages", got)
	}
	if got := v17.SchedulingInfoList2R17[0].SiPeriodicityR17; got != 4 {
		t.Fatalf("physical rf128 encoded as si-Periodicity-r17 index %d, want 4", got)
	}
	st := v17.SchedulingInfoList2R17[0].SibMappingInfoR17[0].SibTypeR17
	if st.Present != rrcgen.SIBTypeInfoV1700SibTypeR17PresentType1R17 || *st.Type1R17 != 4 {
		t.Fatalf("SIB19 type mapping wrong: %+v", st)
	}
	// Re-encode must be stable.
	re, err := m.MarshalUPER()
	if err != nil || !bytes.Equal(re, raw) {
		t.Fatalf("re-encode not byte-stable: err=%v", err)
	}
}

// The SystemInformation carrier with all four other-SI payloads must
// round-trip byte-stable.
func TestBuildSystemInformation(t *testing.T) {
	raw, err := BuildSystemInformation([]SIBContent{
		{SIB2: BuildSIB2(SIB2Config{QHyst: 4, ThreshServLowP: 2, CellReselPrio: 4,
			QRxLevMin: -65, SIntraSearchP: 10, TReselection: 1})},
		{SIB3: BuildSIB3([]config.IntraFreqNeighbour{{PhysCellID: 1, QOffsetCell: 15}, {PhysCellID: 2, QOffsetCell: 15}},
			[]config.PCIRange{{Start: 100, Range: i64(1)}})},
		{SIB4: BuildSIB4([]config.InterFreqCarrier{{ARFCN: 620000, SCS: 1, QRxLevMin: -65,
			DeriveSSBIndexFromCell: true, TReselection: 1, ThreshXHighP: 4, ThreshXLowP: 2}})},
		{SIB5: BuildSIB5([]config.EUTRACarrier{{CarrierFreq: 38100, FrequencyBands: []int64{38},
			AllowedMeasBandwidth: 1, PresenceAntennaPort1: true, ThreshXHigh: 20, ThreshXLow: 20,
			QRxLevMin: -35, QQualMin: -30, PMaxEUTRA: 7}}, 0, nil)},
		{SIB19: BuildSIB19(SIB19Config{EpochSFN: 100, EpochSubframe: 0,
			ValidityDuration: 6, CellSpecificKoffset: 40,
			PX: 3000000, PY: -2500000, PZ: 4600000, VX: 6000, VY: -3000, VZ: 1000})},
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var m rrcgen.BCCHDLSCHMessage
	if err := m.UnmarshalUPER(raw); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
	si := m.Message.C1.SystemInformation
	if si == nil || si.CriticalExtensions.SystemInformation == nil {
		t.Fatal("not a SystemInformation")
	}
	items := si.CriticalExtensions.SystemInformation.SibTypeAndInfo
	if len(items) != 5 {
		t.Fatalf("want 5 SIBs, got %d", len(items))
	}
	if items[3].Sib5 == nil || items[3].Sib5.CarrierFreqListEUTRA == nil ||
		(*items[3].Sib5.CarrierFreqListEUTRA)[0].CarrierFreq != 38100 {
		t.Fatal("SIB5 content lost")
	}
	if items[0].Sib2 == nil || items[0].Sib2.CellReselectionInfoCommon.QHyst != 4 {
		t.Fatal("SIB2 content lost")
	}
	if items[4].Sib19V1700 == nil || items[4].Sib19V1700.NtnConfigR17 == nil ||
		*items[4].Sib19V1700.NtnConfigR17.CellSpecificKoffsetR17 != 40 {
		t.Fatal("SIB19 content lost")
	}
	re, err := m.MarshalUPER()
	if err != nil || !bytes.Equal(re, raw) {
		t.Fatalf("re-encode not byte-stable: err=%v len %d vs %d", err, len(re), len(raw))
	}
}

// The shipped `sib1:` block has to produce the SAME cell. Not "the same
// values by inspection" -- the same BYTES, through the real path: the
// dumper's YAML, parsed by the loader, converted by ConfigFrom, encoded
// by BuildSIB1. That is what makes moving 66 numbers out of the builder
// a refactor rather than a re-provisioning.
func TestDumpedYAMLReproducesTheReferenceSIB1(t *testing.T) {
	var doc struct {
		SIB1 config.SIB1Config `yaml:"sib1"`
	}
	if err := yaml.Unmarshal([]byte(dumpSIB1ConfigYAML()), &doc); err != nil {
		t.Fatalf("the emitted sib1: block does not parse: %v", err)
	}
	if miss := doc.SIB1.Missing(); len(miss) > 0 {
		t.Fatalf("the emitted block does not state %v -- the dumper and "+
			"Missing() disagree about what a complete cell is", miss)
	}
	cfg, err := ConfigFrom(doc.SIB1)
	if err != nil {
		t.Fatalf("ConfigFrom: %v", err)
	}
	raw, err := BuildSIB1(cfg)
	if err != nil {
		t.Fatalf("BuildSIB1: %v", err)
	}
	if !bytes.Equal(raw, refCellSIB1) {
		t.Fatalf("the emitted YAML does not reproduce the reference SIB1\n"+
			" got: %x\nwant: %x", raw, refCellSIB1)
	}
}

// An incomplete file must be named, key by key, not filled in. A gNB
// that supplies its own value for a key the operator did not write is
// indistinguishable, once the cell is radiating, from one the operator
// configured -- which is the fault the pointers exist to remove.
func TestIncompleteSIB1ConfigIsNamedNotFilledIn(t *testing.T) {
	c := referenceCellSIB1Config()
	c.PrachConfigurationIndex = nil
	c.TAC = nil
	miss := c.Missing()
	if len(miss) != 2 {
		t.Fatalf("Missing() = %v, want exactly the two removed keys", miss)
	}
	if _, err := ConfigFrom(c); err == nil {
		t.Fatal("ConfigFrom accepted a block with no prach_configuration_index " +
			"and no tac: the gNB would have come up on values nobody chose")
	} else {
		for _, want := range []string{"sib1.prach_configuration_index", "sib1.tac"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the error does not name %s: %v", want, err)
			}
		}
	}
}

// A Config nobody configured must not encode. Without this, a caller
// that forgets to load the block gets a cell claiming PLMN 000/00 in
// tracking area 0 rather than a failure.
func TestBuildSIB1RefusesAnUnconfiguredCell(t *testing.T) {
	if _, err := BuildSIB1(Config{}); err == nil {
		t.Fatal("BuildSIB1 encoded a zero Config")
	}
}

// commonSearchSpaceList used to be the literal {1, 2, 3} standing beside
// four separately configured search-space ids, so moving one of them
// produced a SIB1 that pointed at a search space the list never defined.
// The list is the ids, so it is derived from them.
func TestCommonSearchSpaceListFollowsTheConfiguredIDs(t *testing.T) {
	cfg := referenceCell(t)
	// The reference cell points other-SI, paging and RA at search space
	// 1 and SIB1 at searchSpaceZero, so one entry is the whole list --
	// which is exactly what the capture carries.
	if got := commonSearchSpaceIDs(cfg); len(got) != 1 || got[0] != 1 {
		t.Fatalf("reference list = %v, want [1]", got)
	}
	// searchSpaceSIB1 is 0 in the reference: id 0 is searchSpaceZero,
	// which CORESET#0 already defines, so it must not be emitted.
	cfg.SIB1SS = 4
	if got := commonSearchSpaceIDs(cfg); len(got) != 2 || got[1] != 4 {
		t.Fatalf("moving searchSpaceSIB1 to 4 gave %v, want it in the list", got)
	}
	cfg = referenceCell(t)
	cfg.PagingSS = 2
	cfg.OtherSISS = 3
	if got := commonSearchSpaceIDs(cfg); len(got) != 3 ||
		got[0] != 1 || got[1] != 2 || got[2] != 3 {
		t.Fatalf("three distinct ids gave %v, want [1 2 3]", got)
	}
}

// The firstPDCCH-MonitoringOccasionOfPO alternative is named for the
// (SCS, N) pairs it serves, so it follows those two values. The builder
// used to pin one arm, which was wrong for every cell that was not
// 30 kHz with N = quarterT.
func TestFirstPOMonitoringArmFollowsSCSAndN(t *testing.T) {
	for _, tc := range []struct {
		scs, n int64
		want   int
	}{
		{0, 0, rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS15KHZoneT},
		{1, 2, rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS120KHZoneTSCS60KHZhalfTSCS30KHZquarterTSCS15KHZoneEighthT},
		{0, 3, rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS120KHZoneTSCS60KHZhalfTSCS30KHZquarterTSCS15KHZoneEighthT},
		{3, 4, rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS480KHZquarterTSCS120KHZoneSixteenthT},
	} {
		got, err := firstPOMonitoring(tc.scs, tc.n, []int64{0})
		if err != nil {
			t.Fatalf("scs=%d n=%d: %v", tc.scs, tc.n, err)
		}
		if got.Present != tc.want {
			t.Errorf("scs=%d n=%d: arm %d, want %d", tc.scs, tc.n, got.Present, tc.want)
		}
	}
	// kHz240 has no alternative at all, and 480 kHz past quarterT is in
	// the v1710 CHOICE this builder does not emit. Both must fail loudly
	// rather than encode some other cell's arm.
	if _, err := firstPOMonitoring(4, 0, []int64{0}); err == nil {
		t.Error("kHz240 was given a monitoring-occasion alternative")
	}
	if _, err := firstPOMonitoring(5, 3, []int64{0}); err == nil {
		t.Error("480 kHz with N = oneEighthT was given a Rel-15 alternative")
	}
}

// The two p0 values are different IEs on different channels. The builder
// fed both from one field, so a deployment could not move the PUSCH
// target without dragging the PUCCH target with it.
func TestPUSCHAndPUCCHP0AreSeparate(t *testing.T) {
	c := referenceCellSIB1Config()
	c.P0NominalWithGrant = i64(-68)
	cfg, err := ConfigFrom(c)
	if err != nil {
		t.Fatalf("ConfigFrom: %v", err)
	}
	raw, err := BuildSIB1(cfg)
	if err != nil {
		t.Fatalf("BuildSIB1: %v", err)
	}
	var m rrcgen.BCCHDLSCHMessage
	if err := m.UnmarshalUPER(raw); err != nil {
		t.Fatalf("round-trip: %v", err)
	}
	ul := m.Message.C1.SystemInformationBlockType1.ServingCellConfigCommon.UplinkConfigCommon
	pusch := ul.InitialUplinkBWP.PuschConfigCommon.Setup
	pucch := ul.InitialUplinkBWP.PucchConfigCommon.Setup
	if pusch.P0NominalWithGrant == nil || *pusch.P0NominalWithGrant != -68 {
		t.Errorf("p0-NominalWithGrant = %v, want -68", pusch.P0NominalWithGrant)
	}
	if pucch.P0Nominal == nil || *pucch.P0Nominal != -90 {
		t.Errorf("PUCCH p0-nominal moved with the PUSCH one: %v, want -90",
			*pucch.P0Nominal)
	}
}

// The shipped `other_si:` block must round-trip the same way the sib1:
// one does: emitted, parsed by the loader, and built by the same
// function bring-up calls.
func TestDumpedOtherSIYAMLRoundTrips(t *testing.T) {
	var doc struct {
		OtherSI config.OtherSIConfig `yaml:"other_si"`
	}
	if err := yaml.Unmarshal([]byte(dumpOtherSIConfigYAML()), &doc); err != nil {
		t.Fatalf("the emitted other_si: block does not parse: %v", err)
	}
	for _, sib := range []int64{2, 3, 4, 5} {
		if miss := doc.OtherSI.MissingFor(sib); len(miss) > 0 {
			t.Errorf("SIB%d cannot be built from the emitted block: %v", sib, miss)
		}
		if _, err := OtherSIContentFor(sib, doc.OtherSI); err != nil {
			t.Errorf("SIB%d: %v", sib, err)
		}
	}
	// SIB19 is the exception, on purpose. Both reference sources are
	// terrestrial, so the ephemeris keys ship unset and a cell that
	// schedules SIB19 is told which keys it owes rather than handed an
	// orbit somebody made up.
	miss := doc.OtherSI.MissingFor(19)
	if len(miss) != 10 {
		t.Fatalf("MissingFor(19) = %v, want all ten ephemeris keys", miss)
	}
	if _, err := OtherSIContentFor(19, doc.OtherSI); err == nil {
		t.Error("SIB19 was built with no ephemeris: the gNB would broadcast " +
			"a satellite position nobody supplied")
	}
	// And what the block DOES state has to be the reference's values,
	// not the ones this code used to carry (q-Hyst dB4, q-RxLevMin -65,
	// cellReselectionPriority 4, ...).
	c := doc.OtherSI
	for _, tc := range []struct {
		name      string
		got, want int64
	}{
		{"sib2_q_hyst", *c.SIB2QHyst, 1},
		{"sib2_thresh_serving_low_p", *c.SIB2ThreshServingLowP, 5},
		{"sib2_cell_reselection_priority", *c.SIB2CellReselectionPriority, 7},
		{"sib2_q_rx_lev_min", *c.SIB2QRxLevMin, -22},
		{"sib2_s_intra_search_p", *c.SIB2SIntraSearchP, 20},
		{"sib2_t_reselection_nr", *c.SIB2TReselectionNR, 0},
		{"sib2 t_evaluation", c.SIB2SpeedStateReselection.TEvaluation, 1},
		{"sib3 neighbour 0 q_offset_cell", (*c.SIB3Neighbours)[0].QOffsetCell, 24},
		{"sib3 excluded 0 start", (*c.SIB3ExcludedCells)[0].Start, 300},
		{"sib4 carrier 0 arfcn", (*c.SIB4Carriers)[0].ARFCN, 620250},
		{"sib4 carrier 1 arfcn", (*c.SIB4Carriers)[1].ARFCN, 637536},
		{"sib4 carrier 0 thresh_x_high_p", (*c.SIB4Carriers)[0].ThreshXHighP, 20},
		{"sib4 carrier 0 thresh_x_low_p", (*c.SIB4Carriers)[0].ThreshXLowP, 7},
		{"sib4 carrier 0 q_rx_lev_min", (*c.SIB4Carriers)[0].QRxLevMin, -70},
		{"sib4 carrier 0 neighbour pci", (*c.SIB4Carriers)[0].Neighbours[0].PhysCellID, 204},
		{"sib5 carrier 0 freq", (*c.SIB5Carriers)[0].CarrierFreq, 38100},
		{"sib5 carrier 2 p_max_eutra", (*c.SIB5Carriers)[2].PMaxEUTRA, 5},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, the reference says %d", tc.name, tc.got, tc.want)
		}
	}
}

// A SIB the deployment did not describe must fail rather than be built
// from a compiled reference profile. SIB19 is the safety-critical case:
// TS 38.331 SIB19-r17 carries NTN ephemeris/position information, so a
// terrestrial reference supplies no valid substitute.
func TestOtherSIRequiresExplicitContent(t *testing.T) {
	reference := referenceOtherSI()
	if _, err := OtherSIContentFor(19, reference); err == nil {
		t.Fatal("SIB19 was built without configured ephemeris values")
	}
	c, err := OtherSIContentFor(2, reference)
	if err != nil {
		t.Fatalf("explicit SIB2 reference configuration was rejected: %v", err)
	}
	if c.SIB2 == nil {
		t.Fatal("explicit SIB2 configuration produced no SIB2")
	}
	if _, err := OtherSIContentFor(6, reference); err == nil {
		t.Fatal("unsupported SIB6 produced an empty successful payload")
	}
}
