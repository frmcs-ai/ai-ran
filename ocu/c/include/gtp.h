/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gtp_codec.h — GTP-U header encode/decode.
 *
 * Spec: TS 29.281 v19.2.0 (copied under /standards/gtpu/).
 *   §4.5   Transmission order and bit definitions.
 *   §5.1   Figure 5.1-1 "Outline of the GTP-U Header":
 *
 *     Octets                  Bits
 *                    8  7  6  5  4  3  2  1
 *       1       |  Version | PT |spare| E | S | PN |
 *       2       |  Message Type                     |
 *       3-4     |  Length                           |
 *       5-8     |  Tunnel Endpoint Identifier       |
 *       9-10    |  Sequence Number      (opt)       |
 *       11      |  N-PDU Number          (opt)      |
 *       12      |  Next Extension Header Type (opt) |
 *
 *   Mandatory header length is 8 octets. Octets 9-12 are present
 *   iff any of {S, PN, E} are set (NOTE 4 of §5.1).
 *
 *   Length field: octets of payload after the first 8 mandatory
 *   octets (includes the optional 9-12 and any extension headers).
 *
 *   Version = 1 (GTPv1), PT = 1 (GTP — not GTP'), spare = 0.
 *
 * Scope of this codec: the header itself plus enough of the extension
 * chain to step over it (§5.2.1). Extension header CONTENT is not
 * parsed here — the PDU Session Container lives in gtp/pdu_session.c
 * and the callers walk the chain with find_ext in gtp_socket.c.
 *
 * The three optional-field flags are independent of one another even
 * though the four octets they gate travel together, so each field is
 * written and read only when its own flag claims it, and sent as zero
 * otherwise (§5.1).
 */
#ifndef GNB_GTP_CODEC_H
#define GNB_GTP_CODEC_H

#include <stdint.h>

/* Message types applicable to the user plane, decimal 1, 2, 26, 254
 * and 255 of Table 6.1-1 -- TS 29.281 6.1: "The table below includes
 * those applicable to GTP user plane. The three columns to the right
 * define which of the three protocols sharing the common header of
 * GTPv1 (GTP-C, GTP-U or GTP') might implement the specific message
 * type." Wire codepoints, not choices. */
#define GTP_MSG_ECHO_REQUEST  0x01u
#define GTP_MSG_ECHO_RESPONSE 0x02u
#define GTP_MSG_ERROR_IND     0x1Au
#define GTP_MSG_END_MARKER    0xFEu
#define GTP_MSG_G_PDU         0xFFu

/* TS 29.281 5.1: "Version field: This field is used to determine the
 * version of the GTP-U protocol. The version number shall be set to
 * '1'." and "Protocol Type (PT): This bit is used as a protocol
 * discriminator between GTP (when PT is '1') and GTP' (when PT is
 * '0')". Both are fixed by the clause. */
#define GTP_VERSION_1         1u
#define GTP_PT_GTP            1u

/* TS 29.281 4.4.2.3: "The UDP Destination Port number shall be 2152.
 * It is the registered port number for GTP-U." */
#define GTP_U_UDP_PORT        2152u

/* TS 29.281 5.1: "The GTP-U header is a variable length header whose
 * minimum length is 8 bytes." The optional block is a fixed 4 octets
 * on top of that -- NOTE 4 of Figure 5.1-1: "This field shall be
 * present if and only if any one or more of the S, PN and E flags are
 * set", which applies to all three of Sequence Number, N-PDU Number
 * and Next Extension Header Type together. */
#define GTP_HEADER_MIN_LEN    8u
#define GTP_HEADER_EXT_LEN    12u

struct gtp_u_hdr {
    uint8_t  message_type;
    uint32_t teid;
    uint8_t  flag_e;         /* 0 or 1 */
    uint8_t  flag_s;         /* 0 or 1 */
    uint8_t  flag_pn;        /* 0 or 1 */
    uint16_t seq_num;        /* valid if flag_s */
    uint8_t  n_pdu_number;   /* valid if flag_pn */
    uint8_t  next_ext_type;  /* valid if flag_e */
};

/* Encode a GTP-U header followed by `payload` bytes into `out`.
 * Returns 0 on success and sets *out_len to the total byte count. */
int gtp_encode(const struct gtp_u_hdr *hdr,
               const uint8_t *payload, uint32_t payload_len,
               uint8_t *out, uint32_t out_size, uint32_t *out_len);

/* Encode a G-PDU (message_type = 0xFF, default flags). Convenience
 * wrapper over gtp_encode. */
int gtp_encode_gpdu(uint32_t teid,
                    const uint8_t *t_pdu, uint32_t t_pdu_len,
                    uint8_t *out, uint32_t out_size, uint32_t *out_len);

/* Decode a GTP-U PDU. On success fills *hdr, sets *payload_out to
 * point into the input buffer just past the header + any extensions,
 * and *payload_len to the remaining byte count. */
int gtp_decode(const uint8_t *pdu, uint32_t pdu_len,
               struct gtp_u_hdr *hdr,
               const uint8_t **payload_out, uint32_t *payload_len);

#endif /* GNB_GTP_CODEC_H */
