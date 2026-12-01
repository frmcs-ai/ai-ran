/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_mac_bind.c - the O-DU's MAC (odu/c/src/mac) behind the scheduler's
 * MAC seam (plan.h, struct plan_mac_api): MAC PDU multiplexing and
 * demultiplexing, the MAC CEs, the RAR and Msg4 PDUs, padding and the
 * RNTI pool. The scheduler decides; everything about the bytes is here.
 */
#include "plan/plan.h"
#include "mac/mac_codec.h"
#include "mac/mac_ul.h"
#include "mac/mac_lcp.h"
#include "mac/mac_rar.h"
#include "mac/mac_dl.h"
#include "mac/mac_rnti.h"
#include <errno.h>
#include <string.h>

static int b_subheader_len(void *user, uint16_t lcid, uint32_t len) { (void)user; return mac_subheader_len(lcid, len); }

static int b_dl_pdu(void *user, const struct plan_mac_sdu *el, uint32_t n, uint8_t *out, uint32_t cap, uint32_t *len)
{
    (void)user;
    struct mac_tb_elem e[PLAN_MAC_UL_SDUS * 4u];
    if (n > sizeof(e) / sizeof(e[0])) return -E2BIG;
    for (uint32_t i = 0; i < n; i++) e[i] = (struct mac_tb_elem){ .lcid = el[i].lcid, .sdu_len = el[i].len, .sdu = el[i].data };
    uint32_t want = 0;
    for (uint32_t i = 0; i < n; i++) {
        const int h = mac_subheader_len(el[i].lcid, el[i].len);
        if (h < 0) return -EINVAL;
        want += (uint32_t)h + el[i].len;
    }
    if (want > cap) return -E2BIG;
    return mac_pdu_build(e, n, out, want, len);
}

/* TS 38.321 6.1.2: "A MAC subheader only (including padding)"; LCID 63. */
static int b_dl_pad(void *user, uint8_t *pdu, uint32_t used, uint32_t tb_len)
{
    (void)user;
    if (used >= tb_len) return 0;
    memset(pdu + used, 0, tb_len - used);
    pdu[used] = MAC_LCID_PADDING;
    return 0;
}

static int b_ul_pdu(void *user, const uint8_t *tb, uint32_t len, struct plan_mac_ul *out)
{
    (void)user;
    struct mac_ul_subpdu sub[PLAN_MAC_UL_SDUS];
    uint32_t n = 0;
    if (mac_ul_demux_tb(tb, len, sub, PLAN_MAC_UL_SDUS, &n) != 0) return -EINVAL;
    for (uint32_t i = 0; i < n; i++) {
        const uint8_t lcid = sub[i].lcid;
        if (lcid == MAC_LCID_UL_SHORT_BSR || lcid == MAC_LCID_UL_SHORT_TRUNC_BSR) {
            uint8_t lcg = 0, idx = 0;
            if (mac_ce_short_bsr_decode(sub[i].payload, sub[i].len, &lcg, &idx) == 0 && lcg < PLAN_MAC_LCGS) {
                out->bsr_lcg_mask |= (uint8_t)(1u << lcg); out->bsr_bytes[lcg] = mac_lcp_bs_bytes(idx);
                out->has_bsr = 1u; if (lcid == MAC_LCID_UL_SHORT_TRUNC_BSR) out->bsr_truncated = 1u;
            }
        } else if (lcid == MAC_LCID_UL_LONG_BSR || lcid == MAC_LCID_UL_LONG_TRUNC_BSR) {
            struct mac_long_bsr b;
            if (mac_ce_long_bsr_decode(sub[i].payload, sub[i].len, &b) == 0) {
                out->has_bsr = 1u; if (lcid == MAC_LCID_UL_LONG_TRUNC_BSR) out->bsr_truncated = 1u;
                for (uint8_t g = 0; g < PLAN_MAC_LCGS; g++)
                    if (b.lcg_bitmap & (1u << g)) { out->bsr_lcg_mask |= (uint8_t)(1u << g); out->bsr_bytes[g] = mac_lcp_bs_bytes_long(b.bs_index[g]); }
            }
        } else if (lcid == MAC_LCID_UL_C_RNTI) {
            uint16_t cr = 0;
            if (mac_ce_c_rnti_decode(sub[i].payload, sub[i].len, &cr) == 0) { out->has_c_rnti = 1u; out->c_rnti = cr; }
        } else if (lcid == MAC_LCID_UL_SINGLE_ENTRY_PHR) {
            uint8_t ph = 0, pcmax = 0;
            if (mac_ce_single_phr_decode(sub[i].payload, sub[i].len, &ph, &pcmax) == 0) { out->has_phr = 1u; out->ph = ph; out->pcmax = pcmax; }
        } else if (lcid == MAC_LCID_UL_TA_REPORT) {
            uint16_t ta = 0;
            if (mac_ce_ta_report_decode(sub[i].payload, sub[i].len, &ta) == 0) { out->has_ta_report = 1u; out->ta_report = ta; }
        } else if (lcid <= 32u && out->n_sdu < PLAN_MAC_UL_SDUS) {       /* a MAC SDU (Table 6.2.1-2) */
            out->sdu[out->n_sdu++] = (struct plan_mac_sdu){ .lcid = lcid, .len = sub[i].len, .data = sub[i].payload };
        }
    }
    return 0;
}

static int b_ta_command(void *user, uint8_t tag_id, uint8_t ta, uint8_t *lcid, uint8_t *body, uint32_t cap, uint32_t *len)
{
    (void)user;
    *lcid = MAC_LCID_DL_TIMING_ADV_CMD;
    return mac_ce_timing_advance_encode(tag_id, ta, body, cap, len);
}

static int b_koffset_ce(void *user, uint8_t differential, uint16_t *lcid, uint8_t *body, uint32_t cap, uint32_t *len)
{
    (void)user;
    *lcid = MAC_ELCID_DL_DIFF_KOFFSET;
    return mac_ce_diff_koffset_encode(differential, body, cap, len);
}

static uint32_t b_rar_pdu_len(void *user, unsigned n) { (void)user; return mac_rar_pdu_bytes(n); }

static int b_rar_pdu(void *user, uint8_t bi, const struct plan_rar_entry *e, unsigned n, uint32_t tb_len,
                     uint8_t *out, uint32_t cap)
{
    (void)user;
    struct mac_rar_entry m[64];
    if (n > sizeof(m) / sizeof(m[0])) return -E2BIG;
    for (unsigned i = 0; i < n; i++) {
        const struct mac_rar_ul_grant g = { .freq_hop = e[i].grant.freq_hop, .freq_riv = e[i].grant.riv,
                                            .time_res = e[i].grant.time_res, .mcs = e[i].grant.mcs,
                                            .tpc = e[i].grant.tpc, .csi_req = e[i].grant.csi_req };
        m[i] = (struct mac_rar_entry){ .preamble_index = e[i].rapid, .timing_adv = e[i].timing_adv,
                                       .ul_grant = mac_rar_ul_grant_pack(&g), .tc_rnti = e[i].tc_rnti };
    }
    return mac_rar_build_multi(bi, m, n, tb_len, out, cap);
}

static int b_msg4_pdu(void *user, const uint8_t crid[6], const uint8_t *rrc, uint32_t rrc_len, uint32_t tb_len,
                      uint8_t *out, uint32_t cap, uint32_t *len)
{
    (void)user;
    return mac_dl_build_msg4(crid, /* CCCH */ 0u, rrc, rrc_len, tb_len, out, cap, len);
}

static uint16_t b_rnti_alloc(void *user) { (void)user; return mac_rar_alloc_tc_rnti(); }
static void b_rnti_release(void *user, uint16_t rnti) { (void)user; mac_rnti_release(rnti); }

static const struct plan_mac_api g_api = {
    .user = NULL, .subheader_len = b_subheader_len, .dl_pdu = b_dl_pdu, .dl_pad = b_dl_pad, .ul_pdu = b_ul_pdu,
    .ta_command = b_ta_command, .koffset_ce = b_koffset_ce, .rar_pdu_len = b_rar_pdu_len, .rar_pdu = b_rar_pdu, .msg4_pdu = b_msg4_pdu,
    .rnti_alloc = b_rnti_alloc, .rnti_release = b_rnti_release,
};

const struct plan_mac_api *plan_mac_bind(void) { return &g_api; }
