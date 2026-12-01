// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

import "github.com/mmt/mmt-studio-gnb/internal/cfgowner"

// Where each configuration parameter comes from, and which source wins.
//
// The gNB had two configuration systems that never met: the O1 surface
// read and wrote 3GPP NRM XML files, while the runtime booted from
// YAML. An SMO could write a value and the cell would never see it.
// Worse, nothing said which system was supposed to own what, so the
// answer was "whichever one someone wired last".
//
// Ownership follows the STANDARD, not convenience:
//
//   SMO      a parameter exposed by a checked-in 3GPP NRM YANG module.
//            The SMO is the source of truth for these and a local file must not
//            override them -- that is what makes the SMO's view of the
//            network true rather than aspirational.
//
//   Local    a parameter the NRM does not model. Checked against the
//            generated NRCellDU attributes: the NRM carries NRPCI,
//            NRTAC, CellLocalId, PLMNInfoList, the ARFCNs, channel
//            bandwidths and the SSB parameters -- and carries NOTHING
//            for PRACH, PUCCH-common, the RACH timers, the RLC and RLF
//            timers, or the CORESET layout. Those are implementation
//            configuration and belong in the CU/DU local file.
//
//   Derived  computed from other parameters. Never configured directly,
//            because two sources for one value is the failure this
//            whole arrangement exists to prevent.
//
// There is no built-in operational-cell precedence tier. A value is supplied
// by its declared owner or derived from declared inputs; otherwise bring-up
// fails closed.

// The three owners and the invariants that keep the answer honest live
// in internal/cfgowner, shared with the CU: two definitions of what
// "SMO-owned" means would drift the moment one side gained a rule. Only
// the registry below is this node's, because a registry is a statement
// about one node's parameters.
const (
	OwnerSMO     = cfgowner.SMO
	OwnerLocal   = cfgowner.Local
	OwnerDerived = cfgowner.Derived
)

// Param and Owner are the shared records, aliased so this package reads
// as its own.
type Param = cfgowner.Param
type Owner = cfgowner.Owner

// Registry is the single answer to "who owns this parameter".
//
// SMO-owned entries name their NRM attribute. Local entries say why the
// standard does not model them. Anything absent from this list is
// unclassified, which is itself a finding -- see TestEveryParamClassified.
var Registry = []Param{
	// ---- SMO: modelled in the NRM, configured through O1 ------------
	{Name: "pci", NRMAttr: "NRPCI", Owner: OwnerSMO},
	{Name: "tac", NRMAttr: "NRTAC", Owner: OwnerSMO},
	{Name: "cell_identity", NRMAttr: "CellLocalId", Owner: OwnerSMO},
	{Name: "plmn", NRMAttr: "PLMNInfoList", Owner: OwnerSMO},
	// ARFCN is NRM intent. Local TS 38.104 clauses 5.4.2.1-3 convert it to
	// F_REF and check it against the local nFAPI carrier-center frequency/grid.
	{Name: "arfcn_dl", NRMAttr: "ArfcnDL", Owner: OwnerSMO},
	{Name: "arfcn_ul", NRMAttr: "ArfcnUL", Owner: OwnerSMO},
	{Name: "dl_bandwidth_mhz", NRMAttr: "BSChannelBwDL", Owner: OwnerSMO},
	{Name: "ul_bandwidth_mhz", NRMAttr: "BSChannelBwUL", Owner: OwnerSMO},
	{Name: "ssb_period", NRMAttr: "SsbPeriodicity", Owner: OwnerSMO},
	{Name: "scs_common", NRMAttr: "BWP.SubCarrierSpacing", Owner: OwnerSMO},
	{Name: "ssb_scs_khz", NRMAttr: "SsbSubCarrierSpacing", Owner: OwnerSMO},
	// The checked-in _3gpp-nr-nrm-nrcelldu.yang defines SsbOffset as the
	// time-domain offset of the SS/PBCH measurement window, in subframes.
	// It is not the frequency-domain offsetToPointA used by SCF and SIB1.
	{Name: "measurement_timing_offset", NRMAttr: "SsbOffset", Owner: OwnerSMO},
	{Name: "measurement_timing_duration_subframes", NRMAttr: "SsbDuration", Owner: OwnerSMO},
	{Name: "measurement_timing_carrier_arfcn", NRMAttr: "SsbFrequency", Owner: OwnerSMO},
	{Name: "admin_state", NRMAttr: "AdministrativeState", Owner: OwnerSMO},

	// ---- Local: 3GPP does not model these -------------------------
	// SCF carrier-grid inputs. The NRM supplies ARFCN and channel-bandwidth
	// intent; it does not supply SCF kHz, k0/grid arrays, or antenna port
	// counts. These remain local physical-deployment values, cross-checked
	// against the SMO-owned ARFCNs by the local TS 38.104 converter.
	{Name: "frame_duplex_type", Owner: OwnerLocal, Why: "SCF duplex mode; no wired NRM conversion in this DU"},
	{Name: "ssb_case", Owner: OwnerLocal, Why: "TS 38.213 clause 4.1 candidate SS/PBCH block position case, fixed per operating band by TS 38.104 Table 5.4.3.3-1; not an NRCellDU attribute"},
	{Name: "channel_raster_khz", Owner: OwnerLocal, Why: "deployment selection among TS 38.104 channel rasters; active n78 profile selects 30 kHz"},
	{Name: "dl_frequency_khz", Owner: OwnerLocal, Why: "nFAPI DL carrier-center frequency in kHz; cross-checked with NRM ArfcnDL through local TS 38.104"},
	{Name: "ul_frequency_khz", Owner: OwnerLocal, Why: "nFAPI UL carrier-center frequency in kHz; cross-checked with NRM ArfcnUL through local TS 38.104"},
	{Name: "dl_k0", Owner: OwnerLocal, Why: "SCF per-numerology DL grid offset; not an NRCellDU attribute"},
	{Name: "ul_k0", Owner: OwnerLocal, Why: "SCF per-numerology UL grid offset; not an NRCellDU attribute"},
	{Name: "dl_grid_size", Owner: OwnerDerived, Why: "SCF DL N_RB = numberOfRBs of the initial DL BWP (TS 28.541 BWP); the full-grid implementation carries one grid"},
	{Name: "ul_grid_size", Owner: OwnerDerived, Why: "SCF UL N_RB = numberOfRBs of the initial UL BWP (TS 28.541 BWP)"},
	{Name: "num_tx_ant", Owner: OwnerLocal, Why: "deployed PHY TX-port capability; not an NRCellDU attribute"},
	{Name: "num_rx_ant", Owner: OwnerLocal, Why: "deployed PHY RX-port capability; not an NRCellDU attribute"},
	{Name: "ssb_offset_point_a", Owner: OwnerLocal, Why: "SCF frequency-domain offsetToPointA; NRM SsbOffset is a time-domain measurement-window offset"},
	{Name: "beta_pss", Owner: OwnerLocal, Why: "SCF PSS-to-SSS power offset; not modelled by the wired NRM"},
	{Name: "prach_sequence_length", Owner: OwnerLocal, Why: "local PRACH profile selection; not an NRM attribute"},
	{Name: "prach_subcarrier_spacing", Owner: OwnerLocal, Why: "local PRACH numerology; not an NRM attribute"},
	{Name: "restricted_set_config", Owner: OwnerLocal, Why: "RACH-ConfigCommon restrictedSetConfig; not an NRM attribute"},
	{Name: "ssb_per_rach", Owner: OwnerLocal, Why: "RACH-ConfigCommon ssb-perRACH-Occasion; not an NRM attribute"},
	{Name: "ss_pbch_power", Owner: OwnerLocal, Why: "SIB1 ss-PBCH-BlockPower; NRM configuredMaxTxPower is different"},
	{Name: "prach_k1", Owner: OwnerLocal, Why: "SCF k1 is RACH-ConfigGeneric msg1-FrequencyStart; not an NRM attribute"},

	// Random access. TS 38.331 carries them in RACH-ConfigCommon, which
	// the NRM does not surface as cell attributes, so the operator
	// cannot set them through O1 and they are ours to configure.
	{Name: "prach_config_index", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "prach_root_sequence_index", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "prach_zero_corr_conf", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "msg1_fdm", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "msg1_frequency_start", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "ra_response_window", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "ra_load_window_ms", Owner: OwnerLocal,
		Why: "local Backoff-Indicator load observation policy; TS 38.321 defines BI encoding, not the gNB observation window"},
	{Name: "ra_contention_resolution_timer", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "preamble_trans_max", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon (38.331); not an NRM attribute"},

	// Uplink control. pucch-ResourceCommon selects the row of TS 38.213
	// Table 9.2.1-1 that BOTH the UE and the scheduler must use, so it
	// is one value with two consumers -- exactly the case that must not
	// be written twice.
	{Name: "pucch_resource_common", Owner: OwnerLocal,
		Why: "PUCCH-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "pucch_hopping_id", Owner: OwnerLocal,
		Why: "PUCCH-ConfigCommon (38.331); not an NRM attribute"},

	// Frame structure. The NRM has no TDD pattern attribute; the UE
	// learns it from SIB1 and the PHY from CONFIG.request.
	{Name: "tdd_dl_slots", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "tdd_ul_slots", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},

	// Timers the UE runs. Broadcast in SIB1 / signalled in RRC; not
	// modelled by the NRM.
	{Name: "t310", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "n310", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "t311", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "n311", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "t319", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "time_alignment_timer", Owner: OwnerLocal,
		Why: "TimeAlignmentTimer (38.331)"},

	// RLC. Per-bearer configuration in RRC, not an NRM attribute.
	{Name: "rlc_t_poll_retransmit", Owner: OwnerLocal, Why: "RLC-Config (38.331)"},
	{Name: "rlc_poll_pdu", Owner: OwnerLocal, Why: "RLC-Config (38.331)"},
	{Name: "rlc_poll_byte", Owner: OwnerLocal, Why: "RLC-Config (38.331)"},
	{Name: "rlc_max_retx_threshold", Owner: OwnerLocal, Why: "RLC-Config (38.331)"},
	{Name: "rlc_t_reassembly", Owner: OwnerLocal, Why: "RLC-Config (38.331)"},
	{Name: "sn_field_length", Owner: OwnerLocal,
		Why: "DU DRB RLC profile selected by the F1 RLC Mode IE (38.473/38.331)"},
	{Name: "t_reassembly_ms", Owner: OwnerLocal,
		Why: "DU DRB RLC profile value domain (38.331)"},
	{Name: "t_poll_retransmit_ms", Owner: OwnerLocal,
		Why: "DU DRB AM profile value domain (38.331)"},
	{Name: "t_status_prohibit_ms", Owner: OwnerLocal,
		Why: "DU DRB AM profile value domain (38.331)"},
	{Name: "poll_pdu", Owner: OwnerLocal, Why: "DU DRB AM profile value domain (38.331)"},
	{Name: "poll_byte_bytes", Owner: OwnerLocal, Why: "DU DRB AM profile value domain (38.331)"},
	{Name: "max_retx_threshold", Owner: OwnerLocal, Why: "DU DRB AM profile value domain (38.331)"},

	// Paging. Broadcast in SIB1.
	{Name: "default_paging_cycle", Owner: OwnerLocal, Why: "PCCH-Config (38.331)"},
	{Name: "paging_ns", Owner: OwnerLocal, Why: "PCCH-Config (38.331)"},
	// MAC and PHY dedicated configuration. 3GPP models none of
	// these in the NRM: they are per-UE RRC, not cell-level
	// provisioning, so they are CU/DU local by the rule above.
	{Name: "lcp_priority", Owner: OwnerLocal, Why: "LogicalChannelConfig (38.331)"},
	{Name: "lcp_prioritised_bit_rate", Owner: OwnerLocal, Why: "LogicalChannelConfig (38.331)"},
	{Name: "lcp_bucket_size_duration", Owner: OwnerLocal, Why: "LogicalChannelConfig (38.331)"},
	{Name: "sr_trans_max", Owner: OwnerLocal, Why: "SchedulingRequestToAddMod (38.331)"},
	{Name: "periodic_bsr_timer", Owner: OwnerLocal, Why: "BSR-Config (38.331)"},
	{Name: "retx_bsr_timer", Owner: OwnerLocal, Why: "BSR-Config (38.331)"},
	{Name: "phr_periodic_timer", Owner: OwnerLocal, Why: "PHR-Config (38.331)"},
	{Name: "phr_prohibit_timer", Owner: OwnerLocal, Why: "PHR-Config (38.331)"},
	{Name: "phr_tx_power_factor_change", Owner: OwnerLocal, Why: "PHR-Config (38.331)"},
	{Name: "rlc_t_status_prohibit", Owner: OwnerLocal, Why: "RLC-Config (38.331)"},
	{Name: "pdsch_harq_ack_codebook", Owner: OwnerLocal, Why: "PhysicalCellGroupConfig (38.331)"},
	{Name: "precoder_granularity", Owner: OwnerLocal, Why: "ControlResourceSet (38.331)"},
	{Name: "rbg_size", Owner: OwnerLocal, Why: "PDSCH-Config (38.331)"},
	{Name: "pusch_rbg_size", Owner: OwnerLocal, Why: "PUSCH-Config (38.331)"},
	{Name: "pucch_closed_loop_index", Owner: OwnerLocal, Why: "PUCCH-PowerControl (38.331)"},
	{Name: "srs_nrof_ports", Owner: OwnerLocal, Why: "SRS-Resource (38.331)"},
	{Name: "srs_group_or_sequence_hopping", Owner: OwnerLocal, Why: "SRS-Resource (38.331)"},
	{Name: "csi_rs_nrof_ports", Owner: OwnerLocal, Why: "CSI-RS-ResourceMapping (38.331)"},
	{Name: "csi_rs_cdm_type", Owner: OwnerLocal, Why: "CSI-RS-ResourceMapping (38.331)"},
	{Name: "csi_rs_power_control_offset", Owner: OwnerLocal, Why: "NZP-CSI-RS-Resource (38.331)"},
	{Name: "csi_report_resource_type", Owner: OwnerLocal, Why: "CSI-ResourceConfig (38.331)"},
	{Name: "csi_time_restriction_channel", Owner: OwnerLocal, Why: "CSI-ReportConfig (38.331)"},
	{Name: "csi_time_restriction_interference", Owner: OwnerLocal, Why: "CSI-ReportConfig (38.331)"},
	{Name: "csi_subband_size", Owner: OwnerLocal, Why: "CSI-ReportConfig (38.331)"},
	{Name: "phr_mode_other_cg", Owner: OwnerLocal, Why: "PHR-Config (38.331)"},
	{Name: "pdsch_resource_allocation", Owner: OwnerLocal, Why: "PDSCH-Config (38.331)"},
	{Name: "pucch_delta_f_format0", Owner: OwnerLocal, Why: "PUCCH-PowerControl (38.331)"},
	{Name: "pucch_delta_f_format2", Owner: OwnerLocal, Why: "PUCCH-PowerControl (38.331)"},
	{Name: "pucch_p0", Owner: OwnerLocal, Why: "P0-PUCCH (38.331)"},
	{Name: "pusch_resource_allocation", Owner: OwnerLocal, Why: "PUSCH-Config (38.331)"},
	{Name: "pusch_codebook_subset", Owner: OwnerLocal, Why: "PUSCH-Config (38.331)"},
	{Name: "pusch_max_rank", Owner: OwnerLocal, Why: "PUSCH-Config (38.331)"},
	{Name: "srs_usage", Owner: OwnerLocal, Why: "SRS-ResourceSet (38.331)"},
	// Broadcast and dedicated values 3GPP leaves to implementation.
	{Name: "searchspace_al4_candidates", Owner: OwnerLocal, Why: "SearchSpace nrofCandidates (38.331)"},
	{Name: "cell_reserved_for_operator_use", Owner: OwnerLocal, Why: "CellAccessRelatedInfo (38.331)"},
	{Name: "bcch_modification_period_coeff", Owner: OwnerLocal, Why: "BCCH-Config (38.331)"},
	{Name: "pucch_group_hopping", Owner: OwnerLocal, Why: "PUCCH-ConfigCommon (38.331)"},
	{Name: "t300", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "t301", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "pdcch_dci_formats", Owner: OwnerLocal, Why: "SearchSpace (38.331)"},
	{Name: "pdsch_bundle_size", Owner: OwnerLocal, Why: "PDSCH-Config (38.331)"},
	{Name: "sr_nrof_symbols", Owner: OwnerLocal, Why: "PUCCH-Resource (38.331)"},
	{Name: "sr_format", Owner: OwnerLocal, Why: "PUCCH-Resource (38.331)"},
	{Name: "csi_format", Owner: OwnerLocal, Why: "PUCCH-Resource (38.331)"},
	{Name: "csi_add_dmrs", Owner: OwnerLocal, Why: "PUCCH-format3 additionalDMRS (38.331)"},
	{Name: "csi_pi2bpsk", Owner: OwnerLocal, Why: "PUCCH-FormatConfig pi2BPSK (38.331)"},
	{Name: "csi_occ_length", Owner: OwnerLocal, Why: "PUCCH-format4 occ-Length (38.331)"},
	{Name: "csi_occ_index", Owner: OwnerLocal, Why: "PUCCH-format4 occ-Index (38.331)"},
	{Name: "sfi_rnti", Owner: OwnerLocal, Why: "SlotFormatIndicator sfi-RNTI (38.331)"},
	{Name: "sfi_period_slots", Owner: OwnerLocal, Why: "SearchSpace monitoring of DCI 2_0 (38.213 11.1.1)"},
	{Name: "sfi_offset_slots", Owner: OwnerLocal, Why: "SearchSpace monitoring of DCI 2_0 (38.213 11.1.1)"},
	{Name: "sfi_dci_payload_bits", Owner: OwnerLocal, Why: "SlotFormatIndicator dci-PayloadSize (38.331)"},
	{Name: "sfi_combination_index", Owner: OwnerLocal, Why: "SlotFormatCombination combinationId (38.331)"},
	{Name: "csi_nrof_symbols", Owner: OwnerLocal, Why: "PUCCH-Resource (38.331)"},
	{Name: "pucch_p0_value", Owner: OwnerLocal, Why: "P0-PUCCH (38.331)"},
	{Name: "csi_rs_starting_rb", Owner: OwnerLocal, Why: "CSI-FrequencyOccupation (38.331)"},
	{Name: "dedicated_searchspace_al4_candidates", Owner: OwnerLocal, Why: "SearchSpace nrofCandidates (38.331)"},
	{Name: "pusch_time_domain_allocations", Owner: OwnerLocal,
		Why: "PUSCH-TimeDomainResourceAllocationList (38.331)"},

	// ---- Local: scheduling policy ---------------------------------
	// How a gNB chooses BETWEEN UEs, as opposed to what it tells any
	// one of them. The NRM models a cell's identity, frequencies,
	// bandwidths and SSB; it models nothing about scheduling, so an
	// operator cannot reach these through O1 and they are ours to
	// configure. They lived as literals inside gnb_sched_reset() while
	// the struct holding them said they were configuration.
	//
	// None of these is signalled to a UE, which is what separates them
	// from the RACH and RLC timers above: those are local too, but the
	// UE is told them and the two copies must agree.
	{Name: "srb_max_mcs", Owner: OwnerLocal,
		Why: "scheduler policy; 38.214 fixes what an MCS means, not which to pick"},
	{Name: "ul_initial_mcs", Owner: OwnerLocal,
		Why: "local connected-uplink bootstrap MCS selection"},
	{Name: "poll_frames", Owner: OwnerLocal,
		Why: "scheduler policy; no clause requires polling an idle UE"},
	{Name: "dl_max_layers", Owner: OwnerLocal,
		Why: "antenna capability of the deployment"},
	{Name: "ul_max_layers", Owner: OwnerLocal,
		Why: "antenna capability of the deployment"},
	{Name: "peer_min_k1_slots", Owner: OwnerLocal,
		Why: "the peer's HARQ-ACK turnaround, a deployment fact; the clause floor is min_k1 and is derived"},
	{Name: "cqi_mcs_offset", Owner: OwnerLocal,
		Why: "how far above the reported CQI efficiency to schedule; 38.214 5.2.2.1 fixes the meaning of a CQI, not the choice of MCS"},
	{Name: "dl_initial_mcs", Owner: OwnerLocal,
		Why: "bootstrap downlink MCS used before a UE-reported CQI exists; 38.214 defines table indices, not this deployment choice"},
	{Name: "ul_min_grant_bytes", Owner: OwnerLocal,
		Why: "scheduler policy; the size that answers an SR carrying no volume"},
	{Name: "ul_first_grant_bytes", Owner: OwnerLocal,
		Why: "scheduler policy; sized so Msg5 need not be segmented"},
	{Name: "metrics_publish_interval", Owner: OwnerLocal,
		Why: "local RRM/PM observation cadence; not an NRM or air-interface parameter"},
	{Name: "qos_hint_entries", Owner: OwnerLocal,
		Why: "local RRM bounded-memory capacity for transient QoS hints"},
	{Name: "sctp_reconnect_jitter_min_factor", Owner: OwnerLocal,
		Why: "deployment-owned reconnect de-synchronization range for DU F1/E2 associations"},
	{Name: "p5_max_associations", Owner: OwnerLocal,
		Why: "bounded passive nFAPI P5 association ownership for the single-PNF manager"},
	{Name: "p5_ppid", Owner: OwnerLocal,
		Why: "peer-dialect SCTP payload identifier; SCF nFAPI does not assign an IANA PPID"},
	{Name: "fsm_queue_entries", Owner: OwnerLocal,
		Why: "bounded local procedure-event queue capacity for DU F1/E2 associations"},
	{Name: "ue_fsm_queue_entries", Owner: OwnerLocal,
		Why: "bounded local per-UE F1 procedure-event queue capacity"},
	{Name: "subscription_fsm_queue_entries", Owner: OwnerLocal,
		Why: "bounded local E2 subscription procedure-event queue capacity"},
	{Name: "proc_timeout_secs", Owner: OwnerLocal,
		Why: "local F1 procedure watchdog; no checked-in TS assigns a deployment duration"},
	{Name: "setup_max_retries", Owner: OwnerLocal,
		Why: "local F1 association retry policy"},
	{Name: "setup_backoff_secs", Owner: OwnerLocal,
		Why: "local F1 setup retry cadence"},
	{Name: "setup_backoff_max_secs", Owner: OwnerLocal,
		Why: "local F1 setup retry cadence bound"},
	{Name: "setup_missing_time_to_wait_secs", Owner: OwnerLocal,
		Why: "local F1 retry policy when the peer omits TimeToWait"},
	{Name: "ue_ctx_setup_timeout_secs", Owner: OwnerLocal,
		Why: "local F1 UE Context Setup watchdog"},
	{Name: "ue_ctx_mod_timeout_secs", Owner: OwnerLocal,
		Why: "local F1 UE Context Modification watchdog"},
	{Name: "ue_ctx_release_timeout_secs", Owner: OwnerLocal,
		Why: "local F1 UE Context Release watchdog"},
	{Name: "subscription_timeout", Owner: OwnerLocal,
		Why: "local E2 subscription procedure watchdog"},
	{Name: "subscription_delete_timeout", Owner: OwnerLocal,
		Why: "local E2 subscription deletion watchdog"},
	{Name: "unknown_slice_policy", Owner: OwnerLocal,
		Why: "slice admission policy the NRM does not model; omission must not admit an unregistered S-NSSAI"},
	{Name: "default_slice_budget", Owner: OwnerLocal,
		Why: "explicit UE/DRB/PRB limits used only when unknown_slice_policy is use-default; not an NRM attribute"},
	{Name: "slice_budgets", NRMAttr: "RRMPolicyRatio", Owner: OwnerSMO},
	// Msg3 frequency allocation and MCS are selected locally, then carried
	// to the UE in the RAR; the same values arm the L1 PUSCH reception.
	{Name: "msg3_rb_start", Owner: OwnerLocal,
		Why: "local random-access scheduler policy carried in the RAR UL grant"},
	{Name: "msg3_rb_size", Owner: OwnerLocal,
		Why: "local random-access scheduler policy carried in the RAR UL grant"},
	{Name: "msg3_mcs", Owner: OwnerLocal,
		Why: "the Msg3 row of the PUSCH MCS table, one of its first sixteen (38.213 8.2: the RAR grant's 4-bit field)"},
	{Name: "msg3_max_retx", Owner: OwnerLocal,
		Why: "local random-access retry policy; no checked-in specification assigns a deployment value"},
	{Name: "msg3_rar_tpc", Owner: OwnerLocal,
		Why: "local selection of the RAR TPC encoded command"},
	{Name: "msg3_retx_tpc", Owner: OwnerLocal,
		Why: "local selection of the DCI PUSCH TPC encoded command"},
	{Name: "olla_step_down_q4", Owner: OwnerLocal,
		Why: "local outer-loop link-adaptation step"},
	{Name: "harq_feedback_slot_tolerance", Owner: OwnerLocal,
		Why: "local PHY-report matching tolerance"},
	{Name: "msg3_abandon_margin_ms", Owner: OwnerLocal,
		Why: "local margin added to the broadcast contention-resolution lifetime"},
	{Name: "ue_idle_reap_frames", Owner: OwnerLocal,
		Why: "local scheduler context-retention policy"},
	{Name: "srs_rank_threshold_db", Owner: OwnerLocal,
		Why: "local rank read off the SRS channel matrix: eigenmodes within this many dB of the strongest carry a layer; TS 38.214 6.1.1.1 leaves the rank to the gNB"},
	{Name: "snr_cqi_floor_db", Owner: OwnerLocal,
		Why: "local SNR-to-CQI curve; 38.214 fixes CQI meaning, not receiver SNR thresholds"},
	{Name: "snr_cqi_slope_num", Owner: OwnerLocal,
		Why: "local SNR-to-CQI curve numerator"},
	{Name: "snr_cqi_slope_den", Owner: OwnerLocal,
		Why: "local SNR-to-CQI curve denominator"},
	{Name: "ul_snr_mcs_backoff", Owner: OwnerLocal,
		Why: "local UL link-adaptation backoff within the configured MCS table"},
	{Name: "ul_crc_promote_min_ok", Owner: OwnerLocal,
		Why: "local evidence threshold before UL MCS promotion"},
	{Name: "ul_crc_promote_max_fail_pct", Owner: OwnerLocal,
		Why: "local UL CRC failure threshold for MCS promotion"},
	{Name: "ul_crc_promote_mcs", Owner: OwnerLocal,
		Why: "local UL promotion point within the 38.214 MCS table"},
	{Name: "pusch_target_snr_db", Owner: OwnerLocal,
		Why: "local PUSCH SINR the TS 38.213 7.1.1 closed loop steers each UE to"},
	{Name: "pusch_tpc_interval_slots", Owner: OwnerLocal,
		Why: "local fewest slots between two PUSCH power commands; 0 = no loop"},
	{Name: "pucch_target_snr_db", Owner: OwnerLocal,
		Why: "local PUCCH SINR the TS 38.213 7.2.1 closed loop steers each UE to"},
	{Name: "pucch_tpc_interval_slots", Owner: OwnerLocal,
		Why: "local fewest slots between two PUCCH power commands; 0 = no loop"},
	{Name: "pusch_tpc_min_ph_level", Owner: OwnerLocal,
		Why: "local TS 38.321 Table 6.1.3.8-1 PH level at or below which a raise is withheld"},
	{Name: "cqi_max_age_slots", Owner: OwnerLocal,
		Why: "local slots a CSI report steers the downlink MCS; 0 = the last report holds"},

	{Name: "cell_pf_ewma_alpha_q16", Owner: OwnerLocal,
		Why: "local cell-rate EWMA policy: the proportional-fair average's step per slot"},
	{Name: "cell_pf_beta_q8", Owner: OwnerLocal,
		Why: "local proportional-fair exponent of the achievable rate"},
	{Name: "sched_candidates_per_slot", Owner: OwnerLocal,
		Why: "local UEs the pass ranks per slot, the best of each slice"},
	{Name: "mu_chan_corr_max_q8", Owner: OwnerLocal,
		Why: "local MU-MIMO grouping: the largest correlation of two sounded channels that share resource blocks"},
	{Name: "cell_pf_rate_probe_prb_divisor", Owner: OwnerLocal,
		Why: "local cell-rate probing policy"},
	{Name: "qos_priority_weight_step", Owner: OwnerLocal,
		Why: "local scheduler QoS weighting curve"},
	{Name: "qos_pdb_urgency_divisor", Owner: OwnerLocal,
		Why: "local scheduler delay-urgency curve"},
	{Name: "qos_gbr_deficit_multiplier", Owner: OwnerLocal,
		Why: "local scheduler GBR-deficit weighting"},
	{Name: "ta_command_min_interval_frames", Owner: OwnerLocal,
		Why: "local timing-advance command repetition policy"},
	{Name: "ta_keepalive_margin_frames", Owner: OwnerLocal,
		Why: "how long before the UE's timeAlignmentTimer runs out a no-change Timing Advance Command restarts it (38.321 5.2)"},

	// Local scheduler/PHY resource selections that are not already owned by
	// the RRC, SIB1, access policy, or resolved-cell geometry. The final
	// projection merges these with those existing owners before crossing C.
	{Name: "sched_policy", Owner: OwnerLocal,
		Why: "local scheduler ranking: qos, pf or rr"},
	{Name: "max_pucchs_per_slot", Owner: OwnerLocal,
		Why: "local PHY capability: PUCCH receptions per uplink slot"},
	{Name: "max_active_ues", Owner: OwnerLocal,
		Why: "local admission: UEs with a transmission in flight at once (simultaneous users), apart from the UEs connected"},
	{Name: "qos_urgency_base", Owner: OwnerLocal,
		Why: "local scheduler urgency ranking scale"},
	{Name: "dl_retx_priority_bonus", Owner: OwnerLocal,
		Why: "local scheduler downlink-retransmission ranking bonus"},
	{Name: "ul_sr_priority_bonus", Owner: OwnerLocal,
		Why: "local scheduler scheduling-request ranking bonus"},
	{Name: "ul_retx_priority_bonus", Owner: OwnerLocal,
		Why: "local scheduler uplink-retransmission ranking bonus"},
	{Name: "msg4_pucch_cce_index", Owner: OwnerLocal,
		Why: "local Msg4 common-PUCCH CCE selection"},
	{Name: "msg4_pucch_resource_indicator", Owner: OwnerLocal,
		Why: "local Msg4 common-PUCCH resource selection"},
	{Name: "msg4_mcs", Owner: OwnerLocal,
		Why: "local contention-resolution MCS selection"},
	{Name: "msg4_tpc", Owner: OwnerLocal,
		Why: "local Msg4 DCI TPC encoding selection"},
	{Name: "msg4_time_domain_assignment", Owner: OwnerLocal,
		Why: "local Msg4 PDSCH time-domain row selection"},
	{Name: "common_pdcch_aggregation_level", Owner: OwnerLocal,
		Why: "local common-search-space aggregation selection"},
	{Name: "common_pdcch_first_cce_index", Owner: OwnerLocal,
		Why: "local common-search-space first-CCE selection"},
	{Name: "common_pdcch_power_control_offset_ss", Owner: OwnerLocal,
		Why: "local common-PDCCH power-offset encoding"},
	{Name: "common_dci_payload_bits", Owner: OwnerLocal,
		Why: "local common-DCI payload layout size"},
	{Name: "sib1_rb_start", Owner: OwnerLocal,
		Why: "local SIB1 PDSCH frequency allocation"},
	{Name: "sib1_min_rb_size", Owner: OwnerLocal,
		Why: "local minimum SIB1 PDSCH allocation"},
	{Name: "sib1_mcs", Owner: OwnerLocal,
		Why: "local SIB1 MCS selection"},
	{Name: "sib1_time_domain_assignment", Owner: OwnerLocal,
		Why: "local SIB1 PDSCH time-domain row selection"},
	{Name: "sib1_pdsch_dmrs_symb_pos", Owner: OwnerLocal,
		Why: "local SIB1 PDSCH DM-RS symbol mask"},
	{Name: "sib1_pdsch_num_dmrs_cdm_groups", Owner: OwnerLocal,
		Why: "local SIB1 PDSCH DM-RS CDM-group count"},
	{Name: "dl_data_rb_start", Owner: OwnerLocal,
		Why: "local shared downlink frequency allocation"},
	{Name: "dl_data_time_domain_assignment", Owner: OwnerLocal,
		Why: "local shared downlink time-domain row selection"},
	{Name: "dl_data_dmrs_symb_pos", Owner: OwnerLocal,
		Why: "local shared downlink DM-RS symbol mask"},
	{Name: "dl_data_tpc", Owner: OwnerLocal,
		Why: "local downlink DCI TPC encoding"},
	{Name: "dl_data_pucch_resource_indicator", Owner: OwnerLocal,
		Why: "local downlink DCI PUCCH resource encoding"},
	{Name: "dl_data_num_dmrs_cdm_groups", Owner: OwnerLocal,
		Why: "local shared downlink DM-RS CDM-group count"},
	{Name: "dl_data_x_overhead", Owner: OwnerLocal,
		Why: "downlink xOverhead N_oh 0/6/12/18, signalled in PDSCH-ServingCellConfig (absent for 0, TS 38.331)"},
	{Name: "rar_rb_start", Owner: OwnerLocal,
		Why: "local RAR frequency-allocation start"},
	{Name: "rar_rb_step", Owner: OwnerLocal,
		Why: "local RAR allocation growth policy"},
	{Name: "rar_max_rb_size", Owner: OwnerLocal,
		Why: "local RAR allocation ceiling"},
	{Name: "rar_mcs", Owner: OwnerLocal,
		Why: "local RAR MCS selection"},
	{Name: "rar_time_domain_assignment", Owner: OwnerLocal,
		Why: "local RAR PDSCH time-domain row selection"},
	{Name: "rar_tb_scaling", Owner: OwnerLocal,
		Why: "local RAR transport-block scaling encoding"},
	{Name: "ul_data_rb_start", Owner: OwnerLocal,
		Why: "local shared uplink frequency-allocation start"},
	{Name: "ul_data_dmrs_symb_pos", Owner: OwnerLocal,
		Why: "local shared uplink DM-RS symbol mask"},
	{Name: "ul_data_num_dmrs_cdm_groups", Owner: OwnerLocal,
		Why: "local shared uplink DM-RS CDM-group count"},
	{Name: "ul_transform_precoding", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon msg3-transformPrecoder in the SCF encoding (0 enabled, signalled in SIB1; 1 disabled, absent): Msg3 and DCI 0_0 PUSCHs (TS 38.214 6.1.3)"},
	{Name: "ul_data_x_overhead", Owner: OwnerLocal,
		Why: "uplink xOverhead N_oh 0/6/12/18, signalled in PUSCH-ServingCellConfig (absent for 0, TS 38.331)"},
	{Name: "msg3_frequency_hopping", Owner: OwnerLocal,
		Why: "local Msg3 frequency-hopping grant encoding"},
	{Name: "msg3_csi_request", Owner: OwnerLocal,
		Why: "local Msg3 CSI-request grant encoding"},
	{Name: "pucch_csi_freq_hop", Owner: OwnerLocal,
		Why: "local CSI PUCCH frequency-hopping selection"},
	{Name: "pucch_csi_second_hop_prb", Owner: OwnerLocal,
		Why: "local CSI PUCCH second-hop PRB when hopping is enabled"},
	{Name: "srs_bandwidth_index", Owner: OwnerLocal,
		Why: "local SRS bandwidth-index selection; must equal the resource's b-SRS (checked by the RRC projection)"},
	{Name: "srs_bandwidth_size", Owner: OwnerLocal,
		Why: "local SRS report bandwidth; must equal m_SRS,B of the configured c-SRS/b-SRS, TS 38.211 Table 6.4.1.4.3-1 (checked by the RRC projection)"},
	{Name: "srs_bandwidth_start", Owner: OwnerLocal,
		Why: "local SRS report bandwidth start; must equal the resource's first RB, TS 38.211 6.4.1.4.3 (checked by the RRC projection)"},
	{Name: "srs_sequence_number", Owner: OwnerLocal,
		Why: "local SRS sequence-number encoding"},
	{Name: "srs_report_type", Owner: OwnerLocal,
		Why: "local PHY SRS report-type encoding"},
	{Name: "srs_report_prg_size", Owner: OwnerLocal,
		Why: "local PHY SRS report PRG size"},

	// F1 DRB-to-MAC mapping is local implementation/deployment policy.
	{Name: "lcid_offset", Owner: OwnerLocal,
		Why: "local mapping from F1 DRB ID to the DU MAC LCID domain"},
	{Name: "default_lcg", Owner: OwnerLocal,
		Why: "explicit local catch-all logical-channel-group policy for 5QIs not matched by a configured range"},
	{Name: "default_priority", Owner: OwnerLocal,
		Why: "explicit local catch-all logical-channel priority policy for 5QIs not matched by a configured range"},
	{Name: "non_gbr_pbr_kbps", Owner: OwnerLocal,
		Why: "local prioritised-bit-rate policy for non-GBR DRBs"},
	{Name: "bucket_size_duration_ms", Owner: OwnerLocal,
		Why: "local logical-channel bucket-duration selection"},
	{Name: "five_qi_rules", Owner: OwnerLocal,
		Why: "local 5QI-range to LCG/priority mapping policy"},

	// Deployed PHY capabilities and local OAM resource/identity policy.
	{Name: "nfapi_phy_supports_srs", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer"},
	{Name: "nfapi_phy_supports_csi_rs", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer"},
	{Name: "nfapi_phy_supports_prs", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer (downlink PRS PDU, SCF 3.4.2.4a)"},
	{Name: "nfapi_phy_supports_pucch", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer"},
	{Name: "nfapi_phy_supports_uci_on_pusch", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer (UCI decoded from a PUSCH, SCF 3.4.3.2 / 3.4.9.1)"},
	{Name: "nfapi_phy_supports_dfts_ofdm", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer (transform-precoded PUSCH, SCF PARAM DFTS_OFDM_SUPPORT)"},
	{Name: "nfapi_phy_pusch_max_ptrs_ports", Owner: OwnerLocal,
		Why: "capability of the configured nFAPI PHY peer (PUSCH PT-RS ports, SCF PARAM pusch-Max-PTRS-Ports 0..2)"},
	{Name: "ul_stats_log_every_pdus", Owner: OwnerLocal,
		Why: "local diagnostic logging cadence; zero explicitly disables periodic summaries"},
	{Name: "oai_stats_log_period_frames", Owner: OwnerLocal,
		Why: "local connected-mode diagnostic logging cadence; zero disables it"},
	{Name: "emit_timing_log_every_errors", Owner: OwnerLocal,
		Why: "local timing-error diagnostic sampling cadence; zero disables it"},
	{Name: "f1ap_dscp", Owner: OwnerLocal,
		Why: "local F1-C IP-layer marking selected by deployment; TS 38.472 clause 6 mandates support but does not assign a DSCP value"},
	{Name: "meas_info_id", Owner: OwnerLocal,
		Why: "local PM measurement-information identity"},
	{Name: "meas_object_ldn", Owner: OwnerLocal,
		Why: "local PM measured-object distinguished name"},
	{Name: "max_frame_bytes", Owner: OwnerLocal,
		Why: "local O1 frame resource bound"},
	{Name: "session_notification_queue_entries", Owner: OwnerLocal,
		Why: "local O1 session back-pressure bound"},
	{Name: "rest_max_header_bytes", Owner: OwnerLocal,
		Why: "local O1 REST header resource bound"},
	{Name: "rest_metrics_node_identity", Owner: OwnerLocal,
		Why: "local O-DU metrics label identity"},

	// ---- Derived: computed, never set ------------------------------
	{Name: "num_prach_fd_occasions", Owner: OwnerDerived, Why: "SCF count derived from RACH-ConfigGeneric msg1-FDM"},
	{Name: "num_root_sequences", Owner: OwnerDerived, Why: "38.211 N_CS table and the configured 64-preamble profile"},
	{Name: "tdd_period", Owner: OwnerDerived, Why: "SCF combined-period enum derived from configured 38.331 pattern1 and optional pattern2"},
	{Name: "slots_per_period", Owner: OwnerDerived, Why: "configured TDD period divided by the slot duration at scs_common"},
	{Name: "slot_dir", Owner: OwnerDerived, Why: "per-slot directions derived from configured 38.331 TDD slot/symbol counts"},
	{Name: "ssb_mask", Owner: OwnerDerived, Why: "SCF two-word MSB-first mask projected from the configured SIB1 beam bitmap"},
	{Name: "coreset0_bwp_start", Owner: OwnerDerived, Why: "38.213 clause 13 offset applied to configured offsetToPointA"},
	{Name: "coreset0_bwp_size", Owner: OwnerDerived, Why: "38.213 clause 13 width selected by CORESET#0 index and SCS pair"},
	{Name: "valid", Owner: OwnerDerived, Why: "runtime lifecycle flag set only after C trust-boundary validation"},
	{Name: "msg3_slot_offset", Owner: OwnerDerived,
		Why: "K2 from the broadcast PUSCH TDRA plus the numerology delta"},
	{Name: "prach_occasions", Owner: OwnerDerived,
		Why: "38.211 Table 6.3.3.2-3, from prach_config_index"},
	{Name: "prach_num_cs", Owner: OwnerDerived,
		Why: "38.211 Table 6.3.3.1-7, from zeroCorrelationZoneConfig"},
	{Name: "bit_length", Owner: OwnerDerived,
		Why: "the BIT STRING length is fixed by the ASN.1 definition"},
	{Name: "pucch_resource_set_id", Owner: OwnerDerived,
		Why: "38.213 9.2.1 defines resource sets 0 and 1; the ids ARE the sets"},
	{Name: "nrof_reported_rs", Owner: OwnerDerived,
		Why: "only present with groupBasedBeamReporting disabled, where 38.331 fixes it at n1"},
	{Name: "pdsch_time_domain_allocations", Owner: OwnerDerived,
		Why: "rows are configured; the field names inside a row are structural"},
	{Name: "cell_group_id", Owner: OwnerDerived,
		Why: "the master cell group is 0 by definition (38.331)"},
	{Name: "min_k1", Owner: OwnerDerived,
		Why: "38.214 Table 5.3-1, bounded by the peer's capability"},
}

// OwnerOf returns who owns a parameter, and whether it is classified.
func OwnerOf(name string) (Owner, bool) {
	for _, p := range Registry {
		if p.Name == name {
			return p.Owner, true
		}
	}
	return OwnerLocal, false
}

// SMOParams lists the parameters an SMO is authoritative for.
func SMOParams() []Param { return cfgowner.Filter(Registry, OwnerSMO) }

// LocalParams returns the parameters the local file owns.
func LocalParams() []Param { return cfgowner.Filter(Registry, OwnerLocal) }

// DerivedParams returns the parameters nothing may set.
func DerivedParams() []Param { return cfgowner.Filter(Registry, OwnerDerived) }
