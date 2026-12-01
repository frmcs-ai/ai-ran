/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ring.h — batched SPSC ring of gnb_buf_t pointers.
 *
 * The SPSC byte-slot ring in ring.h is kept for the Go↔C control-
 * plane plumbing. This header is its data-plane cousin: instead of
 * raw bytes it carries buffer pointers, and it exposes a batched
 * burst API so the scheduler can dequeue 32 SDUs per call without
 * touching 32 cache lines' worth of atomic counters.
 *
 * Under GNB_USE_DPDK the backing store is rte_ring (NUMA-aware,
 * cache-line padded, burst API upstream). An explicitly selected heap
 * build uses a power-of-two slot array with C11 atomics. The build never
 * infers this backend from missing DPDK libraries.
 */
#ifndef GNB_COMMON_GNB_RING_H
#define GNB_COMMON_GNB_RING_H

#include <stdint.h>
#include "common/gnb_buf.h"

#ifdef __cplusplus
extern "C" {
#endif

typedef struct gnb_pktring gnb_pktring_t;

/* Create an SPSC buffer ring with `n_slots` capacity (power of two).
 * `numa_node` picks the backing socket on DPDK; ignored otherwise. */
gnb_pktring_t *gnb_pktring_create(const char *name, uint32_t n_slots, int numa_node);

/* Tear the ring down. Callers must drain it first — any buffers
 * left in the slots leak. */
void gnb_pktring_destroy(gnb_pktring_t *r);

/* Single-buffer enqueue. Returns 0 on success, -1 if full. */
int gnb_pktring_enqueue(gnb_pktring_t *r, gnb_buf_t *b);

/* Single-buffer dequeue. Returns NULL when empty. */
gnb_buf_t *gnb_pktring_dequeue(gnb_pktring_t *r);

/* Burst enqueue — returns the number of buffers accepted (<= n).
 * Caller owns any buffers beyond the returned count. */
uint32_t gnb_pktring_enqueue_burst(gnb_pktring_t *r, gnb_buf_t *const *bufs, uint32_t n);

/* Burst dequeue — returns up to `n` buffers into `out`. */
uint32_t gnb_pktring_dequeue_burst(gnb_pktring_t *r, gnb_buf_t **out, uint32_t n);

/* Count of buffers currently held; primarily for stats. */
uint32_t gnb_pktring_count(const gnb_pktring_t *r);

#ifdef __cplusplus
}
#endif

#endif /* GNB_COMMON_GNB_RING_H */
