/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_mempool_dpdk.c — DPDK-backed mempool.
 *
 * Compiled only under GNB_USE_DPDK. The rte_pktmbuf_pool carries
 * NUMA affinity, per-lcore cache, and the headroom we pre-reserve
 * so every alloc lands with GNB_MBUF_HEADROOM bytes reserved on the
 * front — MAC / RLC / PDCP can prepend their headers without a copy.
 */
#ifdef GNB_USE_DPDK

#include "common/gnb_mempool.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#include <rte_config.h>
#include <rte_errno.h>
#include <rte_lcore.h>
#include <rte_mbuf.h>
#include <rte_mempool.h>

#include <errno.h>
#include <stdlib.h>
#include <string.h>

/* The public handle is just a tag wrapping the rte pool — keeps the
 * caller's types stable across the heap / dpdk switch. */
struct gnb_mempool {
    struct rte_mempool *rte;
};

gnb_mempool_t *gnb_mempool_create(const char *name, uint32_t n_bufs, int numa_node) {
    struct rte_mempool *rp = rte_pktmbuf_pool_create(
        name,
        n_bufs,
        GNB_MBUF_CACHE_SIZE,
        0,                                     /* priv size */
        GNB_MBUF_HEADROOM + GNB_MBUF_DATAROOM, /* dataroom incl. headroom */
        numa_node);
    if (rp == NULL) {
        errno = rte_errno;
        return NULL;
    }
    gnb_mempool_t *p = (gnb_mempool_t *)calloc(1, sizeof(*p));
    if (p == NULL) { rte_mempool_free(rp); errno = ENOMEM; return NULL; }
    p->rte = rp;
    return p;
}

void gnb_mempool_destroy(gnb_mempool_t *p) {
    if (!p) return;
    rte_mempool_free(p->rte);
    free(p);
}

gnb_buf_t *gnb_mempool_alloc(gnb_mempool_t *p) {
    if (!p) return NULL;
    return rte_pktmbuf_alloc(p->rte);
}

uint32_t gnb_mempool_alloc_bulk(gnb_mempool_t *p, gnb_buf_t **bufs, uint32_t n) {
    if (!p || !bufs) return 0;
    int rc = rte_pktmbuf_alloc_bulk(p->rte, bufs, n);
    if (rc != 0) return 0;
    return n;
}

#else /* !GNB_USE_DPDK */

/* -Wpedantic forbids an empty translation unit; give it a token so
 * this file compiles cleanly whichever path is selected. */
typedef int gnb_mempool_dpdk_placeholder;

#endif /* GNB_USE_DPDK */
