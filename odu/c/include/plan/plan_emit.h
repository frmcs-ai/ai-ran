/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_emit.h - what the plan asks of the slot builders: the record types
 * it fills and the builders that put a channel into an open P7 message
 * (DL_TTI / UL_TTI / UL_DCI / TX_Data). The plan owns this contract; the
 * O-DU's nFAPI builders (src/up/oai_sched*.c) implement it, driving the
 * GENERATED PDU-body encoders (nfapi_pdu.h) and DCI constructors
 * (nfapi_dci.h); the test ABI links the same implementation. The builder
 * names keep their historical oai_ prefix (the oai-pnf envelope dialect,
 * docs/oai-pnf-interop-delta.md); nothing in the plan depends on src/up.
 */
#ifndef GNB_PLAN_EMIT_H
#define GNB_PLAN_EMIT_H

#include <stdint.h>
#include <stddef.h>
#include "plan/plan.h"
#include "gnb_cell.h"
#include "nfapi/nfapi_msg_enc.h"
#include "sched/gnb_prbgrid.h"

/* The P7 envelope accumulator and its writers are GENERATED from
 * codecs/tools/nfapigen/definitions/p7_messages.json (-kind msg);
 * this profile just names them. */
#define oai_p7_msg nfapi_msg_acc

#define oai_p7_dl_tti_begin nfapi_msg_dl_tti_req_begin
#define oai_p7_ul_tti_begin nfapi_msg_ul_tti_req_begin
#define oai_p7_ul_dci_begin nfapi_msg_ul_dci_req_begin
#define oai_p7_add_pdu      nfapi_msg_add_pdu
#define oai_p7_finish       nfapi_msg_finish

#define oai_p7_tx_data(sfn, slot, idx, pdu, len, out, cap) \
    nfapi_msg_tx_data_req((sfn), (slot), (idx), (pdu), (len), (out), (cap))

/* -- broadcast ------------------------------------------------------- */

/* The broadcast DL_TTI of one slot: every SS/PBCH block whose resolved
 * occasion (gnb_radio_cfg ssb_slot[] every ssb_period_slots) falls in
 * {sfn, slot}, followed by the SIB1 PDCCH + PDSCH when a block's
 * Type0-PDCCH occasion (sib1_slot[] every sib1_period_slots) does, plus
 * the SIB1 TX_Data. sib1 = the SIB1 MAC PDU (BCCH). Returns 0, -ENOENT
 * when the slot carries no broadcast occasion, or another -errno. */
/* A transport block a builder fills for the slot's TX_Data: the caller
 * owns the storage and the pdu_index it was appended under. */
/* rb_start / rb_size: the resource blocks a builder that chooses them
 * placed the block on (Msg4), in the DCI's numbering. */
struct oai_dl_tb { uint8_t *buf; uint32_t cap; uint32_t len; uint16_t rb_start, rb_size; };

/* Append form: the SS/PBCH block PDU(s) and, on a SIB1 occasion, the
 * Type0-PDCCH DCI at CORESET#0 candidate dci_index and the SIB1 PDSCH
 * under pdu_index, into an OPEN DL_TTI; the SIB1 TB goes to *tb
 * (tb->len 0 when the slot carries no SIB1). */
int oai_sched_add_ssb_sib1(const struct gnb_cell_params *c,
                           uint16_t sfn, uint16_t slot, int with_sib1,
                           const uint8_t *sib1, uint32_t sib1_len,
                           struct oai_p7_msg *dl_tti, uint8_t cce,
                           uint16_t pdu_index, struct oai_dl_tb *tb);
/* Build a standalone other-SI broadcast (TS 38.331 SI message in its SI
 * window): SI-RNTI PDCCH + PDSCH in one DL_TTI at (sfn,slot) plus the
 * TX_Data carrying the BCCH-DL-SCH payload. Same CORESET#0 layout as
 * SIB1, without the SSB (the SI window is not an SSB occasion). */
int oai_sched_add_si(const struct gnb_cell_params *c,
                     uint16_t sfn, uint16_t slot,
                     const uint8_t *si, uint32_t si_len,
                     struct oai_p7_msg *dl_tti, uint8_t cce,
                     uint16_t pdu_index, struct oai_dl_tb *tb);

/* A Paging message (the PCCH on the PCH, TS 38.331 6.2.2) in (sfn, slot):
 * DCI format 1_0 with CRC scrambled by the P-RNTI on CORESET#0 at CCE
 * `cce`, the PDSCH on rb_start..+rb_size of CORESET#0's bandwidth (the
 * plan chose both, on the slot's bound row), the TX_Data block the message
 * zero-padded to its TBS. */
int oai_sched_add_paging(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                         const uint8_t *pcch, uint32_t pcch_len, uint16_t rb_start, uint16_t rb_size,
                         uint8_t short_msg, struct oai_p7_msg *dl_tti, uint8_t cce, uint16_t pdu_index,
                         struct oai_dl_tb *tb);
/* short_msg: the Short Message (TS 38.331 6.5) the DCI carries, 0 none; with
 * pcch NULL the DCI carries only it (no PDSCH, tb unused). */
/* The PRBs a Paging message of pcch_len octets takes at the common MCS on
 * the slot's bound row (0 when it cannot be sized). */
uint16_t oai_sched_paging_prbs(const struct gnb_cell_params *c, uint32_t pcch_len);
/* The symbols CORESET#0 spans (TS 38.213 13, from controlResourceSetZero). */
unsigned oai_sched_coreset0_symbols(const struct gnb_cell_params *c);

/* Install the codec-generated MIB table: 64 BCCH-BCH-Message UPER
 * encodings (3 bytes each, one per systemFrameNumber value). The
 * broadcaster indexes it by the transmit frame's six SFN MSBs — no
 * runtime encoding or bit-splicing on the emission path. */
int oai_sched_set_mib_table(const uint8_t *tbl /* 64 * 3 bytes */);

/* -- random access --------------------------------------------------- */

/* ── Random Access ──────────────────────────────────────────────
 *
 * TS 38.321 §5.1.1: "The Random Access procedure described in this
 * clause is initiated by a PDCCH order, by the MAC entity itself, or by
 * RRC for the events in accordance with TS 38.300 [2]. There is only
 * one Random Access procedure ongoing at any point in time in a MAC
 * entity." One at a time PER UE -- which is why the gNB's per-TC-RNTI
 * state below is a single slot and not a queue. */

/* Append-variants for the per-slot UL_TTI aggregator. The PNF keeps ONE
 * buffered UL_TTI.request per slot (last write wins), so every UL PDU
 * for a target slot must ride a SINGLE message: the l2 worker builds one
 * UL_TTI per target slot and appends PRACH / PUSCH / PUCCH / SRS PDUs
 * with these, instead of each emitter sending its own message and
 * silently overwriting the others in the PNF's slot buffer. */
int oai_sched_add_prach(const struct gnb_cell_params *c, uint8_t first_occasion,
                        struct oai_p7_msg *ul_tti);
/* Arm a Msg3 reception on an explicit non-zero allocation. Each answered
 * UE gets its own PRBs; a missing/zero allocation is rejected rather than
 * replaced with a reference-cell default because overlapping Msg3s make
 * both receptions fail CRC. */
int oai_sched_add_msg3_pusch_at(const struct gnb_cell_params *c,
                                uint16_t tc_rnti, uint16_t rb_start,
                                uint16_t rb_size, struct oai_p7_msg *ul_tti);

/* Configured base PUSCH allocation and per-UE stride for Msg3. The RA
 * responder advances rb_start for simultaneous UEs, while the UL
 * scheduler uses the same configured size to keep connected grants off
 * every armed Msg3 allocation. */
struct gnb_msg3_grant {
    uint16_t rb_start, rb_size;
    uint8_t  mcs, rar_tpc;
};
const struct gnb_msg3_grant *oai_sched_msg3_grant(void);
/* Msg2 (RAR): DL_TTI (PDCCH DCI 1_0 RA-RNTI + PDSCH) + TX_Data carrying
 * the RAR MAC PDU (BI + one RAR subPDU with the Msg3 UL grant + TC-RNTI). */
/* bi is the Backoff Indicator index for the RAR's BI subheader
 * (TS 38.321 Table 7.2-1). See mac/mac_ra_backoff.h. */
/* Build ONE RAR answering every preamble detected in the occasion. */
int oai_sched_msg3_ul_grant(const struct gnb_cell_params *c,
                            uint16_t rb_start, uint16_t rb_size,
                            uint8_t time_res, struct plan_rar_grant *out);
/* The RAR grant's frequency field for a Msg3 on `size` RBs from `start`
 * of an n-RB initial UL BWP (TS 38.213 8.3); -ERANGE when it cannot carry
 * it (n > 180 and the RIV needs more than the field's 14 bits). */
int oai_sched_msg3_fdra(uint16_t n, uint16_t start, uint16_t size, uint16_t *field);
/* The MAC the encoder writes MAC PDUs through (RAR, Msg4, padding):
 * plan_init binds the plan's. */
void oai_sched_bind_mac(const struct plan_mac_api *mac);

/* The broadcast PUSCH row a RAR sent in rar_slot names for Msg3: the
 * first row whose k2 plus the TS 38.214 Table 6.1.2.1.1-5 delta lands
 * on an UL slot. Fills the row index (the RAR grant's time resource)
 * and its k2; returns 0, or -1 when no row reaches an UL slot. */
int oai_sched_msg3_row(const struct gnb_cell_params *c, uint16_t rar_slot,
                       uint8_t *row, uint8_t *k2);

/* Most RA-RNTIs one downlink slot can answer: the candidate positions
 * at aggregation level 4 in CORESET#0. TS 38.213 10.1: "A set of PDCCH
 * candidates for a UE to monitor is defined in terms of PDCCH search
 * space sets. A search space set can be a CSS set or a USS set." The
 * count is a property of the search space, not a policy limit -- two,
 * for a 48-PRB
 * single-symbol CORESET. */
unsigned oai_sched_rar_slots_per_occasion(const struct gnb_cell_params *c);

#define OAI_RAR_MAX_PER_SLOT 4u

/* One random access occasion's worth of answers: an RA-RNTI and the
 * preambles detected in it. */
struct oai_rar_occasion {
    uint16_t ra_rnti;
    uint8_t  bi;
    unsigned n;
    const struct plan_rar_entry *e;
};

/* Append form of the RAR slot: DCIs at CORESET#0 candidates dci_base..,
 * PDSCHs under pdu_base.., one TB per occasion into tbs[0..ng); *n_built
 * is how many occasions fitted. */
int oai_sched_add_rar_slot(const struct gnb_cell_params *c,
                           uint16_t sfn, uint16_t slot,
                           const struct oai_rar_occasion *occ, unsigned ng,
                           struct oai_p7_msg *dl_tti, const uint8_t *cces, unsigned ncce,
                           uint16_t pdu_base, struct oai_dl_tb *tbs,
                           unsigned *n_built);

/* Msg4: DL_TTI (PDCCH DCI 1_0 TC-RNTI + PDSCH) + TX_Data carrying the
 * DL-SCH MAC PDU [UE Contention Resolution Identity CE][RRCSetup][pad]. */
int oai_sched_add_msg4(const struct gnb_cell_params *c,
                       uint16_t sfn, uint16_t slot, uint16_t tc_rnti,
                       const uint8_t crid[6],
                       const uint8_t *rrc_setup, uint32_t rrc_len, uint8_t k1,
                       struct oai_p7_msg *dl_tti, uint8_t cce,
                       uint16_t pdu_index, struct oai_dl_tb *tb);

/* -- the search spaces, the rows, the maps --------------------------- */

/* The search space a DCI is monitored in decides where it may sit.
 * TYPE0: SI-RNTI in the Type0/Type0A CSS, candidates per TS 38.213
 * Table 10.1-1 (4 at L = 4, 2 at L = 8, 1 at L = 16). COMMON: the cell's
 * other common search spaces (Type1 for RA-RNTI/TC-RNTI, the dedicated
 * common set for the C-RNTI), candidates per the configured
 * nrofCandidates at the common aggregation level. */
enum oai_ss { OAI_SS_TYPE0 = 0, OAI_SS_COMMON = 1 };
/* Distinct first-CCE positions of the M candidates at aggregation level
 * L in a CORESET of n_cce CCEs for a CSS (Y = 0, n_CI = 0): TS 38.213
 * 10.1, L * ((floor(m * n_cce / (L * M))) mod floor(n_cce / L)). */
unsigned oai_sched_css_positions(unsigned n_cce, unsigned L, unsigned M,
                                 uint8_t *out, unsigned cap);
unsigned oai_sched_dl_candidates(const struct gnb_cell_params *c, enum oai_ss ss,
                                 uint8_t *out, unsigned cap);

/* The UE-specific search space (SearchSpace#5 on CORESET#1): Y_p,n of
 * TS 38.213 10.1 for this C-RNTI and slot, and the candidates at the
 * configured levels. */
struct oai_uss_cand { uint8_t cce, L; };
/* Five aggregation levels (1..16) of at most 8 candidates each (TS 38.331
 * SearchSpace nrofCandidates n0..n8). */
#define OAI_USS_CANDIDATES_MAX 40u
unsigned oai_sched_uss_candidates(const struct gnb_cell_params *c, uint16_t rnti,
                                  uint16_t slot, struct oai_uss_cand *out, unsigned cap);
int oai_sched_uss_ready(const struct gnb_cell_params *c);
/* Transform precoding of a PUSCH (TS 38.214 6.1.3): a DCI 0_0 or Msg3 one
 * by msg3-transformPrecoder; a DCI 0_1 one by PUSCH-Config
 * transformPrecoder, or msg3-transformPrecoder without it. */
int oai_ul_tp(const struct gnb_radio_cfg *r, int dci01);
/* Which of the radio profile's resources lies outside the cell's slot,
 * CORESET#0 or carrier (a description), or NULL when all fit; without a
 * fit no PDU is built (plan_cfgcheck.c refuses it as PLAN_CFG_F_GRID). */
const char *oai_radio_cell_misfit(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r);
/* The next PDSCH the builders place is a C-RNTI one of a UE that holds its
 * PDSCH-Config (PT-RS as its DMRS-DownlinkConfig gives, TS 38.214
 * 5.1.6.3); cleared by every PDSCH built. */
void oai_dl_ptrs_bind(int configured_ue);
/* The MCS table of a PUSCH (TS 38.214 6.1.4.1): without transform
 * precoding 5.1.3.1-2 for DCI 0_1 with mcs-Table qam256, else 5.1.3.1-1;
 * with it 5.1.3.1-2 for DCI 0_1 with mcs-TableTransformPrecoder qam256,
 * else 6.1.4.1-1 with q = 1 under tp-pi2BPSK - a dedicated UE's, never a
 * Msg3 ("For a Msg3 PUSCH (re)transmission, the UE shall use q=2"). */
uint8_t oai_ul_mcs_table(const struct gnb_radio_cfg *r, int dci01, int tp, int dedicated);
/* The largest PRB count M <= n with M = 2^a2 x 3^a3 x 5^a5 (TS 38.211
 * 6.3.1.4, a transform-precoded PUSCH); 0 for n 0. */
uint16_t oai_ul_tp_prbs(uint16_t n);

/* The downlink PRB map of a target slot belongs to the plan (plan_slot.c):
 * BWP-wide, one 14-bit symbol mask per PRB (sched/gnb_prbgrid.h). The
 * plan binds it while the slot's producers run (oai_dl_prb_bind); a
 * builder whose PRBs configuration fixed RESERVES in it (a refusal is a
 * collision, logged, and the producer does not transmit). Every call names
 * the symbols the channel occupies (its TDRA row: oai_sched_dl_data_sym
 * for the data row). */
uint16_t oai_sched_dl_data_sym(const struct gnb_cell_params *c);
/* N_RE per PRB of the data row: on the common (DCI 1_0, pos2) or the
 * dedicated (DCI 1_1) DM-RS pattern. */
uint32_t oai_sched_dl_re_per_prb(const struct gnb_cell_params *c, int dedicated);
/* The CORESET#1 CCEs that share a resource element with CCEs `used0`
 * (a mask) of CORESET#0 (TS 38.211 7.3.2.2 on both CORESETs). */
uint64_t oai_sched_uss_conflicts(const struct gnb_cell_params *c, uint64_t used0);

/* The plan's own DL map for a slot: plan it (the fixed occupants on
 * their symbols) and bind it so the builders reserve in it. Bind NULL
 * to release. */
struct gnb_pdsch_row;
/* The PDSCH row the data builders use until unbound (NULL): the special
 * slot's row while the scheduler builds a special slot. */
void oai_dl_row_bind(const struct gnb_pdsch_row *row);
/* The PUCCH TPC field for the next DCI format 1_0 / 1_1 built (-1: the
 * radio profile's dl_data_tpc). */
void oai_dl_tpc_bind(int tpc_field);
void oai_dl_prb_plan(const struct gnb_cell_params *c, struct gnb_prb_grid *g,
                     uint16_t sfn, uint16_t slot);
void oai_dl_prb_bind(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                     struct gnb_prb_grid *g);

/* -- what the scheduler settled: the records ------------------------- */

/* What the scheduler settled for a downlink transmission: the UE, the
 * HARQ process, the HARQ-ACK slot's index into dl-DataToUL-ACK (TS 38.213
 * 9.2.3), the downlink assignment index, the frequency resource (type 0:
 * the groups) and the PDCCH candidate. DCI 1_0 (oai_sched_add_dl_srb)
 * carries one block whose ndi/mcs/rv are here; DCI 1_1 takes its blocks'
 * fields from struct oai_dl_cw. */
struct oai_dl_tx {
    uint16_t rnti;
    uint8_t  harq_pid, k1_idx, dai;
    uint16_t rb_start, rb_size;
    uint8_t  ra_type0; uint32_t rbg_bitmap;
    uint8_t  cce, L;
    uint16_t pdu_index;
    uint8_t  ndi, mcs, rv;
};

/* What the scheduler settled for an uplink grant's DCI. DCI 0_0
 * (oai_sched_add_ul_dci) reads the UE, the resource, the HARQ fields,
 * tpc, time_res and cce; DCI 0_1 (oai_sched_add_ul_dci_01) the rest too:
 * dai is the 1st downlink assignment index field (TS 38.213 Table
 * 9.1.3-2; all ones for a PUSCH without HARQ-ACK, 9.1.3.2); bwp_idx the
 * uplink bandwidth part the grant is for (0 the configured one, 1 the
 * second); switching: the DCI carries that part's identifier in its
 * bandwidth part indicator (TS 38.213 12). */
struct oai_ul_grant {
    uint16_t rnti;
    uint16_t rb_start, rb_size;
    uint8_t  ra_type0; uint32_t rbg_bitmap;
    uint8_t  harq_pid, ndi, mcs, rv;
    uint8_t  tpc, dai, time_res;
    uint8_t  precoding, antenna_ports, srs_request;
    uint8_t  cce, L;
    uint8_t  bwp_idx; int switching;
};

/* A PUSCH reception as the scheduler booked it: the UL_TTI PDU's fields.
 * uci_harq_bits / uci_csi1_bits / uci_csi2_bits: UCI multiplexed on the
 * PUSCH (the PDU's puschUci part, SCF 3.4.3.2 Table 3.4.3.2-6, TS 38.213
 * 9.3); all 0 for a data-only PUSCH. layers 0 asks for the one-layer shape
 * of a DCI 0_0 grant. bwp_ded: the reception is in the UE's own uplink
 * bandwidth part (bwp_idx) rather than the initial one. */
struct oai_pusch_rx {
    uint16_t rnti;
    uint16_t rb_start, rb_size;
    uint8_t  ra_type0; uint32_t rbg_bitmap;
    uint8_t  harq_pid, ndi, mcs, mcs_table, tp, ptrs_ue, rv;
    uint8_t  layers; uint16_t dmrs_ports;
    uint16_t uci_harq_bits, uci_csi1_bits, uci_csi2_bits;
    uint8_t  bwp_ded, bwp_idx;
};

/* One transmission's codewords for the DCI 1_1 / PDSCH builder below
 * (TS 38.211 Table 7.3.1.3-1; TS 38.214 5.1.3.2). n_cw is the
 * configured maxNrofCodeWordsScheduledByDCI (the DCI carries that many
 * blocks' fields); send[q] says block q goes out -- a block that stays
 * home is signalled disabled (I_MCS 26, rv_id 1). mac[q] is the block's
 * MAC PDU without padding; the builder pads it to the transport block
 * size it computes from mcs[q], the PRBs, re_per_prb and layers[q]. The
 * antenna-port row (gnb_dl_antenna_ports) names the DM-RS ports, CDM
 * groups and, through dmrs_symb_pos, the front-load length the block
 * sizes were computed with; lbrm_layers is min(maxMIMO-Layers, 4) for
 * TBS_LBRM (TS 38.212 5.4.2.1). */
struct oai_dl_cw {
    uint8_t  n_cw, send[2];
    uint8_t  mcs[2], ndi[2], rv[2], layers[2];
    uint8_t  mcs_table;          /* mac_sched.h: 0 Table 5.1.3.1-1, 1 Table 5.1.3.1-2 */
    const uint8_t *mac[2];
    uint32_t mac_len[2];
    uint8_t  ap_value, cdm_groups_no_data, lbrm_layers;
    uint16_t dmrs_ports, dmrs_symb_pos;
    uint32_t re_per_prb;
};

/* -- the dedicated downlink ------------------------------------------ */

/* DCI 1_1 + PDSCH for a UE's transport block(s) over the BWP: the PDCCH
 * on CORESET#1 at cce/L, one PDSCH PDU with a codeword per sent block,
 * and each sent block's MAC PDU padded to its transport block size into
 * mac_out0 / mac_out1 (capacities mac_cap0 / mac_cap1); tbs_out[q] is
 * that size, 0 for a block not sent. */
int oai_sched_add_dl_data_11(const struct gnb_cell_params *c, const struct oai_dl_tx *t,
                             const struct oai_dl_cw *cw, struct oai_p7_msg *dl_tti,
                             uint8_t *mac_out0, uint32_t mac_cap0,
                             uint8_t *mac_out1, uint32_t mac_cap1, uint32_t tbs_out[2]);
/* Downlink SRB/DRB TB for a connected UE, APPENDED to an open DL_TTI of
 * the slot: PDCCH (DCI 1_0 scrambled by C-RNTI at candidate dci_index)
 * + PDSCH on [rb_start, rb_start+rb_size) of CORESET#0, the allocation
 * the scheduler made in the slot's PRB map. The DL-SCH MAC PDU
 * [subheader(lcid,len)][sdu][0x3f padding] is written to mac_out with
 * its transport block size in *tbs_out; the caller carries it in the
 * slot's TX_Data as PDU dci_index. k1 = PDSCH-to-HARQ feedback timing;
 * harq_pid/ndi come from the per-UE DL HARQ state. */
/* A PDCCH order (TS 38.212 7.3.1.2.1): DCI format 1_0 with CRC scrambled
 * by the UE's C-RNTI whose frequency-domain assignment is all ones,
 * carrying the preamble, SS/PBCH index and PRACH mask index the UE is to
 * use. `dedicated`: the UE's own search space (CORESET#1) rather than
 * CORESET#0's common one. */
/* One resource of the CSI-RS for tracking (TS 38.214 5.1.6.1.1) on symbol
 * symb_l0: a single-port resource of density three (row 1 of TS 38.211
 * Table 7.4.1.5.3-1) over the configured TRS bandwidth. */
int oai_sched_add_trs(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint8_t symb_l0);

/* The activation or release of a configured uplink grant of type 2 (TS
 * 38.213 10.2): DCI format 0_0 with CRC scrambled by the UE's CS-RNTI,
 * HARQ process number and redundancy version all zeros; an activation
 * carries the grant's allocation, a release sets the modulation and coding
 * scheme and the frequency domain resource assignment to all ones. */
/* The PDSCH of a semi-persistent downlink assignment (TS 38.321 5.8.1):
 * the same shape as a DCI 1_0 assignment's, with no PDCCH of its own. */
int oai_sched_add_sps_pdsch(const struct gnb_cell_params *c, uint16_t c_rnti, const uint8_t *sdu, uint32_t sdu_len,
                            uint8_t mcs, uint8_t rv, uint16_t rb_start, uint16_t rb_size, uint16_t pdu_index,
                            struct oai_p7_msg *dl_tti, uint8_t *mac_out, uint32_t mac_cap, uint32_t *tbs_out);
/* The activation or release of a semi-persistent downlink assignment (TS
 * 38.213 10.2): DCI format 1_0 with CRC scrambled by the CS-RNTI, its HARQ
 * process number and redundancy version all zeros; a release sets the
 * modulation and coding scheme and the frequency domain resource assignment
 * to all ones. */
int oai_sched_add_sps_dci(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint16_t cs_rnti,
                          int activate, uint16_t rb_start, uint16_t rb_size, uint8_t mcs, uint8_t k1_index,
                          uint8_t cce);

/* A retransmission of a semi-persistent block (TS 38.321 5.3.1): a
 * downlink assignment on the UE's CS-RNTI whose new data indicator is 1,
 * which the UE reads as the process's NDI not having been toggled. */
int oai_sched_add_cs_retx_dci(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint16_t cs_rnti,
                              uint16_t rb_start, uint16_t rb_size, uint8_t mcs, uint8_t rv, uint8_t harq_pid,
                              uint8_t k1_index, uint8_t cce);

/* The slot format indication (TS 38.213 11.1.1): DCI format 2_0 with CRC
 * scrambled by the SFI-RNTI, carrying the index of the slot format
 * combination the UEs were configured with. */
int oai_sched_add_sfi_dci(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint8_t cce);

int oai_sched_add_cg_dci(const struct gnb_cell_params *c, struct oai_p7_msg *msg, uint16_t cs_rnti,
                         int activate, uint16_t rb_start, uint16_t rb_size, uint8_t mcs,
                         uint8_t time_res, uint8_t tpc, uint8_t cce);

int oai_sched_add_pdcch_order(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti,
                              uint16_t c_rnti, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask,
                              uint8_t cce, uint8_t L, int dedicated);

int oai_sched_add_dl_srb(const struct gnb_cell_params *c, const struct oai_dl_tx *t,
                         uint8_t lcid, const uint8_t *sdu, uint32_t sdu_len,
                         struct oai_p7_msg *dl_tti,
                         uint8_t *mac_out, uint32_t mac_cap, uint32_t *tbs_out);

/* -- the uplink ------------------------------------------------------ */

/* The bytes of an UL_TTI.request carrying `pucchs` PUCCH PDUs, `puschs`
 * PUSCH PDUs with every optional part, a PRACH PDU and the UE group list,
 * as the encoders size them; *n_pdus its PDU count. 0 when an encoder
 * refuses. */
uint32_t oai_ul_tti_bytes(unsigned pucchs, unsigned puschs, uint32_t *n_pdus);

int oai_sched_add_pusch_grant(const struct gnb_cell_params *c, const struct oai_pusch_rx *g,
                              struct oai_p7_msg *ul_tti);

/* Append ONE DCI 0_0 PDCCH to an already-begun message. Several UEs
 * granted in the same slot must ride ONE DL_TTI/UL_DCI: the PNF keeps a
 * single buffered request per slot and the last write wins, so a
 * per-UE message would leave only the last UE scheduled. */
int oai_sched_add_ul_dci(const struct gnb_cell_params *c, struct oai_p7_msg *msg, const struct oai_ul_grant *g);

/* DCI 0_1 in the UE-specific search space (struct oai_ul_grant). */
int oai_sched_add_ul_dci_01(const struct gnb_cell_params *c, struct oai_p7_msg *msg, const struct oai_ul_grant *g);

/* -- reference signals & UCI reception ------------------------------ */

/* Downlink PRS (TS 38.211 7.4.1.7): whether the configured resource is
 * transmitted in this slot (7.4.1.7.4, in a downlink slot), the slot
 * symbols it is mapped to once the SS/PBCH block symbols of the slot are
 * left out (7.4.1.7.3), and the PRS PDU (SCF 3.4.2.4a, DL_TTI pdu-Type 5)
 * carrying it. */
int oai_sched_prs_due(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot);
int oai_sched_add_prs(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint16_t sfn, uint16_t slot);

/* Append a PUCCH reception PDU (UL_TTI type 2) for the UE: format/PRB/
 * symbols/initial CS from the scheduler's PUCCH grant; bit lengths for
 * HARQ-ACK and the SR flag. The caller owns the UL_TTI accumulator. */
/* bwp_ded: the resource is the UE's own, in the dedicated uplink
 * bandwidth part; 0 for the common set, which is in the initial one. */
int oai_sched_add_pucch(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                        uint16_t rnti, uint8_t format, uint16_t prb,
                        uint8_t freq_hop, uint16_t second_hop_prb, uint16_t hopping_id,
                        uint8_t start_sym, uint8_t n_sym, uint8_t init_cs, uint8_t occ,
                        uint8_t sr_flag, uint16_t bit_len_harq, uint8_t bwp_ded);

/* Append a PUCCH format-2 reception for a periodic CSI report. sr_bits is
 * the number of SR bits the UE prepends to the report when its SR occasion
 * falls in the same slot (TS 38.213 9.2.5.1), 0 otherwise. */
int oai_sched_add_pucch_csi(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                            uint16_t rnti, uint16_t hopping_id, uint16_t csi_bits,
                            uint8_t sr_bits);
/* Append a PUCCH format-2 reception for a HARQ-ACK codebook above two
 * bits (resource set 1, TS 38.213 9.2.1); sr_bits as above. */
int oai_sched_add_pucch_f2_uci(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                               uint16_t rnti, uint16_t hopping_id, uint16_t harq_bits,
                               uint8_t sr_bits, uint16_t csi_bits);

/* Append an SRS reception PDU (UL_TTI type 3) for the UE. The period
 * and offset are the configured SRS resource, not local defaults. */
int oai_sched_add_srs(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                      uint16_t rnti, uint8_t n_ports, uint8_t n_sym,
                      uint8_t n_rep, uint8_t start_sym, uint8_t comb,
                      uint8_t resource_type,
                      uint16_t period_slots, uint16_t offset_slots);

/* Append a CSI-RS transmission PDU (DL_TTI type 2): the NZP-CSI-RS-Resource
 * of the pushed radio configuration (its row, resource blocks, CDM type and
 * density), first symbol l0, for the UE to measure. */
int oai_sched_add_csi_rs(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint8_t symb_l0);

#endif /* GNB_PLAN_EMIT_H */
