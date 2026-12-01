// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

import "github.com/mmt/mmt-studio-gnb/internal/cfgowner"

const localProcessPolicyWhy = "local deployment policy; checked-in O-RAN/3GPP NRM exposes no matching attribute"

// Who owns each CU parameter.
//
// The DU has had this since its O1 surface and its YAML runtime were
// found to be two configuration systems that never met. The CU has the
// same two systems and had no answer at all: nothing here said whether
// a value came from the SMO, from the local file, or from a built-in,
// so the answer was whichever path someone wired last.
//
// The rules and their checks live in internal/cfgowner, shared with the
// DU. Only the registry is here, because a registry is a statement
// about one node's parameters.
//
// Classification is against the NRM the repository actually holds --
// codecs/gen/o1/o1-data-models, generated from the O1 YANG. That model
// carries GNBCUCPFunction with GNBId, GNBIdLength, GNBCUName and
// PLMNId, and GNBCUUPFunction with GNBCUUPId, GNBId, GNBIdLength and
// PLMNInfoList. It carries NO EP_ endpoint objects, so every transport
// address below is local: an operator cannot reach one through O1, and
// saying otherwise would be a promise the model cannot keep.

// Owner values, re-exported so callers need not import cfgowner to read
// the registry.
const (
	OwnerSMO     = cfgowner.SMO
	OwnerLocal   = cfgowner.Local
	OwnerDerived = cfgowner.Derived
)

// Param is the shared record; aliased so this package reads as its own.
type Param = cfgowner.Param

// Registry is the single answer to "who owns this CU parameter".
//
// Anything absent from this list is unclassified, which is itself a
// finding -- see the tests.
var Registry = []Param{
	// ---- SMO: modelled in the NRM, configured through O1 ------------
	// GlobalGNBID carries all three of these in one string, so it is
	// listed as the parts the NRM models rather than as itself: an O1
	// write reaches GNBId, not "global_gnb_id".
	{Name: "gnb_id", NRMAttr: "GNBId", Owner: OwnerSMO},
	{Name: "gnb_id_length", NRMAttr: "GNBIdLength", Owner: OwnerSMO},
	{Name: "plmn", NRMAttr: "PLMNId", Owner: OwnerSMO},
	{Name: "cu_name", NRMAttr: "GNBCUName", Owner: OwnerSMO},
	{Name: "cu_up_id", NRMAttr: "GNBCUUPId", Owner: OwnerSMO},

	// ---- Local: the NRM does not model these ------------------------
	// The checked-in _3gpp-nr-nrm-ep.yang defines EP_NgC, EP_F1C, EP_E1,
	// EP_XnC, EP_F1U and EP_NgU managed-object subtrees. The generated
	// runtime model in this component exposes none of those subtrees, so
	// there is no O1 target for these values yet. If those objects are
	// generated, ownership moves to SMO.
	{Name: "ngap_bind_addr", Owner: OwnerLocal,
		Why: "checked-in _3gpp-nr-nrm-ep.yang defines EP_NgC; generated runtime NRM has no EP_NgC O1 target"},
	{Name: "ngap_amf_addr", Owner: OwnerLocal,
		Why: "peer address; the NRM models the AMF as a separate MO, not as CU configuration"},
	{Name: "f1ap_bind_addr", Owner: OwnerLocal,
		Why: "checked-in _3gpp-nr-nrm-ep.yang defines EP_F1C; generated runtime NRM has no EP_F1C O1 target"},
	{Name: "e1ap_bind_addr", Owner: OwnerLocal,
		Why: "checked-in _3gpp-nr-nrm-ep.yang defines EP_E1; generated runtime NRM has no EP_E1 O1 target"},
	{Name: "xnap_bind_addr", Owner: OwnerLocal,
		Why: "checked-in _3gpp-nr-nrm-ep.yang defines EP_XnC; generated runtime NRM has no EP_XnC O1 target"},
	{Name: "e2ap_ric_addr", Owner: OwnerLocal,
		Why: "O-RAN E2 endpoint; outside the 3GPP NRM entirely"},
	{Name: "e2_kpm_indication_period", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_streams", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_receive_fragment_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_max_message_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_receive_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_send_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_dial_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_reconnect_min", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_reconnect_max", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_reconnect_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_reconnect_jitter_min_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e2ap_sctp_reconnect_reset_after", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1u_bind_addr", Owner: OwnerLocal,
		Why: "checked-in _3gpp-nr-nrm-ep.yang defines EP_F1U; generated runtime NRM has no EP_F1U O1 target"},
	{Name: "n3_bind_addr", Owner: OwnerLocal,
		Why: "checked-in _3gpp-nr-nrm-ep.yang defines EP_NgU; generated runtime NRM has no EP_NgU O1 target"},
	{Name: "n3_peer_port", Owner: OwnerLocal,
		Why: "TS 29.281 defines GTP-U transport but the UPF address and TEID are negotiated per PDU session over NGAP/E1"},

	// GTP-U path management. TS 29.281 7.2 defines Echo/Recovery but
	// fixes no cadence, so how often we probe and how many misses end a
	// path are ours.
	{Name: "gtpu_keepalive_enabled", Owner: OwnerLocal,
		Why: "TS 29.281 7.2 defines Echo but does not require this deployment to enable periodic probing"},
	{Name: "gtpu_keepalive_poll_ms", Owner: OwnerLocal,
		Why: "TS 29.281 7.2 governs Echo messages, not the local worker wake cadence that emits no message"},
	{Name: "gtpu_keepalive_echo_period_ms", Owner: OwnerLocal,
		Why: "deployment selects the cadence subject to TS 29.281 7.2.1's 60-second floor"},
	{Name: "gtpu_keepalive_miss_threshold", Owner: OwnerLocal,
		Why: "TS 29.281 7.2 does not select when to declare a path down"},
	{Name: "gtpu_keepalive_max_peers", Owner: OwnerLocal,
		Why: "local supervised-path storage capacity; TS 29.281 does not select an implementation peer count"},

	// Management plane. O-RAN O1 defines the interface; where this
	// process listens for it is deployment, not model.
	{Name: "netconf_bind_addr", Owner: OwnerLocal,
		Why: "where the O1 server listens is deployment, not an NRM attribute"},
	{Name: "netconf_store_path", Owner: OwnerLocal,
		Why: "local filesystem path; nothing in 3GPP models it"},
	{Name: "ves_collector_url", Owner: OwnerLocal,
		Why: "VES collector endpoint; O-RAN O1 leaves the address to deployment"},
	{Name: "rest_bind_addr", Owner: OwnerLocal,
		Why: "local operations interface, outside 3GPP and O-RAN alike"},
	{Name: "log_level", Owner: OwnerLocal,
		Why: "the checked-in NRM YANG has no process log-level leaf"},

	// Process/OAM runtime policy. These values do not come from a
	// protocol procedure and the checked-in NRM has no matching leaf.
	{Name: "log_file", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "log_ring_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "log_file_max_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "log_file_max_backups", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "oam_node_name", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "oam_vendor_name", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "netconf_enable", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "netconf_host_key_path", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "netconf_users_file", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "netconf_accept_retry_delay", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "netconf_notification_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rest_enable", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rest_read_header_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rest_read_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rest_write_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rest_idle_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rest_shutdown_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_enable", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_bind_addr", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_read_header_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_read_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_write_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_idle_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_shutdown_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_log_default_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "dash_log_max_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "pm_enable", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "pm_output_dir", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "pm_granularity_sec", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_enable", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_bearer_token", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_http_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_alarm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_measurement_event_type", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_slice_measurement_event_type", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ves_publish_period_sec", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_cmd_ring_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_event_ring_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_dl_in_ring_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_ul_out_ring_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_f1u_rx_ring_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_n3_rx_ring_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_ring_slot_bytes", Owner: OwnerLocal,
		Why: "local process allocation; the checked-in 3GPP NRM has no in-process ring storage attribute"},
	{Name: "cu_up_max_user_plane_sdu_bytes", Owner: OwnerLocal,
		Why: "TS 38.323 6.3.3 defines the PDCP Data field as variable length; clause 4.3.1 caps a supported PDCP SDU at 9000 bytes, and deployment chooses the lower process ceiling"},
	{Name: "cu_up_teid_table_entries", Owner: OwnerLocal,
		Why: "local concurrent GTP-U tunnel capacity; TS 29.281 defines TEID semantics, not process table sizing"},
	{Name: "cu_up_teid_allocation_attempts", Owner: OwnerLocal,
		Why: "local collision retry budget for TEID allocation; TS 29.281 does not select an implementation retry count"},
	{Name: "cu_up_pdcp_tx_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_pdcp_rx_slots", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_pdcp_control_bitmap_bytes", Owner: OwnerLocal,
		Why: "local storage for variable-length PDCP status and SN-gap bitmaps; TS 38.323 defines their encoding, not a process allocation"},
	{Name: "cu_up_pdcp_codec_scratch_overhead_bytes", Owner: OwnerLocal,
		Why: "local scratch headroom for configured PDCP header-compression and UDC codecs; TS 38.323 selects procedures but not process workspace allocation"},
	{Name: "cu_up_l2_delivery_batch", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_l2_idle_nanoseconds", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_gtpu_datagram_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "cu_up_sdap_max_drbs_per_session", Owner: OwnerLocal,
		Why: "local SDAP entity storage capacity; TS 37.324 does not select a process array size"},
	{Name: "cu_up_pdcp_max_entities_per_ue", Owner: OwnerLocal,
		Why: "local PDCP registry capacity; TS 38.323 does not select a process table size"},
	{Name: "cu_up_sdap_max_sessions_per_ue", Owner: OwnerLocal,
		Why: "local SDAP registry capacity; TS 37.324 does not select a process table size"},
	{Name: "ngap_sctp_receive_fragment_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_max_message_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_receive_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_send_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_dial_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_reconnect_min", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_reconnect_max", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_receive_fragment_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_max_message_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_receive_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_send_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_dial_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_reconnect_min", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_reconnect_max", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_sctp_receive_fragment_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_sctp_max_message_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_sctp_receive_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_sctp_send_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_sctp_max_associations", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_reconnect_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_reconnect_jitter_min_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_reconnect_reset_after", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_receive_fragment_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_max_message_bytes", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_receive_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_send_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_max_associations", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_dial_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_reconnect_min", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_reconnect_max", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_reconnect_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_reconnect_jitter_min_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_reconnect_reset_after", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_reconnect_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_reconnect_jitter_min_factor", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_reconnect_reset_after", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rrc_t300_guard", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rrc_t301_guard", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rrc_t304_guard", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rrc_t319_guard", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "rrc_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "up_integrity_protection", Owner: OwnerLocal, Why: "local TS 38.413 v19.3.0 clause 9.3.4.1 makes NGAP Security Indication optional; the CU-CP operator policy is therefore explicit local configuration and is conveyed on E1"},
	{Name: "up_confidentiality_protection", Owner: OwnerLocal, Why: "local TS 38.413 v19.3.0 clause 9.3.4.1 makes NGAP Security Indication optional; the CU-CP operator policy is therefore explicit local configuration and is conveyed on E1"},
	{Name: "rlc_mode", Owner: OwnerLocal, Why: "TS 38.331 RLC-Config: the mode of a DRB's RLC entity is configured per bearer; the standardized 5QI characteristics of TS 23.501 table 5.7.4-1 do not select it"},
	{Name: "pdcp_duplication", Owner: OwnerLocal, Why: "TS 38.331 PDCP-Config moreThanOneRLC: duplication is configured per bearer; the standardized 5QI characteristics of TS 23.501 table 5.7.4-1 do not authorize it"},
	{Name: "reject_unknown_slices", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "slice_budgets", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_sctp_streams", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_non_ue_stream_id", Owner: OwnerLocal, Why: "explicit stream binding required by local TS 38.412 v19.0.0 clause 7"},
	{Name: "ngap_paging_drx", Owner: OwnerLocal, Why: "explicit NG Setup value encoded per local TS 38.413 v19.3.0 clauses 9.2.6.1 and 9.3.1.90"},
	{Name: "ngap_setup_response_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_initial_context_setup_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_context_release_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_context_modification_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "ngap_ue_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_sctp_streams", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_setup_response_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_handover_preparation_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_handover_execution_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_handover_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "xnap_up_transport_addr", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_sctp_streams", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_dscp", Owner: OwnerLocal,
		Why: "local F1-C IP-layer marking selected by deployment; TS 38.472 clause 6 mandates support but does not assign a DSCP value"},
	{Name: "f1ap_rrc_version_enhanced", Owner: OwnerLocal,
		Why: "local advertised x.y.z RRC version; TS 38.473 clause 9.3.1.70 defines the mandatory three-octet encoding but not this build's version"},
	{Name: "f1ap_ue_setup_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_ue_release_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_ue_modification_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "f1ap_ue_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_sctp_streams", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_setup_response_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_bearer_setup_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_bearer_modification_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_bearer_release_timeout", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_bearer_fsm_queue_entries", Owner: OwnerLocal, Why: localProcessPolicyWhy},
	{Name: "e1ap_cn_support", Owner: OwnerLocal, Why: localProcessPolicyWhy},

	// PDCP and SDAP behaviour the CU signals to the UE. TS 38.331
	// carries these in PDCP-Config and SDAP-Config, which the NRM does
	// not surface as cell attributes -- the same position the DU's RLC
	// and RACH timers are in.
	{Name: "pdcp_t_reordering", Owner: OwnerLocal,
		Why: "PDCP-Config (38.331); not an NRM attribute"},
	{Name: "pdcp_discard_timer", Owner: OwnerLocal,
		Why: "PDCP-Config (38.331); not an NRM attribute"},
	{Name: "pdcp_sn_size_ul", Owner: OwnerLocal,
		Why: "PDCP-Config (38.331); not an NRM attribute"},
	{Name: "pdcp_sn_size_dl", Owner: OwnerLocal,
		Why: "PDCP-Config (38.331); not an NRM attribute"},
	{Name: "sdap_default_drb", Owner: OwnerLocal,
		Why: "SDAP-Config (38.331); not an NRM attribute"},
	{Name: "sdap_header_dl", Owner: OwnerLocal,
		Why: "TS 38.331 sdap-HeaderDL ENUMERATED {present, absent}; which one a DRB uses is configuration"},
	{Name: "sdap_header_ul", Owner: OwnerLocal,
		Why: "TS 38.331 sdap-HeaderUL ENUMERATED {present, absent}; which one a DRB uses is configuration"},
	{Name: "report_amount", Owner: OwnerLocal,
		Why: "TS 38.331 reportAmount ENUMERATED {r1..infinity}; how many reports per trigger is operator policy"},

	// Security. TS 33.501 defines the algorithms; which of them this
	// deployment prefers is an operator decision the NRM does not model.
	{Name: "ciphering_algorithm_priority", Owner: OwnerLocal,
		Why: "TS 33.501 defines NEA0..NEA3; the preference order is operator policy"},
	{Name: "integrity_algorithm_priority", Owner: OwnerLocal,
		Why: "TS 33.501 defines NIA0..NIA3; the preference order is operator policy"},

	// ---- Derived: computed, never set ------------------------------
	{Name: "gnb_cu_ue_f1ap_id", Owner: OwnerDerived,
		Why: "allocated per UE when the F1 UE-associated connection opens"},
	{Name: "gnb_cu_cp_ue_e1ap_id", Owner: OwnerDerived,
		Why: "allocated per UE when the E1 bearer context is created"},
	{Name: "pdcp_count", Owner: OwnerDerived,
		Why: "TS 38.323 7.1 state variables; HFN and SN advance with traffic"},
	{Name: "drb_id", Owner: OwnerDerived,
		Why: "assigned per bearer at establishment, not configured"},
	{Name: "quantity_config_index", Owner: OwnerDerived,
		Why: "index into the QuantityConfig list the MeasConfig builder emits; the two move together"},
}

// SMOParams returns the parameters an O1 write must be able to reach.
func SMOParams() []Param { return cfgowner.Filter(Registry, OwnerSMO) }

// LocalParams returns the parameters the local file owns.
func LocalParams() []Param { return cfgowner.Filter(Registry, OwnerLocal) }

// DerivedParams returns the parameters nothing may set.
func DerivedParams() []Param { return cfgowner.Filter(Registry, OwnerDerived) }
