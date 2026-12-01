/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_mempool_sizing.h - compute a pool from explicit engineering build
 * capacities. None of these queue depths or margins is assigned by 3GPP.
 */
#ifndef GNB_COMMON_GNB_MEMPOOL_SIZING_H
#define GNB_COMMON_GNB_MEMPOOL_SIZING_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#if !defined(GNB_HARQ_DEPTH) || !defined(GNB_RLC_INFLIGHT_PER_DRB) || \
    !defined(GNB_PDCP_REORDER_PER_DRB) || !defined(GNB_SCHED_RING_DEPTH) || \
    !defined(GNB_NFAPI_RING_DEPTH) || !defined(GNB_MEMPOOL_MARGIN_PCT)
#error "all O-DU mempool engineering capacities must be supplied by the build system"
#endif

/* Per-cell dimensioning input. Loaded from the ctx.GNBContext /
 * cell.CellContext — zero fields yield zero sub-totals so the
 * caller can build ceilings for one stage at a time. */
struct gnb_cell_sizing {
    uint32_t max_ues;       /* cell admission cap; informational here: the
                             * scheduler keeps its HARQ images in the UE
                             * context, not in the pool */
    uint32_t drb_budget;    /* total DRBs the cell allows */
    uint32_t prb_ceiling;   /* informational, not used in formula yet */
};

/* Per-stage buffer holding counts — returned alongside the total
 * so logs + tests can cross-check the formula. */
struct gnb_mempool_breakdown {
    uint32_t rlc_inflight;  /* RLC retx / reorder */
    uint32_t pdcp_reorder;  /* PDCP UL reorder queue */
    uint32_t sched_rings;   /* inter-stage scheduler rings */
    uint32_t nfapi_rings;   /* nFAPI P7 data rings */
    uint32_t margin;        /* safety margin */
    uint32_t total;         /* sum — pass this to gnb_mempool_create */
};

/* Compute the formula. Deterministic + pure — same input yields
 * same result, suitable for test assertions. */
struct gnb_mempool_breakdown gnb_mempool_dimension(const struct gnb_cell_sizing *c);

/* Rough byte budget for an allocated pool, so operators can
 * cross-check the hugepage reservation:
 *
 *     bytes_per_mbuf = configured HEADROOM + configured DATAROOM
 *                      + sizeof(struct gnb_buf_s)
 *     total_bytes    = n_mbufs × bytes_per_mbuf
 */
uint64_t gnb_mempool_byte_budget(uint32_t n_mbufs);

#ifdef __cplusplus
}
#endif

#endif /* GNB_COMMON_GNB_MEMPOOL_SIZING_H */
