/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_rohc.h — Robust Header Compression for PDCP (TS 38.323 §5.7).
 *
 * TS 38.323 5.7.1: "The ROHC protocol is based on the Robust
 * Header Compression (ROHC) framework defined in RFC 5795 [7]."
 *
 * The checked-in TS 38.323 does not reproduce the referenced IETF wire
 * formats. Consequently the in-tree codec prototype is not a production
 * implementation and constructors fail with ENOTSUP unless an explicitly
 * test-only GNB_TEST_EXTERNAL_ROHC_PROTOTYPE build opts into it. Production
 * must integrate and validate a complete external codec before enabling ROHC.
 */
#ifndef GNB_PDCP_ROHC_H
#define GNB_PDCP_ROHC_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

/* External profile identifiers retained only for the isolated prototype. */
#define ROHC_PROFILE_UNCOMPRESSED 0x0000u
#define ROHC_PROFILE_RTP_UDP_IP   0x0001u
#define ROHC_PROFILE_UDP_IP       0x0002u
#define ROHC_PROFILE_ESP_IP       0x0003u
/* Profile identifiers are IETF, referenced by
 * TS 38.323 5.7.1: "The ROHC protocol is based on the
 * Robust Header Compression (ROHC) framework defined
 * in RFC 5795 [7]." The numbering belongs to the RFCs. */
#define ROHC_PROFILE_IP_ONLY      0x0004u

/* Compressor / decompressor handles. Both are addressable by CID. */
struct rohc_compressor;
struct rohc_decompressor;

/* No in-tree external-RFC codec is shipped. Constructors return
 * NULL/ENOTSUP until a separately verified provider is integrated. */
struct rohc_compressor   *rohc_compressor_new  (uint8_t max_cid);
struct rohc_decompressor *rohc_decompressor_new(uint8_t max_cid);

void rohc_compressor_destroy  (struct rohc_compressor *c);
void rohc_decompressor_destroy(struct rohc_decompressor *d);

/* Enable a profile on the instance. Profile 0x0000 is always enabled.
 * Returns 0 on success, -EINVAL for unknown profile. */
int  rohc_compressor_enable_profile  (struct rohc_compressor *c,   uint16_t profile);
int  rohc_decompressor_enable_profile(struct rohc_decompressor *d, uint16_t profile);

/* Compress one IP packet. The compressor picks the most-specific
 * profile that matches (UDP/IP → 0x0002, anything else → 0x0000).
 * `in`/`in_len` is the original packet; `out`/`out_size` receives the
 * compressed form; `out_len` is set on success. Returns 0 on success,
 * -ENOSPC if the output buffer is too small. */
int rohc_compress(struct rohc_compressor *c,
                  const uint8_t *in, uint32_t in_len,
                  uint8_t *out, uint32_t out_size, uint32_t *out_len);

/* Decompress one RoHC packet. Returns 0 on success. */
int rohc_decompress(struct rohc_decompressor *d,
                    const uint8_t *in, uint32_t in_len,
                    uint8_t *out, uint32_t out_size, uint32_t *out_len);

/* Per-instance counters. */
struct rohc_stats {
    uint64_t packets_in;
    uint64_t packets_out;
    uint64_t bytes_in;
    uint64_t bytes_out;
    uint64_t crc_failures;
    uint64_t context_misses;
    uint64_t profile_uncompressed;
    uint64_t profile_udp_ip;
    /* Reserved for a future verified external codec provider. */
    uint64_t udp_ip_uo0;   /* 3-byte header: all fields inferred     */
    uint64_t udp_ip_uo1;   /* 7-byte header: explicit IP-ID + csum   */
};

void rohc_compressor_stats  (const struct rohc_compressor *c,   struct rohc_stats *out);
void rohc_decompressor_stats(const struct rohc_decompressor *d, struct rohc_stats *out);

#ifdef __cplusplus
}
#endif

#endif /* GNB_PDCP_ROHC_H */
