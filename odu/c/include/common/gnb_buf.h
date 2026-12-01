/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_buf.h — zero-copy buffer primitive used across the L2 data
 * path (PDCP → RLC → MAC → nFAPI).
 *
 * Under -DGNB_USE_DPDK the type aliases to rte_mbuf and every
 * operation delegates to the DPDK mbuf API: prepend/append are
 * pointer moves, no memcpy. Refcounting + zero-copy clone come free.
 *
 * Without the flag the same header exposes the explicitly selected
 * heap backend with matching semantics. Build and runtime configuration
 * must both select that backend; absence of DPDK never selects it. It is
 * NOT zero-copy (prepend shifts the payload in a pre-allocated
 * block, append bumps the tail); the abstraction preserves the
 * API so migration to the DPDK path is a flag flip, not a rewrite.
 *
 * Invariant: call sites never touch the internals. Only the
 * inline accessors in this header.
 */
#ifndef GNB_COMMON_GNB_BUF_H
#define GNB_COMMON_GNB_BUF_H

#include <stddef.h>
#include <stdint.h>

#include "common/mempool_cfg.h"

#ifdef __cplusplus
extern "C" {
#endif

#ifdef GNB_USE_DPDK
/* ─── DPDK-backed path ────────────────────────────────────────── */
#include <rte_mbuf.h>

typedef struct rte_mbuf gnb_buf_t;

static inline uint8_t *gnb_buf_data(gnb_buf_t *b) {
    return rte_pktmbuf_mtod(b, uint8_t *);
}
static inline uint32_t gnb_buf_len(const gnb_buf_t *b) {
    return rte_pktmbuf_pkt_len(b);
}
static inline uint32_t gnb_buf_headroom(const gnb_buf_t *b) {
    return rte_pktmbuf_headroom(b);
}
static inline uint32_t gnb_buf_tailroom(const gnb_buf_t *b) {
    return rte_pktmbuf_tailroom(b);
}
/* prepend: grow the payload on the front by `n` bytes. Returns the
 * new data pointer or NULL if there isn't enough headroom. No
 * memcpy: rte_pktmbuf_prepend just decrements the data pointer. */
static inline uint8_t *gnb_buf_prepend(gnb_buf_t *b, uint32_t n) {
    return (uint8_t *)rte_pktmbuf_prepend(b, n);
}
/* append: same idea at the tail. */
static inline uint8_t *gnb_buf_append(gnb_buf_t *b, uint32_t n) {
    return (uint8_t *)rte_pktmbuf_append(b, n);
}
/* trim: shrink from the tail. */
static inline int gnb_buf_trim(gnb_buf_t *b, uint32_t n) {
    return rte_pktmbuf_trim(b, n);
}
/* adj: shrink from the front (drop the first n bytes). */
static inline uint8_t *gnb_buf_adj(gnb_buf_t *b, uint32_t n) {
    return (uint8_t *)rte_pktmbuf_adj(b, n);
}
/* refcount grow — clone / ref-incr without copying. */
static inline void gnb_buf_ref(gnb_buf_t *b) {
    rte_mbuf_refcnt_update(b, 1);
}
/* refcount drop — free when the count hits zero. */
static inline void gnb_buf_free(gnb_buf_t *b) {
    rte_pktmbuf_free(b);
}
#else
/* ─── Explicit heap backend ───────────────────────────────────── */

/* The heap backend holds one contiguous byte block sized to
 * GNB_MBUF_HEADROOM + GNB_MBUF_DATAROOM so prepend/append don't need
 * to realloc. head/tail move inside that block; semantics match
 * rte_mbuf closely enough that the L2 pipeline doesn't care which
 * path it compiled against.
 *
 * Layout:
 *
 *   [block  .... head .... data .... tail .... end]
 *         \         \          \
 *          \         \          \_ gnb_buf_tail(b)
 *           \         \_ gnb_buf_data(b)
 *            \_ headroom front
 *
 * Headroom = data - block, tailroom = end - tail.
 */
typedef struct gnb_buf_s {
    uint32_t head;      /* offset into `block` where payload starts */
    uint32_t tail;      /* offset one past the payload's last byte */
    uint32_t capacity;  /* total block size (== HEAD + DATA room) */
    uint32_t refcnt;    /* ref-incr/dec; free at 0 */
    void    *pool;      /* back-ref to owning mempool (nullable) */
    uint8_t  block[];   /* flexible array member */
} gnb_buf_t;

static inline uint8_t *gnb_buf_data(gnb_buf_t *b) {
    return b->block + b->head;
}
static inline uint32_t gnb_buf_len(const gnb_buf_t *b) {
    return b->tail - b->head;
}
static inline uint32_t gnb_buf_headroom(const gnb_buf_t *b) {
    return b->head;
}
static inline uint32_t gnb_buf_tailroom(const gnb_buf_t *b) {
    return b->capacity - b->tail;
}
static inline uint8_t *gnb_buf_prepend(gnb_buf_t *b, uint32_t n) {
    if (n > b->head) return NULL;
    b->head -= n;
    return b->block + b->head;
}
static inline uint8_t *gnb_buf_append(gnb_buf_t *b, uint32_t n) {
    if (n > b->capacity - b->tail) return NULL;
    uint8_t *ret = b->block + b->tail;
    b->tail += n;
    return ret;
}
static inline int gnb_buf_trim(gnb_buf_t *b, uint32_t n) {
    if (n > gnb_buf_len(b)) return -1;
    b->tail -= n;
    return 0;
}
static inline uint8_t *gnb_buf_adj(gnb_buf_t *b, uint32_t n) {
    if (n > gnb_buf_len(b)) return NULL;
    b->head += n;
    return b->block + b->head;
}
static inline void gnb_buf_ref(gnb_buf_t *b) { b->refcnt++; }

/* gnb_buf_free is declared in gnb_buf.c so the heap backend can consult
 * the owning mempool (if any) and return the block to it instead of
 * free()-ing — matches DPDK's mempool-return semantics. */
void gnb_buf_free(gnb_buf_t *b);

#endif /* GNB_USE_DPDK */

#ifdef __cplusplus
}
#endif

#endif /* GNB_COMMON_GNB_BUF_H */
