/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gtp_codec.c — GTP-U header codec, TS 29.281 v19.2.0 §5.1.
 *
 * Every bit position is taken directly from Figure 5.1-1. No
 * heuristics.
 */
#include "gtp.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_GTP
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

int gtp_encode(const struct gtp_u_hdr *hdr,
               const uint8_t *payload, uint32_t payload_len,
               uint8_t *out, uint32_t out_size, uint32_t *out_len)
{
    if (!hdr || !out || !out_len) return -EINVAL;

    /* The S flag and the TEID are not the caller's to choose on the
     * message types where TS 29.281 5.1 fixes them, so they are derived
     * from the message type rather than restated at every call site.
     *
     * TS 29.281 5.1: "For the Echo Request, Echo Response, Error
     * Indication and Supported Extension Headers Notification messages,
     * the S flag shall be set to '1'." and "In an End marker and Tunnel
     * Status messages the S flag shall be set to '0'."
     *
     * TS 29.281 5.1 on the TEID: "The Echo Request/Response and
     * Supported Extension Headers notification messages, where the
     * Tunnel Endpoint Identifier shall be set to all zeroes." and "The
     * Error Indication message where the Tunnel Endpoint Identifier
     * shall be set to all zeros." A G-PDU is left alone: for it the
     * clause says only that "Since the use of Sequence Numbers is
     * optional for G-PDUs, the PGW, SGW, ePDG, eNodeB and TWAN should
     * set the flag to '0'", which is the caller's call. */
    uint8_t flag_s = hdr->flag_s ? 1u : 0u;
    uint32_t teid  = hdr->teid;
    switch (hdr->message_type) {
    case GTP_MSG_ECHO_REQUEST:
    case GTP_MSG_ECHO_RESPONSE:
    case GTP_MSG_ERROR_IND:
        flag_s = 1u;
        teid   = 0u;
        break;
    case GTP_MSG_END_MARKER:
        flag_s = 0u;
        break;
    default:
        break;
    }

    int any_opt = hdr->flag_e | flag_s | hdr->flag_pn;
    uint32_t hdr_len = any_opt ? GTP_HEADER_EXT_LEN : GTP_HEADER_MIN_LEN;
    if ((uint64_t)payload_len + hdr_len > out_size) return -ENOSPC;
    if (payload_len > 0xFFFFu - (hdr_len - GTP_HEADER_MIN_LEN)) return -E2BIG;

    /* Octet 1: Version(3) | PT(1) | spare(1) | E(1) | S(1) | PN(1).
     *
     * TS 29.281 §4.5 "Transmission Order and Bit Definitions" says only
     * "As specified in 3GPP TS 29.060 [6], clause 5." -- and that clause
     * is where the rule lives: the most significant bit of an octet in a
     * GTP message is bit 8. Cited through 4.5 because a bare clause "5"
     * cannot be resolved in the extracted text: a single digit at the
     * start of a line matches a numeric table row as readily as a
     * heading, so the audit would be checking against the wrong text. */
    out[0] = (uint8_t)((GTP_VERSION_1 & 0x7u) << 5) |
             (uint8_t)((GTP_PT_GTP    & 0x1u) << 4) |
             (uint8_t)((hdr->flag_e   & 0x1u) << 2) |
             (uint8_t)((flag_s        & 0x1u) << 1) |
             (uint8_t)( hdr->flag_pn  & 0x1u);

    /* Octet 2: Message Type. */
    out[1] = hdr->message_type;

    /* Octets 3-4: Length — payload octets following the first 8.
     * When the optional 9-12 octets are present they are counted. */
    uint32_t length = payload_len + (any_opt ? 4u : 0u);
    out[2] = (uint8_t)(length >> 8);
    out[3] = (uint8_t)(length & 0xFFu);

    /* Octets 5-8: TEID (big-endian). */
    out[4] = (uint8_t)(teid >> 24);
    out[5] = (uint8_t)(teid >> 16);
    out[6] = (uint8_t)(teid >> 8);
    out[7] = (uint8_t)(teid & 0xFFu);

    if (any_opt) {
        /* Octets 9-12 travel together once any of S/PN/E is set, but
         * the ones their own flag does not claim carry no value and
         * must go out as zero -- TS 29.281 5.1: "If and only if one or
         * more of these three flags are set, the fields Sequence
         * Number, N-PDU and Extension Header shall be present. The
         * sender shall set all the bits of the unused fields to zero.
         * The receiver shall not evaluate the unused fields." */
        uint16_t seq = flag_s ? hdr->seq_num : 0u;
        out[8] = (uint8_t)(seq >> 8);
        out[9] = (uint8_t)(seq & 0xFFu);
        /* Octet 11: N-PDU Number. */
        out[10] = hdr->flag_pn ? hdr->n_pdu_number : 0u;
        /* Octet 12: Next Extension Header Type. */
        out[11] = hdr->flag_e ? hdr->next_ext_type : 0u;
    }

    if (payload_len && payload) {
        memcpy(out + hdr_len, payload, payload_len);
    }
    *out_len = hdr_len + payload_len;
    return 0;
}

int gtp_encode_gpdu(uint32_t teid,
                    const uint8_t *t_pdu, uint32_t t_pdu_len,
                    uint8_t *out, uint32_t out_size, uint32_t *out_len)
{
    struct gtp_u_hdr h = {
        .message_type = GTP_MSG_G_PDU,
        .teid         = teid,
    };
    return gtp_encode(&h, t_pdu, t_pdu_len, out, out_size, out_len);
}

int gtp_decode(const uint8_t *pdu, uint32_t pdu_len,
               struct gtp_u_hdr *hdr,
               const uint8_t **payload_out, uint32_t *payload_len)
{
    if (!pdu || !hdr || !payload_out || !payload_len) return -EINVAL;
    if (pdu_len < GTP_HEADER_MIN_LEN) return -EBADMSG;

    uint8_t b0 = pdu[0];
    uint8_t version = (b0 >> 5) & 0x7u;
    uint8_t pt      = (b0 >> 4) & 0x1u;
    /* Bit 4 (value 0x08) is spare per NOTE 0; §5.1 says receiver
     * "shall not evaluate this bit", so we simply ignore it. */
    hdr->flag_e     = (b0 >> 2) & 0x1u;
    hdr->flag_s     = (b0 >> 1) & 0x1u;
    hdr->flag_pn    = b0        & 0x1u;
    if (version != GTP_VERSION_1) return -EBADMSG;
    if (pt != GTP_PT_GTP)         return -EBADMSG;

    hdr->message_type = pdu[1];
    uint16_t length = ((uint16_t)pdu[2] << 8) | pdu[3];
    hdr->teid       = ((uint32_t)pdu[4] << 24) |
                      ((uint32_t)pdu[5] << 16) |
                      ((uint32_t)pdu[6] << 8)  |
                      ((uint32_t)pdu[7]);

    uint32_t hdr_len = GTP_HEADER_MIN_LEN;
    int any_opt = hdr->flag_e | hdr->flag_s | hdr->flag_pn;
    if (any_opt) {
        if (pdu_len < GTP_HEADER_EXT_LEN) return -EBADMSG;
        /* Each of the three optional fields is read only when its own
         * flag claims it. TS 29.281 5.1 on the E flag: "This flag
         * indicates the presence of a meaningful value of the Next
         * Extension Header field. When it is set to '0', the Next
         * Extension Header field either is not present or, if present,
         * shall not be interpreted." Reading octet 12 regardless would
         * send the walk below off down a chain the sender never wrote.
         * The S and PN flags carry the same rule for octets 9-10 and
         * 11. */
        hdr->seq_num       = hdr->flag_s
                             ? (uint16_t)(((uint16_t)pdu[8] << 8) | pdu[9]) : 0u;
        hdr->n_pdu_number  = hdr->flag_pn ? pdu[10] : 0u;
        hdr->next_ext_type = hdr->flag_e  ? pdu[11] : 0u;
        hdr_len            = GTP_HEADER_EXT_LEN;

        /* Walk extension header chain per §5.2.1. Each extension is
         * (length_in_4_octet_units | content | next_ext_type). */
        uint8_t next = hdr->next_ext_type;
        while (next != 0) {
            if (pdu_len < hdr_len + 1u) return -EBADMSG;
            uint8_t ext_len_units = pdu[hdr_len];
            if (ext_len_units == 0) return -EBADMSG;
            uint32_t ext_bytes = (uint32_t)ext_len_units * 4u;
            if (pdu_len < hdr_len + ext_bytes) return -EBADMSG;
            next = pdu[hdr_len + ext_bytes - 1u];
            hdr_len += ext_bytes;
        }
    }

    /* §5.1: Length counts octets of payload after the first 8
     * mandatory bytes — including optional 9-12 and any extension
     * headers. Validate. */
    if (pdu_len != GTP_HEADER_MIN_LEN + length) return -EBADMSG;

    *payload_out = pdu + hdr_len;
    *payload_len = pdu_len - hdr_len;
    return 0;
}
