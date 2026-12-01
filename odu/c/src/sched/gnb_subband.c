/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_subband.c - see gnb_subband.h.
 */
#include "sched/gnb_subband.h"

#include <stddef.h>

#define SIZE_ROWS (sizeof(gnb_subband_sizes) / sizeof(gnb_subband_sizes[0]))
#define OFFSETS   (sizeof(gnb_subband_cqi_offset) / sizeof(gnb_subband_cqi_offset[0]))
/* The CQI index is four bits wide (TS 38.212 Table 6.3.1.1.2-3: the CQI
 * of CSI part 1), so index 15 is the largest a report can carry. */
#define CQI_MAX 15u

static const struct gnb_subband_size_row *row_of(uint16_t bwp_prbs)
{
    for (unsigned i = 0; i < SIZE_ROWS; i++)
        if (bwp_prbs >= gnb_subband_sizes[i].first && bwp_prbs <= gnb_subband_sizes[i].last)
            return &gnb_subband_sizes[i];
    return NULL;
}

int gnb_subband_size_ok(uint16_t bwp_prbs, uint16_t size)
{
    const struct gnb_subband_size_row *r = row_of(bwp_prbs);
    return r && (size == r->small || size == r->large);
}

unsigned gnb_subband_count(uint16_t bwp_start, uint16_t bwp_prbs, uint16_t size)
{
    if (size == 0u || !gnb_subband_size_ok(bwp_prbs, size)) return 0u;
    return (unsigned)(((unsigned)bwp_start % size + bwp_prbs + size - 1u) / size);
}

uint8_t gnb_subband_cqi(uint8_t wideband_cqi, uint8_t diff)
{
    if (diff >= OFFSETS) return wideband_cqi;
    const int v = (int)wideband_cqi + gnb_subband_cqi_offset[diff];
    if (v < 0) return 0u;
    return v > (int)CQI_MAX ? (uint8_t)CQI_MAX : (uint8_t)v;
}

/* Whether any PRB of grid group `s` (common resource blocks s x size ..)
 * inside [lo, hi) is free on `mask`. */
static int sb_has_free(const struct gnb_prb_grid *g, uint16_t lo, uint16_t hi,
                       uint16_t mask, unsigned s, uint16_t size)
{
    uint16_t first = (uint16_t)(s * size), last = (uint16_t)(first + size);
    if (first < lo) first = lo;
    if (last > hi) last = hi;
    for (uint16_t p = first; p < last; p++)
        if (!gnb_prb_grid_taken_sym(g, p, mask)) return 1;
    return 0;
}

void gnb_subband_window(const struct gnb_prb_grid *g, uint16_t mask,
                        const uint8_t *sb_cqi, unsigned n_sb, uint16_t size, uint16_t bwp_start,
                        uint16_t *lo, uint16_t *hi)
{
    if (!g || !sb_cqi || !lo || !hi || n_sb == 0u || size == 0u || mask == 0u) return;
    uint16_t l = *lo, h = *hi > g->n_prb ? g->n_prb : *hi;
    if (l >= h) return;
    /* Grid groups: sub-band k is group sb0 + k. */
    const unsigned sb0 = (unsigned)(bwp_start / size);
    unsigned first_sb = (unsigned)(l / size);
    const unsigned last_sb = (unsigned)((h - 1u) / size);
    if (first_sb < sb0) first_sb = sb0;
    if (last_sb < first_sb) return;
    /* The best CQI still on offer: sub-bands with nothing free cannot
     * hold the block, so they do not set the bar. */
    int best = -1;
    for (unsigned s = first_sb; s <= last_sb && s - sb0 < n_sb; s++)
        if (sb_has_free(g, l, h, mask, s, size) && (int)sb_cqi[s - sb0] > best) best = (int)sb_cqi[s - sb0];
    if (best < 0) return;
    /* The longest run of sub-bands holding it, the first among equals. */
    unsigned run_start = 0u, run_len = 0u, best_start = 0u, best_len = 0u;
    for (unsigned s = first_sb; s <= last_sb && s - sb0 < n_sb; s++) {
        if ((int)sb_cqi[s - sb0] == best && sb_has_free(g, l, h, mask, s, size)) {
            if (run_len == 0u) run_start = s;
            run_len++;
            if (run_len > best_len) { best_len = run_len; best_start = run_start; }
        } else {
            run_len = 0u;
        }
    }
    if (best_len == 0u) return;
    const uint16_t wl = (uint16_t)(best_start * size);
    const uint16_t wh = (uint16_t)((best_start + best_len) * size);
    if (wl > l) *lo = wl;
    if (wh < h) *hi = wh;
}
