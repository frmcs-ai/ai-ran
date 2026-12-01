/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_run.c - the plan's clock and pass (docs/scheduler-greenfield.md
 * §2.10): one absolute slot counter driven by the PHY's slot
 * indication, the pass for each target slot at the fixed advance in a
 * fixed producer order, one emission per slot, expiries behind the live
 * slot.
 */
#include <stdatomic.h>
#include "sched/gnb_ctx.h"
#include "plan_internal.h"
#include "sched/gnb_cell_store.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include <string.h>
#include <time.h>
#include <errno.h>

size_t plan_size(void) { return sizeof(struct plan); }

/* This module's state, one per cell (sched/gnb_ctx.h). */
struct run_state {
    _Atomic unsigned running;
};
static void run_state_init(void *p)
{
    struct run_state *s = p;
    (void)s;
}
static struct run_state *RUN(void)
{
    return gnb_ctx_state(GNB_CTX_RUN, sizeof(struct run_state), run_state_init);
}
unsigned plan_running(void) { return atomic_load_explicit(&RUN()->running, memory_order_acquire); }

/* The simultaneous-user limit the policy names, applied to the HARQ
 * block store: at the start and at every policy change - a smaller value
 * takes effect from the next slot, a larger one up to the store's
 * capacity, which was sized at the start (plan_init) and holds until the
 * next start; above it the policy is bounded and said so once. */
void plan_active_cap_apply(struct plan *p)
{
    struct gnb_sched_policy pol;
    gnb_sched_policy_latest(&pol);
    const uint32_t procs = gnb_capacity_harq_processes();
    const uint32_t cap = procs ? p->harq_store.blocks / procs : 0u;
    uint32_t want = pol.max_active_ues;
    if (cap && want > cap) {
        if (p->harq_store.max_active != cap)
            GNB_WARN("plan-active-cap", "policy max_active_ues %u exceeds the HARQ store sized for %u UEs at the "
                     "start: %u simultaneous UEs until the next start", (unsigned)want, (unsigned)cap, (unsigned)cap);
        want = cap;
    }
    p->harq_store.max_active = want;
}

int plan_init(struct plan *p, const struct plan_cfg *cfg_in, const struct plan_ops *ops)
{
    if (!p || !cfg_in || !ops || !ops->emit) return -EINVAL;
    /* The cell's context: the caller's, else the one this thread works on;
     * the cell and radio profile: the caller's, else the ones installed there. */
    struct gnb_ctx *ctx = cfg_in->ctx ? cfg_in->ctx : gnb_ctx_current();
    (void)gnb_ctx_bind(ctx);
    struct plan_cfg cfg_copy = *cfg_in;
    const struct plan_cfg *cfg = &cfg_copy;
    if (!cfg_copy.cell) cfg_copy.cell = gnb_cell_store_get();
    if (!cfg_copy.radio) cfg_copy.radio = gnb_radio_cfg_ready() ? gnb_radio_cfg_active() : NULL;
    if (!cfg->cell || !cfg->radio) return -EINVAL;
    {   const struct plan_rlc_api *r = ops->rlc;
        if (!r || !r->establish || !r->reestablish || !r->release || !r->mode || !r->tx_volume ||
            !r->status_pdu || !r->form_pdu || !r->rx_pdu || !r->tick) return -EINVAL; }
    {   const struct plan_mac_api *m = ops->mac;
        if (!m || !m->subheader_len || !m->dl_pdu || !m->dl_pad || !m->ul_pdu || !m->ta_command ||
            !m->rar_pdu_len || !m->rar_pdu || !m->msg4_pdu || !m->rnti_alloc || !m->rnti_release) return -EINVAL; }
    if (cfg->slot_advance == 0u || cfg->slot_advance + 40u > PLAN_RING) return -EINVAL;
    /* A transform-precoded PUSCH (TS 38.214 6.1.3) needs a PHY that receives one. */
    if ((oai_ul_tp(cfg->radio, 0) || oai_ul_tp(cfg->radio, 1)) && !cfg->phy_dfts_ofdm) return -EOPNOTSUPP;
    /* An uplink PT-RS (TS 38.214 6.2.3: "The PT-RS is only present on PUSCH
     * scheduled by PDCCH with CRC scrambled by" C-RNTI, ...) needs a PHY that
     * receives one. */
    if (cfg->radio->ptrs_ul_configured && cfg->phy_pusch_ptrs_ports == 0u) return -EOPNOTSUPP;
    /* A downlink PRS resource (TS 38.211 7.4.1.7) needs a PHY that
     * transmits one (SCF 3.4.2.4a PRS PDU). */
    if (cfg->radio->prs_configured && !cfg->phy_prs) return -EOPNOTSUPP;
    {   /* The timing as a whole against the slot map (plan_cfgcheck.c). */
        struct gnb_sched_policy pol;
        gnb_sched_policy_latest(&pol);
        const unsigned all = plan_cfg_findings(cfg->cell, cfg->radio, &pol, cfg->slot_advance);
        if (all & PLAN_CFG_ADVISORY)
            GNB_WARN("plan-config-advisory", "the configuration runs below what it asks for (findings %#x): the build's "
                     "HARQ store is short of the cell's largest transport block, which is shrunk to fit",
                     all & PLAN_CFG_ADVISORY);
        const unsigned f = all & ~(unsigned)PLAN_CFG_ADVISORY;
        if (f) {
            GNB_ERROR("plan-config-refused", "the configuration's timing does not fit the TDD pattern (findings %#x): "
                      "the plan does not start", f);
            return PLAN_CFG_BAD_TIMING;
        }
    }
    memset(p, 0, sizeof(*p));
    p->cfg = *cfg; p->ops = *ops; p->ctx = ctx;
    p->spf = (uint16_t)(10u << cfg->cell->scs_common);
    if (plan_paging_check(p) != 0) { memset(p, 0, sizeof(*p)); return PLAN_CFG_BAD_PAGING; }
    oai_sched_bind_mac(ops->mac);          /* the P7 encoder writes MAC PDUs through the same table */
    /* The core copies values from the policy in force: pin it first. */
    p->policy_gen = gnb_sched_policy_pin();
    gnb_slice_pin();
    gnb_cell_init(&p->sched, cfg->cell->dl_grid_size, cfg->cell->ul_grid_size, cfg->cell->pucch_hopping_id);
    /* The cell's downlink HARQ blocks: the processes of the simultaneous
     * users (policy max_active_ues, at most the UEs connected) - the store
     * holds what is in flight, not one block per process of every UE. */
    {   struct gnb_sched_policy apol;
        gnb_sched_policy_latest(&apol);
        const uint32_t active = apol.max_active_ues < gnb_capacity_max_ues() ? apol.max_active_ues : gnb_capacity_max_ues();
        if (gnb_harq_store_init(&p->harq_store, active, gnb_capacity_harq_processes()) != 0) {
            GNB_ERROR("plan-harq-store", "no memory for %u active UEs' HARQ blocks of %u bytes", (unsigned)active,
                      (unsigned)GNB_HARQ_TB_CAPACITY_BYTES);
            memset(p, 0, sizeof(*p));
            return -ENOMEM;
        } }
    p->sched.core.store = &p->harq_store;
    plan_active_cap_apply(p);
    p->owner = pthread_self();
    atomic_init(&p->foreign, 0u);
    pthread_mutex_init(&p->snap_mu, NULL);
    p->running = 1u;
    atomic_fetch_add_explicit(&RUN()->running, 1u, memory_order_acq_rel);
    gnb_radio_cfg_hold(+1);
    return 0;
}

void plan_fini(struct plan *p)
{
    if (!p || !p->running) return;
    (void)gnb_ctx_bind(p->ctx);
    p->running = 0u;
    gnb_harq_store_fini(&p->harq_store);
    pthread_mutex_destroy(&p->snap_mu);
    gnb_radio_cfg_hold(-1);
    atomic_fetch_sub_explicit(&RUN()->running, 1u, memory_order_acq_rel);
}

int plan_bind_thread(struct plan *p)
{
    p->owner = pthread_self();
    (void)gnb_ctx_bind(p->ctx);
    oai_sched_bind_mac(p->ops.mac);
    return 0;
}

int plan_foreign(const struct plan *p, const char *fn)
{
    if (pthread_equal(pthread_self(), p->owner)) {
        /* The owner works on this plan's cell from here on (sched/gnb_ctx.h). */
        (void)gnb_ctx_bind(p->ctx);
        oai_sched_bind_mac(p->ops.mac);
        return 0;
    }
    struct plan *m = (struct plan *)p;   /* the counter is the one field another thread writes */
    const uint64_t n = atomic_fetch_add_explicit(&m->foreign, 1u, memory_order_relaxed) + 1u;
    if ((n & (n - 1u)) == 0u)            /* the 1st, 2nd, 4th, 8th ... refusal */
        GNB_ERROR("plan-foreign-thread",
                  "%s called on a thread that does not own the plan: refused (%llu refusals)",
                  fn, (unsigned long long)n);
    return 1;
}

/* The snapshot other threads read (plan.h, Threading). */
static void plan_publish(struct plan *p)
{
    if (pthread_mutex_trylock(&p->snap_mu) != 0) return;   /* a reader is copying: next slot */
    p->snap = p->st;
    p->snap_live = p->live;
    p->snap_ues = gnb_sched_ue_used(&p->sched.core);
    p->snap_prb_ceiling = p->prb_ceiling;
    pthread_mutex_unlock(&p->snap_mu);
}

static void plan_snapshot(const struct plan *p, struct plan_stats *st, uint64_t *live, unsigned *ues,
                          uint16_t *prb_ceiling)
{
    struct plan *m = (struct plan *)p;
    pthread_mutex_lock(&m->snap_mu);
    if (st) *st = p->snap;
    if (live) *live = p->snap_live;
    if (ues) *ues = p->snap_ues;
    if (prb_ceiling) *prb_ceiling = p->snap_prb_ceiling;
    pthread_mutex_unlock(&m->snap_mu);
}

int plan_live(const struct plan *p, uint64_t *abs, uint16_t *sfn, uint16_t *slot)
{
    uint64_t live = 0;
    if (pthread_equal(pthread_self(), p->owner)) live = p->live;
    else plan_snapshot(p, NULL, &live, NULL, NULL);
    if (!p->aligned) return -ENODATA;
    if (abs) *abs = live;
    if (sfn) *sfn = plan_sfn_of(p, live);
    if (slot) *slot = plan_slot_of(p, live);
    return 0;
}

void plan_stats(const struct plan *p, struct plan_stats *out)
{
    unsigned ues = 0;
    uint16_t ceiling = 0;
    if (pthread_equal(pthread_self(), p->owner)) {
        *out = p->st; ues = gnb_sched_ue_used(&p->sched.core); ceiling = p->prb_ceiling;
    } else plan_snapshot(p, out, NULL, &ues, &ceiling);
    out->foreign_thread_calls = atomic_load_explicit(&((struct plan *)p)->foreign, memory_order_relaxed);
    out->ues = ues;
    out->prb_ceiling = ceiling;
}

/* The pass for one target slot: the producers in their fixed order, one
 * emission. */
static void plan_pass_body(struct plan *p, uint64_t abs);
static void plan_pass(struct plan *p, uint64_t abs)
{
    struct timespec t0, t1;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    p->in_pass = 1u;
    plan_pass_body(p, abs);
    p->in_pass = 0u;
    clock_gettime(CLOCK_MONOTONIC, &t1);
    const uint64_t ns = (uint64_t)(t1.tv_sec - t0.tv_sec) * 1000000000ull + (uint64_t)(t1.tv_nsec - t0.tv_nsec);
    p->st.passes++; p->st.pass_ns_total += ns;
    if (ns > p->st.pass_ns_max) p->st.pass_ns_max = ns;
}
static void plan_pass_body(struct plan *p, uint64_t abs)
{
    struct plan_slot *s = plan_slot_get(p, abs);
    if (!s) return;
    {   const struct gnb_harq_store *h = &p->harq_store;
        p->st.active_ues = h->active; p->st.active_ues_max = h->active_max_seen; p->st.active_waits = h->waits;
        p->st.harq_blocks_max = h->in_use_max; p->st.harq_store_full = h->exhausted; }
    /* The builders' downlink map for this slot is the slot object's. */
    oai_dl_prb_bind(p->cfg.cell, s->sfn, s->slot, &s->dl);
    gnb_cell_slot_tick(&p->sched, s->sfn, (uint8_t)s->slot);
    p->per_gen++;                      /* a new pass: periodic candidates rebuilt (plan_slot.per) */
    plan_res_apply(p, abs);            /* resources a UE applies in this slot */
    p->per_gen++;
    plan_paging_expire(p, abs);
    if (s->dir == GNB_SLOT_DL) {
        plan_bcast_service(p, s);      /* SS/PBCH block, SIB1, other SI, CSI-RS */
        plan_paging_service(p, s);     /* Paging in its monitoring occasions    */
        plan_ra_service(p, s);         /* RAR, Msg4                             */
        /* With a PHY that decodes UCI on PUSCH, downlink data before the
         * uplink grants of this slot: a PDSCH whose DCI precedes the
         * grant's may acknowledge in the PUSCH slot (the grant's DAI counts
         * it), one after it may not (TS 38.213 9, plan_ul.c
         * ul_grant_from_here). Without one the HARQ-ACK needs a PUCCH
         * apart from the UE's PUSCH, and the grants go first so the
         * acknowledgement takes another slot rather than the grant none. */
        if (p->cfg.phy_uci_on_pusch) {
            plan_dl_service(p, s, 0);  /* downlink data                         */
            plan_ul_service(p, s);     /* uplink grants (DCI here, PUSCH later) */
        } else {
            plan_ul_service(p, s);
            plan_dl_service(p, s, 0);
        }
        plan_slot_emit(p, s);
        /* Paired spectrum: the receptions booked for this slot are in the
         * same slot, not in a later uplink one. */
        if (p->cfg.cell->frame_duplex_type == 0u) plan_ul_rx_service(p, s);
    } else {
        /* The special slot's leading downlink symbols carry PDSCH on the
         * row that fits them (TS 38.213 11.1, TS 38.214 5.1.2.1): the
         * PDCCH monitoring occasions are every slot's, the data builders
         * take the slot's row. */
        if (s->special_pdsch) {
            const struct gnb_pdsch_row w = gnb_radio_pdsch_row(p->cfg.radio, 1);
            oai_dl_row_bind(&w);
            plan_paging_service(p, s);
            plan_dl_service(p, s, 0);
            oai_dl_row_bind(NULL);
        }
        /* The UEs whose TDD-UL-DL-ConfigDedicated makes this slot wholly
         * downlink take the cell's downlink row (TS 38.213 11.1), so they
         * are served in a pass of their own. */
        const int ded_dl = plan_tdd_any_dl(p, (uint16_t)s->slot);
        if (ded_dl) plan_dl_service(p, s, 1);
        if (s->special_pdsch || ded_dl) plan_slot_emit(p, s);
        /* Uplink, or the special slot whose last symbols are uplink: the
         * receptions booked there. */
        plan_ul_rx_service(p, s);
    }
    oai_dl_prb_bind(p->cfg.cell, s->sfn, s->slot, NULL);
    p->st.slots_run++;
}

void plan_on_slot(struct plan *p, uint16_t sfn, uint16_t slot)
{
    PLAN_OWNER_VOID(p);
    /* The policy in force for this slot's passes: a push made meanwhile
     * arrives whole here, with the values the core copied from it. */
    const uint32_t gen = gnb_sched_policy_pin();
    gnb_slice_pin();                         /* the RRM slice table too, whole */
    if (gen != p->policy_gen) {
        gnb_sched_policy_refresh(&p->sched.core);
        p->policy_gen = gen;
        plan_active_cap_apply(p);
    }
    if (sfn >= 1024u || slot >= p->spf) return;
    const uint64_t cyc = 1024ull * p->spf;
    const uint64_t in_cyc = (uint64_t)sfn * p->spf + slot;
    if (!p->aligned) {
        p->live = in_cyc;
        p->next_target = p->live + p->cfg.slot_advance;
        p->aligned = 1u;
        GNB_INFO("plan-aligned", "live slot %u.%u, advance %u slots", sfn, slot, p->cfg.slot_advance);
    } else {
        /* The PHY's SFN wraps at 1024 frames; the plan's counter does not. */
        uint64_t next = (p->live / cyc) * cyc + in_cyc;
        if (next < p->live) next += cyc;
        if (next - p->live > cyc / 2u) {           /* went backwards: the PHY restarted */
            GNB_WARN("plan-clock-reset", "live slot %u.%u behind the plan's; realigning", sfn, slot);
            for (unsigned i = 0; i < PLAN_RING; i++) p->slots[i].valid = 0u;
            p->live = in_cyc; p->next_target = p->live + p->cfg.slot_advance;
        } else {
            p->live = next;
        }
    }
    /* Millisecond timers: RLC entities (TS 38.322 7.3) once per ms. */
    const uint64_t now_ms = plan_abs_ms(p, p->live);
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u))
        if (p->sched.core.ue[i].used && p->uex[i].used) plan_ue_rlc_tick(p, &p->sched.core.ue[i], now_ms);
    /* The pass for every target up to the advance (a late indication
     * runs the targets it skipped, in order). */
    const uint64_t last = p->live + p->cfg.slot_advance;
    if (p->next_target < p->live + 1u) p->next_target = p->live + 1u;   /* a target behind live cannot be served */
    while (p->next_target <= last) {
        plan_pass(p, p->next_target);
        p->next_target++;
    }
    plan_harq_expire(p);
    plan_ra_expire(p);
    plan_ue_expire(p);
    plan_slot_expire(p);
    plan_publish(p);
}
