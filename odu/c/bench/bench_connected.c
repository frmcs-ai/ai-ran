/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * bench_connected.c - the scheduler's own work per slot with many
 * connected UEs, on the O-DU's C RLC and MAC bindings (no tester in the
 * loop). N UEs come in through random access, Msg3, Msg4 and its
 * acknowledgement on the reference cell sized for them; the plan then runs
 * with all of them idle, and with K of them receiving one downlink packet
 * every 20 ms (their HARQ-ACKs are not reported: each block runs its
 * retransmissions out, which is the heavier case). The plan's own pass
 * timer (plan_stats passes, pass_ns_total, pass_ns_max) gives the time per
 * slot (wall clock), and the process's CPU time over the run per slot - the
 * figure a shared host disturbs least.
 *
 *   bench_connected N PRBS CSI_PERIOD CSI_BLOCKS SR_PERIOD ACTIVE K
 *     N            connected UEs (at most the build's ODU_BUILD_MAX_UES)
 *     PRBS         format-0 pool PRBs, CSI_PERIOD / CSI_BLOCKS the periodic
 *                  CSI report period and format-2 blocks, SR_PERIOD the SR
 *                  period (the tester's Size The Cell For UEs gives them)
 *     ACTIVE       policy max_active_ues (simultaneous users)
 *     K            UEs with downlink traffic in the second run
 *     SLOTS        (optional) slots of each run, 2000 by default
 *     PATTERN CSI_RS_SLOT  (optional) the TDD period as letters (D, U, S with
 *                  no special symbols), the CSI-RS slot, and the HARQ-ACK
 *                  timing set the scheduler derives (plan_harq_ack_timing_set)
 *                  - the tester's Configure TDD Pattern and Use The
 *                  Scheduler's HARQ-ACK Timing Set
 */
#include "plan_bind.h"
#include "plan/plan.h"
#include "cell_fixture.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_qos.h"
#include "sched/gnb_slotmap.h"
#include "common/gnb_capacity.h"
#include "rlc/rlc_entity.h"
#include "rlc/rlc_ent_table.h"
#include "mac/mac_rnti.h"
#include "mac/mac_prach_cfg.h"
#include "nfapi/nfapi_p7.h"
#include "oai_sched.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static const struct plan_qos qos9 = { .fiveqi = 9u };

/* The Msg4 of the UE being attached, found by its contention resolution
 * identity in the emitted TX_Data (byte order of the OAI dialect aside:
 * the identity is looked for on every word alignment). */
static uint8_t g_crid[6];
static int g_seek, g_found; static uint16_t g_found_sfn, g_found_slot;
static int has(const uint8_t *b, uint32_t len)
{
    static uint8_t sw[65536];
    if (len > sizeof(sw)) len = sizeof(sw);
    for (unsigned a = 0; a < 4u; a++) {
        for (uint32_t k = 0; k < len; k++) {
            const uint32_t w = (k >= a) ? ((k - a) / 4u) * 4u + a : k;
            const uint32_t j = (k >= a && w + 3u < len) ? w + 3u - (k - w) : k;
            sw[k] = b[j];
        }
        for (uint32_t o = 0; o + 6u <= len; o++)
            if (memcmp(sw + o, g_crid, 6u) == 0 || memcmp(b + o, g_crid, 6u) == 0) return 1;
    }
    return 0;
}
static void emit(void *user, uint16_t msg_id, const uint8_t *body, uint32_t len)
{
    (void)user;
    if (!g_seek || g_found || msg_id != NFAPI_MSG_TX_DATA_REQ || !has(body, len)) return;
    g_found = 1;
    g_found_sfn = (uint16_t)((body[0] << 8) | body[1]); g_found_slot = (uint16_t)((body[2] << 8) | body[3]);
}
static void deliver(void *user, uint32_t ue_id, uint8_t drb_id, uint8_t lcid, const uint8_t *sdu, uint32_t len)
{ (void)user; (void)ue_id; (void)drb_id; (void)lcid; (void)sdu; (void)len; }
static void ul_grant(void *user, uint32_t ue_id, uint32_t bytes, uint8_t mcs, uint8_t n_prb)
{ (void)user; (void)ue_id; (void)bytes; (void)mcs; (void)n_prb; }

static void policy(uint16_t active)
{
    qos_srb_defaults(1u, 0xffffffffu, 1000u);
    struct gnb_sched_policy pol = {
        .srb_max_mcs = 9u, .poll_frames = 4u, .max_ues_per_slot_dl = 4u, .max_ues_per_slot_ul = 4u, .max_active_ues = active,
        .dl_max_layers = 1u, .ul_max_layers = 1u, .peer_min_k1_slots = 3u, .target_bler_pct = 10u,
        .ul_min_grant_bytes = 8u, .ul_first_grant_bytes = 100u, .msg3_rb_start = 0u, .msg3_rb_size = 8u,
        .msg3_mcs = 1u, .harq_max_retx = 3u, .msg3_max_retx = 3u, .msg3_rar_tpc = 3u, .msg3_retx_tpc = 1u,
        .olla_step_down_q4 = 8u, .harq_feedback_slot_tolerance = 1u, .msg3_abandon_margin_ms = 32u,
        .ue_idle_reap_frames = 60000u, .srs_rank_threshold_db = 10u,
        .snr_cqi_floor_db = -6, .snr_cqi_slope_num = 10u, .snr_cqi_slope_den = 19u, .ul_snr_mcs_backoff = 2u,
        .ul_crc_promote_min_ok = 9u, .ul_crc_promote_max_fail_pct = 10u, .ul_crc_promote_mcs = 4u,
        .cell_pf_ewma_alpha_q16 = 66u, .cell_pf_beta_q8 = 256u, .cell_pf_rate_probe_prb_divisor = 4u,
        .sched_candidates_per_slot = 16u, .mu_chan_corr_max_q8 = 179u,
        .qos_priority_weight_step = 1u, .qos_pdb_urgency_divisor = 4u, .qos_gbr_deficit_multiplier = 2u,
        .ta_command_min_interval_frames = 20u, .ta_keepalive_margin_frames = 10u, .ul_initial_mcs = 0u,
        .qos_urgency_base = 16u, .dl_retx_priority_bonus = 1ull << 40, .ul_sr_priority_bonus = 1ull << 40,
        .ul_retx_priority_bonus = 1ull << 48,
        .sched_policy = GNB_SCHED_POLICY_QOS, .max_pucchs_per_slot = 128u,
    };
    if (gnb_sched_policy_set(&pol) != 0) { fprintf(stderr, "policy refused\n"); exit(2); }
}

static uint64_t g_live;
static void run(struct plan *p, unsigned n)
{
    for (unsigned i = 0; i < n; i++, g_live++)
        plan_on_slot(p, (uint16_t)((g_live / 20u) % 1024u), (uint16_t)(g_live % 20u));
}

/* One UE through random access to connected, on the next PRACH occasion. */
static int attach(struct plan *p, uint32_t ue, uint8_t preamble)
{
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    while (!mac_prach_is_occasion(pc, (uint16_t)((g_live / 20u) % 1024u), (uint8_t)(g_live % 20u), c->scs_common,
                                  c->prach_sub_c_spacing, c->fr2))
        run(p, 1u);
    const uint64_t occ = g_live;
    run(p, 1u);
    static uint8_t before[0x10000];
    for (uint32_t k = 1u; k < 0xfff0u; k++) before[k] = (uint8_t)(mac_rnti_in_use((uint16_t)k) ? 1u : 0u);
    plan_on_rach(p, preamble, 0u, (uint16_t)((occ / 20u) % 1024u), (uint16_t)(occ % 20u), 0u, 0u);
    run(p, 40u);
    uint16_t tc = 0;
    for (uint16_t k = 1u; k < 0xfff0u && !tc; k++) if (!before[k] && mac_rnti_in_use(k)) tc = k;
    if (!tc) return -1;
    for (unsigned b = 0; b < 6u; b++) g_crid[b] = (uint8_t)(ue >> (8u * (b % 4u)) ^ (0x5au + b));
    const struct plan_pusch_ind crc = { .rnti = tc, .parts = PLAN_PUSCH_CRC, .harq_id = 0u, .crc_ok = 1u };
    plan_on_pusch(p, &crc);
    plan_on_msg3(p, tc, g_crid);
    const uint8_t rrc[] = { 0x20, 0x40, 0x03, 0x8a, 0x22, 0x01, 0x00 };
    if (plan_on_msg4_rrc(p, tc, rrc, sizeof(rrc)) != 0) return -2;
    g_seek = 1; g_found = 0;
    for (unsigned k = 0; k < 80u && !g_found; k++) run(p, 1u);
    g_seek = 0;
    if (!g_found) return -3;
    /* The Msg4's HARQ-ACK: the first of DCI 1_0's k1 {1..8} landing in an uplink slot. */
    uint64_t m4 = (g_live / 20480u) * 20480u + (uint64_t)g_found_sfn * 20u + g_found_slot;
    if (m4 > g_live + 10240u) m4 -= 20480u;   /* the air slot is ahead of the run by the advance, not a frame wrap */
    uint64_t fb = m4;
    for (uint8_t k = 1u; k <= 8u; k++) if (gnb_slot_is_ul(c, (uint16_t)((m4 + k) % 20u))) { fb = m4 + k; break; }
    while (g_live <= fb) run(p, 1u);
    const struct plan_uci ack = { .rnti = tc, .sfn = (uint16_t)((fb / 20u) % 1024u), .slot = (uint16_t)(fb % 20u),
                                  .parts = PLAN_UCI_HARQ, .harq_first = 0u, .n_harq = 1u, .ack = { 1u } };
    plan_on_uci(p, &ack);
    if (!rlc_ent_establish_srb1_default(ue)) return -4;
    struct rlc_entity_config cfg;
    memset(&cfg, 0, sizeof(cfg));
    cfg.mode = RLC_MODE_UM; cfg.um.sn_size = RLC_UM_SN12; cfg.um.t_reassembly_ms = 35u;
    if (!rlc_ent_establish(ue, 4u, &cfg)) return -5;
    if (plan_on_ue_establish(p, ue, tc, 0u) != 0) return -6;
    if (plan_on_lch(p, ue, tc, 4u, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) != 0) return -7;
    return tc;
}

static double cpu_us(void)
{
    struct timespec t;
    clock_gettime(CLOCK_PROCESS_CPUTIME_ID, &t);
    return (double)t.tv_sec * 1e6 + (double)t.tv_nsec / 1e3;
}
static double g_cpu0;
static void report(struct plan *p, const char *what, const struct plan_stats *a)
{
    struct plan_stats b; plan_stats(p, &b);
    const uint64_t n = b.passes - a->passes;
    const double cpu = cpu_us() - g_cpu0;
    printf("%-34s %6llu slots: mean %8.1f us per slot (CPU %8.1f us), max %8.1f us (the slot is 500 us at 30 kHz); "
           "active UEs at most %llu, deferred starts %llu, HARQ blocks at most %llu\n", what, (unsigned long long)n,
           n ? (double)(b.pass_ns_total - a->pass_ns_total) / (double)n / 1000.0 : 0.0, n ? cpu / (double)n : 0.0,
           (double)b.pass_ns_max / 1000.0,
           (unsigned long long)b.active_ues_max, (unsigned long long)b.active_waits, (unsigned long long)b.harq_blocks_max);
}

int main(int argc, char **argv)
{
    if (argc != 8 && argc != 9 && argc != 11) {
        fprintf(stderr, "usage: %s N PRBS CSI_PERIOD CSI_BLOCKS SR_PERIOD ACTIVE K [SLOTS [PATTERN CSI_RS_SLOT]]\n", argv[0]);
        return 2;
    }
    const unsigned slots = argc >= 9 ? (unsigned)atoi(argv[8]) : 2000u;
    const char *pattern = argc == 11 ? argv[9] : NULL;
    const unsigned n = (unsigned)atoi(argv[1]), prbs = (unsigned)atoi(argv[2]), csi_period = (unsigned)atoi(argv[3]),
                   blocks = (unsigned)atoi(argv[4]), sr_period = (unsigned)atoi(argv[5]), active = (unsigned)atoi(argv[6]),
                   k_active = (unsigned)atoi(argv[7]);
    struct gnb_cell_params cell;
    gnb_up_config_t up = test_loopback_up_config();
    if (gnb_up_init(&up) != 0 || test_reference_cell(&cell) != 0) { fprintf(stderr, "cell refused\n"); return 2; }
    if (pattern) {
        if (strlen(pattern) != cell.slots_per_period) {
            fprintf(stderr, "the pattern has %u slots, the period %u\n", (unsigned)strlen(pattern), (unsigned)cell.slots_per_period);
            return 2;
        }
        for (unsigned i = 0; i < GNB_MAX_SLOTS_PER_FRAME; i++) {
            const char d = pattern[i % cell.slots_per_period];
            cell.slot_dir[i] = d == 'D' ? GNB_SLOT_DL : d == 'U' ? GNB_SLOT_UL : GNB_SLOT_FLEXIBLE;
            if (d == 'S') { cell.slot_dl_symbols[i] = 0u; cell.slot_ul_symbols[i] = 0u; }
        }
        if (gnb_cell_params_validate_and_derive(&cell) != 0) { fprintf(stderr, "pattern %s refused\n", pattern); return 2; }
    }
    if (gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) != 0) { fprintf(stderr, "cell refused\n"); return 2; }
    gnb_capacity_max_ues_unset();
    if (gnb_capacity_set_max_ues(n) != n) { fprintf(stderr, "%u UEs: the build holds %u\n", n, (unsigned)GNB_MAX_UES); return 2; }
    policy((uint16_t)active);
    struct gnb_radio_cfg radio = test_reference_radio_config();
    radio.pucch_ded_nrof_prb = (uint8_t)prbs;
    radio.csi_report_period = (uint16_t)csi_period;
    radio.pucch_csi_resources = (uint8_t)blocks;
    radio.sr_period_slots = (uint16_t)sr_period;
    if (radio.pucch_ded_prb + prbs > radio.pucch_csi_prb) {
        radio.pucch_csi_prb = (uint16_t)(radio.pucch_ded_prb + prbs);
        if (!radio.pucch_csi_freq_hop) radio.pucch_csi_second_hop_prb = radio.pucch_csi_prb;
    }
    if (pattern) radio.csi_rs_offset_slots = (uint16_t)atoi(argv[10]);
    if (gnb_radio_cfg_set(&radio) != 0 || !gnb_radio_cfg_ready()) { fprintf(stderr, "radio refused\n"); return 2; }
    if (pattern) {
        uint8_t k1[8];
        const int nk = plan_harq_ack_timing_set(k1, sizeof(k1));
        if (nk <= 0) { fprintf(stderr, "no HARQ-ACK timing set (%d)\n", nk); return 2; }
        radio.dl_data_to_ul_ack_count = (uint8_t)nk;
        memcpy(radio.dl_data_to_ul_ack, k1, (size_t)nk);
        if (gnb_radio_cfg_set(&radio) != 0) { fprintf(stderr, "radio refused with the k1 set\n"); return 2; }
    }
    uint8_t tbl[64][3];
    for (unsigned i = 0; i < 64u; i++) { tbl[i][0] = (uint8_t)(0x01u | (i << 1)); tbl[i][1] = 0x06; tbl[i][2] = 0x06; }
    oai_sched_set_mib_table(&tbl[0][0]);
    mac_rnti_init();
    struct plan *p = calloc(1, plan_size());
    const struct plan_cfg cfg = { .cell = gnb_up_cell(), .radio = gnb_radio_cfg_active(), .slot_advance = 3u,
                                  .phy_srs = 1, .phy_csi_rs = 1, .phy_pucch = 1, .ul_dci_in_dl_tti = 1, .phy_uci_on_pusch = 1 };
    const struct plan_ops ops = { .user = NULL, .rlc = plan_rlc_bind(), .mac = plan_mac_bind(), .emit = emit,
                                  .deliver_ul_sdu = deliver, .rlc_failure = NULL, .ul_grant = ul_grant };
    if (plan_init(p, &cfg, &ops) != 0) { fprintf(stderr, "plan refused (configuration findings)\n"); return 2; }
    struct plan_stats s0; plan_stats(p, &s0); g_cpu0 = cpu_us();
    unsigned ok = 0;
    for (unsigned u = 0; u < n; u++) {
        const int rc = attach(p, 1000u + u, (uint8_t)(u % 64u));
        if (rc > 0) ok++;
        else { fprintf(stderr, "UE %u: attach failed (%d)\n", u, rc); break; }
    }
    printf("%u of %u UEs connected (build %u, %u simultaneous)\n", ok, n, (unsigned)GNB_MAX_UES, active);
    report(p, "random access (one UE at a time)", &s0);
    plan_stats(p, &s0); g_cpu0 = cpu_us();
    run(p, slots);
    report(p, "all connected, idle", &s0);
    /* K UEs with one downlink packet every 20 ms (40 slots). */
    static uint8_t sdu[109];
    memset(sdu, 0xa5, sizeof(sdu));
    plan_stats(p, &s0); g_cpu0 = cpu_us();
    for (unsigned t = 0; t < slots; t++) {
        if (t % 40u == 0u)
            for (unsigned u = 0; u < k_active && u < ok; u++) (void)plan_on_dl_sdu(p, 1000u + u, 1u, 4u, sdu, sizeof(sdu));
        run(p, 1u);
    }
    char what[64];
    snprintf(what, sizeof(what), "%u with a packet every 20 ms", k_active);
    report(p, what, &s0);
    plan_fini(p);
    free(p);
    return 0;
}
