/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdu_session.c — PDU Session Container codec (TS 38.415 v19.1.0).
 *
 * On-wire layout for the 4-byte extension-header block. Bits of an
 * octet are numbered 7 (most significant) down to 0, as the figures of
 * TS 38.415 §5.5.2 do:
 *
 *   Byte 0: Extension Header Length in 4-octet units (1 here)
 *   Byte 1: PDU Type(7-4) | QMP(3) | SNP(2) | MSNP(1) | Spare(0)  [DL]
 *           PDU Type(7-4) | QMP(3) | DL Delay Ind.(2)
 *                         | UL Delay Ind.(1) | SNP(0)             [UL]
 *   Byte 2: PPP(7) | RQI(6) | QoS Flow Identifier(5-0)            [DL]
 *           N3/N9 Delay Ind.(7) | New IE Flag(6)
 *                         | QoS Flow Identifier(5-0)              [UL]
 *   Byte 3: Next Extension Header Type (0 in our usage)
 */
#include "gtp/pdu_session.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_GTP
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

/* §5.5.2.1 DL PDU Session Information (PDU Type 0) / §5.5.2.2 UL PDU
 * Session Information (PDU Type 1). QFI is the QoS Flow Identifier and
 * RQI signals Reflective QoS on the DL frame.
 *
 * TS 23.501 5.7.1.1: "The 5G QoS model is based on QoS Flows. The 5G
 * QoS model supports both QoS Flows that require guaranteed flow bit
 * rate (GBR QoS Flows) and QoS Flows that do not require guaranteed
 * flow bit rate (Non-GBR QoS Flows). The 5G QoS model also supports
 * Reflective QoS" -- which is what the RQI bit carries. */
int pdu_session_encode_ext(const struct pdu_session_info *info, uint8_t out[4]) {
    if (!info || !out) return -EINVAL;
    if (info->pdu_type != PDU_SESS_PDU_TYPE_DL &&
        info->pdu_type != PDU_SESS_PDU_TYPE_UL) return -EINVAL;
    /* QMP, SNP and PPP each announce a field that would follow the two
     * mandatory octets, and this codec emits none of them. Setting one
     * would put a container on the wire whose flags promise octets it
     * does not contain, so refuse instead. TS 38.415 5.5.3.8: "This
     * parameter also indicates the presence of the DL Sending Time
     * Stamp in the DL PDU Session Information frame and the presence
     * of the DL Sending Time Stamp Repeated, the DL Receiving Time
     * Stamp, the UL Sending Time Stamp in the UL PDU Session
     * Information frame." */
    if (info->qmp || info->snp || info->ppp) return -ENOTSUP;
    out[0] = 0x01u;                            /* length in 4-octet units = 1 */
    uint8_t b1 = (uint8_t)((info->pdu_type & 0x0Fu) << 4);
    out[2] = (uint8_t)(
        (info->pdu_type == PDU_SESS_PDU_TYPE_DL && info->rqi ? 0x40u : 0u) |
        (info->qfi & 0x3Fu));
    out[1] = b1;
    out[3] = 0x00u;                            /* next extension header type */
    return 0;
}

/* Decode the container content: the frame proper, `len` octets from
 * the PDU Type nibble. The two mandatory octets are all this reads, so
 * a longer container (one carrying time stamps or sequence numbers)
 * still yields its PDU Type, QFI and RQI instead of being rejected.
 *
 * TS 38.415 5.5.3.3: "When present this parameter indicates the QoS
 * Flow Identifier of the QoS flow to which the transferred packet
 * belongs", "Field length: 6 bits". */
int pdu_session_decode_content(const uint8_t *content, uint32_t len,
                               struct pdu_session_info *info) {
    if (!content || !info) return -EINVAL;
    if (len < 2u) return -EBADMSG;
    memset(info, 0, sizeof(*info));
    info->pdu_type = (content[0] >> 4) & 0x0Fu;
    info->qmp      = (content[0] >> 3) & 0x01u;
    if (info->pdu_type == PDU_SESS_PDU_TYPE_DL) {
        info->snp = (content[0] >> 2) & 0x01u;
        info->ppp = (content[1] >> 7) & 0x01u;
        /* TS 38.415 5.5.3.4: "This parameter indicates activation of
         * the reflective QoS towards the UE for the transferred
         * packet as described in clause 5.4.1.1. It is used only in
         * the downlink direction." */
        info->rqi = (content[1] >> 6) & 0x01u;
        info->qfi = content[1] & 0x3Fu;
    } else if (info->pdu_type == PDU_SESS_PDU_TYPE_UL) {
        /* Bit 0 of octet 1 is SNP on the UL frame, not bit 2. */
        info->snp = content[0] & 0x01u;
        info->qfi = content[1] & 0x3Fu;
    } else {
        return -EBADMSG;
    }
    return 0;
}

int pdu_session_decode_ext(const uint8_t in[4], struct pdu_session_info *info) {
    if (!in || !info) return -EINVAL;
    if (in[0] != 0x01u) return -EBADMSG;
    return pdu_session_decode_content(in + 1, 2u, info);
}

uint32_t pdu_session_encode(const struct pdu_session_info *info,
                            uint8_t *out, uint32_t out_size) {
    if (!info || !out || out_size < 4u) return 0;
    if (pdu_session_encode_ext(info, out) != 0) return 0;
    return 4u;
}
