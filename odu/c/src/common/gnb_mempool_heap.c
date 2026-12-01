/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_mempool_heap.c — lock-free-ish bounded free-list used by the
 * non-DPDK build. Semantics match rte_pktmbuf_pool_create:
 *
 *   - Pre-allocates `n_bufs` gnb_buf_t blocks at create time, so the
 *     hot path never hits malloc.
 *   - Alloc / free hit a mutex — not great for 100+ lcores, but the
 *     heap path is used only when both the build and resolved local
 *     configuration explicitly select memory_backend: heap.
 *     The DPDK path (gnb_mempool_dpdk.c) takes over when the flag
 *     is set.
 *   - Bulk allocator drains up to N entries per mutex acquisition
 *     so burst-mode callers don't pay lock overhead per buffer.
 */
#ifndef GNB_USE_DPDK

#include "common/gnb_buf.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"
#include "common/gnb_mempool.h"

#include <errno.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

/* Forward declarations from gnb_buf.c so we reach the heap alloc
 * helper without exposing it in the public header. */
extern gnb_buf_t *gnb_buf_alloc_heap(void);
extern void       gnb_buf_reset(gnb_buf_t *b);

/* Per-mempool state — a stack of free buffers protected by a mutex. */
struct gnb_mempool {
    char       name[32];
    pthread_mutex_t mu;
    uint32_t   capacity;
    uint32_t   free_count;   /* entries currently on the stack */
    gnb_buf_t **free_stack;  /* LIFO: last-freed returns first */
};

gnb_mempool_t *gnb_mempool_create(const char *name, uint32_t n_bufs, int numa_node) {
    (void)numa_node; /* heap path ignores NUMA */

    gnb_mempool_t *p = (gnb_mempool_t *)calloc(1, sizeof(*p));
    if (!p) return NULL;
    if (name != NULL) {
        size_t n = strlen(name);
        if (n >= sizeof(p->name)) n = sizeof(p->name) - 1;
        memcpy(p->name, name, n);
        p->name[n] = '\0';
    }
    if (pthread_mutex_init(&p->mu, NULL) != 0) {
        free(p); return NULL;
    }
    p->capacity = n_bufs;
    p->free_stack = (gnb_buf_t **)calloc(n_bufs, sizeof(gnb_buf_t *));
    if (!p->free_stack) { pthread_mutex_destroy(&p->mu); free(p); return NULL; }

    /* Pre-allocate the whole pool up front so Alloc never hits malloc. */
    for (uint32_t i = 0; i < n_bufs; i++) {
        gnb_buf_t *b = gnb_buf_alloc_heap();
        if (!b) {
            /* On partial failure unwind the rest and bail — the pool
             * would be undersized otherwise and the caller wouldn't
             * know. */
            for (uint32_t j = 0; j < i; j++) free(p->free_stack[j]);
            free(p->free_stack);
            pthread_mutex_destroy(&p->mu);
            free(p);
            errno = ENOMEM;
            return NULL;
        }
        b->pool = p;
        p->free_stack[i] = b;
    }
    p->free_count = n_bufs;
    return p;
}

void gnb_mempool_destroy(gnb_mempool_t *p) {
    if (!p) return;
    /* Caller is responsible for returning every buffer before dtor;
     * leak anything still outstanding to surface the bug. */
    pthread_mutex_lock(&p->mu);
    for (uint32_t i = 0; i < p->free_count; i++) {
        gnb_buf_t *b = p->free_stack[i];
        if (b) { b->pool = NULL; free(b); }
    }
    free(p->free_stack);
    pthread_mutex_unlock(&p->mu);
    pthread_mutex_destroy(&p->mu);
    free(p);
}

gnb_buf_t *gnb_mempool_alloc(gnb_mempool_t *p) {
    if (!p) return NULL;
    pthread_mutex_lock(&p->mu);
    gnb_buf_t *b = NULL;
    if (p->free_count > 0) {
        p->free_count--;
        b = p->free_stack[p->free_count];
    }
    pthread_mutex_unlock(&p->mu);
    if (b) gnb_buf_reset(b);
    return b;
}

uint32_t gnb_mempool_alloc_bulk(gnb_mempool_t *p, gnb_buf_t **bufs, uint32_t n) {
    if (!p || !bufs) return 0;
    pthread_mutex_lock(&p->mu);
    uint32_t give = (n <= p->free_count) ? n : p->free_count;
    for (uint32_t i = 0; i < give; i++) {
        p->free_count--;
        bufs[i] = p->free_stack[p->free_count];
    }
    pthread_mutex_unlock(&p->mu);
    for (uint32_t i = 0; i < give; i++) gnb_buf_reset(bufs[i]);
    return give;
}

/* Called from gnb_buf_free when the buffer carries a pool back-ref.
 * `pool` is a void* so gnb_buf.c doesn't need the mempool type. */
void gnb_mempool_heap_return_locked(void *pool, gnb_buf_t *b) {
    gnb_mempool_t *p = (gnb_mempool_t *)pool;
    pthread_mutex_lock(&p->mu);
    if (p->free_count < p->capacity) {
        p->free_stack[p->free_count++] = b;
    } else {
        /* A full pool on return is a double-free/corrupt-ownership bug.
         * Continuing by freeing the block would leave a stale pointer in
         * the pool and turn the next allocation into use-after-free. */
        GNB_ERROR("heap-pool-double-free",
                  "pool=%s capacity=%u: returned buffer exceeds configured ownership",
                  p->name, p->capacity);
        pthread_mutex_unlock(&p->mu);
        abort();
    }
    pthread_mutex_unlock(&p->mu);
}

#endif /* !GNB_USE_DPDK */
