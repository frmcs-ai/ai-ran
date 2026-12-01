/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_mac_ul.c — byte-vector tests for the UL-SCH TB walker
 * (TS 38.321 §6.1.2) and the BSR buffer-size inverse mappers
 * (§6.1.3.1) that drive UL grant sizing.
 */
#include "mac/mac_codec.h"
#include "mac/mac_entity.h"
#include "mac/mac_lcp.h"
#include "mac/mac_ul.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static void test_demux_single_sdu(void) {
    /* R|F=0|LCID=4, L=3, payload "abc" — same shape mac_dl emits. */
    const uint8_t tb[] = { 0x04, 0x03, 'a', 'b', 'c' };
    struct mac_ul_subpdu sub[4];
    uint32_t n = 0;
    CHECK(mac_ul_demux_tb(tb, sizeof(tb), sub, 4, &n) == 0);
    CHECK(n == 1);
    CHECK(sub[0].lcid == 4);
    CHECK(sub[0].len == 3);
    CHECK(memcmp(sub[0].payload, "abc", 3) == 0);
}

static void test_demux_bsr_then_sdu(void) {
    /* Short BSR CE (LCID 61, fixed 1-octet body: LCG=2 | BS=13)
     * followed by a DTCH subPDU. */
    uint8_t bsr_body[4]; uint32_t bsr_len = 0;
    CHECK(mac_ce_short_bsr_encode(2, 13, bsr_body, sizeof(bsr_body),
                                  &bsr_len) == 0);
    CHECK(bsr_len == 1);

    uint8_t tb[16];
    uint32_t off = 0;
    tb[off++] = 61;            /* R|R|LCID=61 — fixed-size CE subheader */
    tb[off++] = bsr_body[0];
    tb[off++] = 0x05;          /* R|F=0|LCID=5 */
    tb[off++] = 0x02;          /* L=2 */
    tb[off++] = 0xDE;
    tb[off++] = 0xAD;

    struct mac_ul_subpdu sub[4];
    uint32_t n = 0;
    CHECK(mac_ul_demux_tb(tb, off, sub, 4, &n) == 0);
    CHECK(n == 2);
    CHECK(sub[0].lcid == 61);
    CHECK(sub[0].len == 1);
    CHECK(sub[1].lcid == 5);
    CHECK(sub[1].len == 2);

    uint8_t lcg = 0, idx = 0;
    CHECK(mac_ce_short_bsr_decode(sub[0].payload, sub[0].len,
                                  &lcg, &idx) == 0);
    CHECK(lcg == 2);
    CHECK(idx == 13);
}

static void test_demux_long_bsr(void) {
    struct mac_long_bsr b = { .lcg_bitmap = 0x05 }; /* LCG 0 + 2 */
    b.bs_index[0] = 100;
    b.bs_index[2] = 50;
    uint8_t body[16]; uint32_t body_len = 0;
    CHECK(mac_ce_long_bsr_encode(&b, body, sizeof(body), &body_len) == 0);

    uint8_t tb[20];
    uint32_t off = 0;
    tb[off++] = 62;                  /* Long BSR: variable-size CE   */
    tb[off++] = (uint8_t)body_len;   /* F=0, 8-bit L                 */
    memcpy(tb + off, body, body_len);
    off += body_len;

    struct mac_ul_subpdu sub[4];
    uint32_t n = 0;
    CHECK(mac_ul_demux_tb(tb, off, sub, 4, &n) == 0);
    CHECK(n == 1);
    CHECK(sub[0].lcid == 62);

    struct mac_long_bsr back;
    CHECK(mac_ce_long_bsr_decode(sub[0].payload, sub[0].len, &back) == 0);
    CHECK(back.lcg_bitmap == 0x05);
    CHECK(back.bs_index[0] == 100);
    CHECK(back.bs_index[2] == 50);
}

static void test_demux_padding_terminates(void) {
    /* SDU then padding (LCID 63): padding is not reported. */
    const uint8_t tb[] = { 0x01, 0x01, 0x42, 63, 0x00, 0x00 };
    struct mac_ul_subpdu sub[4];
    uint32_t n = 0;
    CHECK(mac_ul_demux_tb(tb, sizeof(tb), sub, 4, &n) == 0);
    CHECK(n == 1);
    CHECK(sub[0].lcid == 1);
}

static void test_demux_malformed(void) {
    struct mac_ul_subpdu sub[4];
    uint32_t n = 0;
    /* Truncated L field. */
    const uint8_t t1[] = { 0x04 };
    CHECK(mac_ul_demux_tb(t1, sizeof(t1), sub, 4, &n) != 0);
    /* Body length overruns the TB. */
    const uint8_t t2[] = { 0x04, 0x09, 'x' };
    CHECK(mac_ul_demux_tb(t2, sizeof(t2), sub, 4, &n) != 0);
    /* R bit set on a variable-size subheader. */
    const uint8_t t3[] = { 0x84, 0x01, 'x' };
    CHECK(mac_ul_demux_tb(t3, sizeof(t3), sub, 4, &n) != 0);
    /* cap too small. */
    const uint8_t t4[] = { 0x01, 0x01, 'x', 0x02, 0x01, 'y' };
    CHECK(mac_ul_demux_tb(t4, sizeof(t4), sub, 1, &n) != 0);
}

static void test_bs_inverse_roundtrip(void) {
    /* Short table: index(bytes(k)) == k for every index. */
    CHECK(mac_lcp_bs_bytes(0) == 0);
    for (uint8_t k = 1; k <= 30; k++) {
        uint32_t bytes = mac_lcp_bs_bytes(k);
        CHECK(bytes > 0);
        CHECK(mac_lcp_bs_index(bytes) == k);
        CHECK(mac_lcp_bs_index(bytes + 1) == (uint8_t)(k == 30 ? 31 : k + 1));
    }
    CHECK(mac_lcp_bs_bytes(31) == 150000u);

    /* Long table: adjacent small indexes can share a rounded
     * threshold, so require value round-trip (index→bytes→index→
     * bytes is stable) and monotonicity rather than exact index
     * equality. */
    CHECK(mac_lcp_bs_bytes_long(0) == 0);
    for (uint32_t k = 1; k <= 254; k++) {
        uint32_t bytes = mac_lcp_bs_bytes_long((uint8_t)k);
        CHECK(bytes >= mac_lcp_bs_bytes_long((uint8_t)(k - 1)));
        uint8_t back = mac_lcp_bs_index_long(bytes);
        CHECK(mac_lcp_bs_bytes_long(back) == bytes);
    }
}

/* Ph 67 - §5.4.5 periodicBSR/retxBSR timer expiry (previously dead
 * code: mac_lcp_tick was never driven; now the L2 worker slot loop
 * calls it per slot). */
static void test_bsr_timers_fire(void) {
    struct mac_lcp_state s;
    mac_lcp_init(&s);
    mac_lcp_config_timers(&s, /*periodic_ms=*/10, /*retx_ms=*/20);
    CHECK(mac_lcp_add_lch(&s, /*lcid=*/4, /*prio=*/4, /*lcg=*/0,
                          /*pbr=*/0, /*bsd=*/0) == 0);
    CHECK(mac_lcp_set_pending(&s, 4, 500) == 0);
    /* Consume the data-arrival regular BSR so only timers remain. */
    mac_lcp_bsr_transmitted(&s, 1000);
    CHECK(s.periodic_bsr_pending == 0 && s.regular_bsr_pending == 0);

    /* First tick anchors; second tick past the periodic deadline
     * fires the periodic BSR (§5.4.5: data still pending). */
    mac_lcp_tick(&s, 1001);
    mac_lcp_tick(&s, 1015);
    CHECK(s.periodic_bsr_pending == 1);
    s.periodic_bsr_pending = 0;

    /* retxBSR-Timer: armed by bsr_sent; expiry with pending data
     * raises a regular BSR. */
    mac_lcp_tick(&s, 1025);
    CHECK(s.regular_bsr_pending == 1);

    /* With no pending data neither timer fires. */
    CHECK(mac_lcp_set_pending(&s, 4, 0) == 0);
    mac_lcp_bsr_transmitted(&s, 1030);
    s.regular_bsr_pending = 0;
    s.periodic_bsr_pending = 0;
    mac_lcp_tick(&s, 1080);
    CHECK(s.periodic_bsr_pending == 0);
    CHECK(s.regular_bsr_pending == 0);
}

/* §5.13: "When a MAC entity receives a MAC PDU ... containing a
 * Reserved LCID or eLCID value, or an LCID or eLCID value the MAC
 * Entity does not support, the MAC entity shall at least: 1> discard
 * the received subPDU and any remaining subPDUs in the MAC PDU."
 *
 * The walker used to assume any codepoint it did not recognise carried
 * an L field, so it read a payload octet as a length and re-framed
 * every following subPDU from the wrong offset. */
static void test_demux_unsupported_lcid_aborts(void) {
    struct mac_ul_subpdu sub[4];
    uint32_t n = 0;

    /* LCID 44 is "Timing Advance Report" in Table 6.2.1-2 and is not
     * implemented here. It must be refused, not length-guessed. */
    const uint8_t t1[] = { 44, 0x02, 0x07 };
    CHECK(mac_ul_demux_tb(t1, sizeof(t1), sub, 4, &n) != 0);

    /* LCID 33/34 are the eLCID escapes; this codec has no eLCID. */
    const uint8_t t2[] = { 34, 0xd0, 0x01, 0x02 };
    CHECK(mac_ul_demux_tb(t2, sizeof(t2), sub, 4, &n) != 0);

    /* A valid subPDU ahead of the unsupported one is still reported;
     * only the offending subPDU and the remainder are discarded. */
    const uint8_t t3[] = { 0x01, 0x01, 'x', 44, 0x00, 0x00 };
    n = 0;
    CHECK(mac_ul_demux_tb(t3, sizeof(t3), sub, 4, &n) != 0);
    CHECK(n == 1);
    CHECK(sub[0].lcid == 1 && sub[0].len == 1);

    /* LCID 53 "Recommended bit rate query" IS implemented, and
     * §6.1.3.20 fixes it at two octets: it must be walked, not
     * refused, and the SDU after it framed correctly. */
    const uint8_t t4[] = { 53, 0xAA, 0xBB, 0x05, 0x02, 0xDE, 0xAD };
    n = 0;
    CHECK(mac_ul_demux_tb(t4, sizeof(t4), sub, 4, &n) == 0);
    CHECK(n == 2);
    CHECK(sub[0].lcid == 53 && sub[0].len == 2);
    CHECK(sub[1].lcid == 5 && sub[1].len == 2);
}

/* §6.1.3.20 / Figure 6.1.3.20-1: the 6-bit Bit Rate field straddles the
 * octet boundary -- one bit in Oct 1, five in Oct 2 above the X and R
 * bits. Writing all six into Oct 2 halved the reported index and set
 * the X (bitRateMultiplier) bit from its LSB. */
static void test_reco_bit_rate_layout(void) {
    uint8_t out[2]; uint32_t len = 0;
    CHECK(mac_ce_reco_bit_rate_encode(/*lcid=*/5, /*is_ul=*/0,
                                      /*bit_rate=*/39, out, sizeof(out),
                                      &len) == 0);
    CHECK(len == 2);
    /* Oct 1 = LCID(6)|UL/DL(1)|BitRate[5] = 000101 0 1 = 0x15
     * Oct 2 = BitRate[4:0](5)|X(1)|R(2)   = 00111 0 00 = 0x38 */
    CHECK(out[0] == 0x15);
    CHECK(out[1] == 0x38);

    uint8_t lcid = 0, br = 0; int is_ul = 1, x = 1;
    CHECK(mac_ce_reco_bit_rate_decode(out, len, &lcid, &is_ul, &br, &x) == 0);
    CHECK(lcid == 5 && is_ul == 0 && br == 39 && x == 0);

    /* Every 6-bit index must survive the round trip, including the ones
     * whose top bit lives in the other octet. */
    for (uint8_t v = 0; v < 64u; v++) {
        CHECK(mac_ce_reco_bit_rate_encode(9, 1, v, out, sizeof(out),
                                          &len) == 0);
        CHECK(mac_ce_reco_bit_rate_decode(out, len, &lcid, &is_ul, &br,
                                          NULL) == 0);
        CHECK(lcid == 9 && is_ul == 1 && br == v);
    }
}

/* §6.1.3.11 gives the Duplication Activation/Deactivation MAC CE (DL
 * codepoint 56) "a fixed size and consists of a single octet containing
 * eight D-fields". That row was missing from the demux length table, so
 * the CE was walked as zero-length and everything after it was framed
 * one octet early. */
struct dl_seen {
    uint32_t n;
    struct { uint8_t lcid; const uint8_t *p; uint32_t len; } e[8];
};
static int dl_cb(void *user, uint8_t lcid, const uint8_t *sdu, uint32_t len) {
    struct dl_seen *s = (struct dl_seen *)user;
    if (s->n >= 8u) return 1;
    s->e[s->n].lcid = lcid;
    s->e[s->n].p    = sdu;
    s->e[s->n].len  = len;
    s->n++;
    return 0;
}
static void test_dl_demux_duplication_ce(void) {
    struct dl_seen seen;
    memset(&seen, 0, sizeof(seen));
    /* [R/LCID=56][bitmap][R/F/LCID=1][L=2][payload] */
    const uint8_t tb[] = { 56, 0xA5, 0x01, 0x02, 0xDE, 0xAD };
    CHECK(mac_pdu_demux(MAC_DIR_DL, tb, sizeof(tb), dl_cb, &seen) == 0);
    CHECK(seen.n == 2);
    CHECK(seen.e[0].lcid == MAC_LCID_DL_DUPLICATION_ACT);
    CHECK(seen.e[0].len == 1 && seen.e[0].p[0] == 0xA5);
    CHECK(seen.e[1].lcid == 1);
    CHECK(seen.e[1].len == 2 && seen.e[1].p[0] == 0xDE);

    /* A DL codepoint this codec does not implement must abort the walk
     * per §5.13 rather than be consumed as zero-length. */
    const uint8_t t2[] = { 50, 0x01, 0x02, 0x03 };   /* 50 = SP SRS Act */
    memset(&seen, 0, sizeof(seen));
    CHECK(mac_pdu_demux(MAC_DIR_DL, t2, sizeof(t2), dl_cb, &seen) != 0);
}

/* §5.4.3.1.3 phase 1: "If the PBR of a logical channel is set to
 * infinity, the MAC entity shall allocate resources for all the data
 * that is available for transmission on the logical channel before
 * meeting the PBR of the lower priority logical channel(s)."
 *
 * TS 38.331 makes kBps0 and infinity two distinct prioritisedBitRate
 * enumerands. When pbr_bytes_ms == 0 meant infinity, a kBps0 channel
 * took the whole grant in phase 1 instead of nothing. */
static void test_pbr_infinity_is_not_kbps0(void) {
    struct mac_lcp_state s;
    mac_lcp_init(&s);
    /* LCH 1 is the HIGHER priority but is configured kBps0. LCH 2 is
     * lower priority with PBR = infinity. */
    CHECK(mac_lcp_add_lch(&s, 1, /*prio=*/1, /*lcg=*/0, /*pbr=*/0,
                          /*bsd=*/0) == 0);
    CHECK(mac_lcp_add_lch(&s, 2, /*prio=*/2, /*lcg=*/0,
                          MAC_LCP_PBR_INFINITY, 0) == 0);
    CHECK(mac_lcp_set_pending(&s, 1, 100) == 0);
    CHECK(mac_lcp_set_pending(&s, 2, 100) == 0);

    struct mac_lcp_alloc a[4];
    uint32_t n = 0;
    CHECK(mac_lcp_allocate(&s, 150, a, 4, &n) == 0);
    /* Phase 1 serves only LCH 2 (infinite PBR); LCH 1 has no tokens and
     * gets its 50 in phase 2. Reading kBps0 as infinity would instead
     * have given LCH 1 all 100 and LCH 2 only 50. */
    CHECK(n == 2);
    CHECK(a[0].lcid == 2 && a[0].bytes == 100);
    CHECK(a[1].lcid == 1 && a[1].bytes == 50);
}

/* §5.4.3.1.3 orders its steps: allocate to channels with Bj > 0,
 * "decrement Bj by the total size of MAC SDUs served to logical channel
 * j above", then "if any resources remain" serve everything "regardless
 * of the value of Bj". The decrement belongs to phase 1 only; phase 2
 * used to charge the bucket as well. */
static void test_phase2_does_not_decrement_bj(void) {
    struct mac_lcp_state s;
    mac_lcp_init(&s);
    CHECK(mac_lcp_add_lch(&s, 4, /*prio=*/1, /*lcg=*/0,
                          /*pbr=*/10u, /*bsd=*/100u) == 0);
    mac_lcp_tick(&s, 1000);          /* anchors last_tick_ms */
    mac_lcp_tick(&s, 1005);          /* +5 ms x 10 B/ms = Bj 50 */
    CHECK(s.lch[0].bj == 50);

    CHECK(mac_lcp_set_pending(&s, 4, 200) == 0);
    struct mac_lcp_alloc a[4];
    uint32_t n = 0;
    CHECK(mac_lcp_allocate(&s, 200, a, 4, &n) == 0);
    CHECK(n == 1 && a[0].lcid == 4 && a[0].bytes == 200);
    /* Phase 1 served 50 (all the tokens there were) and spent them;
     * phase 2 served the other 150 and must leave Bj alone. */
    CHECK(s.lch[0].bj == 0);
}

/* §5.4.3.1 puts "MAC CE for (Extended) BSR" above "data from any
 * Logical Channel", so a Long BSR displaces SDU bytes. The reservation
 * was a flat 3 octets while a Long BSR over two LCGs is 5, so the
 * assembled PDU overran the grant and the whole TB was refused. */
static void test_ul_tb_fits_a_long_bsr(void) {
    struct mac_entity e;
    mac_entity_init(&e, /*ue_id=*/0, /*c_rnti=*/0x4601);
    CHECK(mac_lcp_add_lch(&e.lcp, 1, 1, /*lcg=*/0, 0, 0) == 0);
    CHECK(mac_lcp_add_lch(&e.lcp, 2, 2, /*lcg=*/1, 0, 0) == 0);
    CHECK(mac_lcp_set_pending(&e.lcp, 1, 100) == 0);
    CHECK(mac_lcp_set_pending(&e.lcp, 2, 100) == 0);

    uint8_t sdu1[100], sdu2[100];
    memset(sdu1, 0xA1, sizeof(sdu1));
    memset(sdu2, 0xB2, sizeof(sdu2));
    const uint8_t *by_lcid[32] = {0};
    uint32_t len_by_lcid[32] = {0};
    by_lcid[1] = sdu1; len_by_lcid[1] = sizeof(sdu1);
    by_lcid[2] = sdu2; len_by_lcid[2] = sizeof(sdu2);

    uint8_t tb[64];
    uint32_t tb_len = 0;
    CHECK(mac_entity_build_ul_tb(&e, /*grant=*/40, /*bsr=*/1, /*phr=*/1,
                                 /*ph=*/20, /*p_cmax=*/30,
                                 by_lcid, len_by_lcid,
                                 tb, sizeof(tb), &tb_len) == 0);
    CHECK(tb_len == 40);

    /* Two LCGs have data, so §5.4.5 asks for a Long BSR, and §6.1.2
     * places every UL MAC CE after the SDU subPDUs. Walk the TB and
     * confirm both CEs came out with the right lengths. */
    struct mac_ul_subpdu sub[8];
    uint32_t n = 0;
    CHECK(mac_ul_demux_tb(tb, tb_len, sub, 8, &n) == 0);
    int saw_phr = 0, saw_bsr = 0;
    uint32_t last_sdu = 0;
    for (uint32_t i = 0; i < n; i++) {
        if (sub[i].lcid <= 32u) last_sdu = i;
        if (sub[i].lcid == MAC_LCID_UL_SINGLE_ENTRY_PHR) {
            saw_phr = 1;
            CHECK(sub[i].len == 2);
            CHECK(i > last_sdu);        /* CEs after SDUs, §6.1.2 */
        }
        if (sub[i].lcid == MAC_LCID_UL_LONG_BSR) {
            saw_bsr = 1;
            struct mac_long_bsr b;
            CHECK(mac_ce_long_bsr_decode(sub[i].payload, sub[i].len, &b) == 0);
            CHECK(b.lcg_bitmap == 0x03);
            CHECK(i > last_sdu);
        }
    }
    CHECK(saw_phr && saw_bsr);
}

int main(void) {
    test_demux_single_sdu();
    test_demux_bsr_then_sdu();
    test_demux_long_bsr();
    test_demux_padding_terminates();
    test_demux_malformed();
    test_demux_unsupported_lcid_aborts();
    test_reco_bit_rate_layout();
    test_dl_demux_duplication_ce();
    test_bs_inverse_roundtrip();
    test_bsr_timers_fire();
    test_pbr_infinity_is_not_kbps0();
    test_phase2_does_not_decrement_bj();
    test_ul_tb_fits_a_long_bsr();
    printf("test_mac_ul: all tests passed\n");
    return 0;
}
