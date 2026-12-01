/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_timing.h — P7 slot-timing model (SCF 222.10.x §3.4).
 *
 * The selected PHY owns the slot clock. The internal simulator uses a
 * free-running (SFN, slot) derived from CLOCK_MONOTONIC at the
 * configured numerology. Every MAC→PHY slot message names a target
 * (SFN, slot); §3.4.1 requires the PHY to accept it only inside the
 * timing window:
 *
 *   - a message whose target slot has already passed is LATE —
 *     the PHY discards it and reports an error (SCF error
 *     MSG_SLOT_ERR); we count it.
 *   - a message more than `ahead_max` slots in the future is EARLY
 *     (outside the PHY's scheduling depth) — discarded + counted.
 *   - UL_TTI.req additionally carries the TS 38.214 k2 relation:
 *     the grant must land at least `ul_k2_min` slots after the slot
 *     in which it is sent (§6.1.2.1) — closer is a k-offset
 *     violation.
 *
 * SFN wraps at 1024 frames. TS 38.211 4.3.1: transmissions "are
 * organized into frames with" 10 ms duration, "each consisting of ten
 * subframes". Targets resolve to
 * the nearest wrap relative to "now", so a target numerically below
 * now is still "ahead" when the counter wrapped.
 */
#ifndef GNB_NFAPI_TIMING_H
#define GNB_NFAPI_TIMING_H

#include <stdint.h>

/* Verdicts from the window checks. */
enum nfapi_timing_verdict {
    NFAPI_TIMING_OK      = 0,
    NFAPI_TIMING_LATE    = -1,
    NFAPI_TIMING_EARLY   = -2,
    NFAPI_TIMING_K2_VIOL = -3,
};

struct nfapi_timing_cfg {
    uint8_t  mu;          /* TS 38.211 numerology; slots/frame = 10<<mu */
    uint16_t ahead_max;   /* §3.4.1 window depth in slots (both dirs)   */
    /* Minimum k2, in slots. TS 38.214 6.1.2.1: the time-domain
     * field "provides a row index m + 1 to a resource allocation
     * table", and k2 comes from that row -- so this floor and the
     * TDRA the cell signals have to agree. */
    uint16_t ul_k2_min;
};

struct nfapi_timing {
    struct nfapi_timing_cfg cfg;
    uint32_t slots_per_frame; /* 10 << mu                     */
    uint32_t slot_us;         /* 1000 >> mu                   */
    uint32_t period;          /* 1024 × slots_per_frame       */
    uint64_t epoch_us;        /* monotonic us at init          */
};

/* SCF 222.10.00 section 2.2.1.2 (checked in at specs/nfapi/) says messages
 * "inside the Timing Window interval" are processed and messages
 * "outside the Timing Window interval" are marked "too early" or
 * "too late". The window size, numerology and K2 floor are therefore
 * explicit deployment inputs; this layer does not invent zero-field
 * defaults.
 *
 * Returns 0 on success or -EINVAL; the output is zeroed on invalid input. */
int nfapi_timing_init(struct nfapi_timing *t,
                      const struct nfapi_timing_cfg *cfg,
                      uint64_t now_us);

/* Absolute slot count since epoch (monotonic, does not wrap). */
uint64_t nfapi_timing_now_slot(const struct nfapi_timing *t,
                               uint64_t now_us);

/* Split an absolute slot into the on-air (SFN, slot) pair. */
void nfapi_timing_sfn_slot(const struct nfapi_timing *t, uint64_t abs_slot,
                           uint16_t *sfn, uint16_t *slot);

/* Signed distance, in slots, from `now_slot` to the target
 * (sfn, slot), resolving the SFN wrap to the nearest occurrence:
 * result in (-period/2, +period/2]. Positive = target is ahead. */
int32_t nfapi_timing_delta(const struct nfapi_timing *t, uint64_t now_slot,
                           uint16_t sfn, uint16_t slot);

/* §3.4.1 window check for DL-direction slot messages (DL_TTI,
 * TX_Data, UL_DCI). delta==0 (current slot) is acceptable. */
enum nfapi_timing_verdict nfapi_timing_check_dl(const struct nfapi_timing *t,
                                                uint64_t now_slot,
                                                uint16_t sfn, uint16_t slot);

/* Window + k2 check for UL_TTI.req: the target must be at least
 * ul_k2_min slots ahead. */
enum nfapi_timing_verdict nfapi_timing_check_ul(const struct nfapi_timing *t,
                                                uint64_t now_slot,
                                                uint16_t sfn, uint16_t slot);

/* Monotonic us deadline at which `abs_slot` starts. */
uint64_t nfapi_timing_slot_start_us(const struct nfapi_timing *t,
                                    uint64_t abs_slot);

#endif /* GNB_NFAPI_TIMING_H */
