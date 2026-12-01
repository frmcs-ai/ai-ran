/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_codec.h — TS 38.321 v19.2.0 R19 MAC PDU + Control Element
 * byte-exact codec (§6.1.2 MAC PDU format + §6.1.3 MAC CE formats).
 *
 * MAC subheader types, §6.1.2 verbatim: "A MAC subheader except for
 * fixed sized MAC CE, padding, and a MAC SDU containing UL CCCH
 * consists of the header fields R/F/LCID/(eLCID)/L. A MAC subheader for
 * fixed sized MAC CE and padding consists of the header fields
 * R/LCID/(eLCID). A MAC subheader for a MAC SDU containing UL CCCH
 * consists of the header fields (LX)/R/LCID."
 *   - SDU / variable-length CE: R(1) | F(1) | LCID(6) [ | L(8 or 16) ]
 *     · F=0 → 8-bit L (2-octet subheader)
 *     · F=1 → 16-bit L (3-octet subheader)
 *   - Fixed-length CE / padding: R(2) | LCID(6) (1-octet subheader)
 *   - UL CCCH SDU: (LX)/R/LCID, 1 octet, NO L field — the CCCH size is
 *     fixed by the codepoint (48 or 64 bits), so there is nothing to
 *     signal.
 *
 * Whether a subheader carries L therefore depends on the DIRECTION as
 * well as the LCID: codepoint 62 is the variable-size Long BSR on
 * UL-SCH but the fixed 48-bit UE Contention Resolution Identity on
 * DL-SCH, and 60 is Long Truncated BSR up against DRX Command down.
 * mac_subheader_build/mac_subheader_parse take no direction and treat
 * the UL assignment as the default; mac_pdu_demux, which does take one,
 * resolves it properly. Callers of the direction-less pair on a DL PDU
 * must pass sdu_len = 0 for a fixed-size CE (mac_dl.c does).
 *
 * LCID spaces per §6.2.1: see the codepoint-by-codepoint transcriptions
 * of Tables 6.2.1-1 (DL-SCH) and 6.2.1-2 (UL-SCH) below.
 */
#ifndef GNB_MAC_CODEC_H
#define GNB_MAC_CODEC_H

#include <stdint.h>

/* ─── LCIDs (§6.2.1) — the subset we implement. ─────────────────
 *
 * TS 38.321 Table 6.2.1-1 "Values of LCID for DL-SCH", codepoint by
 * codepoint: 0 CCCH; 1-32 Identity of the logical channel of DCCH, DTCH
 * and multicast MTCH; 33 Extended logical channel ID field (two-octet
 * eLCID field); 34 Extended logical channel ID field (one-octet eLCID
 * field); 35-46 Reserved; 47 Recommended bit rate; 48 SP ZP CSI-RS Resource
 * Set Activation/Deactivation; 49 PUCCH spatial relation
 * Activation/Deactivation; 50 SP SRS Activation/Deactivation; 51 SP CSI
 * reporting on PUCCH Activation/Deactivation; 52 TCI State Indication
 * for UE-specific PDCCH; 53 TCI States Activation/Deactivation for
 * UE-specific PDSCH; 54 Aperiodic CSI Trigger State Subselection;
 * 55 SP CSI-RS/CSI-IM Resource Set Activation/Deactivation;
 * 56 Duplication Activation/Deactivation; 57 SCell
 * Activation/Deactivation (four octet); 58 SCell
 * Activation/Deactivation (one octet); 59 Long DRX Command; 60 DRX
 * Command; 61 Timing Advance Command; 62 UE Contention Resolution
 * Identity; 63 Padding.
 *
 * These are wire codepoints, not identifiers: a wrong one does not
 * fail, it makes the UE act on a different MAC CE.
 */

/* DL-SCH and UL-SCH common logical channels. TS 38.321 Table 6.2.1-1
 * row 0 is "CCCH"; Table 6.2.1-2 row 0 is "CCCH of size 64 bits, except
 * for an (e)RedCap UE" -- same codepoint, and the UL size is fixed by
 * it, which is why a UL CCCH subheader carries no L field. */
#define MAC_LCID_CCCH          0

/* DL-SCH MAC CE LCIDs, TS 38.321 Table 6.2.1-1 rows 47..54: "47
 * Recommended bit rate"; "48 SP ZP CSI-RS Resource Set
 * Activation/Deactivation"; "49 PUCCH spatial relation
 * Activation/Deactivation"; "50 SP SRS Activation/Deactivation"; "51 SP
 * CSI reporting on PUCCH Activation/Deactivation"; "52 TCI State
 * Indication for UE-specific PDCCH"; "53 TCI States
 * Activation/Deactivation for UE-specific PDSCH"; "54 Aperiodic CSI
 * Trigger State Subselection". */
#define MAC_LCID_DL_RECO_BIT_RATE     47  /* §6.1.3.20 Recommended bit rate */
#define MAC_LCID_DL_SP_ZP_CSI_RS      48
#define MAC_LCID_DL_PUCCH_SPATIAL_REL 49
#define MAC_LCID_DL_SP_SRS_ACT        50
#define MAC_LCID_DL_SP_CSI_ON_PUCCH    51  /* SP CSI reporting on PUCCH  */
#define MAC_LCID_DL_TCI_STATE_IND     52
#define MAC_LCID_DL_TCI_STATES_ACT    53
#define MAC_LCID_DL_APER_CSI_TRIG     54

/* TS 38.321 Table 6.2.1-1 rows 55..63: "55 SP CSI-RS/CSI-IM Resource
 * Set Activation/Deactivation"; "56 Duplication
 * Activation/Deactivation"; "57 SCell Activation/Deactivation (four
 * octets)"; "58 SCell Activation/Deactivation (one octet)"; "59 Long
 * DRX Command"; "60 DRX Command"; "61 Timing Advance Command"; "62 UE
 * Contention Resolution Identity"; "63 Padding".
 *
 * Codepoints 60 and 62 mean something else entirely on UL-SCH (Long
 * Truncated BSR and Long BSR), which is why the subheader codec has to
 * know the direction before it can tell whether an L field follows. */
#define MAC_LCID_DL_SP_CSI_RS_IM_ACT   55  /* §6.1.3.12 SP CSI-RS/CSI-IM   */
#define MAC_LCID_DL_DUPLICATION_ACT   56  /* §6.1.3.11 */
#define MAC_LCID_DL_SCELL_ACT_4       57  /* §6.1.3.10 (4-octet bitmap) */
#define MAC_LCID_DL_SCELL_ACT_1       58  /* §6.1.3.10 (1-octet bitmap) */
#define MAC_LCID_DL_LONG_DRX_CMD      59  /* §6.1.3.6  */
#define MAC_LCID_DL_DRX_CMD           60  /* §6.1.3.5  */
#define MAC_LCID_DL_TIMING_ADV_CMD    61  /* §6.1.3.4  */
#define MAC_LCID_DL_UE_CONT_RES_ID    62  /* §6.1.3.3  */
#define MAC_LCID_PADDING              63  /* §6.1.2 padding, both directions */

/* One-octet eLCID codepoints (TS 38.321 Table 6.2.1-1b) are carried through
 * this codec as the table's index, 64 + codepoint, so a MAC CE is one
 * number whichever subheader it takes: below 64 R/LCID, from 64 on
 * R/F/LCID(34)/eLCID (§6.1.2). */
#define MAC_ELCID_INDEX_BASE          64u
/* SPEC[TS 38.321 6.1.3.57]: "The Differential Koffset MAC CE is identified by a MAC subheader with eLCID as specified in Table 6.2.1-1b. It has a"
 * Table 6.2.1-1b: codepoint 230, index 294. */
#define MAC_ELCID_DL_DIFF_KOFFSET     (MAC_ELCID_INDEX_BASE + 230u)

/* UL-SCH specific MAC CE LCIDs.
 *
 * TS 38.321 Table 6.2.1-2 "Values of LCID for UL-SCH when the LX field
 * is not present or is set to 0", codepoint by codepoint over the range
 * this codec touches: 0 CCCH of size 64 bits, except for an (e)RedCap
 * UE; 1-32 Identity of the logical channel of DCCH and DTCH; 33
 * Extended logical channel ID field (two-octet eLCID field); 34
 * Extended logical channel ID field (one-octet eLCID field); 35 CCCH of
 * size 48 bits for a RedCap UE; 36 CCCH of size 64 bits for a RedCap
 * UE; 37-42 Reserved; 43 Truncated Enhanced BFR (one octet Ci); 44
 * Timing Advance Report; 45 Truncated Sidelink BSR; 46 Sidelink BSR;
 * 47 Reserved; 48 LBT failure (four octets); 49 LBT failure (one
 * octet); 50 BFR (one octet Ci); 51 Truncated BFR (one octet Ci);
 * 52 CCCH of size 48 bits, except for an (e)RedCap UE; 53 Recommended
 * bit rate query; 54 Multiple Entry PHR (four octets Ci); 55 Configured
 * Grant Confirmation; 56 Multiple Entry PHR (one octet Ci); 57 Single
 * Entry PHR; 58 C-RNTI; 59 Short Truncated BSR; 60 Long Truncated BSR;
 * 61 Short BSR; 62 Long BSR; 63 Padding.
 *
 * Codepoint 56 used to be defined here as MAC_LCID_UL_DUPLICATION_ACT.
 * Duplication Activation/Deactivation is a DL-SCH CE (56 in Table
 * 6.2.1-1) and has no UL codepoint at all; on UL-SCH 56 is Multiple
 * Entry PHR. Sending or parsing it as a one-octet duplication bitmap
 * fed the wrong CE to the wrong reader with nothing to report it. */

/* TS 38.321 Table 6.2.1-2 rows 52..56: "52 CCCH of size 48 bits, except
 * for an (e)RedCap UE"; "53 Recommended bit rate query"; "54 Multiple
 * Entry PHR (four octets Ci)"; "55 Configured Grant Confirmation";
 * "56 Multiple Entry PHR (one octet Ci)". */
#define MAC_LCID_UL_CCCH_48           52  /* CCCH of size 48 bits         */
#define MAC_LCID_UL_RECO_BIT_RATE_Q   53  /* §6.1.3.20 query              */
#define MAC_LCID_UL_MULTI_PHR_4       54  /* §6.1.3.9 (four octets Ci)    */
#define MAC_LCID_UL_CG_CONFIRM        55  /* §6.1.3.7 (zero-length)       */
#define MAC_LCID_UL_MULTI_PHR_1       56  /* §6.1.3.9 (one octet Ci)      */

/* TS 38.321 Table 6.2.1-2 rows 57..62: "57 Single Entry PHR"; "58
 * C-RNTI"; "59 Short Truncated BSR"; "60 Long Truncated BSR"; "61 Short
 * BSR"; "62 Long BSR". Row 63 is Padding, shared with the DL table. */
#define MAC_LCID_UL_SINGLE_ENTRY_PHR  57  /* §6.1.3.8  */
#define MAC_LCID_UL_C_RNTI            58  /* §6.1.3.2  */
#define MAC_LCID_UL_SHORT_TRUNC_BSR   59  /* §6.1.3.1  */
#define MAC_LCID_UL_LONG_TRUNC_BSR    60  /* §6.1.3.1  */
#define MAC_LCID_UL_SHORT_BSR         61  /* §6.1.3.1  */
#define MAC_LCID_UL_LONG_BSR          62  /* §6.1.3.1  */
/* MAC_LCID_PADDING = 63 (shared). */

/* ─── Subheader codec (§6.1.2). ────────────────────────────────── */

/* Octets mac_subheader_build will write for this (lcid, sdu_len), so a
 * caller can size a subPDU before it has a buffer. Returns 1, 2 or 3,
 * or -E2BIG when sdu_len exceeds the 16-bit L field. Same rule, one
 * copy: mac_subheader_build is written in terms of this. */
int mac_subheader_len(uint16_t lcid, uint32_t sdu_len);

/* Build one MAC subheader at `out`. `sdu_len` = 0 → fixed-size/padding
 * subheader (1 octet). `sdu_len` > 0 → variable-length subheader (2 or
 * 3 octets depending on F-bit). Returns subheader length (1, 2 or 3)
 * or -errno. */
int mac_subheader_build(uint16_t lcid, uint32_t sdu_len,
                        uint8_t *out, uint32_t cap);

/* Parse one MAC subheader starting at `pdu`. Writes LCID + payload
 * length (0 for fixed-size/padding) + the subheader length. Returns
 * 0 / -errno. */
int mac_subheader_parse(const uint8_t *pdu, uint32_t len,
                        uint8_t *lcid_out, uint32_t *sdu_len_out,
                        uint32_t *sh_len_out);

/* ─── Full MAC PDU assembly / demux (§6.1.2). ──────────────────── */

/* One (lcid, sdu) pair to be assembled into a TB. */
struct mac_tb_elem {
    uint16_t       lcid;              /* an LCID, or an eLCID index (MAC_ELCID_INDEX_BASE + codepoint) */
    uint32_t       sdu_len;
    const uint8_t *sdu;
};

/* Build a MAC PDU from N elements + padding. Elements are written in
 * order; a PADDING subheader is appended if there's spare room. */
int mac_pdu_build(const struct mac_tb_elem *elems, uint32_t n,
                  uint8_t *tb, uint32_t cap, uint32_t *tb_len);

enum mac_dir { MAC_DIR_DL = 0, MAC_DIR_UL = 1 };

/* Callback invoked by the demux for each element encountered. The SDU
 * pointer is into the TB (zero-copy). Return non-zero to abort. */
typedef int (*mac_pdu_cb)(void *user, uint8_t lcid,
                          const uint8_t *sdu, uint32_t sdu_len);

int mac_pdu_demux(enum mac_dir dir, const uint8_t *tb, uint32_t tb_len,
                  mac_pdu_cb cb, void *user);

/* ─── §6.1.3 MAC Control Elements. ──────────────────────────────── */

/* §6.1.3.1 Short BSR (1 octet): LCG(3) | Buffer_Size_Index(5). */
int mac_ce_short_bsr_encode(uint8_t lcg, uint8_t bs_index,
                            uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_short_bsr_decode(const uint8_t *pdu, uint32_t len,
                            uint8_t *lcg_out, uint8_t *bs_index_out);

/* §6.1.3.1 Long BSR (variable): LCG bitmap(8) | per-LCG BS index(8) each. */
struct mac_long_bsr {
    uint8_t lcg_bitmap;          /* bit i set → BS for LCG i included */
    uint8_t bs_index[8];         /* meaningful only for set bits */
};
int mac_ce_long_bsr_encode(const struct mac_long_bsr *b,
                           uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_long_bsr_decode(const uint8_t *pdu, uint32_t len,
                           struct mac_long_bsr *b);

/* §6.1.3.2 C-RNTI MAC CE (2 octets, big-endian). */
int mac_ce_c_rnti_encode(uint16_t c_rnti, uint8_t *out, uint32_t cap,
                         uint32_t *out_len);
int mac_ce_c_rnti_decode(const uint8_t *pdu, uint32_t len,
                         uint16_t *c_rnti_out);

/* §6.1.3.3 UE Contention Resolution Identity MAC CE (6 octets). */
int mac_ce_cont_res_id_encode(const uint8_t id[6],
                              uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_cont_res_id_decode(const uint8_t *pdu, uint32_t len,
                              uint8_t id_out[6]);

/* §6.1.3.4 Timing Advance Command MAC CE:
 *   R(2) | TAG_ID(2) | Timing Advance Command(6).
 * Length: 1 octet (actually 1-octet field per spec §6.1.3.4-1). */
/* The Differential Koffset MAC CE (§6.1.3.57): one octet, the 6-bit value
 * behind two reserved bits. The Timing Advance Report MAC CE (§6.1.3.56):
 * two octets, a 14-bit Timing Advance in slots of 15 kHz. */
int mac_ce_diff_koffset_encode(uint8_t differential, uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_ta_report_decode(const uint8_t *pdu, uint32_t len, uint16_t *ta_slots);
/* SPEC[TS 38.321 6.2.1]: "44             Timing Advance Report" */
#define MAC_LCID_UL_TA_REPORT         44

int mac_ce_timing_advance_encode(uint8_t tag_id, uint8_t ta_cmd,
                                 uint8_t *out, uint32_t cap,
                                 uint32_t *out_len);
int mac_ce_timing_advance_decode(const uint8_t *pdu, uint32_t len,
                                 uint8_t *tag_id_out, uint8_t *ta_cmd_out);

/* §6.1.3.5 DRX Command MAC CE — 0-length (subheader alone). */
/* §6.1.3.6 Long DRX Command MAC CE — 0-length. */
/* Both are identified purely by their subheader LCID. No payload body. */

/* §6.1.3.7 Configured Grant Confirmation MAC CE — 0-length. */

/* §6.1.3.8 Single Entry PHR MAC CE (2 octets):
 *   Oct 1: R(2) | PH(6)
 *   Oct 2: R(2) | P_CMAX_f,c(6). */
int mac_ce_single_phr_encode(uint8_t ph, uint8_t p_cmax,
                             uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_single_phr_decode(const uint8_t *pdu, uint32_t len,
                             uint8_t *ph_out, uint8_t *p_cmax_out);

/* §6.1.3.10 SCell Activation/Deactivation MAC CE.
 * 1-octet variant: C7|C6|C5|C4|C3|C2|C1|R  (SCells 1..7 + R).
 * 4-octet variant: 32-bit bitmap with SCells 1..31 at bits 1..31 (bit 0 = R). */
int mac_ce_scell_act_1_encode(uint8_t bitmap,
                              uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_scell_act_1_decode(const uint8_t *pdu, uint32_t len,
                              uint8_t *bitmap_out);
int mac_ce_scell_act_4_encode(uint32_t bitmap_be,
                              uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_scell_act_4_decode(const uint8_t *pdu, uint32_t len,
                              uint32_t *bitmap_out);

/* §6.1.3.11 Duplication Activation/Deactivation MAC CE (1 octet,
 * bit i = DRB i). */
int mac_ce_duplication_act_encode(uint8_t bitmap,
                                  uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_duplication_act_decode(const uint8_t *pdu, uint32_t len,
                                  uint8_t *bitmap_out);

/* §6.1.3.20 Recommended Bit Rate MAC CE. §6.1.3.20: "It has a fixed
 * size and consists of two octets defined as follows (Figure
 * 6.1.3.20-1)", and that figure lays them out as "LCID | UL/DL | Bit
 * Rate" then "Bit Rate | X | R | R" -- so the 6-bit Bit Rate field
 * STRADDLES the octet boundary:
 *   Oct 1: LCID(6) | UL/DL(1) | Bit Rate[5]
 *   Oct 2: Bit Rate[4:0](5) | X(1) | R(2)
 * The earlier layout comment here ("Oct 1: LCID(6) | UL/DL(1) | R(1)";
 * "Oct 2: Bit Rate(6) | R(2)") invented an R bit where the Bit Rate MSB
 * lives, and the encoder matched the comment rather than the figure.
 *
 * §6.1.3.20 on the two value fields: "The UL/DL field set to 0
 * indicates downlink. The UL/DL field set to 1 indicates uplink"; "Bit
 * Rate: This field indicates an index to Table 6.1.3.20-1. The length
 * of the field is 6 bits."
 *
 * The encoder writes X = 0 (see mac_codec.c for why); the decoder
 * reports it through `x_out`, which may be NULL. */
int mac_ce_reco_bit_rate_encode(uint8_t lcid, int is_ul, uint8_t bit_rate,
                                uint8_t *out, uint32_t cap, uint32_t *out_len);
int mac_ce_reco_bit_rate_decode(const uint8_t *pdu, uint32_t len,
                                uint8_t *lcid_out, int *is_ul_out,
                                uint8_t *bit_rate_out, int *x_out);

#endif /* GNB_MAC_CODEC_H */
