// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"reflect"
	"strings"
)

// RRCDedicatedConfig is the `rrc_dedicated:` block: every value the Msg4
// RRCSetup and the UE's CellGroupConfig carry that an operator owns.
//
// It exists because those values used to live in Go. odu/internal/sib
// held a DefaultRRCSetupConfig() full of literals, and a literal in a
// builder is a value with no owner: nothing says whether 3GPP fixed it,
// whether it is computed from something else, or whether a deployment
// was simply never given a way to change it. The three cases need
// different treatment and looked identical.
//
// What is NOT here is as deliberate as what is:
//
//   - values TS 38.331 or TS 38.213 fix (the master cell group is 0, the
//     PUCCH resource-set ids ARE the sets) stay constants in the builder
//     and are declared OwnerDerived in the registry;
//   - values computed from another value stay computed. csi_nrof_prbs is
//     the case that proves the rule: TS 38.213 9.2.5.2 leaves nrofPRBs as
//     the only free term of the PUCCH format-2 capacity inequality, so it
//     is whatever the UCI payload requires. It had been written by hand,
//     the payload later grew, and the rig's UE refused the resource and
//     took registration with it. It has no field here on purpose.
//
// Every field is a POINTER so an absent key is distinguishable from a
// configured zero -- and zero is a real setting for most of them, since
// 38.331 ENUMERATED indices start at zero. Missing() turns the nil
// fields back into YAML names so the gNB can refuse to start naming
// exactly what the file did not say.
//
// Values are the encodings TS 38.331 defines, not engineering units: an
// ENUMERATED is its index (phr_periodic_timer 0 is sf10, not 0 ms) and a
// timer is its enum value. The builder hands them to the generated RRC
// codec unchanged, so anything else would be a second unit conversion
// with nothing checking it.
//
// No checked-in 3GPP NRM YANG module exposes these per-UE dedicated-RRC
// IEs. _3gpp-nr-nrm-nrcelldu.yang is cell-level, while these values are
// signalled per UE. Every parameter here is therefore OwnerLocal, and
// ownership_rrcded.go says so one by one.
type RRCDedicatedConfig struct {
	// RRC-TransactionIdentifier (38.331 §5.3.3): the network picks it.
	TransactionID *int64 `yaml:"transaction_id"`

	// Identities the message uses to refer to its own parts. They are
	// values, not structure: an id is only "obviously 0" until a second
	// BWP, TAG or scheduling request exists.
	SchedulingRequestID *int64 `yaml:"scheduling_request_id"`
	FirstActiveDLBWPId  *int64 `yaml:"first_active_dl_bwp_id"`
	// The dedicated downlink bandwidth part this identifies (BWP-Downlink,
	// TS 38.331): the carrier resource block it starts at and how many it
	// holds. A size of 0, or the fields absent, is the bandwidth part
	// equal to the carrier, and then first_active_dl_bwp_id is 0 - the
	// initial part.
	DLBWPStart *int64 `yaml:"dl_bwp_start" optional:"true"`
	DLBWPSize  *int64 `yaml:"dl_bwp_size" optional:"true"`
	// The dedicated uplink bandwidth part (BWP-Uplink, TS 38.331), which
	// first_active_ul_bwp_id names; the UE's own PUCCH and SRS resources
	// are signalled in it, so they must lie inside it.
	ULBWPStart *int64 `yaml:"ul_bwp_start" optional:"true"`
	ULBWPSize  *int64 `yaml:"ul_bwp_size" optional:"true"`
	// A second uplink bandwidth part the scheduler can move a UE to
	// (TS 38.213 12), as wide as the first; each is named by its BWP-Id,
	// which a DCI's bandwidth part indicator carries, and the UE's
	// capability says how many slots it needs to change part.
	ULBWP2Start           *int64 `yaml:"ul_bwp2_start" optional:"true"`
	ULBWPId               *int64 `yaml:"ul_bwp_id" optional:"true"`
	ULBWP2Id              *int64 `yaml:"ul_bwp2_id" optional:"true"`
	BWPSwitchDelaySlots   *int64 `yaml:"bwp_switch_delay_slots" optional:"true"`
	FirstActiveULBWPId    *int64 `yaml:"first_active_ul_bwp_id"`
	TAGId                 *int64 `yaml:"tag_id"`
	TAGTimeAlignmentTimer *int64 `yaml:"tag_time_alignment_timer"`
	PDSCHMCSTable         *int64 `yaml:"pdsch_mcs_table"`
	PUSCHMCSTable         *int64 `yaml:"pusch_mcs_table"`
	// PUSCH-Config transformPrecoder (0 absent: the msg3-transformPrecoder
	// of the cell, 1 enabled, 2 disabled), tp-pi2BPSK (0 absent, 1 enabled)
	// and mcs-TableTransformPrecoder (0 absent: Table 6.1.4.1-1, 1 qam256).
	PUSCHTransformPrecoder         *int64 `yaml:"pusch_transform_precoder"`
	PUSCHTpPi2BPSK                 *int64 `yaml:"pusch_tp_pi2bpsk"`
	PUSCHMCSTableTransformPrecoder *int64 `yaml:"pusch_mcs_table_transform_precoder"`
	CSICQITable                    *int64 `yaml:"csi_cqi_table"`
	Coreset1ID                     *int64 `yaml:"coreset1_id"`
	PUCCHPathlossRefRSId           *int64 `yaml:"pucch_pathloss_reference_rs_id"`
	PUCCHP0Id                      *int64 `yaml:"pucch_p0_id"`
	PUSCHPathlossRefRSId           *int64 `yaml:"pusch_pathloss_reference_rs_id"`
	SpatialRelationSSBIndex        *int64 `yaml:"spatial_relation_ssb_index"`
	LCPLogicalChannelGroup         *int64 `yaml:"lcp_logical_channel_group"`

	// The dedicated format-0 PUCCH resource carrying SR and HARQ-ACK
	// set 0. The scheduler arms its reception on the same numbers
	// (gnb_pucch.h), so these are one value with two consumers.
	SRPRB *int64 `yaml:"sr_prb"`
	// The PRBs of the format-0 pool from sr_prb up: each UE is given one
	// of them and a cyclic shift on it, twelve UEs a block (TS 38.211
	// 6.3.2.3). Absent: the one block sr_prb.
	SRNrofPRBs    *int64 `yaml:"sr_nrof_prbs" optional:"true"`
	SRSym         *int64 `yaml:"sr_symbol"`
	SRNrofSymbols *int64 `yaml:"sr_nrof_symbols"`
	// The resource's format (TS 38.213 9.2.1: resource set 0 holds PUCCH
	// format 0 or format 1). Format 1 is the long PUCCH of TS 38.211
	// 6.3.2.4: four to fourteen symbols, and a time-domain orthogonal
	// cover code beside the cyclic shift, so more UEs than there are
	// shifts share the resource block.
	SRFormat *int64 `yaml:"sr_format"`
	// The SR occasion offset within the period. Per UE at run time --
	// BuildCellGroupConfigForUE overrides it with what the scheduler
	// chose for the C-RNTI -- so this is the cell-wide reference, not
	// what any connected UE is told.
	SROffsetSlots *int64 `yaml:"sr_offset_slots"`
	SRPeriodSlots *int64 `yaml:"sr_period_slots"`

	// The dedicated format-2 PUCCH resource carrying the CSI report.
	// csi_nrof_prbs is absent: see the type comment.
	CSIPRB *int64 `yaml:"csi_prb"`
	// PUCCH format 2 does not multiplex UEs (TS 38.211 6.3.2.5): UEs are
	// spread over csi_resources format-2 blocks, csi_prb_stride PRBs apart
	// from csi_prb, each UE's PUCCH-Config carrying its own block, and
	// within a block over the uplink slots of the report period.
	CSIResources   *int64 `yaml:"csi_resources"`
	CSIPRBStride   *int64 `yaml:"csi_prb_stride"`
	CSINrofSymbols *int64 `yaml:"csi_nrof_symbols"`
	// Index into TS 38.213 Table 9.2.5.2-1. It is both signalled in
	// PUCCH-FormatConfig and an input to the nrofPRBs derivation, so it
	// must be one number.
	CSIMaxCodeRate *int64 `yaml:"csi_max_code_rate"`
	// The resource's format (TS 38.213 9.2.1: resource set 1 holds PUCCH
	// format 2, 3 or 4) and, for format 3, its additionalDMRS and
	// pi/2-BPSK flags. Format 3 is the long PUCCH of TS 38.211 6.3.2.6:
	// it is transform precoded, so its resource blocks are 2^a2 3^a3 5^a5,
	// and it spends whole symbols on DM-RS.
	CSIFormat  *int64 `yaml:"csi_format"`
	CSIAddDMRS *int64 `yaml:"csi_add_dmrs"`
	CSIPi2BPSK *int64 `yaml:"csi_pi2bpsk"`
	// Format 4's pre-DFT orthogonal cover code (TS 38.331 PUCCH-format4
	// occ-Length / occ-Index): 0 on a resource of another format.
	CSIOCCLength *int64 `yaml:"csi_occ_length"`
	CSIOCCIndex  *int64 `yaml:"csi_occ_index"`
	// The slot format indication the cell sends (SlotFormatIndicator,
	// TS 38.331; DCI format 2_0 on the SFI-RNTI, TS 38.213 11.1.1):
	// the identity, the monitoring periodicity and offset in slots, the
	// payload the UEs are told to expect and the combination the DCI
	// names. A periodicity of 0 sends none, and then the UEs are given
	// no SlotFormatIndicator either.
	SFIRNTI           *int64 `yaml:"sfi_rnti"`
	SFIPeriodSlots    *int64 `yaml:"sfi_period_slots"`
	SFIOffsetSlots    *int64 `yaml:"sfi_offset_slots"`
	SFIDCIPayloadBits *int64 `yaml:"sfi_dci_payload_bits"`
	SFICombinationIdx *int64 `yaml:"sfi_combination_index"`
	// CSI-ReportPeriodicityAndOffset is a network-configured CHOICE in
	// TS 38.331 section 6.3.2. The arm name is the period in slots and
	// its INTEGER is the offset in that period; neither value is fixed
	// by the specification. The per-UE builder may replace only the
	// offset after the scheduler allocates an occasion.
	CSIReportPeriodSlots *int64 `yaml:"csi_report_period_slots"`
	// CSI-ReportConfig reportSlotConfig offset. Per UE at run time for
	// the same reason as the SR offset.
	CSIReportOffsetSlots *int64 `yaml:"csi_report_offset_slots"`

	// PDSCH-ServingCellConfig maxMIMO-Layers. The SAME fact as the
	// scheduler's dl_max_layers: what the UE is told and what the gNB
	// will actually transmit. odu/cmd/odu sets both from one configured
	// value, and it was the literal 2 here while the scheduler ran at 1.
	DLMaxLayers *int64 `yaml:"dl_max_layers"`

	// Inputs to the TS 38.213 9.2.5.2 payload, not the payload itself:
	// O_CSI and O_SR are derived from these. Each must equal what the
	// builder actually emits -- one NZP-CSI-RS resource, one SR
	// configuration -- which TestCSIResourceCountMatchesConfig holds.
	CSIRSNrofResources *int64 `yaml:"csi_rs_nrof_resources"`
	NrofSRConfigs      *int64 `yaml:"nrof_sr_configs"`
	// O_ACK: the one payload term no clause fixes. How many HARQ-ACK
	// bits the gNB multiplexes onto the CSI resource follows from the
	// codebook it schedules, so it is policy and must be stated.
	HARQACKBits *int64 `yaml:"harq_ack_bits"`

	// SRS-Resource / SRS-Config.
	SRSSequenceID             *int64 `yaml:"srs_sequence_id"`
	SRSCSRS                   *int64 `yaml:"srs_c_srs"`
	SRSNrofPorts              *int64 `yaml:"srs_nrof_ports"`
	SRSGroupOrSequenceHopping *int64 `yaml:"srs_group_or_sequence_hopping"`
	SRSUsage                  *int64 `yaml:"srs_usage"`
	SRSAperiodicTrigger       *int64 `yaml:"srs_aperiodic_trigger"`
	SRSSlotOffset             *int64 `yaml:"srs_slot_offset"`
	SRSP0                     *int64 `yaml:"srs_p0"`

	// CORESET#1 and the UE-specific search space built on it.
	// coreset1_freq_domain is the 45-bit frequencyDomainResources
	// bitmap, so it is unsigned and does not fit an enum.
	Coreset1FreqDomain  *uint64 `yaml:"coreset1_freq_domain"`
	Coreset1Duration    *int64  `yaml:"coreset1_duration"`
	PDCCHDciFormats     *int64  `yaml:"pdcch_dci_formats"`
	PrecoderGranularity *int64  `yaml:"precoder_granularity"`
	// nrofCandidates per search space. There are three of them because
	// there were always three numbers: the builder overwrote the one
	// configured value on BOTH search spaces it builds, so
	// dedicated_searchspace_al4_candidates reached the UE in neither and
	// changing it did nothing at all. It is now search space 4's
	// aggregationLevel4, which is what it was named for.
	SearchSpaceAL4Candidates *int64 `yaml:"dedicated_searchspace_al4_candidates"`
	SS5AL2Candidates         *int64 `yaml:"dedicated_ss5_al2_candidates"`
	SS5AL4Candidates         *int64 `yaml:"dedicated_ss5_al4_candidates"`
	SS5AL1Candidates         *int64 `yaml:"dedicated_ss5_al1_candidates"`
	SS5AL8Candidates         *int64 `yaml:"dedicated_ss5_al8_candidates"`
	SS5AL16Candidates        *int64 `yaml:"dedicated_ss5_al16_candidates"`
	// TS 38.331 section 6.3.2, SearchSpace: monitoringSymbolsWithinSlot
	// is a 14-bit bitmap whose most-significant bit denotes the first
	// OFDM symbol, while monitoringSlotPeriodicityAndOffset selects a
	// period arm and its offset. These are network choices for the two
	// dedicated SearchSpaces, not properties fixed by their ids.
	// TS 38.331 permits each SearchSpace IE to carry its own occasion. The
	// local O-DU profile intentionally owns one occasion tuple shared by
	// SearchSpaces 4 and 5, while their candidate counts remain independent;
	// this equality is deployment policy, not a specification requirement.
	DedicatedSearchSpaceMonitoringSymbols *uint64 `yaml:"dedicated_searchspace_monitoring_symbols"`
	DedicatedSearchSpaceMonitoringSlots   *int64  `yaml:"dedicated_searchspace_monitoring_slot_periodicity"`
	DedicatedSearchSpaceMonitoringOffset  *int64  `yaml:"dedicated_searchspace_monitoring_slot_offset"`

	// RLC-Config (38.331) for SRB1. The gNB's own RLC entity is
	// configured from the SAME values: a UE polling on a different timer
	// than the gNB expects retransmits into a window that has closed.
	RLCTPollRetransmit  *int64 `yaml:"rlc_t_poll_retransmit"`
	RLCPollPDU          *int64 `yaml:"rlc_poll_pdu"`
	RLCPollByte         *int64 `yaml:"rlc_poll_byte"`
	RLCMaxRetxThreshold *int64 `yaml:"rlc_max_retx_threshold"`
	RLCTReassembly      *int64 `yaml:"rlc_t_reassembly"`
	RLCTStatusProhibit  *int64 `yaml:"rlc_t_status_prohibit"`
	// SN-FieldLengthAM, applied to both directions of SRB1: a UE
	// numbering its PDUs 12 bits wide while the gNB reassembles 18 has
	// no way to signal the disagreement.
	RLCSNFieldLength *int64 `yaml:"rlc_sn_field_length"`

	// LogicalChannelConfig and MAC-CellGroupConfig. The LCP values and
	// sr_trans_max have a gNB-side consumer too (qos_config_srbs, the SR
	// handling), so they are one value with two consumers.
	LCPPriority            *int64 `yaml:"lcp_priority"`
	LCPPrioritisedBitRate  *int64 `yaml:"lcp_prioritised_bit_rate"`
	LCPBucketSizeDuration  *int64 `yaml:"lcp_bucket_size_duration"`
	SRTransMax             *int64 `yaml:"sr_trans_max"`
	PeriodicBSRTimer       *int64 `yaml:"periodic_bsr_timer"`
	RetxBSRTimer           *int64 `yaml:"retx_bsr_timer"`
	PHRPeriodicTimer       *int64 `yaml:"phr_periodic_timer"`
	PHRProhibitTimer       *int64 `yaml:"phr_prohibit_timer"`
	PHRTxPowerFactorChange *int64 `yaml:"phr_tx_power_factor_change"`
	PHRModeOtherCG         *int64 `yaml:"phr_mode_other_cg"`

	// PDSCH and PhysicalCellGroupConfig.
	PDSCHHARQACKCodebook    *int64 `yaml:"pdsch_harq_ack_codebook"`
	PDSCHResourceAllocation *int64 `yaml:"pdsch_resource_allocation"`
	PDSCHBundleSize         *int64 `yaml:"pdsch_bundle_size"`
	RBGSize                 *int64 `yaml:"rbg_size"`
	// nrofHARQ-ProcessesForPDSCH and the DL DMRS additional position.
	PDSCHNrofHARQProcesses      *int64 `yaml:"pdsch_nrof_harq_processes"`
	PDSCHDMRSAdditionalPosition *int64 `yaml:"pdsch_dmrs_additional_position"`
	// DMRS-DownlinkConfig dmrs-Type (1 = absent, 2 = type2) and maxLength
	// (1 = absent, 2 = len2): the DM-RS ports a PDSCH can use, hence the
	// layers and codewords it can carry (TS 38.211 Table 7.4.1.1.2-5,
	// TS 38.212 Tables 7.3.1.2.2-1..4).
	PDSCHDMRSType      *int64 `yaml:"pdsch_dmrs_type"`
	PDSCHDMRSMaxLength *int64 `yaml:"pdsch_dmrs_max_length"`
	// The Rel-17 non-terrestrial HARQ fields (TS 38.331 6.3.2): the width of
	// the DCI "HARQ process number" field, 4 with harq-ProcessNumberSizeDCI-1-1
	// / -0-1 absent, 5 with them (n5); PDSCH-ServingCellConfig
	// downlinkHARQ-FeedbackDisabled as a 32-bit mask, bit i = HARQ process i,
	// null = the field absent; PUSCH-ServingCellConfig uplinkHARQ-Mode as a
	// 32-bit mask, bit i set = HARQmodeA, clear = HARQmodeB, null = absent.
	DCIHARQProcessBits     *int64 `yaml:"dci_harq_process_bits"`
	DLHARQFeedbackDisabled *int64 `yaml:"dl_harq_feedback_disabled" optional:"true"`
	ULHARQMode             *int64 `yaml:"ul_harq_mode" optional:"true"`

	// PUCCH power control.
	PUCCHClosedLoopIndex *int64 `yaml:"pucch_closed_loop_index"`
	PUCCHDeltaFFormat0   *int64 `yaml:"pucch_delta_f_format0"`
	PUCCHDeltaFFormat2   *int64 `yaml:"pucch_delta_f_format2"`
	PUCCHP0Value         *int64 `yaml:"pucch_p0_value"`

	// PUSCH.
	PUSCHResourceAllocation *int64 `yaml:"pusch_resource_allocation"`
	// PUSCHRBGSize: PUSCH-Config rbg-Size, 0 config1 (the field absent: the
	// IE's only value is config2), 1 config2 - the groups of uplink resource
	// allocation type 0 (TS 38.214 6.1.2.2.1).
	PUSCHRBGSize        *int64 `yaml:"pusch_rbg_size"`
	PUSCHCodebookSubset *int64 `yaml:"pusch_codebook_subset"`
	PUSCHMaxRank        *int64 `yaml:"pusch_max_rank"`
	// PUSCH-Config txConfig.
	PUSCHTxConfig *int64 `yaml:"pusch_tx_config"`
	// PUSCH-Config uci-OnPUSCH (TS 38.331): betaOffsets is signalled as
	// semiStatic (DCI 0_1 then has no beta_offset indicator, TS 38.212
	// 7.3.1.1.2), the seven indexes of TS 38.213 Tables 9.3-1 / 9.3-2 and
	// scaling, the ENUMERATED {f0p5, f0p65, f0p8, f1} index (0..3). The
	// same values go to the PHY in every PUSCH PDU that carries UCI (SCF
	// 222.10.00 Table 3.4.3.2-6: HARQ-ACK indexes 0..15, CSI 0..18).
	UCIOnPUSCHScaling        *int64 `yaml:"uci_on_pusch_scaling"`
	BetaOffsetACKIndex1      *int64 `yaml:"beta_offset_ack_index1"`
	BetaOffsetACKIndex2      *int64 `yaml:"beta_offset_ack_index2"`
	BetaOffsetACKIndex3      *int64 `yaml:"beta_offset_ack_index3"`
	BetaOffsetCSIPart1Index1 *int64 `yaml:"beta_offset_csi_part1_index1"`
	BetaOffsetCSIPart1Index2 *int64 `yaml:"beta_offset_csi_part1_index2"`
	BetaOffsetCSIPart2Index1 *int64 `yaml:"beta_offset_csi_part2_index1"`
	BetaOffsetCSIPart2Index2 *int64 `yaml:"beta_offset_csi_part2_index2"`
	// Alpha, the fractional path-loss compensation factor. ONE value
	// feeds msg3-Alpha, the P0-PUSCH-AlphaSet and the SRS resource set,
	// which is how the builder has always used it; splitting it is a
	// deliberate act, not something to do by accident.
	PowerControlAlpha *int64 `yaml:"power_control_alpha"`
	// P0-PUSCH-AlphaSet p0. Named pucch_p0 by the struct it came from;
	// kept so the shipped file does not have to be re-keyed, and the
	// registry says which IE it really is.
	PUCCHP0 *int64 `yaml:"pucch_p0"`

	// CSI-RS resource and CSI-ReportConfig.
	CSIRSNrofPorts *int64 `yaml:"csi_rs_nrof_ports"`
	// CodebookConfig typeI-SinglePanel for more than two CSI-RS ports:
	// codebookMode (1..2) and the (N1, N2) antenna configuration of
	// TS 38.214 Table 5.2.2.2.1-2. Read only above two ports.
	CSICodebookMode         *int64 `yaml:"csi_codebook_mode"`
	CSICodebookN1           *int64 `yaml:"csi_codebook_n1"`
	CSICodebookN2           *int64 `yaml:"csi_codebook_n2"`
	CSIRSCdmType            *int64 `yaml:"csi_rs_cdm_type"`
	CSIRSPowerControlOffset *int64 `yaml:"csi_rs_power_control_offset"`
	// PowerControlOffsetSS, the CSI-RS power relative to the SSB.
	CSIRSPowerControlOffsetSS *int64 `yaml:"csi_rs_power_control_offset_ss"`
	CSIRSStartingRB           *int64 `yaml:"csi_rs_starting_rb"`
	CSIRSNrofRBs              *int64 `yaml:"csi_rs_nrof_rbs"`
	// TS 38.331 section 6.3.2, CSI-RS-ResourceMapping and
	// NZP-CSI-RS-Resource: the network supplies the first OFDM symbol,
	// the resource periodicity/offset, and the mandatory scramblingID.
	// TS 38.211 section 7.4.1.5.3 then maps those higher-layer values to
	// REs; it does not choose deployment values for them.
	CSIRSSymbol      *int64 `yaml:"csi_rs_symbol"`
	CSIRSPeriodSlots *int64 `yaml:"csi_rs_period_slots"`
	// CSI-RS for tracking (TS 38.214 5.1.6.1.1): an NZP-CSI-RS-ResourceSet
	// with trs-Info, four single-port resources of density three in two
	// consecutive slots at l and l + 4 (trs_first_symbol is l: 4, 5 or 6 in
	// FR1). trs_configured 0: none.
	TRSConfigured          *int64 `yaml:"trs_configured"`
	TRSFirstSymbol         *int64 `yaml:"trs_first_symbol"`
	TRSPeriodSlots         *int64 `yaml:"trs_period_slots"`
	TRSOffsetSlots         *int64 `yaml:"trs_offset_slots"`
	TRSStartingRB          *int64 `yaml:"trs_starting_rb"`
	TRSNrofRBs             *int64 `yaml:"trs_nrof_rbs"`
	TRSFreqDomainAllocBits *int64 `yaml:"trs_frequency_domain_allocation"`
	// The downlink PRS resource (TS 38.211 7.4.1.7, TS 38.214 5.1.6.5): one
	// resource of a resource set of one, from this serving cell, configured
	// to the UE by LPP (TS 37.355), not by RRC. PRSConfigured 0: none. The
	// periodicity is in units of 2^mu slots; the power offset is the
	// PRS-to-SSS EPRE ratio in 0.001 dB (SCF 3.4.2.4a).
	PRSConfigured     *int64 `yaml:"prs_configured"`
	PRSNumSymbols     *int64 `yaml:"prs_num_symbols"`
	PRSCombSize       *int64 `yaml:"prs_comb_size"`
	PRSCombOffset     *int64 `yaml:"prs_comb_offset"`
	PRSFirstSymbol    *int64 `yaml:"prs_first_symbol"`
	PRSNumRBs         *int64 `yaml:"prs_num_rbs"`
	PRSStartRB        *int64 `yaml:"prs_start_rb"`
	PRSPeriod         *int64 `yaml:"prs_period"`
	PRSSlotOffset     *int64 `yaml:"prs_slot_offset"`
	PRSResSlotOffset  *int64 `yaml:"prs_res_slot_offset"`
	PRSRep            *int64 `yaml:"prs_rep"`
	PRSGap            *int64 `yaml:"prs_gap"`
	PRSNID            *int64 `yaml:"prs_n_id"`
	PRSPowerOffset    *int64 `yaml:"prs_power_offset"`
	CSIRSOffsetSlots  *int64 `yaml:"csi_rs_offset_slots"`
	CSIRSScramblingID *int64 `yaml:"csi_rs_scrambling_id"`
	// The CSI-RS-ResourceMapping frequencyDomainAllocation CHOICE arm,
	// named by the TS 38.211 Table 7.4.1.5.3-1 row it selects: 1, 2, 4,
	// or 0 for the table's remaining rows ("other"). The BIT STRING
	// width is not configured with it -- TS 38.331 fixes one width per
	// arm, so the builder derives it and a bitmap too wide for its row
	// is impossible rather than merely unlikely.
	CSIRSFreqDomainRow *int64 `yaml:"csi_rs_freq_domain_row"`
	// The bitmap itself, right-aligned in whatever width that row has.
	CSIRSFreqDomainBitmap *uint64 `yaml:"csi_rs_freq_domain_bitmap"`
	// The density CHOICE arm: 2 = one, 3 = three. TS 38.211
	// Table 7.4.1.5.3-1 admits only certain (row, density) pairs, so
	// this is not free of the row above -- the builder refuses a
	// combination it cannot encode rather than emitting one.
	CSIRSDensity                   *int64 `yaml:"csi_rs_density"`
	CSIReportResourceType          *int64 `yaml:"csi_report_resource_type"`
	CSITimeRestrictionChannel      *int64 `yaml:"csi_time_restriction_channel"`
	CSITimeRestrictionInterference *int64 `yaml:"csi_time_restriction_interference"`
	CSISubbandSize                 *int64 `yaml:"csi_subband_size"`
	// cqi-FormatIndicator. Without reportFreqConfiguration the UE
	// reports no CQI at all (TS 38.214 §5.2.1.4), so this is present,
	// and which of its two values is a choice.
	CSICQIFormatIndicator *int64 `yaml:"csi_cqi_format_indicator"`

	// DRX-Config of the MAC-CellGroupConfig (TS 38.331); a block of its
	// own, optional as a whole: absent, no DRX.
	DRX RRCDedicatedDRX `yaml:"drx"`

	// phaseTrackingRS of DMRS-DownlinkConfig (PTRS-DownlinkConfig) and of
	// DMRS-UplinkConfig (PTRS-UplinkConfig transformPrecoderDisabled), TS
	// 38.331; each optional as a whole: absent or enabled 0, no PT-RS.
	PTRSDL RRCDedicatedPTRS `yaml:"ptrs_dl"`
	PTRSUL RRCDedicatedPTRS `yaml:"ptrs_ul"`
}

// RRCDedicatedPTRS is PTRS-DownlinkConfig / PTRS-UplinkConfig
// transformPrecoderDisabled as TS 38.331 encodes it: enabled 1 signals
// phaseTrackingRS; frequencyDensity (frequency_density_nrb0/_nrb1, 1..276)
// and timeDensity (time_density_mcs1.._mcs3, 0..29) each present whole or
// absent; resource_element_offset 0 (offset00, the absent value) ..
// 3 (offset11); epre_ratio (DL, 0..3, absent at 0) and ptrs_power (UL,
// 0 p00, 1 p01).
//
// The uplink adds maxNrofPorts (max_nrof_ports 1 n1 or 2 n2) and
// transformPrecoderEnabled: sample_density, the five sampleDensity
// thresholds N_RB,0..N_RB,4 (1..276, ascending) that pick the PT-RS group
// pattern of a transform-precoded PUSCH by its scheduled bandwidth, and
// time_density_transform_precoding (0 absent, 1 d2). Absent
// sample_density is no transformPrecoderEnabled: a transform-precoded
// PUSCH then carries no PT-RS.
type RRCDedicatedPTRS struct {
	Enabled               *int64  `yaml:"enabled"`
	FrequencyDensityNRB0  *int64  `yaml:"frequency_density_nrb0"`
	FrequencyDensityNRB1  *int64  `yaml:"frequency_density_nrb1"`
	TimeDensityMCS1       *int64  `yaml:"time_density_mcs1"`
	TimeDensityMCS2       *int64  `yaml:"time_density_mcs2"`
	TimeDensityMCS3       *int64  `yaml:"time_density_mcs3"`
	ResourceElementOffset *int64  `yaml:"resource_element_offset"`
	MaxNrofPorts          *int64  `yaml:"max_nrof_ports"`
	SampleDensity         []int64 `yaml:"sample_density"`
	TimeDensityTP         *int64  `yaml:"time_density_transform_precoding"`
	EPRERatio             *int64  `yaml:"epre_ratio"`
	PTRSPower             *int64  `yaml:"ptrs_power"`
}

// RRCDedicatedDRX is DRX-Config as TS 38.331 encodes it: each value the
// ASN.1 one, an ENUMERATED index or an INTEGER. drx-onDurationTimer is one
// of on_duration_sub_milliseconds (1..31, x 1/32 ms) and
// on_duration_milliseconds (index of ms1 ..); shortDRX is short_cycle
// (index of ms2 ..) with short_cycle_timer (1..16), or neither; long_cycle
// is the drx-LongCycleStartOffset CHOICE alternative (0 = ms10) and
// start_offset its value.
type RRCDedicatedDRX struct {
	OnDurationSubMilliSeconds *int64 `yaml:"on_duration_sub_milliseconds"`
	OnDurationMilliSeconds    *int64 `yaml:"on_duration_milliseconds"`
	InactivityTimer           *int64 `yaml:"inactivity_timer"`
	HARQRTTTimerDL            *int64 `yaml:"harq_rtt_timer_dl"`
	HARQRTTTimerUL            *int64 `yaml:"harq_rtt_timer_ul"`
	RetransmissionTimerDL     *int64 `yaml:"retransmission_timer_dl"`
	RetransmissionTimerUL     *int64 `yaml:"retransmission_timer_ul"`
	LongCycle                 *int64 `yaml:"long_cycle"`
	StartOffset               *int64 `yaml:"start_offset"`
	ShortCycle                *int64 `yaml:"short_cycle"`
	ShortCycleTimer           *int64 `yaml:"short_cycle_timer"`
	SlotOffset                *int64 `yaml:"slot_offset"`
}

// Missing returns the YAML name of every value the file did not set, in
// declaration order, so bring-up can refuse and say what to add.
//
// Read by reflection from the yaml tags rather than from a list written
// alongside: a hand-kept list is a second statement of which fields
// exist, and the first thing it does is fall behind. A field added
// without a default is reported the moment it is added.
func (c RRCDedicatedConfig) Missing() []string {
	var out []string
	v := reflect.ValueOf(c)
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Type.Kind() != reflect.Ptr || !v.Field(i).IsNil() {
			continue
		}
		// A key tagged optional means something when it is absent (no
		// dedicated bandwidth part, no feedback-disabled process ...): it
		// is not a hole in the file.
		if f.Tag.Get("optional") == "true" {
			continue
		}
		name := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if name == "" || name == "-" {
			name = f.Name
		}
		out = append(out, name)
	}
	return out
}

// Set reports whether the block carries anything at all, so a caller can
// tell "no rrc_dedicated: section" from "a section with holes in it".
func (c RRCDedicatedConfig) Set() bool {
	ptrs := 0
	for i, t := 0, reflect.TypeOf(c); i < t.NumField(); i++ {
		if t.Field(i).Type.Kind() == reflect.Ptr {
			ptrs++
		}
	}
	return len(c.Missing()) < ptrs
}
