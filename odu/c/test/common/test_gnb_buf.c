/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_gnb_buf.c — sanity harness for the data-path primitives.
 *
 * Exercises the heap-backed fallback end-to-end:
 *   - mempool create / bulk alloc / free
 *   - buffer headroom + append + prepend semantics (no memcpy on the
 *     DPDK path; this test verifies the contract holds on heap too)
 *   - pktring SPSC enqueue/dequeue + burst variants
 *
 * Built by `make test` — no external harness, each assertion
 * prints PASS / FAIL and the program exits non-zero on any failure.
 */
#include "common/gnb_buf.h"
#include "common/gnb_mempool.h"
#include "common/gnb_mempool_sizing.h"
#include "common/gnb_ring.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static void test_buf_headroom(void) {
    gnb_mempool_t *p = gnb_mempool_create("test-buf", 16, -1);
    CHECK(p != NULL);

    gnb_buf_t *b = gnb_mempool_alloc(p);
    CHECK(b != NULL);
    CHECK(gnb_buf_len(b) == 0);
    CHECK(gnb_buf_headroom(b) == GNB_MBUF_HEADROOM);

    /* Append 40 bytes of payload. */
    uint8_t *tail = gnb_buf_append(b, 40);
    CHECK(tail != NULL);
    memset(tail, 0xAA, 40);
    CHECK(gnb_buf_len(b) == 40);

    /* Prepend 8 bytes of header — real use case: RLC header ahead of
     * a PDCP PDU. Must be zero-copy (no memcpy of the payload). */
    uint8_t *hdr = gnb_buf_prepend(b, 8);
    CHECK(hdr != NULL);
    memset(hdr, 0x55, 8);
    CHECK(gnb_buf_len(b) == 48);
    CHECK(gnb_buf_headroom(b) == GNB_MBUF_HEADROOM - 8);

    /* Payload 8..48 should still read 0xAA — prepend must not
     * clobber the body. */
    uint8_t *data = gnb_buf_data(b);
    for (int i = 8; i < 48; i++) CHECK(data[i] == 0xAA);
    for (int i = 0; i < 8;  i++) CHECK(data[i] == 0x55);

    gnb_buf_free(b);
    gnb_mempool_destroy(p);
    printf("PASS test_buf_headroom\n");
}

static void test_mempool_bulk(void) {
    gnb_mempool_t *p = gnb_mempool_create("test-bulk", 8, -1);
    CHECK(p != NULL);

    gnb_buf_t *bufs[8];
    uint32_t n = gnb_mempool_alloc_bulk(p, bufs, 8);
    CHECK(n == 8);
    /* Pool is now drained — further bulk alloc returns 0. */
    gnb_buf_t *extra[4];
    CHECK(gnb_mempool_alloc_bulk(p, extra, 4) == 0);

    for (int i = 0; i < 8; i++) gnb_buf_free(bufs[i]);
    /* Post-free the pool is full again. */
    CHECK(gnb_mempool_alloc_bulk(p, bufs, 8) == 8);
    for (int i = 0; i < 8; i++) gnb_buf_free(bufs[i]);
    gnb_mempool_destroy(p);
    printf("PASS test_mempool_bulk\n");
}

static void test_pktring_burst(void) {
    gnb_mempool_t *p = gnb_mempool_create("test-ring", 32, -1);
    gnb_pktring_t *r = gnb_pktring_create("test-ring", 16, -1);
    CHECK(p && r);

    gnb_buf_t *bufs[8];
    CHECK(gnb_mempool_alloc_bulk(p, bufs, 8) == 8);

    uint32_t enq = gnb_pktring_enqueue_burst(r, bufs, 8);
    CHECK(enq == 8);
    CHECK(gnb_pktring_count(r) == 8);

    gnb_buf_t *out[16];
    uint32_t deq = gnb_pktring_dequeue_burst(r, out, 16);
    CHECK(deq == 8);
    CHECK(gnb_pktring_count(r) == 0);
    for (uint32_t i = 0; i < deq; i++) {
        CHECK(out[i] == bufs[i]); /* FIFO order preserved */
        gnb_buf_free(out[i]);
    }

    gnb_pktring_destroy(r);
    gnb_mempool_destroy(p);
    printf("PASS test_pktring_burst\n");
}

static void test_refcount(void) {
    gnb_mempool_t *p = gnb_mempool_create("test-ref", 4, -1);
    gnb_buf_t *b = gnb_mempool_alloc(p);
    CHECK(b != NULL);
    gnb_buf_ref(b);        /* now refcnt==2 */
    gnb_buf_free(b);       /* refcnt==1, buffer alive */
    /* Re-alloc — if the free had actually released, we'd get the
     * same block back; instead the pool still has one fewer. */
    gnb_buf_t *other = gnb_mempool_alloc(p);
    CHECK(other != b);
    gnb_buf_free(other);
    gnb_buf_free(b);       /* real release */
    gnb_mempool_destroy(p);
    printf("PASS test_refcount\n");
}

static void test_mempool_sizing(void) {
    /* Same worked example as in the header comment — if this drifts,
     * the doc + formula disagree and operators get confused. */
    struct gnb_cell_sizing s = {
        .max_ues = 32, .drb_budget = 64, .prb_ceiling = 273
    };
    struct gnb_mempool_breakdown b = gnb_mempool_dimension(&s);
    CHECK(b.rlc_inflight  == 64u * 64u);             /* 4096 */
    CHECK(b.pdcp_reorder  == 64u * 64u);             /* 4096 */
    CHECK(b.sched_rings   == 2048u * 2u);            /* 4096 */
    CHECK(b.nfapi_rings   == 4096u * 2u);            /* 8192 */
    /* Subtotal = 20480; margin = 2048 (10 %). */
    CHECK(b.margin == 2048u);
    CHECK(b.total  == 22528u);

    /* Byte budget sanity — ~360 MB at 16 KB mbufs. */
    uint64_t bytes = gnb_mempool_byte_budget(b.total);
    CHECK(bytes > 300ull * 1024ull * 1024ull);
    CHECK(bytes < 512ull * 1024ull * 1024ull);

    /* Zero-input edge case — all stages collapse to the ring-only
     * contribution plus the margin. */
    struct gnb_cell_sizing zero = {0};
    struct gnb_mempool_breakdown zb = gnb_mempool_dimension(&zero);
    CHECK(zb.rlc_inflight == 0);
    CHECK(zb.pdcp_reorder == 0);
    CHECK(zb.sched_rings == GNB_SCHED_RING_DEPTH * 2);
    CHECK(zb.total > 0);

    printf("PASS test_mempool_sizing (total=%u per cell, %lu bytes)\n",
           b.total, (unsigned long)bytes);
}

int main(void) {
    test_buf_headroom();
    test_mempool_bulk();
    test_pktring_burst();
    test_refcount();
    test_mempool_sizing();
    puts("OK: all gnb_buf / gnb_mempool / gnb_pktring tests passed");
    return 0;
}
