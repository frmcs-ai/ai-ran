/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_mempool.h — buffer pool front-end.
 *
 * Under GNB_USE_DPDK: thin wrapper around rte_pktmbuf_pool_create +
 * rte_pktmbuf_alloc. The pool lives on a NUMA-local huge-page and
 * allocs come from a per-lcore cache (lock-free fast path).
 *
 * Without the flag: a bounded free-list of heap-backed gnb_buf_t
 * blocks. Same bulk API, same headroom semantics — callers don't
 * branch on the backing store.
 *
 * Capacity sizing matches /c/include/common/mempool_cfg.h:
 *
 *   per-buf data   = GNB_MBUF_DATAROOM bytes
 *   per-buf head   = GNB_MBUF_HEADROOM bytes
 *   per-core cache = GNB_MBUF_CACHE_SIZE entries
 *
 * Boot-order:
 *   1. gnb_eal_init (DPDK path only)          — from up_init.c
 *   2. gnb_mempool_create("l2", N_MBUFS)      — one pool per NUMA
 *   3. gnb_mempool_alloc / _alloc_bulk        — hot path, lock-free
 */
#ifndef GNB_COMMON_GNB_MEMPOOL_H
#define GNB_COMMON_GNB_MEMPOOL_H

#include <stdint.h>
#include "common/gnb_buf.h"

#ifdef __cplusplus
extern "C" {
#endif

/* Opaque pool handle; implementation differs per backend. */
typedef struct gnb_mempool gnb_mempool_t;

/* Create a pool sized for `n_bufs` simultaneous allocations. On the
 * DPDK path `numa_node` picks the NUMA domain for the backing huge-
 * pages; pass -1 / SOCKET_ID_ANY in that case to accept any socket.
 * Returns NULL on failure (check errno). */
gnb_mempool_t *gnb_mempool_create(const char *name,
                                  uint32_t n_bufs,
                                  int numa_node);

/* Tear the pool down. Every outstanding allocation must have been
 * freed; on DPDK this is asserted by rte_mempool_free. */
void gnb_mempool_destroy(gnb_mempool_t *p);

/* Single-buf alloc. Returns a buffer with the full GNB_MBUF_HEADROOM
 * reserved on the front and zero payload length. */
gnb_buf_t *gnb_mempool_alloc(gnb_mempool_t *p);

/* Bulk alloc — the batched API the scheduler / HARQ paths use.
 * `bufs[]` is an output array; returns the number actually
 * allocated (<= n). Zero return = pool exhausted, no partial fill. */
uint32_t gnb_mempool_alloc_bulk(gnb_mempool_t *p, gnb_buf_t **bufs, uint32_t n);

/* Return one buffer. Same as gnb_buf_free but kept here so callers
 * can release without including gnb_buf.h on the fast path. */
static inline void gnb_mempool_free(gnb_buf_t *b) { gnb_buf_free(b); }

#ifdef __cplusplus
}
#endif

#endif /* GNB_COMMON_GNB_MEMPOOL_H */
