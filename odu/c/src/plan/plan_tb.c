/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_tb.c - a UE's downlink transport block (TS 38.321 6.1.2): the MAC
 * CEs first, then its logical channels in the order of the logical
 * channel prioritization, each under the budget the PRBs give, built
 * through the MAC binding; what the block took leaves the queues only
 * once it is on the air (plan_tb_commit).
 */
#include "plan_internal.h"
#include "rlc/rlc_entity.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

#include <string.h>

void plan_tb_begin(struct plan_tb *w, struct plan *p, struct gnb_ue_ctx *u, struct plan_uex *x)
{
    memset(w, 0, sizeof(*w));
    w->p = p; w->u = u; w->x = x; w->now_ms = plan_abs_ms(p, p->live);
}

static int lc_has_data(uint8_t lcid, void *arg)
{
    struct plan_tb *w = arg;
    if (lcid >= PLAN_MAX_LC || w->served[lcid]) return 0;
    struct plan_lc *lc = &w->x->lc[lcid];
    if (!lc->used) return 0;
    if (lc->status_pending) return 1;
    if (plan_rlc_mode_of(w->p, w->x, lcid) != PLAN_RLC_NONE &&
        PLAN_RLC(w->p)->tx_volume(PLAN_RLC(w->p)->user, w->x->ue_id, lcid)) return 1;
    for (unsigned n = 0; n < PLAN_SDU_Q; n++)
        if (w->x->sdu[n].used && w->x->sdu[n].lcid == lcid) return 1;
    return 0;
}

static uint32_t tb_room(const struct plan_tb *w)
{
    /* The subheader of a MAC SDU carries an 8- or 16-bit L (TS 38.321
     * 6.1.2); the room is what a 16-bit one leaves. */
    const uint32_t hdr = 3u;
    if (w->bytes + hdr >= w->budget) return 0u;
    return w->budget - w->bytes - hdr;
}

static int tb_add(struct plan_tb *w, uint16_t lcid, const uint8_t *payload, uint32_t len)
{
    if (w->n_el >= PLAN_TB_MAX_ELEMS || len == 0u) return -1;
    const int hdr = PLAN_MAC(w->p)->subheader_len(PLAN_MAC(w->p)->user, lcid, len);
    if (hdr < 0 || w->bytes + (uint32_t)hdr + len > w->budget) return -1;
    w->el[w->n_el++] = (struct plan_mac_sdu){ .lcid = lcid, .len = len, .data = payload };
    w->bytes += (uint32_t)hdr + len;
    return 0;
}

/* MAC CEs first (TS 38.321 6.1.2: "MAC CEs are placed before any MAC SDU"). */
static void tb_fill_ces(struct plan_tb *w)
{
    for (unsigned k = 0; k < PLAN_MAX_CE; k++) {
        struct plan_ce *ce = &w->x->ce[k];
        if (!ce->used) continue;
        if (tb_add(w, ce->lcid, ce->body, ce->len) == 0) w->ce_used[k] = 1u;
    }
}

/* One logical channel: its STATUS PDU, then what RLC forms from its
 * retransmission buffer and the queued SDUs, under the remaining room. */
static void tb_fill_lc(struct plan_tb *w, uint8_t lcid)
{
    struct plan_lc *lc = &w->x->lc[lcid];
    const struct plan_rlc_api *rlc = PLAN_RLC(w->p);
    const int has_rlc = plan_rlc_mode_of(w->p, w->x, lcid) != PLAN_RLC_NONE;
    const uint32_t ue_id = w->x->ue_id;
    uint32_t lc_total = 0;
    /* PDUs already formed for this channel (a STATUS PDU built where the
     * receiving side ran) go as they are, control before data. */
    uint8_t order[PLAN_SDU_Q];
    unsigned n_order = plan_lc_queue(w->x, lcid, 1, order);
    for (unsigned q = 0; q < n_order && w->n_el < PLAN_TB_MAX_ELEMS; q++) {
        struct plan_sdu *s = &w->x->sdu[order[q]];
        if (tb_add(w, lcid, plan_sdu_bytes(w->x, s), s->len) != 0) break;
        lc_total += s->len;
        w->take[w->n_take++] = (struct plan_tb_take){ .sdu_idx = order[q], .consumed = s->len, .last = 1 };
    }
    if (!has_rlc) goto done;
    if (lc->status_pending) {
        uint32_t n = 0;
        uint32_t room = tb_room(w);
        if (room > PLAN_ARENA_BYTES - w->scratch_used) room = PLAN_ARENA_BYTES - w->scratch_used;
        uint8_t *out = w->scratch + w->scratch_used;
        if (room && rlc->status_pdu(rlc->user, ue_id, lcid, w->now_ms, room, out, &n) == 0 && n) {
            if (tb_add(w, lcid, out, n) == 0) {
                w->scratch_used += n; w->status_done[lcid] = 1u; lc_total += n;
                GNB_DEBUG("rlc-status-sent", "ue_id=%u LCID %u: STATUS PDU of %u bytes in the transport block", (unsigned)ue_id, (unsigned)lcid, (unsigned)n);
            }
        }
    }
    /* AM retransmissions before new data (TS 38.322 5.2.3.1). */
    while (rlc->tx_volume(rlc->user, ue_id, lcid) && w->n_el < PLAN_TB_MAX_ELEMS) {
        const uint32_t room = tb_room(w);
        if (room == 0u) goto done;
        uint8_t *out = w->scratch + w->scratch_used;
        uint32_t n = 0, consumed = 0; int last = 0;
        if (rlc->form_pdu(rlc->user, ue_id, lcid, w->now_ms, NULL, 0u, 0u, room, out,
                          PLAN_ARENA_BYTES - w->scratch_used, &n, &consumed, &last) != 0 || n == 0u)
            break;
        if (tb_add(w, lcid, out, n) != 0) break;
        w->scratch_used += n; lc_total += n;
    }
    n_order = plan_lc_queue(w->x, lcid, 0, order);
    for (unsigned q = 0; q < n_order && w->n_el < PLAN_TB_MAX_ELEMS; q++) {
        struct plan_sdu *s = &w->x->sdu[order[q]];
        const uint32_t room = tb_room(w);
        if (room == 0u) break;
        uint8_t *out = w->scratch + w->scratch_used;
        uint32_t n = 0, consumed = 0; int last = 0;
        if (rlc->form_pdu(rlc->user, ue_id, lcid, w->now_ms, plan_sdu_bytes(w->x, s), s->len, s->off, room, out,
                          PLAN_ARENA_BYTES - w->scratch_used, &n, &consumed, &last) != 0 || n == 0u)
            break;
        if (tb_add(w, lcid, out, n) != 0) break;
        w->scratch_used += n; lc_total += n;
        w->take[w->n_take++] = (struct plan_tb_take){ .sdu_idx = order[q], .consumed = consumed, .last = last };
        if (!last) break;                       /* a segment fills the rest */
    }
done:
    if (lc_total && w->n_lc_bytes < PLAN_TB_MAX_ELEMS) {
        w->lc_bytes_lcid[w->n_lc_bytes] = lcid; w->lc_bytes[w->n_lc_bytes] = lc_total; w->n_lc_bytes++;
    }
}

/* Apply what the TB took: SDUs consumed, CEs sent, status served, buckets debited. */
void plan_tb_commit(struct plan_tb *w, struct gnb_cell_ue *e)
{
    for (unsigned i = 0; i < w->n_take; i++) {
        struct plan_sdu *s = &w->x->sdu[w->take[i].sdu_idx];
        if (w->take[i].last) { if (s->used) { s->used = 0u; w->x->sdu_n--; } if (w->take[i].sdu_idx == w->x->sdu_head) w->x->sdu_head = (w->x->sdu_head + 1u) % PLAN_SDU_Q; }
        else s->off += w->take[i].consumed;
    }
    /* Keep the FIFO head on the oldest used entry. */
    for (unsigned n = 0; n < PLAN_SDU_Q && !w->x->sdu[w->x->sdu_head].used; n++)
        w->x->sdu_head = (w->x->sdu_head + 1u) % PLAN_SDU_Q;
    for (unsigned k = 0; k < PLAN_MAX_CE; k++) {
        if (!w->ce_used[k]) continue;
        if (w->x->ta_ce_lcid && w->x->ce[k].lcid == w->x->ta_ce_lcid) w->ta_ce = 1u;
        if (w->x->koff_ce_lcid && w->x->ce[k].lcid == w->x->koff_ce_lcid) w->koff_ce = 1u;
        w->x->ce[k].used = 0u;
    }
    for (unsigned l = 0; l < PLAN_MAX_LC; l++) if (w->status_done[l]) w->x->lc[l].status_pending = 0u;
    qos_bucket_fold(&e->qos, w->p->sched.now_ms);
    for (unsigned i = 0; i < w->n_lc_bytes; i++) qos_lch_debit(&e->qos, w->lc_bytes_lcid[i], w->lc_bytes[i]);
}

/* Builds the UE's transport block under `budget` bytes; returns its length. */
uint32_t plan_tb_assemble(struct plan_tb *w, uint32_t budget, uint8_t *tb, uint32_t cap)
{
    struct gnb_cell_ue *e = plan_cue_of(w->p, w->u);
    w->budget = budget < cap ? budget : cap;
    tb_fill_ces(w);
    for (unsigned guard = 0; guard < PLAN_MAX_LC; guard++) {
        qos_bucket_fold(&e->qos, w->p->sched.now_ms);
        const uint8_t lcid = qos_lcp_pick(&e->qos, lc_has_data, w);
        if (lcid == 0xffu || lcid >= PLAN_MAX_LC) break;
        tb_fill_lc(w, lcid);
        w->served[lcid] = 1u;
        if (w->budget - w->bytes < 4u) break;
    }
    if (w->n_el == 0u) return 0u;
    /* Exactly the elements: the builder pads the block to its transport
     * block size once the PRBs are known (TS 38.321 6.1.2 padding last). */
    uint32_t len = 0;
    if (w->bytes > cap || PLAN_MAC(w->p)->dl_pdu(PLAN_MAC(w->p)->user, w->el, w->n_el, tb, cap, &len) != 0) return 0u;
    return len;
}
