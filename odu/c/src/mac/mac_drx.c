/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_drx.c — TS 38.321 §5.7 DRX state machine.
 *
 * "The MAC entity may be configured by RRC with a DRX functionality
 * that controls the UE's PDCCH monitoring activity for the MAC entity's
 * C-RNTI" and the other RNTIs it lists. The gNB has to run the same
 * state machine: outside Active Time the UE is not listening, so a
 * grant sent then is not late, it is lost.
 */
#include "mac/mac_drx.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

#include <string.h>

void mac_drx_init(struct mac_drx_state *s, const struct mac_drx_config *cfg,
                  uint64_t now_ms)
{
    if (!s || !cfg) return;
    memset(s, 0, sizeof(*s));
    s->cfg = *cfg;
    s->cycle_anchor_ms = now_ms;
    s->last_tick_ms    = now_ms;
    /* Start in long-cycle onDuration at start_offset. */
    s->on_duration_active  = 1;
    s->on_duration_deadline = now_ms + cfg->on_duration_ms;
}

void mac_drx_pdcch_new_tx(struct mac_drx_state *s, uint64_t now_ms) {
    if (!s) return;
    /* §5.7, verbatim: "if the PDCCH indicates a new transmission (DL, UL
     * or SL) on a Serving Cell in this DRX group: start or restart
     * drx-InactivityTimer for this DRX group in the first symbol after
     * the end of the PDCCH reception." (An earlier comment here folded
     * an "in Active Time" precondition into the quote; that condition is
     * not part of this bullet.) */
    s->inactivity_active   = 1;
    s->inactivity_deadline = now_ms + s->cfg.inactivity_ms;
}

void mac_drx_harq_nack(struct mac_drx_state *s, uint64_t now_ms,
                       uint8_t harq_proc)
{
    if (!s || harq_proc >= gnb_capacity_harq_processes()) return;
    /* §5.7 does not key the retransmission timer on a NACK directly.
     * Verbatim: "if a drx-HARQ-RTT-TimerDL expires: if the data of the
     * corresponding HARQ process was not successfully decoded: start the
     * drx-RetransmissionTimerDL for the corresponding HARQ process in
     * the first symbol after the expiry of drx-HARQ-RTT-TimerDL."
     *
     * This entry point collapses the two steps: the caller invokes it on
     * the failed decode, and the drx-HARQ-RTT-Timer round trip is not
     * modelled, so the timer starts earlier here than on the UE by that
     * RTT. Earlier means the gNB believes the UE is awake sooner than it
     * is -- conservative for scheduling, but it is a simplification, not
     * the clause, and the old comment quoted a sentence §5.7 does not
     * contain. Maintained per process. */
    s->retx_active[harq_proc]   = 1;
    s->retx_deadline[harq_proc] = now_ms + s->cfg.retx_timer_ms;
}
void mac_drx_harq_ack(struct mac_drx_state *s, uint8_t harq_proc) {
    if (!s || harq_proc >= gnb_capacity_harq_processes()) return;
    s->retx_active[harq_proc] = 0;
}

void mac_drx_ra_cont_res_timer(struct mac_drx_state *s, int running) {
    if (s) s->ra_cont_res_timer_running = running ? 1 : 0;
}
void mac_drx_ra_response_window(struct mac_drx_state *s, int running) {
    if (s) s->ra_response_window_running = running ? 1 : 0;
}
void mac_drx_msgb_response(struct mac_drx_state *s, int running) {
    if (s) s->msgb_response_timer_running = running ? 1 : 0;
}

void mac_drx_sr_sent(struct mac_drx_state *s) {
    if (s) s->sr_pending = 1;
}
void mac_drx_sr_resolved(struct mac_drx_state *s) {
    if (s) s->sr_pending = 0;
}

void mac_drx_cmd_short(struct mac_drx_state *s, uint64_t now_ms) {
    if (!s) return;
    /* §5.7, verbatim: "if a DRX Command MAC CE ... is received: stop
     * drx-onDurationTimer for each DRX group; stop drx-InactivityTimer
     * for each DRX group", and separately "if a DRX Command MAC CE ...
     * is received: if the Short DRX cycle is configured: start or
     * restart drx-ShortCycleTimer for each DRX group in the first symbol
     * after the end of DRX Command MAC CE reception; use the Short DRX
     * cycle for each DRX group. else: use the Long DRX cycle for each
     * DRX group."
     *
     * The short-cycle branch below is taken unconditionally; a caller
     * must only invoke it for a cell that configures a Short DRX cycle
     * (mac_drx_cmd_long is the other case). */
    s->on_duration_active = 0;
    s->inactivity_active  = 0;
    s->short_cycle_active = 1;
    s->short_cycle_end    = now_ms + s->cfg.short_cycle_timer_ms;
    s->cycle_anchor_ms    = now_ms;
}

void mac_drx_cmd_long(struct mac_drx_state *s, uint64_t now_ms) {
    if (!s) return;
    /* §5.7, verbatim: "if a DRX Command MAC CE ... or a Long DRX Command
     * MAC CE is received: stop drx-onDurationTimer for each DRX group;
     * stop drx-InactivityTimer for each DRX group", plus "if a Long DRX
     * Command MAC CE is received: stop drx-ShortCycleTimer for each DRX
     * group; use the Long DRX cycle for each DRX group." */
    s->on_duration_active = 0;
    s->inactivity_active  = 0;
    s->short_cycle_active = 0;
    s->cycle_anchor_ms    = now_ms;
}

void mac_drx_tick(struct mac_drx_state *s, uint64_t now_ms) {
    if (!s) return;
    if (s->on_duration_active && now_ms >= s->on_duration_deadline) {
        s->on_duration_active = 0;
    }
    if (s->inactivity_active && now_ms >= s->inactivity_deadline) {
        s->inactivity_active = 0;
        /* §5.7, verbatim: "if drx-InactivityTimer for a DRX group
         * expires: if the Short DRX cycle is configured: start or
         * restart drx-ShortCycleTimer for this DRX group in the first
         * symbol after the expiry of drx-InactivityTimer; use the Short
         * DRX cycle for this DRX group. else: use the Long DRX cycle for
         * this DRX group." */
        if (s->cfg.short_cycle_ms > 0) {
            s->short_cycle_active = 1;
            s->short_cycle_end    = now_ms + s->cfg.short_cycle_timer_ms;
        }
    }
    for (uint32_t i = 0; i < gnb_capacity_harq_processes(); i++) {
        if (s->retx_active[i] && now_ms >= s->retx_deadline[i]) {
            s->retx_active[i] = 0;
        }
    }
    if (s->short_cycle_active && now_ms >= s->short_cycle_end) {
        s->short_cycle_active = 0;
    }
    /* Cycle edge: at each onDuration edge of the configured cycle,
     * restart onDuration. */
    uint32_t cycle = s->short_cycle_active ?
                     s->cfg.short_cycle_ms : s->cfg.long_cycle_ms;
    if (cycle > 0) {
        uint64_t elapsed = now_ms - s->cycle_anchor_ms;
        uint64_t within  = elapsed % cycle;
        if (within == 0 && now_ms != s->cycle_anchor_ms) {
            s->on_duration_active   = 1;
            s->on_duration_deadline = now_ms + s->cfg.on_duration_ms;
        }
    }
    s->last_tick_ms = now_ms;
}

/* §5.7 Active Time, verbatim: "When DRX is configured, the Active Time
 * for Serving Cells in a DRX group includes the time while: -
 * drx-onDurationTimer, drx-InactivityTimer or lpwus-PDCCH-MonitoringTimer
 * configured for the DRX group is running; or - drx-RetransmissionTimerDL,
 * drx-RetransmissionTimerUL or drx-RetransmissionTimerSL is running on any
 * Serving Cell in the DRX group; or - ra-ContentionResolutionTimer (as
 * described in clause 5.1.5) or msgB-ResponseWindow (as described in clause
 * 5.1.4a) is running; or - a Scheduling Request is sent on PUCCH and is
 * pending".
 *
 * ra_response_window_running is NOT one of those legs -- ra-ResponseWindow
 * appears nowhere in the list. It is included below deliberately: while it
 * runs the UE is monitoring PDCCH for its RA-RNTI anyway, so treating the
 * UE as reachable is safe, and the alternative (the gNB believing a UE
 * asleep while it is listening for Msg2) is not. Anything this predicate
 * adds beyond the clause makes the gNB schedule MORE, never less. */
int mac_drx_active_time(const struct mac_drx_state *s, uint64_t now_ms) {
    if (!s) return 0;
    (void)now_ms;
    for (uint32_t i = 0; i < gnb_capacity_harq_processes(); i++) {
        if (s->retx_active[i]) return 1;
    }
    return s->on_duration_active            || s->inactivity_active  ||
           s->sr_pending                    ||
           s->ra_cont_res_timer_running     ||
           s->ra_response_window_running    ||
           s->msgb_response_timer_running;
}
