/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_udc.h — Uplink Data Compression engine (TS 38.323 §5.14 +
 * Annex B).
 *
 * TS 38.323 5.14.1: "The UDC protocol is based on IETF RFC
 * 1951 (DEFLATE Compressed Data Format Specification) [19]."
 *
 * DEFLATE over a byte-continuous per-entity compression buffer: each
 * SDU is deflated with Z_SYNC_FLUSH so the sliding window carries
 * across SDUs — that cross-packet history is where UDC's gain over
 * per-packet compression comes from.
 *
 * The 4-bit validation checksum is the one Annex B.2.2.3 specifies:
 * the nibble sum of the first four and the last four bytes of the
 * compression buffer, one's-complemented, computed over the buffer as
 * it stood BEFORE the current SDU. Both ends track it independently,
 * so any lost/reordered compressed PDU shows up as a checksum mismatch
 * and surfaces as -EBADMSG (the caller then drives the UDC feedback /
 * FR reset per §5.14.2).
 */
#ifndef GNB_PDCP_UDC_H
#define GNB_PDCP_UDC_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

struct udc_ctx;

/* One context per PDCP entity direction pair (deflate for TX,
 * inflate for RX). NULL on allocation failure. */
struct udc_ctx *udc_ctx_new(void);
void            udc_ctx_free(struct udc_ctx *u);

/* §5.14.1 / §5.1.2: reset both stream histories (FR handling /
 * entity re-establishment). Returns 0. */
int udc_ctx_reset(struct udc_ctx *u);

/* Compress one SDU. On success *out_len is the deflated length,
 * *fr is 1 when this is the first SDU after a (re)set and *cks the
 * 4-bit validation checksum to carry in the UDC header. Falls back
 * to -EIO only on internal zlib failure (caller then sends FU=0
 * passthrough). */
int udc_compress(struct udc_ctx *u,
                 const uint8_t *in, uint32_t in_len,
                 uint8_t *out, uint32_t out_size, uint32_t *out_len,
                 int *fr, uint8_t *cks);

/* Decompress one SDU produced by udc_compress. fr=1 resets the
 * inflate history first (§5.14.2); cks is validated against the
 * local stream state (-EBADMSG on desync). */
int udc_decompress(struct udc_ctx *u, int fr, uint8_t cks,
                   const uint8_t *in, uint32_t in_len,
                   uint8_t *out, uint32_t out_size, uint32_t *out_len);

#ifdef __cplusplus
}
#endif

#endif /* GNB_PDCP_UDC_H */
