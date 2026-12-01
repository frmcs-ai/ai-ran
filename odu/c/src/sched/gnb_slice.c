/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_slice.c - the RRM slice policy table (see gnb_slice.h). Writers
 * (the DU's configuration path) and the scheduler's worker: three
 * buffers - the one pinned for the slot being planned, the latest
 * accepted, and one to write into - so no push writes a table anyone is
 * reading, and the worker sees a push whole from the next slot it pins
 * (gnb_slice_pin). Readers on other threads copy under the mutex.
 */
#include "sched/gnb_ctx.h"
#include "sched/gnb_slice.h"
#include "sched/gnb_prbgrid.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

#include <pthread.h>
#include <stdatomic.h>
#include <string.h>

struct slice_table {
    struct gnb_slice_policy e[GNB_SLICE_MAX];
    unsigned n;
};

/* This module's state, one per cell (sched/gnb_ctx.h). */
struct slice_state {
    struct slice_table tab[3];
    _Atomic int active;            /* latest accepted (0: the empty table) */
    _Atomic int pinned;            /* in force for the slot being planned  */
    pthread_mutex_t mu;
};
static void slice_state_init(void *p)
{
    struct slice_state *s = p;
    (void)s;
    atomic_init(&s->active, 0);
    atomic_init(&s->pinned, -1);
    pthread_mutex_init(&s->mu, NULL);
}
static struct slice_state *SS(void)
{
    return gnb_ctx_state(GNB_CTX_SLICE, sizeof(struct slice_state), slice_state_init);
}

/* The table the scheduler reads: the pinned one, else the latest. */
static const struct slice_table *tab(void)
{
    const int i = atomic_load_explicit(&SS()->pinned, memory_order_acquire);
    return &SS()->tab[i >= 0 ? i : atomic_load_explicit(&SS()->active, memory_order_acquire)];
}

void gnb_slice_pin(void)
{
    pthread_mutex_lock(&SS()->mu);
    atomic_store_explicit(&SS()->pinned, atomic_load_explicit(&SS()->active, memory_order_acquire), memory_order_release);
    pthread_mutex_unlock(&SS()->mu);
}

static int ratios_ok(const char *dir, uint8_t max, uint8_t min, uint8_t ded, unsigned i)
{
    if (max > 100u || min > 100u || ded > 100u) {
        GNB_ERROR("slice-policy-bad-ratio", "entry %u %s: ratios %u/%u/%u above 100 percent", i, dir, max, min, ded);
        return 0;
    }
    /* "The minimum percentage of radio resources including at least one
     * of prioritized resources and dedicated resources": the dedicated
     * share is inside the minimum, the minimum inside the maximum. */
    if (ded > min || min > max) {
        GNB_ERROR("slice-policy-bad-ratio", "entry %u %s: dedicated %u <= min %u <= max %u does not hold", i, dir, ded, min, max);
        return 0;
    }
    return 1;
}

int gnb_slice_policy_set(const struct gnb_slice_policy *list, unsigned n)
{
    if (n > GNB_SLICE_MAX || (n && !list)) return -1;
    unsigned sum_min[2] = { 0, 0 }, sum_ded[2] = { 0, 0 };
    for (unsigned i = 0; i < n; i++) {
        const struct gnb_slice_policy *e = &list[i];
        if (e->sst == 0u || (e->sd_present && e->sd > 0xffffffu) || (!e->sd_present && e->sd != 0u)) {
            GNB_ERROR("slice-policy-bad-snssai", "entry %u: sst %u sd %#x (present %u)", i, e->sst, e->sd, e->sd_present);
            return -1;
        }
        for (unsigned j = 0; j < i; j++)
            if (list[j].sst == e->sst && list[j].sd_present == e->sd_present && list[j].sd == e->sd) {
                GNB_ERROR("slice-policy-duplicate", "entries %u and %u name the same S-NSSAI", j, i);
                return -1;
            }
        if ((!e->dl_rb_count && e->dl_rb_start) || (!e->ul_rb_count && e->ul_rb_start) ||
            (unsigned)e->dl_rb_start + e->dl_rb_count > GNB_PRB_GRID_MAX_PRB ||
            (unsigned)e->ul_rb_start + e->ul_rb_count > GNB_PRB_GRID_MAX_PRB) {
            GNB_ERROR("slice-policy-bad-segment", "entry %u: RB segment %u+%u DL, %u+%u UL", i,
                      e->dl_rb_start, e->dl_rb_count, e->ul_rb_start, e->ul_rb_count);
            return -1;
        }
        if (!ratios_ok("downlink", e->dl_max_pct, e->dl_min_pct, e->dl_dedicated_pct, i) ||
            !ratios_ok("uplink", e->ul_max_pct, e->ul_min_pct, e->ul_dedicated_pct, i))
            return -1;
        sum_min[0] += e->dl_min_pct; sum_ded[0] += e->dl_dedicated_pct;
        sum_min[1] += e->ul_min_pct; sum_ded[1] += e->ul_dedicated_pct;
    }
    /* "The sum of the rRMPolicyMinRatio values assigned to all RRM
     * PolicyRatio(s) name-contained by same ManagedEntity shall be less
     * or equal 100"; the same sentence for rRMPolicyDedicatedRatio. */
    for (unsigned d = 0; d < 2u; d++)
        if (sum_min[d] > 100u || sum_ded[d] > 100u) {
            GNB_ERROR("slice-policy-bad-sum", "%s: min ratios sum to %u, dedicated to %u; at most 100",
                      d ? "uplink" : "downlink", sum_min[d], sum_ded[d]);
            return -1;
        }
    pthread_mutex_lock(&SS()->mu);
    const int a = atomic_load_explicit(&SS()->active, memory_order_acquire);
    const int pn = atomic_load_explicit(&SS()->pinned, memory_order_acquire);
    int next = 0;
    while (next == a || next == pn) next++;
    struct slice_table *t = &SS()->tab[next];
    memset(t, 0, sizeof(*t));
    if (n) memcpy(t->e, list, n * sizeof(*list));
    t->n = n;
    atomic_store_explicit(&SS()->active, next, memory_order_release);
    pthread_mutex_unlock(&SS()->mu);
    GNB_INFO("slice-policy-set", "%u RRM slice entries", n);
    return 0;
}

unsigned gnb_slice_policy_get(struct gnb_slice_policy *out, unsigned cap)
{
    /* Any thread: the latest accepted, copied under the mutex. */
    pthread_mutex_lock(&SS()->mu);
    const struct slice_table *t = &SS()->tab[atomic_load_explicit(&SS()->active, memory_order_acquire)];
    unsigned n = t->n < cap ? t->n : cap;
    if (out && n) memcpy(out, t->e, n * sizeof(*out));
    pthread_mutex_unlock(&SS()->mu);
    return n;
}

unsigned gnb_slice_policy_count(void)
{
    return tab()->n;
}

uint8_t gnb_slice_index_of(uint8_t sst, uint8_t sd_present, uint32_t sd)
{
    const struct slice_table *t = tab();
    for (unsigned i = 0; i < t->n; i++)
        if (t->e[i].sst == sst && t->e[i].sd_present == !!sd_present && t->e[i].sd == sd) return (uint8_t)i;
    return GNB_SLICE_NONE;
}

unsigned gnb_slice_prb_table(int uplink, uint16_t n_prb, struct gnb_slice_prb *out, unsigned cap)
{
    const struct slice_table *t = tab();
    unsigned n = t->n < cap ? t->n : cap;
    for (unsigned i = 0; i < n; i++) {
        const struct gnb_slice_policy *e = &t->e[i];
        const unsigned max = uplink ? e->ul_max_pct : e->dl_max_pct;
        const unsigned min = uplink ? e->ul_min_pct : e->dl_min_pct;
        const unsigned ded = uplink ? e->ul_dedicated_pct : e->dl_dedicated_pct;
        /* percent of the grid, rounded down */
        out[i].max = (uint16_t)((unsigned)n_prb * max / 100u);
        out[i].min = (uint16_t)((unsigned)n_prb * min / 100u);
        out[i].dedicated = (uint16_t)((unsigned)n_prb * ded / 100u);
        const unsigned st = uplink ? e->ul_rb_start : e->dl_rb_start, cnt = uplink ? e->ul_rb_count : e->dl_rb_count;
        out[i].seg = (uint8_t)(cnt != 0u);
        out[i].seg_lo = (uint16_t)(st < n_prb ? st : n_prb);
        out[i].seg_hi = (uint16_t)(st + cnt < n_prb ? st + cnt : n_prb);
    }
    return n;
}
