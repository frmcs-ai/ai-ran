/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_ue.c - the one UE record (docs/scheduler-greenfield.md §2.3):
 * the verified scheduler core (HARQ, demand, link, QoS, DRX, PUCCH
 * resources) plus the plan's own state -- the logical channels with
 * their RLC entities and downlink SDU queue, pending MAC CEs, the Msg4
 * awaiting its slot -- and the events that change it.
 */
#include "plan_internal.h"
#include "sched/gnb_qos.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <string.h>
#include <errno.h>

static int ue_index(const struct plan *p, const struct gnb_ue_ctx *u)
{
    if (!u || u < p->sched.core.ue || u >= p->sched.core.ue + GNB_SCHED_MAX_UES) return -1;
    return (int)(u - p->sched.core.ue);
}

struct gnb_ue_ctx *plan_ue_by_rnti(struct plan *p, uint16_t rnti)
{
    return rnti ? gnb_sched_ue_by_rnti(&p->sched.core, rnti) : NULL;
}

static unsigned id_hash(uint32_t ue_id)
{
    return (unsigned)((ue_id * 2654435761u) & (PLAN_ID_SLOTS - 1u));   /* Knuth's multiplicative hash */
}

struct gnb_ue_ctx *plan_ue_by_id(struct plan *p, uint32_t ue_id)
{
    for (unsigned n = 0, h = id_hash(ue_id); n < PLAN_ID_SLOTS; n++, h = (h + 1u) & (PLAN_ID_SLOTS - 1u)) {
        const uint16_t v = p->id_index[h];
        if (v == 0u) return NULL;
        if (v == PLAN_ID_DEAD) continue;
        const unsigned i = v - 1u;
        if (p->uex[i].used && p->uex[i].ue_id_bound && p->uex[i].ue_id == ue_id && p->sched.core.ue[i].used)
            return &p->sched.core.ue[i];
    }
    return NULL;
}

void plan_ue_id_drop(struct plan *p, unsigned i)
{
    if (i >= GNB_SCHED_MAX_UES || !p->uex[i].ue_id_bound) return;
    for (unsigned n = 0, h = id_hash(p->uex[i].ue_id); n < PLAN_ID_SLOTS; n++, h = (h + 1u) & (PLAN_ID_SLOTS - 1u)) {
        if (p->id_index[h] == 0u) return;
        if (p->id_index[h] == i + 1u) { p->id_index[h] = PLAN_ID_DEAD; return; }
    }
}

void plan_ue_id_bind(struct plan *p, unsigned i, uint32_t ue_id)
{
    if (i >= GNB_SCHED_MAX_UES) return;
    plan_ue_id_drop(p, i);
    p->uex[i].ue_id = ue_id; p->uex[i].ue_id_bound = 1u;
    for (unsigned n = 0, h = id_hash(ue_id); n < PLAN_ID_SLOTS; n++, h = (h + 1u) & (PLAN_ID_SLOTS - 1u))
        if (p->id_index[h] == 0u || p->id_index[h] == PLAN_ID_DEAD) { p->id_index[h] = (uint16_t)(i + 1u); return; }
}

struct plan_uex *plan_uex_of(struct plan *p, const struct gnb_ue_ctx *u)
{
    const int i = ue_index(p, u);
    return i < 0 ? NULL : &p->uex[i];
}

struct gnb_cell_ue *plan_cue_of(struct plan *p, const struct gnb_ue_ctx *u)
{
    const int i = ue_index(p, u);
    return i < 0 ? NULL : &p->sched.ue[i];
}

void lc_init(struct plan_lc *lc, uint8_t lcid, int srb)
{
    memset(lc, 0, sizeof(*lc));
    lc->used = 1u; lc->lcid = lcid; lc->is_srb = (uint8_t)(srb ? 1u : 0u);
}

struct gnb_ue_ctx *plan_ue_create(struct plan *p, uint16_t rnti)
{
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (u) return u;
    u = gnb_cell_ue_add(&p->sched, rnti, rnti);
    if (!u) return NULL;
    struct plan_uex *x = plan_uex_of(p, u);
    plan_ue_id_drop(p, (unsigned)ue_index(p, u));
    memset(x, 0, sizeof(*x));
    x->used = 1u; x->st = PLAN_UE_CONNECTED;
    x->cfra_preamble = PLAN_CFRA_NONE;   /* no preamble of its own until one is assigned */
    /* SRB1 and SRB2 exist for every connected UE (TS 38.331 5.3.3 /
     * 5.3.5); their RLC entities are looked up when first needed. */
    lc_init(&x->lc[1], 1u, 1); lc_init(&x->lc[2], 2u, 1);
    x->last_active_abs = p->live;
    x->tat_start_abs = p->live;
    return u;
}

void plan_ue_destroy(struct plan *p, struct gnb_ue_ctx *u)
{
    const int i = ue_index(p, u);
    if (i < 0 || !u->used) return;
    const uint16_t rnti = u->rnti;
    struct gnb_cell_ue *e = &p->sched.ue[i];
    /* The UE's RLC entities end with it (TS 38.322 5.1.3: release). */
    if (p->uex[i].ue_id_bound)
        for (unsigned l = 0; l < PLAN_MAX_LC; l++)
            if (PLAN_RLC(p)->mode(PLAN_RLC(p)->user, p->uex[i].ue_id, (uint8_t)l) != PLAN_RLC_NONE)
                (void)PLAN_RLC(p)->release(PLAN_RLC(p)->user, p->uex[i].ue_id, (uint8_t)l);
    if (e->sr_pucch_res > 0) gnb_pucch_free_ue(&p->sched.pucch, e->sr_pucch_res);
    gnb_csi_free(rnti);
    gnb_sched_ue_del(&p->sched.core, rnti);
    memset(e, 0, sizeof(*e));
    plan_ue_id_drop(p, i);
    memset(&p->uex[i], 0, sizeof(p->uex[i]));
    /* An attempt still in flight for this identity ends with it. */
    for (unsigned k = 0; k < PLAN_MAX_RA; k++)
        if (p->ra[k].used && p->ra[k].tc_rnti == rnti) p->ra[k].used = 0u;
    PLAN_MAC(p)->rnti_release(PLAN_MAC(p)->user, rnti);
}

/* ---- the RLC entity of a logical channel, through the binding ---- */
int plan_rlc_mode_of(const struct plan *p, const struct plan_uex *x, uint8_t lcid)
{
    if (!x->ue_id_bound) return PLAN_RLC_NONE;
    return PLAN_RLC(p)->mode(PLAN_RLC(p)->user, x->ue_id, lcid);
}

/* ---- downlink queue ------------------------------------------------------ */
/* Room for len bytes in the UE's SDU pool: placed after the last SDU;
 * when the end is reached the queued SDUs are moved down together (in
 * place order) and the room is taken after them. -1 when the queue's
 * bytes do not leave len. */
static int sdu_pool_place(struct plan_uex *x, uint32_t len)
{
    unsigned used = 0;
    for (unsigned n = 0; n < PLAN_SDU_Q; n++) used += x->sdu[n].used;
    if (!used) x->sdu_pool_tail = 0u;
    if (x->sdu_pool_tail + len > PLAN_SDU_POOL_BYTES) {
        uint32_t to = 0u, from = 0u;
        for (;;) {
            /* the lowest-placed SDU at or above `from` */
            struct plan_sdu *low = NULL;
            for (unsigned n = 0; n < PLAN_SDU_Q; n++)
                if (x->sdu[n].used && x->sdu[n].at >= from && (!low || x->sdu[n].at < low->at)) low = &x->sdu[n];
            if (!low) break;
            from = low->at + 1u;
            if (low->at != to) memmove(x->sdu_pool + to, x->sdu_pool + low->at, low->len);
            low->at = to;
            to += low->len;
        }
        x->sdu_pool_tail = to;
    }
    if (x->sdu_pool_tail + len > PLAN_SDU_POOL_BYTES) return -1;
    const int at = (int)x->sdu_pool_tail;
    x->sdu_pool_tail += len;
    return at;
}

int plan_on_dl_sdu(struct plan *p, uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                   const uint8_t *sdu, uint32_t len)
{
    PLAN_OWNER(p, -EPERM);
    if (!sdu || len == 0u || len > PLAN_SDU_BYTES || lcid >= PLAN_MAX_LC) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) { p->st.dl_sdu_dropped++; return -ENOENT; }
    struct plan_uex *x = plan_uex_of(p, u);
    struct plan_lc *lc = &x->lc[lcid];
    if (!lc->used) {
        /* A DRB the CU sends data on before its QoS: it exists, with the
         * lowest priority until configured (TS 38.321 5.4.3.1). */
        lc_init(lc, lcid, lcid <= GNB_LCID_SRB_MAX);
    }
    if (drb_id) lc->drb_id = drb_id;
    /* Any free entry; the arrival number keeps each channel in order
     * whatever the other channels took out of the queue meanwhile. The
     * queue is the UE's, shared by its channels, where TS 38.322 gives each
     * RLC entity its own buffer: when it is full, the newest SDU RLC has
     * not touched of a channel of lower priority (TS 38.321 5.4.3.1, the
     * priority the QoS state holds) is discarded for this one, so a
     * best-effort bearer's backlog never refuses a delay-bound one's
     * packet; nothing of the same or a higher priority is. */
    const struct gnb_cell_ue *ce = plan_cue_of(p, u);
    const uint8_t mine = ce ? qos_lch_priority(&ce->qos, lcid) : 0u;
    for (;;) {
        for (unsigned n = 0; n < PLAN_SDU_Q; n++) {
            struct plan_sdu *s = &x->sdu[(x->sdu_head + n) % PLAN_SDU_Q];
            if (s->used) continue;
            const int at = sdu_pool_place(x, len);
            if (at < 0) break;
            s->used = 1u; s->preformed = 0u; s->lcid = lcid; s->drb_id = drb_id; s->len = len; s->off = 0u;
            x->sdu_n++;
            s->seq = x->sdu_seq++;
            s->arr_ms = p->sched.now_ms;
            s->at = (uint32_t)at;
            memcpy(plan_sdu_bytes(x, s), sdu, len);
            return 0;
        }
        struct plan_sdu *victim = NULL;
        uint8_t worst = mine;
        for (unsigned n = 0; ce && n < PLAN_SDU_Q; n++) {
            struct plan_sdu *v = &x->sdu[n];
            if (!v->used || v->preformed || v->off) continue;
            const uint8_t pr = qos_lch_priority(&ce->qos, v->lcid);
            if (pr > worst || (victim && pr == worst && v->lcid == victim->lcid && v->seq > victim->seq)) {
                if (pr > worst) worst = pr;
                victim = v;
            }
        }
        if (!victim) break;
        GNB_DEBUG_UE("plan-dl-queue-shed", u->rnti, "lcid=%u priority %u: SDU of %u bytes discarded for lcid=%u priority %u",
                     victim->lcid, worst, victim->len, lcid, mine);
        victim->used = 0u; x->sdu_n--;
        p->st.dl_sdu_dropped++;
    }
    p->st.dl_sdu_dropped++;
    GNB_WARN_UE("plan-dl-queue-full", u->rnti, "lcid=%u bytes=%u: downlink queue full, SDU dropped", lcid, len);
    return -ENOSPC;
}

uint32_t plan_dl_queued_bytes(const struct plan *p, uint32_t ue_id, uint8_t lcid)
{
    PLAN_OWNER(p, 0u);
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        const struct plan_uex *x = &p->uex[i];
        if (!x->used || !x->ue_id_bound || x->ue_id != ue_id) continue;
        uint32_t b = 0;
        for (unsigned n = 0; n < PLAN_SDU_Q; n++)
            if (x->sdu[n].used && x->sdu[n].lcid == lcid) b += x->sdu[n].len - x->sdu[n].off;
        return b;
    }
    return 0u;
}

uint32_t plan_ue_dl_pending(struct plan *p, struct gnb_ue_ctx *u, int *any_srb)
{
    struct plan_uex *x = plan_uex_of(p, u);
    uint32_t bytes = 0; int srb = 0;
    for (unsigned n = 0; x->sdu_n && n < PLAN_SDU_Q; n++) {
        const struct plan_sdu *s = &x->sdu[n];
        if (!s->used) continue;
        bytes += s->len - s->off;
        if (s->lcid <= GNB_LCID_SRB_MAX) srb = 1;
    }
    for (unsigned l = 0; l < PLAN_MAX_LC; l++) {
        struct plan_lc *lc = &x->lc[l];
        if (!lc->used) continue;
        if (x->ue_id_bound) {
            /* retransmissions (TS 38.322 5.5); a channel with no entity has
             * none (plan_rlc_api.tx_volume) */
            const uint32_t v = PLAN_RLC(p)->tx_volume(PLAN_RLC(p)->user, x->ue_id, lc->lcid);
            bytes += v;
            if (v && lc->is_srb) srb = 1;
        }
        if (lc->status_pending) { bytes += 3u; if (lc->is_srb) srb = 1; }
    }
    for (unsigned k = 0; k < PLAN_MAX_CE; k++) if (x->ce[k].used) bytes += 1u + x->ce[k].len;
    if (any_srb) *any_srb = srb;
    return bytes;
}

int plan_ue_has_dl(struct plan *p, struct gnb_ue_ctx *u)
{
    return plan_ue_dl_pending(p, u, NULL) != 0u;
}

void plan_ue_queue_ce(struct plan *p, struct gnb_ue_ctx *u, uint16_t lcid, const uint8_t *body, uint8_t len)
{
    struct plan_uex *x = plan_uex_of(p, u);
    if (!x || len > sizeof(x->ce[0].body)) return;
    for (unsigned k = 0; k < PLAN_MAX_CE; k++) {
        if (x->ce[k].used && x->ce[k].lcid == lcid) { x->ce[k].len = len; memcpy(x->ce[k].body, body, len); return; }
    }
    for (unsigned k = 0; k < PLAN_MAX_CE; k++) {
        if (x->ce[k].used) continue;
        x->ce[k].used = 1u; x->ce[k].lcid = lcid; x->ce[k].len = len; memcpy(x->ce[k].body, body, len);
        return;
    }
}

/* ---- F1 lifecycle ------------------------------------------------------------ */
/* The UE's RRM slice: the S-NSSAI of its lowest-numbered DRB that names
 * one (one per PDU session; SRBs have none), none when no DRB does. */
static void ue_slice_refresh(const struct plan_uex *x, struct gnb_cell_ue *e)
{
    e->qos.snssai_sst = 0u; e->qos.snssai_sd_present = 0u; e->qos.snssai_sd = 0u;
    for (unsigned l = GNB_LCID_SRB_MAX + 1u; l < PLAN_MAX_LC; l++) {
        const struct plan_lc *lc = &x->lc[l];
        if (!lc->used || lc->sst == 0u) continue;
        e->qos.snssai_sst = lc->sst; e->qos.snssai_sd_present = lc->sd_present; e->qos.snssai_sd = lc->sd;
        return;
    }
}
int plan_on_ue_establish(struct plan *p, uint32_t ue_id, uint16_t c_rnti, uint8_t pdsch_proc_slots)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, c_rnti);
    if (!u && ue_id == PLAN_UE_ID_UNCHANGED) return -ENOENT;
    if (!u) u = plan_ue_create(p, c_rnti);
    if (!u) return -ENOSPC;
    if (ue_id != PLAN_UE_ID_UNCHANGED) {
        plan_ue_id_bind(p, (unsigned)ue_index(p, u), ue_id);
        u->ue_id = ue_id;
    }
    /* The UE's PDSCH processing capability (TS 38.214 5.3). */
    if (pdsch_proc_slots) gnb_ue_set_pdsch_processing_slots(u, pdsch_proc_slots);
    return 0;
}

int plan_on_lch(struct plan *p, uint32_t ue_id, uint16_t c_rnti, uint8_t lcid, uint8_t lcg,
                uint8_t priority, uint32_t pbr_kbps, uint16_t bsd_ms, const struct plan_qos *qos,
                uint8_t sst, uint8_t sd_present, uint32_t sd)
{
    PLAN_OWNER(p, -EPERM);
    if (lcid >= PLAN_MAX_LC) return -EINVAL;
    /* TS 38.473 9.3.1.51: the Packet Delay Budget is INTEGER (0..1023) in
     * units of 0.5 ms. */
    if (qos && qos->dynamic && qos->pdb_half_ms > 1023u) return -EINVAL;
    if (sst && ((sd_present && sd > 0xffffffu) || (!sd_present && sd != 0u))) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, c_rnti);
    if (!u) u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    struct plan_uex *x = plan_uex_of(p, u);
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    if (!x->ue_id_bound) { plan_ue_id_bind(p, (unsigned)ue_index(p, u), ue_id); u->ue_id = ue_id; }
    if (!x->lc[lcid].used) lc_init(&x->lc[lcid], lcid, lcid <= GNB_LCID_SRB_MAX);
    if (lcid > GNB_LCID_SRB_MAX) {
        x->lc[lcid].sst = sst; x->lc[lcid].sd_present = (uint8_t)!!sd_present; x->lc[lcid].sd = sd;
    }
    /* The scheduler's clock counts whole milliseconds: a half-millisecond
     * budget rounds up; the bit rate is kept in kbit/s, rounded up. */
    const uint16_t dyn_pdb_ms = (qos && qos->dynamic) ? (uint16_t)((qos->pdb_half_ms + 1u) / 2u) : 0u;
    const uint64_t gfbr_kbps = (qos && qos->gbr) ? (qos->gfbr_dl_bps + 999u) / 1000u : 0u;
    const int rc = qos_lch_config(&e->qos, lcid, lcg, priority, pbr_kbps, bsd_ms,
                                  qos ? qos->fiveqi : 0u, qos ? qos->qfi : 0u, dyn_pdb_ms,
                                  gfbr_kbps > UINT32_MAX ? UINT32_MAX : (uint32_t)gfbr_kbps);
    ue_slice_refresh(x, e);
    return rc;
}

int plan_on_lch_release(struct plan *p, uint32_t ue_id, uint8_t lcid)
{
    PLAN_OWNER(p, -EPERM);
    if (lcid >= PLAN_MAX_LC) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    struct plan_uex *x = plan_uex_of(p, u);
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    if (!x->lc[lcid].used) return -ENOENT;
    plan_lc_forget(p, ue_id, lcid, 1);
    qos_lch_remove(&e->qos, lcid);
    memset(&x->lc[lcid], 0, sizeof(x->lc[lcid]));
    ue_slice_refresh(x, e);
    return 0;
}

void plan_lc_forget(struct plan *p, uint32_t ue_id, uint8_t lcid, int purge)
{
    if (lcid >= PLAN_MAX_LC) return;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return;
    struct plan_uex *x = plan_uex_of(p, u);
    x->lc[lcid].status_pending = 0u;
    if (!purge) return;
    for (unsigned n = 0; n < PLAN_SDU_Q; n++)
        if (x->sdu[n].used && x->sdu[n].lcid == lcid) { x->sdu[n].used = 0u; x->sdu_n--; }
}

unsigned plan_lc_queue(const struct plan_uex *x, uint8_t lcid, int preformed, uint8_t *idx)
{
    unsigned n = 0;
    for (unsigned i = 0; i < PLAN_SDU_Q; i++) {
        const struct plan_sdu *s = &x->sdu[i];
        if (!s->used || s->lcid != lcid || (int)s->preformed != (preformed ? 1 : 0)) continue;
        unsigned k = n++;
        while (k > 0u && (int32_t)(x->sdu[idx[k - 1u]].seq - s->seq) > 0) { idx[k] = idx[k - 1u]; k--; }
        idx[k] = (uint8_t)i;
    }
    return n;
}

uint8_t plan_slice_of(const struct plan *p, const struct gnb_ue_ctx *u)
{
    const struct gnb_cell_ue *e = &p->sched.ue[u - p->sched.core.ue];
    if (e->qos.snssai_sst == 0u) return GNB_SLICE_NONE;
    return gnb_slice_index_of(e->qos.snssai_sst, e->qos.snssai_sd_present, e->qos.snssai_sd);
}

int plan_on_ue_release(struct plan *p, uint32_t ue_id)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) { p->st.unknown_rnti++; return -ENOENT; }
    plan_ue_destroy(p, u);
    return 0;
}

/* ---- timers ---------------------------------------------------------------------- */
void plan_ue_rlc_tick(struct plan *p, struct gnb_ue_ctx *u, uint64_t now_ms)
{
    struct plan_uex *x = plan_uex_of(p, u);
    if (x->last_rlc_tick_ms == now_ms) return;
    x->last_rlc_tick_ms = now_ms;
    for (unsigned l = 0; l < PLAN_MAX_LC; l++) {
        struct plan_lc *lc = &x->lc[l];
        if (!lc->used || !x->ue_id_bound) continue;   /* a channel with no entity: tick answers -ENOENT */
        struct plan_rlc_rx rx;
        memset(&rx, 0, sizeof(rx));
        if (PLAN_RLC(p)->tick(PLAN_RLC(p)->user, x->ue_id, lc->lcid, now_ms, &rx) == 0) {
            if (rx.status_due) lc->status_pending = 1u;
            for (unsigned k = 0; k < rx.max_retx; k++) {      /* one per SDU (TS 38.322 5.3.2) */
                p->st.rlc_max_retx++;
                if (p->ops.rlc_failure) p->ops.rlc_failure(p->ops.user, x->ue_id, lc->lcid);
            }
            ue_deliver(p, x, lc, &rx);
        }
    }
}

/* The scheduler lets a UE go on its own: its state and RLC entities, then
 * the report to the CU side (plan_ops.ue_lost) when its F1 UE ID is bound. */
static void ue_lost(struct plan *p, struct gnb_ue_ctx *u, uint8_t cause)
{
    struct plan_uex *x = plan_uex_of(p, u);
    const uint16_t rnti = u->rnti;
    const uint32_t ue_id = x->ue_id; const int known = x->ue_id_bound;
    plan_ue_destroy(p, u);
    p->st.ue_lost++;
    if (known && p->ops.ue_lost) p->ops.ue_lost(p->ops.user, ue_id, rnti, cause);
}

void plan_ue_expire(struct plan *p)
{
    struct gnb_sched_policy pol;
    if (!gnb_sched_policy_ready()) return;
    gnb_sched_policy_get(&pol);
    const uint64_t idle = (uint64_t)pol.ue_idle_reap_frames * p->spf;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        if (!u->used) continue;
        struct plan_uex *x = &p->uex[i];
        /* A CSI report older than the policy's age no longer steers the
         * downlink: the bootstrap MCS applies, as before the first one. */
        if (pol.cqi_max_age_slots && (u->link.cqi & 0xfu) && u->link.cqi_report_slot &&
            p->live > u->link.cqi_report_slot + pol.cqi_max_age_slots) {
            GNB_DEBUG_UE("cqi-aged", u->rnti, "last CSI report at slot %llu", (unsigned long long)u->link.cqi_report_slot);
            u->link.cqi = 0u; u->link.cqi2 = 0u;
        }
        if (idle && p->live - x->last_active_abs > idle) {
            /* Activity is what the UE sent and the PHY received - a PUSCH
             * decoded, a HARQ-ACK, SR or CSI report, an SRS - never what the
             * scheduler sent it: a downlink block or an SPS occasion going
             * to DTX proves nothing about the UE (the UE context is
             * released toward the CU, TS 38.473 8.3.2). */
            GNB_WARN_UE("plan-ue-idle-released", u->rnti, "nothing received for %u frames", (unsigned)pol.ue_idle_reap_frames);
            ue_lost(p, u, PLAN_UE_LOST_INACTIVE);
            continue;
        }
        /* timeAlignmentTimer (TS 38.321 5.2), 0 = infinity. */
        const uint16_t tat_ms = p->cfg.radio ? p->cfg.radio->time_alignment_timer_ms : 0u;
        if (tat_ms) {
            const uint64_t end = x->tat_start_abs + plan_ms_to_slots(p, tat_ms);
            if (p->live >= end) {
                /* SPEC[TS 38.321 5.2]: "The MAC entity shall not perform any uplink transmission on a Serving Cell except the Random Access Preamble" */
                GNB_WARN_UE("plan-ue-tat-expired", u->rnti, "timeAlignmentTimer %u ms ran out", (unsigned)tat_ms);
                ue_lost(p, u, PLAN_UE_LOST_TIME_ALIGNMENT);
                continue;
            }
            /* Nothing restarts it in time: a command without an adjustment
             * (T_A 31, TS 38.321 6.1.3.4) the policy's margin before the end. */
            int queued = 0;
            for (unsigned k = 0; k < PLAN_MAX_CE; k++)
                if (x->ce[k].used && x->ta_ce_lcid && x->ce[k].lcid == x->ta_ce_lcid) queued = 1;
            if (!queued && !x->ta_ce_pids && p->live + (uint64_t)pol.ta_keepalive_margin_frames * p->spf >= end)
                ue_ta_command(p, u, 31u);
        }
    }
}

/* A HARQ-ACK slot that passed without any UCI for the process: the UE
 * did not receive the DCI or its PUCCH was not decoded. The gNB treats
 * it as a negative acknowledgement (a retransmission, TS 38.321 5.3.2.2;
 * the process is released at its retransmission limit), once the PHY's
 * report for that slot would have arrived: the feedback slot, plus the
 * configured matching tolerance, plus the reporting lag observed on
 * this PHY's indications. */
void plan_harq_expire(struct plan *p)
{
    struct gnb_sched_policy pol;
    if (!gnb_sched_policy_ready()) return;
    gnb_sched_policy_get(&pol);
    const uint64_t tol = (uint64_t)pol.harq_feedback_slot_tolerance + p->ind_lag_max;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        if (!u->used || !p->uex[i].used || u->n_busy == 0u) continue;   /* every process idle */
        for (unsigned k = 0; k < gnb_capacity_harq_processes(); k++) {
            struct gnb_harq_proc *h = &u->dl[k];
            if (h->state != GNB_HARQ_TX || !h->fb_valid) continue;
            /* The feedback slot nearest the live slot (plan_abs_of): one
             * just behind a wrap belongs to the previous SFN cycle, and one
             * just ahead of it - a block sent in SFN 1023 acknowledged in
             * SFN 0 - to the next. Folding into the live cycle alone put
             * the second a whole cycle back, and its block went to DTX
             * before the report could arrive (a Msg4 so lost its
             * contention resolution, TS 38.321 5.1.5). */
            const uint64_t fb = plan_abs_of(p, h->fb_sfn, h->fb_slot);
            if (p->live <= fb + tol) continue;
            /* No HARQ-ACK was ever due for a block with its feedback disabled:
             * its slot passed, the block is delivered as far as the
             * scheduler can know (TS 38.213 9.1.3.1: the UE multiplexes no
             * bit for it). */
            if (h->fb_disabled) { dl_process_resolved(p, u, (int)k, 1); continue; }
            p->st.harq_dtx++;
            GNB_DEBUG_UE("harq-dtx", u->rnti, "pid=%u: no HARQ-ACK by slot %u.%u", k, h->fb_sfn, h->fb_slot);
            /* No report is no verdict on the MCS: the block is sent again,
             * the outer loop does not move. */
            h->la[0] = h->la[1] = 0u;
            dl_process_resolved(p, u, (int)k, 0);
        }
        /* The uplink: a PUSCH's CRC indication is due with the PHY's
         * indication lag after its slot (plan_note_indication measures it).
         * None by then plus the tolerance: the block is taken as not
         * received - the process goes to its retransmission as on a failed
         * CRC (TS 38.321 5.4.2.2), without the outer loop learning from a
         * verdict that never came. Left in flight, the process would wait
         * for a report that is not coming, for good. */
        for (unsigned k = 0; k < gnb_capacity_harq_processes(); k++) {
            struct gnb_harq_proc *h = &u->ul[k];
            if (h->state != GNB_HARQ_TX) continue;
            const uint64_t tx = plan_abs_of(p, h->tx_sfn, h->tx_slot);
            if (p->live <= tx + tol) continue;
            p->st.crc_missing++;
            GNB_DEBUG_UE("crc-missing", u->rnti, "pid=%u: no CRC indication for the PUSCH of slot %u.%u", k, h->tx_sfn, h->tx_slot);
            h->la[0] = 0u;
            gnb_harq_ul_crc(u, (uint8_t)k, 0);
        }
    }
}

int plan_on_dl_rlc_pdu(struct plan *p, uint16_t c_rnti, uint8_t lcid, const uint8_t *pdu, uint32_t len)
{
    PLAN_OWNER(p, -EPERM);
    if (!pdu || len == 0u || len > PLAN_SDU_BYTES || lcid >= PLAN_MAX_LC) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, c_rnti);
    if (!u) { p->st.dl_sdu_dropped++; return -ENOENT; }
    struct plan_uex *x = plan_uex_of(p, u);
    if (!x->lc[lcid].used) lc_init(&x->lc[lcid], lcid, lcid <= GNB_LCID_SRB_MAX);
    for (unsigned n = 0; n < PLAN_SDU_Q; n++) {
        struct plan_sdu *s = &x->sdu[(x->sdu_head + n) % PLAN_SDU_Q];
        if (s->used) continue;
        const int at = sdu_pool_place(x, len);
        if (at < 0) break;
        s->used = 1u; s->preformed = 1u; s->lcid = lcid; s->drb_id = 0u; s->len = len; s->off = 0u;
        x->sdu_n++;
        s->seq = x->sdu_seq++;
        s->arr_ms = p->sched.now_ms;
        s->at = (uint32_t)at;
        memcpy(plan_sdu_bytes(x, s), pdu, len);
        return 0;
    }
    p->st.dl_sdu_dropped++;
    return -ENOSPC;
}

/* ---- non-terrestrial offsets ---------------------------------------------- */
uint32_t plan_koffset_ue_slots(struct plan *p, const struct gnb_ue_ctx *u, uint64_t dci_abs)
{
    const uint32_t cell = p->cfg.cell->ntn_koffset_cell;
    const unsigned mu = p->cfg.cell->scs_common;
    /* SPEC[TS 38.213 9]: "TC-RNTI," ... K_offset,UE = 0: a grant to a
     * temporary C-RNTI takes the cell's value. */
    if (!u || plan_ra_by_tc(p, u->rnti)) return cell << mu;
    const struct plan_uex *x = plan_uex_of(p, u);
    const uint32_t diff = (x && x->koff_apply_abs != 0u && dci_abs >= x->koff_apply_abs && x->koff_diff <= cell)
                          ? x->koff_diff : 0u;
    return (cell - diff) << mu;
}

int plan_ue_koffset(struct plan *p, uint32_t ue_id, uint8_t differential)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    if (!PLAN_MAC(p)->koffset_ce) return -EOPNOTSUPP;
    /* K_offset = K_offset,cell - K_offset,UE (TS 38.213 4.2): a differential
     * above the cell's value has no timeline; the field is six bits.
     * SPEC[TS 38.321 6.1.3.57]: "38.213 [6]), using subcarrier spacing of 15 kHz. The length of the field is 6 bits." */
    if (differential > 63u || differential > p->cfg.cell->ntn_koffset_cell) return -EINVAL;
    uint8_t ce[8]; uint32_t ce_len = 0; uint16_t ce_lcid = 0;
    if (PLAN_MAC(p)->koffset_ce(PLAN_MAC(p)->user, differential, &ce_lcid, ce, sizeof(ce), &ce_len) != 0) return -EIO;
    plan_ue_queue_ce(p, u, ce_lcid, ce, (uint8_t)ce_len);
    struct plan_uex *x = plan_uex_of(p, u);
    x->koff_ce_lcid = ce_lcid; x->koff_pending = differential;
    return 0;
}

int plan_ue_ta_report(struct plan *p, uint16_t rnti)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    if (!u) return -ENOENT;
    const struct plan_uex *x = plan_uex_of(p, u);
    return x->ta_reported ? (int)x->ta_report_slots : -ENODATA;
}
