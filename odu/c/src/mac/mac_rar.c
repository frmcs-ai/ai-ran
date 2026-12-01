/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_rar.c — gNB-side RAR (Msg2) builder + the Temporary C-RNTI
 * (TC-RNTI) allocation pool. "Temporary C-RNTI" is the 3GPP term for
 * the C-RNTI a UE holds during contention-based random access until
 * contention resolution promotes it to a permanent C-RNTI — a real
 * MAC entity, not a placeholder. TS 38.321 §5.1.4: "Once the Random
 * Access Preamble is transmitted and regardless of the possible
 * occurrence of a measurement gap, the MAC entity shall" start
 * ra-ResponseWindow and look for the response this file builds.
 */
#include "mac/mac_rar.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RA
#include "common/gnb_log.h"
#include "mac/mac_rnti.h"

#include <stdatomic.h>
#include <string.h>

/* The TC-RNTI comes from the one RNTI allocator (mac_rnti.h), which
 * knows what is already in use. This used to be a bare counter that
 * never freed and never checked: it burned an identifier per random
 * access attempt, and on wrap it handed a connected UE's C-RNTI to a
 * new attempt, after which both UEs shared every RNTI-keyed table in
 * the stack with nothing detecting it. */
uint16_t mac_rar_alloc_tc_rnti(void) { return mac_rnti_alloc(); }

uint32_t mac_rar_ul_grant_pack(const struct mac_rar_ul_grant *g)
{
    /* TS 38.213 §8.2 Table 8.2-1 field order, MSB first (27 bits).
     * The clause: "In response to a PRACH transmission, a UE attempts
     * to detect a DCI format 1_0 with CRC scrambled by a corresponding
     * RA-RNTI during a window controlled by higher layers" -- the grant
     * packed here is what that response carries, so the bit order is
     * the UE's parser, not ours. */
    uint32_t v = 0;
    v |= (uint32_t)(g->freq_hop & 0x1u)     << 26;
    v |= (uint32_t)(g->freq_riv & 0x3fffu)  << 12;
    v |= (uint32_t)(g->time_res & 0xfu)     << 8;
    v |= (uint32_t)(g->mcs      & 0xfu)     << 4;
    v |= (uint32_t)(g->tpc      & 0x7u)     << 1;
    v |= (uint32_t)(g->csi_req  & 0x1u);
    return v;
}

int mac_rar_build_multi(uint8_t bi, const struct mac_rar_entry *e, unsigned n,
                        uint32_t tb_size, uint8_t *out, uint32_t cap)
{
    if (!out || !e || n == 0u) return -1;
    const uint32_t need = mac_rar_pdu_bytes(n);
    if (tb_size < need || cap < tb_size) return -1;

    /* BI subheader: E(1)=1 T(1)=0 R(2)=0 BI(4). TS 38.321 §6.1.5:
     * "A MAC subheader with Backoff Indicator consists of five header
     * fields E/T/R/R/BI as described in Figure 6.1.5-1. A MAC subPDU
     * with Backoff Indicator only is placed at the beginning of the MAC
     * PDU, if included." §6.2.2 gives the flag values: E "set to 1 to
     * indicate at least another MAC subPDU follows", T "set to 0 to
     * indicate the presence of a Backoff Indicator field", R "Reserved
     * bit, set to 0", and "The size of the BI field is 4 bits". E is 1
     * because RAPID subPDUs follow -- there is always at least one. */
    uint32_t o = 0;
    out[o++] = (uint8_t)(0x80u | (bi & 0x0fu));

    for (unsigned i = 0; i < n; i++) {
        /* E=1 on every subheader except the last: E says "another
         * subPDU follows". Getting this wrong truncates the PDU at the
         * first entry from the UE's point of view, which is exactly the
         * failure this function exists to remove. */
        const uint8_t more = (i + 1u < n) ? 0x80u : 0x00u;
        if (mac_rar_build(e[i].preamble_index, e[i].timing_adv,
                          e[i].ul_grant, e[i].tc_rnti,
                          out + o, cap - o) != 8) return -1;
        out[o] |= more;
        o += 8u;
    }
    if (tb_size > o) memset(out + o, 0, tb_size - o);
    return (int)tb_size;
}

int mac_rar_build_pdu(uint8_t bi, uint8_t preamble_index, uint16_t timing_adv,
                      uint32_t ul_grant, uint16_t tc_rnti,
                      uint32_t tb_size, uint8_t *out, uint32_t cap)
{
    if (!out || tb_size < 9u || cap < tb_size) return -1;
    /* BI subheader: E(1)=1 T(1)=0 R(2)=0 BI(4). */
    out[0] = (uint8_t)(0x80u | (bi & 0x0fu));
    if (mac_rar_build(preamble_index, timing_adv, ul_grant, tc_rnti, out + 1, cap - 1) != 8) return -1;
    if (tb_size > 9u) memset(out + 9, 0, tb_size - 9u);
    return (int)tb_size;
}

int mac_rar_build(uint8_t preamble_index, uint16_t timing_adv,
                  uint32_t ul_grant, uint16_t tc_rnti,
                  uint8_t *out, uint32_t cap) {
    if (!out || cap < 8u) return -1;

    /* MAC subPDU subheader, TS 38.321 §6.1.5 Figure 6.1.5-2 -- NOT
     * Figure 6.1.5-1, which is the Backoff Indicator subheader:
     * "A MAC subheader with RAPID consists of three header fields
     * E/T/RAPID as described in Figure 6.1.5-2."
     *   E(1)=0  T(1)=1  RAPID(6)=preamble_index.
     *
     * §6.2.2 fixes the two flags: "The E field is set to 1 to indicate
     * at least another MAC subPDU follows. The E field is set to 0 to
     * indicate that the MAC subPDU including this MAC subheader is the
     * last MAC subPDU in the MAC PDU"; "The T field is set to 0 to
     * indicate the presence of a Backoff Indicator field in the
     * subheader (BI). The T field is set to 1 to indicate the presence
     * of a Random Access Preamble ID field in the subheader (RAPID)".
     * E is written 0 here and OR-ed to 1 by mac_rar_build_multi for
     * every entry but the last. */
    out[0] = (uint8_t)(0x40u | (preamble_index & 0x3Fu));

    /* RAR payload, 7 octets = 56 bits (Figure 6.2.3-1):
     *   R(1)=0 | Timing Advance Command(12) | UL Grant(27) | TC-RNTI(16).
     *
     * TS 38.321 §6.2.3: "The MAC RAR is of fixed size as depicted in
     * Figure 6.2.3-1, and consists of the following fields: - R:
     * Reserved bit, set to 0" ... "- Timing Advance Command: The Timing
     * Advance Command field indicates the index value TA used to control
     * the amount of timing adjustment that the MAC entity has to apply
     * in TS 38.213 [6]. The size of the Timing Advance Command field is
     * 12 bits".
     *
     * FIXED size, so there is no length field and every bit position is
     * load-bearing: assemble MSB-first into a 56-bit word, then
     * serialise big-endian. */
    uint64_t ta = (uint64_t)(timing_adv & 0x0FFFu);   /* 12 bits */
    uint64_t w = (ta << 43) | (((uint64_t)ul_grant & 0x7FFFFFFull) << 16) | (uint64_t)tc_rnti;
    out[1] = (uint8_t)(w >> 48);
    out[2] = (uint8_t)(w >> 40);
    out[3] = (uint8_t)(w >> 32);
    out[4] = (uint8_t)(w >> 24);
    out[5] = (uint8_t)(w >> 16);
    out[6] = (uint8_t)(w >> 8);
    out[7] = (uint8_t)(w);
    return 8;
}
