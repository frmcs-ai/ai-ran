/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_gnb_slotmap.c - the resource map is DERIVED from the TDD
 * pattern. These pin that a different pattern moves the grant
 * opportunities and the HARQ-ACK timing with it, which is the whole
 * point of not hardcoding them.
 */
#include "sched/gnb_slotmap.h"
#include "sched/gnb_prbgrid.h"
#include "sched/gnb_ue_sched.h"

#include <stdio.h>
#include <string.h>

static int fails;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "  FAIL: %s (%d)\n", #c, __LINE__); fails++; } } while (0)

/* The deployed cell: mu=1 (20 slots/frame), DDDDDDDSUU period of 10. */
static void cell_ddddddd_suu(struct gnb_cell_params *c)
{
    memset(c, 0, sizeof(*c));
    c->scs_common = 1;              /* 20 slots per frame */
    c->frame_duplex_type = 1;       /* TDD */
    c->slots_per_period = 10;
    for (int i = 0; i < 7; i++) c->slot_dir[i] = GNB_SLOT_DL;
    c->slot_dir[7] = GNB_SLOT_FLEXIBLE;   /* special */
    c->slot_dir[8] = GNB_SLOT_UL;
    c->slot_dir[9] = GNB_SLOT_UL;
}

static void test_unconfigured_fails_closed(void)
{
    uint16_t sfn = 99u;
    uint8_t slot = 99u;

    CHECK(gnb_slots_per_frame_active() == 0u);
    CHECK(gnb_abs_slot(7u, 3u) == 0u);
    gnb_abs_slot_split(123u, &sfn, &slot);
    CHECK(sfn == 0u && slot == 0u);
    CHECK(!gnb_slot_is_dl(NULL, 0u));
    CHECK(!gnb_slot_is_ul(NULL, 0u));
    CHECK(gnb_slot_ul_opportunity(NULL, 0u, 6u) < 0);
    CHECK(gnb_slot_pick_k1(NULL, 0u, 3u, 0xffffu) < 0);
    printf("  slotmap: no active cell has no guessed numerology/direction: ok\n");
    CHECK(gnb_slot_next_ul_dci_target(NULL, 0u, 20u, 6u) == UINT64_MAX);
}

static void test_directions(void)
{
    struct gnb_cell_params c; cell_ddddddd_suu(&c);
    CHECK(gnb_slot_is_dl(&c, 0) && gnb_slot_is_dl(&c, 6));
    CHECK(gnb_slot_is_ul(&c, 8) && gnb_slot_is_ul(&c, 9));
    /* the pattern repeats across the frame */
    CHECK(gnb_slot_is_ul(&c, 18) && gnb_slot_is_ul(&c, 19));
    CHECK(!gnb_slot_is_ul(&c, 12));
    printf("  slotmap: directions repeat the configured period: ok\n");
}

static void test_ul_opportunities(void)
{
    struct gnb_cell_params c; cell_ddddddd_suu(&c);
    /* k2 = 6: DCI in slot 2 puts the PUSCH in slot 8 (UL) -> valid. */
    CHECK(gnb_slot_ul_opportunity(&c, 2, 6) == 8);
    CHECK(gnb_slot_ul_opportunity(&c, 3, 6) == 9);
    CHECK(gnb_slot_ul_opportunity(&c, 12, 6) == 18);
    CHECK(gnb_slot_ul_opportunity(&c, 13, 6) == 19);
    /* slot 0 + 6 = 6, a DL slot: no opportunity. */
    CHECK(gnb_slot_ul_opportunity(&c, 0, 6) < 0);
    /* The pattern offers FOUR per frame, not the two that were coded in. */
    CHECK(gnb_slot_ul_opportunities_per_frame(&c, 6) == 4);
    printf("  slotmap: 4 UL grant opportunities per frame (was 2 fixed): ok\n");
}

static void test_next_ul_dci_target(void)
{
    struct gnb_cell_params c; cell_ddddddd_suu(&c);
    CHECK(gnb_slot_next_ul_dci_target(&c, 0u, 19u, 6u) == 2u);
    CHECK(gnb_slot_next_ul_dci_target(&c, 3u, 19u, 6u) == 3u);
    CHECK(gnb_slot_next_ul_dci_target(&c, 4u, 12u, 6u) == 12u);
    CHECK(gnb_slot_next_ul_dci_target(&c, 4u, 11u, 6u) == UINT64_MAX);
    printf("  slotmap: next DCI target follows every configured TDD/K2 opportunity: ok\n");
}

static void test_pick_pusch_row(void)
{
    struct gnb_cell_params c; cell_ddddddd_suu(&c);
    /* The reference ladder: rows k2 = 3..12. From DCI slot 5 the first
     * row reaching an UL slot is row 0 (5 + 3 = 8); from slot 0 it is
     * row 5 (0 + 8 = 8): the row follows the slot, not a constant. */
    const uint8_t ladder[10] = {3, 4, 5, 6, 7, 8, 9, 10, 11, 12};
    uint8_t row = 0xff, k2 = 0;
    CHECK(gnb_slot_pick_pusch_row(&c, ladder, 10u, 5u, 0u, &row, &k2) == 8);
    CHECK(row == 0u && k2 == 3u);
    CHECK(gnb_slot_pick_pusch_row(&c, ladder, 10u, 0u, 0u, &row, &k2) == 8);
    CHECK(row == 5u && k2 == 8u);
    /* Msg3: the RAR in slot 6 plus delta 3 (mu = 1) needs k2 = 9 (row
     * 6) to land on slot 18, an UL slot of the next period. */
    CHECK(gnb_slot_pick_pusch_row(&c, ladder, 10u, 6u, 3u, &row, &k2) == 18);
    CHECK(row == 6u && k2 == 9u);
    /* An UL slot hosts no DCI, whatever the ladder. */
    CHECK(gnb_slot_pick_pusch_row(&c, ladder, 10u, 8u, 0u, &row, &k2) < 0);
    /* A single-row list with no reach from this slot selects nothing. */
    const uint8_t one[1] = {6};
    CHECK(gnb_slot_pick_pusch_row(&c, one, 1u, 0u, 0u, &row, &k2) < 0);
    CHECK(gnb_slot_pick_pusch_row(NULL, one, 1u, 2u, 0u, &row, &k2) < 0);
    printf("  slotmap: PUSCH row selected per DCI slot from the k2 ladder: ok\n");
}

static void test_k1(void)
{
    struct gnb_cell_params c; cell_ddddddd_suu(&c);
    /* PDSCH in slot 3: the earliest UL slot in {1..8} ahead is 8, k1 = 5. */
    CHECK(gnb_slot_pick_k1(&c, 3, 3, 0xffff) == 5);
    /* PDSCH in slot 1: earliest UL is 8, k1 = 7. */
    CHECK(gnb_slot_pick_k1(&c, 1, 3, 0xffff) == 7);
    /* THE UE PROCESSING TIME IS A FLOOR, not a preference: asking a
     * real UE for HARQ-ACK sooner than it can produce one is fatal
     * (OAI exits on it) and presents as an UPLINK fault. */
    struct gnb_cell_params d; cell_ddddddd_suu(&d);
    d.slot_dir[5] = GNB_SLOT_UL;
    CHECK(gnb_slot_pick_k1(&d, 3, 1, 0xffff) == 2);   /* only if the UE can */
    CHECK(gnb_slot_pick_k1(&d, 3, 3, 0xffff) == 5);   /* floor skips k1=2   */
    /* Slot 6 with UL at 8 gives k1=2 -- the case that killed the UE. */
    CHECK(gnb_slot_pick_k1(&c, 6, 3, 0xffff) == 3);
    CHECK(gnb_slot_pick_k1(&c, 6, 1, 0xffff) == 2);   /* the old behaviour  */
    printf("  slotmap: k1 respects the UE PDSCH processing time: ok\n");
}

static void test_harq_ack_slots(void)
{
    struct gnb_cell_params c; cell_ddddddd_suu(&c);
    /* DDDDDDDSUU: slot 8 is k1 = 3..8 after DL slots 0..5, slot 9 after
     * 1..6: both carry a HARQ-ACK with the floor at 3. */
    CHECK(gnb_slot_carries_harq_ack(&c, 8, 3, 0xffff));
    CHECK(gnb_slot_carries_harq_ack(&c, 9, 3, 0xffff));
    /* A downlink slot is never a HARQ-ACK slot, and the avoided (CSI)
     * slot is refused exactly as gnb_slot_pick_k1 refuses it. */
    CHECK(!gnb_slot_carries_harq_ack(&c, 3, 3, 0xffff));
    CHECK(!gnb_slot_carries_harq_ack(&c, 8, 3, 8));
    /* With every slot but 8 and 9 uplink, slot 8 is reachable only
     * from DL slot 0 by k1 = 8; a floor of 9 has no k1 left. */
    struct gnb_cell_params d; cell_ddddddd_suu(&d);
    for (unsigned k = 1; k < 7u; k++) d.slot_dir[k] = GNB_SLOT_UL;
    CHECK(gnb_slot_carries_harq_ack(&d, 8, 8, 0xffff));
    CHECK(!gnb_slot_carries_harq_ack(&d, 8, 9, 0xffff));
    CHECK(!gnb_slot_carries_harq_ack(NULL, 8, 3, 0xffff));
    printf("  slotmap: HARQ-ACK slots follow the k1 rule: ok\n");
}

/* A different pattern must move everything, with no code change. */
static void test_pattern_change(void)
{
    struct gnb_cell_params c; memset(&c, 0, sizeof(c));
    c.scs_common = 1; c.frame_duplex_type = 1; c.slots_per_period = 5;
    c.slot_dir[0] = c.slot_dir[1] = c.slot_dir[2] = GNB_SLOT_DL;
    c.slot_dir[3] = c.slot_dir[4] = GNB_SLOT_UL;   /* DDDUU */
    /* DDDUU: the opportunities land on DIFFERENT slots than DDDDDDDSUU
     * gives, with no code change -- slot 3 is uplink here so it can no
     * longer carry the DCI. */
    CHECK(gnb_slot_ul_opportunity(&c, 2, 6) == 8);
    CHECK(gnb_slot_ul_opportunity(&c, 3, 6) < 0);
    CHECK(gnb_slot_pick_k1(&c, 0, 3, 0xffff) == 3);
    CHECK(gnb_slot_next_ul_dci_target(&c, 3u, 12u, 6u) == 7u);
    printf("  slotmap: changed TDD pattern moves the next DCI target: ok\n");
    printf("  slotmap: a different TDD pattern moves the map: ok\n");
}

/* Spare PRBs bought as link margin. */
static void test_spread_mcs(void)
{
    uint32_t rb = 0;
    /* 100 B into a full 106-RB BWP: a low MCS fits, so take it. */
    uint8_t m = gnb_link_spread_mcs(0u, 20, 100, 106, 120, 1, &rb);
    CHECK(m < 20 && rb > 0 && rb <= 106);
    /* The same bytes with almost no room left keep the high MCS. */
    uint32_t rb2 = 0;
    uint8_t m2 = gnb_link_spread_mcs(0u, 20, 100, 2, 120, 1, &rb2);
    CHECK(m2 == 20);                     /* nothing lower fits */
    /* Lower MCS must genuinely need MORE PRBs than the ceiling would. */
    uint32_t rb_hi = 0;
    (void)gnb_link_spread_mcs(0u, 0, 100, 106, 120, 1, &rb_hi);
    CHECK(rb_hi >= rb);
    printf("  spread-mcs: lowest MCS that fits the free PRBs: ok\n");
}

/* A slot holds as many UEs as its PRBs allow. */
static void test_prb_grid(void)
{
    struct gnb_prb_grid g;
    gnb_prb_grid_reset(&g, 106);
    CHECK(gnb_prb_grid_free(&g) == 106);
    CHECK(gnb_prb_grid_alloc(&g, 24) == 0);
    CHECK(gnb_prb_grid_alloc(&g, 24) == 24);   /* second UE after the first */
    CHECK(gnb_prb_grid_free(&g) == 106 - 48);
    CHECK(gnb_prb_grid_alloc(&g, 200) < 0);    /* refuses to overcommit */

    /* A map, not a cursor: a reservation takes exactly its PRBs, a
     * later allocation goes into the lowest run that fits, "free" is
     * the largest run one RIV can express, and two producers on one PRB
     * is a refusal. */
    gnb_prb_grid_reset(&g, 273);
    CHECK(gnb_prb_grid_reserve(&g, 5, 12) == 5);     /* PRACH at msg1-FrequencyStart */
    CHECK(gnb_prb_grid_reserve(&g, 17, 1) == 17);    /* a dedicated PUCCH PRB */
    CHECK(gnb_prb_grid_reserve(&g, 272, 1) == 272);  /* common PUCCH second hop */
    CHECK(gnb_prb_grid_reserve(&g, 10, 2) < 0);      /* inside the PRACH: collision */
    CHECK(gnb_prb_grid_free(&g) == 272 - 18);        /* 18..271 is the largest run */
    CHECK(gnb_prb_grid_alloc(&g, 5) == 0);           /* fits below the PRACH */
    CHECK(gnb_prb_grid_alloc(&g, 5) == 18);          /* next run that fits */
    CHECK(gnb_prb_grid_alloc(&g, 250) < 0);          /* 23..271 is 249 wide: refused */
    CHECK(gnb_prb_grid_alloc(&g, 249) == 23);        /* the big one after it */
    CHECK(gnb_prb_grid_alloc(&g, 1) < 0);            /* nothing contiguous left */
    CHECK(g.used_ues == 3);                          /* three allocations, reservations not counted */
    struct gnb_prb_grid h; gnb_prb_grid_reset(&h, 10);
    CHECK(gnb_prb_grid_alloc(&h, 10) == 0);
    CHECK(gnb_prb_grid_free(&h) == 0);
    CHECK(gnb_prb_grid_alloc(&h, 1) < 0);
    printf("  prbgrid: contiguous, non-overlapping, refuses overcommit: ok\n");
}

/* The map is PRBs x symbols: an occupant holds its PRBs on its own
 * symbols only, so a channel on other symbols may still take them, and
 * one whose symbols overlap may not. */
static void test_prb_grid_symbols(void)
{
    CHECK(gnb_sym_mask(0, 14) == 0x3fffu);
    CHECK(gnb_sym_mask(13, 1) == 0x2000u);
    CHECK(gnb_sym_mask(12, 2) == 0x3000u);
    CHECK(gnb_sym_mask(2, 4) == 0x003cu);
    CHECK(gnb_sym_mask(12, 5) == 0x3000u);           /* clipped at the slot end */
    CHECK(gnb_sym_mask(14, 1) == 0u);
    struct gnb_prb_grid g;
    gnb_prb_grid_reset(&g, 273);
    /* A PUCCH format 0 on PRB 17, symbol 13 (dedicated resource), and
     * the SS/PBCH-like block on PRB 43..62, symbols 2..5. */
    CHECK(gnb_prb_grid_reserve_sym(&g, 17, 1, gnb_sym_mask(13, 1)) == 17);
    CHECK(gnb_prb_grid_reserve_sym(&g, 43, 20, gnb_sym_mask(2, 4)) == 43);
    /* Whole-slot view: both PRB ranges are taken. */
    CHECK(gnb_prb_grid_taken(&g, 17) && gnb_prb_grid_taken(&g, 50));
    CHECK(gnb_prb_grid_is_free(&g, 17, 1) == 0);
    /* A PUSCH on symbols 0..12 clears the PUCCH's symbol: PRB 17 is its
     * to take; a PUSCH on symbols 0..13 is not. */
    CHECK(gnb_prb_grid_is_free_sym(&g, 17, 1, gnb_sym_mask(0, 13)) == 1);
    CHECK(gnb_prb_grid_is_free_sym(&g, 17, 1, gnb_sym_mask(0, 14)) == 0);
    /* A PDSCH on symbols 6..13 may use the block's PRBs; on 1..13 not. */
    CHECK(gnb_prb_grid_is_free_sym(&g, 43, 20, gnb_sym_mask(6, 8)) == 1);
    CHECK(gnb_prb_grid_is_free_sym(&g, 43, 20, gnb_sym_mask(1, 13)) == 0);
    /* The largest run each view sees. */
    CHECK(gnb_prb_grid_free(&g) == 273 - 63);                      /* 63..272 */
    CHECK(gnb_prb_grid_free_sym(&g, gnb_sym_mask(6, 7)) == 273);   /* nothing on 6..12 */
    CHECK(gnb_prb_grid_free_sym(&g, gnb_sym_mask(6, 8)) == 273 - 18); /* 6..13 meets the PUCCH */
    CHECK(gnb_prb_grid_free_sym(&g, gnb_sym_mask(0, 13)) == 273 - 63);
    /* First fit on symbols 6..12 starts at 0 and may run across 43..62;
     * on symbols 1..13 it must skip both occupants and that run. */
    CHECK(gnb_prb_grid_alloc_sym(&g, 100, gnb_sym_mask(6, 7)) == 0);
    CHECK(gnb_prb_grid_alloc_sym(&g, 20, gnb_sym_mask(1, 13)) == 100);
    /* Two occupants on one PRB with disjoint symbols: not a collision;
     * a third that overlaps either is. */
    CHECK(gnb_prb_grid_reserve_sym(&g, 200, 1, gnb_sym_mask(13, 1)) == 200);
    CHECK(gnb_prb_grid_reserve_sym(&g, 200, 1, gnb_sym_mask(12, 1)) == 200);
    CHECK(gnb_prb_grid_reserve_sym(&g, 200, 1, gnb_sym_mask(11, 2)) < 0);
    /* An empty symbol set is nothing to hold or to allocate. */
    CHECK(gnb_prb_grid_reserve_sym(&g, 200, 1, 0u) < 0);
    CHECK(gnb_prb_grid_alloc_sym(&g, 1, 0u) < 0);
    /* The slice's maximum counts PRBs whichever symbols they are on. */
    gnb_prb_grid_reset(&g, 106);
    static const struct gnb_slice_prb cap20[2] = { { 106, 0, 0 }, { 20, 0, 0 } };
    const struct gnb_prb_slice_view v20 = { cap20, 2, 0u };
    CHECK(gnb_prb_grid_alloc_slice_sym(&g, 12, 1, &v20, gnb_sym_mask(0, 13)) == 0);
    CHECK(gnb_prb_grid_alloc_slice_sym(&g, 12, 1, &v20, gnb_sym_mask(13, 1)) < 0);
    printf("  prbgrid: symbol-level occupancy, disjoint symbols share PRBs: ok\n");
}


/* The RRM slice policy on the grid (sched/gnb_slice.h): a slice never
 * allocates above its maximum; the dedicated PRBs of the others are
 * never given away; their prioritized PRBs (min above dedicated) are
 * kept while they have demand in the slot and free otherwise. A UE
 * without an entry (GNB_SLICE_NONE) has no maximum and respects every
 * floor. Entry 0: max 20, min 0; entry 1: max 60, min 30, dedicated 10;
 * entry 2: max 100, min 0. */
static void test_slice_quota(void)
{
    static const struct gnb_slice_prb prb[3] = { { 20, 0, 0 }, { 60, 30, 10 }, { 106, 0, 0 } };
    struct gnb_prb_slice_view v = { prb, 3, 0u };
    struct gnb_prb_grid g;
    gnb_prb_grid_reset(&g, 106);
    CHECK(gnb_prb_grid_alloc_slice(&g, 12, 0, &v) == 0);
    CHECK(gnb_prb_grid_alloc_slice(&g, 12, 0, &v) < 0);   /* would exceed 20 */
    CHECK(gnb_prb_grid_alloc_slice(&g, 8, 0, &v) == 12);  /* exactly 20 fits */
    CHECK(gnb_prb_grid_alloc_slice(&g, 1, 0, &v) < 0);    /* spent           */
    /* Entry 1 idle: only its 10 dedicated PRBs are kept from entry 2;
     * 106 - 20 - 10 = 76 may go to entry 2, not 77. */
    CHECK(gnb_prb_grid_alloc_slice(&g, 77, 2, &v) < 0);
    CHECK(gnb_prb_grid_alloc_slice(&g, 76, 2, &v) == 20);
    CHECK(gnb_prb_grid_alloc_slice(&g, 10, 1, &v) == 96); /* its dedicated PRBs are there */
    /* Entry 1 with demand: its prioritized floor is its min (30). */
    gnb_prb_grid_reset(&g, 106);
    v.demand = 1u << 1;
    CHECK(gnb_prb_grid_alloc_slice(&g, 77, 2, &v) < 0);   /* 106 - 30 = 76 at most */
    CHECK(gnb_prb_grid_alloc_slice(&g, 76, 2, &v) == 0);
    CHECK(gnb_prb_grid_alloc_slice(&g, 30, 1, &v) == 76);
    CHECK(gnb_prb_grid_alloc_slice(&g, 1, 1, &v) < 0);    /* the slot is full */
    /* A UE without an entry: no maximum of its own, the floors of all. */
    gnb_prb_grid_reset(&g, 106);
    CHECK(gnb_prb_grid_alloc_slice(&g, 77, GNB_SLICE_NONE, &v) < 0);
    CHECK(gnb_prb_grid_alloc_slice(&g, 76, GNB_SLICE_NONE, &v) == 0);
    /* No policy: nothing is refused. */
    struct gnb_prb_slice_view none = { NULL, 0, 0u };
    gnb_prb_grid_reset(&g, 106);
    CHECK(gnb_prb_grid_alloc_slice(&g, 106, 0, &none) == 0);
    printf("  prbgrid: slice maxima, dedicated and prioritized floors enforced: ok\n");
}


/* PHY capability bounds the scheduler, and the DCI format bounds the
 * layer count regardless of what the array can do. */
static void test_phy_capability(void)
{
    /* Fallback DCI (0_0 / 1_0) carries no antenna-port field, so it is
     * single-layer even on a 4-layer capable cell -- sizing a TB for
     * more would make the gNB and the UE disagree. */
    CHECK(gnb_sched_layers(4, /*fallback*/1) == 1);
    CHECK(gnb_sched_layers(4, /*fallback*/0) == 4);
    /* Zero layers means the configuration is absent, and gnb_sched_layers
     * keeps it zero so the caller refuses the grant: a silent one-layer
     * fallback is the hard-coded default the API exists to prevent. */
    CHECK(gnb_sched_layers(0, /*fallback*/0) == 0);
    printf("  phy-cap: DCI format bounds the layer count: ok\n");
}

int main(void)
{
    printf("test_gnb_slotmap:\n");
    test_unconfigured_fails_closed();
    test_prb_grid();
    test_prb_grid_symbols();
    test_slice_quota();
    test_phy_capability();
    test_directions();
    test_ul_opportunities();
    test_next_ul_dci_target();
    test_pick_pusch_row();
    test_k1();
    test_harq_ack_slots();
    test_pattern_change();
    test_spread_mcs();
    if (fails) { printf("FAILED (%d)\n", fails); return 1; }
    printf("OK\n");
    return 0;
}
