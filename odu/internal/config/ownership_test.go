// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package config

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/cfgowner"
)

// The registry must not contradict itself. The rules are in
// internal/cfgowner because the CU needs the same ones; asserting them
// here is what ties this node's registry to them.
func TestRegistryIsCoherent(t *testing.T) {
	for _, bad := range cfgowner.Validate(Registry) {
		t.Error(bad)
	}
}

func TestTwoConsumerParamsAreClassified(t *testing.T) {
	// Each of these is signalled to the UE AND configured into the PHY
	// or the scheduler. An unclassified one has no defined owner, which
	// is how two copies come to exist.
	for _, name := range []string{
		"prach_config_index",
		"prach_root_sequence_index",
		"prach_zero_corr_conf",
		"pucch_resource_common",
		"pucch_hopping_id",
		"tdd_period",
		"scs_common",
		"pci",
		// signalled to the UE in RRCSetup AND configured into the
		// scheduler's LCP (qos_config_srbs)
		"lcp_priority",
		"lcp_prioritised_bit_rate",
		"lcp_bucket_size_duration",
		"sr_trans_max",
		"ssb_period",
		"pucch_group_hopping",
		"sr_nrof_symbols",
		"csi_nrof_symbols",
		"csi_rs_starting_rb",
		"searchspace_al4_candidates",
	} {
		if _, ok := OwnerOf(name); !ok {
			t.Errorf("%s reaches both the UE and the PHY but has no declared "+
				"owner", name)
		}
	}
}

func TestEveryGNBCellMemberHasTruthfulOwnership(t *testing.T) {
	tests := []struct {
		member string
		param  string
		owner  Owner
	}{
		{"phys_cell_id", "pci", OwnerSMO},
		{"scs_common", "scs_common", OwnerSMO},
		{"frame_duplex_type", "frame_duplex_type", OwnerLocal},
		{"channel_raster_khz", "channel_raster_khz", OwnerLocal},
		{"dl_bandwidth_mhz", "dl_bandwidth_mhz", OwnerSMO},
		{"ul_bandwidth_mhz", "ul_bandwidth_mhz", OwnerSMO},
		{"dl_frequency_khz", "dl_frequency_khz", OwnerLocal},
		{"ul_frequency_khz", "ul_frequency_khz", OwnerLocal},
		{"dl_grid_size", "dl_grid_size", OwnerDerived},
		{"ul_grid_size", "ul_grid_size", OwnerDerived},
		{"num_tx_ant", "num_tx_ant", OwnerLocal},
		{"num_rx_ant", "num_rx_ant", OwnerLocal},
		{"ssb_offset_point_a", "ssb_offset_point_a", OwnerLocal},
		{"ssb_subcarrier_offset", "ssb_subcarrier_offset", OwnerLocal},
		{"ssb_period", "ssb_period", OwnerSMO},
		{"beta_pss", "beta_pss", OwnerLocal},
		{"ss_pbch_power", "ss_pbch_power", OwnerLocal},
		{"ssb_mask", "ssb_mask", OwnerDerived},
		{"prach_sequence_length", "prach_sequence_length", OwnerLocal},
		{"prach_sub_c_spacing", "prach_subcarrier_spacing", OwnerLocal},
		{"restricted_set_config", "restricted_set_config", OwnerLocal},
		{"num_prach_fd_occasions", "num_prach_fd_occasions", OwnerDerived},
		{"prach_config_index", "prach_config_index", OwnerLocal},
		{"prach_root_sequence_index", "prach_root_sequence_index", OwnerLocal},
		{"num_root_sequences", "num_root_sequences", OwnerDerived},
		{"prach_zero_corr_conf", "prach_zero_corr_conf", OwnerLocal},
		{"ssb_per_rach", "ssb_per_rach", OwnerLocal},
		{"prach_k1", "prach_k1", OwnerLocal},
		{"tdd_period", "tdd_period", OwnerDerived},
		{"slots_per_period", "slots_per_period", OwnerDerived},
		{"slot_dir", "slot_dir", OwnerDerived},
		{"pucch_hopping_id", "pucch_hopping_id", OwnerLocal},
		{"coreset0_bwp_start", "coreset0_bwp_start", OwnerDerived},
		{"coreset0_bwp_size", "coreset0_bwp_size", OwnerDerived},
		{"coreset0_index", "coreset0_index", OwnerLocal},
		{"ssb_scs_khz", "ssb_scs_khz", OwnerSMO},
		{"valid", "valid", OwnerDerived},
	}
	for _, tt := range tests {
		if got, ok := OwnerOf(tt.param); !ok || got != tt.owner {
			t.Errorf("%s (%s): OwnerOf = %v, %v; want %v, true", tt.member, tt.param, got, ok, tt.owner)
		}
	}
}
