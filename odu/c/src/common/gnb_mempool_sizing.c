/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 */
#include "common/gnb_mempool_sizing.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"
#include "common/mempool_cfg.h"
#include "common/gnb_buf.h"

#include <stddef.h>

struct gnb_mempool_breakdown
gnb_mempool_dimension(const struct gnb_cell_sizing *c) {
    struct gnb_mempool_breakdown b = {0};
    if (c == NULL) return b;

    /* Every multiplier below is an explicit engineering build capacity. */

    /* RLC in-flight: per-DRB retx/reorder capacity. */
    b.rlc_inflight = c->drb_budget * GNB_RLC_INFLIGHT_PER_DRB;

    /* PDCP reorder: per-DRB UL reorder queue. */
    b.pdcp_reorder = c->drb_budget * GNB_PDCP_REORDER_PER_DRB;

    /* Scheduler inter-stage rings (DL + UL). */
    b.sched_rings = GNB_SCHED_RING_DEPTH * 2U;

    /* nFAPI P7 data rings (DL + UL). */
    b.nfapi_rings = GNB_NFAPI_RING_DEPTH * 2U;

    uint32_t subtotal = b.rlc_inflight + b.pdcp_reorder
                      + b.sched_rings + b.nfapi_rings;
    b.margin = (subtotal * GNB_MEMPOOL_MARGIN_PCT) / 100U;
    b.total  = subtotal + b.margin;
    return b;
}

uint64_t gnb_mempool_byte_budget(uint32_t n_mbufs) {
    const uint32_t overhead = (uint32_t)sizeof(struct gnb_buf_s);
    uint64_t per = (uint64_t)GNB_MBUF_HEADROOM
                 + (uint64_t)GNB_MBUF_DATAROOM
                 + overhead;
    return (uint64_t)n_mbufs * per;
}
