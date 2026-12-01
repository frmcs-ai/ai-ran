/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_udc.c — UDC DEFLATE engine (TS 38.323 §5.14 + Annex B).
 * See pdcp_udc.h for the contract.
 *
 * TS 38.323 5.14.1: "The UDC protocol is based on IETF RFC
 * 1951 (DEFLATE Compressed Data Format Specification) [19]."
 */
#include "pdcp/pdcp_udc.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>
#include <zlib.h>

/* Annex B.2.2.3 computes the checksum from the ends of the compression
 * buffer, so each direction tracks the first four and last four bytes
 * it has put into its buffer. zlib owns the window itself and does not
 * expose it; these shadow the same byte stream. */
struct udc_buf_ends {
    uint8_t  first[4];
    uint8_t  last[4];
    uint32_t nbytes;
};

struct udc_ctx {
    z_stream tx;          /* raw deflate, continuous history */
    z_stream rx;          /* raw inflate, continuous history */
    int      tx_live;
    int      rx_live;
    int      first_after_reset;  /* → FR=1 on next compress */
    struct udc_buf_ends tx_buf;  /* bytes fed into the TX buffer   */
    struct udc_buf_ends rx_buf;  /* bytes recovered into RX buffer */
};

/* TS 38.323 B.2.2.3: "The checksum is derived from the values of the
 * first 4 bytes and the last 4 bytes in the whole compression buffer.
 * The calculation is described as follows: Each byte is divided into
 * two 4-bit numbers. The 16 4-bit numbers are added together to obtain
 * a sum; The checksum is one's complement of the right-most 4 bits
 * (i.e. 4 LSB) of the sum."
 *
 * Checked against the worked example in B.2.3: nibble sum 0x86, LSB
 * nibble 0110, one's complement 1001 — which is what this returns.
 *
 * The clause does not say what to use before the buffer holds eight
 * bytes; the unwritten positions stay zero, which both ends compute
 * identically. */
static uint8_t udc_checksum(const struct udc_buf_ends *b) {
    uint32_t sum = 0;
    for (int i = 0; i < 4; i++) {
        sum += (uint32_t)(b->first[i] >> 4) + (uint32_t)(b->first[i] & 0x0Fu);
        sum += (uint32_t)(b->last[i]  >> 4) + (uint32_t)(b->last[i]  & 0x0Fu);
    }
    return (uint8_t)(~sum & 0x0Fu);
}

/* B.2.2.3: the checksum is "calculated by the content of current
 * compression buffer before the current packet is put into buffer", so
 * callers read udc_checksum() first and only then append here. */
static void udc_buf_append(struct udc_buf_ends *b,
                           const uint8_t *in, uint32_t in_len)
{
    for (uint32_t i = 0; i < in_len; i++) {
        if (b->nbytes < 4u) b->first[b->nbytes] = in[i];
        b->last[0] = b->last[1];
        b->last[1] = b->last[2];
        b->last[2] = b->last[3];
        b->last[3] = in[i];
        b->nbytes++;
    }
}

static int streams_init(struct udc_ctx *u) {
    memset(&u->tx, 0, sizeof(u->tx));
    memset(&u->rx, 0, sizeof(u->rx));
    /* Raw DEFLATE (windowBits -15 per RFC 1951, no zlib wrapper) —
     * the Annex B compression buffer is the 32 KiB sliding window. */
    if (deflateInit2(&u->tx, Z_DEFAULT_COMPRESSION, Z_DEFLATED,
                     -15, 8, Z_DEFAULT_STRATEGY) != Z_OK) {
        return -EIO;
    }
    u->tx_live = 1;
    if (inflateInit2(&u->rx, -15) != Z_OK) {
        deflateEnd(&u->tx);
        u->tx_live = 0;
        return -EIO;
    }
    u->rx_live = 1;
    u->first_after_reset = 1;
    /* A reset empties the compression buffer, so the ends go with it. */
    memset(&u->tx_buf, 0, sizeof(u->tx_buf));
    memset(&u->rx_buf, 0, sizeof(u->rx_buf));
    return 0;
}

static void streams_end(struct udc_ctx *u) {
    if (u->tx_live) { deflateEnd(&u->tx); u->tx_live = 0; }
    if (u->rx_live) { inflateEnd(&u->rx); u->rx_live = 0; }
}

struct udc_ctx *udc_ctx_new(void) {
    struct udc_ctx *u = calloc(1, sizeof(*u));
    if (!u) return NULL;
    if (streams_init(u) != 0) {
        free(u);
        return NULL;
    }
    return u;
}

void udc_ctx_free(struct udc_ctx *u) {
    if (!u) return;
    streams_end(u);
    free(u);
}

int udc_ctx_reset(struct udc_ctx *u) {
    if (!u) return -EINVAL;
    streams_end(u);
    return streams_init(u);
}

int udc_compress(struct udc_ctx *u,
                 const uint8_t *in, uint32_t in_len,
                 uint8_t *out, uint32_t out_size, uint32_t *out_len,
                 int *fr, uint8_t *cks) {
    if (!u || !in || !out || !out_len || !fr || !cks) return -EINVAL;
    *fr = u->first_after_reset;
    *cks = udc_checksum(&u->tx_buf);

    u->tx.next_in   = (Bytef *)(uintptr_t)in;
    u->tx.avail_in  = in_len;
    u->tx.next_out  = out;
    u->tx.avail_out = out_size;
    /* Z_SYNC_FLUSH: emit a complete deflate block for this SDU while
     * keeping the window for the next one (byte-continuous buffer). */
    if (deflate(&u->tx, Z_SYNC_FLUSH) != Z_OK || u->tx.avail_in != 0) {
        /* Unrecoverable mid-stream — reset so the next SDU can FR. */
        (void)udc_ctx_reset(u);
        return -EIO;
    }
    *out_len = out_size - u->tx.avail_out;
    udc_buf_append(&u->tx_buf, in, in_len);
    u->first_after_reset = 0;
    return 0;
}

int udc_decompress(struct udc_ctx *u, int fr, uint8_t cks,
                   const uint8_t *in, uint32_t in_len,
                   uint8_t *out, uint32_t out_size, uint32_t *out_len) {
    if (!u || !in || !out || !out_len) return -EINVAL;
    if (fr) {
        /* §5.14.2: FR=1 → peer reset its buffer; mirror it. */
        streams_end(u);
        int rc = streams_init(u);
        if (rc != 0) return rc;
    }
    if (cks != udc_checksum(&u->rx_buf)) {
        /* Buffer desync (lost/reordered compressed PDU) — Annex B
         * checksum failure. Caller drives UDC feedback (FE=1). */
        return -EBADMSG;
    }
    u->rx.next_in   = (Bytef *)(uintptr_t)in;
    u->rx.avail_in  = in_len;
    u->rx.next_out  = out;
    u->rx.avail_out = out_size;
    int zrc = inflate(&u->rx, Z_SYNC_FLUSH);
    if ((zrc != Z_OK && zrc != Z_BUF_ERROR) || u->rx.avail_in != 0) {
        return -EBADMSG;
    }
    *out_len = out_size - u->rx.avail_out;
    udc_buf_append(&u->rx_buf, out, *out_len);
    return 0;
}
