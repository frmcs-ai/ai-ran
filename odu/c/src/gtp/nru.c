/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nru.c — NR User Plane Protocol codec (TS 38.425 v19.x).
 *
 * Full DL User Data (Type 0) and DL Data Delivery Status (Type 1)
 * frames including every conditional field and the variable-length
 * report IEs (DL discard NR PDCP PDU SN blocks; lost NR-U Sequence
 * Number ranges), in the byte order of §5.5.2.
 *
 * The figures of §5.5.2 number the bits of an octet 7 (most
 * significant, leftmost) down to 0, so a flag drawn in the column
 * headed "3" is mask 0x08.
 *
 *   DL USER DATA (Type 0), §5.5.2.1:
 *     Oct 1:  PDU Type(7-4, =0) | Spare(3) | DL Discard Blocks(2) | DL Flush(1) | Report polling(0)
 *     Oct 2:  New IE Flag(7) | BSSI(6) | TTNBI(5) | Request OutofSeq Report(4)
 *             | Report Delivered(3) | User data existence flag(2)
 *             | Assistance Info. Report Polling Flag(1) | Retransmission flag(0)
 *     Oct 3-5: NR-U Sequence Number (24-bit BE)
 *     [ if DL Flush:          DL discard NR PDCP PDU SN (3B, 18-bit) ]
 *     [ if DL Discard Blocks: DL discard Number of blocks(1) then
 *       N × { DL discard NR PDCP PDU SN start(3B) | Discarded Block size(1B) } ]
 *     [ if Report Delivered:  DL report NR PDCP PDU SN (3B, 24-bit) ]
 *     Padding to (n*4 - 2) octets.
 *
 *   DL DATA DELIVERY STATUS (Type 1), §5.5.2.2:
 *     Oct 1:  PDU Type(7-4, =1) | Highest Transmitted NR PDCP SN Ind(3)
 *             | Highest Delivered NR PDCP SN Ind(2) | Final Frame Ind.(1)
 *             | Lost Packet Report(0)
 *     Oct 2:  Spare(7) | Feedback Delay Ind.(6) | NR-U SN Ind.(5)
 *             | Delivered NR PDCP SN Range Ind(4) | Data rate Ind.(3)
 *             | Retransmitted NR PDCP SN Ind(2)
 *             | Delivered Retransmitted NR PDCP SN Ind(1) | Cause Report(0)
 *     Oct 3-6: Desired buffer size for the DRB (32-bit BE)          [mandatory]
 *     [ if Data Rate Ind:            Desired Data Rate (32-bit BE) ]
 *     [ if Lost Packet Report:       Number of lost NR-U SN ranges(1B) then
 *                                    N × { start(3B) | end(3B) } ]
 *     [ if Highest Delivered SN Ind: Highest Delivered NR PDCP SN (3B) ]
 *     [ if Highest Transmitted SN Ind: Highest Transmitted NR PDCP SN (3B) ]
 *     [ if Cause Report:             Cause Value (1B) ]
 *     [ if Highest Delivered Retransmitted SN Ind: SN (3B) ]
 *     [ if Highest Retransmitted SN Ind: SN (3B) ]
 *     Padding to (n*4 - 2) octets.
 */
#include "gtp/nru.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_GTP
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

/* Append an 18-bit NR PDCP SN as 3 big-endian octets (top 6 bits zero). */
static void put_sn18(uint8_t *p, uint32_t sn) {
    sn &= 0x3FFFFu;
    p[0] = (uint8_t)((sn >> 16) & 0x03u);
    p[1] = (uint8_t)((sn >> 8) & 0xFFu);
    p[2] = (uint8_t)(sn & 0xFFu);
}
static uint32_t get_sn18(const uint8_t *p) {
    return ((uint32_t)(p[0] & 0x03u) << 16) | ((uint32_t)p[1] << 8) | p[2];
}

/* NR-U Sequence Numbers in the lost-range report are 24-bit (§5.5.3). */
static void put_sn24(uint8_t *p, uint32_t sn) {
    sn &= 0xFFFFFFu;
    p[0] = (uint8_t)((sn >> 16) & 0xFFu);
    p[1] = (uint8_t)((sn >> 8) & 0xFFu);
    p[2] = (uint8_t)(sn & 0xFFu);
}
static uint32_t get_sn24(const uint8_t *p) {
    return ((uint32_t)p[0] << 16) | ((uint32_t)p[1] << 8) | p[2];
}

static void put_u32(uint8_t *p, uint32_t v) {
    p[0] = (uint8_t)((v >> 24) & 0xFFu);
    p[1] = (uint8_t)((v >> 16) & 0xFFu);
    p[2] = (uint8_t)((v >> 8) & 0xFFu);
    p[3] = (uint8_t)(v & 0xFFu);
}
static uint32_t get_u32(const uint8_t *p) {
    return ((uint32_t)p[0] << 24) | ((uint32_t)p[1] << 16) |
           ((uint32_t)p[2] << 8) | p[3];
}

/* Octets of padding that take a frame of `len` octets to the next
 * length the specification allows.
 *
 * TS 38.425 5.5.3.24: "The padding is included at the end of the frame
 * to ensure that the NR user plane protocol PDU length (including
 * padding and the Future Extension) is (n*4 - 2) octets, where n is a
 * positive integer." So the length must be congruent to 2 modulo 4:
 * a 5-octet DL USER DATA frame is short by one, a 12-octet DDDS by
 * two. The padding octets themselves carry no value. */
static uint32_t nru_pad_len(uint32_t len) {
    return (6u - (len % 4u)) % 4u;
}

static void nru_pad(uint8_t *out, uint32_t *o) {
    uint32_t pad = nru_pad_len(*o);
    for (uint32_t i = 0; i < pad; i++) out[(*o)++] = 0u;
}

int nru_encode_dl_user_data(const struct nru_dl_user_data *in,
                            uint8_t *out, uint32_t out_size,
                            uint32_t *out_len) {
    if (!in || !out || !out_len) return -EINVAL;
    if (in->pdu_type != NRU_PDU_TYPE_DL_USER_DATA) return -EINVAL;
    /* A flag that announces a block list must be followed by a legal
     * one, and neither count starts at zero.
     *
     * TS 38.425 5.5.3.11: "This parameter indicates the number of NR
     * PDCP PDU blocks to be discarded", "Value range: {1..244}".
     * TS 38.425 5.5.3.12: "This parameter indicates the number of NR
     * PDCP PDUs counted from the starting SN to be discarded", "Value
     * range: {1..255}".
     *
     * So zero is not a way of saying "none" -- clearing DL Discard
     * Blocks is. NRU_MAX_DISCARD_BLOCKS is the specification's complete
     * 244-block domain, not a smaller local truncation. */
    if (in->dl_discard_blocks) {
        if (in->num_discard_blocks == 0u ||
            in->num_discard_blocks > NRU_MAX_DISCARD_BLOCKS) return -EINVAL;
        for (uint8_t i = 0; i < in->num_discard_blocks; i++) {
            if (in->discard_blocks[i].block_size == 0u) return -EINVAL;
        }
    }

    uint32_t need = 5u;
    /* Each flag of octets 1-2 announces a field; emit every field the
     * flags claim, or the receiver reads the next IE at the wrong
     * offset. TS 38.425 5.5.3.7: "This parameter indicates the presence
     * of DL discard NR PDCP PDU SN." */
    if (in->dl_flush)          need += 3u;
    if (in->dl_discard_blocks) need += 1u + (uint32_t)in->num_discard_blocks * 4u;
    /* TS 38.425 5.5.3.41: "This parameter indicates the presence of DL
     * report NR PDCP PDU SN." */
    if (in->report_delivered)  need += 3u;
    need += nru_pad_len(need);
    if (out_size < need) return -ENOSPC;

    uint8_t b1 = (uint8_t)((in->pdu_type & 0x0Fu) << 4);
    if (in->dl_discard_blocks) b1 |= 0x04u;
    if (in->dl_flush)          b1 |= 0x02u;
    if (in->report_polling)    b1 |= 0x01u;
    /* Octet 2, bits 4..0. Bits 7..5 (New IE Flag, BSSI, TTNBI) stay 0:
     * this codec emits none of the fields they gate. */
    uint8_t b2 =
        (in->request_oos_report         ? 0x10u : 0u) |
        (in->report_delivered           ? 0x08u : 0u) |
        (in->user_data_existence        ? 0x04u : 0u) |
        (in->assistance_info_indication ? 0x02u : 0u) |
        (in->retransmission_flag        ? 0x01u : 0u);

    out[0] = b1;
    out[1] = b2;
    /* TS 38.425 5.5.3.4: "This parameter indicates the NR-U sequence
     * number as assigned by the node hosting the NR PDCP entity" over
     * three octets — 24 bits, not the 18 of a PDCP SN. */
    put_sn24(&out[2], in->nr_pdcp_sn);
    uint32_t o = 5u;

    if (in->dl_flush) {
        put_sn18(&out[o], in->dl_discard_pdcp_sn);
        o += 3u;
    }
    if (in->dl_discard_blocks) {
        out[o++] = in->num_discard_blocks;
        for (uint8_t i = 0; i < in->num_discard_blocks; i++) {
            put_sn18(&out[o], in->discard_blocks[i].start_pdcp_sn);
            out[o + 3] = in->discard_blocks[i].block_size;
            o += 4u;
        }
    }
    if (in->report_delivered) {
        put_sn24(&out[o], in->dl_report_pdcp_sn);
        o += 3u;
    }
    nru_pad(out, &o);
    *out_len = o;
    return 0;
}

int nru_decode_dl_user_data(const uint8_t *buf, uint32_t buf_len,
                            struct nru_dl_user_data *out) {
    if (!buf || !out) return -EINVAL;
    if (buf_len < 5u) return -EBADMSG;
    uint8_t pdu_type = (buf[0] >> 4) & 0x0Fu;
    if (pdu_type != NRU_PDU_TYPE_DL_USER_DATA) return -EBADMSG;

    memset(out, 0, sizeof(*out));
    out->pdu_type          = pdu_type;
    out->dl_discard_blocks = (buf[0] >> 2) & 0x01u;
    out->dl_flush          = (buf[0] >> 1) & 0x01u;
    out->report_polling    =  buf[0]       & 0x01u;
    /* Bits 7..5 of octet 2 are New IE Flag / BSSI / TTNBI. Every field
     * they gate (BSSize, TTNB, the New IE Flags octet and its tail)
     * sits after the ones decoded below in Figure 5.5.2.1-1, so
     * ignoring them cannot move an offset we do read. */
    out->request_oos_report         = (buf[1] >> 4) & 0x01u;
    out->report_delivered           = (buf[1] >> 3) & 0x01u;
    out->user_data_existence        = (buf[1] >> 2) & 0x01u;
    out->assistance_info_indication = (buf[1] >> 1) & 0x01u;
    out->retransmission_flag        =  buf[1]       & 0x01u;
    out->nr_pdcp_sn = get_sn24(&buf[2]);
    uint32_t o = 5u;

    if (out->dl_flush) {
        if (o + 3u > buf_len) return -EBADMSG;
        out->dl_discard_pdcp_sn = get_sn18(&buf[o]);
        o += 3u;
    }
    if (out->dl_discard_blocks) {
        if (o + 1u > buf_len) return -EBADMSG;
        uint8_t n = buf[o++];
        if (n > NRU_MAX_DISCARD_BLOCKS) return -EBADMSG;
        if (o + (uint32_t)n * 4u > buf_len) return -EBADMSG;
        out->num_discard_blocks = n;
        for (uint8_t i = 0; i < n; i++) {
            out->discard_blocks[i].start_pdcp_sn = get_sn18(&buf[o]);
            out->discard_blocks[i].block_size    = buf[o + 3];
            o += 4u;
        }
    }
    if (out->report_delivered) {
        if (o + 3u > buf_len) return -EBADMSG;
        out->dl_report_pdcp_sn = get_sn24(&buf[o]);
        o += 3u;
    }
    /* Anything left is padding (§5.5.3.24); it carries no value. */
    return 0;
}

int nru_encode_dl_delivery_status(const struct nru_dl_delivery_status *in,
                                  uint8_t *out, uint32_t out_size,
                                  uint32_t *out_len) {
    if (!in || !out || !out_len) return -EINVAL;
    if (in->pdu_type != NRU_PDU_TYPE_DL_DELIVERY_STATUS) return -EINVAL;
    /* Same rule on the report side. TS 38.425 5.5.3.15: "This
     * parameter indicates the number of NR-U Sequence Number ranges
     * reported to be lost", "Value range: {1..161}". So a Lost Packet
     * Report flag with a zero count is not a frame the specification
     * defines; clearing the flag is how a sender says there is nothing
     * to report. */
    if (in->lost_packet_report &&
        (in->num_lost_ranges == 0u || in->num_lost_ranges > NRU_MAX_LOST_RANGES))
        return -EINVAL;

    /* Size the frame from the indicated fields. */
    uint32_t need = 6u; /* 2 flag octets + 4-byte desired buffer size */
    if (in->data_rate_ind) need += 4u;
    if (in->lost_packet_report) need += 1u + (uint32_t)in->num_lost_ranges * 6u;
    if (in->highest_delivered_pdcp_sn_ind) need += 3u;
    if (in->highest_transmitted_pdcp_sn_ind) need += 3u;
    if (in->cause_report) need += 1u;
    if (in->highest_delivered_retransmitted_pdcp_sn_ind) need += 3u;
    if (in->highest_retransmitted_pdcp_sn_ind) need += 3u;
    need += nru_pad_len(need);
    if (out_size < need) return -ENOSPC;

    out[0] = (uint8_t)((in->pdu_type & 0x0Fu) << 4) |
        (in->highest_transmitted_pdcp_sn_ind ? 0x08u : 0u) |
        (in->highest_delivered_pdcp_sn_ind   ? 0x04u : 0u) |
        (in->final_frame_ind                 ? 0x02u : 0u) |
        (in->lost_packet_report              ? 0x01u : 0u);
    /* Octet 2 of Figure 5.5.2.2-1. Bit 7 is Spare and must be sent as
     * zero -- TS 38.425 5.5.3.2: "The spare field is set to "0" by the
     * sender and should not be interpreted by the receiver." Bits 6, 5
     * and 4 (Feedback Delay Ind., NR-U SN Ind., Delivered NR PDCP SN
     * Range Ind) gate IEs this codec does not emit, so they stay 0. */
    out[1] =
        (in->data_rate_ind                                 ? 0x08u : 0u) |
        (in->highest_retransmitted_pdcp_sn_ind             ? 0x04u : 0u) |
        (in->highest_delivered_retransmitted_pdcp_sn_ind   ? 0x02u : 0u) |
        (in->cause_report                                  ? 0x01u : 0u);
    put_u32(&out[2], in->desired_buffer_size_for_drb);
    uint32_t o = 6u;

    if (in->data_rate_ind) {
        put_u32(&out[o], in->desired_data_rate);
        o += 4u;
    }
    if (in->lost_packet_report) {
        out[o++] = in->num_lost_ranges;
        for (uint8_t i = 0; i < in->num_lost_ranges; i++) {
            put_sn24(&out[o], in->lost_ranges[i].start_sn);
            put_sn24(&out[o + 3], in->lost_ranges[i].end_sn);
            o += 6u;
        }
    }
    if (in->highest_delivered_pdcp_sn_ind) {
        put_sn18(&out[o], in->highest_delivered_pdcp_sn);
        o += 3u;
    }
    if (in->highest_transmitted_pdcp_sn_ind) {
        put_sn18(&out[o], in->highest_transmitted_pdcp_sn);
        o += 3u;
    }
    if (in->cause_report) {
        out[o++] = in->cause_value;
    }
    if (in->highest_delivered_retransmitted_pdcp_sn_ind) {
        put_sn18(&out[o], in->highest_delivered_retransmitted_pdcp_sn);
        o += 3u;
    }
    if (in->highest_retransmitted_pdcp_sn_ind) {
        put_sn18(&out[o], in->highest_retransmitted_pdcp_sn);
        o += 3u;
    }
    nru_pad(out, &o);
    *out_len = o;
    return 0;
}

int nru_decode_dl_delivery_status(const uint8_t *buf, uint32_t buf_len,
                                  struct nru_dl_delivery_status *out) {
    if (!buf || !out) return -EINVAL;
    if (buf_len < 6u) return -EBADMSG;
    uint8_t pdu_type = (buf[0] >> 4) & 0x0Fu;
    if (pdu_type != NRU_PDU_TYPE_DL_DELIVERY_STATUS) return -EBADMSG;

    memset(out, 0, sizeof(*out));
    out->pdu_type = pdu_type;
    out->highest_transmitted_pdcp_sn_ind = (buf[0] >> 3) & 0x01u;
    out->highest_delivered_pdcp_sn_ind   = (buf[0] >> 2) & 0x01u;
    out->final_frame_ind                 = (buf[0] >> 1) & 0x01u;
    out->lost_packet_report              =  buf[0]       & 0x01u;
    /* Bit 7 is Spare and bits 6..4 gate IEs that sit after everything
     * decoded below in Figure 5.5.2.2-1, so they are ignored here. */
    out->data_rate_ind                                 = (buf[1] >> 3) & 0x01u;
    out->highest_retransmitted_pdcp_sn_ind             = (buf[1] >> 2) & 0x01u;
    out->highest_delivered_retransmitted_pdcp_sn_ind   = (buf[1] >> 1) & 0x01u;
    out->cause_report                                  =  buf[1]       & 0x01u;
    out->desired_buffer_size_for_drb = get_u32(&buf[2]);
    uint32_t o = 6u;

    if (out->data_rate_ind) {
        if (o + 4u > buf_len) return -EBADMSG;
        out->desired_data_rate = get_u32(&buf[o]);
        o += 4u;
    }
    if (out->lost_packet_report) {
        if (o + 1u > buf_len) return -EBADMSG;
        uint8_t n = buf[o++];
        if (n > NRU_MAX_LOST_RANGES) return -EBADMSG;
        if (o + (uint32_t)n * 6u > buf_len) return -EBADMSG;
        out->num_lost_ranges = n;
        for (uint8_t i = 0; i < n; i++) {
            out->lost_ranges[i].start_sn = get_sn24(&buf[o]);
            out->lost_ranges[i].end_sn   = get_sn24(&buf[o + 3]);
            o += 6u;
        }
    }
    if (out->highest_delivered_pdcp_sn_ind) {
        if (o + 3u > buf_len) return -EBADMSG;
        out->highest_delivered_pdcp_sn = get_sn18(&buf[o]);
        o += 3u;
    }
    if (out->highest_transmitted_pdcp_sn_ind) {
        if (o + 3u > buf_len) return -EBADMSG;
        out->highest_transmitted_pdcp_sn = get_sn18(&buf[o]);
        o += 3u;
    }
    if (out->cause_report) {
        if (o + 1u > buf_len) return -EBADMSG;
        out->cause_value = buf[o++];
    }
    if (out->highest_delivered_retransmitted_pdcp_sn_ind) {
        if (o + 3u > buf_len) return -EBADMSG;
        out->highest_delivered_retransmitted_pdcp_sn = get_sn18(&buf[o]);
        o += 3u;
    }
    if (out->highest_retransmitted_pdcp_sn_ind) {
        if (o + 3u > buf_len) return -EBADMSG;
        out->highest_retransmitted_pdcp_sn = get_sn18(&buf[o]);
        o += 3u;
    }
    return 0;
}
