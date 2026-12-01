// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

// Ownership for the `rrc_dedicated:` block (config_rrcded.go).
//
// Appended rather than written into ownership.go so the dedicated-RRC
// surface arrives with its own answers and cannot silently reuse
// someone else's. Registry stays one list: OwnerOf and
// cfgowner.Validate see these exactly as they see the rest, and
// TestRegistryIsCoherent fails on a duplicate name -- which is why only
// the parameters ownership.go does NOT already answer for appear below.
// The MAC, RLC and PHY dedicated values the rrc_dedicated: block carries
// (lcp_*, rlc_*, phr_*, pdsch_*, pucch_*, pusch_*, srs_*, csi_*) already
// have exactly one entry there and keep it: one parameter, one answer,
// regardless of which YAML key currently spells it.
//
// Every one is OwnerLocal. The rule in cfgowner is that SMO ownership
// requires a matching attribute in a checked-in NRM YANG module.
// _3gpp-nr-nrm-nrcelldu.yang is cell-level; no checked-in NRM module
// exposes these per-UE dedicated-RRC IEs. An O1 write therefore could
// not reach them even if we declared they were the SMO's; the Why on each
// names the 38.331 IE that carries it instead.
func init() {
	Registry = append(Registry, []Param{
		// ---- the Msg4 message itself ---------------------------------
		{Name: "transaction_id", Owner: OwnerLocal,
			Why: "RRC-TransactionIdentifier in RRCSetup (38.331 5.3.3); the network picks it"},

		// ---- dedicated PUCCH: the SR (format 0) resource --------------
		// The scheduler arms its reception from the same numbers
		// (gnb_pucch.h), so each is one value with two consumers.
		{Name: "sr_prb", Owner: OwnerLocal,
			Why: "PUCCH-Resource startingPRB (38.331); also armed by the scheduler"},
		{Name: "sr_nrof_prbs", Owner: OwnerLocal,
			Why: "the PRBs of the format-0 pool from sr_prb: each UE's PUCCH-Resource startingPRB is one of them (38.331)"},
		{Name: "sr_symbol", Owner: OwnerLocal,
			Why: "PUCCH-Resource format0 startingSymbolIndex (38.331); also armed by the scheduler"},
		{Name: "sr_offset_slots", Owner: OwnerLocal,
			Why: "SchedulingRequestResourceConfig periodicityAndOffset (38.331); the cell-wide reference, overridden per C-RNTI"},
		{Name: "sr_period_slots", Owner: OwnerLocal,
			Why: "TS 38.331 V19.3.0 section 6.3.2 SchedulingRequestResourceConfig periodicityAndOffset CHOICE arm, in slots"},

		// ---- dedicated PUCCH: the CSI (format 2) resource -------------
		{Name: "pdsch_dmrs_type", Owner: OwnerLocal,
			Why: "DMRS-DownlinkConfig dmrs-Type (38.331): the DM-RS ports a PDSCH has (TS 38.211 Table 7.4.1.1.2-5)"},
		{Name: "pdsch_dmrs_max_length", Owner: OwnerLocal,
			Why: "DMRS-DownlinkConfig maxLength (38.331): single- or double-symbol front-loaded DM-RS"},
		{Name: "dci_harq_process_bits", Owner: OwnerLocal,
			Why: "PDSCH-Config harq-ProcessNumberSizeDCI-1-1 / PUSCH-Config harq-ProcessNumberSizeDCI-0-1 (38.331): the DCI HARQ process number width (TS 38.212 7.3.1)"},
		{Name: "dl_harq_feedback_disabled", Owner: OwnerLocal,
			Why: "PDSCH-ServingCellConfig downlinkHARQ-FeedbackDisabled (38.331): the DL HARQ processes without HARQ feedback (NTN)"},
		{Name: "ul_harq_mode", Owner: OwnerLocal,
			Why: "PUSCH-ServingCellConfig uplinkHARQ-Mode (38.331): HARQmodeA / HARQmodeB per UL HARQ process (NTN)"},
		{Name: "csi_codebook_mode", Owner: OwnerLocal,
			Why: "CodebookConfig typeI-SinglePanel codebookMode (38.331; TS 38.214 5.2.2.2.1)"},
		{Name: "csi_codebook_n1", Owner: OwnerLocal,
			Why: "CodebookConfig typeI-SinglePanel n1-n2, N1 (TS 38.214 Table 5.2.2.2.1-2)"},
		{Name: "csi_codebook_n2", Owner: OwnerLocal,
			Why: "CodebookConfig typeI-SinglePanel n1-n2, N2 (TS 38.214 Table 5.2.2.2.1-2)"},
		{Name: "csi_prb", Owner: OwnerLocal,
			Why: "PUCCH-Resource startingPRB for the format-2 resource (38.331)"},
		{Name: "csi_resources", Owner: OwnerLocal,
			Why: "format-2 PRB blocks the UEs are spread over: PUCCH format 2 has no multiplexing between UEs (TS 38.211 6.3.2.5)"},
		{Name: "csi_prb_stride", Owner: OwnerLocal,
			Why: "PRBs between the starts of consecutive format-2 blocks (at least the derived nrofPRBs)"},
		{Name: "uci_on_pusch_scaling", Owner: OwnerLocal,
			Why: "UCI-OnPUSCH scaling (38.331), the alpha of TS 38.212 6.3.2.4"},
		{Name: "beta_offset_ack_index1", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetACK-Index1 (38.331), TS 38.213 Table 9.3-1 for up to 2 HARQ-ACK bits"},
		{Name: "beta_offset_ack_index2", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetACK-Index2 (38.331), TS 38.213 Table 9.3-1 for 3..11 HARQ-ACK bits"},
		{Name: "beta_offset_ack_index3", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetACK-Index3 (38.331), TS 38.213 Table 9.3-1 above 11 HARQ-ACK bits"},
		{Name: "beta_offset_csi_part1_index1", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetCSI-Part1-Index1 (38.331), TS 38.213 Table 9.3-2 for up to 11 CSI part 1 bits"},
		{Name: "beta_offset_csi_part1_index2", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetCSI-Part1-Index2 (38.331), TS 38.213 Table 9.3-2 above 11 CSI part 1 bits"},
		{Name: "beta_offset_csi_part2_index1", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetCSI-Part2-Index1 (38.331), TS 38.213 Table 9.3-2 for up to 11 CSI part 2 bits"},
		{Name: "beta_offset_csi_part2_index2", Owner: OwnerLocal,
			Why: "BetaOffsets betaOffsetCSI-Part2-Index2 (38.331), TS 38.213 Table 9.3-2 above 11 CSI part 2 bits"},
		{Name: "csi_max_code_rate", Owner: OwnerLocal,
			Why: "PUCCH-FormatConfig maxCodeRate (38.331), indexing TS 38.213 Table 9.2.5.2-1"},
		{Name: "csi_report_period_slots", Owner: OwnerLocal,
			Why: "CSI-ReportPeriodicityAndOffset period in slots (TS 38.331 section 6.3.2); the network configures the CHOICE arm"},
		{Name: "csi_report_offset_slots", Owner: OwnerLocal,
			Why: "CSI-ReportConfig reportSlotConfig (38.331); the cell-wide reference, overridden per C-RNTI"},

		// ---- inputs to the TS 38.213 9.2.5.2 UCI payload -------------
		// The WIDTHS are derived from these; these are not derived from
		// anything. Each must equal what the builder emits, which
		// TestCSIResourceCountMatchesConfig holds.
		{Name: "csi_rs_nrof_resources", Owner: OwnerLocal,
			Why: "how many NZP-CSI-RS-Resource entries the CSI-MeasConfig carries (38.331); K in the CRI width"},
		{Name: "nrof_sr_configs", Owner: OwnerLocal,
			Why: "length of schedulingRequestToAddModList (38.331); K in the O_SR width"},
		{Name: "harq_ack_bits", Owner: OwnerLocal,
			Why: "O_ACK: the only 9.2.5.2 payload term no clause fixes -- it follows the codebook the gNB schedules"},

		// ---- SRS -----------------------------------------------------
		{Name: "srs_sequence_id", Owner: OwnerLocal,
			Why: "SRS-Resource sequenceId (38.331)"},
		{Name: "srs_c_srs", Owner: OwnerLocal,
			Why: "SRS-Resource freqHopping c-SRS (38.331)"},

		// ---- CORESET#1 -----------------------------------------------
		{Name: "coreset1_freq_domain", Owner: OwnerLocal,
			Why: "ControlResourceSet frequencyDomainResources (38.331); a deployment's PRB layout"},
		{Name: "coreset1_duration", Owner: OwnerLocal,
			Why: "ControlResourceSet duration (38.331)"},

		// ---- identities the message uses to refer to its own parts ---
		// Each is a value 3GPP leaves open, not a structural zero: the
		// moment a second BWP, TAG, SR configuration or pathloss
		// reference exists, "obviously 0" stops being true, and a
		// builder that assumed it would point the UE at the wrong one.
		{Name: "scheduling_request_id", Owner: OwnerLocal,
			Why: "SchedulingRequestId (38.331), shared by the SR config, the SR resource and the SRB1 logical channel"},
		{Name: "first_active_dl_bwp_id", Owner: OwnerLocal,
			Why: "ServingCellConfig firstActiveDownlinkBWP-Id (38.331)"},
		{Name: "dl_bwp_start", Owner: OwnerLocal,
			Why: "BWP-Downlink locationAndBandwidth: the first resource block of the dedicated downlink bandwidth part (38.331)"},
		{Name: "dl_bwp_size", Owner: OwnerLocal,
			Why: "BWP-Downlink locationAndBandwidth: the resource blocks of the dedicated downlink bandwidth part (38.331)"},
		{Name: "ul_bwp_start", Owner: OwnerLocal,
			Why: "BWP-Uplink locationAndBandwidth: the first resource block of the dedicated uplink bandwidth part (38.331)"},
		{Name: "ul_bwp_size", Owner: OwnerLocal,
			Why: "BWP-Uplink locationAndBandwidth: the resource blocks of the dedicated uplink bandwidth part (38.331)"},
		{Name: "ul_bwp2_start", Owner: OwnerLocal,
			Why: "BWP-Uplink locationAndBandwidth of the second uplink bandwidth part (38.331)"},
		{Name: "ul_bwp_id", Owner: OwnerLocal,
			Why: "BWP-Id of the dedicated uplink bandwidth part, which a DCI's bandwidth part indicator carries (38.331, 38.212 7.3.1.1.2)"},
		{Name: "ul_bwp2_id", Owner: OwnerLocal,
			Why: "BWP-Id of the second uplink bandwidth part (38.331)"},
		{Name: "bwp_switch_delay_slots", Owner: OwnerLocal,
			Why: "the slots the UE needs to change its active bandwidth part, from its capability (38.213 12)"},
		{Name: "first_active_ul_bwp_id", Owner: OwnerLocal,
			Why: "UplinkConfig firstActiveUplinkBWP-Id (38.331)"},
		{Name: "tag_id", Owner: OwnerLocal,
			Why: "TAG-Id (38.331); the timing advance group the serving cell belongs to"},
		{Name: "pdsch_mcs_table", Owner: OwnerLocal,
			Why: "PDSCH-Config mcs-Table (38.331): 0 absent (64QAM, Table 5.1.3.1-1), 1 qam256 (Table 5.1.3.1-2) for DCI 1_1"},
		{Name: "pusch_mcs_table", Owner: OwnerLocal,
			Why: "PUSCH-Config mcs-Table (38.331): 0 absent (Table 5.1.3.1-1), 1 qam256 (Table 5.1.3.1-2) for DCI 0_1"},
		{Name: "csi_cqi_table", Owner: OwnerLocal,
			Why: "CSI-ReportConfig cqi-Table (38.331): 0 table1 (Table 5.2.2.1-2, left absent as before), 1 table2 (Table 5.2.2.1-3)"},
		{Name: "trs_configured", Owner: OwnerLocal,
			Why: "NZP-CSI-RS-ResourceSet with trs-Info (38.331); the scheduler puts its four resources on the air (38.214 5.1.6.1.1)"},
		{Name: "trs_first_symbol", Owner: OwnerLocal,
			Why: "firstOFDMSymbolInTimeDomain of the tracking resources: l of \"l in {4,8}, l in {5,9}, or l in {6,10}\" (38.214 5.1.6.1.1)"},
		{Name: "trs_period_slots", Owner: OwnerLocal,
			Why: "CSI-ResourcePeriodicityAndOffset of the tracking resources, in slots (38.331)"},
		{Name: "trs_offset_slots", Owner: OwnerLocal,
			Why: "the offset of the first of the two consecutive slots the tracking resources sit in (38.214 5.1.6.1.1)"},
		{Name: "trs_starting_rb", Owner: OwnerLocal,
			Why: "CSI-FrequencyOccupation startingRB of the tracking resources (38.331)"},
		{Name: "trs_nrof_rbs", Owner: OwnerLocal,
			Why: "CSI-FrequencyOccupation nrofRBs of the tracking resources (38.331)"},
		{Name: "trs_frequency_domain_allocation", Owner: OwnerLocal,
			Why: "frequencyDomainAllocation row1 (b3..b0) of the tracking resources (38.331, 38.211 Table 7.4.1.5.3-1 row 1)"},
		{Name: "prs_configured", Owner: OwnerLocal,
			Why: "a DL PRS resource of this serving cell (37.355 NR-DL-PRS-Resource); the scheduler puts it on the air (38.211 7.4.1.7)"},
		{Name: "prs_num_symbols", Owner: OwnerLocal,
			Why: "dl-PRS-NumSymbols, L_PRS of the resource (38.211 7.4.1.7.3)"},
		{Name: "prs_comb_size", Owner: OwnerLocal,
			Why: "dl-PRS-CombSizeN, K_comb of the resource (38.211 7.4.1.7.3)"},
		{Name: "prs_comb_offset", Owner: OwnerLocal,
			Why: "dl-PRS-CombSizeN-AndReOffset, the resource-element offset of the first symbol (38.211 7.4.1.7.3)"},
		{Name: "prs_first_symbol", Owner: OwnerLocal,
			Why: "dl-PRS-ResourceSymbolOffset, the first symbol of the resource within a slot (38.211 7.4.1.7.3)"},
		{Name: "prs_num_rbs", Owner: OwnerLocal,
			Why: "dl-PRS-ResourceBandwidth, 24..272 resource blocks in multiples of four (38.214 5.1.6.5)"},
		{Name: "prs_start_rb", Owner: OwnerLocal,
			Why: "dl-PRS-StartPRB from point A, 0..2176 (38.214 5.1.6.5)"},
		{Name: "prs_period", Owner: OwnerLocal,
			Why: "dl-PRS-Periodicity-and-ResourceSetSlotOffset periodicity in units of 2^mu slots (38.211 7.4.1.7.4, 38.214 5.1.6.5)"},
		{Name: "prs_slot_offset", Owner: OwnerLocal,
			Why: "dl-PRS-Periodicity-and-ResourceSetSlotOffset slot offset of the resource set (38.211 7.4.1.7.4)"},
		{Name: "prs_res_slot_offset", Owner: OwnerLocal,
			Why: "dl-PRS-ResourceSlotOffset of the resource within its set (38.211 7.4.1.7.4)"},
		{Name: "prs_rep", Owner: OwnerLocal,
			Why: "dl-PRS-ResourceRepetitionFactor (38.211 7.4.1.7.4, 38.214 5.1.6.5)"},
		{Name: "prs_gap", Owner: OwnerLocal,
			Why: "dl-PRS-ResourceTimeGap between repetitions, in slots (38.211 7.4.1.7.4, 38.214 5.1.6.5)"},
		{Name: "prs_n_id", Owner: OwnerLocal,
			Why: "dl-PRS-SequenceID, n_ID,seq of the resource (38.211 7.4.1.7.2)"},
		{Name: "prs_power_offset", Owner: OwnerLocal,
			Why: "the PRS-to-SSS EPRE ratio the PHY is told, in 0.001 dB (SCF 3.4.2.4a prsPowerOffset)"},
		{Name: "ptrs_dl", Owner: OwnerLocal,
			Why: "DMRS-DownlinkConfig phaseTrackingRS (38.331 PTRS-DownlinkConfig); the scheduler fills each PDSCH's PT-RS (38.214 5.1.6.3)"},
		{Name: "ptrs_ul", Owner: OwnerLocal,
			Why: "DMRS-UplinkConfig phaseTrackingRS (38.331 PTRS-UplinkConfig transformPrecoderDisabled); the scheduler fills each PUSCH's PT-RS (38.214 6.2.3.1)"},
		{Name: "drx", Owner: OwnerLocal,
			Why: "MAC-CellGroupConfig drx-Config (38.331 DRX-Config) with csi-Mask; the scheduler keeps the UE's Active Time (38.321 5.7)"},
		{Name: "pusch_transform_precoder", Owner: OwnerLocal,
			Why: "PUSCH-Config transformPrecoder (38.331): 0 absent (msg3-transformPrecoder), 1 enabled, 2 disabled (38.214 6.1.3)"},
		{Name: "pusch_tp_pi2bpsk", Owner: OwnerLocal,
			Why: "PUSCH-Config tp-pi2BPSK (38.331): Table 6.1.4.1-1's q = 1 (38.214 6.1.4.1)"},
		{Name: "pusch_mcs_table_transform_precoder", Owner: OwnerLocal,
			Why: "PUSCH-Config mcs-TableTransformPrecoder (38.331): 0 absent (Table 6.1.4.1-1), 1 qam256 (Table 5.1.3.1-2)"},
		{Name: "tag_time_alignment_timer", Owner: OwnerLocal,
			Why: "TAG-Config timeAlignmentTimer (38.331 TimeAlignmentTimer, 0..7 = ms500..ms10240, infinity); the scheduler keeps it (38.321 5.2)"},
		{Name: "coreset1_id", Owner: OwnerLocal,
			Why: "ControlResourceSetId (38.331); the dedicated search space points at it, so it is written once"},
		{Name: "pucch_pathloss_reference_rs_id", Owner: OwnerLocal,
			Why: "PUCCH-PathlossReferenceRS-Id (38.331)"},
		{Name: "pucch_p0_id", Owner: OwnerLocal,
			Why: "P0-PUCCH-Id (38.331)"},
		{Name: "pusch_pathloss_reference_rs_id", Owner: OwnerLocal,
			Why: "PUSCH-PathlossReferenceRS-Id (38.331)"},
		{Name: "spatial_relation_ssb_index", Owner: OwnerLocal,
			Why: "SSB-Index used as the reference signal of the PUCCH/PUSCH/SRS spatial relations (38.331)"},
		{Name: "lcp_logical_channel_group", Owner: OwnerLocal,
			Why: "LogicalChannelConfig logicalChannelGroup (38.331); which BSR group SRB1 reports in"},

		// ---- RLC, MAC and PHY values that reached the UE through a
		// ---- local variable and so had no surface at all -------------
		{Name: "rlc_sn_field_length", Owner: OwnerLocal,
			Why: "SN-FieldLengthAM (38.331/38.322); the gNB's own RLC entity uses the same width"},
		{Name: "pdsch_nrof_harq_processes", Owner: OwnerLocal,
			Why: "PDSCH-ServingCellConfig nrofHARQ-ProcessesForPDSCH (38.331)"},
		{Name: "pdsch_dmrs_additional_position", Owner: OwnerLocal,
			Why: "DMRS-DownlinkConfig dmrs-AdditionalPosition (38.331)"},
		{Name: "pusch_tx_config", Owner: OwnerLocal,
			Why: "PUSCH-Config txConfig (38.331): codebook or nonCodebook"},
		{Name: "power_control_alpha", Owner: OwnerLocal,
			Why: "Alpha (38.331), the fractional pathloss compensation shared by msg3-Alpha, the P0-PUSCH-AlphaSet and the SRS resource set"},
		{Name: "srs_aperiodic_trigger", Owner: OwnerLocal,
			Why: "SRS-ResourceSet aperiodicSRS-ResourceTrigger (38.331)"},
		{Name: "srs_slot_offset", Owner: OwnerLocal,
			Why: "SRS-ResourceSet slotOffset (38.331)"},
		{Name: "srs_p0", Owner: OwnerLocal,
			Why: "SRS-ResourceSet p0 (38.331), in dBm"},
		{Name: "dedicated_ss5_al2_candidates", Owner: OwnerLocal,
			Why: "SearchSpace nrofCandidates aggregationLevel2 for the UE-specific search space (38.331)"},
		{Name: "dedicated_ss5_al4_candidates", Owner: OwnerLocal,
			Why: "SearchSpace nrofCandidates aggregationLevel4 for the UE-specific search space (38.331)"},
		{Name: "dedicated_ss5_al1_candidates", Owner: OwnerLocal,
			Why: "SearchSpace nrofCandidates aggregationLevel1 for the UE-specific search space (38.331)"},
		{Name: "dedicated_ss5_al8_candidates", Owner: OwnerLocal,
			Why: "SearchSpace nrofCandidates aggregationLevel8 for the UE-specific search space (38.331)"},
		{Name: "dedicated_ss5_al16_candidates", Owner: OwnerLocal,
			Why: "SearchSpace nrofCandidates aggregationLevel16 for the UE-specific search space (38.331)"},
		{Name: "dedicated_searchspace_monitoring_symbols", Owner: OwnerLocal,
			Why: "SearchSpace monitoringSymbolsWithinSlot (TS 38.331 section 6.3.2); a 14-bit network-configured monitoring bitmap"},
		{Name: "dedicated_searchspace_monitoring_slot_periodicity", Owner: OwnerLocal,
			Why: "SearchSpace monitoringSlotPeriodicityAndOffset CHOICE arm (TS 38.331 section 6.3.2)"},
		{Name: "dedicated_searchspace_monitoring_slot_offset", Owner: OwnerLocal,
			Why: "SearchSpace monitoringSlotPeriodicityAndOffset offset (TS 38.331 section 6.3.2)"},
		{Name: "csi_rs_power_control_offset_ss", Owner: OwnerLocal,
			Why: "NZP-CSI-RS-Resource powerControlOffsetSS (38.331), the CSI-RS power relative to the SSB"},
		{Name: "csi_rs_nrof_rbs", Owner: OwnerLocal,
			Why: "CSI-FrequencyOccupation nrofRBs (38.331)"},
		{Name: "csi_rs_symbol", Owner: OwnerLocal,
			Why: "CSI-RS-ResourceMapping firstOFDMSymbolInTimeDomain (TS 38.331 section 6.3.2 and TS 38.211 section 7.4.1.5.3)"},
		{Name: "csi_rs_period_slots", Owner: OwnerLocal,
			Why: "CSI-ResourcePeriodicityAndOffset period in slots (TS 38.331 section 6.3.2)"},
		{Name: "csi_rs_offset_slots", Owner: OwnerLocal,
			Why: "NZP-CSI-RS-Resource periodicityAndOffset offset in slots (TS 38.331 section 6.3.2)"},
		{Name: "csi_rs_scrambling_id", Owner: OwnerLocal,
			Why: "mandatory NZP-CSI-RS-Resource scramblingID (TS 38.331 section 6.3.2), range 0..1023"},
		{Name: "csi_rs_freq_domain_row", Owner: OwnerLocal,
			Why: "which TS 38.211 Table 7.4.1.5.3-1 row the CSI-RS uses, i.e. the frequencyDomainAllocation CHOICE arm (38.331)"},
		{Name: "csi_rs_freq_domain_bitmap", Owner: OwnerLocal,
			Why: "CSI-RS-ResourceMapping frequencyDomainAllocation bitmap (38.331); the deployment's RE placement"},
		{Name: "csi_rs_density", Owner: OwnerLocal,
			Why: "CSI-RS-ResourceMapping density (38.331), constrained against the row by TS 38.211 Table 7.4.1.5.3-1"},
		{Name: "csi_cqi_format_indicator", Owner: OwnerLocal,
			Why: "CSI-ReportConfig reportFreqConfiguration cqi-FormatIndicator (38.331): wideband or subband CQI"},

		// ---- Derived: computed, never set ----------------------------
		// Declared so the claim is checkable rather than implied by the
		// absence of a YAML key. It had been a hand-written number, the
		// UCI payload later grew, and the resource silently stopped
		// fitting it -- which is what a second settable copy costs.
		// The cyclic shift of the UE's dedicated format-0 PUCCH
		// resource. The scheduler assigns it when it admits the UE
		// (gnb_pucch_alloc_sr) and the RRC builder reads it back
		// (bridge.PUCCHFormat0CSFor), so it is per UE, not a setting:
		// two UEs given the same shift share an SR occasion and the gNB
		// cannot tell whose Scheduling Request it received.
		{Name: "sr_initial_cs", Owner: OwnerDerived,
			Why: "assigned per admitted UE by the scheduler (gnb_pucch_alloc_sr); a per-UE value, not a per-cell one"},
		// The BIT STRING width of the CSI-RS frequency-domain bitmap.
		// TS 38.331 fixes one width per frequencyDomainAllocation arm
		// (row1 SIZE(4), row2 SIZE(12), row4 SIZE(3), other SIZE(6)),
		// so it follows csi_rs_freq_domain_row and is never set.
		{Name: "csi_rs_freq_domain_bits", Owner: OwnerDerived,
			Why: "the BIT STRING length each frequencyDomainAllocation CHOICE arm fixes (38.331)"},
		{Name: "csi_nrof_prbs", Owner: OwnerDerived,
			Why: "TS 38.213 9.2.5.2 leaves nrofPRBs the only free term of the PUCCH format-2 capacity, so it is whatever the UCI payload requires"},
	}...)
}
