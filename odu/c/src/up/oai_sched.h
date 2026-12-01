/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched.h - the oai-pnf slot builder: assembles complete P7 bodies
 * (DL_TTI / UL_TTI / UL_DCI / TX_Data) for a slot FROM cell state and
 * per-UE state, driving the GENERATED PDU-body encoders (nfapi_pdu.h)
 * and DCI constructors (nfapi_dci.h). No golden bytes are emitted from
 * here; the golden captures live in the test suite as byte-equality
 * vectors that prove this builder is exact.
 *
 * The plan's contract with these builders - the record types and the
 * append forms the scheduler calls - is include/plan/plan_emit.h. This
 * header adds what only the O-DU process and the tests use: the whole-slot
 * build forms and the helpers the golden-frame tests reach into.
 *
 * Envelope dialect: OAI open-nFAPI P7 (docs/oai-pnf-interop-delta.md).
 * The message HEADER field order differs from SCF 222.10 (nfapi_p7.c),
 * so the DL_TTI/UL_TTI/UL_DCI/TX_Data envelope writers live here as the
 * oai-pnf variant. The PDU bodies inside are the SCF bodies nfapi_pdu.c
 * generates.
 */
#ifndef GNB_OAI_SCHED_H
#define GNB_OAI_SCHED_H

#include "plan/plan_emit.h"

/* -- whole-slot forms (the tests' golden frames) --------------------- */

/* The broadcast DL_TTI of one slot with its SIB1 TX_Data (the append form
 * is oai_sched_add_ssb_sib1). */
int oai_sched_build_ssb_sib1(const struct gnb_cell_params *c,
                             uint16_t sfn, uint16_t slot,
                             const uint8_t *sib1, uint32_t sib1_len,
                             struct oai_p7_msg *dl_tti,
                             uint8_t *tx_out, uint32_t tx_cap, uint32_t *tx_len);

/* PRACH occasion UL_TTI: arms the PNF preamble detector for the cell's
 * configured occasion. */
int oai_sched_build_prach(const struct gnb_cell_params *c,
                          uint16_t sfn, uint16_t slot,
                          struct oai_p7_msg *ul_tti);

int oai_sched_build_rar(const struct gnb_cell_params *c,
                        uint16_t sfn, uint16_t slot,
                        uint16_t ra_rnti, uint8_t preamble_index,
                        uint16_t timing_adv, uint16_t tc_rnti,
                        struct oai_p7_msg *dl_tti,
                        uint8_t *tx_out, uint32_t tx_cap, uint32_t *tx_len, uint8_t bi);

/* Msg3 PUSCH UL_TTI for the RAR grant (8 RB from RB 0, MCS 1, tda 0). */
int oai_sched_build_msg3_pusch(const struct gnb_cell_params *c,
                               uint16_t sfn, uint16_t slot, uint16_t tc_rnti,
                               struct oai_p7_msg *ul_tti);

int oai_sched_build_msg4(const struct gnb_cell_params *c,
                         uint16_t sfn, uint16_t slot, uint16_t tc_rnti,
                         const uint8_t crid[6],
                         const uint8_t *rrc_setup, uint32_t rrc_len, uint8_t k1,
                         struct oai_p7_msg *dl_tti,
                         uint8_t *tx_out, uint32_t tx_cap, uint32_t *tx_len);

/* -- connected mode ------------------------------------------------- */

/* UL grant for a connected UE: UL_DCI.request (PDCCH carrying DCI 0_0
 * scrambled by C-RNTI) at (dci_sfn, dci_slot) plus the matching UL_TTI
 * PUSCH allocation at (pusch_sfn, pusch_slot). rb_size PRBs from RB 0 at
 * MCS 0; harq_pid/ndi come from the per-UE UL HARQ state, so successive
 * grants present NEW data and the UE advances instead of retransmitting. */
int oai_sched_build_ul_grant(const struct gnb_cell_params *c,
                             uint16_t dci_sfn, uint16_t dci_slot,
                             uint16_t pusch_sfn, uint16_t pusch_slot,
                             uint16_t c_rnti, uint16_t rb_size,
                             uint8_t harq_pid, uint8_t ndi, uint8_t tpc,
                             struct oai_p7_msg *ul_dci,
                             struct oai_p7_msg *ul_tti);

/* -- exposed for the tests ------------------------------------------- */

/* Y_p,n itself, exposed for the tests. */
uint32_t oai_sched_uss_y(uint8_t coreset_id, uint16_t rnti, uint16_t slot);
/* CORESET#1 CCEs sharing resource elements with CORESET#0 (never used
 * by the UE-specific search space). */
uint64_t oai_sched_uss_conflict_cces(const struct gnb_cell_params *c);
/* The slot symbols the configured PRS resource is mapped to in (sfn, slot)
 * (TS 38.211 7.4.1.7.3; see oai_sched_prs_due). */
uint16_t oai_sched_prs_symbols(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot);
/* A PUCCH format-2 reception for a HARQ-ACK codebook alone (no CSI). */
int oai_sched_add_pucch_f2_harq(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                                uint16_t rnti, uint16_t hopping_id, uint16_t harq_bits,
                                uint8_t sr_bits);

/* A reservation in the bound DL map by (sfn, slot), and its free check. */
int oai_dl_prb_reserve(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                       uint16_t rb_start, uint16_t rb_size, uint16_t sym, const char *who);
int oai_dl_prb_is_free(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                       uint16_t rb_start, uint16_t rb_size, uint16_t sym);

/* Bit k (k = 0 first) of a UCI payload the OAI PHY decoded on a PUCCH
 * format 2/3/4: the PHY hands the decoded block as an integer whose
 * LOWEST bit is the LAST UCI bit -- little-endian bytes, the first UCI
 * bit at bit position len - 1. On the air (capture r, 2026-09-16): a
 * five-bit CSI part 1 of 0x0f for a UE logging "RI 1 CQI 15" -- RI bit
 * a0 = 0 at position 4, CQI a1..a4 = 1111 at positions 3..0 (TS 38.212
 * Table 6.3.1.1.2-7 order, each field MSB first). Reading bit k at byte
 * k/8 bit k%8 turned that report into RI 2, CQI 14. */
static inline uint8_t oai_uci_bit(const uint8_t *payload, uint16_t len, uint16_t k)
{
    if (!payload || k >= len || len > 64u) return 0u;
    uint64_t v = 0;
    for (unsigned i = 0; i < (len + 7u) / 8u; i++) v |= (uint64_t)payload[i] << (8u * i);
    return (uint8_t)((v >> (len - 1u - k)) & 1u);
}

#endif /* GNB_OAI_SCHED_H */
