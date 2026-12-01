/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_plan.c - the scheduler core on the reference cell: the events the
 * air interface produces go in, the P7 requests come out, checked
 * against the positions the configuration and the local specifications
 * fix (docs/scheduler-greenfield.md §3 invariants).
 */
#include "plan_bind.h"
#include "plan/plan.h"
#include "../cell_fixture.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_qos.h"
#include "sched/gnb_slotmap.h"
#include "sched/gnb_srs_csi.h"
#include "rlc/rlc_entity.h"

static const struct plan_qos qos9 = { .fiveqi = 9u };
#include "rlc/rlc_ent_table.h"
#include "mac/mac_codec.h"
#include "mac/mac_ul.h"
#include "mac/mac_rnti.h"
#include "mac/mac_prach_cfg.h"
#include "nfapi/nfapi_p7.h"
#include "oai_sched.h"
#include "common/gnb_log.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static int fails;

/* The per-field calls these tests were written with, on the consolidated
 * indications (plan_on_pusch / plan_on_uci) and counters (plan_stats). */
static void plan_on_crc(struct plan *p, uint16_t rnti, uint8_t harq_id, int crc_ok, uint16_t sfn, uint16_t slot)
{
    const struct plan_pusch_ind i = { .rnti = rnti, .sfn = sfn, .slot = slot, .parts = PLAN_PUSCH_CRC,
                                      .harq_id = harq_id, .crc_ok = (uint8_t)!!crc_ok };
    plan_on_pusch(p, &i);
}
static void plan_on_harq_ack(struct plan *p, uint16_t rnti, uint16_t sfn, uint16_t slot, uint8_t index, int ack)
{
    const struct plan_uci u = { .rnti = rnti, .sfn = sfn, .slot = slot, .parts = PLAN_UCI_HARQ,
                                .harq_first = index, .n_harq = 1u, .ack = { (uint8_t)!!ack } };
    plan_on_uci(p, &u);
}
static void plan_on_harq_result(struct plan *p, uint32_t ue_id, uint8_t pid, int ack)
{
    const struct plan_uci u = { .ue_id = ue_id, .parts = PLAN_UCI_HARQ_PID, .harq_pid = pid, .pid_ack = (uint8_t)!!ack };
    plan_on_uci(p, &u);
}
static void plan_on_sr(struct plan *p, uint16_t rnti, uint16_t sfn, uint16_t slot)
{
    const struct plan_uci u = { .rnti = rnti, .sfn = sfn, .slot = slot, .parts = PLAN_UCI_SR };
    plan_on_uci(p, &u);
}
static void plan_on_cqi(struct plan *p, uint16_t rnti, uint8_t cqi, uint8_t tb)
{
    const struct plan_uci u = { .rnti = rnti, .parts = PLAN_UCI_CQI, .cqi = cqi, .cqi_tb = tb };
    plan_on_uci(p, &u);
}
static void plan_on_ri(struct plan *p, uint16_t rnti, uint8_t ri)
{
    const struct plan_uci u = { .rnti = rnti, .parts = PLAN_UCI_RI, .ri = ri };
    plan_on_uci(p, &u);
}
static unsigned plan_ue_count(struct plan *p)
{
    struct plan_stats st; plan_stats(p, &st);
    return (unsigned)st.ues;
}
static uint16_t plan_rnti_of_ue(struct plan *p, uint32_t ue_id)
{
    struct plan_ue_kpi k;
    return plan_ue_kpi(p, ue_id, &k) == 0 ? k.c_rnti : 0u;
}

#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* ---- captured outputs ------------------------------------------------------- */
struct emitted { uint16_t msg_id, sfn, slot; uint32_t len; uint8_t body[16384]; };
static struct emitted g_out[512];
static unsigned g_n_out;
static void emit(void *user, uint16_t msg_id, const uint8_t *body, uint32_t len)
{
    (void)user;
    if (g_n_out >= 512u || len > sizeof(g_out[0].body)) return;
    struct emitted *e = &g_out[g_n_out++];
    e->msg_id = msg_id; e->len = len;
    e->sfn = (uint16_t)((body[0] << 8) | body[1]); e->slot = (uint16_t)((body[2] << 8) | body[3]);
    memcpy(e->body, body, len);
}
/* The Msg4 k1 the plan takes: the first of DCI format 1_0's {1..8} from
 * the Msg4 slot that lands in an uplink slot. */
static uint8_t msg4_k1_of(uint64_t m4_abs)
{
    for (uint8_t k = 1u; k <= 8u; k++)
        if (gnb_slot_is_ul(gnb_up_cell(), (uint16_t)((m4_abs + k) % 20u))) return k;
    return 0u;
}

static unsigned count(uint16_t msg_id, int sfn, int slot)
{
    unsigned n = 0;
    for (unsigned i = 0; i < g_n_out; i++)
        if (g_out[i].msg_id == msg_id && (sfn < 0 || g_out[i].sfn == sfn) && (slot < 0 || g_out[i].slot == slot)) n++;
    return n;
}
/* The OAI TX_Data dialect carries each PDU payload as 32-bit words in
 * host order: the needle is looked for on every word alignment of the
 * byte-swapped body as well as in the body itself. */
static int body_has(const uint8_t *body, uint32_t len, const uint8_t *needle, uint32_t nlen)
{
    uint8_t sw[4096];
    for (unsigned a = 0; a < 4u; a++) {
        for (uint32_t k = 0; k < len; k++) {
            const uint32_t w = (k >= a) ? ((k - a) / 4u) * 4u + a : k;
            const uint32_t j = (k >= a && w + 3u < len) ? w + 3u - (k - w) : k;
            sw[k] = body[j];
        }
        for (uint32_t o = 0; o + nlen <= len; o++)
            if (memcmp(sw + o, needle, nlen) == 0 || memcmp(body + o, needle, nlen) == 0) return 1;
    }
    return 0;
}
static const struct emitted *find_carrying(uint16_t msg_id, const uint8_t *needle, uint32_t nlen)
{
    for (unsigned i = 0; i < g_n_out; i++)
        if (g_out[i].msg_id == msg_id && g_out[i].len >= nlen && body_has(g_out[i].body, g_out[i].len, needle, nlen))
            return &g_out[i];
    return NULL;
}
static void dump_out(void)
{
    for (unsigned i = 0; i < g_n_out; i++) {
        fprintf(stderr, "  out[%u] id=0x%04x %u.%u len=%u:", i, g_out[i].msg_id, g_out[i].sfn, g_out[i].slot, g_out[i].len);
        if (g_out[i].msg_id == NFAPI_MSG_TX_DATA_REQ)
            for (uint32_t k = 0; k < g_out[i].len && k < 64u; k++) fprintf(stderr, " %02x", g_out[i].body[k]);
        fputc('\n', stderr);
    }
}
static uint8_t g_ul_sdu[2048]; static uint32_t g_ul_sdu_len; static uint32_t g_ul_sdu_ue; static uint8_t g_ul_sdu_lcid;
static void deliver(void *user, uint32_t ue_id, uint8_t drb_id, uint8_t lcid, const uint8_t *sdu, uint32_t len)
{
    (void)user; (void)drb_id;
    g_ul_sdu_ue = ue_id; g_ul_sdu_lcid = lcid; g_ul_sdu_len = len;
    memcpy(g_ul_sdu, sdu, len > sizeof(g_ul_sdu) ? sizeof(g_ul_sdu) : len);
}
static uint32_t g_grants;
static void ul_grant(void *user, uint32_t ue_id, uint32_t bytes, uint8_t mcs, uint8_t n_prb)
{ (void)user; (void)ue_id; (void)bytes; (void)mcs; (void)n_prb; g_grants++; }

/* ---- fixtures -------------------------------------------------------------------- */
static void policy(void)
{
    qos_srb_defaults(1u, 0xffffffffu, 1000u);
    struct gnb_sched_policy pol = {
        .srb_max_mcs = 9u, .poll_frames = 4u, .max_ues_per_slot_dl = 4u, .max_ues_per_slot_ul = 4u, .max_active_ues = GNB_MAX_UES,
        .dl_max_layers = 1u, .ul_max_layers = 1u, .peer_min_k1_slots = 3u, .target_bler_pct = 10u,
        .ul_min_grant_bytes = 8u, .ul_first_grant_bytes = 100u, .msg3_rb_start = 0u, .msg3_rb_size = 8u,
        .msg3_mcs = 1u, .harq_max_retx = 3u, .msg3_max_retx = 3u, .msg3_rar_tpc = 3u, .msg3_retx_tpc = 1u,
        .olla_step_down_q4 = 8u, .harq_feedback_slot_tolerance = 1u, .msg3_abandon_margin_ms = 32u,
        .ue_idle_reap_frames = 800u, .srs_rank_threshold_db = 10u,
        .snr_cqi_floor_db = -6, .snr_cqi_slope_num = 10u, .snr_cqi_slope_den = 19u, .ul_snr_mcs_backoff = 2u,
        .ul_crc_promote_min_ok = 9u, .ul_crc_promote_max_fail_pct = 10u, .ul_crc_promote_mcs = 4u,
        
        .cell_pf_ewma_alpha_q16 = 66u, .cell_pf_beta_q8 = 256u, .cell_pf_rate_probe_prb_divisor = 4u,
        .sched_candidates_per_slot = 16u, .mu_chan_corr_max_q8 = 179u,
        .qos_priority_weight_step = 1u, .qos_pdb_urgency_divisor = 4u, .qos_gbr_deficit_multiplier = 2u,
        .ta_command_min_interval_frames = 20u, .ta_keepalive_margin_frames = 10u, .ul_initial_mcs = 0u,
        .qos_urgency_base = 16u, .dl_retx_priority_bonus = 1ull << 40, .ul_sr_priority_bonus = 1ull << 40,
        .ul_retx_priority_bonus = 1ull << 48,
        .sched_policy = GNB_SCHED_POLICY_QOS, .max_pucchs_per_slot = 128u,   /* the plan's PUCCH table at 64 UEs */
    };
    gnb_sched_policy_set(&pol);
}
static void mib_table(void)
{
    uint8_t tbl[64][3];
    for (unsigned i = 0; i < 64u; i++) { tbl[i][0] = (uint8_t)(0x01u | (i << 1)); tbl[i][1] = 0x06; tbl[i][2] = 0x06; }
    CHECK(oai_sched_set_mib_table(&tbl[0][0]) == 0);
}
static uint8_t g_phy_uci_on_pusch;   /* the PHY of the plan under test decodes UCI on a PUSCH */
static struct plan *make_plan(uint16_t advance)
{
    struct plan *p = calloc(1, plan_size());
    const struct plan_cfg cfg = { .cell = gnb_up_cell(), .radio = gnb_radio_cfg_active(), .slot_advance = advance,
                                  .phy_srs = 1, .phy_csi_rs = 1, .phy_pucch = 1, .ul_dci_in_dl_tti = 1,
                                  .phy_uci_on_pusch = g_phy_uci_on_pusch };
    const struct plan_ops ops = { .user = NULL, .rlc = plan_rlc_bind(), .mac = plan_mac_bind(), .emit = emit, .deliver_ul_sdu = deliver, .rlc_failure = NULL, .ul_grant = ul_grant };
    CHECK(plan_init(p, &cfg, &ops) == 0);
    g_n_out = 0;
    return p;
}
static void run_slots(struct plan *p, uint64_t from_abs, unsigned n)
{
    const uint16_t spf = 20u;
    for (unsigned i = 0; i < n; i++) {
        const uint64_t a = from_abs + i;
        plan_on_slot(p, (uint16_t)((a / spf) % 1024u), (uint16_t)(a % spf));
    }
}
static struct rlc_entity *um_drb(uint32_t ue_id, uint8_t lcid)
{
    struct rlc_entity_config cfg;
    memset(&cfg, 0, sizeof(cfg));
    cfg.mode = RLC_MODE_UM; cfg.um.sn_size = RLC_UM_SN12; cfg.um.t_reassembly_ms = 35u;
    return rlc_ent_establish(ue_id, lcid, &cfg);
}

/* ---- cases ---------------------------------------------------------------------------- */

/* A UE the CU established (F1) with a UM DRB: its downlink SDU rides one
 * PDSCH in a downlink slot at the advance, the HARQ-ACK PUCCH is booked
 * k1 slots later in an uplink slot, and the transport block carries
 * the RLC UM PDU of the SDU. */
static void test_dl_data_path(void)
{
    struct plan *p = make_plan(6u);
    const uint32_t ue = 7u; const uint16_t rnti = 0x4601u; const uint8_t lcid = 4u;
    CHECK(rlc_ent_establish_srb1_default(ue) != NULL);
    CHECK(um_drb(ue, lcid) != NULL);
    run_slots(p, 0u, 2u);                                   /* aligned at 0.0, live 0.1 */
    CHECK(plan_on_ue_establish(p, ue, rnti, 0u) == 0);
    CHECK(plan_on_lch(p, ue, rnti, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
    CHECK(plan_rnti_of_ue(p, ue) == rnti);
    const uint8_t sdu[] = { 0xde, 0xad, 0xbe, 0xef, 0x11, 0x22, 0x33, 0x44, 0x55, 0x66 };
    CHECK(plan_on_dl_sdu(p, ue, 1u, lcid, sdu, sizeof(sdu)) == 0);
    CHECK(plan_dl_queued_bytes(p, ue, lcid) == sizeof(sdu));
    /* An SR reported for slot 0.3 while the live slot is 0.9 teaches the
     * PHY's reporting lag (6 slots): the missing-acknowledgement rule
     * waits that long past the feedback slot. */
    run_slots(p, 2u, 8u);
    plan_on_sr(p, rnti, 0u, 3u);
    run_slots(p, 10u, 12u);
    struct plan_stats st; plan_stats(p, &st);
    CHECK(st.dl_tbs == 1u);
    CHECK(st.dl_sdu_dropped == 0u);
    CHECK(plan_dl_queued_bytes(p, ue, lcid) == 0u);
    const struct emitted *tx = find_carrying(NFAPI_MSG_TX_DATA_REQ, sdu, sizeof(sdu));
    CHECK(tx != NULL);
    if (!tx) dump_out();
    if (tx) {
        /* The PDSCH is in a downlink slot of the pattern, its DL_TTI in the same slot. */
        CHECK(gnb_slot_is_dl(gnb_up_cell(), tx->slot));
        CHECK(count(NFAPI_MSG_DL_TTI_REQ, tx->sfn, tx->slot) == 1u);
        /* Exactly one DL_TTI per slot: no slot was emitted twice. */
        for (unsigned i = 0; i < g_n_out; i++)
            if (g_out[i].msg_id == NFAPI_MSG_DL_TTI_REQ) CHECK(count(NFAPI_MSG_DL_TTI_REQ, g_out[i].sfn, g_out[i].slot) == 1u);
        /* The HARQ-ACK is expected k1 slots on, in an uplink slot, and the
         * PUCCH for it was armed in that slot's UL_TTI. */
        unsigned pucch_slots = 0;
        for (unsigned i = 0; i < g_n_out; i++)
            if (g_out[i].msg_id == NFAPI_MSG_UL_TTI_REQ && gnb_slot_is_ul(gnb_up_cell(), g_out[i].slot)) pucch_slots++;
        CHECK(pucch_slots >= 1u);
        CHECK(st.pucch_armed >= 1u);
    }
    /* The same block, injected back as an uplink TB, reassembles to the SDU. */
    if (tx) {
        /* TX_Data body (SCF 3.4.6, OAI dialect): sfn slot n_pdus | per PDU:
         * pdu_length(4) pdu_index(2) num_tlv(4) | tag(2) length(4) value
         * (32-bit words in host order) */
        const uint8_t *b = tx->body; uint32_t off = 6u; uint32_t n = ((uint32_t)b[4] << 8) | b[5];
        for (uint32_t i = 0; i < n && off + 16u <= tx->len; i++) {
            const uint32_t plen = ((uint32_t)b[off + 12] << 24) | ((uint32_t)b[off + 13] << 16) | ((uint32_t)b[off + 14] << 8) | b[off + 15];
            const uint32_t words = (plen + 3u) / 4u;
            const uint8_t *pdu = b + off + 16u;
            if (off + 16u + words * 4u > tx->len) break;
            if (body_has(pdu, plen, sdu, sizeof(sdu))) {
                /* the payload words back into byte order */
                uint8_t tb[4096];
                for (uint32_t k = 0; k < plen && k < sizeof(tb); k++) {
                    const uint32_t w = (k / 4u) * 4u, j = w + 3u - (k - w);
                    tb[k] = j < plen ? pdu[j] : 0u;
                }
                plan_on_ul_tb(p, ue, 1u, tb, plen);
                break;
            }
            off += 16u + words * 4u;
        }
        CHECK(g_ul_sdu_len == sizeof(sdu));
        CHECK(g_ul_sdu_ue == ue && g_ul_sdu_lcid == lcid);
        CHECK(memcmp(g_ul_sdu, sdu, sizeof(sdu)) == 0);
    }
    /* No HARQ-ACK ever arrives: the feedback slot of the block (an uplink
     * slot of frame 0, at the latest 0.19) plus tolerance 1 plus the lag
     * of 6 is not yet behind the live slot 1.1: no judgement yet. After
     * it, the process is treated as not acknowledged and retransmitted. */
    plan_stats(p, &st);
    CHECK(st.harq_dtx == 0u);
    run_slots(p, 22u, 40u);
    plan_stats(p, &st);
    CHECK(st.harq_dtx >= 1u);
    CHECK(st.dl_retx >= 1u);
    plan_on_ue_release(p, ue);
    CHECK(plan_ue_count(p) == 0u);
    rlc_ent_release(ue, 1u); rlc_ent_release(ue, lcid);
    free(p);
}

/* Random access: a preamble at an occasion gets its RAR in the configured
 * RAR slot inside ra-ResponseWindow, the Msg3 reception k2 + delta slots
 * after it on the granted PRBs, the CU's RRCSetup goes out as Msg4 in the
 * configured Msg4 slot with its PUCCH msg4_k1 slots later, and the
 * acknowledgement makes the UE dedicated. */
static void test_random_access(void)
{
    struct plan *p = make_plan(6u);
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    /* The first PRACH occasion of the configured index (TS 38.211 Table 6.3.3.2-3). */
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    uint64_t occ = UINT64_MAX;
    for (uint64_t a = 1u; a < 16u * 20u && occ == UINT64_MAX; a++)
        if (mac_prach_is_occasion(pc, (uint16_t)(a / 20u), (uint8_t)(a % 20u), c->scs_common, c->prach_sub_c_spacing, c->fr2)) occ = a;
    CHECK(occ != UINT64_MAX);
    run_slots(p, 0u, (unsigned)occ + 1u);                   /* live at the occasion */
    plan_on_rach(p, 3u, 0u, (uint16_t)(occ / 20u), (uint16_t)(occ % 20u), 0u, 0u);
    run_slots(p, occ + 1u, 40u);
    struct plan_stats st; plan_stats(p, &st);
    CHECK(st.ra_preambles == 1u);
    CHECK(st.rar_sent == 1u);
    CHECK(st.rar_window_missed == 0u);
    /* Msg3 decoded: the temporary identity holds the contention identity;
     * the CU answers with the RRCSetup. */
    uint16_t tc = 0;
    for (uint16_t c = 1u; c < 0xfff0u && !tc; c++) if (mac_rnti_in_use(c)) tc = c;
    CHECK(tc != 0u);
    const uint8_t crid[6] = { 1, 2, 3, 4, 5, 6 };
    plan_on_crc(p, tc, 0u, 1, 0u, 0u);
    plan_on_msg3(p, tc, crid);
    CHECK(plan_ue_count(p) == 1u);
    const uint8_t rrc[] = { 0x20, 0x40, 0x03, 0x8a, 0x22, 0x01, 0x00 };
    CHECK(plan_on_msg4_rrc(p, tc, rrc, sizeof(rrc)) == 0);
    g_n_out = 0;
    /* Slot by slot until the Msg4 is out, then up to its feedback slot. */
    uint64_t live = occ + 41u;
    const struct emitted *m4 = NULL;
    for (unsigned k = 0; k < 40u && !m4; k++) { run_slots(p, live, 1u); live++; m4 = find_carrying(NFAPI_MSG_TX_DATA_REQ, crid, 6u); }
    plan_stats(p, &st);
    CHECK(st.msg4_sent == 1u);
    CHECK(m4 != NULL);
    if (m4) {
        const uint64_t m4_abs = (live / 20480u) * 20480u + (uint64_t)m4->sfn * 20u + m4->slot;
        const uint64_t fb_abs = m4_abs + msg4_k1_of(m4_abs);
        const uint16_t fb_slot = (uint16_t)(fb_abs % 20u), fb_sfn = (uint16_t)((fb_abs / 20u) % 1024u);
        CHECK(gnb_slot_direction(gnb_up_cell(), fb_slot) != GNB_SLOT_DL);
        while (live <= fb_abs) { run_slots(p, live, 1u); live++; }
        CHECK(count(NFAPI_MSG_UL_TTI_REQ, fb_sfn, fb_slot) >= 1u);
        /* The acknowledgement in that slot: contention resolution done. */
        plan_on_harq_ack(p, tc, fb_sfn, fb_slot, 0u, 1);
        plan_stats(p, &st);
        CHECK(st.harq_ack == 1u);
        CHECK(st.harq_dtx == 0u);
    }
    (void)live;
    /* A connected UE with demand gets an uplink grant: DCI in a downlink
     * slot, PUSCH k2 slots later in an uplink slot. */
    plan_on_sr(p, tc, 0u, 0u);
    g_n_out = 0; g_grants = 0;
    run_slots(p, occ + 120u, 20u);
    plan_stats(p, &st);
    CHECK(st.ul_grants >= 1u);
    plan_on_ue_release(p, 0u);
    free(p);
}

/* ---- two codewords ------------------------------------------------------------ */
/* The PDSCH PDUs of a DL_TTI (SCF 3.4.2, OAI envelope: SFN u16, Slot u16,
 * nPDUs u8, nGroup u8; PDU type u16, size u16 incl. the prefix): the
 * codeword count at body offset 12 and the layer count 12 + 1 + 10 per
 * codeword + 2 in (Table 3.4.2.2-1). */
struct pdsch_seen { uint16_t rnti, pdu_index; uint8_t n_cw, layers; uint32_t tbs[2]; uint8_t mcs[2], rv[2]; uint16_t rb_size; };
static unsigned pdschs_in(const struct emitted *e, uint16_t rnti, struct pdsch_seen *out, unsigned cap)
{
    unsigned n = 0; uint32_t off = 6u; const uint8_t *b = e->body;
    const unsigned n_pdus = b[4];
    for (unsigned i = 0; i < n_pdus && off + 4u <= e->len; i++) {
        const uint16_t type = (uint16_t)((b[off] << 8) | b[off + 1]), size = (uint16_t)((b[off + 2] << 8) | b[off + 3]);
        if (size < 4u || off + size > e->len) break;
        const uint8_t *pb = b + off + 4u;
        if (type == 1u && size >= 4u + 16u && n < cap) {
            const uint16_t r = (uint16_t)((pb[2] << 8) | pb[3]);
            if (r == rnti) {
                struct pdsch_seen *o = &out[n++];
                o->rnti = r; o->pdu_index = (uint16_t)((pb[4] << 8) | pb[5]);
                o->n_cw = pb[12];
                for (unsigned q = 0; q < o->n_cw && q < 2u; q++) {
                    const uint8_t *cw = pb + 13u + 10u * q;
                    o->mcs[q] = cw[3]; o->rv[q] = cw[5];
                    o->tbs[q] = ((uint32_t)cw[6] << 24) | ((uint32_t)cw[7] << 16) | ((uint32_t)cw[8] << 8) | cw[9];
                }
                o->layers = pb[13u + 10u * o->n_cw + 2u];
                /* after the codewords: ... resourceAlloc, rbBitmap[36], rbStart u16, rbSize u16 */
                o->rb_size = (uint16_t)((pb[13u + 10u * o->n_cw + 53u] << 8) | pb[13u + 10u * o->n_cw + 54u]);
            }
        }
        off += size;
    }
    return n;
}
/* The layer count of the PUSCH PDU for a UE in a UL_TTI (OAI envelope:
 * SFN, Slot, nPDUs u8, RachPresent u8, nULSCH u8, nULCCH u8, nGroup u8;
 * PDU type u16 / size u16; PUSCH body per SCF Table 3.4.3.2-1: pduBitmap
 * u16, rnti u16, handle u32, bwpSize u16, bwpStart u16, scs u8, cp u8,
 * targetCodeRate u16, qamModOrder u8, mcsIndex u8, mcsTable u8,
 * transformPrecoding u8, dataScramblingId u16, nrOfLayers u8). -1 when
 * the UE has no PUSCH there. */
static int pusch_layers_in(const struct emitted *e, uint16_t rnti)
{
    uint32_t off = 9u; const uint8_t *b = e->body;
    const unsigned n_pdus = b[4];
    for (unsigned i = 0; i < n_pdus && off + 4u <= e->len; i++) {
        const uint16_t type = (uint16_t)((b[off] << 8) | b[off + 1]), size = (uint16_t)((b[off + 2] << 8) | b[off + 3]);
        if (size < 4u || off + size > e->len) break;
        const uint8_t *pb = b + off + 4u;
        if (type == 1u && size >= 4u + 23u && (uint16_t)((pb[2] << 8) | pb[3]) == rnti) return pb[22];
        off += size;
    }
    return -1;
}
/* The PDU indices a TX_Data carries (OAI dialect, see test_dl_data_path). */
static unsigned tx_pdu_indices(const struct emitted *e, uint16_t *idx, unsigned cap)
{
    unsigned n = 0; const uint8_t *b = e->body; uint32_t off = 6u;
    const uint32_t n_pdus = ((uint32_t)b[4] << 8) | b[5];
    for (uint32_t i = 0; i < n_pdus && off + 16u <= e->len; i++) {
        const uint32_t plen = ((uint32_t)b[off + 12] << 24) | ((uint32_t)b[off + 13] << 16) | ((uint32_t)b[off + 14] << 8) | b[off + 15];
        if (n < cap) idx[n++] = (uint16_t)((b[off + 4] << 8) | b[off + 5]);
        off += 16u + ((plen + 3u) / 4u) * 4u;
    }
    return n;
}

/* A cell configured for eight layers: dmrs-Type 1 with maxLength len2
 * (ports 1000-1007, TS 38.211 Table 7.4.1.1.2-5),
 * maxNrofCodeWordsScheduledByDCI n2, an 8-port CSI-RS (row 6) with the
 * typeI-SinglePanel (4,1) codebook. A UE reporting rank 8 gets two
 * codewords of four layers (TS 38.211 Table 7.3.1.3-1), the second
 * block sized on its own CQI, both in one PDSCH PDU with two TX_Data
 * PDUs under the PDSCH's index (SCF 222.10 3.4.6). Its acknowledgement
 * takes two codebook bits (TS 38.213 9.1.3.1); a NACK of the second
 * block alone retransmits that block alone on a single-codeword row of
 * the same DM-RS overhead. */
static void test_two_codewords(void)
{
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    pol.dl_max_layers = 8u; pol.ul_max_layers = 2u;
    gnb_sched_policy_set(&pol);
    struct gnb_radio_cfg radio = test_reference_radio_config();
    radio.pdsch_dmrs_type = 1u; radio.pdsch_dmrs_max_length = 2u; radio.pdsch_max_codewords = 2u;
    /* Double-symbol positions, mapping type A, l0 = 2, pos1, l_d 14:
     * l0 and l0+1, 10 and 11 (TS 38.211 Table 7.4.1.1.2-4). */
    radio.dl_data_dedicated_dmrs2_symb_pos = 0x0c0cu;
    /* DCI 1_1: the 48 bits of the reference cell + 8 for transport block
     * 2 + 1 more for the 5-bit antenna-port field of Table 7.3.1.2.2-2. */
    radio.dci11_bits = 57u; radio.dci11_tb2_bits = 8u; radio.dci11_ap_bits = 5u;
    /* 8 CSI-RS ports (nrofPorts index 3), fd-CDM2, density one, "other"
     * bitmap with four groups: row 6. The wideband report: RI 3 bits,
     * then the widest rank's PMI + CQI(s) = 13 (rank 5/6: i1,1 4 bits,
     * i2 1 bit, two CQIs), 16 in all. */
    radio.csi_rs_nrof_ports = 3u; radio.csi_rs_freq_domain_row = 0u; radio.csi_rs_freq_domain_bitmap = 0x0fu;
    radio.csi_cri_bits = 0u; radio.csi_ri_bits = 3u; radio.csi_max_rank = 8u; radio.csi_report_bits = 16u;
    /* Uplink: two SRS ports, PUSCH-Config maxRank 2 with the full codebook
     * subset: the 4-bit precoding field of TS 38.212 Table 7.3.1.1.2-4
     * (the reference cell's 1-bit nonCoherent maxRank-1 field grows the
     * DCI 0_1 from 45 to 48 bits). */
    radio.pusch_max_rank = 2u; radio.pusch_codebook_subset = 0u;
    radio.dci01_prec_bits = 4u; radio.dci01_bits = 48u;
    gnb_radio_cfg_set(&radio);
    CHECK(gnb_radio_cfg_ready());
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    CHECK(r->pdsch_max_codewords == 2u);

    struct plan *p = make_plan(6u);
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    uint64_t occ = UINT64_MAX;
    for (uint64_t a = 1u; a < 16u * 20u && occ == UINT64_MAX; a++)
        if (mac_prach_is_occasion(pc, (uint16_t)(a / 20u), (uint8_t)(a % 20u), c->scs_common, c->prach_sub_c_spacing, c->fr2)) occ = a;
    CHECK(occ != UINT64_MAX);
    run_slots(p, 0u, (unsigned)occ + 1u);
    /* The temporary identity this access takes: the one not in use before it. */
    static uint8_t before[0x10000];
    for (uint32_t k = 1u; k < 0xfff0u; k++) before[k] = (uint8_t)(mac_rnti_in_use((uint16_t)k) ? 1u : 0u);
    plan_on_rach(p, 5u, 0u, (uint16_t)(occ / 20u), (uint16_t)(occ % 20u), 0u, 0u);
    run_slots(p, occ + 1u, 40u);
    uint16_t tc = 0;
    for (uint16_t k = 1u; k < 0xfff0u && !tc; k++) if (!before[k] && mac_rnti_in_use(k)) tc = k;
    CHECK(tc != 0u);
    const uint8_t crid[6] = { 6, 5, 4, 3, 2, 1 };
    plan_on_crc(p, tc, 0u, 1, 0u, 0u);
    plan_on_msg3(p, tc, crid);
    const uint8_t rrc[] = { 0x20, 0x40, 0x03, 0x8a, 0x22, 0x01, 0x00 };
    CHECK(plan_on_msg4_rrc(p, tc, rrc, sizeof(rrc)) == 0);
    g_n_out = 0;
    uint64_t live = occ + 41u;
    const struct emitted *m4 = NULL;
    for (unsigned k = 0; k < 40u && !m4; k++) { run_slots(p, live, 1u); live++; m4 = find_carrying(NFAPI_MSG_TX_DATA_REQ, crid, 6u); }
    CHECK(m4 != NULL);
    if (!m4) { free(p); return; }
    const uint64_t m4_abs = (live / 20480u) * 20480u + (uint64_t)m4->sfn * 20u + m4->slot;
    const uint64_t fb_abs = m4_abs + msg4_k1_of(m4_abs);
    while (live <= fb_abs) { run_slots(p, live, 1u); live++; }
    /* The Msg4 acknowledgement is one bit: the UE has no PDSCH-Config yet. */
    plan_on_harq_ack(p, tc, (uint16_t)((fb_abs / 20u) % 1024u), (uint16_t)(fb_abs % 20u), 0u, 1);
    struct plan_stats st; plan_stats(p, &st);
    CHECK(st.harq_ack == 1u);

    /* The UE's channels and its rank-8 report with two CQIs. */
    const uint32_t ue = 9u; const uint8_t lcid = 4u;
    CHECK(rlc_ent_establish_srb1_default(ue) != NULL);
    CHECK(um_drb(ue, lcid) != NULL);
    CHECK(plan_on_ue_establish(p, ue, tc, 0u) == 0);
    CHECK(plan_on_lch(p, ue, tc, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
    plan_on_ri(p, tc, 8u);
    plan_on_cqi(p, tc, 15u, 0u);
    plan_on_cqi(p, tc, 12u, 1u);
    /* More than one block's worth of data (the process stores at most
     * GNB_HARQ_TB_CAPACITY_BYTES per block). */
    static uint8_t sdu[1500];
    for (unsigned i = 0; i < sizeof(sdu); i++) sdu[i] = (uint8_t)(0x30u + i);
    for (unsigned k = 0; k < 12u; k++) { sdu[0] = (uint8_t)k; CHECK(plan_on_dl_sdu(p, ue, 1u, lcid, sdu, sizeof(sdu)) == 0); }
    g_n_out = 0;
    run_slots(p, live, 20u); live += 20u;
    plan_stats(p, &st);
    CHECK(st.dl_tbs >= 1u);
    /* The first data PDSCH of the UE: two codewords, eight layers. */
    const struct emitted *dl = NULL; struct pdsch_seen seen[4]; unsigned ns = 0;
    for (unsigned i = 0; i < g_n_out && !dl; i++)
        if (g_out[i].msg_id == NFAPI_MSG_DL_TTI_REQ && (ns = pdschs_in(&g_out[i], tc, seen, 4u)) > 0u) dl = &g_out[i];
    CHECK(dl != NULL);
    if (!dl) dump_out();
    if (dl) {
        CHECK(ns == 1u);
        CHECK(seen[0].n_cw == 2u);
        CHECK(seen[0].layers == 8u);
        CHECK(seen[0].tbs[0] > 0u && seen[0].tbs[1] > 0u);
        CHECK(seen[0].rv[0] == 0u && seen[0].rv[1] == 0u);
        /* Two TX_Data PDUs in that slot, both under the PDSCH's index. */
        const struct emitted *tx = NULL;
        for (unsigned i = 0; i < g_n_out; i++)
            if (g_out[i].msg_id == NFAPI_MSG_TX_DATA_REQ && g_out[i].sfn == dl->sfn && g_out[i].slot == dl->slot) tx = &g_out[i];
        CHECK(tx != NULL);
        if (tx) {
            uint16_t idx[8]; const unsigned n = tx_pdu_indices(tx, idx, 8u);
            unsigned same = 0;
            for (unsigned i = 0; i < n; i++) if (idx[i] == seen[0].pdu_index) same++;
            CHECK(same == 2u);
        }
        /* Its acknowledgement: two codebook bits. Block 1 acknowledged,
         * block 2 not. The feedback slot: the k1 the plan chose is not
         * visible here, so every UL slot after the PDSCH is offered the
         * two bits at DAI 0 until the process resolves. */
        const uint64_t pdsch_abs = (live / 20480u) * 20480u + (uint64_t)dl->sfn * 20u + dl->slot;
        int resolved = 0;
        for (uint64_t fb = pdsch_abs + 1u; fb <= pdsch_abs + 16u && !resolved; fb++) {
            plan_on_harq_ack(p, tc, (uint16_t)((fb / 20u) % 1024u), (uint16_t)(fb % 20u), 0u, 1);
            plan_on_harq_ack(p, tc, (uint16_t)((fb / 20u) % 1024u), (uint16_t)(fb % 20u), 1u, 0);
            plan_stats(p, &st);
            if (st.harq_nack >= 1u) resolved = 1;
        }
        CHECK(resolved);
        plan_stats(p, &st);
        CHECK(st.harq_ack == 2u && st.harq_nack == 1u);
        /* The retransmission: block 2 alone, one codeword on its four
         * layers, with block 2's RV advanced to 2 (TS 38.214 Table 5.1.2.1-2). */
        g_n_out = 0;
        run_slots(p, live, 20u); live += 20u;
        plan_stats(p, &st);
        CHECK(st.dl_retx >= 1u);
        const struct emitted *rt = NULL; struct pdsch_seen rs[4]; unsigned nr = 0;
        for (unsigned i = 0; i < g_n_out && !rt; i++)
            if (g_out[i].msg_id == NFAPI_MSG_DL_TTI_REQ && (nr = pdschs_in(&g_out[i], tc, rs, 4u)) > 0u) rt = &g_out[i];
        CHECK(rt != NULL);
        if (rt) {
            CHECK(rs[0].n_cw == 1u);
            CHECK(rs[0].layers == 4u);
            CHECK(rs[0].rv[0] == 2u);
            CHECK(rs[0].tbs[0] == seen[0].tbs[1]);
        }
    }
    /* Uplink rank: the PHY's SRS measurement reports rank 2 with TPMI 0
     * (TS 38.214 6.1.1.1: the DCI's precoding field carries layers and
     * TPMI, Table 7.3.1.1.2-4 index 2); the next grant's PUSCH carries
     * two layers on DM-RS ports 0,1 (Table 7.3.1.1.2-9). */
    plan_on_srs_report(p, tc, 0u, 2u);
    plan_on_sr(p, tc, (uint16_t)((live / 20u) % 1024u), (uint16_t)(live % 20u));
    g_n_out = 0;
    run_slots(p, live, 30u); live += 30u;
    plan_stats(p, &st);
    CHECK(st.ul_grants >= 1u);
    int ul_layers = -1;
    for (unsigned i = 0; i < g_n_out && ul_layers < 0; i++)
        if (g_out[i].msg_id == NFAPI_MSG_UL_TTI_REQ) ul_layers = pusch_layers_in(&g_out[i], tc);
    CHECK(ul_layers == 2);
    /* Without a measured rank the grant stays at one layer. */
    plan_on_srs_report(p, tc, 0u, 0u);
    plan_on_sr(p, tc, (uint16_t)((live / 20u) % 1024u), (uint16_t)(live % 20u));
    g_n_out = 0;
    run_slots(p, live, 30u); live += 30u;
    ul_layers = -1;
    for (unsigned i = 0; i < g_n_out && ul_layers < 0; i++)
        if (g_out[i].msg_id == NFAPI_MSG_UL_TTI_REQ) ul_layers = pusch_layers_in(&g_out[i], tc);
    CHECK(ul_layers == 1);
    plan_on_ue_release(p, ue);
    rlc_ent_release(ue, 1u); rlc_ent_release(ue, lcid);
    free(p);
    /* Back to the reference cell for whatever runs next. */
    struct gnb_radio_cfg ref = test_reference_radio_config();
    gnb_radio_cfg_set(&ref);
    policy();
}

/* The PHY capability max_ues_per_slot_dl bounds a downlink slot: with
 * one, two UEs with data are served in different slots, never together. */
static void test_ues_per_slot_cap(void)
{
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    pol.max_ues_per_slot_dl = 1u;
    gnb_sched_policy_set(&pol);
    struct plan *p = make_plan(6u);
    const uint32_t ue_a = 21u, ue_b = 22u; const uint16_t ra = 0x4611u, rb = 0x4612u; const uint8_t lcid = 4u;
    CHECK(rlc_ent_establish_srb1_default(ue_a) != NULL && um_drb(ue_a, lcid) != NULL);
    CHECK(rlc_ent_establish_srb1_default(ue_b) != NULL && um_drb(ue_b, lcid) != NULL);
    run_slots(p, 0u, 2u);
    CHECK(plan_on_ue_establish(p, ue_a, ra, 0u) == 0 && plan_on_ue_establish(p, ue_b, rb, 0u) == 0);
    CHECK(plan_on_lch(p, ue_a, ra, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
    CHECK(plan_on_lch(p, ue_b, rb, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
    uint8_t sdu[64]; memset(sdu, 0x5a, sizeof(sdu));
    for (unsigned k = 0; k < 3u; k++) {
        CHECK(plan_on_dl_sdu(p, ue_a, 1u, lcid, sdu, sizeof(sdu)) == 0);
        CHECK(plan_on_dl_sdu(p, ue_b, 1u, lcid, sdu, sizeof(sdu)) == 0);
    }
    g_n_out = 0;
    run_slots(p, 2u, 30u);
    struct plan_stats st; plan_stats(p, &st);
    CHECK(st.dl_tbs >= 2u);
    unsigned together = 0, dl_ttis_with_data = 0;
    for (unsigned i = 0; i < g_n_out; i++) {
        if (g_out[i].msg_id != NFAPI_MSG_DL_TTI_REQ) continue;
        struct pdsch_seen sa[4], sb[4];
        const unsigned na = pdschs_in(&g_out[i], ra, sa, 4u), nb = pdschs_in(&g_out[i], rb, sb, 4u);
        if (na + nb) dl_ttis_with_data++;
        if (na + nb > 1u) together++;
    }
    CHECK(dl_ttis_with_data >= 2u);
    CHECK(together == 0u);
    plan_on_ue_release(p, ue_a); plan_on_ue_release(p, ue_b);
    rlc_ent_release(ue_a, 1u); rlc_ent_release(ue_a, lcid); rlc_ent_release(ue_b, 1u); rlc_ent_release(ue_b, lcid);
    free(p);
    policy();
}

/* Two preambles of one PRACH slot on different occasions (two RA-RNTIs,
 * TS 38.321 5.1.3) are answered in the same RAR slot and send their
 * Msg3 in the same PUSCH slot: each grant has its own PRBs (TS 38.213
 * 8.2), so the second reservation does not collide with the first. */
static void test_msg3_prbs_across_ra_rntis(void)
{
    struct plan *p = make_plan(6u);
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    uint64_t occ = UINT64_MAX;
    for (uint64_t a = 1u; a < 16u * 20u && occ == UINT64_MAX; a++)
        if (mac_prach_is_occasion(pc, (uint16_t)(a / 20u), (uint8_t)(a % 20u), c->scs_common, c->prach_sub_c_spacing, c->fr2)) occ = a;
    CHECK(occ != UINT64_MAX);
    run_slots(p, 0u, (unsigned)occ + 1u);
    plan_on_rach(p, 7u, 0u, (uint16_t)(occ / 20u), (uint16_t)(occ % 20u), 0u, 0u);
    plan_on_rach(p, 9u, 0u, (uint16_t)(occ / 20u), (uint16_t)(occ % 20u), 2u, 0u);
    run_slots(p, occ + 1u, 40u);
    struct plan_stats st; plan_stats(p, &st);
    CHECK(st.ra_preambles == 2u);
    CHECK(st.rar_sent == 2u);
    CHECK(st.ul_prb_collisions == 0u);
    for (uint16_t t = 1u; t < 0xfff0u; t++) if (mac_rnti_in_use(t)) mac_rnti_release(t);
    free(p);
}

/* The PUCCH PDUs of a UE in a UL_TTI (OAI envelope as in pusch_layers_in;
 * PUCCH body per SCF Table 3.4.3.3-1: rnti u16, handle u32, bwp u16 x2,
 * scs, cp, formatType at 12, ..., srFlag at 39, bitLenHarq u16 at 40,
 * bitLenCsiPart1 u16 at 42). */
struct pucch_seen { uint8_t format, sr; uint16_t harq, csi; };
static unsigned pucchs_in(const struct emitted *e, uint16_t rnti, struct pucch_seen *out, unsigned cap)
{
    uint32_t off = 9u; const uint8_t *b = e->body; unsigned n = 0;
    const unsigned n_pdus = b[4];
    for (unsigned i = 0; i < n_pdus && off + 4u <= e->len; i++) {
        const uint16_t type = (uint16_t)((b[off] << 8) | b[off + 1]), size = (uint16_t)((b[off + 2] << 8) | b[off + 3]);
        if (size < 4u || off + size > e->len) break;
        const uint8_t *pb = b + off + 4u;
        if (type == 2u && size >= 4u + 44u && (uint16_t)((pb[0] << 8) | pb[1]) == rnti && n < cap) {
            out[n].format = pb[12]; out[n].sr = pb[39];
            out[n].harq = (uint16_t)((pb[40] << 8) | pb[41]); out[n].csi = (uint16_t)((pb[42] << 8) | pb[43]);
            n++;
        }
        off += size;
    }
    return n;
}

/* HARQ-ACK in the UE's CSI report slot: one format-2 PUCCH carries the
 * codebook and the report (TS 38.213 9.2.5.2, the UE is provided
 * simultaneousHARQ-ACK-CSI), never two PUCCHs of the UE in the slot. */
static void test_harq_ack_with_csi(void)
{
    policy();
    struct gnb_radio_cfg ref = test_reference_radio_config();
    /* The format-2 resource sized as the RRC projection sizes it, for the
     * HARQ-ACK codebook, the SR bit and the report together (TS 38.213
     * 9.2.5.2: O_UCI within the PRBs at maxCodeRate). */
    ref.pucch_csi_nrof_prb = 6u; ref.pucch_csi_prb_stride = 12u;   /* blocks 0-5 and 12-17, clear of the format-0 PRB 8 */
    /* dl-DataToUL-ACK from 7: the last downlink slot before the report's
     * slot whose PDCCH candidates are free for this C-RNTI acknowledges
     * there first. */
    for (unsigned k = 0; k < 8u; k++) ref.dl_data_to_ul_ack[k] = (uint8_t)(7u + k);
    gnb_radio_cfg_set(&ref);
    CHECK(gnb_radio_cfg_ready());
    struct plan *p = make_plan(6u);
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    uint64_t occ = UINT64_MAX;
    for (uint64_t a = 1u; a < 16u * 20u && occ == UINT64_MAX; a++)
        if (mac_prach_is_occasion(pc, (uint16_t)(a / 20u), (uint8_t)(a % 20u), c->scs_common, c->prach_sub_c_spacing, c->fr2)) occ = a;
    CHECK(occ != UINT64_MAX);
    run_slots(p, 0u, (unsigned)occ + 1u);
    static uint8_t before[0x10000];
    for (uint32_t k = 1u; k < 0xfff0u; k++) before[k] = (uint8_t)(mac_rnti_in_use((uint16_t)k) ? 1u : 0u);
    plan_on_rach(p, 11u, 0u, (uint16_t)(occ / 20u), (uint16_t)(occ % 20u), 0u, 0u);
    run_slots(p, occ + 1u, 40u);
    uint16_t tc = 0;
    for (uint16_t k = 1u; k < 0xfff0u && !tc; k++) if (!before[k] && mac_rnti_in_use(k)) tc = k;
    CHECK(tc != 0u);
    const uint8_t crid[6] = { 9, 8, 7, 6, 5, 4 };
    plan_on_crc(p, tc, 0u, 1, 0u, 0u);
    plan_on_msg3(p, tc, crid);
    const uint8_t rrc[] = { 0x20, 0x40, 0x03, 0x8a, 0x22, 0x01, 0x00 };
    CHECK(plan_on_msg4_rrc(p, tc, rrc, sizeof(rrc)) == 0);
    g_n_out = 0;
    uint64_t live = occ + 41u;
    const struct emitted *m4 = NULL;
    for (unsigned k = 0; k < 40u && !m4; k++) { run_slots(p, live, 1u); live++; m4 = find_carrying(NFAPI_MSG_TX_DATA_REQ, crid, 6u); }
    CHECK(m4 != NULL);
    if (!m4) { free(p); return; }
    const uint64_t m4_abs = (live / 20480u) * 20480u + (uint64_t)m4->sfn * 20u + m4->slot;
    const uint64_t fb_abs = m4_abs + msg4_k1_of(m4_abs);
    while (live <= fb_abs) { run_slots(p, live, 1u); live++; }
    plan_on_harq_ack(p, tc, (uint16_t)((fb_abs / 20u) % 1024u), (uint16_t)(fb_abs % 20u), 0u, 1);
    const uint32_t ue = 31u; const uint8_t lcid = 4u;
    CHECK(rlc_ent_establish_srb1_default(ue) != NULL);
    CHECK(um_drb(ue, lcid) != NULL);
    CHECK(plan_on_ue_establish(p, ue, tc, 0u) == 0);
    CHECK(plan_on_lch(p, ue, tc, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
    /* Data in every slot over more than one report period. */
    uint8_t sdu[64]; memset(sdu, 0x77, sizeof(sdu));
    unsigned muxed = 0, split = 0, csi_slots = 0;
    for (unsigned k = 0; k < 2u * r->csi_report_period + 20u; k++) {
        (void)plan_on_dl_sdu(p, ue, 1u, lcid, sdu, sizeof(sdu));
        g_n_out = 0;
        run_slots(p, live, 1u); live++;
        for (unsigned i = 0; i < g_n_out; i++) {
            if (g_out[i].msg_id != NFAPI_MSG_UL_TTI_REQ) continue;
            const uint64_t abs = (live / 20480u) * 20480u + (uint64_t)g_out[i].sfn * 20u + g_out[i].slot;
            if (abs % r->csi_report_period != gnb_csi_report_offset_for_rnti(tc)) continue;
            struct pucch_seen ps[4];
            const unsigned n = pucchs_in(&g_out[i], tc, ps, 4u);
            if (n) csi_slots++;
            if (n > 1u) split++;
            for (unsigned q = 0; q < n; q++)
                if (ps[q].harq) { CHECK(ps[q].format == 2u && ps[q].csi == r->csi_report_bits); muxed++; }
        }
    }
    CHECK(csi_slots >= 1u);
    CHECK(muxed >= 1u);
    CHECK(split == 0u);
    plan_on_ue_release(p, ue);
    rlc_ent_release(ue, 1u); rlc_ent_release(ue, lcid);
    free(p);
    ref = test_reference_radio_config();
    gnb_radio_cfg_set(&ref);
}

/* The PUSCH PDU of a UE in a UL_TTI (envelope as in pusch_layers_in):
 * pduBitmap and, when its bit 1 is set, the puschUci part that follows
 * the puschData part (SCF Tables 3.4.3.2-5/-6: rvIndex at 82 ... numCb
 * u16 at 89, then harqAckBitLength u16, csiPart1BitLength u16,
 * flagCsiPart2 u16, alphaScaling, betaOffsetHarqAck, betaOffsetCsi1,
 * betaOffsetCsi2). */
struct pusch_seen { uint16_t bitmap, harq, csi1, csi2; uint8_t alpha, beta_harq, beta_csi1, beta_csi2; };
static int pusch_in(const struct emitted *e, uint16_t rnti, struct pusch_seen *out)
{
    uint32_t off = 9u; const uint8_t *b = e->body;
    const unsigned n_pdus = b[4];
    for (unsigned i = 0; i < n_pdus && off + 4u <= e->len; i++) {
        const uint16_t type = (uint16_t)((b[off] << 8) | b[off + 1]), size = (uint16_t)((b[off + 2] << 8) | b[off + 3]);
        if (size < 4u || off + size > e->len) break;
        const uint8_t *pb = b + off + 4u;
        if (type == 1u && size >= 4u + 91u && (uint16_t)((pb[2] << 8) | pb[3]) == rnti) {
            memset(out, 0, sizeof(*out));
            out->bitmap = (uint16_t)((pb[0] << 8) | pb[1]);
            if ((out->bitmap & 0x3u) == 0x3u && size >= 4u + 101u) {
                out->harq = (uint16_t)((pb[91] << 8) | pb[92]); out->csi1 = (uint16_t)((pb[93] << 8) | pb[94]);
                out->csi2 = (uint16_t)((pb[95] << 8) | pb[96]);
                out->alpha = pb[97]; out->beta_harq = pb[98]; out->beta_csi1 = pb[99]; out->beta_csi2 = pb[100];
            }
            return 1;
        }
        off += size;
    }
    return 0;
}

/* A connected UE with a UM DRB, through random access, Msg4 and its
 * acknowledgement; *live is the next slot to run. */
static uint16_t attach_connected_ue(struct plan *p, uint64_t *live, uint32_t ue, uint8_t lcid)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    uint64_t occ = UINT64_MAX;
    for (uint64_t a = 1u; a < 16u * 20u && occ == UINT64_MAX; a++)
        if (mac_prach_is_occasion(pc, (uint16_t)(a / 20u), (uint8_t)(a % 20u), c->scs_common, c->prach_sub_c_spacing, c->fr2)) occ = a;
    CHECK(occ != UINT64_MAX);
    run_slots(p, 0u, (unsigned)occ + 1u);
    static uint8_t before[0x10000];
    for (uint32_t k = 1u; k < 0xfff0u; k++) before[k] = (uint8_t)(mac_rnti_in_use((uint16_t)k) ? 1u : 0u);
    plan_on_rach(p, 11u, 0u, (uint16_t)(occ / 20u), (uint16_t)(occ % 20u), 0u, 0u);
    run_slots(p, occ + 1u, 40u);
    uint16_t tc = 0;
    for (uint16_t k = 1u; k < 0xfff0u && !tc; k++) if (!before[k] && mac_rnti_in_use(k)) tc = k;
    CHECK(tc != 0u);
    if (!tc) return 0u;
    const uint8_t crid[6] = { 9, 8, 7, 6, 5, 4 };
    plan_on_crc(p, tc, 0u, 1, 0u, 0u);
    plan_on_msg3(p, tc, crid);
    const uint8_t rrc[] = { 0x20, 0x40, 0x03, 0x8a, 0x22, 0x01, 0x00 };
    CHECK(plan_on_msg4_rrc(p, tc, rrc, sizeof(rrc)) == 0);
    g_n_out = 0;
    *live = occ + 41u;
    const struct emitted *m4 = NULL;
    for (unsigned k = 0; k < 40u && !m4; k++) { run_slots(p, *live, 1u); (*live)++; m4 = find_carrying(NFAPI_MSG_TX_DATA_REQ, crid, 6u); }
    CHECK(m4 != NULL);
    if (!m4) return 0u;
    const uint64_t m4_abs = (*live / 20480u) * 20480u + (uint64_t)m4->sfn * 20u + m4->slot;
    const uint64_t fb_abs = m4_abs + msg4_k1_of(m4_abs);
    while (*live <= fb_abs) { run_slots(p, *live, 1u); (*live)++; }
    plan_on_harq_ack(p, tc, (uint16_t)((fb_abs / 20u) % 1024u), (uint16_t)(fb_abs % 20u), 0u, 1);
    CHECK(rlc_ent_establish_srb1_default(ue) != NULL);
    CHECK(um_drb(ue, lcid) != NULL);
    CHECK(plan_on_ue_establish(p, ue, tc, 0u) == 0);
    CHECK(plan_on_lch(p, ue, tc, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
    return tc;
}

/* UCI on PUSCH. A UE with downlink data in every slot acknowledges in
 * the uplink slots; its scheduling requests ask for PUSCHs there too.
 * With a PHY that decodes UCI on a PUSCH, the grant goes into a slot
 * that holds the UE's HARQ-ACK: the PUSCH PDU carries the puschUci part
 * (the codebook's bits, the configured beta offset for that many bits,
 * alpha) and no PUCCH of the UE is armed in the slot (TS 38.213 clause
 * 9: "multiplexes only HARQ-ACK information, UEIRI and CSI reports, if
 * any, from the UCI in the PUSCH transmission and does not transmit the
 * PUCCH"). Without that PHY, no PUSCH PDU ever carries the part and the
 * UE's PUSCH and PUCCH never share a slot. */
static void run_uci_on_pusch(uint8_t phy_uci, unsigned *muxed_out, unsigned *shared_out, unsigned *puschs_out)
{
    policy();
    g_phy_uci_on_pusch = phy_uci;
    struct plan *p = make_plan(6u);
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    uint64_t live = 0; const uint32_t ue = 33u; const uint8_t lcid = 4u;
    const uint16_t tc = attach_connected_ue(p, &live, ue, lcid);
    if (!tc) { free(p); return; }
    uint8_t sdu[64]; memset(sdu, 0x55, sizeof(sdu));
    unsigned muxed = 0, shared = 0, puschs = 0;
    for (unsigned k = 0; k < 400u; k++) {
        (void)plan_on_dl_sdu(p, ue, 1u, lcid, sdu, sizeof(sdu));
        if (k % 4u == 0u) plan_on_sr(p, tc, (uint16_t)((live / 20u) % 1024u), (uint16_t)(live % 20u));
        g_n_out = 0;
        run_slots(p, live, 1u); live++;
        for (unsigned i = 0; i < g_n_out; i++) {
            if (g_out[i].msg_id != NFAPI_MSG_UL_TTI_REQ) continue;
            struct pusch_seen ps; struct pucch_seen pc[4];
            if (!pusch_in(&g_out[i], tc, &ps)) continue;
            puschs++;
            const unsigned n_pucch = pucchs_in(&g_out[i], tc, pc, 4u);
            if (n_pucch) shared++;
            CHECK((ps.bitmap & 0x1u) == 0x1u);
            if (ps.bitmap & 0x2u) {
                muxed++;
                CHECK(ps.harq >= 1u || ps.csi1 == r->csi_report_bits);
                CHECK(ps.csi2 == 0u && ps.alpha == r->uci_on_pusch_scaling);
                if (ps.harq) CHECK(ps.beta_harq == (ps.harq <= 2u ? r->beta_offset_ack_index1
                                                    : ps.harq <= 11u ? r->beta_offset_ack_index2 : r->beta_offset_ack_index3));
                if (ps.csi1) CHECK(ps.beta_csi1 == (ps.csi1 <= 11u ? r->beta_offset_csi_part1_index1 : r->beta_offset_csi_part1_index2));
                /* The UE acknowledges: the plan expects the codebook on the PUSCH. */
                for (uint16_t bit = 0; bit < ps.harq; bit++)
                    plan_on_harq_ack(p, tc, g_out[i].sfn, g_out[i].slot, (uint8_t)bit, 1);
            }
            plan_on_crc(p, tc, 0u, 1, g_out[i].sfn, g_out[i].slot);
        }
    }
    *muxed_out = muxed; *shared_out = shared; *puschs_out = puschs;
    plan_on_ue_release(p, ue);
    rlc_ent_release(ue, 1u); rlc_ent_release(ue, lcid);
    free(p);
    g_phy_uci_on_pusch = 0u;
}
/* The RRM slice policy on the air (sched/gnb_slice.h). Two full-buffer
 * UEs in two slices; the policy's maximum caps the first slice's PDSCH
 * PRBs in every slot, the second takes the rest. Then the first slice's
 * dedicated share is kept free of the second while the first is idle,
 * and its prioritized share only while it has data. */
static void test_slice_policy(void)
{
    policy();
    g_phy_uci_on_pusch = 0u;
    struct plan *p = make_plan(6u);
    const uint16_t n_prb = gnb_up_cell()->dl_grid_size;
    uint64_t live = 0; const uint8_t lcid = 4u;
    const uint16_t ra = attach_connected_ue(p, &live, 41u, lcid);
    if (!ra) { free(p); return; }
    /* A second UE: its own preamble occasion after the first is connected. */
    const struct gnb_cell_params *c = gnb_up_cell();
    const struct mac_prach_cfg *pc = mac_prach_cfg_get(c->prach_config_index);
    uint64_t occ = 0;
    for (uint64_t a = live + 1u; a < live + 400u && !occ; a++)
        if (mac_prach_is_occasion(pc, (uint16_t)((a / 20u) % 1024u), (uint8_t)(a % 20u), c->scs_common, c->prach_sub_c_spacing, c->fr2)) occ = a;
    CHECK(occ != 0u);
    while (live <= occ) { run_slots(p, live, 1u); live++; }
    static uint8_t before[0x10000];
    for (uint32_t k = 1u; k < 0xfff0u; k++) before[k] = (uint8_t)(mac_rnti_in_use((uint16_t)k) ? 1u : 0u);
    plan_on_rach(p, 12u, 0u, (uint16_t)((occ / 20u) % 1024u), (uint16_t)(occ % 20u), 0u, 0u);
    run_slots(p, live, 40u); live += 40u;
    uint16_t rb = 0;
    for (uint16_t k = 1u; k < 0xfff0u && !rb; k++) if (!before[k] && mac_rnti_in_use(k)) rb = k;
    CHECK(rb != 0u);
    if (!rb) { free(p); return; }
    const uint8_t crid[6] = { 1, 2, 3, 4, 5, 6 };
    plan_on_crc(p, rb, 0u, 1, 0u, 0u);
    plan_on_msg3(p, rb, crid);
    const uint8_t rrc[] = { 0x20, 0x40, 0x03, 0x8a, 0x22, 0x01, 0x00 };
    CHECK(plan_on_msg4_rrc(p, rb, rrc, sizeof(rrc)) == 0);
    g_n_out = 0;
    const struct emitted *m4 = NULL;
    for (unsigned k = 0; k < 40u && !m4; k++) { run_slots(p, live, 1u); live++; m4 = find_carrying(NFAPI_MSG_TX_DATA_REQ, crid, 6u); }
    CHECK(m4 != NULL);
    if (!m4) { free(p); return; }
    const uint64_t m4_abs = (live / 20480u) * 20480u + (uint64_t)m4->sfn * 20u + m4->slot;
    const uint64_t fb_abs = m4_abs + msg4_k1_of(m4_abs);
    while (live <= fb_abs) { run_slots(p, live, 1u); live++; }
    plan_on_harq_ack(p, rb, (uint16_t)((fb_abs / 20u) % 1024u), (uint16_t)(fb_abs % 20u), 0u, 1);
    CHECK(rlc_ent_establish_srb1_default(42u) != NULL);
    CHECK(um_drb(42u, lcid) != NULL);
    CHECK(plan_on_ue_establish(p, 42u, rb, 0u) == 0);
    /* The DRBs' S-NSSAIs: UE a in slice 1/000001, UE b in slice 2 (no SD). */
    CHECK(plan_on_lch(p, 41u, ra, lcid, 3u, 8u, 64u, 100u, 9u, 0u, 1u, 1u, 0x000001u) == 0);
    CHECK(plan_on_lch(p, 42u, rb, lcid, 3u, 8u, 64u, 100u, 9u, 0u, 2u, 0u, 0u) == 0);
    /* Slice a: at most 30 percent of the downlink PRBs. */
    struct gnb_slice_policy pol[2] = {
        { .sst = 1u, .sd_present = 1u, .sd = 0x000001u, .dl_max_pct = 30u, .ul_max_pct = 100u },
        { .sst = 2u, .dl_max_pct = 100u, .ul_max_pct = 100u },
    };
    CHECK(plan_slice_policy_set(pol, 2u) == PLAN_CFG_OK);
    /* Refused: a floor above the cap, sums above 100. */
    struct gnb_slice_policy bad = { .sst = 3u, .dl_max_pct = 20u, .dl_min_pct = 30u, .ul_max_pct = 100u };
    CHECK(plan_slice_policy_set(&bad, 1u) == PLAN_CFG_BAD_SLICES);
    struct gnb_slice_policy bad2[2] = { { .sst = 3u, .dl_max_pct = 100u, .dl_min_pct = 60u, .ul_max_pct = 100u },
                                        { .sst = 4u, .dl_max_pct = 100u, .dl_min_pct = 50u, .ul_max_pct = 100u } };
    CHECK(plan_slice_policy_set(bad2, 2u) == PLAN_CFG_BAD_SLICES);
    CHECK(plan_slice_policy_get(NULL, 0u) == 0u && gnb_slice_policy_count() == 2u);
    /* Slice a idle with a dedicated share of 40 percent: slice b never
     * takes more than 60 percent; with a prioritized (min) share instead,
     * an idle slice a leaves everything to b. */
    uint8_t sdu[1400]; memset(sdu, 0x66, sizeof(sdu));
    unsigned max_b = 0, slots_b = 0;
    pol[0].dl_max_pct = 100u; pol[0].dl_min_pct = 40u; pol[0].dl_dedicated_pct = 40u;
    CHECK(plan_slice_policy_set(pol, 2u) == PLAN_CFG_OK);
    unsigned over_b = 0;
    for (unsigned k = 0; k < 120u; k++) {
        for (unsigned q = 0; q < 4u; q++) (void)plan_on_dl_sdu(p, 42u, 1u, lcid, sdu, sizeof(sdu));
        g_n_out = 0;
        run_slots(p, live, 1u); live++;
        for (unsigned i = 0; i < g_n_out; i++) {
            if (g_out[i].msg_id != NFAPI_MSG_DL_TTI_REQ) continue;
            struct pdsch_seen ps[4]; unsigned n = pdschs_in(&g_out[i], rb, ps, 4u), prb_b = 0;
            for (unsigned q = 0; q < n; q++) prb_b += ps[q].rb_size;
            if (n) { slots_b++; if (prb_b > n_prb - n_prb * 40u / 100u) over_b++; if (prb_b > max_b) max_b = prb_b; }
        }
        for (unsigned pid = 0; pid < gnb_capacity_harq_processes(); pid++) plan_on_harq_result(p, 42u, (uint8_t)pid, 1);
    }
    CHECK(slots_b >= 20u && over_b == 0u);
    printf("  slice policy: dedicated 40%% of an idle slice kept free (slice b at most %u of %u PRB)\n", max_b, n_prb);
    pol[0].dl_dedicated_pct = 0u;                    /* prioritized only: free while a is idle */
    CHECK(plan_slice_policy_set(pol, 2u) == PLAN_CFG_OK);
    max_b = 0;
    for (unsigned k = 0; k < 120u; k++) {
        for (unsigned q = 0; q < 4u; q++) (void)plan_on_dl_sdu(p, 42u, 1u, lcid, sdu, sizeof(sdu));
        g_n_out = 0;
        run_slots(p, live, 1u); live++;
        for (unsigned i = 0; i < g_n_out; i++) {
            if (g_out[i].msg_id != NFAPI_MSG_DL_TTI_REQ) continue;
            struct pdsch_seen ps[4]; unsigned n = pdschs_in(&g_out[i], rb, ps, 4u), prb_b = 0;
            for (unsigned q = 0; q < n; q++) prb_b += ps[q].rb_size;
            if (prb_b > max_b) max_b = prb_b;
        }
        for (unsigned pid = 0; pid < gnb_capacity_harq_processes(); pid++) plan_on_harq_result(p, 42u, (uint8_t)pid, 1);
    }
    CHECK(max_b > n_prb - n_prb * 40u / 100u);
    printf("  slice policy: prioritized 40%% of an idle slice released (slice b up to %u of %u PRB)\n", max_b, n_prb);
    /* Both busy under the cap of slice a: 30 percent. */
    pol[0].dl_max_pct = 30u; pol[0].dl_min_pct = 0u; pol[0].dl_dedicated_pct = 0u;
    CHECK(plan_slice_policy_set(pol, 2u) == PLAN_CFG_OK);
    unsigned slots_a = 0, over_a = 0, max_a = 0; max_b = 0; slots_b = 0;
    for (unsigned k = 0; k < 200u; k++) {
        for (unsigned q = 0; q < 4u; q++) { (void)plan_on_dl_sdu(p, 41u, 1u, lcid, sdu, sizeof(sdu)); (void)plan_on_dl_sdu(p, 42u, 1u, lcid, sdu, sizeof(sdu)); }
        g_n_out = 0;
        run_slots(p, live, 1u); live++;
        for (unsigned i = 0; i < g_n_out; i++) {
            if (g_out[i].msg_id != NFAPI_MSG_DL_TTI_REQ) continue;
            struct pdsch_seen ps[4];
            unsigned n = pdschs_in(&g_out[i], ra, ps, 4u), prb_a = 0, prb_b = 0;
            for (unsigned q = 0; q < n; q++) { prb_a += ps[q].rb_size; /* the UE acknowledges */ }
            if (n) { slots_a++; if (prb_a > n_prb * 30u / 100u) over_a++; if (prb_a > max_a) max_a = prb_a; }
            n = pdschs_in(&g_out[i], rb, ps, 4u);
            for (unsigned q = 0; q < n; q++) prb_b += ps[q].rb_size;
            if (n) { slots_b++; if (prb_b > max_b) max_b = prb_b; }
        }
        /* Every block is acknowledged at its HARQ-ACK slot: the plan expects
         * the bits on the PUCCH k1 slots later; acknowledging by process id
         * keeps the test independent of the codebook position. */
        for (unsigned pid = 0; pid < gnb_capacity_harq_processes(); pid++) {
            plan_on_harq_result(p, 41u, (uint8_t)pid, 1);
            plan_on_harq_result(p, 42u, (uint8_t)pid, 1);
        }
    }
    CHECK(slots_a >= 20u && slots_b >= 20u);
    CHECK(over_a == 0u);
    CHECK(max_b > n_prb * 30u / 100u);
    printf("  slice policy: slice a capped at 30%% (%u PRB max of %u, %u slots, %u over), slice b up to %u PRB\n",
           max_a, n_prb, slots_a, over_a, max_b);
    CHECK(plan_slice_policy_set(NULL, 0u) == PLAN_CFG_OK);
    plan_on_ue_release(p, 41u); plan_on_ue_release(p, 42u);
    rlc_ent_release(41u, 1u); rlc_ent_release(41u, lcid); rlc_ent_release(42u, 1u); rlc_ent_release(42u, lcid);
    free(p);
}

static void test_uci_on_pusch(void)
{
    unsigned muxed = 0, shared = 0, puschs = 0;
    run_uci_on_pusch(1u, &muxed, &shared, &puschs);
    CHECK(puschs >= 10u);
    CHECK(muxed >= 1u);
    CHECK(shared == 0u);
    unsigned muxed0 = 0, shared0 = 0, puschs0 = 0;
    run_uci_on_pusch(0u, &muxed0, &shared0, &puschs0);
    CHECK(puschs0 >= 10u);
    CHECK(muxed0 == 0u);
    CHECK(shared0 == 0u);
    printf("  uci on pusch: %u/%u PUSCHs carried UCI with the PHY able, %u/%u without; no shared slot\n",
           muxed, puschs, muxed0, puschs0);
}

/* The DM-RS symbol mask of a UE's first PDSCH in a DL_TTI (SCF Table
 * 3.4.2.2-1: after the codewords dataScramblingId u16, nrOfLayers,
 * transmissionScheme, refPoint, dlDmrsSymbPos u16), 0 when none. */
static uint16_t pdsch_dmrs_in(const struct emitted *e, uint16_t rnti)
{
    uint32_t off = 6u; const uint8_t *b = e->body;
    const unsigned n_pdus = b[4];
    for (unsigned i = 0; i < n_pdus && off + 4u <= e->len; i++) {
        const uint16_t type = (uint16_t)((b[off] << 8) | b[off + 1]), size = (uint16_t)((b[off + 2] << 8) | b[off + 3]);
        if (size < 4u || off + size > e->len) break;
        const uint8_t *pb = b + off + 4u;
        if (type == 1u && size >= 4u + 32u && (uint16_t)((pb[2] << 8) | pb[3]) == rnti) {
            const unsigned l = 13u + 10u * pb[12] + 2u;
            return (uint16_t)((pb[l + 3u] << 8) | pb[l + 4u]);
        }
        off += size;
    }
    return 0u;
}

/* The special slot's leading downlink symbols (TS 38.213 11.1) carry a
 * PDSCH on the row of the list that fits them (TS 38.214 5.1.2.1), with
 * the DM-RS of that duration and a smaller transport block than the
 * same PRBs give in a downlink slot (N_RE, TS 38.214 5.1.3.2); without
 * such a row the special slot stays empty. */
static void test_special_slot_pdsch(void)
{
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    pol.peer_min_k1_slots = 1u;                  /* slot 7 + k1 1 = the uplink slot 8 */
    gnb_sched_policy_set(&pol);
    struct gnb_cell_params cell;
    CHECK(test_reference_cell(&cell) == 0);
    cell.slot_dl_symbols[7] = 10u;               /* nrofDownlinkSymbols of the special slot */
    CHECK(gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) == 0);
    CHECK(gnb_slot_dl_symbols(gnb_up_cell(), 17u) == 10u && gnb_slot_dl_symbols(gnb_up_cell(), 3u) == 14u);
    struct gnb_radio_cfg radio = test_reference_radio_config();
    for (int with_row = 1; with_row >= 0; with_row--) {
        /* Row 2 of the list: S 2, L 8; mapping type A, l0 = 2, l_d 10:
         * pos2 (DCI 1_0) l0, 6, 9; pos1 (dedicated) l0, 9 (TS 38.211
         * Table 7.4.1.1.2-3). */
        radio.dl_special_time_domain_assignment = 2u;
        radio.dl_special_start_symbol = 2u; radio.dl_special_num_symbols = with_row ? 8u : 0u;
        radio.dl_special_dmrs_symb_pos = 0x0244u; radio.dl_special_dedicated_dmrs_symb_pos = 0x0204u;
        gnb_radio_cfg_set(&radio);
        CHECK(gnb_radio_cfg_ready());
        struct plan *p = make_plan(6u);
        const uint32_t ue = 41u; const uint16_t rnti = (uint16_t)(0x4641u + with_row); const uint8_t lcid = 4u;
        CHECK(rlc_ent_establish_srb1_default(ue) != NULL && um_drb(ue, lcid) != NULL);
        run_slots(p, 0u, 2u);
        CHECK(plan_on_ue_establish(p, ue, rnti, 0u) == 0);
        CHECK(plan_on_lch(p, ue, rnti, lcid, 3u, 8u, 64u, 100u, &qos9, 0u, 0u, 0u) == 0);
        uint8_t sdu[200]; memset(sdu, 0x3c, sizeof(sdu));
        unsigned special = 0, normal = 0; uint32_t tbs_special = 0, tbs_normal = 0;
        uint64_t live = 2u;
        for (unsigned k = 0; k < 60u; k++) {
            (void)plan_on_dl_sdu(p, ue, 1u, lcid, sdu, sizeof(sdu));
            g_n_out = 0;
            run_slots(p, live, 1u); live++;
            for (unsigned i = 0; i < g_n_out; i++) {
                if (g_out[i].msg_id != NFAPI_MSG_DL_TTI_REQ) continue;
                struct pdsch_seen seen[2];
                if (pdschs_in(&g_out[i], rnti, seen, 2u) == 0u) continue;
                if (g_out[i].slot % 10u == 7u) {
                    special++; tbs_special = seen[0].tbs[0];
                    CHECK(pdsch_dmrs_in(&g_out[i], rnti) == 0x0244u);
                } else {
                    normal++; tbs_normal = seen[0].tbs[0];
                    CHECK(gnb_slot_is_dl(gnb_up_cell(), g_out[i].slot));
                    CHECK(pdsch_dmrs_in(&g_out[i], rnti) == radio.dl_data_dmrs_symb_pos);
                }
            }
        }
        CHECK(normal >= 1u);
        if (with_row) { CHECK(special >= 1u); CHECK(tbs_special > 0u && tbs_normal > 0u); }
        else CHECK(special == 0u);
        plan_on_ue_release(p, ue);
        rlc_ent_release(ue, 1u); rlc_ent_release(ue, lcid);
        free(p);
    }
    CHECK(test_reference_cell(&cell) == 0);
    CHECK(gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) == 0);
    radio = test_reference_radio_config();
    gnb_radio_cfg_set(&radio);
    policy();
}

int main(void)
{
    printf("test_plan:\n");
    struct gnb_cell_params cell;
    gnb_up_config_t up = test_loopback_up_config();
    CHECK(gnb_up_init(&up) == 0);
    CHECK(test_reference_cell(&cell) == 0);
    CHECK(gnb_up_cell_config(cell.phys_cell_id, &cell, sizeof(cell)) == 0);
    policy();
    struct gnb_radio_cfg radio = test_reference_radio_config();
    gnb_radio_cfg_set(&radio);
    CHECK(gnb_radio_cfg_ready());
    mib_table();
    mac_rnti_init();
    test_dl_data_path();
    test_random_access();
    test_two_codewords();
    test_ues_per_slot_cap();
    test_harq_ack_with_csi();
    test_special_slot_pdsch();
    test_msg3_prbs_across_ra_rntis();
    test_uci_on_pusch();
    test_slice_policy();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
