/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_cell_params.c — active-cell reset, validation, and derivation.
 */
#include "gnb_cell.h"
#include "../cell_fixture.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); exit(1); } \
} while (0)

static void check_rejected(struct gnb_cell_params *c)
{
    c->valid = 1; /* caller input must never bypass validation */
    CHECK(gnb_cell_params_validate_and_derive(c) != 0);
    CHECK(c->valid == 0);
}

int main(void)
{
    printf("-- test_cell_params\n");
    struct gnb_cell_params c, zero;
    memset(&zero, 0, sizeof(zero));

    memset(&c, 0xa5, sizeof(c));
    gnb_cell_params_reset(&c);
    CHECK(memcmp(&c, &zero, sizeof(c)) == 0);
    CHECK(c.valid == 0);
    CHECK(gnb_cell_first_ssb_index(&c) == GNB_SSB_INDEX_INVALID);
    CHECK(gnb_cell_params_validate_and_derive(&c) != 0);
    CHECK(c.valid == 0);

    CHECK(test_reference_cell(&c) == 0);
    CHECK(c.valid == 1);
    CHECK(gnb_cell_slots_per_frame(&c) == 20);
    CHECK(sizeof(c.slot_dir) == 80u);
    CHECK(c.slots_per_period == 10);
    CHECK(c.coreset0_bwp_start == 27);
    CHECK(c.coreset0_bwp_size == 48); /* derived from index/SCS */
    CHECK(gnb_cell_first_ssb_index(&c) == 0);
    CHECK(gnb_cell_prach_num_cs(&c) == 34);

    struct gnb_cell_params profile100 = c;
    profile100.dl_bandwidth_mhz = profile100.ul_bandwidth_mhz = 100;
    profile100.dl_grid_size = profile100.ul_grid_size = 273;
    CHECK(gnb_cell_params_validate_and_derive(&profile100) == 0);
    CHECK(profile100.valid == 1);

    /* Derived fields are not trusted from the caller. */
    c.coreset0_bwp_size = 7;
    c.valid = 0;
    CHECK(gnb_cell_params_validate_and_derive(&c) == 0);
    CHECK(c.coreset0_bwp_size == 48 && c.valid == 1);

    struct gnb_cell_params bad = c;
    bad.phys_cell_id = 1008;
    check_rejected(&bad);

    bad = c;
    bad.scs_common = 0; /* L2 slot clock currently requires mu=1 */
    check_rejected(&bad);

    bad = c;
    bad.dl_grid_size = 273; /* 40 MHz is supported only with 106 RBs */
    check_rejected(&bad);

    bad = c;
    bad.ul_bandwidth_mhz = 100; /* 100 MHz requires 273 RBs */
    check_rejected(&bad);

    bad = c;
    bad.ssb_mask[0] = 0;
    check_rejected(&bad);

    bad = c;
    bad.ssb_subcarrier_offset = 16;
    check_rejected(&bad);

    bad = c;
    bad.num_root_sequences = 15; /* ZCZC 13 derives 16 roots */
    check_rejected(&bad);

    bad = c;
    bad.prach_k1 = 95; /* 95 + 12 PRACH RBs exceeds the 106-RB UL grid */
    check_rejected(&bad);

    bad = c;
    bad.slots_per_period = 9;
    check_rejected(&bad);

    bad = c;
    bad.slot_dir[3] = 3;
    check_rejected(&bad);

    bad = c;
    bad.coreset0_bwp_start = 60; /* 60 + derived 48 > 106 */
    check_rejected(&bad);

    bad = c;
    bad.coreset0_bwp_start = 28; /* 86 * 15 / 30 - table offset 16 = 27 */
    check_rejected(&bad);

    bad = c;
    bad.num_prach_fd_occasions = 2; /* adapter has one per-FD group */
    check_rejected(&bad);

    bad = c;
    /* TS 38.211 Table 6.3.3.2-3 index 0 selects long format 0, which
     * conflicts with this cell's configured L_RA=139 short sequence. */
    bad.prach_config_index = 0;
    check_rejected(&bad);

    bad = c;
    /* Index 211 is the first A/B combined row; the active nFAPI adapter
     * cannot represent its last-occasion B variant without information loss. */
    bad.prach_config_index = 211;
    check_rejected(&bad);

    bad = c;
    bad.ssb_scs_khz = 15;
    bad.coreset0_index = 14; /* reserved for the {15,30} table */
    check_rejected(&bad);

    printf("  reset is unconfigured; complete cells validate and derive fail-closed\nOK\n");
    return 0;
}
