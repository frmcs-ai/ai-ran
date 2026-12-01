/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_nfapi_pdu.c — byte-exact tests for the real SCF PDU-body
 * encoders (nfapi_pdu.c) against golden PDU bodies captured from a
 * reference gNB (a stock OAI VNF → PNF registration). If these pass,
 * the encoders produce spec-correct FAPI from live parameters — the
 * clean replacement for template replay.
 */
#include "nfapi/nfapi_pdu.h"
#include "nfapi/nfapi_dci.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static void dump_mismatch(const uint8_t *got, const uint8_t *want, int n) {
    fprintf(stderr, "  got : ");
    for (int i = 0; i < n; i++) fprintf(stderr, "%02x", got[i]);
    fprintf(stderr, "\n  want: ");
    for (int i = 0; i < n; i++) fprintf(stderr, "%02x", want[i]);
    fprintf(stderr, "\n");
}

/* Golden SSB PDU body (DL_TTI slot 0, PDU type 3) from the capture:
 * PCI 0, PointA 86, MIB 0x060609, single beam prg_size 20. */
static void test_ssb_pdu(void) {
    static const uint8_t golden[] = {
        0x00,0x00, 0x00, 0x00, 0x00, 0x00,0x56, 0x01,
        0x06,0x06,0x09, 0x00,           /* bch payload + pad          */
        0x00,0x01, 0x00,0x14, 0x01,     /* num_prgs, prg_size, dig_bf */
        0x00,0x00, 0x00,0x00,           /* pm_idx, beam_idx           */
        0x01, 0x00,0x00,                /* v4 present, idx            */
    };
    struct nfapi_ssb_pdu p = {
        .phys_cell_id          = 0,
        .beta_pss              = 0,
        .ssb_block_index       = 0,
        .ssb_subcarrier_offset = 0,
        .ssb_offset_point_a    = 86,
        .bch_payload_flag      = 1,
        .bch_payload           = 0x060609,
    };
    uint8_t out[64];
    int n = nfapi_ssb_pdu_encode(&p, /*prg_size=*/20, out, sizeof(out));
    CHECK(n == (int)sizeof(golden));
    if (memcmp(out, golden, n) != 0) dump_mismatch(out, golden, n);
    CHECK(memcmp(out, golden, n) == 0);
    printf("  ssb pdu: %d bytes byte-exact\n", n);
}

/* Golden SIB1 PDSCH PDU body (DL_TTI slot 0, PDU type 1, SI-RNTI) from
 * the capture — decoded field-by-field (scratch decode_pdsch.sh). */
static const uint8_t golden_pdsch[] = {
    0x00,0x00,0xff,0xff,0x00,0x00,0x00,0x30,0x00,0x1b,0x01,0x00,0x01,0x0c,0x08,0x02,
    0x04,0x00,0x00,0x00,0x00,0x00,0x65,0x00,0x00,0x01,0x00,0x01,0x02,0x44,0x00,0x00,
    0x00,0x00,0x02,0x00,0x01,0x01,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,
    0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,
    0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x10,0x00,0x02,
    0x0a,0x00,0x01,0x00,0x10,0x01,0x00,0x00,0x00,0x00,0x00,0x00,0x02,0x00,0x00,0xe0,
    0x20,0x01,0x01,0x00,0x00,
};

static void test_pdsch_pdu(void) {
    struct nfapi_pdsch_pdu p = {
        .rnti = 0xffff, .pdu_index = 0, .bwp_size = 48, .bwp_start = 27,
        .scs = 1, .cyclic_prefix = 0,
        .nr_of_codewords = 1,
        .cw = {{ .target_code_rate = 3080, .qam_mod_order = 2, .mcs_index = 4,
                 .mcs_table = 0, .rv_index = 0, .tb_size = 101 }},
        .data_scrambling_id = 0, .nr_of_layers = 1, .ref_point = 1,
        .dl_dmrs_symb_pos = 0x0244, .dmrs_config_type = 0,
        .dl_dmrs_scrambling_id = 0, .scid = 0, .num_dmrs_cdm_grps_no_data = 2,
        .dmrs_ports = 0x0001,
        .rb_start = 0, .rb_size = 16, .vrb_to_prb_mapping = 0,
        .start_symbol_index = 2, .nr_of_symbols = 10,
        .ldpc_base_graph = 2, .tb_size_lbrm_bytes = 57376,
    };
    uint8_t out[160];
    int n = nfapi_pdsch_pdu_encode(&p, /*prg_size=*/16, out, sizeof(out));
    CHECK(n == (int)sizeof(golden_pdsch));
    if (memcmp(out, golden_pdsch, n) != 0) dump_mismatch(out, golden_pdsch, n);
    CHECK(memcmp(out, golden_pdsch, n) == 0);
    printf("  pdsch pdu: %d bytes byte-exact\n", n);
}

/* Golden SIB1 PDCCH PDU body (DL_TTI slot 0, PDU type 0, SI-RNTI) —
 * CORESET#0 + one DCI 1_0 (SI-RNTI, CCE 0, aggr 4, 39-bit payload). */
static const uint8_t golden_pdcch[] = {
    0x00,0x30,0x00,0x1b,0x01,0x00,0x00,0x01,0xff,0x00,0x00,0x00,0x00,0x00,0x01,0x06,
    0x02,0x00,0x00,0x00,0x00,0x00,0x01,0xff,0xff,0x00,0x00,0x00,0x00,0x00,0x04,0x00,
    0x01,0x00,0x30,0x01,0x00,0x00,0x00,0x00,0x00,0x01,0x00,0x27,0x00,0x00,0x10,0x01,
    0x2d,0x00,0x01,0x00,0x00,0x00,0x00,
};

static void test_pdcch_pdu(void) {
    struct nfapi_pdcch_pdu p = {
        .bwp_size = 48, .bwp_start = 27, .scs = 1, .cyclic_prefix = 0,
        .start_symbol_index = 0, .duration_symbols = 1,
        .freq_domain_resource = {0xff,0x00,0x00,0x00,0x00,0x00},
        .cce_reg_mapping_type = 1, .reg_bundle_size = 6, .interleaver_size = 2,
        .coreset_type = 0, .shift_index = 0, .precoder_granularity = 0,
        .num_dci = 1,
        .dci = { {
            .rnti = 0xffff, .scrambling_id = 0, .scrambling_rnti = 0,
            .cce_index = 0, .aggregation_level = 4,
            .beta_pdcch_1_0 = 0, .power_control_offset_ss = 1,
            .payload_size_bits = 39,
            .payload = {0x00,0x00,0x10,0x01,0x2d},  /* SIB1 DCI 1_0 */
        } },
    };
    uint8_t out[96];
    int n = nfapi_pdcch_pdu_encode(&p, /*prg_size=*/48, out, sizeof(out));
    CHECK(n == (int)sizeof(golden_pdcch));
    if (memcmp(out, golden_pdcch, n) != 0) dump_mismatch(out, golden_pdcch, n);
    CHECK(memcmp(out, golden_pdcch, n) == 0);
    printf("  pdcch pdu: %d bytes byte-exact\n", n);
}

/* The golden SIB1 DCI 1_0 payload (000010012d) must be produced from
 * the real grant fields — proving the DCI CONSTRUCTOR, not a replay. */
static void test_dci_1_0_si(void) {
    /* CORESET#0 N_RB=48: fsize=ceil(log2(48*49/2))=11; dci_size=39. */
    CHECK(nfapi_dci_fsize(48) == 11);
    /* SIB1 PDSCH: rb_start=0, rb_size=16 → RIV. */
    uint16_t riv = nfapi_dci_riv(48, 0, 16);
    CHECK(riv == 720);
    uint8_t payload[8] = {0};
    int n = nfapi_dci_1_0_si(/*freq*/riv, /*time*/1, /*vrb*/0, /*mcs*/4,
                             /*rv*/0, /*si*/0, /*fsize*/11, /*dci_size*/39,
                             payload);
    static const uint8_t golden[] = {0x00,0x00,0x10,0x01,0x2d};
    CHECK(n == (int)sizeof(golden));
    if (memcmp(payload, golden, n) != 0) dump_mismatch(payload, golden, n);
    CHECK(memcmp(payload, golden, n) == 0);
    printf("  dci 1_0 (SI-RNTI): %d bytes byte-exact from grant fields\n", n);
}

/* The non-fallback + group-common DCI formats (TS 38.212 7.3.1.2/3/4)
 * share the MSB-first bit accumulator; verify each against a
 * hand-computed bit vector. The accumulator lays fields MSB-first from
 * bit (dci_size-1) down, then serialises little-endian. */
static void test_dci_group_common(void) {
    uint8_t p[8];
    /* 2_0 SFI: sfi=5 (101b), 3 bits, dci_size 3 -> 0b101 = 0x05. */
    CHECK(nfapi_dci_2_0(5, 3, 3, p) == 1 && p[0] == 0x05);
    /* 2_1 preemption: 14-bit 0x2AAA, dci_size 14 -> bytes LE.
     * v = 0x2AAA << (13 - 13.. ) laid MSB-first == 0x2AAA at bits 13..0;
     * serialise LE: byte0 = 0xAA, byte1 = 0x2A. */
    CHECK(nfapi_dci_2_1(0x2AAA, 14, p) == 2 && p[0] == 0xAA && p[1] == 0x2A);
    /* 2_2 TPC: closed_loop=1 (1 bit) + tpc=3 (2 bits), dci_size 3 ->
     * 1_11b = 0b111 = 0x07. */
    CHECK(nfapi_dci_2_2(1, 3, 1, 3, p) == 1 && p[0] == 0x07);
    /* 2_2 without the closed-loop bit (cl_bits 0): tpc=2 (10b), size 2 ->
     * 0b10 = 0x02. */
    CHECK(nfapi_dci_2_2(0, 2, 0, 2, p) == 1 && p[0] == 0x02);
    /* 2_3 SRS TPC: srs_request=2 (10b, 2 bits) + tpc=1 (01b), size 4 ->
     * 1001b = 0x09. */
    CHECK(nfapi_dci_2_3(2, 1, 2, 4, p) == 1 && p[0] == 0x09);
    printf("  dci 2_0/2_1/2_2/2_3: group-common formats byte-exact\n");
}

/* DCI 0_1 / 1_1 (non-fallback C-RNTI): same accumulator; check a
 * canonical single-BWP layout produces the right length and the
 * format-identifier bit lands where the fallback size-alignment needs
 * it (MSB of the first field). */
static void test_dci_non_fallback(void) {
    uint8_t p[8];
    /* 0_1 content with all variable fields at 0 width = 37 bits
     * (id1 + riv11 + time4 + hop1 + mcs5 + ndi1 + rv2 + harq4 + dai1 2 +
     *  tpc2 + srs2 + dmrs1 + ulsch1). Pad to a 40-bit aligned size ->
     * 5 bytes. Identifier is 0 so its bit (pos size-1=39) is clear. */
    int n = nfapi_dci_0_1(/*bwp*/0, /*riv*/720, /*time*/1, /*hop*/0,
                          /*mcs*/4, /*ndi*/1, /*rv*/0, /*harq*/2, /*dai1*/0,
                          /*tpc*/1, /*sri*/0, /*prec*/0, /*ap*/0,
                          /*srs_req*/0, /*csi*/0, /*dmrs*/1, /*ulsch*/1,
                          /*bwp_bits*/0, /*fsize*/11, /*tda_bits*/4, /*fh_bits*/1,
                          /*harq_bits*/4, /*dai_bits*/2, /*sri_bits*/0,
                          /*prec_bits*/0, /*ap_bits*/0, /*csi_bits*/0, /*dmrs_bits*/1,
                          /*dci_size*/40, p);
    CHECK(n == 5);                       /* ceil(40/8) */
    CHECK((p[4] & 0x80) == 0);           /* identifier bit (pos 39) = 0 */
    /* 1_1 content = 42 bits; pad to 44 -> 6 bytes. Identifier is 1 so
     * its bit (pos 43 -> byte 5 bit 3) is set. */
    n = nfapi_dci_1_1(/*bwp*/0, /*riv*/720, /*time*/1, /*vrb*/0,
                      /*prb_bundling*/0, /*rm*/0, /*zp*/0, /*mcs*/4,
                      /*ndi*/1, /*rv*/0, /*tb2*/0, /*harq*/2, /*dai*/0, /*tpc*/1,
                      /*pucch_res*/0, /*pdsch_to_harq*/3, /*ap*/0, /*tci*/0,
                      /*srs_req*/0, /*dmrs*/1,
                      /*bwp_bits*/0, /*fsize*/11, /*tda_bits*/4, /*vrb_bits*/1,
                      /*bundle_bits*/0, /*rm_bits*/0, /*zp_bits*/0, /*tb2_bits*/0,
                      /*harq_bits*/4, /*dai_bits*/2, /*k1_bits*/3, /*ap_bits*/0, /*tci_bits*/0,
                      /*dci_size*/44, p);
    CHECK(n == 6);                       /* ceil(44/8) */
    CHECK((p[5] & 0x08) != 0);           /* identifier bit (pos 43) = 1 */
    printf("  dci 0_1/1_1: non-fallback formats build at canonical size\n");
}

/* Golden PRACH PDU body (UL_TTI slot 19, PDU type 0). */
static void test_prach_pdu(void) {
    static const uint8_t golden[] = {
        0x00,0x00,0x03,0x05,0x00,0x00,0x00,0x22,0x00,0x00,0x01,0x00,0x0c,0x01,
        0x00,0x00,0x01,0x00,0x00,
    };
    struct nfapi_prach_pdu p = {
        .phys_cell_id = 0, .num_prach_ocas = 3, .prach_format = 5,
        .num_ra = 0, .prach_start_symbol = 0, .num_cs = 34,
    };
    uint8_t out[32];
    int n = nfapi_prach_pdu_encode(&p, /*prg_size=*/12, out, sizeof(out));
    CHECK(n == (int)sizeof(golden));
    if (memcmp(out, golden, n) != 0) dump_mismatch(out, golden, n);
    CHECK(memcmp(out, golden, n) == 0);
    printf("  prach pdu: %d bytes byte-exact\n", n);
}

/* Golden PUSCH PDU body (UL_TTI slot 8, PDU type 1) — the Msg3/UL
 * grant descriptor: C-RNTI 0x1b83, 5 RB, MCS 0, HARQ 8, NDI 1. */
static const uint8_t golden_pusch[] = {
    0x00,0x01,0x1b,0x83,0x00,0x00,0x00,0x00,0x00,0x6a,0x00,0x00,0x01,0x00,0x04,0xb0,
    0x02,0x00,0x00,0x01,0x00,0x00,0x01,0x04,0x21,0x00,0x00,0x00,0x00,0x00,0x00,0x02,
    0x00,0x01,0x01,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,
    0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,
    0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x05,0x00,0x00,0x00,0x00,0x00,
    0x00,0x0d,0x00,0x08,0x01,0x00,0x00,0x00,0x11,0x00,0x00,0x00,0x00,0x01,0x00,0x6a,
    0x01,0x00,0x00,0x02,0x00,0x00,0x00,0x00,0x01,0x00,0x00,
};

static void test_pusch_pdu(void) {
    struct nfapi_pusch_pdu p = {
        .pdu_bit_map = 1, /* puschData */
        .rnti = 0x1b83, .handle = 0, .bwp_size = 106, .bwp_start = 0,
        .scs = 1, .cyclic_prefix = 0,
        .target_code_rate = 1200, .qam_mod_order = 2, .mcs_index = 0,
        .mcs_table = 0, .transform_precoding = 1,
        .data_scrambling_id = 0, .nr_of_layers = 1,
        .ul_dmrs_symb_pos = 0x0421, .dmrs_config_type = 0,
        .ul_dmrs_scrambling_id = 0, .pusch_identity = 0, .scid = 0,
        .num_dmrs_cdm_grps_no_data = 2, .dmrs_ports = 0x0001,
        .rb_start = 0, .rb_size = 5, .vrb_to_prb_mapping = 0,
        .frequency_hopping = 0, .tx_direct_current_location = 0,
        .uplink_frequency_shift_7p5khz = 0,
        .start_symbol_index = 0, .nr_of_symbols = 13,
        .rv_index = 0, .harq_process_id = 8, .new_data_indicator = 1,
        .tb_size = 17, .num_cb = 0,
        .ldpc_base_graph = 2, .tb_size_lbrm_bytes = 0,
    };
    uint8_t out[160];
    int n = nfapi_pusch_pdu_encode(&p, /*prg_size=*/106, out, sizeof(out));
    CHECK(n == (int)sizeof(golden_pusch));
    if (memcmp(out, golden_pusch, n) != 0) dump_mismatch(out, golden_pusch, n);
    CHECK(memcmp(out, golden_pusch, n) == 0);
    printf("  pusch pdu: %d bytes byte-exact\n", n);
    /* The puschUci part (pduBitmap bit 1): 4 HARQ-ACK bits, an 11-bit CSI
     * part 1, no part 2, alpha f1, betaOffset indexes 11 / 13 / 13.
     * Expected bytes follow OAI pack_ul_tti_request_pusch_pdu (commit
     * 2b69bde6): the seven UCI fields sit between the puschData part and
     * the beamforming block; no captured frame exists because the OAI
     * PHY never receives one. */
    p.pdu_bit_map = 3;
    p.harq_ack_bit_length = 4; p.csi_part1_bit_length = 11; p.csi_part2_bit_length = 0;
    p.alpha_scaling = 3; p.beta_offset_harq_ack = 11; p.beta_offset_csi1 = 13; p.beta_offset_csi2 = 13;
    n = nfapi_pusch_pdu_encode(&p, 106, out, sizeof(out));
    CHECK(n == (int)sizeof(golden_pusch) + 10);
    static const uint8_t uci_part[10] = { 0x00,0x04, 0x00,0x0b, 0x00,0x00, 0x03, 0x0b, 0x0d, 0x0d };
    const size_t data_end = 91;   /* pdu_bit_map .. num_cb of the golden frame */
    CHECK(out[1] == 0x03 && memcmp(out + 2, golden_pusch + 2, data_end - 2) == 0);
    CHECK(memcmp(out + data_end, uci_part, sizeof(uci_part)) == 0);
    CHECK(memcmp(out + data_end + sizeof(uci_part), golden_pusch + data_end, sizeof(golden_pusch) - data_end) == 0);
    printf("  pusch pdu with puschUci: %d bytes, UCI part after the data part\n", n);
}

int main(void) {
    printf("── test_nfapi_pdu\n");
    test_ssb_pdu();
    test_pdcch_pdu();
    test_pdsch_pdu();
    test_prach_pdu();
    test_pusch_pdu();
    test_dci_1_0_si();
    test_dci_group_common();
    test_dci_non_fallback();
    printf("OK\n");
    return 0;
}
