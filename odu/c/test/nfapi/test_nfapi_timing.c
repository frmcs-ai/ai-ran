/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_nfapi_timing.c — byte-vector tests for the P7 slot-timing
 * model (SCF 222 §3.4): slot arithmetic across the SFN wrap, the
 * DL/UL window verdicts, the k2 floor, and the SRS.ind codec
 * round-trip.
 */
#include "nfapi/nfapi_p7.h"
#include "nfapi/nfapi_timing.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static void test_clock_arithmetic(void) {
    struct nfapi_timing t;
    struct nfapi_timing_cfg cfg = { .mu = 1 }; /* 20 slots/frame, 500 µs */
    cfg.ahead_max = 8;
    cfg.ul_k2_min = 1;
    CHECK(nfapi_timing_init(&t, &cfg, 1000000) == 0);

    CHECK(t.slots_per_frame == 20);
    CHECK(t.slot_us == 500);
    CHECK(t.period == 1024u * 20u);

    CHECK(nfapi_timing_now_slot(&t, 1000000) == 0);
    CHECK(nfapi_timing_now_slot(&t, 1000499) == 0);
    CHECK(nfapi_timing_now_slot(&t, 1000500) == 1);
    CHECK(nfapi_timing_now_slot(&t, 1000000 + 500u * 20u) == 20);

    uint16_t sfn = 0, slot = 0;
    nfapi_timing_sfn_slot(&t, 0, &sfn, &slot);
    CHECK(sfn == 0 && slot == 0);
    nfapi_timing_sfn_slot(&t, 20, &sfn, &slot);
    CHECK(sfn == 1 && slot == 0);
    nfapi_timing_sfn_slot(&t, 20479, &sfn, &slot);
    CHECK(sfn == 1023 && slot == 19);
    /* Absolute slots keep counting; on-air pair wraps. */
    nfapi_timing_sfn_slot(&t, 20480, &sfn, &slot);
    CHECK(sfn == 0 && slot == 0);

    /* Slot start times. */
    CHECK(nfapi_timing_slot_start_us(&t, 0) == 1000000);
    CHECK(nfapi_timing_slot_start_us(&t, 3) == 1001500);
}

static void test_delta_and_wrap(void) {
    struct nfapi_timing t;
    struct nfapi_timing_cfg cfg = { .mu = 1 };
    cfg.ahead_max = 8;
    cfg.ul_k2_min = 1;
    CHECK(nfapi_timing_init(&t, &cfg, 0) == 0);

    /* now at SFN 10, slot 5 → abs 205. */
    uint64_t now = 205;
    CHECK(nfapi_timing_delta(&t, now, 10, 5) == 0);
    CHECK(nfapi_timing_delta(&t, now, 10, 8) == 3);
    CHECK(nfapi_timing_delta(&t, now, 11, 5) == 20);
    CHECK(nfapi_timing_delta(&t, now, 10, 2) == -3);

    /* SFN wrap: now at SFN 1023 slot 19 (abs 20479); target SFN 0
     * slot 1 is 2 slots AHEAD across the wrap, not 20478 behind. */
    now = 20479;
    CHECK(nfapi_timing_delta(&t, now, 0, 1) == 2);
    /* And SFN 1023 slot 17 is 2 behind. */
    CHECK(nfapi_timing_delta(&t, now, 1023, 17) == -2);
}

static void test_window_verdicts(void) {
    struct nfapi_timing t;
    struct nfapi_timing_cfg cfg = { .mu = 1, .ahead_max = 8, .ul_k2_min = 2 };
    CHECK(nfapi_timing_init(&t, &cfg, 0) == 0);
    uint64_t now = 205; /* SFN 10, slot 5 */

    /* DL: current slot OK, past late, beyond depth early. */
    CHECK(nfapi_timing_check_dl(&t, now, 10, 5) == NFAPI_TIMING_OK);
    CHECK(nfapi_timing_check_dl(&t, now, 10, 13) == NFAPI_TIMING_OK);
    CHECK(nfapi_timing_check_dl(&t, now, 10, 4) == NFAPI_TIMING_LATE);
    CHECK(nfapi_timing_check_dl(&t, now, 10, 14) == NFAPI_TIMING_EARLY);

    /* UL: k2 floor applies on top of the window. */
    CHECK(nfapi_timing_check_ul(&t, now, 10, 5) == NFAPI_TIMING_K2_VIOL);
    CHECK(nfapi_timing_check_ul(&t, now, 10, 6) == NFAPI_TIMING_K2_VIOL);
    CHECK(nfapi_timing_check_ul(&t, now, 10, 7) == NFAPI_TIMING_OK);
    CHECK(nfapi_timing_check_ul(&t, now, 10, 4) == NFAPI_TIMING_LATE);
    CHECK(nfapi_timing_check_ul(&t, now, 10, 14) == NFAPI_TIMING_EARLY);
}

static void test_invalid_config_rejected(void) {
    struct nfapi_timing t;
    struct nfapi_timing_cfg valid = { .mu = 1, .ahead_max = 8, .ul_k2_min = 0 };
    CHECK(nfapi_timing_init(&t, &valid, 0) == 0);
    CHECK(t.cfg.ul_k2_min == 0);
    CHECK(nfapi_timing_init(NULL, &valid, 0) != 0);
    CHECK(nfapi_timing_init(&t, NULL, 0) != 0);
    CHECK(t.period == 0);
    struct nfapi_timing_cfg bad_mu = { .mu = 9, .ahead_max = 8 };
    CHECK(nfapi_timing_init(&t, &bad_mu, 0) != 0);
    struct nfapi_timing_cfg zero_window = { .mu = 1 };
    CHECK(nfapi_timing_init(&t, &zero_window, 0) != 0);
    struct nfapi_timing_cfg bad_k2 = { .mu = 1, .ahead_max = 4, .ul_k2_min = 5 };
    CHECK(nfapi_timing_init(&t, &bad_k2, 0) != 0);
}

static void test_srs_ind_roundtrip(void) {
    const uint8_t report[] = { 0xDE, 0xAD, 0xBE, 0xEF };
    struct nfapi_srs_ind in = { .sfn = 512, .slot = 7, .n_pdus = 2 };
    in.pdus[0] = (struct nfapi_srs_pdu){
        .handle = 0xCAFE0001, .rnti = 0x4601, .timing_adv = 12,
        .num_symbols = 1, .wide_band_snr = 200,
        .num_reported_symbols = 1,
        .report_len = sizeof(report), .report = report,
    };
    in.pdus[1] = (struct nfapi_srs_pdu){
        .handle = 0xCAFE0002, .rnti = 0x4602, .timing_adv = 0xFFFF,
        .num_symbols = 4, .wide_band_snr = 0xFF,
        .num_reported_symbols = 0,
        .report_len = 0, .report = NULL,
    };

    uint8_t frame[256]; uint32_t frame_len = 0;
    CHECK(nfapi_srs_ind_encode(1, &in, frame, sizeof(frame), &frame_len) == 0);

    struct nfapi_hdr h;
    CHECK(nfapi_hdr_decode(frame, frame_len, &h) == 0);
    CHECK(h.msg_id == NFAPI_MSG_SRS_IND);
    CHECK(h.message_length == frame_len);

    struct nfapi_srs_ind out;
    CHECK(nfapi_srs_ind_decode(frame + NFAPI_HDR_LEN,
                               frame_len - NFAPI_HDR_LEN, &out) == 0);
    CHECK(out.sfn == 512 && out.slot == 7 && out.n_pdus == 2);
    CHECK(out.pdus[0].handle == 0xCAFE0001);
    CHECK(out.pdus[0].rnti == 0x4601);
    CHECK(out.pdus[0].timing_adv == 12);
    CHECK(out.pdus[0].wide_band_snr == 200);
    CHECK(out.pdus[0].report_len == sizeof(report));
    CHECK(memcmp(out.pdus[0].report, report, sizeof(report)) == 0);
    CHECK(out.pdus[1].handle == 0xCAFE0002);
    CHECK(out.pdus[1].timing_adv == 0xFFFF);
    CHECK(out.pdus[1].report_len == 0);
    CHECK(out.pdus[1].report == NULL);

    /* Truncated frame must be rejected, not over-read. */
    struct nfapi_srs_ind bad;
    CHECK(nfapi_srs_ind_decode(frame + NFAPI_HDR_LEN,
                               frame_len - NFAPI_HDR_LEN - 3, &bad) != 0);
}

int main(void) {
    test_clock_arithmetic();
    test_delta_and_wrap();
    test_window_verdicts();
    test_invalid_config_rejected();
    test_srs_ind_roundtrip();
    printf("test_nfapi_timing: all tests passed\n");
    return 0;
}
