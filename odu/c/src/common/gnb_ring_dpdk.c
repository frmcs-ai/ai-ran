/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ring_dpdk.c — DPDK-backed gnb_pktring.
 *
 * rte_ring exposes sp_sc enqueue/dequeue + bulk/burst variants so we
 * map the gnb_pktring API over it directly.
 */
#ifdef GNB_USE_DPDK

#include "common/gnb_ring.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#include <rte_errno.h>
#include <rte_ring.h>

#include <errno.h>
#include <stdlib.h>

struct gnb_pktring {
    struct rte_ring *rte;
};

gnb_pktring_t *gnb_pktring_create(const char *name, uint32_t n_slots, int numa_node) {
    struct rte_ring *rr = rte_ring_create(
        name, n_slots, numa_node,
        RING_F_SP_ENQ | RING_F_SC_DEQ);
    if (rr == NULL) { errno = rte_errno; return NULL; }
    gnb_pktring_t *r = (gnb_pktring_t *)calloc(1, sizeof(*r));
    if (r == NULL) { rte_ring_free(rr); errno = ENOMEM; return NULL; }
    r->rte = rr;
    return r;
}

void gnb_pktring_destroy(gnb_pktring_t *r) {
    if (!r) return;
    rte_ring_free(r->rte);
    free(r);
}

int gnb_pktring_enqueue(gnb_pktring_t *r, gnb_buf_t *b) {
    return rte_ring_sp_enqueue(r->rte, b);
}

gnb_buf_t *gnb_pktring_dequeue(gnb_pktring_t *r) {
    void *p = NULL;
    if (rte_ring_sc_dequeue(r->rte, &p) != 0) return NULL;
    return (gnb_buf_t *)p;
}

uint32_t gnb_pktring_enqueue_burst(gnb_pktring_t *r, gnb_buf_t *const *bufs, uint32_t n) {
    return rte_ring_sp_enqueue_burst(r->rte, (void *const *)bufs, n, NULL);
}

uint32_t gnb_pktring_dequeue_burst(gnb_pktring_t *r, gnb_buf_t **out, uint32_t n) {
    return rte_ring_sc_dequeue_burst(r->rte, (void **)out, n, NULL);
}

uint32_t gnb_pktring_count(const gnb_pktring_t *r) {
    return rte_ring_count(r->rte);
}

#else /* !GNB_USE_DPDK */

/* Placeholder so -Wpedantic accepts the empty non-DPDK compile. */
typedef int gnb_pktring_dpdk_placeholder;

#endif /* GNB_USE_DPDK */
