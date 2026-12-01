/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ul.c — UL-SCH MAC PDU demultiplexer, TS 38.321 (R19) §6.1.2.
 */
#include "mac/mac_ul.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

#include <errno.h>

int mac_ul_demux(const uint8_t *tb, uint32_t tb_len,
                 uint8_t *lcid_out,
                 const uint8_t **sdu_out, uint32_t *sdu_len)
{
    if (!tb || !lcid_out || !sdu_out || !sdu_len) return -EINVAL;
    if (tb_len < 2) return -EBADMSG;

    /* Byte 0: R(1) | F(1) | LCID(6) */
    if (tb[0] & 0x80u) return -EBADMSG; /* R must be 0 */
    uint8_t f = (tb[0] >> 6) & 0x1u;
    *lcid_out = tb[0] & 0x3Fu;

    uint32_t l = 0, hdr = 0;
    if (f == 0) {
        l   = tb[1];
        hdr = 2;
    } else {
        if (tb_len < 3) return -EBADMSG;
        l   = ((uint32_t)tb[1] << 8) | tb[2];
        hdr = 3;
    }
    if (hdr + l > tb_len) return -EBADMSG;

    *sdu_out = tb + hdr;
    *sdu_len = l;
    return 0;
}

/* UL subPDUs whose body length comes from the LCID rather than an L
 * field. TS 38.321 §6.1.2 names all three cases: "A MAC subheader
 * except for fixed sized MAC CE, padding, and a MAC SDU containing UL
 * CCCH consists of the header fields R/F/LCID/(eLCID)/L. A MAC
 * subheader for fixed sized MAC CE and padding consists of the header
 * fields R/LCID/(eLCID). A MAC subheader for a MAC SDU containing UL
 * CCCH consists of the header fields (LX)/R/LCID."
 *
 * So UL CCCH belongs here too, and did not used to: its subheader is
 * one octet with no L, and its size comes from the codepoint. Table
 * 6.2.1-2: "0 CCCH of size 64 bits, except for an (e)RedCap UE"; "35
 * CCCH of size 48 bits for a RedCap UE"; "36 CCCH of size 64 bits for a
 * RedCap UE"; "52 CCCH of size 48 bits, except for an (e)RedCap UE".
 * Reading an L field there consumed a payload octet as a length and
 * mis-framed every subPDU after it.
 *
 * §6.1.3.1 is why the BSR entries are split the way they are: "Buffer
 * Status Report (BSR) MAC CEs consist of either: - Short BSR format
 * (fixed size); or - Extended Short BSR format (fixed size); or" ... a
 * Long BSR format is variable size, so it stays out of this table. */
static int ul_ce_fixed_len(uint8_t lcid, uint32_t *body_len) {
    switch (lcid) {
    case 0:  /* CCCH SDU, 64 bits (§6.1.2, Table 6.2.1-2)  */
    case 36: /* CCCH SDU, 64 bits, RedCap                  */
        *body_len = 8;
        return 1;
    case 35: /* CCCH SDU, 48 bits, RedCap                  */
    case 52: /* CCCH SDU, 48 bits                          */
        *body_len = 6;
        return 1;
    case 44: /* Timing Advance Report (§6.1.3.56), two octets */
        *body_len = 2;
        return 1;
    case 55: /* Configured Grant Confirmation (§6.1.3.7)   */
        *body_len = 0;
        return 1;
    case 59: /* Short Truncated BSR (§6.1.3.1) */
    case 61: /* Short BSR            (§6.1.3.1) */
        *body_len = 1;
        return 1;
    case 53: /* Recommended bit rate query (§6.1.3.20): "It has a
              * fixed size and consists of two octets"               */
    case 57: /* Single Entry PHR     (§6.1.3.8) */
    case 58: /* C-RNTI               (§6.1.3.2) */
        *body_len = 2;
        return 1;
    default:
        return 0;
    }
}

/* UL codepoints whose subheader DOES carry an L field: SDUs on DCCH and
 * DTCH, plus the variable-size MAC CEs. Table 6.2.1-2 rows "1-32
 * Identity of the logical channel of DCCH and DTCH"; "54 Multiple Entry
 * PHR (four octets Ci)"; "56 Multiple Entry PHR (one octet Ci)"; "60
 * Long Truncated BSR"; "62 Long BSR". §6.1.3.1 lists the last two as
 * "Long Truncated BSR format (variable size)" and "Long BSR format
 * (variable size)"; §6.1.3.9 says of the Multiple Entry PHR MAC CE "It
 * has a variable size, and includes the bitmap, a Type 2 PH field and
 * an octet containing the associated PCMAX,f,c field (if reported) for
 * SpCell of the other MAC entity".
 *
 * This set used to be implicit -- anything ul_ce_fixed_len did not
 * recognise was assumed to carry an L field. A codepoint this codec
 * does not implement (43 Truncated Enhanced BFR, 44 Timing Advance
 * Report, 45/46 Sidelink BSR, 48/49 LBT failure, 50/51 BFR, and the
 * 33/34 eLCID escapes) therefore had a payload octet read as a length,
 * and every subPDU after it was framed from the wrong offset. */
static int ul_lcid_is_variable(uint8_t lcid) {
    if (lcid >= 1u && lcid <= 32u) return 1;
    return lcid == 54u || lcid == 56u || lcid == 60u || lcid == 62u;
}

int mac_ul_demux_tb(const uint8_t *tb, uint32_t tb_len,
                    struct mac_ul_subpdu *out, uint32_t cap,
                    uint32_t *n_out)
{
    if (!tb || !out || !n_out) return -EINVAL;
    *n_out = 0;

    uint32_t off = 0;
    while (off < tb_len) {
        uint8_t b0   = tb[off];
        uint8_t lcid = b0 & 0x3Fu;

        if (lcid == 63u) return 0; /* §6.1.2: padding is last, ignore */

        uint32_t body = 0, hdr = 0;
        if (ul_ce_fixed_len(lcid, &body)) {
            /* Fixed-size CE: R|R|LCID one-octet subheader. R bits
             * are ignored on RX per §6.2.1. */
            hdr = 1;
        } else if (ul_lcid_is_variable(lcid)) {
            /* Variable-size subheader R|F|LCID [+ L]. */
            if (b0 & 0x80u) {
                GNB_WARN("mac-ul-reserved-bit", "from=UE to=DU-MAC offset=%u lcid=%u tb_bytes=%u reason=reserved-bit-set action=reject-subPDU", off, lcid, tb_len);
                return -EBADMSG;
            }
            uint8_t f = (b0 >> 6) & 0x1u;
            if (f == 0) {
                if (off + 2 > tb_len) {
                    GNB_WARN("mac-ul-short-header", "from=UE to=DU-MAC offset=%u lcid=%u tb_bytes=%u required_header_bytes=2 action=reject-subPDU", off, lcid, tb_len);
                    return -EBADMSG;
                }
                body = tb[off + 1];
                hdr  = 2;
            } else {
                if (off + 3 > tb_len) {
                    GNB_WARN("mac-ul-short-header", "from=UE to=DU-MAC offset=%u lcid=%u tb_bytes=%u required_header_bytes=3 action=reject-subPDU", off, lcid, tb_len);
                    return -EBADMSG;
                }
                body = ((uint32_t)tb[off + 1] << 8) | tb[off + 2];
                hdr  = 3;
            }
        } else {
            /* §5.13, for "a Reserved LCID or eLCID value, or an LCID or
             * eLCID value the MAC Entity does not support": "1> discard
             * the received subPDU and any remaining subPDUs in the MAC
             * PDU." The walk stops rather than guessing a length, and
             * the subPDUs already collected stay reported. */
            GNB_WARN("mac-ul-unsupported-lcid", "from=UE to=DU-MAC offset=%u lcid=%u tb_bytes=%u accepted_subpdus=%u action=discard-remaining-subPDUs", off, lcid, tb_len, *n_out);
            return -EBADMSG;
        }
        if (off + hdr + body > tb_len) {
            GNB_WARN("mac-ul-truncated-body", "from=UE to=DU-MAC offset=%u lcid=%u header_bytes=%u claimed_body_bytes=%u tb_bytes=%u action=reject-subPDU", off, lcid, hdr, body, tb_len);
            return -EBADMSG;
        }
        if (*n_out == cap) {
            GNB_WARN("mac-ul-output-full", "from=UE to=DU-MAC offset=%u lcid=%u output_capacity=%u tb_bytes=%u action=stop-demux", off, lcid, cap, tb_len);
            return -ENOSPC;
        }
        GNB_DEBUG("mac-ul-subpdu", "from=UE to=DU-MAC offset=%u lcid=%u header_bytes=%u body_bytes=%u next=logical-channel-dispatch", off, lcid, hdr, body);
        out[*n_out].lcid    = lcid;
        out[*n_out].payload = tb + off + hdr;
        out[*n_out].len     = body;
        (*n_out)++;
        off += hdr + body;
    }
    return 0;
}
