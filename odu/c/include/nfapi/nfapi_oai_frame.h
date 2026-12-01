/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_oai_frame.h — OAI/open-nFAPI P7 wire framing for the oai-pnf
 * peer profile (docs/oai-pnf-profile-design.md §3; Go mirror:
 * codecs/gen/nfapi/oaiwire).
 *
 * OAI P7 header (18 B, big-endian):
 *   phy_id u16 | msg_id u16 | length u32 (INCLUDES header) |
 *   m_segment_sequence u16 | checksum u32 | timestamp u32
 *
 * Our internal form is the 8-byte header of nfapi_p7.h (length also
 * total-including-header). wrap/unwrap convert between the two.
 *
 * Checksum = zlib CRC-32 over bytes [0,10) + four zero bytes (in
 * place of the checksum field) + bytes [18,len); the timestamp is NOT
 * covered; the result gets an extra bitwise NOT (open-nFAPI
 * nfapi_nr_p7.c). OAI validates on receive by default and silently
 * drops mismatches — golden-frame verified in the Go mirror's tests.
 */
#ifndef GNB_NFAPI_OAI_FRAME_H
#define GNB_NFAPI_OAI_FRAME_H

#include <stdint.h>

#define NFAPI_OAI_P7_HDR_LEN 18u

/* OAI-only P7 message ids the profile must know about. */
#define NFAPI_OAI_MSG_TIMING_INFO 0x0182u

/* CRC-32 (IEEE 802.3, reflected, zlib-compatible incremental). */
uint32_t nfapi_oai_crc32(uint32_t crc, const uint8_t *buf, uint32_t len);

/* Checksum of a fully-assembled 18-byte-header frame (the current
 * value of the checksum field is ignored). */
uint32_t nfapi_oai_checksum(const uint8_t *frame, uint32_t len);

/* Wrap an internal 8-byte-header frame into the OAI 18-byte-header
 * form, computing the checksum (timestamp is stamped 0). Returns 0
 * and sets *out_len, or -1 on short input / capacity. */
int nfapi_oai_wrap(const uint8_t *in, uint32_t in_len, uint8_t seq,
                   uint8_t *out, uint32_t cap, uint32_t *out_len);

/* Verify + unwrap an OAI frame back to the internal 8-byte-header
 * form. Sets *msg_id (wire id) even when the body is dropped.
 * Returns 0 on success; -1 on malformed; -2 on checksum mismatch;
 * -3 on segmented message (unsupported — count and drop). */
int nfapi_oai_unwrap(const uint8_t *in, uint32_t in_len,
                     uint8_t *out, uint32_t cap, uint32_t *out_len,
                     uint16_t *msg_id);

#endif /* GNB_NFAPI_OAI_FRAME_H */
