/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_drx.h - the UE's DRX as the gNB keeps it (TS 38.321 5.7), so the
 * scheduler sends a UE a DCI only while it monitors PDCCH and expects a
 * CSI report only when the UE sends one.
 *
 * Times are in Tc (TS 38.211 4.1) from the start of the plan's slot 0,
 * which is SFN 0 subframe 0; a slot's symbols have their exact lengths
 * (gnb_sym_start_tc). The UE's Active Time is the union of:
 *  - drx-onDurationTimer: started "after drx-SlotOffset from the beginning
 *    of the subframe" in which [(SFN x 10) + subframe number] modulo the
 *    cycle in use equals drx-StartOffset (modulo drx-ShortCycle for the
 *    short cycle); the short cycle is in use from each drx-InactivityTimer
 *    expiry for drx-ShortCycleTimer short cycles, the long one otherwise;
 *  - drx-InactivityTimer: started or restarted after each PDCCH that
 *    indicates a new transmission;
 *  - drx-RetransmissionTimerDL, per HARQ process: from the expiry of
 *    drx-HARQ-RTT-TimerDL (started after the transmission carrying the
 *    HARQ feedback) when the block was not decoded; stopped by a PDCCH
 *    for the process;
 *  - drx-RetransmissionTimerUL, per HARQ process: from the expiry of
 *    drx-HARQ-RTT-TimerUL (started after the PUSCH); stopped likewise.
 * The pending Scheduling Request of the clause is the caller's (it holds
 * the uplink demand). DRX Command MAC CEs are never sent.
 */
#ifndef GNB_DRX_H
#define GNB_DRX_H

#include <stdint.h>

struct gnb_radio_cfg;

#define GNB_DRX_HARQ    32u   /* HARQ processes a UE has at most (nrofHARQ-ProcessesForPDSCH-v1700 n32, TS 38.331) */
#define GNB_DRX_RECENT  64u   /* PDCCH ends kept one by one                        */
#define GNB_DRX_WINDOWS  8u   /* older inactivity windows kept merged              */

/* DRX-Config in the units TS 38.331 describes. */
struct drx_cfg {
    uint8_t  configured, mu;
    uint16_t long_cycle_ms, start_offset_ms;
    uint16_t short_cycle_ms;            /* 0: no shortDRX           */
    uint8_t  short_cycle_timer;         /* multiples of the short cycle */
    uint16_t on_duration_x32;           /* 1/32 ms                  */
    uint8_t  slot_offset_x32;           /* 1/32 ms                  */
    uint16_t inactivity_ms;
    uint8_t  harq_rtt_sym_dl, harq_rtt_sym_ul;   /* symbols         */
    uint16_t retx_slots_dl, retx_slots_ul;       /* slot lengths    */
};

struct drx_state {
    /* PDCCH ends that indicated a new transmission, oldest first. */
    uint64_t recent[GNB_DRX_RECENT];
    uint8_t  recent_n;
    /* Inactivity windows of PDCCHs older than those: [from, last) with
     * the timer running to last + drx-InactivityTimer. */
    uint64_t old_from[GNB_DRX_WINDOWS], old_last[GNB_DRX_WINDOWS];
    uint8_t  old_n;
    /* Per HARQ process. */
    uint64_t dl_rtt_end[GNB_DRX_HARQ];            /* drx-HARQ-RTT-TimerDL expiry */
    uint64_t dl_retx_from[GNB_DRX_HARQ], dl_retx_until[GNB_DRX_HARQ];
    uint64_t ul_retx_from[GNB_DRX_HARQ], ul_retx_until[GNB_DRX_HARQ];
    uint32_t dl_rtt_on, dl_retx_on, ul_retx_on;   /* bit per process */
};

/* The UE's DRX-Config: the cell's (radio drx_*) at numerology mu. */
void gnb_drx_cfg_from_radio(struct drx_cfg *c, const struct gnb_radio_cfg *r, uint8_t mu);
void gnb_drx_reset(struct drx_state *s);

/* Whether [t_from, t_to) lies in Active Time (the pending SR aside). */
int gnb_drx_active_span(const struct drx_cfg *c, const struct drx_state *s, uint64_t t_from, uint64_t t_to);
/* Whether drx-onDurationTimer runs at t, counting the PDCCHs that ended
 * by `cut` only (TS 38.321 5.7: "considering grants/assignments ...
 * received until 4 ms prior to symbol n"). */
int gnb_drx_on_duration(const struct drx_cfg *c, const struct drx_state *s, uint64_t t, uint64_t cut);
/* 4 ms in Tc. */
uint64_t gnb_drx_4ms_tc(void);

/* A PDCCH that ended at pdcch_end indicates a transmission; new_tx: a
 * new one (drx-InactivityTimer). */
void gnb_drx_on_pdcch(const struct drx_cfg *c, struct drx_state *s, uint64_t pdcch_end, int new_tx);
/* The PDCCH indicates a DL transmission on process pid whose HARQ
 * feedback is carried by a transmission ending at fb_end: drx-HARQ-RTT-
 * TimerDL from there (the end of symbol fb_end_sym - 1 of slot fb_abs),
 * drx-RetransmissionTimerDL stopped. Called again
 * when the feedback moves (onto a PUSCH). */
/* rtt_tc: the UE-gNB RTT the NTN timers add (HARQ-RTT-TimerDL-NTN /
 * -UL-NTN, TS 38.321 5.7), 0 for the plain timers. */
void gnb_drx_dl_tx(const struct drx_cfg *c, struct drx_state *s, unsigned pid, uint64_t fb_abs, unsigned fb_end_sym,
                   uint64_t rtt_tc);
/* The block of pid was not decoded (a NACK): drx-RetransmissionTimerDL
 * from the RTT timer's expiry. */
void gnb_drx_dl_nack(const struct drx_cfg *c, struct drx_state *s, unsigned pid);
/* The PDCCH indicates an UL transmission on pid, the PUSCH ending at
 * symbol end_sym of slot pusch_abs: drx-RetransmissionTimerUL stopped, and started at the
 * expiry of drx-HARQ-RTT-TimerUL counted from there. */
void gnb_drx_ul_tx(const struct drx_cfg *c, struct drx_state *s, unsigned pid, uint64_t pusch_abs, unsigned end_sym,
                   uint64_t rtt_tc);
/* One millisecond in Tc. */
uint64_t gnb_drx_ms_tc(void);

#endif /* GNB_DRX_H */
