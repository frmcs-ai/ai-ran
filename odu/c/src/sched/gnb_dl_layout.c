/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_dl_layout.c - see gnb_dl_layout.h. Each table below is transcribed from
 * the clause named beside it; the only logic is the lookup.
 */
#include "sched/gnb_dl_layout.h"
/* TS 38.212 Table 7.3.1.2.2-1, generated. */
#include "sched/gnb_dl_ap_table.gen.h"

#include <errno.h>
#include <stddef.h>

/* TS 38.211 Table 7.3.1.3-1, the "Number of codewords" and the layer
 * count each codeword's x^(q) receives: for 5 layers codeword 0 takes
 * layers 0-1 and codeword 1 layers 2-4; 6: 0-2 / 3-5; 7: 0-2 / 3-6;
 * 8: 0-3 / 4-7. */
int gnb_dl_layer_split(uint8_t layers, uint8_t max_codewords,
                       struct gnb_dl_layer_split *out)
{
    static const uint8_t split[9][2] = {
        {0, 0}, {1, 0}, {2, 0}, {3, 0}, {4, 0}, {2, 3}, {3, 3}, {3, 4}, {4, 4},
    };
    if (!out || layers == 0u || layers > 8u) return -EINVAL;
    if (max_codewords != 1u && max_codewords != 2u) return -EINVAL;
    if (layers > 4u && max_codewords != 2u) return -EINVAL;
    out->n_cw = layers > 4u ? 2u : 1u;
    out->layers[0] = split[layers][0];
    out->layers[1] = split[layers][1];
    return 0;
}

static uint16_t ports_upto(uint8_t n) { return (uint16_t)((1u << n) - 1u); }

/* One-codeword rows shared by Tables 7.3.1.2.2-1 and -2 (dmrs-Type 1)
 * and by -3 and -4 (dmrs-Type 2): the "2" CDM-groups-without-data rows
 * carrying ports 0, {0,1}, 0-2 and 0-3 on one front-loaded symbol are
 * values 3, 7, 9 and 10 in all four tables. */
static int one_codeword_row(uint8_t layers, struct gnb_dl_ap_row *out)
{
    static const uint8_t value[5] = {0, 3, 7, 9, 10};
    if (layers < 1u || layers > 4u) return -EINVAL;
    out->value = value[layers];
    out->ports = ports_upto(layers);
    out->cdm_groups_no_data = 2u;
    out->front_load_symbols = 1u;
    return 0;
}

int gnb_dl_antenna_ports(uint8_t dmrs_type, uint8_t max_length,
                         uint8_t n_cw, uint8_t layers, struct gnb_dl_ap_row *out)
{
    if (!out) return -EINVAL;
    if ((dmrs_type != 1u && dmrs_type != 2u) || (max_length != 1u && max_length != 2u))
        return -EINVAL;
    if (n_cw == 1u) return one_codeword_row(layers, out);
    if (n_cw != 2u || layers < 5u || layers > 8u) return -EINVAL;

    if (dmrs_type == 1u) {
        /* Table 7.3.1.2.2-2 (maxLength=2), "Two Codewords" column:
         *   0: 2 groups, ports 0-4,              2 symbols
         *   1: 2 groups, ports 0,1,2,3,4,6,      2 symbols
         *   2: 2 groups, ports 0,1,2,3,4,5,6,    2 symbols
         *   3: 2 groups, ports 0,1,2,3,4,5,6,7,  2 symbols
         * Table 7.3.1.2.2-1 (maxLength=1) has no two-codeword column. */
        static const uint16_t ports[4] = { 0x001fu, 0x005fu, 0x007fu, 0x00ffu };
        if (max_length != 2u) return -EINVAL;
        out->value = (uint8_t)(layers - 5u);
        out->ports = ports[layers - 5u];
        out->cdm_groups_no_data = 2u;
        out->front_load_symbols = 2u;
        return 0;
    }
    /* dmrs-Type 2. Table 7.3.1.2.2-3 (maxLength=1), "Two codewords":
     *   0: 3 groups, ports 0-4;  1: 3 groups, ports 0-5.
     * Table 7.3.1.2.2-4 (maxLength=2), "Two Codewords":
     *   0: 3 groups, ports 0-4, 1 symbol;  1: 3 groups, ports 0-5, 1 symbol;
     *   2: 2 groups, ports 0,1,2,3,6,       2 symbols;
     *   3: 2 groups, ports 0,1,2,3,6,8,     2 symbols;
     *   4: 2 groups, ports 0,1,2,3,6,7,8,   2 symbols;
     *   5: 2 groups, ports 0,1,2,3,6,7,8,9, 2 symbols.
     * Five and six layers take the single-symbol rows in both tables;
     * seven and eight exist only with maxLength=2. */
    if (layers <= 6u) {
        out->value = (uint8_t)(layers - 5u);
        out->ports = ports_upto(layers);
        out->cdm_groups_no_data = 3u;
        out->front_load_symbols = 1u;
        return 0;
    }
    if (max_length != 2u) return -EINVAL;
    out->value = (uint8_t)(layers == 7u ? 4u : 5u);
    out->ports = (uint16_t)(layers == 7u ? 0x01cfu : 0x03cfu);   /* 0,1,2,3,6,7,8[,9] */
    out->cdm_groups_no_data = 2u;
    out->front_load_symbols = 2u;
    return 0;
}

int gnb_dl_antenna_ports_free(uint8_t dmrs_type, uint8_t max_length, uint8_t cdm_groups_no_data,
                              uint16_t used_ports, struct gnb_dl_ap_row *out)
{
    if (!out) return -EINVAL;
    /* The generated table is dmrs-Type 1, maxLength 1's; another
     * configuration is refused rather than served from the wrong one. */
    if (dmrs_type != 1u || max_length != 1u) return -ENOENT;
    for (unsigned i = 0; i < sizeof(gnb_dl_ap_type1_len1) / sizeof(gnb_dl_ap_type1_len1[0]); i++) {
        const struct gnb_dl_ap_table_row *row = &gnb_dl_ap_type1_len1[i];
        if (row->cdm_groups_no_data != cdm_groups_no_data) continue;
        if (row->ports & used_ports) continue;
        /* One layer: exactly one port. */
        if ((row->ports & (row->ports - 1u)) != 0u) continue;
        out->value = row->value;
        out->ports = row->ports;
        out->cdm_groups_no_data = row->cdm_groups_no_data;
        out->front_load_symbols = 1u;
        return 0;
    }
    return -ENOENT;
}

int gnb_dl_antenna_ports_like(uint8_t dmrs_type, uint8_t max_length, uint8_t layers,
                              uint8_t cdm_groups_no_data, uint8_t front_load_symbols,
                              struct gnb_dl_ap_row *out)
{
    if (!out || layers < 1u || layers > 4u) return -EINVAL;
    if ((dmrs_type != 1u && dmrs_type != 2u) || (max_length != 1u && max_length != 2u)) return -EINVAL;
    if (cdm_groups_no_data == 2u && front_load_symbols == 1u)
        return one_codeword_row(layers, out);          /* values 3, 7, 9, 10 in all four tables */
    if (dmrs_type == 1u && max_length == 2u && cdm_groups_no_data == 2u && front_load_symbols == 2u) {
        /* Table 7.3.1.2.2-2, one codeword, two front-load symbols:
         * 12 = port 0, 24 = 0,4, 26 = 0,1,4, 28 = 0,1,4,5. */
        static const uint8_t  value[5] = {0, 12, 24, 26, 28};
        static const uint16_t ports[5] = {0, 0x0001u, 0x0011u, 0x0013u, 0x0033u};
        out->value = value[layers]; out->ports = ports[layers];
        out->cdm_groups_no_data = 2u; out->front_load_symbols = 2u;
        return 0;
    }
    if (dmrs_type == 2u && cdm_groups_no_data == 3u && front_load_symbols == 1u) {
        /* Tables 7.3.1.2.2-3/-4, one codeword, three CDM groups, one
         * symbol: 11 = port 0, 17 = 0,1, 20 = 0-2, 22 = 0-3. */
        static const uint8_t value[5] = {0, 11, 17, 20, 22};
        out->value = value[layers]; out->ports = ports_upto(layers);
        out->cdm_groups_no_data = 3u; out->front_load_symbols = 1u;
        return 0;
    }
    if (dmrs_type == 2u && max_length == 2u && cdm_groups_no_data == 2u && front_load_symbols == 2u && layers == 2u) {
        /* Table 7.3.1.2.2-4, value 54: two CDM groups, ports 0,1, two
         * symbols -- the only two-group double-symbol single-codeword row. */
        out->value = 54u; out->ports = 0x0003u;
        out->cdm_groups_no_data = 2u; out->front_load_symbols = 2u;
        return 0;
    }
    return -ENOENT;
}

uint8_t gnb_dl_ap_field_bits(uint8_t dmrs_type, uint8_t max_length)
{
    /* TS 38.212 7.3.1.2.2: Table -1 has codepoints 0..15 (4 bits), -2
     * 0..31 (5), -3 0..31 (5), -4 0..63 (6). */
    if (dmrs_type == 1u && max_length == 1u) return 4u;
    if (dmrs_type == 1u && max_length == 2u) return 5u;
    if (dmrs_type == 2u && max_length == 1u) return 5u;
    if (dmrs_type == 2u && max_length == 2u) return 6u;
    return 0u;
}

uint8_t gnb_dl_dmrs_max_layers(uint8_t dmrs_type, uint8_t max_length)
{
    /* TS 38.211 Table 7.4.1.1.2-5, "Supported antenna ports p":
     * single-symbol 1000-1003 (type 1) / 1000-1005 (type 2),
     * double-symbol 1000-1007 / 1000-1011. Table 7.3.1.2.2-3 caps a
     * single-symbol type-2 transmission at six layers (two codewords,
     * ports 0-5). */
    if (dmrs_type == 1u) return max_length == 2u ? 8u : 4u;
    if (dmrs_type == 2u) return max_length == 2u ? 8u : 6u;
    return 0u;
}

uint8_t gnb_dl_dmrs_re_per_symbol(uint8_t dmrs_type, uint8_t cdm_groups_no_data)
{
    /* TS 38.211 7.4.1.1.2: type 1 maps a CDM group onto subcarriers
     * k = 4n + 2k' + Delta (six of the twelve); type 2 onto
     * k = 6n + k' + Delta (four of the twelve). The groups without data
     * are the ones the PDSCH is rate-matched around, so each costs a
     * group's REs on every DM-RS symbol. */
    const uint8_t per_group = dmrs_type == 1u ? 6u : dmrs_type == 2u ? 4u : 0u;
    const uint8_t max_groups = dmrs_type == 1u ? 2u : 3u;
    if (per_group == 0u || cdm_groups_no_data == 0u || cdm_groups_no_data > max_groups) return 0u;
    return (uint8_t)(per_group * cdm_groups_no_data);
}

/* ---- uplink ---------------------------------------------------------------- */

uint8_t gnb_ul_precoding_bits(uint8_t srs_ports, uint8_t max_rank, uint8_t subset)
{
    if (srs_ports == 1u) return 0u;
    if (srs_ports == 2u) {
        if (max_rank == 1u) return subset == GNB_UL_CB_FULLY ? 3u : subset == GNB_UL_CB_NONCOH ? 1u : 0xffu;
        if (max_rank == 2u) return subset == GNB_UL_CB_FULLY ? 4u : subset == GNB_UL_CB_NONCOH ? 2u : 0xffu;
        return 0xffu;
    }
    if (srs_ports == 4u) {
        if (max_rank == 1u)
            return subset == GNB_UL_CB_FULLY ? 5u : subset == GNB_UL_CB_PARTIAL ? 4u : subset == GNB_UL_CB_NONCOH ? 2u : 0xffu;
        if (max_rank >= 2u && max_rank <= 4u)
            return subset == GNB_UL_CB_FULLY ? 6u : subset == GNB_UL_CB_PARTIAL ? 5u : subset == GNB_UL_CB_NONCOH ? 4u : 0xffu;
    }
    return 0xffu;
}

int gnb_ul_precoding_field(uint8_t srs_ports, uint8_t max_rank, uint8_t subset,
                           uint8_t layers, uint8_t tpmi, uint8_t *value)
{
    if (!value || layers == 0u || layers > max_rank) return -EINVAL;
    if (gnb_ul_precoding_bits(srs_ports, max_rank, subset) == 0xffu) return -EINVAL;
    if (srs_ports == 1u) { *value = 0u; return (layers == 1u && tpmi == 0u) ? 0 : -EINVAL; }
    if (srs_ports == 2u) {
        if (max_rank == 1u) {
            /* Table 7.3.1.1.2-5: the index is the TPMI, 0..5 for the full
             * subset, 0..1 for nonCoherent. */
            const uint8_t top = subset == GNB_UL_CB_FULLY ? 5u : 1u;
            if (tpmi > top) return -EINVAL;
            *value = tpmi; return 0;
        }
        /* Table 7.3.1.1.2-4: 0/1 = 1 layer TPMI 0/1, 2 = 2 layers TPMI 0,
         * 3..6 = 1 layer TPMI 2..5, 7/8 = 2 layers TPMI 1/2 (full subset);
         * nonCoherent stops at 2. */
        if (subset == GNB_UL_CB_NONCOH) {
            if (layers == 1u && tpmi <= 1u) { *value = tpmi; return 0; }
            if (layers == 2u && tpmi == 0u) { *value = 2u; return 0; }
            return -EINVAL;
        }
        if (layers == 1u) { if (tpmi > 5u) return -EINVAL; *value = (uint8_t)(tpmi <= 1u ? tpmi : tpmi + 1u); return 0; }
        if (tpmi > 2u) return -EINVAL;
        *value = (uint8_t)(tpmi == 0u ? 2u : 6u + tpmi); return 0;
    }
    /* Four ports. Table 7.3.1.1.2-3 (maxRank 1): the index is the TPMI,
     * 0..27 full, 0..11 partial, 0..3 nonCoherent. */
    if (max_rank == 1u) {
        const uint8_t top = subset == GNB_UL_CB_FULLY ? 27u : subset == GNB_UL_CB_PARTIAL ? 11u : 3u;
        if (tpmi > top) return -EINVAL;
        *value = tpmi; return 0;
    }
    /* Table 7.3.1.1.2-2 (maxRank 2..4): 0-3 = 1 layer TPMI 0-3, 4-9 =
     * 2 layers TPMI 0-5, 10 = 3 layers TPMI 0, 11 = 4 layers TPMI 0,
     * 12-19 = 1 layer TPMI 4-11, 20-27 = 2 layers TPMI 6-13, 28-29 = 3
     * layers TPMI 1-2, 30-31 = 4 layers TPMI 1-2, 32-47 = 1 layer TPMI
     * 12-27, 48-55 = 2 layers TPMI 14-21, 56-59 = 3 layers TPMI 3-6,
     * 60-61 = 4 layers TPMI 3-4. nonCoherent stops at 11, partial at 31. */
    unsigned v;
    switch (layers) {
    case 1u: v = tpmi <= 3u ? tpmi : tpmi <= 11u ? 12u + (tpmi - 4u) : tpmi <= 27u ? 32u + (tpmi - 12u) : 64u; break;
    case 2u: v = tpmi <= 5u ? 4u + tpmi : tpmi <= 13u ? 20u + (tpmi - 6u) : tpmi <= 21u ? 48u + (tpmi - 14u) : 64u; break;
    case 3u: v = tpmi == 0u ? 10u : tpmi <= 2u ? 28u + (tpmi - 1u) : tpmi <= 6u ? 56u + (tpmi - 3u) : 64u; break;
    case 4u: v = tpmi == 0u ? 11u : tpmi <= 2u ? 30u + (tpmi - 1u) : tpmi <= 4u ? 60u + (tpmi - 3u) : 64u; break;
    default: return -EINVAL;
    }
    const unsigned top = subset == GNB_UL_CB_FULLY ? 61u : subset == GNB_UL_CB_PARTIAL ? 31u : 11u;
    if (v > top) return -EINVAL;
    *value = (uint8_t)v; return 0;
}

int gnb_ul_antenna_ports(uint8_t dmrs_type, uint8_t max_length, uint8_t layers,
                         struct gnb_dl_ap_row *out)
{
    if (!out || dmrs_type != 1u || max_length != 1u || layers < 1u || layers > 4u) return -EINVAL;
    /* Tables 7.3.1.1.2-8/9/10/11, two CDM groups without data: rank 1
     * value 2 (port 0), rank 2 value 1 (ports 0,1), rank 3 value 0
     * (ports 0-2), rank 4 value 0 (ports 0-3). */
    static const uint8_t value[5] = {0, 2, 1, 0, 0};
    out->value = value[layers];
    out->ports = ports_upto(layers);
    out->cdm_groups_no_data = 2u;
    out->front_load_symbols = 1u;
    return 0;
}

uint8_t gnb_ul_ap_field_bits(uint8_t dmrs_type, uint8_t max_length)
{
    if (dmrs_type == 1u && max_length == 1u) return 3u;
    if (dmrs_type == 1u && max_length == 2u) return 4u;
    if (dmrs_type == 2u && max_length == 1u) return 4u;
    if (dmrs_type == 2u && max_length == 2u) return 5u;
    return 0u;
}

uint8_t gnb_dl_layers_new(uint8_t ri, uint8_t max_layers, uint8_t dmrs_type,
                          uint8_t dmrs_max_length, uint8_t max_codewords)
{
    uint8_t nu = ri ? ri : 1u;
    const uint8_t max = max_layers ? max_layers : 1u;
    if (nu > max) nu = max;
    const uint8_t dmrs_max = gnb_dl_dmrs_max_layers(dmrs_type, dmrs_max_length);
    if (dmrs_max && nu > dmrs_max) nu = dmrs_max;
    if (max_codewords < 2u && nu > 4u) nu = 4u;
    return nu;
}

