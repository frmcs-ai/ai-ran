/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_gnb_dl_layout.c - the spatial-layout tables against the rows of
 * TS 38.211 Table 7.3.1.3-1 and TS 38.212 Tables 7.3.1.2.2-1/2/3/4.
 */
#include "sched/gnb_dl_layout.h"

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>

static int g_fail;
#define CHECK(c) do { if (!(c)) { fprintf(stderr, "FAIL %s:%d %s\n", __FILE__, __LINE__, #c); g_fail++; } } while (0)

static void test_layer_split(void)
{
    struct gnb_dl_layer_split s;
    /* One codeword carries one to four layers whatever the configuration. */
    for (uint8_t nu = 1; nu <= 4; nu++) {
        CHECK(gnb_dl_layer_split(nu, 1, &s) == 0 && s.n_cw == 1 && s.layers[0] == nu && s.layers[1] == 0);
        CHECK(gnb_dl_layer_split(nu, 2, &s) == 0 && s.n_cw == 1 && s.layers[0] == nu);
    }
    /* Table 7.3.1.3-1: 5 = 2+3, 6 = 3+3, 7 = 3+4, 8 = 4+4. */
    CHECK(gnb_dl_layer_split(5, 2, &s) == 0 && s.n_cw == 2 && s.layers[0] == 2 && s.layers[1] == 3);
    CHECK(gnb_dl_layer_split(6, 2, &s) == 0 && s.n_cw == 2 && s.layers[0] == 3 && s.layers[1] == 3);
    CHECK(gnb_dl_layer_split(7, 2, &s) == 0 && s.n_cw == 2 && s.layers[0] == 3 && s.layers[1] == 4);
    CHECK(gnb_dl_layer_split(8, 2, &s) == 0 && s.n_cw == 2 && s.layers[0] == 4 && s.layers[1] == 4);
    /* More than four layers need the second codeword to be configured. */
    CHECK(gnb_dl_layer_split(5, 1, &s) == -EINVAL);
    CHECK(gnb_dl_layer_split(0, 1, &s) == -EINVAL);
    CHECK(gnb_dl_layer_split(9, 2, &s) == -EINVAL);
    CHECK(gnb_dl_layer_split(2, 3, &s) == -EINVAL);
}

static void test_antenna_ports_type1(void)
{
    struct gnb_dl_ap_row r;
    /* Table 7.3.1.2.2-1 (maxLength=1), two CDM groups without data:
     * value 3 = port 0, 7 = ports 0,1, 9 = 0-2, 10 = 0-3. */
    CHECK(gnb_dl_antenna_ports(1, 1, 1, 1, &r) == 0 && r.value == 3 && r.ports == 0x1 && r.cdm_groups_no_data == 2 && r.front_load_symbols == 1);
    CHECK(gnb_dl_antenna_ports(1, 1, 1, 2, &r) == 0 && r.value == 7 && r.ports == 0x3);
    CHECK(gnb_dl_antenna_ports(1, 1, 1, 3, &r) == 0 && r.value == 9 && r.ports == 0x7);
    CHECK(gnb_dl_antenna_ports(1, 1, 1, 4, &r) == 0 && r.value == 10 && r.ports == 0xf);
    /* No two-codeword column with a single front-loaded symbol. */
    CHECK(gnb_dl_antenna_ports(1, 1, 2, 5, &r) == -EINVAL);
    /* Table 7.3.1.2.2-2 (maxLength=2): one-codeword rows unchanged;
     * two codewords 0: ports 0-4, 1: 0,1,2,3,4,6, 2: 0-6, 3: 0-7, all
     * on two front-loaded symbols. */
    CHECK(gnb_dl_antenna_ports(1, 2, 1, 4, &r) == 0 && r.value == 10 && r.front_load_symbols == 1);
    CHECK(gnb_dl_antenna_ports(1, 2, 2, 5, &r) == 0 && r.value == 0 && r.ports == 0x1f && r.cdm_groups_no_data == 2 && r.front_load_symbols == 2);
    CHECK(gnb_dl_antenna_ports(1, 2, 2, 6, &r) == 0 && r.value == 1 && r.ports == 0x5f);
    CHECK(gnb_dl_antenna_ports(1, 2, 2, 7, &r) == 0 && r.value == 2 && r.ports == 0x7f);
    CHECK(gnb_dl_antenna_ports(1, 2, 2, 8, &r) == 0 && r.value == 3 && r.ports == 0xff && r.front_load_symbols == 2);
    CHECK(gnb_dl_antenna_ports(1, 2, 2, 4, &r) == -EINVAL);
    CHECK(gnb_dl_antenna_ports(1, 2, 1, 5, &r) == -EINVAL);
}

static void test_antenna_ports_type2(void)
{
    struct gnb_dl_ap_row r;
    /* Table 7.3.1.2.2-3 (maxLength=1): two codewords 0 = ports 0-4,
     * 1 = ports 0-5, three CDM groups; seven or eight layers absent. */
    CHECK(gnb_dl_antenna_ports(2, 1, 1, 2, &r) == 0 && r.value == 7 && r.ports == 0x3 && r.cdm_groups_no_data == 2);
    CHECK(gnb_dl_antenna_ports(2, 1, 2, 5, &r) == 0 && r.value == 0 && r.ports == 0x1f && r.cdm_groups_no_data == 3 && r.front_load_symbols == 1);
    CHECK(gnb_dl_antenna_ports(2, 1, 2, 6, &r) == 0 && r.value == 1 && r.ports == 0x3f && r.cdm_groups_no_data == 3);
    CHECK(gnb_dl_antenna_ports(2, 1, 2, 7, &r) == -EINVAL);
    /* Table 7.3.1.2.2-4 (maxLength=2): 4 = ports 0,1,2,3,6,7,8 and
     * 5 = ports 0,1,2,3,6,7,8,9, two CDM groups, two symbols. */
    CHECK(gnb_dl_antenna_ports(2, 2, 2, 7, &r) == 0 && r.value == 4 && r.ports == 0x1cf && r.cdm_groups_no_data == 2 && r.front_load_symbols == 2);
    CHECK(gnb_dl_antenna_ports(2, 2, 2, 8, &r) == 0 && r.value == 5 && r.ports == 0x3cf && r.front_load_symbols == 2);
    CHECK(gnb_dl_antenna_ports(3, 1, 1, 1, &r) == -EINVAL);
    CHECK(gnb_dl_antenna_ports(1, 3, 1, 1, &r) == -EINVAL);
}

static void test_matching_rows(void)
{
    struct gnb_dl_ap_row r;
    /* Type 1, two symbols (a two-codeword transmission's overhead): one
     * block alone rides values 12, 24, 26, 28. */
    CHECK(gnb_dl_antenna_ports_like(1, 2, 1, 2, 2, &r) == 0 && r.value == 12 && r.ports == 0x01 && r.front_load_symbols == 2);
    CHECK(gnb_dl_antenna_ports_like(1, 2, 2, 2, 2, &r) == 0 && r.value == 24 && r.ports == 0x11);
    CHECK(gnb_dl_antenna_ports_like(1, 2, 3, 2, 2, &r) == 0 && r.value == 26 && r.ports == 0x13);
    CHECK(gnb_dl_antenna_ports_like(1, 2, 4, 2, 2, &r) == 0 && r.value == 28 && r.ports == 0x33 && r.cdm_groups_no_data == 2);
    /* The single-symbol two-group overhead is the ordinary row. */
    CHECK(gnb_dl_antenna_ports_like(1, 1, 3, 2, 1, &r) == 0 && r.value == 9);
    /* Type 2, three groups on one symbol: 11, 17, 20, 22. */
    CHECK(gnb_dl_antenna_ports_like(2, 1, 2, 3, 1, &r) == 0 && r.value == 17 && r.ports == 0x3 && r.cdm_groups_no_data == 3);
    CHECK(gnb_dl_antenna_ports_like(2, 1, 4, 3, 1, &r) == 0 && r.value == 22);
    /* Type 2, two groups on two symbols: only two layers (value 54). */
    CHECK(gnb_dl_antenna_ports_like(2, 2, 2, 2, 2, &r) == 0 && r.value == 54);
    CHECK(gnb_dl_antenna_ports_like(2, 2, 3, 2, 2, &r) == -ENOENT);
    /* No two-symbol single-codeword row exists with maxLength 1. */
    CHECK(gnb_dl_antenna_ports_like(1, 1, 2, 2, 2, &r) == -ENOENT);
}

static void test_uplink_tables(void)
{
    struct gnb_dl_ap_row r; uint8_t v;
    /* Widths (TS 38.212 7.3.1.1.2). */
    CHECK(gnb_ul_precoding_bits(1, 1, 0) == 0);
    CHECK(gnb_ul_precoding_bits(2, 1, 0) == 3 && gnb_ul_precoding_bits(2, 1, 2) == 1 && gnb_ul_precoding_bits(2, 1, 1) == 0xff);
    CHECK(gnb_ul_precoding_bits(2, 2, 0) == 4 && gnb_ul_precoding_bits(2, 2, 2) == 2);
    CHECK(gnb_ul_precoding_bits(4, 1, 0) == 5 && gnb_ul_precoding_bits(4, 1, 1) == 4 && gnb_ul_precoding_bits(4, 1, 2) == 2);
    CHECK(gnb_ul_precoding_bits(4, 4, 0) == 6 && gnb_ul_precoding_bits(4, 2, 1) == 5 && gnb_ul_precoding_bits(4, 3, 2) == 4);
    CHECK(gnb_ul_precoding_bits(2, 3, 0) == 0xff);
    /* Table 7.3.1.1.2-4 (2 ports, maxRank 2). */
    CHECK(gnb_ul_precoding_field(2, 2, 0, 1, 0, &v) == 0 && v == 0);
    CHECK(gnb_ul_precoding_field(2, 2, 0, 2, 0, &v) == 0 && v == 2);
    CHECK(gnb_ul_precoding_field(2, 2, 0, 1, 2, &v) == 0 && v == 3);
    CHECK(gnb_ul_precoding_field(2, 2, 0, 1, 5, &v) == 0 && v == 6);
    CHECK(gnb_ul_precoding_field(2, 2, 0, 2, 2, &v) == 0 && v == 8);
    CHECK(gnb_ul_precoding_field(2, 2, 2, 2, 1, &v) == -EINVAL);      /* nonCoherent: 2 layers TPMI 0 only */
    CHECK(gnb_ul_precoding_field(2, 1, 2, 1, 1, &v) == 0 && v == 1);
    CHECK(gnb_ul_precoding_field(2, 1, 2, 1, 2, &v) == -EINVAL);
    CHECK(gnb_ul_precoding_field(2, 1, 0, 2, 0, &v) == -EINVAL);      /* above maxRank */
    /* Table 7.3.1.1.2-2 (4 ports, maxRank 2..4). */
    CHECK(gnb_ul_precoding_field(4, 4, 0, 1, 3, &v) == 0 && v == 3);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 2, 0, &v) == 0 && v == 4);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 3, 0, &v) == 0 && v == 10);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 4, 0, &v) == 0 && v == 11);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 1, 4, &v) == 0 && v == 12);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 2, 13, &v) == 0 && v == 27);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 3, 2, &v) == 0 && v == 29);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 4, 1, &v) == 0 && v == 30);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 1, 27, &v) == 0 && v == 47);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 2, 21, &v) == 0 && v == 55);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 3, 6, &v) == 0 && v == 59);
    CHECK(gnb_ul_precoding_field(4, 4, 0, 4, 4, &v) == 0 && v == 61);
    CHECK(gnb_ul_precoding_field(4, 4, 1, 4, 1, &v) == 0 && v == 30);   /* partial: up to 31 */
    CHECK(gnb_ul_precoding_field(4, 4, 1, 1, 12, &v) == -EINVAL);
    CHECK(gnb_ul_precoding_field(4, 4, 2, 4, 0, &v) == 0 && v == 11);   /* nonCoherent: up to 11 */
    CHECK(gnb_ul_precoding_field(4, 4, 2, 1, 4, &v) == -EINVAL);
    /* Table 7.3.1.1.2-3 (4 ports, maxRank 1). */
    CHECK(gnb_ul_precoding_field(4, 1, 0, 1, 27, &v) == 0 && v == 27);
    CHECK(gnb_ul_precoding_field(4, 1, 1, 1, 11, &v) == 0 && gnb_ul_precoding_field(4, 1, 1, 1, 12, &v) == -EINVAL);
    CHECK(gnb_ul_precoding_field(4, 1, 2, 1, 3, &v) == 0 && gnb_ul_precoding_field(4, 1, 2, 1, 4, &v) == -EINVAL);
    /* Antenna ports, Tables 7.3.1.1.2-8..-11. */
    CHECK(gnb_ul_antenna_ports(1, 1, 1, &r) == 0 && r.value == 2 && r.ports == 0x1 && r.cdm_groups_no_data == 2);
    CHECK(gnb_ul_antenna_ports(1, 1, 2, &r) == 0 && r.value == 1 && r.ports == 0x3);
    CHECK(gnb_ul_antenna_ports(1, 1, 3, &r) == 0 && r.value == 0 && r.ports == 0x7);
    CHECK(gnb_ul_antenna_ports(1, 1, 4, &r) == 0 && r.value == 0 && r.ports == 0xf);
    CHECK(gnb_ul_antenna_ports(1, 2, 1, &r) == -EINVAL);
    CHECK(gnb_ul_ap_field_bits(1, 1) == 3 && gnb_ul_ap_field_bits(1, 2) == 4 && gnb_ul_ap_field_bits(2, 1) == 4 && gnb_ul_ap_field_bits(2, 2) == 5);
}

static void test_widths_and_overhead(void)
{
    CHECK(gnb_dl_ap_field_bits(1, 1) == 4 && gnb_dl_ap_field_bits(1, 2) == 5);
    CHECK(gnb_dl_ap_field_bits(2, 1) == 5 && gnb_dl_ap_field_bits(2, 2) == 6);
    CHECK(gnb_dl_ap_field_bits(0, 1) == 0);
    CHECK(gnb_dl_dmrs_max_layers(1, 1) == 4 && gnb_dl_dmrs_max_layers(1, 2) == 8);
    CHECK(gnb_dl_dmrs_max_layers(2, 1) == 6 && gnb_dl_dmrs_max_layers(2, 2) == 8);
    /* Type 1: six REs per CDM group per PRB; type 2: four. */
    CHECK(gnb_dl_dmrs_re_per_symbol(1, 1) == 6 && gnb_dl_dmrs_re_per_symbol(1, 2) == 12);
    CHECK(gnb_dl_dmrs_re_per_symbol(2, 2) == 8 && gnb_dl_dmrs_re_per_symbol(2, 3) == 12);
    CHECK(gnb_dl_dmrs_re_per_symbol(1, 3) == 0 && gnb_dl_dmrs_re_per_symbol(1, 0) == 0);
    CHECK(gnb_dl_harq_bits_per_pdsch(1) == 1 && gnb_dl_harq_bits_per_pdsch(2) == 2);
}

int main(void)
{
    test_layer_split();
    test_antenna_ports_type1();
    test_antenna_ports_type2();
    test_matching_rows();
    test_widths_and_overhead();
    test_uplink_tables();
    if (g_fail) { fprintf(stderr, "%d check(s) failed\n", g_fail); return EXIT_FAILURE; }
    puts("OK: gnb_dl_layout layer split, antenna-port rows, widths");
    return EXIT_SUCCESS;
}
