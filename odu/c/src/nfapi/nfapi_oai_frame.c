/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_oai_frame.c — see nfapi_oai_frame.h. Byte-for-byte mirror of
 * codecs/gen/nfapi/oaiwire (Go), whose golden tests pin this format
 * against a live OAI capture.
 */
#include "nfapi/nfapi_oai_frame.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"

#include <string.h>

/* ─── CRC-32 (zlib-compatible) ─────────────────────────────────── */

static uint32_t crc_table[256];
static int      crc_table_ready;

static void crc_init(void)
{
    for (uint32_t n = 0; n < 256; n++) {
        uint32_t c = n;
        for (int k = 0; k < 8; k++)
            c = (c & 1) ? 0xEDB88320u ^ (c >> 1) : c >> 1;
        crc_table[n] = c;
    }
    crc_table_ready = 1;
}

uint32_t nfapi_oai_crc32(uint32_t crc, const uint8_t *buf, uint32_t len)
{
    if (!crc_table_ready)
        crc_init();
    crc = ~crc;
    for (uint32_t i = 0; i < len; i++)
        crc = crc_table[(crc ^ buf[i]) & 0xFF] ^ (crc >> 8);
    return ~crc;
}

/* ─── Helpers ──────────────────────────────────────────────────── */

static void put16(uint8_t *p, uint16_t v) { p[0] = (uint8_t)(v >> 8); p[1] = (uint8_t)v; }
static void put32(uint8_t *p, uint32_t v)
{
    p[0] = (uint8_t)(v >> 24); p[1] = (uint8_t)(v >> 16);
    p[2] = (uint8_t)(v >> 8);  p[3] = (uint8_t)v;
}
static uint16_t get16(const uint8_t *p) { return (uint16_t)((p[0] << 8) | p[1]); }
static uint32_t get32(const uint8_t *p)
{
    return ((uint32_t)p[0] << 24) | ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8) | p[3];
}

uint32_t nfapi_oai_checksum(const uint8_t *frame, uint32_t len)
{
    static const uint8_t zeros[4] = {0, 0, 0, 0};
    uint32_t c = nfapi_oai_crc32(0, frame, 10);
    c = nfapi_oai_crc32(c, zeros, 4);
    if (len > NFAPI_OAI_P7_HDR_LEN)
        c = nfapi_oai_crc32(c, frame + NFAPI_OAI_P7_HDR_LEN,
                            len - NFAPI_OAI_P7_HDR_LEN);
    return ~c;
}

int nfapi_oai_wrap(const uint8_t *in, uint32_t in_len, uint8_t seq,
                   uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (in_len < 8)
        return -1;
    uint32_t body_len = in_len - 8;
    uint32_t total    = NFAPI_OAI_P7_HDR_LEN + body_len;
    if (cap < total)
        return -1;
    memcpy(out, in, 4);            /* phy_id + msg_id unchanged */
    put32(out + 4, total);
    put16(out + 8, (uint16_t)seq); /* M=0, segment=0 */
    /* checksum written last */
    put32(out + 14, 0);            /* transmit timestamp */
    if (body_len)
        memcpy(out + NFAPI_OAI_P7_HDR_LEN, in + 8, body_len);
    put32(out + 10, nfapi_oai_checksum(out, total));
    *out_len = total;
    return 0;
}

int nfapi_oai_unwrap(const uint8_t *in, uint32_t in_len,
                     uint8_t *out, uint32_t cap, uint32_t *out_len,
                     uint16_t *msg_id)
{
    if (in_len < NFAPI_OAI_P7_HDR_LEN)
        return -1;
    *msg_id = get16(in + 2);
    uint32_t total = get32(in + 4);
    if (total < NFAPI_OAI_P7_HDR_LEN || total > in_len)
        return -1;
    uint16_t segseq = get16(in + 8);
    if (segseq & 0xFF00u) /* M bit or segment != 0 */
        return -3;
    uint32_t want = get32(in + 10);
    if (nfapi_oai_checksum(in, total) != want)
        return -2;
    uint32_t body_len = total - NFAPI_OAI_P7_HDR_LEN;
    if (cap < 8 + body_len)
        return -1;
    memcpy(out, in, 4);
    put32(out + 4, 8 + body_len);
    if (body_len)
        memcpy(out + 8, in + NFAPI_OAI_P7_HDR_LEN, body_len);
    *out_len = 8 + body_len;
    return 0;
}
