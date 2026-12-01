/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_tbs.h - TS 38.214 section 5.1.3.2 transport block size
 * determination and TS 38.212 section 5.4.2.1 TBS_LBRM.
 *
 * 5.1.3.2 step 1: "The UE shall first determine the number of REs (NRE)
 * within the slot."
 *
 * 38.212 §5.4.2.1: "The bit sequence after encoding ... is written into
 * a circular buffer of length N_cb for the r-th coded block", bounded
 * via N_ref and TBS_LBRM.
 *
 * These are the exact standard procedures (the UE runs the same ones to
 * size a TB from the DCI). mac_sched.h's mac_tbs_compute is no longer a
 * separate approximation -- it delegates to mac_tbs_std_mcs1 below, so
 * there is one TBS computation in the DU and this is it.
 *
 * The RA-RNTI/P-RNTI transport-block scaling is the step-2
 * modification. TS 38.214 §5.1.3.2: "For the PDSCH assigned by a PDCCH
 * with DCI format 1_0 with CRC scrambled by P-RNTI, or RA-RNTI, MsgB-
 * RNTI, TBS determination follows the steps 1-4 with the following
 * modification in step 2: a scaling Ninfo = S × NRE × R × Qm is applied
 * in the calculation of Ninfo, where the scaling factor is determined
 * based on the TB scaling field in the DCI as in Table 5.1.3.2-2."
 *
 * mac_tbs_scale_ninfo below IS that modification, with Table 5.1.3.2-2
 * transcribed beside it. mac_tbs_std_bytes and mac_tbs_std_mcs1
 * deliberately do NOT apply it: they are the unscaled steps 1-4, which
 * is what a C-RNTI grant uses. A caller scheduling a RAR, a MsgB or a
 * paging PDSCH must put the same TB scaling field it writes into the
 * DCI through mac_tbs_scale_ninfo, because the UE sizes its transport
 * block from that field and a gNB that assumes S = 1 while signalling
 * anything else transmits a block the UE will not decode.
 *
 * As it stands the only DCI 1_0 sites that carry the field
 * (nfapi_dci_1_0_ra, called twice from oai_sched_ra.c for the RAR) write
 * tb_scaling = 0, so S = 1 and the unscaled result is the correct one
 * TODAY. That is a property of those call sites, not of this module.
 */
#ifndef GNB_MAC_TBS_H
#define GNB_MAC_TBS_H

#include <stdint.h>

/* Subcarriers in a resource block. TS 38.211 4.4.4.1: "A resource block
 * is defined as N^RB_sc = 12 consecutive subcarriers in the frequency
 * domain." Everything per-PRB counts from this, so it is named once
 * rather than written as a literal 12 at each site. */
#define MAC_SC_PER_PRB 12u

/* Steps 2-4 of section 5.1.3.2: TBS in BITS from Ninfo. rate_x2048 is
 * the code rate x 2048 (used for the R <= 1/4 branch of step 4). */
uint32_t mac_tbs_bits_from_ninfo(uint64_t ninfo, uint32_t rate_x2048);

/* The §5.1.3.2 step-2 scaling for a PDSCH scheduled by DCI format 1_0
 * with CRC scrambled by P-RNTI, RA-RNTI or MsgB-RNTI: returns
 * S x ninfo for the given 2-bit TB scaling field.
 *
 * TS 38.214 Table 5.1.3.2-2 "Scaling factor of Ninfo for P-RNTI,
 * RA-RNTI and MSGB-RNTI", every row of it:
 *
 *     TB scaling field   Scaling factor S
 *            00                 1
 *            01                 0.5
 *            10                 0.25
 *            11                 (the table's cell is empty)
 *
 * S is 2^-field for the three defined rows, so the scaling is a shift
 * and needs no rounding rule the clause does not give. Codepoint 11 has
 * no S at all: it is refused with 0 rather than assigned one, because
 * every value that could be invented for it sizes a transport block the
 * UE does not. */
uint64_t mac_tbs_scale_ninfo(uint64_t ninfo, uint8_t tb_scaling_field);

/* TBS in BYTES for the given modulation order, code rate (x1024), total
 * REs (already capped at 156/PRB and multiplied by n_PRB) and layers. */
uint32_t mac_tbs_std_bytes(uint8_t qm, uint32_t rate_x2048, uint32_t n_re,
                           uint8_t nof_layers);

/* TBS in BYTES for an MCS index of Table 5.1.3.1-1 (MCS table 1),
 * n_prb PRBs and n_re_per_prb REs per PRB (before the 156 cap). */
/* The TBS of MCS `mcs` in MCS table `table` (mac_sched.h: 0 Table
 * 5.1.3.1-1, 1 Table 5.1.3.1-2); mac_tbs_std_mcs1 is table 0. */
uint32_t mac_tbs_std(uint8_t table, uint8_t mcs, uint32_t n_prb, uint32_t n_re_per_prb,
                     uint8_t nof_layers);
uint32_t mac_tbs_std_mcs1(uint8_t mcs, uint32_t n_prb, uint32_t n_re_per_prb,
                          uint8_t nof_layers);

/* Smallest PRB count whose standard TBS carries `bytes`; 0 if none. */
/* N_RE' for one PRB. TS 38.214 5.1.3.2 step 1: "The UE shall first
 * determine the number of REs (NRE) within the slot. - A UE first
 * determines the number of REs allocated for PDSCH within a PRB (N'RE)
 * by":
 *
 *     N_RE' = N_sc_RB * N_symb_sh - N_DMRS_PRB - N_oh_PRB
 *
 * with N_sc_RB = 12. N_symb_sh is the allocated symbol count, N_DMRS_PRB
 * the DMRS REs per PRB in that allocation (12 per DMRS symbol on a
 * single-symbol-DMRS configuration with one CDM group carrying no data),
 * and N_oh_PRB the configured overhead (xOverhead: 0, 6, 12 or 18).
 *
 * The result is what the UE computes for the same allocation; a gNB that
 * assumes a number instead of deriving it sizes a different transport
 * block than the UE decodes the moment the DMRS pattern, the symbol
 * count or xOverhead changes. */
/* DMRS symbols in an allocation, counted from the very bitmap handed to
 * the PHY (dl_dmrs_symb_pos / ul_dmrs_symb_pos). Counting it here means
 * the TBS tracks the DMRS pattern instead of assuming one. */
static inline uint8_t mac_dmrs_symbols(uint16_t dmrs_symb_pos)
{
    uint8_t n = 0;
    for (unsigned i = 0; i < 14u; i++) if (dmrs_symb_pos & (1u << i)) n++;
    return n;
}

/* The same with the DM-RS REs one DM-RS symbol takes from the PRB
 * stated: N_DMRS^PRB of TS 38.214 5.1.3.2 "including the overhead of
 * the DM-RS CDM groups without data" -- six per group for
 * configuration type 1, four for type 2 (TS 38.211 7.4.1.1.2), so the
 * two groups without data of the default rows fill the twelve. */
static inline uint32_t mac_re_per_prb_dmrs(uint8_t n_symbols, uint8_t n_dmrs_symbols,
                                           uint8_t dmrs_re_per_symbol, uint8_t x_overhead)
{
    uint32_t re = MAC_SC_PER_PRB * (uint32_t)n_symbols;
    uint32_t dmrs = (uint32_t)dmrs_re_per_symbol * (uint32_t)n_dmrs_symbols;
    re = (re > dmrs) ? re - dmrs : 0u;
    re = (re > x_overhead) ? re - x_overhead : 0u;
    return (re > 156u) ? 156u : re;
}

static inline uint32_t mac_re_per_prb(uint8_t n_symbols, uint8_t n_dmrs_symbols,
                                      uint8_t x_overhead)
{
    return mac_re_per_prb_dmrs(n_symbols, n_dmrs_symbols, MAC_SC_PER_PRB, x_overhead);
}

uint32_t mac_prb_for_bytes_tab(uint8_t table, uint8_t mcs, uint32_t bytes,
                               uint32_t n_re_per_prb, uint8_t nof_layers);
uint32_t mac_prb_for_bytes_std(uint8_t mcs, uint32_t bytes,
                               uint32_t n_re_per_prb, uint8_t nof_layers);

/* TBS_LBRM for the carrier width, MCS table (0 = table 1 / Qm 6,
 * 1 = table 2 / Qm 8) and layer count. TS 38.212 §5.4.2.1: "let
 * N_cb = N if I_LBRM = 0 and N_cb = min(N, N_ref) otherwise" -- a
 * property of the carrier, computed once, not per grant.
 * The encoded bit sequence "is written into a circular buffer of length"
 * N_cb before rate matching.
 *
 * RETURNS BITS, despite the _bytes in the name: the FAPI field this
 * feeds is the size of the LBRM rate-matching buffer, which the
 * reference capture reports as 92200 for a 106 RB carrier, and 92200 is
 * the TBS in bits. The name is kept because it is the ABI several
 * translation units already call; the unit is stated here and at the
 * definition so the two cannot disagree silently. */
uint32_t mac_tbs_lbrm_bytes(uint16_t carrier_n_rb, uint8_t mcs_table,
                            uint8_t nof_layers);

#endif /* GNB_MAC_TBS_H */
