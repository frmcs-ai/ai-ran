/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_si.c — BCCH Other-SI windows (local TS 38.331
 * v19.3.0 §5.2.2.3.2).
 */
#include "sched/gnb_si_store.h"

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static struct gnb_si_schedule si_schedule(uint16_t periodicity_rf,
                                                  uint16_t window_position,
                                                  uint16_t window_length_slots,
                                                  uint16_t slots_per_frame) {
    const struct gnb_si_schedule s = {
        .periodicity_rf = periodicity_rf,
        .window_position = window_position,
        .window_length_slots = window_length_slots,
        .slots_per_frame = slots_per_frame,
    };
    return s;
}

static void test_si_window_formula(void) {
    const struct gnb_si_schedule schedule = si_schedule(16, 6, 5, 20);
    const uint8_t sib2[] = "sib2-payload";
    uint8_t type = 0;
    uint8_t out[64];

    gnb_si_init();
    CHECK(gnb_si_schedule_is_valid(&schedule));
    CHECK(gnb_si_set(2, sib2, sizeof(sib2)) == 0);
    CHECK(gnb_si_schedule_set(2, &schedule) == 0);
    CHECK(gnb_si_enable(2, 1) == 0);

    /* x=(6-1)*5=25: with N=20 the window starts at SFN mod 16
     * equal to 1, slot 5. The SI type number is not a slot offset. */
    CHECK(gnb_si_serve(0, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    CHECK(gnb_si_serve(1, 4, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    CHECK(gnb_si_serve(1, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));
    CHECK(type == 2);
    CHECK(memcmp(out, sib2, sizeof(sib2)) == 0);
    /* One-shot within the window, then the configured T-frame cadence. */
    CHECK(gnb_si_serve(1, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    CHECK(gnb_si_serve(17, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));

    CHECK(gnb_si_enable(2, 0) == 0);
    CHECK(gnb_si_serve(33, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
}

/* The window is w slots long: when the start slot is not offered (it is
 * not a downlink slot of the pattern), the first offered slot inside
 * the window serves, once; a slot past the window does not. */
static void test_si_window_first_offered_slot(void) {
    const struct gnb_si_schedule schedule = si_schedule(16, 6, 5, 20);
    const uint8_t sib2[] = "sib2-payload";
    uint8_t type = 0;
    uint8_t out[64];

    gnb_si_init();
    CHECK(gnb_si_set(2, sib2, sizeof(sib2)) == 0);
    CHECK(gnb_si_schedule_set(2, &schedule) == 0);
    CHECK(gnb_si_enable(2, 1) == 0);
    /* Window [25, 30) of the 16-frame period: SFN 1 slots 5..9. */
    CHECK(gnb_si_serve(1, 7, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));
    CHECK(gnb_si_serve(1, 8, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    CHECK(gnb_si_serve(1, 10, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    /* The next period's window, offered at its last slot. */
    CHECK(gnb_si_serve(17, 9, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));
    CHECK(gnb_si_serve(17, 9, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
}

static void test_si_configured_slots_per_frame(void) {
    const struct gnb_si_schedule schedule = si_schedule(8, 3, 5, 10);
    const uint8_t payload[] = "n10";
    uint8_t type = 0;
    uint8_t out[16];

    gnb_si_init();
    CHECK(gnb_si_set(4, payload, sizeof(payload)) == 0);
    CHECK(gnb_si_schedule_set(4, &schedule) == 0);
    CHECK(gnb_si_enable(4, 1) == 0);
    /* x=10: N=10 means frame residue 1, slot 0. */
    CHECK(gnb_si_serve(0, 10, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    CHECK(gnb_si_serve(1, 0, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(payload));
    CHECK(type == 4);
}

static void test_si_missing_schedule_rejected(void) {
    const uint8_t payload[] = "unscheduled";
    uint8_t type = 0;
    uint8_t out[32];

    gnb_si_init();
    CHECK(gnb_si_set(2, payload, sizeof(payload)) == 0);
    CHECK(gnb_si_enable(2, 1) == -EINVAL);
    CHECK(gnb_si_enable(1, 1) == -EINVAL);
    CHECK(gnb_si_set(2, NULL, 1) == -EINVAL);
    CHECK(gnb_si_serve(0, 0, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
}

static void test_si_invalid_schedule_rejected(void) {
    const struct gnb_si_schedule valid = si_schedule(16, 2, 5, 20);
    struct gnb_si_schedule bad;
    const uint8_t payload[] = "scheduled";
    uint8_t type = 0;
    uint8_t out[32];

    CHECK(gnb_si_schedule_is_valid(&valid));
    bad = valid; bad.periodicity_rf = 12;
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = valid; bad.window_position = 0;
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = valid; bad.window_position = 257;
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = valid; bad.window_length_slots = 6;
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = valid; bad.window_length_slots = 2560;
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = valid; bad.slots_per_frame = 30;
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = si_schedule(8, 1, 160, 10);
    CHECK(!gnb_si_schedule_is_valid(&bad));
    bad = si_schedule(8, 17, 5, 10);
    CHECK(!gnb_si_schedule_is_valid(&bad));
    CHECK(!gnb_si_schedule_is_valid(NULL));

    gnb_si_init();
    CHECK(gnb_si_set(2, payload, sizeof(payload)) == 0);
    CHECK(gnb_si_schedule_set(2, &valid) == 0);
    CHECK(gnb_si_enable(2, 1) == 0);
    bad = valid;
    bad.periodicity_rf = 12;
    CHECK(gnb_si_schedule_set(2, &bad) == -EINVAL);
    CHECK(gnb_si_enable(2, 1) == -EINVAL);
    CHECK(gnb_si_serve(0, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
}

static void test_si_enabled_without_payload(void) {
    const struct gnb_si_schedule schedule = si_schedule(16, 2, 5, 20);
    uint8_t type = 0;
    uint8_t out[16];

    gnb_si_init();
    CHECK(gnb_si_schedule_set(3, &schedule) == 0);
    CHECK(gnb_si_enable(3, 1) == 0);
    CHECK(gnb_si_serve(0, 5, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    CHECK(gnb_si_pending_no_payload() == 1);
}

/* A window given back: the caller could not build the transport block in
 * the slot it was offered, so the message has not gone out and a later
 * slot of the SAME window carries it. The UE monitors the whole window
 * (TS 38.331 5.2.2.3.2), and a window whose first offered slot is the
 * one the SS/PBCH block and SIB1 fill would otherwise be lost. */
static void test_si_released_window_is_served_later(void) {
    const struct gnb_si_schedule schedule = si_schedule(8, 1, 5, 20);
    const uint8_t sib2[] = "sib2-payload";
    uint8_t type = 0;
    uint8_t out[64];

    gnb_si_init();
    CHECK(gnb_si_set(2, sib2, sizeof(sib2)) == 0);
    CHECK(gnb_si_schedule_set(2, &schedule) == 0);
    CHECK(gnb_si_enable(2, 1) == 0);
    /* Window [0, 5) of the 8-frame period: slot 0 is offered and taken. */
    CHECK(gnb_si_serve(0, 0, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));
    CHECK(gnb_si_serve(0, 1, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    /* The block could not be built there: the window is not spent. */
    gnb_si_release(2, 0);
    CHECK(gnb_si_serve(0, 1, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));
    CHECK(type == 2);
    CHECK(gnb_si_serve(0, 2, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
    /* The next window is unaffected; a type outside the codepoints is ignored. */
    CHECK(gnb_si_serve(8, 0, NULL, NULL, NULL, &type, out, sizeof(out)) == sizeof(sib2));
    gnb_si_release(0, 0);
    gnb_si_release(33, 0);
    CHECK(gnb_si_serve(8, 1, NULL, NULL, NULL, &type, out, sizeof(out)) == 0);
}

int main(void) {
    test_si_window_formula();          printf("PASS si_window_formula\n");
    test_si_configured_slots_per_frame();
    test_si_window_first_offered_slot();
    printf("PASS si_slots_per_frame\n");
    test_si_missing_schedule_rejected();
    printf("PASS si_missing_schedule\n");
    test_si_invalid_schedule_rejected();
    printf("PASS si_invalid_schedule\n");
    test_si_enabled_without_payload(); printf("PASS si_no_payload\n");
    test_si_released_window_is_served_later();
    printf("PASS si_released_window\n");
    return 0;
}
