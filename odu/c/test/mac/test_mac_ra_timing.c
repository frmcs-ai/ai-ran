/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_mac_ra_timing.c - Msg3 slot timing and the RAR Backoff
 * Indicator, TS 38.214 6.1.2.1.1 and TS 38.321 7.2.
 *
 * Both replaced constants that were right for exactly one cell
 * configuration, so the tests below check that the reference cell is
 * REPRODUCED and that a different configuration MOVES the answer. A
 * test that only pinned the current value would pass just as happily
 * against the constants it replaced.
 */
#include "mac/mac_msg3_time.h"
#include "mac/mac_ra_backoff.h"

#include <stdio.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* TS 38.214 Table 6.1.2.1.1-5, transcribed from the specification. */
static void test_delta(void) {
    CHECK(mac_msg3_delta(0) == 2u);
    CHECK(mac_msg3_delta(1) == 3u);
    CHECK(mac_msg3_delta(2) == 4u);
    CHECK(mac_msg3_delta(3) == 6u);
    CHECK(mac_msg3_delta(5) == 24u);
    /* mu = 4 has no row; 0 means "undefined", not "no delay". */
    CHECK(mac_msg3_delta(4) == 0u);
    printf("  38.214 Table 6.1.2.1.1-5 delta per numerology: ok\n");
}

static void test_msg3_offset(void) {
    /* The reference cell: SIB1 broadcasts K2 = 6, mu = 1 gives delta 3,
     * so Msg3 lands 9 slots after the RAR -- exactly the constant this
     * replaced, which is what makes the change safe. */
    CHECK(mac_msg3_slot_offset(6u, 1u) == 9u);

    /* ...and a cell that broadcasts a different K2 MOVES, which the
     * constant could not. */
    CHECK(mac_msg3_slot_offset(2u, 1u) == 5u);
    CHECK(mac_msg3_slot_offset(6u, 0u) == 8u);   /* mu 0: delta 2 */
    CHECK(mac_msg3_slot_offset(6u, 2u) == 10u);  /* mu 2: delta 4 */
    CHECK(mac_msg3_slot_offset(6u, 3u) == 12u);  /* mu 3: delta 6 */
    /* Undefined numerology propagates as 0 so the caller can fall back
     * rather than arming slot n + K2 with no delta at all. */
    CHECK(mac_msg3_slot_offset(6u, 4u) == 0u);
    printf("  Msg3 slot = K2 + delta; reference cell still 9: ok\n");
}

/* TS 38.321 Table 7.2-1, transcribed from the specification. */
static void test_backoff_table(void) {
    CHECK(mac_ra_backoff_ms[0]  == 5);
    CHECK(mac_ra_backoff_ms[1]  == 10);
    CHECK(mac_ra_backoff_ms[4]  == 40);
    CHECK(mac_ra_backoff_ms[7]  == 120);
    CHECK(mac_ra_backoff_ms[10] == 320);
    CHECK(mac_ra_backoff_ms[13] == 1920);
    /* 14 and 15 are Reserved and must never be signalled. */
    CHECK(MAC_RA_BI_MAX_VALID == 13u);
    printf("  38.321 Table 7.2-1 backoff values: ok\n");
}

static void test_backoff_load(void) {
    struct mac_ra_load l = {0};
    l.window_ms = 200u;

    /* An idle cell must not tell anyone to back off: BI = 0 is the
     * correct answer when there is no contention, and signalling delay
     * to a UE that would have succeeded just slows attach down. */
    for (unsigned i = 0; i < 10u; i++) mac_ra_load_note(&l, 1u);
    CHECK(mac_ra_load_bi(&l) == 0u);

    /* A contended cell must. 500 preambles inside one window is well
     * past what 3 occasions per 20 ms can serve. */
    struct mac_ra_load busy = {0};
    busy.window_ms = 200u;
    for (unsigned i = 0; i < 500u; i++) mac_ra_load_note(&busy, 1u);
    const uint8_t bi = mac_ra_load_bi(&busy);
    CHECK(bi > 0u);
    CHECK(bi <= MAC_RA_BI_MAX_VALID);      /* never Reserved */
    CHECK(mac_ra_backoff_ms[bi] >= 160);   /* a delay worth having */

    /* Load must decay: once a window passes quietly the cell stops
     * telling UEs to wait, otherwise one burst suppresses attach
     * indefinitely. */
    for (unsigned w = 0; w < 3u; w++)
        mac_ra_load_note(&busy, 1u + (uint64_t)(w + 1) * busy.window_ms);
    CHECK(mac_ra_load_bi(&busy) == 0u);
    printf("  backoff tracks load, decays, never signals Reserved: ok\n");
}

int main(void) {
    printf("test_mac_ra_timing:\n");
    test_delta();
    test_msg3_offset();
    test_backoff_table();
    test_backoff_load();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
