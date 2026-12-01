/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_mac_prach_cfg.c - PRACH occasions derived from
 * prach-ConfigurationIndex, TS 38.211 V19.4.0 Table 6.3.3.2-3.
 *
 * The rows below are transcribed from the specification by hand ON
 * PURPOSE: the table in the build is generated from the same document,
 * so a test that read it back from the generator would only prove the
 * generator agrees with itself. These are the independent check.
 */
#include "mac/mac_prach_cfg.h"

#include <stdio.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

#define MU_30K 1u          /* 30 kHz: 2 slots per 1 ms subframe */

/* Rows read straight off Table 6.3.3.2-3. */
static void test_table_rows(void) {
    const struct mac_prach_cfg *c;

    /*   0   format 0, x=16, y=1, subframe 9, sym 0, -, -, dur 0 */
    c = mac_prach_cfg_get(0);
    CHECK(c->format == MAC_PRACH_FMT_0);
    CHECK(c->x == 16 && c->y == 1);
    CHECK(c->subframe_mask == (1u << 9));
    CHECK(c->start_symbol == 0 && c->duration == 0);

    /*  15   format 0, x=1, y=0, subframes 1,6 -- the row whose two n/a
     *       columns pdftotext renders as blanks rather than '-'. */
    c = mac_prach_cfg_get(15);
    CHECK(c->format == MAC_PRACH_FMT_0);
    CHECK(c->x == 1 && c->y == 0);
    CHECK(c->subframe_mask == ((1u << 1) | (1u << 6)));

    /*  98   format A2, x=2, y=1, subframe 9, sym 0, 1 slot, 3 occasions,
     *       dur 4 -- the reference cell's configured index. */
    c = mac_prach_cfg_get(98);
    CHECK(c->format == MAC_PRACH_FMT_A2);
    CHECK(c->x == 2 && c->y == 1);
    CHECK(c->subframe_mask == (1u << 9));
    CHECK(c->start_symbol == 0);
    CHECK(c->n_slots == 1 && c->n_occasions == 3 && c->duration == 4);

    /*  99   same but 2 PRACH slots per subframe -- the neighbour that
     *       must NOT be confused with 98. */
    c = mac_prach_cfg_get(99);
    CHECK(c->n_slots == 2 && c->n_occasions == 3);

    /* 139   format B1, subframe 9, starting symbol 8 -- a non-zero
     *       starting symbol, which the old hardcode assumed away. */
    c = mac_prach_cfg_get(139);
    CHECK(c->format == MAC_PRACH_FMT_B1);
    CHECK(c->start_symbol == 8);

    /* 255   format A3/B3, every subframe 0..9. The widest row in the
     *       table and the one a bitmap is needed for. */
    c = mac_prach_cfg_get(255);
    CHECK(c->format == MAC_PRACH_FMT_A3_B3);
    CHECK(c->subframe_mask == 0x3ffu);
    CHECK(c->start_symbol == 2 && c->n_occasions == 2);
    printf("  38.211 Table 6.3.3.2-3 rows 0/15/98/99/139/255: ok\n");
}

/* n_slot^RA, TS 38.211 6.3.3.2: at 30 kHz, "PRACH slots within a
 * subframe" == 1 means n_slot^RA = 1 -- the SECOND slot -- not the
 * first. Getting this backwards puts every occasion one slot early. */
static void test_slot_rule(void) {
    CHECK(mac_prach_slot_mask(mac_prach_cfg_get(98), MU_30K) == 0x2u);
    CHECK(mac_prach_slot_mask(mac_prach_cfg_get(99), MU_30K) == 0x3u);
    /* At 15 kHz the rule is n_slot^RA = 0 regardless. */
    CHECK(mac_prach_slot_mask(mac_prach_cfg_get(98), 0u) == 0x1u);

    /* 480 and 960 kHz: TS 38.211 6.3.3.2 puts n_slot^RA at 7 or 15
     * there (or {3,7} / {7,15}), all of it derived from "Number of
     * PRACH slots within a 60 kHz slot" in Table 6.3.3.2-4 -- a table
     * this module does not hold. It must refuse rather than return the
     * FR1 "n_slot = 0" answer, which is wrong for those numerologies
     * and would arm a slot the PHY is not listening on. */
    CHECK(mac_prach_slot_mask(mac_prach_cfg_get(98), 5u) == 0u);
    CHECK(mac_prach_slot_mask(mac_prach_cfg_get(98), 6u) == 0u);
    CHECK(!mac_prach_is_occasion(mac_prach_cfg_get(98), 1, 19, 5u, 5u));
    printf("  n_slot^RA: 30 kHz second-slot rule, 15 kHz always slot 0,"
           " 480/960 kHz refused: ok\n");
}

static void test_nfapi_format_boundary(void) {
    CHECK(mac_prach_nfapi_format(MAC_PRACH_FMT_0) == 0);
    CHECK(mac_prach_nfapi_format(MAC_PRACH_FMT_A2) == 5);
    CHECK(mac_prach_nfapi_format(MAC_PRACH_FMT_A2_B2) == 5);
    CHECK(mac_prach_nfapi_format(MAC_PRACH_FMT_B2) < 0);
    CHECK(mac_prach_nfapi_format(MAC_PRACH_FMT_B3) < 0);
    printf("  nFAPI format boundary: long/A2 mappings fixed; B2/B3 refused: ok\n");
}

/* The whole point: index 98 must reproduce the behaviour the scheduler
 * used to hardcode -- slot 19 of every ODD frame -- and a different
 * index must move it. */
static void test_occasion_map(void) {
    const struct mac_prach_cfg *c98 = mac_prach_cfg_get(98);

    /* Odd frames only (n_f mod 2 == 1). */
    CHECK(mac_prach_is_occasion(c98, 1, 19, MU_30K, MU_30K));
    CHECK(mac_prach_is_occasion(c98, 3, 19, MU_30K, MU_30K));
    CHECK(!mac_prach_is_occasion(c98, 0, 19, MU_30K, MU_30K));
    CHECK(!mac_prach_is_occasion(c98, 2, 19, MU_30K, MU_30K));
    /* Slot 19 only: 18 is the same subframe but n_slot^RA = 1. */
    CHECK(!mac_prach_is_occasion(c98, 1, 18, MU_30K, MU_30K));
    CHECK(!mac_prach_is_occasion(c98, 1,  9, MU_30K, MU_30K));
    CHECK(!mac_prach_is_occasion(c98, 1,  0, MU_30K, MU_30K));
    /* Three time-domain occasions in that slot, not one. */
    CHECK(mac_prach_occasions(c98) == 3);

    /* Index 99 keeps the subframe but adds the first slot. */
    const struct mac_prach_cfg *c99 = mac_prach_cfg_get(99);
    CHECK(mac_prach_is_occasion(c99, 1, 18, MU_30K, MU_30K));
    CHECK(mac_prach_is_occasion(c99, 1, 19, MU_30K, MU_30K));
    /* ...and every frame, since x = 1. */
    CHECK(mac_prach_is_occasion(c99, 0, 19, MU_30K, MU_30K));

    /* Index 255 is an occasion in every subframe of every frame -- the
     * configuration a cell would move to for more RA capacity, and the
     * one the old hardcode could never have followed. */
    const struct mac_prach_cfg *c255 = mac_prach_cfg_get(255);
    unsigned n = 0;
    for (uint8_t s = 0; s < 20u; s++)
        if (mac_prach_is_occasion(c255, 0, s, MU_30K, MU_30K)) n++;
    CHECK(n == 10u);            /* one slot per subframe, 10 subframes */
    printf("  index 98 == old hardcode (slot 19, odd frames, 3 occasions);"
           " 99 and 255 move it: ok\n");
}

int main(void) {
    printf("test_mac_prach_cfg:\n");
    test_table_rows();
    test_slot_rule();
    test_nfapi_format_boundary();
    test_occasion_map();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
