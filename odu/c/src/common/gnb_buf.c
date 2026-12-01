/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_buf.c — implementation of the explicitly selected heap buffer.
 * Under GNB_USE_DPDK the inline functions in gnb_buf.h dispatch
 * directly to rte_mbuf APIs and this file compiles to nothing.
 */
#include "common/gnb_buf.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#ifndef GNB_USE_DPDK

#include <stdlib.h>
#include <string.h>

/* Forward-declared so we can call back into the mempool on free
 * without including the mempool header (avoids a circular include).
 * The real signature is in gnb_mempool_heap.c. */
void gnb_mempool_heap_return_locked(void *pool, gnb_buf_t *b);

void gnb_buf_free(gnb_buf_t *b) {
    if (b == NULL) return;
    if (b->refcnt > 1) {
        b->refcnt--;
        return;
    }
    /* Pool-allocated buffers are returned to the free-list; heap
     * allocations go back to the system allocator. */
    if (b->pool != NULL) {
        gnb_mempool_heap_return_locked(b->pool, b);
        return;
    }
    free(b);
}

/* Internal helper: allocate a fresh heap-backed buffer of the
 * configured size. Called from the mempool when the free-list is
 * exhausted and on the allocator path when no pool is supplied. */
gnb_buf_t *gnb_buf_alloc_heap(void) {
    size_t cap = GNB_MBUF_HEADROOM + GNB_MBUF_DATAROOM;
    gnb_buf_t *b = (gnb_buf_t *)malloc(sizeof(gnb_buf_t) + cap);
    if (b == NULL) return NULL;
    memset(b, 0, sizeof(*b));
    b->capacity = (uint32_t)cap;
    b->head = GNB_MBUF_HEADROOM;
    b->tail = GNB_MBUF_HEADROOM;
    b->refcnt = 1;
    return b;
}

/* Reset a reused buffer back to "freshly-allocated" state. */
void gnb_buf_reset(gnb_buf_t *b) {
    b->head = GNB_MBUF_HEADROOM;
    b->tail = GNB_MBUF_HEADROOM;
    b->refcnt = 1;
}

#endif /* !GNB_USE_DPDK */
