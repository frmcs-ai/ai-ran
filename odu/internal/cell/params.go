// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package cell resolves the deployment's independently-shaped radio, MIB,
// and SIB1 inputs into one coherent physical-cell description.
package cell

const (
	// SlotDL, SlotUL, and SlotFlexible are the SCF slotConfig values.
	SlotDL       uint8 = 0
	SlotUL       uint8 = 1
	SlotFlexible uint8 = 2

	SymbolsPerSlot = 14
	MaxSlots       = 80
)

// Params is the complete, validated physical-cell model consumed by the
// scheduler, P7 builders, P5 CONFIG.request, MIB, and SIB1 projections.
// Resolve is the only constructor: a returned Params is coherent. Runtime
// lifecycle state (the C structure's valid flag) is intentionally not part of
// configuration and is set only after the C trust boundary validates Params.
//
// The scalar fields mirror struct gnb_cell_params. SlotDir is kept separately
// because it is the one array member of that C structure. SlotConfig and
// UnusedRootSequences are the additional variable-length forms required by
// SCF CONFIG.request.
//
// Spec-derived fields retain their higher-layer source here:
//   - SSBMask projects TS 38.331 clause 6.3.2, ServingCellConfigCommonSIB
//     ssb-PositionsInBurst, into the SCF MSB-first two-word bitmap.
//   - NumPRACHFdOccasions and PRACHK1 project RACH-ConfigGeneric msg1-FDM and
//     msg1-FrequencyStart; NumRootSequences follows TS 38.211 clause 6.3.3.1
//     and Table 6.3.3.1-7 rather than being an independent setting.
//     UnusedRootSequences is the complementary logical-root set required by
//     SCF 222.10 Table 3.3.2.4-6 for PRACH noise estimation.
//   - TDDPeriod, SlotsPerPeriod, SlotDir, and SlotConfig project TS 38.331
//     clause 6.3.2 TDD-UL-DL-Pattern using the ordering in TS 38.213 11.1.
//   - CORESET0BWPStart and CORESET0BWPSize follow TS 38.213 clause 13,
//     Tables 13-1 through 13-6, selected by CORESET0Index, the SCS pair
//     and the band's set (CORESET0Tables40MHz: Tables 13-5 / 13-6).
type Params struct {
	PhysCellID      uint16
	SCSCommon       uint8
	FrameDuplexType uint8

	DLBandwidthMHz uint16
	DLFrequencyKHz uint32
	DLK0           uint16
	DLGridSize     uint16
	// The dedicated downlink bandwidth part (TS 38.331 BWP-Downlink); a
	// size of 0 is the part equal to the carrier.
	DLBWPStart uint16
	DLBWPSize  uint16
	NumTxAnt   uint8

	ULBandwidthMHz uint16
	ULFrequencyKHz uint32
	ULK0           uint16
	ULGridSize     uint16
	// The dedicated uplink bandwidth part (TS 38.331 BWP-Uplink); a size
	// of 0 is the part equal to the carrier.
	ULBWPStart uint16
	ULBWPSize  uint16
	// A second uplink part of the same width, and the BWP-Id of each
	// (TS 38.213 12); a start of 0 with no identifier is no second part.
	ULBWP2Start uint16
	ULBWP2Size  uint16
	ULBWPId     uint8
	ULBWP2Id    uint8
	NumRxAnt    uint8

	SSBOffsetPointA     uint16
	SSBSubcarrierOffset uint8
	DMRSTypeAPosition   uint8
	SSBPeriod           uint8
	BetaPSS             uint8
	SSPBCHPower         int32
	NTAOffset           uint32 // N_TA,offset in Tc (n-TimingAdvanceOffset)
	// A non-terrestrial cell (SIB19 NTN-Config): cellSpecificKoffset and kmac in
	// slots of 15 kHz (TS 38.213 4.2); 0 when the cell broadcasts no SIB19.
	NTNKoffsetCell, NTNKmac uint16
	// NTN: the cell schedules SIB19 - it is part of a non-terrestrial network,
	// and a UE's Active Time after a Scheduling Request starts a UE-gNB RTT
	// later (TS 38.321 5.7).
	NTN     bool
	SSBMask [2]uint32

	PRACHSequenceLength    uint8
	PRACHSubCSpacing       uint8
	RestrictedSetConfig    uint8
	NumPRACHFdOccasions    uint8
	PRACHConfigIndex       uint8
	PRACHRootSequenceIndex uint16
	NumRootSequences       uint8
	UnusedRootSequences    []uint16
	PRACHZeroCorrConf      uint8
	SSBPerRACH             uint8
	PRACHK1                uint16

	TDDPeriod      uint8
	SlotsPerPeriod uint8
	SlotsPerFrame  int
	SlotDir        []uint8
	SlotConfig     []uint8
	// SlotDLSymbols is the number of leading downlink symbols of each slot
	// of the period (TS 38.213 clause 11.1): 14 for a downlink slot, 0 for
	// an uplink slot, nrofDownlinkSymbols in the special slot. Derived from
	// SlotConfig by DLSymbolsPerSlot.
	SlotDLSymbols []uint8

	PUCCHHoppingID     uint16
	CORESET0BWPStart   uint16
	CORESET0BWPSize    uint16
	CORESET0NumSymbols uint8
	CORESET0Index      uint8
	// CORESET0Tables40MHz: the band's minimum channel bandwidth is 40 MHz,
	// or TS 38.101-1 Table 5.2-1 note 17 names it (TS 38.213 clause 13).
	CORESET0Tables40MHz bool
	SSBSCSKHz           uint16
	// FR2: the band is one of TS 38.101-2 Table 5.2-1 (the FR2 tables of
	// TS 38.213 clause 13 and TS 38.211 6.3.3.2, type B SS/PBCH blocks).
	FR2 bool

	// The broadcast occasions, derived from ssb-PositionsInBurst,
	// ssb-PeriodicityServingCell, the TS 38.213 clause 4.1 case and
	// Table 13-11 (see tables.go). SSBSlots[j] is the slot, counted from
	// the first slot of the half frame carrying the burst, of the j-th
	// transmitted SS/PBCH block SSBIndices[j]; the burst is placed in the
	// first half frame of every SSBPeriodSlots. SIB1Slots[j] is the
	// Type0-PDCCH monitoring slot n0 of that block, as an offset over the
	// two-frame window (SIB1PeriodSlots) the clause 13 SFN-parity rule
	// spans, and SIB1PDCCHFirstSymbol[j] the CORESET first symbol the
	// table gives it.
	SSBPeriodSlots uint32
	SSBIndices     []uint8
	SSBSlots       []uint16
	// SSBFirstSymbols[j] is the block's first OFDM symbol in that slot
	// (the clause 4.1 candidate folded into the slot); the block spans
	// four symbols from it (TS 38.211 7.4.3.1).
	SSBFirstSymbols      []uint8
	SIB1PeriodSlots      uint32
	SIB1Slots            []uint16
	SIB1PDCCHFirstSymbol []uint8
}
