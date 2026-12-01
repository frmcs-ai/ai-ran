/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_codec.c — TS 38.323 v19.1.0 §6 byte-exact codec.
 *
 * Field bit ordering (§6.2.1): left-most is most significant, so we
 * write high bits first into each octet. All multi-octet numeric
 * fields (SN cont., FMC, FDC, K_NRP-sess ID, MAC-I) are big-endian.
 */
#include "pdcp/pdcp_codec.h"

#include <errno.h>
#include <string.h>

static void be32_put(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)(v >> 24);
    p[1] = (uint8_t)(v >> 16);
    p[2] = (uint8_t)(v >> 8);
    p[3] = (uint8_t)(v);
}
static uint32_t be32_get(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) | ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8)  | (uint32_t)p[3];
}

/* ─── Data PDU encoder (§6.2.2) ──────────────────────────────────── */

int pdcp_data_encode(enum pdcp_data_pdu_kind kind,
                     enum pdcp_sn_size sn_size,
                     const struct pdcp_data_hdr *h,
                     const uint8_t *data, uint32_t data_len,
                     uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!h || !out || !out_len) return -EINVAL;
    if (data_len && !data) return -EINVAL;
    if (sn_size != PDCP_SN12 && sn_size != PDCP_SN18) return -EINVAL;
    /* §6.3.4: "For SRBs for Uu interface, the MAC-I field is always
     * present. If integrity protection is not configured, the MAC-I
     * field is still present but should be padded with padding bits set
     * to 0." So the SRB figure carries it whatever the caller asked for;
     * for every other figure presence is the configured choice. */
    uint32_t mac_len = (h->has_mac_i || kind == PDCP_PDU_SRB) ? 4u : 0u;
    uint8_t  mac_i[4] = {0, 0, 0, 0};
    if (h->has_mac_i) memcpy(mac_i, h->mac_i, 4);

    uint32_t hdr_len;
    switch (kind) {
    case PDCP_PDU_SRB:              /* §6.2.2.1 — 12-bit SN, no D/C, mandatory MAC-I */
    case PDCP_PDU_DRB_MRB_SN12:     /* §6.2.2.2 — 12-bit SN, D/C, optional MAC-I */
    case PDCP_PDU_SL_DRB_GROUPCAST: /* §6.2.2.4 — SDU_Type + 12-bit SN, no MAC-I */
        hdr_len = 2u;
        break;
    case PDCP_PDU_DRB_MRB_SN18:     /* §6.2.2.3 — 18-bit SN, D/C, optional MAC-I */
        hdr_len = 3u;
        break;
    case PDCP_PDU_SL_SRB_UNICAST:   /* §6.2.2.5 — 12-bit SN + K_NRP-sess(16) */
    case PDCP_PDU_SL_DRB_UNI_SN12:  /* §6.2.2.6 — D/C|SDU_Type|SN12 + K_NRP */
        hdr_len = 4u;
        break;
    case PDCP_PDU_SL_DRB_UNI_SN18:  /* §6.2.2.7 — D/C|SDU_Type|SN18 + K_NRP */
        hdr_len = 5u;
        break;
    default:
        return -EINVAL;
    }

    if (hdr_len + data_len + mac_len > cap) return -ENOSPC;

    uint32_t sn_mask = (sn_size == PDCP_SN12) ? 0xFFFu : 0x3FFFFu;
    uint32_t sn = h->sn & sn_mask;

    uint8_t *p = out;
    switch (kind) {
    case PDCP_PDU_SRB:
        /* Oct 1: RRRR | SN[11:8] ; Oct 2: SN[7:0]. */
        p[0] = (uint8_t)((sn >> 8) & 0x0Fu);
        p[1] = (uint8_t)(sn & 0xFFu);
        break;
    case PDCP_PDU_DRB_MRB_SN12:
        /* Oct 1: D/C | RRR | SN[11:8] ; Oct 2: SN[7:0]. D/C=1 for Data. */
        p[0] = (uint8_t)(0x80u | ((sn >> 8) & 0x0Fu));
        p[1] = (uint8_t)(sn & 0xFFu);
        break;
    case PDCP_PDU_DRB_MRB_SN18:
        /* Oct 1: D/C | RRRRR | SN[17:16] ; Oct 2: SN[15:8] ; Oct 3: SN[7:0]. */
        p[0] = (uint8_t)(0x80u | ((sn >> 16) & 0x03u));
        p[1] = (uint8_t)((sn >> 8) & 0xFFu);
        p[2] = (uint8_t)(sn & 0xFFu);
        break;
    case PDCP_PDU_SL_DRB_GROUPCAST:
        /* Oct 1: SDU_Type(3) | R(1) | SN[11:8] ; Oct 2: SN[7:0]. */
        p[0] = (uint8_t)(((h->sdu_type & 0x07u) << 5) | ((sn >> 8) & 0x0Fu));
        p[1] = (uint8_t)(sn & 0xFFu);
        break;
    case PDCP_PDU_SL_SRB_UNICAST:
        /* Oct 1: RRRR | SN[11:8] ; Oct 2: SN[7:0] ; Oct 3-4: K_NRP-sess. */
        p[0] = (uint8_t)((sn >> 8) & 0x0Fu);
        p[1] = (uint8_t)(sn & 0xFFu);
        p[2] = (uint8_t)(h->knrp_sess_id >> 8);
        p[3] = (uint8_t)(h->knrp_sess_id & 0xFFu);
        break;
    case PDCP_PDU_SL_DRB_UNI_SN12:
        /* Oct 1: D/C | SDU_Type(3) | SN[11:8] ; Oct 2: SN[7:0] ;
         * Oct 3-4: K_NRP-sess. D/C=1 for Data. */
        p[0] = (uint8_t)(0x80u | ((h->sdu_type & 0x07u) << 4) |
                         ((sn >> 8) & 0x0Fu));
        p[1] = (uint8_t)(sn & 0xFFu);
        p[2] = (uint8_t)(h->knrp_sess_id >> 8);
        p[3] = (uint8_t)(h->knrp_sess_id & 0xFFu);
        break;
    case PDCP_PDU_SL_DRB_UNI_SN18:
        /* Oct 1: D/C | SDU_Type(3) | R(2) | SN[17:16] ; Oct 2-3: SN[15:0] ;
         * Oct 4-5: K_NRP-sess. */
        p[0] = (uint8_t)(0x80u | ((h->sdu_type & 0x07u) << 4) |
                         ((sn >> 16) & 0x03u));
        p[1] = (uint8_t)((sn >> 8) & 0xFFu);
        p[2] = (uint8_t)(sn & 0xFFu);
        p[3] = (uint8_t)(h->knrp_sess_id >> 8);
        p[4] = (uint8_t)(h->knrp_sess_id & 0xFFu);
        break;
    default: return -EINVAL;
    }

    if (data_len) memcpy(out + hdr_len, data, data_len);
    if (mac_len) memcpy(out + hdr_len + data_len, mac_i, 4);
    *out_len = hdr_len + data_len + mac_len;
    return 0;
}

/* ─── Data PDU decoder ───────────────────────────────────────────── */

int pdcp_data_decode(enum pdcp_data_pdu_kind kind,
                     enum pdcp_sn_size sn_size,
                     int expect_mac_i,
                     const uint8_t *pdu, uint32_t len,
                     struct pdcp_data_hdr *h,
                     const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !h || !data_out || !data_len) return -EINVAL;

    memset(h, 0, sizeof(*h));
    uint32_t hdr_len;
    switch (kind) {
    case PDCP_PDU_SRB: case PDCP_PDU_DRB_MRB_SN12:
    case PDCP_PDU_SL_DRB_GROUPCAST:       hdr_len = 2u; break;
    case PDCP_PDU_DRB_MRB_SN18:           hdr_len = 3u; break;
    case PDCP_PDU_SL_SRB_UNICAST:
    case PDCP_PDU_SL_DRB_UNI_SN12:        hdr_len = 4u; break;
    case PDCP_PDU_SL_DRB_UNI_SN18:        hdr_len = 5u; break;
    default: return -EINVAL;
    }

    /* §6.3.4: "For SRBs for Uu interface, the MAC-I field is always
     * present" — so the trailer is there on an SRB even when the caller
     * did not expect one, and must not be counted as payload. */
    uint32_t mac_len = (expect_mac_i || kind == PDCP_PDU_SRB) ? 4u : 0u;
    if (len < hdr_len + mac_len) return -EINVAL;

    switch (kind) {
    case PDCP_PDU_SRB:
        /* §6.3.6 R bits ignored on receive. */
        h->sn = ((uint32_t)(pdu[0] & 0x0Fu) << 8) | pdu[1];
        h->has_mac_i = 1;
        break;
    case PDCP_PDU_DRB_MRB_SN12:
        h->has_dc = 1;
        h->dc = (pdu[0] >> 7) & 0x1;
        h->sn = ((uint32_t)(pdu[0] & 0x0Fu) << 8) | pdu[1];
        h->has_mac_i = expect_mac_i;
        break;
    case PDCP_PDU_DRB_MRB_SN18:
        h->has_dc = 1;
        h->dc = (pdu[0] >> 7) & 0x1;
        h->sn = ((uint32_t)(pdu[0] & 0x03u) << 16) |
                ((uint32_t)pdu[1] << 8) | pdu[2];
        h->has_mac_i = expect_mac_i;
        break;
    case PDCP_PDU_SL_DRB_GROUPCAST:
        h->has_sdu_type = 1;
        h->sdu_type = (pdu[0] >> 5) & 0x07u;
        h->sn = ((uint32_t)(pdu[0] & 0x0Fu) << 8) | pdu[1];
        break;
    case PDCP_PDU_SL_SRB_UNICAST:
        h->sn = ((uint32_t)(pdu[0] & 0x0Fu) << 8) | pdu[1];
        h->has_knrp_sess_id = 1;
        h->knrp_sess_id = ((uint16_t)pdu[2] << 8) | pdu[3];
        h->has_mac_i = expect_mac_i;
        break;
    case PDCP_PDU_SL_DRB_UNI_SN12:
        h->has_dc = 1;
        h->dc = (pdu[0] >> 7) & 0x1;
        h->has_sdu_type = 1;
        h->sdu_type = (pdu[0] >> 4) & 0x07u;
        h->sn = ((uint32_t)(pdu[0] & 0x0Fu) << 8) | pdu[1];
        h->has_knrp_sess_id = 1;
        h->knrp_sess_id = ((uint16_t)pdu[2] << 8) | pdu[3];
        h->has_mac_i = expect_mac_i;
        break;
    case PDCP_PDU_SL_DRB_UNI_SN18:
        h->has_dc = 1;
        h->dc = (pdu[0] >> 7) & 0x1;
        h->has_sdu_type = 1;
        h->sdu_type = (pdu[0] >> 4) & 0x07u;
        h->sn = ((uint32_t)(pdu[0] & 0x03u) << 16) |
                ((uint32_t)pdu[1] << 8) | pdu[2];
        h->has_knrp_sess_id = 1;
        h->knrp_sess_id = ((uint16_t)pdu[3] << 8) | pdu[4];
        h->has_mac_i = expect_mac_i;
        break;
    default: return -EINVAL;
    }
    (void)sn_size;

    *data_out = pdu + hdr_len;
    *data_len = len - hdr_len - mac_len;
    if (h->has_mac_i) memcpy(h->mac_i, pdu + len - 4, 4);
    return 0;
}

/* ─── Control PDUs (§6.2.3) ──────────────────────────────────────── */

/* Oct 1 encoding common to all Control PDUs. §6.3.7 D/C=0, §6.3.8 PDU
 * type field selects the subtype. R bits set to 0 on encode. */
static uint8_t ctrl_oct1(enum pdcp_control_pdu_type pt) {
    return (uint8_t)((0u << 7) | ((pt & 0x07u) << 4));
}

int pdcp_status_encode(uint32_t fmc,
                       const uint8_t *bitmap, uint32_t bitmap_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (5u + bitmap_len > cap) return -ENOSPC;
    out[0] = ctrl_oct1(PDCP_CTRL_STATUS);
    be32_put(out + 1, fmc);
    if (bitmap_len) memcpy(out + 5, bitmap, bitmap_len);
    *out_len = 5u + bitmap_len;
    return 0;
}

int pdcp_status_decode(const uint8_t *pdu, uint32_t len,
                       uint32_t *fmc_out,
                       const uint8_t **bitmap_out, uint32_t *bitmap_len_out)
{
    if (!pdu || !fmc_out || !bitmap_out || !bitmap_len_out) return -EINVAL;
    if (len < 5u) return -EINVAL;
    if ((pdu[0] & 0x80u) != 0) return -EINVAL;     /* D/C must be 0 */
    if (((pdu[0] >> 4) & 0x07u) != PDCP_CTRL_STATUS) return -EINVAL;
    *fmc_out = be32_get(pdu + 1);
    *bitmap_out = pdu + 5;
    *bitmap_len_out = len - 5u;
    return 0;
}

int pdcp_rohc_fb_encode(const uint8_t *fb, uint32_t fb_len,
                        uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (1u + fb_len > cap) return -ENOSPC;
    out[0] = ctrl_oct1(PDCP_CTRL_ROHC_FB);
    if (fb_len) memcpy(out + 1, fb, fb_len);
    *out_len = 1u + fb_len;
    return 0;
}
int pdcp_rohc_fb_decode(const uint8_t *pdu, uint32_t len,
                        const uint8_t **fb_out, uint32_t *fb_len_out)
{
    if (!pdu || !fb_out || !fb_len_out || len < 1u) return -EINVAL;
    if ((pdu[0] & 0x80u) != 0 ||
        ((pdu[0] >> 4) & 0x07u) != PDCP_CTRL_ROHC_FB) return -EINVAL;
    *fb_out = pdu + 1;
    *fb_len_out = len - 1u;
    return 0;
}

int pdcp_ehc_fb_encode(const uint8_t *fb, uint32_t fb_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (1u + fb_len > cap) return -ENOSPC;
    out[0] = ctrl_oct1(PDCP_CTRL_EHC_FB);
    if (fb_len) memcpy(out + 1, fb, fb_len);
    *out_len = 1u + fb_len;
    return 0;
}
int pdcp_ehc_fb_decode(const uint8_t *pdu, uint32_t len,
                       const uint8_t **fb_out, uint32_t *fb_len_out)
{
    if (!pdu || !fb_out || !fb_len_out || len < 1u) return -EINVAL;
    if ((pdu[0] & 0x80u) != 0 ||
        ((pdu[0] >> 4) & 0x07u) != PDCP_CTRL_EHC_FB) return -EINVAL;
    *fb_out = pdu + 1;
    *fb_len_out = len - 1u;
    return 0;
}

int pdcp_udc_fb_encode(int fe_checksum_error,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (cap < 1u) return -ENOSPC;
    /* §6.2.3.4: D/C(1)=0 | PDU_Type(3)=011 | FE(1) | R(3). */
    out[0] = (uint8_t)(ctrl_oct1(PDCP_CTRL_UDC_FB) |
                       ((fe_checksum_error ? 1u : 0u) << 3));
    *out_len = 1u;
    return 0;
}
int pdcp_udc_fb_decode(const uint8_t *pdu, uint32_t len,
                       int *fe_checksum_error_out)
{
    if (!pdu || !fe_checksum_error_out || len < 1u) return -EINVAL;
    if ((pdu[0] & 0x80u) != 0 ||
        ((pdu[0] >> 4) & 0x07u) != PDCP_CTRL_UDC_FB) return -EINVAL;
    *fe_checksum_error_out = (pdu[0] >> 3) & 0x1;
    return 0;
}

int pdcp_sn_gap_encode(uint32_t fdc,
                       const uint8_t *discard_bm, uint32_t discard_bm_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (5u + discard_bm_len > cap) return -ENOSPC;
    out[0] = ctrl_oct1(PDCP_CTRL_SN_GAP);
    be32_put(out + 1, fdc);
    if (discard_bm_len) memcpy(out + 5, discard_bm, discard_bm_len);
    *out_len = 5u + discard_bm_len;
    return 0;
}
int pdcp_sn_gap_decode(const uint8_t *pdu, uint32_t len,
                       uint32_t *fdc_out,
                       const uint8_t **discard_bm_out,
                       uint32_t *discard_bm_len_out)
{
    if (!pdu || !fdc_out || !discard_bm_out || !discard_bm_len_out) return -EINVAL;
    if (len < 5u) return -EINVAL;
    if ((pdu[0] & 0x80u) != 0 ||
        ((pdu[0] >> 4) & 0x07u) != PDCP_CTRL_SN_GAP) return -EINVAL;
    *fdc_out = be32_get(pdu + 1);
    *discard_bm_out = pdu + 5;
    *discard_bm_len_out = len - 5u;
    return 0;
}

/* ─── Annex A — EHC (§A.2) ────────────────────────────────────────── */

static uint32_t ehc_hdr_size(enum pdcp_ehc_cid_len cidlen) {
    return (cidlen == PDCP_EHC_CID7) ? 1u : 2u;
}

/* Pack F/C(1) | CID(7 or 15) into `out`. */
static void ehc_oct0_write(enum pdcp_ehc_cid_len cidlen, uint8_t fc,
                           uint16_t cid, uint8_t *out)
{
    if (cidlen == PDCP_EHC_CID7) {
        out[0] = (uint8_t)(((fc & 1u) << 7) | (cid & 0x7Fu));
    } else {
        /* 15-bit CID split: CID[14:8] in Oct1 low7, CID[7:0] in Oct2. */
        out[0] = (uint8_t)(((fc & 1u) << 7) | ((cid >> 8) & 0x7Fu));
        out[1] = (uint8_t)(cid & 0xFFu);
    }
}

int pdcp_ehc_fh_encode(enum pdcp_ehc_cid_len cidlen, uint16_t cid,
                       const uint8_t *eth_hdr, uint32_t eth_hdr_len,
                       const uint8_t *payload, uint32_t payload_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    uint32_t h = ehc_hdr_size(cidlen);
    if (h + eth_hdr_len + payload_len > cap) return -ENOSPC;
    ehc_oct0_write(cidlen, 0u /* FH */, cid, out);
    if (eth_hdr_len) memcpy(out + h, eth_hdr, eth_hdr_len);
    if (payload_len) memcpy(out + h + eth_hdr_len, payload, payload_len);
    *out_len = h + eth_hdr_len + payload_len;
    return 0;
}

int pdcp_ehc_ch_encode(enum pdcp_ehc_cid_len cidlen, uint16_t cid,
                       const uint8_t *payload, uint32_t payload_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    uint32_t h = ehc_hdr_size(cidlen);
    if (h + payload_len > cap) return -ENOSPC;
    ehc_oct0_write(cidlen, 1u /* CH */, cid, out);
    if (payload_len) memcpy(out + h, payload, payload_len);
    *out_len = h + payload_len;
    return 0;
}

int pdcp_ehc_decode(enum pdcp_ehc_cid_len cidlen,
                    const uint8_t *pdu, uint32_t len,
                    uint32_t eth_hdr_len_hint,
                    int *is_fh, uint16_t *cid_out,
                    const uint8_t **eth_hdr_out,
                    const uint8_t **payload_out, uint32_t *payload_len_out)
{
    if (!pdu || !is_fh || !cid_out || !payload_out || !payload_len_out)
        return -EINVAL;
    uint32_t h = ehc_hdr_size(cidlen);
    if (len < h) return -EINVAL;
    *is_fh = ((pdu[0] >> 7) & 1u) == 0 ? 1 : 0;
    if (cidlen == PDCP_EHC_CID7) {
        *cid_out = (uint16_t)(pdu[0] & 0x7Fu);
    } else {
        *cid_out = (uint16_t)(((uint16_t)(pdu[0] & 0x7Fu) << 8) | pdu[1]);
    }
    if (*is_fh) {
        if (len < h + eth_hdr_len_hint) return -EINVAL;
        if (eth_hdr_out) *eth_hdr_out = pdu + h;
        *payload_out = pdu + h + eth_hdr_len_hint;
        *payload_len_out = len - h - eth_hdr_len_hint;
    } else {
        if (eth_hdr_out) *eth_hdr_out = NULL;
        *payload_out = pdu + h;
        *payload_len_out = len - h;
    }
    return 0;
}

int pdcp_ehc_fb_packet_encode(enum pdcp_ehc_cid_len cidlen, uint16_t cid,
                              uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    uint32_t h = ehc_hdr_size(cidlen);
    if (cap < h) return -ENOSPC;
    ehc_oct0_write(cidlen, 0u /* R=0 */, cid, out);
    *out_len = h;
    return 0;
}

int pdcp_ehc_fb_packet_decode(enum pdcp_ehc_cid_len cidlen,
                              const uint8_t *pdu, uint32_t len,
                              uint16_t *cid_out)
{
    if (!pdu || !cid_out) return -EINVAL;
    uint32_t h = ehc_hdr_size(cidlen);
    if (len < h) return -EINVAL;
    if (cidlen == PDCP_EHC_CID7) {
        *cid_out = (uint16_t)(pdu[0] & 0x7Fu);
    } else {
        *cid_out = (uint16_t)(((uint16_t)(pdu[0] & 0x7Fu) << 8) | pdu[1]);
    }
    return 0;
}

/* ─── Annex B — UDC header (§B.2.1) ──────────────────────────────── */

int pdcp_udc_encode(int fu_compressed, int fr_reset_flag,
                    uint8_t checksum4,
                    const uint8_t *data_block, uint32_t data_block_len,
                    uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (1u + data_block_len > cap) return -ENOSPC;
    out[0] = (uint8_t)(((fu_compressed  ? 1u : 0u) << 7) |
                       ((fr_reset_flag ? 1u : 0u) << 6) |
                       (checksum4 & 0x0Fu));
    if (data_block_len) memcpy(out + 1, data_block, data_block_len);
    *out_len = 1u + data_block_len;
    return 0;
}

int pdcp_udc_decode(const uint8_t *pdu, uint32_t len,
                    int *fu_compressed, int *fr_reset_flag,
                    uint8_t *checksum4,
                    const uint8_t **data_block_out,
                    uint32_t *data_block_len_out)
{
    if (!pdu || !fu_compressed || !fr_reset_flag || !checksum4 ||
        !data_block_out || !data_block_len_out || len < 1u) return -EINVAL;
    *fu_compressed = (pdu[0] >> 7) & 1;
    *fr_reset_flag = (pdu[0] >> 6) & 1;
    *checksum4     = pdu[0] & 0x0Fu;
    *data_block_out    = pdu + 1;
    *data_block_len_out = len - 1u;
    return 0;
}
