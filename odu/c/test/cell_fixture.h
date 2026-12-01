/* Test-only cell matching the captured OAI P7 vectors. Production code must
 * never use this profile: active cells come from SMO/local configuration. */
#ifndef GNB_TEST_CELL_FIXTURE_H
#define GNB_TEST_CELL_FIXTURE_H

#include "gnb_cell.h"
#include "sched/gnb_radio_cfg.h"
#include "up_api.h"
#include "common/gnb_capacity.h"

/* The unit tests choose their ring depths explicitly. Production values
 * always arrive through SMO/local YAML and bridge.Config. */
static inline gnb_up_config_t test_loopback_up_config(void)
{
    gnb_up_config_t cfg = {
        .max_ues = GNB_MAX_UES,
        .harq_processes = 16u,        /* the reference cell's nrofHARQ-ProcessesForPDSCH n16 */
        .ra_load_window_ms = 200u,
        .cmd_ring_slots = 64u,
        .event_ring_slots = 64u,
        .nfapi_phy_id = 1u,
        .nfapi_timing_window = 8u,
        .nfapi_slot_advance = 6u,
        .nfapi_internal_mu = 1u,
        .nfapi_internal_ul_k2_min = 6u,
        .nfapi_phy_supports_srs = 1u,
        .nfapi_phy_supports_csi_rs = 1u,
        .nfapi_phy_supports_pucch = 1u,
        .oai_stats_log_period_frames = 200u,
        .emit_timing_log_every_errors = 64u,
        .nfapi_internal_pending_entries = 64u,
        /* Test stimuli only. Production receives these from YAML. */
        .f1u_rx_ring_slots = 256u,
        .l2_max_catchup_slots = 4u,
        .worker_idle_sleep_us = 100u,
        .shutdown_drain_timeout_ms = 50u,
        .shutdown_drain_poll_us = 1000u,
        .f1u_ddds_period_ms = 32u,
        .f1u_desired_buffer_bytes = 256u * 1024u,
    };
    return cfg;
}

static inline int test_reference_cell(struct gnb_cell_params *c)
{
    gnb_cell_params_reset(c);
    c->phys_cell_id = 0;
    c->scs_common = 1;
    c->frame_duplex_type = 1;
    c->dl_bandwidth_mhz = 40;
    c->ul_bandwidth_mhz = 40;
    c->dl_frequency_khz = 3600120;
    c->ul_frequency_khz = 3600120;
    c->dl_grid_size = 106;
    c->ul_grid_size = 106;
    c->num_tx_ant = 1;
    c->num_rx_ant = 1;
    c->ssb_offset_point_a = 86;
    c->ssb_subcarrier_offset = 0;
    c->ssb_period = 2;
    c->n_ta_offset = 25600;
    c->beta_pss = 0;
    c->ss_pbch_power = -25;
    c->ssb_mask[0] = 0x80000000u;
    c->ssb_mask[1] = 0u;
    c->prach_sequence_length = 1;
    c->prach_sub_c_spacing = 1;
    c->restricted_set_config = 0;
    c->num_prach_fd_occasions = 1;
    c->prach_config_index = 98;
    c->prach_root_sequence_index = 1;
    c->num_root_sequences = 16;
    c->prach_zero_corr_conf = 13;
    c->ssb_per_rach = 3;
    c->prach_k1 = 0;
    c->tdd_period = 6;
    c->slots_per_period = 10;
    for (unsigned s = 0; s < 7u; s++) c->slot_dir[s] = GNB_SLOT_DL;
    c->slot_dir[7] = GNB_SLOT_FLEXIBLE;
    c->slot_dir[8] = GNB_SLOT_UL;
    c->slot_dir[9] = GNB_SLOT_UL;
    c->pucch_hopping_id = 40;
    c->coreset0_bwp_start = 27;
    c->coreset0_bwp_size = 0; /* validator derives 48 from index 12 */
    c->coreset0_index = 12;
    c->ssb_scs_khz = 30;
    return gnb_cell_params_validate_and_derive(c);
}

static inline struct gnb_radio_cfg test_reference_radio_config(void)
{
    return (struct gnb_radio_cfg){
        .pucch_ded_prb = 8u,
        .pucch_ded_sym = 13u,
        .pucch_ded_format = 0u,
        .pucch_csi_format = 2u,
        .sfi_period_slots = 0u,
        .ptrs_ul_max_ports = 1u,
        .ptrs_ul_tp_configured = 0u,
        .pucch_csi_occ_len = 0u,
        .pucch_ded_num_symbols = 1u,
        .pucch_csi_prb = 20u,
        .pucch_csi_nrof_prb = 3u,
        .pucch_csi_resources = 2u, .pucch_csi_prb_stride = 4u,   /* PRBs 20-22 and 24-26: clear of the format-0 PRB 8
                                                                    * and of the common set's edge blocks (TS 38.213 9.2.1) */
        .pucch_max_code_rate = 1u,    /* zeroDot15 */
        .csi_rs_offset_slots = 5u,
        .csi_rs_period_slots = 40u,
        .csi_rs_symbol = 8u,
        .csi_report_offset = 19u,
        .csi_report_period = 40u,
        .sr_period_slots = 40u,
        .sr_offset_slots = 8u,
        .sr_uci_bits = 1u,            /* ceil(log2(K+1)) for K = 1 SR configuration */
        .csi_rs_start_rb = 0u,
        .csi_rs_nrof_ports = 1u,
        /* Two ports, one resource, no codebook: [RI 1 bit][CQI 4 bits]
         * (TS 38.212 Table 6.3.1.1.2-3, the 2-port column). */
        .csi_cri_bits = 0u, .csi_ri_bits = 1u, .csi_max_rank = 2u, .csi_report_bits = 5u,
        .csi_rs_cdm_type = 1u,
        .csi_rs_density = 2u,
        .csi_rs_freq_domain_row = 0u,
        .csi_rs_freq_domain_bitmap = 1u,
        .csi_rs_nrof_rbs = 64u,
        .ra_response_window_slots = 20u,
        .ra_cont_resol_timer_ms = 64u,
        .pucch_resource_common = 0u,
        /* One block, SSB #0 in slot 0 of the half frame every 20 ms;
         * its Type0-PDCCH occasion (searchSpaceZero 0: O = 0, M = 1,
         * first symbol 0) is slot 0 of even frames. */
        .ssb_period_slots = 40u,
        .ssb_count = 1u,
        .ssb_index = {0u},
        .ssb_slot = {0u},
        .ssb_first_symbol = {2u},     /* case C candidate 0: symbol 2 (TS 38.213 4.1) */
        .sib1_period_slots = 40u,
        .sib1_slot = {0u},
        .sib1_pdcch_first_symbol = {0u},
        .msg4_pucch_n_cce = 8u,
        .msg4_pucch_cce_index = 0u,
        .msg4_pucch_resource_indicator = 0u,
        .msg4_mcs = 0u,
        .msg4_tpc = 1u,
        .msg4_time_domain_assignment = 0u,
        .common_pdcch_start_symbol = 0u,
        .common_pdcch_aggregation_level = 4u,
        .common_pdcch_first_cce_index = 0u,
        .common_pdcch_candidates = 4u,
        /* The UE-specific search space of the reference RRCSetup:
         * CORESET#1 = 16 RB groups x 1 symbol (16 CCEs), SearchSpace#5
         * with two candidates at L = 2 from symbol 0, dl-DataToUL-ACK
         * {6..13}; DCI 1_1 = 48 bits, 0_1 = 45 (TS 38.212 7.3.1; the
         * precoding field is 1 bit for two SRS ports, nonCoherent, maxRank 1). */
        .coreset1_id = 1u,
        .coreset1_freq_domain = 0x1fffe0000000ull,
        .coreset1_duration = 1u,
        .coreset1_precoder_granularity = 0u,
        .coreset1_n_cce = 16u,
        .ss5_al2_candidates = 2u, .ss5_al4_candidates = 0u, .ss5_first_symbol = 0u,
        .dl_data_to_ul_ack_count = 8u,
        .dl_data_to_ul_ack = {6u, 7u, 8u, 9u, 10u, 11u, 12u, 13u},
        /* The dynamic codebook, and SIB1's PDSCH rows: SLIV 40, 81, 100
         * = symbols 1+13, 2+10, 2+8 (TS 38.214 5.1.2.1). */
        .pdsch_harq_ack_codebook = 1u,
        .pdsch_list_count = 3u, .pdsch_list_start = {1u, 2u, 2u}, .pdsch_list_length = {13u, 10u, 8u},
        .dci11_bits = 48u, .dci11_tda_bits = 2u, .dci11_dai_bits = 2u, .dci11_k1_bits = 3u, .dci11_ap_bits = 4u,
        .pdsch_resource_allocation = 1u, .pdsch_rbg_size = 0u, .pusch_resource_allocation = 1u, .pusch_rbg_size = 0u,
        .dci_harq_bits = 4u,          /* no harq-ProcessNumberSizeDCI-1-1: "otherwise 4 bits" (TS 38.212 7.3.1.2.2) */
        .dci11_tb2_bits = 0u,
        /* PUSCH-Config maxRank 1, codebookSubset nonCoherent: the 1-bit
         * precoding field of Table 7.3.1.1.2-5 for two SRS ports. */
        .pusch_max_rank = 1u, .pusch_codebook_subset = 2u,
        /* uci-OnPUSCH: the values TS 38.331 has the UE apply when the
         * indexes are absent (betaOffsetACK-Index1/2/3 "value 11",
         * betaOffsetCSI-Part1/2-Index1/2 "value 13"), scaling f1. */
        .uci_on_pusch_scaling = 3u,
        .beta_offset_ack_index1 = 11u, .beta_offset_ack_index2 = 11u, .beta_offset_ack_index3 = 11u,
        .beta_offset_csi_part1_index1 = 13u, .beta_offset_csi_part1_index2 = 13u,
        .beta_offset_csi_part2_index1 = 13u, .beta_offset_csi_part2_index2 = 13u,
        .dci01_bits = 45u, .dci01_tda_bits = 4u, .dci01_fh_bits = 0u, .dci01_dai_bits = 2u,
        .dci01_sri_bits = 0u, .dci01_prec_bits = 1u, .dci01_ap_bits = 3u, .dci01_csi_bits = 0u,
        .common_pdcch_power_control_offset_ss = 1u,
        .common_dci_payload_bits = 39u,
        .sib1_rb_start = 0u,
        .sib1_min_rb_size = 16u,
        .sib1_mcs = 4u,
        .sib1_time_domain_assignment = 1u,
        .sib1_pdsch_start_symbol = 2u,
        .sib1_pdsch_num_symbols = 10u,
        .sib1_pdsch_dmrs_symb_pos = 0x0244u,
        .sib1_pdsch_num_dmrs_cdm_groups = 2u,
        .dl_data_rb_start = 0u,
        .dl_data_time_domain_assignment = 0u,
        .dl_data_start_symbol = 1u,
        .dl_data_num_symbols = 13u,
        .dl_data_dmrs_symb_pos = 0x0884u,
        .dl_data_dedicated_dmrs_symb_pos = 0x0804u, /* pos1 on the S2 L12 row: 2, 11 */
        /* dmrs-Type 1, maxLength 1 (both absent), one codeword. */
        .pdsch_dmrs_type = 1u, .pdsch_dmrs_max_length = 1u, .dl_data_dedicated_dmrs2_symb_pos = 0u,
        .pdsch_max_codewords = 1u,
        .dl_data_num_dmrs_cdm_groups = 2u,
        .dl_data_x_overhead = 0u,
        .dl_data_tpc = 0u,
        .dl_data_pucch_resource_indicator = 0u,
        .rar_rb_start = 0u,
        .rar_rb_step = 8u,
        .rar_max_rb_size = 48u,
        .rar_mcs = 0u,
        .rar_time_domain_assignment = 0u,
        .rar_tb_scaling = 0u,
        .ul_data_rb_start = 0u,
        /* One broadcast PUSCH row, k2 6. */
        .pusch_tda_count = 1u,
        .pusch_tda_k2 = {6u},
        .ul_data_start_symbol = 0u,
        .ul_data_num_symbols = 13u,
        .ul_data_dmrs_symb_pos = 0x0884u,
        .ul_data_num_dmrs_cdm_groups = 2u,
        .ul_transform_precoding = 1u,
        .dci01_dmrs_bits = 1u,              /* transform precoding disabled: 1 bit (TS 38.212 7.3.1.1.2) */
        .ul_data_x_overhead = 0u,
        .msg3_frequency_hopping = 0u,
        .msg3_csi_request = 0u,
        .pucch_csi_start_symbol = 13u,
        .pucch_csi_num_symbols = 1u,
        .pucch_csi_freq_hop = 0u,
        .pucch_csi_second_hop_prb = 20u,  /* no hopping: the first hop's PRB */
        .srs_config_index = 0u,
        .srs_bandwidth_index = 0u,
        .srs_bandwidth_size = 4u,
        .srs_bandwidth_start = 0u,
        .srs_sequence_number = 0u,
        .srs_usage = 1u,
        .srs_report_type = 1u,
        .srs_report_prg_size = 1u,
        /* The RRCSetup's aperiodic SRS resource: two ports, trigger 1,
         * slotOffset 6, one symbol at l0 = 13 - 1 = 12, comb 2. */
        .srs_nrof_ports = 2u,
        .srs_aperiodic_trigger = 1u,
        .srs_slot_offset = 6u,
        .srs_l0 = 12u,
        .srs_nrof_symbols = 1u,
        .srs_repetition = 1u,
        .srs_comb = 2u,
        .srs_resource_type = 0u,
        .srs_sequence_id = 40u,       /* docs/odu-startup-pre-o1.yaml rrc_dedicated.srs_sequence_id */
        .csi_rs_power_control_offset = 8u,
        .csi_rs_power_control_offset_ss = 1u,
        .drb_lcid_offset = 3u,
    };
}

#endif /* GNB_TEST_CELL_FIXTURE_H */
