/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_qos.c - see gnb_qos.h.
 */
#include "sched/gnb_qos.h"
#include "sched/gnb_ctx.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <string.h>

/* TS 23.501 Table 5.7.4-1 (standardised 5QI values, subset). */
/* 5QI characteristics: TS 23.501 Table 5.7.4-1, "Standardized 5QI to
 * QoS characteristics mapping", now held in specs/3gpp/architecture
 * and checked row by row.
 *
 * Rows read directly from the clause and confirmed: 5QI 1 (20/100ms/
 * 10-2), 2 (40/150ms/10-3), 3 (30/50ms/10-3), 4 (50/300ms/10-6),
 * 5 (10/100ms/10-6), 6 (60/300ms/10-6), 65 (7/75ms/10-2),
 * 66 (20/100ms/10-2), 67 (15/100ms/10-3), 82 (19/10ms/10-4),
 * 83 (22/10ms/10-4), 85 (21/5ms/10-5).
 *
 * 5QI 4 was wrong here: it carried per_exp 3 where the clause says
 * 10-6. Nothing reads per_exp today, so it changed no behaviour -- it
 * was simply a wrong number waiting for its first reader.
 *
 * 5QI 7, 8 and 9 were previously recorded here as UNCONFIRMED, because
 * their rows wrap across lines in the -layout rendering. They read
 * cleanly in the -table one and are now confirmed too: 7 (70/100ms/
 * 10-3), 8 (80/300ms/10-6), 9 (90/300ms/10-6) -- 8 and 9 share one
 * "300 ms / 10-6" cell in the table, which is what made the wrapped
 * rendering unreadable. Every row below is now read from the clause.
 *
 * There is NO guaranteed flow bit rate column in Table 5.7.4-1: a GFBR is
 * per QoS flow and arrives with the flow (F1AP GBR QoS Flow Information,
 * plan_on_lch), as a non-standardised 5QI's characteristics arrive in its
 * Dynamic 5QI Descriptor. */
/* TS 23.501 Table 5.7.4-1 "Standardized 5QI to QoS characteristics
 * mapping", every row of the clause, generated from the local PDF by
 * tools/spec-fetch/gen-5qi-table.py (5QI 69 and 70, the mission-critical
 * signalling and data of FRMCS, were missing from the hand-held subset
 * this replaced: an unlisted 5QI had no delay budget). */
#include "gnb_qos_5qi.gen.h"
static const struct qos_5qi_char k_5qi[] = GNB_5QI_TABLE;

const struct qos_5qi_char *qos_5qi(uint8_t fiveqi) {
    for (unsigned i = 0; i < sizeof(k_5qi)/sizeof(k_5qi[0]); i++)
        if (k_5qi[i].fiveqi == fiveqi) return &k_5qi[i];
    return NULL;
}

int qos_lch_config(struct qos_ctx *q, uint8_t lcid, uint8_t lcg,
                   uint8_t priority, uint32_t pbr_kbps, uint16_t bsd_ms,
                   uint8_t fiveqi, uint32_t qfi, uint16_t dyn_pdb_ms, uint32_t gfbr_kbps) {
    if (!q || lcid >= GNB_MAX_LCH || priority == 0u || priority > 16u)
        return -1;
    struct qos_lch *l = &q->lch[lcid];
    l->used = 1; l->lcid = lcid; l->lcg = lcg;
    l->priority = priority;
    l->pbr_kbps = pbr_kbps; l->bsd_ms = bsd_ms;
    l->bucket_bits = 0;
    l->fiveqi = fiveqi; l->qfi = qfi;
    l->dyn_pdb_ms = dyn_pdb_ms; l->gfbr_kbps = gfbr_kbps;
    l->override = 0u; l->backlog = 0u;
    return 0;
}

void qos_lch_remove(struct qos_ctx *q, uint8_t lcid) {
    if (!q || lcid >= GNB_MAX_LCH) return;
    memset(&q->lch[lcid], 0, sizeof(q->lch[lcid]));
}

/* SRB1 LCP values are an RRC/OAM contract. Zero initialization means
 * no policy has crossed the boundary; there is no compiled profile. */
struct srb1_state {
    uint8_t prio;
    uint32_t pbr;
    uint16_t bsd;
    uint8_t configured;
};
/* One per cell (sched/gnb_ctx.h). */
static struct srb1_state *SRB1(void)
{
    return gnb_ctx_state(GNB_CTX_QOS, sizeof(struct srb1_state), NULL);
}

void qos_srb_defaults(uint8_t prio, uint32_t pbr_kbps, uint16_t bsd_ms) {
    memset(SRB1(), 0, sizeof(struct srb1_state));
    if (prio == 0u || prio > 16u || bsd_ms == 0u) {
        GNB_ERROR("srb1-qos-rejected",
                  "SRB1 LCP requires priority 1..16 and non-zero BSD");
        return;
    }
    SRB1()->prio = prio;
    SRB1()->pbr = pbr_kbps;
    SRB1()->bsd = bsd_ms;
    SRB1()->configured = 1u;
}

int qos_srb_policy(uint8_t *prio, uint32_t *pbr_kbps, uint16_t *bsd_ms) {
    if (!prio || !pbr_kbps || !bsd_ms || !SRB1()->configured) return -1;
    *prio = SRB1()->prio;
    *pbr_kbps = SRB1()->pbr;
    *bsd_ms = SRB1()->bsd;
    return 0;
}

void qos_config_srbs(struct qos_ctx *q) {
    uint8_t prio;
    uint32_t pbr;
    uint16_t bsd;
    if (!q || qos_srb_policy(&prio, &pbr, &bsd) != 0) {
        GNB_ERROR("srb1-qos-missing",
                  "SRB1 remains unconfigured: no SMO/local LCP policy was pushed");
        return;
    }
    (void)qos_lch_config(q, 1u, 0u, prio, pbr, bsd, 0u, 0u, 0u, 0u);
}

void qos_bucket_tick(struct qos_ctx *q, uint32_t elapsed_ms) {
    for (unsigned i = 0; i < GNB_MAX_LCH; i++) {
        struct qos_lch *l = &q->lch[i];
        if (!l->used) continue;
        if (l->pbr_kbps == 0xffffffffu) { l->bucket_bits = 1 << 30; continue; }
        /* TS 38.321 5.4.3.1.1 -- the text is in General, not under
         * the 5.4.3.1 heading above it:
         *   "increment Bj by the product PBR x T before every instance
         *    of the LCP procedure, where T is the time elapsed since Bj
         *    was last incremented"
         * and the same clause caps Bj at PBR x BSD. */
        int64_t inc = (int64_t)l->pbr_kbps * (int64_t)elapsed_ms;  /* kbps*ms = bits */
        int64_t cap = (int64_t)l->pbr_kbps * (int64_t)l->bsd_ms;
        l->bucket_bits += inc;
        if (l->bucket_bits > cap) l->bucket_bits = cap;
    }
}

void qos_bucket_fold(struct qos_ctx *q, uint32_t now_ms) {
    if (now_ms > q->bucket_ms) qos_bucket_tick(q, now_ms - q->bucket_ms);
    q->bucket_ms = now_ms;
}

/* The channels whose data weighs the UE now: those holding downlink data
 * when the pass has flagged any, else every configured one. */
static int weighs(const struct qos_ctx *q, unsigned i)
{
    if (!q->lch[i].used) return 0;
    for (unsigned k = 0; k < GNB_MAX_LCH; k++)
        if (q->lch[k].used && q->lch[k].backlog) return q->lch[i].backlog;
    return 1;
}

uint16_t qos_ue_pdb_ms(const struct qos_ctx *q) {
    uint16_t best = 0;
    for (unsigned i = 0; i < GNB_MAX_LCH; i++) {
        if (!weighs(q, i)) continue;
        /* The flow's own descriptor, else the standardised 5QI's. */
        const struct qos_5qi_char *ch = qos_5qi(q->lch[i].fiveqi);
        const uint16_t pdb = q->lch[i].dyn_pdb_ms ? q->lch[i].dyn_pdb_ms : (ch ? ch->pdb_ms : 0u);
        if (pdb == 0) continue;
        if (best == 0 || pdb < best) best = pdb;
    }
    return best;
}

uint32_t qos_ue_gbr_kbps(const struct qos_ctx *q) {
    /* The GFBR of the UE's GBR flows with data: TS 38.473 9.3.1.46 gives
     * it "(provided there is data to deliver)". */
    uint64_t sum = 0;
    for (unsigned i = 0; i < GNB_MAX_LCH; i++)
        if (weighs(q, i)) sum += q->lch[i].gfbr_kbps;
    return sum > UINT32_MAX ? UINT32_MAX : (uint32_t)sum;
}

/* Logical channel prioritisation, TS 38.321 V19.3.0 5.4.3.1.3.
 *
 * The spec runs the allocation in two passes over the channels that have
 * data, both "in decreasing priority order":
 *
 *   - first, channels with Bj > 0;
 *   - then, "regardless of the value of Bj", the remainder, so a UE with
 *     every bucket drained still transmits.
 *
 * Two details of that clause are easy to lose:
 *
 *   - "NOTE 1: The value of Bj can be negative" -- hence int64_t, not an
 *     unsigned counter clamped at zero. A channel that overshoots its
 *     PBR must carry the debt forward.
 *   - "Logical channels with equal applied priority should be served
 *     equally." A plain ascending scan with a strict < comparison does
 *     NOT do this: the lowest LCID of a tied group wins every round and
 *     the others starve behind it. We therefore rotate the scan origin
 *     (lcp_rr) so each round starts one channel further on, which makes
 *     the winner of a tied group rotate through the group.
 *
 * Returns the chosen lcid, or 0xff if the UE has no channel with data. */
uint8_t qos_lcp_pick(struct qos_ctx *q,
                     int (*has_data)(uint8_t, void *), void *arg) {
    int best = -1; uint8_t best_prio = 0xff;
    const unsigned start = q->lcp_rr % GNB_MAX_LCH;

    /* Pass 1: decreasing priority order, among channels with Bj > 0. */
    for (unsigned n = 0; n < GNB_MAX_LCH; n++) {
        const unsigned i = (start + n) % GNB_MAX_LCH;
        const struct qos_lch *l = &q->lch[i];
        if (!l->used || !has_data(l->lcid, arg)) continue;
        if (l->bucket_bits > 0 && qos_applied_priority(l) < best_prio) {
            best_prio = qos_applied_priority(l); best = (int)i;
        }
    }
    /* Pass 2: decreasing priority order, regardless of the value of Bj. */
    if (best < 0) {
        best_prio = 0xff;
        for (unsigned n = 0; n < GNB_MAX_LCH; n++) {
            const unsigned i = (start + n) % GNB_MAX_LCH;
            const struct qos_lch *l = &q->lch[i];
            if (!l->used || !has_data(l->lcid, arg)) continue;
            if (qos_applied_priority(l) < best_prio) { best_prio = qos_applied_priority(l); best = (int)i; }
        }
    }
    if (best < 0) return 0xff;
    q->lcp_rr = (uint8_t)((best + 1) % GNB_MAX_LCH);   /* served equally: rotate */
    return (uint8_t)best;
}

/* Configured priority of one logical channel, 0xff if not configured.
 *
 * TS 38.321 5.4.3.1.3: "all the logical channels selected in clause
 * 5.4.3.1.2 are served in a strict decreasing priority order
 * (regardless of the value of Bj) until either the data for that
 * logical channel or the UL grant is exhausted, whichever comes first.
 * Logical channels with equal applied priority should be served
 * equally."
 *
 * Transmission order is by configured priority, then, and not by
 * arrival -- which is why this value is read at every allocation. */
uint8_t qos_lch_priority(const struct qos_ctx *q, uint8_t lcid) {
    if (lcid >= GNB_MAX_LCH || !q->lch[lcid].used) return 0xff;
    return qos_applied_priority(&q->lch[lcid]);
}

void qos_lch_debit(struct qos_ctx *q, uint8_t lcid, uint32_t bytes) {
    if (lcid >= GNB_MAX_LCH || !q->lch[lcid].used) return;
    if (q->lch[lcid].pbr_kbps == 0xffffffffu) return;
    q->lch[lcid].bucket_bits -= (int64_t)bytes * 8;
}

/* The UE's priority: the highest (lowest value) applied priority among
 * the channels that weigh it now -- those holding data -- so a DRB's
 * priority counts while it has data and SRB1's priority 1 does not lift
 * every UE alike while SRB1 is idle. */
uint8_t qos_ue_priority(const struct qos_ctx *q) {
    uint8_t p = 0xff;
    for (unsigned i = 0; i < GNB_MAX_LCH; i++)
        if (weighs(q, i) && qos_applied_priority(&q->lch[i]) < p) p = qos_applied_priority(&q->lch[i]);
    return p;
}
