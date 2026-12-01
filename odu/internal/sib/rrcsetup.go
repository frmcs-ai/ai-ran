// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// The Msg4 RRCSetup (TS 38.331 §5.3.3): SRB1 + the UE's dedicated cell
// group, built from configuration with the generated RRC codec. This
// replaces the captured gnb_rrc_setup_default blob: BuildRRCSetup on the
// shipped `rrc_dedicated:` block reproduces it byte-for-byte
// (rrcsetup_test.go, which states that block rather than inheriting it).
//
// No operator-owned value is written in this file. Every one arrives
// through RRCSetupConfigFrom, which refuses to build when the
// configuration is silent about one; what remains in code is only what
// 3GPP fixes (classified OwnerDerived in config.Registry) and what is
// computed from another value.
package sib

import (
	"fmt"
	"strings"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/cell"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// RRCSetupConfig parameterises the generated RRCSetup. It is the
// builder's own shape, filled by RRCSetupConfigFrom from the
// `rrc_dedicated:` block (config.RRCDedicatedConfig) plus the two
// per-UE values BuildCellGroupConfigForUE overrides; the scheduler's
// dedicated PUCCH/SRS allocations must stay consistent with
// gnb_pucch_alloc_sr / gnb_srs_default.
type RRCSetupConfig struct {
	// fromConfig proves that every operator-owned value passed through
	// RRCSetupConfigFrom. It is intentionally unexported so a zero-value
	// struct cannot be mistaken for a configured dedicated radio profile.
	fromConfig bool

	TransactionID int64
	// Dedicated PUCCH: the SR resource (format 0) and the CSI resource
	// (format 2).
	SRPRB int64
	// SRNrofPRBs: the format-0 pool's PRBs from SRPRB (1: SRPRB alone).
	// Per UE the scheduler gives one of them; BuildCellGroupConfigForUE
	// sets SRPRB to the UE's.
	SRNrofPRBs int64
	SRSym      int64
	// SR occasion offset in slots, within SRPeriodSlots. Per UE: the
	// scheduler derives it from the C-RNTI and the TDD pattern, and this
	// signals the same value. A cell-wide constant put every UE's
	// scheduling request in one slot, which is what capped the cell.
	SROffsetSlots int64
	SRPeriodSlots int64
	// TS 38.331 section 6.3.2 CSI-ReportPeriodicityAndOffset makes the
	// period itself a network-configured CHOICE arm, in slot units.
	CSIReportPeriodSlots int64

	// Periodic CSI report offset in slots, within the report period.
	// Per UE for the same reason as the SR offset: TS 38.331 makes
	// CSI-ReportConfig.reportSlotConfig dedicated configuration, and one
	// shared offset put every UE report in the slot Msg3 needs.
	CSIReportOffsetSlots int64
	CSIPRB               int64
	CSIResources         int64
	CSIPRBStride         int64
	// SRInitialCS is the cyclic shift of this UE's dedicated format-0
	// PUCCH resource (SR and HARQ-ACK set 0). It MUST equal what the
	// scheduler arms for the same C-RNTI — see
	// gnb_pucch_sr_cs_for_rnti in odu/c/include/sched/gnb_pucch.h.
	// Two UEs sharing a shift share an SR occasion, and the gNB cannot
	// tell whose Scheduling Request it received.
	SRInitialCS int64
	// CSINrofPRBs is DERIVED, not chosen: see pucchFormat2MinPRBs, and
	// config.Registry, which classifies csi_nrof_prbs OwnerDerived. It
	// is a field rather than a call so the O-DU is told the same number
	// through pucch-csi-nrof-prbs -- NOT so it can be set: it has no key
	// in `rrc_dedicated:`, because a settable copy of a computed value
	// is what let the resource stop fitting its own payload.
	CSINrofPRBs int64
	// CSIMaxCodeRate indexes TS 38.213 Table 9.2.5.2-1. It is an input
	// to the PRB derivation AND the value signalled in
	// PUCCH-FormatConfig, so the two cannot drift apart.
	CSIMaxCodeRate int64
	// DLMaxLayers is the cell's downlink layer capability. TS 38.331
	// maxMIMO-Layers: "Indicates the maximum number of MIMO layers to
	// be used for PDSCH in all BWPs of this serving cell", INTEGER
	// (1..8). It is the SAME fact as the scheduler's dl_max_layers --
	// what the UE is told and what the gNB will actually transmit --
	// so odu/cmd/odu sets both from one configured value. It used to be
	// the literal 2 here while the scheduler ran at 1.
	DLMaxLayers int64
	// The dedicated DM-RS configuration (TS 38.331 DMRS-DownlinkConfig
	// dmrs-Type and maxLength, 1 = the absent value) and the CSI codebook
	// for more than two CSI-RS ports (CodebookConfig typeI-SinglePanel
	// codebookMode and n1-n2, TS 38.214 5.2.2.2.1). See mimo.go.
	PDSCHDMRSType      int64
	PDSCHDMRSMaxLength int64
	CSICodebookMode    int64
	CSICodebookN1      int64
	CSICodebookN2      int64
	// Inputs to the TS 38.213 9.2.5.2 payload, not the payload itself.
	// O_CSI and O_SR are DERIVED from these by csiReportWidths and srBits;
	// only O_ACK is a number, because only O_ACK is policy.
	CSIRSNrofResources int64
	NrofSRConfigs      int64
	HARQACKBits        int64
	// SRS.
	SRSSequenceID int64
	SRSCSRS       int64
	// CORESET#1 (UE-specific search space 5).
	Coreset1FreqDomain uint64 // 45-bit bitmap
	Coreset1Duration   int64

	// RLC-Config (38.331) for the signalling bearer. The gNB's own RLC
	// entity is configured from the SAME values, so these are not free
	// parameters: a UE polling on a different timer than the gNB
	// expects retransmits into a window that has closed.
	RLCTPollRetransmit  int64
	RLCPollPDU          int64
	RLCPollByte         int64
	RLCMaxRetxThreshold int64
	RLCTReassembly      int64

	// MAC dedicated configuration. The first four have gNB-side
	// counterparts -- LCP runs on the priority and bit-rate values,
	// and the SR handling counts against SrTransMax -- so these are
	// one value with two consumers, not free parameters.
	LCPPriority            int64
	LCPPrioritisedBitRate  int64
	LCPBucketSizeDuration  int64
	SRTransMax             int64
	PeriodicBSRTimer       int64
	RetxBSRTimer           int64
	PHRPeriodicTimer       int64
	PHRProhibitTimer       int64
	PHRTxPowerFactorChange int64
	RLCTStatusProhibit     int64

	// PHY dedicated configuration: PDSCH/PUCCH/SRS/CSI layout the
	// UE acts on. Surfaced for configurability; the gNB keeps no
	// second copy of these.
	PDSCHHARQACKCodebook int64
	// DLDataToULACK is the k1 set the RRCSetup's PUCCH-Config carries and
	// DCI 1_1 indexes (TS 38.213 9.2.3), derived from the cell's slot
	// pattern by WithDLDataToULACK (or set by WithDLDataToULACKList). Both
	// builders refuse an empty set: a literal here would be a number no
	// deployment configured.
	DLDataToULACK                  []int64
	PrecoderGranularity            int64
	RBGSize                        int64
	PUCCHClosedLoopIndex           int64
	SRSNrofPorts                   int64
	SRSGroupOrSequenceHopping      int64
	CSIRSNrofPorts                 int64
	CSIRSCdmType                   int64
	CSIRSPowerControlOffset        int64
	CSIReportResourceType          int64
	CSITimeRestrictionChannel      int64
	CSITimeRestrictionInterference int64
	CSISubbandSize                 int64
	// The last of the dedicated configuration: PHR mode, the
	// PDSCH/PUSCH resource-allocation type, PUCCH power control and
	// the SRS usage. 38.331 ENUMERATED indices.
	PHRModeOtherCG          int64
	PDSCHResourceAllocation int64
	PUCCHDeltaFFormat0      int64
	PUCCHDeltaFFormat2      int64
	PUCCHP0                 int64
	PUSCHResourceAllocation int64
	PUSCHRBGSize            int64
	PUSCHCodebookSubset     int64
	PUSCHMaxRank            int64
	// PUSCH-Config uci-OnPUSCH: scaling (0..3) and the semiStatic
	// BetaOffsets indexes (TS 38.213 Tables 9.3-1 / 9.3-2).
	UCIOnPUSCHScaling        int64
	BetaOffsetACKIndex1      int64
	BetaOffsetACKIndex2      int64
	BetaOffsetACKIndex3      int64
	BetaOffsetCSIPart1Index1 int64
	BetaOffsetCSIPart1Index2 int64
	BetaOffsetCSIPart2Index1 int64
	BetaOffsetCSIPart2Index2 int64
	SRSUsage                 int64
	// Candidates at aggregation level 4 for the dedicated search
	// spaces built from the common one. SS4 overrides it to n1.
	SearchSpaceAL4Candidates int64
	PDCCHDciFormats          int64
	PDSCHBundleSize          int64
	SRNrofSymbols            int64
	// The format of resource 0 (TS 38.213 9.2.1) and, for format 1, the
	// orthogonal sequence THIS UE was given beside its cyclic shift
	// (bridge.PUCCHFormat1OCCFor).
	SRFormat        int64
	SRTimeDomainOCC int64
	CSINrofSymbols  int64
	// Resource set 1's format (TS 38.213 9.2.1) and, for format 3, its
	// additionalDMRS and pi/2-BPSK flags.
	CSIFormat    int64
	CSIAddDMRS   int64
	CSIPi2BPSK   int64
	CSIOCCLength int64
	CSIOCCIndex  int64
	// The numerology of the serving cell a slot format combination is
	// for (WithSlotFormats).
	SubcarrierSpacing int64
	// The slot format indication (TS 38.213 11.1.1).
	SFIRNTI           int64
	SFIPeriodSlots    int64
	SFIOffsetSlots    int64
	SFIDCIPayloadBits int64
	SFICombinationIdx int64
	// DERIVED from the cell's pattern: the format of each slot of the
	// period, as TS 38.213 Table 11.1.1-1 numbers them.
	SlotFormats []int64
	// DERIVED with the report width: the bits of CSI part 2 within it
	// (TS 38.212 6.3.1.1.2).
	CSIPart2Bits    int64
	PUCCHP0Value    int64
	CSIRSStartingRB int64

	// Identities the message uses to refer to its own parts. They used
	// to be locals holding a bare number, which is the shape a value
	// takes when nobody has decided whether it is a parameter.
	SchedulingRequestID int64
	FirstActiveDLBWPId  int64
	// The dedicated downlink bandwidth part that identifier names
	// (TS 38.331 BWP-Downlink); a size of 0 is the part equal to the
	// carrier, and no part is added to the message.
	DLBWPStart            int64
	DLBWPSize             int64
	ULBWPStart            int64
	ULBWPSize             int64
	ULBWP2Start           int64
	ULBWPId               int64
	ULBWP2Id              int64
	BWPSwitchDelaySlots   int64
	FirstActiveULBWPId    int64
	TAGId                 int64
	TAGTimeAlignmentTimer int64
	// DRX-Config (nil: no DRX), as TS 38.331 encodes it.
	DRX *config.RRCDedicatedDRX
	// phaseTrackingRS of DMRS-DownlinkConfig / DMRS-UplinkConfig; nil: none.
	PTRSDL, PTRSUL *config.RRCDedicatedPTRS
	// N_oh^PRB of the UE's data (TS 38.214 5.1.3.2 / 6.1.4.2), from the
	// scheduler's radio configuration (WithXOverhead): 0, 6, 12 or 18.
	DLXOverhead, ULXOverhead int64
	PDSCHMCSTable            int64
	PUSCHMCSTable            int64
	// PUSCH-Config transformPrecoder (0 absent, 1 enabled, 2 disabled),
	// tp-pi2BPSK, mcs-TableTransformPrecoder (1 qam256), and the cell's
	// msg3-transformPrecoder (WithMsg3TransformPrecoder): with them DCI 0_1's
	// antenna-port, DMRS-initialization and precoding widths.
	PUSCHTransformPrecoder, PUSCHTpPi2BPSK, PUSCHMCSTableTP int64
	Msg3TransformPrecoder                                   bool
	CSICQITable                                             int64
	Coreset1ID                                              int64
	PUCCHPathlossRefRSId                                    int64
	PUCCHP0Id                                               int64
	PUSCHPathlossRefRSId                                    int64
	SpatialRelationSSBIndex                                 int64
	LCPLogicalChannelGroup                                  int64

	// The rest of what reached the UE through a local.
	RLCSNFieldLength       int64
	PDSCHNrofHARQProcesses int64
	// The Rel-17 NTN HARQ fields (config.RRCDedicated): the DCI process
	// number width, and the two per-process masks (nil = absent).
	DCIHARQProcessBits          int64
	DLHARQFeedbackDisabled      *int64
	ULHARQMode                  *int64
	PDSCHDMRSAdditionalPosition int64
	PUSCHTxConfig               int64
	PowerControlAlpha           int64
	SRSAperiodicTrigger         int64
	SRSSlotOffset               int64
	SRSP0                       int64
	SS5AL2Candidates            int64
	SS5AL4Candidates            int64
	SS5AL1Candidates            int64
	SS5AL8Candidates            int64
	SS5AL16Candidates           int64
	// TS 38.331 section 6.3.2 SearchSpace monitoring occasions. The
	// 14-bit symbol bitmap and slot period/offset are network choices.
	DedicatedSearchSpaceMonitoringSymbols uint64
	DedicatedSearchSpaceMonitoringSlots   int64
	DedicatedSearchSpaceMonitoringOffset  int64

	CSIRSPowerControlOffsetSS int64
	CSIRSNrofRBs              int64
	// TS 38.331 section 6.3.2 supplies all of these to the UE; TS
	// 38.211 section 7.4.1.5.3 uses them to locate and scramble CSI-RS.
	CSIRSSymbol      int64
	CSIRSPeriodSlots int64
	// The CSI-RS for tracking (TS 38.214 5.1.6.1.1); TRSConfigured 0: none.
	TRSConfigured, TRSFirstSymbol, TRSPeriodSlots, TRSOffsetSlots int64
	TRSStartingRB, TRSNrofRBs, TRSFreqDomainAllocBits             int64
	// The downlink PRS resource (TS 38.211 7.4.1.7); PRSConfigured 0: none.
	PRSConfigured, PRSNumSymbols, PRSCombSize, PRSCombOffset, PRSFirstSymbol, PRSNumRBs, PRSStartRB, PRSPeriod, PRSSlotOffset, PRSResSlotOffset, PRSRep, PRSGap, PRSNID, PRSPowerOffset int64
	CSIRSOffsetSlots                                                                                                                                                                    int64
	CSIRSScramblingID                                                                                                                                                                   int64

	CSIRSFreqDomainRow    int64
	CSIRSFreqDomainBitmap uint64
	CSIRSDensity          int64
	CSICQIFormatIndicator int64
}

// PUCCH format 2 must be big enough for the UCI the gNB asks the UE to
// put on it. TS 38.213 9.2.5.2 states the test the UE applies:
//
//	"if (O_ACK + O_SR + O_CSI) + O_CRC <= (M_RB^PUCCH * N_sc,ctrl^RB *
//	 N_symb^PUCCH-UCI * Qm * r), the UE uses PUCCH format 2 resource"
//
// and fixes every term on the right but one. From the same clause:
// "N_sc,ctrl^RB = N_sc^RB - 4 for PUCCH format 2", "For PUCCH format 2,
// Qm = 2", "N_symb^PUCCH-UCI is equal to a number of PUCCH symbols
// N_symb^PUCCH,2 for PUCCH format 2 provided by nrofSymbols in
// PUCCH-format2", and "M_RB^PUCCH is a number of PRBs provided by
// nrofPRBs". So nrofPRBs is the ONLY free variable, and it is not a
// choice: it is whatever makes the inequality hold.
//
// It used to be the literal 2, with a comment explaining that two PRBs
// are what a 4-bit wideband CQI needs at zeroDot15. That was true when
// written. simultaneousHARQ-ACK-CSI was added afterwards, which is
// precisely what puts HARQ-ACK and SR bits on this resource, and the
// sizing was never redone -- so the rig's UE computed 6 bits against
// 2*8*1*2*0.15 = 4.8 of capacity and refused the configuration outright
// ("MaxCodeRate 0.15 can't support 6 UCI bits and 0 CRC bits with 2
// PRBs"), taking registration with it. A number worked out by hand once
// does not stay correct when something else changes.

// pucchCodeRateX100 is TS 38.213 Table 9.2.5.2-1, "Code rate
// corresponding to value of maxCodeRate", scaled by 100 so the
// inequality stays in integers. Index 7 is Reserved and has no entry.
var pucchCodeRateX100 = [7]int64{8, 15, 25, 35, 45, 60, 80}

// pucchMaxCodeRateZeroDot15 is index 1 of that table.
const pucchMaxCodeRateZeroDot15 = 1

// The shape of the one SRS resource the RRCSetup configures (TS 38.331
// SRS-Resource resourceMapping and transmissionComb): startPosition
// l_offset counted backwards from the end of the slot, nrofSymbols n1,
// repetitionFactor n1, comb n2. The scheduler's SRS PDU and UL map are
// projected from these same values.
const (
	srsResourceStartPosition   = 1 // l_offset: l0 = N_symb_slot - 1 - l_offset (TS 38.211 6.4.1.4.1)
	srsResourceNrofSymbolsIdx  = 0 // ENUMERATED {n1, n2, n4}
	srsResourceRepetitionIdx   = 0 // ENUMERATED {n1, n2, n4}
	srsResourceCombSize        = 2 // transmissionComb n2
	srsResourceBSRS            = 0 // freqHopping b-SRS (not configured: B_SRS = 0)
	srsResourceBHop            = 0 // freqHopping b-hop (not configured: b_hop = 0)
	srsResourceFreqDomainPos   = 0 // freqDomainPosition n_RRC (not configured: 0)
	srsResourceFreqDomainShift = 0 // freqDomainShift n_shift (not configured: 0)
)

// SCF 222.10.00 Table 3.4.3.3-2 (SRS PDU) resourceType: "0: aperiodic,
// 1: semi-persistent, 2: periodic". The RRCSetup's resource set is
// aperiodic.
const srsResourceTypeAperiodicFAPI = 0

// srsBandwidthRow is one row of TS 38.211 Table 6.4.1.4.3-1, "SRS
// bandwidth configuration": for B_SRS = 0..3 the pair (m_SRS,b, N_b).
type srsBandwidthRow [4]struct{ m, n int64 }

// srsBandwidthTable is that table, indexed by C_SRS (c-SRS, 0..63).
var srsBandwidthTable = [64]srsBandwidthRow{
	0:  {{4, 1}, {4, 1}, {4, 1}, {4, 1}},
	1:  {{8, 1}, {4, 2}, {4, 1}, {4, 1}},
	2:  {{12, 1}, {4, 3}, {4, 1}, {4, 1}},
	3:  {{16, 1}, {4, 4}, {4, 1}, {4, 1}},
	4:  {{16, 1}, {8, 2}, {4, 2}, {4, 1}},
	5:  {{20, 1}, {4, 5}, {4, 1}, {4, 1}},
	6:  {{24, 1}, {4, 6}, {4, 1}, {4, 1}},
	7:  {{24, 1}, {12, 2}, {4, 3}, {4, 1}},
	8:  {{28, 1}, {4, 7}, {4, 1}, {4, 1}},
	9:  {{32, 1}, {16, 2}, {8, 2}, {4, 2}},
	10: {{36, 1}, {12, 3}, {4, 3}, {4, 1}},
	11: {{40, 1}, {20, 2}, {4, 5}, {4, 1}},
	12: {{48, 1}, {16, 3}, {8, 2}, {4, 2}},
	13: {{48, 1}, {24, 2}, {12, 2}, {4, 3}},
	14: {{52, 1}, {4, 13}, {4, 1}, {4, 1}},
	15: {{56, 1}, {28, 2}, {4, 7}, {4, 1}},
	16: {{60, 1}, {20, 3}, {4, 5}, {4, 1}},
	17: {{64, 1}, {32, 2}, {16, 2}, {4, 4}},
	18: {{72, 1}, {24, 3}, {12, 2}, {4, 3}},
	19: {{72, 1}, {36, 2}, {12, 3}, {4, 3}},
	20: {{76, 1}, {4, 19}, {4, 1}, {4, 1}},
	21: {{80, 1}, {40, 2}, {20, 2}, {4, 5}},
	22: {{88, 1}, {44, 2}, {4, 11}, {4, 1}},
	23: {{96, 1}, {32, 3}, {16, 2}, {4, 4}},
	24: {{96, 1}, {48, 2}, {24, 2}, {4, 6}},
	25: {{104, 1}, {52, 2}, {4, 13}, {4, 1}},
	26: {{112, 1}, {56, 2}, {28, 2}, {4, 7}},
	27: {{120, 1}, {60, 2}, {20, 3}, {4, 5}},
	28: {{120, 1}, {40, 3}, {8, 5}, {4, 2}},
	29: {{120, 1}, {24, 5}, {12, 2}, {4, 3}},
	30: {{128, 1}, {64, 2}, {32, 2}, {4, 8}},
	31: {{128, 1}, {64, 2}, {16, 4}, {4, 4}},
	32: {{128, 1}, {16, 8}, {8, 2}, {4, 2}},
	33: {{132, 1}, {44, 3}, {4, 11}, {4, 1}},
	34: {{136, 1}, {68, 2}, {4, 17}, {4, 1}},
	35: {{144, 1}, {72, 2}, {36, 2}, {4, 9}},
	36: {{144, 1}, {48, 3}, {24, 2}, {12, 2}},
	37: {{144, 1}, {48, 3}, {16, 3}, {4, 4}},
	38: {{144, 1}, {16, 9}, {8, 2}, {4, 2}},
	39: {{152, 1}, {76, 2}, {4, 19}, {4, 1}},
	40: {{160, 1}, {80, 2}, {40, 2}, {4, 10}},
	41: {{160, 1}, {80, 2}, {20, 4}, {4, 5}},
	42: {{160, 1}, {32, 5}, {16, 2}, {4, 4}},
	43: {{168, 1}, {84, 2}, {28, 3}, {4, 7}},
	44: {{176, 1}, {88, 2}, {44, 2}, {4, 11}},
	45: {{184, 1}, {92, 2}, {4, 23}, {4, 1}},
	46: {{192, 1}, {96, 2}, {48, 2}, {4, 12}},
	47: {{192, 1}, {96, 2}, {24, 4}, {4, 6}},
	48: {{192, 1}, {64, 3}, {16, 4}, {4, 4}},
	49: {{192, 1}, {24, 8}, {8, 3}, {4, 2}},
	50: {{208, 1}, {104, 2}, {52, 2}, {4, 13}},
	51: {{216, 1}, {108, 2}, {36, 3}, {4, 9}},
	52: {{224, 1}, {112, 2}, {56, 2}, {4, 14}},
	53: {{240, 1}, {120, 2}, {60, 2}, {4, 15}},
	54: {{240, 1}, {80, 3}, {20, 4}, {4, 5}},
	55: {{240, 1}, {48, 5}, {16, 3}, {8, 2}},
	56: {{240, 1}, {24, 10}, {12, 2}, {4, 3}},
	57: {{256, 1}, {128, 2}, {64, 2}, {4, 16}},
	58: {{256, 1}, {128, 2}, {32, 4}, {4, 8}},
	59: {{256, 1}, {16, 16}, {8, 2}, {4, 2}},
	60: {{264, 1}, {132, 2}, {44, 3}, {4, 11}},
	61: {{272, 1}, {136, 2}, {68, 2}, {4, 17}},
	62: {{272, 1}, {68, 4}, {4, 17}, {4, 1}},
	63: {{272, 1}, {16, 17}, {8, 2}, {4, 2}},
}

// srsBandwidth derives the PRBs an SRS resource sounds from the IEs
// that place it, TS 38.211 6.4.1.4.3: the sequence length
// M_sc,b = m_SRS,b N_sc^RB / K_TC with m_SRS,b "given by a selected row
// of Table 6.4.1.4.3-1 with b = B_SRS", the row "selected according to
// the index C_SRS"; with b_hop >= B_SRS "frequency hopping is disabled
// and the frequency position index n_b remains constant" and is
// n_b = floor(4 n_RRC / m_SRS,b) mod N_b; the frequency-domain starting
// position k_0 = n_shift N_sc^RB + ... + sum over b <= B_SRS of
// K_TC M_sc,b n_b, i.e. n_shift + sum m_SRS,b n_b in resource blocks.
// Returns the first RB and the width in RBs.
func srsBandwidth(cSRS, bSRS, bHop, nRRC, nShift int64) (start, size int64, err error) {
	if cSRS < 0 || cSRS >= int64(len(srsBandwidthTable)) {
		return 0, 0, fmt.Errorf("sib: c-SRS %d is outside TS 38.211 Table 6.4.1.4.3-1 (0..63)", cSRS)
	}
	if bSRS < 0 || bSRS > 3 {
		return 0, 0, fmt.Errorf("sib: b-SRS %d is outside 0..3", bSRS)
	}
	if bHop < bSRS {
		return 0, 0, fmt.Errorf("sib: b-hop %d < b-SRS %d enables SRS frequency hopping, which this projection does not place", bHop, bSRS)
	}
	row := srsBandwidthTable[cSRS]
	start = nShift
	for b := int64(0); b <= bSRS; b++ {
		m, n := row[b].m, row[b].n
		nb := (4 * nRRC / m) % n
		start += m * nb
	}
	return start, row[bSRS].m, nil
}

// N_sc^RB is 12 (TS 38.211 4.4.4.1), and 9.2.5.2 subtracts the four
// subcarriers PUCCH format 2 spends on DM-RS.
const pucchFormat2CtrlSubcarriers = 12 - 4

// A format-3 resource block carries UCI on all twelve subcarriers: its
// DM-RS takes whole symbols instead (TS 38.211 6.4.1.3.3.2).
const pucchFormat3CtrlSubcarriers = 12

// TS 38.213 9.2.5.2: "For PUCCH format 2, Qm = 2".
const pucchFormat2ModOrder = 2

// uciCRCBits is O_CRC. TS 38.212 6.3.1.2.2: "If the payload size A <=
// 11, CRC bits are not attached." 6.3.1.2.1 sets L to 6 bits for
// 12 <= A <= 19 and to 11 bits for A >= 20.
func uciCRCBits(a int64) int64 {
	switch {
	case a <= 11:
		return 0
	case a <= 19:
		return 6
	default:
		return 11
	}
}

// nrofPortsCount maps the CSI-RS-ResourceMapping nrofPorts index to a
// port count. TS 38.331: "nrofPorts ENUMERATED {p1,p2,p4,p8,p12,p16,
// p24,p32}".
var nrofPortsCount = [8]int64{1, 2, 4, 8, 12, 16, 24, 32}

// srBits is O_SR. TS 38.213 9.2.5.2: "O_SR a total number of SR bits.
// O_SR = 0 if there is no scheduling request bit; otherwise, O_SR =
// log2(K + 1) as described in clause 9.2.5.1" -- the ceiling is lost in
// the PDF extraction. K is the number of SR configurations that can be
// pending on the occasion, i.e. the length of
// schedulingRequestToAddModList.
func srBits(nrofSRConfigs int64) int64 {
	if nrofSRConfigs <= 0 {
		return 0
	}
	// TS 38.213 9.2.5.2: "O_SR = 0 if there is no scheduling request
	// bit", so the count starts at zero and climbs to ceil(log2(K+1)).
	bits := int64(0)
	for v := int64(1); v < nrofSRConfigs+1; v <<= 1 {
		bits++
	}
	return bits
}

// pucchLongCapacityX100 is what one resource block of a long PUCCH holds,
// scaled by 100 like the code-rate table: the subcarriers it gives UCI,
// the symbols left after DM-RS (TS 38.211 Table 6.4.1.3.3.2-1, generated),
// the modulation order that pi/2-BPSK halves, and the maximum code rate.
// 0 when the length is not one the table has.
func pucchLongCapacityX100(subcarriers, nrofSymbols, addDMRS, hopping, pi2BPSK, maxCodeRate int64) int64 {
	if maxCodeRate < 0 || maxCodeRate >= int64(len(pucchCodeRateX100)) || subcarriers <= 0 {
		return 0
	}
	row, ok := pucchFormat3DMRSSymbols[nrofSymbols]
	if !ok {
		return 0
	}
	idx := func(v int64) int {
		if v != 0 {
			return 1
		}
		return 0
	}
	uciSymbols := nrofSymbols - row[idx(addDMRS)][idx(hopping)]
	if uciSymbols <= 0 {
		return 0
	}
	modOrder := int64(2)
	if pi2BPSK != 0 {
		modOrder = 1
	}
	return subcarriers * uciSymbols * modOrder * pucchCodeRateX100[maxCodeRate]
}

// pucchFormat3MinPRBs is the same inequality for a format-3 resource
// (TS 38.213 9.2.5.2). Format 3 carries no DM-RS within a symbol, so all
// twelve subcarriers of a resource block carry UCI and the DM-RS cost is
// whole symbols (TS 38.211 Table 6.4.1.3.3.2-1, generated into
// pucchFormat3DMRSSymbols); pi/2-BPSK halves the modulation order. The
// count is then rounded up to a 2^a2 3^a3 5^a5 one, which is what a
// transform-precoded channel may use:
//
//	"For PUCCH format 3, if N_RB,min^PUCCH is not equal 2^a2 * 3^a3 * 5^a5"
//
// Returns 0 when the resource cannot carry the payload at all.
func pucchFormat3MinPRBs(oACK, oSR, oCSI, nrofSymbols, addDMRS, hopping, pi2BPSK, maxCodeRate int64) int64 {
	if maxCodeRate < 0 || maxCodeRate >= int64(len(pucchCodeRateX100)) {
		return 0
	}
	oUCI := oACK + oSR + oCSI
	total := oUCI + uciCRCBits(oUCI)
	per := pucchLongCapacityX100(pucchFormat3CtrlSubcarriers, nrofSymbols, addDMRS, hopping,
		pi2BPSK, maxCodeRate)
	if per <= 0 {
		return 0
	}
	prbs := (total*100 + per - 1) / per
	if prbs < 1 {
		prbs = 1
	}
	for prbs <= 16 && !prbsDFTOK(prbs) {
		prbs++
	}
	if prbs > 16 {
		return 0
	}
	return prbs
}

// slotFormatIndicator is the PDCCH-ServingCellConfig that tells the UE
// where to read the cell's slot format indication and which combination
// each SFI-index value names (TS 38.331 SlotFormatIndicator; TS 38.213
// 11.1.1). The combination is the cell's own pattern - one slot format
// per slot of the period, numbered by TS 38.213 Table 11.1.1-1
// (slotFormats, generated) - so what the UE is told and what the
// scheduler announces are one derivation. nil when the cell sends none.
func slotFormatIndicator(cfg RRCSetupConfig) *rrcgen.SetupReleasePDCCHServingCellConfig {
	if cfg.SFIPeriodSlots == 0 || len(cfg.SlotFormats) == 0 {
		return nil
	}
	pos := cfg.SFICombinationIdx
	comb := rrcgen.SlotFormatCombination{
		SlotFormatCombinationId: rrcgen.SlotFormatCombinationId(cfg.SFICombinationIdx),
		SlotFormats:             append([]int64(nil), cfg.SlotFormats...),
	}
	per := rrcgen.SlotFormatCombinationsPerCell{
		ServingCellId:          rrcgen.ServCellIndex(0),
		SubcarrierSpacing:      rrcgen.SubcarrierSpacing(cfg.SubcarrierSpacing),
		SlotFormatCombinations: []rrcgen.SlotFormatCombination{comb},
		PositionInDCI:          &pos,
	}
	return &rrcgen.SetupReleasePDCCHServingCellConfig{
		Present: rrcgen.SetupReleasePDCCHServingCellConfigPresentSetup,
		Setup: &rrcgen.PDCCHServingCellConfig{
			SlotFormatIndicator: &rrcgen.SetupReleaseSlotFormatIndicator{
				Present: rrcgen.SetupReleaseSlotFormatIndicatorPresentSetup,
				Setup: &rrcgen.SlotFormatIndicator{
					SfiRNTI:                    rrcgen.RNTIValue(cfg.SFIRNTI),
					DciPayloadSize:             cfg.SFIDCIPayloadBits,
					SlotFormatCombToAddModList: []rrcgen.SlotFormatCombinationsPerCell{per},
				},
			},
		},
	}
}

// slotFormatOf is the row of TS 38.213 Table 11.1.1-1 (slotFormats,
// generated) whose symbols are a slot's: downlink first, uplink last,
// flexible in between. -1 when the table has no such row.
func slotFormatOf(dlSymbols, ulSymbols int) int64 {
	if dlSymbols < 0 || ulSymbols < 0 || dlSymbols+ulSymbols > 14 {
		return -1
	}
	want := strings.Repeat("D", dlSymbols) + strings.Repeat("F", 14-dlSymbols-ulSymbols) +
		strings.Repeat("U", ulSymbols)
	for i, row := range slotFormats {
		if row == want {
			return int64(i)
		}
	}
	return -1
}

// pucchFormat4PRBs is 1 when a format-4 resource carries the payload and
// 0 when it does not: the block's twelve subcarriers are divided by the
// pre-DFT orthogonal cover code's length (TS 38.211 6.3.2.6), and the
// resource is one block (TS 38.331 PUCCH-format4 has no nrofPRBs), so
// there is no wider resource to fall back on.
func pucchFormat4PRBs(oACK, oSR, oCSI, nrofSymbols, addDMRS, hopping, pi2BPSK, occLength, maxCodeRate int64) int64 {
	if occLength != 2 && occLength != 4 {
		return 0
	}
	per := pucchLongCapacityX100(pucchFormat3CtrlSubcarriers/occLength, nrofSymbols, addDMRS, hopping,
		pi2BPSK, maxCodeRate)
	if per <= 0 {
		return 0
	}
	oUCI := oACK + oSR + oCSI
	if total := oUCI + uciCRCBits(oUCI); total*100 > per {
		return 0
	}
	return 1
}

// prbsDFTOK reports whether n is 2^a2 * 3^a3 * 5^a5.
func prbsDFTOK(n int64) bool {
	if n <= 0 {
		return false
	}
	for _, f := range []int64{2, 3, 5} {
		for n%f == 0 {
			n /= f
		}
	}
	return n == 1
}

// pucchFormat2MinPRBs is the smallest nrofPRBs that satisfies the
// 9.2.5.2 inequality for the given UCI. Returns 0 if maxCodeRate names
// the Reserved entry or nrofSymbols is not a legal PUCCH-format2 value,
// because there is then no answer to give.
func pucchFormat2MinPRBs(oACK, oSR, oCSI, nrofSymbols, maxCodeRate int64) int64 {
	if maxCodeRate < 0 || maxCodeRate >= int64(len(pucchCodeRateX100)) {
		return 0
	}
	// PUCCH-format2 nrofSymbols is INTEGER (1..2) in TS 38.331.
	if nrofSymbols < 1 || nrofSymbols > 2 {
		return 0
	}
	oUCI := oACK + oSR + oCSI
	total := oUCI + uciCRCBits(oUCI)
	// Capacity of one PRB, x100 to match the scaled code rate.
	per := pucchFormat2CtrlSubcarriers * nrofSymbols *
		pucchFormat2ModOrder * pucchCodeRateX100[maxCodeRate]
	if per <= 0 {
		return 0
	}
	// Ceiling division: the clause is <=, so a resource that holds
	// exactly the payload is enough.
	prbs := (total*100 + per - 1) / per
	// PUCCH-format2 nrofPRBs is INTEGER (1..16).
	if prbs < 1 {
		prbs = 1
	}
	if prbs > 16 {
		return 0
	}
	return prbs
}

// RRCSetupConfigFrom builds the dedicated configuration from the
// `rrc_dedicated:` block of the configuration file.
//
// Every operator-owned value the Msg4 RRCSetup and the CellGroupConfig
// carry arrives through here. None of them is written in this package
// any more: a literal in a builder is a value with no owner, and this
// they used to sit in a function called DefaultRRCSetupConfig, where
// "default" quietly meant "the only place
// it can live" for anyone who never opened the file.
//
// It REFUSES on an absent value rather than substituting one. A builder
// that fills a gap re-creates exactly the failure this removes -- a
// number in Go that the deployment believes it configured -- and the
// only moment an operator can still act on it is bring-up, so the error
// names every missing key at once.
//
// The exceptions are the two things that are NOT operator choices and so
// take no key: values 3GPP fixes (config.Registry classifies them
// OwnerDerived) and values computed from another value. csi_nrof_prbs is
// the second kind and is derived at the end of this function.
func RRCSetupConfigFrom(c config.RRCDedicatedConfig) (RRCSetupConfig, error) {
	if miss := c.Missing(); len(miss) > 0 {
		return RRCSetupConfig{}, fmt.Errorf(
			"rrc_dedicated: %d value(s) absent from the configuration, so "+
				"the RRCSetup cannot be built: %s", len(miss),
			strings.Join(miss, ", "))
	}
	s := RRCSetupConfig{
		fromConfig:    true,
		TransactionID: *c.TransactionID,
		SRPRB:         *c.SRPRB,
		SRNrofPRBs:    1,
		SRSym:         *c.SRSym,
		SRNrofSymbols: *c.SRNrofSymbols,
		SRFormat:      *c.SRFormat,
		// Overridden per UE by BuildCellGroupConfigForUE with the offset
		// the SCHEDULER chose for that C-RNTI; the configured value is
		// the cell-wide reference build only.
		SROffsetSlots: *c.SROffsetSlots,
		SRPeriodSlots: *c.SRPeriodSlots,
		// Mirrored by PUCCH_CSI_* in sched/gnb_pucch.h, which reads the
		// same pucch-csi-nrof-prbs this config pushes down, so the
		// resource the scheduler arms and the resource the UE is told
		// about are one number.
		CSIPRB:               *c.CSIPRB,
		CSIResources:         *c.CSIResources,
		CSIPRBStride:         *c.CSIPRBStride,
		CSINrofSymbols:       *c.CSINrofSymbols,
		CSIFormat:            *c.CSIFormat,
		CSIAddDMRS:           *c.CSIAddDMRS,
		CSIPi2BPSK:           *c.CSIPi2BPSK,
		CSIOCCLength:         *c.CSIOCCLength,
		CSIOCCIndex:          *c.CSIOCCIndex,
		SFIRNTI:              *c.SFIRNTI,
		SFIPeriodSlots:       *c.SFIPeriodSlots,
		SFIOffsetSlots:       *c.SFIOffsetSlots,
		SFIDCIPayloadBits:    *c.SFIDCIPayloadBits,
		SFICombinationIdx:    *c.SFICombinationIdx,
		CSIMaxCodeRate:       *c.CSIMaxCodeRate,
		CSIReportPeriodSlots: *c.CSIReportPeriodSlots,
		CSIReportOffsetSlots: *c.CSIReportOffsetSlots,
		// The same fact as the scheduler's dl_max_layers: odu/cmd/odu
		// sets both from one configured value.
		DLMaxLayers: *c.DLMaxLayers,
		// How many CSI-RS resources buildSetupCSIMeas emits and how many
		// SR configurations schedulingRequestToAddModList carries. The
		// builder writes one of each and TestCSIResourceCountMatchesConfig
		// holds the config and the builder together.
		CSIRSNrofResources: *c.CSIRSNrofResources,
		NrofSRConfigs:      *c.NrofSRConfigs,
		// O_ACK: the ONLY 9.2.5.2 payload term no clause fixes. How many
		// HARQ-ACK bits the gNB multiplexes onto the CSI resource follows
		// from the codebook it schedules, so it is policy and is stated
		// in the file rather than guessed here.
		HARQACKBits:               *c.HARQACKBits,
		SRSSequenceID:             *c.SRSSequenceID,
		SRSCSRS:                   *c.SRSCSRS,
		SRSNrofPorts:              *c.SRSNrofPorts,
		SRSGroupOrSequenceHopping: *c.SRSGroupOrSequenceHopping,
		SRSUsage:                  *c.SRSUsage,
		Coreset1FreqDomain:        *c.Coreset1FreqDomain,
		Coreset1Duration:          *c.Coreset1Duration,
		PDCCHDciFormats:           *c.PDCCHDciFormats,
		SearchSpaceAL4Candidates:  *c.SearchSpaceAL4Candidates,
		PrecoderGranularity:       *c.PrecoderGranularity,
		RLCTPollRetransmit:        *c.RLCTPollRetransmit,
		RLCPollPDU:                *c.RLCPollPDU,
		RLCPollByte:               *c.RLCPollByte,
		RLCMaxRetxThreshold:       *c.RLCMaxRetxThreshold,
		RLCTReassembly:            *c.RLCTReassembly,
		RLCTStatusProhibit:        *c.RLCTStatusProhibit,
		LCPPriority:               *c.LCPPriority,
		LCPPrioritisedBitRate:     *c.LCPPrioritisedBitRate,
		LCPBucketSizeDuration:     *c.LCPBucketSizeDuration,
		SRTransMax:                *c.SRTransMax,
		PeriodicBSRTimer:          *c.PeriodicBSRTimer,
		RetxBSRTimer:              *c.RetxBSRTimer,
		PHRPeriodicTimer:          *c.PHRPeriodicTimer,
		PHRProhibitTimer:          *c.PHRProhibitTimer,
		PHRTxPowerFactorChange:    *c.PHRTxPowerFactorChange,
		PHRModeOtherCG:            *c.PHRModeOtherCG,
		PDSCHHARQACKCodebook:      *c.PDSCHHARQACKCodebook,
		PDSCHResourceAllocation:   *c.PDSCHResourceAllocation,
		PDSCHBundleSize:           *c.PDSCHBundleSize,
		RBGSize:                   *c.RBGSize,
		PUCCHClosedLoopIndex:      *c.PUCCHClosedLoopIndex,
		PUCCHDeltaFFormat0:        *c.PUCCHDeltaFFormat0,
		PUCCHDeltaFFormat2:        *c.PUCCHDeltaFFormat2,
		PUCCHP0Value:              *c.PUCCHP0Value,
		PUCCHP0:                   *c.PUCCHP0,
		PUSCHResourceAllocation:   *c.PUSCHResourceAllocation,
		PUSCHRBGSize:              orZero(c.PUSCHRBGSize),
		PUSCHCodebookSubset:       *c.PUSCHCodebookSubset,
		PUSCHMaxRank:              *c.PUSCHMaxRank,
		UCIOnPUSCHScaling:         *c.UCIOnPUSCHScaling,
		BetaOffsetACKIndex1:       *c.BetaOffsetACKIndex1,
		BetaOffsetACKIndex2:       *c.BetaOffsetACKIndex2,
		BetaOffsetACKIndex3:       *c.BetaOffsetACKIndex3,
		BetaOffsetCSIPart1Index1:  *c.BetaOffsetCSIPart1Index1,
		BetaOffsetCSIPart1Index2:  *c.BetaOffsetCSIPart1Index2,
		BetaOffsetCSIPart2Index1:  *c.BetaOffsetCSIPart2Index1,
		BetaOffsetCSIPart2Index2:  *c.BetaOffsetCSIPart2Index2,

		CSIRSNrofPorts:                 *c.CSIRSNrofPorts,
		CSICodebookMode:                *c.CSICodebookMode,
		CSICodebookN1:                  *c.CSICodebookN1,
		CSICodebookN2:                  *c.CSICodebookN2,
		CSIRSCdmType:                   *c.CSIRSCdmType,
		CSIRSPowerControlOffset:        *c.CSIRSPowerControlOffset,
		CSIRSStartingRB:                *c.CSIRSStartingRB,
		CSIReportResourceType:          *c.CSIReportResourceType,
		CSITimeRestrictionChannel:      *c.CSITimeRestrictionChannel,
		CSITimeRestrictionInterference: *c.CSITimeRestrictionInterference,
		CSISubbandSize:                 *c.CSISubbandSize,

		SchedulingRequestID:     *c.SchedulingRequestID,
		FirstActiveDLBWPId:      *c.FirstActiveDLBWPId,
		DLBWPStart:              orZero(c.DLBWPStart),
		DLBWPSize:               orZero(c.DLBWPSize),
		ULBWPStart:              orZero(c.ULBWPStart),
		ULBWPSize:               orZero(c.ULBWPSize),
		ULBWP2Start:             orZero(c.ULBWP2Start),
		ULBWPId:                 orZero(c.ULBWPId),
		ULBWP2Id:                orZero(c.ULBWP2Id),
		BWPSwitchDelaySlots:     orZero(c.BWPSwitchDelaySlots),
		FirstActiveULBWPId:      *c.FirstActiveULBWPId,
		TAGId:                   *c.TAGId,
		TAGTimeAlignmentTimer:   *c.TAGTimeAlignmentTimer,
		DRX:                     drxOf(c.DRX),
		PTRSDL:                  ptrsOf(c.PTRSDL),
		PTRSUL:                  ptrsOf(c.PTRSUL),
		PDSCHMCSTable:           *c.PDSCHMCSTable,
		PUSCHMCSTable:           *c.PUSCHMCSTable,
		PUSCHTransformPrecoder:  *c.PUSCHTransformPrecoder,
		PUSCHTpPi2BPSK:          *c.PUSCHTpPi2BPSK,
		PUSCHMCSTableTP:         *c.PUSCHMCSTableTransformPrecoder,
		CSICQITable:             *c.CSICQITable,
		Coreset1ID:              *c.Coreset1ID,
		PUCCHPathlossRefRSId:    *c.PUCCHPathlossRefRSId,
		PUCCHP0Id:               *c.PUCCHP0Id,
		PUSCHPathlossRefRSId:    *c.PUSCHPathlossRefRSId,
		SpatialRelationSSBIndex: *c.SpatialRelationSSBIndex,
		LCPLogicalChannelGroup:  *c.LCPLogicalChannelGroup,

		RLCSNFieldLength:                      *c.RLCSNFieldLength,
		PDSCHNrofHARQProcesses:                *c.PDSCHNrofHARQProcesses,
		PDSCHDMRSAdditionalPosition:           *c.PDSCHDMRSAdditionalPosition,
		PDSCHDMRSType:                         *c.PDSCHDMRSType,
		PDSCHDMRSMaxLength:                    *c.PDSCHDMRSMaxLength,
		DCIHARQProcessBits:                    *c.DCIHARQProcessBits,
		DLHARQFeedbackDisabled:                c.DLHARQFeedbackDisabled,
		ULHARQMode:                            c.ULHARQMode,
		PUSCHTxConfig:                         *c.PUSCHTxConfig,
		PowerControlAlpha:                     *c.PowerControlAlpha,
		SRSAperiodicTrigger:                   *c.SRSAperiodicTrigger,
		SRSSlotOffset:                         *c.SRSSlotOffset,
		SRSP0:                                 *c.SRSP0,
		SS5AL2Candidates:                      *c.SS5AL2Candidates,
		SS5AL4Candidates:                      *c.SS5AL4Candidates,
		SS5AL1Candidates:                      *c.SS5AL1Candidates,
		SS5AL8Candidates:                      *c.SS5AL8Candidates,
		SS5AL16Candidates:                     *c.SS5AL16Candidates,
		DedicatedSearchSpaceMonitoringSymbols: *c.DedicatedSearchSpaceMonitoringSymbols,
		DedicatedSearchSpaceMonitoringSlots:   *c.DedicatedSearchSpaceMonitoringSlots,
		DedicatedSearchSpaceMonitoringOffset:  *c.DedicatedSearchSpaceMonitoringOffset,
		CSIRSPowerControlOffsetSS:             *c.CSIRSPowerControlOffsetSS,
		CSIRSNrofRBs:                          *c.CSIRSNrofRBs,
		CSIRSSymbol:                           *c.CSIRSSymbol,
		CSIRSPeriodSlots:                      *c.CSIRSPeriodSlots,
		TRSConfigured:                         *c.TRSConfigured,
		TRSFirstSymbol:                        *c.TRSFirstSymbol,
		TRSPeriodSlots:                        *c.TRSPeriodSlots,
		TRSOffsetSlots:                        *c.TRSOffsetSlots,
		TRSStartingRB:                         *c.TRSStartingRB,
		TRSNrofRBs:                            *c.TRSNrofRBs,
		TRSFreqDomainAllocBits:                *c.TRSFreqDomainAllocBits,
		PRSConfigured:                         *c.PRSConfigured,
		PRSNumSymbols:                         *c.PRSNumSymbols,
		PRSCombSize:                           *c.PRSCombSize,
		PRSCombOffset:                         *c.PRSCombOffset,
		PRSFirstSymbol:                        *c.PRSFirstSymbol,
		PRSNumRBs:                             *c.PRSNumRBs,
		PRSStartRB:                            *c.PRSStartRB,
		PRSPeriod:                             *c.PRSPeriod,
		PRSSlotOffset:                         *c.PRSSlotOffset,
		PRSResSlotOffset:                      *c.PRSResSlotOffset,
		PRSRep:                                *c.PRSRep,
		PRSGap:                                *c.PRSGap,
		PRSNID:                                *c.PRSNID,
		PRSPowerOffset:                        *c.PRSPowerOffset,
		CSIRSOffsetSlots:                      *c.CSIRSOffsetSlots,
		CSIRSScramblingID:                     *c.CSIRSScramblingID,
		CSIRSFreqDomainRow:                    *c.CSIRSFreqDomainRow,
		CSIRSFreqDomainBitmap:                 *c.CSIRSFreqDomainBitmap,
		CSIRSDensity:                          *c.CSIRSDensity,
		CSICQIFormatIndicator:                 *c.CSICQIFormatIndicator,
	}
	if c.SRNrofPRBs != nil {
		if *c.SRNrofPRBs < 1 {
			return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated.sr_nrof_prbs %d: a pool holds at least one PRB", *c.SRNrofPRBs)
		}
		s.SRNrofPRBs = *c.SRNrofPRBs
	}

	// TS 38.331 section 6.3.2 gives these network-supplied values
	// constrained INTEGERs or named CHOICE arms. Reject invalid input at
	// configuration projection, before an ASN.1 marshal can obscure which
	// deployment key was wrong.
	if s.CSIRSSymbol < 0 || s.CSIRSSymbol > 13 {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated.csi_rs_symbol %d is outside TS 38.331 firstOFDMSymbolInTimeDomain 0..13", s.CSIRSSymbol)
	}
	if s.SchedulingRequestID < 0 || s.SchedulingRequestID > 7 {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated.scheduling_request_id %d is outside TS 38.331 SchedulingRequestId 0..7", s.SchedulingRequestID)
	}
	if s.CSIRSScramblingID < 0 || s.CSIRSScramblingID > 1023 {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated.csi_rs_scrambling_id %d is outside TS 38.331 ScramblingId 0..1023", s.CSIRSScramblingID)
	}
	if _, err := schedulingRequestPeriodicityAndOffset(s.SRPeriodSlots, s.SROffsetSlots); err != nil {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated: %w", err)
	}
	if _, err := csiResourcePeriodicityAndOffset(s.CSIRSPeriodSlots, s.CSIRSOffsetSlots); err != nil {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated: %w", err)
	}
	if _, err := csiReportPeriodicityAndOffset(s.CSIReportPeriodSlots, s.CSIReportOffsetSlots); err != nil {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated: %w", err)
	}
	if _, err := searchSpaceOn(4, s.SearchSpaceAL4Candidates,
		s.DedicatedSearchSpaceMonitoringSymbols, s.DedicatedSearchSpaceMonitoringSlots,
		s.DedicatedSearchSpaceMonitoringOffset); err != nil {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated SearchSpace#4: %w", err)
	}
	if _, err := searchSpaceOn(5, s.SS5AL4Candidates,
		s.DedicatedSearchSpaceMonitoringSymbols, s.DedicatedSearchSpaceMonitoringSlots,
		s.DedicatedSearchSpaceMonitoringOffset); err != nil {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated SearchSpace#5: %w", err)
	}
	// TS 38.331 nrofCandidates: each level ENUMERATED {n0, n1, n2, n3, n4,
	// n5, n6, n8}, carried as its index 0..7.
	for _, lv := range []struct {
		name string
		idx  int64
	}{{"aggregationLevel1", s.SS5AL1Candidates}, {"aggregationLevel2", s.SS5AL2Candidates},
		{"aggregationLevel8", s.SS5AL8Candidates}, {"aggregationLevel16", s.SS5AL16Candidates}} {
		if lv.idx < 0 || lv.idx > 7 {
			return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated SearchSpace#5 %s candidate index %d is outside TS 38.331 range 0..7", lv.name, lv.idx)
		}
	}
	// nrofPRBs is not configuration: it is whatever TS 38.213 9.2.5.2
	// requires for the UCI above. Deriving it here means adding a term
	// to the payload cannot leave the resource silently too small,
	// which is exactly how it came to be too small before.
	csi, err := csiReportWidths(s)
	if err != nil {
		return RRCSetupConfig{}, fmt.Errorf("rrc_dedicated CSI report: %w", err)
	}
	s.CSIPart2Bits = csi.part2
	if s.CSIFormat == 4 {
		// Format 4 is one resource block; the pre-DFT orthogonal cover
		// code leaves it 12 / occ-Length subcarriers for UCI, so the
		// payload either fits in that block or the resource is wrong.
		s.CSINrofPRBs = pucchFormat4PRBs(s.HARQACKBits, srBits(s.NrofSRConfigs), csi.total,
			s.CSINrofSymbols, s.CSIAddDMRS, 1, s.CSIPi2BPSK, s.CSIOCCLength, s.CSIMaxCodeRate)
	} else if s.CSIFormat == 3 {
		// Intra-slot frequency hopping is the scheduler_radio policy's,
		// not this block's, and it can only cost a four-symbol resource
		// one more DM-RS symbol (TS 38.211 Table 6.4.1.3.3.2-1), so the
		// width is derived for the hopping case: it is never too small
		// for the resource the cell ends up arming.
		s.CSINrofPRBs = pucchFormat3MinPRBs(s.HARQACKBits, srBits(s.NrofSRConfigs), csi.total,
			s.CSINrofSymbols, s.CSIAddDMRS, 1, s.CSIPi2BPSK, s.CSIMaxCodeRate)
	} else {
		s.CSINrofPRBs = pucchFormat2MinPRBs(s.HARQACKBits,
			srBits(s.NrofSRConfigs),
			csi.total,
			s.CSINrofSymbols, s.CSIMaxCodeRate)
	}
	return s, nil
}

// RadioResourcePolicy is the third, explicit input to the scheduler-radio
// projection. Local contains only implementation/deployment choices; Cell and
// DRBLCIDOffset carry facts already resolved or validated by their owners.
type RadioResourcePolicy struct {
	Local         config.SchedulerRadioPolicy
	Cell          cell.Params
	DRBLCIDOffset uint8
}

// prachRBWidth transcribes N_RB^RA of TS 38.211 Table 6.3.3.2-1 for the
// short preamble sequence (L_RA = 139): the PRBs one PRACH occasion
// occupies, by PRACH subcarrier spacing (Δf_RA = 15 << muRA kHz) and
// PUSCH subcarrier spacing (15 << muPUSCH kHz). seqLen is the SCF
// prach-SequenceLength (0 = long, 1 = short); the long sequences pair
// with 1.25 / 5 kHz, which have no mu, and are not covered. The C
// scheduler's mac_prach_rb_width is the same table.
func prachRBWidth(seqLen, muRA, muPUSCH uint8) (int64, bool) {
	if seqLen != 1 {
		return 0, false
	}
	switch [2]uint8{muRA, muPUSCH} {
	case [2]uint8{0, 0}:
		return 12, true
	case [2]uint8{0, 1}:
		return 6, true
	case [2]uint8{0, 2}:
		return 3, true
	case [2]uint8{1, 0}:
		return 24, true
	case [2]uint8{1, 1}:
		return 12, true
	case [2]uint8{1, 2}:
		return 6, true
	case [2]uint8{2, 0}:
		return 48, true
	case [2]uint8{2, 1}:
		return 24, true
	case [2]uint8{2, 2}:
		return 12, true
	}
	return 0, false
}

// commonPUCCHPRBSpan gives the lowest PRB and the PRB count of the
// lower-edge block of the common PUCCH resource set in TS 38.213
// Table 9.2.1-1 row `row`, for an initial UL BWP of `n` PRBs: PRBs
// RB_BWP^offset + floor(r_PUCCH / N_CS) for r_PUCCH = 0..7 (TS 38.213
// 9.2.1); r_PUCCH = 8..15 use the same block mirrored at the upper
// edge. Row 15's offset is floor(N_BWP^size / 4). Offsets and N_CS
// (the size of the initial cyclic shift set) are the table's columns.
func commonPUCCHPRBSpan(row, n int64) (lo, span int64, ok bool) {
	type entry struct{ offset, nCS int64 }
	rows := [16]entry{
		{0, 2}, {0, 3}, {3, 3}, {0, 2}, {0, 4}, {2, 4}, {4, 4}, {0, 2},
		{0, 4}, {2, 4}, {4, 4}, {0, 2}, {0, 4}, {2, 4}, {4, 4}, {-1, 4},
	}
	if row < 0 || row > 15 || n <= 0 {
		return 0, 0, false
	}
	offset := rows[row].offset
	if offset < 0 {
		offset = n / 4
	}
	return offset, 7/rows[row].nCS + 1, true
}

// decodeTimeDomainSLIV transcribes the checked-in TS 38.214 V19.4.0
// section 5.1.2.1 definition: for normal CP, SLIV is 14*(L-1)+S when
// L-1<=7, otherwise 14*(14-L+1)+(14-1-S), with 0<L<=14-S.
func decodeTimeDomainSLIV(sliv int64) (start, count int64, err error) {
	for s := int64(0); s < 14; s++ {
		for l := int64(1); l <= 14-s; l++ {
			got := int64(14)*(l-1) + s
			if l-1 > 7 {
				got = int64(14)*(14-l+1) + (14 - 1 - s)
			}
			if got == sliv {
				return s, l, nil
			}
		}
	}
	return 0, 0, fmt.Errorf("SLIV %d does not encode a normal-CP start/length", sliv)
}

func timeDomainShape(rows []TimeDomainAlloc, index int64, name string) (int64, int64, error) {
	if index < 0 || index >= int64(len(rows)) {
		return 0, 0, fmt.Errorf("%s=%d has no configured SIB1 time-domain row", name, index)
	}
	row := rows[index]
	if row.MappingType != 0 {
		return 0, 0, fmt.Errorf(
			"%s selects mapping_type=%d; the current OAI scheduler adapter implements mapping type A (0)",
			name, row.MappingType)
	}
	// TS 38.214 5.1.2.1: the PDSCH slot is the PDCCH's plus K0; every
	// builder puts the PDSCH in the PDCCH's slot, so only K0 = 0 is what
	// the UE and the scheduler agree on.
	if row.K0 != nil && *row.K0 != 0 {
		return 0, 0, fmt.Errorf("%s row %d has k0=%d; the scheduler places a PDSCH in its PDCCH's slot (K0 0, TS 38.214 5.1.2.1)",
			name, index, *row.K0)
	}
	start, count, err := decodeTimeDomainSLIV(row.StartSymbolAndLength)
	if err != nil {
		return 0, 0, fmt.Errorf("%s row %d: %w", name, index, err)
	}
	return start, count, nil
}

// specialSlotPDSCHRow projects the PDSCH row of the special slot. TS
// 38.213 clause 11.1: the special slot's first nrofDownlinkSymbols symbols
// are downlink, so a PDSCH fits there when a row of the
// pdsch-TimeDomainAllocationList the UE holds ends inside them (TS 38.214
// clause 5.1.2.1: the DCI's time domain resource assignment selects the
// row, whatever the slot). Of the mapping type A rows that fit the most
// downlink symbols any special slot of the pattern has, the longest is
// taken; its DM-RS positions follow its own duration (TS 38.211 Tables
// 7.4.1.1.2-3 / -4), pos2 under DCI format 1_0 and the dedicated
// dmrs-AdditionalPosition under 1_1 (TS 38.214 5.1.6.2). No row inside
// the downlink symbols: num-symbols 0, and the special slot carries no
// PDSCH.
func specialSlotPDSCHRow(out map[string]int64, rows []TimeDomainAlloc, c cell.Params, cfg RRCSetupConfig) error {
	for _, k := range []string{"dl-special-time-domain-assignment", "dl-special-start-symbol", "dl-special-num-symbols",
		"dl-special-dmrs-symb-pos", "dl-special-dedicated-dmrs-symb-pos", "dl-special-dedicated-dmrs2-symb-pos"} {
		out[k] = 0
	}
	dlSymbols := c.SlotDLSymbols
	if len(dlSymbols) == 0 {
		dlSymbols = cell.DLSymbolsPerSlot(c.SlotConfig, int(c.SlotsPerPeriod))
	}
	var most int64
	for slot, d := range dlSymbols {
		if slot < len(c.SlotDir) && c.SlotDir[slot] == cell.SlotFlexible && int64(d) > most {
			most = int64(d)
		}
	}
	if most == 0 {
		return nil
	}
	best, bestStart, bestCount := int64(-1), int64(0), int64(0)
	for i, row := range rows {
		if row.MappingType != 0 {
			continue
		}
		start, count, err := decodeTimeDomainSLIV(row.StartSymbolAndLength)
		if err != nil || start+count > most || count <= bestCount {
			continue
		}
		best, bestStart, bestCount = int64(i), start, count
	}
	if best < 0 {
		return nil
	}
	common, ok := pdschDMRSSymbolMask(c.DMRSTypeAPosition, bestStart, bestCount)
	if !ok {
		return nil
	}
	ded, ok := pdschDMRSSymbolMaskAddPos(c.DMRSTypeAPosition, bestStart, bestCount, cfg.PDSCHDMRSAdditionalPosition)
	if !ok {
		return nil
	}
	var ded2 int64
	if cfg.PDSCHDMRSMaxLength == 2 {
		if ded2, ok = pdschDMRSSymbolMaskDouble(c.DMRSTypeAPosition, bestStart, bestCount, cfg.PDSCHDMRSAdditionalPosition); !ok {
			return nil
		}
	}
	// Every DM-RS symbol lies inside the row (a front-loaded DM-RS at l0
	// before the row's first symbol is not a mapping type A allocation the
	// tables cover: TS 38.211 7.4.1.1.2 has l0 inside the allocation).
	rowMask := ((int64(1) << uint(bestStart+bestCount)) - 1) &^ ((int64(1) << uint(bestStart)) - 1)
	if common&^rowMask != 0 || ded&^rowMask != 0 || ded2&^rowMask != 0 {
		return nil
	}
	out["dl-special-time-domain-assignment"] = best
	out["dl-special-start-symbol"] = bestStart
	out["dl-special-num-symbols"] = bestCount
	out["dl-special-dmrs-symb-pos"] = common
	out["dl-special-dedicated-dmrs-symb-pos"] = ded
	out["dl-special-dedicated-dmrs2-symb-pos"] = ded2
	return nil
}

// MaxPUSCHRows is TS 38.331 maxNrofUL-Allocations, the length bound of
// PUSCH-TimeDomainResourceAllocationList; MaxSSBBlocks is the FR1
// candidate bound of TS 38.213 clause 4.1 (L_max at most 8 for cases
// A, B and C). Both size the fixed-width policy keys the C boundary
// carries.
const (
	MaxPUSCHRows = 16
	MaxSSBBlocks = 8
)

// puschRowsShape decodes every broadcast PUSCH row and requires one
// symbol shape across the list.
func puschRowsShape(rows []TimeDomainAlloc) (int64, int64, error) {
	if len(rows) == 0 || len(rows) > MaxPUSCHRows {
		return 0, 0, fmt.Errorf(
			"sib1.pusch_time_domain_allocations carries %d rows; TS 38.331 allows 1..%d", len(rows), MaxPUSCHRows)
	}
	start, count, err := timeDomainShape(rows, 0, "sib1.pusch_time_domain_allocations")
	if err != nil {
		return 0, 0, err
	}
	for i := 1; i < len(rows); i++ {
		s, c, err := timeDomainShape(rows, int64(i), "sib1.pusch_time_domain_allocations")
		if err != nil {
			return 0, 0, err
		}
		if s != start || c != count {
			return 0, 0, fmt.Errorf(
				"sib1.pusch_time_domain_allocations[%d] has symbols [%d,%d) but row 0 has [%d,%d); the scheduler arms one PUSCH symbol shape for every row it selects",
				i, s, s+c, start, start+count)
		}
	}
	return start, count, nil
}

// broadcastOccasionAt reports whether slot-of-frame `slot` ever carries
// an SS/PBCH block or a Type0-PDCCH occasion of the resolved cell,
// naming the block's position j and the occasion kind when it does.
func broadcastOccasionAt(c cell.Params, slot int64) (int, string, bool) {
	spf := int64(c.SlotsPerFrame)
	meets := func(period, offset int64) bool {
		g := gcd(period, spf)
		return ((slot-offset)%g+g)%g == 0
	}
	for j := range c.SSBIndices {
		if meets(int64(c.SSBPeriodSlots), int64(c.SSBSlots[j])) {
			return j, "SS/PBCH block", true
		}
		if meets(int64(c.SIB1PeriodSlots), int64(c.SIB1Slots[j])) {
			return j, "Type0-PDCCH (SIB1)", true
		}
	}
	return 0, "", false
}

func gcd(a, b int64) int64 {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

// MinPUSCHK2 is the smallest k2 of the pushed PUSCH ladder: the earliest
// slot after a DCI the scheduler can ever arm a PUSCH reception in.
func MinPUSCHK2(policy map[string]int64) (int64, bool) {
	n := policy["pusch-tda-count"]
	if n <= 0 || n > MaxPUSCHRows {
		return 0, false
	}
	min := policy["pusch-k2-0"]
	for i := int64(1); i < n; i++ {
		if k2 := policy[fmt.Sprintf("pusch-k2-%d", i)]; k2 < min {
			min = k2
		}
	}
	return min, true
}

func commonMonitoringStart(mask uint64) (int64, error) {
	if mask == 0 || mask&^uint64(0x3fff) != 0 || mask&(mask-1) != 0 {
		return 0, fmt.Errorf(
			"sib1.searchspace_monitoring_symbols=%#x must select exactly one of 14 start symbols for the current scheduler adapter",
			mask)
	}
	for symbol := int64(0); symbol < 14; symbol++ {
		if mask&(uint64(1)<<uint(13-symbol)) != 0 {
			return symbol, nil
		}
	}
	panic("unreachable: validated 14-bit one-hot monitoring-symbol mask")
}

func dmrsWithin(name string, mask, start, count int64) error {
	if mask <= 0 || mask > 0x3fff {
		return fmt.Errorf("%s=%#x must be a non-empty 14-bit mask", name, mask)
	}
	used := ((int64(1) << uint(count)) - 1) << uint(start)
	if mask&^used != 0 {
		return fmt.Errorf("%s=%#x lies outside configured symbols [%d,%d)",
			name, mask, start, start+count)
	}
	return nil
}

// msg3DeltaSlots is the additional delay for a first Msg3 PUSCH scheduled by
// a RAR. The values transcribe local TS 38.214 V19.4.0 clause 6.1.2.1.1,
// Table 6.1.2.1.1-5. Keeping the table next to the final RAR/K2/TDD
// coherence check makes an invalid deployment fail before any radio state is
// installed; mac_msg3_delta in the C data plane applies the same table when
// the live absolute target is calculated.
func msg3DeltaSlots(mu uint8) (int64, bool) {
	switch mu {
	case 0:
		return 2, true
	case 1:
		return 3, true
	case 2:
		return 4, true
	case 3:
		return 6, true
	case 5:
		return 24, true
	case 6:
		return 48, true
	default:
		return 0, false
	}
}

// msg3DMRSSymbolMask transcribes the mapping-type-A/pos2 column of local
// TS 38.211 V19.4.0 Table 6.4.1.1.3-3 for single-symbol PUSCH DM-RS with
// intra-slot frequency hopping disabled. Msg3 has no UE-dedicated PUSCH
// configuration, so the UE applies dmrs-AdditionalPosition=pos2. l0 is the
// MIB-owned dmrs-TypeA-Position (pos2 or pos3). This is derived here instead
// of accepting an unrelated local bitmap that can disagree with the UE.
func msg3DMRSSymbolMask(dmrsTypeAPosition uint8, duration int64) (int64, bool) {
	if dmrsTypeAPosition > 1 || duration < 4 || duration > 14 {
		return 0, false
	}
	positions := []int64{2 + int64(dmrsTypeAPosition)}
	switch {
	case duration <= 7:
	case duration <= 9:
		positions = append(positions, 7)
	case duration <= 12:
		positions = append(positions, 6, 9)
	default:
		positions = append(positions, 7, 11)
	}
	var mask int64
	for _, symbol := range positions {
		mask |= int64(1) << uint(symbol)
	}
	return mask, true
}

// pdschDMRSSymbolMask transcribes the mapping-type-A/pos2 column of local
// TS 38.211 V19.4.0 Table 7.4.1.1.2-3 for single-symbol PDSCH DM-RS. Clause
// 7.4.1.1.2: for mapping type A "l is defined relative to the start of the
// slot", "l0 = 3 if the higher-layer parameter dmrs-TypeA-Position is equal
// to 'pos3' and l0 = 2 otherwise", and l_d "is the duration between the
// first OFDM symbol of the slot and the last OFDM symbol of the scheduled
// PDSCH resources in the slot". Local TS 38.214 V19.4.0 clause 5.1.6.2: a
// PDSCH scheduled by DCI format 1_0 without a dedicated DMRS configuration
// (SIB1, RAR, Msg4, and the DL data this scheduler sends with 1_0) makes
// the UE "assume dmrs-AdditionalPosition='pos2' and up to two additional
// single-symbol DM-RS present in a slot according to the PDSCH duration
// indicated in the DCI". The UE therefore derives the DM-RS symbols from
// the scheduled start/length alone; the gNB must place them identically.
func pdschDMRSSymbolMask(dmrsTypeAPosition uint8, start, count int64) (int64, bool) {
	// TS 38.214 5.1.6.2: DCI format 1_0, or before the dedicated DM-RS
	// configuration, assumes dmrs-AdditionalPosition = pos2.
	return pdschDMRSSymbolMaskAddPos(dmrsTypeAPosition, start, count, 2)
}

// pdschDMRSSymbolMaskAddPos is TS 38.211 Table 7.4.1.1.2-3, "PDSCH DM-RS
// positions l for single-symbol DM-RS", PDSCH mapping type A, for the
// configured dmrs-AdditionalPosition (0..3): l_d counts from the first
// symbol of the slot to the last scheduled symbol, l0 is
// dmrs-TypeA-Position, and l1 = 11 (the table's l1 for l_d 13 and 14
// without lte-CRS-ToMatchAround). DCI format 1_1 uses the position the
// UE's PDSCH-Config carries (TS 38.214 5.1.6.2).
func pdschDMRSSymbolMaskAddPos(dmrsTypeAPosition uint8, start, count, addPos int64) (int64, bool) {
	ld := start + count // first symbol of the slot .. last scheduled symbol
	if dmrsTypeAPosition > 1 || count < 1 || ld < 3 || ld > 14 || addPos < 0 || addPos > 3 {
		return 0, false
	}
	l0 := 2 + int64(dmrsTypeAPosition)
	positions := []int64{l0}
	switch {
	case ld <= 7:
	case ld <= 9:
		if addPos >= 1 {
			positions = append(positions, 7)
		}
	case ld <= 12:
		switch {
		case addPos == 1:
			positions = append(positions, 9)
		case addPos == 2 || (addPos == 3 && ld <= 11):
			positions = append(positions, 6, 9)
		case addPos == 3:
			positions = append(positions, 5, 8, 11)
		}
	default: // 13, 14
		switch addPos {
		case 1:
			positions = append(positions, 11)
		case 2:
			positions = append(positions, 7, 11)
		case 3:
			positions = append(positions, 5, 8, 11)
		}
	}
	var mask int64
	for _, symbol := range positions {
		mask |= int64(1) << uint(symbol)
	}
	return mask, true
}

// RadioResourcesToUEConfig resolves every gnb_radio_cfg member from three
// non-overlapping owners: RRC/SIB1 for values signalled to the UE, the resolved
// cell for derived geometry, and SchedulerRadioPolicy for genuinely local
// scheduler/PHY choices. No owner supplies a fallback for another.
// ueSpecificSearchSpace projects the UE-specific search space and the
// DCI 0_1 / 1_1 field widths of this cell's RRCSetup to the scheduler.
//
// Widths per TS 38.212 7.3.1.1.2 (format 0_1) and 7.3.1.2.2 (format
// 1_1) for the IEs buildSetupDLBWP / buildSetupULBWP emit: one DL and
// one UL BWP (bandwidth part indicator 0 bits), resource allocation
// type 1 (log2(N(N+1)/2) bits over the active BWP), the common
// pdsch/pusch-TimeDomainAllocationList (log2(I) bits, TS 38.214
// Table 5.1.2.1.1-1 / 6.1.2.1.1-1: pdsch-Config / pusch-Config carry no
// list of their own), no interleaved VRB-to-PRB mapping, static PRB
// bundling, no rate-match pattern groups, no ZP CSI-RS sets, one
// codeword, 16 HARQ processes (4 bits), the configured HARQ-ACK codebook
// (dynamic: 2-bit counter DAI; semiStatic: 0 bits in 1_1, 1 bit in
// 0_1), dl-DataToUL-ACK with len(list) entries (log2 bits), antenna
// ports per Tables 7.3.1.2.2-1/2/3/4 for the configured dmrs-Type and
// maxLength (4, 5, 5 or 6 bits) and Table 7.3.1.1.2-8 (3 bits), the
// second transport block's MCS/NDI/RV (8 bits) when maxMIMO-Layers
// exceeds four (maxNrofCodeWordsScheduledByDCI n2), no
// tci-PresentInDCI, SRS request 2 bits,
// no frequencyHopping in PUSCH-Config (0 bits), codebook txConfig with
// one SRS resource (SRI 0 bits; the precoding field per its ports, maxRank
// and codebookSubset), no
// reportTriggerSize (CSI request 0 bits), no PT-RS, no uci-OnPUSCH
// dynamic beta offsets, transform precoding disabled (DMRS sequence
// initialization 1 bit), UL-SCH indicator 1 bit.
//
// TS 38.212 7.3.1.0 step 2 appends one zero bit to 0_1 or 1_1 when its
// size equals that of a 0_0/1_0 monitored in another UE-specific search
// space; this cell monitors 0_0/1_0 in common search spaces only, so
// the rule does not fire, and the three sizes (common 0_0/1_0, 0_1,
// 1_1) stay within the budget of TS 38.213 10.1 (three sizes with
// C-RNTI). Anything the UE would count differently is a configuration
// this projection does not describe, so it is refused, not guessed.
func ueSpecificSearchSpace(cfg RRCSetupConfig, broadcast Config, policy RadioResourcePolicy) (map[string]int64, error) {
	out := map[string]int64{}
	// The DCI format 1_1 assigns over the dedicated downlink bandwidth
	// part, so its frequency field is sized on that part (TS 38.214
	// 5.1.2.2.2); a cell without one has the part equal to the carrier.
	nDL := int64(policy.Cell.DLGridSize)
	if policy.Cell.DLBWPSize != 0 {
		nDL = int64(policy.Cell.DLBWPSize)
	}
	nUL := int64(policy.Cell.ULGridSize)
	if policy.Cell.ULBWPSize != 0 {
		nUL = int64(policy.Cell.ULBWPSize)
	}
	if nDL == 0 || nUL == 0 {
		return nil, fmt.Errorf("sib: unresolved DL/UL grid size for the UE-specific DCI widths")
	}
	for _, ra := range []struct {
		name  string
		v, rb int64
	}{{"pdsch", cfg.PDSCHResourceAllocation, cfg.RBGSize}, {"pusch", cfg.PUSCHResourceAllocation, cfg.PUSCHRBGSize}} {
		if ra.v < 0 || ra.v > 2 || ra.rb < 0 || ra.rb > 1 {
			return nil, fmt.Errorf("sib: %s resourceAllocation %d / rbg-Size %d: type0 (0), type1 (1) or dynamicSwitch (2), config1 (0) or config2 (1) (TS 38.331)",
				ra.name, ra.v, ra.rb)
		}
	}
	// The scheduler forms the assignment the way the configuration says
	// (gnb_rbg.h): the values travel with the widths.
	out["pdsch-resource-allocation"] = cfg.PDSCHResourceAllocation
	out["pdsch-rbg-size"] = cfg.RBGSize
	out["pusch-resource-allocation"] = cfg.PUSCHResourceAllocation
	out["pusch-rbg-size"] = cfg.PUSCHRBGSize
	if cfg.PUSCHTxConfig != 0 {
		return nil, fmt.Errorf("sib: DCI 0_1 widths are derived for txConfig codebook (configured txConfig %d)", cfg.PUSCHTxConfig)
	}
	// Precoding information and number of layers (TS 38.212 7.3.1.1.2,
	// txConfig codebook, transform precoding disabled, no
	// ul-FullPowerTransmission): 0 bits for one SRS port; for two, Table
	// 7.3.1.1.2-5 at maxRank 1 and -4 at maxRank 2; for four, Table
	// 7.3.1.1.2-3 at maxRank 1 and -2 at maxRank 2..4 -- each by
	// codebookSubset (mimo.go). The scheduler holds the same tables
	// (gnb_dl_layout.c) and encodes the field from them.
	srsPorts := int64(1) << uint(cfg.SRSNrofPorts)
	for name, v := range map[string]int64{"pusch_transform_precoder": cfg.PUSCHTransformPrecoder,
		"pusch_tp_pi2bpsk": cfg.PUSCHTpPi2BPSK, "pusch_mcs_table_transform_precoder": cfg.PUSCHMCSTableTP} {
		limit := int64(1)
		if name == "pusch_transform_precoder" {
			limit = 2
		}
		if v < 0 || v > limit {
			return nil, fmt.Errorf("rrc_dedicated.%s=%d is outside 0..%d", name, v, limit)
		}
	}
	// TS 38.214 6.1.3: a DCI 0_1 PUSCH follows PUSCH-Config transformPrecoder,
	// or msg3-transformPrecoder without one.
	tp01 := cfg.PUSCHTransformPrecoder == 1 || (cfg.PUSCHTransformPrecoder == 0 && cfg.Msg3TransformPrecoder)
	precRank := cfg.PUSCHMaxRank
	if tp01 {
		// One layer (TS 38.211 6.3.1.4); the precoding tables' "transform
		// precoder is enabled" rows are their maxRank = 1 ones.
		if cfg.PUSCHMaxRank != 1 {
			return nil, fmt.Errorf("sib: transform precoding carries one layer, PUSCH-Config maxRank is %d (TS 38.211 6.3.1.4)", cfg.PUSCHMaxRank)
		}
		precRank = 1
	}
	precBits, ok := ulPrecodingBits(srsPorts, precRank, cfg.PUSCHCodebookSubset)
	if !ok {
		return nil, fmt.Errorf("sib: no TS 38.212 7.3.1.1.2 precoding-field width for %d SRS ports, maxRank %d, codebookSubset index %d",
			srsPorts, cfg.PUSCHMaxRank, cfg.PUSCHCodebookSubset)
	}
	out["pusch-max-rank"] = cfg.PUSCHMaxRank
	out["pusch-codebook-subset"] = cfg.PUSCHCodebookSubset
	// uci-OnPUSCH: what the PUSCH PDU carries when UCI rides a PUSCH
	// (SCF 222.10.00 Table 3.4.3.2-6: alphaScaling 0..3, betaOffset-HARQ-ACK
	// "Value: 0->15", betaOffset-CSI-part1/2 "Value: 0->18"; the rows of
	// TS 38.213 Tables 9.3-1 / 9.3-2 below their Reserved entries).
	if cfg.UCIOnPUSCHScaling < 0 || cfg.UCIOnPUSCHScaling > 3 {
		return nil, fmt.Errorf("rrc_dedicated.uci_on_pusch_scaling=%d is outside UCI-OnPUSCH scaling {f0p5, f0p65, f0p8, f1} (0..3)", cfg.UCIOnPUSCHScaling)
	}
	for name, v := range map[string]int64{
		"beta_offset_ack_index1": cfg.BetaOffsetACKIndex1, "beta_offset_ack_index2": cfg.BetaOffsetACKIndex2,
		"beta_offset_ack_index3": cfg.BetaOffsetACKIndex3} {
		if v < 0 || v > 15 {
			return nil, fmt.Errorf("rrc_dedicated.%s=%d is outside 0..15 (TS 38.213 Table 9.3-1 as the PUSCH PDU carries it, SCF 222.10.00 Table 3.4.3.2-6)", name, v)
		}
	}
	for name, v := range map[string]int64{
		"beta_offset_csi_part1_index1": cfg.BetaOffsetCSIPart1Index1, "beta_offset_csi_part1_index2": cfg.BetaOffsetCSIPart1Index2,
		"beta_offset_csi_part2_index1": cfg.BetaOffsetCSIPart2Index1, "beta_offset_csi_part2_index2": cfg.BetaOffsetCSIPart2Index2} {
		if v < 0 || v > 18 {
			return nil, fmt.Errorf("rrc_dedicated.%s=%d is outside 0..18 (TS 38.213 Table 9.3-2 as the PUSCH PDU carries it, SCF 222.10.00 Table 3.4.3.2-6)", name, v)
		}
	}
	// TAG-Config timeAlignmentTimer in ms for the scheduler, 0 for infinity.
	tatMS, err := timeAlignmentTimerMS(cfg.TAGTimeAlignmentTimer)
	if err != nil {
		return nil, err
	}
	out["time-alignment-timer-ms"] = tatMS
	// DRX-Config in the units the scheduler keeps it in (TS 38.321 5.7):
	// ms, 1/32 ms, symbols and slots, as TS 38.331 describes each field.
	if err := drxRadio(out, cfg.DRX); err != nil {
		return nil, err
	}
	// PT-RS (TS 38.214 5.1.6.3 / 6.2.3.1): what DMRS-DownlinkConfig and
	// DMRS-UplinkConfig carry, in the scheduler's keys.
	if err := ptrsRadio(out, "dl", cfg.PTRSDL); err != nil {
		return nil, err
	}
	if err := ptrsRadio(out, "ul", cfg.PTRSUL); err != nil {
		return nil, err
	}
	if cfg.PTRSUL != nil && cfg.PUSCHMaxRank != 1 {
		// The PUSCH-to-PT-RS power of more layers (Table 6.2.3.1-3) and DCI
		// 0_1's PTRS-DMRS association field are not built.
		return nil, fmt.Errorf("sib: rrc_dedicated.ptrs_ul with PUSCH-Config maxRank %d: an uplink PT-RS is built for one layer", cfg.PUSCHMaxRank)
	}
	// The MCS and CQI tables (TS 38.214 5.1.3.1, 6.1.4.1, 5.2.2.1): 0 the
	// 64QAM tables, 1 the 256QAM ones.
	for _, t := range []struct {
		name string
		v    int64
	}{{"pdsch_mcs_table", cfg.PDSCHMCSTable}, {"pusch_mcs_table", cfg.PUSCHMCSTable}, {"csi_cqi_table", cfg.CSICQITable}} {
		if t.v < 0 || t.v > 1 {
			return nil, fmt.Errorf("rrc_dedicated.%s=%d is outside 0..1", t.name, t.v)
		}
	}
	out["pdsch-mcs-table"] = cfg.PDSCHMCSTable
	out["pusch-mcs-table"] = cfg.PUSCHMCSTable
	out["cqi-table"] = cfg.CSICQITable
	out["uci-on-pusch-scaling"] = cfg.UCIOnPUSCHScaling
	out["beta-offset-ack-index1"] = cfg.BetaOffsetACKIndex1
	out["beta-offset-ack-index2"] = cfg.BetaOffsetACKIndex2
	out["beta-offset-ack-index3"] = cfg.BetaOffsetACKIndex3
	out["beta-offset-csi-part1-index1"] = cfg.BetaOffsetCSIPart1Index1
	out["beta-offset-csi-part1-index2"] = cfg.BetaOffsetCSIPart1Index2
	out["beta-offset-csi-part2-index1"] = cfg.BetaOffsetCSIPart2Index1
	out["beta-offset-csi-part2-index2"] = cfg.BetaOffsetCSIPart2Index2
	if cfg.PDCCHDciFormats != 1 {
		return nil, fmt.Errorf("sib: SearchSpace#5 must carry dci-Formats formats0-1-And-1-1 (configured %d)", cfg.PDCCHDciFormats)
	}
	// CORESET#1: TS 38.211 7.3.2.2, N_CCE = (RB groups of 6 x duration).
	groups := int64(0)
	for b := cfg.Coreset1FreqDomain; b != 0; b &= b - 1 {
		groups++
	}
	if groups == 0 || cfg.Coreset1Duration < 1 || cfg.Coreset1Duration > 3 {
		return nil, fmt.Errorf("sib: CORESET#1 has %d RB groups and duration %d", groups, cfg.Coreset1Duration)
	}
	out["coreset1-id"] = cfg.Coreset1ID
	out["coreset1-freq-domain"] = int64(cfg.Coreset1FreqDomain)
	out["coreset1-duration"] = cfg.Coreset1Duration
	out["coreset1-precoder-granularity"] = cfg.PrecoderGranularity
	out["coreset1-n-cce"] = groups * cfg.Coreset1Duration
	// SearchSpace#5: candidates per level (TS 38.331 nrofCandidates
	// enumeration index -> count) and the first monitored symbol (the
	// MSB of monitoringSymbolsWithinSlot is symbol 0).
	out["ss5-al1-candidates"] = nrofCandidatesCount(cfg.SS5AL1Candidates)
	out["ss5-al2-candidates"] = nrofCandidatesCount(cfg.SS5AL2Candidates)
	out["ss5-al4-candidates"] = nrofCandidatesCount(cfg.SS5AL4Candidates)
	out["ss5-al8-candidates"] = nrofCandidatesCount(cfg.SS5AL8Candidates)
	out["ss5-al16-candidates"] = nrofCandidatesCount(cfg.SS5AL16Candidates)
	if out["ss5-al1-candidates"]+out["ss5-al2-candidates"]+out["ss5-al4-candidates"]+
		out["ss5-al8-candidates"]+out["ss5-al16-candidates"] == 0 {
		return nil, fmt.Errorf("sib: SearchSpace#5 configures no candidates at any aggregation level")
	}
	first := int64(-1)
	for i := int64(0); i < 14; i++ {
		if cfg.DedicatedSearchSpaceMonitoringSymbols&(uint64(1)<<uint(13-i)) != 0 {
			first = i
			break
		}
	}
	if first < 0 {
		return nil, fmt.Errorf("sib: SearchSpace#5 monitors no symbol")
	}
	out["ss5-first-symbol"] = first
	// dl-DataToUL-ACK: the k1 set DCI 1_1 indexes (TS 38.213 9.2.3), the
	// one the RRCSetup signals (buildSetupULBWP reads the same field).
	k1 := cfg.DLDataToULACK
	if len(k1) == 0 {
		return nil, fmt.Errorf("sib: dl-DataToUL-ACK is not derived (RRCSetupConfig.WithDLDataToULACK)")
	}
	out["dl-data-to-ul-ack-count"] = int64(len(k1))
	for i, v := range k1 {
		out[fmt.Sprintf("dl-data-to-ul-ack-%d", i)] = v
	}
	// The codebook the scheduler builds is the one PhysicalCellGroupConfig
	// signals (0 semiStatic, 1 dynamic), and the rows it counts in a Type-1
	// codebook are SIB1's PDSCH list, the one every PDSCH of the UE uses
	// (TS 38.213 9.1.2.1, the set R; no PDSCH-Config list is sent).
	out["pdsch-harq-ack-codebook"] = cfg.PDSCHHARQACKCodebook
	if len(broadcast.PDSCHTimeDomainAlloc) > 16 {
		return nil, fmt.Errorf("sib: %d PDSCH rows, pdsch-TimeDomainAllocationList holds 16", len(broadcast.PDSCHTimeDomainAlloc))
	}
	out["pdsch-list-count"] = int64(len(broadcast.PDSCHTimeDomainAlloc))
	for i := 0; i < 16; i++ {
		out[fmt.Sprintf("pdsch-list-start-%d", i)], out[fmt.Sprintf("pdsch-list-length-%d", i)] = 0, 0
	}
	for i, row := range broadcast.PDSCHTimeDomainAlloc {
		start, count, err := decodeTimeDomainSLIV(row.StartSymbolAndLength)
		if err != nil {
			return nil, fmt.Errorf("sib: PDSCH row %d: %w", i, err)
		}
		out[fmt.Sprintf("pdsch-list-start-%d", i)], out[fmt.Sprintf("pdsch-list-length-%d", i)] = start, count
	}
	// The frequency domain resource assignment's width (TS 38.212
	// 7.3.1.2.2 / 7.3.1.1.2): N_RBG bits for resource allocation type 0
	// (TS 38.214 5.1.2.2.1, the groups of Table 5.1.2.2.1-1 for the part's
	// size and rbg-Size), ceil(log2(N(N+1)/2)) for type 1, the larger plus
	// one under dynamicSwitch.
	fdra := func(n int64) int64 { return ceilLog2(n * (n + 1) / 2) }
	fdraOf := func(n, start, ra, rbg int64) (int64, error) {
		if ra == 1 {
			return fdra(n), nil
		}
		p, err := rbgSizeOf(n, rbg)
		if err != nil {
			return 0, err
		}
		nRBG := (n + start%p + p - 1) / p
		if ra == 0 {
			return nRBG, nil
		}
		if fdra(n) > nRBG {
			return fdra(n) + 1, nil
		}
		return nRBG + 1, nil
	}
	fdraDL, err := fdraOf(nDL, int64(policy.Cell.DLBWPStart), cfg.PDSCHResourceAllocation, cfg.RBGSize)
	if err != nil {
		return nil, err
	}
	fdraUL, err := fdraOf(nUL, int64(policy.Cell.ULBWPStart), cfg.PUSCHResourceAllocation, cfg.PUSCHRBGSize)
	if err != nil {
		return nil, err
	}
	dai11, dai01 := int64(0), int64(1)
	if cfg.PDSCHHARQACKCodebook == 1 { // dynamic
		dai11, dai01 = 2, 2
	}
	tdaDL := ceilLog2(int64(len(broadcast.PDSCHTimeDomainAlloc)))
	tdaUL := ceilLog2(int64(len(broadcast.PUSCHTimeDomainAlloc)))
	k1Bits := ceilLog2(int64(len(k1)))
	out["dci-1-1-tda-bits"] = tdaDL
	out["dci-1-1-dai-bits"] = dai11
	out["dci-1-1-k1-bits"] = k1Bits
	// Antenna ports: the table the DM-RS configuration selects
	// (TS 38.212 7.3.1.2.2); transport block 2's MCS/NDI/RV (8 bits)
	// "only present if maxNrofCodeWordsScheduledByDCI equals 2".
	apBits := dciAntennaPortBits(cfg.PDSCHDMRSType, cfg.PDSCHDMRSMaxLength)
	if apBits == 0 {
		return nil, fmt.Errorf("sib: no DCI 1_1 antenna-port table for dmrs-Type %d / maxLength %d (TS 38.212 7.3.1.2.2)",
			cfg.PDSCHDMRSType, cfg.PDSCHDMRSMaxLength)
	}
	tb2Bits := int64(0)
	if pdschMaxCodewords(cfg) == 2 {
		tb2Bits = 8
	}
	out["dci-1-1-ap-bits"] = apBits
	out["dci-1-1-tb2-bits"] = tb2Bits
	// The HARQ process number: 4 bits, or 5 with harq-ProcessNumberSizeDCI-1-1 / -0-1.
	// SPEC[TS 38.212 7.3.1.2.2]: "HARQ process number - 5 bits if higher layer parameter harq-ProcessNumberSizeDCI-1-1 or harq-"
	// SPEC[TS 38.212 7.3.1.1.2]: "HARQ process number - 5 bits if higher layer parameter harq-ProcessNumberSizeDCI-0-1 or harq-"
	harqBits, err := harqProcessBits(cfg, policy.Cell.FR2)
	if err != nil {
		return nil, err
	}
	out["dci-harq-bits"] = harqBits
	out["dl-harq-feedback-disabled"], out["dl-harq-feedback-disabled-configured"] = mask32(cfg.DLHARQFeedbackDisabled)
	out["ul-harq-mode-a"], out["ul-harq-mode-configured"] = mask32(cfg.ULHARQMode)
	for _, m := range []struct {
		name string
		v    *int64
	}{{"dl_harq_feedback_disabled", cfg.DLHARQFeedbackDisabled}, {"ul_harq_mode", cfg.ULHARQMode}} {
		if m.v != nil && (*m.v < 0 || *m.v > 0xFFFFFFFF) {
			return nil, fmt.Errorf("rrc_dedicated.%s=%d: a 32-bit mask, one bit per HARQ process (TS 38.331 6.3.2)", m.name, *m.v)
		}
	}
	out["dci-1-1-bits"] = 1 + fdraDL + tdaDL + 5 + 1 + 2 + tb2Bits + harqBits + dai11 + 2 + 3 + k1Bits + apBits + 2 + 1
	out["dci-0-1-tda-bits"] = tdaUL
	out["dci-0-1-fh-bits"] = 0
	out["dci-0-1-dai-bits"] = dai01
	out["dci-0-1-sri-bits"] = 0
	out["dci-0-1-prec-bits"] = precBits
	// Antenna ports: 2 bits (Table 7.3.1.1.2-6) with transform precoding,
	// dmrs-Type 1, maxLength 1; 3 (Tables 7.3.1.1.2-8..11) without. DMRS
	// sequence initialization: "0 bit if transform precoder is enabled by
	// higher layers ...; 1 bit if transform precoder is disabled by higher
	// layers" (TS 38.212 7.3.1.1.2).
	ap01, dmrs01 := int64(3), int64(1)
	if tp01 {
		ap01, dmrs01 = 2, 0
	}
	out["dci-0-1-ap-bits"] = ap01
	out["dci-0-1-dmrs-bits"] = dmrs01
	out["dci-0-1-csi-bits"] = 0
	out["pusch-transform-precoder"] = cfg.PUSCHTransformPrecoder
	out["pusch-tp-pi2bpsk"] = cfg.PUSCHTpPi2BPSK
	out["pusch-mcs-table-tp"] = cfg.PUSCHMCSTableTP
	// The bandwidth part indicator: two bits when the cell holds a second
	// uplink part beside the dedicated one, none otherwise
	// (TS 38.212 7.3.1.1.2).
	bwpBits := int64(0)
	if policy.Cell.ULBWP2Size != 0 {
		bwpBits = 2
	}
	out["dci-0-1-bwp-bits"] = bwpBits
	out["bwp-switch-delay-slots"] = cfg.BWPSwitchDelaySlots
	out["dci-0-1-bits"] = 1 + bwpBits + fdraUL + tdaUL + 5 + 1 + 2 + harqBits + dai01 + 2 + precBits + ap01 + 2 + dmrs01 + 1
	// TS 38.213 10.1: at most three DCI sizes with C-RNTI (the common
	// 0_0/1_0 size, 0_1, 1_1).
	sizes := map[int64]bool{out["dci-0-1-bits"]: true, out["dci-1-1-bits"]: true}
	common := 1 + fdra(int64(policy.Cell.CORESET0BWPSize)) + 4 + 1 + 5 + 1 + 2 + 4 + 2 + 2 + 3 + 3
	sizes[common] = true
	if len(sizes) > 3 {
		return nil, fmt.Errorf("sib: %d distinct DCI sizes with C-RNTI exceed the TS 38.213 10.1 budget of 3", len(sizes))
	}
	return out, nil
}

func ceilLog2(n int64) int64 {
	bits := int64(0)
	for (int64(1) << uint(bits)) < n {
		bits++
	}
	return bits
}

// nrofCandidatesCount maps a SearchSpace nrofCandidates enumeration
// index to the candidate count it names (TS 38.331: {n0, n1, n2, n3,
// n4, n5, n6, n8}).
// timeAlignmentTimerMS is TS 38.331 "TimeAlignmentTimer ::= ENUMERATED
// {ms500, ms750, ms1280, ms1920, ms2560, ms5120, ms10240, infinity}" in
// milliseconds, 0 for infinity.
func timeAlignmentTimerMS(v int64) (int64, error) {
	ms := map[rrcgen.TimeAlignmentTimer]int64{
		rrcgen.TimeAlignmentTimer_Ms500: 500, rrcgen.TimeAlignmentTimer_Ms750: 750,
		rrcgen.TimeAlignmentTimer_Ms1280: 1280, rrcgen.TimeAlignmentTimer_Ms1920: 1920,
		rrcgen.TimeAlignmentTimer_Ms2560: 2560, rrcgen.TimeAlignmentTimer_Ms5120: 5120,
		rrcgen.TimeAlignmentTimer_Ms10240: 10240, rrcgen.TimeAlignmentTimer_Infinity: 0,
	}
	m, ok := ms[rrcgen.TimeAlignmentTimer(v)]
	if !ok {
		return 0, fmt.Errorf("rrc_dedicated.tag_time_alignment_timer=%d is outside TimeAlignmentTimer 0..7 (TS 38.331)", v)
	}
	return m, nil
}

// drxOf is the rrc_dedicated drx block, nil when it sets nothing.
func ptrsOf(p config.RRCDedicatedPTRS) *config.RRCDedicatedPTRS {
	if p.Enabled == nil || *p.Enabled == 0 {
		return nil
	}
	return &p
}

// ptrsRadio checks a PTRS-DownlinkConfig / PTRS-UplinkConfig and gives the
// scheduler its values: without one, ptrs-<dir>-configured 0 and the rest
// 0.
func ptrsRadio(out map[string]int64, dir string, p *config.RRCDedicatedPTRS) error {
	keys := []string{"configured", "freq-count", "freq-0", "freq-1", "time-count", "time-0", "time-1", "time-2", "re-offset"}
	if dir == "dl" {
		keys = append(keys, "epre-ratio")
	} else {
		keys = append(keys, "power", "max-ports", "tp-configured", "tp-time-density",
			"tp-sample-density-0", "tp-sample-density-1", "tp-sample-density-2",
			"tp-sample-density-3", "tp-sample-density-4")
	}
	for _, k := range keys {
		out["ptrs-"+dir+"-"+k] = 0
	}
	if p == nil {
		return nil
	}
	name := "rrc_dedicated.ptrs_" + dir
	if *p.Enabled != 1 {
		return fmt.Errorf("%s.enabled=%d is 0 or 1", name, *p.Enabled)
	}
	rng := func(field string, v *int64, lo, hi int64) (int64, error) {
		if v == nil {
			return 0, nil
		}
		if *v < lo || *v > hi {
			return 0, fmt.Errorf("%s.%s=%d is outside %d..%d (TS 38.331 PTRS config)", name, field, *v, lo, hi)
		}
		return *v, nil
	}
	// frequencyDensity "SEQUENCE (SIZE (2)) OF INTEGER (1..276)",
	// timeDensity "SEQUENCE (SIZE (3)) OF INTEGER (0..29)": whole or absent.
	f := []*int64{p.FrequencyDensityNRB0, p.FrequencyDensityNRB1}
	t := []*int64{p.TimeDensityMCS1, p.TimeDensityMCS2, p.TimeDensityMCS3}
	whole := func(field string, vs []*int64, lo, hi int64) (int64, error) {
		n := 0
		for i, v := range vs {
			if v == nil {
				continue
			}
			n++
			x, err := rng(fmt.Sprintf("%s[%d]", field, i), v, lo, hi)
			if err != nil {
				return 0, err
			}
			if i > 0 && vs[i-1] != nil && x < *vs[i-1] {
				return 0, fmt.Errorf("%s.%s thresholds are not ascending", name, field)
			}
		}
		if n != 0 && n != len(vs) {
			return 0, fmt.Errorf("%s.%s: all %d values or none (TS 38.331)", name, field, len(vs))
		}
		return int64(n), nil
	}
	fn, err := whole("frequency_density", f, 1, 276)
	if err != nil {
		return err
	}
	tn, err := whole("time_density", t, 0, 29)
	if err != nil {
		return err
	}
	re, err := rng("resource_element_offset", p.ResourceElementOffset, 0, 3)
	if err != nil {
		return err
	}
	out["ptrs-"+dir+"-configured"] = 1
	out["ptrs-"+dir+"-freq-count"] = fn
	out["ptrs-"+dir+"-time-count"] = tn
	for i := range f {
		if f[i] != nil {
			out[fmt.Sprintf("ptrs-%s-freq-%d", dir, i)] = *f[i]
		}
	}
	for i := range t {
		if t[i] != nil {
			out[fmt.Sprintf("ptrs-%s-time-%d", dir, i)] = *t[i]
		}
	}
	out["ptrs-"+dir+"-re-offset"] = re
	if dir == "dl" {
		if p.PTRSPower != nil {
			return fmt.Errorf("%s.ptrs_power: PTRS-DownlinkConfig has no ptrs-Power", name)
		}
		// maxNrofPorts and transformPrecoderEnabled are PTRS-UplinkConfig only.
		if p.MaxNrofPorts != nil || len(p.SampleDensity) != 0 || p.TimeDensityTP != nil {
			return fmt.Errorf("%s: PTRS-DownlinkConfig has no maxNrofPorts, sampleDensity or timeDensityTransformPrecoding", name)
		}
		v, err := rng("epre_ratio", p.EPRERatio, 0, 3)
		if err != nil {
			return err
		}
		out["ptrs-dl-epre-ratio"] = v
		return nil
	}
	if p.EPRERatio != nil {
		return fmt.Errorf("%s.epre_ratio: PTRS-UplinkConfig has no epre-Ratio", name)
	}
	// ptrs-Power p10 and p11 are Reserved (TS 38.214 Table 6.2.3.1-3).
	v, err := rng("ptrs_power", p.PTRSPower, 0, 1)
	if err != nil {
		return err
	}
	out["ptrs-ul-power"] = v
	// maxNrofPorts ENUMERATED {n1, n2}: "The maximum number of UL PTRS ports for CP-OFDM (see TS 38.214 [19], clause 6.2.3.1)."
	ports, err := rng("max_nrof_ports", p.MaxNrofPorts, 1, 2)
	if err != nil {
		return err
	}
	if ports == 0 {
		ports = 1
	}
	out["ptrs-ul-max-ports"] = ports
	// transformPrecoderEnabled: "sampleDensity SEQUENCE (SIZE (5)) OF INTEGER (1..276)",
	// "indicating a set of thresholds T={NRBn, n=0,1,2,3,4}"; absent, a
	// transform-precoded PUSCH carries no PT-RS.
	if len(p.SampleDensity) == 0 {
		if p.TimeDensityTP != nil {
			return fmt.Errorf("%s.time_density_transform_precoding without sample_density (TS 38.331 PTRS-UplinkConfig transformPrecoderEnabled)", name)
		}
		return nil
	}
	if len(p.SampleDensity) != 5 {
		return fmt.Errorf("%s.sample_density takes 5 thresholds, not %d (TS 38.331 PTRS-UplinkConfig)", name, len(p.SampleDensity))
	}
	for i, v := range p.SampleDensity {
		if v < 1 || v > 276 {
			return fmt.Errorf("%s.sample_density[%d]=%d is outside 1..276 (TS 38.331 PTRS-UplinkConfig)", name, i, v)
		}
		if i > 0 && v < p.SampleDensity[i-1] {
			return fmt.Errorf("%s.sample_density thresholds are not ascending", name)
		}
		out[fmt.Sprintf("ptrs-ul-tp-sample-density-%d", i)] = v
	}
	// timeDensityTransformPrecoding ENUMERATED {d2}: "If the field is absent, the UE applies value d1"
	td, err := rng("time_density_transform_precoding", p.TimeDensityTP, 0, 1)
	if err != nil {
		return err
	}
	out["ptrs-ul-tp-time-density"] = td
	out["ptrs-ul-tp-configured"] = 1
	return nil
}

// ptrsIE builds the frequencyDensity / timeDensity / resourceElementOffset
// the two PTRS configs share: absent where the configuration leaves them.
func ptrsIE(p *config.RRCDedicatedPTRS) (freq, tim []int64, re *int64) {
	if p.FrequencyDensityNRB0 != nil {
		freq = []int64{*p.FrequencyDensityNRB0, *p.FrequencyDensityNRB1}
	}
	if p.TimeDensityMCS1 != nil {
		tim = []int64{*p.TimeDensityMCS1, *p.TimeDensityMCS2, *p.TimeDensityMCS3}
	}
	// resourceElementOffset ENUMERATED {offset01, offset10, offset11}.
	if p.ResourceElementOffset != nil && *p.ResourceElementOffset > 0 {
		re = i64(*p.ResourceElementOffset - 1)
	}
	return freq, tim, re
}

func drxOf(d config.RRCDedicatedDRX) *config.RRCDedicatedDRX {
	if d == (config.RRCDedicatedDRX{}) {
		return nil
	}
	return &d
}

// drxRadio checks DRX-Config and gives the scheduler its values: without
// one, drx-configured 0 and every other key 0.
func drxRadio(out map[string]int64, d *config.RRCDedicatedDRX) error {
	for _, k := range []string{"drx-configured", "drx-long-cycle-ms", "drx-start-offset-ms", "drx-short-cycle-ms",
		"drx-short-cycle-timer", "drx-on-duration-x32", "drx-slot-offset-x32", "drx-inactivity-ms",
		"drx-harq-rtt-sym-dl", "drx-harq-rtt-sym-ul", "drx-retx-slots-dl", "drx-retx-slots-ul"} {
		out[k] = 0
	}
	if d == nil {
		return nil
	}
	req := func(name string, v *int64) (int64, error) {
		if v == nil {
			return 0, fmt.Errorf("rrc_dedicated.drx.%s is absent: DRX-Config needs it (TS 38.331)", name)
		}
		return *v, nil
	}
	idx := func(name string, v *int64, table []int64) (int64, error) {
		x, err := req(name, v)
		if err != nil {
			return 0, err
		}
		if x < 0 || x >= int64(len(table)) {
			return 0, fmt.Errorf("rrc_dedicated.drx.%s=%d is outside 0..%d (TS 38.331 DRX-Config)", name, x, len(table)-1)
		}
		return table[x], nil
	}
	rng := func(name string, v *int64, lo, hi int64) (int64, error) {
		x, err := req(name, v)
		if err != nil {
			return 0, err
		}
		if x < lo || x > hi {
			return 0, fmt.Errorf("rrc_dedicated.drx.%s=%d is outside %d..%d (TS 38.331 DRX-Config)", name, x, lo, hi)
		}
		return x, nil
	}
	// drx-onDurationTimer: "Value in multiples of 1/32 ms (subMilliSeconds)
	// or in ms (milliSecond)".
	switch {
	case (d.OnDurationSubMilliSeconds == nil) == (d.OnDurationMilliSeconds == nil):
		return fmt.Errorf("rrc_dedicated.drx: exactly one of on_duration_sub_milliseconds and on_duration_milliseconds (drx-onDurationTimer CHOICE)")
	case d.OnDurationSubMilliSeconds != nil:
		v, err := rng("on_duration_sub_milliseconds", d.OnDurationSubMilliSeconds, 1, 31)
		if err != nil {
			return err
		}
		out["drx-on-duration-x32"] = v
	default:
		v, err := idx("on_duration_milliseconds", d.OnDurationMilliSeconds, drxOnDurationMS)
		if err != nil {
			return err
		}
		out["drx-on-duration-x32"] = v * 32
	}
	var err error
	set := func(key string, v int64, e error) {
		if err == nil {
			out[key], err = v, e
		}
	}
	v, e := idx("inactivity_timer", d.InactivityTimer, drxInactivityMS)
	set("drx-inactivity-ms", v, e)
	v, e = rng("harq_rtt_timer_dl", d.HARQRTTTimerDL, 0, 56)
	set("drx-harq-rtt-sym-dl", v, e)
	v, e = rng("harq_rtt_timer_ul", d.HARQRTTTimerUL, 0, 56)
	set("drx-harq-rtt-sym-ul", v, e)
	v, e = idx("retransmission_timer_dl", d.RetransmissionTimerDL, drxRetransmissionSlotsDL)
	set("drx-retx-slots-dl", v, e)
	v, e = idx("retransmission_timer_ul", d.RetransmissionTimerUL, drxRetransmissionSlotsUL)
	set("drx-retx-slots-ul", v, e)
	v, e = idx("long_cycle", d.LongCycle, drxLongCycleMS)
	set("drx-long-cycle-ms", v, e)
	v, e = rng("slot_offset", d.SlotOffset, 0, 31)
	set("drx-slot-offset-x32", v, e)
	if err != nil {
		return err
	}
	long := out["drx-long-cycle-ms"]
	if v, err = rng("start_offset", d.StartOffset, 0, long-1); err != nil {
		return err
	}
	out["drx-start-offset-ms"] = v
	if (d.ShortCycle == nil) != (d.ShortCycleTimer == nil) {
		return fmt.Errorf("rrc_dedicated.drx: short_cycle and short_cycle_timer come together (shortDRX)")
	}
	if d.ShortCycle != nil {
		short, err := idx("short_cycle", d.ShortCycle, drxShortCycleMS)
		if err != nil {
			return err
		}
		// "If drx-ShortCycle is configured, the value of drx-LongCycle shall
		// be a multiple of the drx-ShortCycle value."
		if long%short != 0 {
			return fmt.Errorf("rrc_dedicated.drx: drx-LongCycle %d ms is not a multiple of drx-ShortCycle %d ms (TS 38.331)", long, short)
		}
		t, err := rng("short_cycle_timer", d.ShortCycleTimer, 1, 16)
		if err != nil {
			return err
		}
		out["drx-short-cycle-ms"], out["drx-short-cycle-timer"] = short, t
	}
	out["drx-configured"] = 1
	return nil
}

// drxIE is MAC-CellGroupConfig drx-Config (absent without DRX).
func drxIE(d *config.RRCDedicatedDRX) *rrcgen.SetupReleaseDRXConfig {
	if d == nil {
		return nil
	}
	c := rrcgen.DRXConfig{
		DrxInactivityTimer:       *d.InactivityTimer,
		DrxHARQRTTTimerDL:        *d.HARQRTTTimerDL,
		DrxHARQRTTTimerUL:        *d.HARQRTTTimerUL,
		DrxRetransmissionTimerDL: *d.RetransmissionTimerDL,
		DrxRetransmissionTimerUL: *d.RetransmissionTimerUL,
		DrxSlotOffset:            *d.SlotOffset,
	}
	if d.OnDurationSubMilliSeconds != nil {
		c.DrxOnDurationTimer = rrcgen.DRXConfigDrxOnDurationTimer{
			Present: rrcgen.DRXConfigDrxOnDurationTimerPresentSubMilliSeconds, SubMilliSeconds: d.OnDurationSubMilliSeconds}
	} else {
		c.DrxOnDurationTimer = rrcgen.DRXConfigDrxOnDurationTimer{
			Present: rrcgen.DRXConfigDrxOnDurationTimerPresentMilliSeconds, MilliSeconds: d.OnDurationMilliSeconds}
	}
	off := *d.StartOffset
	lc := &c.DrxLongCycleStartOffset
	lc.Present = int(*d.LongCycle) + rrcgen.DRXConfigDrxLongCycleStartOffsetPresentMs10
	for i, p := range []**int64{&lc.Ms10, &lc.Ms20, &lc.Ms32, &lc.Ms40, &lc.Ms60, &lc.Ms64, &lc.Ms70, &lc.Ms80,
		&lc.Ms128, &lc.Ms160, &lc.Ms256, &lc.Ms320, &lc.Ms512, &lc.Ms640, &lc.Ms1024, &lc.Ms1280, &lc.Ms2048,
		&lc.Ms2560, &lc.Ms5120, &lc.Ms10240} {
		if int64(i) == *d.LongCycle {
			*p = &off
		}
	}
	if d.ShortCycle != nil {
		c.ShortDRX = &struct {
			DrxShortCycle      int64 `aper:"valueLB:0,valueUB:31"`
			DrxShortCycleTimer int64 `aper:"valueLB:1,valueUB:16"`
		}{DrxShortCycle: *d.ShortCycle, DrxShortCycleTimer: *d.ShortCycleTimer}
	}
	return &rrcgen.SetupReleaseDRXConfig{Present: rrcgen.SetupReleaseDRXConfigPresentSetup, Setup: &c}
}

// drxCSIMask is csi-Mask true with DRX: "If set to true, the UE limits CSI
// reports to the on-duration period of the DRX cycle" (TS 38.331). Without
// it, a report falls to TS 38.321 5.7's Active Time "considering
// grants/assignments ... Scheduling Request sent ... until 4 ms prior",
// which a Scheduling Request the gNB has not yet decoded moves; the
// on-duration the gNB computes exactly.
func drxCSIMask(d *config.RRCDedicatedDRX) *bool {
	if d == nil {
		return nil
	}
	t := true
	return &t
}

// WithMsg3TransformPrecoder gives the dedicated configuration the cell's
// msg3-transformPrecoder (SIB1), which a DCI 0_1 PUSCH follows without a
// PUSCH-Config transformPrecoder (TS 38.214 6.1.3).
func (c RRCSetupConfig) WithMsg3TransformPrecoder(on bool) RRCSetupConfig {
	c.Msg3TransformPrecoder = on
	return c
}

// xOverheadIE is PDSCH- / PUSCH-ServingCellConfig xOverhead, TS 38.331
// "xOverhead ENUMERATED { xOh6, xOh12, xOh18 }" (index 0..2); absent for
// 0, which the UE then applies ("If the field is absent, the UE applies
// value xOh0").
func xOverheadIE(noh int64) *int64 {
	idx := map[int64]int64{6: 0, 12: 1, 18: 2}
	if v, ok := idx[noh]; ok {
		return &v
	}
	return nil
}

// puschServingCell carries the uplink xOverhead when it is not 0; nothing
// else of PUSCH-ServingCellConfig is configured, so it is absent otherwise.
func puschServingCell(noh int64, ulMode *int64, n32 bool) *rrcgen.SetupReleasePUSCHServingCellConfig {
	x := xOverheadIE(noh)
	if x == nil && ulMode == nil && !n32 {
		return nil
	}
	s := rrcgen.PUSCHServingCellConfig{XOverhead: x}
	if n32 {
		s.NrofHARQProcessesForPUSCHR17 = i64(0) // n32
	}
	// uplinkHARQ-Mode: one bit per process, process 0 leftmost, set = HARQmodeA.
	// SPEC[TS 38.331 6.3.2]: "A bit set to one identifies a HARQ process with HARQmodeA and a bit set to zero identifies a HARQ process with HARQ modeB"
	if ulMode != nil {
		bs := rrcgen.UplinkHARQModeR17(bitString(leftmostFirst(uint64(*ulMode)), 32))
		s.UplinkHARQModeR17 = &rrcgen.SetupReleaseUplinkHARQModeR17{
			Present: rrcgen.SetupReleaseUplinkHARQModeR17PresentSetup, Setup: &bs,
		}
	}
	return &rrcgen.SetupReleasePUSCHServingCellConfig{
		Present: rrcgen.SetupReleasePUSCHServingCellConfigPresentSetup,
		Setup:   &s,
	}
}

// leftmostFirst turns a per-process mask (bit i = HARQ process i) into the
// value bitString packs MSB-first, so that process 0 is the leftmost bit of
// the 32-bit string, as TS 38.331 6.3.2 reads it.
func leftmostFirst(mask uint64) uint64 {
	var v uint64
	for i := uint64(0); i < 32; i++ {
		if mask>>i&1 == 1 {
			v |= 1 << (31 - i)
		}
	}
	return v
}

// WithXOverhead gives the dedicated configuration the scheduler's N_oh^PRB
// for the UE's PDSCH and PUSCH (scheduler_radio dl/ul_data_x_overhead), so
// the RRCSetup signals what the scheduler sizes blocks with.
// WithSlotFormats gives the dedicated configuration the cell's own
// pattern as slot formats (TS 38.213 Table 11.1.1-1): one per slot of the
// period, in order, which is the combination the UE is told the cell's
// slot format indication names. dlSymbols and ulSymbols are the pattern's
// leading downlink and trailing uplink symbols per slot. It refuses a
// slot the table has no row for rather than announcing another slot's
// shape. scs is the numerology of the serving cell the combination is
// for (SlotFormatCombinationsPerCell subcarrierSpacing).
func (c RRCSetupConfig) WithSlotFormats(dlSymbols, ulSymbols []uint8, scs int64) (RRCSetupConfig, error) {
	c.SubcarrierSpacing = scs
	if c.SFIPeriodSlots == 0 {
		c.SlotFormats = nil
		return c, nil
	}
	if len(dlSymbols) == 0 || len(dlSymbols) != len(ulSymbols) {
		return c, fmt.Errorf("slot format indication: the pattern gives %d downlink and %d uplink symbol counts",
			len(dlSymbols), len(ulSymbols))
	}
	out := make([]int64, len(dlSymbols))
	for i := range dlSymbols {
		f := slotFormatOf(int(dlSymbols[i]), int(ulSymbols[i]))
		if f < 0 {
			return c, fmt.Errorf("slot %d (%d downlink, %d uplink symbols) is no row of TS 38.213 Table 11.1.1-1, "+
				"so the cell cannot announce its format", i, dlSymbols[i], ulSymbols[i])
		}
		out[i] = f
	}
	c.SlotFormats = out
	return c, nil
}

func (c RRCSetupConfig) WithXOverhead(dl, ul uint8) (RRCSetupConfig, error) {
	for _, v := range []uint8{dl, ul} {
		if v != 0 && xOverheadIE(int64(v)) == nil {
			return c, fmt.Errorf("xOverhead %d is not 0, 6, 12 or 18 (TS 38.331)", v)
		}
	}
	c.DLXOverhead, c.ULXOverhead = int64(dl), int64(ul)
	return c, nil
}

// cqiTableIE is CSI-ReportConfig cqi-Table: table2 when configured; table1
// stays absent, as the RRCSetup has always carried it.
func cqiTableIE(v int64) *rrcgen.CQITable {
	if v != 1 {
		return nil
	}
	t := rrcgen.CQITable_Table2
	return &t
}

func nrofCandidatesCount(idx int64) int64 {
	table := [...]int64{0, 1, 2, 3, 4, 5, 6, 8}
	if idx < 0 || idx >= int64(len(table)) {
		return 0
	}
	return table[idx]
}

// subbandSizeOf is CSI-ReportConfig subbandSize (0 value1, 1 value2) as
// PRBs, out of the pair TS 38.214 Table 5.2.1.4-2 gives a bandwidth part
// of nPRB resource blocks.
func subbandSizeOf(nPRB, which int64) (int64, error) {
	for _, r := range subbandSizes {
		if nPRB < r.first || nPRB > r.last {
			continue
		}
		switch which {
		case 0:
			return r.value1, nil
		case 1:
			return r.value2, nil
		}
		return 0, fmt.Errorf("sib: rrc_dedicated.csi_subband_size=%d is value1 (0) or value2 (1)", which)
	}
	return 0, fmt.Errorf("sib: a bandwidth part of %d PRBs has no sub-band size in TS 38.214 Table 5.2.1.4-2", nPRB)
}

func RadioResourcesToUEConfig(
	cfg RRCSetupConfig,
	broadcast Config,
	policy RadioResourcePolicy,
) (map[string]int64, error) {
	if !cfg.fromConfig {
		return nil, fmt.Errorf("sib: no rrc_dedicated configuration installed before radio-resource projection")
	}
	if !broadcast.fromConfig {
		return nil, fmt.Errorf("sib: no sib1 configuration installed before radio-resource projection")
	}
	if err := policy.Local.ValidatePresence(); err != nil {
		return nil, fmt.Errorf("scheduler_radio: %w", err)
	}
	if policy.Cell.SlotsPerFrame <= 0 || policy.Cell.CORESET0BWPSize == 0 ||
		policy.Cell.CORESET0NumSymbols == 0 || policy.Cell.ULGridSize == 0 {
		return nil, fmt.Errorf("sib: unresolved physical-cell geometry in radio-resource policy")
	}

	out := make(map[string]int64, len(policy.Local)+32)
	for key, value := range policy.Local {
		out[key] = value
	}

	// SIB1 is scheduled by DCI format 1_0 with SI-RNTI in the Type0-PDCCH
	// common search space; local TS 38.214 V19.4.0 Table 5.1.2.1.1-1 applies
	// "Default A for normal CP" (Table 5.1.2.1.1-2) to it, not the
	// pdsch-TimeDomainAllocationList SIB1 itself carries (the UE has not
	// received SIB1 yet). Clause 5.1.2.1: the DCI's time domain resource
	// assignment field value m selects row m + 1. RAR, Msg4 and the DL data
	// below are scheduled with RA-/TC-/C-RNTI in the Type1 / common search
	// space and, as SIB1 provides a list in PDSCH-ConfigCommon, use that list.
	sib1Start, sib1Symbols, err := defaultPDSCHTimeDomainA(
		out["sib1-time-domain-assignment"]+1, policy.Cell.DMRSTypeAPosition)
	if err != nil {
		return nil, fmt.Errorf("scheduler_radio.sib1_time_domain_assignment: %w", err)
	}
	dlStart, dlSymbols, err := timeDomainShape(
		broadcast.PDSCHTimeDomainAlloc, out["dl-data-time-domain-assignment"],
		"scheduler_radio.dl_data_time_domain_assignment")
	if err != nil {
		return nil, err
	}
	rarStart, rarSymbols, err := timeDomainShape(
		broadcast.PDSCHTimeDomainAlloc, out["rar-time-domain-assignment"],
		"scheduler_radio.rar_time_domain_assignment")
	if err != nil {
		return nil, err
	}
	msg4Start, msg4Symbols, err := timeDomainShape(
		broadcast.PDSCHTimeDomainAlloc, out["msg4-time-domain-assignment"],
		"scheduler_radio.msg4_time_domain_assignment")
	if err != nil {
		return nil, err
	}
	if rarStart != dlStart || rarSymbols != dlSymbols ||
		msg4Start != dlStart || msg4Symbols != dlSymbols {
		return nil, fmt.Errorf(
			"RAR/Msg4 time-domain rows must have the shared DL-data symbol shape [%d,%d); got RAR [%d,%d), Msg4 [%d,%d)",
			dlStart, dlStart+dlSymbols, rarStart, rarStart+rarSymbols,
			msg4Start, msg4Start+msg4Symbols)
	}
	// The scheduler selects the PUSCH row per DCI slot from the k2
	// ladder, so every row must share the one symbol shape the UL
	// reception is armed with; a row of a different shape would be
	// received on symbols the UE does not transmit on.
	ulStart, ulSymbols, err := puschRowsShape(broadcast.PUSCHTimeDomainAlloc)
	if err != nil {
		return nil, err
	}
	commonStart, err := commonMonitoringStart(broadcast.SearchSpaceMonitoringSymbols)
	if err != nil {
		return nil, err
	}
	if n := len(policy.Cell.SSBIndices); n == 0 || n > MaxSSBBlocks ||
		len(policy.Cell.SSBSlots) != n || len(policy.Cell.SIB1Slots) != n ||
		len(policy.Cell.SSBFirstSymbols) != n ||
		len(policy.Cell.SIB1PDCCHFirstSymbol) != n ||
		policy.Cell.SSBPeriodSlots == 0 || policy.Cell.SIB1PeriodSlots == 0 {
		return nil, fmt.Errorf("sib: the resolved cell carries no SS/PBCH and Type0-PDCCH occasions")
	}
	nCCE := int64(policy.Cell.CORESET0BWPSize) *
		int64(policy.Cell.CORESET0NumSymbols) / 6
	if nCCE < 1 || nCCE > 255 {
		return nil, fmt.Errorf("resolved CORESET#0 geometry yields %d CCEs, outside 1..255", nCCE)
	}
	// The size of every DCI format 1_0 the common search space carries
	// (SI-RNTI, RA-RNTI, TC-RNTI, C-RNTI) follows from CORESET#0 alone:
	// TS 38.212 clause 7.3.1.2.1 sizes the frequency domain resource
	// assignment as ceil(log2(N_RB(N_RB+1)/2)) bits where "N_RB is the
	// size of CORESET 0 if CORESET 0 is configured for the cell", and the
	// remaining fields total 28 bits for each RNTI variant (identifier 1,
	// time domain 4, VRB-to-PRB 1, MCS 5, NDI 1, RV 2, HARQ 4, DAI 2, TPC
	// 2, PUCCH resource 3, PDSCH-to-HARQ timing 3; the SI-RNTI variant's
	// 15 reserved bits and the RA-RNTI variant's 16 reserved bits make
	// the same total). A UE blind-decodes with exactly this size, so a
	// PDCCH PDU declaring any other payloadSizeBits is never decoded. The
	// value is derived here; a scheduler_radio.common_dci_payload_bits
	// that disagrees is a configuration error, not an override.
	dciBits := dci10CSSPayloadBits(policy.Cell.CORESET0BWPSize)
	if configured, present := out["common-dci-payload-bits"]; present && configured != dciBits {
		return nil, fmt.Errorf(
			"scheduler_radio.common_dci_payload_bits=%d but TS 38.212 clause 7.3.1.2.1 sizes DCI format 1_0 in the common search space at %d bits for the %d-RB CORESET#0 (mib.coreset0_index %d)",
			configured, dciBits, policy.Cell.CORESET0BWPSize, policy.Cell.CORESET0Index)
	}
	out["common-dci-payload-bits"] = dciBits

	out["pucch-dedicated-prb"] = cfg.SRPRB
	out["pucch-dedicated-prb-count"] = cfg.SRNrofPRBs
	out["pucch-dedicated-symbol"] = cfg.SRSym
	out["pucch-dedicated-format"] = cfg.SRFormat
	out["pucch-dedicated-symbols"] = cfg.SRNrofSymbols
	out["pucch-csi-prb"] = cfg.CSIPRB
	out["pucch-csi-resources"] = cfg.CSIResources
	out["pucch-csi-prb-stride"] = cfg.CSIPRBStride
	// maxCodeRate of the format-2 resource, the index of TS 38.213
	// Table 9.2.5.2-1: the scheduler bounds a HARQ-ACK codebook above two
	// bits on that resource by the same inequality that sized it.
	if cfg.CSIMaxCodeRate < 0 || cfg.CSIMaxCodeRate > 6 {
		return nil, fmt.Errorf("rrc_dedicated.csi_max_code_rate=%d is outside TS 38.213 Table 9.2.5.2-1 (0..6)", cfg.CSIMaxCodeRate)
	}
	out["pucch-max-code-rate"] = cfg.CSIMaxCodeRate
	out["pucch-csi-nrof-prbs"] = cfg.CSINrofPRBs
	out["sr-period-slots"] = cfg.SRPeriodSlots
	out["sr-offset-slots"] = cfg.SROffsetSlots
	// The SR bits a PUCCH format 2/3/4 carries when an SR occasion falls in
	// a slot with a CSI report: TS 38.213 9.2.5.1 prepends
	// ceil(log2(K+1)) bits for the K configured SRs to the CSI bits, so the
	// scheduler must ask the PHY for exactly that many (SCF 222.10.00 PUCCH
	// PDU sr-BitLen-v4). It is the same count this file sizes the
	// format-2 payload with, pushed down rather than re-derived.
	out["sr-uci-bits"] = srBits(cfg.NrofSRConfigs)
	// The PDCCH candidates the UE monitors at aggregation level 4 in
	// every common search space this cell configures (SIB1's
	// searchSpaceSIB1 / otherSI / paging / ra and the dedicated
	// SearchSpace#4 all take SearchSpaceAL4Candidates): the scheduler
	// places its DCIs on those candidates and nowhere else (TS 38.213
	// 10.1). TS 38.331 SearchSpace nrofCandidates: "aggregationLevel4
	// ENUMERATED {n0, n1, n2, n3, n4, n5, n6, n8}" -- the configured
	// value is that enumeration's index, the DU wants the count.
	out["common-pdcch-candidates"] = nrofCandidatesCount(cfg.SearchSpaceAL4Candidates)

	// The UE-specific search space (SearchSpace#5 on CORESET#1, DCI
	// formats 0_1/1_1) and the DCI field widths the UE will blind-decode
	// with. Both follow from the IEs this builder puts in the RRCSetup,
	// so they are computed here, once, from the same values.
	uss, err := ueSpecificSearchSpace(cfg, broadcast, policy)
	if err != nil {
		return nil, err
	}
	for k, v := range uss {
		out[k] = v
	}
	out["csi-rs-offset-slots"] = cfg.CSIRSOffsetSlots
	out["csi-rs-period-slots"] = cfg.CSIRSPeriodSlots
	out["csi-rs-symbol"] = cfg.CSIRSSymbol
	out["csi-report-offset"] = cfg.CSIReportOffsetSlots
	out["csi-report-period"] = cfg.CSIReportPeriodSlots
	out["csi-rs-nrof-ports"] = cfg.CSIRSNrofPorts
	// The report shape the PHY arms and the scheduler reads (mimo.go).
	csi, err := csiReportWidths(cfg)
	if err != nil {
		return nil, err
	}
	out["csi-cri-bits"] = csi.cri
	out["csi-ri-bits"] = csi.ri
	out["csi-max-rank"] = csi.maxRank
	out["csi-report-bits"] = csi.total
	// Sub-band CSI (TS 38.214 5.2.1.4): with cqi-FormatIndicator subbandCQI
	// the scheduler is told the sub-band's PRBs, which CSI-ReportConfig
	// subbandSize picks out of the pair Table 5.2.1.4-2 (generated) gives
	// this bandwidth part - the same value the UE derives from the same
	// table, so the report and the scheduler divide the band alike.
	if cfg.CSICQIFormatIndicator == 1 {
		// The report is for the UE's bandwidth part: the dedicated one when
		// the cell has one, else the carrier.
		nBWP := int64(policy.Cell.DLGridSize)
		if policy.Cell.DLBWPSize != 0 {
			nBWP = int64(policy.Cell.DLBWPSize)
		}
		size, err := subbandSizeOf(nBWP, cfg.CSISubbandSize)
		if err != nil {
			return nil, err
		}
		out["csi-subband-size"] = size
	} else {
		out["csi-subband-size"] = 0
	}
	out["csi-rs-cdm-type"] = cfg.CSIRSCdmType
	out["csi-rs-density"] = cfg.CSIRSDensity
	out["trs-configured"] = cfg.TRSConfigured
	out["trs-first-symbol"] = cfg.TRSFirstSymbol
	out["trs-period-slots"] = cfg.TRSPeriodSlots
	out["trs-offset-slots"] = cfg.TRSOffsetSlots
	out["trs-start-rb"] = cfg.TRSStartingRB
	out["trs-nrof-rbs"] = cfg.TRSNrofRBs
	out["trs-freq-domain-bitmap"] = cfg.TRSFreqDomainAllocBits
	out["prs-configured"] = cfg.PRSConfigured
	out["prs-num-symbols"] = cfg.PRSNumSymbols
	out["prs-comb-size"] = cfg.PRSCombSize
	out["prs-comb-offset"] = cfg.PRSCombOffset
	out["prs-first-symbol"] = cfg.PRSFirstSymbol
	out["prs-num-rbs"] = cfg.PRSNumRBs
	out["prs-start-rb"] = cfg.PRSStartRB
	out["prs-period"] = cfg.PRSPeriod
	out["prs-slot-offset"] = cfg.PRSSlotOffset
	out["prs-res-slot-offset"] = cfg.PRSResSlotOffset
	out["prs-rep"] = cfg.PRSRep
	out["prs-gap"] = cfg.PRSGap
	out["prs-n-id"] = cfg.PRSNID
	out["prs-power-offset"] = cfg.PRSPowerOffset
	out["csi-rs-freq-domain-row"] = cfg.CSIRSFreqDomainRow
	out["csi-rs-freq-domain-bitmap"] = int64(cfg.CSIRSFreqDomainBitmap)
	out["csi-rs-nrof-rbs"] = cfg.CSIRSNrofRBs
	// CSI-FrequencyOccupation.startingRB: the same CRB the UE is told,
	// pushed down so the CSI-RS PDU starts where the resource was
	// configured rather than at the CORESET#0 start.
	out["csi-rs-start-rb"] = cfg.CSIRSStartingRB
	out["pucch-resource-common"] = broadcast.PucchResourceCommon
	out["ra-response-window-slots"] = raResponseWindowSlots(broadcast.RaResponseWindow)
	out["ra-cont-resol-timer-ms"] = raContResolTimerMs(broadcast.RaContResolTimer)

	// The PUSCH k2 ladder, as broadcast. Rows beyond the list read 0,
	// which the C boundary never selects (pusch-tda-count bounds it).
	out["pusch-tda-count"] = int64(len(broadcast.PUSCHTimeDomainAlloc))
	for i := 0; i < MaxPUSCHRows; i++ {
		var k2 int64
		if i < len(broadcast.PUSCHTimeDomainAlloc) {
			k2 = broadcast.PUSCHTimeDomainAlloc[i].K2
		}
		out[fmt.Sprintf("pusch-k2-%d", i)] = k2
	}
	// The SS/PBCH burst and its Type0-PDCCH occasions, as cell.Resolve
	// derived them from ssb-PositionsInBurst (TS 38.213 clauses 4.1
	// and 13). Entries beyond ssb-count read 0 and are never selected.
	out["ssb-period-slots"] = int64(policy.Cell.SSBPeriodSlots)
	out["ssb-count"] = int64(len(policy.Cell.SSBIndices))
	out["sib1-period-slots"] = int64(policy.Cell.SIB1PeriodSlots)
	for i := 0; i < MaxSSBBlocks; i++ {
		var index, slot, ssbFirst, sib1Slot, first int64
		if i < len(policy.Cell.SSBIndices) {
			index = int64(policy.Cell.SSBIndices[i])
			slot = int64(policy.Cell.SSBSlots[i])
			ssbFirst = int64(policy.Cell.SSBFirstSymbols[i])
			sib1Slot = int64(policy.Cell.SIB1Slots[i])
			first = int64(policy.Cell.SIB1PDCCHFirstSymbol[i])
		}
		out[fmt.Sprintf("ssb-index-%d", i)] = index
		out[fmt.Sprintf("ssb-slot-%d", i)] = slot
		out[fmt.Sprintf("ssb-first-symbol-%d", i)] = ssbFirst
		out[fmt.Sprintf("sib1-slot-%d", i)] = sib1Slot
		out[fmt.Sprintf("sib1-pdcch-first-symbol-%d", i)] = first
	}
	out["msg4-pucch-n-cce"] = nCCE
	out["common-pdcch-start-symbol"] = commonStart
	out["sib1-pdsch-start-symbol"] = sib1Start
	out["sib1-pdsch-num-symbols"] = sib1Symbols
	out["dl-data-start-symbol"] = dlStart
	out["dl-data-num-symbols"] = dlSymbols
	// The DM-RS symbols of the same row under DCI format 1_1: TS 38.214
	// 5.1.6.2 applies the dedicated dmrs-AdditionalPosition (PDSCH-Config
	// DMRS-DownlinkConfig, the one buildSetupDLBWP sends) where DCI 1_0
	// assumes pos2 -- so the UE-specific PDSCH is transmitted, and its
	// transport block sized, on a DM-RS pattern of its own. On a cell
	// with pos1 and the S2 L12 row that is symbols 2 and 11 against the
	// common row's 2, 7 and 11.
	if cfg.PDSCHDMRSAdditionalPosition < 0 || cfg.PDSCHDMRSAdditionalPosition > 3 {
		return nil, fmt.Errorf("rrc_dedicated.pdsch_dmrs_additional_position=%d is outside enum pos0..pos3", cfg.PDSCHDMRSAdditionalPosition)
	}
	if ded, ok := pdschDMRSSymbolMaskAddPos(policy.Cell.DMRSTypeAPosition, dlStart, dlSymbols,
		cfg.PDSCHDMRSAdditionalPosition); ok {
		out["dl-data-dedicated-dmrs-symb-pos"] = ded
	} else {
		return nil, fmt.Errorf("cannot derive the dedicated PDSCH DM-RS for dmrs-TypeA-Position=%d, dmrs-AdditionalPosition=%d and symbols [%d,%d)",
			policy.Cell.DMRSTypeAPosition, cfg.PDSCHDMRSAdditionalPosition, dlStart, dlStart+dlSymbols)
	}
	// The DM-RS configuration bounds the layers (TS 38.211 Table
	// 7.4.1.1.2-5) and selects the antenna-port table; more than four
	// layers take two codewords (TS 38.211 Table 7.3.1.3-1); a
	// double-symbol DM-RS (maxLength len2) has its own positions
	// (Table 7.4.1.1.2-4, pos0/pos1 only), on which a two-symbol row of
	// Table 7.3.1.2.2-2/-4 is sent and sized.
	if cfg.PDSCHDMRSType != 1 && cfg.PDSCHDMRSType != 2 {
		return nil, fmt.Errorf("rrc_dedicated.pdsch_dmrs_type=%d: 1 (absent) or 2 (type2)", cfg.PDSCHDMRSType)
	}
	if cfg.PDSCHDMRSMaxLength != 1 && cfg.PDSCHDMRSMaxLength != 2 {
		return nil, fmt.Errorf("rrc_dedicated.pdsch_dmrs_max_length=%d: 1 (absent) or 2 (len2)", cfg.PDSCHDMRSMaxLength)
	}
	if maxL := dmrsMaxLayers(cfg.PDSCHDMRSType, cfg.PDSCHDMRSMaxLength); cfg.DLMaxLayers > maxL {
		return nil, fmt.Errorf("rrc_dedicated.dl_max_layers=%d exceeds the %d DM-RS ports of dmrs-Type %d / maxLength %d (TS 38.211 Table 7.4.1.1.2-5)",
			cfg.DLMaxLayers, maxL, cfg.PDSCHDMRSType, cfg.PDSCHDMRSMaxLength)
	}
	out["pdsch-dmrs-type"] = cfg.PDSCHDMRSType
	out["pdsch-dmrs-max-length"] = cfg.PDSCHDMRSMaxLength
	out["pdsch-max-codewords"] = pdschMaxCodewords(cfg)
	out["dl-data-dedicated-dmrs2-symb-pos"] = 0
	if cfg.PDSCHDMRSMaxLength == 2 {
		if cfg.PDSCHDMRSAdditionalPosition > 1 {
			return nil, fmt.Errorf("rrc_dedicated.pdsch_dmrs_additional_position=%d: a double-symbol DM-RS has positions for pos0 and pos1 only (TS 38.211 Table 7.4.1.1.2-4)",
				cfg.PDSCHDMRSAdditionalPosition)
		}
		m, ok := pdschDMRSSymbolMaskDouble(policy.Cell.DMRSTypeAPosition, dlStart, dlSymbols, cfg.PDSCHDMRSAdditionalPosition)
		if !ok {
			return nil, fmt.Errorf("cannot derive the double-symbol PDSCH DM-RS for dmrs-TypeA-Position=%d, dmrs-AdditionalPosition=%d and symbols [%d,%d)",
				policy.Cell.DMRSTypeAPosition, cfg.PDSCHDMRSAdditionalPosition, dlStart, dlStart+dlSymbols)
		}
		out["dl-data-dedicated-dmrs2-symb-pos"] = m
	}
	if err := specialSlotPDSCHRow(out, broadcast.PDSCHTimeDomainAlloc, policy.Cell, cfg); err != nil {
		return nil, err
	}
	out["ul-data-start-symbol"] = ulStart
	out["ul-data-num-symbols"] = ulSymbols
	out["pucch-csi-start-symbol"] = cfg.SRSym
	out["pucch-csi-num-symbols"] = cfg.CSINrofSymbols
	out["pucch-csi-format"] = cfg.CSIFormat
	out["pucch-csi-add-dmrs"] = cfg.CSIAddDMRS
	out["pucch-csi-pi2bpsk"] = cfg.CSIPi2BPSK
	out["csi-part2-bits"] = cfg.CSIPart2Bits
	out["sfi-rnti"] = cfg.SFIRNTI
	out["sfi-period-slots"] = cfg.SFIPeriodSlots
	out["sfi-offset-slots"] = cfg.SFIOffsetSlots
	out["sfi-dci-payload-bits"] = cfg.SFIDCIPayloadBits
	out["sfi-combination-index"] = cfg.SFICombinationIdx
	out["pucch-csi-occ-len"] = cfg.CSIOCCLength
	out["pucch-csi-occ-idx"] = cfg.CSIOCCIndex
	if out["pucch-csi-freq-hop"] == 0 {
		out["pucch-csi-second-hop-prb"] = cfg.CSIPRB
	}
	out["srs-config-index"] = cfg.SRSCSRS
	// The SRS resource the RRCSetup configures, as the scheduler arms it:
	// ports (TS 38.331 nrofSRS-Ports ENUMERATED {port1, ports2, ports4}),
	// the aperiodic trigger state and slot offset of its resource set
	// (TS 38.214 6.2.1: transmitted in slot n + k, k = slotOffset, after
	// a DCI whose SRS request selects the set, TS 38.212 Table
	// 7.3.1.1.2-24), its symbols from l0 = N_symb_slot - 1 - l_offset
	// (TS 38.211 6.4.1.4.1), its comb, and the PRBs it sounds
	// (srsBandwidth, 6.4.1.4.3). The local srs_bandwidth_* knobs must
	// state the same PRBs: they carry the answer to the PHY report
	// request and cannot disagree with the resource the UE was given.
	if cfg.SRSNrofPorts < 0 || cfg.SRSNrofPorts > 2 {
		return nil, fmt.Errorf("rrc_dedicated.srs_nrof_ports=%d is outside enum 0..2", cfg.SRSNrofPorts)
	}
	out["srs-nrof-ports"] = int64(1) << uint(cfg.SRSNrofPorts)
	if cfg.SRSAperiodicTrigger < 1 || cfg.SRSAperiodicTrigger > 3 {
		return nil, fmt.Errorf("rrc_dedicated.srs_aperiodic_trigger=%d is outside 1..3", cfg.SRSAperiodicTrigger)
	}
	out["srs-aperiodic-trigger"] = cfg.SRSAperiodicTrigger
	if cfg.SRSSlotOffset < 1 || cfg.SRSSlotOffset > 32 {
		return nil, fmt.Errorf("rrc_dedicated.srs_slot_offset=%d is outside 1..32", cfg.SRSSlotOffset)
	}
	out["srs-slot-offset"] = cfg.SRSSlotOffset
	// The sequenceId the SRS-Resource IE carries (TS 38.211 6.4.1.4.2):
	// the PHY correlates against the sequence the UE was told to send.
	out["srs-sequence-id"] = cfg.SRSSequenceID
	out["srs-resource-type"] = srsResourceTypeAperiodicFAPI
	out["srs-nrof-symbols"] = int64(1) << srsResourceNrofSymbolsIdx
	out["srs-repetition"] = int64(1) << srsResourceRepetitionIdx
	out["srs-comb"] = srsResourceCombSize
	// TS 38.211 6.4.1.4.1: l_offset >= N_symb^SRS - 1.
	if srsResourceStartPosition < (int64(1)<<srsResourceNrofSymbolsIdx)-1 {
		return nil, fmt.Errorf("sib: SRS startPosition %d is below nrofSymbols - 1", srsResourceStartPosition)
	}
	out["srs-l0"] = int64(cell.SymbolsPerSlot) - 1 - srsResourceStartPosition
	srsStart, srsSize, err := srsBandwidth(cfg.SRSCSRS, srsResourceBSRS, srsResourceBHop,
		srsResourceFreqDomainPos, srsResourceFreqDomainShift)
	if err != nil {
		return nil, err
	}
	if out["srs-bandwidth-index"] != srsResourceBSRS ||
		out["srs-bandwidth-size"] != srsSize || out["srs-bandwidth-start"] != srsStart {
		return nil, fmt.Errorf("scheduler_radio.srs_bandwidth_index/size/start = %d/%d/%d disagree with the configured SRS resource: c-SRS %d, b-SRS %d gives m_SRS,B = %d RB from RB %d (TS 38.211 Table 6.4.1.4.3-1)",
			out["srs-bandwidth-index"], out["srs-bandwidth-size"], out["srs-bandwidth-start"],
			cfg.SRSCSRS, srsResourceBSRS, srsSize, srsStart)
	}
	// TS 38.331 SRS-ResourceSet usage is an ENUMERATED index. The
	// checked-in local P7 schema counts report_type entries by popcount
	// of its usage bitmap, so the boundary carries the selected index as
	// one bit instead of duplicating a second usage choice.
	if cfg.SRSUsage < 0 || cfg.SRSUsage > 3 {
		return nil, fmt.Errorf("rrc_dedicated.srs_usage=%d is outside enum 0..3", cfg.SRSUsage)
	}
	out["srs-usage"] = int64(1) << uint(cfg.SRSUsage)
	// Checked-in SCF 222.10.00 Table 3.4.2.3-1 represents the TS 38.331
	// signed -8..15 dB powerControlOffset as wire values 0..23.
	if cfg.CSIRSPowerControlOffset < -8 || cfg.CSIRSPowerControlOffset > 15 {
		return nil, fmt.Errorf("rrc_dedicated.csi_rs_power_control_offset=%d is outside -8..15 dB",
			cfg.CSIRSPowerControlOffset)
	}
	out["csi-rs-power-control-offset"] = cfg.CSIRSPowerControlOffset + 8
	out["csi-rs-power-control-offset-ss"] = cfg.CSIRSPowerControlOffsetSS
	out["drb-lcid-offset"] = int64(policy.DRBLCIDOffset)

	var problems []string
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
	}
	if policy.Cell.SlotsPerPeriod <= 0 ||
		len(policy.Cell.SlotDir) < int(policy.Cell.SlotsPerPeriod) {
		problems = append(problems, "resolved TDD slot map is incomplete")
	} else {
		direction := func(slot int64) uint8 {
			return policy.Cell.SlotDir[slot%int64(policy.Cell.SlotsPerPeriod)]
		}
		if delta, ok := msg3DeltaSlots(policy.Cell.SCSCommon); !ok {
			problems = append(problems, fmt.Sprintf(
				"SCS numerology mu=%d has no Msg3 delta in local TS 38.214 Table 6.1.2.1.1-5",
				policy.Cell.SCSCommon))
		} else {
			// TS 38.214 6.1.2.1: the RAR grant's time resource names a
			// row; Msg3 lands k2 + delta slots after the RAR. The
			// scheduler sends the RAR in a full DL slot from which some
			// row reaches a full UL slot, so one such slot must exist.
			msg3Reach := false
			for d := int64(0); d < int64(policy.Cell.SlotsPerPeriod) && !msg3Reach; d++ {
				if direction(d) != cell.SlotDL {
					continue
				}
				for _, row := range broadcast.PUSCHTimeDomainAlloc {
					if direction(d+row.K2+delta) == cell.SlotUL {
						msg3Reach = true
						break
					}
				}
			}
			require(msg3Reach,
				"no full DL slot plus delta %d reaches a full UL slot of the resolved TDD pattern through any broadcast PUSCH row's k2",
				delta)
		}
		// TS 38.213 9.2.4 places an SR occasion at every slot where
		// (slot - offset) mod periodicity == 0, and 9.2.5.2 places the
		// periodic CSI report the same way; TS 38.214 5.1.6.1 has the
		// CSI-RS transmitted on its own period and offset. An occasion in
		// a slot the TDD pattern does not give to that direction is one
		// nobody can use: the UE can never transmit an SR the gNB is
		// listening for, and a CSI-RS placed in an uplink slot is never
		// sent, so the report it is measured for has nothing in it.
		//
		// This check exists because both offsets were, until this change,
		// ignored: the scheduler derived its own from the C-RNTI and the
		// RRCSetup carried that derived value, so a configured offset
		// pointing at a downlink slot looked like it worked.
		for _, occasion := range []struct {
			name           string
			offset, period int64
			want           uint8
			direction      string
		}{
			{"rrc_dedicated.sr_offset_slots", out["sr-offset-slots"], out["sr-period-slots"], cell.SlotUL, "full UL"},
			{"rrc_dedicated.csi_report_offset_slots", out["csi-report-offset"], out["csi-report-period"], cell.SlotUL, "full UL"},
			{"rrc_dedicated.csi_rs_offset_slots", out["csi-rs-offset-slots"], out["csi-rs-period-slots"], cell.SlotDL, "full DL"},
		} {
			if !(occasion.period > 0 && occasion.offset >= 0 && occasion.offset < occasion.period) {
				problems = append(problems, fmt.Sprintf(
					"%s=%d is not inside its %d-slot periodicity",
					occasion.name, occasion.offset, occasion.period))
				continue
			}
			// The occasions of one period walk the TDD pattern whenever the
			// periodicity is not a whole number of patterns, so every
			// distinct slot they reach has to be checked, not just the
			// first.
			for k := int64(0); k < int64(policy.Cell.SlotsPerPeriod); k++ {
				slot := occasion.offset + k*occasion.period
				if direction(slot) != occasion.want {
					problems = append(problems, fmt.Sprintf(
						"%s=%d places an occasion in slot %d, which is not a %s slot in the resolved TDD pattern",
						occasion.name, occasion.offset,
						slot%int64(policy.Cell.SlotsPerPeriod), occasion.direction))
					break
				}
			}
		}
	}
	require(commonStart+int64(policy.Cell.CORESET0NumSymbols) <= 14,
		"common PDCCH start %d plus CORESET#0 symbols %d exceeds a slot",
		commonStart, policy.Cell.CORESET0NumSymbols)
	require(out["common-pdcch-first-cce-index"]+
		out["common-pdcch-aggregation-level"] <= nCCE,
		"common PDCCH first CCE plus aggregation exceeds resolved N_CCE %d", nCCE)
	// The common search spaces are built with candidates at
	// aggregation level 4 only, so that is the only level the UE
	// monitors for DCI 0_0/1_0 with its C-RNTI, RA-RNTI or TC-RNTI.
	require(out["common-pdcch-aggregation-level"] == 4,
		"common PDCCH aggregation level %d: the common search spaces configure candidates at aggregation level 4 only",
		out["common-pdcch-aggregation-level"])
	require(out["common-pdcch-candidates"] > 0,
		"the common search spaces configure no aggregation-level-4 candidates: no DCI 0_0/1_0 could be monitored")
	require(out["msg4-pucch-cce-index"] < nCCE,
		"Msg4 PUCCH CCE index must be below resolved N_CCE %d", nCCE)
	require(out["sib1-rb-start"]+out["sib1-min-rb-size"] <=
		int64(policy.Cell.CORESET0BWPSize),
		"SIB1 RB range exceeds resolved CORESET#0 BWP size %d",
		policy.Cell.CORESET0BWPSize)
	require(out["dl-data-rb-start"] < int64(policy.Cell.CORESET0BWPSize),
		"DL-data RB start must be below resolved CORESET#0 BWP size %d",
		policy.Cell.CORESET0BWPSize)
	require(out["rar-rb-start"]+out["rar-rb-step"] <=
		int64(policy.Cell.CORESET0BWPSize) &&
		out["rar-max-rb-size"] <= int64(policy.Cell.CORESET0BWPSize),
		"RAR RB range/max exceeds resolved CORESET#0 BWP size %d",
		policy.Cell.CORESET0BWPSize)
	csiSpan := (cfg.CSIResources-1)*cfg.CSIPRBStride + cfg.CSINrofPRBs
	require(cfg.CSIResources >= 1 && cfg.CSIPRBStride >= cfg.CSINrofPRBs,
		"rrc_dedicated.csi_resources=%d blocks need csi_prb_stride=%d of at least the %d PRBs of one format-2 resource",
		cfg.CSIResources, cfg.CSIPRBStride, cfg.CSINrofPRBs)
	// Format 0 and format 2 have no common multiplexing (TS 38.211 6.3.2):
	// on the shared symbol no format-2 block may hold the format-0 PRB.
	for j := int64(0); j < cfg.CSIResources && cfg.CSIPRBStride > 0; j++ {
		lo := cfg.CSIPRB + j*cfg.CSIPRBStride
		require(cfg.SRPRB+cfg.SRNrofPRBs <= lo || cfg.SRPRB >= lo+cfg.CSINrofPRBs,
			"rrc_dedicated.sr_prb=%d (a pool of %d) lies inside format-2 block %d (PRB %d..%d) on the same symbol",
			cfg.SRPRB, cfg.SRNrofPRBs, j, lo, lo+cfg.CSINrofPRBs-1)
	}
	require(cfg.CSIPRB >= 0 && cfg.CSINrofPRBs > 0 &&
		cfg.CSIPRB+csiSpan <= int64(policy.Cell.ULGridSize),
		"CSI PUCCH PRB range exceeds resolved UL grid %d", policy.Cell.ULGridSize)
	require(out["pucch-csi-second-hop-prb"] >= 0 &&
		out["pucch-csi-second-hop-prb"] < int64(policy.Cell.ULGridSize),
		"CSI PUCCH second-hop PRB must be below resolved UL grid %d",
		policy.Cell.ULGridSize)
	require(out["srs-bandwidth-start"]+out["srs-bandwidth-size"] <=
		int64(policy.Cell.ULGridSize),
		"SRS bandwidth exceeds resolved UL grid %d", policy.Cell.ULGridSize)
	// TS 38.331 CSI-FrequencyOccupation nrofRBs: "If the configured value
	// is larger than the width of the corresponding BWP, the UE shall assume
	// that the actual CSI-RS bandwidth is equal to the width of the BWP." The
	// resource the UE measures is the clipped one, and that is what must fit
	// the grid (the scheduler clips the same way, CSI_RS_ACTUAL_RBS).
	csiWidth := int64(policy.Cell.DLGridSize)
	if policy.Cell.DLBWPSize != 0 {
		csiWidth = int64(policy.Cell.DLBWPSize)
	}
	csiActual := cfg.CSIRSNrofRBs
	if csiActual > csiWidth {
		csiActual = csiWidth
	}
	require(cfg.CSIRSStartingRB >= 0 &&
		cfg.CSIRSStartingRB+csiActual <= int64(policy.Cell.DLGridSize),
		"CSI-RS startingRB %d + actual nrofRBs %d (configured %d, bandwidth part %d) exceeds resolved DL grid %d",
		cfg.CSIRSStartingRB, csiActual, cfg.CSIRSNrofRBs, csiWidth, policy.Cell.DLGridSize)

	// Two receptions on one PRB in one slot: the dedicated PUCCH PRB and
	// the CSI PUCCH PRBs share the uplink slots with the PRACH occasion
	// and with the common PUCCH resources, so they must lie outside both.
	//
	// PRACH: N_RB^RA of TS 38.211 Table 6.3.3.2-1 from msg1-FrequencyStart
	// (RACH-ConfigGeneric). Common PUCCH: TS 38.213 9.2.1 places r_PUCCH
	// < 8 at RB_BWP^offset + floor(r_PUCCH / N_CS) from the lower edge of
	// the initial UL BWP and r_PUCCH >= 8 at the mirror from the upper
	// edge, for the Table 9.2.1-1 row pucch-ResourceCommon selects; every
	// UE's Msg4 HARQ-ACK lands on one of those PRBs.
	overlaps := func(a0, an, b0, bn int64) bool {
		return an > 0 && bn > 0 && a0 < b0+bn && b0 < a0+an
	}
	prachRB, prachOK := prachRBWidth(policy.Cell.PRACHSequenceLength,
		policy.Cell.PRACHSubCSpacing, policy.Cell.SCSCommon)
	require(prachOK,
		"PRACH sequence length index %d with PRACH SCS mu=%d and PUSCH SCS mu=%d has no N_RB^RA row in TS 38.211 Table 6.3.3.2-1",
		policy.Cell.PRACHSequenceLength, policy.Cell.PRACHSubCSpacing, policy.Cell.SCSCommon)
	if prachOK {
		prachStart := int64(policy.Cell.PRACHK1)
		require(!overlaps(cfg.SRPRB, cfg.SRNrofPRBs, prachStart, prachRB),
			"rrc_dedicated.sr_prb=%d (a pool of %d) lies in the PRACH occasion PRBs %d..%d (msg1-FrequencyStart %d, N_RB^RA %d)",
			cfg.SRPRB, cfg.SRNrofPRBs, prachStart, prachStart+prachRB-1, prachStart, prachRB)
		require(!overlaps(cfg.CSIPRB, csiSpan, prachStart, prachRB),
			"rrc_dedicated.csi_prb=%d..%d lies in the PRACH occasion PRBs %d..%d (msg1-FrequencyStart %d, N_RB^RA %d)",
			cfg.CSIPRB, cfg.CSIPRB+cfg.CSINrofPRBs-1, prachStart, prachStart+prachRB-1, prachStart, prachRB)
	}
	if lo, span, ok := commonPUCCHPRBSpan(broadcast.PucchResourceCommon, int64(policy.Cell.ULGridSize)); ok {
		for _, block := range [][2]int64{{lo, span}, {int64(policy.Cell.ULGridSize) - lo - span, span}} {
			require(!overlaps(cfg.SRPRB, 1, block[0], block[1]),
				"rrc_dedicated.sr_prb=%d lies in the common PUCCH PRBs %d..%d of TS 38.213 Table 9.2.1-1 row %d",
				cfg.SRPRB, block[0], block[0]+block[1]-1, broadcast.PucchResourceCommon)
			require(!overlaps(cfg.CSIPRB, csiSpan, block[0], block[1]),
				"rrc_dedicated.csi_prb=%d..%d lies in the common PUCCH PRBs %d..%d of TS 38.213 Table 9.2.1-1 row %d",
				cfg.CSIPRB, cfg.CSIPRB+cfg.CSINrofPRBs-1, block[0], block[0]+block[1]-1, broadcast.PucchResourceCommon)
		}
	}
	require(cfg.SRSCSRS >= 0 && cfg.SRSCSRS <= 63,
		"rrc_dedicated.srs_c_srs must be in 0..63")
	require(cfg.SRSym >= 0 && cfg.CSINrofSymbols > 0 &&
		cfg.SRSym+cfg.CSINrofSymbols <= 14,
		"RRC CSI PUCCH symbol shape must fit one 14-symbol slot")
	require(cfg.CSIRSPowerControlOffsetSS >= 0 &&
		cfg.CSIRSPowerControlOffsetSS <= 3,
		"rrc_dedicated.csi_rs_power_control_offset_ss must be in 0..3")
	require(policy.DRBLCIDOffset >= 3 && policy.DRBLCIDOffset <= 31,
		"access.drb_logical_channel.lcid_offset must be in 3..31")
	if err := dmrsWithin("scheduler_radio.sib1_pdsch_dmrs_symb_pos",
		out["sib1-pdsch-dmrs-symb-pos"], sib1Start, sib1Symbols); err != nil {
		problems = append(problems, err.Error())
	}
	if err := dmrsWithin("scheduler_radio.dl_data_dmrs_symb_pos",
		out["dl-data-dmrs-symb-pos"], dlStart, dlSymbols); err != nil {
		problems = append(problems, err.Error())
	}
	if err := dmrsWithin("scheduler_radio.ul_data_dmrs_symb_pos",
		out["ul-data-dmrs-symb-pos"], ulStart, ulSymbols); err != nil {
		problems = append(problems, err.Error())
	}
	for _, pdsch := range []struct {
		key, name    string
		start, count int64
	}{
		{"sib1-pdsch-dmrs-symb-pos", "scheduler_radio.sib1_pdsch_dmrs_symb_pos", sib1Start, sib1Symbols},
		{"dl-data-dmrs-symb-pos", "scheduler_radio.dl_data_dmrs_symb_pos", dlStart, dlSymbols},
	} {
		expected, ok := pdschDMRSSymbolMask(policy.Cell.DMRSTypeAPosition, pdsch.start, pdsch.count)
		if !ok {
			problems = append(problems, fmt.Sprintf(
				"cannot derive PDSCH DM-RS for dmrs-TypeA-Position=%d and symbols [%d,%d)",
				policy.Cell.DMRSTypeAPosition, pdsch.start, pdsch.start+pdsch.count))
			continue
		}
		require(out[pdsch.key] == expected,
			"%s=%#x disagrees with the UE-derived mask %#x for symbols [%d,%d) from local TS 38.211 Table 7.4.1.1.2-3 (mapping type A, dmrs-AdditionalPosition pos2 per TS 38.214 clause 5.1.6.2)",
			pdsch.name, out[pdsch.key], expected, pdsch.start, pdsch.start+pdsch.count)
	}
	if out["msg3-frequency-hopping"] == 0 {
		expected, ok := msg3DMRSSymbolMask(policy.Cell.DMRSTypeAPosition, ulSymbols)
		if !ok {
			problems = append(problems, fmt.Sprintf(
				"cannot derive Msg3 DM-RS for dmrs-TypeA-Position=%d and duration=%d",
				policy.Cell.DMRSTypeAPosition, ulSymbols))
		} else {
			require(out["ul-data-dmrs-symb-pos"] == expected,
				"scheduler_radio.ul_data_dmrs_symb_pos=%#x disagrees with the UE-derived Msg3 mask %#x from local TS 38.211 Table 6.4.1.1.3-3",
				out["ul-data-dmrs-symb-pos"], expected)
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("radio-resource policy: %s", strings.Join(problems, "; "))
	}
	return out, nil
}

// RACHResourcesToUEConfig reports RACH-ConfigCommon from the explicit SIB1
// configuration broadcast by the active cell. It supplies no defaults.
//
// TS 38.331 section 6.3.2 defines RACH-ConfigGeneric with
// prach-ConfigurationIndex (0..255), msg1-FDM {one,two,four,eight},
// msg1-FrequencyStart (0..maxRB-1) and zeroCorrelationZoneConfig
// (0..15); RACH-ConfigCommon adds prach-RootSequenceIndex and
// restrictedSetConfig. These are configuration values, not constants.
func RACHResourcesToUEConfig(cfg Config) map[string]int64 {
	if !cfg.fromConfig {
		panic("sib: no sib1 configuration installed before RACH-resource projection")
	}
	return map[string]int64{
		"prach-config-index":    cfg.PrachConfigIndex,
		"zero-corr-zone":        cfg.ZeroCorrZoneConfig,
		"root-sequence-index":   cfg.PrachRootSeqL139,
		"msg1-fdm":              cfg.Msg1FDM,
		"msg1-frequency-start":  cfg.Msg1FrequencyStart,
		"restricted-set-config": cfg.RestrictedSetConfig,
		"msg1-scs":              cfg.SCS,
	}
}

// BuildCellGroupConfig returns just the masterCellGroup octets — the
// DU's CellGroupConfig, sent to the CU as the F1AP DU-to-CU RRC
// Container (TS 38.473 §9.3.1.26) so the CU's RRCSetup carries the
// radio configuration the DU's scheduler actually serves.
func BuildCellGroupConfig(cfg RRCSetupConfig) ([]byte, error) {
	return buildSetupCellGroup(cfg)
}

// BuildCellGroupConfigForUE builds the DU-to-CU RRC Container for ONE
// UE: the cell configuration plus that UE's own dedicated PUCCH
// resource (TS 38.473 §9.3.1.26 is a per-UE IE).
// srOffsetSlots is the SR occasion offset the SCHEDULER armed for this
// UE. It is passed in, not recomputed: it depends on which slots the
// TDD pattern makes uplink-capable, and a second derivation here is how
// two copies of one value start to disagree.
// csiPRB is this UE's PUCCH format-2 block and csiReportOffsetSlots its
// report occasion, both as the scheduler derives them from the C-RNTI
// (gnb_pucch_f2_prb_for_rnti, gnb_csi_report_offset_for_rnti): format 2
// has no multiplexing between UEs (TS 38.211 6.3.2.5), so no two UEs may
// hold the same block in the same slot.
// srPRB and srInitialCS are the format-0 resource the scheduler assigned
// the UE - the pool's block and the cyclic shift on it
// (bridge.PUCCHFormat0PRBFor, PUCCHFormat0CSFor): no two admitted UEs
// hold the same pair.
func BuildCellGroupConfigForUE(cfg RRCSetupConfig, cRNTI uint16,
	srOffsetSlots, csiReportOffsetSlots, csiPRB, srPRB, srInitialCS int64, srTimeDomainOCC ...int64) ([]byte, error) {
	if srPRB < cfg.SRPRB || srPRB >= cfg.SRPRB+cfg.SRNrofPRBs {
		return nil, fmt.Errorf("the UE's format-0 PRB %d is outside the pool %d..%d", srPRB, cfg.SRPRB, cfg.SRPRB+cfg.SRNrofPRBs-1)
	}
	cfg.SRPRB = srPRB
	cfg.SRInitialCS = srInitialCS
	// The orthogonal sequence of a format-1 resource, when the cell's
	// resource set 0 holds one: the UE is told the pair the scheduler
	// gave it (TS 38.211 6.3.2.4.1).
	if len(srTimeDomainOCC) > 0 {
		cfg.SRTimeDomainOCC = srTimeDomainOCC[0]
	}
	cfg.SROffsetSlots = srOffsetSlots
	cfg.CSIReportOffsetSlots = csiReportOffsetSlots
	cfg.CSIPRB = csiPRB
	return buildSetupCellGroup(cfg)
}

// BuildRRCSetup constructs the DL-CCCH RRCSetup message and returns its
// UPER encoding (the Msg4 MAC SDU).
func BuildRRCSetup(cfg RRCSetupConfig) ([]byte, error) {
	mcg, err := buildSetupCellGroup(cfg)
	if err != nil {
		return nil, err
	}
	srb1 := rrcgen.SRBToAddModList{{SrbIdentity: rrcgen.SRBIdentity(1)}}
	setup := &rrcgen.RRCSetup{
		RrcTransactionIdentifier: rrcgen.RRCTransactionIdentifier(cfg.TransactionID),
		CriticalExtensions: rrcgen.RRCSetupCriticalExtensions{
			Present: rrcgen.RRCSetupCriticalExtensionsPresentRrcSetup,
			RrcSetup: &rrcgen.RRCSetupIEs{
				RadioBearerConfig: rrcgen.RadioBearerConfig{SrbToAddModList: &srb1},
				MasterCellGroup:   mcg,
			},
		},
	}
	msg := rrcgen.DLCCCHMessage{
		Message: rrcgen.DLCCCHMessageType{
			Present: rrcgen.DLCCCHMessageTypePresentC1,
			C1: &rrcgen.DLCCCHMessageTypeC1{
				Present:  rrcgen.DLCCCHMessageTypeC1PresentRrcSetup,
				RrcSetup: setup,
			},
		},
	}
	return msg.MarshalUPER()
}

// buildSetupCellGroup builds the masterCellGroup octets: SRB1 RLC-AM
// bearer + MAC cell group + the dedicated PHY configuration the
// scheduler serves (PUCCH SR/CSI resources, PUSCH, aperiodic SRS,
// CSI measurement on the SSB).
func buildSetupCellGroup(cfg RRCSetupConfig) ([]byte, error) {
	if !cfg.fromConfig {
		return nil, fmt.Errorf("rrc_dedicated: no configuration installed; " +
			"load the deployment's rrc_dedicated block before building CellGroupConfig")
	}
	// -- SRB1 RLC bearer ----------------------------------------------
	// TS 38.331 §5.3.1.1: "RRC connection establishment involves the
	// establishment of SRB1." SRB1 is what this message exists to set
	// up, so its identity belongs to the procedure, not a deployment.
	srbID := rrcgen.SRBIdentity(1)
	// The logical channel is the bearer's own identity, not a second
	// number: TS 38.321 Table 6.2.1-1 gives codepoints "1-32  Identity
	// of the logical channel of DCCH, DTCH and multicast MTCH", and the
	// signalling bearers use their SRB identity as that identity.
	lcid := rrcgen.LogicalChannelIdentity(srbID)
	snLen := rrcgen.SNFieldLengthAM(cfg.RLCSNFieldLength)
	rlc := rrcgen.RLCBearerConfig{
		LogicalChannelIdentity: lcid,
		ServedRadioBearer: &rrcgen.RLCBearerConfigServedRadioBearer{
			Present:     rrcgen.RLCBearerConfigServedRadioBearerPresentSrbIdentity,
			SrbIdentity: &srbID,
		},
		RlcConfig: &rrcgen.RLCConfig{
			Present: rrcgen.RLCConfigPresentAm,
			Am: &struct {
				UlAMRLC rrcgen.ULAMRLC
				DlAMRLC rrcgen.DLAMRLC
			}{
				UlAMRLC: rrcgen.ULAMRLC{
					SnFieldLength:    &snLen,
					TPollRetransmit:  rrcgen.TPollRetransmit(cfg.RLCTPollRetransmit), // ms45
					PollPDU:          rrcgen.PollPDU(cfg.RLCPollPDU),                 // infinity
					PollByte:         rrcgen.PollByte(cfg.RLCPollByte),               // infinity
					MaxRetxThreshold: cfg.RLCMaxRetxThreshold,                        // t8
				},
				DlAMRLC: rrcgen.DLAMRLC{
					SnFieldLength:   &snLen,
					TReassembly:     rrcgen.TReassembly(cfg.RLCTReassembly),         // ms35
					TStatusProhibit: rrcgen.TStatusProhibit(cfg.RLCTStatusProhibit), // ms0
				},
			},
		},
		MacLogicalChannelConfig: &rrcgen.LogicalChannelConfig{},
	}
	lcg := cfg.LCPLogicalChannelGroup
	srID := rrcgen.SchedulingRequestId(cfg.SchedulingRequestID)
	f := false
	rlc.MacLogicalChannelConfig.UlSpecificParameters = &struct {
		Priority                          int64                       `aper:"valueLB:1,valueUB:16"`
		PrioritisedBitRate                int64                       `aper:"valueLB:0,valueUB:15"`
		BucketSizeDuration                int64                       `aper:"valueLB:0,valueUB:15"`
		AllowedServingCells               []rrcgen.ServCellIndex      `aper:"elemLB:0,elemUB:31,sizeLB:1,sizeUB:31,optional"`
		AllowedSCSList                    []rrcgen.SubcarrierSpacing  `aper:"sizeLB:1,sizeUB:5,optional"`
		MaxPUSCHDuration                  *int64                      `aper:"valueLB:0,valueUB:7,optional"`
		ConfiguredGrantType1Allowed       *int64                      `aper:"valueLB:0,valueUB:0,optional"`
		LogicalChannelGroup               *int64                      `aper:"valueLB:0,valueUB:7,optional"`
		SchedulingRequestID               *rrcgen.SchedulingRequestId `aper:"valueLB:0,valueUB:7,optional"`
		LogicalChannelSRMask              bool
		LogicalChannelSRDelayTimerApplied bool
	}{
		Priority:             cfg.LCPPriority,
		PrioritisedBitRate:   cfg.LCPPrioritisedBitRate, // infinity
		BucketSizeDuration:   cfg.LCPBucketSizeDuration, // ms1000
		LogicalChannelGroup:  &lcg,
		SchedulingRequestID:  &srID,
		LogicalChannelSRMask: f, LogicalChannelSRDelayTimerApplied: f,
	}

	// -- MAC cell group ------------------------------------------------
	mac := rrcgen.MACCellGroupConfig{
		SchedulingRequestConfig: &rrcgen.SchedulingRequestConfig{
			SchedulingRequestToAddModList: []rrcgen.SchedulingRequestToAddMod{{
				SchedulingRequestId: srID,
				SrTransMax:          cfg.SRTransMax, // n64
			}},
		},
		BsrConfig: &rrcgen.BSRConfig{
			PeriodicBSRTimer: cfg.PeriodicBSRTimer, // sf5
			RetxBSRTimer:     cfg.RetxBSRTimer,     // sf80
		},
		TagConfig: &rrcgen.TAGConfig{
			TagToAddModList: []rrcgen.TAG{{
				TagId: rrcgen.TAGId(cfg.TAGId),
				// The scheduler keeps the same timer (TS 38.321 5.2,
				// radio key time-alignment-timer-ms).
				TimeAlignmentTimer: rrcgen.TimeAlignmentTimer(cfg.TAGTimeAlignmentTimer)}},
		},
		DrxConfig: drxIE(cfg.DRX),
		CsiMask:   drxCSIMask(cfg.DRX),
		PhrConfig: &rrcgen.SetupReleasePHRConfig{
			Present: rrcgen.SetupReleasePHRConfigPresentSetup,
			Setup: &rrcgen.PHRConfig{
				PhrPeriodicTimer:       cfg.PHRPeriodicTimer,       // sf10
				PhrProhibitTimer:       cfg.PHRProhibitTimer,       // sf10
				PhrTxPowerFactorChange: cfg.PHRTxPowerFactorChange, // dB1
				MultiplePHR:            false,
				Dummy:                  false,
				PhrType2OtherCell:      false,
				PhrModeOtherCG:         cfg.PHRModeOtherCG, // real
			},
		},
		SkipUplinkTxDynamic: false,
	}

	// -- dedicated PHY --------------------------------------------------
	dlBWP, err := buildSetupDLBWP(cfg)
	if err != nil {
		return nil, err
	}
	ulBWP, err := buildSetupULBWP(cfg)
	if err != nil {
		return nil, err
	}
	firstDL := rrcgen.BWPId(cfg.FirstActiveDLBWPId)
	firstUL := rrcgen.BWPId(cfg.FirstActiveULBWPId)
	tag := rrcgen.TAGId(cfg.TAGId)
	nHarq := cfg.PDSCHNrofHARQProcesses
	// What the UE is told is what the scheduler will do, not a number
	// chosen here. This was the literal 2 while dl_max_layers was 1.
	maxLayers := cfg.DLMaxLayers
	pdschSrv := rrcgen.PDSCHServingCellConfig{
		NrofHARQProcessesForPDSCH: &nHarq,
		MaxMIMOLayers:             &maxLayers,
		XOverhead:                 xOverheadIE(cfg.DLXOverhead),
	}
	// Thirty-two processes: nrofHARQ-ProcessesForPDSCH-v1700 n32 (index 6 of
	// the startup enumeration), the Rel-15 field at its own ceiling n16 for
	// a UE without the extension; and the same count on the PUSCH
	// (nrofHARQ-ProcessesForPUSCH-r17 n32), the scheduler's HARQ pool being
	// one depth for both directions.
	nProc, err := harqProcessCount(cfg.PDSCHNrofHARQProcesses)
	if err != nil {
		return nil, err
	}
	n32 := nProc == 32
	if n32 {
		nHarq = 5
		pdschSrv.NrofHARQProcessesForPDSCHV1700 = i64(0)
	}
	// downlinkHARQ-FeedbackDisabled: one bit per process, process 0 leftmost.
	// SPEC[TS 38.331 6.3.2]: "Used to disable the DL HARQ feedback, sent in the uplink, per HARQ process ID. The first/leftmost bit corresponds to HARQ process ID 0, the next bit to HARQ process ID 1"
	if cfg.DLHARQFeedbackDisabled != nil {
		bs := rrcgen.DownlinkHARQFeedbackDisabledR17(bitString(leftmostFirst(uint64(*cfg.DLHARQFeedbackDisabled)), 32))
		pdschSrv.DownlinkHARQFeedbackDisabledR17 = &rrcgen.SetupReleaseDownlinkHARQFeedbackDisabledR17{
			Present: rrcgen.SetupReleaseDownlinkHARQFeedbackDisabledR17PresentSetup, Setup: &bs,
		}
	}
	csiMeas, err := buildSetupCSIMeas(cfg)
	if err != nil {
		return nil, err
	}
	// The dedicated downlink bandwidth part (TS 38.331 BWP-Downlink): the
	// UE is given the part the scheduler assigns in, as the resource
	// indicator value of its first block and width over the 275-block
	// grid the field is defined on, and told to make it active.
	var dlList []rrcgen.BWPDownlink
	if cfg.DLBWPSize != 0 {
		if cfg.FirstActiveDLBWPId == 0 {
			return nil, fmt.Errorf("sib: a dedicated downlink bandwidth part needs a first_active_dl_bwp_id above 0 (the initial part is 0)")
		}
		riv, err := bwpLocationAndBandwidth(cfg.DLBWPStart, cfg.DLBWPSize)
		if err != nil {
			return nil, err
		}
		dlList = []rrcgen.BWPDownlink{{
			BwpId: firstDL,
			BwpCommon: &rrcgen.BWPDownlinkCommon{
				GenericParameters: rrcgen.BWP{LocationAndBandwidth: riv,
					SubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SubcarrierSpacing)},
			},
			BwpDedicated: dlBWP,
		}}
	}
	var ulList []rrcgen.BWPUplink
	if cfg.ULBWPSize != 0 {
		if cfg.FirstActiveULBWPId == 0 {
			return nil, fmt.Errorf("sib: a dedicated uplink bandwidth part needs a first_active_ul_bwp_id above 0 (the initial part is 0)")
		}
		riv, err := bwpLocationAndBandwidth(cfg.ULBWPStart, cfg.ULBWPSize)
		if err != nil {
			return nil, err
		}
		ulList = []rrcgen.BWPUplink{{
			BwpId: firstUL,
			BwpCommon: &rrcgen.BWPUplinkCommon{
				GenericParameters: rrcgen.BWP{LocationAndBandwidth: riv,
					SubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SubcarrierSpacing)},
			},
			BwpDedicated: ulBWP,
		}}
		// A second part the scheduler can move the UE to (TS 38.213 12),
		// as wide as the first and named by its own BWP-Id.
		if cfg.ULBWP2Id != 0 {
			riv2, err := bwpLocationAndBandwidth(cfg.ULBWP2Start, cfg.ULBWPSize)
			if err != nil {
				return nil, err
			}
			ulList = append(ulList, rrcgen.BWPUplink{
				BwpId: rrcgen.BWPId(cfg.ULBWP2Id),
				BwpCommon: &rrcgen.BWPUplinkCommon{
					GenericParameters: rrcgen.BWP{LocationAndBandwidth: riv2,
						SubcarrierSpacing: rrcgen.SubcarrierSpacing(cfg.SubcarrierSpacing)},
				},
				BwpDedicated: ulBWP,
			})
		}
	}
	scd := rrcgen.ServingCellConfig{
		InitialDownlinkBWP:       dlBWP,
		DownlinkBWPToAddModList:  dlList,
		FirstActiveDownlinkBWPId: &firstDL,
		UplinkConfig: &rrcgen.UplinkConfig{
			InitialUplinkBWP:       ulBWP,
			UplinkBWPToAddModList:  ulList,
			FirstActiveUplinkBWPId: &firstUL,
			PuschServingCellConfig: puschServingCell(cfg.ULXOverhead, cfg.ULHARQMode, n32),
		},
		PdschServingCellConfig: &rrcgen.SetupReleasePDSCHServingCellConfig{
			Present: rrcgen.SetupReleasePDSCHServingCellConfigPresentSetup,
			Setup:   &pdschSrv,
		},
		PdcchServingCellConfig: slotFormatIndicator(cfg),
		CsiMeasConfig:          csiMeas,
		TagId:                  tag,
	}

	cg := rrcgen.CellGroupConfig{
		// The master cell group is cellGroupId 0 by definition
		// (TS 38.331 CellGroupConfig); this is derived, not a
		// parameter, and config.Registry classifies it so.
		CellGroupId:           0,
		RlcBearerToAddModList: []rrcgen.RLCBearerConfig{rlc},
		MacCellGroupConfig:    &mac,
		PhysicalCellGroupConfig: &rrcgen.PhysicalCellGroupConfig{
			PdschHARQACKCodebook: cfg.PDSCHHARQACKCodebook, // 0 semiStatic, 1 dynamic
		},
		SpCellConfig: &rrcgen.SpCellConfig{SpCellConfigDedicated: &scd},
	}
	return cg.MarshalUPER()
}

// bwpLocationAndBandwidth is a bandwidth part's locationAndBandwidth
// (TS 38.331 BWP): "The value of the field shall be interpreted as
// resource indicator value (RIV) as defined TS 38.214 [19] with
// assumptions as described in TS 38.213 [13], clause 12, i.e. setting
// NBWP=275."
func bwpLocationAndBandwidth(start, size int64) (int64, error) {
	const n = 275
	if size < 1 || start < 0 || start+size > n {
		return 0, fmt.Errorf("sib: a bandwidth part of %d resource blocks from %d has no locationAndBandwidth over %d", size, start, n)
	}
	if size-1 <= n/2 {
		return n*(size-1) + start, nil
	}
	return n*(n-size+1) + (n - 1 - start), nil
}

// orZero is a configured value, or zero when the field is absent.
// harqProcessBits is the width of the DCI 1_1 / 0_1 "HARQ process number"
// field the configuration gives: 4, or 5 with harq-ProcessNumberSizeDCI-1-1
// and -0-1 (n5), which a 32-process cell needs and which FR1 allows for up
// to four layers.
// SPEC[TS 38.331 6.3.2]: "For FR1, this field can only be configured when the maximum number of layers configured for PDSCH is no more than 4."
func harqProcessBits(cfg RRCSetupConfig, fr2 bool) (int64, error) {
	b := cfg.DCIHARQProcessBits
	if b != 4 && b != 5 {
		return 0, fmt.Errorf("rrc_dedicated.dci_harq_process_bits=%d: 4 (harq-ProcessNumberSizeDCI absent) or 5 (n5) (TS 38.212 7.3.1)", b)
	}
	if b == 5 && !fr2 && cfg.DLMaxLayers > 4 {
		return 0, fmt.Errorf("rrc_dedicated.dci_harq_process_bits=5 with dl_max_layers=%d in FR1: harq-ProcessNumberSizeDCI-1-1 needs at most four PDSCH layers (TS 38.331 6.3.2)", cfg.DLMaxLayers)
	}
	n, err := harqProcessCount(cfg.PDSCHNrofHARQProcesses)
	if err != nil {
		return 0, err
	}
	if n > 16 && b != 5 {
		return 0, fmt.Errorf("rrc_dedicated.pdsch_nrof_harq_processes names %d HARQ processes: a 4-bit DCI process number addresses 16, dci_harq_process_bits must be 5 (TS 38.212 7.3.1)", n)
	}
	return b, nil
}

// harqProcessCount is nrofHARQ-ProcessesForPDSCH as the enumeration index of
// the startup document: {n2, n4, n6, n10, n12, n16} of the Rel-15 field and,
// as index 6, n32 of nrofHARQ-ProcessesForPDSCH-v1700 (TS 38.331 6.3.2).
func harqProcessCount(idx int64) (int64, error) {
	values := [...]int64{2, 4, 6, 10, 12, 16, 32}
	if idx < 0 || idx >= int64(len(values)) {
		return 0, fmt.Errorf("rrc_dedicated.pdsch_nrof_harq_processes enumeration %d is outside 0..%d", idx, len(values)-1)
	}
	return values[idx], nil
}

// mask32 is a per-process mask key as the scheduler takes it: the mask and
// whether the field is configured at all (0 0 when absent).
func mask32(v *int64) (int64, int64) {
	if v == nil {
		return 0, 0
	}
	return *v, 1
}

func orZero(v *int64) int64 {
	if v == nil {
		return 0
	}
	return *v
}

func buildSetupDLBWP(cfg RRCSetupConfig) (*rrcgen.BWPDownlinkDedicated, error) {
	// CORESET#1 + search spaces 4 (common) and 5 (UE-specific 0_1/1_1).
	cs1 := rrcgen.ControlResourceSet{
		ControlResourceSetId:     rrcgen.ControlResourceSetId(cfg.Coreset1ID),
		FrequencyDomainResources: bitString(cfg.Coreset1FreqDomain, 45),
		Duration:                 cfg.Coreset1Duration,
		CceREGMappingType: rrcgen.ControlResourceSetCceREGMappingType{
			Present:        rrcgen.ControlResourceSetCceREGMappingTypePresentNonInterleaved,
			NonInterleaved: &struct{}{},
		},
		PrecoderGranularity: cfg.PrecoderGranularity, // sameAsREG-bundle
	}
	// Each search space gets its OWN candidate counts. One configured
	// value used to be passed to both and then overwritten on both, so
	// dedicated_searchspace_al4_candidates reached neither search space
	// and moving it changed nothing a UE could see.
	ss4, err := commonSearchSpace(4, cfg.SearchSpaceAL4Candidates,
		cfg.DedicatedSearchSpaceMonitoringSymbols,
		cfg.DedicatedSearchSpaceMonitoringSlots,
		cfg.DedicatedSearchSpaceMonitoringOffset)
	if err != nil {
		return nil, fmt.Errorf("dedicated SearchSpace#4: %w", err)
	}
	ss5, err := commonSearchSpace(5, cfg.SS5AL4Candidates,
		cfg.DedicatedSearchSpaceMonitoringSymbols,
		cfg.DedicatedSearchSpaceMonitoringSlots,
		cfg.DedicatedSearchSpaceMonitoringOffset)
	if err != nil {
		return nil, fmt.Errorf("dedicated SearchSpace#5: %w", err)
	}
	// The dedicated search space points at the CORESET built above --
	// read from it, not written again, because a search space naming a
	// CORESET that does not exist is a UE that monitors nothing.
	cs1id := cs1.ControlResourceSetId
	ss5.ControlResourceSetId = &cs1id
	ss5.NrofCandidates.AggregationLevel1 = cfg.SS5AL1Candidates
	ss5.NrofCandidates.AggregationLevel2 = cfg.SS5AL2Candidates
	ss5.NrofCandidates.AggregationLevel8 = cfg.SS5AL8Candidates
	ss5.NrofCandidates.AggregationLevel16 = cfg.SS5AL16Candidates
	ss5.SearchSpaceType = &rrcgen.SearchSpaceSearchSpaceType{
		Present: rrcgen.SearchSpaceSearchSpaceTypePresentUeSpecific,
		UeSpecific: &struct {
			DciFormats int64 `aper:"valueLB:0,valueUB:1"`
		}{DciFormats: cfg.PDCCHDciFormats}, // formats0-1-And-1-1
	}
	pdcch := rrcgen.PDCCHConfig{
		ControlResourceSetToAddModList: []rrcgen.ControlResourceSet{cs1},
		SearchSpacesToAddModList:       []rrcgen.SearchSpace{ss4, ss5},
	}
	addPos := cfg.PDSCHDMRSAdditionalPosition
	dmrsDL := rrcgen.DMRSDownlinkConfig{DmrsAdditionalPosition: &addPos}
	// dmrs-Type ENUMERATED {type2} and maxLength ENUMERATED {len2}: present
	// (index 0) for the second value, absent for the first (TS 38.331).
	if cfg.PDSCHDMRSType == 2 {
		dmrsDL.DmrsType = i64(0)
	}
	if cfg.PDSCHDMRSMaxLength == 2 {
		dmrsDL.MaxLength = i64(0)
	}
	if cfg.PTRSDL != nil {
		// epre-Ratio: "If the field is not provided, the UE applies value 0".
		freq, tim, re := ptrsIE(cfg.PTRSDL)
		ptrs := rrcgen.PTRSDownlinkConfig{FrequencyDensity: freq, TimeDensity: tim, ResourceElementOffset: re}
		if cfg.PTRSDL.EPRERatio != nil && *cfg.PTRSDL.EPRERatio > 0 {
			ptrs.EpreRatio = i64(*cfg.PTRSDL.EPRERatio)
		}
		dmrsDL.PhaseTrackingRS = &rrcgen.SetupReleasePTRSDownlinkConfig{
			Present: rrcgen.SetupReleasePTRSDownlinkConfigPresentSetup, Setup: &ptrs}
	}
	pdsch := rrcgen.PDSCHConfig{
		DmrsDownlinkForPDSCHMappingTypeA: &rrcgen.SetupReleaseDMRSDownlinkConfig{
			Present: rrcgen.SetupReleaseDMRSDownlinkConfigPresentSetup, Setup: &dmrsDL,
		},
		ResourceAllocation: cfg.PDSCHResourceAllocation, // type1
		RbgSize:            cfg.RBGSize,                 // config1
		PrbBundlingType: rrcgen.PDSCHConfigPrbBundlingType{
			Present: rrcgen.PDSCHConfigPrbBundlingTypePresentStaticBundling,
			StaticBundling: &struct {
				BundleSize *int64 `aper:"valueLB:0,valueUB:1,optional"`
			}{BundleSize: i64(cfg.PDSCHBundleSize)}, // wideband
		},
	}
	// mcs-Table ENUMERATED {qam256, qam64LowSE}: qam256 (0) for the 256QAM
	// table; TS 38.331 "If all fields are absent the UE applies the value
	// 64QAM".
	if cfg.PDSCHMCSTable == 1 {
		pdsch.McsTable = i64(0)
	}
	// maxNrofCodeWordsScheduledByDCI ENUMERATED {n1, n2}: n2 when the
	// layers need two codewords (TS 38.211 Table 7.3.1.3-1), absent (n1)
	// otherwise.
	if pdschMaxCodewords(cfg) == 2 {
		pdsch.MaxNrofCodeWordsScheduledByDCI = i64(1)
	}
	if cfg.DCIHARQProcessBits == 5 {
		// harq-ProcessNumberSizeDCI-1-1 ENUMERATED {n5}: the UE reads a 5-bit
		// process number in DCI format 1_1 (TS 38.212 7.3.1.2.2).
		pdsch.HarqProcessNumberSizeDCI11R17 = i64(0)
	}
	return &rrcgen.BWPDownlinkDedicated{
		PdcchConfig: &rrcgen.SetupReleasePDCCHConfig{
			Present: rrcgen.SetupReleasePDCCHConfigPresentSetup, Setup: &pdcch,
		},
		PdschConfig: &rrcgen.SetupReleasePDSCHConfig{
			Present: rrcgen.SetupReleasePDSCHConfigPresentSetup, Setup: &pdsch,
		},
	}, nil
}

func buildSetupULBWP(cfg RRCSetupConfig) (*rrcgen.BWPUplinkDedicated, error) {
	if len(cfg.DLDataToULACK) == 0 {
		return nil, fmt.Errorf("sib: dl-DataToUL-ACK is not derived (RRCSetupConfig.WithDLDataToULACK)")
	}
	// pucchFormat2MinPRBs returns 0 when the UCI cannot be carried at
	// all -- a Reserved maxCodeRate, an illegal nrofSymbols, or a
	// payload needing more than TS 38.331 allows ("nrofPRBs INTEGER
	// (1..16)" in PUCCH-format2). Refuse to build rather than signal an
	// out-of-range width: an RRCSetup carrying a resource the UE cannot
	// use is the exact failure this derivation exists to stop, so it
	// must be loud rather than encoded.
	if cfg.CSINrofPRBs < 1 || cfg.CSINrofPRBs > 16 {
		return nil, fmt.Errorf(
			"pucch format 2: nrofPRBs %d is outside TS 38.331 INTEGER (1..16) - "+
				"the UCI payload (O_ACK %d + O_SR %d + O_CSI %d) does not fit at "+
				"maxCodeRate index %d over %d symbol(s) (TS 38.213 9.2.5.2)",
			cfg.CSINrofPRBs, cfg.HARQACKBits, srBits(cfg.NrofSRConfigs),
			csiReportTotal(cfg),
			cfg.CSIMaxCodeRate, cfg.CSINrofSymbols)
	}
	// -- PUCCH: SR resource (fmt 0) + CSI resource (fmt 2) --------------
	res0 := rrcgen.PUCCHResource{
		PucchResourceId: rrcgen.PUCCHResourceId(0),
		StartingPRB:     rrcgen.PRBId(cfg.SRPRB),
		Format: rrcgen.PUCCHResourceFormat{
			Present: rrcgen.PUCCHResourceFormatPresentFormat0,
			Format0: &rrcgen.PUCCHFormat0{InitialCyclicShift: cfg.SRInitialCS, NrofSymbols: cfg.SRNrofSymbols, StartingSymbolIndex: cfg.SRSym},
		},
	}
	if cfg.SRFormat == 1 {
		// The long PUCCH of TS 38.211 6.3.2.4: the UE is told its
		// cyclic shift AND the orthogonal sequence the scheduler gave
		// it, which is what separates it from the UEs sharing the shift.
		res0.Format = rrcgen.PUCCHResourceFormat{
			Present: rrcgen.PUCCHResourceFormatPresentFormat1,
			Format1: &rrcgen.PUCCHFormat1{
				InitialCyclicShift:  cfg.SRInitialCS,
				NrofSymbols:         cfg.SRNrofSymbols,
				StartingSymbolIndex: cfg.SRSym,
				TimeDomainOCC:       cfg.SRTimeDomainOCC,
			},
		}
	}
	res2 := rrcgen.PUCCHResource{
		PucchResourceId: rrcgen.PUCCHResourceId(2),
		StartingPRB:     rrcgen.PRBId(cfg.CSIPRB),
		Format: rrcgen.PUCCHResourceFormat{
			Present: rrcgen.PUCCHResourceFormatPresentFormat2,
			Format2: &rrcgen.PUCCHFormat2{NrofPRBs: cfg.CSINrofPRBs, NrofSymbols: cfg.CSINrofSymbols, StartingSymbolIndex: cfg.SRSym},
		},
	}
	if cfg.CSIFormat == 4 {
		// One resource block whose subcarriers a pre-DFT orthogonal cover
		// code spreads over occ-Length UEs (TS 38.211 6.3.2.6); the
		// enumeration is {n2, n4}, so its index is 0 for 2 and 1 for 4.
		occLen := int64(0)
		if cfg.CSIOCCLength == 4 {
			occLen = 1
		}
		res2.Format = rrcgen.PUCCHResourceFormat{
			Present: rrcgen.PUCCHResourceFormatPresentFormat4,
			Format4: &rrcgen.PUCCHFormat4{
				NrofSymbols:         cfg.CSINrofSymbols,
				OccLength:           occLen,
				OccIndex:            cfg.CSIOCCIndex,
				StartingSymbolIndex: cfg.SRSym,
			},
		}
	} else if cfg.CSIFormat == 3 {
		// The long PUCCH of TS 38.211 6.3.2.6, whose resource blocks the
		// derivation above rounded to 2^a2 3^a3 5^a5.
		res2.Format = rrcgen.PUCCHResourceFormat{
			Present: rrcgen.PUCCHResourceFormatPresentFormat3,
			Format3: &rrcgen.PUCCHFormat3{
				NrofPRBs:            cfg.CSINrofPRBs,
				NrofSymbols:         cfg.CSINrofSymbols,
				StartingSymbolIndex: cfg.SRSym,
			},
		}
	}
	srOff := cfg.SROffsetSlots
	srPeriodicity, err := schedulingRequestPeriodicityAndOffset(cfg.SRPeriodSlots, srOff)
	if err != nil {
		return nil, err
	}
	res0id := res0.PucchResourceId
	// The enumeration has ONE member, so the value is fixed; only
	// whether the field is present is a choice, and it is present
	// because this resource carries HARQ-ACK and CSI together.
	// TS 38.331: "simultaneousHARQ-ACK-CSI ENUMERATED {true}".
	simCSI := int64(0)
	// The same index the width was derived from -- signalling one rate
	// and sizing for another is how a resource ends up too small.
	mcr := rrcgen.PUCCHMaxCodeRate(cfg.CSIMaxCodeRate)
	fmt2 := rrcgen.PUCCHFormatConfig{
		MaxCodeRate:            &mcr,
		SimultaneousHARQACKCSI: &simCSI,
	}
	plID := rrcgen.PUCCHPathlossReferenceRSId(cfg.PUCCHPathlossRefRSId)
	p0ID := rrcgen.P0PUCCHId(cfg.PUCCHP0Id)
	sri := rrcgen.SSBIndex(cfg.SpatialRelationSSBIndex)
	pucch := rrcgen.PUCCHConfig{
		ResourceSetToAddModList: []rrcgen.PUCCHResourceSet{
			{PucchResourceSetId: 0, ResourceList: []rrcgen.PUCCHResourceId{0}},
			{PucchResourceSetId: 1, ResourceList: []rrcgen.PUCCHResourceId{2}},
		},
		ResourceToAddModList: []rrcgen.PUCCHResource{res0, res2},
		Format2: &rrcgen.SetupReleasePUCCHFormatConfig{
			Present: rrcgen.SetupReleasePUCCHFormatConfigPresentSetup, Setup: &fmt2,
		},
		SchedulingRequestResourceToAddModList: []rrcgen.SchedulingRequestResourceConfig{{
			SchedulingRequestResourceId: rrcgen.SchedulingRequestResourceId(1),
			// Local TS 38.331 V19.3.0 section 6.3.2: this field is
			// "The ID of the SchedulingRequestConfig that uses this
			// scheduling request resource." It must therefore be the same
			// configured ID used by SchedulingRequestConfig and every UL LCH.
			SchedulingRequestID:  rrcgen.SchedulingRequestId(cfg.SchedulingRequestID),
			PeriodicityAndOffset: srPeriodicity,
			Resource:             &res0id,
		}},
		// dl-DataToUL-ACK: the set DeriveDLDataToULACK built from the
		// cell's slot pattern (TS 38.213 9.2.3), the same one the scheduler
		// indexes through ueSpecificSearchSpace.
		DlDataToULACK: cfg.DLDataToULACK,
		SpatialRelationInfoToAddModList: []rrcgen.PUCCHSpatialRelationInfo{{
			PucchSpatialRelationInfoId: rrcgen.PUCCHSpatialRelationInfoId(1),
			ReferenceSignal: rrcgen.PUCCHSpatialRelationInfoReferenceSignal{
				Present:  rrcgen.PUCCHSpatialRelationInfoReferenceSignalPresentSsbIndex,
				SsbIndex: &sri,
			},
			PucchPathlossReferenceRSId: plID,
			P0PUCCHId:                  p0ID,
			ClosedLoopIndex:            cfg.PUCCHClosedLoopIndex, // i0
		}},
		PucchPowerControl: &rrcgen.PUCCHPowerControl{
			DeltaFPUCCHF0: i64(cfg.PUCCHDeltaFFormat0),
			DeltaFPUCCHF2: i64(cfg.PUCCHDeltaFFormat2),
			P0Set:         []rrcgen.P0PUCCH{{P0PUCCHId: p0ID, P0PUCCHValue: cfg.PUCCHP0Value}},
			PathlossReferenceRSs: []rrcgen.PUCCHPathlossReferenceRS{{
				PucchPathlossReferenceRSId: plID,
				ReferenceSignal: rrcgen.PUCCHPathlossReferenceRSReferenceSignal{
					Present:  rrcgen.PUCCHPathlossReferenceRSReferenceSignalPresentSsbIndex,
					SsbIndex: &sri,
				},
			}},
		},
	}

	// -- PUSCH ----------------------------------------------------------
	txcb := cfg.PUSCHTxConfig
	dmrsUL := rrcgen.DMRSUplinkConfig{
		TransformPrecodingDisabled: &struct {
			ScramblingID0 *int64 `aper:"valueLB:0,valueUB:65535,optional"`
			ScramblingID1 *int64 `aper:"valueLB:0,valueUB:65535,optional"`
		}{},
		TransformPrecodingEnabled: &struct {
			NPUSCHIdentity       *int64 `aper:"valueLB:0,valueUB:1007,optional"`
			SequenceGroupHopping *int64 `aper:"valueLB:0,valueUB:0,optional"`
			SequenceHopping      *int64 `aper:"valueLB:0,valueUB:0,optional"`
		}{},
	}
	if cfg.PTRSUL != nil {
		freq, tim, re := ptrsIE(cfg.PTRSUL)
		var power int64
		if cfg.PTRSUL.PTRSPower != nil {
			power = *cfg.PTRSUL.PTRSPower
		}
		// maxNrofPorts ENUMERATED {n1, n2}, configured as the port count.
		var ports int64
		if cfg.PTRSUL.MaxNrofPorts != nil {
			ports = *cfg.PTRSUL.MaxNrofPorts - 1
		}
		ptrs := rrcgen.PTRSUplinkConfig{}
		// transformPrecoderEnabled, present with the configured
		// sampleDensity thresholds; absent, a transform-precoded PUSCH
		// carries no PT-RS (TS 38.214 6.2.3.2).
		if len(cfg.PTRSUL.SampleDensity) == 5 {
			var td *int64
			if cfg.PTRSUL.TimeDensityTP != nil && *cfg.PTRSUL.TimeDensityTP == 1 {
				td = i64(0) // ENUMERATED {d2}
			}
			ptrs.TransformPrecoderEnabled = &struct {
				SampleDensity                 []int64 `aper:"elemLB:1,elemUB:276,sizeLB:5,sizeUB:5"`
				TimeDensityTransformPrecoding *int64  `aper:"valueLB:0,valueUB:0,optional"`
			}{SampleDensity: append([]int64(nil), cfg.PTRSUL.SampleDensity...), TimeDensityTransformPrecoding: td}
		}
		ptrs.TransformPrecoderDisabled = &struct {
			FrequencyDensity      []int64 `aper:"elemLB:1,elemUB:276,sizeLB:2,sizeUB:2,optional"`
			TimeDensity           []int64 `aper:"elemLB:0,elemUB:29,sizeLB:3,sizeUB:3,optional"`
			MaxNrofPorts          int64   `aper:"valueLB:0,valueUB:1"`
			ResourceElementOffset *int64  `aper:"valueLB:0,valueUB:2,optional"`
			PtrsPower             int64   `aper:"valueLB:0,valueUB:3"`
		}{FrequencyDensity: freq, TimeDensity: tim, MaxNrofPorts: ports, ResourceElementOffset: re, PtrsPower: power}
		dmrsUL.PhaseTrackingRS = &rrcgen.SetupReleasePTRSUplinkConfig{
			Present: rrcgen.SetupReleasePTRSUplinkConfigPresentSetup, Setup: &ptrs}
	}
	alpha := rrcgen.Alpha(cfg.PowerControlAlpha)
	puschPl := rrcgen.PUSCHPathlossReferenceRSId(cfg.PUSCHPathlossRefRSId)
	pusch := rrcgen.PUSCHConfig{
		TxConfig: &txcb,
		// Local TS 38.331 V19.4.0 section 6.3.2 PUSCH-Config carries a
		// separate DMRS-UplinkConfig for each mapping type. The configured
		// SIB1 PUSCH time-domain rows are validated by timeDomainShape as
		// mapping type A; advertising only the type-B branch leaves an OAI UE
		// unable to encode RRCSetupComplete. Optional DMRS-UplinkConfig fields
		// remain absent deliberately: their TS-defined absence semantics are
		// used, rather than an implementation fallback or an unowned value.
		DmrsUplinkForPUSCHMappingTypeA: &rrcgen.SetupReleaseDMRSUplinkConfig{
			Present: rrcgen.SetupReleaseDMRSUplinkConfigPresentSetup, Setup: &dmrsUL,
		},
		PuschPowerControl: &rrcgen.PUSCHPowerControl{
			Msg3Alpha: &alpha,
			P0AlphaSets: []rrcgen.P0PUSCHAlphaSet{{
				P0PUSCHAlphaSetId: rrcgen.P0PUSCHAlphaSetId(0),
				P0:                i64(cfg.PUCCHP0),
				Alpha:             &alpha,
			}},
			PathlossReferenceRSToAddModList: []rrcgen.PUSCHPathlossReferenceRS{{
				PuschPathlossReferenceRSId: puschPl,
				ReferenceSignal: rrcgen.PUSCHPathlossReferenceRSReferenceSignal{
					Present:  rrcgen.PUSCHPathlossReferenceRSReferenceSignalPresentSsbIndex,
					SsbIndex: &sri,
				},
			}},
		},
		ResourceAllocation: cfg.PUSCHResourceAllocation,    // type1
		RbgSize:            puschRbgSize(cfg.PUSCHRBGSize), // config2 when set, else absent (config1)
		CodebookSubset:     i64(cfg.PUSCHCodebookSubset),   // nonCoherent
		MaxRank:            i64(cfg.PUSCHMaxRank),
		// uci-OnPUSCH (local TS 38.331 6.3.2): betaOffsets semiStatic
		// with every index present, and scaling. With semiStatic the
		// DCI 0_1 carries no beta_offset indicator (TS 38.212
		// 7.3.1.1.2: "0 if the higher layer parameter betaOffsets =
		// semiStatic"), which is the DCI the scheduler builds; the
		// indexes are the ones its PUSCH PDUs carry when the UE's
		// HARQ-ACK or CSI rides a PUSCH (TS 38.213 9.2.5, 9.3).
		UciOnPUSCH: &rrcgen.SetupReleaseUCIOnPUSCH{
			Present: rrcgen.SetupReleaseUCIOnPUSCHPresentSetup,
			Setup: &rrcgen.UCIOnPUSCH{
				BetaOffsets: &rrcgen.UCIOnPUSCHBetaOffsets{
					Present: rrcgen.UCIOnPUSCHBetaOffsetsPresentSemiStatic,
					SemiStatic: &rrcgen.BetaOffsets{
						BetaOffsetACKIndex1:      i64(cfg.BetaOffsetACKIndex1),
						BetaOffsetACKIndex2:      i64(cfg.BetaOffsetACKIndex2),
						BetaOffsetACKIndex3:      i64(cfg.BetaOffsetACKIndex3),
						BetaOffsetCSIPart1Index1: i64(cfg.BetaOffsetCSIPart1Index1),
						BetaOffsetCSIPart1Index2: i64(cfg.BetaOffsetCSIPart1Index2),
						BetaOffsetCSIPart2Index1: i64(cfg.BetaOffsetCSIPart2Index1),
						BetaOffsetCSIPart2Index2: i64(cfg.BetaOffsetCSIPart2Index2),
					},
				},
				Scaling: cfg.UCIOnPUSCHScaling,
			},
		},
	}
	// PUSCH-Config mcs-Table: qam256 (0) for Table 5.1.3.1-2 with DCI 0_1
	// (transform precoding is disabled in this cell); absent, Table 5.1.3.1-1.
	if cfg.PUSCHMCSTable == 1 {
		pusch.McsTable = i64(0)
	}
	// transformPrecoder ENUMERATED {enabled, disabled}, tp-pi2BPSK
	// ENUMERATED {enabled}, mcs-TableTransformPrecoder ENUMERATED {qam256,
	// qam64LowSE}: each absent at 0.
	if cfg.PUSCHTransformPrecoder != 0 {
		pusch.TransformPrecoder = i64(cfg.PUSCHTransformPrecoder - 1)
	}
	if cfg.PUSCHTpPi2BPSK == 1 {
		pusch.TpPi2BPSK = i64(0)
	}
	if cfg.PUSCHMCSTableTP == 1 {
		pusch.McsTableTransformPrecoder = i64(0)
	}

	// -- SRS (aperiodic, codebook) --------------------------------------
	trig := cfg.SRSAperiodicTrigger
	slotOff := cfg.SRSSlotOffset
	srsP0 := cfg.SRSP0
	srsRes := rrcgen.SRSResource{
		SrsResourceId: rrcgen.SRSResourceId(0),
		NrofSRSPorts:  cfg.SRSNrofPorts, // port1
		TransmissionComb: rrcgen.SRSResourceTransmissionComb{
			Present: rrcgen.SRSResourceTransmissionCombPresentN2,
			N2: &struct {
				CombOffsetN2  int64 `aper:"valueLB:0,valueUB:1"`
				CyclicShiftN2 int64 `aper:"valueLB:0,valueUB:7"`
			}{0, 0},
		},
		ResourceType: rrcgen.SRSResourceResourceType{
			Present:   rrcgen.SRSResourceResourceTypePresentAperiodic,
			Aperiodic: &struct{}{},
		},
		GroupOrSequenceHopping: cfg.SRSGroupOrSequenceHopping, // neither
		SequenceId:             cfg.SRSSequenceID,
		SpatialRelationInfo: &rrcgen.SRSSpatialRelationInfo{
			ReferenceSignal: rrcgen.SRSSpatialRelationInfoReferenceSignal{
				Present:  rrcgen.SRSSpatialRelationInfoReferenceSignalPresentSsbIndex,
				SsbIndex: &sri,
			},
		},
	}
	srsRes.ResourceMapping.StartPosition = srsResourceStartPosition
	srsRes.ResourceMapping.NrofSymbols = srsResourceNrofSymbolsIdx
	srsRes.ResourceMapping.RepetitionFactor = srsResourceRepetitionIdx
	srsRes.FreqHopping.CSRS = cfg.SRSCSRS
	srsRes.FreqHopping.BSRS = srsResourceBSRS
	srsRes.FreqHopping.BHop = srsResourceBHop
	srs := rrcgen.SRSConfig{
		SrsResourceSetToAddModList: []rrcgen.SRSResourceSet{{
			SrsResourceSetId:  rrcgen.SRSResourceSetId(1),
			SrsResourceIdList: []rrcgen.SRSResourceId{0},
			ResourceType: rrcgen.SRSResourceSetResourceType{
				Present: rrcgen.SRSResourceSetResourceTypePresentAperiodic,
				Aperiodic: &struct {
					AperiodicSRSResourceTrigger int64                      `aper:"valueLB:1,valueUB:3"`
					CsiRS                       *rrcgen.NZPCSIRSResourceId `aper:"valueLB:0,valueUB:191,optional"`
					SlotOffset                  *int64                     `aper:"valueLB:1,valueUB:32,optional"`
				}{AperiodicSRSResourceTrigger: trig, SlotOffset: &slotOff},
			},
			Usage: cfg.SRSUsage, // codebook
			Alpha: &alpha,
			P0:    &srsP0,
		}},
		SrsResourceToAddModList: []rrcgen.SRSResource{srsRes},
	}

	if cfg.DCIHARQProcessBits == 5 {
		// harq-ProcessNumberSizeDCI-0-1 ENUMERATED {n5}: a 5-bit process number
		// in DCI format 0_1 (TS 38.212 7.3.1.1.2).
		pusch.HarqProcessNumberSizeDCI01R17 = i64(0)
	}
	return &rrcgen.BWPUplinkDedicated{
		PucchConfig: &rrcgen.SetupReleasePUCCHConfig{
			Present: rrcgen.SetupReleasePUCCHConfigPresentSetup, Setup: &pucch,
		},
		PuschConfig: &rrcgen.SetupReleasePUSCHConfig{
			Present: rrcgen.SetupReleasePUSCHConfigPresentSetup, Setup: &pusch,
		},
		SrsConfig: &rrcgen.SetupReleaseSRSConfig{
			Present: rrcgen.SetupReleaseSRSConfigPresentSetup, Setup: &srs,
		},
	}, nil
}

// buildSetupCSIMeas builds one periodic NZP-CSI-RS resource and one
// periodic cri-RI-PMI-CQI report on PUCCH format 2.
//
// TS 38.331 section 6.3.2 carries the network-configured symbol,
// periodicities, offsets, scrambling ID and resource mapping. TS 38.211
// section 7.4.1.5.3 and Table 7.4.1.5.3-1 map those higher-layer values
// to resource elements; they do not choose a deployment profile. The
// scheduler consumes the same configuration projection, so it transmits
// and receives on the resources signalled here.
func buildSetupCSIMeas(cfg RRCSetupConfig) (*rrcgen.SetupReleaseCSIMeasConfig, error) {
	// The builder-owned resource ID is internal; every radio value must match
	// the scheduler projection made from this same RRC configuration.
	fda, err := csiRSFreqDomainAlloc(cfg.CSIRSFreqDomainRow, cfg.CSIRSFreqDomainBitmap)
	if err != nil {
		return nil, err
	}
	density, err := csiRSDensity(cfg.CSIRSDensity)
	if err != nil {
		return nil, err
	}
	resourcePeriodicity, err := csiResourcePeriodicityAndOffset(cfg.CSIRSPeriodSlots, cfg.CSIRSOffsetSlots)
	if err != nil {
		return nil, err
	}
	reportPeriodicity, err := csiReportPeriodicityAndOffset(cfg.CSIReportPeriodSlots, cfg.CSIReportOffsetSlots)
	if err != nil {
		return nil, err
	}

	// TS 38.331 section 6.3.2 defines bounded ID types and references for
	// this CSI graph. These typed values are builder-owned identities for
	// its single graph, not RF or timing deployment parameters.
	nzpResourceID := rrcgen.NZPCSIRSResourceId(0)
	nzpSetID := rrcgen.NZPCSIRSResourceSetId(0)
	resourceConfigID := rrcgen.CSIResourceConfigId(20)
	reportConfigID := rrcgen.CSIReportConfigId(10)
	initialBWPID := rrcgen.BWPId(0) // TS 38.331: value 0 identifies the initial BWP.
	pucchCSIResourceID := rrcgen.PUCCHResourceId(2)
	pcOffsetSS := cfg.CSIRSPowerControlOffsetSS
	nzp := rrcgen.NZPCSIRSResource{
		NzpCSIRSResourceId: nzpResourceID,
		ResourceMapping: rrcgen.CSIRSResourceMapping{
			FrequencyDomainAllocation:   fda,
			NrofPorts:                   cfg.CSIRSNrofPorts,
			FirstOFDMSymbolInTimeDomain: cfg.CSIRSSymbol,
			CdmType:                     cfg.CSIRSCdmType,
			Density:                     density,
			FreqBand: rrcgen.CSIFrequencyOccupation{
				StartingRB: cfg.CSIRSStartingRB,
				NrofRBs:    cfg.CSIRSNrofRBs,
			},
		},
		PowerControlOffset:   cfg.CSIRSPowerControlOffset, // dB, relative to PDSCH
		PowerControlOffsetSS: &pcOffsetSS,
		ScramblingID:         rrcgen.ScramblingId(cfg.CSIRSScramblingID),
		PeriodicityAndOffset: resourcePeriodicity,
	}
	nzpSet := rrcgen.NZPCSIRSResourceSet{
		NzpCSIResourceSetId: nzpSetID,
		NzpCSIRSResources:   []rrcgen.NZPCSIRSResourceId{nzpResourceID},
	}

	cqiFormat := cfg.CSICQIFormatIndicator
	codebook, err := csiCodebookConfig(cfg)
	if err != nil {
		return nil, err
	}
	// The CSI-RS for tracking (TS 38.214 5.1.6.1.1): four single-port
	// resources of density three in two consecutive slots, two per slot at
	// l and l + 4, in a resource set carrying trs-Info.
	resources := []rrcgen.NZPCSIRSResource{nzp}
	sets := []rrcgen.NZPCSIRSResourceSet{nzpSet}
	if cfg.TRSConfigured != 0 {
		trsSet := rrcgen.NZPCSIRSResourceSet{NzpCSIResourceSetId: rrcgen.NZPCSIRSResourceSetId(1), TrsInfo: i64(0)}
		for k := 0; k < 4; k++ {
			slot := cfg.TRSOffsetSlots + int64(k/2)  // two resources in each of the two slots
			sym := cfg.TRSFirstSymbol + int64(k%2)*4 // l and l + 4
			per, err := csiResourcePeriodicityAndOffset(cfg.TRSPeriodSlots, slot)
			if err != nil {
				return nil, fmt.Errorf("sib: the tracking resources' periodicity: %w", err)
			}
			id := rrcgen.NZPCSIRSResourceId(1 + k)
			pcOff := cfg.CSIRSPowerControlOffsetSS
			trsFDA := bitString(uint64(cfg.TRSFreqDomainAllocBits), 4)
			resources = append(resources, rrcgen.NZPCSIRSResource{
				NzpCSIRSResourceId: id,
				ResourceMapping: rrcgen.CSIRSResourceMapping{
					FrequencyDomainAllocation: rrcgen.CSIRSResourceMappingFrequencyDomainAllocation{
						Present: rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow1,
						Row1:    &trsFDA,
					},
					NrofPorts:                   0, // p1
					FirstOFDMSymbolInTimeDomain: sym,
					CdmType:                     0, // noCDM
					Density: rrcgen.CSIRSResourceMappingDensity{
						Present: rrcgen.CSIRSResourceMappingDensityPresentThree, Three: &struct{}{}},
					FreqBand: rrcgen.CSIFrequencyOccupation{StartingRB: cfg.TRSStartingRB, NrofRBs: cfg.TRSNrofRBs},
				},
				PowerControlOffset:   cfg.CSIRSPowerControlOffset,
				PowerControlOffsetSS: &pcOff,
				ScramblingID:         rrcgen.ScramblingId(cfg.CSIRSScramblingID),
				PeriodicityAndOffset: per,
			})
			trsSet.NzpCSIRSResources = append(trsSet.NzpCSIRSResources, id)
		}
		sets = append(sets, trsSet)
	}
	csi := rrcgen.CSIMeasConfig{
		NzpCSIRSResourceToAddModList:    resources,
		NzpCSIRSResourceSetToAddModList: sets,
		CsiResourceConfigToAddModList: []rrcgen.CSIResourceConfig{{
			CsiResourceConfigId: resourceConfigID,
			CsiRSResourceSetList: rrcgen.CSIResourceConfigCsiRSResourceSetList{
				Present: rrcgen.CSIResourceConfigCsiRSResourceSetListPresentNzpCSIRSSSB,
				NzpCSIRSSSB: &struct {
					NzpCSIRSResourceSetList []rrcgen.NZPCSIRSResourceSetId `aper:"elemLB:0,elemUB:63,sizeLB:1,sizeUB:16,optional"`
					CsiSSBResourceSetList   []rrcgen.CSISSBResourceSetId   `aper:"elemLB:0,elemUB:63,sizeLB:1,sizeUB:1,optional"`
				}{NzpCSIRSResourceSetList: []rrcgen.NZPCSIRSResourceSetId{nzpSetID}},
			},
			BwpId:        initialBWPID,
			ResourceType: cfg.CSIReportResourceType, // periodic
		}},
		CsiReportConfigToAddModList: []rrcgen.CSIReportConfig{{
			CqiTable:                       cqiTableIE(cfg.CSICQITable),
			ReportConfigId:                 reportConfigID,
			ResourcesForChannelMeasurement: resourceConfigID,
			ReportConfigType: rrcgen.CSIReportConfigReportConfigType{
				Present: rrcgen.CSIReportConfigReportConfigTypePresentPeriodic,
				Periodic: &struct {
					ReportSlotConfig     rrcgen.CSIReportPeriodicityAndOffset
					PucchCSIResourceList []rrcgen.PUCCHCSIResource `aper:"sizeLB:1,sizeUB:4"`
				}{
					ReportSlotConfig: reportPeriodicity,
					PucchCSIResourceList: []rrcgen.PUCCHCSIResource{{
						UplinkBandwidthPartId: initialBWPID,
						PucchResource:         pucchCSIResourceID,
					}},
				},
			},
			// TS 38.331 CSI-ReportConfig selects cri-RI-PMI-CQI here; the
			// payload width is derived from the configured resource and port
			// counts by csiPart1Bits.
			// The typeI-SinglePanel codebook for more than two ports
			// (mimo.go); one or two ports report without one.
			CodebookConfig: codebook,
			ReportQuantity: rrcgen.CSIReportConfigReportQuantity{
				Present:     rrcgen.CSIReportConfigReportQuantityPresentCriRIPMICQI,
				CriRIPMICQI: &struct{}{},
			},
			// Without reportFreqConfiguration the UE reports no CQI at
			// all (TS 38.214 §5.2.1.4).
			ReportFreqConfiguration: &struct {
				CqiFormatIndicator *int64                                                         `aper:"valueLB:0,valueUB:1,optional"`
				PmiFormatIndicator *int64                                                         `aper:"valueLB:0,valueUB:1,optional"`
				CsiReportingBand   *rrcgen.CSIReportConfigReportFreqConfigurationCsiReportingBand `aper:"optional"`
			}{CqiFormatIndicator: &cqiFormat},
			TimeRestrictionForChannelMeasurements:      cfg.CSITimeRestrictionChannel,      // configured
			TimeRestrictionForInterferenceMeasurements: cfg.CSITimeRestrictionInterference, // configured
			GroupBasedBeamReporting: rrcgen.CSIReportConfigGroupBasedBeamReporting{
				Present: rrcgen.CSIReportConfigGroupBasedBeamReportingPresentDisabled,
				Disabled: &struct {
					NrofReportedRS *int64 `aper:"valueLB:0,valueUB:3,optional"`
				}{NrofReportedRS: i64(0)}, // n1
			},
			SubbandSize: cfg.CSISubbandSize, // value1
		}},
	}
	return &rrcgen.SetupReleaseCSIMeasConfig{
		Present: rrcgen.SetupReleaseCSIMeasConfigPresentSetup, Setup: &csi,
	}, nil
}

// schedulingRequestPeriodicityAndOffset selects the configured
// SchedulingRequestResourceConfig.periodicityAndOffset CHOICE from the
// checked-in TS 38.331 V19.3.0 section 6.3.2 ASN.1. The slot arms are
// sl1, sl2, sl4, sl5, sl8, sl10, sl16, sl20, sl40, sl80, sl160, sl320
// and sl640; each INTEGER arm constrains its offset to 0..period-1.
func schedulingRequestPeriodicityAndOffset(period, offset int64) (
	*rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffset, error) {
	out := &rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffset{}
	v := i64(offset)
	switch period {
	case 1:
		out.Present, out.Sl1 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl1, &struct{}{}
	case 2:
		out.Present, out.Sl2 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl2, v
	case 4:
		out.Present, out.Sl4 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl4, v
	case 5:
		out.Present, out.Sl5 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl5, v
	case 8:
		out.Present, out.Sl8 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl8, v
	case 10:
		out.Present, out.Sl10 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl10, v
	case 16:
		out.Present, out.Sl16 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl16, v
	case 20:
		out.Present, out.Sl20 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl20, v
	case 40:
		out.Present, out.Sl40 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl40, v
	case 80:
		out.Present, out.Sl80 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl80, v
	case 160:
		out.Present, out.Sl160 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl160, v
	case 320:
		out.Present, out.Sl320 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl320, v
	case 640:
		out.Present, out.Sl640 = rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl640, v
	default:
		return nil, fmt.Errorf("sr_period_slots %d is not a TS 38.331 SchedulingRequestResourceConfig slot choice {1,2,4,5,8,10,16,20,40,80,160,320,640}", period)
	}
	if offset < 0 || offset >= period {
		return nil, fmt.Errorf("sr_offset_slots %d is outside TS 38.331 sl%d range 0..%d", offset, period, period-1)
	}
	return out, nil
}

// csiResourcePeriodicityAndOffset selects the configured TS 38.331
// section 6.3.2 CSI-ResourcePeriodicityAndOffset CHOICE. Its allowed
// periods are {4,5,8,10,16,20,32,40,64,80,160,320,640} slots and every
// arm constrains its offset to 0..period-1.
func csiResourcePeriodicityAndOffset(period, offset int64) (
	*rrcgen.CSIResourcePeriodicityAndOffset, error) {
	out := &rrcgen.CSIResourcePeriodicityAndOffset{}
	v := i64(offset)
	switch period {
	case 4:
		out.Present, out.Slots4 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots4, v
	case 5:
		out.Present, out.Slots5 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots5, v
	case 8:
		out.Present, out.Slots8 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots8, v
	case 10:
		out.Present, out.Slots10 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots10, v
	case 16:
		out.Present, out.Slots16 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots16, v
	case 20:
		out.Present, out.Slots20 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots20, v
	case 32:
		out.Present, out.Slots32 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots32, v
	case 40:
		out.Present, out.Slots40 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots40, v
	case 64:
		out.Present, out.Slots64 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots64, v
	case 80:
		out.Present, out.Slots80 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots80, v
	case 160:
		out.Present, out.Slots160 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots160, v
	case 320:
		out.Present, out.Slots320 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots320, v
	case 640:
		out.Present, out.Slots640 = rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots640, v
	default:
		return nil, fmt.Errorf("csi_rs_period_slots %d is not a TS 38.331 CSI-ResourcePeriodicityAndOffset choice {4,5,8,10,16,20,32,40,64,80,160,320,640}", period)
	}
	if offset < 0 || offset >= period {
		return nil, fmt.Errorf("csi_rs_offset_slots %d is outside TS 38.331 slots%d range 0..%d", offset, period, period-1)
	}
	return out, nil
}

// csiReportPeriodicityAndOffset selects the configured TS 38.331
// section 6.3.2 CSI-ReportPeriodicityAndOffset CHOICE. Its allowed
// periods are {4,5,8,10,16,20,40,80,160,320} slots and every arm
// constrains its offset to 0..period-1.
func csiReportPeriodicityAndOffset(period, offset int64) (
	rrcgen.CSIReportPeriodicityAndOffset, error) {
	var out rrcgen.CSIReportPeriodicityAndOffset
	v := i64(offset)
	switch period {
	case 4:
		out.Present, out.Slots4 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots4, v
	case 5:
		out.Present, out.Slots5 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots5, v
	case 8:
		out.Present, out.Slots8 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots8, v
	case 10:
		out.Present, out.Slots10 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots10, v
	case 16:
		out.Present, out.Slots16 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots16, v
	case 20:
		out.Present, out.Slots20 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots20, v
	case 40:
		out.Present, out.Slots40 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots40, v
	case 80:
		out.Present, out.Slots80 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots80, v
	case 160:
		out.Present, out.Slots160 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots160, v
	case 320:
		out.Present, out.Slots320 = rrcgen.CSIReportPeriodicityAndOffsetPresentSlots320, v
	default:
		return out, fmt.Errorf("csi_report_period_slots %d is not a TS 38.331 CSI-ReportPeriodicityAndOffset choice {4,5,8,10,16,20,40,80,160,320}", period)
	}
	if offset < 0 || offset >= period {
		return out, fmt.Errorf("csi_report_offset_slots %d is outside TS 38.331 slots%d range 0..%d", offset, period, period-1)
	}
	return out, nil
}

// csiRSFreqDomainAlloc builds the frequencyDomainAllocation from the
// configured TS 38.211 Table 7.4.1.5.3-1 row and its bitmap.
//
// TS 38.331 fixes the BIT STRING width per CHOICE arm: row1 has 4 bits,
// row2 has 12, row4 has 3, and other has 6. The row therefore derives
// the width; an unknown arm or a bitmap wider than its arm is rejected
// before encoding.

func csiRSFreqDomainAlloc(row int64, bitmap uint64) (
	rrcgen.CSIRSResourceMappingFrequencyDomainAllocation, error) {
	var out rrcgen.CSIRSResourceMappingFrequencyDomainAllocation
	var bits uint64
	switch row {
	case 1:
		bits, out.Present = 4, rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow1
	case 2:
		bits, out.Present = 12, rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow2
	case 4:
		bits, out.Present = 3, rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow4
	case 0:
		bits, out.Present = 6, rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentOther
	default:
		return out, fmt.Errorf("csi_rs_freq_domain_row %d: TS 38.331 "+
			"frequencyDomainAllocation has alternatives row1, row2, row4 and "+
			"other (configured as 1, 2, 4 and 0)", row)
	}
	if bitmap >= uint64(1)<<bits {
		return out, fmt.Errorf("csi_rs_freq_domain_bitmap %#x exceeds the TS 38.331 %d-bit allocation", bitmap, bits)
	}
	bs := bitString(bitmap, bits)
	switch out.Present {
	case rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow1:
		out.Row1 = &bs
	case rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow2:
		out.Row2 = &bs
	case rrcgen.CSIRSResourceMappingFrequencyDomainAllocationPresentRow4:
		out.Row4 = &bs
	default:
		out.Other = &bs
	}
	return out, nil
}

// csiRSDensity builds the density CHOICE. TS 38.331: "density CHOICE {
// dot5 ENUMERATED {evenPRBs, oddPRBs}, one NULL, three NULL, ...}", and
// the configured number is which alternative, counted as the clause
// lists them. dot5 is not offered because it needs an even/odd choice
// this builder has nowhere to carry; refusing beats picking one.
func csiRSDensity(density int64) (rrcgen.CSIRSResourceMappingDensity, error) {
	var out rrcgen.CSIRSResourceMappingDensity
	switch density {
	case rrcgen.CSIRSResourceMappingDensityPresentOne:
		out.Present, out.One = rrcgen.CSIRSResourceMappingDensityPresentOne, &struct{}{}
	case rrcgen.CSIRSResourceMappingDensityPresentThree:
		out.Present, out.Three = rrcgen.CSIRSResourceMappingDensityPresentThree, &struct{}{}
	default:
		return out, fmt.Errorf("csi_rs_density %d: this builder encodes "+
			"one (2) and three (3) of the TS 38.331 density CHOICE", density)
	}
	return out, nil
}

// raContResolTimerMs maps ra-ContentionResolutionTimer to milliseconds.
// TS 38.331 gives it as ENUMERATED {sf8, sf16, sf24, sf32, sf40, sf48,
// sf56, sf64}: subframes, and a subframe is 1 ms, so the value is
// 8 * (index + 1). Values outside this ASN.1 enumeration are invalid;
// substituting sf64 would silently put a value on the scheduler side
// that the UE was not configured to use.
func raContResolTimerMs(rrcEnum int64) int64 {
	if rrcEnum < 0 || rrcEnum > 7 {
		panic(fmt.Sprintf("sib: ra-ContentionResolutionTimer index %d is outside TS 38.331 {sf8,...,sf64}", rrcEnum))
	}
	return 8 * (rrcEnum + 1)
}

// raResponseWindowSlots converts the RRC ra-ResponseWindow ENUM to a
// slot count. TS 38.331 section 6.3.2 states
// ENUMERATED {sl1, sl2, sl4, sl8, sl10, sl20, sl40, sl80}. An unknown
// index is rejected: choosing sl20 would be an undeclared operational
// default and could keep the gNB transmitting after the UE stopped
// monitoring for its RAR.
func raResponseWindowSlots(rrcEnum int64) int64 {
	switch rrcEnum {
	case 0:
		return 1
	case 1:
		return 2
	case 2:
		return 4
	case 3:
		return 8
	case 4:
		return 10
	case 5:
		return 20
	case 6:
		return 40
	case 7:
		return 80
	default:
		panic(fmt.Sprintf("sib: ra-ResponseWindow index %d is outside TS 38.331 {sl1,sl2,sl4,sl8,sl10,sl20,sl40,sl80}", rrcEnum))
	}
}

// dci10CSSPayloadBits is the TS 38.212 clause 7.3.1.2.1 size of DCI format
// 1_0 in the common search space for a CORESET#0 of coreset0RB resource
// blocks: 28 bits of fixed fields plus ceil(log2(N_RB(N_RB+1)/2)) bits of
// frequency domain resource assignment.
func dci10CSSPayloadBits(coreset0RB uint16) int64 {
	rivValues := int64(coreset0RB) * int64(coreset0RB+1) / 2
	bits := int64(0)
	for (int64(1) << bits) < rivValues {
		bits++
	}
	return 28 + bits
}

// defaultPDSCHTimeDomainA transcribes local TS 38.214 V19.4.0 Table
// 5.1.2.1.1-2, "Default PDSCH time domain resource allocation A for normal
// CP", for the rows this adapter can transmit (PDSCH mapping type A, K0 =
// 0). rowIndex is the table's 1-based row (DCI field value + 1);
// dmrsTypeAPosition 0 selects the dmrs-TypeA-Position = pos2 variant and 1
// the pos3 variant of rows 1..5. Rows 12..14 hold for both positions. The
// mapping type B rows (6..11, 15, 16) are refused: the scheduler adapter
// implements mapping type A only, as timeDomainShape states.
func defaultPDSCHTimeDomainA(rowIndex int64, dmrsTypeAPosition uint8) (start, count int64, err error) {
	if dmrsTypeAPosition > 1 {
		return 0, 0, fmt.Errorf("dmrs-TypeA-Position %d is outside pos2/pos3", dmrsTypeAPosition)
	}
	type row struct{ pos2S, pos2L, pos3S, pos3L int64 }
	typeA := map[int64]row{
		1: {2, 12, 3, 11}, 2: {2, 10, 3, 9}, 3: {2, 9, 3, 8}, 4: {2, 7, 3, 6}, 5: {2, 5, 3, 4},
		12: {1, 13, 1, 13}, 13: {1, 6, 1, 6}, 14: {2, 4, 2, 4},
	}
	r, ok := typeA[rowIndex]
	if !ok {
		if rowIndex >= 1 && rowIndex <= 16 {
			return 0, 0, fmt.Errorf("Default A row %d is PDSCH mapping type B; this adapter transmits mapping type A only", rowIndex)
		}
		return 0, 0, fmt.Errorf("Default A has no row %d (TS 38.214 Table 5.1.2.1.1-2 rows 1..16)", rowIndex)
	}
	if dmrsTypeAPosition == 1 {
		return r.pos3S, r.pos3L, nil
	}
	return r.pos2S, r.pos2L, nil
}

// rbgSizeOf is the nominal RBG size P of a bandwidth part of n PRBs under
// rbg-Size config (0 config1, 1 config2), from the generated Table
// 5.1.2.2.1-1 (rbgRows).
func rbgSizeOf(n, config int64) (int64, error) {
	for _, r := range rbgRows {
		if n >= r.first && n <= r.last {
			if config == 1 {
				return r.config2, nil
			}
			return r.config1, nil
		}
	}
	return 0, fmt.Errorf("sib: a bandwidth part of %d PRBs has no row in TS 38.214 Table 5.1.2.2.1-1", n)
}

// puschRbgSize is PUSCH-Config rbg-Size: the IE's one value, config2, is
// present when configured, and absent means config1 (TS 38.331).
func puschRbgSize(v int64) *int64 {
	if v == 1 {
		return i64(0)
	}
	return nil
}
