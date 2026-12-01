/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_si.c — BCCH Other-SI store and window scheduler.
 * See mac_si.h for the full contract.
 *
 * TS 38.331 §5.2.2.3.2: "For SI message acquisition PDCCH monitoring
 * occasion(s) are determined according to
 * searchSpaceOtherSystemInformation."
 *
 * This is the UE's listening rule. The gNB has no freedom to invent an
 * alternate SI cadence.
 */
#include "sched/gnb_ctx.h"
#include "sched/gnb_si_store.h"

#include <errno.h>
#include <pthread.h>
#include <string.h>
#include <stdio.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

struct si_slot {
    uint8_t  enabled;
    uint8_t  scheduled;
    uint32_t len;
    uint64_t window;     /* SFN-cycle slot the served window starts in + 1 (0 = none) */
    uint64_t served;     /* the SS/PBCH blocks that window was served on (bit K) */
    struct gnb_si_schedule schedule;
    uint8_t  payload[GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES];
};

/* This module's state, one per cell (sched/gnb_ctx.h). */
struct si_state {
    pthread_mutex_t mu;
    struct si_slot si[GNB_MAC_SI_TYPE_CODEPOINTS];
    uint64_t no_payload;
};
static void si_state_init(void *p)
{
    struct si_state *s = p;
    (void)s;
    pthread_mutex_init(&s->mu, NULL);
}
static struct si_state *IS(void)
{
    return gnb_ctx_state(GNB_CTX_SI, sizeof(struct si_state), si_state_init);
}


void gnb_si_init(void) {
    pthread_mutex_lock(&IS()->mu);
    memset(IS()->si, 0, sizeof(IS()->si));
    IS()->no_payload = 0;
    pthread_mutex_unlock(&IS()->mu);
}

int gnb_si_set(uint8_t si_type, const void *payload, uint32_t len) {
    if (si_type < 1 || si_type > GNB_MAC_SI_TYPE_CODEPOINTS) return -EINVAL;
    if (len > GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES) return -E2BIG;
    if (len && !payload) return -EINVAL;
    pthread_mutex_lock(&IS()->mu);
    struct si_slot *s = &IS()->si[si_type - 1];
    s->len = len;
    if (len) memcpy(s->payload, payload, len);
    pthread_mutex_unlock(&IS()->mu);
    return 0;
}

int gnb_si_schedule_set(uint8_t si_type,
                        const struct gnb_si_schedule *schedule) {
    struct si_slot *s;

    if (si_type < 2 || si_type > GNB_MAC_SI_TYPE_CODEPOINTS) return -EINVAL;
    if (!gnb_si_schedule_is_valid(schedule)) {
        pthread_mutex_lock(&IS()->mu);
        s = &IS()->si[si_type - 1];
        s->enabled = 0;
        s->scheduled = 0;
        s->window = 0; s->served = 0;
        memset(&s->schedule, 0, sizeof(s->schedule));
        pthread_mutex_unlock(&IS()->mu);
        return -EINVAL;
    }
    pthread_mutex_lock(&IS()->mu);
    s = &IS()->si[si_type - 1];
    s->schedule = *schedule;
    s->scheduled = 1;
    s->window = 0; s->served = 0;
    pthread_mutex_unlock(&IS()->mu);
    return 0;
}

int gnb_si_enable(uint8_t si_type, int enable) {
    struct si_slot *s;

    if (si_type < 1 || si_type > GNB_MAC_SI_TYPE_CODEPOINTS) return -EINVAL;
    pthread_mutex_lock(&IS()->mu);
    s = &IS()->si[si_type - 1];
    if (enable && !s->scheduled) {
        s->enabled = 0;
        pthread_mutex_unlock(&IS()->mu);
        return -EINVAL;
    }
    s->enabled = enable ? 1 : 0;
    pthread_mutex_unlock(&IS()->mu);
    return 0;
}

uint32_t gnb_si_get(uint8_t si_type, uint8_t *out, uint32_t cap) {
    if (si_type < 1 || si_type > GNB_MAC_SI_TYPE_CODEPOINTS || !out) return 0;
    pthread_mutex_lock(&IS()->mu);
    struct si_slot *s = &IS()->si[si_type - 1];
    uint32_t n = s->len;
    if (n > cap) n = cap;
    if (n) memcpy(out, s->payload, n);
    pthread_mutex_unlock(&IS()->mu);
    return n;
}

uint32_t gnb_si_serve(uint32_t sfn, uint32_t slot, gnb_si_occasion_fn occ, void *occ_arg, int *out_k,
                      uint8_t *out_type, uint8_t *out, uint32_t cap) {
    pthread_mutex_lock(&IS()->mu);
    for (uint32_t i = 0; i < GNB_MAC_SI_TYPE_CODEPOINTS; i++) {
        struct si_slot *s = &IS()->si[i];
        const struct gnb_si_schedule *schedule = &s->schedule;
        uint32_t x;
        uint64_t abs_slot, period_slots, in_period, window_start;

        if (!s->enabled) continue;
        if (!s->scheduled || !gnb_si_schedule_is_valid(schedule)) {
            s->enabled = 0;
            s->scheduled = 0;
            continue;
        }
        if (slot >= schedule->slots_per_frame) continue;

        /* Local TS 38.331 v19.3.0 clause 5.2.2.3.2:
         * x=(p-1)*w, a=x mod N, and the window starts in the radio
         * frame whose SFN mod T is floor(x/N). All four operands are
         * the validated physical values installed with this SI type. */
        x = ((uint32_t)schedule->window_position - 1u) *
            schedule->window_length_slots;
        /* The window is the w slots from x, counted from the first slot
         * of the radio frame with SFN mod T = floor(x/N): in slots of
         * the T-frame period, [x, x + w). The UE monitors PDCCH for
         * SI-RNTI in every slot of it ("the UE shall ... receive the
         * SI message ... from the start of the SI-window ... until the
         * end of the SI-window", 5.2.2.3.2), so the message goes out in
         * the first slot of the window the caller offers -- the caller
         * offers downlink slots -- rather than only in the start slot,
         * which the TDD pattern need not make downlink. */
        abs_slot = (uint64_t)sfn * schedule->slots_per_frame + slot;
        period_slots = (uint64_t)schedule->periodicity_rf * schedule->slots_per_frame;
        in_period = abs_slot % period_slots;
        if (in_period < x || in_period >= (uint64_t)x + schedule->window_length_slots)
            continue;
        if (s->len == 0) {
            IS()->no_payload++;
            continue;
        }

        /* Once per SS/PBCH block in each window: the window is named by
         * the slot it starts in (+1 so 0 stays "none"); the block is the
         * one whose occasion this slot is.
         * SPEC[TS 38.331 5.2.2.3.2]: "The [x×N+K]th PDCCH monitoring occasion (s) for SI message in SI-window corresponds to the Kth transmitted SSB"
         * Callers may drain more than one due message in the same slot;
         * marking before returning keeps a drain loop from re-serving it. */
        window_start = abs_slot - (in_period - x);
        if (s->window != window_start + 1u) { s->window = window_start + 1u; s->served = 0u; }
        const int k = occ ? occ(occ_arg, window_start, sfn, slot) : 0;
        if (k < 0 || k >= 64 || (s->served >> k) & 1u) continue;
        s->served |= 1ull << k;
        if (out_k) *out_k = k;
        uint32_t n = s->len;
        if (n > cap) n = cap;
        if (out && n) memcpy(out, s->payload, n);
        if (out_type) *out_type = (uint8_t)(i + 1);
        pthread_mutex_unlock(&IS()->mu);
        return n;
    }
    pthread_mutex_unlock(&IS()->mu);
    return 0;
}

void gnb_si_release(uint8_t si_type, int k) {
    if (si_type < 1 || si_type > GNB_MAC_SI_TYPE_CODEPOINTS || k < 0 || k >= 64) return;
    pthread_mutex_lock(&IS()->mu);
    IS()->si[si_type - 1].served &= ~(1ull << k);
    pthread_mutex_unlock(&IS()->mu);
}

uint64_t gnb_si_pending_no_payload(void) {
    pthread_mutex_lock(&IS()->mu);
    uint64_t v = IS()->no_payload;
    pthread_mutex_unlock(&IS()->mu);
    return v;
}
