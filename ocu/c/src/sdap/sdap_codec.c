/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * sdap_codec.c — TS 37.324 v19.0.0 §6.2 byte-exact codec.
 *
 * TS 37.324 6.3.1: "the left most bit is the first and most
 * significant bit and the right most bit is the last and least
 * significant bit", so the leading field of a header sits in the top
 * bits of the octet.
 *
 * CAVEAT on re-verification: the field WIDTHS used below are each read
 * off their own clause in §6.3 and quoted in sdap.h. The field ORDER
 * comes from the figures of §6.2.2 and §6.2.3, and those figures are
 * drawings — the text extraction of the PDF held locally renders them
 * as nothing but their captions, so the order below could not be
 * re-checked against the corpus and has been left as it stands.
 */
#include "sdap.h"

#include <errno.h>
#include <string.h>

/* §6.2.2.1 — SDAP Data PDU without SDAP header. */
int sdap_no_header_encode(const uint8_t *data, uint32_t data_len,
                          uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (data_len > cap) return -ENOSPC;
    if (data_len) memcpy(out, data, data_len);
    *out_len = data_len;
    return 0;
}

/* §6.2.2.2 — DL Data PDU with SDAP header:
 *   Oct 1: RDI(1) | RQI(1) | QFI(6). */
int sdap_dl_encode(uint8_t qfi, int rdi, int rqi,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (qfi > SDAP_QFI_MAX) return -ERANGE;
    if ((uint64_t)data_len + SDAP_HEADER_LEN > cap) return -ENOSPC;
    out[0] = (uint8_t)(((rdi ? 1u : 0u) << 7) |
                       ((rqi ? 1u : 0u) << 6) |
                       (qfi & SDAP_QFI_MAX));
    if (data_len && data) memcpy(out + SDAP_HEADER_LEN, data, data_len);
    *out_len = data_len + SDAP_HEADER_LEN;
    return 0;
}

int sdap_dl_decode(const uint8_t *pdu, uint32_t len,
                   int *rdi, int *rqi, uint8_t *qfi,
                   const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !rdi || !rqi || !qfi || !data_out || !data_len) return -EINVAL;
    if (len < SDAP_HEADER_LEN) return -EBADMSG;
    *rdi = (pdu[0] >> 7) & 0x1u;
    *rqi = (pdu[0] >> 6) & 0x1u;
    *qfi = pdu[0] & SDAP_QFI_MAX;
    *data_out = pdu + SDAP_HEADER_LEN;
    *data_len = len - SDAP_HEADER_LEN;
    return 0;
}

/* §6.2.2.3 — UL Data PDU with SDAP header:
 *   Oct 1: D/C(1)=1 | R(1) | QFI(6). */
int sdap_ul_encode(uint8_t qfi,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (qfi > SDAP_QFI_MAX) return -ERANGE;
    if ((uint64_t)data_len + SDAP_HEADER_LEN > cap) return -ENOSPC;
    out[0] = (uint8_t)((1u << 7) | (qfi & SDAP_QFI_MAX));
    if (data_len && data) memcpy(out + SDAP_HEADER_LEN, data, data_len);
    *out_len = data_len + SDAP_HEADER_LEN;
    return 0;
}

int sdap_ul_decode_data(const uint8_t *pdu, uint32_t len,
                        uint8_t *qfi,
                        const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !qfi || !data_out || !data_len) return -EINVAL;
    if (len < SDAP_HEADER_LEN) return -EBADMSG;
    if ((pdu[0] & 0x80u) == 0) return -EBADMSG; /* D/C must be 1 */
    *qfi = pdu[0] & SDAP_QFI_MAX;
    *data_out = pdu + SDAP_HEADER_LEN;
    *data_len = len - SDAP_HEADER_LEN;
    return 0;
}

/* §6.2.2.4 — SL Data PDU unicast with SDAP header:
 *   Oct 1: D/C(1)=1 | R(1) | PQFI(6). */
int sdap_sl_encode(uint8_t pqfi,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (pqfi > SDAP_QFI_MAX) return -ERANGE;
    if ((uint64_t)data_len + SDAP_HEADER_LEN > cap) return -ENOSPC;
    out[0] = (uint8_t)((1u << 7) | (pqfi & SDAP_QFI_MAX));
    if (data_len && data) memcpy(out + SDAP_HEADER_LEN, data, data_len);
    *out_len = data_len + SDAP_HEADER_LEN;
    return 0;
}

int sdap_sl_decode_data(const uint8_t *pdu, uint32_t len,
                        uint8_t *pqfi,
                        const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !pqfi || !data_out || !data_len) return -EINVAL;
    if (len < SDAP_HEADER_LEN) return -EBADMSG;
    if ((pdu[0] & 0x80u) == 0) return -EBADMSG;
    *pqfi = pdu[0] & SDAP_QFI_MAX;
    *data_out = pdu + SDAP_HEADER_LEN;
    *data_len = len - SDAP_HEADER_LEN;
    return 0;
}

/* §6.2.3 — End-Marker Control PDU: D/C(1)=0 | R(1) | QFI/PQFI(6).
 *
 * TS 37.324 6.1.2: "End-Marker control PDU is used by the SDAP entity
 * at UE to indicate that it stops the mapping of the SDAP SDU of the
 * QoS flow indicated by the QFI/PQFI to the DRB/SL-DRB on which the
 * End-Marker control PDU is transmitted." It carries no data field,
 * hence the single octet. */
int sdap_endmarker_encode(uint8_t qfi_or_pqfi,
                          uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len) return -EINVAL;
    if (qfi_or_pqfi > SDAP_QFI_MAX) return -ERANGE;
    if (cap < SDAP_HEADER_LEN) return -ENOSPC;
    /* D/C = 0 → top bit clear. R = 0. */
    out[0] = (uint8_t)(qfi_or_pqfi & SDAP_QFI_MAX);
    *out_len = SDAP_HEADER_LEN;
    return 0;
}

/* §6.2.2.3 / §6.2.2.4 / §6.2.3 combined — routes by D/C. */
int sdap_ul_decode(const uint8_t *pdu, uint32_t pdu_len,
                   int *dc, uint8_t *qfi,
                   const uint8_t **data_out, uint32_t *data_len)
{
    if (!pdu || !dc || !qfi || !data_out || !data_len) return -EINVAL;
    if (pdu_len < SDAP_HEADER_LEN) return -EBADMSG;
    *dc  = (pdu[0] >> 7) & 0x1u;
    *qfi = pdu[0] & SDAP_QFI_MAX;
    if (*dc == 1) {
        *data_out = pdu + SDAP_HEADER_LEN;
        *data_len = pdu_len - SDAP_HEADER_LEN;
    } else {
        /* End-Marker control PDU: single octet. */
        if (pdu_len != SDAP_HEADER_LEN) return -EBADMSG;
        *data_out = NULL;
        *data_len = 0;
    }
    return 0;
}
