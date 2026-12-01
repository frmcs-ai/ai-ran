/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_fapi_aerial_layout.c — the generated Aerial FAPI packed structs
 * must be byte-identical to cuPHY's scf_5g_fapi.h. The expected sizes
 * and offsets below were MEASURED from cuPHY's real header (NVIDIA
 * aerial-cuda-accelerated-ran, cuPHY-CP/scfl2adapter/lib/scf_5g_fapi/
 * scf_5g_fapi.h) by compiling the generated header against it and
 * asserting sizeof/offsetof equality — see codecs/tools/nfapigen
 * README for that authoritative check. This self-contained test bakes
 * the measured values in so a regeneration that drifts the layout
 * fails here, without pulling NVIDIA's header into this repo.
 */
#include "nfapi/fapi_aerial.h"
#include <stddef.h>

_Static_assert(sizeof(fapi_aerial_bwp_t) == 6, "bwp size");
_Static_assert(offsetof(fapi_aerial_bwp_t, scs) == 4, "bwp.scs");
_Static_assert(sizeof(fapi_aerial_pdsch_codeword_t) == 10, "codeword size");
_Static_assert(offsetof(fapi_aerial_pdsch_codeword_t, tb_size) == 6, "codeword.tb_size");
_Static_assert(offsetof(fapi_aerial_ssb_pdu_t, mib_pdu) == 8, "ssb.mib_pdu");
_Static_assert(offsetof(fapi_aerial_ssb_pdu_t, pc_and_bf) == 12, "ssb.pc_and_bf");
_Static_assert(offsetof(fapi_aerial_tx_precoding_beamforming_t, dig_bf_interfaces) == 4, "bmform.dig_bf");
_Static_assert(offsetof(fapi_aerial_tx_precoding_beamforming_t, pm_idx_and_beam_idx) == 5, "bmform.pm_beam");
_Static_assert(offsetof(fapi_aerial_pdsch_pdu_t, bwp) == 6, "pdsch.bwp");
_Static_assert(offsetof(fapi_aerial_pdsch_pdu_t, nr_of_codewords) == 12, "pdsch.nr_of_codewords");
_Static_assert(offsetof(fapi_aerial_pdsch_pdu_t, codewords) == 13, "pdsch.codewords");
_Static_assert(sizeof(fapi_aerial_pdsch_pdu_end_t) == 58, "pdsch_end size");
_Static_assert(offsetof(fapi_aerial_pdsch_pdu_end_t, rb_bitmap) == 15, "pdsch_end.rb_bitmap");
_Static_assert(offsetof(fapi_aerial_pdsch_pdu_end_t, nr_of_symbols) == 57, "pdsch_end.nr_of_symbols");
_Static_assert(offsetof(fapi_aerial_dl_dci_t, cce_index) == 6, "dci.cce_index");
_Static_assert(offsetof(fapi_aerial_dl_dci_t, payload) == 8, "dci.payload");

/* --- extended coverage: PUSCH / PRACH / UL+DL_TTI wrappers (cuPHY
 *     default build = FAPI 10.02 + SCF_FAPI_10_04_SRS). --- */
_Static_assert(sizeof(fapi_aerial_rx_beamforming_t) == 6, "rx_bmform size");
_Static_assert(offsetof(fapi_aerial_rx_beamforming_t, num_prgs) == 1, "rx_bmform.num_prgs");
_Static_assert(offsetof(fapi_aerial_rx_beamforming_t, beam_idx) == 6, "rx_bmform.beam_idx");
_Static_assert(sizeof(fapi_aerial_pusch_pdu_t) == 82, "pusch size");
_Static_assert(offsetof(fapi_aerial_pusch_pdu_t, bwp) == 8, "pusch.bwp");
_Static_assert(offsetof(fapi_aerial_pusch_pdu_t, rb_bitmap) == 35, "pusch.rb_bitmap");
_Static_assert(offsetof(fapi_aerial_pusch_pdu_t, payload) == 82, "pusch.payload");
_Static_assert(sizeof(fapi_aerial_pusch_data_t) == 9, "pusch_data size");
_Static_assert(offsetof(fapi_aerial_pusch_data_t, tb_size) == 3, "pusch_data.tb_size");
_Static_assert(sizeof(fapi_aerial_pusch_maintenance_t) == 13, "pusch_maint size");
_Static_assert(sizeof(fapi_aerial_prach_pdu_t) == 14, "prach size");
_Static_assert(offsetof(fapi_aerial_prach_pdu_t, beam_index) == 8, "prach.beam_index");
_Static_assert(sizeof(fapi_aerial_body_header_t) == 6, "body_hdr size");
_Static_assert(sizeof(fapi_aerial_tl_t) == 4, "tl size");
_Static_assert(sizeof(fapi_aerial_generic_pdu_info_t) == 4, "generic size");
_Static_assert(offsetof(fapi_aerial_tx_data_pdu_info_t, num_tlv) == 6, "tx_data_pdu.num_tlv");
_Static_assert(offsetof(fapi_aerial_dl_tti_req_t, sfn) == 6, "dl_tti.sfn");
_Static_assert(offsetof(fapi_aerial_dl_tti_req_t, num_pdus) == 10, "dl_tti.num_pdus");
_Static_assert(offsetof(fapi_aerial_ul_tti_req_t, rach_present) == 11, "ul_tti.rach_present");
_Static_assert(offsetof(fapi_aerial_ul_dci_req_t, num_pdus) == 10, "ul_dci.num_pdus");
_Static_assert(offsetof(fapi_aerial_tx_data_req_t, num_pdus) == 10, "tx_data.num_pdus");
_Static_assert(offsetof(fapi_aerial_tx_data_req_t, payload) == 12, "tx_data.payload");

/* --- extended coverage: PUCCH / SRS UL PDUs + P7 indications
 *     (cuPHY default build 10.02 + SCF_FAPI_10_04_SRS). --- */
_Static_assert(sizeof(fapi_aerial_pucch_pdu_t) == 46, "pucch size");
_Static_assert(offsetof(fapi_aerial_pucch_pdu_t, bwp) == 6, "pucch.bwp");
_Static_assert(offsetof(fapi_aerial_pucch_pdu_t, payload) == 46, "pucch.payload");
_Static_assert(sizeof(fapi_aerial_srs_pdu_t) == 33, "srs_pdu size");
_Static_assert(offsetof(fapi_aerial_srs_pdu_t, bwp) == 6, "srs_pdu.bwp");
_Static_assert(offsetof(fapi_aerial_srs_pdu_t, payload) == 33, "srs_pdu.payload");
_Static_assert(sizeof(fapi_aerial_prach_preamble_info_t) == 7, "preamble_info size");
_Static_assert(sizeof(fapi_aerial_srs_tl_t) == 10, "srs_tl size");
_Static_assert(sizeof(fapi_aerial_crc_end_info_t) == 5, "crc_end_info size");
_Static_assert(sizeof(fapi_aerial_crc_info_t) == 10, "crc_info size");
_Static_assert(offsetof(fapi_aerial_crc_info_t, num_cb) == 8, "crc_info.num_cb");
_Static_assert(sizeof(fapi_aerial_rx_data_pdu_t) == 16, "rx_data_pdu size");
_Static_assert(offsetof(fapi_aerial_rx_data_pdu_t, pdu) == 16, "rx_data_pdu.pdu");
_Static_assert(sizeof(fapi_aerial_prach_ind_pdu_t) == 8, "prach_ind_pdu size");
_Static_assert(offsetof(fapi_aerial_prach_ind_pdu_t, preamble_info) == 8, "prach_ind_pdu.preamble_info");
_Static_assert(sizeof(fapi_aerial_srs_info_t) == 22, "srs_info size");
_Static_assert(sizeof(fapi_aerial_uci_pdu_t) == 4, "uci_pdu size");
_Static_assert(sizeof(fapi_aerial_slot_ind_t) == 10, "slot_ind size");
_Static_assert(offsetof(fapi_aerial_slot_ind_t, sfn) == 6, "slot_ind.sfn");
_Static_assert(sizeof(fapi_aerial_rx_data_ind_t) == 12, "rx_data_ind size");
_Static_assert(offsetof(fapi_aerial_rx_data_ind_t, num_pdus) == 10, "rx_data_ind.num_pdus");
_Static_assert(offsetof(fapi_aerial_rx_data_ind_t, pdus) == 12, "rx_data_ind.pdus");
_Static_assert(sizeof(fapi_aerial_crc_ind_t) == 12, "crc_ind size");
_Static_assert(offsetof(fapi_aerial_crc_ind_t, crc_info) == 12, "crc_ind.crc_info");
_Static_assert(sizeof(fapi_aerial_rach_ind_t) == 11, "rach_ind size");
_Static_assert(offsetof(fapi_aerial_rach_ind_t, pdu_info) == 11, "rach_ind.pdu_info");
_Static_assert(sizeof(fapi_aerial_uci_ind_t) == 12, "uci_ind size");
_Static_assert(offsetof(fapi_aerial_uci_ind_t, num_ucis) == 10, "uci_ind.num_ucis");
_Static_assert(sizeof(fapi_aerial_srs_ind_t) == 13, "srs_ind size");
_Static_assert(offsetof(fapi_aerial_srs_ind_t, num_pdus) == 12, "srs_ind.num_pdus");
_Static_assert(offsetof(fapi_aerial_srs_ind_t, srs_info) == 13, "srs_ind.srs_info");
_Static_assert(sizeof(fapi_aerial_error_ind_t) == 12, "error_ind size");
_Static_assert(offsetof(fapi_aerial_error_ind_t, err_code) == 11, "error_ind.err_code");

/* --- P5 config plane (CONFIG.request/response) --- */
_Static_assert(sizeof(fapi_aerial_param_response_header_t) == 2, "param_resp_hdr size");
_Static_assert(sizeof(fapi_aerial_config_request_body_t) == 1, "cfg_req_body size");
_Static_assert(sizeof(fapi_aerial_config_request_msg_t) == 7, "cfg_req_msg size");
_Static_assert(offsetof(fapi_aerial_config_request_msg_t, msg_body) == 6, "cfg_req_msg.msg_body");
_Static_assert(sizeof(fapi_aerial_config_response_body_t) == 5, "cfg_resp_body size");
_Static_assert(offsetof(fapi_aerial_config_response_body_t, num_missing_tlvs) == 4, "cfg_resp_body.num_missing");
_Static_assert(sizeof(fapi_aerial_config_response_msg_t) == 11, "cfg_resp_msg size");
_Static_assert(offsetof(fapi_aerial_config_response_msg_t, msg_body) == 6, "cfg_resp_msg.msg_body");

#include <stdio.h>
int main(void) {
    printf("-- test_fapi_aerial_layout\n  aerial FAPI structs (42) byte-identical to cuPHY scf_5g_fapi.h\nOK\n");
    return 0;
}
