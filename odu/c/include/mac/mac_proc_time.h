/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_proc_time.h - UE PDSCH processing procedure time, TS 38.214
 * V19.4.0 clause 5.3.
 *
 * The spec writes the requirement as
 *
 *     T_proc,1 = (N1 + d_1,1 + d_2 + d_3)(2048 + 144) * kappa * 2^-mu * T_C + T_ext
 *
 * and (2048 + 144) * kappa * 2^-mu * T_C is exactly ONE OFDM symbol at
 * numerology mu. So T_proc,1 is (N1 + d_1,1 + d_2 + d_3) SYMBOLS, and the
 * whole calculation can be done in symbols without ever touching T_C.
 * That is why nothing here deals in seconds.
 *
 * This exists because the scheduler's k1 floor used to be the constant
 * 3, attributed to this clause but not derived from it -- 3 is our
 * PEER's capability (OAI fixes NR_UE_CAPABILITY_SLOT_RX_TO_TX = 3 and
 * asserts fatally below it), not the spec minimum. Deriving the spec
 * minimum here means a change of numerology, DMRS pattern or PUCCH
 * position moves it, instead of silently invalidating a comment.
 */
#ifndef GNB_MAC_PROC_TIME_H
#define GNB_MAC_PROC_TIME_H

#include <stdint.h>

/* N1 is a whole number of symbols for capability 1 but not for
 * capability 2 (Table 5.3-2 gives 4.5 at mu = 1), so N1 is carried in
 * HALF symbols throughout and only divided out at the end. */
#define MAC_N1_HALF_SYMBOL 2u

/* TS 38.214 Table 5.3-1, PDSCH processing capability 1: N1 [symbols].
 *
 *   mu   dmrs-AdditionalPosition = 'pos0'   otherwise
 *    0                 8                      N1,0
 *    1                10                       13
 *    2                17                       20
 *    3                20                       24
 *    5                80                       96
 *    6               160                      192
 *
 * There is no mu = 4 row. The mu = 5 and mu = 6 rows (480 and 960 kHz)
 * are in the Release 19 table and were missing from this transcription,
 * so those numerologies returned 0 -- no processing time at all, and a
 * k1 floor of one slot.
 *
 * The right-hand column also covers the case where NONE of the
 * dmrs-AdditionalPosition parameters is configured -- the table says so
 * explicitly -- which is the configuration this cell runs.
 *
 * N1,0 is not a constant: per clause 5.3, if the PDSCH DM-RS position
 * l1 is 12 then N1,0 = 14, otherwise N1,0 = 13.
 *
 * dmrs_add_pos0  non-zero when dmrs-AdditionalPosition is 'pos0'.
 * l1_is_12       non-zero when the DM-RS position l1 is symbol 12; only
 *                consulted for the mu = 0 / non-pos0 cell.
 */
static inline uint16_t mac_pdsch_n1_cap1_half(uint8_t mu, int dmrs_add_pos0,
                                              int l1_is_12)
{
    /* TS 38.214 Table 5.3-1, N1 in symbols, indexed by mu 0..6. The
     * table has no mu = 4 row, so that slot is 0 and refused below,
     * exactly like an out-of-range mu.
     *   pos0     8, 10, 17, 20, -, 80, 160
     *   non-pos0 N1,0, 13, 20, 24, -, 96, 192   -- the mu=0 cell is the
     *            SYMBOL N1,0, not a number, which is why [0] is unused
     *            here and the mu==0 case is computed below. */
    static const uint8_t pos0[7]    = { 8u, 10u, 17u, 20u, 0u,  80u, 160u };
    static const uint8_t nonpos0[7] = { 0u, 13u, 20u, 24u, 0u,  96u, 192u };
    if (mu > 6u || mu == 4u) return 0u;
    if (dmrs_add_pos0) return (uint16_t)pos0[mu] * MAC_N1_HALF_SYMBOL;
    if (mu == 0u) return (uint16_t)(l1_is_12 ? 14u : 13u) * MAC_N1_HALF_SYMBOL;
    return (uint16_t)nonpos0[mu] * MAC_N1_HALF_SYMBOL;
}

/* TS 38.214 Table 5.3-2, PDSCH processing capability 2: N1 [symbols],
 * 3 / 4.5 / 9 for mu = 0 / 1 / 2, the last frequency-range 1 only.
 * There is no mu = 3 row.
 *
 * Capability 2 is NOT reached by supporting it. Clause 5.3: "For a UE
 * that supports capability 2 on a given cell, the processing time
 * according to UE processing capability 2 is applied if the high layer
 * parameter processingType2Enabled in PDSCH-ServingCellConfig is
 * configured for the cell and set to 'enable'." We do not configure it,
 * so capability 1 applies to every UE regardless of what any UE
 * reports. Provided here so that enabling it later is a config change
 * rather than a new table. Returns 0 for an undefined mu. */
static inline uint16_t mac_pdsch_n1_cap2_half(uint8_t mu)
{
    static const uint16_t half[3] = { 6u, 9u, 18u };   /* 3, 4.5, 9 */
    return (mu < 3u) ? half[mu] : 0u;
}

/* TS 38.214 clause 5.3, d_1,1 for PDSCH mapping type A: "if the last
 * symbol of PDSCH is on the i-th symbol of the slot where i < 7, then
 * d_1,1 = 7 - i, otherwise d_1,1 = 0".
 *
 * last_symbol is i, zero-based within the slot. */
static inline uint8_t mac_pdsch_d11_type_a(uint8_t last_symbol)
{
    return (last_symbol < 7u) ? (uint8_t)(7u - last_symbol) : 0u;
}

/* TS 38.214 clause 5.3, d_1,1 for PDSCH mapping type B, capability 1,
 * as a function of the allocated symbol count L:
 *
 *   L >= 7          d_1,1 = 0
 *   4 <= L <= 6     d_1,1 = 7 - L
 *   L == 3          d_1,1 = 3 + min(d, 1)
 *   L == 2          d_1,1 = 3 + d
 *
 * where d is the number of symbols the scheduling PDCCH and the
 * scheduled PDSCH overlap. */
static inline uint8_t mac_pdsch_d11_type_b(uint8_t n_symbols, uint8_t pdcch_overlap)
{
    if (n_symbols >= 7u) return 0u;
    if (n_symbols >= 4u) return (uint8_t)(7u - n_symbols);
    if (n_symbols == 3u) return (uint8_t)(3u + (pdcch_overlap ? 1u : 0u));
    return (uint8_t)(3u + pdcch_overlap);
}

/* Smallest k1, in SLOTS, that satisfies T_proc,1.
 *
 * The UE must get (N1 + d_1,1 + d_2 + d_3) symbols between the end of
 * the PDSCH and the first symbol of the PUCCH carrying its HARQ-ACK.
 * With the PDSCH ending on symbol `pdsch_last_symbol` of slot n and the
 * PUCCH starting on symbol `pucch_first_symbol` of slot n + k1, the gap
 * is
 *
 *     k1 * symbols_per_slot - (pdsch_last_symbol + 1) + pucch_first_symbol
 *
 * so k1 is that requirement rearranged and rounded up. Everything is in
 * half symbols until the final division.
 *
 * Returns 0 if the geometry is degenerate (no slot length).
 */
static inline uint8_t mac_pdsch_min_k1_slots(uint16_t n1_half, uint8_t d11,
                                             uint8_t d2, uint8_t d3,
                                             uint8_t pdsch_last_symbol,
                                             uint8_t pucch_first_symbol,
                                             uint8_t symbols_per_slot)
{
    if (symbols_per_slot == 0u) return 0u;
    const int32_t need_half = (int32_t)n1_half +
        (int32_t)(d11 + d2 + d3) * (int32_t)MAC_N1_HALF_SYMBOL;
    const int32_t offset_half = ((int32_t)pdsch_last_symbol + 1 -
                                 (int32_t)pucch_first_symbol) *
                                (int32_t)MAC_N1_HALF_SYMBOL;
    const int32_t slot_half = (int32_t)symbols_per_slot * (int32_t)MAC_N1_HALF_SYMBOL;
    int32_t num = need_half + offset_half;
    if (num <= 0) return 1u;                       /* one slot is the floor */
    const int32_t k1 = (num + slot_half - 1) / slot_half;   /* ceil */
    return (uint8_t)(k1 < 1 ? 1 : k1);
}

#endif /* GNB_MAC_PROC_TIME_H */
