/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_codec.h — TS 38.323 v19.1.0 §6 PDU formats.
 *
 * Covers every PDU figure in §6.2:
 *   Data PDU formats:
 *     §6.2.2.1 SRBs (12-bit SN + mandatory MAC-I)            fig 6.2.2.1-1
 *     §6.2.2.2 DRBs/MRBs 12-bit SN (D/C + optional MAC-I)    fig 6.2.2.2-1
 *     §6.2.2.3 DRBs/MRBs 18-bit SN                           fig 6.2.2.3-1
 *     §6.2.2.4 Sidelink DRBs groupcast/broadcast + SL-SRB0/4 fig 6.2.2.4-1
 *     §6.2.2.5 Sidelink SRBs unicast                         fig 6.2.2.5-1
 *     §6.2.2.6 Sidelink DRBs unicast 12-bit SN               fig 6.2.2.6-1
 *     §6.2.2.7 Sidelink DRBs unicast 18-bit SN               fig 6.2.2.7-1
 *   Control PDU formats:
 *     §6.2.3.1 PDCP status report (FMC + Bitmap)             fig 6.2.3.1-1
 *     §6.2.3.2 Interspersed ROHC feedback                    fig 6.2.3.2-1
 *     §6.2.3.3 EHC feedback                                  fig 6.2.3.3-1
 *     §6.2.3.4 UDC feedback                                  fig 6.2.3.4-1
 *     §6.2.3.5 PDCP SN gap report (FDC + Discard Bitmap)     fig 6.2.3.5-1
 *
 * Field semantics per §6.3.
 *
 * CAVEAT for anyone re-checking this file against the specification.
 * The §6.2 figures are drawn objects in the PDF and most do not
 * survive extraction, so which layouts are confirmable from the local
 * text is uneven. Confirmed against both renderings held here:
 *   6.2.2.4-1  SDU Type | R | PDCP SN, PDCP SN (cont.), Data
 *   6.2.3.2-1  D/C | PDU Type | R R R R, then the feedback octets
 *   6.2.3.3-1  same octet 1, then EHC feedback
 *   6.2.3.5-1  same octet 1, FDC over Oct 2..5, Discard Bitmap from
 *              Oct 6
 * plus the Annex A/B figures. Figures 6.2.2.1-1, 6.2.2.2-1, 6.2.2.3-1,
 * 6.2.2.5-1, 6.2.2.6-1, 6.2.2.7-1 and 6.2.3.1-1 are lost: those
 * per-octet bit positions CANNOT be confirmed from local text. What
 * CAN is each clause's applicability sentence ("This format is
 * applicable for ...") and the §6.3 field definitions, which fix every
 * field's width and meaning. Treat the seven lost layouts as carried
 * over from the PDF figures, not as audited.
 */
#ifndef GNB_PDCP_CODEC_H
#define GNB_PDCP_CODEC_H

#include <stdint.h>

/* §6.3.2 PDCP SN length. 12-bit covers SRBs, UM DRBs (12), AM DRBs
 * (12), UM/AM MRBs. 18-bit only for UM/AM DRBs (incl. SL unicast
 * DRBs). */
enum pdcp_sn_size { PDCP_SN12 = 12, PDCP_SN18 = 18 };

/* §6.2.2 Data PDU variants. */
enum pdcp_data_pdu_kind {
    PDCP_PDU_SRB               = 1, /* §6.2.2.1 */
    PDCP_PDU_DRB_MRB_SN12      = 2, /* §6.2.2.2 */
    PDCP_PDU_DRB_MRB_SN18      = 3, /* §6.2.2.3 */
    PDCP_PDU_SL_DRB_GROUPCAST  = 4, /* §6.2.2.4 — SL DRB grp/bcast / SL-SRB0/4 */
    PDCP_PDU_SL_SRB_UNICAST    = 5, /* §6.2.2.5 */
    PDCP_PDU_SL_DRB_UNI_SN12   = 6, /* §6.2.2.6 */
    PDCP_PDU_SL_DRB_UNI_SN18   = 7, /* §6.2.2.7 */
};

/* §6.3.8 Control PDU types (3-bit field). */
enum pdcp_control_pdu_type {
    PDCP_CTRL_STATUS       = 0, /* 000 PDCP status report      */
    PDCP_CTRL_ROHC_FB      = 1, /* 001 Interspersed ROHC fb    */
    PDCP_CTRL_EHC_FB       = 2, /* 010 EHC feedback            */
    PDCP_CTRL_UDC_FB       = 3, /* 011 UDC feedback            */
    PDCP_CTRL_SN_GAP       = 4, /* 100 PDCP SN gap report      */
};

/* §6.3.12 SL SDU Type (3-bit field, used by SL PDUs §6.2.2.4 / .6 / .7). */
enum pdcp_sdu_type {
    PDCP_SDU_IP           = 0,
    PDCP_SDU_NON_IP       = 1,
    PDCP_SDU_ETHERNET     = 2,
    PDCP_SDU_UNSTRUCTURED = 3,
    PDCP_SDU_ARP          = 4,
};

/* ─── Data PDU encode/decode ──────────────────────────────────────── */

struct pdcp_data_hdr {
    uint32_t sn;                /* §6.3.2 — 12 or 18 bits */
    int      has_dc;            /* §6.3.7 D/C present (not present for SRB §6.2.2.1) */
    int      dc;                /* 0=Control, 1=Data — set to 1 for data */
    int      has_mac_i;         /* §6.3.4 — present for SRBs, optional for DRBs */
    uint8_t  mac_i[4];          /* big-endian 32-bit MAC-I */
    /* Sidelink-only fields (§6.2.2.4-.7). */
    int      has_sdu_type;      /* §6.3.12 — set for SL DRBs grp/bcast/unicast */
    uint8_t  sdu_type;          /* 3-bit value */
    int      has_knrp_sess_id;  /* §6.3.13 — SL SRB unicast / SL DRB unicast */
    uint16_t knrp_sess_id;      /* 16-bit K_NRP-sess ID */
};

/* Encode a Data PDU per §6.2.2. `kind` selects the figure; `sn_size`
 * must match the figure (SRB = 12, DRB/MRB = 12 or 18, SL variants per
 * their clause). The `data` buffer is the (already-ciphered, if any)
 * SDU payload; MAC-I (when present per h->has_mac_i) is appended from
 * h->mac_i. Returns 0 / -errno. */
int pdcp_data_encode(enum pdcp_data_pdu_kind kind,
                     enum pdcp_sn_size sn_size,
                     const struct pdcp_data_hdr *h,
                     const uint8_t *data, uint32_t data_len,
                     uint8_t *out, uint32_t cap, uint32_t *out_len);

/* Decode a Data PDU. The caller selects `kind` + `sn_size` based on
 * the bearer configuration (these are not self-describing on the
 * wire). *data_out points into pdu; *data_len is the payload length
 * excluding the MAC-I trailer when h->has_mac_i is set. */
int pdcp_data_decode(enum pdcp_data_pdu_kind kind,
                     enum pdcp_sn_size sn_size,
                     int expect_mac_i,
                     const uint8_t *pdu, uint32_t len,
                     struct pdcp_data_hdr *h,
                     const uint8_t **data_out, uint32_t *data_len);

/* ─── Control PDU encode/decode ───────────────────────────────────── */

/* §6.2.3.1 PDCP status report: FMC (32b) + Bitmap (N*8 bits).
 * bitmap bit i (0-indexed) set to 1 means SDU with COUNT = FMC+i+1
 * received (§6.3.10). */
int pdcp_status_encode(uint32_t fmc,
                       const uint8_t *bitmap, uint32_t bitmap_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_status_decode(const uint8_t *pdu, uint32_t len,
                       uint32_t *fmc_out,
                       const uint8_t **bitmap_out, uint32_t *bitmap_len_out);

/* §6.2.3.2 interspersed ROHC feedback — opaque passthrough. */
int pdcp_rohc_fb_encode(const uint8_t *fb, uint32_t fb_len,
                        uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_rohc_fb_decode(const uint8_t *pdu, uint32_t len,
                        const uint8_t **fb_out, uint32_t *fb_len_out);

/* §6.2.3.3 EHC feedback — opaque passthrough. */
int pdcp_ehc_fb_encode(const uint8_t *fb, uint32_t fb_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_ehc_fb_decode(const uint8_t *pdu, uint32_t len,
                       const uint8_t **fb_out, uint32_t *fb_len_out);

/* §6.2.3.4 UDC feedback — single-octet header with FE (§6.3.14) flag. */
int pdcp_udc_fb_encode(int fe_checksum_error,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_udc_fb_decode(const uint8_t *pdu, uint32_t len,
                       int *fe_checksum_error_out);

/* §6.2.3.5 PDCP SN gap report: FDC (32b) + Discard Bitmap.
 * discard_bitmap bit i set means SDU with COUNT = FDC+i+1 discarded. */
int pdcp_sn_gap_encode(uint32_t fdc,
                       const uint8_t *discard_bm, uint32_t discard_bm_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_sn_gap_decode(const uint8_t *pdu, uint32_t len,
                       uint32_t *fdc_out,
                       const uint8_t **discard_bm_out,
                       uint32_t *discard_bm_len_out);

/* ─── Annex A — EHC (Ethernet Header Compression) codec ──────────── */

enum pdcp_ehc_cid_len { PDCP_EHC_CID7 = 7, PDCP_EHC_CID15 = 15 };

/* §A.2.1.1 EHC Full Header packet: F/C=0 | CID | Ethernet header |
 * payload. `eth_hdr` is the uncompressed Ethernet header (14 or 18B
 * incl. 802.1Q); `payload` is the L2 payload. */
int pdcp_ehc_fh_encode(enum pdcp_ehc_cid_len cidlen, uint16_t cid,
                       const uint8_t *eth_hdr, uint32_t eth_hdr_len,
                       const uint8_t *payload, uint32_t payload_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §A.2.1.1 EHC Compressed Header packet: F/C=1 | CID | payload. */
int pdcp_ehc_ch_encode(enum pdcp_ehc_cid_len cidlen, uint16_t cid,
                       const uint8_t *payload, uint32_t payload_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);

/* Decode either FH or CH. *is_fh is set; on FH, *eth_hdr_out points at
 * the stored header (caller supplies its expected length via
 * `eth_hdr_len_hint`; pass 0 to skip and only read CID+F/C). */
int pdcp_ehc_decode(enum pdcp_ehc_cid_len cidlen,
                    const uint8_t *pdu, uint32_t len,
                    uint32_t eth_hdr_len_hint,
                    int *is_fh, uint16_t *cid_out,
                    const uint8_t **eth_hdr_out,
                    const uint8_t **payload_out, uint32_t *payload_len_out);

/* §A.2.1.2 EHC feedback packet: R(1) | CID. */
int pdcp_ehc_fb_packet_encode(enum pdcp_ehc_cid_len cidlen, uint16_t cid,
                              uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_ehc_fb_packet_decode(enum pdcp_ehc_cid_len cidlen,
                              const uint8_t *pdu, uint32_t len,
                              uint16_t *cid_out);

/* ─── Annex B — UDC (Uplink Data Compression) header codec ────────── */

/* §B.2.1 UDC header: FU(1) | FR(1) | R(2) | Checksum(4) | data block.
 * This helper writes the one-byte header; the caller supplies the
 * Data Block bytes (either DEFLATE-compressed or plain SDU when FU=0). */
int pdcp_udc_encode(int fu_compressed, int fr_reset_flag,
                    uint8_t checksum4,
                    const uint8_t *data_block, uint32_t data_block_len,
                    uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_udc_decode(const uint8_t *pdu, uint32_t len,
                    int *fu_compressed, int *fr_reset_flag,
                    uint8_t *checksum4,
                    const uint8_t **data_block_out,
                    uint32_t *data_block_len_out);

#endif /* GNB_PDCP_CODEC_H */
