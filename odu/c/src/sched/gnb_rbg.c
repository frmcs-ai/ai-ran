/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_rbg.c - see gnb_rbg.h.
 */
#include "sched/gnb_rbg.h"

#include <string.h>

uint8_t gnb_rbg_size(uint16_t bwp_size, uint8_t rbg_config)
{
    for (unsigned i = 0; i < sizeof(gnb_rbg_rows) / sizeof(gnb_rbg_rows[0]); i++)
        if (bwp_size >= gnb_rbg_rows[i].first && bwp_size <= gnb_rbg_rows[i].last)
            return rbg_config ? gnb_rbg_rows[i].p_config2 : gnb_rbg_rows[i].p_config1;
    return 0u;
}

uint16_t gnb_rbg_count(uint16_t bwp_size, uint16_t bwp_start, uint8_t p)
{
    if (p == 0u) return 0u;
    return (uint16_t)((bwp_size + (bwp_start % p) + p - 1u) / p);
}

uint16_t gnb_rbg_bounds(uint16_t bwp_size, uint16_t bwp_start, uint8_t p, uint16_t k, uint16_t *n)
{
    const uint16_t n_rbg = gnb_rbg_count(bwp_size, bwp_start, p);
    const uint16_t first_size = (uint16_t)(p - bwp_start % p);
    if (k >= n_rbg) { *n = 0u; return 0u; }
    if (k == 0u) { *n = first_size < bwp_size ? first_size : bwp_size; return 0u; }
    const uint16_t lo = (uint16_t)(first_size + (k - 1u) * p);
    uint16_t sz = p;
    if (k == n_rbg - 1u) {
        const uint16_t rem = (uint16_t)((bwp_start + bwp_size) % p);
        sz = rem ? rem : p;
    }
    if (lo + sz > bwp_size) sz = (uint16_t)(bwp_size - lo);
    *n = sz;
    return lo;
}

uint8_t gnb_dci_riv_bits(uint16_t n)
{
    const uint32_t v = ((uint32_t)n * (n + 1u)) / 2u;
    uint8_t b = 0u; uint32_t x = 1u;
    while (x < v) { x <<= 1; b++; }
    return b;
}

uint8_t gnb_dci_fdra_bits(uint16_t bwp_size, uint16_t bwp_start, uint8_t ra, uint8_t rbg_config)
{
    const uint8_t riv = gnb_dci_riv_bits(bwp_size);
    const uint16_t n_rbg = gnb_rbg_count(bwp_size, bwp_start, gnb_rbg_size(bwp_size, rbg_config));
    if (ra == GNB_RA_TYPE1) return riv;
    if (ra == GNB_RA_TYPE0) return (uint8_t)n_rbg;
    return (uint8_t)((n_rbg > riv ? n_rbg : riv) + 1u);
}

static uint32_t riv_of(uint16_t n_rb, uint16_t rb_start, uint16_t rb_len)
{
    if (rb_len < 1u) rb_len = 1u;
    if ((uint32_t)(rb_len - 1u) <= n_rb / 2u) return (uint32_t)n_rb * (rb_len - 1u) + rb_start;
    return (uint32_t)n_rb * (n_rb - rb_len + 1u) + (n_rb - 1u - rb_start);
}

int64_t gnb_dci_fdra_value(uint16_t bwp_size, uint16_t bwp_start, uint8_t ra, uint8_t rbg_config,
                           int type0, uint32_t rbgs, uint16_t rb_start, uint16_t rb_size)
{
    const uint16_t n_rbg = gnb_rbg_count(bwp_size, bwp_start, gnb_rbg_size(bwp_size, rbg_config));
    if ((type0 && ra == GNB_RA_TYPE1) || (!type0 && ra == GNB_RA_TYPE0)) return -1;
    if (type0 && (n_rbg == 0u || n_rbg > GNB_RBG_MAX || (rbgs >> n_rbg) != 0u)) return -1;
    uint32_t v = 0u;
    if (type0) {
        /* group 0 at the MSB of the N_RBG bits */
        for (uint16_t k = 0; k < n_rbg; k++)
            if (rbgs & (1u << k)) v |= 1u << (n_rbg - 1u - k);
    } else {
        v = riv_of(bwp_size, rb_start, rb_size);
    }
    if (ra == GNB_RA_DYNAMIC) {
        const uint8_t w = gnb_dci_fdra_bits(bwp_size, bwp_start, ra, rbg_config);
        if (!type0) v |= 1u << (w - 1u);
    }
    return (int64_t)v;
}

uint16_t gnb_rbg_prb_bitmap(uint16_t bwp_size, uint16_t bwp_start, uint8_t p, uint32_t rbgs, uint8_t out[36])
{
    memset(out, 0, 36u);
    uint16_t total = 0u;
    const uint16_t n_rbg = gnb_rbg_count(bwp_size, bwp_start, p);
    for (uint16_t k = 0; k < n_rbg && k < 32u; k++) {
        if (!(rbgs & (1u << k))) continue;
        uint16_t n = 0; const uint16_t lo = gnb_rbg_bounds(bwp_size, bwp_start, p, k, &n);
        for (uint16_t i = lo; i < lo + n && i < 288u; i++) out[i / 8u] |= (uint8_t)(0x80u >> (i % 8u));
        total = (uint16_t)(total + n);
    }
    return total;
}
