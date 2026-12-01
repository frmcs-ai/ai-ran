/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_ctrl.c - what the RIC, E3 and the dApps may set in the scheduler,
 * and what it measures per UE for them: a logical channel's priority and a
 * PRB ceiling for UE data, each for a validity the caller gives, and the
 * UE's own counters.
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <string.h>
#include <errno.h>

/* The end of a validity counted from the first slot not planned yet. */
static uint64_t until_of(const struct plan *p, uint32_t validity_ms)
{
    return validity_ms ? p->next_target + plan_ms_to_slots(p, validity_ms) : 0u;
}

int plan_lch_priority_set(struct plan *p, uint32_t ue_id, uint8_t lcid, uint8_t priority, uint32_t validity_ms)
{
    PLAN_OWNER(p, -EPERM);
    /* SPEC[TS 38.331 6.3.2]: "priority INTEGER (1..16)," (LogicalChannelConfig) */
    if (priority > 16u || lcid >= PLAN_MAX_LC) return -ERANGE;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    struct plan_uex *x = plan_uex_of(p, u);
    if (!e->qos.lch[lcid].used || !x->lc[lcid].used) return -ENOENT;
    e->qos.lch[lcid].override = priority;
    x->lc[lcid].prio_until = priority ? until_of(p, validity_ms) : 0u;
    GNB_INFO_UE("lch-priority-control", u->rnti, "lcid %u priority %u (configured %u) for %u ms",
                lcid, priority, e->qos.lch[lcid].priority, validity_ms);
    return 0;
}

int plan_prb_ceiling_set(struct plan *p, uint16_t max_prb, uint32_t validity_ms)
{
    PLAN_OWNER(p, -EPERM);
    const struct gnb_cell_params *c = p->cfg.cell;
    if (max_prb > c->dl_grid_size && max_prb > c->ul_grid_size) return -EINVAL;
    p->prb_ceiling = max_prb;
    p->prb_ceiling_until = max_prb ? until_of(p, validity_ms) : 0u;
    GNB_INFO("prb-ceiling-control", "UE data at most %u PRBs per slot for %u ms", max_prb, validity_ms);
    return 0;
}

uint16_t plan_ctrl_room(const struct plan *p, const struct plan_slot *s, int ul)
{
    if (!p->prb_ceiling) return UINT16_MAX;
    const uint16_t used = s->data_prb[ul ? 1 : 0];
    return used >= p->prb_ceiling ? 0u : (uint16_t)(p->prb_ceiling - used);
}

void plan_ctrl_slot(struct plan *p, uint64_t abs)
{
    if (p->prb_ceiling && p->prb_ceiling_until && abs >= p->prb_ceiling_until) {
        GNB_INFO("prb-ceiling-expired", "slot %llu: the ceiling of %u PRBs ends", (unsigned long long)abs, p->prb_ceiling);
        p->prb_ceiling = 0u; p->prb_ceiling_until = 0u;
    }
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        struct plan_uex *x = u->used ? plan_uex_of(p, u) : NULL;
        if (!x || !x->used) continue;
        struct gnb_cell_ue *e = plan_cue_of(p, u);
        /* The channels with a queued SDU, in one pass over the UE's queue. */
        uint64_t queued = 0u;
        for (unsigned k = 0; x->sdu_n && k < PLAN_SDU_Q; k++)
            if (x->sdu[k].used && x->sdu[k].lcid < 64u) queued |= 1ull << x->sdu[k].lcid;
        for (unsigned l = 0; l < PLAN_MAX_LC; l++) {
            struct plan_lc *lc = &x->lc[l];
            struct qos_lch *q = &e->qos.lch[l];
            if (lc->prio_until && abs >= lc->prio_until) { q->override = 0u; lc->prio_until = 0u; }
            if (!q->used) continue;
            /* The channel holds downlink data: queued SDUs, what its RLC
             * entity has to send, or a STATUS PDU it owes. */
            int data = (lc->used && lc->status_pending) || ((queued >> l) & 1u);
            if (!data && lc->used && x->ue_id_bound)   /* no entity: no volume (plan_rlc_api.tx_volume) */
                data = PLAN_RLC(p)->tx_volume(PLAN_RLC(p)->user, x->ue_id, lc->lcid) != 0u;
            q->backlog = (uint8_t)data;
        }
    }
}

int plan_ue_kpi(struct plan *p, uint32_t ue_id, struct plan_ue_kpi *out)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u || !out) return -ENOENT;
    const struct plan_uex *x = plan_uex_of(p, u);
    *out = x->kpi;
    out->c_rnti = u->rnti;
    out->harq_ack = u->link.dl_acks; out->harq_nack = u->link.dl_nacks;
    out->cqi = (uint8_t)(u->link.cqi & 0xfu); out->ri = u->link.ri;
    out->ol_offset_q4 = u->link.ol_offset / (GNB_OLLA_PER_MCS / 16);
    out->dl_queued_bytes = plan_ue_dl_pending(p, u, NULL);
    out->dl_link_mcs = gnb_link_dl_mcs(u);
    out->ul_link_mcs = gnb_link_ul_mcs(u);
    out->ul_demand_bytes = u->ul_demand.pending_bytes;
    return 0;
}

int plan_ue_subband_cqi(struct plan *p, uint16_t c_rnti, uint8_t *out, unsigned max)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = p ? plan_ue_by_rnti(p, c_rnti) : NULL;
    if (!u) return -ENOENT;
    const unsigned n = u->link.sb_n < max ? u->link.sb_n : max;
    for (unsigned i = 0; i < n && out; i++) out[i] = u->link.sb_cqi[i];
    return (int)u->link.sb_n;
}
