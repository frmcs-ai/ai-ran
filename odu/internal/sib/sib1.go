// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"fmt"
	"sort"

	"github.com/makemytechnology/asn1go/pkg/runtime"
	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// TimeDomainAlloc is one row of a PDSCH or PUSCH time-domain resource
// allocation list (TS 38.331): the mapping type and the SLIV, which
// packs the start symbol and the length together.
//
// K2 is the PUSCH row's slot offset (zero on PDSCH rows, which carry
// none). The whole ladder is pushed into the scheduler, which selects a
// row per DCI slot and derives Msg3 timing from the row the RAR grant
// names, so the list broadcast here is the list scheduled from.
type TimeDomainAlloc struct {
	MappingType          int64
	StartSymbolAndLength int64
	K2                   int64
	// K0 is signalled on a PDSCH row only when stated (TS 38.331 "k0
	// INTEGER(0..32) OPTIONAL"); nil omits it, which the UE reads as 0.
	K0 *int64
}

// Config is the cell configuration SIB1 is generated from.
//
// It carries NO values of its own. Every field is filled by ConfigFrom
// out of the deployment's sib1: block (odu/internal/config.SIB1Config):
// the 66 numbers that used to live in DefaultConfig() -- PLMN, tracking
// area, cell identity, every RACH parameter, every UE timer, the TDD
// pattern -- are gone from the builder. A built-in value and a
// configured value cannot be told apart once the cell is on the air,
// which is how a cell comes up "successfully" broadcasting the
// parameters of the reference deployment it was captured from.
type Config struct {
	// fromConfig records that this Config came out of ConfigFrom, so
	// BuildSIB1 can refuse a zero value rather than encode a cell
	// nobody configured. Unexported on purpose: it cannot be set by
	// writing a literal.
	fromConfig bool

	// PLMN + cell identity.
	MCC          [3]uint8
	MNC          []uint8 // 2 or 3 digits
	TAC          uint32  // 24-bit tracking area code
	CellIdentity uint64  // 36-bit NR cell identity

	// Cell selection.
	QRxLevMin int64 // Q-RxLevMin (x2 dBm)
	// OPTIONAL cell-selection IEs: nil is "not signalled".
	QQualMin     *int64 // q-QualMin, dB
	QRxLevMinSUL *int64 // q-RxLevMinSUL, x2 dBm
	// Ranac is PLMN-IdentityInfo ranac, OPTIONAL: nil is "not signalled".
	Ranac *int64
	// TrackingAreaList is PLMN-IdentityInfo trackingAreaList-r17 (a
	// non-terrestrial cell's tracking areas, TS 38.331 6.3.1); empty: the
	// single trackingAreaCode TAC is signalled instead.
	TrackingAreaList []uint32
	// IMSEmergencySupport signals ims-EmergencySupport when true.
	IMSEmergencySupport bool
	// uac-BarringInfo, signalled when UACBarringInfoSets is non-empty.
	UACBarringInfoSets  []config.UACBarringInfoSet
	UACBarringForCommon []config.UACBarringPerCat
	UACBarringPerPLMN   []config.UACBarringPerPLMN
	// plmnCommon arm of uac-AccessCategory1-SelectionAssistanceInfo (0..2), nil omits it.
	UACAccessCategory1SelectionAssistanceInfo *int64

	// Downlink frequency/bandwidth.
	Band             int64 // freqBandIndicatorNR
	OffsetToPointA   int64
	OffsetToCarrier  int64 // SCS-SpecificCarrier offsetToCarrier, in PRBs
	SCS              int64 // subcarrierSpacing enum (1 = 30 kHz)
	CarrierBandwidth int64 // PRBs
	LocationAndBW    int64 // initial BWP locationAndBandwidth (RIV)

	// CORESET#0 / search spaces.
	Coreset0Index  int64
	SearchSpace0   int64
	PagingSS, RaSS int64 // common search-space ids
	OtherSISS      int64
	SIB1SS         int64

	// PRACH / RACH-ConfigCommon. Everything the UE needs to run random
	// access. These must agree with the cell parameters sent to the PHY
	// in CONFIG.request -- see bridge.CheckRACHConfig, which fails the
	// bring-up loudly rather than letting the two drift.
	PrachConfigIndex    int64
	ZeroCorrZoneConfig  int64
	PreambleRxTargetPwr int64
	RsrpThresholdSSB    int64
	PrachRootSeqL139    int64
	Msg1FDM             int64 // msg1-FDM: frequency-multiplexed ROs (0=one)
	Msg1FrequencyStart  int64 // msg1-FrequencyStart, RBs from the BWP edge
	RestrictedSetConfig int64 // 0 = unrestrictedSet
	PreambleTransMax    int64 // enum: 6 = n10
	PowerRampingStep    int64 // enum: 1 = dB2
	RaResponseWindow    int64 // enum: 5 = sl20
	RaContResolTimer    int64 // enum: 7 = sf64
	// msg3-transformPrecoder: enabled (true) or absent (TS 38.331); the
	// scheduler's ul_transform_precoding is its source.
	Msg3TransformPrecoder bool
	// ssb-perRACH-OccasionAndCB-PreamblesPerSSB. SsbPerRachOcc selects
	// the CHOICE branch, in TS 38.331 declaration order:
	//
	//   0 oneEighth  1 oneFourth  2 oneHalf  3 one
	//   4 two        5 four       6 eight    7 sixteen
	//
	// It is NOT zero-based on "one" — 0 is oneEighth, so a cell meaning
	// one SSB per RACH occasion has to say 3.
	SsbPerRachOcc int64
	// CbPreamblesPerSSB is the value inside the selected arm: for
	// branches 0..3 the ENUMERATED {n4, n8, ..., n64} index (0..15),
	// for branch 4 (two) the shorter ENUMERATED {n4, ..., n32} (0..7),
	// and for branches 5/6/7 the INTEGER (1..16) / (1..8) / (1..4)
	// value itself.
	CbPreamblesPerSSB int64
	// totalNumberOfRA-Preambles: contention-based preambles available,
	// 1..63 (absent means all 64). Signalling it is what lets any of
	// them be reserved for contention-free use later.
	TotalNumberOfRAPreambles int64

	// pucch-ResourceCommon selects the row of TS 38.213 Table 9.2.1-1
	// that the UE transmits on and the scheduler listens on. ONE value
	// with two consumers: it is pushed into the scheduler through the
	// radio-config channel so the two cannot be set independently.
	PucchResourceCommon int64

	// UE-TimersAndConstants (38.331). The UE runs these; the gNB only
	// broadcasts them, so there is no second copy to disagree with --
	// but a deployment still has to be able to set them.
	T310, N310, T311, N311, T319 int64
	// TimeAlignmentTimer (38.331): how long a UE keeps its uplink
	// alignment without a fresh TA command.
	TimeAlignmentTimer int64
	// PCCH-Config (38.331): the paging cycle, the N / PF_offset CHOICE,
	// the Ns split, and the first monitoring occasion of each PO.
	DefaultPagingCycle int64
	// PagingNBranch is the nAndPagingFrameOffset CHOICE branch in
	// declaration order: 0 oneT, 1 halfT, 2 quarterT, 3 oneEighthT,
	// 4 oneSixteenthT.
	PagingNBranch     int64
	PagingFrameOffset int64
	PagingNs          int64
	FirstPOMonitoring []int64

	// PDCCH common search space: candidates at aggregation level 4.
	// The scheduler's PDCCH allocator picks from these candidates, so a
	// UE told a different count monitors a different set.
	SearchSpaceAL4Candidates int64
	// SearchSpaceMonitoringSymbols is monitoringSymbolsWithinSlot as a
	// 14-bit bitmap whose most significant bit is symbol 0.
	SearchSpaceMonitoringSymbols uint64
	// monitoringSlotPeriodicityAndOffset: the CHOICE branch (0 = sl1)
	// and the offset inside it.
	SearchSpaceMonitoringSlots  int64
	SearchSpaceMonitoringOffset int64
	// CellAccessRelatedInfo (38.331).
	CellReservedForOperatorUse int64
	// BCCH-Config (38.331) modificationPeriodCoeff.
	BCCHModificationPeriodCoeff int64
	// PUCCH-ConfigCommon (38.331) pucch-GroupHopping. The PHY derives
	// the PUCCH base sequence from this; the UE is told it here.
	PucchGroupHopping int64
	// ssb-PeriodicityServingCell (38.331). SAME enumeration as the
	// nFAPI SSB_PERIOD TLV, and fed from the SAME ssb_period: the PHY
	// and the UE cannot be told different periods.
	SSBPeriodicity int64
	// SSBPositionsInBurst is the inOneGroup 8-bit bitmap whose most
	// significant bit is SSB #0.
	SSBPositionsInBurst uint64
	// SSBGroupPresence is the FR2 groupPresence bitmap (nil in FR1).
	SSBGroupPresence *uint64
	// UE-TimersAndConstants (38.331), with T310/T311 above.
	T300, T301 int64
	// PDSCH and PUSCH time-domain resource allocation lists (38.331).
	// The scheduler allocates from the same rows: RadioResourcesToUEConfig
	// pushes every PUSCH row's k2 across the seam and
	// bridge.CheckRadioConfig compares them back.
	PDSCHTimeDomainAlloc []TimeDomainAlloc
	PUSCHTimeDomainAlloc []TimeDomainAlloc
	// TDD-UL-DL-ConfigCommon periodicity, as the RRC enum. The PHY gets
	// the same value in CONFIG.request. TddPeriodicityV1530 is the
	// Rel-15 extension {ms3, ms4}, or -1 when it is not signalled; when
	// it IS signalled the UE ignores TddPeriodicity, which is why a
	// 3 ms pattern reads as ms0p5 in a decode.
	TddPeriodicity      int64
	TddPeriodicityV1530 int64

	// Uplink power/PUCCH. P0Nominal and PucchP0Nominal are two
	// DIFFERENT IEs -- PUSCH-ConfigCommon p0-NominalWithGrant and
	// PUCCH-ConfigCommon p0-nominal -- on two different channels. The
	// builder used to feed both from one field, so a deployment could
	// not move the PUSCH target without dragging the PUCCH target with
	// it.
	PMax int64
	// PucchHoppingID is pucch-ConfigCommon hoppingId; nil omits the
	// OPTIONAL IE and the UE hops on the PCI (TS 38.211 6.3.2.2.1).
	PucchHoppingID *int64
	P0Nominal      int64
	PucchP0Nominal int64
	Msg3DeltaPre   int64

	// TDD pattern.
	DlSlots, DlSyms int64
	UlSlots, UlSyms int64
	// TDD pattern2. OPTIONAL in TS 38.331: a cell whose DL/UL split
	// does not divide evenly into one periodicity states a second one,
	// and the two tile the frame together.
	Pattern2Present          bool
	Pattern2Periodicity      int64
	Pattern2PeriodicityV1530 int64
	Pattern2DlSlots          int64
	Pattern2DlSyms           int64
	Pattern2UlSlots          int64
	Pattern2UlSyms           int64

	// SSB.
	SsPBCHBlockPower int64
	// NTimingAdvanceOffset is the n-TimingAdvanceOffset ENUMERATED index
	// (n0, n25600, n39936) of the configured N_TA,offset.
	NTimingAdvanceOffset          int64
	NTimingAdvanceOffsetSignalled bool

	// si-WindowLength (38.331), as the ENUMERATED index.
	SIWindowLength int64

	// Scheduling of other SI (empty = no si-SchedulingInfo: SIB1-only).
	// Each entry is one SI message: the SIBs it carries + periodicity.
	OtherSI []SchedInfo
}

// SchedInfo is the single resolved description shared by the SIB1 encoder
// and the DU-C broadcast scheduler. Periodicity, window length, and cell
// geometry stay in physical units; only the SIB1 codec converts periodicity
// to its ASN.1 ENUMERATED index.
type SchedInfo struct {
	SIBs              []int64
	PeriodicityRF     uint16
	WindowPosition    uint16
	WindowLengthSlots uint16
	SlotsPerFrame     uint16
	// ValueTags (one per SIB, or none) and AreaScope are the
	// SIB-TypeInfo valueTag and areaScope the schedule states.
	ValueTags []int64
	AreaScope bool
}

// ConfigFrom turns the deployment's sib1: block into the builder's
// Config, or reports every key the block does not state.
//
// This is the function bring-up calls. The error names the missing
// keys, so a gNB started with an incomplete file stops and says which
// lines are absent instead of quietly supplying values of its own.
func ConfigFrom(c config.SIB1Config) (Config, error) {
	if miss := c.Missing(); len(miss) > 0 {
		return Config{}, fmt.Errorf(
			"sib1: the cell configuration is incomplete; the file states no %v",
			miss)
	}
	mcc, err := config.Digits(*c.MCC, 3, 3)
	if err != nil {
		return Config{}, fmt.Errorf("sib1.mcc: %w", err)
	}
	mnc, err := config.Digits(*c.MNC, 2, 3)
	if err != nil {
		return Config{}, fmt.Errorf("sib1.mnc: %w", err)
	}
	out := Config{fromConfig: true}
	out.MCC = [3]uint8{mcc[0], mcc[1], mcc[2]}
	out.MNC = mnc
	out.TAC = *c.TAC
	out.CellIdentity = *c.CellIdentity
	out.CellReservedForOperatorUse = *c.CellReservedForOperatorUse
	out.QRxLevMin = *c.QRxLevMin
	out.QQualMin = c.QQualMin
	out.QRxLevMinSUL = c.QRxLevMinSUL
	out.Ranac = c.Ranac
	if c.TrackingAreaList != nil {
		out.TrackingAreaList = append([]uint32(nil), (*c.TrackingAreaList)...)
	}
	out.IMSEmergencySupport = *c.IMSEmergencySupport
	out.UACBarringInfoSets = append([]config.UACBarringInfoSet(nil), (*c.UACBarringInfoSets)...)
	out.UACBarringForCommon = append([]config.UACBarringPerCat(nil), (*c.UACBarringForCommon)...)
	out.UACBarringPerPLMN = append([]config.UACBarringPerPLMN(nil), (*c.UACBarringPerPLMN)...)
	out.UACAccessCategory1SelectionAssistanceInfo = c.UACAccessCategory1SelectionAssistanceInfo
	if err := validateUAC(out); err != nil {
		return Config{}, err
	}

	out.Band = *c.Band
	out.OffsetToPointA = *c.OffsetToPointA
	out.OffsetToCarrier = *c.OffsetToCarrier
	out.SCS = *c.SubcarrierSpacing
	out.CarrierBandwidth = *c.CarrierBandwidth
	out.LocationAndBW = *c.LocationAndBandwidth

	out.Coreset0Index = *c.Coreset0Index
	out.SearchSpace0 = *c.SearchSpace0
	out.SIB1SS = *c.SIB1SearchSpace
	out.OtherSISS = *c.OtherSISearchSpace
	out.PagingSS = *c.PagingSearchSpace
	out.RaSS = *c.RASearchSpace
	out.SearchSpaceAL4Candidates = *c.SearchSpaceAL4Candidates
	out.SearchSpaceMonitoringSymbols = *c.SearchSpaceMonitoringSymbols
	out.SearchSpaceMonitoringSlots = *c.SearchSpaceMonitoringSlots
	out.SearchSpaceMonitoringOffset = *c.SearchSpaceMonitoringOffset

	out.BCCHModificationPeriodCoeff = *c.BCCHModificationPeriodCoeff
	out.DefaultPagingCycle = *c.DefaultPagingCycle
	out.PagingNBranch = *c.PagingNBranch
	out.PagingFrameOffset = *c.PagingFrameOffset
	out.PagingNs = *c.PagingNs
	out.FirstPOMonitoring = append([]int64(nil),
		(*c.FirstPDCCHMonitoringOccasionOfPO)...)

	out.PDSCHTimeDomainAlloc = sib1Rows(*c.PDSCHTimeDomainAlloc)
	pusch, err := sib1PUSCHRows(*c.PUSCHTimeDomainAlloc)
	if err != nil {
		return Config{}, err
	}
	out.PUSCHTimeDomainAlloc = pusch

	out.PrachConfigIndex = *c.PrachConfigurationIndex
	out.ZeroCorrZoneConfig = *c.ZeroCorrelationZoneConfig
	out.PrachRootSeqL139 = *c.PrachRootSequenceIndexL139
	out.PreambleRxTargetPwr = *c.PreambleReceivedTargetPower
	out.RsrpThresholdSSB = *c.RSRPThresholdSSB
	out.Msg1FDM = *c.Msg1FDM
	out.Msg1FrequencyStart = *c.Msg1FrequencyStart
	out.RestrictedSetConfig = *c.RestrictedSetConfig
	out.PreambleTransMax = *c.PreambleTransMax
	out.PowerRampingStep = *c.PowerRampingStep
	out.RaResponseWindow = *c.RAResponseWindow
	out.RaContResolTimer = *c.RAContentionResolutionTimer
	out.SsbPerRachOcc = *c.SsbPerRACHOccasion
	out.CbPreamblesPerSSB = *c.CBPreamblesPerSSB
	out.TotalNumberOfRAPreambles = *c.TotalNumberOfRAPreambles

	out.PMax = *c.PMax
	out.P0Nominal = *c.P0NominalWithGrant
	out.PucchP0Nominal = *c.PucchP0Nominal
	out.Msg3DeltaPre = *c.Msg3DeltaPreamble
	out.PucchResourceCommon = *c.PucchResourceCommon
	out.PucchGroupHopping = *c.PucchGroupHopping
	out.PucchHoppingID = c.PucchHoppingID

	out.T300 = *c.T300
	out.T301 = *c.T301
	out.T310 = *c.T310
	out.N310 = *c.N310
	out.T311 = *c.T311
	out.N311 = *c.N311
	out.T319 = *c.T319
	out.TimeAlignmentTimer = *c.TimeAlignmentTimer

	out.TddPeriodicity = *c.TDDPeriodicity
	out.TddPeriodicityV1530 = *c.TDDPeriodicityV1530
	out.DlSlots = *c.TDDDLSlots
	out.DlSyms = *c.TDDDLSymbols
	out.UlSlots = *c.TDDULSlots
	out.UlSyms = *c.TDDULSymbols
	out.Pattern2Present = *c.TDDPattern2Present
	out.Pattern2Periodicity = *c.TDDPattern2Periodicity
	out.Pattern2PeriodicityV1530 = *c.TDDPattern2PeriodicityV1530
	out.Pattern2DlSlots = *c.TDDPattern2DLSlots
	out.Pattern2DlSyms = *c.TDDPattern2DLSymbols
	out.Pattern2UlSlots = *c.TDDPattern2ULSlots
	out.Pattern2UlSyms = *c.TDDPattern2ULSymbols

	out.SSBPeriodicity = *c.SSBPeriodicity
	out.SSBPositionsInBurst = *c.SSBPositionsInBurst
	out.SSBGroupPresence = c.SSBGroupPresence
	out.SsPBCHBlockPower = *c.SSPBCHBlockPower
	switch *c.NTimingAdvanceOffset {
	case 0:
		out.NTimingAdvanceOffset = 0
	case 25600:
		out.NTimingAdvanceOffset = 1
	case 39936:
		out.NTimingAdvanceOffset = 2
	default:
		return out, fmt.Errorf("sib1.n_timing_advance_offset: %d Tc is not one of n0, n25600, n39936 (TS 38.331)", *c.NTimingAdvanceOffset)
	}
	out.NTimingAdvanceOffsetSignalled = *c.NTimingAdvanceOffsetSignalled

	out.SIWindowLength = *c.SIWindowLength
	return out, nil
}

// sib1Rows converts the configuration's PDSCH time-domain allocation
// rows.
func sib1Rows(in []config.TimeDomainAlloc) []TimeDomainAlloc {
	out := make([]TimeDomainAlloc, 0, len(in))
	for _, r := range in {
		out = append(out, TimeDomainAlloc{
			MappingType:          r.MappingType,
			StartSymbolAndLength: r.StartSymbolAndLength,
			K0:                   r.K0,
		})
	}
	return out
}

// validateUAC checks the uac-BarringInfo references the file states
// against the TS 38.331 ranges: set indexes are 1-based positions in
// uac-BarringInfoSetList (at most 8 sets), access categories are 1..63,
// and a per-PLMN entry names a PLMN of plmn-IdentityInfoList (this cell
// broadcasts one).
func validateUAC(c Config) error {
	if len(c.UACBarringInfoSets) > 8 {
		return fmt.Errorf("sib1.uac_barring_info_sets: %d sets; TS 38.331 allows at most 8", len(c.UACBarringInfoSets))
	}
	for i, set := range c.UACBarringInfoSets {
		if set.BarringFactor < 0 || set.BarringFactor > 15 || set.BarringTime < 0 || set.BarringTime > 7 ||
			set.BarringForAccessIdentity > 0x7f {
			return fmt.Errorf("sib1.uac_barring_info_sets[%d]: factor %d, time %d, identities %#x outside the 38.331 ranges 0..15, 0..7 and 7 bits",
				i, set.BarringFactor, set.BarringTime, set.BarringForAccessIdentity)
		}
	}
	check := func(name string, cats []config.UACBarringPerCat) error {
		if len(cats) > 63 {
			return fmt.Errorf("%s: %d entries; TS 38.331 allows at most 63", name, len(cats))
		}
		for i, cat := range cats {
			if cat.AccessCategory < 1 || cat.AccessCategory > 63 {
				return fmt.Errorf("%s[%d]: access category %d is outside 1..63", name, i, cat.AccessCategory)
			}
			if cat.BarringInfoSetIndex < 1 || int(cat.BarringInfoSetIndex) > len(c.UACBarringInfoSets) {
				return fmt.Errorf("%s[%d]: barring_info_set_index %d names no configured set (1..%d)",
					name, i, cat.BarringInfoSetIndex, len(c.UACBarringInfoSets))
			}
		}
		return nil
	}
	if err := check("sib1.uac_barring_for_common", c.UACBarringForCommon); err != nil {
		return err
	}
	for i, per := range c.UACBarringPerPLMN {
		if per.PLMNIdentityIndex != 1 {
			return fmt.Errorf("sib1.uac_barring_per_plmn[%d]: plmn_identity_index %d; this cell broadcasts one PLMN-IdentityInfo (index 1)",
				i, per.PLMNIdentityIndex)
		}
		if err := check(fmt.Sprintf("sib1.uac_barring_per_plmn[%d].explicit_ac_barring", i), per.ExplicitACBarring); err != nil {
			return err
		}
	}
	if len(c.UACBarringInfoSets) == 0 &&
		(len(c.UACBarringForCommon) > 0 || len(c.UACBarringPerPLMN) > 0 || c.UACAccessCategory1SelectionAssistanceInfo != nil) {
		return fmt.Errorf("sib1.uac_barring_info_sets is empty, so no uac-BarringInfo is broadcast, but per-category or assistance entries are stated")
	}
	if v := c.UACAccessCategory1SelectionAssistanceInfo; v != nil && (*v < 0 || *v > 2) {
		return fmt.Errorf("sib1.uac_access_category1_selection_assistance_info: %d is outside the 38.331 enum a, b, c (0..2)", *v)
	}
	return nil
}

// sib1PUSCHRows converts the configuration's PUSCH time-domain
// allocation rows. TS 38.331 PUSCH-TimeDomainResourceAllocation carries
// k2 INTEGER (0..32); the datastore states it on every row (the ASN.1
// "absent" reading is a numerology-dependent value this cell does not
// model).
func sib1PUSCHRows(in []config.PUSCHTimeDomainAlloc) ([]TimeDomainAlloc, error) {
	out := make([]TimeDomainAlloc, 0, len(in))
	for i, r := range in {
		if r.K2 < 0 || r.K2 > 32 {
			return nil, fmt.Errorf("sib1.pusch_time_domain_allocations[%d]: k2 %d is outside the 38.331 range 0..32", i, r.K2)
		}
		out = append(out, TimeDomainAlloc{
			MappingType:          r.MappingType,
			StartSymbolAndLength: r.StartSymbolAndLength,
			K2:                   r.K2,
		})
	}
	return out, nil
}

func i64(v int64) *int64 { return &v }

// bitString packs the low `n` bits of v MSB-first into a BitString.
func bitString(v uint64, n uint64) runtime.BitString {
	nb := (n + 7) / 8
	b := make([]byte, nb)
	// left-align: bit (n-1) of v goes to the MSB of b[0].
	v <<= (nb*8 - n)
	for i := range b {
		b[i] = byte(v >> ((nb - 1 - uint64(i)) * 8))
	}
	return runtime.BitString{Bytes: b, BitLength: n}
}

// commonSearchSpaceIDs is the commonSearchSpaceList the cell has to
// broadcast, derived from the search-space ids it already names.
//
// It used to be the literal list {1, 2, 3} standing beside four
// separately configured ids, so a deployment that moved
// pagingSearchSpace to 5 got a SIB1 pointing at a search space the list
// never defined: an unusable cell, from configuration that looked
// valid. One fact, written once.
//
// TS 38.331, PDCCH-ConfigCommon: "commonSearchSpaceList ... A list of
// additional common search spaces. If the network configures this
// field, it uses the SearchSpaceIds other than 0." Id 0 is
// searchSpaceZero, which CORESET#0 already defines, so it is excluded
// rather than emitted.
func commonSearchSpaceIDs(cfg Config) []int64 {
	seen := map[int64]bool{}
	var out []int64
	for _, id := range []int64{cfg.SIB1SS, cfg.OtherSISS, cfg.PagingSS, cfg.RaSS} {
		if id == 0 || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// commonSearchSpace builds a dedicated Type-common search space from
// the rrc_dedicated monitoring occasion. TS 38.331 SearchSpace makes
// both the 14-symbol bitmap and the slot-period CHOICE network inputs.
func commonSearchSpace(id, al4Candidates int64, symbols uint64,
	slotBranch, slotOffset int64) (rrcgen.SearchSpace, error) {
	return searchSpaceOn(id, al4Candidates, symbols, slotBranch, slotOffset)
}

// sib1SearchSpace builds one of SIB1's common search spaces on
// CORESET#0, with the monitoring occasions and candidate count the cell
// was configured with, for DCI format 0_0/1_0 (TS 38.213 §10.1).
//
// The CORESET id is NOT configurable. This SIB1 carries no
// commonControlResourceSet, so CORESET#0 is the only control resource
// set a common search space here can name, and TS 38.331 fixes what
// names it: "Value 0 identifies the common CORESET#0 configured in MIB
// and in ServingCellConfigCommon."
func sib1SearchSpace(id int64, cfg Config) (rrcgen.SearchSpace, error) {
	return searchSpaceOn(id, cfg.SearchSpaceAL4Candidates,
		cfg.SearchSpaceMonitoringSymbols, cfg.SearchSpaceMonitoringSlots,
		cfg.SearchSpaceMonitoringOffset)
}

// searchSpaceOn is the shape both callers share: a Type-common search
// space on CORESET#0 monitoring the named symbols on the named slots.
func searchSpaceOn(id, al4Candidates int64, symbols uint64, slotBranch, slotOffset int64) (rrcgen.SearchSpace, error) {
	if al4Candidates < 0 || al4Candidates > 7 {
		return rrcgen.SearchSpace{}, fmt.Errorf("searchspace aggregationLevel4 candidate index %d is outside TS 38.331 range 0..7", al4Candidates)
	}
	if symbols > (uint64(1)<<14)-1 {
		return rrcgen.SearchSpace{}, fmt.Errorf("searchspace monitoringSymbolsWithinSlot %#x exceeds the TS 38.331 14-bit field", symbols)
	}
	// TS 38.331, SearchSpace controlResourceSetId: "Value 0 identifies
	// the common CORESET#0 configured in MIB and in
	// ServingCellConfigCommon."
	cs0 := rrcgen.ControlResourceSetId(0)
	slots, err := monitoringSlots(slotBranch, slotOffset)
	if err != nil {
		return rrcgen.SearchSpace{}, err
	}
	ss := rrcgen.SearchSpace{
		SearchSpaceId:                      rrcgen.SearchSpaceId(id),
		ControlResourceSetId:               &cs0,
		MonitoringSlotPeriodicityAndOffset: slots,
	}
	// TS 38.331 declares monitoringSymbolsWithinSlot "BIT STRING (SIZE
	// (14))" and says "The most significant (left) bit represents the
	// first OFDM in a slot": the width is the ASN.1 definition's, the
	// bitmap is the deployment's.
	sym := bitString(symbols, 14)
	ss.MonitoringSymbolsWithinSlot = &sym
	ss.NrofCandidates = &struct {
		AggregationLevel1  int64 `aper:"valueLB:0,valueUB:7"`
		AggregationLevel2  int64 `aper:"valueLB:0,valueUB:7"`
		AggregationLevel4  int64 `aper:"valueLB:0,valueUB:7"`
		AggregationLevel8  int64 `aper:"valueLB:0,valueUB:7"`
		AggregationLevel16 int64 `aper:"valueLB:0,valueUB:7"`
	}{AggregationLevel4: al4Candidates}
	ss.SearchSpaceType = &rrcgen.SearchSpaceSearchSpaceType{
		Present: rrcgen.SearchSpaceSearchSpaceTypePresentCommon,
		Common: &struct {
			DciFormat00AndFormat10 *struct{} `aper:"seqExt,optional"`
			DciFormat20            *struct {
				NrofCandidatesSFI struct {
					AggregationLevel1  *int64 `aper:"valueLB:0,valueUB:1,optional"`
					AggregationLevel2  *int64 `aper:"valueLB:0,valueUB:1,optional"`
					AggregationLevel4  *int64 `aper:"valueLB:0,valueUB:1,optional"`
					AggregationLevel8  *int64 `aper:"valueLB:0,valueUB:1,optional"`
					AggregationLevel16 *int64 `aper:"valueLB:0,valueUB:1,optional"`
				}
			} `aper:"seqExt,optional"`
			DciFormat21 *struct{} `aper:"seqExt,optional"`
			DciFormat22 *struct{} `aper:"seqExt,optional"`
			DciFormat23 *struct {
				Dummy1 *int64 `aper:"valueLB:0,valueUB:7,optional"`
				Dummy2 int64  `aper:"valueLB:0,valueUB:1"`
			} `aper:"seqExt,optional"`
		}{DciFormat00AndFormat10: &struct{}{}},
	}
	return ss, nil
}

// monitoringSlots selects the monitoringSlotPeriodicityAndOffset CHOICE
// arm from the configured branch index. TS 38.331 declares the CHOICE
// {sl1, sl2, sl4, sl5, sl8, sl10, sl16, sl20, sl40, sl80, sl160, sl320,
// sl640, sl1280, sl2560}, so the branch index IS the declaration
// position; sl1 is the only arm carrying no offset.
// monitoringPeriods: the slots of each monitoringSlotPeriodicityAndOffset
// CHOICE arm, sl1 .. sl2560, in TS 38.331 declaration order.
var monitoringPeriods = [...]int64{1, 2, 4, 5, 8, 10, 16, 20, 40, 80, 160, 320, 640, 1280, 2560}

func monitoringSlots(branch, offset int64) (*rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffset, error) {
	periods := monitoringPeriods
	if branch < 0 || branch >= int64(len(periods)) {
		return nil, fmt.Errorf("searchspace monitoringSlotPeriodicityAndOffset branch %d is outside TS 38.331 range 0..14", branch)
	}
	period := periods[branch]
	if offset < 0 || offset >= period {
		return nil, fmt.Errorf("searchspace monitoring slot offset %d is outside TS 38.331 sl%d range 0..%d", offset, period, period-1)
	}
	m := &rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffset{}
	o := i64(offset)
	switch branch {
	case 0:
		m.Present, m.Sl1 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl1, &struct{}{}
	case 1:
		m.Present, m.Sl2 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl2, o
	case 2:
		m.Present, m.Sl4 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl4, o
	case 3:
		m.Present, m.Sl5 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl5, o
	case 4:
		m.Present, m.Sl8 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl8, o
	case 5:
		m.Present, m.Sl10 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl10, o
	case 6:
		m.Present, m.Sl16 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl16, o
	case 7:
		m.Present, m.Sl20 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl20, o
	case 8:
		m.Present, m.Sl40 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl40, o
	case 9:
		m.Present, m.Sl80 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl80, o
	case 10:
		m.Present, m.Sl160 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl160, o
	case 11:
		m.Present, m.Sl320 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl320, o
	case 12:
		m.Present, m.Sl640 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl640, o
	case 13:
		m.Present, m.Sl1280 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl1280, o
	case 14:
		m.Present, m.Sl2560 = rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl2560, o
	default:
		return nil, fmt.Errorf(
			"searchspace monitoringSlotPeriodicityAndOffset branch %d is not a "+
				"TS 38.331 branch (0..14)", branch)
	}
	return m, nil
}

// ssbPerRACHOccasion selects the ssb-perRACH-OccasionAndCB-PreamblesPerSSB
// CHOICE arm from the configured branch index. TS 38.331 declares it
// CHOICE {oneEighth, oneFourth, oneHalf, one, two, four, eight,
// sixteen}, so the branch index IS the declaration position and there is
// nothing to translate beyond the generated Present constants (which are
// one higher, index 0 being "no alternative selected"). Every arm is
// selected explicitly; an index outside the ASN.1 CHOICE is rejected
// rather than silently interpreted as `one`.
func ssbPerRACHOccasion(branch, value int64) (*rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSB, error) {
	c := &rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSB{}
	v := i64(value)
	switch branch {
	case 0:
		c.Present, c.OneEighth = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentOneEighth, v
	case 1:
		c.Present, c.OneFourth = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentOneFourth, v
	case 2:
		c.Present, c.OneHalf = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentOneHalf, v
	case 3:
		c.Present, c.One = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentOne, v
	case 4:
		c.Present, c.Two = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentTwo, v
	case 5:
		c.Present, c.Four = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentFour, v
	case 6:
		c.Present, c.Eight = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentEight, v
	case 7:
		c.Present, c.Sixteen = rrcgen.RACHConfigCommonSsbPerRACHOccasionAndCBPreamblesPerSSBPresentSixteen, v
	default:
		return nil, fmt.Errorf("sib1.ssb_per_rach_occasion %d is outside the TS 38.331 CHOICE branches 0..7", branch)
	}
	return c, nil
}

// pagingNAndOffset selects the nAndPagingFrameOffset CHOICE arm. TS
// 38.331 declares it CHOICE {oneT, halfT, quarterT, oneEighthT,
// oneSixteenthT}, so the branch index IS the declaration position;
// oneT is the only arm carrying no PF_offset.
func pagingNAndOffset(branch, offset int64) (rrcgen.PCCHConfigNAndPagingFrameOffset, error) {
	n := rrcgen.PCCHConfigNAndPagingFrameOffset{}
	o := i64(offset)
	switch branch {
	case 0:
		n.Present, n.OneT = rrcgen.PCCHConfigNAndPagingFrameOffsetPresentOneT, &struct{}{}
	case 1:
		n.Present, n.HalfT = rrcgen.PCCHConfigNAndPagingFrameOffsetPresentHalfT, o
	case 2:
		n.Present, n.QuarterT = rrcgen.PCCHConfigNAndPagingFrameOffsetPresentQuarterT, o
	case 3:
		n.Present, n.OneEighthT = rrcgen.PCCHConfigNAndPagingFrameOffsetPresentOneEighthT, o
	case 4:
		n.Present, n.OneSixteenthT = rrcgen.PCCHConfigNAndPagingFrameOffsetPresentOneSixteenthT, o
	default:
		return n, fmt.Errorf(
			"sib1.paging_n_and_frame_offset_branch %d is not an "+
				"nAndPagingFrameOffset branch (0..4)", branch)
	}
	return n, nil
}

// firstPOMonitoring selects the firstPDCCH-MonitoringOccasionOfPO arm.
//
// The arm is DERIVED, not configured. TS 38.331 names each alternative
// for the (subcarrier spacing, N) pairs it serves -- one arm is
// sCS120KHZoneT-SCS60KHZhalfT-SCS30KHZquarterT-SCS15KHZoneEighthT,
// covering four of them -- so the arm follows from two values the cell
// already states, advancing one position for each doubling of the SCS
// and each halving of N. The builder used to pin one arm regardless,
// which broadcast the wrong alternative for any cell that was not
// 30 kHz with N = quarterT.
func firstPOMonitoring(scs, nBranch int64, vals []int64) (*rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPO, error) {
	// kHz240 and kHz960 have no alternative at all, and 480 kHz past
	// quarterT lives in the v1710 CHOICE this builder does not emit.
	if scs == 4 || scs > 5 {
		return nil, fmt.Errorf(
			"sib1.subcarrier_spacing %d has no firstPDCCH-MonitoringOccasionOfPO alternative",
			scs)
	}
	arm := scs + nBranch + 1
	v := append([]int64(nil), vals...)
	c := &rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPO{}
	switch arm {
	case 1:
		c.Present, c.SCS15KHZoneT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS15KHZoneT, &v
	case 2:
		c.Present, c.SCS30KHZoneTSCS15KHZhalfT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS30KHZoneTSCS15KHZhalfT, &v
	case 3:
		c.Present, c.SCS60KHZoneTSCS30KHZhalfTSCS15KHZquarterT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS60KHZoneTSCS30KHZhalfTSCS15KHZquarterT, &v
	case 4:
		c.Present, c.SCS120KHZoneTSCS60KHZhalfTSCS30KHZquarterTSCS15KHZoneEighthT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS120KHZoneTSCS60KHZhalfTSCS30KHZquarterTSCS15KHZoneEighthT, &v
	case 5:
		c.Present, c.SCS120KHZhalfTSCS60KHZquarterTSCS30KHZoneEighthTSCS15KHZoneSixteenthT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS120KHZhalfTSCS60KHZquarterTSCS30KHZoneEighthTSCS15KHZoneSixteenthT, &v
	case 6:
		c.Present, c.SCS480KHZoneTSCS120KHZquarterTSCS60KHZoneEighthTSCS30KHZoneSixteenthT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS480KHZoneTSCS120KHZquarterTSCS60KHZoneEighthTSCS30KHZoneSixteenthT, &v
	case 7:
		c.Present, c.SCS480KHZhalfTSCS120KHZoneEighthTSCS60KHZoneSixteenthT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS480KHZhalfTSCS120KHZoneEighthTSCS60KHZoneSixteenthT, &v
	case 8:
		c.Present, c.SCS480KHZquarterTSCS120KHZoneSixteenthT = rrcgen.PCCHConfigFirstPDCCHMonitoringOccasionOfPOPresentSCS480KHZquarterTSCS120KHZoneSixteenthT, &v
	default:
		return nil, fmt.Errorf(
			"no firstPDCCH-MonitoringOccasionOfPO alternative for subcarrier "+
				"spacing %d with paging N branch %d", scs, nBranch)
	}
	return c, nil
}

// tddPattern renders one TDD-UL-DL-Pattern.
//
// v1530 < 0 means the extension is not signalled. TS 38.331 adds
// "dl-UL-TransmissionPeriodicity-v1530 ENUMERATED {ms3, ms4}" as an
// extension because the original ENUMERATED has no room for those two,
// and a UE that understands the extension uses it in place of the
// original field -- so a 3 ms pattern is signalled as ms0p5 plus the
// extension, and reads as ms0p5 in a decoder that ignores extensions.
func tddPattern(periodicity, v1530, dlSlots, dlSyms, ulSlots, ulSyms int64) rrcgen.TDDULDLPattern {
	p := rrcgen.TDDULDLPattern{
		DlULTransmissionPeriodicity: periodicity,
		NrofDownlinkSlots:           dlSlots,
		NrofDownlinkSymbols:         dlSyms,
		NrofUplinkSlots:             ulSlots,
		NrofUplinkSymbols:           ulSyms,
	}
	if v1530 >= 0 {
		p.DlULTransmissionPeriodicityV1530 = i64(v1530)
	}
	return p
}

// sib1Value constructs the complete SIB1 IE (TS 38.331 clause 6.2.2) for
// the cell from `cfg`. BuildSIB1 wraps it in the BCCH-DL-SCH-Message the
// MAC broadcasts; BuildSIB1IE encodes the bare IE for F1AP.
func sib1Value(cfg Config) (rrcgen.SIB1, error) {
	// A Config that did not come from ConfigFrom has no values behind
	// it, only Go zeroes, and encoding those would put a cell on the
	// air claiming PLMN 000/00 in tracking area 0. Refusing is the
	// point of removing the built-in defaults: there is no longer any
	// configuration this package can supply on a deployment's behalf.
	if !cfg.fromConfig {
		return rrcgen.SIB1{}, fmt.Errorf("sib1: no cell configuration installed; " +
			"the deployment's sib1: block has to be loaded before SIB1 " +
			"can be built")
	}
	// -- cell access -------------------------------------------------
	mcc := rrcgen.MCC{
		rrcgen.MCCMNCDigit(cfg.MCC[0]), rrcgen.MCCMNCDigit(cfg.MCC[1]), rrcgen.MCCMNCDigit(cfg.MCC[2]),
	}
	mnc := make(rrcgen.MNC, len(cfg.MNC))
	for i, d := range cfg.MNC {
		mnc[i] = rrcgen.MCCMNCDigit(d)
	}
	// TS 38.331: "TrackingAreaCode ::= BIT STRING (SIZE (24))" and
	// "CellIdentity ::= BIT STRING (SIZE (36))". The widths belong to
	// the ASN.1 definition; only the values are configured.
	tac := rrcgen.TrackingAreaCode(bitString(uint64(cfg.TAC), 24))
	plmn := rrcgen.PLMNIdentityInfo{
		PlmnIdentityList:           []rrcgen.PLMNIdentity{{Mcc: &mcc, Mnc: mnc}},
		TrackingAreaCode:           &tac,
		CellIdentity:               rrcgen.CellIdentity(bitString(cfg.CellIdentity, 36)),
		CellReservedForOperatorUse: cfg.CellReservedForOperatorUse,
	}
	if len(cfg.TrackingAreaList) > 0 {
		// trackingAreaList-r17 (TS 38.331 6.3.1): "If this field is present,
		// network does not configure trackingAreaCode" and "This field is only
		// present in an NTN cell" - the cell schedules SIB19.
		if len(cfg.TrackingAreaList) > 12 {
			return rrcgen.SIB1{}, fmt.Errorf("sib1.tracking_area_list holds %d codes, maxTAC-r17 is 12 (TS 38.331)", len(cfg.TrackingAreaList))
		}
		ntn := false
		for _, si := range cfg.OtherSI {
			for _, t := range si.SIBs {
				ntn = ntn || t == 19
			}
		}
		if !ntn {
			return rrcgen.SIB1{}, fmt.Errorf("sib1.tracking_area_list is only broadcast by an NTN cell (TS 38.331 trackingAreaList-r17), and this cell schedules no SIB19")
		}
		list := make([]rrcgen.TrackingAreaCode, 0, len(cfg.TrackingAreaList))
		for _, t := range cfg.TrackingAreaList {
			if t > 0xffffff {
				return rrcgen.SIB1{}, fmt.Errorf("sib1.tracking_area_list code %#x does not fit TrackingAreaCode (24 bits)", t)
			}
			list = append(list, rrcgen.TrackingAreaCode(bitString(uint64(t), 24)))
		}
		plmn.TrackingAreaCode = nil
		plmn.TrackingAreaListR17 = list
	}
	if cfg.Ranac != nil {
		ranac := rrcgen.RANAreaCode(*cfg.Ranac)
		plmn.Ranac = &ranac
	}

	// -- downlink common ---------------------------------------------
	band := rrcgen.FreqBandIndicatorNR(cfg.Band)
	scs := []rrcgen.SCSSpecificCarrier{{
		OffsetToCarrier:   cfg.OffsetToCarrier,
		SubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SCS),
		CarrierBandwidth:  cfg.CarrierBandwidth,
	}}
	cs0 := rrcgen.ControlResourceSetZero(cfg.Coreset0Index)
	ss0 := rrcgen.SearchSpaceZero(cfg.SearchSpace0)
	sib1SS := rrcgen.SearchSpaceId(cfg.SIB1SS)
	otherSS := rrcgen.SearchSpaceId(cfg.OtherSISS)
	pagingSS := rrcgen.SearchSpaceId(cfg.PagingSS)
	raSS := rrcgen.SearchSpaceId(cfg.RaSS)
	var css []rrcgen.SearchSpace
	for _, id := range commonSearchSpaceIDs(cfg) {
		one, err := sib1SearchSpace(id, cfg)
		if err != nil {
			return rrcgen.SIB1{}, err
		}
		css = append(css, one)
	}
	pdcch := rrcgen.PDCCHConfigCommon{
		ControlResourceSetZero:            &cs0,
		SearchSpaceZero:                   &ss0,
		CommonSearchSpaceList:             css,
		SearchSpaceSIB1:                   &sib1SS,
		SearchSpaceOtherSystemInformation: &otherSS,
		PagingSearchSpace:                 &pagingSS,
		RaSearchSpace:                     &raSS,
	}
	var pdschTD rrcgen.PDSCHTimeDomainResourceAllocationList
	for _, e := range cfg.PDSCHTimeDomainAlloc {
		pdschTD = append(pdschTD, rrcgen.PDSCHTimeDomainResourceAllocation{
			K0:                   e.K0,
			MappingType:          e.MappingType,
			StartSymbolAndLength: e.StartSymbolAndLength,
		})
	}
	dlBWP := rrcgen.BWPDownlinkCommon{
		GenericParameters: rrcgen.BWP{LocationAndBandwidth: cfg.LocationAndBW, SubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SCS)},
		PdcchConfigCommon: &rrcgen.SetupReleasePDCCHConfigCommon{
			Present: rrcgen.SetupReleasePDCCHConfigCommonPresentSetup, Setup: &pdcch,
		},
		PdschConfigCommon: &rrcgen.SetupReleasePDSCHConfigCommon{
			Present: rrcgen.SetupReleasePDSCHConfigCommonPresentSetup,
			Setup:   &rrcgen.PDSCHConfigCommon{PdschTimeDomainAllocationList: &pdschTD},
		},
	}
	pagingN, err := pagingNAndOffset(cfg.PagingNBranch, cfg.PagingFrameOffset)
	if err != nil {
		return rrcgen.SIB1{}, err
	}
	firstPO, err := firstPOMonitoring(cfg.SCS, cfg.PagingNBranch, cfg.FirstPOMonitoring)
	if err != nil {
		return rrcgen.SIB1{}, err
	}
	dl := rrcgen.DownlinkConfigCommonSIB{
		FrequencyInfoDL: rrcgen.FrequencyInfoDLSIB{
			FrequencyBandList:      rrcgen.MultiFrequencyBandListNRSIB{{FreqBandIndicatorNR: &band}},
			OffsetToPointA:         cfg.OffsetToPointA,
			ScsSpecificCarrierList: scs,
		},
		InitialDownlinkBWP: dlBWP,
		BcchConfig:         rrcgen.BCCHConfig{ModificationPeriodCoeff: cfg.BCCHModificationPeriodCoeff},
		PcchConfig: rrcgen.PCCHConfig{
			DefaultPagingCycle:               rrcgen.PagingCycle(cfg.DefaultPagingCycle),
			NAndPagingFrameOffset:            pagingN,
			Ns:                               cfg.PagingNs,
			FirstPDCCHMonitoringOccasionOfPO: firstPO,
		},
	}

	// -- uplink common -----------------------------------------------
	pMax := rrcgen.PMax(cfg.PMax)
	rsrp := rrcgen.RSRPRange(cfg.RsrpThresholdSSB)
	// msg1-SubcarrierSpacing is this cell's own numerology: the PRACH
	// is transmitted on this carrier, so there is nothing separate to
	// configure and nothing that could disagree.
	msg1SCS := rrcgen.SubcarrierSpacing(cfg.SCS)
	ssbPerRACH, err := ssbPerRACHOccasion(cfg.SsbPerRachOcc, cfg.CbPreamblesPerSSB)
	if err != nil {
		return rrcgen.SIB1{}, err
	}
	rach := rrcgen.RACHConfigCommon{
		RachConfigGeneric: rrcgen.RACHConfigGeneric{
			PrachConfigurationIndex:     cfg.PrachConfigIndex,
			Msg1FDM:                     cfg.Msg1FDM,
			Msg1FrequencyStart:          cfg.Msg1FrequencyStart,
			ZeroCorrelationZoneConfig:   cfg.ZeroCorrZoneConfig,
			PreambleReceivedTargetPower: cfg.PreambleRxTargetPwr,
			PreambleTransMax:            cfg.PreambleTransMax,
			PowerRampingStep:            cfg.PowerRampingStep,
			RaResponseWindow:            cfg.RaResponseWindow,
		},
		SsbPerRACHOccasionAndCBPreamblesPerSSB: ssbPerRACH,

		RaContentionResolutionTimer: cfg.RaContResolTimer,
		RsrpThresholdSSB:            &rsrp,
		Msg3TransformPrecoder:       msg3TP(cfg.Msg3TransformPrecoder),
		PrachRootSequenceIndex: rrcgen.RACHConfigCommonPrachRootSequenceIndex{
			Present: rrcgen.RACHConfigCommonPrachRootSequenceIndexPresentL139,
			L139:    i64(cfg.PrachRootSeqL139),
		},
		Msg1SubcarrierSpacing: &msg1SCS,
		RestrictedSetConfig:   cfg.RestrictedSetConfig,
	}
	// totalNumberOfRA-Preambles is OPTIONAL, and a cell that reserves
	// no preambles does not signal it: absent means all 64 are
	// contention-based. Set it only when preambles are actually being
	// reserved (contention-free RA), where the UE must be told how many
	// remain contention-based.
	if cfg.TotalNumberOfRAPreambles > 0 {
		rach.TotalNumberOfRAPreambles = i64(cfg.TotalNumberOfRAPreambles)
	}

	// Every row carries its own k2; the same ladder is pushed into the
	// scheduler, which selects a row per DCI slot from it.
	var puschTD rrcgen.PUSCHTimeDomainResourceAllocationList
	for _, e := range cfg.PUSCHTimeDomainAlloc {
		puschTD = append(puschTD, rrcgen.PUSCHTimeDomainResourceAllocation{
			K2:                   i64(e.K2),
			MappingType:          e.MappingType,
			StartSymbolAndLength: e.StartSymbolAndLength,
		})
	}
	ul := rrcgen.UplinkConfigCommonSIB{
		FrequencyInfoUL: rrcgen.FrequencyInfoULSIB{
			ScsSpecificCarrierList: scs,
			PMax:                   &pMax,
		},
		InitialUplinkBWP: rrcgen.BWPUplinkCommon{
			GenericParameters: rrcgen.BWP{LocationAndBandwidth: cfg.LocationAndBW, SubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SCS)},
			RachConfigCommon: &rrcgen.SetupReleaseRACHConfigCommon{
				Present: rrcgen.SetupReleaseRACHConfigCommonPresentSetup, Setup: &rach,
			},
			PuschConfigCommon: &rrcgen.SetupReleasePUSCHConfigCommon{
				Present: rrcgen.SetupReleasePUSCHConfigCommonPresentSetup,
				Setup: &rrcgen.PUSCHConfigCommon{
					PuschTimeDomainAllocationList: &puschTD,
					Msg3DeltaPreamble:             i64(cfg.Msg3DeltaPre),
					P0NominalWithGrant:            i64(cfg.P0Nominal),
				},
			},
			PucchConfigCommon: &rrcgen.SetupReleasePUCCHConfigCommon{
				Present: rrcgen.SetupReleasePUCCHConfigCommonPresentSetup,
				Setup: &rrcgen.PUCCHConfigCommon{
					PucchResourceCommon: i64(cfg.PucchResourceCommon),
					PucchGroupHopping:   cfg.PucchGroupHopping,
					HoppingId:           cfg.PucchHoppingID,
					P0Nominal:           i64(cfg.PucchP0Nominal),
				},
			},
		},
		TimeAlignmentTimerCommon: rrcgen.TimeAlignmentTimer(cfg.TimeAlignmentTimer),
	}

	// -- serving cell ------------------------------------------------
	scc := rrcgen.ServingCellConfigCommonSIB{
		DownlinkConfigCommon:      dl,
		UplinkConfigCommon:        &ul,
		SsbPeriodicityServingCell: cfg.SSBPeriodicity,
		TddULDLConfigurationCommon: &rrcgen.TDDULDLConfigCommon{
			ReferenceSubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SCS),
			Pattern1: tddPattern(cfg.TddPeriodicity, cfg.TddPeriodicityV1530,
				cfg.DlSlots, cfg.DlSyms, cfg.UlSlots, cfg.UlSyms),
		},
		SsPBCHBlockPower: cfg.SsPBCHBlockPower,
	}
	// Signalled, the UE's N_TA,offset is the one the scheduler times PUSCHs
	// with (TS 38.213 4.2); absent, the UE takes the default the operator
	// configured as that value.
	if cfg.NTimingAdvanceOffsetSignalled {
		scc.NTimingAdvanceOffset = i64(cfg.NTimingAdvanceOffset)
	}
	if cfg.Pattern2Present {
		p2 := tddPattern(cfg.Pattern2Periodicity, cfg.Pattern2PeriodicityV1530,
			cfg.Pattern2DlSlots, cfg.Pattern2DlSyms,
			cfg.Pattern2UlSlots, cfg.Pattern2UlSyms)
		scc.TddULDLConfigurationCommon.Pattern2 = &p2
	}
	// TS 38.331 declares "inOneGroup BIT STRING (SIZE (8))": the width
	// belongs to the ASN.1 definition, the beam bitmap to the site.
	scc.SsbPositionsInBurst.InOneGroup = bitString(cfg.SSBPositionsInBurst, 8)
	if cfg.SSBGroupPresence != nil {
		// "groupPresence BIT STRING (SIZE (8)) OPTIONAL -- Cond FR2"
		gp := bitString(*cfg.SSBGroupPresence, 8)
		scc.SsbPositionsInBurst.GroupPresence = &gp
	}

	// -- SIB1 --------------------------------------------------------
	s := rrcgen.SIB1{
		CellAccessRelatedInfo: rrcgen.CellAccessRelatedInfo{
			PlmnIdentityInfoList: rrcgen.PLMNIdentityInfoList{plmn},
		},
		ServingCellConfigCommon: &scc,
		UeTimersAndConstants: &rrcgen.UETimersAndConstants{
			T300: cfg.T300, T301: cfg.T301,
			T310: cfg.T310,
			N310: cfg.N310,
			T311: cfg.T311,
			N311: cfg.N311,
			T319: cfg.T319,
		},
	}
	s.CellSelectionInfo = &struct {
		QRxLevMin       rrcgen.QRxLevMin  `aper:"valueLB:-70,valueUB:-22"`
		QRxLevMinOffset *int64            `aper:"valueLB:1,valueUB:8,optional"`
		QRxLevMinSUL    *rrcgen.QRxLevMin `aper:"valueLB:-70,valueUB:-22,optional"`
		QQualMin        *rrcgen.QQualMin  `aper:"valueLB:-43,valueUB:-12,optional"`
		QQualMinOffset  *int64            `aper:"valueLB:1,valueUB:8,optional"`
	}{QRxLevMin: rrcgen.QRxLevMin(cfg.QRxLevMin)}
	if cfg.QRxLevMinSUL != nil {
		v := rrcgen.QRxLevMin(*cfg.QRxLevMinSUL)
		s.CellSelectionInfo.QRxLevMinSUL = &v
	}
	if cfg.QQualMin != nil {
		v := rrcgen.QQualMin(*cfg.QQualMin)
		s.CellSelectionInfo.QQualMin = &v
	}
	if cfg.IMSEmergencySupport {
		s.ImsEmergencySupport = i64(0)
	}
	s.UacBarringInfo = buildUACBarringInfo(cfg)

	if len(cfg.OtherSI) > 0 {
		// Rel-15 SIB types ride si-SchedulingInfo; Rel-17 SIB19 rides the
		// v1700 extension chain. Both consume the same resolved schedule.
		si, err := buildSISchedulingInfo(cfg.OtherSI, cfg.SIWindowLength)
		if err != nil {
			return rrcgen.SIB1{}, err
		}
		s.SiSchedulingInfo = si
		if err := attachV1700SI(&s, cfg.OtherSI); err != nil {
			return rrcgen.SIB1{}, err
		}
	}

	return s, nil
}

// BuildSIB1 returns the BCCH-DL-SCH-Message UPER encoding of the cell's
// SIB1 (TS 38.331 clause 6.2.1; unpadded, the MAC layer pads the
// transport block) for broadcast on BCCH.
// msg3TP is RACH-ConfigCommon msg3-transformPrecoder ENUMERATED {enabled}.
func msg3TP(on bool) *int64 {
	if !on {
		return nil
	}
	v := int64(0)
	return &v
}

func BuildSIB1(cfg Config) ([]byte, error) {
	s, err := sib1Value(cfg)
	if err != nil {
		return nil, err
	}
	msg := rrcgen.BCCHDLSCHMessage{
		Message: rrcgen.BCCHDLSCHMessageType{
			Present: rrcgen.BCCHDLSCHMessageTypePresentC1,
			C1: &rrcgen.BCCHDLSCHMessageTypeC1{
				Present:                     rrcgen.BCCHDLSCHMessageTypeC1PresentSystemInformationBlockType1,
				SystemInformationBlockType1: &s,
			},
		},
	}
	return msg.MarshalUPER()
}

// BuildSIB1IE returns the UPER encoding of the bare SIB1 IE. This is what
// F1AP gNB-DU System Information carries: TS 38.473 clause 9.3.1 "SIB1
// message: Includes the SIB1 message, as defined in subclause 6.2.2 in
// TS 38.331", and clause 6.2.2 defines SIB1 itself; the BCCH-DL-SCH-Message
// wrapper belongs to clause 6.2.1 and is only the broadcast container.
// Sending the wrapper on F1 made every peer decoder (tshark, pycrate) read
// the CU's copy of SIB1 as malformed.
func BuildSIB1IE(cfg Config) ([]byte, error) {
	s, err := sib1Value(cfg)
	if err != nil {
		return nil, err
	}
	return s.MarshalUPER()
}

// buildUACBarringInfo renders uac-BarringInfo (TS 38.331 SIB1) from
// the configured sets and per-category lists, or nil when the cell
// broadcasts no barring information.
func buildUACBarringInfo(cfg Config) *struct {
	UacBarringForCommon                       *rrcgen.UACBarringPerCatList                                        `aper:"sizeLB:1,sizeUB:63,optional"`
	UacBarringPerPLMNList                     *rrcgen.UACBarringPerPLMNList                                       `aper:"sizeLB:1,sizeUB:12,optional"`
	UacBarringInfoSetList                     rrcgen.UACBarringInfoSetList                                        `aper:"sizeLB:1,sizeUB:8"`
	UacAccessCategory1SelectionAssistanceInfo *rrcgen.SIB1UacBarringInfoUacAccessCategory1SelectionAssistanceInfo `aper:"optional"`
} {
	if len(cfg.UACBarringInfoSets) == 0 {
		return nil
	}
	perCat := func(in []config.UACBarringPerCat) *rrcgen.UACBarringPerCatList {
		if len(in) == 0 {
			return nil
		}
		list := make(rrcgen.UACBarringPerCatList, 0, len(in))
		for _, c := range in {
			list = append(list, rrcgen.UACBarringPerCat{
				AccessCategory:         c.AccessCategory,
				UacBarringInfoSetIndex: rrcgen.UACBarringInfoSetIndex(c.BarringInfoSetIndex),
			})
		}
		return &list
	}
	out := &struct {
		UacBarringForCommon                       *rrcgen.UACBarringPerCatList                                        `aper:"sizeLB:1,sizeUB:63,optional"`
		UacBarringPerPLMNList                     *rrcgen.UACBarringPerPLMNList                                       `aper:"sizeLB:1,sizeUB:12,optional"`
		UacBarringInfoSetList                     rrcgen.UACBarringInfoSetList                                        `aper:"sizeLB:1,sizeUB:8"`
		UacAccessCategory1SelectionAssistanceInfo *rrcgen.SIB1UacBarringInfoUacAccessCategory1SelectionAssistanceInfo `aper:"optional"`
	}{}
	for _, set := range cfg.UACBarringInfoSets {
		out.UacBarringInfoSetList = append(out.UacBarringInfoSetList, rrcgen.UACBarringInfoSet{
			UacBarringFactor:            set.BarringFactor,
			UacBarringTime:              set.BarringTime,
			UacBarringForAccessIdentity: bitString(set.BarringForAccessIdentity, 7),
		})
	}
	out.UacBarringForCommon = perCat(cfg.UACBarringForCommon)
	if len(cfg.UACBarringPerPLMN) > 0 {
		list := make(rrcgen.UACBarringPerPLMNList, 0, len(cfg.UACBarringPerPLMN))
		for _, per := range cfg.UACBarringPerPLMN {
			entry := rrcgen.UACBarringPerPLMN{PlmnIdentityIndex: per.PLMNIdentityIndex}
			if explicit := perCat(per.ExplicitACBarring); explicit != nil {
				entry.UacACBarringListType = &rrcgen.UACBarringPerPLMNUacACBarringListType{
					Present:                  rrcgen.UACBarringPerPLMNUacACBarringListTypePresentUacExplicitACBarringList,
					UacExplicitACBarringList: explicit,
				}
			}
			list = append(list, entry)
		}
		out.UacBarringPerPLMNList = &list
	}
	if cfg.UACAccessCategory1SelectionAssistanceInfo != nil {
		v := rrcgen.UACAccessCategory1SelectionAssistanceInfo(*cfg.UACAccessCategory1SelectionAssistanceInfo)
		out.UacAccessCategory1SelectionAssistanceInfo = &rrcgen.SIB1UacBarringInfoUacAccessCategory1SelectionAssistanceInfo{
			Present:    rrcgen.SIB1UacBarringInfoUacAccessCategory1SelectionAssistanceInfoPresentPlmnCommon,
			PlmnCommon: &v,
		}
	}
	return out
}

// PlanBCCH is what the scheduler needs of SIB1 to serve other SI and
// paging where the UE listens (plan.h plan_cfg.other_si / .paging):
// searchSpaceOtherSystemInformation and pagingSearchSpace with the
// monitoring every common search space of this SIB1 shares, and the
// PCCH-Config paging plan.
type PlanBCCH struct {
	OtherSISS, SSPeriodSlots, SSOffsetSlots int64
	PagingSS                                int64
	// TS 38.304 7.1: T (the default cycle in radio frames), N (T div N,
	// the nAndPagingFrameOffset arm), PF_offset, Ns, and the first PDCCH
	// monitoring occasion of each PO (none: absent).
	PagingCycleRF, PagingN, PagingPFOffset, PagingNs int64
	PagingFirstMO                                    []int64
	// The BCCH modification period in radio frames: TS 38.331 "m =
	// modificationPeriodCoeff * defaultPagingCycle".
	ModPeriodRF int64
}

// PlanBCCH derives the scheduler's view from the configured SIB1.
// TS 38.331: "PagingCycle ::= ENUMERATED {rf32, rf64, rf128, rf256}";
// nAndPagingFrameOffset CHOICE {oneT, halfT, quarterT, oneEighthT,
// oneSixteenthT}; "ns ENUMERATED {four, two, one}".
func (c Config) PlanBCCH() (PlanBCCH, error) {
	if c.SearchSpaceMonitoringSlots < 0 || c.SearchSpaceMonitoringSlots >= int64(len(monitoringPeriods)) {
		return PlanBCCH{}, fmt.Errorf("searchspace monitoring branch %d is outside TS 38.331 range 0..14", c.SearchSpaceMonitoringSlots)
	}
	// TS 38.331: "modificationPeriodCoeff ENUMERATED {n2, n4, n8, n16}".
	if c.BCCHModificationPeriodCoeff < 0 || c.BCCHModificationPeriodCoeff > 3 {
		return PlanBCCH{}, fmt.Errorf("BCCH-Config modificationPeriodCoeff %d is outside TS 38.331 range 0..3", c.BCCHModificationPeriodCoeff)
	}
	if c.DefaultPagingCycle < 0 || c.DefaultPagingCycle > 3 || c.PagingNBranch < 0 || c.PagingNBranch > 4 ||
		c.PagingNs < 0 || c.PagingNs > 2 || len(c.FirstPOMonitoring) > 4 {
		return PlanBCCH{}, fmt.Errorf("PCCH-Config: cycle %d, N branch %d, ns %d or %d first monitoring occasions outside TS 38.331",
			c.DefaultPagingCycle, c.PagingNBranch, c.PagingNs, len(c.FirstPOMonitoring))
	}
	return PlanBCCH{
		OtherSISS: c.OtherSISS, PagingSS: c.PagingSS,
		SSPeriodSlots: monitoringPeriods[c.SearchSpaceMonitoringSlots], SSOffsetSlots: c.SearchSpaceMonitoringOffset,
		PagingCycleRF: 32 << c.DefaultPagingCycle, PagingN: 1 << c.PagingNBranch,
		PagingPFOffset: c.PagingFrameOffset, PagingNs: [...]int64{4, 2, 1}[c.PagingNs],
		PagingFirstMO: append([]int64(nil), c.FirstPOMonitoring...),
		ModPeriodRF:   (2 << c.BCCHModificationPeriodCoeff) * (32 << c.DefaultPagingCycle),
	}, nil
}
