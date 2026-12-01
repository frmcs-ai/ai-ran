/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_cell_sched.h - the cell-level MAC scheduler that ties the per-UE
 * model (gnb_ue_sched) together with QoS (gnb_qos), DRX (gnb_drx), beam /
 * MU-MIMO (gnb_mimo), PUCCH (gnb_pucch) and SRS/CSI (gnb_srs_csi). Per
 * slot it:
 *   1. gates each UE by DRX Active Time,
 *   2. computes a proportional-fair metric weighted by QoS priority and
 *      GBR deficit,
 *   3. picks the DL winner (and an MU-MIMO partner if pairable),
 *   4. picks the UL winner from SR/BSR demand,
 *   5. places the HARQ-ACK PUCCH, periodic SRS and CSI-RS,
 * and returns the winners for the slot loop to hand to the oai_sched
 * builders. TS 38.214 / 38.321 / 38.213.
 */
#ifndef GNB_CELL_SCHED_H
#define GNB_CELL_SCHED_H

#include <stdint.h>
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_qos.h"
#include "sched/gnb_drx.h"
#include "sched/gnb_mimo.h"
#include "sched/gnb_pucch.h"
#include "sched/gnb_srs_csi.h"

/* Per-UE subsystem state, parallel to gnb_sched.ue[]. */
struct gnb_cell_ue {
    struct qos_ctx    qos;
    struct drx_cfg    drx_cfg;
    struct drx_state  drx;
    struct beam_state beam;
    struct srs_cfg    srs_cfg;
    struct srs_meas   srs;
    /* An aperiodic SRS the scheduler triggered by DCI and expects in
     * slot srs_armed_abs (TS 38.214 6.2.1): held in that slot's UL map
     * and armed in its UL_TTI. */
    uint8_t           srs_armed;
    uint64_t          srs_armed_abs;
    struct csi_cfg    csi_cfg;
    int               sr_pucch_res;   /* dedicated SR PUCCH resource idx  */
    uint8_t           dedicated_ready;/* the UE acknowledged Msg4 (RRCSetup
                                       * with its CellGroupConfig), so it
                                       * monitors SearchSpace#5 for DCI
                                       * 0_1/1_1 (TS 38.213 10.1)          */
    /* The proportional-fair averages of the rate served (downlink) and
     * granted (uplink), bits per slot in Q16, current to slot rate_tick:
     * decayed by (1 - alpha)^(slots since) when next read or served
     * (gnb_cell_rate_fold), never walked per slot. */
    uint64_t          dl_avg_q16;
    uint64_t          ul_avg_q16;
    uint64_t          rate_tick;
    uint8_t           dl_warm, ul_warm;   /* the average not yet started (gnb_cell_ue_add) */
    /* Head-of-line delay of queued DL data: the millisecond the UE
     * first had data the scheduler had not yet served. Compared against
     * the 5QI packet delay budget, this is what turns "which UE has the
     * best channel" into "which UE is closest to breaking its
     * contract".
     *
     * TS 23.501 5.7.3.4: "The Packet Delay Budget (PDB) defines an
     * upper bound for the time that a packet may be delayed between
     * the UE and the N6 termination point at the UPF." The DU owns
     * only part of that budget, so the head-of-line age is the share
     * it can actually observe. */
    uint32_t          dl_hol_ms;
    uint8_t           dl_hol_valid;
};

struct gnb_cell {
    struct gnb_sched      core;                       /* HARQ / demand / LA */
    struct gnb_cell_ue    ue[GNB_SCHED_MAX_UES];
    struct gnb_pucch_pool pucch;
    uint16_t              dl_bwp_rb, ul_bwp_rb;
    uint32_t              now_ms;     /* cell clock, advanced by the tick */
    uint16_t              now_sfn;    /* the slot being planned (round robin's clock) */
    uint8_t               now_slot;
    uint16_t              qos_time_remainder; /* numerator for 10 ms/frame */
    uint64_t              tick;       /* slots since the cell started (the PF averages' clock) */
};

void gnb_cell_init(struct gnb_cell *c, uint16_t dl_bwp_rb, uint16_t ul_bwp_rb, uint16_t pucch_hopping_id);

/* The layers of a new PUSCH: the rank the PHY measured on the UE's SRS
 * (TS 38.214 6.1.1.1, codebook-based), capped by PUSCH-Config maxRank and
 * the configured maximum; one without a measurement. */
uint8_t gnb_ul_layers_new(const struct srs_meas *m, uint8_t pusch_max_rank, uint8_t ul_max_layers);

/* Add / find a UE and allocate its cell-side state. Only pushed SRB/CSI
 * policy is applied; DRX and SRS stay unconfigured until the matching
 * RRC configuration is installed. */
struct gnb_ue_ctx *gnb_cell_ue_add(struct gnb_cell *c, uint16_t rnti, uint32_t ue_id);
struct gnb_cell_ue *gnb_cell_ue_ext(struct gnb_cell *c, uint16_t rnti);

/* Per-slot bookkeeping: advance token buckets + DRX + PF averages. */
void gnb_cell_slot_tick(struct gnb_cell *c, uint16_t sfn, uint8_t slot);

/* Order every UE with demand, most deserving first, and return how many
 * were written to out[]. A slot holds as many UEs as its PRBs allow, so
 * the plan walks the list allocating until they run out; which UEs may be
 * scheduled at all this slot (DRX Active Time) is the plan's gate
 * (plan_drx_may_schedule).
 *
 * Uplink: a retransmission and a pending Scheduling Request first (the
 * policy bonuses), then proportional fairness - the rate the UE's channel
 * carries over the rate it has been granted. Downlink: proportional
 * fairness weighted by QoS priority, delay budget and GBR deficit, a
 * retransmission first; `has_dl_data` reports whether a UE (by rnti) has
 * downlink data queued. */
/* The slice of a UE for the ranking (GNB_SLICE_NONE for none): the pass
 * keeps the best policy sched_candidates_per_slot UEs of EACH slice, so
 * a slice's PRB share is never left idle behind another's better
 * channels, and merges them by the metric into `out` (at most `max`). */
typedef uint8_t (*gnb_cell_slice_fn)(uint16_t rnti, void *arg);
unsigned gnb_cell_order_ul(struct gnb_cell *c, gnb_cell_slice_fn slice_of, void *arg, uint16_t *out, unsigned max);
unsigned gnb_cell_order_dl(struct gnb_cell *c, int (*has_dl_data)(uint16_t rnti, void *arg),
                           gnb_cell_slice_fn slice_of, void *arg, uint16_t *out, unsigned max);
/* The bytes the core counted served (dl_bytes_served / ul_bytes_served)
 * into the UE's PF averages at the cell's current slot: called where
 * they were served, so the average is exact to the slot. */
void gnb_cell_rate_fold(struct gnb_cell *c, struct gnb_ue_ctx *u);
/* The UE's averages now, bits per slot (downlink served, uplink granted). */
uint32_t gnb_cell_dl_avg_bits(struct gnb_cell *c, struct gnb_ue_ctx *u);
uint32_t gnb_cell_ul_avg_bits(struct gnb_cell *c, struct gnb_ue_ctx *u);

/* Connected UE most overdue a polling grant, or 0 if none is due.
 *
 * Demand-driven scheduling alone cannot recover a UE whose Scheduling
 * Request was lost: it has data, no grant, and no way to ask again
 * until its next SR occasion -- and after sr-TransMax attempts
 * TS 38.321 5.4.4 makes it abandon PUCCH and re-run Random Access:
 * "notify RRC to release PUCCH for all Serving Cells", "clear any
 * configured downlink assignments and uplink grants". The SR itself
 * carries no volume -- it "is used for requesting UL-SCH resources for
 * new transmission" and nothing more -- so a lost one is invisible.
 * Polling covers that loss, but it must cover EVERY connected UE:
 * polling only one leaves the rest with no recovery path at all. */
uint16_t gnb_cell_pick_poll(struct gnb_cell *c, uint32_t frame, uint32_t poll_frames);

/* Feed measurements. */
void gnb_cell_on_srs(struct gnb_cell *c, uint16_t rnti, const struct srs_meas *m);
void gnb_cell_on_beam(struct gnb_cell *c, uint16_t rnti, const int16_t *rsrp, uint8_t n);

#endif /* GNB_CELL_SCHED_H */
