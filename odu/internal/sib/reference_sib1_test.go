// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

// TEST-ONLY reference fixture. This is the whole of what is left of the
// operator-owned values that once sat as literals in the production SIB
// builders, plus a dumper that can regenerate reference YAML.
//
// Moving 66 values out of a Go builder into YAML by hand is 66 chances
// to typo a number that nothing would ever check: the cell would come
// up, the encoder would be happy, and the difference would show as a UE
// that cannot find the RACH occasions. So the block is EMITTED from the
// values the builder used to carry, and
// TestDumpedYAMLReproducesTheReferenceSIB1 feeds the emitted YAML back
// through the real path -- yaml.Unmarshal, ConfigFrom, BuildSIB1 -- and
// compares the bytes against the captured reference SIB1. Byte-equal
// means the move changed nothing.
//
// Production sib1.go holds none of them: ConfigFrom reads every value
// from `sib1:` and refuses to build when one is absent. Keeping this in
// a _test.go file makes the boundary enforceable at compile time: the
// running O-DU cannot import or call the reference profile.

import (
	"fmt"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
	"gopkg.in/yaml.v3"
)

func sib1Str(v string) *string     { return &v }
func sib1U32(v uint32) *uint32     { return &v }
func sib1U64(v uint64) *uint64     { return &v }
func sib1Ints(v ...int64) *[]int64 { return &v }
func sib1Bool(v bool) *bool        { return &v }
func sib1RowList(r ...config.TimeDomainAlloc) *[]config.TimeDomainAlloc {
	return &r
}
func sib1PUSCHRowList(r ...config.PUSCHTimeDomainAlloc) *[]config.PUSCHTimeDomainAlloc {
	return &r
}

func sib1Neighbours(n ...config.IntraFreqNeighbour) *[]config.IntraFreqNeighbour {
	return &n
}

func sib1Carriers(c ...config.InterFreqCarrier) *[]config.InterFreqCarrier {
	return &c
}

func sib1EUTRACarriers(c ...config.EUTRACarrier) *[]config.EUTRACarrier { return &c }
func sib1PCIRanges(r ...config.PCIRange) *[]config.PCIRange             { return &r }
func sib1UACSets(v ...config.UACBarringInfoSet) *[]config.UACBarringInfoSet {
	return &v
}
func sib1UACCats(v ...config.UACBarringPerCat) *[]config.UACBarringPerCat { return &v }
func sib1UACPLMNs(v ...config.UACBarringPerPLMN) *[]config.UACBarringPerPLMN {
	return &v
}

// referenceCellSIB1Config is the REFERENCE DEPLOYMENT's cell, expressed
// as the configuration that produces it.
//
// Provenance. Every value below comes from the reference deployment,
// in this order of authority: the vendor configuration files under the
// reference directory (du/gnb_config.xml sib1Params, prachCfg,
// ulBwpCfg; cu/gnb_config.xml cellReselectionInfo) first, and where
// the files state nothing, the SIB1 the same deployment broadcast in
// docs/pcap/edgeq-gnb-attach.pcap (frame 17, the F1AP GNB-DU
// CONFIGURATION UPDATE in which the DU hands its SIB1 to its CU),
// decoded IE by IE with this repository's generated codec. The PRACH
// occasion geometry is the capture's: the file's two PRACH blocks
// disagree with each other (L839 index 9 against L1 index 106) and
// with the broadcast, and the active nFAPI profile resolves the short
// L139 form the capture carries. It is NOT what this code used to carry. The old block was one lab cell,
// captured once and then inherited by every deployment since, and the
// two disagree across most of the file: 273 PRB against 106,
// prach-ConfigurationIndex 85 against 98, zeroCorrelationZoneConfig 14
// against 13, ra-ContentionResolutionTimer sf40 against sf64,
// pucch-ResourceCommon 1 against 0, q-RxLevMin -60 against -65, every
// UE timer ms1000 against a spread of them, and a TDD pattern of
// 3 ms + 2 ms against a single 5 ms one. That two real deployments
// disagree on all of it is the point: not one of these is a constant,
// so not one of them belongs in source code.
//
// Every IE the capture carries is expressed here, the PUSCH k2 ladder
// included: each PUSCH row carries its own k2 and the scheduler selects
// rows from that same list.
func referenceCellSIB1Config() config.SIB1Config {
	return config.SIB1Config{
		MCC:                        sib1Str("001"),
		MNC:                        sib1Str("01"),
		TAC:                        sib1U32(1),
		CellIdentity:               sib1U64(1473), // nRCellIdentity 0000005c10
		CellReservedForOperatorUse: i64(1),        // notReserved
		Ranac:                      i64(1),        // reference file: ranac 1
		QRxLevMin:                  i64(-60),      // -120 dBm
		QQualMin:                   i64(-30),      // reference file: qQualMin -30
		QRxLevMinSUL:               i64(-50),      // reference file: qRxLevMinSul -50

		Band:                 i64(78),
		OffsetToPointA:       i64(0),
		OffsetToCarrier:      i64(0),
		SubcarrierSpacing:    i64(1), // kHz30
		CarrierBandwidth:     i64(273),
		LocationAndBandwidth: i64(1099),

		Coreset0Index:                i64(0),
		SearchSpace0:                 i64(2),
		SIB1SearchSpace:              i64(0), // searchSpaceZero
		OtherSISearchSpace:           i64(1),
		PagingSearchSpace:            i64(0), // capture: pagingSearchSpace 0
		RASearchSpace:                i64(1),
		SearchSpaceAL4Candidates:     i64(2), // n2 at L4, n0 elsewhere
		SearchSpaceMonitoringSymbols: sib1U64(0x2000),
		SearchSpaceMonitoringSlots:   i64(0), // sl1: every slot
		SearchSpaceMonitoringOffset:  i64(0),

		BCCHModificationPeriodCoeff:      i64(0), // n2
		DefaultPagingCycle:               i64(1), // rf64
		PagingNBranch:                    i64(1), // halfT
		PagingFrameOffset:                i64(0),
		PagingNs:                         i64(2), // one
		FirstPDCCHMonitoringOccasionOfPO: sib1Ints(0),

		PDSCHTimeDomainAlloc: sib1RowList(
			// The capture signals k0 = 0 explicitly on every row.
			config.TimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 53, K0: i64(0)},
			config.TimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 67, K0: i64(0)},
			config.TimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 100, K0: i64(0)},
		),
		// The capture carries ten PUSCH rows, all SLIV 27, with a k2
		// LADDER of 3 to 12: one row per slot offset, so a DCI in any DL
		// slot of the pattern can name the row that reaches an UL slot.
		PUSCHTimeDomainAlloc: sib1PUSCHRowList(
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 3},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 4},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 5},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 6},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 7},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 8},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 9},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 10},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 11},
			config.PUSCHTimeDomainAlloc{MappingType: 0, StartSymbolAndLength: 27, K2: 12},
		),

		PrachConfigurationIndex:     i64(85),
		ZeroCorrelationZoneConfig:   i64(14),
		PrachRootSequenceIndexL139:  i64(0),
		PreambleReceivedTargetPower: i64(-90), // reference file: preambleRcvdTgtPwr -90
		RSRPThresholdSSB:            i64(0),
		Msg1FDM:                     i64(0),  // one RO
		Msg1FrequencyStart:          i64(5),  // capture: msg1-FrequencyStart 5
		RestrictedSetConfig:         i64(0),  // unrestrictedSet
		PreambleTransMax:            i64(6),  // n10
		PowerRampingStep:            i64(3),  // dB6, capture
		RAResponseWindow:            i64(5),  // sl20
		RAContentionResolutionTimer: i64(4),  // sf40
		SsbPerRACHOccasion:          i64(3),  // the `one` arm
		CBPreamblesPerSSB:           i64(11), // n48
		TotalNumberOfRAPreambles:    i64(0),  // not signalled

		PMax:                i64(23),
		P0NominalWithGrant:  i64(-84), // reference file: puschPwrCfg p0nominal -84
		PucchP0Nominal:      i64(-90), // reference file: pucchPwrCfg p0nominal -90
		Msg3DeltaPreamble:   i64(0),
		PucchResourceCommon: i64(1),
		PucchGroupHopping:   i64(0), // neither
		// Neither source states hoppingId and the capture omits it: the
		// UE hops on the PCI (TS 38.211 6.3.2.2.1), so it stays nil.
		PucchHoppingID: nil,

		// Access control, reference file uacBarringInfo: access category
		// 5 barred by set 1 (factor p95, time s4, no access identity),
		// both in the common list and explicitly for PLMN 1; AC1
		// selection assistance plmnCommon a. ims-EmergencySupport is
		// stated false, so the IE is absent.
		IMSEmergencySupport: sib1Bool(false),
		UACBarringInfoSets: sib1UACSets(config.UACBarringInfoSet{
			BarringFactor: 15, BarringTime: 0, BarringForAccessIdentity: 0}),
		UACBarringForCommon: sib1UACCats(config.UACBarringPerCat{AccessCategory: 5, BarringInfoSetIndex: 1}),
		UACBarringPerPLMN: sib1UACPLMNs(config.UACBarringPerPLMN{
			PLMNIdentityIndex: 1,
			ExplicitACBarring: []config.UACBarringPerCat{{AccessCategory: 5, BarringInfoSetIndex: 1}},
		}),
		UACAccessCategory1SelectionAssistanceInfo: i64(0),

		T300:               i64(5), // ms1000
		T301:               i64(5), // ms1000
		T310:               i64(5), // ms1000
		N310:               i64(6), // n10
		T311:               i64(0), // ms1000
		N311:               i64(0), // n1
		T319:               i64(5), // ms1000
		TimeAlignmentTimer: i64(7), // infinity

		// 3 ms, signalled as ms0p5 plus the v1530 extension, followed
		// by a 2 ms pattern2. Neither half of that could be expressed
		// before.
		TDDPeriodicity:              i64(0), // ms0p5, superseded by v1530
		TDDPeriodicityV1530:         i64(0), // ms3
		TDDDLSlots:                  i64(3),
		TDDDLSymbols:                i64(10),
		TDDULSlots:                  i64(2),
		TDDULSymbols:                i64(2),
		TDDPattern2Present:          sib1Bool(true),
		TDDPattern2Periodicity:      i64(4),  // ms2
		TDDPattern2PeriodicityV1530: i64(-1), // not signalled
		TDDPattern2DLSlots:          i64(4),
		TDDPattern2DLSymbols:        i64(0),
		TDDPattern2ULSlots:          i64(0),
		TDDPattern2ULSymbols:        i64(0),

		SSBPeriodicity:      i64(2), // ms20
		SSBPositionsInBurst: sib1U64(0x20),
		SSPBCHBlockPower:    i64(-27), // capture: ss-PBCH-BlockPower -27
		// The capture carries no n-TimingAdvanceOffset: the UE's default.
		NTimingAdvanceOffset:          sib1U32(25600),
		NTimingAdvanceOffsetSignalled: sib1Bool(false),

		SIWindowLength: i64(3), // s40
	}
}

// referenceOtherSI is the REFERENCE DEPLOYMENT's other-SI content.
//
// Provenance. SIB2 and SIB3 come from the reference CU configuration
// file (cu/gnb_config.xml cellReselectionInfo: the common mobility
// state parameters, the intra-frequency reselection thresholds, the
// intraFreqNeighCells entry and the intraFreqBlackCells range). SIB4
// and SIB5 come from docs/pcap/edgeq-gnb-attach.pcap (frame 15, the
// F1AP F1 SETUP RESPONSE in which the CU hands the DU its other SI),
// decoded with this repository's generated codec, because the files
// carry no SIB4/SIB5 content: the CU file lists external cells by
// ARFCN and band only. The two carriers of that SIB4 are reproduced as
// captured, band 77 with a 120 kHz SSB spacing for 620250 included.
//
// SIB19 is UNSET and stays unset. Both reference sources are
// terrestrial cells, so there is no ephemeris to migrate, and a
// satellite's position and velocity is not something to invent: a cell
// that schedules SIB19 has to be given one.
func referenceOtherSI() config.OtherSIConfig {
	sib4 := func(arfcn int64, band int64, scs int64, pci int64) config.InterFreqCarrier {
		return config.InterFreqCarrier{
			ARFCN: arfcn, FrequencyBands: []int64{band}, SCS: scs,
			DeriveSSBIndexFromCell: false,
			QRxLevMin:              -70, QRxLevMinSUL: i64(-70), QQualMin: i64(-30), PMax: i64(5),
			TReselection:   0,
			TReselectionSF: &config.SpeedStateScaleFactors{SFMedium: 1, SFHigh: 0}, // oDot5, oDot25
			ThreshXHighP:   20, ThreshXLowP: 7,
			ThreshXQ:                   &config.ThreshXQ{HighQ: 20, LowQ: 0},
			CellReselectionPriority:    i64(7),
			CellReselectionSubPriority: i64(2),  // oDot6
			QOffsetFreq:                i64(15), // dB0
			Neighbours: []config.IntraFreqNeighbour{{
				PhysCellID: pci, QOffsetCell: 15,
				QRxLevMinOffsetCell: i64(1), QRxLevMinOffsetCellSUL: i64(1), QQualMinOffsetCell: i64(1),
			}},
			ExcludedCells: []config.PCIRange{{Start: 18}, {Start: 19}, {Start: 21, Range: i64(0)}, {Start: 25}},
		}
	}
	eutra := func(freq int64, bands []int64, neigh []config.EUTRANeighbour, excl []config.EUTRAPCIRange,
		mbw, prio, sub, thresh, qrx, qqual, pmax, xq int64) config.EUTRACarrier {
		return config.EUTRACarrier{
			CarrierFreq: freq, FrequencyBands: bands, Neighbours: neigh, ExcludedCells: excl,
			AllowedMeasBandwidth: mbw, PresenceAntennaPort1: true,
			CellReselectionPriority: i64(prio), CellReselectionSubPriority: i64(sub),
			ThreshXHigh: thresh, ThreshXLow: thresh,
			QRxLevMin: qrx, QQualMin: qqual, PMaxEUTRA: pmax,
			ThreshXQ: &config.ThreshXQ{HighQ: xq, LowQ: xq},
		}
	}
	return config.OtherSIConfig{
		SIB2QHyst:                   i64(1), // dB1
		SIB2ThreshServingLowP:       i64(5),
		SIB2CellReselectionPriority: i64(7),
		SIB2QRxLevMin:               i64(-22),
		SIB2SIntraSearchP:           i64(20),
		SIB2TReselectionNR:          i64(0),
		SIB2DeriveSSBIndexFromCell:  sib1Bool(true),
		// commonInfo: tEvaluation 60, tHystNormal 60 (s60), nCellChange
		// 5/5, sfMedium/sfHigh -6 (dB-6).
		SIB2SpeedStateReselection: &config.SIB2SpeedStateReselection{
			TEvaluation: 1, THystNormal: 1, NCellChangeMedium: 5, NCellChangeHigh: 5,
			QHystSFMedium: 0, QHystSFHigh: 0,
		},

		// intraFreqNeighCells: PCI 300, offsetCell dB12, rxLevMinOffsetCell
		// 3, rxLevMinOffsetCellSul 6, qualMinOffsetCell 1; intraFreqBlackCells
		// start 300 range 8 (n8).
		SIB3Neighbours: sib1Neighbours(config.IntraFreqNeighbour{
			PhysCellID: 300, QOffsetCell: 24,
			QRxLevMinOffsetCell: i64(3), QRxLevMinOffsetCellSUL: i64(6), QQualMinOffsetCell: i64(1),
		}),
		SIB3ExcludedCells: sib1PCIRanges(config.PCIRange{Start: 300, Range: i64(1)}),

		SIB4Carriers: sib1Carriers(sib4(620250, 77, 3, 204), sib4(637536, 78, 1, 201)),

		SIB5Carriers: sib1EUTRACarriers(
			eutra(38100, []int64{38, 39},
				[]config.EUTRANeighbour{{PhysCellID: 31, QOffsetCell: 15}, {PhysCellID: 152, QOffsetCell: 15}},
				[]config.EUTRAPCIRange{{Start: 15, Range: i64(0)}, {Start: 30}},
				1, 7, 1, 20, -35, -30, 7, 6),
			eutra(41200, []int64{41},
				[]config.EUTRANeighbour{{PhysCellID: 32, QOffsetCell: 17}},
				[]config.EUTRAPCIRange{{Start: 61}, {Start: 63}},
				2, 6, 0, 19, -69, -31, 6, 5),
			eutra(8500, []int64{25},
				[]config.EUTRANeighbour{{PhysCellID: 131, QOffsetCell: 19}},
				[]config.EUTRAPCIRange{{Start: 74}, {Start: 77}},
				3, 5, 2, 18, -69, -32, 5, 4),
		),
		SIB5TReselectionEUTRA:   i64(0),
		SIB5TReselectionEUTRASF: &config.SpeedStateScaleFactors{SFMedium: 1, SFHigh: 1},
	}
}

// sib1DumpRoot is the one-key document the block belongs to, so the
// emitted text is a fragment of the real configuration file and not a
// shape only this function understands.
type sib1DumpRoot struct {
	SIB1 config.SIB1Config `yaml:"sib1"`
}

// dumpSIB1ConfigYAML renders the reference cell as the `sib1:` section
// of the gNB configuration file.
//
// Marshalled from the struct rather than printed from a list of names
// here: the yaml tags are the only statement of what each key is
// called, so a key cannot be emitted under a name the loader does not
// read, and a field added to the struct appears in the dump without
// anyone remembering to add it.
func dumpSIB1ConfigYAML() string {
	b, err := yaml.Marshal(sib1DumpRoot{SIB1: referenceCellSIB1Config()})
	if err != nil {
		// Marshalling a struct of scalar pointers cannot fail; if it
		// did, silently emitting an empty block would ship a gNB that
		// refuses to start with no clue why.
		panic(fmt.Sprintf("sib: marshalling the sib1 block: %v", err))
	}
	return "# SIB1 and RACH-ConfigCommon (TS 38.331): everything the cell\n" +
		"# broadcasts to a UE that has not yet attached. Generated by\n" +
		"# the test-only SIB1 reference fixture;\n" +
		"# every key must be present or the gNB refuses to start. See\n" +
		"# odu/internal/config/config_sib1.go for what each is and\n" +
		"# odu/internal/config/ownership_sib1.go for who owns it.\n" + string(b)
}

// otherSIDumpRoot is the one-key document the other-SI block belongs to.
type otherSIDumpRoot struct {
	OtherSI config.OtherSIConfig `yaml:"other_si"`
}

// dumpOtherSIConfigYAML renders the reference other-SI content as the
// `other_si:` section of the gNB configuration file.
//
// The sib19_* keys come out as `null`, which is the honest rendering:
// the reference has no satellite in it, so there is nothing to write,
// and a deployment that schedules SIB19 is told which keys it owes
// rather than handed an orbit somebody made up.
func dumpOtherSIConfigYAML() string {
	b, err := yaml.Marshal(otherSIDumpRoot{OtherSI: referenceOtherSI()})
	if err != nil {
		panic(fmt.Sprintf("sib: marshalling the other_si block: %v", err))
	}
	return "# Other system information (TS 38.331): the cell-reselection\n" +
		"# content of SIB2/3/4 and the NTN ephemeris of SIB19. Generated\n" +
		"# by the test-only other-SI reference fixture from the deployment's\n" +
		"# cell-reselection configuration. The sib19_* keys are null on\n" +
		"# purpose: no reference value exists for a satellite ephemeris,\n" +
		"# and a cell that schedules SIB19 must state its own.\n" + string(b)
}
