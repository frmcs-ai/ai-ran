/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_prbgrid.h - per-slot PRB occupancy: the map every producer for a
 * slot allocates from.
 *
 * Without this the scheduler can only place ONE UE per slot: with no
 * record of what a slot already carries, a second allocation would
 * overlap the first. Every multi-UE property depends on it -- frequency
 * multiplexing, an honest "free PRBs" input to link adaptation, and
 * per-slice PRB quotas.
 *
 * The map is one 14-bit symbol mask per PRB of the bandwidth part: bit
 * l set means OFDM symbol l of that PRB is taken. A channel occupies a
 * rectangle of PRBs x symbols, which is how the specification defines
 * every occupant of a slot -- a PDSCH or PUSCH is its TDRA row's start
 * symbol and length (TS 38.214 5.1.2.1, 6.1.2.1), an SS/PBCH block four
 * symbols (TS 38.211 7.4.3.1), a CSI-RS the symbols of its resource
 * mapping (7.4.1.5.3), a PUCCH resource its startingSymbolIndex and
 * nrofSymbols (6.3.2), an SRS resource its N_symb^SRS symbols from l0
 * (6.4.1.4.3), a PRACH occasion its starting symbol and N_dur (Table
 * 6.3.3.2-3), a CORESET its duration (7.3.2.2). Two occupants may share
 * PRBs when their symbols are disjoint: TS 38.214 5.1.4 rate-matches a
 * PDSCH around the resources of the slot rather than forbidding them,
 * and a PUSCH after a PUCCH's symbols is an ordinary placement. A map
 * that held a PRB for the whole slot said "taken" for symbols nothing
 * used.
 *
 * An allocation is a contiguous run of PRBs because that is what the
 * DCI can express: DCI 0_0/1_0 carry a frequency-domain assignment as a
 * RIV -- TS 38.214 5.1.2.2.2: "In downlink resource allocation of type
 * 1, the resource block assignment information indicates to a scheduled
 * UE a set of contiguously allocated non-interleaved or interleaved
 * virtual resource blocks within the active bandwidth part", and
 * 6.1.2.2.2 is its uplink twin -- which encodes a start PRB and a
 * LENGTH.
 *
 * Two operations: RESERVE places a channel whose PRBs configuration
 * already fixed (PRACH at msg1-FrequencyStart, a PUCCH resource at its
 * startingPRB, Msg3 at the RAR grant, SIB1 at sib1-rb-start) and fails
 * if any of them is taken on any of its symbols; ALLOC finds the lowest
 * free run for a channel whose position is the scheduler's to choose (a
 * data PDSCH or PUSCH). The forms without a symbol mask act on the whole
 * slot, which is what a caller that has not yet said which symbols it
 * uses must get.
 */
#ifndef GNB_PRBGRID_H
#define GNB_PRBGRID_H
#include <stdint.h>
#include "sched/gnb_slice.h"
#include "common/gnb_capacity.h"

/* Widest carrier of TS 38.101-1 Table 5.3.2-1 (273 RB) and TS 38.101-2
 * (264 RB); 275 is the RIV bound TS 38.214 5.1.2.2.2 uses for the
 * initial BWP and the bound gnb_radio_cfg validates against. */
#define GNB_PRB_GRID_MAX_PRB 275u
#define GNB_PRB_GRID_WORDS   ((GNB_PRB_GRID_MAX_PRB + 63u) / 64u)

/* Symbols of a slot with the normal cyclic prefix (TS 38.211 Table
 * 4.3.2-1: N_symb^slot = 14), and the mask that names all of them. */
#define GNB_PRB_GRID_SYMBOLS 14u
#define GNB_PRB_GRID_ALL_SYM 0x3fffu

struct gnb_prb_grid {
    uint16_t n_prb;      /* BWP size */
    uint8_t  used_ues;   /* allocations made this slot */
    uint16_t sym[GNB_PRB_GRID_MAX_PRB];               /* bit l = symbol l taken */
    uint16_t slice_used[GNB_PRB_GRID_SLICE_CAPACITY]; /* PRBs per configured RRM slice */
};

/* The mask of `n` consecutive symbols from `start`: what a TDRA row, a
 * PUCCH resource or an SRS resource occupies. Symbols past the slot are
 * not in it. */
static inline uint16_t gnb_sym_mask(uint8_t start, uint8_t n)
{
    if (start >= GNB_PRB_GRID_SYMBOLS || n == 0u) return 0u;
    uint32_t end = (uint32_t)start + n;
    if (end > GNB_PRB_GRID_SYMBOLS) end = GNB_PRB_GRID_SYMBOLS;
    return (uint16_t)((((1u << end) - 1u) >> start) << start);
}

/* Start a fresh slot. Clears EVERY field: the per-slice counters are as
 * much state as the map, and a reset that left them holding a
 * previous slot's values -- or, for a stack-allocated grid, whatever
 * was on the stack -- would refuse allocations for reasons that have
 * nothing to do with this slot. */
static inline void gnb_prb_grid_reset(struct gnb_prb_grid *g, uint16_t n_prb)
{
    for (unsigned i = 0; i < GNB_PRB_GRID_SLICE_CAPACITY; i++) g->slice_used[i] = 0;
    for (unsigned i = 0; i < GNB_PRB_GRID_MAX_PRB; i++) g->sym[i] = 0;
    g->n_prb = (n_prb > GNB_PRB_GRID_MAX_PRB) ? (uint16_t)GNB_PRB_GRID_MAX_PRB : n_prb;
    g->used_ues = 0;
}

/* Is any of the symbols in `mask` of this PRB taken? */
static inline int gnb_prb_grid_taken_sym(const struct gnb_prb_grid *g, uint16_t prb,
                                         uint16_t mask)
{
    return prb < g->n_prb && (g->sym[prb] & mask) != 0u;
}

/* Is the PRB taken on any symbol at all? */
static inline int gnb_prb_grid_taken(const struct gnb_prb_grid *g, uint16_t prb)
{
    return gnb_prb_grid_taken_sym(g, prb, GNB_PRB_GRID_ALL_SYM);
}

/* Is [start, start+n) entirely inside the BWP and free on every symbol
 * of `mask`? */
static inline int gnb_prb_grid_is_free_sym(const struct gnb_prb_grid *g,
                                           uint16_t start, uint16_t n, uint16_t mask)
{
    if (n == 0 || mask == 0u || (uint32_t)start + n > g->n_prb) return 0;
    for (uint16_t p = start; p < start + n; p++)
        if (gnb_prb_grid_taken_sym(g, p, mask)) return 0;
    return 1;
}

static inline int gnb_prb_grid_is_free(const struct gnb_prb_grid *g,
                                       uint16_t start, uint16_t n)
{
    return gnb_prb_grid_is_free_sym(g, start, n, GNB_PRB_GRID_ALL_SYM);
}

static inline void gnb_prb_grid_mark_sym(struct gnb_prb_grid *g, uint16_t start,
                                         uint16_t n, uint16_t mask)
{
    for (uint16_t p = start; p < start + n; p++)
        g->sym[p] |= mask;
}

static inline void gnb_prb_grid_mark(struct gnb_prb_grid *g, uint16_t start, uint16_t n)
{
    gnb_prb_grid_mark_sym(g, start, n, GNB_PRB_GRID_ALL_SYM);
}

/* The longest run of PRBs free on every symbol of `mask` inside
 * [lo, hi): what ONE contiguous allocation on those symbols can still
 * get from this slot. This is the "free PRBs" that link adaptation and
 * grant sizing must see -- the total count would promise room a RIV
 * cannot express once the slot is fragmented by reservations. */
static inline uint16_t gnb_prb_grid_free_in_sym(const struct gnb_prb_grid *g,
                                                uint16_t lo, uint16_t hi, uint16_t mask)
{
    uint16_t best = 0, run = 0;
    if (hi > g->n_prb) hi = g->n_prb;
    if (mask == 0u) return 0;
    for (uint16_t p = lo; p < hi; p++) {
        if (gnb_prb_grid_taken_sym(g, p, mask)) { run = 0; continue; }
        if (++run > best) best = run;
    }
    return best;
}

static inline uint16_t gnb_prb_grid_free_sym(const struct gnb_prb_grid *g, uint16_t mask)
{
    return gnb_prb_grid_free_in_sym(g, 0, g->n_prb, mask);
}

static inline uint16_t gnb_prb_grid_free_in(const struct gnb_prb_grid *g, uint16_t lo, uint16_t hi)
{
    return gnb_prb_grid_free_in_sym(g, lo, hi, GNB_PRB_GRID_ALL_SYM);
}

static inline uint16_t gnb_prb_grid_free(const struct gnb_prb_grid *g)
{
    return gnb_prb_grid_free_in_sym(g, 0, g->n_prb, GNB_PRB_GRID_ALL_SYM);
}

/* Reserve the PRBs a channel's configuration already fixed, on the
 * symbols it occupies. Returns `start`, or -1 if the range leaves the
 * BWP or any of it is taken on any of those symbols -- a -1 here is a
 * collision between two producers for the same slot, which is exactly
 * what the map exists to make visible. */
static inline int gnb_prb_grid_reserve_sym(struct gnb_prb_grid *g, uint16_t start,
                                           uint16_t n, uint16_t mask)
{
    if (!gnb_prb_grid_is_free_sym(g, start, n, mask)) return -1;
    gnb_prb_grid_mark_sym(g, start, n, mask);
    return (int)start;
}

static inline int gnb_prb_grid_reserve(struct gnb_prb_grid *g, uint16_t start, uint16_t n)
{
    return gnb_prb_grid_reserve_sym(g, start, n, GNB_PRB_GRID_ALL_SYM);
}

/* Allocate `n` contiguous PRBs on the symbols of `mask` at the lowest
 * run inside [lo, hi) that is free on all of them (first fit). Returns
 * the start PRB, or -1 if no run of that length is left. [lo, hi) is the
 * window a DCI can address: the whole BWP for DCI 0_1/1_1, CORESET#0's
 * window for a DCI 1_0 in a common search space (TS 38.214 5.1.2.2.2). */
static inline int gnb_prb_grid_alloc_in_sym(struct gnb_prb_grid *g, uint16_t lo, uint16_t hi,
                                            uint16_t n, uint16_t mask)
{
    if (n == 0 || mask == 0u || hi > g->n_prb || lo >= hi || n > hi - lo) return -1;
    uint16_t run = 0;
    for (uint16_t p = lo; p < hi; p++) {
        if (gnb_prb_grid_taken_sym(g, p, mask)) { run = 0; continue; }
        if (++run == n) {
            const uint16_t start = (uint16_t)(p + 1u - n);
            gnb_prb_grid_mark_sym(g, start, n, mask);
            g->used_ues++;
            return (int)start;
        }
    }
    return -1;
}

static inline int gnb_prb_grid_alloc_sym(struct gnb_prb_grid *g, uint16_t n, uint16_t mask)
{
    return gnb_prb_grid_alloc_in_sym(g, 0, g->n_prb, n, mask);
}

static inline int gnb_prb_grid_alloc(struct gnb_prb_grid *g, uint16_t n)
{
    return gnb_prb_grid_alloc_in_sym(g, 0, g->n_prb, n, GNB_PRB_GRID_ALL_SYM);
}

static inline int gnb_prb_grid_alloc_in(struct gnb_prb_grid *g, uint16_t lo, uint16_t hi,
                                        uint16_t n)
{
    return gnb_prb_grid_alloc_in_sym(g, lo, hi, n, GNB_PRB_GRID_ALL_SYM);
}

/* PRBs free on every symbol of `mask` inside [lo, hi), counted, not the
 * longest run: what the slot can still give away in total. */
static inline uint16_t gnb_prb_grid_free_total_in_sym(const struct gnb_prb_grid *g,
                                                      uint16_t lo, uint16_t hi, uint16_t mask)
{
    uint16_t n = 0;
    if (hi > g->n_prb) hi = g->n_prb;
    if (mask == 0u) return 0;
    for (uint16_t p = lo; p < hi; p++)
        if (!gnb_prb_grid_taken_sym(g, p, mask)) n++;
    return n;
}

/* The RRM slice policy of a slot for one direction (sched/gnb_slice.h):
 * the PRB counts per entry and the entries with a UE that has something
 * to send in the slot (bit i of `demand`). */
struct gnb_prb_slice_view {
    const struct gnb_slice_prb *prb;   /* per entry: max, min, dedicated */
    unsigned n;                        /* entries */
    uint32_t demand;                   /* bit i: entry i has demand in the slot */
};

/* May `slice` take `n` more PRBs on `mask` inside [lo, hi)? Its own
 * maximum first; then the floors of the other entries: their dedicated
 * PRBs always, their prioritized PRBs (min above dedicated) while they
 * have demand in the slot, less what they already hold, must stay free
 * after this allocation. GNB_SLICE_NONE (no entry) has no maximum and
 * respects every floor. */
static inline int gnb_prb_grid_slice_admits(const struct gnb_prb_grid *g, uint16_t lo, uint16_t hi,
                                            uint16_t n, uint8_t slice, const struct gnb_prb_slice_view *v,
                                            uint16_t mask)
{
    if (!v || v->n == 0u || !v->prb) return 1;
    if (slice < v->n && (uint32_t)g->slice_used[slice] + n > v->prb[slice].max) return 0;
    uint32_t floors = 0;
    for (unsigned i = 0; i < v->n && i < GNB_PRB_GRID_SLICE_CAPACITY; i++) {
        if (i == slice) continue;
        const uint16_t floor = (v->demand >> i) & 1u ? (v->prb[i].min > v->prb[i].dedicated ? v->prb[i].min : v->prb[i].dedicated)
                                                     : v->prb[i].dedicated;
        if (g->slice_used[i] < floor) floors += (uint32_t)(floor - g->slice_used[i]);
    }
    return (uint32_t)gnb_prb_grid_free_total_in_sym(g, lo, hi, mask) >= (uint32_t)n + floors;
}

/* The PRBs the policy still lets `slice` take on `mask` inside [lo, hi):
 * its maximum less what it holds, and the free PRBs less the floors of
 * the others (the count, not a run; the caller bounds by the run it
 * can address). 0xffff without a policy. */
static inline uint16_t gnb_prb_grid_slice_room(const struct gnb_prb_grid *g, uint16_t lo, uint16_t hi,
                                               uint8_t slice, const struct gnb_prb_slice_view *v, uint16_t mask)
{
    if (!v || v->n == 0u || !v->prb) return 0xffffu;
    uint32_t room = 0xffffu;
    if (slice < v->n) room = g->slice_used[slice] < v->prb[slice].max ? (uint32_t)(v->prb[slice].max - g->slice_used[slice]) : 0u;
    uint32_t floors = 0;
    for (unsigned i = 0; i < v->n && i < GNB_PRB_GRID_SLICE_CAPACITY; i++) {
        if (i == slice) continue;
        const uint16_t floor = (v->demand >> i) & 1u ? (v->prb[i].min > v->prb[i].dedicated ? v->prb[i].min : v->prb[i].dedicated)
                                                     : v->prb[i].dedicated;
        if (g->slice_used[i] < floor) floors += (uint32_t)(floor - g->slice_used[i]);
    }
    const uint32_t free_total = gnb_prb_grid_free_total_in_sym(g, lo, hi, mask);
    const uint32_t left = free_total > floors ? free_total - floors : 0u;
    return (uint16_t)(room < left ? room : left);
}

/* Charge PRBs a slice was given (an allocation or a reservation of the
 * PRBs a retransmission keeps). */
static inline void gnb_prb_grid_slice_charge(struct gnb_prb_grid *g, uint8_t slice, uint16_t n)
{
    if (slice < GNB_PRB_GRID_SLICE_CAPACITY) g->slice_used[slice] = (uint16_t)(g->slice_used[slice] + n);
}

/* Allocate `n` PRBs for `slice` on `mask` inside [lo, hi) when the
 * policy admits it (gnb_prb_grid_slice_admits), charging the slice. */
static inline int gnb_prb_grid_alloc_slice_in_sym(struct gnb_prb_grid *g, uint16_t lo, uint16_t hi, uint16_t n,
                                                  uint8_t slice, const struct gnb_prb_slice_view *v, uint16_t mask)
{
    if (!gnb_prb_grid_slice_admits(g, lo, hi, n, slice, v, mask)) return -1;
    const int start = gnb_prb_grid_alloc_in_sym(g, lo, hi, n, mask);
    if (start >= 0) gnb_prb_grid_slice_charge(g, slice, n);
    return start;
}

static inline int gnb_prb_grid_alloc_slice_sym(struct gnb_prb_grid *g, uint16_t n, uint8_t slice,
                                               const struct gnb_prb_slice_view *v, uint16_t mask)
{
    return gnb_prb_grid_alloc_slice_in_sym(g, 0, g->n_prb, n, slice, v, mask);
}

static inline int gnb_prb_grid_alloc_slice(struct gnb_prb_grid *g, uint16_t n, uint8_t slice,
                                           const struct gnb_prb_slice_view *v)
{
    return gnb_prb_grid_alloc_slice_in_sym(g, 0, g->n_prb, n, slice, v, GNB_PRB_GRID_ALL_SYM);
}

#endif /* GNB_PRBGRID_H */
