/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_codec.c — TS 38.321 v19.2.0 §6.1.2 + §6.1.3 byte-exact codec.
 */
#include "mac/mac_codec.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

/* ─── §6.1.2 subheader ─────────────────────────────────────────── */

/* LCIDs that carry variable-length payload (SDU or variable-length MAC
 * CE). Everything else uses the 1-octet fixed subheader. Returns 1 if
 * variable-length.
 *
 * §6.1.2: "A MAC subheader except for fixed sized MAC CE, padding, and
 * a MAC SDU containing UL CCCH consists of the header fields
 * R/F/LCID/(eLCID)/L. A MAC subheader for fixed sized MAC CE and
 * padding consists of the header fields R/LCID/(eLCID)."
 *
 * DIRECTION-LESS, and therefore the UL assignment: codepoints 60 and 62
 * are the variable-size Long Truncated BSR and Long BSR on UL-SCH
 * (Table 6.2.1-2) but the fixed-size DRX Command and UE Contention
 * Resolution Identity on DL-SCH (Table 6.2.1-1). The public build/parse
 * pair takes no direction, so it cannot resolve that;
 * lcid_is_variable_dir below does, and mac_pdu_demux uses it. */
static int lcid_is_variable(uint16_t lcid) {
    /* The one-octet eLCID MAC CEs this codec builds are fixed size. */
    if (lcid >= MAC_ELCID_INDEX_BASE) return 0;
    /* DCCH/DTCH (1..32), CCCH (0), Long BSR (62), Long Truncated
     * BSR (60). */
    if (lcid <= 32) return 1;
    switch (lcid) {
    case MAC_LCID_UL_LONG_BSR:       /* 62 UL */
    case MAC_LCID_UL_LONG_TRUNC_BSR: /* 60 UL */
        return 1;
    default:
        return 0;
    }
}

/* Direction-aware form of the same §6.1.2 test.
 *
 * UL CCCH is the third case in that clause: "A MAC subheader for a MAC
 * SDU containing UL CCCH consists of the header fields (LX)/R/LCID" --
 * one octet, no L field, because Table 6.2.1-2 fixes the CCCH size by
 * codepoint (0 and 36 are 64 bits, 35 and 52 are 48 bits). */
static int lcid_is_variable_dir(enum mac_dir dir, uint8_t lcid) {
    if (lcid == MAC_LCID_PADDING) return 0;
    if (dir == MAC_DIR_UL) {
        if (lcid == MAC_LCID_CCCH || lcid == MAC_LCID_UL_CCCH_48 ||
            lcid == 35u || lcid == 36u) return 0;   /* UL CCCH SDU */
        if (lcid <= 32u) return 1;                  /* DCCH / DTCH SDU */
        switch (lcid) {
        case MAC_LCID_UL_MULTI_PHR_4:    /* 54 §6.1.3.9, variable */
        case MAC_LCID_UL_MULTI_PHR_1:    /* 56 §6.1.3.9, variable */
        case MAC_LCID_UL_LONG_TRUNC_BSR: /* 60 §6.1.3.1, variable */
        case MAC_LCID_UL_LONG_BSR:       /* 62 §6.1.3.1, variable */
            return 1;
        default: return 0;
        }
    }
    /* DL-SCH: CCCH and DCCH/DTCH SDUs carry R/F/LCID/L; every DL MAC CE
     * this codec knows (Table 6.2.1-1 codepoints 56..62) is fixed size,
     * so it carries R/LCID only. */
    return lcid <= 32u;
}

/* How many octets mac_subheader_build will write for this (lcid,
 * sdu_len). Anything that has to reserve room for a subPDU before it
 * has somewhere to write it asks here rather than restating the §6.1.2
 * rule -- a second copy of "2 octets, or 3 when L needs 16 bits" is a
 * second thing to get wrong. */
int mac_subheader_len(uint16_t lcid, uint32_t sdu_len)
{
    /* An eLCID subheader carries the eLCID octet after R/F/LCID (§6.1.2). */
    if (lcid >= MAC_ELCID_INDEX_BASE) {
        if (!((sdu_len > 0) && lcid_is_variable(lcid))) return 2;
        if (sdu_len > 0xFFFFu) return -E2BIG;
        return (sdu_len > 0xFFu) ? 4 : 3;
    }
    if (!((sdu_len > 0) && lcid_is_variable(lcid))) return 1;
    if (sdu_len > 0xFFFFu) return -E2BIG;
    return (sdu_len > 0xFFu) ? 3 : 2;
}

int mac_subheader_build(uint16_t lcid, uint32_t sdu_len,
                        uint8_t *out, uint32_t cap)
{
    if (!out) return -EINVAL;
    const int n = mac_subheader_len(lcid, sdu_len);
    if (n < 0) return n;
    if (cap < (uint32_t)n) return -ENOSPC;
    if (lcid >= MAC_ELCID_INDEX_BASE) {
        /* R/F/LCID = 34 (one-octet eLCID field), the eLCID codepoint, then L as for an LCID. */
        const uint16_t cp = (uint16_t)(lcid - MAC_ELCID_INDEX_BASE);
        if (cp > 0xFFu) return -EINVAL;
        out[0] = (uint8_t)((n == 4 ? 0x40u : 0u) | 34u);
        out[1] = (uint8_t)cp;
        if (n == 4) { out[2] = (uint8_t)(sdu_len >> 8); out[3] = (uint8_t)(sdu_len & 0xFFu); }
        else if (n == 3) out[2] = (uint8_t)(sdu_len & 0xFFu);
        return n;
    }
    if (n == 1) {
        out[0] = (uint8_t)(lcid & 0x3Fu);
        return 1;
    }
    if (n == 3) {
        out[0] = (uint8_t)(0x40u | (lcid & 0x3Fu)); /* F=1 */
        out[1] = (uint8_t)(sdu_len >> 8);
        out[2] = (uint8_t)(sdu_len & 0xFFu);
        return 3;
    }
    out[0] = (uint8_t)(lcid & 0x3Fu);                /* F=0 */
    out[1] = (uint8_t)(sdu_len & 0xFFu);
    return 2;
}

/* Shared body of the two parse entry points. `var` says whether this
 * subheader carries an L field; the callers decide it, with or without
 * a direction. */
static int subheader_parse_var(const uint8_t *pdu, uint32_t len, int var,
                               uint8_t *lcid_out, uint32_t *sdu_len_out,
                               uint32_t *sh_len_out)
{
    if (!pdu || !lcid_out || !sdu_len_out || !sh_len_out) return -EINVAL;
    if (len < 1u) return -EBADMSG;
    uint8_t lcid = pdu[0] & 0x3Fu;
    int f        = (pdu[0] >> 6) & 0x1u;
    *lcid_out = lcid;

    if (!var && lcid != MAC_LCID_PADDING) {
        /* Fixed-size MAC CE or 1-octet padding. Length defined per CE
         * (caller knows from LCID). */
        *sdu_len_out = 0;
        *sh_len_out  = 1;
        return 0;
    }
    if (lcid == MAC_LCID_PADDING) {
        /* Padding: 1-octet subheader (R|R|LCID=63). Caller treats the
         * remainder of the TB as padding bytes. */
        *sdu_len_out = 0;
        *sh_len_out  = 1;
        return 0;
    }
    /* Variable-length subheader. */
    if (f) {
        if (len < 3u) return -EBADMSG;
        *sdu_len_out = ((uint32_t)pdu[1] << 8) | pdu[2];
        *sh_len_out  = 3;
    } else {
        if (len < 2u) return -EBADMSG;
        *sdu_len_out = pdu[1];
        *sh_len_out  = 2;
    }
    return 0;
}

int mac_subheader_parse(const uint8_t *pdu, uint32_t len,
                        uint8_t *lcid_out, uint32_t *sdu_len_out,
                        uint32_t *sh_len_out)
{
    if (!pdu || len < 1u) return pdu ? -EBADMSG : -EINVAL;
    return subheader_parse_var(pdu, len,
                               lcid_is_variable(pdu[0] & 0x3Fu),
                               lcid_out, sdu_len_out, sh_len_out);
}

/* ─── §6.1.2 MAC PDU build / demux ─────────────────────────────── */

int mac_pdu_build(const struct mac_tb_elem *elems, uint32_t n,
                  uint8_t *tb, uint32_t cap, uint32_t *tb_len)
{
    if (!elems || !tb || !tb_len) return -EINVAL;
    uint32_t pos = 0;
    for (uint32_t i = 0; i < n; i++) {
        int sh = mac_subheader_build(elems[i].lcid, elems[i].sdu_len,
                                     tb + pos, cap - pos);
        if (sh < 0) return sh;
        pos += (uint32_t)sh;
        if (elems[i].sdu_len > 0) {
            if (pos + elems[i].sdu_len > cap) return -ENOSPC;
            memcpy(tb + pos, elems[i].sdu, elems[i].sdu_len);
            pos += elems[i].sdu_len;
        }
    }
    /* Pad remainder with a padding subheader + zero bytes. */
    if (pos < cap) {
        int sh = mac_subheader_build(MAC_LCID_PADDING, 0, tb + pos, cap - pos);
        if (sh < 0) return sh;
        pos += (uint32_t)sh;
        if (pos < cap) {
            memset(tb + pos, 0, cap - pos);
            pos = cap;
        }
    }
    *tb_len = pos;
    return 0;
}

/* Fixed-length MAC CE body size from LCID + direction. DL and UL share
 * the LCID integer space but with different CE assignments; see
 * TS 38.321 Table 6.2.1-1 (DL-SCH) and Table 6.2.1-2 (UL-SCH).
 *
 * Returns 1 and writes *len when this codec KNOWS the codepoint's fixed
 * size, 0 when it does not. The distinction is load-bearing and used to
 * be absent: the function returned a bare 0 both for a genuinely
 * zero-length CE (Configured Grant Confirmation, DRX Command) and for
 * every codepoint it had never heard of, so an unimplemented CE was
 * consumed as a zero-length body and the walk resumed inside that CE's
 * payload -- every subsequent subPDU in the transport block was then
 * read at the wrong offset and reported as whatever the payload bytes
 * happened to look like. §5.13 says the opposite: for "an LCID or eLCID
 * value the MAC Entity does not support, the MAC entity shall at least:
 * 1> discard the received subPDU and any remaining subPDUs in the MAC
 * PDU." */
static int fixed_ce_len(enum mac_dir dir, uint8_t lcid, uint32_t *len) {
    if (dir == MAC_DIR_UL) {
        switch (lcid) {
        /* Table 6.2.1-2: "0 CCCH of size 64 bits, except for an
         * (e)RedCap UE"; "35 CCCH of size 48 bits for a RedCap UE";
         * "36 CCCH of size 64 bits for a RedCap UE"; "52 CCCH of size
         * 48 bits, except for an (e)RedCap UE" -- the codepoint fixes
         * the size, which is why these SDUs carry no L field. */
        case MAC_LCID_CCCH:                *len = 8; return 1;
        case 36u:                          *len = 8; return 1;
        case 35u:                          *len = 6; return 1;
        case MAC_LCID_UL_CCCH_48:          *len = 6; return 1;
        /* §6.1.3.2, of the C-RNTI MAC CE: "It has a fixed size and
         * consists of a single field defined as follows", and that
         * field is "C-RNTI: This field contains the C-RNTI of the MAC
         * entity. The length of the field is 16 bits." */
        case MAC_LCID_UL_C_RNTI:           *len = 2; return 1;
        /* §6.1.3.1: "Short BSR format (fixed size)" / "Short Truncated
         * BSR format (fixed size)" -- LCG(3) + Buffer Size(5). */
        case MAC_LCID_UL_SHORT_BSR:
        case MAC_LCID_UL_SHORT_TRUNC_BSR:  *len = 1; return 1;
        /* §6.1.3.8, of the Single Entry PHR MAC CE: "It has a fixed
         * size and consists of two octets". */
        case MAC_LCID_UL_SINGLE_ENTRY_PHR: *len = 2; return 1;
        /* §6.1.3.7, of the Configured Grant Confirmation MAC CE:
         * "It has a fixed size of zero bits." */
        case MAC_LCID_UL_CG_CONFIRM:       *len = 0; return 1;
        /* §6.1.3.20: "It has a fixed size and consists of two octets" --
         * the same CE as the DL Recommended bit rate, sent up as a
         * query (Table 6.2.1-2 row 53 "Recommended bit rate query"). */
        case MAC_LCID_UL_RECO_BIT_RATE_Q:  *len = 2; return 1;
        default: return 0;
        }
    }
    /* DL */
    switch (lcid) {
    /* §6.1.3.3, of the UE Contention Resolution Identity MAC CE:
     * "It has a fixed 48-bit size". */
    case MAC_LCID_DL_UE_CONT_RES_ID:  *len = 6; return 1;
    /* §6.1.3.4, of the Timing Advance Command MAC CE: "It has a fixed
     * size and consists of a single octet". */
    case MAC_LCID_DL_TIMING_ADV_CMD:  *len = 1; return 1;
    /* §6.1.3.5 and §6.1.3.6 each say of their CE: "It has a fixed
     * size of zero bits." */
    case MAC_LCID_DL_DRX_CMD:
    case MAC_LCID_DL_LONG_DRX_CMD:    *len = 0; return 1;
    /* §6.1.3.10: "It has a fixed size and consists of a single octet
     * containing seven C-fields and one R-field" for the one-octet
     * variant, and "It has a fixed size and consists of four octets
     * containing 31 C-fields and one R-field" for the four-octet one. */
    case MAC_LCID_DL_SCELL_ACT_1:     *len = 1; return 1;
    case MAC_LCID_DL_SCELL_ACT_4:     *len = 4; return 1;
    /* §6.1.3.11: "It has a fixed size and consists of a single octet
     * containing eight D-fields." This row was MISSING, so a
     * Duplication Activation/Deactivation CE -- one this codec encodes
     * and decodes -- was walked as zero-length and desynchronised the
     * rest of the PDU. */
    case MAC_LCID_DL_DUPLICATION_ACT: *len = 1; return 1;
    /* §6.1.3.20: "It has a fixed size and consists of two octets". */
    case MAC_LCID_DL_RECO_BIT_RATE:   *len = 2; return 1;
    default: return 0;
    }
}

int mac_pdu_demux(enum mac_dir dir, const uint8_t *tb, uint32_t tb_len,
                  mac_pdu_cb cb, void *user)
{
    if (!tb || !cb) return -EINVAL;
    uint32_t pos = 0;
    while (pos < tb_len) {
        uint8_t  lcid;
        uint32_t sdu_len, sh_len;
        /* Direction-aware: on DL-SCH codepoints 60 and 62 are the
         * fixed-size DRX Command and UE Contention Resolution Identity,
         * not the UL Long BSRs, so they carry no L field to read. */
        const int var = lcid_is_variable_dir(dir, (uint8_t)(tb[pos] & 0x3Fu));
        int rc = subheader_parse_var(tb + pos, tb_len - pos, var,
                                     &lcid, &sdu_len, &sh_len);
        if (rc != 0) return rc;
        pos += sh_len;
        if (lcid == MAC_LCID_PADDING) break;
        uint32_t body_len;
        if (var) {
            body_len = sdu_len;
        } else if (!fixed_ce_len(dir, lcid, &body_len)) {
            /* §5.13: "1> discard the received subPDU and any remaining
             * subPDUs in the MAC PDU." Nothing is reported to the
             * callback, because the only honest thing to say about a
             * codepoint whose length is unknown is that the rest of the
             * transport block cannot be parsed. */
            return -EBADMSG;
        }
        if (pos + body_len > tb_len) return -EBADMSG;
        if (cb(user, lcid, tb + pos, body_len) != 0) return 0;
        pos += body_len;
    }
    return 0;
}

/* ─── §6.1.3 MAC CE body codecs ────────────────────────────────── */

/* §6.1.3.1 Short BSR: LCG(3) | Buffer Size(5). */
int mac_ce_short_bsr_encode(uint8_t lcg, uint8_t bs_index,
                            uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 1u) return -EINVAL;
    if (lcg > 7u || bs_index > 31u) return -ERANGE;
    out[0] = (uint8_t)(((lcg & 0x07u) << 5) | (bs_index & 0x1Fu));
    *out_len = 1u;
    return 0;
}
int mac_ce_short_bsr_decode(const uint8_t *pdu, uint32_t len,
                            uint8_t *lcg_out, uint8_t *bs_index_out)
{
    if (!pdu || !lcg_out || !bs_index_out || len < 1u) return -EINVAL;
    *lcg_out      = (pdu[0] >> 5) & 0x07u;
    *bs_index_out = pdu[0] & 0x1Fu;
    return 0;
}

/* §6.1.3.1 Long BSR: LCG bitmap(8) | per-LCG Buffer Size(8) each. */
int mac_ce_long_bsr_encode(const struct mac_long_bsr *b,
                           uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!b || !out || !out_len) return -EINVAL;
    uint32_t n_set = 0;
    for (int i = 0; i < 8; i++) {
        if (b->lcg_bitmap & (1u << i)) n_set++;
    }
    if (1u + n_set > cap) return -ENOSPC;
    out[0] = b->lcg_bitmap;
    uint32_t p = 1;
    for (int i = 0; i < 8; i++) {
        if (b->lcg_bitmap & (1u << i)) out[p++] = b->bs_index[i];
    }
    *out_len = p;
    return 0;
}
int mac_ce_long_bsr_decode(const uint8_t *pdu, uint32_t len,
                           struct mac_long_bsr *b)
{
    if (!pdu || !b || len < 1u) return -EINVAL;
    memset(b, 0, sizeof(*b));
    b->lcg_bitmap = pdu[0];
    uint32_t p = 1;
    for (int i = 0; i < 8; i++) {
        if (b->lcg_bitmap & (1u << i)) {
            if (p >= len) return -EBADMSG;
            b->bs_index[i] = pdu[p++];
        }
    }
    return 0;
}

/* §6.1.3.2 C-RNTI MAC CE: 16-bit C-RNTI, fixed 2 octets. */
int mac_ce_c_rnti_encode(uint16_t c_rnti, uint8_t *out, uint32_t cap,
                         uint32_t *out_len)
{
    if (!out || !out_len || cap < 2u) return -EINVAL;
    out[0] = (uint8_t)(c_rnti >> 8);
    out[1] = (uint8_t)(c_rnti & 0xFFu);
    *out_len = 2u;
    return 0;
}
int mac_ce_c_rnti_decode(const uint8_t *pdu, uint32_t len,
                         uint16_t *c_rnti_out)
{
    if (!pdu || !c_rnti_out || len < 2u) return -EINVAL;
    *c_rnti_out = (uint16_t)((pdu[0] << 8) | pdu[1]);
    return 0;
}

/* §6.1.3.3 UE Contention Resolution Identity: 48-bit, fixed 6 octets. */
int mac_ce_cont_res_id_encode(const uint8_t id[6],
                              uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!id || !out || !out_len || cap < 6u) return -EINVAL;
    memcpy(out, id, 6);
    *out_len = 6u;
    return 0;
}
int mac_ce_cont_res_id_decode(const uint8_t *pdu, uint32_t len,
                              uint8_t id_out[6])
{
    if (!pdu || !id_out || len < 6u) return -EINVAL;
    memcpy(id_out, pdu, 6);
    return 0;
}

/* §6.1.3.4 Timing Advance Command: TAG ID(2) | TA Command(6). */
/* SPEC[TS 38.321 6.1.3.57]: "Differential Koffset: This field indicates the differential Koffset in the number of slots (see clause 4.2 in TS"
 * ... 38.213), 6 bits behind two reserved bits. */
int mac_ce_diff_koffset_encode(uint8_t differential, uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 1u) return -EINVAL;
    if (differential > 63u) return -ERANGE;
    out[0] = (uint8_t)(differential & 0x3Fu);
    *out_len = 1u;
    return 0;
}

/* SPEC[TS 38.321 6.1.3.56]: "Timing Advance: Except for ATG in FR1, the Timing Advance field indicates the least integer number of slots,"
 * SPEC[TS 38.321 6.1.3.56]: "The length of the field is 14 bits."
 * ... behind two reserved bits of the first octet. */
int mac_ce_ta_report_decode(const uint8_t *pdu, uint32_t len, uint16_t *ta_slots)
{
    if (!pdu || !ta_slots) return -EINVAL;
    if (len < 2u) return -EBADMSG;
    *ta_slots = (uint16_t)(((pdu[0] & 0x3Fu) << 8) | pdu[1]);
    return 0;
}

int mac_ce_timing_advance_encode(uint8_t tag_id, uint8_t ta_cmd,
                                 uint8_t *out, uint32_t cap,
                                 uint32_t *out_len)
{
    if (!out || !out_len || cap < 1u) return -EINVAL;
    if (tag_id > 3u || ta_cmd > 63u) return -ERANGE;
    out[0] = (uint8_t)(((tag_id & 0x03u) << 6) | (ta_cmd & 0x3Fu));
    *out_len = 1u;
    return 0;
}
int mac_ce_timing_advance_decode(const uint8_t *pdu, uint32_t len,
                                 uint8_t *tag_id_out, uint8_t *ta_cmd_out)
{
    if (!pdu || !tag_id_out || !ta_cmd_out || len < 1u) return -EINVAL;
    *tag_id_out = (pdu[0] >> 6) & 0x03u;
    *ta_cmd_out = pdu[0] & 0x3Fu;
    return 0;
}

/* §6.1.3.8 Single Entry PHR: R(2)|PH(6) | R(2)|P_CMAX(6), 2 octets. */
int mac_ce_single_phr_encode(uint8_t ph, uint8_t p_cmax,
                             uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 2u) return -EINVAL;
    if (ph > 63u || p_cmax > 63u) return -ERANGE;
    out[0] = (uint8_t)(ph & 0x3Fu);       /* R(2)=0 | PH(6) */
    out[1] = (uint8_t)(p_cmax & 0x3Fu);   /* R(2)=0 | P_CMAX(6) */
    *out_len = 2u;
    return 0;
}
int mac_ce_single_phr_decode(const uint8_t *pdu, uint32_t len,
                             uint8_t *ph_out, uint8_t *p_cmax_out)
{
    if (!pdu || !ph_out || !p_cmax_out || len < 2u) return -EINVAL;
    *ph_out     = pdu[0] & 0x3Fu;
    *p_cmax_out = pdu[1] & 0x3Fu;
    return 0;
}

/* §6.1.3.10 SCell Activation/Deactivation (1-octet bitmap variant). */
int mac_ce_scell_act_1_encode(uint8_t bitmap,
                              uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 1u) return -EINVAL;
    out[0] = bitmap;
    *out_len = 1u;
    return 0;
}
int mac_ce_scell_act_1_decode(const uint8_t *pdu, uint32_t len,
                              uint8_t *bitmap_out)
{
    if (!pdu || !bitmap_out || len < 1u) return -EINVAL;
    *bitmap_out = pdu[0];
    return 0;
}
/* §6.1.3.10 SCell Activation/Deactivation (4-octet bitmap variant). */
int mac_ce_scell_act_4_encode(uint32_t bitmap_be,
                              uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 4u) return -EINVAL;
    out[0] = (uint8_t)(bitmap_be >> 24);
    out[1] = (uint8_t)(bitmap_be >> 16);
    out[2] = (uint8_t)(bitmap_be >> 8);
    out[3] = (uint8_t)bitmap_be;
    *out_len = 4u;
    return 0;
}
int mac_ce_scell_act_4_decode(const uint8_t *pdu, uint32_t len,
                              uint32_t *bitmap_out)
{
    if (!pdu || !bitmap_out || len < 4u) return -EINVAL;
    *bitmap_out = ((uint32_t)pdu[0] << 24) | ((uint32_t)pdu[1] << 16) |
                  ((uint32_t)pdu[2] <<  8) |  (uint32_t)pdu[3];
    return 0;
}

/* §6.1.3.11 Duplication Activation/Deactivation: 1-octet bitmap. */
int mac_ce_duplication_act_encode(uint8_t bitmap,
                                  uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 1u) return -EINVAL;
    out[0] = bitmap;
    *out_len = 1u;
    return 0;
}
int mac_ce_duplication_act_decode(const uint8_t *pdu, uint32_t len,
                                  uint8_t *bitmap_out)
{
    if (!pdu || !bitmap_out || len < 1u) return -EINVAL;
    *bitmap_out = pdu[0];
    return 0;
}

/* §6.1.3.20 Recommended Bit Rate MAC CE. The 6-bit Bit Rate field
 * STRADDLES the octet boundary, which is the whole difficulty here:
 * Figure 6.1.3.20-1 puts "LCID | UL/DL | Bit Rate" on Oct 1 and
 * "Bit Rate | X | R | R" on Oct 2, and the clause fixes every width --
 * "The length of the field is 6 bits" for LCID, "The length of the
 * field is 1 bit" for UL/DL, "This field indicates an index to Table
 * 6.1.3.20-1. The length of the field is 6 bits" for Bit Rate. Six plus
 * one leaves one bit of Oct 1, so exactly the top bit of Bit Rate sits
 * there and the remaining five open Oct 2.
 *
 *   Oct 1: LCID(6) | UL/DL(1) | Bit Rate[5]
 *   Oct 2: Bit Rate[4:0] (5) | X(1) | R(2)
 *
 * This used to write the whole 6-bit Bit Rate into Oct 2 shifted left
 * by two, leaving Oct 1 bit 0 clear. That reported an index of
 * bit_rate >> 1 to the UE -- half the requested rate, rounded down --
 * and dropped bit_rate bit 0 into the X field, where a UE configured
 * with bitRateMultiplier reads it as "multiply by bitRateMultiplier".
 *
 * X is written 0. The clause makes it conditional -- "For UEs
 * supporting recommended bit rate multiplier, when bitRateMultiplier is
 * configured for the logical channel indicated by LCID field, X field
 * set to 1 indicates the actual value of bit rate is the value
 * corresponding to the index indicated by the Bit Rate field multiplied
 * by bitRateMultiplier" -- and this cell does not configure
 * bitRateMultiplier, so there is no multiplier to signal. The decoder
 * returns it so a peer that does set it is not silently misread. */
int mac_ce_reco_bit_rate_encode(uint8_t lcid, int is_ul, uint8_t bit_rate,
                                uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!out || !out_len || cap < 2u) return -EINVAL;
    if (lcid > 63u || bit_rate > 63u) return -ERANGE;
    out[0] = (uint8_t)(((lcid & 0x3Fu) << 2) |
                       ((is_ul ? 1u : 0u) << 1) |
                       ((bit_rate >> 5) & 0x01u));   /* Bit Rate MSB */
    out[1] = (uint8_t)((bit_rate & 0x1Fu) << 3);     /* X = 0, R = 0 */
    *out_len = 2u;
    return 0;
}
int mac_ce_reco_bit_rate_decode(const uint8_t *pdu, uint32_t len,
                                uint8_t *lcid_out, int *is_ul_out,
                                uint8_t *bit_rate_out, int *x_out)
{
    if (!pdu || !lcid_out || !is_ul_out || !bit_rate_out || len < 2u)
        return -EINVAL;
    *lcid_out     = (pdu[0] >> 2) & 0x3Fu;
    *is_ul_out    = (pdu[0] >> 1) & 0x01u;
    *bit_rate_out = (uint8_t)(((pdu[0] & 0x01u) << 5) | (pdu[1] >> 3));
    if (x_out) *x_out = (pdu[1] >> 2) & 0x01u;
    return 0;
}
