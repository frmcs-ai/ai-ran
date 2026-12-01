/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ra_backoff.h - Random access Backoff Indicator. TS 38.321 §7.2:
 * "Backoff Parameter values are presented in Table 7.2-1" -- index 0 is
 * 5 ms, 1 is 10 ms, 2 is 20 ms and so on, so the field is an index into
 * that table and not a delay in any unit.
 *
 * The RAR's Backoff Indicator subheader is the ONLY congestion control
 * random access has. §5.1.4 turns the field into a delay: "if the
 * Random Access Response contains a MAC subPDU with Backoff Indicator:
 * ... set the PREAMBLE_BACKOFF to value of the BI field of the MAC
 * subPDU using Table 7.2-1, multiplied with SCALING_FACTOR_BI"; "else:
 * set the PREAMBLE_BACKOFF to 0 ms". The UE then "select[s] a random
 * backoff time according to a uniform distribution between 0 and the
 * PREAMBLE_BACKOFF" before retrying.
 *
 * So the retry-at-once case is the ABSENCE of the BI subPDU, not a BI
 * field of 0 -- index 0 is 5 ms, per the table above. (This file used
 * to say a BI field of 0 meant no wait, which contradicts the very
 * table it quotes.) mac_rar_build_multi always emits the BI subPDU, so
 * the floor this cell can signal is index 0 = 5 ms; there is no
 * codepoint for zero and none is wanted.
 *
 * The gNB was sending index 0 unconditionally, so a cell under load had
 * no way to shed it: every UE that failed contention resolution came
 * back within 5 ms and collided again. That is the shape of the 32-UE
 * runs, where the preamble rate kept climbing while the number of UEs
 * completing attach stayed flat.
 *
 * BI is signalled per RAR, so it can track load rather than being
 * configured once.
 */
#ifndef GNB_MAC_RA_BACKOFF_H
#define GNB_MAC_RA_BACKOFF_H

#include <stdint.h>

/* TS 38.321 Table 7.2-1: Backoff Parameter values, in milliseconds.
 * Indices 14 and 15 are Reserved and must never be signalled. */
static const uint16_t mac_ra_backoff_ms[16] = {
    5, 10, 20, 30, 40, 60, 80, 120,
    160, 240, 320, 480, 960, 1920, 0, 0,
};
#define MAC_RA_BI_MAX_VALID 13u    /* highest non-reserved index */

/* Preamble arrivals per window at which each BI index starts applying.
 * The cell serves ~3 occasions per 20 ms = 30 per window, so the first
 * step is set above that: a fully-used cell should not be told to back
 * off, only a contended one.
 *
 * Deliberately coarse. Fine-grained load control belongs in admission
 * control, not in a 4-bit field whose only consumer is a UE deciding
 * how long to wait. */
static inline uint8_t mac_ra_backoff_index(uint32_t preambles_in_window)
{
    if (preambles_in_window <= 30u)  return 0u;   /* 5 ms   - no real contention */
    if (preambles_in_window <= 60u)  return 2u;   /* 20 ms  */
    if (preambles_in_window <= 120u) return 4u;   /* 40 ms  */
    if (preambles_in_window <= 240u) return 6u;   /* 80 ms  */
    if (preambles_in_window <= 480u) return 8u;   /* 160 ms */
    return 10u;                                   /* 320 ms - heavily contended */
}

/* Sliding-window preamble counter. Air time, never the host clock: a
 * simulated PHY may run at any ratio to wall time, and a backoff scaled
 * by the wrong clock is worse than none. */
struct mac_ra_load {
    uint32_t window_ms;      /* required local/SMO-owned observation policy */
    uint64_t window_start_ms;
    uint32_t count;        /* preambles seen in the window in progress */
    uint32_t last_window;  /* the completed window's total -- what BI reads,
                            * so the value does not collapse to zero at
                            * the start of every window */
};

/* Record one detected preamble at air time `now_ms`. */
static inline void mac_ra_load_note(struct mac_ra_load *l, uint64_t now_ms)
{
    if (!l || l->window_ms == 0u) return;
    if (now_ms - l->window_start_ms >= l->window_ms) {
        l->last_window = l->count;
        l->count = 0;
        l->window_start_ms = now_ms;
    }
    l->count++;
}

/* The BI index to put in the next RAR. Takes the larger of the window
 * in progress and the last completed one, so a load spike is answered
 * immediately rather than at the next window boundary. */
static inline uint8_t mac_ra_load_bi(const struct mac_ra_load *l)
{
    if (!l) return 0u;
    const uint32_t n = (l->count > l->last_window) ? l->count : l->last_window;
    const uint8_t bi = mac_ra_backoff_index(n);
    return (bi > MAC_RA_BI_MAX_VALID) ? MAC_RA_BI_MAX_VALID : bi;
}

#endif /* GNB_MAC_RA_BACKOFF_H */
