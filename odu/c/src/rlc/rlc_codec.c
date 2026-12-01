/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_codec.c — TS 38.322 v19.2.0 §6.2 PDU codec.
 *
 * Every bit position is from the figures in §6.2.2. No heuristics.
 */
#include "rlc/rlc_codec.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RLC
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

/* ─── bit writer/reader for STATUS PDU ─────────────────────────── */

struct bw { uint8_t *buf; uint32_t cap; uint32_t bit_pos; int err; };

static void bw_put(struct bw *w, uint32_t v, uint32_t nbits) {
    if (w->err) return;
    if ((w->bit_pos + nbits + 7) / 8 > w->cap) { w->err = -ENOSPC; return; }
    for (uint32_t i = 0; i < nbits; i++) {
        uint32_t bit = (v >> (nbits - 1 - i)) & 1u;
        uint32_t byte = w->bit_pos >> 3;
        uint32_t off  = 7 - (w->bit_pos & 7);
        w->buf[byte] = (uint8_t)((w->buf[byte] & ~(1u << off)) | (bit << off));
        w->bit_pos++;
    }
}

struct br { const uint8_t *buf; uint32_t len; uint32_t bit_pos; int err; };

static uint32_t br_get(struct br *r, uint32_t nbits) {
    if (r->err) return 0;
    if ((r->bit_pos + nbits + 7) / 8 > r->len) { r->err = -EBADMSG; return 0; }
    uint32_t v = 0;
    for (uint32_t i = 0; i < nbits; i++) {
        uint32_t byte = r->bit_pos >> 3;
        uint32_t off  = 7 - (r->bit_pos & 7);
        v = (v << 1) | ((r->buf[byte] >> off) & 1u);
        r->bit_pos++;
    }
    return v;
}

/* ─── TMD (§6.2.2.2) ────────────────────────────────────────────── */

int rlc_tmd_encode(const uint8_t *sdu, uint32_t len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!sdu || !out || !out_len) return -EINVAL;
    if (len > cap) return -ENOSPC;
    if (len) memcpy(out, sdu, len);
    *out_len = len;
    return 0;
}

int rlc_tmd_decode(const uint8_t *pdu, uint32_t len,
                   const uint8_t **sdu_out, uint32_t *sdu_len)
{
    if (!pdu || !sdu_out || !sdu_len) return -EINVAL;
    *sdu_out = pdu;
    *sdu_len = len;
    return 0;
}

/* ─── UMD (§6.2.2.3) ────────────────────────────────────────────── */

int rlc_umd_encode_complete(const uint8_t *sdu, uint32_t sdu_len,
                            uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if ((uint64_t)sdu_len + 1u > cap) return -ENOSPC;
    /* Figure 6.2.2.3-1: octet 1 = SI(2)=00 | R(6). */
    out[0] = 0x00;
    if (sdu_len && sdu) memcpy(out + 1, sdu, sdu_len);
    *out_len = sdu_len + 1u;
    return 0;
}

int rlc_umd_encode_first(enum rlc_um_sn_size sn_size, uint32_t sn,
                         const uint8_t *data, uint32_t data_len,
                         uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;

    uint32_t hdr = (sn_size == RLC_UM_SN6) ? 1u : 2u;
    if ((uint64_t)data_len + hdr > cap) return -ENOSPC;

    if (sn_size == RLC_UM_SN6) {
        /* Figure 6.2.2.3-2: octet 1 = SI(2)=01 | SN(6). */
        if (sn > 0x3Fu) return -ERANGE;
        out[0] = (uint8_t)((RLC_SI_FIRST & 0x3u) << 6) | (uint8_t)(sn & 0x3Fu);
    } else {
        /* Figure 6.2.2.3-3: octet 1 = SI(2)=01 | R(2) | SN[11:8]; octet 2 = SN[7:0]. */
        if (sn > 0xFFFu) return -ERANGE;
        out[0] = (uint8_t)((RLC_SI_FIRST & 0x3u) << 6) |
                 (uint8_t)((sn >> 8) & 0x0Fu);
        out[1] = (uint8_t)(sn & 0xFFu);
    }
    if (data_len && data) memcpy(out + hdr, data, data_len);
    *out_len = data_len + hdr;
    return 0;
}

int rlc_umd_encode_with_so(enum rlc_um_sn_size sn_size, enum rlc_si si,
                           uint32_t sn, uint16_t so,
                           const uint8_t *data, uint32_t data_len,
                           uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (si != RLC_SI_LAST && si != RLC_SI_MIDDLE) return -EINVAL;

    uint32_t hdr = (sn_size == RLC_UM_SN6) ? 3u : 4u;
    if ((uint64_t)data_len + hdr > cap) return -ENOSPC;

    if (sn_size == RLC_UM_SN6) {
        /* Figure 6.2.2.3-4: octet 1 = SI(2) | SN(6); octets 2-3 = SO. */
        if (sn > 0x3Fu) return -ERANGE;
        out[0] = (uint8_t)((si & 0x3u) << 6) | (uint8_t)(sn & 0x3Fu);
        out[1] = (uint8_t)(so >> 8);
        out[2] = (uint8_t)(so & 0xFFu);
    } else {
        /* Figure 6.2.2.3-5: octet 1 = SI(2) | R(2) | SN[11:8];
         *                   octet 2 = SN[7:0]; octets 3-4 = SO. */
        if (sn > 0xFFFu) return -ERANGE;
        out[0] = (uint8_t)((si & 0x3u) << 6) |
                 (uint8_t)((sn >> 8) & 0x0Fu);
        out[1] = (uint8_t)(sn & 0xFFu);
        out[2] = (uint8_t)(so >> 8);
        out[3] = (uint8_t)(so & 0xFFu);
    }
    if (data_len && data) memcpy(out + hdr, data, data_len);
    *out_len = data_len + hdr;
    return 0;
}

int rlc_umd_decode(enum rlc_um_sn_size sn_size,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_um_hdr *out_hdr,
                   const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !out_hdr || !data_out || !data_len) return -EINVAL;
    if (len < 1u) return -EBADMSG;

    enum rlc_si si = (enum rlc_si)((pdu[0] >> 6) & 0x3u);
    out_hdr->si     = si;
    out_hdr->has_sn = (si == RLC_SI_COMPLETE) ? 0 : 1;
    out_hdr->has_so = (si == RLC_SI_LAST || si == RLC_SI_MIDDLE) ? 1 : 0;
    out_hdr->sn     = 0;
    out_hdr->so     = 0;

    if (si == RLC_SI_COMPLETE) {
        /* Figure 6.2.2.3-1: 1-byte header, SN/SO absent. R bits ignored. */
        out_hdr->hdr_len = 1u;
    } else if (sn_size == RLC_UM_SN6) {
        /* 6-bit SN formats. Header: byte 0 = SI|SN6, optional +2 for SO. */
        out_hdr->sn = (uint32_t)(pdu[0] & 0x3Fu);
        if (out_hdr->has_so) {
            if (len < 3u) return -EBADMSG;
            out_hdr->so = ((uint16_t)pdu[1] << 8) | pdu[2];
            out_hdr->hdr_len = 3u;
        } else {
            out_hdr->hdr_len = 1u;
        }
    } else {
        /* 12-bit SN formats. Byte 0 = SI(2) | R(2) | SN[11:8]. */
        if (len < 2u) return -EBADMSG;
        out_hdr->sn = (((uint32_t)(pdu[0] & 0x0Fu)) << 8) | pdu[1];
        if (out_hdr->has_so) {
            if (len < 4u) return -EBADMSG;
            out_hdr->so = ((uint16_t)pdu[2] << 8) | pdu[3];
            out_hdr->hdr_len = 4u;
        } else {
            out_hdr->hdr_len = 2u;
        }
    }
    if (len < out_hdr->hdr_len) return -EBADMSG;
    *data_out = pdu + out_hdr->hdr_len;
    *data_len = len - out_hdr->hdr_len;
    return 0;
}

/* ─── AMD (§6.2.2.4) ────────────────────────────────────────────── */

int rlc_amd_encode(enum rlc_am_sn_size sn_size,
                   const struct rlc_am_hdr *h,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!h || !out || !out_len) return -EINVAL;
    if (!h->dc) return -EINVAL;

    int has_so = (h->si == RLC_SI_LAST || h->si == RLC_SI_MIDDLE);
    uint32_t hdr = (sn_size == RLC_AM_SN12) ? (has_so ? 4u : 2u)
                                             : (has_so ? 5u : 3u);
    if ((uint64_t)data_len + hdr > cap) return -ENOSPC;

    if (sn_size == RLC_AM_SN12) {
        if (h->sn > 0xFFFu) return -ERANGE;
        /* Figure 6.2.2.4-1 / -3: octet 1 = D/C | P | SI(2) | SN[11:8]. */
        out[0] = (uint8_t)(((h->dc ? 1u : 0u) << 7) |
                           ((h->p  ? 1u : 0u) << 6) |
                           ((h->si & 0x3u)    << 4) |
                           ((h->sn >> 8) & 0x0Fu));
        out[1] = (uint8_t)(h->sn & 0xFFu);
        if (has_so) {
            out[2] = (uint8_t)(h->so >> 8);
            out[3] = (uint8_t)(h->so & 0xFFu);
        }
    } else {
        if (h->sn > 0x3FFFFu) return -ERANGE;
        /* Figure 6.2.2.4-2 / -4: octet 1 = D/C | P | SI(2) | R(2) | SN[17:16];
         *                       octet 2 = SN[15:8]; octet 3 = SN[7:0]. */
        out[0] = (uint8_t)(((h->dc ? 1u : 0u) << 7) |
                           ((h->p  ? 1u : 0u) << 6) |
                           ((h->si & 0x3u)    << 4) |
                           ((h->sn >> 16) & 0x03u));
        out[1] = (uint8_t)((h->sn >> 8) & 0xFFu);
        out[2] = (uint8_t)(h->sn & 0xFFu);
        if (has_so) {
            out[3] = (uint8_t)(h->so >> 8);
            out[4] = (uint8_t)(h->so & 0xFFu);
        }
    }
    if (data_len && data) memcpy(out + hdr, data, data_len);
    *out_len = data_len + hdr;
    return 0;
}

int rlc_amd_decode(enum rlc_am_sn_size sn_size,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_am_hdr *h,
                   const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !h || !data_out || !data_len) return -EINVAL;
    if (len < 2u) return -EBADMSG;

    h->dc = (pdu[0] >> 7) & 0x1u;
    if (!h->dc) return -EBADMSG; /* Control PDU decoded via rlc_status_decode */
    h->p  = (pdu[0] >> 6) & 0x1u;
    h->si = (enum rlc_si)((pdu[0] >> 4) & 0x3u);
    int has_so = (h->si == RLC_SI_LAST || h->si == RLC_SI_MIDDLE);
    h->has_so = has_so;

    if (sn_size == RLC_AM_SN12) {
        h->sn = (((uint32_t)(pdu[0] & 0x0Fu)) << 8) | pdu[1];
        if (has_so) {
            if (len < 4u) return -EBADMSG;
            h->so = ((uint16_t)pdu[2] << 8) | pdu[3];
            h->hdr_len = 4u;
        } else {
            h->hdr_len = 2u;
        }
    } else {
        if (len < 3u) return -EBADMSG;
        h->sn = (((uint32_t)(pdu[0] & 0x03u)) << 16) |
                (((uint32_t)pdu[1]) << 8) | pdu[2];
        if (has_so) {
            if (len < 5u) return -EBADMSG;
            h->so = ((uint16_t)pdu[3] << 8) | pdu[4];
            h->hdr_len = 5u;
        } else {
            h->hdr_len = 3u;
        }
    }
    if (len < h->hdr_len) return -EBADMSG;
    *data_out = pdu + h->hdr_len;
    *data_len = len - h->hdr_len;
    return 0;
}

/* ─── STATUS (§6.2.2.5) ─────────────────────────────────────────── */

/* Figure 6.2.2.5-1 / -2: one NACK entry is a NACK_SN with E1, E2 and E3
 * padded by R bits to the next byte boundary — two bytes for a 12 bit
 * SN, three for an 18 bit SN — followed by the optional SOstart+SOend
 * pair (§6.2.3.14/.15, "Length: 16 bits" each) and the optional NACK
 * range byte (§6.2.3.17, "Length: 8 bits"). */
uint32_t rlc_status_nack_len(enum rlc_am_sn_size sn_size,
                             const struct rlc_nack *nack)
{
    uint32_t bits = ((uint32_t)sn_size + 3u + 7u) & ~7u;
    if (nack && nack->has_so)    bits += 32u;  /* SOstart + SOend */
    if (nack && nack->has_range) bits += 8u;   /* NACK range      */
    return bits / 8u;
}

uint32_t rlc_status_encoded_len(enum rlc_am_sn_size sn_size,
                                const struct rlc_nack *nacks,
                                uint32_t n_nacks)
{
    /* D/C(1) + CPT(3) + ACK_SN(12 or 18) + E1(1), padded with R bits to
     * a byte boundary: three bytes for either SN length. */
    uint32_t len = ((1u + 3u + (uint32_t)sn_size + 1u + 7u) & ~7u) / 8u;
    for (uint32_t i = 0; i < n_nacks; i++) {
        len += rlc_status_nack_len(sn_size, nacks ? &nacks[i] : NULL);
    }
    return len;
}

int rlc_status_encode_full(enum rlc_am_sn_size sn_size,
                           uint32_t ack_sn,
                           const struct rlc_nack *nacks, uint32_t n_nacks,
                           uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (sn_size != RLC_AM_SN12 && sn_size != RLC_AM_SN18) return -EINVAL;
    uint32_t sn_bits = (uint32_t)sn_size;

    /* Exact encoded size from the Figure 6.2.2.5-1 / -2 layouts, so a
     * grant is refused only when the PDU genuinely does not fit. The
     * previous "cap < 64" floor was invented: a STATUS PDU with no NACK
     * is three bytes for both SN lengths, and refusing it left the peer
     * with no acknowledgement at all under a small grant.
     *
     * The zero-fill covers exactly those bytes, which is what makes the
     * pad bits satisfy §6.2.3.8: "The R field is a reserved field for
     * this release of the protocol. The transmitting entity shall set
     * the R field to "0"." */
    uint32_t need = rlc_status_encoded_len(sn_size, nacks, n_nacks);
    if (cap < need) return -ENOSPC;
    memset(out, 0, need);
    struct bw w = { .buf = out, .cap = cap };

    /* Common header:
     *   D/C(1) = 0 (Control PDU, §6.2.3.6)
     *   CPT(3) = 000 (STATUS PDU, §6.2.3.9)
     *   ACK_SN  (§6.2.3.10)  — 12 or 18 bits
     *   E1(1)   (§6.2.3.11)
     *   R bits to byte-align after (ACK_SN + E1). */
    bw_put(&w, 0u, 1);             /* D/C = 0              */
    bw_put(&w, 0u, 3);             /* CPT = 000 (STATUS)   */
    bw_put(&w, ack_sn, sn_bits);
    bw_put(&w, n_nacks > 0 ? 1u : 0u, 1); /* E1          */

    /* Pad to byte boundary with reserved bits. 12-bit SN:
     *   1 + 3 + 12 + 1 = 17 bits → pad 7.  18-bit SN:
     *   1 + 3 + 18 + 1 = 23 bits → pad 1.  Both yield a byte align. */
    while (w.bit_pos & 7u) bw_put(&w, 0u, 1);

    for (uint32_t i = 0; i < n_nacks; i++) {
        const struct rlc_nack *n = &nacks[i];
        bw_put(&w, n->nack_sn, sn_bits);

        /* Is there another NACK_SN after this one? */
        int more = (i + 1u < n_nacks);
        bw_put(&w, more ? 1u : 0u, 1);              /* E1 */
        bw_put(&w, n->has_so ? 1u : 0u, 1);         /* E2 */
        bw_put(&w, n->has_range ? 1u : 0u, 1);      /* E3 */

        /* 18-bit SN has an extra R bit to pad the "NACK_SN..E3" byte. */
        if (sn_size == RLC_AM_SN18) bw_put(&w, 0u, 1);

        /* Pad to byte boundary before optional SO/NACK_range. */
        while (w.bit_pos & 7u) bw_put(&w, 0u, 1);

        if (n->has_so) {
            bw_put(&w, n->so_start, 16);
            bw_put(&w, n->so_end,   16);
        }
        if (n->has_range) {
            bw_put(&w, n->nack_range, 8);
        }
    }
    if (w.err) return w.err;
    *out_len = (w.bit_pos + 7u) / 8u;
    return 0;
}

int rlc_status_decode_full(enum rlc_am_sn_size sn_size,
                           const uint8_t *pdu, uint32_t len,
                           uint32_t *ack_sn_out,
                           struct rlc_nack *nacks, uint32_t cap,
                           uint32_t *n_nacks_out)
{
    if (!pdu || !ack_sn_out || !n_nacks_out) return -EINVAL;
    if (len < 3u) return -EBADMSG;
    if (sn_size != RLC_AM_SN12 && sn_size != RLC_AM_SN18) return -EINVAL;
    uint32_t sn_bits = (uint32_t)sn_size;

    struct br r = { .buf = pdu, .len = len };
    uint32_t dc  = br_get(&r, 1);
    uint32_t cpt = br_get(&r, 3);
    if (dc != 0u || cpt != 0u) return -EBADMSG;

    *ack_sn_out = br_get(&r, sn_bits);
    uint32_t e1 = br_get(&r, 1);
    while (r.bit_pos & 7u) (void)br_get(&r, 1);

    uint32_t count = 0;
    while (e1) {
        struct rlc_nack n = {0};
        n.nack_sn = br_get(&r, sn_bits);
        uint32_t next_e1 = br_get(&r, 1);
        uint32_t e2      = br_get(&r, 1);
        uint32_t e3      = br_get(&r, 1);
        if (sn_size == RLC_AM_SN18) (void)br_get(&r, 1);
        while (r.bit_pos & 7u) (void)br_get(&r, 1);

        if (e2) {
            n.has_so   = 1;
            n.so_start = (uint16_t)br_get(&r, 16);
            n.so_end   = (uint16_t)br_get(&r, 16);
        }
        if (e3) {
            n.has_range  = 1;
            n.nack_range = (uint8_t)br_get(&r, 8);
        }
        if (nacks && count < cap) nacks[count] = n;
        count++;
        e1 = next_e1;
    }
    if (r.err) return r.err;
    *n_nacks_out = count;
    return 0;
}
