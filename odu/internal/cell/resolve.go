// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cell

import (
	"fmt"
	"strings"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// Resolve joins every independently-shaped copy of a physical-cell value,
// rejects absent or conflicting inputs, derives the values fixed by 3GPP/SCF,
// and returns the one model downstream projections must consume.
// i64u8 is a configured identifier, or zero when the field is absent.
func i64u8(v *int64) uint8 {
	if v == nil || *v < 0 || *v > 255 {
		return 0
	}
	return uint8(*v)
}

// i64u16 is a configured value as a resource block count, or zero when
// the field is absent.
func i64u16(v *int64) uint16 {
	if v == nil || *v < 0 || *v > 65535 {
		return 0
	}
	return uint16(*v)
}

func Resolve(cfg config.Config) (Params, error) {
	if miss := missingDirect(cfg); len(miss) > 0 {
		return Params{}, fmt.Errorf("cell: missing required configuration: %s", strings.Join(miss, ", "))
	}
	if err := cfg.ValidateRFFrequencyConsistency(); err != nil {
		return Params{}, fmt.Errorf("cell RF consistency: %w", err)
	}
	r, m, s := cfg.Radio, cfg.MIB, cfg.SIB1
	ntnKoff, ntnKmac, ntn := ntnOffsets(cfg)

	if *r.PCI > 1007 {
		return Params{}, fmt.Errorf("radio.pci: %d is outside 0..1007", *r.PCI)
	}
	if *r.FrameDuplexType != 1 {
		return Params{}, fmt.Errorf("radio.frame_duplex_type: %d is unsupported; the resolved TDD model currently requires 1", *r.FrameDuplexType)
	}
	if *r.SCSCommon != 1 {
		return Params{}, fmt.Errorf(
			"radio.scs_common: %d is unsupported; the current L2 slot clock is fixed at 20 slots/frame (30 kHz)",
			*r.SCSCommon)
	}
	if err := equalInt64("radio.scs_common", int64(*r.SCSCommon), "sib1.subcarrier_spacing", s.SubcarrierSpacing); err != nil {
		return Params{}, err
	}
	if err := equalInt64("radio.dl_grid_size", int64(*r.DLGridSize), "sib1.carrier_bandwidth", s.CarrierBandwidth); err != nil {
		return Params{}, err
	}
	// Supported-profile restriction: frame_duplex_type=1 is implemented as one
	// TDD carrier. The DL and UL center-frequency, bandwidth, and grid fields
	// from SCF 222.10 Table 3.3.2.4-3 therefore describe that same carrier. Paired or
	// multi-carrier support needs a wider resolved model; it must not silently
	// feed conflicting values to SIB1 and CONFIG.request.
	if *r.DLFrequencyKHz != *r.ULFrequencyKHz {
		return Params{}, conflict("radio.dl_frequency_khz", *r.DLFrequencyKHz,
			"radio.ul_frequency_khz", *r.ULFrequencyKHz)
	}
	if *r.DLBandwidthMHz != *r.ULBandwidthMHz {
		return Params{}, conflict("radio.dl_bandwidth_mhz", *r.DLBandwidthMHz,
			"radio.ul_bandwidth_mhz", *r.ULBandwidthMHz)
	}
	if *r.DLGridSize != *r.ULGridSize {
		return Params{}, conflict("radio.dl_grid_size", *r.DLGridSize,
			"radio.ul_grid_size", *r.ULGridSize)
	}
	// The dedicated downlink bandwidth part lies inside the carrier
	// (TS 38.331 BWP-Downlink); absent, it is the carrier.
	if sz := i64u16(cfg.RRCDedicated.DLBWPSize); sz != 0 &&
		uint32(i64u16(cfg.RRCDedicated.DLBWPStart))+uint32(sz) > uint32(*r.DLGridSize) {
		return Params{}, fmt.Errorf("cell: the downlink bandwidth part of %d resource blocks from %d does not fit the %d-block carrier",
			sz, i64u16(cfg.RRCDedicated.DLBWPStart), *r.DLGridSize)
	}
	if sz := i64u16(cfg.RRCDedicated.ULBWPSize); sz != 0 &&
		uint32(i64u16(cfg.RRCDedicated.ULBWPStart))+uint32(sz) > uint32(*r.ULGridSize) {
		return Params{}, fmt.Errorf("cell: the uplink bandwidth part of %d resource blocks from %d does not fit the %d-block carrier",
			sz, i64u16(cfg.RRCDedicated.ULBWPStart), *r.ULGridSize)
	}
	// The second uplink part is as wide as the first: a DCI carries the
	// size of the active part (TS 38.213 12).
	var ulBWP2Size uint16
	if cfg.RRCDedicated.ULBWP2Id != nil && *cfg.RRCDedicated.ULBWP2Id != 0 {
		ulBWP2Size = i64u16(cfg.RRCDedicated.ULBWPSize)
		if ulBWP2Size == 0 {
			ulBWP2Size = *r.ULGridSize
		}
		if uint32(i64u16(cfg.RRCDedicated.ULBWP2Start))+uint32(ulBWP2Size) > uint32(*r.ULGridSize) {
			return Params{}, fmt.Errorf("cell: the second uplink bandwidth part of %d resource blocks from %d does not fit the %d-block carrier",
				ulBWP2Size, i64u16(cfg.RRCDedicated.ULBWP2Start), *r.ULGridSize)
		}
	}
	if *r.DLGridSize > 275 || *r.ULGridSize > 275 {
		return Params{}, fmt.Errorf("cell: DL/UL grid sizes %d/%d exceed the NR maximum of 275 resource blocks", *r.DLGridSize, *r.ULGridSize)
	}
	if err := validateSupportedCarrier("downlink", *r.SCSCommon, *r.DLBandwidthMHz, *r.DLGridSize); err != nil {
		return Params{}, err
	}
	if err := validateSupportedCarrier("uplink", *r.SCSCommon, *r.ULBandwidthMHz, *r.ULGridSize); err != nil {
		return Params{}, err
	}
	if err := equalInt64("radio.ssb_offset_point_a", int64(*r.SSBOffsetPointA), "sib1.offset_to_point_a", s.OffsetToPointA); err != nil {
		return Params{}, err
	}
	if *r.SSBOffsetPointA > 2199 {
		return Params{}, fmt.Errorf("radio.ssb_offset_point_a: %d is outside the 38.331 range 0..2199", *r.SSBOffsetPointA)
	}
	if *r.DLK0 > 2199 || *r.ULK0 > 2199 {
		return Params{}, fmt.Errorf("cell: DL/UL k0 values %d/%d are outside 0..2199", *r.DLK0, *r.ULK0)
	}
	if *m.SSBSubcarrierOffset != *r.SSBSubcarrierOff {
		return Params{}, conflict("mib.ssb_subcarrier_offset", *m.SSBSubcarrierOffset, "radio.ssb_subcarrier_offset", *r.SSBSubcarrierOff)
	}
	if *m.SSBSubcarrierOffset > 15 {
		return Params{}, fmt.Errorf("mib.ssb_subcarrier_offset: %d is outside the 38.331 range 0..15", *m.SSBSubcarrierOffset)
	}
	if err := equalInt64("radio.ssb_period", int64(*r.SSBPeriod), "sib1.ssb_periodicity_serving_cell", s.SSBPeriodicity); err != nil {
		return Params{}, err
	}
	if *r.SSBPeriod > 5 {
		return Params{}, fmt.Errorf("radio.ssb_period: %d is outside the 38.331 enum 0..5", *r.SSBPeriod)
	}
	if *r.BetaPSS != 0 && *r.BetaPSS != 1 {
		return Params{}, fmt.Errorf("radio.beta_pss: %d is unsupported; SCF values 0 (0 dB) and 1 (3 dB) are supported", *r.BetaPSS)
	}
	if *s.SSPBCHBlockPower < -60 || *s.SSPBCHBlockPower > 50 {
		return Params{}, fmt.Errorf("sib1.ss_pbch_block_power: %d dBm is outside -60..50", *s.SSPBCHBlockPower)
	}
	if o := *s.NTimingAdvanceOffset; o != 0 && o != 25600 && o != 39936 {
		return Params{}, fmt.Errorf("sib1.n_timing_advance_offset: %d Tc is not one of n0, n25600, n39936 (TS 38.331 n-TimingAdvanceOffset)", o)
	}
	if *s.SSBPositionsInBurst == 0 || *s.SSBPositionsInBurst > 0xff {
		return Params{}, fmt.Errorf("sib1.ssb_positions_in_burst: %#x must be a non-empty inOneGroup bitmap of at most 8 FR1 candidates (TS 38.213 clause 4.1)", *s.SSBPositionsInBurst)
	}
	if err := equalInt64("mib.search_space0", int64(*m.SearchSpace0), "sib1.search_space0", s.SearchSpace0); err != nil {
		return Params{}, err
	}

	if *r.PRACHSequenceLength != 1 {
		return Params{}, fmt.Errorf("radio.prach_sequence_length: %d is unsupported; the current SIB surface exposes only the short L139 root choice", *r.PRACHSequenceLength)
	}
	if *s.RestrictedSetConfig != 0 {
		return Params{}, fmt.Errorf("sib1.restricted_set_config: %d is unsupported; only unrestricted L139 PRACH is resolved", *s.RestrictedSetConfig)
	}
	if *r.PRACHSubCSpacing > 3 {
		return Params{}, fmt.Errorf("radio.prach_subcarrier_spacing: %d is outside the supported short-PRACH range 0..3", *r.PRACHSubCSpacing)
	}
	if *r.PRACHSubCSpacing != *r.SCSCommon {
		return Params{}, conflict("radio.prach_subcarrier_spacing", *r.PRACHSubCSpacing, "radio.scs_common/sib1.msg1_subcarrier_spacing", *r.SCSCommon)
	}
	if err := equalInt64("radio.prach_config_index", int64(*r.PRACHConfigIndex), "sib1.prach_configuration_index", s.PrachConfigurationIndex); err != nil {
		return Params{}, err
	}
	if err := equalInt64("radio.prach_root_sequence_index", int64(*r.PRACHRootSeqIndex), "sib1.prach_root_sequence_index_l139", s.PrachRootSequenceIndexL139); err != nil {
		return Params{}, err
	}
	if *r.PRACHRootSeqIndex > 137 {
		return Params{}, fmt.Errorf("radio.prach_root_sequence_index: %d is outside the L139 range 0..137", *r.PRACHRootSeqIndex)
	}
	if err := validateSupportedPRACHIndex(*r.PRACHConfigIndex); err != nil {
		return Params{}, err
	}
	if err := equalInt64("radio.prach_zero_corr_conf", int64(*r.PRACHZeroCorrConf), "sib1.zero_correlation_zone_config", s.ZeroCorrelationZoneConfig); err != nil {
		return Params{}, err
	}
	if *r.PRACHZeroCorrConf > 15 {
		return Params{}, fmt.Errorf("radio.prach_zero_corr_conf: %d is outside 0..15", *r.PRACHZeroCorrConf)
	}
	if err := equalInt64("radio.msg1_frequency_start", int64(*r.Msg1FrequencyStart), "sib1.msg1_frequency_start", s.Msg1FrequencyStart); err != nil {
		return Params{}, err
	}
	if *r.Msg1FrequencyStart > 274 {
		return Params{}, fmt.Errorf("radio.msg1_frequency_start: %d is outside the 38.331 range 0..274", *r.Msg1FrequencyStart)
	}
	if *s.Msg1FDM != 0 {
		return Params{}, fmt.Errorf(
			"sib1.msg1_fdm: %d is unsupported; the current SCF adapter carries one per-FD-occasion parameter group",
			*s.Msg1FDM)
	}
	if *s.SsbPerRACHOccasion < 0 || *s.SsbPerRACHOccasion > 7 {
		return Params{}, fmt.Errorf("sib1.ssb_per_rach_occasion: %d is outside enum 0..7", *s.SsbPerRACHOccasion)
	}
	if *s.TotalNumberOfRAPreambles != 0 {
		return Params{}, fmt.Errorf("sib1.total_number_of_ra_preambles: %d is unsupported; the active-cell model currently generates all 64 preambles",
			*s.TotalNumberOfRAPreambles)
	}
	// TS 38.211 clause 6.3.2.2.1: n_ID "is given by the higher-layer
	// parameter hoppingId if configured, otherwise n_ID = N_ID^cell".
	// The PHY's hopping identity must therefore be the broadcast
	// hoppingId when SIB1 carries one and the PCI when it does not.
	if s.PucchHoppingID != nil {
		if err := equalInt64("radio.pucch_hopping_id", int64(*r.PUCCHHoppingID), "sib1.pucch_hopping_id", s.PucchHoppingID); err != nil {
			return Params{}, err
		}
	} else if *r.PUCCHHoppingID != *r.PCI {
		return Params{}, conflict("radio.pucch_hopping_id", *r.PUCCHHoppingID,
			"radio.pci (sib1.pucch_hopping_id is not broadcast, TS 38.211 6.3.2.2.1)", *r.PCI)
	}
	if *r.PUCCHHoppingID > 1023 {
		return Params{}, fmt.Errorf("radio.pucch_hopping_id: %d is outside 0..1023", *r.PUCCHHoppingID)
	}

	if err := equalInt64("mib.coreset0_index", int64(*m.Coreset0Index), "sib1.coreset0_index", s.Coreset0Index); err != nil {
		return Params{}, err
	}
	g, coreset0Set40, err := resolveCORESET0(*m.Coreset0Index, *r.SSBSCSKHz, *r.SCSCommon, *s.Band, *r.DLBandwidthMHz)
	if err != nil {
		return Params{}, err
	}
	coreset0Start, err := deriveCORESET0Start(*r.SSBOffsetPointA, *r.SCSCommon, g)
	if err != nil {
		return Params{}, err
	}
	if r.CORESET0BWPStart != nil && *r.CORESET0BWPStart != coreset0Start {
		return Params{}, conflict("radio.coreset0_bwp_start", *r.CORESET0BWPStart,
			"derived 38.213 CORESET#0 start", coreset0Start)
	}
	if r.CORESET0BWPSize != nil && *r.CORESET0BWPSize != g.nRB {
		return Params{}, conflict("radio.coreset0_bwp_size", *r.CORESET0BWPSize, "derived 38.213 CORESET#0 size", g.nRB)
	}
	if uint32(coreset0Start)+uint32(g.nRB) > uint32(*r.DLGridSize) {
		return Params{}, fmt.Errorf("CORESET#0: start %d + derived size %d exceeds DL grid %d", coreset0Start, g.nRB, *r.DLGridSize)
	}

	p1, err := resolveTDDPattern(tddPatternInput{
		name: "sib1.tdd pattern1", periodicity: *s.TDDPeriodicity,
		periodicityV1530: *s.TDDPeriodicityV1530, dlSlots: *s.TDDDLSlots,
		dlSymbols: *s.TDDDLSymbols, ulSlots: *s.TDDULSlots, ulSymbols: *s.TDDULSymbols,
	}, *r.SCSCommon)
	if err != nil {
		return Params{}, err
	}
	var p2 *resolvedPattern
	if *s.TDDPattern2Present {
		x, err := resolveTDDPattern(tddPatternInput{
			name: "sib1.tdd pattern2", periodicity: *s.TDDPattern2Periodicity,
			periodicityV1530: *s.TDDPattern2PeriodicityV1530,
			dlSlots:          *s.TDDPattern2DLSlots, dlSymbols: *s.TDDPattern2DLSymbols,
			ulSlots: *s.TDDPattern2ULSlots, ulSymbols: *s.TDDPattern2ULSymbols,
		}, *r.SCSCommon)
		if err != nil {
			return Params{}, err
		}
		p2 = &x
	}
	tddPeriod, slotDir, slotConfig, err := combineTDD(p1, p2)
	if err != nil {
		return Params{}, err
	}

	if *r.DLBandwidthMHz == 0 || *r.ULBandwidthMHz == 0 || *r.DLGridSize == 0 || *r.ULGridSize == 0 {
		return Params{}, fmt.Errorf("cell: bandwidths and grid sizes must be non-zero")
	}
	if *r.DLFrequencyKHz == 0 || *r.ULFrequencyKHz == 0 {
		return Params{}, fmt.Errorf("cell: DL and UL frequencies must be non-zero")
	}
	// SCF 222.10 Table 3.3.2.4-3 carries the actual PHY antenna counts. The
	// currently qualified scheduler/RRC/OAI-PNF deployment profile is 2x2;
	// this is an implementation support boundary, not a general NR limit.
	if *r.NumTxAnt != 2 || *r.NumRxAnt != 2 {
		return Params{}, fmt.Errorf("cell: radio antenna topology %dx%d is unsupported; the qualified profile is 2x2", *r.NumTxAnt, *r.NumRxAnt)
	}

	numFD := uint8(1 << uint(*s.Msg1FDM))
	numRoots := numRootSequencesL139(*r.PRACHZeroCorrConf)
	unusedRoots, err := unusedRootSequencesL139(*r.PRACHRootSeqIndex, numRoots, numFD)
	if err != nil {
		return Params{}, err
	}

	bitmap := uint8(*s.SSBPositionsInBurst)
	_, fr2 := nrBandsFR2[*s.Band]
	groupPresence := uint8(0)
	if fr2 {
		if s.SSBGroupPresence == nil {
			return Params{}, fmt.Errorf("sib1.ssb_group_presence: needed for an FR2 band (ssb-PositionsInBurst groupPresence, TS 38.331 ServingCellConfigCommonSIB)")
		}
		groupPresence = uint8(*s.SSBGroupPresence)
	}
	occasions, err := resolveBroadcastOccasions(broadcastInput{
		ssbCase: *r.SSBCase, bitmap: bitmap, groupPresence: groupPresence, fr2: fr2, carrierKHz: *r.DLFrequencyKHz,
		paired: *r.FrameDuplexType == 0, ssbSCSKHz: *r.SSBSCSKHz,
		muCommon: *r.SCSCommon, ssbPeriod: *r.SSBPeriod,
		searchSpace0: *m.SearchSpace0, coresetSymbols: g.nSymbols,
		slotDir: slotDir,
	})
	if err != nil {
		return Params{}, err
	}
	p := Params{
		PhysCellID: *r.PCI, SCSCommon: *r.SCSCommon, FrameDuplexType: *r.FrameDuplexType,
		DLBandwidthMHz: *r.DLBandwidthMHz, ULBandwidthMHz: *r.ULBandwidthMHz,
		DLFrequencyKHz: *r.DLFrequencyKHz, ULFrequencyKHz: *r.ULFrequencyKHz,
		DLK0: *r.DLK0, ULK0: *r.ULK0,
		DLGridSize: *r.DLGridSize, ULGridSize: *r.ULGridSize,
		DLBWPStart: i64u16(cfg.RRCDedicated.DLBWPStart), DLBWPSize: i64u16(cfg.RRCDedicated.DLBWPSize),
		ULBWPStart: i64u16(cfg.RRCDedicated.ULBWPStart), ULBWPSize: i64u16(cfg.RRCDedicated.ULBWPSize),
		ULBWP2Start: i64u16(cfg.RRCDedicated.ULBWP2Start), ULBWP2Size: ulBWP2Size,
		ULBWPId: i64u8(cfg.RRCDedicated.ULBWPId), ULBWP2Id: i64u8(cfg.RRCDedicated.ULBWP2Id),
		NumTxAnt: *r.NumTxAnt, NumRxAnt: *r.NumRxAnt,
		SSBOffsetPointA: *r.SSBOffsetPointA, SSBSubcarrierOffset: *m.SSBSubcarrierOffset,
		DMRSTypeAPosition: *m.DMRSTypeAPosition,
		SSBPeriod:         *r.SSBPeriod, BetaPSS: *r.BetaPSS, SSPBCHPower: int32(*s.SSPBCHBlockPower),
		NTAOffset:      *s.NTimingAdvanceOffset,
		NTNKoffsetCell: ntnKoff, NTNKmac: ntnKmac, NTN: ntn,
		SSBMask:             ssbMaskOf(occasions.ssbIndices),
		FR2:                 fr2,
		PRACHSequenceLength: *r.PRACHSequenceLength, PRACHSubCSpacing: *r.PRACHSubCSpacing,
		RestrictedSetConfig: uint8(*s.RestrictedSetConfig), NumPRACHFdOccasions: numFD,
		PRACHConfigIndex: *r.PRACHConfigIndex, PRACHRootSequenceIndex: *r.PRACHRootSeqIndex,
		NumRootSequences: numRoots, UnusedRootSequences: unusedRoots,
		PRACHZeroCorrConf: *r.PRACHZeroCorrConf, SSBPerRACH: uint8(*s.SsbPerRACHOccasion),
		PRACHK1:   uint16(*r.Msg1FrequencyStart),
		TDDPeriod: tddPeriod, SlotsPerPeriod: uint8(len(slotDir)),
		SlotsPerFrame: 10 << *r.SCSCommon, SlotDir: slotDir, SlotConfig: slotConfig,
		SlotDLSymbols:  DLSymbolsPerSlot(slotConfig, len(slotDir)),
		PUCCHHoppingID: *r.PUCCHHoppingID, CORESET0BWPStart: coreset0Start,
		CORESET0BWPSize: g.nRB, CORESET0Index: *m.Coreset0Index, CORESET0Tables40MHz: coreset0Set40,
		CORESET0NumSymbols:   g.nSymbols,
		SSBSCSKHz:            *r.SSBSCSKHz,
		SSBPeriodSlots:       occasions.ssbPeriodSlots,
		SSBIndices:           occasions.ssbIndices,
		SSBSlots:             occasions.ssbSlots,
		SSBFirstSymbols:      occasions.ssbFirstSymbols,
		SIB1PeriodSlots:      occasions.sib1PeriodSlots,
		SIB1Slots:            occasions.sib1Slots,
		SIB1PDCCHFirstSymbol: occasions.sib1FirstSymbols,
	}
	return p, nil
}

type broadcastInput struct {
	ssbCase        string
	bitmap         uint8
	groupPresence  uint8 // FR2: ssb-PositionsInBurst groupPresence
	fr2            bool
	carrierKHz     uint32
	paired         bool
	ssbSCSKHz      uint16
	muCommon       uint8
	ssbPeriod      uint8
	searchSpace0   uint8
	coresetSymbols uint8
	slotDir        []uint8
}

type broadcastOccasions struct {
	ssbPeriodSlots   uint32
	ssbIndices       []uint8
	ssbSlots         []uint16
	ssbFirstSymbols  []uint8
	sib1PeriodSlots  uint32
	sib1Slots        []uint16
	sib1FirstSymbols []uint8
}

// resolveBroadcastOccasions turns the configured SS/PBCH bitmap into
// the slots the cell transmits each block in (TS 38.213 clause 4.1)
// and the slot the block's SIB1 goes out in (clause 13, Table 13-11).
//
// The resolved slot model carries one direction per slot (SCF
// slotConfig), not per symbol, so a candidate is accepted only in a
// full DL slot; a burst reaching into the special slot of the pattern
// is refused rather than placed on symbols the model cannot see. Of
// the two consecutive Type0-PDCCH monitoring slots n0 and n0+1 the
// cell transmits in the first that is a full DL slot. Two blocks whose
// occasions share a slot are refused: the DL_TTI builder carries one
// SI-RNTI PDCCH and PDSCH per slot.
func resolveBroadcastOccasions(in broadcastInput) (broadcastOccasions, error) {
	c, ok := ssbCases[in.ssbCase]
	if !ok {
		return broadcastOccasions{}, fmt.Errorf("radio.ssb_case: %q is not one of the TS 38.213 clause 4.1 FR1 cases A, B, C", in.ssbCase)
	}
	if c.scsKHz != in.ssbSCSKHz {
		return broadcastOccasions{}, conflict("radio.ssb_case", in.ssbCase, "radio.ssb_scs_khz", in.ssbSCSKHz)
	}
	groups, err := ssbGroups(in.ssbCase, in.carrierKHz, in.paired)
	if err != nil {
		return broadcastOccasions{}, err
	}
	lMax := len(groups) * len(c.firstSymbols)
	spf := uint32(10) << in.muCommon
	// ssb-PeriodicityServingCell ENUMERATED {ms5, ms10, ms20, ms40, ms80,
	// ms160}; one millisecond is 2^mu slots.
	periodMS := [...]uint32{5, 10, 20, 40, 80, 160}
	if int(in.ssbPeriod) >= len(periodMS) {
		return broadcastOccasions{}, fmt.Errorf("radio.ssb_period: %d is outside the 38.331 enum 0..5", in.ssbPeriod)
	}
	out := broadcastOccasions{
		ssbPeriodSlots:  periodMS[in.ssbPeriod] << in.muCommon,
		sib1PeriodSlots: 2 * spf,
	}
	direction := func(slot uint32) uint8 {
		return in.slotDir[int(slot)%len(in.slotDir)]
	}
	if len(in.slotDir) == 0 {
		return broadcastOccasions{}, fmt.Errorf("cell: resolved TDD slot map is empty")
	}
	sib1Used := map[uint16]uint8{}
	// The transmitted candidates: ssb-PositionsInBurst inOneGroup (bit 7 =
	// candidate 0) and, in FR2, groupPresence (bit 7 = group 0) - candidate
	// 8 g + k when both bits are set (TS 38.331 ServingCellConfigCommonSIB).
	candidates := 8
	if in.fr2 {
		candidates = 64
	}
	for i := 0; i < candidates; i++ {
		if in.bitmap&(0x80>>uint(i%8)) == 0 {
			continue
		}
		if in.fr2 && in.groupPresence&(0x80>>uint(i/8)) == 0 {
			continue
		}
		if i >= lMax {
			return broadcastOccasions{}, fmt.Errorf(
				"sib1.ssb_positions_in_burst: bit %d is set, but case %s at %d kHz (%s spectrum) has L_max = %d candidates (TS 38.213 clause 4.1)",
				i, in.ssbCase, in.carrierKHz, pairing(in.paired), lMax)
		}
		slot, firstSym := ssbCandidate(c, groups, i, in.muCommon)
		if uint32(slot) >= out.ssbPeriodSlots || direction(uint32(slot)) != SlotDL {
			return broadcastOccasions{}, fmt.Errorf(
				"sib1.ssb_positions_in_burst: SS/PBCH block %d lies in slot %d of the half frame, which is not a full DL slot of the resolved TDD pattern",
				i, slot)
		}
		n0, first, err := type0PDCCHOccasion(in.searchSpace0, in.muCommon, i, in.coresetSymbols, in.fr2)
		if err != nil {
			return broadcastOccasions{}, err
		}
		sib1Slot := uint32(n0)
		if direction(sib1Slot%spf) != SlotDL {
			// n0+1 may be slot 0 of the following frame, which flips
			// the SFN parity: fold it back into the two-frame window.
			sib1Slot = (sib1Slot + 1) % (2 * spf)
			if direction(sib1Slot%spf) != SlotDL {
				return broadcastOccasions{}, fmt.Errorf(
					"mib.search_space0: Type0-PDCCH slots n0=%d and n0+1 of SS/PBCH block %d are not full DL slots of the resolved TDD pattern",
					n0%uint16(spf), i)
			}
		}
		if other, dup := sib1Used[uint16(sib1Slot)]; dup {
			return broadcastOccasions{}, fmt.Errorf(
				"mib.search_space0: SS/PBCH blocks %d and %d share Type0-PDCCH slot %d; the DL_TTI builder carries one SI-RNTI PDCCH and PDSCH per slot",
				other, i, sib1Slot%spf)
		}
		sib1Used[uint16(sib1Slot)] = uint8(i)
		out.ssbIndices = append(out.ssbIndices, uint8(i))
		out.ssbSlots = append(out.ssbSlots, slot)
		out.ssbFirstSymbols = append(out.ssbFirstSymbols, firstSym)
		out.sib1Slots = append(out.sib1Slots, uint16(sib1Slot))
		out.sib1FirstSymbols = append(out.sib1FirstSymbols, first)
	}
	return out, nil
}

// ssbMaskOf: the transmitted SS/PBCH block indices as the two 32-bit words
// the cell parameters carry (bit 31 of word 0 = block 0).
func ssbMaskOf(indices []uint8) [2]uint32 {
	var m [2]uint32
	for _, i := range indices {
		m[i/32] |= 0x80000000 >> (i % 32)
	}
	return m
}

func pairing(paired bool) string {
	if paired {
		return "paired"
	}
	return "unpaired"
}

func missingDirect(cfg config.Config) []string {
	r, m, s := cfg.Radio, cfg.MIB, cfg.SIB1
	var out []string
	req := func(name string, present bool) {
		if !present {
			out = append(out, name)
		}
	}
	req("radio.pci", r.PCI != nil)
	req("radio.scs_common", r.SCSCommon != nil)
	req("radio.frame_duplex_type", r.FrameDuplexType != nil)
	req("radio.dl_bandwidth_mhz", r.DLBandwidthMHz != nil)
	req("radio.ul_bandwidth_mhz", r.ULBandwidthMHz != nil)
	req("radio.dl_frequency_khz", r.DLFrequencyKHz != nil)
	req("radio.ul_frequency_khz", r.ULFrequencyKHz != nil)
	req("radio.dl_k0", r.DLK0 != nil)
	req("radio.ul_k0", r.ULK0 != nil)
	req("radio.dl_grid_size", r.DLGridSize != nil)
	req("radio.ul_grid_size", r.ULGridSize != nil)
	req("radio.num_tx_ant", r.NumTxAnt != nil)
	req("radio.num_rx_ant", r.NumRxAnt != nil)
	req("radio.ssb_offset_point_a", r.SSBOffsetPointA != nil)
	req("radio.ssb_subcarrier_offset", r.SSBSubcarrierOff != nil)
	req("radio.ssb_period", r.SSBPeriod != nil)
	req("radio.beta_pss", r.BetaPSS != nil)
	req("radio.ssb_scs_khz", r.SSBSCSKHz != nil)
	req("radio.ssb_case", r.SSBCase != nil)
	req("radio.prach_sequence_length", r.PRACHSequenceLength != nil)
	req("radio.prach_subcarrier_spacing", r.PRACHSubCSpacing != nil)
	req("radio.prach_config_index", r.PRACHConfigIndex != nil)
	req("radio.prach_root_sequence_index", r.PRACHRootSeqIndex != nil)
	req("radio.prach_zero_corr_conf", r.PRACHZeroCorrConf != nil)
	req("radio.msg1_frequency_start", r.Msg1FrequencyStart != nil)
	req("radio.pucch_hopping_id", r.PUCCHHoppingID != nil)
	req("mib.ssb_subcarrier_offset", m.SSBSubcarrierOffset != nil)
	req("mib.dmrs_type_a_position", m.DMRSTypeAPosition != nil)
	req("mib.coreset0_index", m.Coreset0Index != nil)
	req("mib.search_space0", m.SearchSpace0 != nil)
	req("sib1.offset_to_point_a", s.OffsetToPointA != nil)
	req("sib1.subcarrier_spacing", s.SubcarrierSpacing != nil)
	req("sib1.carrier_bandwidth", s.CarrierBandwidth != nil)
	req("sib1.coreset0_index", s.Coreset0Index != nil)
	req("sib1.freq_band_indicator_nr", s.Band != nil)
	req("sib1.prach_configuration_index", s.PrachConfigurationIndex != nil)
	req("sib1.zero_correlation_zone_config", s.ZeroCorrelationZoneConfig != nil)
	req("sib1.prach_root_sequence_index_l139", s.PrachRootSequenceIndexL139 != nil)
	req("sib1.msg1_fdm", s.Msg1FDM != nil)
	req("sib1.msg1_frequency_start", s.Msg1FrequencyStart != nil)
	req("sib1.restricted_set_config", s.RestrictedSetConfig != nil)
	req("sib1.ssb_per_rach_occasion", s.SsbPerRACHOccasion != nil)
	req("sib1.total_number_of_ra_preambles", s.TotalNumberOfRAPreambles != nil)
	req("sib1.tdd_dl_ul_transmission_periodicity", s.TDDPeriodicity != nil)
	req("sib1.tdd_dl_ul_transmission_periodicity_v1530", s.TDDPeriodicityV1530 != nil)
	req("sib1.tdd_nrof_downlink_slots", s.TDDDLSlots != nil)
	req("sib1.tdd_nrof_downlink_symbols", s.TDDDLSymbols != nil)
	req("sib1.tdd_nrof_uplink_slots", s.TDDULSlots != nil)
	req("sib1.tdd_nrof_uplink_symbols", s.TDDULSymbols != nil)
	req("sib1.tdd_pattern2_present", s.TDDPattern2Present != nil)
	if s.TDDPattern2Present != nil && *s.TDDPattern2Present {
		req("sib1.tdd_pattern2_dl_ul_transmission_periodicity", s.TDDPattern2Periodicity != nil)
		req("sib1.tdd_pattern2_dl_ul_transmission_periodicity_v1530", s.TDDPattern2PeriodicityV1530 != nil)
		req("sib1.tdd_pattern2_nrof_downlink_slots", s.TDDPattern2DLSlots != nil)
		req("sib1.tdd_pattern2_nrof_downlink_symbols", s.TDDPattern2DLSymbols != nil)
		req("sib1.tdd_pattern2_nrof_uplink_slots", s.TDDPattern2ULSlots != nil)
		req("sib1.tdd_pattern2_nrof_uplink_symbols", s.TDDPattern2ULSymbols != nil)
	}
	req("sib1.ssb_periodicity_serving_cell", s.SSBPeriodicity != nil)
	req("sib1.ssb_positions_in_burst", s.SSBPositionsInBurst != nil)
	req("sib1.ss_pbch_block_power", s.SSPBCHBlockPower != nil)
	req("sib1.n_timing_advance_offset", s.NTimingAdvanceOffset != nil)
	return out
}

func conflict(a string, av any, b string, bv any) error {
	return fmt.Errorf("cell configuration conflict: %s=%v, %s=%v", a, av, b, bv)
}

func equalInt64(a string, av int64, b string, bv *int64) error {
	if bv == nil {
		return fmt.Errorf("cell: missing required configuration: %s", b)
	}
	if av != *bv {
		return conflict(a, av, b, *bv)
	}
	return nil
}

// ntnOffsets is cellSpecificKoffset and kmac of SIB19 when the cell schedules
// it (TS 38.331 NTN-Config; an absent field is 0 to the UE); a cell that
// broadcasts no SIB19 is terrestrial and both are 0.
func ntnOffsets(cfg config.Config) (uint16, uint16, bool) {
	if cfg.SIB.OtherSI == nil {
		return 0, 0, false
	}
	for _, e := range *cfg.SIB.OtherSI {
		for _, t := range e.SIBs {
			if t != 19 {
				continue
			}
			var koff, kmac int64
			if cfg.OtherSI.SIB19CellSpecificKoffset != nil {
				koff = *cfg.OtherSI.SIB19CellSpecificKoffset
			}
			if cfg.OtherSI.SIB19Kmac != nil {
				kmac = *cfg.OtherSI.SIB19Kmac
			}
			return uint16(koff), uint16(kmac), true
		}
	}
	return 0, 0, false
}
