/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_gnb_ue_sched.c - the per-UE HARQ entity, SR/BSR demand, link
 * adaptation, and the per-slot DL/UL engine decisions.
 */
#include "common/gnb_capacity.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_dl_layout.h"
#include "sched/gnb_radio_cfg.h"
#include "up_api.h"
#include "../cell_fixture.h"

#include <stdio.h>
#include <string.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* THE TEST STATES ITS OWN CONFIGURATION.
 *
 * These numbers used to live in the scheduler, as k_policy_defaults and
 * g_radio_defaults, and the tests inherited them by saying nothing.
 * That is what made them invisible: a test passing on a value nobody
 * wrote down cannot tell you whether the value was chosen or merely
 * compiled in. So the cell this file exercises is described HERE, in the
 * test, and the scheduler starts holding nothing.
 *
 * The values are the ones the reference rig runs -- a 30 kHz TDD cell
 * against OAI's UE. Nothing in the library depends on them; every one of
 * them is this file's choice, which is the difference. */
static void test_cell_configure(void)
{
    if (!gnb_up_cell()) {
        struct gnb_cell_params cell;
        gnb_up_config_t up_cfg = test_loopback_up_config();
        CHECK(gnb_up_init(&up_cfg) == 0);
        CHECK(test_reference_cell(&cell) == 0);
        CHECK(gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) == 0);
        CHECK(gnb_up_cell() != NULL);
    }

    struct gnb_sched_policy pol = {
        .srb_max_mcs          = 9u,    /* QPSK ceiling for signalling  */
        .poll_frames          = 4u,    /* 40 ms                        */
        .max_ues_per_slot_dl  = 4u,
        .max_ues_per_slot_ul  = 4u,
        .max_active_ues       = GNB_MAX_UES,
        .dl_max_layers        = 1u,
        .ul_max_layers        = 1u,
        .peer_min_k1_slots    = 3u,    /* OAI's UE asserts below 3     */
        .target_bler_pct      = 10u,
        .ul_min_grant_bytes   = 8u,    /* a BSR plus a short segment   */
        .ul_first_grant_bytes = 100u,  /* Msg5 / a NAS message, whole  */
        .msg3_rb_start        = 0u,
        .msg3_rb_size         = 8u,
        .msg3_mcs             = 1u,
        .harq_max_retx        = 3u,
        .msg3_max_retx        = 3u,
        .msg3_rar_tpc         = 3u,
        .msg3_retx_tpc        = 1u,
        .olla_step_down_q4    = 8u,
        .harq_feedback_slot_tolerance = 1u,
        .msg3_abandon_margin_ms = 32u,
        .ue_idle_reap_frames = 800u,
        .srs_rank_threshold_db = 10u,
        .snr_cqi_floor_db = -6,
        .snr_cqi_slope_num = 10u,
        .snr_cqi_slope_den = 19u,
        .ul_snr_mcs_backoff = 2u,
        .ul_crc_promote_min_ok = 9u,
        .ul_crc_promote_max_fail_pct = 10u,
        .ul_crc_promote_mcs = 4u,
        .cell_pf_ewma_alpha_q16 = 66u, .cell_pf_beta_q8 = 256u, .sched_candidates_per_slot = 16u, .mu_chan_corr_max_q8 = 179u,
        .cell_pf_rate_probe_prb_divisor = 4u,
        .qos_priority_weight_step = 1u,
        .qos_pdb_urgency_divisor = 4u,
        .qos_gbr_deficit_multiplier = 2u,
        .ta_command_min_interval_frames = 20u,
        .ul_initial_mcs = 0u,
        .qos_urgency_base = 16u,
        .sched_policy = GNB_SCHED_POLICY_QOS, .max_pucchs_per_slot = 128u,
        .dl_retx_priority_bonus = 1ull << 40,
        .ul_sr_priority_bonus = 1ull << 40,
        .ul_retx_priority_bonus = 1ull << 48,
    };
    gnb_sched_policy_set(&pol);

    struct gnb_radio_cfg radio = {
        .pucch_ded_prb            = 8u,
        .pucch_ded_sym            = 13u,
        .pucch_csi_prb            = 0u,
        .pucch_csi_nrof_prb       = 3u,
        .csi_rs_offset_slots      = 5u,
        .csi_rs_period_slots      = 40u,
        .csi_rs_symbol            = 8u,
        .csi_report_offset        = 19u,
        .csi_report_period        = 40u,
        .sr_period_slots          = 40u,
        .pusch_tda_count          = 1u,
        .pusch_tda_k2             = {6u},
        .ra_response_window_slots = 20u,
        .ra_cont_resol_timer_ms   = 64u,   /* sf64                     */
        .pucch_resource_common    = 0u,
        /* The CSI-RS resource the RRCSetup would tell the UE to
         * measure: two ports (nrofPorts index 1 = p2), fd-CDM2,
         * density one, the 6-bit "other" frequency-domain alternative.
         * TS 38.211 Table 7.4.1.5.3-1 puts that at row 3. */
        .csi_rs_nrof_ports        = 1u,
        .csi_rs_cdm_type          = 1u,
        .csi_rs_density           = 2u,
        .csi_rs_freq_domain_row   = 0u,
        .csi_rs_freq_domain_bitmap = 1u,
        .csi_rs_nrof_rbs          = 64u,
    };
    radio = test_reference_radio_config();
    gnb_radio_cfg_set(&radio);
    CHECK(gnb_sched_policy_ready());
    CHECK(gnb_radio_cfg_ready());
}

/* The refusal is the whole point of removing the defaults, so it is
 * tested: a scheduler reset with nothing pushed must DECLINE to
 * schedule rather than serve on zeros, and a half-filled push must be
 * rejected whole rather than leave a cell that looks configured. */
static void test_unconfigured_refuses(void)
{
    /* Admission is bounded by the configured UE capacity; the UE table
     * must be open for the refusal under test to be the scheduler's. */
    (void)gnb_capacity_set_max_ues(GNB_MAX_UES);
    gnb_sched_policy_set(NULL);
    gnb_radio_cfg_set(NULL);
    CHECK(!gnb_sched_policy_ready());
    CHECK(!gnb_radio_cfg_ready());

    static struct gnb_sched s; gnb_sched_reset(&s);
    CHECK(s.unconfigured == 1);
    CHECK(s.dl_max_layers == 0 && s.max_ues_per_slot_dl == 0);

    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4600, 0);
    CHECK(u != NULL);
    uint8_t nas[42]; memset(nas, 0xAB, sizeof(nas));
    struct gnb_dl_alloc dl;
    CHECK(gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4600, .lcid = 1, .sdu = nas, .sdu_len = sizeof(nas), .sfn = 100, .slot = 1, .k1 = 5, .layers = /*layers*/1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &dl) == 0);
    CHECK(!dl.valid);
    if (u) gnb_ul_on_bsr(u, 0, 100);
    struct gnb_ul_alloc ul;
    CHECK(gnb_sched_ul(&s, 0x4600, 101, 1, 106, &ul) == 0);
    CHECK(!ul.valid);

    /* Half a policy still LOOKS configured, which is the state that hid
     * dl_max_layers=1 for a whole campaign. Refused whole. */
    struct gnb_sched_policy partial = { .dl_max_layers = 2u };
    gnb_sched_policy_set(&partial);
    CHECK(!gnb_sched_policy_ready());

    /* And a radio configuration naming a contention-resolution timer the
     * cell cannot broadcast: TS 38.331 enumerates sf8 to sf64 in steps
     * of 8 subframes, so 200 ms is not a stricter choice, it is not a
     * choice at all. */
    struct gnb_radio_cfg bad = {
        .pucch_csi_nrof_prb = 3u, .csi_rs_period_slots = 40u,
        .csi_report_period = 40u,
        .pusch_tda_count = 1u, .pusch_tda_k2 = {6u},
        .ra_response_window_slots = 20u,
        .ra_cont_resol_timer_ms = 200u,
    };
    gnb_radio_cfg_set(&bad);
    CHECK(!gnb_radio_cfg_ready());

    /* An invalid live replacement clears the previous profile rather than
     * continuing on stale operational values. */
    test_cell_configure();
    struct gnb_radio_cfg bad_update = test_reference_radio_config();
    bad_update.common_pdcch_start_symbol = 14u;
    gnb_radio_cfg_set(&bad_update);
    CHECK(!gnb_radio_cfg_ready());

    test_cell_configure();
    struct gnb_sched_policy bad_policy;
    gnb_sched_policy_get(&bad_policy);
    bad_policy.ul_retx_priority_bonus = bad_policy.ul_sr_priority_bonus;
    gnb_sched_policy_set(&bad_policy);
    CHECK(!gnb_sched_policy_ready());

    test_cell_configure();          /* leave the cell usable again */
    printf("  unconfigured: reset refuses, partial pushes rejected: ok\n");
}

static void test_rv_seq(void) {
    CHECK(gnb_rv_seq(0) == 0); CHECK(gnb_rv_seq(1) == 2);
    CHECK(gnb_rv_seq(2) == 3); CHECK(gnb_rv_seq(3) == 1);
    CHECK(gnb_rv_seq(4) == 0); /* wraps */
    printf("  rv sequence 0,2,3,1: ok\n");
}

static void test_harq_ndi(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4601, 1);
    CHECK(u != NULL);

    /* First 16 new TBs should each take a fresh pid at NDI=0 (matches the
     * reference VNF that the UE decodes). */
    for (int i = 0; i < 16; i++) {
        int pid = gnb_harq_pick_new(u, GNB_DL);
        CHECK(pid == i);
        uint8_t ndi = gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, 0, 0, 5, 1,
                                      (const uint8_t*)"x", 1, 100, 1);
        CHECK(ndi == 0);
    }
    /* All processes are live: fail closed rather than overwrite an
     * unacknowledged TB. Once ACK frees pid 0, reuse toggles NDI. */
    int pid = gnb_harq_pick_new(u, GNB_DL);
    CHECK(pid == -1);
    gnb_harq_dl_ack(u, 0u);
    pid = gnb_harq_pick_new(u, GNB_DL);
    CHECK(pid == 0);
    uint8_t ndi = gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, 0, 0, 5, 1, (const uint8_t*)"y", 1, 200, 1);
    CHECK(ndi == 1);
    printf("  ndi: exhaustion fails closed; ACK reuse toggles to 1: ok\n");
}

static void test_harq_ack_nack_retx(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4602, 2);
    int pid = gnb_harq_pick_new(u, GNB_DL);
    gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, 5, 0, 4, 1, (const uint8_t*)"abcd", 4, 10, 3);

    /* NACK -> retransmission with RV 2, then 3, then 1, then dropped. */
    gnb_harq_dl_nack(u, (uint8_t)pid);
    CHECK(gnb_harq_pick_retx(u, GNB_DL) == pid);
    CHECK(gnb_harq_retx(u, GNB_DL, (uint8_t)pid, 11, 0) == 2);
    gnb_harq_dl_nack(u, (uint8_t)pid);
    CHECK(gnb_harq_retx(u, GNB_DL, (uint8_t)pid, 12, 0) == 3);
    gnb_harq_dl_nack(u, (uint8_t)pid);
    CHECK(gnb_harq_retx(u, GNB_DL, (uint8_t)pid, 13, 0) == 1);
    gnb_harq_dl_nack(u, (uint8_t)pid);
    CHECK(gnb_harq_retx(u, GNB_DL, (uint8_t)pid, 14, 0) == -1); /* maxHARQ-Tx */

    /* ACK frees the process. */
    int pid2 = gnb_harq_pick_new(u, GNB_DL);
    gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid2, 5, 0, 4, 1, (const uint8_t*)"efgh", 4, 20, 1);
    gnb_harq_dl_ack(u, (uint8_t)pid2);
    CHECK(gnb_harq_pick_retx(u, GNB_DL) == -1);
    printf("  ack/nack: RV 2,3,1 then drop; ack frees: ok\n");
}

/* Two transport blocks in one process (TS 38.211 Table 7.3.1.3-1,
 * TS 38.213 9.1.3.1): each block has its own NDI, RV and HARQ-ACK bit;
 * the process retransmits only the block that was not acknowledged and
 * frees once both are. */
static void test_harq_two_blocks(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4603, 3);
    int pid = gnb_harq_pick_new(u, GNB_DL);
    CHECK(gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, 5, 0, 4, 1, (const uint8_t*)"abcd", 4, 10, 3) == 0);
    CHECK(gnb_harq_new_tx2(u, (uint8_t)pid, 7, 4, 4, (const uint8_t*)"wxyz", 4) == 0);   /* NDI 0 first */
    const struct gnb_harq_proc *h = &u->dl[pid];
    CHECK(h->n_tb == 2 && h->tb2_len == 4 && memcmp(h->tb + h->tb_len, "wxyz", 4) == 0);
    CHECK(h->mcs2 == 7 && h->layers == 4 && h->layers2 == 4 && h->rv2 == 0);
    /* Two bits in the codebook of slot 10.5 at DAI 0. */
    gnb_harq_dl_expect_fb(u, (uint8_t)pid, 10, 5, 0, 2);
    CHECK(gnb_harq_dl_fb_count(u, 10, 5) == 1 && gnb_harq_dl_fb_bits(u, 10, 5) == 2);
    CHECK(gnb_harq_dl_pending(u, (uint8_t)pid) == 2);
    /* A second PDSCH acknowledging in the same slot at DAI 1 takes bits 2 and 3. */
    int pid2 = gnb_harq_pick_new(u, GNB_DL);
    gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid2, 5, 0, 4, 1, (const uint8_t*)"efgh", 4, 10, 3);
    gnb_harq_new_tx2(u, (uint8_t)pid2, 5, 2, 3, (const uint8_t*)"ijkl", 4);
    gnb_harq_dl_expect_fb(u, (uint8_t)pid2, 10, 5, 1, 2);
    CHECK(gnb_harq_dl_fb_bits(u, 10, 5) == 4);
    uint8_t tb = 9;
    CHECK(gnb_harq_dl_pid_for_fb_bit(u, 10, 5, 0, &tb) == pid && tb == 0);
    CHECK(gnb_harq_dl_pid_for_fb_bit(u, 10, 5, 1, &tb) == pid && tb == 1);
    CHECK(gnb_harq_dl_pid_for_fb_bit(u, 10, 5, 3, &tb) == pid2 && tb == 1);
    CHECK(gnb_harq_dl_pid_for_fb_bit(u, 10, 5, 4, &tb) == -1);
    /* Block 1 acknowledged, block 2 not: the process waits for both
     * bits, then owes a retransmission of block 2 alone. */
    gnb_harq_dl_tb_ack(u, (uint8_t)pid, 0, 1);
    CHECK(h->state == GNB_HARQ_TX && gnb_harq_dl_pending(u, (uint8_t)pid) == 1);
    gnb_harq_dl_tb_ack(u, (uint8_t)pid, 1, 0);
    CHECK(h->state == GNB_HARQ_NACKED && h->tb_nack[0] == 0 && h->tb_nack[1] == 1);
    CHECK(gnb_harq_pick_retx(u, GNB_DL) == pid);
    CHECK(gnb_harq_retx(u, GNB_DL, (uint8_t)pid, 11, 0) == 2);          /* block 2's RV */
    CHECK(h->tb_sent[0] == 0 && h->tb_sent[1] == 1 && h->rv2 == 2 && h->rv == 0);
    gnb_harq_dl_expect_fb(u, (uint8_t)pid, 11, 5, 0, 2);
    CHECK(gnb_harq_dl_pending(u, (uint8_t)pid) == 1);                    /* only the sent block */
    /* The UE reports a NACK for the absent block (TS 38.213 9.1.3.1):
     * it is not a block of the process and changes nothing. */
    gnb_harq_dl_tb_ack(u, (uint8_t)pid, 0, 0);
    CHECK(h->state == GNB_HARQ_TX);
    gnb_harq_dl_tb_ack(u, (uint8_t)pid, 1, 1);
    CHECK(h->state == GNB_HARQ_IDLE && h->n_tb == 0 && h->tb_len == 0 && h->tb2_len == 0);
    /* Reuse toggles both NDIs. */
    CHECK(gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, 5, 0, 4, 1, (const uint8_t*)"abcd", 4, 12, 3) == 1);
    CHECK(gnb_harq_new_tx2(u, (uint8_t)pid, 7, 4, 4, (const uint8_t*)"wxyz", 4) == 1);
    /* A missing report NACKs every outstanding block; both go out again. */
    gnb_harq_dl_expect_fb(u, (uint8_t)pid, 12, 5, 0, 2);
    gnb_harq_dl_nack(u, (uint8_t)pid);
    CHECK(h->state == GNB_HARQ_NACKED && h->tb_nack[0] && h->tb_nack[1]);
    CHECK(gnb_harq_retx(u, GNB_DL, (uint8_t)pid, 13, 0) == 2 && h->tb_sent[0] && h->tb_sent[1] && h->rv2 == 2);
    printf("  two blocks: per-block ack, lone retransmission, codebook bits: ok\n");
}

/* The uplink rank from the SRS channel matrix (SCF 3.4.10.1 I/Q report,
 * 32-bit samples, one PRG): two orthogonal ports give rank 2 and the
 * balanced two-layer precoder; two identical ports give rank 1; a
 * four-port channel with two strong ports gives rank 2 on that pair
 * (Table 6.3.1.5-5); no power measures nothing. */
static void put_sample(uint8_t *s, int16_t i, int16_t q) {
    s[0] = (uint8_t)i; s[1] = (uint8_t)(i >> 8); s[2] = (uint8_t)q; s[3] = (uint8_t)(q >> 8);
}
static void test_srs_rank(void) {
    uint8_t rep[9 + 4 * 4 * 4];
    struct srs_meas m;
    /* head: iqRepr 1 (32-bit), Ng, Nu, (Nprg high half unused), Nprg */
    memset(rep, 0, sizeof(rep));
    rep[0] = 1; rep[1] = 2; rep[3] = 2; rep[7] = 1;
    /* H = 1000 * I: two orthogonal eigenmodes of equal power. */
    put_sample(rep + 9 + 0 * 4, 1000, 0); put_sample(rep + 9 + 1 * 4, 0, 0);
    put_sample(rep + 9 + 2 * 4, 0, 0);    put_sample(rep + 9 + 3 * 4, 1000, 0);
    memset(&m, 0, sizeof(m));
    CHECK(gnb_srs_parse_iq_report(rep, 9 + 4 * 4, &m) == 0);
    CHECK(m.valid && m.rank_measured && m.rank == 2);
    CHECK(m.tpmi == 0);                       /* equal layer gains: W0 = I/sqrt2 */
    /* H with identical rows: one eigenmode. */
    put_sample(rep + 9 + 2 * 4, 1000, 0); put_sample(rep + 9 + 3 * 4, 0, 0);
    memset(&m, 0, sizeof(m));
    CHECK(gnb_srs_parse_iq_report(rep, 9 + 4 * 4, &m) == 0);
    CHECK(m.rank_measured && m.rank == 1);
    /* A second port 20 dB down: below the 10 dB threshold, rank 1. */
    put_sample(rep + 9 + 2 * 4, 0, 0); put_sample(rep + 9 + 3 * 4, 100, 0);
    memset(&m, 0, sizeof(m));
    CHECK(gnb_srs_parse_iq_report(rep, 9 + 4 * 4, &m) == 0);
    CHECK(m.rank_measured && m.rank == 1 && m.tpmi == 0);
    /* Four UE ports over two gNB antennas: ports 1 and 3 strong and
     * orthogonal, 0 and 2 weak: rank 2 on the pair (1,3) = TPMI 4. */
    rep[1] = 2; rep[3] = 4;
    for (unsigned k = 0; k < 8; k++) put_sample(rep + 9 + k * 4, 0, 0);
    put_sample(rep + 9 + (1 * 2 + 0) * 4, 1000, 0);   /* H[1][0] */
    put_sample(rep + 9 + (3 * 2 + 1) * 4, 0, 900);    /* H[3][1] */
    put_sample(rep + 9 + (0 * 2 + 0) * 4, 30, 0);
    put_sample(rep + 9 + (2 * 2 + 1) * 4, 0, 30);
    memset(&m, 0, sizeof(m));
    CHECK(gnb_srs_parse_iq_report(rep, 9 + 2 * 4 * 4, &m) == 0);
    CHECK(m.rank_measured && m.rank == 2 && m.tpmi == 4);
    /* No power: nothing measured, the one-layer default stays. */
    for (unsigned k = 0; k < 8; k++) put_sample(rep + 9 + k * 4, 0, 0);
    memset(&m, 0, sizeof(m));
    CHECK(gnb_srs_parse_iq_report(rep, 9 + 2 * 4 * 4, &m) == 0);
    CHECK(m.valid && !m.rank_measured && m.rank == 1);
    /* Four ports over four antennas, orthogonal, amplitudes 1000, 900,
     * 800, 700 (all within the threshold): rank 4. Every entry of Table
     * 6.3.1.5-7 has the same determinant; the Hadamard entry (TPMI 3)
     * gives all four layers the same gain, which the port selection
     * (TPMI 0) and the pairwise entries (TPMI 1, 2) do not. A
     * nonCoherent UE can only be told TPMI 0, a partially coherent one
     * 0..2 (TS 38.212 Table 7.3.1.1.2-2). */
    {   uint8_t r4[9 + 4 * 4 * 4];
        memset(r4, 0, sizeof(r4));
        r4[0] = 1; r4[1] = 4; r4[3] = 4; r4[7] = 1;
        const int16_t amp[4] = { 1000, 900, 800, 700 };
        for (unsigned u = 0; u < 4; u++) put_sample(r4 + 9 + (u * 4 + u) * 4, amp[u], 0);
        memset(&m, 0, sizeof(m));
        CHECK(gnb_srs_parse_iq_report_subset(r4, sizeof(r4), GNB_UL_CB_FULLY, &m) == 0);
        CHECK(m.rank_measured && m.rank == 4 && m.tpmi == 3);
        memset(&m, 0, sizeof(m));
        CHECK(gnb_srs_parse_iq_report_subset(r4, sizeof(r4), GNB_UL_CB_NONCOH, &m) == 0);
        CHECK(m.rank == 4 && m.tpmi == 0);
        memset(&m, 0, sizeof(m));
        CHECK(gnb_srs_parse_iq_report_subset(r4, sizeof(r4), GNB_UL_CB_PARTIAL, &m) == 0);
        CHECK(m.rank == 4 && m.tpmi <= 2);
        /* Three layers (three antennas). Ports 0, 1, 2 on an antenna
         * each, port 3 silent: the port selection TPMI 0 of Table
         * 6.3.1.5-6. */
        uint8_t r3[9 + 3 * 4 * 4];
        memset(r3, 0, sizeof(r3));
        r3[0] = 1; r3[1] = 3; r3[3] = 4; r3[7] = 1;
        for (unsigned u = 0; u < 3; u++) put_sample(r3 + 9 + (u * 3 + u) * 4, 1000, 0);
        memset(&m, 0, sizeof(m));
        CHECK(gnb_srs_parse_iq_report_subset(r3, sizeof(r3), GNB_UL_CB_FULLY, &m) == 0);
        CHECK(m.rank_measured && m.rank == 3 && m.tpmi == 0);
        /* Port 2 sees port 0's channel, port 3 the third antenna: ports
         * 0,1,2 alone span two dimensions (TPMI 0 has no third layer),
         * TPMI 1 adds ports 0 and 2 in phase on the first layer, TPMI 2
         * cancels them. */
        memset(r3 + 9, 0, sizeof(r3) - 9);
        put_sample(r3 + 9 + (0 * 3 + 0) * 4, 1000, 0);
        put_sample(r3 + 9 + (1 * 3 + 1) * 4, 1000, 0);
        put_sample(r3 + 9 + (2 * 3 + 0) * 4, 1000, 0);
        put_sample(r3 + 9 + (3 * 3 + 2) * 4, 1000, 0);
        memset(&m, 0, sizeof(m));
        CHECK(gnb_srs_parse_iq_report_subset(r3, sizeof(r3), GNB_UL_CB_PARTIAL, &m) == 0);
        CHECK(m.rank == 3 && m.tpmi == 1);
    }
    printf("  srs rank: eigenmodes within the threshold, precoder choice: ok\n");
}

/* A transmission the slot could not carry is not a verdict of the link:
 * a held new transmission goes out as the first one (RV 0, nothing
 * counted, no outer-loop step); a cancelled retransmission is owed again
 * with the RV it would have had; a cancelled uplink grant leaves the
 * process, its NDI and the demand as they were (TS 38.321 5.3.2.2 /
 * 5.4.2.1: the UE compares the NDI with the previous DCI it received). */
static void test_harq_hold_cancel(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4609, 9);
    gnb_link_on_cqi(u, 9);
    struct gnb_dl_alloc da;
    uint8_t sdu[40]; memset(sdu, 0x11, sizeof(sdu));
    CHECK(gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4609, .lcid = 4, .sdu = sdu, .sdu_len = sizeof(sdu), .sfn = 10, .slot = 1, .k1 = 2, .layers = 1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &da) == 1 && !da.is_retx);
    const uint32_t nacks = u->link.dl_nacks; const int olla = u->link.ol_offset_q4;
    gnb_harq_dl_hold(u, da.pid);
    CHECK(u->link.dl_nacks == nacks && u->link.ol_offset_q4 == olla);
    CHECK(gnb_harq_pick_retx(u, GNB_DL) == da.pid);
    struct gnb_dl_alloc d2;
    CHECK(gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4609, .lcid = 4, .sdu = NULL, .sdu_len = 0u, .sfn = 10, .slot = 2, .k1 = 2, .layers = 1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &d2) == 1);
    CHECK(d2.is_retx && d2.was_unsent && d2.pid == da.pid);
    CHECK(d2.rv == 0u && d2.ndi == da.ndi && d2.tb_len == da.tb_len);
    /* held again through the cancel path: still the first transmission */
    gnb_harq_dl_retx_cancel(u, &d2);
    CHECK(gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4609, .lcid = 4, .sdu = NULL, .sdu_len = 0u, .sfn = 10, .slot = 3, .k1 = 2, .layers = 1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &d2) == 1 && d2.was_unsent && d2.rv == 0u);
    /* On the air now; a NACK, and the retransmission that finds no room
     * keeps RV 2 for the attempt that does go out. */
    gnb_harq_dl_nack(u, da.pid);
    CHECK(gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4609, .lcid = 4, .sdu = NULL, .sdu_len = 0u, .sfn = 10, .slot = 4, .k1 = 2, .layers = 1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &d2) == 1 && !d2.was_unsent && d2.rv == 2u);
    gnb_harq_dl_retx_cancel(u, &d2);
    CHECK(gnb_harq_pick_retx(u, GNB_DL) == da.pid);
    CHECK(gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4609, .lcid = 4, .sdu = NULL, .sdu_len = 0u, .sfn = 10, .slot = 5, .k1 = 2, .layers = 1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &d2) == 1 && d2.rv == 2u);
    gnb_harq_dl_ack(u, da.pid);

    /* Uplink: grant, cancel, grant again -> same process, same NDI, the
     * SR still pending in between. */
    gnb_ul_on_sr(u, 20, 1);
    struct gnb_ul_alloc ua, ub;
    CHECK(gnb_sched_ul(&s, 0x4609, 20, 8, 106, &ua) == 1 && !ua.is_retx);
    CHECK(u->ul_demand.sr_pending == 0u);
    gnb_sched_ul_cancel(&s, 0x4609, &ua);
    CHECK(u->ul_demand.sr_pending == 1u && u->ul_demand.granted_unfulfilled == 0u);
    CHECK(u->ul[ua.pid].state == GNB_HARQ_IDLE);
    CHECK(gnb_sched_ul(&s, 0x4609, 20, 9, 106, &ub) == 1 && ub.pid == ua.pid && ub.ndi == ua.ndi && ub.rv == 0u);
    /* A failed CRC, the retransmission cancelled once: RV 2 both times. */
    gnb_harq_ul_crc(u, ub.pid, 0);
    CHECK(gnb_sched_ul(&s, 0x4609, 21, 8, 106, &ua) == 1 && ua.is_retx && ua.rv == 2u);
    gnb_sched_ul_cancel(&s, 0x4609, &ua);
    CHECK(gnb_sched_ul(&s, 0x4609, 21, 9, 106, &ua) == 1 && ua.is_retx && ua.rv == 2u);
    printf("  hold / cancel leave RV, NDI, counts and the outer loop alone: ok\n");
}

/* A HARQ-ACK codebook of several PDSCHs arrives bit by bit (the UCI
 * indication is unpacked one bit at a time): each bit belongs to the
 * PDSCH that was given that position when it was scheduled (TS 38.213
 * 9.1.3.1), whether or not an earlier bit has already freed its process. */
static void test_harq_codebook_bits(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x460a, 10);
    int pid[4];
    for (unsigned k = 0; k < 4u; k++) {
        pid[k] = gnb_harq_pick_new(u, GNB_DL);
        CHECK(pid[k] >= 0);
        gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid[k], 5, 0, 4, 4, (const uint8_t *)"data", 4, 10, (uint8_t)k);
        gnb_harq_dl_expect_fb(u, (uint8_t)pid[k], 11, 8, (uint8_t)k, 1u);
    }
    CHECK(gnb_harq_dl_fb_bits(u, 11, 8) == 4u);
    for (unsigned bit = 0; bit < 4u; bit++) {
        uint8_t tb = 9;
        const int got = gnb_harq_dl_pid_for_fb_bit(u, 11, 8, bit, &tb);
        CHECK(got == pid[bit] && tb == 0u);
        if (got >= 0) gnb_harq_dl_tb_ack(u, (uint8_t)got, tb, 1);   /* frees the process before the next bit */
    }
    for (unsigned k = 0; k < 4u; k++) CHECK(u->dl[pid[k]].state == GNB_HARQ_IDLE);
    CHECK(gnb_harq_dl_pid_for_fb_bit(u, 11, 8, 4u, NULL) == -1);
    printf("  codebook bits keep their PDSCH as earlier bits resolve: ok\n");
}

static void test_ul_demand(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4603, 3);

    /* SR -> small grant. */
    gnb_ul_on_sr(u, 100, 2);
    CHECK(gnb_ul_grant_bytes(&s, u) == s.ul_min_grant_bytes);

    /* BSR supersedes SR: grant the reported buffer. */
    gnb_ul_on_bsr(u, 0, 42);
    CHECK(u->ul_demand.sr_pending == 0);
    CHECK(gnb_ul_grant_bytes(&s, u) == 42);

    /* After granting, don't double-grant the same bytes. */
    u->ul_demand.granted_unfulfilled = 42;
    CHECK(gnb_ul_grant_bytes(&s, u) == 0);

    /* PUSCH arrives: consume the buffer. */
    gnb_ul_on_pusch_rx(u, 42);
    CHECK(u->ul_demand.pending_bytes == 0);
    CHECK(gnb_ul_grant_bytes(&s, u) == 0);
    printf("  sr/bsr demand + grant accounting: ok\n");
}

static void test_link_mcs(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4604, 4);
    CHECK(gnb_link_dl_mcs(u) == 0);        /* unknown CQI -> robust */
    gnb_link_on_cqi(u, 9);
    /* TS 38.214 Table 5.2.2.1-2: CQI 9 is "16QAM 616", i.e. Qm x R =
     * 4 x 616. Table 5.1.3.1-1 carries exactly that pair at MCS 15, and
     * MCS 16 (4 x 658) is already above it -- so the efficiency-matched
     * answer is 15, derived by mac_mcs_from_cqi over both tables.
     *
     * This assertion used to read 18, which is 64QAM 466 = 6 x 466: a
     * 13% higher spectral efficiency than the UE reported it could
     * decode. It was asserting the hand-written table's error, so the
     * table and the test agreed with each other and neither with the
     * specification. */
    CHECK(gnb_link_dl_mcs(u) == 15);
    /* Outer loop backs off on a NACK run (each NACK is for a real TB). */
    for (int i = 0; i < 4; i++) {
        int pid = gnb_harq_pick_new(u, GNB_DL);
        gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, 15, 0, 4, 1, (const uint8_t*)"z", 1, 300, 1);
        gnb_harq_dl_nack(u, (uint8_t)pid);
    }
    CHECK(gnb_link_dl_mcs(u) < 15);
    printf("  cqi->mcs + outer-loop back-off: ok\n");
}

/* The outer loop's step sizes carry the configured target block error
 * rate. TS 38.214 fixes what a CQI index means and nothing about how a
 * gNB adapts around it, so the target is POLICY -- but it is policy that
 * has to be READ. It was set by gnb_sched_policy and then ignored, the
 * loop carrying its own literal, and that literal was used as
 * (100 - target) so the climb was gated on the NACK rate being under
 * ninety per cent rather than ten.
 *
 * The step ratio is what actually settles the loop: adding `up` on an
 * ACK and subtracting `down` on a NACK settles at up / (up + down), so
 * up = down * t / (100 - t) settles at t. down is 8 in Q4 (half an MCS
 * index), so t = 10 gives 1 -- exactly the step the loop used before --
 * and t = 20 gives 2. */
static void test_outer_loop_target(void) {
    /* `saved` is the configuration test_cell_configure() installed, not
     * a built-in default -- there is no longer any such thing -- so the
     * restore at the end puts back a value this file chose. */
    struct gnb_sched_policy saved; gnb_sched_policy_get(&saved);
    struct gnb_sched_policy pol = saved;
    static struct gnb_sched s;

    pol.target_bler_pct = 10u; gnb_sched_policy_set(&pol);
    gnb_sched_reset(&s);
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&s, 0x4606, 6);
    CHECK(u != NULL);
    gnb_harq_new_tx(u, GNB_DL, 0, 15, 0, 4, 1, (const uint8_t*)"a", 1, 10, 1);
    gnb_harq_dl_ack(u, 0);
    CHECK(u->link.ol_offset_q4 == 1);

    pol.target_bler_pct = 20u; gnb_sched_policy_set(&pol);
    gnb_sched_reset(&s);
    u = gnb_sched_ue_add(&s, 0x4607, 7);
    CHECK(u != NULL);
    gnb_harq_new_tx(u, GNB_DL, 0, 15, 0, 4, 1, (const uint8_t*)"a", 1, 10, 1);
    gnb_harq_dl_ack(u, 0);
    CHECK(u->link.ol_offset_q4 == 2);

    /* The back-off is the fixed half-MCS step either way. */
    gnb_harq_new_tx(u, GNB_DL, 1, 15, 0, 4, 1, (const uint8_t*)"a", 1, 11, 1);
    gnb_harq_dl_nack(u, 1);
    CHECK(u->link.ol_offset_q4 == 2 - 8);

    /* The offset stops where it no longer moves the MCS (0..28, TS 38.214
     * Table 5.1.3.1-1): however long the bad spell, recovery starts from
     * MCS 0, not from far below it. */
    gnb_link_on_cqi(u, 12);
    const int base = (int)gnb_link_dl_mcs(u) - (u->link.ol_offset_q4 >> 4);
    for (unsigned k = 0; k < 200u; k++) {
        gnb_harq_new_tx(u, GNB_DL, 2, 15, 0, 4, 1, (const uint8_t*)"a", 1, 12, 1);
        gnb_harq_dl_nack(u, 2);
    }
    CHECK(gnb_link_dl_mcs(u) == 0u);
    CHECK(u->link.ol_offset_q4 == -(base << 4));
    for (unsigned k = 0; k < 16u; k++) {
        gnb_harq_new_tx(u, GNB_DL, 3, 15, 0, 4, 1, (const uint8_t*)"a", 1, 13, 1);
        gnb_harq_dl_ack(u, 3);
    }
    CHECK(gnb_link_dl_mcs(u) >= 1u);

    gnb_sched_policy_set(&saved);
    printf("  outer loop: the configured target BLER sets the step: ok\n");
}

static void test_engine(void) {
    static struct gnb_sched s; gnb_sched_reset(&s);
    gnb_sched_ue_add(&s, 0x4605, 5);
    struct gnb_ue_ctx *u = gnb_sched_ue_by_rnti(&s, 0x4605);
    gnb_link_on_cqi(u, 7);

    /* DL: a 42B NAS SDU on SRB1 -> a valid allocation, NDI 0, RV 0. */
    struct gnb_dl_alloc dl;
    uint8_t nas[42]; memset(nas, 0xAB, sizeof(nas));
    int r = gnb_sched_dl(&s, &(const struct gnb_dl_ask){ .rnti = 0x4605, .lcid = 1, .sdu = nas, .sdu_len = sizeof(nas), .sfn = 100, .slot = 1, .k1 = 5, .layers = /*layers*/1u, .bwp_rb = 106, .spread = 1, .re_per_prb = 0u }, &dl);
    CHECK(r == 1); CHECK(dl.valid); CHECK(dl.ndi == 0); CHECK(dl.rv == 0);
    CHECK(dl.rb_size >= 1); CHECK(dl.tb_len == 42); CHECK(dl.tb != NULL);
    CHECK(dl.lcid == 1);

    /* UL: a BSR of 100B -> a grant sized to carry it. */
    gnb_ul_on_bsr(u, 0, 100);
    struct gnb_ul_alloc ul;
    r = gnb_sched_ul(&s, 0x4605, 101, 1, 106, &ul);
    CHECK(r == 1); CHECK(ul.valid); CHECK(ul.rv == 0);
    CHECK(ul.tb_bytes >= 100u);

    /* No further UL grant until the PUSCH is received. */
    r = gnb_sched_ul(&s, 0x4605, 102, 1, 106, &ul);
    CHECK(r == 0);
    printf("  engine dl/ul decisions: ok\n");
}

int main(void) {
    printf("test_gnb_ue_sched:\n");
    /* Refusal first, from the pristine unconfigured state; it configures
     * the cell on its way out so everything after it runs on a
     * configuration this file wrote down. */
    test_unconfigured_refuses();
    test_rv_seq();
    test_harq_ndi();
    test_harq_ack_nack_retx();
    test_harq_two_blocks();
    test_harq_hold_cancel();
    test_harq_codebook_bits();
    test_srs_rank();
    test_ul_demand();
    test_link_mcs();
    test_outer_loop_target();
    test_engine();
    gnb_up_shutdown();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
