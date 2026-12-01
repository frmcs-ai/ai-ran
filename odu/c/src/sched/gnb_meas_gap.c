/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_meas_gap.c - a UE's FR1 measurement gaps (gnb_meas_gap.h).
 */
#include "sched/gnb_meas_gap.h"
#include "sched/gnb_slotmap.h"
#include "gnb_meas_gap_values.gen.h"

#include <errno.h>
#include <string.h>

#define TC_MS 1966080ull       /* 1 ms in Tc (TS 38.211 4.1, 5.3.1) */
#define TC_Q  (TC_MS / 4ull)

int gnb_meas_gap_set(struct gnb_meas_gap *g, int enable, uint8_t offset, uint8_t mgl, uint8_t mgrp, uint8_t mgta,
                     uint64_t from_abs)
{
    if (!g) return -EINVAL;
    if (!enable) { memset(g, 0, sizeof(*g)); return 0; }
    if (mgl >= GNB_GAP_MGL_COUNT || mgrp >= GNB_GAP_MGRP_COUNT || mgta >= GNB_GAP_MGTA_COUNT) return -EINVAL;
    /* "the gap offset of the gap pattern with MGRP indicated in the field
     * mgrp. The value range should be from 0 to mgrp-1" (TS 38.331). */
    if (offset > GNB_GAP_OFFSET_MAX || (unsigned)offset * 4u >= gnb_gap_mgrp_q[mgrp]) return -EINVAL;
    g->on = 1u; g->offset = offset;
    g->mgrp_q = gnb_gap_mgrp_q[mgrp]; g->mgl_q = gnb_gap_mgl_q[mgl]; g->mgta_q = gnb_gap_mgta_q[mgta];
    g->from_abs = from_abs;
    return 0;
}

int gnb_meas_gap_overlaps(const struct gnb_meas_gap *g, uint8_t mu, uint64_t abs, unsigned first, unsigned end)
{
    if (!g || !g->on || abs < g->from_abs || end <= first) return 0;
    const uint64_t t0 = (uint64_t)gnb_sym_start_tc(abs + first / 14u, first % 14u, mu);
    const uint64_t t1 = (uint64_t)gnb_sym_start_tc(abs + end / 14u, end % 14u, mu);
    const uint64_t from = (uint64_t)gnb_sym_start_tc(g->from_abs, 0u, mu);
    /* SFN mod T = FLOOR(gapOffset/10) and subframe = gapOffset mod 10 with
     * T = MGRP/10: the subframes n = SFN x 10 + subframe with n mod MGRP =
     * gapOffset (MGRP a multiple of 10 dividing 10240, so across the SFN wrap
     * too). The gap runs [n - mgta, n - mgta + mgl). */
    const uint64_t mgrp = g->mgrp_q / 4u;
    const uint64_t last = (t1 + (uint64_t)g->mgta_q * TC_Q) / TC_MS;     /* the latest gap subframe that can reach t1 */
    if (last < g->offset) return 0;
    uint64_t n = last - ((last - g->offset) % mgrp);
    for (int k = 0; k < 2; k++, n -= mgrp) {
        if (n * TC_MS < (uint64_t)g->mgta_q * TC_Q) break;              /* before slot 0 */
        const uint64_t start = n * TC_MS - (uint64_t)g->mgta_q * TC_Q, stop = start + (uint64_t)g->mgl_q * TC_Q;
        if (start >= from && start < t1 && t0 < stop) return 1;
        if (n < mgrp) break;
    }
    return 0;
}
