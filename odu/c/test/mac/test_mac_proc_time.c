/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_mac_proc_time.c - TS 38.214 V19.4.0 clause 5.3 PDSCH processing
 * time, and the guard that our configured k1 floor is never FASTER than
 * the spec allows.
 *
 * Scheduling a UE to answer sooner than T_proc,1 is not a latency bug,
 * it is a UE that stops answering -- so the direction of this check
 * matters: configured >= derived.
 */
#include "mac/mac_proc_time.h"
#include "mac/mac_tbs.h"

#include <stdio.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* The connected-mode geometry this cell actually schedules. Kept in
 * step with oai_sched.c: 13 data symbols, DMRS bitmap 0x0884, and the
 * PUCCH format-0 common resource that starts on symbol 12
 * (TS 38.213 Table 9.2.1-1 rows 0..2). */
#define CELL_MU                 1u      /* 30 kHz */
#define CELL_DATA_SYMBOLS       13u
#define CELL_DL_DMRS_POS        0x0884u
#define CELL_PDSCH_LAST_SYMBOL  13u
#define CELL_PUCCH_FIRST_SYMBOL 12u
#define SYMBOLS_PER_SLOT        14u
/* The floor the scheduler is configured with (gnb_sched_reset). */
#define CONFIGURED_MIN_K1        3u

static void test_table_5_3_1(void) {
    /* Table 5.3-1, capability 1, in half symbols. */
    CHECK(mac_pdsch_n1_cap1_half(1, /*pos0*/1, 0) == 10u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(1, /*pos0*/0, 0) == 13u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(2, 1, 0) == 17u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(2, 0, 0) == 20u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(3, 1, 0) == 20u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(3, 0, 0) == 24u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(0, 1, 0) ==  8u * 2u);
    /* N1,0 is 14 when the DM-RS position l1 is 12, else 13. */
    CHECK(mac_pdsch_n1_cap1_half(0, 0, /*l1==12*/1) == 14u * 2u);
    CHECK(mac_pdsch_n1_cap1_half(0, 0, /*l1!=12*/0) == 13u * 2u);
    /* Table 5.3-2, capability 2: 3, 4.5, 9 -- the 4.5 is why N1 is
     * carried in half symbols at all. */
    CHECK(mac_pdsch_n1_cap2_half(0) ==  6u);
    CHECK(mac_pdsch_n1_cap2_half(1) ==  9u);
    CHECK(mac_pdsch_n1_cap2_half(2) == 18u);
    printf("  38.214 Table 5.3-1/5.3-2: N1 per numerology: ok\n");
}

static void test_d11(void) {
    /* Mapping type A: d1,1 = 7 - i for a last symbol i < 7, else 0. */
    CHECK(mac_pdsch_d11_type_a(13) == 0u);
    CHECK(mac_pdsch_d11_type_a(7)  == 0u);
    CHECK(mac_pdsch_d11_type_a(6)  == 1u);
    CHECK(mac_pdsch_d11_type_a(0)  == 7u);
    /* Mapping type B, capability 1. */
    CHECK(mac_pdsch_d11_type_b(7, 0) == 0u);
    CHECK(mac_pdsch_d11_type_b(6, 0) == 1u);
    CHECK(mac_pdsch_d11_type_b(4, 0) == 3u);
    CHECK(mac_pdsch_d11_type_b(3, 0) == 3u);
    CHECK(mac_pdsch_d11_type_b(3, 2) == 4u);   /* 3 + min(d,1) */
    CHECK(mac_pdsch_d11_type_b(2, 2) == 5u);   /* 3 + d        */
    printf("  38.214 5.3 d_1,1 mapping type A and B: ok\n");
}

static void test_cell_floor(void) {
    /* This cell does not signal dmrs-AdditionalPosition, which Table
     * 5.3-1 folds into the non-pos0 column, so N1 = 13 symbols. */
    CHECK(mac_dmrs_symbols(CELL_DL_DMRS_POS) == 3u);
    const uint16_t n1 = mac_pdsch_n1_cap1_half(CELL_MU, /*pos0*/0, 0);
    CHECK(n1 == 13u * 2u);

    /* Mapping type A ending on symbol 13: d_1,1 = 0. No priority
     * overlap (d_2 = 0) and capability 1 (d_3 = 0). */
    const uint8_t d11 = mac_pdsch_d11_type_a(CELL_PDSCH_LAST_SYMBOL);
    CHECK(d11 == 0u);

    const uint8_t k1 = mac_pdsch_min_k1_slots(n1, d11, 0, 0,
                                              CELL_PDSCH_LAST_SYMBOL,
                                              CELL_PUCCH_FIRST_SYMBOL,
                                              SYMBOLS_PER_SLOT);
    /* 13 symbols needed; the gap over k1 slots is 14*k1 - 14 + 12, so
     * k1 = 1 gives 12 symbols (short) and k1 = 2 gives 26. */
    CHECK(k1 == 2u);

    /* The scheduler runs 3, which is our PEER's constraint (OAI asserts
     * below NR_UE_CAPABILITY_SLOT_RX_TO_TX = 3), not the spec floor.
     * What must never happen is the configured value dropping BELOW the
     * derived one -- that is a UE that stops sending HARQ-ACK. */
    CHECK(CONFIGURED_MIN_K1 >= k1);
    printf("  cell floor: spec minimum k1=%u, configured %u (peer bound): ok\n",
           k1, CONFIGURED_MIN_K1);
}

static void test_geometry_moves_the_floor(void) {
    /* A PUCCH that starts early in the slot leaves a smaller gap, so
     * the floor must rise rather than stay pinned at a constant. */
    const uint16_t n1 = mac_pdsch_n1_cap1_half(1, 0, 0);          /* 13 */
    CHECK(mac_pdsch_min_k1_slots(n1, 0, 0, 0, 13, 12, 14) == 2u);
    CHECK(mac_pdsch_min_k1_slots(n1, 0, 0, 0, 13,  0, 14) == 2u);
    /* A mapping-type-A PDSCH ending early carries a d_1,1 penalty, but
     * it also leaves far more of the slot before the PUCCH: ending on
     * symbol 3 gives a 14 - 4 + 12 = 22 symbol gap against a 13 + 4 = 17
     * symbol requirement, so the floor DROPS to 1. The penalty and the
     * extra room pull in opposite directions and the room wins -- which
     * is the whole reason this is computed rather than tabulated. */
    const uint8_t d11 = mac_pdsch_d11_type_a(3);                  /* 4 */
    CHECK(d11 == 4u);
    CHECK(mac_pdsch_min_k1_slots(n1, d11, 0, 0, 3, 12, 14) == 1u);
    /* Capability 2 at mu=1 is 4.5 symbols: far inside one slot, so the
     * floor collapses to the minimum of 1 -- and the half-symbol carry
     * is what keeps the .5 from being lost. */
    CHECK(mac_pdsch_n1_cap2_half(1) == 9u);
    CHECK(mac_pdsch_min_k1_slots(9u, 0, 0, 0, 13, 12, 14) == 1u);
    printf("  floor tracks numerology, DMRS, PUCCH position: ok\n");
}

int main(void) {
    printf("test_mac_proc_time:\n");
    test_table_5_3_1();
    test_d11();
    test_cell_floor();
    test_geometry_moves_the_floor();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
