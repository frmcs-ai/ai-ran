/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_dl.c - downlink data (docs/scheduler-greenfield.md §2.6): the
 * UEs of a slot in the cell scheduler's order, a retransmission before
 * new data, one transport block per UE assembled at scheduling time
 * from its logical channels in priority order (TS 38.321 5.4.3.1 for
 * the order, 6.1.2 for the PDU: MAC CEs before MAC SDUs), sized by the
 * link (TS 38.214 5.1.3) and placed in the slot's PRB map; the DCI in
 * the UE's search space once it monitors one (TS 38.213 10.1), the
 * HARQ-ACK slot and PUCCH booked from the same decision.
 */
#include "plan_internal.h"
#include <errno.h>
#include "sched/gnb_dl_layout.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "mac/mac_tbs.h"
#include "rlc/rlc_entity.h"
#include "sched/gnb_rbg.h"
#include <string.h>


struct dl_ctx { struct plan *p; };

static int has_dl(uint16_t rnti, void *arg)
{
    struct plan *p = ((struct dl_ctx *)arg)->p;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    return u ? plan_ue_has_dl(p, u) : 0;
}
static uint8_t slice_of_rnti(uint16_t rnti, void *arg)
{
    struct plan *p = ((struct dl_ctx *)arg)->p;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    return u ? plan_slice_of(p, u) : GNB_SLICE_NONE;
}

/* The block carries a Timing Advance Command: its process is one whose
 * acknowledgement restarts the UE's timeAlignmentTimer (TS 38.321 5.2). */
static void note_ta_ce(struct plan_uex *x, const struct plan_tb *w, uint8_t pid)
{
    if (w->ta_ce) x->ta_ce_pids |= 1u << (pid % 32u);
    if (w->koff_ce) x->koff_ce_pids |= 1u << (pid % 32u);
}

/* ---- one UE in one slot ------------------------------------------------------------ */
/* The spatial layout of one (re)transmission: how many codewords carry
 * the layers, the antenna-port row that names their DM-RS ports, and
 * the DM-RS symbols and N_RE per PRB that row costs (gnb_dl_layout.h). */
struct dl_layout {
    struct gnb_pdsch_row w;          /* the slot's PDSCH row */
    struct gnb_dl_layer_split split;
    struct gnb_dl_ap_row row;
    uint16_t dmrs_mask;
    uint32_t re_per_prb;
};

static int dl_layout_finish(const struct gnb_radio_cfg *r, struct dl_layout *L)
{
    L->dmrs_mask = L->row.front_load_symbols == 2u ? L->w.dmrs_dedicated2 : L->w.dmrs_dedicated;
    L->re_per_prb = mac_re_per_prb_dmrs(L->w.num_symbols, mac_dmrs_symbols(L->dmrs_mask),
                                        gnb_dl_dmrs_re_per_symbol(r->pdsch_dmrs_type, L->row.cdm_groups_no_data),
                                        r->dl_data_x_overhead);
    return (L->dmrs_mask == 0u || L->re_per_prb == 0u) ? -EINVAL : 0;
}

/* A new transmission: the UE's last rank, capped by maxMIMO-Layers
 * (TS 38.214 5.1.6.2 / TS 38.331), by the DM-RS ports the configuration
 * has (TS 38.211 Table 7.4.1.1.2-5) and by four when one codeword is
 * configured (TS 38.211 Table 7.3.1.3-1). */
static int dl_layout_new(const struct plan *p, const struct gnb_ue_ctx *u, struct dl_layout *L)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    const struct gnb_sched *core = &p->sched.core;
    const uint8_t max_cw = r->pdsch_max_codewords ? r->pdsch_max_codewords : 1u;
    const uint8_t nu = gnb_dl_layers_new(u->link.ri, core->dl_max_layers, r->pdsch_dmrs_type,
                                         r->pdsch_dmrs_max_length, max_cw);
    if (gnb_dl_layer_split(nu, max_cw, &L->split) != 0) return -EINVAL;
    if (gnb_dl_antenna_ports(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, L->split.n_cw, nu, &L->row) != 0)
        return -EINVAL;
    return dl_layout_finish(r, L);
}

/* A retransmission repeats the stored blocks' layers (TS 38.321
 * 5.3.2.2). One block of a two-block process going out alone needs a
 * one-codeword row with the original DM-RS overhead, or the UE derives
 * another transport block size (TS 38.214 5.1.3.2); when the tables
 * have none, both blocks go out again. */
static int dl_layout_retx(const struct plan *p, struct gnb_ue_ctx *u, struct gnb_dl_alloc *da,
                          struct dl_layout *L)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    struct gnb_harq_proc *hp = &u->dl[da->pid % gnb_capacity_harq_processes()];
    const uint8_t l1 = hp->layers ? hp->layers : 1u, l2 = hp->layers2;
    if (da->n_tb < 2u) {
        L->split.n_cw = 1u; L->split.layers[0] = l1; L->split.layers[1] = 0u;
        if (gnb_dl_antenna_ports(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, 1u, l1, &L->row) != 0) return -EINVAL;
        return dl_layout_finish(r, L);
    }
    struct gnb_dl_ap_row both;
    if (gnb_dl_antenna_ports(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, 2u, (uint8_t)(l1 + l2), &both) != 0)
        return -EINVAL;
    L->split.n_cw = 2u; L->split.layers[0] = l1; L->split.layers[1] = l2;
    if (!(da->send[0] && da->send[1])) {
        const uint8_t q = da->send[0] ? 0u : 1u;
        const uint8_t lq = q ? l2 : l1;
        if (gnb_dl_antenna_ports_like(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, lq,
                                      both.cdm_groups_no_data, both.front_load_symbols, &L->row) == 0)
            return dl_layout_finish(r, L);
        /* Repeat the whole transmission: the acknowledged block rides
         * along unchanged (its NDI untouched, TS 38.321 5.3.2.2). */
        da->send[0] = da->send[1] = 1u;
        hp->tb_sent[0] = hp->tb_sent[1] = 1u;
    }
    L->row = both;
    return dl_layout_finish(r, L);
}

/* spread: the UE may spend the slot's spare PRBs on margin (it is the
 * last the slot serves). */
/* One UE's pass over one slot, as it settles: the window and the room,
 * the HARQ-ACK slot, the layout, the slot's candidate and TX_Data entry
 * (dl_serve_ue), then the block (dl_block), its place (dl_place) and the
 * build (dl_emit). */
struct dl_pass {
    struct plan *p; struct plan_slot *s; struct gnb_ue_ctx *u; struct plan_uex *x; struct gnb_cell_ue *e;
    const struct gnb_cell_params *c; const struct gnb_radio_cfg *r; struct gnb_sched *core;
    const struct plan_mu *mu; struct plan_mu *placed;
    int spread;
    uint8_t ue_dl_sym; int ue_special; uint16_t dsym;
    int fmt11, rpid;
    uint8_t slice; uint16_t base, bwp_lo, bwp_size, wlo, whi, wide_lo, wide_hi; int sb_window;
    uint16_t room;
    uint8_t rbg_p; uint16_t n_rbg; int ra0; uint32_t rbg_free; uint8_t rbg_score[GNB_RBG_MAX];
    uint8_t dai, k1_idx; int k1; uint8_t fb_bits;
    struct dl_layout L;
    uint8_t *sink; uint32_t cap; int pi; struct plan_mark mark; uint8_t L2; int cce;
    /* settled by dl_block */
    struct gnb_dl_alloc da, da_retx; int is_retx;
    /* settled by dl_place */
    uint8_t pid; uint16_t rb_start, rb_size; struct gnb_harq_proc *hp;
};

/* The assembly buffers of the pass, one set per thread. */
static _Thread_local struct plan_tb dl_w, dl_w2;
static _Thread_local uint8_t dl_tbuf[PLAN_ARENA_BYTES], dl_tbuf2[PLAN_ARENA_BYTES];

/* The block(s) of the transmission into the HARQ process: a
 * retransmission repeats the stored block(s) (TS 38.321 5.3.2.2); a new
 * transmission is assembled from the queues to what the room carries,
 * the second codeword behind the first. 0: nothing to send (rolled back). */
static int dl_block(struct dl_pass *d)
{
    struct plan *p = d->p; struct plan_slot *s = d->s; struct gnb_ue_ctx *u = d->u;
    struct plan_uex *x = d->x; struct gnb_cell_ue *e = d->e; struct gnb_sched *core = d->core;
    const struct gnb_radio_cfg *r = d->r;
    const uint16_t room = d->room; const int spread = d->spread; const uint8_t k1_idx = d->k1_idx;
    const uint32_t cap = d->cap; const int rpid = d->rpid; const int fmt11 = d->fmt11;
    (void)x; (void)e; (void)r; (void)fmt11;
    /* A retransmission repeats the stored block(s) (TS 38.321 5.3.2.2). */
    if (rpid >= 0) {
        const struct gnb_dl_ask ask = { .rnti = u->rnti, .lcid = PLAN_LCID_RAW, .sdu = NULL, .sdu_len = 0u,
                                        .sfn = s->sfn, .slot = (uint8_t)s->slot, .k1 = k1_idx, .layers = d->L.split.layers[0],
                                        .bwp_rb = room, .spread = 0, .re_per_prb = d->L.re_per_prb };
        if (!gnb_sched_dl(core, &ask, &d->da) || !d->da.is_retx) {
            plan_slot_rollback(s, &d->mark);
            return 0;
        }
        d->is_retx = 1; d->da_retx = d->da;
    } else {
        plan_tb_begin(&dl_w, p, u, x);
        /* The block is at most what the free PRBs carry at the link's
         * MCS (TS 38.214 5.1.3.2) and what the slot's TX_Data holds. */
        uint8_t mcs = gnb_link_dl_mcs_cw(u, 0);
        int any_srb = 0;
        (void)plan_ue_dl_pending(p, u, &any_srb);
        if (any_srb && core->srb_max_mcs && mcs > core->srb_max_mcs) mcs = core->srb_max_mcs;
        uint32_t max_tbs = mac_tbs_std(u->link.dl_mcs_table, mcs, room, d->L.re_per_prb, d->L.split.layers[0]);
        /* Both blocks of the process share its storage and the slot's
         * TX_Data; block 1 takes its share of that by the two blocks'
         * capacities on the same PRBs (TS 38.214 5.1.3.2: each block's
         * size follows its own MCS and layers over the shared allocation). */
        uint32_t store = GNB_HARQ_TB_CAPACITY_BYTES < cap ? GNB_HARQ_TB_CAPACITY_BYTES : cap;
        uint8_t mcs2 = 0;
        if (d->L.split.n_cw == 2u) {
            mcs2 = gnb_link_dl_mcs_cw(u, 1);
            if (any_srb && core->srb_max_mcs && mcs2 > core->srb_max_mcs) mcs2 = core->srb_max_mcs;
            const uint64_t cap_cw0 = mac_tbs_std(u->link.dl_mcs_table, mcs, room, d->L.re_per_prb, d->L.split.layers[0]);
            const uint64_t cap_cw1 = mac_tbs_std(u->link.dl_mcs_table, mcs2, room, d->L.re_per_prb, d->L.split.layers[1]);
            if (cap_cw0 + cap_cw1) store = (uint32_t)(((uint64_t)store * cap_cw0) / (cap_cw0 + cap_cw1));
        }
        /* The block goes out padded to the transport block size of the
         * PRB count the engine picks (TS 38.214 5.1.3.2), so the budget is
         * the largest such size the storage holds at this MCS, less the
         * MAC subheader the engine adds (a 16-bit d->L, TS 38.321 6.1.2) and
         * one PRB's capacity for the integer count: a block within it
         * lands on a PRB count whose padded size fits. */
        uint32_t rb_max = room;
        while (rb_max > 1u && mac_tbs_std(u->link.dl_mcs_table, mcs, (uint16_t)rb_max, d->L.re_per_prb, d->L.split.layers[0]) > store) rb_max--;
        const uint32_t fit = mac_tbs_std(u->link.dl_mcs_table, mcs, (uint16_t)rb_max, d->L.re_per_prb, d->L.split.layers[0]);
        if (fit < max_tbs) max_tbs = fit;
        if (fit > store) max_tbs = 0u;
        const uint32_t slack = 3u + mac_tbs_std(u->link.dl_mcs_table, mcs, 1u, d->L.re_per_prb, d->L.split.layers[0]);
        max_tbs = max_tbs > slack ? max_tbs - slack : 0u;
        const uint32_t tb_len = plan_tb_assemble(&dl_w, max_tbs, dl_tbuf, cap);
        if (tb_len == 0u) { plan_slot_rollback(s, &d->mark); return 0; }
        /* The engine sizes and commits the process; SRB content keeps the
         * signalling MCS cap (the engine applies it by lcid <= 3). */
        const struct gnb_dl_ask ask = { .rnti = u->rnti, .lcid = any_srb ? 1u : PLAN_LCID_RAW, .sdu = dl_tbuf, .sdu_len = tb_len,
                                        .sfn = s->sfn, .slot = (uint8_t)s->slot, .k1 = k1_idx, .layers = d->L.split.layers[0],
                                        .bwp_rb = room, .spread = spread, .re_per_prb = d->L.re_per_prb };
        if (!gnb_sched_dl(core, &ask, &d->da) || d->da.is_retx) {
            plan_slot_rollback(s, &d->mark);
            return 0;
        }
        /* The block is in the process now: what it took leaves the queues. */
        plan_tb_commit(&dl_w, e);
        note_ta_ce(x, &dl_w, d->da.pid);
        /* The PRB count the engine chose carries the block padded to the
         * transport block size of that count (TS 38.214 5.1.3.2); the
         * slot's TX_Data must hold that size, not the bytes assembled.
         * Spare PRBs spent on margin can push it past what is left when
         * another UE's block is already in the slot: fewer PRBs while
         * they still carry the block, else the block waits. */
        uint32_t tbs0 = mac_tbs_std(d->da.mcs_table, d->da.mcs, d->da.rb_size, d->L.re_per_prb, d->L.split.layers[0]);
        while (tbs0 > cap && d->da.rb_size > 1u &&
               mac_tbs_std(d->da.mcs_table, d->da.mcs, (uint16_t)(d->da.rb_size - 1u), d->L.re_per_prb, d->L.split.layers[0]) >= d->da.tb_len) {
            d->da.rb_size--;
            tbs0 = mac_tbs_std(d->da.mcs_table, d->da.mcs, d->da.rb_size, d->L.re_per_prb, d->L.split.layers[0]);
        }
        if (tbs0 > cap) {
            GNB_DEBUG_UE("dl-tx-data-full", u->rnti, "slot %u.%u: block of %uB needs %uB, %uB left", s->sfn, s->slot, d->da.tb_len, tbs0, cap);
            gnb_harq_dl_hold(u, d->da.pid); plan_slot_rollback(s, &d->mark);
            return 0;
        }
        u->dl[d->da.pid % gnb_capacity_harq_processes()].rb_size = d->da.rb_size;
        if (d->L.split.n_cw == 2u) {
            /* Codeword 1 (TS 38.211 Table 7.3.1.3-1): its own MCS from the
             * second block's CQI, its size from the PRBs the engine chose.
             * Block 2 is padded to that size, so it has to fit what the
             * process and the TX_Data still hold behind block 1's padded
             * PDU: the MCS steps down until it does (the link may carry
             * more than the storage takes), and no block 2 goes out when
             * even MCS 0 does not fit. */
            uint32_t room2 = GNB_HARQ_TB_CAPACITY_BYTES > d->da.tb_len ? GNB_HARQ_TB_CAPACITY_BYTES - d->da.tb_len : 0u;
            if (cap > tbs0 && cap - tbs0 < room2) room2 = cap - tbs0; else if (cap <= tbs0) room2 = 0u;
            uint32_t max2 = mac_tbs_std(d->da.mcs_table, mcs2, d->da.rb_size, d->L.re_per_prb, d->L.split.layers[1]);
            while (max2 > room2 && mcs2 > 0u) { mcs2--; max2 = mac_tbs_std(d->da.mcs_table, mcs2, d->da.rb_size, d->L.re_per_prb, d->L.split.layers[1]); }
            if (max2 > room2) max2 = 0u;
            max2 = max2 > 3u ? max2 - 3u : 0u;
            memset(&dl_w2, 0, sizeof(dl_w2));
            plan_tb_begin(&dl_w2, p, u, x);
            const uint32_t tb2_len = max2 ? plan_tb_assemble(&dl_w2, max2, dl_tbuf2, cap) : 0u;
            if (tb2_len && gnb_harq_new_tx2(u, d->da.pid, mcs2, d->L.split.layers[0], d->L.split.layers[1], dl_tbuf2, tb2_len) >= 0) {
                plan_tb_commit(&dl_w2, e);
                note_ta_ce(x, &dl_w2, d->da.pid);
                struct gnb_harq_proc *hp2 = &u->dl[d->da.pid % gnb_capacity_harq_processes()];
                hp2->la[1] = (uint8_t)(hp2->mcs2 == gnb_link_dl_mcs_cw(u, 1));
                d->da.n_tb = 2u; d->da.send[1] = 1u; d->da.mcs2 = hp2->mcs2; d->da.ndi2 = hp2->ndi2; d->da.rv2 = hp2->rv2;
                d->da.layers2 = hp2->layers2; d->da.tb2 = hp2->tb + hp2->tb_len; d->da.tb2_len = hp2->tb2_len;
            } else {
                /* Nothing (or no room) for a second block: one codeword on
                 * the first block's layers alone. */
                d->L.split.n_cw = 1u; d->L.split.layers[1] = 0u;
                /* The row with the DM-RS overhead block 1 was sized on, when
                 * the tables have one (TS 38.214 5.1.3.2: N_RE counts it). */
                const struct gnb_dl_ap_row two = d->L.row;
                if ((gnb_dl_antenna_ports_like(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, d->L.split.layers[0],
                                               two.cdm_groups_no_data, two.front_load_symbols, &d->L.row) != 0 &&
                     gnb_dl_antenna_ports(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, 1u, d->L.split.layers[0], &d->L.row) != 0) ||
                    dl_layout_finish(r, &d->L) != 0) { gnb_harq_dl_hold(u, d->da.pid); plan_slot_rollback(s, &d->mark); return 0; }
            }
        }
    }
    return 1;
}

/* Where the block goes: the groups or the run its form needs, charged to
 * the slice; a retransmission its own resource when free; a partner the
 * allocation it shares. 0: no room (the process keeps the block, rolled back). */
static int dl_place(struct dl_pass *d)
{
    struct plan *p = d->p; struct plan_slot *s = d->s; struct gnb_ue_ctx *u = d->u;
    const struct gnb_radio_cfg *r = d->r; const struct plan_mu *mu = d->mu;
    const int fmt11 = d->fmt11, ue_special = d->ue_special, ra0 = d->ra0, sb_window = d->sb_window;
    const uint8_t slice = d->slice, rbg_p = d->rbg_p; const uint16_t n_rbg = d->n_rbg, dsym = d->dsym;
    const uint16_t base = d->base, bwp_lo = d->bwp_lo, bwp_size = d->bwp_size;
    const uint16_t wlo = d->wlo, whi = d->whi, wide_lo = d->wide_lo, wide_hi = d->wide_hi, room = d->room;
    const uint32_t rbg_free = d->rbg_free; const uint8_t *rbg_score = d->rbg_score;
    (void)r; (void)room;
    d->pid = d->da.pid;
    d->rb_size = d->da.rb_size;
    d->hp = &u->dl[d->pid % gnb_capacity_harq_processes()];
    if (ra0 && d->is_retx && !d->da.was_unsent) {
        /* The same groups when they are free, else as many of the best free
         * groups: the block's size follows the count, not the position (TS
         * 38.214 5.1.2.2.1, 5.1.3.2). */
        if (fmt11 && dl_layout_retx(p, u, &d->da, &d->L) != 0) {
            gnb_harq_dl_retx_cancel(u, &d->da_retx); plan_slot_rollback(s, &d->mark);
            return 0;
        }
        uint32_t pick = d->hp->rbg_bitmap;
        if ((pick & rbg_free) != pick) {
            const unsigned want = (unsigned)__builtin_popcount(pick);
            pick = 0u;
            for (unsigned i = 0; i < want; i++) {
                int best = -1;
                for (uint16_t k = 0; k < n_rbg; k++)
                    if ((rbg_free & ~pick) & (1u << k) && (best < 0 || rbg_score[k] > rbg_score[best])) best = (int)k;
                if (best < 0) break;
                pick |= 1u << best;
            }
            if ((unsigned)__builtin_popcount(pick) != want) {
                p->st.dl_prb_collisions++;
                gnb_harq_dl_retx_cancel(u, &d->da_retx); plan_slot_rollback(s, &d->mark);
                return 0;
            }
        }
        uint16_t got = 0u; int lowest = -1;
        for (uint16_t k = 0; k < n_rbg; k++) {
            if (!(pick & (1u << k))) continue;
            uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(bwp_size, bwp_lo, rbg_p, k, &n));
            (void)gnb_prb_grid_reserve_sym(&s->dl, first, n, dsym);
            got = (uint16_t)(got + n);
            if (lowest < 0) lowest = (int)first;
        }
        d->rb_size = got; d->rb_start = (uint16_t)(lowest - base);
        d->hp->rbg_bitmap = pick; d->hp->ra_type0 = 1u; d->hp->rb_start = d->rb_start; d->hp->rb_size = d->rb_size;
        gnb_prb_grid_slice_charge(&s->dl, slice, d->rb_size);
    } else if (ra0 && mu) {
        /* The partner's block sits in the groups the first transmission
         * holds; nothing is reserved again. */
        d->hp->fmt11 = (uint8_t)fmt11; d->hp->special_row = (uint8_t)ue_special;
        d->rb_start = mu->rb_start; d->rb_size = mu->rb_size;
        d->hp->rb_start = d->rb_start; d->hp->rb_size = d->rb_size; d->hp->rbg_bitmap = mu->rbg_bitmap; d->hp->ra_type0 = 1u;
    } else if (ra0) {
        /* A new block (or a held one): the best free groups by the UE's
         * sub-band CQI, the lowest first among equals, until they hold it;
         * the block is then sized on every PRB of the groups it took. */
        d->hp->fmt11 = (uint8_t)fmt11; d->hp->special_row = (uint8_t)ue_special;
        uint32_t pick = 0u; uint16_t got = 0u; int lowest = -1;
        while (got < d->rb_size) {
            int best = -1;
            for (uint16_t k = 0; k < n_rbg; k++)
                if ((rbg_free & ~pick) & (1u << k) && (best < 0 || rbg_score[k] > rbg_score[best])) best = (int)k;
            if (best < 0) break;
            uint16_t n = 0; (void)gnb_rbg_bounds(bwp_size, bwp_lo, rbg_p, (uint16_t)best, &n);
            pick |= 1u << best; got = (uint16_t)(got + n);
        }
        if (got < d->rb_size) {
            GNB_WARN_UE("dl-prb-alloc-failed", u->rnti, "slot %u.%u: %u PRB wanted, %u free in whole groups", s->sfn, s->slot, d->rb_size, got);
            if (d->da.was_unsent) gnb_harq_dl_retx_cancel(u, &d->da_retx); else gnb_harq_dl_hold(u, d->pid);
            plan_slot_rollback(s, &d->mark);
            return 0;
        }
        for (uint16_t k = 0; k < n_rbg; k++) {
            if (!(pick & (1u << k))) continue;
            uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(bwp_size, bwp_lo, rbg_p, k, &n));
            (void)gnb_prb_grid_reserve_sym(&s->dl, first, n, dsym);
            if (lowest < 0) lowest = (int)first;
        }
        s->dl.used_ues++;
        d->rb_size = got; d->rb_start = (uint16_t)(lowest - base);
        d->hp->rbg_bitmap = pick; d->hp->ra_type0 = 1u; d->hp->rb_start = d->rb_start; d->hp->rb_size = d->rb_size;
        gnb_prb_grid_slice_charge(&s->dl, slice, d->rb_size);
        if (u->link.sb_n) p->st.dl_subband_placed++;
    } else if (d->is_retx) {
        if (fmt11 && dl_layout_retx(p, u, &d->da, &d->L) != 0) {
            gnb_harq_dl_retx_cancel(u, &d->da_retx); plan_slot_rollback(s, &d->mark);
            return 0;
        }
        if (d->da.was_unsent) {
            /* A held first transmission: the UE never saw it, so it
             * enters the slot like a new block, through the policy;
             * refused, it stays held. */
            const int st = gnb_prb_grid_alloc_slice_in_sym(&s->dl, wlo, whi, d->rb_size, slice, &p->slice_view_dl, dsym);
            if (st < 0) {
                if (p->slice_view_dl.n) p->st.dl_slice_refusals++;
                gnb_harq_dl_retx_cancel(u, &d->da_retx); plan_slot_rollback(s, &d->mark);
                return 0;
            }
            d->rb_start = (uint16_t)(st - base);
            d->hp->rb_start = d->rb_start;
            goto placed;
        }
        /* The PRBs it had when they are free, another run of the same
         * count otherwise: the DCI carries the allocation and the block's
         * size follows the count, not the position (TS 38.214 5.1.2.2.2,
         * 5.1.3.2). */
        d->rb_start = d->da.rb_start;
        /* A retransmission is charged to its slice but not refused by the
         * policy: the block is owed. */
        if (gnb_prb_grid_reserve_sym(&s->dl, (uint16_t)(base + d->rb_start), d->rb_size, dsym) < 0) {
            const int st = gnb_prb_grid_alloc_in_sym(&s->dl, wide_lo, wide_hi, d->rb_size, dsym);
            if (st < 0) {
                p->st.dl_prb_collisions++;
                gnb_harq_dl_retx_cancel(u, &d->da_retx); plan_slot_rollback(s, &d->mark);
                return 0;
            }
            d->rb_start = (uint16_t)(st - base);
            d->hp->rb_start = d->rb_start;
        }
        gnb_prb_grid_slice_charge(&s->dl, slice, d->rb_size);
placed:;
    } else if (mu) {
        /* The partner's block sits in the resource blocks the first
         * transmission holds; nothing is reserved again. */
        d->hp->fmt11 = (uint8_t)fmt11; d->hp->special_row = (uint8_t)ue_special;
        d->rb_start = mu->rb_start;
        d->hp->rb_start = d->rb_start; d->hp->ra_type0 = 0u; d->hp->rbg_bitmap = 0u;
    } else {
        d->hp->fmt11 = (uint8_t)fmt11; d->hp->special_row = (uint8_t)ue_special;
        d->hp->ra_type0 = 0u; d->hp->rbg_bitmap = 0u;
        /* The RRM slice policy (gnb_slice.h): within the slice's maximum,
         * leaving the other slices' dedicated PRBs and, while they have
         * demand in the slot, their prioritized PRBs. */
        int st = gnb_prb_grid_alloc_slice_in_sym(&s->dl, wlo, whi, d->rb_size, slice, &p->slice_view_dl, dsym);
        if (st >= 0 && sb_window) p->st.dl_subband_placed++;
        /* The best sub-bands could not hold it after all: the whole
         * window, as a UE reporting wideband only would get. */
        if (st < 0 && sb_window)
            st = gnb_prb_grid_alloc_slice_in_sym(&s->dl, wide_lo, wide_hi, d->rb_size, slice, &p->slice_view_dl, dsym);
        if (st < 0) {
            if (p->slice_view_dl.n && !gnb_prb_grid_slice_admits(&s->dl, wlo, whi,
                                                                 d->rb_size, slice, &p->slice_view_dl, dsym)) {
                GNB_DEBUG_UE("dl-slice-policy", u->rnti, "slot %u.%u: %u PRB wanted, slice %u at its share", s->sfn, s->slot, d->rb_size, slice);
                p->st.dl_slice_refusals++;
            } else
                GNB_WARN_UE("dl-prb-alloc-failed", u->rnti, "slot %u.%u: %u PRB wanted, %u free", s->sfn, s->slot, d->rb_size, room);
            gnb_harq_dl_hold(u, d->pid);   /* the process keeps the blocks: they go out at the next opportunity */
            plan_slot_rollback(s, &d->mark);
            return 0;
        }
        d->rb_start = (uint16_t)(st - base);
        d->hp->rb_start = d->rb_start;
    }
    return 1;
}

/* The DCI and PDSCH into the slot, the blocks into its TX_Data, the
 * HARQ-ACK booked, the DRX timers started, the statistics: 1 when the
 * slot carries the transmission. */
static int dl_emit(struct dl_pass *d)
{
    struct plan *p = d->p; struct plan_slot *s = d->s; struct gnb_ue_ctx *u = d->u;
    struct plan_uex *x = d->x; struct gnb_cell_ue *e = d->e; struct gnb_sched *core = d->core;
    const struct gnb_cell_params *c = d->c; const struct gnb_radio_cfg *r = d->r;
    const struct plan_mu *mu = d->mu; struct plan_mu *placed = d->placed;
    const int fmt11 = d->fmt11, k1 = d->k1, cce = d->cce, pi = d->pi;
    const uint8_t k1_idx = d->k1_idx, dai = d->dai, fb_bits = d->fb_bits, L2 = d->L2, ue_dl_sym = d->ue_dl_sym;
    uint8_t *sink = d->sink; const uint32_t cap = d->cap;
    uint32_t tbs[2] = { 0u, 0u }; int brc;
    /* The assignment as settled: the process, its HARQ-ACK slot, the
     * resource and the candidate; the block's fields for a DCI 1_0. */
    const struct oai_dl_tx tx = { .rnti = u->rnti, .harq_pid = d->pid, .k1_idx = k1_idx, .dai = dai,
                                  .rb_start = d->rb_start, .rb_size = d->rb_size,
                                  .ra_type0 = d->hp->ra_type0, .rbg_bitmap = d->hp->rbg_bitmap,
                                  .cce = (uint8_t)cce, .L = L2, .pdu_index = (uint16_t)pi,
                                  .ndi = d->da.ndi, .mcs = d->da.mcs, .rv = d->da.rv };
    const uint8_t tpc = plan_pucch_tpc(p, u);   /* TS 38.213 7.2.1: this DCI's PUCCH command */
    if (fmt11) {
        struct oai_dl_cw cw;
        memset(&cw, 0, sizeof(cw));
        cw.n_cw = r->pdsch_max_codewords ? r->pdsch_max_codewords : 1u;
        cw.send[0] = d->da.n_tb ? d->da.send[0] : 1u; cw.send[1] = d->da.n_tb >= 2u ? d->da.send[1] : 0u;
        cw.mcs[0] = d->da.mcs; cw.ndi[0] = d->da.ndi; cw.rv[0] = d->da.rv; cw.layers[0] = d->L.split.layers[0];
        cw.mcs_table = d->da.mcs_table;
        cw.mac[0] = d->da.tb; cw.mac_len[0] = d->da.tb_len;
        cw.mcs[1] = d->da.mcs2; cw.ndi[1] = d->da.ndi2; cw.rv[1] = d->da.rv2; cw.layers[1] = d->L.split.layers[1];
        cw.mac[1] = d->da.tb2; cw.mac_len[1] = d->da.tb2_len;
        cw.ap_value = d->L.row.value; cw.cdm_groups_no_data = d->L.row.cdm_groups_no_data;
        cw.dmrs_ports = d->L.row.ports; cw.dmrs_symb_pos = d->L.dmrs_mask; cw.re_per_prb = d->L.re_per_prb;
        cw.lbrm_layers = (uint8_t)(core->dl_max_layers > 4u ? 4u : (core->dl_max_layers ? core->dl_max_layers : 1u));
        /* Block 1's padded PDU at the sink, block 2's right behind it. */
        const uint32_t tbs0 = cw.send[0] ? mac_tbs_std(cw.mcs_table, cw.mcs[0], d->rb_size, d->L.re_per_prb, cw.layers[0]) : 0u;
        uint8_t *sink2 = sink + tbs0; const uint32_t cap2 = cap > tbs0 ? cap - tbs0 : 0u;
        oai_dl_tpc_bind(tpc);
        oai_dl_ptrs_bind(e->dedicated_ready);
        brc = oai_sched_add_dl_data_11(c, &tx, &cw, &s->dl_tti, sink, cap, sink2, cap2, tbs);
    } else {
        oai_dl_tpc_bind(tpc);
        oai_dl_ptrs_bind(e->dedicated_ready);
        brc = oai_sched_add_dl_srb(c, &tx, PLAN_LCID_RAW, d->da.tb, d->da.tb_len, &s->dl_tti, sink, cap, &tbs[0]);
    }
    oai_dl_tpc_bind(-1);
    oai_dl_ptrs_bind(0);
    if (brc != 0) {
        plan_slot_rollback(s, &d->mark);
        /* The blocks stay in the process: a first transmission still to
         * go out, or the retransmission still owed. */
        if (d->is_retx) gnb_harq_dl_retx_cancel(u, &d->da_retx); else gnb_harq_dl_hold(u, d->pid);
        GNB_ERROR_UE("dl-build-failed", u->rnti, "slot %u.%u rc=%d tb=%uB+%uB prb=%u+%u", s->sfn, s->slot, brc, d->da.tb_len, d->da.tb2_len, d->rb_start, d->rb_size);
        return 0;
    }
    /* The blocks' padded PDUs into the slot's TX_Data under the PDSCH's
     * index (SCF 222.10 3.4.6: "two MAC PDUs" for two codewords). */
    if (tbs[0]) plan_slot_tb_commit(s, tbs[0], (uint16_t)pi);
    if (tbs[1]) plan_slot_tb_commit(s, tbs[1], (uint16_t)pi);
    plan_pucch_tpc_sent(p, u, tpc);
    /* The acknowledgement: process, slot, codebook position, and the PUCCH. */
    const uint64_t fb = s->abs + (uint64_t)k1 + plan_koffset_ue_slots(p, u, s->abs);
    if (!e->dedicated_ready) {
        /* No PUCCH-Config yet (the Msg4 carries it): the HARQ-ACK of this
         * block - a Msg4 retransmission, or an SRB block before the
         * RRCSetup is delivered - goes on the common resource set, r_PUCCH
         * from THIS DCI's first CCE and its PUCCH resource indicator (the
         * one oai_sched_add_dl_srb put in the DCI 1_0), as the first Msg4's
         * did; the dedicated format-0 resource the UE does not have yet.
         * SPEC[TS 38.213 9.2.1]: "a PUCCH resource set is provided by pucch-ResourceCommon through an index to a row of Table 9.2.1-1 for" */
        gnb_harq_dl_expect_fb(u, d->pid, plan_sfn_of(p, fb), (uint8_t)plan_slot_of(p, fb), dai, fb_bits);
        u->dl[d->pid % gnb_capacity_harq_processes()].fb_k1 = (uint8_t)k1;
        struct pucch_grant pg;
        struct plan_slot *fs = plan_slot_get(p, fb);
        if (!fs ||
            gnb_pucch_harq(&p->sched.pucch, u->rnti, (uint8_t)cce, r->msg4_pucch_n_cce,
                           r->dl_data_pucch_resource_indicator, 1u, s->sfn, (uint8_t)s->slot, (uint8_t)k1, &pg) != 0 ||
            !pg.valid || plan_slot_book_pucch(p, fs, &pg, 1) != 0)
            GNB_WARN_UE("dl-pucch-unbooked", u->rnti, "HARQ-ACK slot %llu: no common PUCCH resource", (unsigned long long)fb);
    } else if (plan_uci_book_dl_ack(p, u, d->pid, fb, (uint8_t)k1, dai, fb_bits) != 0)
        GNB_WARN_UE("dl-pucch-unbooked", u->rnti, "HARQ-ACK slot %llu: no PUCCH resource", (unsigned long long)fb);
    /* The DRX timers the DCI and the HARQ feedback start (TS 38.321 5.7). */
    plan_drx_on_dci(p, u, s->abs, !d->is_retx);
    plan_bfr_on_dci(p, u);
    plan_drx_feedback(p, u, fb);
    p->st.dl_tbs++; p->st.dl_bytes += tbs[0] + tbs[1]; if (d->is_retx && !d->da.was_unsent) p->st.dl_retx++;
    /* A block on symbols the pattern leaves flexible and this UE's
     * TDD-UL-DL-ConfigDedicated makes downlink (TS 38.213 11.1). */
    if (s->dir != GNB_SLOT_DL && ue_dl_sym > gnb_slot_dl_symbols(c, (uint16_t)s->slot)) p->st.tdd_ded_pdschs++;
    if (!mu) { s->data_prb[0] = (uint16_t)(s->data_prb[0] + d->rb_size); p->st.dl_data_prbs += d->rb_size; }
    x->kpi.dl_tbs++; x->kpi.dl_prbs += d->rb_size;
    if (d->is_retx && !d->da.was_unsent) x->kpi.dl_retx++;
    else { x->kpi.dl_bytes += tbs[0] + tbs[1]; x->kpi.dl_mcs = d->da.mcs; }
    GNB_DEBUG_UE("dl-alloc", u->rnti, "pdsch=%u.%u tb=%uB+%uB d->pid=%u ndi=%u/%u rv=%u/%u mcs=%u/%u prb=%u+%u layers=%u+%u ap=%u k1=%d dai=%u %s %s",
                 s->sfn, s->slot, tbs[0], tbs[1], d->pid, d->da.ndi, d->da.ndi2, d->da.rv, d->da.rv2, d->da.mcs, d->da.mcs2, d->rb_start, d->rb_size,
                 d->L.split.layers[0], d->L.split.layers[1], d->L.row.value, k1, dai,
                 fmt11 ? "dci=1_1/USS" : "dci=1_0/CSS", !d->is_retx ? "new" : d->da.was_unsent ? "new (held)" : "retransmission");
    if (placed) {
        placed->rb_start = d->rb_start; placed->rb_size = d->rb_size;
        placed->ra_type0 = d->hp->ra_type0; placed->rbg_bitmap = d->hp->rbg_bitmap;
        placed->used_ports = d->L.row.ports;
        placed->cdm_groups_no_data = (uint8_t)(fmt11 && !d->is_retx && d->L.split.layers[0] == 1u &&
                                               d->L.split.n_cw == 1u ? d->L.row.cdm_groups_no_data : 0u);
    }
    x->pdsch_slot1 = s->abs + 1u;
    gnb_cell_rate_fold(&p->sched, u);      /* the bits served, into the PF average now */
    return 1;
}

static int dl_serve_ue(struct plan *p, struct plan_slot *s, int ded_pass, struct gnb_ue_ctx *u, int spread,
                       const struct plan_mu *mu, struct plan_mu *placed)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    struct gnb_sched *core = &p->sched.core;
    struct plan_uex *x = plan_uex_of(p, u);
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    /* The row this UE's PDSCH takes: the cell's downlink row in a downlink
     * slot and in the pass for the UEs whose TDD-UL-DL-ConfigDedicated
     * makes this flexible slot wholly downlink (TS 38.213 11.1); the
     * pattern's special row in the pass for everyone else. Each pass binds
     * its own row (plan_pass), so a UE is served by one of them. */
    const uint8_t ue_dl_sym = plan_ue_dl_symbols(p, x, (uint16_t)s->slot);
    const int ue_full = s->dir == GNB_SLOT_DL || ue_dl_sym >= GNB_PRB_GRID_SYMBOLS;
    if (s->dir != GNB_SLOT_DL && (!ue_full) != (!ded_pass)) return 0;
    const int ue_special = !ue_full;
    const struct gnb_pdsch_row ue_row = gnb_radio_pdsch_row(r, ue_special);
    const uint16_t dsym = gnb_sym_mask(ue_row.start_symbol, ue_row.num_symbols);
    const int uss = e->dedicated_ready && oai_sched_uss_ready(c);
    /* Only in a PDCCH monitoring occasion in the UE's DRX Active Time, out
     * of its measurement gaps (the DCI's slot holds the PDSCH, K0 0). */
    if (!plan_drx_may_schedule(p, u, s->abs)) return 0;
    /* A slot carrying this UE's semi-persistent assignment carries no
     * dynamic one as well: the UE receives one PDSCH per slot on a cell
     * (TS 38.214 5.1). */
    if (plan_sps_due(p, x, s->abs)) return 0;
    /* Nor, while the UE's next semi-persistent occasion will carry what it
     * has queued in time (plan_sps_holds), one for that data. */
    if (plan_sps_holds(p, u, x, s->abs)) return 0;
    /* Nor one the UE already has a PDSCH in: an SPS retransmission, or the
     * allocation it shares as an MU-MIMO partner. */
    if (x->pdsch_slot1 == s->abs + 1u) return 0;
    /* A block is retransmitted in a slot with the row it was sized on. */
    u->dl_slot_special = (uint8_t)ue_special;
    const uint16_t c0 = c->coreset0_bwp_start, c0_hi = (uint16_t)(c0 + c->coreset0_bwp_size);
    /* What the slot has to hold is settled before the HARQ entity
     * commits anything: a process owed a retransmission keeps the DCI
     * format it was scheduled with (its PRBs count in that format's
     * window and its k1 indexes that format's set, TS 38.213 9.2.3); a
     * new transmission needs a free process (TS 38.321 5.3.2.1). */
    const int rpid = gnb_harq_pick_retx(u, GNB_DL);
    const int fmt11 = rpid >= 0 ? (int)u->dl[rpid].fmt11 : uss;
    /* The MCS table of the transmission (TS 38.214 5.1.3.1): Table 5.1.3.1-2
     * for DCI 1_1 when PDSCH-Config's mcs-Table is qam256, else 5.1.3.1-1.
     * SPEC[TS 38.214 5.1.3.1]: "elseif the higher layer parameter mcs-Table given by PDSCH-Config is set to 'qam256', and the PDSCH is scheduled by a PDCCH with DCI format 1_1 or 1_3 with CRC scrambled by C-RNTI" */
    u->link.dl_mcs_table = fmt11 ? r->pdsch_mcs_table : 0u;
    if (rpid < 0 && gnb_harq_pick_new(u, GNB_DL) < 0) {
        GNB_DEBUG_UE("dl-no-harq-process", u->rnti, "slot %u.%u: every process awaits its HARQ-ACK", s->sfn, s->slot);
        return 0;
    }
    /* Room: one contiguous run on the data symbols in the window the DCI
     * format gives - the dedicated bandwidth part under DCI 1_1,
     * CORESET#0's window under 1_0 (TS 38.214 5.1.2.2.2) - narrowed to the
     * slice's RB segment (RRMPolicyRBAlloc) and within what the RRM slice
     * policy leaves the UE's slice (gnb_slice.h). `base` is the first
     * resource block of that window, which the assignment counts from. */
    const uint8_t slice = plan_slice_of(p, u);
    const uint16_t bwp_lo = gnb_cell_dl_bwp_start(c);
    const uint16_t bwp_hi = (uint16_t)(bwp_lo + gnb_cell_dl_bwp_size(c));
    const uint16_t base = (uint16_t)(fmt11 ? bwp_lo : c0);
    uint16_t wlo = base, whi = fmt11 ? bwp_hi : c0_hi;
    plan_slice_segment(p, slice, 0, &wlo, &whi);
    /* Frequency-selective scheduling (TS 38.214 5.2.1.4): a UE that
     * reports one CQI per sub-band is served in the sub-bands it reported
     * best, so both the size of its block and where it goes follow its own
     * report. The window before that narrowing is kept: a block the best
     * sub-bands cannot hold is placed in the whole one rather than held. */
    const uint16_t wide_lo = wlo, wide_hi = whi;
    int sb_window = 0;
    if (u->link.sb_n) {
        gnb_subband_window(&s->dl, dsym, u->link.sb_cqi, u->link.sb_n, r->csi_subband_size, bwp_lo, &wlo, &whi);
        sb_window = wlo != wide_lo || whi != wide_hi;
    }
    uint16_t room = plan_room_in_window(p, s, 0, slice, wlo, whi, dsym);
    /* A retransmission - not a held first transmission, which enters like
     * a new block - is owed: it keeps its size (TS 38.321 5.3.2.2), is
     * charged to its slice but not refused by the policy, and is not held
     * to the sub-bands reported since it was sized; its room is the whole
     * window's under the PRB ceiling, as the uplink's is. */
    const int owed = rpid >= 0 && !u->dl[rpid].unsent && !mu;
    if (owed) {
        room = gnb_prb_grid_free_in_sym(&s->dl, wide_lo, wide_hi, dsym);
        const uint16_t ceiling = plan_ctrl_room(p, s, 0);
        if (ceiling < room) room = ceiling;
    }
    /* A partner of a shared allocation takes that allocation, not the
     * slot's free run: its resource blocks are already reserved, and the
     * two transmissions are told apart by their DM-RS ports. */
    /* The partner's blocks were admitted, charged and counted with the
     * first transmission's: neither the policy nor the ceiling sees them
     * again. */
    if (mu) room = mu->rb_size;
    /* Resource allocation type 0 (TS 38.214 5.1.2.2.1): the block takes
     * whole resource block groups - the best by the UE's sub-band CQI,
     * wherever in the window they are free - so its room is every free
     * group's PRBs, not one run's. The form follows PDSCH-Config's
     * resourceAllocation: type 0 always, under dynamicSwitch for a UE that
     * reports sub-band CQI (the gain is theirs); a retransmission keeps
     * its block's form and a partner the allocation's. */
    const uint16_t bwp_size = gnb_cell_dl_bwp_size(c);
    const uint8_t rbg_p = fmt11 ? gnb_rbg_size(bwp_size, r->pdsch_rbg_size) : 0u;
    const uint16_t n_rbg = rbg_p ? gnb_rbg_count(bwp_size, bwp_lo, rbg_p) : 0u;
    int ra0 = 0;
    if (fmt11 && n_rbg && n_rbg <= GNB_RBG_MAX) {
        if (mu) ra0 = mu->ra_type0;
        else if (rpid >= 0 && !u->dl[rpid].unsent) ra0 = u->dl[rpid].ra_type0;
        else ra0 = r->pdsch_resource_allocation == GNB_RA_TYPE0 ||
                   (r->pdsch_resource_allocation == GNB_RA_DYNAMIC && u->link.sb_n != 0u);
    }
    uint32_t rbg_free = 0u;
    uint8_t rbg_score[GNB_RBG_MAX];
    if (ra0 && !mu) {
        uint16_t rbg_room = 0u;
        const unsigned sb0 = r->csi_subband_size ? bwp_lo / r->csi_subband_size : 0u;
        for (uint16_t k = 0; k < n_rbg; k++) {
            uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(bwp_size, bwp_lo, rbg_p, k, &n));
            rbg_score[k] = 0u;
            if (n == 0u || first < wide_lo || first + n > wide_hi) continue;
            if (!gnb_prb_grid_is_free_sym(&s->dl, first, n, dsym)) continue;
            rbg_free |= 1u << k; rbg_room = (uint16_t)(rbg_room + n);
            if (u->link.sb_n && r->csi_subband_size) {
                const unsigned sb = first / r->csi_subband_size;
                if (sb >= sb0 && sb - sb0 < u->link.sb_n) rbg_score[k] = u->link.sb_cqi[sb - sb0];
            }
        }
        /* As the type-1 window narrows to the best sub-bands reported, the
         * room is the best-scored free groups' PRBs: a block sized on it
         * takes those groups and spends its margin there, not everywhere. */
        if (u->link.sb_n && rbg_free) {
            uint8_t best = 0u; uint16_t best_room = 0u;
            for (uint16_t k = 0; k < n_rbg; k++)
                if ((rbg_free & (1u << k)) && rbg_score[k] > best) best = rbg_score[k];
            for (uint16_t k = 0; k < n_rbg; k++) {
                if (!(rbg_free & (1u << k)) || rbg_score[k] != best) continue;
                uint16_t n = 0; (void)gnb_rbg_bounds(bwp_size, bwp_lo, rbg_p, k, &n);
                best_room = (uint16_t)(best_room + n);
            }
            if (best_room) rbg_room = best_room;
        }
        const uint16_t sl = gnb_prb_grid_slice_room(&s->dl, wide_lo, wide_hi, slice, &p->slice_view_dl, dsym);
        if (sl < rbg_room) rbg_room = sl;
        {   const uint16_t ceiling = plan_ctrl_room(p, s, 0);
            if (ceiling < rbg_room) rbg_room = ceiling; }
        if (rbg_room == 0u && rpid < 0 && r->pdsch_resource_allocation == GNB_RA_DYNAMIC)
            ra0 = 0;                          /* no whole group free: the run, as type 1 */
        else
            room = rbg_room;
    }
    if (room == 0u) return 0;
    /* The HARQ-ACK slot and its position in the codebook, before anything
     * is built: no slot can carry it, nothing is sent (TS 38.213 9.2.3). */
    uint8_t dai = 0, k1_idx = 0;
    /* The process the block will take (gnb_sched_dl picks the same one):
     * a DCI format 1_0 names one below 16 (its 4-bit field, TS 38.212
     * 7.3.1.2.1); a process with its HARQ-ACK disabled needs no PUCCH. */
    u->harq_pid_limit[0] = fmt11 ? 0u : 16u;
    const int npid = rpid >= 0 ? rpid : gnb_harq_pick_new(u, GNB_DL);
    const int fb_disabled = npid >= 0 && ((r->dl_harq_feedback_disabled >> ((unsigned)npid % 32u)) & 1u);
    const int k1 = plan_uci_pick_k1(p, u, s->abs, fmt11, fb_disabled, &dai, &k1_idx);
    if (k1 < 0) { GNB_DEBUG_UE("dl-no-harq-slot", u->rnti, "slot %u.%u: no HARQ-ACK slot reachable", s->sfn, s->slot); return 0; }
    const uint8_t fb_bits = plan_uci_harq_bits(p, u);
    struct dl_layout L;
    memset(&L, 0, sizeof(L));
    L.w = ue_row;
    L.split.n_cw = 1u; L.split.layers[0] = 1u;
    L.re_per_prb = oai_sched_dl_re_per_prb(c, fmt11);
    if (L.re_per_prb == 0u) return 0;
    if (mu) {
        /* One layer on a free DM-RS port of the same CDM groups
         * (TS 38.211 7.4.1.1.2, TS 38.212 Table 7.3.1.2.2-1). */
        if (rpid >= 0 || !fmt11) return 0;
        L.split.n_cw = 1u; L.split.layers[0] = 1u; L.split.layers[1] = 0u;
        if (gnb_dl_antenna_ports_free(r->pdsch_dmrs_type, r->pdsch_dmrs_max_length,
                                      mu->cdm_groups_no_data, mu->used_ports, &L.row) != 0 ||
            dl_layout_finish(r, &L) != 0)
            return 0;
    } else if (rpid < 0 && fmt11 && dl_layout_new(p, u, &L) != 0) {
        GNB_ERROR_UE("dl-no-antenna-port-row", u->rnti, "rank %u under DM-RS type %u / maxLength %u, %u codeword(s): no TS 38.212 7.3.1.2.2 row",
                     u->link.ri, r->pdsch_dmrs_type, r->pdsch_dmrs_max_length, r->pdsch_max_codewords);
        return 0;
    }
    uint8_t *sink; uint32_t cap;
    const int pi = plan_slot_tb_open(s, &sink, &cap);
    if (pi < 0) return 0;
    /* The PDCCH candidate (TS 38.213 10.1), and for a retransmission a
     * run of its PRB count: without them the slot carries nothing for
     * this UE and the HARQ entity is not touched. */
    struct plan_mark mark; plan_slot_mark(s, &mark);
    uint8_t L2 = 0;
    const int cce = fmt11 ? plan_slot_dci_uss(p, s, u->rnti, &L2) : plan_slot_dci_common(p, s);
    if (cce < 0) return 0;
    if (rpid >= 0 && u->dl[rpid].rb_size > room) { p->st.dl_prb_collisions++; plan_slot_rollback(s, &mark); return 0; }
    /* What the slot's work on this UE has settled so far, for the block,
     * its placement and the build (dl_block, dl_place, dl_emit). */
    struct dl_pass d = { .p = p, .s = s, .u = u, .x = x, .e = e, .c = c, .r = r, .core = core, .mu = mu, .placed = placed,
                         .spread = spread, .ue_dl_sym = ue_dl_sym, .ue_special = ue_special, .dsym = dsym,
                         .fmt11 = fmt11, .rpid = rpid, .slice = slice, .base = base, .bwp_lo = bwp_lo, .bwp_size = bwp_size,
                         .wlo = wlo, .whi = whi, .wide_lo = wide_lo, .wide_hi = wide_hi, .sb_window = sb_window,
                         .room = room, .rbg_p = rbg_p, .n_rbg = n_rbg, .ra0 = ra0, .rbg_free = rbg_free,
                         .dai = dai, .k1_idx = k1_idx, .k1 = k1, .fb_bits = fb_bits, .L = L,
                         .sink = sink, .cap = cap, .pi = pi, .mark = mark, .L2 = L2, .cce = cce };
    memcpy(d.rbg_score, rbg_score, sizeof(d.rbg_score));
    if (!dl_block(&d)) return 0;
    if (!dl_place(&d)) return 0;
    return dl_emit(&d);
}

/* The UEs the cell co-schedules on the resource blocks it just gave
 * another (TS 38.214 5.1): a group grown from the ranked candidates, each
 * member compatible with every member before it - by the correlation of
 * their sounded channels, else by beam or precoder (gnb_mu_compatible) -
 * each at rank one on a free DM-RS port of the same CDM groups, as many
 * as the ports and the slot's PDSCH capability allow. The PHY has to
 * receive them together, so the grouping waits on its capability. */
static void mu_group(struct plan *p, struct plan_slot *s, int ded_pass, const struct gnb_ue_ctx *u,
                     struct plan_mu *placed, const uint16_t *order, unsigned n)
{
    if (!p->cfg.phy_mu_mimo || placed->cdm_groups_no_data == 0u || placed->rb_size == 0u) return;
    const unsigned cap = p->sched.core.max_ues_per_slot_dl;
    const struct gnb_cell_ue *member[GNB_DL_DMRS_PORTS_MAX];
    unsigned nm = 0;
    const struct gnb_cell_ue *ew = plan_cue_of(p, (struct gnb_ue_ctx *)u);
    if (!ew) return;
    member[nm++] = ew;
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    for (unsigned i = 0; i < n && nm < GNB_DL_DMRS_PORTS_MAX; i++) {
        if (cap && s->dl_tti.n_type1 >= cap) return;
        struct gnb_ue_ctx *v = plan_ue_by_rnti(p, order[i]);
        struct plan_uex *y = v ? plan_uex_of(p, v) : NULL;
        if (!v || !y || !y->used || v->rnti == u->rnti || y->msg4_pending) continue;
        const struct gnb_cell_ue *ep = plan_cue_of(p, v);
        if (!ep) continue;
        int ok = 1;
        for (unsigned m = 0; m < nm && ok; m++)
            ok = member[m] != ep && gnb_mu_compatible(&member[m]->beam, &member[m]->srs, &ep->beam, &ep->srs, pol.mu_chan_corr_max_q8);
        if (!ok) continue;
        struct plan_mu add;
        memset(&add, 0, sizeof(add));
        if (dl_serve_ue(p, s, ded_pass, v, 0, placed, &add)) {
            placed->used_ports |= add.used_ports;
            member[nm++] = ep;
            p->st.mu_pairs++;
            GNB_DEBUG_UE("mu-group", v->rnti, "slot %u.%u: shares %u RBs from %u with rnti=%#06x (%u in the group)",
                         s->sfn, s->slot, placed->rb_size, placed->rb_start, u->rnti, nm);
        }
    }
}

void plan_dl_service(struct plan *p, struct plan_slot *s, int ded_pass)
{
    if (s->dir != GNB_SLOT_DL && !s->special_pdsch && !plan_tdd_any_dl(p, (uint16_t)s->slot)) return;
    /* The semi-persistent assignments of this slot, before the dynamic
     * pass: their resource blocks and HARQ processes are the UE's. */
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        struct plan_uex *sx = &p->uex[k];
        if (!sx->used) continue;
        const struct plan_ue_sps *sp = plan_sps_due(p, sx, s->abs);
        struct gnb_ue_ctx *su = plan_ue_by_id(p, sx->ue_id);
        if (!su) continue;
        /* A block the UE did not decode first (it owes the process), then
         * the occasion of this slot. */
        if (!plan_sps_retx_ue(p, s, su, sx) && sp) (void)plan_sps_serve_ue(p, s, su, sp);
    }
    struct dl_ctx ctx = { p };
    /* Controls that ended; the channels holding data (the order's QoS). */
    plan_ctrl_slot(p, s->abs);
    /* The delay budget weighs the age of each UE's head-of-line packet --
     * its oldest queued SDU -- not how long its queue has been non-empty:
     * a UE backlogged for seconds whose packets leave in milliseconds is
     * not late. Data held only in the RLC entity (AM retransmissions) has
     * no queued SDU; its clock is the order's, from when it appeared. */
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        struct plan_uex *x = u->used ? plan_uex_of(p, u) : NULL;
        if (!x || !x->used) continue;
        struct gnb_cell_ue *e = plan_cue_of(p, u);
        int any = 0;
        uint32_t oldest = 0u;
        for (unsigned k = 0; k < PLAN_SDU_Q; k++) {
            const struct plan_sdu *q = &x->sdu[k];
            if (q->used && (!any || (int32_t)(q->arr_ms - oldest) < 0)) { oldest = q->arr_ms; any = 1; }
        }
        e->dl_hol_valid = (uint8_t)any;
        if (any) e->dl_hol_ms = oldest;
    }
    uint16_t order[GNB_SCHED_MAX_UES];
    const unsigned n = gnb_cell_order_dl(&p->sched, has_dl, slice_of_rnti, &ctx, order, GNB_SCHED_MAX_UES);
    /* The slot's slice view: the policy's PRB counts on this grid and the
     * entries with a UE that has downlink data now. */
    plan_slice_view_fill(p, 0, s->dl.n_prb, order, n);
    /* The PHY's capability: UEs (PDSCH PDUs) one downlink slot carries,
     * policy max_ues_per_slot_dl; the slot's broadcast, RAR and Msg4
     * PDSCHs count against it. */
    const unsigned cap = p->sched.core.max_ues_per_slot_dl;
    for (unsigned i = 0; i < n; i++) {
        struct gnb_ue_ctx *u = plan_ue_by_rnti(p, order[i]);
        struct plan_uex *x = u ? plan_uex_of(p, u) : NULL;
        if (!u || !x || !x->used) continue;
        if (x->msg4_pending) continue;               /* Msg4 first (TS 38.321 5.1.5) */
        if (plan_slot_tb_room(s) == 0u) break;
        if (cap && s->dl_tti.n_type1 >= cap) break;
        /* Spare PRBs go to margin only for the last UE the slot serves:
         * nobody after it in the order waits, or the slot's PDSCH limit
         * is reached with it. Before that a block takes the PRBs it needs
         * at the link's MCS, and the next UE finds the rest. */
        int later = 0;
        for (unsigned j = i + 1u; j < n && !later; j++) {
            struct gnb_ue_ctx *v = plan_ue_by_rnti(p, order[j]);
            const struct plan_uex *y = v ? plan_uex_of(p, v) : NULL;
            later = y && y->used && !y->msg4_pending;
        }
        struct plan_mu placed;
        memset(&placed, 0, sizeof(placed));
        if (dl_serve_ue(p, s, ded_pass, u, !later || (cap && s->dl_tti.n_type1 + 1u >= cap), NULL, &placed))
            mu_group(p, s, ded_pass, u, &placed, order, n);
    }
}
