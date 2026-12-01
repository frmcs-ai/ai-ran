// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

import (
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/cfgowner"
)

// The registry must not contradict itself: an SMO-owned parameter that
// names no NRM attribute is unreachable by any O1 write, a local one
// that names an attribute is claiming 3GPP does not model something it
// does, and a derived one that is settable is the exact failure this
// arrangement exists to prevent.
//
// The rules are in internal/cfgowner because the DU needs the same
// ones; only the registry is this node's.
func TestRegistryIsCoherent(t *testing.T) {
	for _, bad := range cfgowner.Validate(Registry) {
		t.Error(bad)
	}
}

// Every SMO-owned attribute must exist in the NRM this repository
// actually generated. Naming an attribute that is not in the model is
// the same false promise as naming none: the O1 write still lands
// nowhere, it just looks classified.
//
// The names below are read from
// codecs/gen/o1/o1-data-models/o1_nrm.gen.go -- GNBCUCPFunction and
// GNBCUUPFunction attributes. Kept as a literal rather than parsed so
// this test states what it depends on; if the generated model changes,
// this list is what has to be re-read.
func TestSMOAttributesExistInTheGeneratedNRM(t *testing.T) {
	inModel := map[string]bool{
		// GNBCUCPFunction
		"GNBId": true, "GNBIdLength": true, "GNBCUName": true,
		"PLMNId": true, "UserLabel": true, "PriorityLabel": true,
		// GNBCUUPFunction
		"GNBCUUPId": true, "PLMNInfoList": true,
	}
	for _, p := range SMOParams() {
		if !inModel[p.NRMAttr] {
			t.Errorf("%s names NRM attribute %q, which is not in the "+
				"generated model -- an O1 write would land nowhere",
				p.Name, p.NRMAttr)
		}
	}
}

// A local parameter's reason must name the standard that leaves the
// value to us. "not modelled" on its own is an assertion; naming the
// clause or the managed object is a claim the next reader can check.
func TestLocalReasonsCiteSomething(t *testing.T) {
	for _, p := range LocalParams() {
		w := p.Why
		if !strings.Contains(w, "TS ") && !strings.Contains(w, "NRM") &&
			!strings.Contains(w, "O-RAN") && !strings.Contains(w, "3GPP") {
			t.Errorf("%s is local because %q, which names no standard -- "+
				"say which one leaves it to us", p.Name, w)
		}
	}
}

// The transport endpoints are classified local on the strength of the
// generated model containing no EP_ objects. If that ever stops being
// true the classification is wrong, so assert the reason rather than
// trusting a comment to stay accurate.
func TestEndpointsAreLocalBecauseNoEPObjectsExist(t *testing.T) {
	for _, p := range LocalParams() {
		if !strings.HasSuffix(p.Name, "_addr") &&
			!strings.HasSuffix(p.Name, "_url") {
			continue
		}
		if p.NRMAttr != "" {
			t.Errorf("%s is an endpoint naming an NRM attribute; if EP_ "+
				"objects are now generated it belongs to the SMO", p.Name)
		}
	}
}

func TestRuntimePolicyKeysAreClassifiedLocal(t *testing.T) {
	want := []string{
		"log_file", "log_ring_entries", "log_file_max_bytes", "log_file_max_backups",
		"oam_node_name", "oam_vendor_name", "netconf_enable", "netconf_host_key_path",
		"netconf_users_file", "netconf_accept_retry_delay", "netconf_notification_queue_entries",
		"rest_enable", "rest_read_header_timeout", "rest_read_timeout", "rest_write_timeout",
		"rest_idle_timeout", "rest_shutdown_timeout", "dash_enable", "dash_bind_addr",
		"dash_read_header_timeout", "dash_read_timeout", "dash_write_timeout", "dash_idle_timeout",
		"dash_shutdown_timeout", "dash_log_default_entries", "dash_log_max_entries",
		"pm_enable", "pm_output_dir", "pm_granularity_sec", "ves_enable", "ves_bearer_token",
		"ves_http_timeout", "ves_alarm_queue_entries", "ves_measurement_event_type",
		"ves_slice_measurement_event_type", "ves_publish_period_sec",
		"cu_up_cmd_ring_slots", "cu_up_event_ring_slots", "cu_up_dl_in_ring_slots",
		"cu_up_ul_out_ring_slots", "cu_up_f1u_rx_ring_slots", "cu_up_n3_rx_ring_slots",
		"cu_up_ring_slot_bytes", "cu_up_max_user_plane_sdu_bytes",
		"cu_up_teid_table_entries", "cu_up_teid_allocation_attempts",
		"cu_up_pdcp_tx_slots", "cu_up_pdcp_rx_slots", "cu_up_pdcp_control_bitmap_bytes",
		"cu_up_pdcp_codec_scratch_overhead_bytes", "cu_up_l2_delivery_batch",
		"cu_up_l2_idle_nanoseconds", "cu_up_gtpu_datagram_bytes", "cu_up_sdap_max_drbs_per_session",
		"cu_up_pdcp_max_entities_per_ue", "cu_up_sdap_max_sessions_per_ue",
		"rrc_t300_guard", "rrc_t301_guard", "rrc_t304_guard", "rrc_t319_guard",
		"rrc_fsm_queue_entries", "ciphering_algorithm_priority",
		"integrity_algorithm_priority", "reject_unknown_slices", "slice_budgets",
		"e2_kpm_indication_period",
		"e2ap_sctp_streams",
		"ngap_sctp_receive_fragment_bytes",
		"ngap_sctp_max_message_bytes",
		"ngap_sctp_receive_queue_entries",
		"xnap_sctp_receive_fragment_bytes",
		"xnap_sctp_max_message_bytes",
		"xnap_sctp_receive_queue_entries",
		"f1ap_sctp_receive_fragment_bytes",
		"f1ap_sctp_max_message_bytes",
		"e1ap_sctp_receive_fragment_bytes",
		"e1ap_sctp_max_message_bytes",
		"e1ap_sctp_receive_queue_entries",
		"e1ap_sctp_send_queue_entries",
		"e1ap_sctp_dial_timeout",
		"e1ap_sctp_reconnect_min",
		"e1ap_sctp_reconnect_max",
		"e1ap_sctp_reconnect_factor",
		"e1ap_sctp_reconnect_reset_after",
		"f1ap_sctp_receive_queue_entries",
		"f1ap_sctp_send_queue_entries",
		"f1ap_sctp_max_associations",
		"e1ap_sctp_max_associations",
		"xnap_sctp_send_queue_entries",
		"xnap_sctp_dial_timeout",
		"xnap_sctp_reconnect_min",
		"xnap_sctp_reconnect_max",
		"xnap_sctp_reconnect_factor",
		"xnap_sctp_reconnect_reset_after",
		"ngap_sctp_send_queue_entries",
		"ngap_sctp_dial_timeout",
		"ngap_sctp_reconnect_min",
		"ngap_sctp_reconnect_max",
		"ngap_sctp_reconnect_factor",
		"ngap_sctp_reconnect_reset_after",
		"e2ap_sctp_receive_fragment_bytes",
		"e2ap_sctp_max_message_bytes",
		"e2ap_sctp_receive_queue_entries",
		"e2ap_sctp_send_queue_entries",
		"e2ap_sctp_dial_timeout",
		"e2ap_sctp_reconnect_min",
		"e2ap_sctp_reconnect_max",
		"e2ap_sctp_reconnect_factor",
		"e2ap_sctp_reconnect_reset_after",
		"ngap_sctp_streams", "ngap_setup_response_timeout", "ngap_fsm_queue_entries",
		"ngap_initial_context_setup_timeout", "ngap_context_release_timeout",
		"ngap_context_modification_timeout", "ngap_ue_fsm_queue_entries",
		"xnap_sctp_streams", "xnap_setup_response_timeout", "xnap_fsm_queue_entries",
		"xnap_handover_preparation_timeout", "xnap_handover_execution_timeout",
		"xnap_handover_fsm_queue_entries", "xnap_up_transport_addr",
		"f1ap_sctp_streams", "f1ap_dscp", "f1ap_rrc_version_enhanced", "f1ap_ue_setup_timeout", "f1ap_ue_release_timeout",
		"f1ap_ue_modification_timeout", "f1ap_ue_fsm_queue_entries",
		"e1ap_sctp_streams", "e1ap_setup_response_timeout", "e1ap_fsm_queue_entries",
		"e1ap_bearer_setup_timeout", "e1ap_bearer_modification_timeout",
		"e1ap_bearer_release_timeout", "e1ap_bearer_fsm_queue_entries", "e1ap_cn_support",
	}
	got := make(map[string]cfgowner.Owner, len(Registry))
	for _, p := range Registry {
		got[p.Name] = p.Owner
	}
	for _, name := range want {
		if got[name] != OwnerLocal {
			t.Errorf("%s owner = %v, want %v", name, got[name], OwnerLocal)
		}
	}
}
