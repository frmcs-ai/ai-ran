/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched_internal.h - what the oai-pnf slot builder's files share
 * with each other and with nothing else: the radio profile, the bound
 * per-slot state, the N_RE / MCS / LDPC helpers and the CORESET#0 /
 * CORESET#1 PDCCH and PDSCH PDU builders defined in oai_sched.c. The
 * public interface is oai_sched.h.
 */
#ifndef GNB_OAI_SCHED_INTERNAL_H
#define GNB_OAI_SCHED_INTERNAL_H

#include <stddef.h>
#include <stdint.h>
#include "oai_sched.h"
#include "nfapi/nfapi_pdu.h"
#include "sched/gnb_prbgrid.h"
#include "sched/gnb_radio_cfg.h"

/* The CSI-RS bandwidth the UE measures over. TS 38.331 CSI-FrequencyOccupation
 * nrofRBs: "Number of PRBs across which this CSI resource spans. Only
 * multiples of 4 are allowed. The smallest configurable number is the minimum
 * of 24 and the width of the associated BWP. If the configured value is larger
 * than the width of the corresponding BWP, the UE shall assume that the actual
 * CSI-RS bandwidth is equal to the width of the BWP." So a 106-RB bandwidth
 * part is covered by nrofRBs 108 - the smallest multiple of 4 at or above its
 * width - and the resource the cell transmits is the clipped one, exactly as
 * the UE assumes it. (The OAI UE exits when a PDSCH is rate-matched around a
 * CSI-RS narrower than the bandwidth part - compute_csi_rm_unav_res,
 * phy_procedures_nr_ue.c - which is what a 64-RB resource did on the rig on
 * 2026-10-03.) */
#define CSI_RS_ACTUAL_RBS(r, c) \
    ((r)->csi_rs_nrof_rbs > gnb_cell_dl_bwp_size(c) \
         ? (uint16_t)gnb_cell_dl_bwp_size(c) : (r)->csi_rs_nrof_rbs)

/* The resolved radio profile, or NULL (logged) when it does not fit
 * the cell. Every builder starts here. */
const struct gnb_radio_cfg *oai_radio_profile(const struct gnb_cell_params *c);

/* The layer count of a DCI format 0_0 / 1_0 transmission. */
uint8_t oai_dci10_layers(int uplink);

/* The MAC the RAR, Msg4 and padding bytes are written through
 * (oai_sched_bind_mac). */
extern _Thread_local const struct plan_mac_api *g_mac;

/* The PUCCH TPC field and the PDSCH row bound for the slot being
 * built (oai_dl_tpc_bind, oai_dl_row_bind), or the profile's. */
uint8_t oai_dl_tpc(const struct gnb_radio_cfg *radio);
struct gnb_pdsch_row oai_dl_row(const struct gnb_radio_cfg *radio);

/* The slot's bound downlink PRB map (oai_dl_prb_bind), or NULL. */
struct gnb_prb_grid *dl_grid_for(const struct gnb_cell_params *c,
                                 uint16_t sfn, uint16_t slot);

/* Resource elements per PRB of the shared data row: with the
 * profile's xOverhead, and without it for the blocks the UE sizes
 * before PDSCH-ServingCellConfig (SI-RNTI, RA-RNTI, P-RNTI, Msg4). */
uint32_t oai_dl_re_per_prb(const struct gnb_radio_cfg *r);
uint32_t oai_row_re_per_prb_common(const struct gnb_pdsch_row *w);
uint32_t oai_dl_re_per_prb_common(const struct gnb_radio_cfg *r);

/* R x 2048, Qm and the LDPC base graph of an MCS of table t. */
uint16_t oai_mcs_r2048(uint8_t t, uint8_t m);
uint8_t oai_mcs_qm(uint8_t t, uint8_t m);
uint8_t oai_ldpc_base_graph(uint32_t tb_bytes, uint8_t t, uint8_t mcs);

/* CORESET#0 as the MIB describes it: its symbols, its CCEs and the
 * FAPI frequency-domain bitmap of its resource block groups. */
unsigned coreset0_symbols(const struct gnb_cell_params *c);
unsigned coreset0_cces(const struct gnb_cell_params *c);
int coreset0_fill_frequency_resource(const struct gnb_cell_params *c,
                                     uint8_t *out, size_t out_len);

/* PDCCH PDUs: n DCIs on CORESET#0 candidates, one DCI on a CORESET#0
 * candidate, one DCI of the UE-specific search space on CORESET#1. */
int dl_pdcch_coreset0_n(const struct gnb_cell_params *c,
                        const uint16_t *rnti, unsigned n, const uint8_t *cces,
                        const uint8_t dci_payload[][8],
                        uint8_t *out, uint32_t cap);
int dl_pdcch_coreset0_cce(const struct gnb_cell_params *c, uint16_t rnti,
                          const uint8_t dci_payload[8], uint8_t cce,
                          uint8_t *out, uint32_t cap);
int dl_pdcch_coreset1_cce(const struct gnb_cell_params *c, uint16_t rnti,
                          const uint8_t *dci_payload, uint8_t dci_bits,
                          uint8_t cce, uint8_t L, uint8_t *out, uint32_t cap);

/* PDSCH PDUs: a DCI 1_0 block on the initial downlink bandwidth part
 * (row NULL: the slot's bound row), a DCI 1_1 block over the dedicated
 * one. */
int dl_pdsch_ra(const struct gnb_cell_params *c, uint16_t rnti, uint16_t pdu_index,
                uint16_t rb_start, uint16_t rb_size, uint32_t tb_size,
                uint8_t mcs, uint8_t rv, const struct gnb_pdsch_row *row,
                uint8_t *out, uint32_t cap);
int dl_pdsch_bwp(const struct gnb_cell_params *c, uint16_t rnti, uint16_t pdu_index,
                 uint16_t rb_start, uint16_t rb_size, uint8_t ra_type0, uint32_t rbg_bitmap,
                 const struct oai_dl_cw *cw, const uint32_t tbs[2], uint8_t *out, uint32_t cap);

/* The DFT-s-OFDM part of a transform-precoded PUSCH PDU. */
void oai_pusch_dfts(const struct gnb_cell_params *c, struct nfapi_pusch_pdu *p,
                    const struct gnb_radio_cfg *radio, uint8_t ptrs_ue, uint16_t rb_size);

#endif /* GNB_OAI_SCHED_INTERNAL_H */
