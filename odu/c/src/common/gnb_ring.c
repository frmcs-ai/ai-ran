/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ring.c — explicitly selected heap-backend SPSC buffer ring.
 *
 * Active without GNB_USE_DPDK. The DPDK variant lives in
 * gnb_ring_dpdk.c and gates on the same flag; both implement the
 * gnb_pktring_* API so callers never see #ifdefs at use sites.
 */
#ifndef GNB_USE_DPDK

#include "common/gnb_ring.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

struct gnb_pktring {
    uint32_t size;
    uint32_t mask;
    _Atomic uint32_t head;
    _Atomic uint32_t tail;
    gnb_buf_t **slots;
};

static int is_pow2(uint32_t x) { return x && !(x & (x - 1)); }

gnb_pktring_t *gnb_pktring_create(const char *name, uint32_t n_slots, int numa_node) {
    (void)name; (void)numa_node;
    if (!is_pow2(n_slots)) return NULL;
    gnb_pktring_t *r = (gnb_pktring_t *)calloc(1, sizeof(*r));
    if (!r) return NULL;
    r->size = n_slots;
    r->mask = n_slots - 1;
    r->slots = (gnb_buf_t **)calloc(n_slots, sizeof(gnb_buf_t *));
    if (!r->slots) { free(r); return NULL; }
    atomic_store_explicit(&r->head, 0, memory_order_relaxed);
    atomic_store_explicit(&r->tail, 0, memory_order_relaxed);
    return r;
}

void gnb_pktring_destroy(gnb_pktring_t *r) {
    if (!r) return;
    free(r->slots);
    free(r);
}

int gnb_pktring_enqueue(gnb_pktring_t *r, gnb_buf_t *b) {
    uint32_t h = atomic_load_explicit(&r->head, memory_order_relaxed);
    uint32_t t = atomic_load_explicit(&r->tail, memory_order_acquire);
    if ((h - t) >= r->size) return -1;
    r->slots[h & r->mask] = b;
    atomic_store_explicit(&r->head, h + 1, memory_order_release);
    return 0;
}

gnb_buf_t *gnb_pktring_dequeue(gnb_pktring_t *r) {
    uint32_t t = atomic_load_explicit(&r->tail, memory_order_relaxed);
    uint32_t h = atomic_load_explicit(&r->head, memory_order_acquire);
    if (t == h) return NULL;
    gnb_buf_t *b = r->slots[t & r->mask];
    atomic_store_explicit(&r->tail, t + 1, memory_order_release);
    return b;
}

uint32_t gnb_pktring_enqueue_burst(gnb_pktring_t *r, gnb_buf_t *const *bufs, uint32_t n) {
    uint32_t h = atomic_load_explicit(&r->head, memory_order_relaxed);
    uint32_t t = atomic_load_explicit(&r->tail, memory_order_acquire);
    uint32_t free_slots = r->size - (h - t);
    uint32_t take = (n <= free_slots) ? n : free_slots;
    for (uint32_t i = 0; i < take; i++) {
        r->slots[(h + i) & r->mask] = bufs[i];
    }
    atomic_store_explicit(&r->head, h + take, memory_order_release);
    return take;
}

uint32_t gnb_pktring_dequeue_burst(gnb_pktring_t *r, gnb_buf_t **out, uint32_t n) {
    uint32_t t = atomic_load_explicit(&r->tail, memory_order_relaxed);
    uint32_t h = atomic_load_explicit(&r->head, memory_order_acquire);
    uint32_t avail = h - t;
    uint32_t take = (n <= avail) ? n : avail;
    for (uint32_t i = 0; i < take; i++) {
        out[i] = r->slots[(t + i) & r->mask];
    }
    atomic_store_explicit(&r->tail, t + take, memory_order_release);
    return take;
}

uint32_t gnb_pktring_count(const gnb_pktring_t *r) {
    uint32_t h = atomic_load_explicit(&r->head, memory_order_acquire);
    uint32_t t = atomic_load_explicit(&r->tail, memory_order_acquire);
    return h - t;
}

#endif /* !GNB_USE_DPDK */
