/* Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * ROHC capability gate. Local TS 38.323 v19.1.0 clause 5.7 defines when
 * upper-layer ROHC configuration applies, but delegates the actual codec to
 * external RFCs. No verified external codec is linked in this greenfield
 * build, so every operation fails closed instead of approximating packets.
 */
#include "pdcp/pdcp_rohc.h"

#include <errno.h>
#include <stddef.h>
#include <string.h>

struct rohc_compressor *rohc_compressor_new(uint8_t max_cid) {
    (void)max_cid; errno = ENOTSUP; return NULL;
}
struct rohc_decompressor *rohc_decompressor_new(uint8_t max_cid) {
    (void)max_cid; errno = ENOTSUP; return NULL;
}
void rohc_compressor_destroy(struct rohc_compressor *c) { (void)c; }
void rohc_decompressor_destroy(struct rohc_decompressor *d) { (void)d; }
int rohc_compressor_enable_profile(struct rohc_compressor *c, uint16_t profile) {
    (void)c; (void)profile; return -ENOTSUP;
}
int rohc_decompressor_enable_profile(struct rohc_decompressor *d, uint16_t profile) {
    (void)d; (void)profile; return -ENOTSUP;
}
int rohc_compress(struct rohc_compressor *c, const uint8_t *in,
                  uint32_t in_len, uint8_t *out, uint32_t out_size,
                  uint32_t *out_len) {
    (void)c; (void)in; (void)in_len; (void)out; (void)out_size;
    if (out_len) *out_len = 0u;
    return -ENOTSUP;
}
int rohc_decompress(struct rohc_decompressor *d, const uint8_t *in,
                    uint32_t in_len, uint8_t *out, uint32_t out_size,
                    uint32_t *out_len) {
    (void)d; (void)in; (void)in_len; (void)out; (void)out_size;
    if (out_len) *out_len = 0u;
    return -ENOTSUP;
}
void rohc_compressor_stats(const struct rohc_compressor *c,
                           struct rohc_stats *out) {
    (void)c; if (out) memset(out, 0, sizeof(*out));
}
void rohc_decompressor_stats(const struct rohc_decompressor *d,
                             struct rohc_stats *out) {
    (void)d; if (out) memset(out, 0, sizeof(*out));
}
