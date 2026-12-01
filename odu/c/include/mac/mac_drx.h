/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_drx.h — TS 38.321 §5.7 Discontinuous Reception state machine:
 * "The MAC entity may be configured by RRC with a DRX functionality
 * that controls the UE's PDCCH monitoring activity for the MAC entity's
 * C-RNTI" and the others it lists.
 *
 * §5.7 Active Time, the legs this state machine models, verbatim:
 * "drx-onDurationTimer, drx-InactivityTimer or
 * lpwus-PDCCH-MonitoringTimer configured for the DRX group is running";
 * "drx-RetransmissionTimerDL, drx-RetransmissionTimerUL or
 * drx-RetransmissionTimerSL is running on any Serving Cell in the DRX
 * group"; "ra-ContentionResolutionTimer (as described in clause 5.1.5)
 * or msgB-ResponseWindow (as described in clause 5.1.4a) is running";
 * "a Scheduling Request is sent on PUCCH and is pending".
 *
 * Two notes the previous version of this list got wrong: the clause
 * names msgB-ResponseWindow, not ra-ResponseWindow (mac_drx.c says why
 * ra-ResponseWindow is nevertheless honoured), and there is no leg
 * reading "PDCCH indicating new transmission on C-RNTI not yet
 * received" -- the RA-related leg is about a Random Access Response for
 * a preamble the MAC entity did not itself select, which this state
 * machine does not model.
 *
 * Long-DRX cycle:   onDuration ends → inactivity → short-cycle (if
 *                   configured) → long-cycle → repeat.
 *
 * Short cycles are entered on drx-InactivityTimer expiry or a DRX
 * Command MAC CE, and left when drx-ShortCycleTimer expires: "if
 * drx-ShortCycleTimer for a DRX group expires: use the Long DRX cycle
 * for this DRX group."
 */
#ifndef GNB_MAC_DRX_H
#define GNB_MAC_DRX_H

#include <stdint.h>
#include "common/gnb_capacity.h"

struct mac_drx_config {
    uint32_t on_duration_ms;
    uint32_t inactivity_ms;        /* drx-InactivityTimer                */
    uint32_t retx_timer_ms;        /* drx-RetransmissionTimer            */
    uint32_t short_cycle_ms;       /* drx-ShortCycle                     */
    uint32_t short_cycle_timer_ms; /* drx-ShortCycleTimer                */
    uint32_t long_cycle_ms;        /* drx-LongCycle                      */
    uint32_t start_offset_ms;      /* drx-StartOffset within long cycle  */
};

/* One drx-RetransmissionTimerDL slot per DOWNLINK HARQ process: §5.7
 * starts it "for the corresponding HARQ process", and the only entry
 * points that index this array (mac_drx_harq_nack / mac_drx_harq_ack)
 * are driven from DL feedback.
 *
 * TS 38.214 5.1: "For downlink, a maximum of 16 HARQ processes per cell
 * are supported by the UE, or subject to UE capability, a maximum of 32
 * HARQ processes per cell" -- so 32 is the ceiling the specification
 * sets, sized for the capable UE rather than the common one.
 *
 * A second comment here used to justify the same 32 as "16 DL + 16 UL",
 * which is a different fact about a different thing: this array holds
 * no UL timers, and two derivations for one number means one of them is
 * free to be wrong without anything noticing. */

struct mac_drx_state {
    struct mac_drx_config cfg;
    uint64_t last_tick_ms;
    uint64_t cycle_anchor_ms;

    int      on_duration_active;
    uint64_t on_duration_deadline;

    int      inactivity_active;
    uint64_t inactivity_deadline;

    uint8_t  retx_active[GNB_HARQ_DEPTH];
    uint64_t retx_deadline[GNB_HARQ_DEPTH];

    int      short_cycle_active;     /* using short cycle vs long cycle */
    uint64_t short_cycle_end;

    uint8_t  sr_pending;

    /* §5.7 Active-Time extensions: RA-related timers. */
    uint8_t  ra_cont_res_timer_running;
    uint8_t  ra_response_window_running;
    uint8_t  msgb_response_timer_running;
};

void mac_drx_init(struct mac_drx_state *s, const struct mac_drx_config *cfg,
                  uint64_t now_ms);

/* External events. */
void mac_drx_pdcch_new_tx(struct mac_drx_state *s, uint64_t now_ms);
/* HARQ NACK on a specific process index (0..31). */
void mac_drx_harq_nack    (struct mac_drx_state *s, uint64_t now_ms,
                           uint8_t harq_proc);
/* HARQ ACK (or retx success) — stops retx timer for this process. */
void mac_drx_harq_ack     (struct mac_drx_state *s, uint8_t harq_proc);
void mac_drx_sr_sent     (struct mac_drx_state *s);
void mac_drx_sr_resolved (struct mac_drx_state *s);

/* §5.7 RA-timer drivers consumed by Active Time. Wire from mac_ra. */
void mac_drx_ra_cont_res_timer (struct mac_drx_state *s, int running);
void mac_drx_ra_response_window(struct mac_drx_state *s, int running);
void mac_drx_msgb_response     (struct mac_drx_state *s, int running);

/* §6.1.3.5 DRX Command MAC CE — UE moves to short DRX immediately. */
void mac_drx_cmd_short(struct mac_drx_state *s, uint64_t now_ms);
/* §6.1.3.6 Long DRX Command MAC CE — UE moves to long DRX immediately. */
void mac_drx_cmd_long (struct mac_drx_state *s, uint64_t now_ms);

/* Advance state, firing cycle events. */
void mac_drx_tick(struct mac_drx_state *s, uint64_t now_ms);

/* §5.7 Active Time predicate. */
int  mac_drx_active_time(const struct mac_drx_state *s, uint64_t now_ms);

#endif /* GNB_MAC_DRX_H */
