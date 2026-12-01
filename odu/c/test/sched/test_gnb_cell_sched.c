/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_gnb_cell_sched.c - QoS/5QI/LCP, PUCCH, SRS/CSI, MIMO/beam, DRX,
 * and the multi-UE PF cell scheduler.
 */
#include "sched/gnb_cell_sched.h"
#include "sched/gnb_radio_cfg.h"
#include "up_api.h"
#include "../cell_fixture.h"

#include <stdio.h>
#include <string.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* Explicit test stimuli. Production UE admission does not synthesize
 * DRX or SRS configuration. */
static void test_drx_config(struct drx_cfg *c)
{
    memset(c, 0, sizeof(*c));
    c->configured = 1u;
    c->long_cycle_slots = 320u;
    c->short_cycle_slots = 40u;
    c->on_duration_slots = 20u;
    c->start_offset_slots = 0u;
    c->inactivity_slots = 20u;
    c->retx_slots_dl = 40u;
    c->retx_slots_ul = 40u;
    c->harq_rtt_sym_dl = 56u;
    c->harq_rtt_sym_ul = 56u;
    c->short_cycle_timer_cycles = 2u;
}

static void test_srs_config(struct srs_cfg *s)
{
    memset(s, 0, sizeof(*s));
    s->configured = 1u;
    s->resource_type = SRS_PERIODIC;
    s->n_ports = 1u; s->n_symbols = 1u; s->n_repetitions = 1u;
    s->start_sym = 13u;
    s->period_slots = 40u; s->offset_slots = 7u;
    s->comb = 2u;
}

/* THE TEST STATES ITS OWN CONFIGURATION.
 *
 * The scheduler holds no built-in policy and no built-in radio
 * resources: it starts unconfigured and refuses to serve. This file
 * exercises PUCCH placement, CSI occasions and the PF cell scheduler,
 * all of which read those resources, so it writes down the cell it is
 * testing instead of inheriting numbers from the library under test.
 *
 * A test stating its configuration is honest; a scheduler carrying it is
 * not, which is why CSI_RS_OFFSET_SLOTS below now resolves to a value
 * that appears in this file. */
static void configure_reference_cell(void)
{
    struct gnb_cell_params cell;
    gnb_up_config_t up_cfg = test_loopback_up_config();
    CHECK(gnb_up_init(&up_cfg) == 0);
    CHECK(test_reference_cell(&cell) == 0);
    CHECK(gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) == 0);
    CHECK(gnb_up_cell() != NULL);
    /* Explicit SRB1 LCP test policy; production receives this from Go. */
    qos_srb_defaults(1u, 0xffffffffu, 1000u);


    struct gnb_sched_policy pol = {
        .srb_max_mcs          = 9u,
        .poll_frames          = 4u,
        .max_ues_per_slot_dl  = 4u,
        .max_ues_per_slot_ul  = 4u,
        .max_active_ues       = GNB_MAX_UES,
        .dl_max_layers        = 1u,
        .ul_max_layers        = 1u,
        .peer_min_k1_slots    = 3u,
        .target_bler_pct      = 10u,
        .ul_min_grant_bytes   = 8u,
        .ul_first_grant_bytes = 100u,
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
        .pucch_csi_start_symbol   = 13u,
        .pucch_csi_num_symbols    = 1u,
        .pucch_max_code_rate      = 1u,
        .csi_rs_offset_slots      = 5u,
        .csi_rs_period_slots      = 40u,
        .csi_rs_symbol            = 8u,
        .csi_report_offset        = 19u,
        .csi_report_period        = 40u,
        .sr_period_slots          = 40u,
        .sr_offset_slots          = 8u,
        .sr_uci_bits              = 1u,
        .csi_rs_start_rb          = 0u,
        .common_pdcch_candidates  = 4u,
        .coreset1_id = 1u, .coreset1_freq_domain = 0x1fffe0000000ull, .coreset1_duration = 1u,
        .coreset1_n_cce = 16u, .ss5_al2_candidates = 2u, .dl_data_to_ul_ack_count = 8u,
        .dl_data_to_ul_ack = {6u, 7u, 8u, 9u, 10u, 11u, 12u, 13u},
        .dci11_bits = 48u, .dci11_tda_bits = 2u, .dci11_dai_bits = 2u, .dci11_k1_bits = 3u, .dci11_ap_bits = 4u,
        .dci01_bits = 45u, .dci01_tda_bits = 4u, .dci01_dai_bits = 2u, .dci01_prec_bits = 1u, .dci01_ap_bits = 3u,
        .dci01_dmrs_bits = 1u, .ul_transform_precoding = 1u,   /* SCF: disabled */
        .pusch_tda_count          = 1u,
        .pusch_tda_k2             = {6u},
        .ra_response_window_slots = 20u,
        .ra_cont_resol_timer_ms   = 64u,   /* sf64 */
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

/* ---- QoS ---------------------------------------------------------- */
static int stub_has_data_all(uint8_t lcid, void *arg) { (void)lcid; (void)arg; return 1; }
static int stub_has_data_lc2(uint8_t lcid, void *arg) { (void)arg; return lcid == 2; }
static int stub_has_data_drbs(uint8_t lcid, void *arg) { (void)arg; return lcid >= 4 && lcid <= 6; }

static void test_qos(void) {
    CHECK(qos_5qi(1)->resource_type == 1);   /* GBR voice */
    CHECK(qos_5qi(9)->resource_type == 0);   /* non-GBR default */
    CHECK(qos_5qi(82)->resource_type == 2);  /* delay-critical */
    CHECK(qos_5qi(200) == NULL);

    static struct qos_ctx q; memset(&q, 0, sizeof(q));
    qos_config_srbs(&q);
    /* SRB2 is explicit test setup, not a production fallback. */
    CHECK(qos_lch_config(&q, 2u, 0u, 3u, 0xffffffffu,
                         1000u, 0u, 0u, 0u, 0u) == 0);
    qos_lch_config(&q, 4, 1, 5, 1000, 100, 9, 1, 0, 0);   /* a DRB */
    /* LCP: SRB1 (priority 1) beats the DRB (priority 5). */
    CHECK(qos_lcp_pick(&q, stub_has_data_all, NULL) == 1);
    /* Only LCID2 has data -> pick SRB2. */
    CHECK(qos_lcp_pick(&q, stub_has_data_lc2, NULL) == 2);
    /* Token bucket: a finite-PBR DRB accrues then drains. */
    q.lch[4].bucket_bits = 0;
    qos_bucket_tick(&q, 10);   /* +1000kbps*10ms = 10000 bits */
    CHECK(q.lch[4].bucket_bits > 0);
    qos_lch_debit(&q, 4, 2000);   /* -16000 bits */
    CHECK(q.lch[4].bucket_bits < 0);
    CHECK(qos_ue_priority(&q) == 1);   /* SRB1 dominates */
    printf("  qos: 5qi table, LCP by priority, token bucket: ok\n");
}

/* TS 38.321 5.4.3.1.3: "Logical channels with equal applied priority
 * should be served equally." A plain ascending scan hands every round to
 * the lowest LCID of a tied group and starves the rest, so the winner
 * must rotate through the group. */
static void test_qos_equal_priority(void) {
    static struct qos_ctx q; memset(&q, 0, sizeof(q));
    qos_config_srbs(&q);
    for (uint8_t lc = 4; lc <= 6; lc++)
        qos_lch_config(&q, lc, 1, /*priority*/5, 1000, 100, 9, lc, 0, 0);
    /* Give all three the same positive bucket so only priority ties. */
    for (uint8_t lc = 4; lc <= 6; lc++) q.lch[lc].bucket_bits = 100000;

    int seen[7] = {0};
    for (int round = 0; round < 9; round++) {
        uint8_t lc = qos_lcp_pick(&q, stub_has_data_drbs, NULL);
        CHECK(lc >= 4 && lc <= 6);
        if (lc >= 4 && lc <= 6) seen[lc]++;
    }
    /* Nine rounds over three equal-priority channels: three each. */
    CHECK(seen[4] == 3 && seen[5] == 3 && seen[6] == 3);

    /* Rotation must NOT override priority: a higher-priority channel
     * still wins every round, no matter where the cursor sits. */
    qos_lch_config(&q, 4, 1, /*priority*/2, 1000, 100, 9, 4);
    q.lch[4].bucket_bits = 100000;
    for (int round = 0; round < 5; round++)
        CHECK(qos_lcp_pick(&q, stub_has_data_drbs, NULL) == 4);
    printf("  qos: equal priority served equally, priority still wins: ok\n");
}

/* TS 38.321 Table 6.2.1-1, "Values of LCID for DL-SCH": codepoint 0 is
 * "CCCH" and codepoints "1-32" are the "Identity of the logical channel
 * of DCCH, DTCH and multicast MTCH". 32 is one of those identities, so it
 * must be configurable; 33 is the "Extended logical channel ID field
 * (two-octet eLCID field)" codepoint and is not one. */
static int stub_has_data_lc32(uint8_t lcid, void *arg) { (void)arg; return lcid == 32; }

static void test_qos_top_lcid(void) {
    static struct qos_ctx q; memset(&q, 0, sizeof(q));
    CHECK(qos_lch_config(&q, 32, 3, /*priority*/4, 1000, 100, 9, 32) == 0);
    CHECK(qos_lch_priority(&q, 32) == 4);
    q.lch[32].bucket_bits = 100000;
    CHECK(qos_lcp_pick(&q, stub_has_data_lc32, NULL) == 32);
    /* One past the identities the table lists is still refused. */
    CHECK(qos_lch_config(&q, 33, 3, 4, 1000, 100, 9, 33) == -1);
    printf("  qos: LCID 32 is a configurable logical channel: ok\n");
}

/* ---- PUCCH -------------------------------------------------------- */
static void test_pucch(void) {
    static struct gnb_pucch_pool p; gnb_pucch_init(&p, 106, 40, /*pucch-ResourceCommon*/0);
    CHECK(p.n_common == 1);   /* index 0 reserved; dedicated indices are > 0 */
    struct pucch_grant g;
    /* COMMON regime (TS 38.213 9.2.1, Table 9.2.1-1 row 0: F0, symbols
     * 12-13, RB offset 0, CS set {0,3}): PDSCH at slot 1 + k1 6, PDCCH
     * first CCE 0 of 8, PRI 0 -> r_PUCCH 0 -> PRB 0, CS 0, hop to the
     * far edge of the 106-RB initial UL BWP. */
    CHECK(gnb_pucch_harq(&p, 0x4601, 0, 8, 0, 1, 100, 1, 6, &g) == 0);
    CHECK(g.valid); CHECK(g.slot == 7);
    CHECK(g.format == PUCCH_F0 && g.start_sym == 12 && g.n_sym == 2);
    CHECK(g.prb == 0 && g.init_cs == 0);
    CHECK(g.freq_hop == 1 && g.second_hop_prb == 105);
    /* r_PUCCH = floor(2*4/8) + 2*1 = 3 -> PRB floor(3/2)=1, CS set[3%2]=3. */
    CHECK(gnb_pucch_harq(&p, 0x4601, 4, 8, 1, 1, 100, 1, 6, &g) == 0);
    CHECK(g.prb == 1 && g.init_cs == 3 && g.second_hop_prb == 104);
    /* r_PUCCH >= 8 mirrors the edges: r = 0 + 2*4 = 8 -> first hop far edge. */
    CHECK(gnb_pucch_harq(&p, 0x4601, 0, 8, 4, 1, 100, 1, 6, &g) == 0);
    CHECK(g.prb == 105 && g.second_hop_prb == 0 && g.init_cs == 0);
    /* DEDICATED regime: the UE's configured format-0 resource (PRB 8,
     * symbol 13, 1 symbol) serves SR and HARQ-ACK set 0. */
    int sr = gnb_pucch_alloc_sr(&p, 0x4601, 1u);
    CHECK(sr > 0);
    CHECK(gnb_pucch_sr(&p, 0x4601, sr, 100, 7, &g) == 0);
    CHECK(g.valid && g.sr == 1 && g.prb == PUCCH_DED_PRB && g.start_sym == PUCCH_DED_SYM && g.n_sym == 1);
    CHECK(gnb_pucch_harq_dedicated(&p, 0x4601, sr, 1, 100, 9, &g) == 0);
    CHECK(g.format == PUCCH_F0 && g.n_prb == 0);
    /* TS 38.213 9.2.5.2 on the fixture's format-2 resource (3 PRBs, one
     * symbol): 3 x 8 x 1 x 2 x r bits -- at zeroDot15 7 bits (7 <= 7.2,
     * 8 > 7.2), at zeroDot35 11 (12 bits take a 6-bit CRC: 18 > 16.8),
     * two symbols at zeroDot35 22 (22 + 11 = 33 <= 33.6). */
    CHECK(gnb_pucch_f2_max_uci_bits(3, 1, 1) == 7);
    CHECK(gnb_pucch_f2_max_uci_bits(3, 1, 3) == 11);
    CHECK(gnb_pucch_f2_max_uci_bits(3, 2, 3) == 22);
    CHECK(gnb_pucch_f2_max_uci_bits(0, 1, 3) == 0 && gnb_pucch_f2_max_uci_bits(3, 1, 7) == 0);
    /* A codebook above two bits lands on the format-2 resource of set 1
     * (TS 38.213 9.2.1). */
    CHECK(gnb_pucch_harq_dedicated(&p, 0x4601, sr, 3, 100, 9, &g) == 0);
    /* ... on this UE's block: C-RNTI 0x4601 mod 2 blocks = 1, one stride up;
     * another UE of block 0 sits on the configured PRB. */
    CHECK(g.format == PUCCH_F2 && g.n_prb == PUCCH_CSI_NROF_PRB);
    CHECK(g.prb == PUCCH_CSI_PRB + gnb_radio_cfg_active()->pucch_csi_prb_stride);
    CHECK(gnb_pucch_f2_prb_for_rnti(0x4600) == PUCCH_CSI_PRB);
    /* UEs of one block report CSI in different uplink slots of the period;
     * the first takes the configured offset. */
    CHECK(gnb_csi_report_offset_for_rnti(0x4600 - 0x4600 % 4) != gnb_csi_report_offset_for_rnti(0x4600 - 0x4600 % 4 + 4));
    CHECK(g.n_harq_bits == 3 && g.start_sym == 13 && g.n_sym == 1);
    CHECK(gnb_pucch_harq_dedicated(&p, 0x4601, sr, 1, 100, 9, &g) == 0);
    CHECK(g.valid && g.n_harq_bits == 1 && g.prb == PUCCH_DED_PRB && g.slot == 9 && g.freq_hop == 0);
    /* TS 38.213 9.2.4: the occasion is where the absolute slot is
     * congruent to the CONFIGURED offset modulo the periodicity -- the
     * one value the RRCSetup signals and the scheduler arms. UEs are
     * told apart on that occasion by cyclic shift (TS 38.211
     * 6.3.2.2.2), not by being spread over different offsets. */
    { const uint16_t off = gnb_pucch_sr_offset();
      CHECK(off == gnb_radio_cfg_active()->sr_offset_slots);
      CHECK(gnb_pucch_is_sr_occasion_ue(off, off));
      CHECK(gnb_pucch_is_sr_occasion_ue(
          off + gnb_radio_cfg_active()->sr_period_slots, off));
      CHECK(!gnb_pucch_is_sr_occasion_ue(off + 1u, off));
      const int sr2 = gnb_pucch_alloc_sr(&p, 0x4602, 1u);
      CHECK(sr2 > 0 && gnb_pucch_f0_cs_of(0x4601) != gnb_pucch_f0_cs_of(0x4602));
      gnb_pucch_free_ue(&p, sr2); }
    gnb_pucch_free_ue(&p, sr);
    CHECK(gnb_pucch_harq_dedicated(&p, 0x4601, sr, 1, 100, 9, &g) != 0);
    printf("  pucch derivation + dedicated SR/HARQ + SR occasions: ok\n");
}

/* ---- SRS / CSI ---------------------------------------------------- */
static void test_srs_csi(void) {
    struct srs_cfg s; test_srs_config(&s);
    struct srs_grant g;
    /* SRS due at slot abs % 40 == offset 7. sfn 0 slot 7 -> abs 7. */
    CHECK(gnb_srs_due(&s, 0x4601, 0, 7, &g) == 1);
    CHECK(gnb_srs_due(&s, 0x4601, 0, 8, &g) == 0);
    /* The explicit configured resource is carried unchanged. A malformed
     * repetition/symbol combination is rejected rather than rewritten. */
    CHECK(g.n_rep == 1 && g.n_sym == 1);
    CHECK(g.period_slots == s.period_slots);
    CHECK(g.offset_slots == s.offset_slots);
    s.n_repetitions = 4; s.n_symbols = 2;
    CHECK(gnb_srs_due(&s, 0x4601, 0, 7, &g) == 0);
    test_srs_config(&s);
    /* An aperiodic resource has no occasions of its own. */
    s.resource_type = SRS_APERIODIC;
    CHECK(gnb_srs_due(&s, 0x4601, 0, 7, &g) == 0);
    test_srs_config(&s);
    /* SCF Table 3.4.10.0C-1 Channel I/Q Matrix, 16-bit samples: Ng = 2
     * gNB antennas, Nu = 2 UE ports, PRG size 1, 1 PRG; H[u=0] = (8+8j,
     * 8+8j), H[u=1] = (64+0j, 0+64j): port 1 carries more power, so the
     * one-layer TPMI of Table 6.3.1.5-1 is 1. With the ports swapped, 0. */
    { const uint8_t rep[9 + 8] = { 0, 2,0, 2,0, 1,0, 1,0,
                                   8,8, 8,8, 64,0, 0,64 };
      struct srs_meas sm; memset(&sm, 0, sizeof(sm));
      CHECK(gnb_srs_parse_iq_report(rep, sizeof(rep), &sm) == 0);
      /* The second eigenmode of this channel lies 18 dB under the first,
       * past the 10 dB policy threshold: rank 1, and measured. */
      CHECK(sm.valid && sm.tpmi == 1 && sm.rank == 1 && sm.rank_measured);
      const uint8_t rep2[9 + 8] = { 0, 2,0, 2,0, 1,0, 1,0,
                                    64,0, 0,64, 8,8, 8,8 };
      CHECK(gnb_srs_parse_iq_report(rep2, sizeof(rep2), &sm) == 0 && sm.tpmi == 0);
      /* 32-bit samples, Nu = 1: TPMI 0; a short report is refused. */
      const uint8_t rep3[9 + 8] = { 1, 2,0, 1,0, 1,0, 1,0,
                                    0,1, 0,0, 0,0, 0,1 };
      CHECK(gnb_srs_parse_iq_report(rep3, sizeof(rep3), &sm) == 0 && sm.tpmi == 0);
      CHECK(gnb_srs_parse_iq_report(rep, 12, &sm) < 0); }
    CHECK(gnb_snr_to_cqi((int16_t)(20 * 256)) >= 12);
    CHECK(gnb_snr_to_cqi((int16_t)(-6 * 256)) == 0);
    struct csi_cfg c; gnb_csi_default(&c, 0u);
    struct csi_rs_grant cg;
    /* CSI-RS occasion is CSI_RS_OFFSET_SLOTS of the 40-slot period. */
    CHECK(gnb_csi_rs_due(&c, 0, CSI_RS_OFFSET_SLOTS, &cg) == 1);
    CHECK(gnb_csi_rs_due(&c, 0, CSI_RS_OFFSET_SLOTS + 1, &cg) == 0);
    /* Only UE-reported CSI may populate downlink CQI. UL SINR remains
     * UL evidence and is never converted into a downlink CQI. */
    static struct gnb_ue_ctx cu; memset(&cu, 0, sizeof(cu));
    gnb_link_on_cqi_report(&cu, 15, 1000);
    CHECK(cu.link.cqi == 15);
    /* Signalling never follows the CQI above QPSK. */
    gnb_link_on_cqi_report(&cu, 15, 2000);
    CHECK(gnb_link_dl_mcs(&cu) > 9u);   /* DRBs may exceed the QPSK cap */
    printf("  srs/csi: occasions, snr->mcs/cqi, UE report only: ok\n");
}

/* ---- MIMO / beam -------------------------------------------------- */
static void test_mimo(void) {
    struct beam_state b; memset(&b, 0, sizeof(b));
    int16_t rsrp[4] = { -100, -80, -95, -110 };
    gnb_beam_report(&b, rsrp, 4);
    CHECK(b.best_ssb == 1 && b.tci_state == 1);
    /* MU pairing: rank-1 UEs on different beams pair. */
    struct beam_state a = { .best_ssb = 0, .rank = 1 };
    struct beam_state d = { .best_ssb = 2, .rank = 1 };
    CHECK(gnb_mu_pair(&a, &d) == 1);
    struct beam_state hi = { .best_ssb = 0, .rank = 2 };
    CHECK(gnb_mu_pair(&a, &hi) == 0);   /* rank>1 keeps PRBs */
    printf("  mimo: best beam and MU pairing: ok\n");
}

/* ---- DRX ---------------------------------------------------------- */
static void test_drx(void) {
    struct drx_cfg c; test_drx_config(&c);
    struct drx_state s; gnb_drx_reset(&s);
    /* onDuration is the first 20 slots of each 320-slot long cycle. */
    CHECK(gnb_drx_active(&c, &s, 0, 0) == 1);    /* abs 0 in onDuration */
    CHECK(gnb_drx_active(&c, &s, 5, 0) == 0);    /* abs 100, outside */
    /* A new-tx PDCCH at abs 100 starts the inactivity timer (20 slots). */
    gnb_drx_on_new_tx_pdcch(&c, &s, 100);
    CHECK(gnb_drx_active(&c, &s, 5, 10) == 1);   /* abs 110 < 120 */
    CHECK(gnb_drx_active(&c, &s, 7, 0) == 0);    /* abs 140 > 120 */

    /* TS 38.321 5.7 closes the short cycle again: "1> if
     * drx-ShortCycleTimer for a DRX group expires: 2> use the Long DRX
     * cycle for this DRX group." The window opens where the inactivity
     * timer expired (abs 120) and runs for drx-ShortCycleTimer short
     * cycles (2 x 40 slots), so inside it the onDuration repeats every
     * 40 slots and outside it every 320. */
    CHECK(gnb_drx_active(&c, &s, 8, 0) == 1);    /* abs 160: short-cycle onDuration */
    CHECK(gnb_drx_active(&c, &s, 11, 0) == 0);   /* abs 220: window closed, long cycle */
    printf("  drx: onDuration + inactivity timer active-time: ok\n");
}

/* Every deadline in the DRX state is an absolute slot index, and that
 * index returns to 0 with the system frame number every 20480 slots at
 * mu=1. A timer armed just before that wrap used to be stored past the
 * end of the range and then compared linearly, so it read as still
 * running for the whole of the next cycle -- roughly ten seconds in
 * which the scheduler believed a sleeping UE was in Active Time and
 * sent it grants it was not listening for. */
static void test_drx_sfn_wrap(void) {
    struct drx_cfg c; test_drx_config(&c);
    /* Move the onDuration off slot 0 so this measures the inactivity
     * timer and not the cycle phase. */
    c.on_duration_slots = 4; c.start_offset_slots = 100;
    struct drx_state s; gnb_drx_reset(&s);

    gnb_drx_on_new_tx_pdcch(&c, &s, 20475u);     /* sfn 1023, slot 15 */
    /* drx-InactivityTimer is 20 slots, so it expires 5 slots into the
     * next cycle -- at absolute slot 15 of SFN 0. */
    CHECK(gnb_drx_active(&c, &s, 0, 10) == 1);   /* abs 10: 5 slots left */
    CHECK(gnb_drx_active(&c, &s, 0, 19) == 0);   /* abs 19: expired      */
    CHECK(gnb_drx_active(&c, &s, 100, 0) == 0);  /* abs 2000: long gone  */
    printf("  drx: a timer armed across the SFN wrap still expires: ok\n");
}

/* TS 38.321 5.7 lists what Active Time includes, and
 * drx-HARQ-RTT-TimerDL is NOT on the list -- it is precisely the
 * interval in which the UE may sleep. Only drx-RetransmissionTimerDL
 * counts, which 5.7 starts "in the first symbol after the expiry of
 * drx-HARQ-RTT-TimerDL". */
static void test_drx_harq_rtt(void) {
    struct drx_cfg c; test_drx_config(&c);
    c.on_duration_slots = 4; c.start_offset_slots = 0;
    c.short_cycle_slots = 0;                     /* long cycle only */
    struct drx_state s; gnb_drx_reset(&s);

    gnb_drx_on_dl_harq(&c, &s, 100u);
    /* drx-HARQ-RTT-TimerDL is 56 SYMBOLS -- TS 38.331 gives the field as
     * INTEGER (0..56) and "Value in number of symbols of the BWP where
     * the transport block was received" -- which is 4 slots at 14
     * symbols per slot, so the retransmission window is [104, 144). */
    CHECK(gnb_drx_active(&c, &s, 5, 2) == 0);    /* abs 102: inside the RTT */
    CHECK(gnb_drx_active(&c, &s, 5, 10) == 1);   /* abs 110: retx timer     */
    CHECK(gnb_drx_active(&c, &s, 7, 10) == 0);   /* abs 150: retx expired   */
    printf("  drx: HARQ-RTT is not Active Time, the retx timer is: ok\n");
}

/* ---- cell scheduler ----------------------------------------------- */
static int cell_has_dl(uint16_t rnti, void *arg) { (void)arg; return rnti != 0; }

static void test_cell(void) {
    static struct gnb_cell c; gnb_cell_init(&c, 106, 106, 40);
    struct gnb_ue_ctx *u1 = gnb_cell_ue_add(&c, 0x4601, 1);
    struct gnb_ue_ctx *u2 = gnb_cell_ue_add(&c, 0x4602, 2);
    CHECK(u1 && u2);
    struct gnb_cell_ue *e1 = gnb_cell_ue_ext(&c, 0x4601);
    struct gnb_cell_ue *e2 = gnb_cell_ue_ext(&c, 0x4602);
    CHECK(e1 && e2);
    if (e1) test_drx_config(&e1->drx_cfg);
    if (e2) test_drx_config(&e2->drx_cfg);

    /* SRB QoS seeded, SR PUCCH allocated. */
    CHECK(gnb_cell_ue_ext(&c, 0x4601)->sr_pucch_res > 0);
    uint16_t order[GNB_SCHED_MAX_UES];
    /* Equal averages: the higher CQI leads the proportional-fair order. */
    gnb_link_on_cqi(u1, 5);
    gnb_link_on_cqi(u2, 12);
    CHECK(gnb_cell_order_dl(&c, cell_has_dl, NULL, NULL, order, GNB_SCHED_MAX_UES) == 2u);
    CHECK(order[0] == 0x4602);
    /* UL: only u1 has a BSR, so only u1 is ordered. */
    gnb_ul_on_bsr(u1, 0, 200);
    CHECK(gnb_cell_order_ul(&c, NULL, NULL, order, GNB_SCHED_MAX_UES) == 1u);
    CHECK(order[0] == 0x4601);
    /* A bare Scheduling Request outranks a much larger byte demand: it is
     * the cheapest grant in the cell and the only one whose loss costs a
     * Random Access (TS 38.321 5.4.4). */
    gnb_ul_on_bsr(u1, 0, 5000);
    gnb_ul_on_sr(u2, 0, 0);
    CHECK(gnb_cell_order_ul(&c, NULL, NULL, order, GNB_SCHED_MAX_UES) == 2u);
    CHECK(order[0] == 0x4602);
    printf("  cell: PF DL order, SR-first UL order: ok\n");
}

int main(void) {
    printf("test_gnb_cell_sched:\n");
    configure_reference_cell();
    test_qos();
    test_qos_equal_priority();
    test_qos_top_lcid();
    test_pucch();
    test_srs_csi();
    test_mimo();
    test_drx();
    test_drx_sfn_wrap();
    test_drx_harq_rtt();
    test_cell();
    gnb_up_shutdown();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
