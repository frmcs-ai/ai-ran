/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_prach_cfg.h - PRACH occasions derived from
 * prach-ConfigurationIndex, TS 38.211 V19.4.0 clause 6.3.3.2: "Random
 * access preambles can only be transmitted in the time resources
 * obtained from Tables 6.3.3.2-2 to 6.3.3.2-4", the applicable table
 * being "given by the higher-layer parameter prach-ConfigurationIndex".
 *
 * The scheduler used to arm PRACH at a hardcoded "slot 19 of every odd
 * frame". That happens to be exactly what configuration index 98
 * produces, so it worked -- but nothing connected the two. Change
 * prach-ConfigurationIndex in the cell YAML and the PHY moves its
 * detection window (the index is forwarded to it in CONFIG.request)
 * while the MAC keeps arming slot 19. Random access then fails
 * completely, with no counter saying why.
 *
 * Everything here is derived from the configured index instead. The
 * table itself is GENERATED from the specification text -- see
 * tools/spec-fetch/gen-prach-table.py -- because one mistyped row out
 * of 256 produces a cell that silently cannot admit UEs.
 */
#ifndef GNB_MAC_PRACH_CFG_H
#define GNB_MAC_PRACH_CFG_H

#include <stdint.h>

/* Preamble formats as Table 6.3.3.2-3 names them. The A/B pairs are
 * single table entries, not two formats. TS 38.211 6.3.3.2: "Random
 * access preambles can only be transmitted in the time resources
 * obtained from Tables 6.3.3.2-2 to 6.3.3.2-4", and a format given as
 * A1/B1, A2/B2 or A3/B3 uses the B variant for the
 * LAST occasion in a slot and the A variant otherwise. */
enum mac_prach_format {
    MAC_PRACH_FMT_0 = 0, MAC_PRACH_FMT_1, MAC_PRACH_FMT_2, MAC_PRACH_FMT_3,
    MAC_PRACH_FMT_A1, MAC_PRACH_FMT_A2, MAC_PRACH_FMT_A3,
    MAC_PRACH_FMT_B1, MAC_PRACH_FMT_B2, MAC_PRACH_FMT_B3, MAC_PRACH_FMT_B4,
    MAC_PRACH_FMT_C0, MAC_PRACH_FMT_C2,
    MAC_PRACH_FMT_A1_B1, MAC_PRACH_FMT_A2_B2, MAC_PRACH_FMT_A3_B3,
};

/* One row of TS 38.211 Table 6.3.3.2-3. */
struct mac_prach_cfg {
    uint8_t  format;        /* enum mac_prach_format                     */
    uint8_t  x;             /* frame periodicity: n_f mod x == y         */
    uint8_t  y;             /* frame offset                              */
    uint8_t  y_multi;       /* the row lists more frame offsets than y   */
    uint64_t slot_mask;     /* bit s set: FR1 subframe s / FR2 60 kHz slot s carries PRACH */
    uint8_t  start_symbol;  /* first symbol of the first occasion        */
    uint8_t  n_slots;       /* PRACH slots within a subframe (FR1) or a 60 kHz slot (FR2); 0 = n/a */
    uint8_t  n_occasions;   /* time-domain occasions per slot (0 = n/a)  */
    uint8_t  duration;      /* N_dur, in symbols                         */
};

/* Table 6.3.3.2-2, FR1 paired spectrum / supplementary uplink, Table
 * 6.3.3.2-3, FR1 unpaired spectrum, and Table 6.3.3.2-4, FR2 unpaired
 * spectrum. Generated; do not edit. */
extern const struct mac_prach_cfg mac_prach_table_fr1_fdd[256];
extern const struct mac_prach_cfg mac_prach_table_fr1_tdd[256];
extern const struct mac_prach_cfg mac_prach_table_fr2_tdd[256];

/* The configured row. Never NULL: the index is a uint8_t and the table
 * covers the whole range. */
static inline const struct mac_prach_cfg *mac_prach_cfg_get(uint8_t index)
{
    return &mac_prach_table_fr1_tdd[index];
}

/* The configured row of the cell's frequency range and duplex: TS 38.211
 * 6.3.3.2, "the applicable table is obtained from Tables 6.3.3.2-2 to
 * 6.3.3.2-4" - 6.3.3.2-2 for FR1 paired spectrum, 6.3.3.2-3 for FR1
 * unpaired, 6.3.3.2-4 for FR2 unpaired. (A paired cell read the unpaired
 * table: its occasions were another row's.) */
static inline const struct mac_prach_cfg *mac_prach_cfg_get_fr(uint8_t index, int fr2, int paired)
{
    if (fr2) return &mac_prach_table_fr2_tdd[index];
    return paired ? &mac_prach_table_fr1_fdd[index] : &mac_prach_table_fr1_tdd[index];
}

/* n_slot^RA -- which slot of the subframe carries PRACH, TS 38.211
 * 6.3.3.2 verbatim:
 *
 *   "if delta_RA in {30, 120 kHz} and either of 'Number of PRACH slots
 *    within a subframe' in Tables 6.3.3.2-2 to 6.3.3.2-3 [...] is equal
 *    to 1, then n_slot^RA = 1, otherwise n_slot^RA in {0,1}"
 *
 *   "if delta_RA in {1.25, 5, 15, 60 kHz}, then n_slot^RA = 0"
 *
 * A third branch, also verbatim: "if delta_RA in {480, 960 kHz} and
 * - the 'Number of PRACH slots within a 60 kHz slot' in Table 6.3.3.2-4
 * is equal to 1, then n_slot^RA = 7 for delta_RA = 480 kHz and
 * n_slot^RA = 15 for delta_RA = 960 kHz, or - the 'Number of PRACH
 * slots within a 60 kHz slot' in Table 6.3.3.2-4 is equal to 2, then
 * n_slot^RA in {3,7} for delta_RA = 480 kHz and n_slot^RA in {7,15}
 * for delta_RA = 960 kHz".
 *
 * EVERY input to that branch comes from Table 6.3.3.2-4, which is FR2-2
 * and is not held by this module -- mac_prach_cfg_get reads Table
 * 6.3.3.2-3 for every index, so c->n_slots is an FR1 row's value and
 * says nothing about 60 kHz slots.
 *
 * mu_prach 5 and 6 used to fall into the "n_slot = 0" answer below.
 * That is wrong twice over: n_slot^RA is 7 or 15 there, never 0, and
 * the number it would have been derived from belongs to a different
 * frequency range. They now return 0 -- no slot of the subframe carries
 * an occasion -- so mac_prach_is_occasion answers "no" everywhere
 * rather than arming a slot the PHY is not listening on. Neither
 * outcome admits a UE; the difference is that a cell which never arms
 * PRACH looks like a cell which never arms PRACH, while one that arms
 * slot 0 of a 480 kHz carrier looks like it is working. The fix is the
 * missing table, not a branch here.
 *
 * Returns a bitmap over the slots of the subframe, so "both" is
 * expressible, and 0 means "this module cannot place the occasion".
 * mu_prach is the PRACH subcarrier spacing configuration
 * (0 = 15 kHz, 1 = 30 kHz, 2 = 60, 3 = 120, 5 = 480, 6 = 960). */
static inline uint8_t mac_prach_slot_mask(const struct mac_prach_cfg *c,
                                          uint8_t mu_prach)
{
    if (!c) return 0u;
    /* 480 / 960 kHz need Table 6.3.3.2-4. Refuse rather than guess. */
    if (mu_prach == 5u || mu_prach == 6u) return 0u;
    if (mu_prach != 1u && mu_prach != 3u) return 0x1u;   /* n_slot = 0 */
    return (c->n_slots == 1u) ? 0x2u                      /* n_slot = 1 */
                              : 0x3u;                     /* both       */
}

/* Does (sfn, slot) carry a PRACH occasion?
 *
 * The tables number subframes assuming 15 kHz for FR1 (TS 38.211
 * 6.3.3.2: "For the purpose of slot numbering in the tables, the
 * following subcarrier spacing shall be assumed: 15 kHz for FR1"), so
 * the subframe is 1 ms and `slot` is converted to it through the
 * numerology rather than compared directly.
 *
 * mu is the numerology of the slot clock; mu_prach that of the PRACH.
 */
static inline int mac_prach_is_occasion(const struct mac_prach_cfg *c,
                                        uint16_t sfn, uint8_t slot,
                                        uint8_t mu, uint8_t mu_prach, int fr2)
{
    if (!c || c->x == 0u || c->y_multi) return 0;
    if ((sfn % c->x) != c->y) return 0;
    if (fr2) {
        /* TS 38.211 6.3.3.2: "For the purpose of slot numbering in the
         * tables, the following subcarrier spacing shall be assumed: ...
         * 60 kHz for FR2 and FR2-NTN" - the table's slot is a 60 kHz slot,
         * two of the cell's at 120 kHz, the cell's own at 60 kHz. Then, as
         * for FR1, "if delta_RA in {30, 120 kHz} and ... 'Number of PRACH
         * slots within a 60 kHz slot' in Table 6.3.3.2-4 is equal to 1,
         * then n_slot^RA = 1, otherwise n_slot^RA in {0,1}"; "if delta_RA
         * in {1.25, 5, 15, 60 kHz}, then n_slot^RA = 0". A 60 kHz PRACH on
         * a 120 kHz cell spans two of the cell's slots, which the per-slot
         * PRACH PDU does not express: refused, not guessed. */
        if (mu < 2u || mu > 3u) return 0;
        const uint8_t slot60 = (uint8_t)(slot >> (mu - 2u));
        if (slot60 > 39u || !((c->slot_mask >> slot60) & 1u)) return 0;
        if (mu_prach == 3u) {
            if (mu == 2u) return 0;
            return c->n_slots == 1u ? (slot & 1u) : 1;
        }
        if (mu_prach == 2u) return mu == 2u;
        return 0;
    }
    const uint8_t slots_per_subframe = (uint8_t)(1u << mu);
    const uint8_t subframe = (uint8_t)(slot / slots_per_subframe);
    if (subframe > 9u) return 0;
    if (!((c->slot_mask >> subframe) & 1u)) return 0;
    const uint8_t within = (uint8_t)(slot % slots_per_subframe);
    return (mac_prach_slot_mask(c, mu_prach) >> within) & 1u;
}

/* Occasions in a PRACH slot. The table prints '-' where the column does
 * not apply to the format; those rows carry a single occasion. */
static inline uint8_t mac_prach_occasions(const struct mac_prach_cfg *c)
{
    return (c && c->n_occasions) ? c->n_occasions : 1u;
}

/* Table 6.3.3.2-3's preamble format as the nFAPI PRACH PDU numbers it.
 *
 * Values verified against the peer that consumes them -- OAI's
 * nr_prach.c switch: 0..3 are the long (L=839) formats, then
 * 4 = A1, 5 = A2, 6 = A3, 7 = B1, 8 = B4, 9 = C0, 10 = C2.
 *
 * Two limits worth stating rather than discovering:
 *
 *  - B2 and B3 have no value in that switch; the peer asserts on them,
 *    so they are refused here instead of being sent and crashing it.
 *  - the A/B combined rows (A1/B1, A2/B2, A3/B3) map to their A
 *    variant. TS 38.211 6.3.3.2 -- whose Table 6.3.3.2-3 is "given by
 *    the higher-layer parameter prach-ConfigurationIndex, or by
 *    msgA-PRACH-ConfigurationIndex if configured" -- uses the B format
 *    for the LAST occasion
 *    in a slot and A for the others, but one PRACH PDU carries ONE
 *    format field for the whole slot, so the majority format is the
 *    only faithful choice available at this interface.
 *
 * Returns -1 for a format this peer cannot accept. */
static inline int mac_prach_nfapi_format(uint8_t fmt)
{
    switch (fmt) {
    case MAC_PRACH_FMT_0:  return 0;
    case MAC_PRACH_FMT_1:  return 1;
    case MAC_PRACH_FMT_2:  return 2;
    case MAC_PRACH_FMT_3:  return 3;
    case MAC_PRACH_FMT_A1: case MAC_PRACH_FMT_A1_B1: return 4;
    case MAC_PRACH_FMT_A2: case MAC_PRACH_FMT_A2_B2: return 5;
    case MAC_PRACH_FMT_A3: case MAC_PRACH_FMT_A3_B3: return 6;
    case MAC_PRACH_FMT_B1: return 7;
    case MAC_PRACH_FMT_B4: return 8;
    case MAC_PRACH_FMT_C0: return 9;
    case MAC_PRACH_FMT_C2: return 10;
    default: return -1;          /* B2, B3: unsupported by this peer */
    }
}

/* N_RB^RA -- the PRACH allocation expressed in RESOURCE BLOCKS OF THE
 * PUSCH numerology, TS 38.211 Table 6.3.3.2-1. Verbatim rows:
 *
 *   L_RA  df_RA   df_PUSCH   N_RB^RA   k_bar
 *    839   1.25      15         6        7
 *    839   1.25      30         3        1
 *    839   1.25      60         2      133
 *    839      5      15        24       12
 *    839      5      30        12       10
 *    839      5      60         6        7
 *    139     15      15        12        2
 *    139     15      30         6        2
 *    139     15      60         3        2
 *    139     30      15        24        2
 *    139     30      30        12        2
 *    139     30      60         6        2
 *    139     60      60        12        2
 *    139     60     120         6        2
 *    139    120      60        24        2
 *    139    120     120        12        2
 *    139    120     480         3        1
 *    139    120     960         2       23
 *    139    480     120        48        2
 *    139    480     480        12        2
 *    139    480     960         6        2
 *
 * (The last four rows were missing from this transcription, which
 * nevertheless described itself as verbatim; the 480 kHz PRACH block in
 * particular had no entry at all.)
 *
 * mu_prach / mu_pusch are subcarrier-spacing CONFIGURATIONS
 * (0 = 15 kHz, 1 = 30, 2 = 60, 3 = 120, 5 = 480, 6 = 960), not
 * kilohertz. long_seq selects L_RA = 839 over 139.
 *
 * Returns 0 for a combination the table does not support -- which is a
 * misconfiguration, not a width of zero, and callers must treat it as
 * such rather than reserving nothing. */
static inline uint8_t mac_prach_rb_width(int long_seq,
                                         uint8_t mu_prach, uint8_t mu_pusch)
{
    if (long_seq) {
        /* Only the 1.25 and 5 kHz PRACH spacings pair with L_RA = 839;
         * they have no mu configuration, so they are not derivable from
         * mu_prach and are out of scope for this cell. */
        return 0u;
    }
    switch (mu_prach) {
    case 0: /* 15 kHz */
        return (mu_pusch == 0) ? 12u : (mu_pusch == 1) ? 6u
             : (mu_pusch == 2) ? 3u : 0u;
    case 1: /* 30 kHz */
        return (mu_pusch == 0) ? 24u : (mu_pusch == 1) ? 12u
             : (mu_pusch == 2) ? 6u : 0u;
    case 2: /* 60 kHz */
        return (mu_pusch == 2) ? 12u : (mu_pusch == 3) ? 6u : 0u;
    case 3: /* 120 kHz */
        return (mu_pusch == 2) ? 24u : (mu_pusch == 3) ? 12u
             : (mu_pusch == 5) ? 3u  : (mu_pusch == 6) ? 2u : 0u;
    case 5: /* 480 kHz */
        return (mu_pusch == 3) ? 48u : (mu_pusch == 5) ? 12u
             : (mu_pusch == 6) ? 6u : 0u;
    default:
        return 0u;
    }
}

#endif /* GNB_MAC_PRACH_CFG_H */
