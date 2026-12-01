/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_rlc_modes.c — byte-vector tests for the unified RLC entity
 * (TS 38.322): UM round-trip with segmentation, AM round-trip with
 * STATUS + retransmission, and TX data-volume accounting (§5.5).
 */
#include "rlc/rlc_entity.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static struct rlc_entity *make_um(void) {
    struct rlc_entity_config cfg = {0};
    cfg.mode = RLC_MODE_UM;
    cfg.um.sn_size = RLC_UM_SN12;
    cfg.um.t_reassembly_ms = 50;
    struct rlc_entity *e = rlc_entity_establish(&cfg);
    CHECK(e != NULL);
    return e;
}

static struct rlc_entity *make_am(void) {
    struct rlc_entity_config cfg = {0};
    cfg.mode = RLC_MODE_AM;
    cfg.am.sn_size = RLC_AM_SN12;
    cfg.am.t_reassembly_ms = 50;
    cfg.am.t_poll_retransmit_ms = 100;
    cfg.am.t_status_prohibit_ms = 0;
    cfg.am.poll_pdu = 1; /* poll on every PDU — deterministic tests */
    struct rlc_entity *e = rlc_entity_establish(&cfg);
    CHECK(e != NULL);
    return e;
}

/* TS 38.331 includes ms0 in t-Reassembly. It means that a started timer
 * expires immediately; it is not an absent timer and must not make entity
 * establishment fail. The local config validator accepts the same domain. */
static void test_t_reassembly_ms0_establishes(void) {
    struct rlc_entity_config um = {0};
    um.mode = RLC_MODE_UM;
    um.um.sn_size = RLC_UM_SN12;
    um.um.t_reassembly_ms = 0;
    struct rlc_entity *um_e = rlc_entity_establish(&um);
    CHECK(um_e != NULL);
    rlc_entity_release(um_e);

    struct rlc_entity_config am = {0};
    am.mode = RLC_MODE_AM;
    am.am.sn_size = RLC_AM_SN12;
    am.am.t_reassembly_ms = 0;
    am.am.t_poll_retransmit_ms = 5;
    am.am.max_retx_threshold = 1;
    struct rlc_entity *am_e = rlc_entity_establish(&am);
    CHECK(am_e != NULL);
    rlc_entity_release(am_e);
}

static void test_um_roundtrip_whole(void) {
    struct rlc_entity *tx = make_um();
    struct rlc_entity *rx = make_um();

    const uint8_t sdu[] = "the quick brown fox jumps over the lazy gNB";
    uint8_t pdu[256]; uint32_t pdu_len = 0, consumed = 0; int last = 0;
    CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), 0, sizeof(pdu),
                                 pdu, sizeof(pdu), &pdu_len,
                                 &consumed, &last) == 0);
    CHECK(last == 1);
    CHECK(consumed == sizeof(sdu));

    struct rlc_delivered_sdu out[4];
    uint32_t n = 0; int st = 0;
    CHECK(rlc_entity_rx_push(rx, 0, pdu, pdu_len, out, 4, &n, &st) == 0);
    CHECK(n == 1);
    CHECK(out[0].len == sizeof(sdu));
    CHECK(memcmp(out[0].sdu, sdu, sizeof(sdu)) == 0);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

static void test_um_segmentation(void) {
    struct rlc_entity *tx = make_um();
    struct rlc_entity *rx = make_um();

    uint8_t sdu[600];
    for (uint32_t i = 0; i < sizeof(sdu); i++) sdu[i] = (uint8_t)(i * 7);

    /* Feed segments of ≤128 bytes (MAC-grant-sized) until consumed —
     * the §5.2.2 segmentation path the slot scheduler exercises. */
    uint32_t offset = 0;
    int last = 0;
    uint32_t n_total = 0;
    struct rlc_delivered_sdu out[4];
    while (!last) {
        uint8_t pdu[160]; uint32_t pdu_len = 0, consumed = 0;
        CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), offset, 128,
                                     pdu, sizeof(pdu), &pdu_len,
                                     &consumed, &last) == 0);
        CHECK(pdu_len > 0 && pdu_len <= 128);
        CHECK(consumed > 0);
        offset += consumed;

        uint32_t n = 0; int st = 0;
        CHECK(rlc_entity_rx_push(rx, 0, pdu, pdu_len, out, 4, &n, &st) == 0);
        n_total += n;
    }
    CHECK(offset == sizeof(sdu));
    CHECK(n_total == 1); /* one reassembled SDU */
    CHECK(out[0].len == sizeof(sdu));
    CHECK(memcmp(out[0].sdu, sdu, sizeof(sdu)) == 0);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* TS 38.322 §5.2.2.2.3 middle-gap reassembly: a partially-received SDU
 * whose first AND last segments arrived but with a hole in the middle
 * must still start t-Reassembly, so its expiry discards the SDU and the
 * receiver advances. The old first/last-only check treated
 * first+last-present as complete and never started the timer — the
 * receiver deadlocked on that SN. */
static void test_um_middle_gap_recovers(void) {
    struct rlc_entity *tx = make_um();
    struct rlc_entity *rx = make_um();

    uint8_t sdu[600];
    for (uint32_t i = 0; i < sizeof(sdu); i++) sdu[i] = (uint8_t)(i * 3);

    /* Form SN=0 segments; deliver the first and the last, drop a middle
     * one → a byte hole with both ends present. */
    uint8_t seg[3][256];
    uint32_t seglen[3] = {0,0,0}, consumed = 0;
    uint32_t offset = 0;
    int last = 0;
    for (int i = 0; i < 3 && !last; i++) {
        CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), offset, 200,
                                     seg[i], sizeof(seg[i]), &seglen[i],
                                     &consumed, &last) == 0);
        offset += consumed;
    }
    struct rlc_delivered_sdu out[4];
    uint32_t n = 0; int st = 0;
    /* first + last of SN=0, middle dropped. */
    CHECK(rlc_entity_rx_push(rx, 0, seg[0], seglen[0], out, 4, &n, &st) == 0);
    CHECK(n == 0);
    CHECK(rlc_entity_rx_push(rx, 0, seg[2], seglen[2], out, 4, &n, &st) == 0);
    CHECK(n == 0); /* SN=0 still incomplete (middle hole) */

    /* A whole SN=1 arrives; then time passes beyond t-Reassembly. The
     * stuck SN=0 must be discarded and SN=1 delivered. */
    uint8_t whole[256]; uint32_t wl = 0, wc = 0; int wlast = 0;
    const uint8_t sdu1[] = "second SDU after the gap";
    CHECK(rlc_entity_tx_form_pdu(tx, 1, sdu1, sizeof(sdu1), 0, sizeof(whole),
                                 whole, sizeof(whole), &wl, &wc, &wlast) == 0);
    CHECK(rlc_entity_rx_push(rx, 10, whole, wl, out, 4, &n, &st) == 0);
    /* Drive the reassembly timer past its 50 ms deadline. */
    uint32_t got1 = n;
    CHECK(rlc_entity_rx_push(rx, 100, whole, wl, out, 4, &n, &st) == 0);
    got1 += n;
    CHECK(got1 >= 1); /* SN=1 delivered — receiver did NOT deadlock */

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* TS 38.322 §5.2.2.2.2: "else if (RX_Next_Highest - UM_Window_Size) <=
 * SN < RX_Next_Reassembly: discard the received UMD PDU."
 *
 * This is the check that RX_Next_Reassembly is still a real cursor after
 * an ordinary exchange. §5.2.2.2.3 puts the "set RX_Next_Reassembly to
 * the SN of the first SN >= (RX_Next_Highest - UM_Window_Size)..." snap
 * under "else if x falls outside of the reassembly window", i.e. only
 * where the arriving PDU did not complete its SDU. Run unconditionally
 * it fires on a healthy receiver — once everything is delivered
 * RX_Next_Reassembly equals RX_Next_Highest, which the half-open window
 * of §5.2.2.2.1 ("(RX_Next_Highest - UM_Window_Size) <= SN <
 * RX_Next_Highest") places outside itself — and throws the cursor a
 * whole UM_Window_Size backwards. From there the discard above can never
 * fire, which is what this test detects: a replayed SDU comes straight
 * back out of the receiver. */
static void test_um_replay_below_reassembly_discarded(void) {
    struct rlc_entity *tx = make_um();
    struct rlc_entity *rx = make_um();

    uint8_t sdu[600];
    for (uint32_t i = 0; i < sizeof(sdu); i++) sdu[i] = (uint8_t)(i * 5);

    /* Two segmented SDUs (SN 0 and SN 1). */
    uint8_t seg[2][4][256];
    uint32_t seglen[2][4] = {{0}}, nseg[2] = {0, 0};
    for (uint32_t s = 0; s < 2; s++) {
        uint32_t offset = 0; int last = 0;
        while (!last && nseg[s] < 4) {
            uint32_t consumed = 0;
            CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), offset, 200,
                                         seg[s][nseg[s]], 256,
                                         &seglen[s][nseg[s]],
                                         &consumed, &last) == 0);
            offset += consumed;
            nseg[s]++;
        }
        CHECK(last == 1);
    }

    struct rlc_delivered_sdu out[4];
    uint32_t n = 0, total = 0; int st = 0;
    for (uint32_t s = 0; s < 2; s++) {
        for (uint32_t i = 0; i < nseg[s]; i++) {
            CHECK(rlc_entity_rx_push(rx, 0, seg[s][i], seglen[s][i],
                                     out, 4, &n, &st) == 0);
            total += n;
        }
    }
    CHECK(total == 2);

    /* Replay SN=0 in full. Its SN now sits below RX_Next_Reassembly and
     * at or above the window's lower edge, so every one of its PDUs must
     * be discarded and nothing delivered a second time. */
    for (uint32_t i = 0; i < nseg[0]; i++) {
        CHECK(rlc_entity_rx_push(rx, 0, seg[0][i], seglen[0][i],
                                 out, 4, &n, &st) == 0);
        CHECK(n == 0);
    }

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* TS 38.322 §7.1: RX_Next_Reassembly "holds the value of the earliest SN
 * that is still considered for reassembly", and §5.2.2.2.3 moves it to
 * "the SN of the first SN > current RX_Next_Reassembly that has not been
 * reassembled and delivered to upper layer". Answering that question
 * needs a record of which SNs have been delivered, and the record has to
 * be retired as the cursor passes: a 6 bit SN wraps every 64 segmented
 * SDUs (§7.1, "values from 0 to 63 for 6 bit SN"), and a record left
 * standing reads as "already delivered" the next time round for an SDU
 * of which nothing has arrived. Two full rounds of the SN space, with
 * one out-of-order pair to leave a record behind the cursor. */
static void test_um_sn_wrap_keeps_delivering(void) {
    struct rlc_entity_config cfg = {0};
    cfg.mode = RLC_MODE_UM;
    cfg.um.sn_size = RLC_UM_SN6;
    cfg.um.t_reassembly_ms = 1000000;   /* never expires in this test */
    struct rlc_entity *tx = rlc_entity_establish(&cfg);
    struct rlc_entity *rx = rlc_entity_establish(&cfg);
    CHECK(tx && rx);

    /* Each SDU is 300 bytes against a 200-byte grant, so every one is
     * segmented and therefore consumes an SN (§6.2.3.3: "For RLC UM, the
     * sequence number is incremented by one for every segmented RLC
     * SDU"). */
    uint8_t seg[2][256]; uint32_t seglen[2];
    uint8_t prev[2][256]; uint32_t prevlen[2];
    struct rlc_delivered_sdu out[8];
    uint32_t n = 0, total = 0, wrong = 0; int st = 0;

    for (uint32_t k = 0; k < 128; k++) {
        uint8_t sdu[300]; memset(sdu, (int)(k & 0xFF), sizeof(sdu));
        uint32_t offset = 0; int last = 0;
        for (uint32_t i = 0; i < 2; i++) {
            uint32_t consumed = 0;
            CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), offset, 200,
                                         seg[i], sizeof(seg[i]), &seglen[i],
                                         &consumed, &last) == 0);
            offset += consumed;
        }
        CHECK(last == 1);

        /* SN=0 is held back and replayed after SN=1, so SN=1's delivery
         * record is written while the cursor still points at SN=0. */
        if (k == 0) {
            memcpy(prev, seg, sizeof(seg));
            prevlen[0] = seglen[0]; prevlen[1] = seglen[1];
            continue;
        }
        for (uint32_t i = 0; i < 2; i++) {
            CHECK(rlc_entity_rx_push(rx, 0, seg[i], seglen[i],
                                     out, 8, &n, &st) == 0);
            for (uint32_t j = 0; j < n; j++) {
                if (out[j].len != 300u || out[j].sdu[0] != (uint8_t)(k & 0xFF)) {
                    wrong++;
                }
            }
            total += n;
        }
        if (k == 1) {
            for (uint32_t i = 0; i < 2; i++) {
                CHECK(rlc_entity_rx_push(rx, 0, prev[i], prevlen[i],
                                         out, 8, &n, &st) == 0);
                for (uint32_t j = 0; j < n; j++) {
                    if (out[j].len != 300u || out[j].sdu[0] != 0u) wrong++;
                }
                total += n;
            }
        }
    }
    CHECK(total == 128);
    CHECK(wrong == 0);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* TS 38.322 §5.2.3.2.3: "if all bytes of the RLC SDU with SN = x are
 * received: reassemble the RLC SDU from AMD PDU(s) with SN = x, remove
 * RLC headers when doing so and deliver the reassembled RLC SDU to upper
 * layer" — with no condition on x. Only the RX_Highest_Status and
 * RX_Next updates nested under that bullet are conditional. §4.2.1.3.3
 * says the same from the other end: the receiving side shall "reassemble
 * RLC SDUs from the received AMD PDUs and deliver the RLC SDUs to upper
 * layer as soon as they are available". Gating delivery on x = RX_Next
 * made AM an in-order channel; in NR the reordering is PDCP's. */
static void test_am_delivers_out_of_order(void) {
    struct rlc_entity *tx = make_am();
    struct rlc_entity *rx = make_am();

    uint8_t pdus[3][128]; uint32_t pdu_lens[3];
    for (uint32_t i = 0; i < 3; i++) {
        uint8_t sdu[32];
        memset(sdu, (int)(0x20 + i), sizeof(sdu));
        uint32_t consumed = 0; int last = 0;
        CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), 0,
                                     sizeof(pdus[i]), pdus[i],
                                     sizeof(pdus[i]), &pdu_lens[i],
                                     &consumed, &last) == 0);
        CHECK(last == 1);
    }

    struct rlc_delivered_sdu out[4];
    uint32_t n = 0; int st = 0;

    /* SN=0 never arrives. SN=1 and SN=2 are complete on arrival and each
     * must surface immediately. */
    CHECK(rlc_entity_rx_push(rx, 0, pdus[1], pdu_lens[1], out, 4, &n, &st) == 0);
    CHECK(n == 1);
    CHECK(out[0].sdu[0] == 0x21);
    CHECK(rlc_entity_rx_push(rx, 0, pdus[2], pdu_lens[2], out, 4, &n, &st) == 0);
    CHECK(n == 1);
    CHECK(out[0].sdu[0] == 0x22);

    /* And the gap-filler is delivered exactly once, not alongside second
     * copies of SN=1 and SN=2. */
    CHECK(rlc_entity_rx_push(rx, 0, pdus[0], pdu_lens[0], out, 4, &n, &st) == 0);
    CHECK(n == 1);
    CHECK(out[0].sdu[0] == 0x20);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* TS 38.322 §5.3.4 builds a STATUS report "starting with SN = RX_Next up
 * to the point where the resulting STATUS PDU still fits to the total
 * size of RLC PDU(s) indicated by lower layer". A grant too small for
 * every NACK must therefore yield a shorter report, not no report:
 * failing the build leaves the peer's ARQ with nothing to act on. */
static void test_am_status_fits_small_grant(void) {
    struct rlc_entity *tx = make_am();
    struct rlc_entity *rx = make_am();

    /* SDUs 0..9 formed; only the even ones are delivered, so the
     * receiver has five separate one-SDU holes to report. */
    struct rlc_delivered_sdu out[8];
    uint32_t n = 0; int st = 0;
    for (uint32_t i = 0; i < 10; i++) {
        uint8_t sdu[16], pdu[64];
        uint32_t pdu_len = 0, consumed = 0; int last = 0;
        memset(sdu, (int)(0x30 + i), sizeof(sdu));
        CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), 0, sizeof(pdu),
                                     pdu, sizeof(pdu), &pdu_len,
                                     &consumed, &last) == 0);
        if (i % 2 == 0) {
            CHECK(rlc_entity_rx_push(rx, 0, pdu, pdu_len,
                                     out, 8, &n, &st) == 0);
        }
    }
    /* t-Reassembly expiry moves RX_Highest_Status past the holes. */
    CHECK(rlc_entity_tick(rx, 500, out, 8, &n, &st) == 0);

    /* The header is 3 bytes and a 12-bit-SN NACK 2 more, so 7 bytes
     * carries the header and two NACKs and cannot carry a third. */
    uint8_t status[7]; uint32_t status_len = 0;
    CHECK(rlc_entity_build_status(rx, 500, status, sizeof(status),
                                  &status_len) == 0);
    CHECK(status_len > 0 && status_len <= sizeof(status));

    /* A truncated report still has to be honest: fed back, it may only
     * free SDUs the receiver actually holds. SN=1 was never delivered,
     * so it must not come back positively acknowledged. */
    int rlf = 0;
    uint32_t delivered[16], n_delivered = 0;
    CHECK(rlc_entity_rx_status(tx, 0, status, status_len,
                               delivered, 16, &n_delivered, &rlf) == 0);
    for (uint32_t i = 0; i < n_delivered; i++) CHECK(delivered[i] != 1u);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* TS 38.322 §5.3.4, polling trigger: "When an AMD PDU with SN = x and
 * the P field set to "1" is received from lower layer, the receiving
 * side of an AM RLC entity shall: ... else: delay triggering the STATUS
 * report until x < RX_Highest_Status or x >= RX_Next + AM_Window_Size."
 *
 * "Delay" is not "discard". A poll that arrives above RX_Highest_Status
 * has to be answered once the gap below it closes, even though the PDU
 * that closes it carries no poll of its own. */
static void test_am_delayed_poll_fires_when_gap_closes(void) {
    struct rlc_entity *rx = make_am();

    uint8_t body[16]; memset(body, 0x77, sizeof(body));
    uint8_t pdu[64]; uint32_t pdu_len = 0;

    struct rlc_delivered_sdu out[4];
    uint32_t n = 0; int st = 0;

    /* SN=1 with P=1 while SN=0 is still missing: x = RX_Highest_Status,
     * so the report is owed but not yet due. */
    struct rlc_am_hdr h = {0};
    h.dc = 1; h.p = 1; h.si = RLC_SI_COMPLETE; h.sn = 1;
    CHECK(rlc_amd_encode(RLC_AM_SN12, &h, body, sizeof(body),
                         pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(rlc_entity_rx_push(rx, 0, pdu, pdu_len, out, 4, &n, &st) == 0);
    CHECK(st == 0);

    /* SN=0 closes the gap and carries NO poll. RX_Highest_Status moves
     * past SN=1, so the delayed report is now due. */
    h.p = 0; h.sn = 0;
    CHECK(rlc_amd_encode(RLC_AM_SN12, &h, body, sizeof(body),
                         pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(rlc_entity_rx_push(rx, 0, pdu, pdu_len, out, 4, &n, &st) == 0);
    CHECK(st == 1);

    rlc_entity_release(rx);
}

static void test_am_roundtrip_status_retx(void) {
    struct rlc_entity *tx = make_am();
    struct rlc_entity *rx = make_am();

    /* SDU 0 delivered; SDU 1's PDU is "lost"; SDU 2 delivered —
     * creating the reception gap that drives a NACKing STATUS. */
    uint8_t pdus[3][128]; uint32_t pdu_lens[3];
    for (uint32_t i = 0; i < 3; i++) {
        uint8_t sdu[32];
        memset(sdu, (int)(0x10 + i), sizeof(sdu));
        uint32_t consumed = 0; int last = 0;
        CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), 0,
                                     sizeof(pdus[i]), pdus[i],
                                     sizeof(pdus[i]), &pdu_lens[i],
                                     &consumed, &last) == 0);
        CHECK(last == 1);
    }
    /* TS 38.322 §5.5 counts three things: "RLC SDUs and RLC SDU
     * segments that have not yet been included in an RLC data PDU; RLC
     * data PDUs that are pending for initial transmission; RLC data
     * PDUs that are pending for retransmission (RLC AM)."
     *
     * All three PDUs have been formed and handed down, and none has
     * been NACKed yet, so every one of them is in none of those three
     * categories and the volume is zero. This assertion used to read
     * "> 0" on the strength of the SDUs being un-ACKed -- awaiting an
     * acknowledgement is not on the list, and counting it reported the
     * whole outstanding AM window to MAC as buffered data. */
    CHECK(rlc_entity_tx_data_volume(tx) == 0);

    struct rlc_delivered_sdu out[4];
    uint32_t n = 0; int st = 0;
    CHECK(rlc_entity_rx_push(rx, 0, pdus[0], pdu_lens[0], out, 4, &n, &st) == 0);
    CHECK(n == 1);
    /* Skip pdus[1]; deliver pdus[2] at t=10 → gap at SN 1 starts
     * t-Reassembly (§5.2.3.2.3). */
    CHECK(rlc_entity_rx_push(rx, 10, pdus[2], pdu_lens[2], out, 4, &n, &st) == 0);

    /* t-Reassembly expiry (§5.2.3.2.4) advances RX_Highest_Status
     * past the gap and triggers the §5.3.4 STATUS report. */
    CHECK(rlc_entity_tick(rx, 200, out, 4, &n, &st) == 0);
    CHECK(st == 1);

    uint8_t status[128]; uint32_t status_len = 0;
    CHECK(rlc_entity_build_status(rx, 200, status, sizeof(status),
                                  &status_len) == 0);
    CHECK(status_len > 0);

    /* Feed the STATUS back: SN 1 must queue for retransmission. */
    int rlf = 0;
    CHECK(rlc_entity_rx_status(tx, 0, status, status_len,
                               NULL, 0, NULL, &rlf) == 0);
    CHECK(rlf == 0);
    /* Now the third §5.5 bullet is live: SN 1 is "pending for
     * retransmission (RLC AM)", so it -- and only it -- is data volume
     * again. This is the transition the old ">0"-after-forming
     * assertion could never distinguish, because it was already true. */
    CHECK(rlc_entity_tx_data_volume(tx) > 0);

    /* sdu=NULL serves only the retx queue (§5.2.3.1.1 priority). */
    uint8_t retx[128]; uint32_t retx_len = 0, consumed = 0; int last = 0;
    CHECK(rlc_entity_tx_form_pdu(tx, 0, NULL, 0, 0, sizeof(retx),
                                 retx, sizeof(retx), &retx_len,
                                 &consumed, &last) == 0);
    CHECK(retx_len > 0);

    /* Deliver the retransmission — the gap closes, SDU 1 surfaces. */
    CHECK(rlc_entity_rx_push(rx, 0, retx, retx_len, out, 4, &n, &st) == 0);
    CHECK(n >= 1);
    int found = 0;
    for (uint32_t i = 0; i < n; i++) {
        if (out[i].len == 32 && out[i].sdu[0] == 0x11) found = 1;
    }
    CHECK(found);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

/* Submission, not acknowledgement, is what empties the §5.5 TX data
 * volume -- an RLC data PDU that has been handed to lower layers is
 * neither "pending for initial transmission" nor "pending for
 * retransmission". This test used to assert the volume was non-zero
 * between forming the PDU and receiving the ACK, which is the
 * over-count §5.5 does not license. */
static void test_am_data_volume_empties_on_submission(void) {
    struct rlc_entity *tx = make_am();
    struct rlc_entity *rx = make_am();

    uint8_t sdu[64]; memset(sdu, 0x5A, sizeof(sdu));
    uint8_t pdu[128]; uint32_t pdu_len = 0, consumed = 0; int last = 0;
    CHECK(rlc_entity_tx_form_pdu(tx, 0, sdu, sizeof(sdu), 0, sizeof(pdu),
                                 pdu, sizeof(pdu), &pdu_len,
                                 &consumed, &last) == 0);
    CHECK(rlc_entity_tx_data_volume(tx) == 0);

    struct rlc_delivered_sdu out[4];
    uint32_t n = 0; int st = 0;
    CHECK(rlc_entity_rx_push(rx, 0, pdu, pdu_len, out, 4, &n, &st) == 0);
    uint8_t status[64]; uint32_t status_len = 0;
    CHECK(rlc_entity_build_status(rx, 0, status, sizeof(status),
                                  &status_len) == 0);
    int rlf = 0;
    CHECK(rlc_entity_rx_status(tx, 0, status, status_len,
                               NULL, 0, NULL, &rlf) == 0);
    /* And it stays empty: the ACK removes the slot, which cannot make
     * a volume that was already zero go anywhere else. */
    CHECK(rlc_entity_tx_data_volume(tx) == 0);

    rlc_entity_release(tx);
    rlc_entity_release(rx);
}

int main(void) {
    test_t_reassembly_ms0_establishes();
    test_um_roundtrip_whole();
    test_um_segmentation();
    test_um_middle_gap_recovers();
    test_um_replay_below_reassembly_discarded();
    test_um_sn_wrap_keeps_delivering();
    test_am_delivers_out_of_order();
    test_am_status_fits_small_grant();
    test_am_delayed_poll_fires_when_gap_closes();
    test_am_roundtrip_status_retx();
    test_am_data_volume_empties_on_submission();
    printf("test_rlc_modes: all tests passed\n");
    return 0;
}
