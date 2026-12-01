/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_drx.c - the UE's DRX as the gNB keeps it (gnb_drx.h, TS 38.321 5.7).
 */
#include "sched/gnb_drx.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_slotmap.h"

#include <string.h>

/* One ms and 1/32 ms in Tc: a subframe of (2048 + 144) kappa 2^-mu per
 * symbol, 14 x 2^mu symbols, plus 16 kappa twice (TS 38.211 5.3.1), kappa
 * 64 - 1966080 Tc whatever mu. */
#define TC_MS   1966080ull
#define TC_X32  (TC_MS / 32ull)
#define SFN_SUBFRAMES 10240ull     /* (SFN x 10) + subframe number: 1024 frames of 10 */

uint64_t gnb_drx_4ms_tc(void) { return 4ull * TC_MS; }
uint64_t gnb_drx_ms_tc(void) { return TC_MS; }

void gnb_drx_cfg_from_radio(struct drx_cfg *c, const struct gnb_radio_cfg *r, uint8_t mu)
{
    memset(c, 0, sizeof(*c));
    if (!r || !r->drx_configured) return;
    c->configured = 1u; c->mu = mu;
    c->long_cycle_ms = r->drx_long_cycle_ms; c->start_offset_ms = r->drx_start_offset_ms;
    c->short_cycle_ms = r->drx_short_cycle_ms; c->short_cycle_timer = r->drx_short_cycle_timer;
    c->on_duration_x32 = r->drx_on_duration_x32; c->slot_offset_x32 = r->drx_slot_offset_x32;
    c->inactivity_ms = r->drx_inactivity_ms;
    c->harq_rtt_sym_dl = r->drx_harq_rtt_sym_dl; c->harq_rtt_sym_ul = r->drx_harq_rtt_sym_ul;
    c->retx_slots_dl = r->drx_retx_slots_dl; c->retx_slots_ul = r->drx_retx_slots_ul;
}

void gnb_drx_reset(struct drx_state *s) { memset(s, 0, sizeof(*s)); }

/* The end of symbol `sym` - 1 of slot abs, `n` symbols on: a symbol
 * boundary, in Tc. */
static uint64_t sym_tc(const struct drx_cfg *c, uint64_t abs, unsigned sym, unsigned n)
{
    const unsigned l = sym + n;
    return (uint64_t)gnb_sym_start_tc(abs + l / 14u, l % 14u, c->mu);
}

static uint64_t slot_len_tc(const struct drx_cfg *c) { return TC_MS >> c->mu; }

/* ---- drx-InactivityTimer ---------------------------------------------------
 * "start or restart drx-InactivityTimer ... in the first symbol after the
 * end of the PDCCH reception": a PDCCH ending while the timer runs extends
 * one window; the windows are rebuilt from the PDCCH ends that count. */
struct win { uint64_t from, exp; };

/* The windows as of `cut` (the PDCCHs ending by then), latest last. */
static unsigned windows(const struct drx_cfg *c, const struct drx_state *s, uint64_t cut, struct win *w,
                        unsigned cap)
{
    const uint64_t d = (uint64_t)c->inactivity_ms * TC_MS;
    unsigned n = 0;
    for (unsigned i = 0; i < s->old_n && n < cap; i++)
        if (s->old_from[i] <= cut) {
            const uint64_t last = s->old_last[i] <= cut ? s->old_last[i] : s->old_from[i];
            w[n].from = s->old_from[i]; w[n].exp = last + d; n++;
        }
    for (unsigned i = 0; i < s->recent_n; i++) {
        const uint64_t e = s->recent[i];
        if (e > cut) break;
        if (n && e < w[n - 1].exp) { w[n - 1].exp = e + d; continue; }
        if (n == cap) { memmove(w, w + 1, (cap - 1u) * sizeof(*w)); n--; }
        w[n].from = e; w[n].exp = e + d; n++;
    }
    return n;
}

void gnb_drx_on_pdcch(const struct drx_cfg *c, struct drx_state *s, uint64_t pdcch_end, int new_tx)
{
    if (!c->configured || !new_tx) return;
    if (s->recent_n == GNB_DRX_RECENT) {
        /* The oldest end joins the older windows. */
        const uint64_t e = s->recent[0], d = (uint64_t)c->inactivity_ms * TC_MS;
        if (s->old_n && e < s->old_last[s->old_n - 1u] + d) s->old_last[s->old_n - 1u] = e;
        else {
            if (s->old_n == GNB_DRX_WINDOWS) {
                memmove(s->old_from, s->old_from + 1, (GNB_DRX_WINDOWS - 1u) * sizeof(uint64_t));
                memmove(s->old_last, s->old_last + 1, (GNB_DRX_WINDOWS - 1u) * sizeof(uint64_t));
                s->old_n--;
            }
            s->old_from[s->old_n] = e; s->old_last[s->old_n] = e; s->old_n++;
        }
        memmove(s->recent, s->recent + 1, (GNB_DRX_RECENT - 1u) * sizeof(uint64_t));
        s->recent_n--;
    }
    s->recent[s->recent_n++] = pdcch_end;
}

/* ---- the DRX cycle ------------------------------------------------------------
 * "if drx-InactivityTimer for a DRX group expires: 2> if the Short DRX cycle
 * is configured: 3> start or restart drx-ShortCycleTimer ... 3> use the
 * Short DRX cycle" and "if drx-ShortCycleTimer for a DRX group expires: 2>
 * use the Long DRX cycle": the short cycle is in use at t when the latest
 * expiry at or before t was less than drx-ShortCycleTimer short cycles ago. */
static int short_in_use(const struct drx_cfg *c, const struct win *w, unsigned n, uint64_t t)
{
    if (!c->short_cycle_ms) return 0;
    const uint64_t len = (uint64_t)c->short_cycle_timer * c->short_cycle_ms * TC_MS;
    for (unsigned i = n; i-- > 0;)
        if (w[i].exp <= t) return t < w[i].exp + len;
    return 0;
}

/* The latest subframe s <= sf (a count from SFN 0 subframe 0) with
 * ((SFN x 10) + subframe number) modulo period = rem, or -1. */
static int64_t last_start(int64_t sf, uint64_t period, uint64_t rem)
{
    if (sf < 0 || period == 0u) return -1;
    const int64_t m = sf % (int64_t)SFN_SUBFRAMES;
    const int64_t k = (int64_t)(((uint64_t)m + period * SFN_SUBFRAMES - rem) % period);
    if (k <= m) return sf - k;
    /* Before this SFN period: its last such subframe. */
    const int64_t top = (int64_t)SFN_SUBFRAMES - 1;
    const int64_t m0 = top - (int64_t)(((uint64_t)top + period * SFN_SUBFRAMES - rem) % period);
    const int64_t s = sf - m - (int64_t)SFN_SUBFRAMES + m0;
    return s >= 0 ? s : -1;
}

/* The onDuration running at t, as of `cut`: its [from, to), or 0. */
static int on_duration_at(const struct drx_cfg *c, const struct drx_state *s, uint64_t t, uint64_t cut,
                          uint64_t *from, uint64_t *to)
{
    if (!c->long_cycle_ms) return 0;
    struct win w[GNB_DRX_WINDOWS + GNB_DRX_RECENT];
    const unsigned n = c->short_cycle_ms ? windows(c, s, cut, w, GNB_DRX_WINDOWS + GNB_DRX_RECENT) : 0u;
    const uint64_t dur = (uint64_t)c->on_duration_x32 * TC_X32, off = (uint64_t)c->slot_offset_x32 * TC_X32;
    /* Starts are subframes of the short cycle (a long cycle is a multiple of
     * it: "the value of drx-LongCycle shall be a multiple of the
     * drx-ShortCycle value"), or of the long one without it. */
    const uint64_t period = c->short_cycle_ms ? c->short_cycle_ms : c->long_cycle_ms;
    const uint64_t rem = c->start_offset_ms % period;
    for (int64_t sf = last_start((int64_t)(t / TC_MS), period, rem); sf >= 0;
         sf = last_start(sf - 1, period, rem)) {
        const uint64_t sub = (uint64_t)sf * TC_MS, st = sub + off;
        if (st > t) continue;                 /* drx-SlotOffset puts it after t */
        if (st + dur <= t) break;             /* over, and every earlier one too */
        /* "if the Short DRX cycle is used ... and [(SFN x 10) + subframe
         * number] modulo (drx-ShortCycle) = (drx-StartOffset) modulo
         * (drx-ShortCycle)"; "if the Long DRX cycle is used ... and [(SFN x
         * 10) + subframe number] modulo (drx-LongCycle) = drx-StartOffset". */
        const int is_short = short_in_use(c, w, n, sub);
        const int long_start = ((uint64_t)sf % SFN_SUBFRAMES) % c->long_cycle_ms == c->start_offset_ms;
        if (is_short || long_start) { *from = st; *to = st + dur; return 1; }
    }
    return 0;
}

int gnb_drx_on_duration(const struct drx_cfg *c, const struct drx_state *s, uint64_t t, uint64_t cut)
{
    uint64_t a, b;
    if (!c->configured) return 1;
    return on_duration_at(c, s, t, cut, &a, &b);
}

/* The Active Time interval holding t that reaches furthest: its end, or t
 * when none does. */
static uint64_t active_until(const struct drx_cfg *c, const struct drx_state *s, uint64_t t,
                             const struct win *w, unsigned n)
{
    uint64_t end = t, a, b;
    if (on_duration_at(c, s, t, UINT64_MAX, &a, &b) && b > end) end = b;
    for (unsigned i = 0; i < n; i++)
        if (w[i].from <= t && t < w[i].exp && w[i].exp > end) end = w[i].exp;
    for (unsigned p = 0; p < GNB_DRX_HARQ; p++) {
        if ((s->dl_retx_on >> p & 1u) && s->dl_retx_from[p] <= t && t < s->dl_retx_until[p] && s->dl_retx_until[p] > end)
            end = s->dl_retx_until[p];
        if ((s->ul_retx_on >> p & 1u) && s->ul_retx_from[p] <= t && t < s->ul_retx_until[p] && s->ul_retx_until[p] > end)
            end = s->ul_retx_until[p];
    }
    return end;
}

int gnb_drx_active_span(const struct drx_cfg *c, const struct drx_state *s, uint64_t t_from, uint64_t t_to)
{
    if (!c->configured) return 1;
    struct win w[GNB_DRX_WINDOWS + GNB_DRX_RECENT];
    const unsigned n = windows(c, s, UINT64_MAX, w, GNB_DRX_WINDOWS + GNB_DRX_RECENT);
    for (uint64_t t = t_from; t < t_to;) {
        const uint64_t e = active_until(c, s, t, w, n);
        if (e <= t) return 0;
        t = e;
    }
    return 1;
}

/* ---- HARQ timers -------------------------------------------------------------- */
void gnb_drx_dl_tx(const struct drx_cfg *c, struct drx_state *s, unsigned pid, uint64_t fb_abs, unsigned fb_end_sym,
                   uint64_t rtt_tc)
{
    if (!c->configured || pid >= GNB_DRX_HARQ) return;
    /* "start or restart the drx-HARQ-RTT-TimerDL for the corresponding HARQ
     * process(es) whose HARQ feedback is reported in the first symbol after
     * the end of the corresponding transmission carrying the DL HARQ
     * feedback"; "stop the drx-RetransmissionTimerDL for the corresponding
     * HARQ process(es)". */
    /* SPEC[TS 38.321 5.7]: "TimerDL plus the latest available UE-gNB RTT value;" (HARQ-RTT-TimerDL-NTN) */
    s->dl_rtt_end[pid] = sym_tc(c, fb_abs, fb_end_sym, c->harq_rtt_sym_dl) + rtt_tc;
    s->dl_rtt_on |= 1u << pid;
    s->dl_retx_on &= ~(1u << pid);
}

void gnb_drx_dl_nack(const struct drx_cfg *c, struct drx_state *s, unsigned pid)
{
    if (!c->configured || pid >= GNB_DRX_HARQ || !(s->dl_rtt_on >> pid & 1u)) return;
    /* "if a drx-HARQ-RTT-TimerDL expires: 2> if the data of the corresponding
     * HARQ process was not successfully decoded: 3> start the
     * drx-RetransmissionTimerDL ... in the first symbol after the expiry". */
    s->dl_retx_from[pid] = s->dl_rtt_end[pid];
    s->dl_retx_until[pid] = s->dl_rtt_end[pid] + (uint64_t)c->retx_slots_dl * slot_len_tc(c);
    s->dl_retx_on |= 1u << pid;
    s->dl_rtt_on &= ~(1u << pid);
}

void gnb_drx_ul_tx(const struct drx_cfg *c, struct drx_state *s, unsigned pid, uint64_t pusch_abs, unsigned end_sym,
                   uint64_t rtt_tc)
{
    if (!c->configured || pid >= GNB_DRX_HARQ) return;
    /* "start the drx-HARQ-RTT-TimerUL for the corresponding HARQ process in
     * the first symbol after the end of the first transmission (within a
     * bundle) of the corresponding PUSCH transmission"; "stop the
     * drx-RetransmissionTimerUL"; "if a drx-HARQ-RTT-TimerUL expires: 2>
     * start the drx-RetransmissionTimerUL". */
    /* SPEC[TS 38.321 5.7]: "TimerUL plus the latest available UE-gNB RTT value;" (HARQ-RTT-TimerUL-NTN) */
    const uint64_t rtt_end = sym_tc(c, pusch_abs, end_sym, c->harq_rtt_sym_ul) + rtt_tc;
    s->ul_retx_from[pid] = rtt_end;
    s->ul_retx_until[pid] = rtt_end + (uint64_t)c->retx_slots_ul * slot_len_tc(c);
    s->ul_retx_on |= 1u << pid;
}
