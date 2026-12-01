/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_p7.h — C byte-exact codec for SCF 222.10.x P7 messages.
 * All wire fields are big-endian per §3.1.2.
 *
 * Scope: the same 9 messages as the Go side
 * (codecs/tlv-nfapi/pkg/p7):
 *
 *   MAC → PHY :  DL_TTI.req  0x0080
 *                UL_TTI.req  0x0081
 *                UL_DCI.req  0x0083
 *                TX_Data.req 0x0084
 *   PHY → MAC :  Slot.ind    0x0082
 *                RX_Data.ind 0x0085
 *                CRC.ind     0x0086
 *                UCI.ind     0x0087
 *                RACH.ind    0x0089
 *
 * The C structs intentionally mirror the Go structs so decoded data
 * can be handed to the L2 worker without a second copy.
 */
#ifndef GNB_NFAPI_P7_H
#define GNB_NFAPI_P7_H

#include <stddef.h>
#include <stdint.h>
#include "common/gnb_capacity.h"

#define NFAPI_HDR_LEN 8u

/* P7 message IDs. */
enum nfapi_p7_msg_id {
    NFAPI_MSG_DL_TTI_REQ  = 0x0080,
    NFAPI_MSG_UL_TTI_REQ  = 0x0081,
    NFAPI_MSG_SLOT_IND    = 0x0082,
    NFAPI_MSG_UL_DCI_REQ  = 0x0083,
    NFAPI_MSG_TX_DATA_REQ = 0x0084,
    NFAPI_MSG_RX_DATA_IND = 0x0085,
    NFAPI_MSG_CRC_IND     = 0x0086,
    NFAPI_MSG_UCI_IND     = 0x0087,
    NFAPI_MSG_SRS_IND     = 0x0088,
    NFAPI_MSG_RACH_IND    = 0x0089,
};

struct nfapi_hdr {
    uint16_t phy_id;
    uint16_t msg_id;
    uint32_t message_length; /* total including header */
};

/* Header codec (returns 0 / -errno). */
int nfapi_hdr_encode(const struct nfapi_hdr *h,
                     uint8_t *out, uint32_t cap, uint32_t *out_len);
int nfapi_hdr_decode(const uint8_t *buf, uint32_t len,
                     struct nfapi_hdr *h);

/* ─── Decoder pointer-lifetime contract ────────────────────────
 *
 * All `nfapi_*_decode` functions are ZERO-COPY: every pointer they
 * write into the output struct (e.g. nfapi_pdu_blob::body,
 * nfapi_tx_data_pdu::data, nfapi_rx_data_pdu::data,
 * nfapi_crc_entry::cb_bitmap) ALIASES the `body` buffer the caller
 * passed in. The decoded struct is only valid as long as that buffer
 * is alive AND untouched.
 *
 * Typical failure mode: nfapi_io.c reads a frame from tx_ring into a
 * stack `buf[]`, decodes, then loops back to the ring dequeue and
 * stomps `buf[]` before any downstream consumer has read the aliased
 * bytes. To protect against this, callers either process the decoded
 * struct synchronously on the same thread before the next dequeue,
 * or call `nfapi_pdu_blob_copy` (below, after the struct is defined)
 * to deep-copy the payload into a caller-owned buffer.
 */

/* ─── Slot.ind ─────────────────────────────────────────────────── */

struct nfapi_slot_ind {
    uint16_t sfn;
    uint16_t slot;
};
int nfapi_slot_ind_encode(uint16_t phy_id, const struct nfapi_slot_ind *m,
                          uint8_t *out, uint32_t cap, uint32_t *out_len);
int nfapi_slot_ind_decode(const uint8_t *body, uint32_t body_len,
                          struct nfapi_slot_ind *m);

/* ─── DL_TTI.req ───────────────────────────────────────────────── */


struct nfapi_pdu_blob {
    uint16_t pdu_type;
    uint16_t pdu_size;
    const uint8_t *body; /* aliases caller buffer on decode */
};

/* Deep-copy src->body into storage[], rewriting dst to point into
 * storage. *storage_used is advanced by src->pdu_size. Returns
 * -ENOSPC if the storage buffer can't fit the payload. */
int nfapi_pdu_blob_copy(struct nfapi_pdu_blob *dst,
                        const struct nfapi_pdu_blob *src,
                        uint8_t *storage, uint32_t storage_cap,
                        uint32_t *storage_used);

struct nfapi_dl_tti_req {
    uint16_t sfn;
    uint16_t slot;
    uint8_t  n_groups;
    uint16_t n_pdus;
    uint16_t n_ue;   /* §3.4.2 nUe */
    struct nfapi_pdu_blob pdus[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_dl_tti_req_encode(uint16_t phy_id, const struct nfapi_dl_tti_req *m,
                            uint8_t *out, uint32_t cap, uint32_t *out_len);
int nfapi_dl_tti_req_decode(const uint8_t *body, uint32_t body_len,
                            struct nfapi_dl_tti_req *m);

/* ─── UL_TTI.req ───────────────────────────────────────────────── */

struct nfapi_ul_tti_req {
    uint16_t sfn, slot;
    uint8_t  n_groups, n_ulcch, n_ulsch, n_rach;
    uint16_t n_pdus;
    uint16_t n_ue;   /* §3.4.3 nUe */
    struct nfapi_pdu_blob pdus[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_ul_tti_req_decode(const uint8_t *body, uint32_t body_len,
                            struct nfapi_ul_tti_req *m);

/* ─── UL_DCI.req ───────────────────────────────────────────────── */

struct nfapi_ul_dci_req {
    uint16_t sfn, slot;
    uint16_t n_entries;
    struct nfapi_pdu_blob entries[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_ul_dci_req_decode(const uint8_t *body, uint32_t body_len,
                            struct nfapi_ul_dci_req *m);

/* ─── TX_Data.req ──────────────────────────────────────────────── */

struct nfapi_tx_data_pdu {
    uint32_t pdu_length;
    uint16_t pdu_index;
    uint8_t  cw_index;
    const uint8_t *data;
};
struct nfapi_tx_data_req {
    uint16_t sfn, slot;
    uint16_t n_pdus;
    struct nfapi_tx_data_pdu pdus[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_tx_data_req_encode(uint16_t phy_id, const struct nfapi_tx_data_req *m,
                             uint8_t *out, uint32_t cap, uint32_t *out_len);
int nfapi_tx_data_req_decode(const uint8_t *body, uint32_t body_len,
                             struct nfapi_tx_data_req *m);

/* ─── RX_Data.ind ──────────────────────────────────────────────── */

struct nfapi_rx_data_pdu {
    uint32_t handle;
    uint16_t rnti;
    uint8_t  harq_id;
    uint8_t  pdu_tag;
    uint32_t pdu_length;
    const uint8_t *data;
};
struct nfapi_rx_data_ind {
    uint16_t sfn, slot;
    uint16_t n_pdus;
    struct nfapi_rx_data_pdu pdus[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_rx_data_ind_encode(uint16_t phy_id, const struct nfapi_rx_data_ind *m,
                             uint8_t *out, uint32_t cap, uint32_t *out_len);
int nfapi_rx_data_ind_decode(const uint8_t *body, uint32_t body_len,
                             struct nfapi_rx_data_ind *m);

/* ─── CRC.ind ──────────────────────────────────────────────────── */

struct nfapi_crc_entry {
    uint32_t handle;
    uint16_t rnti;
    uint8_t  harq_id;
    uint8_t  tb_crc_status;
    uint16_t num_cb;
    uint16_t cb_bitmap_len;
    const uint8_t *cb_bitmap;
    uint8_t  ul_cqi;
    uint16_t timing_adv;
    uint16_t rssi;
};
struct nfapi_crc_ind {
    uint16_t sfn, slot;
    uint16_t n_entries;
    struct nfapi_crc_entry entries[GNB_NFAPI_PDU_CAPACITY];
};

/* ─── UCI.ind ──────────────────────────────────────────────────── */

struct nfapi_uci_ind {
    uint16_t sfn, slot;
    uint16_t n_entries;
    struct nfapi_pdu_blob entries[GNB_NFAPI_PDU_CAPACITY];
};

/* ─── SRS.ind ──────────────────────────────────────────────────── */

/* §3.4.10 simplified — per-PDU fixed report head; the variable
 * per-symbol report payload is carried as an opaque tail the same
 * way the other simplified entries carry blobs. */
struct nfapi_srs_pdu {
    uint32_t handle;
    uint16_t rnti;
    uint16_t timing_adv;      /* 0..63, 0xFFFF = invalid */
    uint8_t  num_symbols;
    uint8_t  wide_band_snr;   /* 0..255 → -64..63.5 dB, 0xFF invalid */
    uint8_t  num_reported_symbols;
    uint16_t report_len;
    const uint8_t *report;    /* aliases caller buffer on decode */
};
struct nfapi_srs_ind {
    uint16_t sfn, slot;
    uint16_t n_pdus;
    struct nfapi_srs_pdu pdus[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_srs_ind_encode(uint16_t phy_id, const struct nfapi_srs_ind *m,
                         uint8_t *out, uint32_t cap, uint32_t *out_len);
int nfapi_srs_ind_decode(const uint8_t *body, uint32_t body_len,
                         struct nfapi_srs_ind *m);

/* ─── RACH.ind ─────────────────────────────────────────────────── */


struct nfapi_rach_preamble {
    uint8_t  preamble_index;
    uint16_t timing_adv;
    uint32_t power;
};
struct nfapi_rach_pdu {
    uint16_t phy_cell_id;
    uint8_t  symbol_index, slot_index, freq_index;
    uint8_t  avg_rssi, avg_snr;
    uint8_t  n_preambles;
    struct nfapi_rach_preamble preambles[GNB_NFAPI_RACH_PREAMBLE_CAPACITY];
};
struct nfapi_rach_ind {
    uint16_t sfn, slot;
    uint16_t n_pdus;
    struct nfapi_rach_pdu pdus[GNB_NFAPI_PDU_CAPACITY];
};
int nfapi_rach_ind_decode(const uint8_t *body, uint32_t body_len,
                          struct nfapi_rach_ind *m);

#endif /* GNB_NFAPI_P7_H */
