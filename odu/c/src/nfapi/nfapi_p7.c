/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_p7.c — SCF 222.10.x P7 byte-exact codec (big-endian).
 *
 * P7 is the FAPI/nFAPI real-time slot interface between MAC (L2) and
 * PHY (L1). Every message here maps to a SCF 222.10 §3.4 "Slot
 * messages" definition; each section divider names the message and
 * its P7 Message ID (SCF 222.10 Table 3-4). Common header per
 * SCF 222.10 §3.3. The wire is big-endian per §3.1.2.
 */
#include "nfapi/nfapi_p7.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

/* ─── Primitives ───────────────────────────────────────────────── */

static inline void put_u8 (uint8_t *p, uint32_t *pos, uint8_t v) {
    p[(*pos)++] = v;
}
static inline void put_u16(uint8_t *p, uint32_t *pos, uint16_t v) {
    p[(*pos)++] = (uint8_t)(v >> 8);
    p[(*pos)++] = (uint8_t)(v & 0xFFu);
}
static inline void put_u32(uint8_t *p, uint32_t *pos, uint32_t v) {
    p[(*pos)++] = (uint8_t)(v >> 24);
    p[(*pos)++] = (uint8_t)((v >> 16) & 0xFFu);
    p[(*pos)++] = (uint8_t)((v >>  8) & 0xFFu);
    p[(*pos)++] = (uint8_t)(v & 0xFFu);
}

static inline int need(uint32_t cap, uint32_t pos, uint32_t n) {
    return pos + n > cap ? -ENOSPC : 0;
}

static inline int get_u8 (const uint8_t *p, uint32_t len, uint32_t *pos, uint8_t *v) {
    if (*pos + 1 > len) return -EBADMSG;
    *v = p[(*pos)++];
    return 0;
}
static inline int get_u16(const uint8_t *p, uint32_t len, uint32_t *pos, uint16_t *v) {
    if (*pos + 2 > len) return -EBADMSG;
    *v = ((uint16_t)p[*pos] << 8) | (uint16_t)p[*pos + 1];
    *pos += 2;
    return 0;
}
static inline int get_u32(const uint8_t *p, uint32_t len, uint32_t *pos, uint32_t *v) {
    if (*pos + 4 > len) return -EBADMSG;
    *v = ((uint32_t)p[*pos] << 24) | ((uint32_t)p[*pos + 1] << 16) |
         ((uint32_t)p[*pos + 2] <<  8) |  (uint32_t)p[*pos + 3];
    *pos += 4;
    return 0;
}

/* ─── Common header (SCF 222.10 §3.3, msg-agnostic PHY/msg/len) ── */

int nfapi_hdr_encode(const struct nfapi_hdr *h,
                     uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!h || !out || !out_len || cap < NFAPI_HDR_LEN) return -EINVAL;
    uint32_t pos = 0;
    put_u16(out, &pos, h->phy_id);
    put_u16(out, &pos, h->msg_id);
    put_u32(out, &pos, h->message_length);
    *out_len = pos;
    return 0;
}

int nfapi_hdr_decode(const uint8_t *buf, uint32_t len,
                     struct nfapi_hdr *h)
{
    if (!buf || !h || len < NFAPI_HDR_LEN) return -EINVAL;
    uint32_t pos = 0;
    int rc = 0;
    rc |= get_u16(buf, len, &pos, &h->phy_id);
    rc |= get_u16(buf, len, &pos, &h->msg_id);
    rc |= get_u32(buf, len, &pos, &h->message_length);
    return rc;
}

int nfapi_pdu_blob_copy(struct nfapi_pdu_blob *dst,
                        const struct nfapi_pdu_blob *src,
                        uint8_t *storage, uint32_t storage_cap,
                        uint32_t *storage_used)
{
    if (!dst || !src || !storage || !storage_used) return -EINVAL;
    if (*storage_used + src->pdu_size > storage_cap) return -ENOSPC;
    dst->pdu_type = src->pdu_type;
    dst->pdu_size = src->pdu_size;
    if (src->pdu_size && src->body) {
        memcpy(storage + *storage_used, src->body, src->pdu_size);
        dst->body = storage + *storage_used;
        *storage_used += src->pdu_size;
    } else {
        dst->body = NULL;
    }
    return 0;
}

/* Helper: wrap a body in a header, given pre-filled body bytes. */
static int wrap(uint16_t phy_id, uint16_t msg_id,
                const uint8_t *body, uint32_t body_len,
                uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (NFAPI_HDR_LEN + body_len > cap) return -ENOSPC;
    struct nfapi_hdr h = {
        .phy_id = phy_id,
        .msg_id = msg_id,
        .message_length = NFAPI_HDR_LEN + body_len,
    };
    uint32_t hl = 0;
    int rc = nfapi_hdr_encode(&h, out, cap, &hl);
    if (rc != 0) return rc;
    memcpy(out + hl, body, body_len);
    *out_len = hl + body_len;
    return 0;
}

/* ─── Slot.ind (SCF 222.10 §3.4 Slot.indication, msg 0x0082) ───── */

int nfapi_slot_ind_encode(uint16_t phy_id, const struct nfapi_slot_ind *m,
                          uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!m || !out || !out_len) return -EINVAL;
    uint8_t body[4];
    uint32_t pos = 0;
    put_u16(body, &pos, m->sfn);
    put_u16(body, &pos, m->slot);
    return wrap(phy_id, NFAPI_MSG_SLOT_IND, body, pos, out, cap, out_len);
}

int nfapi_slot_ind_decode(const uint8_t *body, uint32_t body_len,
                          struct nfapi_slot_ind *m)
{
    if (!body || !m) return -EINVAL;
    uint32_t pos = 0;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    return rc;
}

/* ─── Shared PDU-blob list encoder/decoder ─────────────────────── */

static int enc_pdu_list(uint8_t *body, uint32_t cap, uint32_t *pos,
                        const struct nfapi_pdu_blob *pdus, uint16_t n)
{
    for (uint16_t i = 0; i < n; i++) {
        const struct nfapi_pdu_blob *p = &pdus[i];
        if (need(cap, *pos, 4u + p->pdu_size) != 0) return -ENOSPC;
        put_u16(body, pos, p->pdu_type);
        put_u16(body, pos, p->pdu_size);
        if (p->pdu_size && p->body) {
            memcpy(body + *pos, p->body, p->pdu_size);
        }
        *pos += p->pdu_size;
    }
    return 0;
}

static int dec_pdu_list(const uint8_t *body, uint32_t body_len, uint32_t *pos,
                        struct nfapi_pdu_blob *out, uint16_t n)
{
    for (uint16_t i = 0; i < n; i++) {
        int rc = 0;
        rc |= get_u16(body, body_len, pos, &out[i].pdu_type);
        rc |= get_u16(body, body_len, pos, &out[i].pdu_size);
        if (rc != 0) return rc;
        if (*pos + out[i].pdu_size > body_len) return -EBADMSG;
        out[i].body = body + *pos;
        *pos += out[i].pdu_size;
    }
    return 0;
}

/* ─── DL_TTI.req (SCF 222.10 §3.4 DL_TTI.request, msg 0x0080) ──── */

int nfapi_dl_tti_req_encode(uint16_t phy_id, const struct nfapi_dl_tti_req *m,
                            uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!m || !out || !out_len) return -EINVAL;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -EINVAL;
    uint8_t body[GNB_NFAPI_BODY_CAPACITY_BYTES];
    uint32_t pos = 0;
    put_u16(body, &pos, m->sfn);
    put_u16(body, &pos, m->slot);
    put_u8 (body, &pos, m->n_groups);
    put_u8 (body, &pos, 0); /* reserved */
    put_u16(body, &pos, m->n_pdus);
    put_u16(body, &pos, m->n_ue);
    int rc = enc_pdu_list(body, sizeof(body), &pos, m->pdus, m->n_pdus);
    if (rc != 0) return rc;
    return wrap(phy_id, NFAPI_MSG_DL_TTI_REQ, body, pos, out, cap, out_len);
}

int nfapi_dl_tti_req_decode(const uint8_t *body, uint32_t body_len,
                            struct nfapi_dl_tti_req *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint8_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u8 (body, body_len, &pos, &m->n_groups);
    rc |= get_u8 (body, body_len, &pos, &pad);
    rc |= get_u16(body, body_len, &pos, &m->n_pdus);
    rc |= get_u16(body, body_len, &pos, &m->n_ue);
    if (rc != 0) return rc;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    return dec_pdu_list(body, body_len, &pos, m->pdus, m->n_pdus);
}

int nfapi_ul_tti_req_decode(const uint8_t *body, uint32_t body_len,
                            struct nfapi_ul_tti_req *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint16_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u16(body, body_len, &pos, &m->n_pdus);
    rc |= get_u8 (body, body_len, &pos, &m->n_groups);
    rc |= get_u8 (body, body_len, &pos, &m->n_ulcch);
    rc |= get_u8 (body, body_len, &pos, &m->n_ulsch);
    rc |= get_u8 (body, body_len, &pos, &m->n_rach);
    rc |= get_u16(body, body_len, &pos, &m->n_ue);
    rc |= get_u16(body, body_len, &pos, &pad);
    if (rc != 0) return rc;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    return dec_pdu_list(body, body_len, &pos, m->pdus, m->n_pdus);
}

int nfapi_ul_dci_req_decode(const uint8_t *body, uint32_t body_len,
                            struct nfapi_ul_dci_req *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint16_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u16(body, body_len, &pos, &m->n_entries);
    rc |= get_u16(body, body_len, &pos, &pad);
    if (rc != 0) return rc;
    if (m->n_entries > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    return dec_pdu_list(body, body_len, &pos, m->entries, m->n_entries);
}

/* ─── TX_Data.req (SCF 222.10 §3.4 TX_Data.request, msg 0x0084) ── */

int nfapi_tx_data_req_encode(uint16_t phy_id, const struct nfapi_tx_data_req *m,
                             uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!m || !out || !out_len) return -EINVAL;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -EINVAL;
    uint8_t body[GNB_NFAPI_BODY_CAPACITY_BYTES];
    uint32_t pos = 0;
    put_u16(body, &pos, m->sfn);
    put_u16(body, &pos, m->slot);
    put_u16(body, &pos, m->n_pdus);
    put_u16(body, &pos, 0);
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        const struct nfapi_tx_data_pdu *p = &m->pdus[i];
        if (need(sizeof(body), pos, 8u + p->pdu_length) != 0) return -ENOSPC;
        put_u32(body, &pos, p->pdu_length);
        put_u16(body, &pos, p->pdu_index);
        put_u8 (body, &pos, p->cw_index);
        put_u8 (body, &pos, 0); /* reserved */
        if (p->pdu_length && p->data) {
            memcpy(body + pos, p->data, p->pdu_length);
        }
        pos += p->pdu_length;
    }
    return wrap(phy_id, NFAPI_MSG_TX_DATA_REQ, body, pos, out, cap, out_len);
}

int nfapi_tx_data_req_decode(const uint8_t *body, uint32_t body_len,
                             struct nfapi_tx_data_req *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint16_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u16(body, body_len, &pos, &m->n_pdus);
    rc |= get_u16(body, body_len, &pos, &pad);
    if (rc != 0) return rc;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        struct nfapi_tx_data_pdu *p = &m->pdus[i];
        uint8_t padc;
        rc |= get_u32(body, body_len, &pos, &p->pdu_length);
        rc |= get_u16(body, body_len, &pos, &p->pdu_index);
        rc |= get_u8 (body, body_len, &pos, &p->cw_index);
        rc |= get_u8 (body, body_len, &pos, &padc);
        if (rc != 0) return rc;
        if (pos + p->pdu_length > body_len) return -EBADMSG;
        p->data = body + pos;
        pos += p->pdu_length;
    }
    return 0;
}

/* ─── RX_Data.ind (SCF 222.10 §3.4 RX_Data.indication, msg 0x0085) */

int nfapi_rx_data_ind_encode(uint16_t phy_id, const struct nfapi_rx_data_ind *m,
                             uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!m || !out || !out_len) return -EINVAL;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -EINVAL;
    uint8_t body[GNB_NFAPI_BODY_CAPACITY_BYTES];
    uint32_t pos = 0;
    put_u16(body, &pos, m->sfn);
    put_u16(body, &pos, m->slot);
    put_u16(body, &pos, m->n_pdus);
    put_u16(body, &pos, 0);
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        const struct nfapi_rx_data_pdu *p = &m->pdus[i];
        if (need(sizeof(body), pos, 12u + p->pdu_length) != 0) return -ENOSPC;
        put_u32(body, &pos, p->handle);
        put_u16(body, &pos, p->rnti);
        put_u8 (body, &pos, p->harq_id);
        put_u8 (body, &pos, p->pdu_tag);
        put_u32(body, &pos, p->pdu_length);
        if (p->pdu_length && p->data) {
            memcpy(body + pos, p->data, p->pdu_length);
        }
        pos += p->pdu_length;
    }
    return wrap(phy_id, NFAPI_MSG_RX_DATA_IND, body, pos, out, cap, out_len);
}

int nfapi_rx_data_ind_decode(const uint8_t *body, uint32_t body_len,
                             struct nfapi_rx_data_ind *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint16_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u16(body, body_len, &pos, &m->n_pdus);
    rc |= get_u16(body, body_len, &pos, &pad);
    if (rc != 0) return rc;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        struct nfapi_rx_data_pdu *p = &m->pdus[i];
        rc |= get_u32(body, body_len, &pos, &p->handle);
        rc |= get_u16(body, body_len, &pos, &p->rnti);
        rc |= get_u8 (body, body_len, &pos, &p->harq_id);
        rc |= get_u8 (body, body_len, &pos, &p->pdu_tag);
        rc |= get_u32(body, body_len, &pos, &p->pdu_length);
        if (rc != 0) return rc;
        if (pos + p->pdu_length > body_len) return -EBADMSG;
        p->data = body + pos;
        pos += p->pdu_length;
    }
    return 0;
}

int nfapi_rach_ind_decode(const uint8_t *body, uint32_t body_len,
                          struct nfapi_rach_ind *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint16_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u16(body, body_len, &pos, &m->n_pdus);
    rc |= get_u16(body, body_len, &pos, &pad);
    if (rc != 0) return rc;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        struct nfapi_rach_pdu *p = &m->pdus[i];
        rc |= get_u16(body, body_len, &pos, &p->phy_cell_id);
        rc |= get_u8 (body, body_len, &pos, &p->symbol_index);
        rc |= get_u8 (body, body_len, &pos, &p->slot_index);
        rc |= get_u8 (body, body_len, &pos, &p->freq_index);
        rc |= get_u8 (body, body_len, &pos, &p->avg_rssi);
        rc |= get_u8 (body, body_len, &pos, &p->avg_snr);
        rc |= get_u8 (body, body_len, &pos, &p->n_preambles);
        if (rc != 0) return rc;
        if (p->n_preambles > GNB_NFAPI_RACH_PREAMBLE_CAPACITY) return -E2BIG;
        for (uint8_t j = 0; j < p->n_preambles; j++) {
            uint8_t pad8;
            rc |= get_u8 (body, body_len, &pos, &p->preambles[j].preamble_index);
            rc |= get_u8 (body, body_len, &pos, &pad8);
            rc |= get_u16(body, body_len, &pos, &p->preambles[j].timing_adv);
            rc |= get_u32(body, body_len, &pos, &p->preambles[j].power);
            if (rc != 0) return rc;
        }
    }
    return 0;
}

/* ─── SRS.ind (SCF 222.10 §3.4 SRS.indication, msg 0x0088) ─────── */

int nfapi_srs_ind_encode(uint16_t phy_id, const struct nfapi_srs_ind *m,
                         uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!m || !out || !out_len) return -EINVAL;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -EINVAL;
    uint8_t body[GNB_NFAPI_BODY_CAPACITY_BYTES];
    uint32_t pos = 0;
    put_u16(body, &pos, m->sfn);
    put_u16(body, &pos, m->slot);
    put_u16(body, &pos, m->n_pdus);
    put_u16(body, &pos, 0); /* pad to 32-bit like the other inds */
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        const struct nfapi_srs_pdu *p = &m->pdus[i];
        if (pos + 13u + p->report_len > sizeof(body)) return -ENOSPC;
        put_u32(body, &pos, p->handle);
        put_u16(body, &pos, p->rnti);
        put_u16(body, &pos, p->timing_adv);
        body[pos++] = p->num_symbols;
        body[pos++] = p->wide_band_snr;
        body[pos++] = p->num_reported_symbols;
        put_u16(body, &pos, p->report_len);
        if (p->report_len) {
            if (!p->report) return -EINVAL;
            memcpy(body + pos, p->report, p->report_len);
            pos += p->report_len;
        }
    }
    return wrap(phy_id, NFAPI_MSG_SRS_IND, body, pos, out, cap, out_len);
}

int nfapi_srs_ind_decode(const uint8_t *body, uint32_t body_len,
                         struct nfapi_srs_ind *m)
{
    if (!body || !m) return -EINVAL;
    memset(m, 0, sizeof(*m));
    uint32_t pos = 0;
    uint16_t pad; (void)pad;
    int rc = 0;
    rc |= get_u16(body, body_len, &pos, &m->sfn);
    rc |= get_u16(body, body_len, &pos, &m->slot);
    rc |= get_u16(body, body_len, &pos, &m->n_pdus);
    rc |= get_u16(body, body_len, &pos, &pad);
    if (rc != 0) return rc;
    if (m->n_pdus > GNB_NFAPI_PDU_CAPACITY) return -E2BIG;
    for (uint16_t i = 0; i < m->n_pdus; i++) {
        struct nfapi_srs_pdu *p = &m->pdus[i];
        rc |= get_u32(body, body_len, &pos, &p->handle);
        rc |= get_u16(body, body_len, &pos, &p->rnti);
        rc |= get_u16(body, body_len, &pos, &p->timing_adv);
        if (rc != 0 || pos + 3u > body_len) return -EBADMSG;
        p->num_symbols          = body[pos++];
        p->wide_band_snr        = body[pos++];
        p->num_reported_symbols = body[pos++];
        rc |= get_u16(body, body_len, &pos, &p->report_len);
        if (rc != 0) return rc;
        if (pos + p->report_len > body_len) return -EBADMSG;
        p->report = p->report_len ? body + pos : NULL;
        pos += p->report_len;
    }
    return 0;
}
