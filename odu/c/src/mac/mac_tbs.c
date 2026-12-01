/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_tbs.c - TS 38.214 section 5.1.3.2 transport block size
 * determination (PDSCH; PUSCH per section 6.1.4.2 is the same
 * procedure) and TS 38.212 section 5.4.2.1 TBS_LBRM.
 *
 * 5.1.3.2 opens on the two-codeword case -- "In case the higher layer
 * parameter maxNrofCodeWordsScheduledByDCI in PDSCH-config indicates
 * that two codeword transmission is enabled, then one of the two
 * transport blocks is disabled by DCI format 1_1 or 1_3 if IMCS = 26
 * and if rvid = 1 for the corresponding transport block". Each block is
 * sized on its own MCS and layers over the shared allocation, so the
 * caller runs the procedure below once per enabled block (plan_dl.c).
 *
 * 38.212 §5.4.2.1: "The bit sequence after encoding ... is written into
 * a circular buffer of length N_cb for the r-th coded block", with
 * N_cb bounded by N_ref derived from TBS_LBRM.
 *
 * This is the standard procedure the UE runs to size a TB from the DCI,
 * so the gNB must compute exactly the same value: Ninfo -> quantised
 * Ninfo' -> lookup in Table 5.1.3.2-1 (Ninfo <= 3824) or the
 * closed-form CRC/segment-aware size (Ninfo > 3824).
 */
#include "mac/mac_tbs.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"
#include "mac/mac_sched.h"

#include <math.h>

/* TS 38.214 Table 5.1.3.2-1: TBS for Ninfo <= 3824. */
static const uint16_t k_tbs_table[93] = {
      24,   32,   40,   48,   56,   64,   72,   80,   88,   96,  104,  112,  120,  128,
     136,  144,  152,  160,  168,  176,  184,  192,  208,  224,  240,  256,  272,  288,
     304,  320,  336,  352,  368,  384,  408,  432,  456,  480,  504,  528,  552,  576,
     608,  640,  672,  704,  736,  768,  808,  848,  888,  928,  984, 1032, 1064, 1128,
    1160, 1192, 1224, 1256, 1288, 1320, 1352, 1416, 1480, 1544, 1608, 1672, 1736, 1800,
    1864, 1928, 2024, 2088, 2152, 2216, 2280, 2408, 2472, 2536, 2600, 2664, 2728, 2792,
    2856, 2976, 3104, 3240, 3368, 3496, 3624, 3752, 3824
};

static uint32_t floor_log2(uint64_t v)
{
    uint32_t r = 0;
    while (v >>= 1) r++;
    return r;
}

/* Steps 2-4 of section 5.1.3.2: from the intermediate number of
 * information bits Ninfo, derive the TBS in bits. R = code rate x 1024. */
uint32_t mac_tbs_bits_from_ninfo(uint64_t ninfo, uint32_t rate_x2048)
{
    if (ninfo <= 3824u) {
        /* Step 3: n = max(3, floor(log2(Ninfo)) - 6);
         * Ninfo' = max(24, 2^n * floor(Ninfo / 2^n)); TBS = smallest table
         * entry >= Ninfo'. */
        uint32_t n = floor_log2(ninfo);
        n = (n > 6u) ? (n - 6u) : 0u;
        if (n < 3u) n = 3u;
        uint64_t np = ((ninfo >> n) << n);
        if (np < 24u) np = 24u;
        for (int i = 0; i < 93; i++) {
            if (k_tbs_table[i] >= np) return k_tbs_table[i];
        }
        return 3824u;
    }
    /* Step 4: n = floor(log2(Ninfo - 24)) - 5;
     * Ninfo' = max(3840, 2^n * round((Ninfo - 24) / 2^n)). */
    uint32_t n = floor_log2(ninfo - 24u);
    n = (n > 5u) ? (n - 5u) : 0u;
    uint64_t np = ((ninfo - 24u) + (1ull << (n - 1u))) >> n; /* round */
    np <<= n;
    if (np < 3840u) np = 3840u;
    uint64_t tbs;
    if (rate_x2048 <= 512u) {
        /* R <= 1/4: C = ceil((Ninfo' + 24) / 3816); TBS = 8*C*ceil((Ninfo'+24)/(8C)) - 24 */
        uint64_t C = (np + 24u + 3815u) / 3816u;
        tbs = 8u * C * ((np + 24u + 8u * C - 1u) / (8u * C)) - 24u;
    } else if (np > 8424u) {
        uint64_t C = (np + 24u + 8423u) / 8424u;
        tbs = 8u * C * ((np + 24u + 8u * C - 1u) / (8u * C)) - 24u;
    } else {
        tbs = 8u * ((np + 24u + 7u) / 8u) - 24u;
    }
    return (uint32_t)tbs;
}

/* The §5.1.3.2 step-2 modification for a PDSCH scheduled by DCI format
 * 1_0 with CRC scrambled by P-RNTI, RA-RNTI or MsgB-RNTI. Table
 * 5.1.3.2-2 is transcribed row by row in mac_tbs.h; the three defined
 * codepoints are exactly S = 2^-field, so the scaling is a shift and
 * needs no rounding rule the clause does not supply. Codepoint 11 has
 * an empty cell in that table -- no scaling factor at all -- so it is
 * refused with 0 rather than given an invented one. */
uint64_t mac_tbs_scale_ninfo(uint64_t ninfo, uint8_t tb_scaling_field)
{
    switch (tb_scaling_field) {
    case 0u: return ninfo;          /* S = 1    */
    case 1u: return ninfo >> 1;     /* S = 0.5  */
    case 2u: return ninfo >> 2;     /* S = 0.25 */
    default: return 0;              /* 11: no value in Table 5.1.3.2-2 */
    }
}

uint32_t mac_tbs_std_bytes(uint8_t qm, uint32_t rate_x2048, uint32_t n_re,
                           uint8_t nof_layers)
{
    if (n_re == 0 || nof_layers == 0 || rate_x2048 == 0) return 0;
    /* Step 2: Ninfo = N_RE * R * Qm * v (R as a fraction of 2048). */
    uint64_t ninfo = ((uint64_t)n_re * (uint64_t)rate_x2048 *
                      (uint64_t)qm * (uint64_t)nof_layers) >> 11;
    return mac_tbs_bits_from_ninfo(ninfo, rate_x2048) / 8u;
}

uint32_t mac_tbs_std(uint8_t table, uint8_t mcs, uint32_t n_prb, uint32_t n_re_per_prb,
                     uint8_t nof_layers)
{
    const struct mac_mcs_entry *e = mac_mcs_entry_tab(table, mcs);
    if (!e || e->rate_x2048 == 0 || n_prb == 0) return 0;
    /* Step 1: N_RE = min(156, N_RE') * n_PRB. */
    uint32_t nre = (n_re_per_prb > 156u) ? 156u : n_re_per_prb;
    return mac_tbs_std_bytes(e->qm, e->rate_x2048, nre * n_prb, nof_layers);
}

uint32_t mac_tbs_std_mcs1(uint8_t mcs, uint32_t n_prb, uint32_t n_re_per_prb,
                          uint8_t nof_layers)
{
    return mac_tbs_std(0u, mcs, n_prb, n_re_per_prb, nof_layers);
}

uint32_t mac_prb_for_bytes_tab(uint8_t table, uint8_t mcs, uint32_t bytes,
                               uint32_t n_re_per_prb, uint8_t nof_layers)
{
    if (bytes == 0) return 0;
    for (uint32_t n = 1; n <= 275u; n++) {
        if (mac_tbs_std(table, mcs, n, n_re_per_prb, nof_layers) >= bytes) return n;
    }
    return 0;
}

uint32_t mac_prb_for_bytes_std(uint8_t mcs, uint32_t bytes,
                               uint32_t n_re_per_prb, uint8_t nof_layers)
{
    return mac_prb_for_bytes_tab(0u, mcs, bytes, n_re_per_prb, nof_layers);
}

/* TS 38.212 section 5.4.2.1 bounds the circular buffer by TBS_LBRM:
 * "let N_cb = N if I_LBRM = 0 and N_cb = min(N, N_ref) otherwise",
 * N_ref being derived from TBS_LBRM. Computed for the carrier, not per
 * grant.
 *
 * §5.4.2.1 fixes every input. Table 5.4.2.1-1 "Value of n_PRB,LBRM",
 * transcribed in full -- maximum PRBs across all configured BWPs of the
 * carrier -> n_PRB,LBRM: "Less than 33" -> 32; "33 to 66" -> 66;
 * "67 to 107" -> 107; "108 to 135" -> 135; "136 to 162" -> 162;
 * "163 to 217" -> 217; "Larger than 217" -> 273. The loop below picks
 * the smallest band bound that is at least the carrier width, which is
 * that table read as ranges.
 *
 * The rest, also verbatim: "maximum coding rate of 948/1024";
 * "N_RE = 156 n_PRB"; and for the modulation order, "if the higher
 * layer parameter mcs-Table ... is set to 'qam256', maximum modulation
 * order Qm = 8 is assumed for UL-SCH; otherwise a maximum modulation
 * order Qm = 6 is assumed for UL-SCH". mcs_table here is the table
 * INDEX from zero: 0 = the 64QAM table (Qm 6), 1 = the qam256 table
 * (Qm 8).
 *
 * TBS_LBRM is then the TBS for those inputs and nof_layers layers via
 * TS 38.214 section 5.1.3.2, whose step 1 is "The UE shall first
 * determine the number of REs (NRE) within the slot" -- already
 * answered here by the 156 n_PRB above, so only steps 2-4 remain and
 * mac_tbs_bits_from_ninfo runs them. */
uint32_t mac_tbs_lbrm_bytes(uint16_t carrier_n_rb, uint8_t mcs_table,
                            uint8_t nof_layers)
{
    static const uint16_t nprb_lbrm[7] = {32, 66, 107, 135, 162, 217, 273};
    uint16_t n = 273;
    for (int i = 0; i < 7; i++) {
        if (nprb_lbrm[i] >= carrier_n_rb) { n = nprb_lbrm[i]; break; }
    }
    uint8_t qm = (mcs_table == 1) ? 8u : 6u;
    /* The FAPI field is the size of the LBRM rate-matching buffer,
     * which is TBS_LBRM in BITS (the reference capture reports 92200
     * for a 106 RB carrier: TBS_LBRM = 92200 bits for N_RB,LBRM=107,
     * Qm 6, R 948/1024, 1 layer). Return the bit count. */
    /* R 948/1024, the table's highest rate, x 2048. */
    uint64_t ninfo = ((uint64_t)(156u * (uint32_t)n) * 1896ull *
                      (uint64_t)qm * (uint64_t)nof_layers) >> 11;
    return mac_tbs_bits_from_ninfo(ninfo, 1896u);
}
