/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_qos.h - QoS flow / DRB / logical-channel model and the 5QI table
 * that drives scheduling priority, delay budget and GBR (TS 23.501
 * Table 5.7.4-1 5QI characteristics; TS 38.331 LogicalChannelConfig;
 * TS 38.321 5.4.3.1.1: "The Logical Channel Prioritization (LCP)
 * procedure is applied whenever a new transmission is performed").
 *
 * A UE carries QoS flows (identified by QFI) mapped to DRBs; each DRB is
 * a logical channel (LCID) with a priority, prioritised bit rate (PBR)
 * and bucket-size duration (BSD). SRBs are logical channels too, with the
 * highest priority. The scheduler asks this module for the per-LCH token
 * state (for LCP multiplexing) and the per-UE aggregate priority /
 * GBR-deficit (for the cell-level PF metric).
 */
#ifndef GNB_QOS_H
#define GNB_QOS_H

#include <stdint.h>
/* GNB_MAX_LCH: how many indices an array addressed BY LCID needs, from
 * TS 38.321 Table 6.2.1-1. Held once, there. */
#include "sched/gnb_ue_sched.h"

/* 5QI characteristics (subset of TS 23.501 Table 5.7.4-1). */
struct qos_5qi_char {
    uint8_t  fiveqi;
    uint8_t  resource_type;   /* 0=non-GBR, 1=GBR, 2=delay-critical GBR   */
    uint8_t  priority_level;  /* 1 (highest) .. 127                       */
    uint16_t pdb_ms;          /* packet delay budget                      */
    uint8_t  per_exp;         /* packet error rate = 10^-per_exp          */
    /* No guaranteed flow bit rate: Table 5.7.4-1's columns are Resource
     * Type, Default Priority Level, Packet Delay Budget, Packet Error
     * Rate, Default Maximum Data Burst Volume and Default Averaging
     * Window. A GFBR is per QoS flow (struct qos_lch gfbr_kbps). */
};

/* Look up 5QI characteristics; NULL if unknown. */
const struct qos_5qi_char *qos_5qi(uint8_t fiveqi);

/* One logical channel (SRB or DRB). TS 38.321 5.4.3.1.1: "RRC controls
 * the scheduling of uplink data by signalling for each logical channel
 * per MAC entity: - priority where an increasing priority value
 * indicates a lower priority level." */
struct qos_lch {
    uint8_t  used;
    uint8_t  lcid;
    uint8_t  lcg;             /* logical channel group (0..7) for BSR     */
    uint8_t  priority;        /* 1 (highest) .. 16                        */
    uint32_t pbr_kbps;        /* prioritised bit rate; 0xffffffff = inf   */
    uint16_t bsd_ms;          /* bucket size duration                     */
    int64_t  bucket_bits;     /* Bj token bucket (may go negative)        */
    uint8_t  fiveqi;          /* 0 for SRB                                */
    uint32_t qfi;             /* QoS flow this DRB carries (0 for SRB)    */
    uint16_t dyn_pdb_ms;      /* the flow's Dynamic 5QI Descriptor PDB;
                               * 0: the standardised 5QI's              */
    uint32_t gfbr_kbps;       /* the flow's GFBR DL; 0: not a GBR flow    */
    uint8_t  override;        /* 1..16: the priority a RIC / dApp control
                               * applies instead of `priority`; 0 none    */
    uint8_t  backlog;         /* holds downlink data this slot (set by the
                               * scheduler's pass before it orders UEs)   */
};
/* The priority a channel is scheduled with: the control's, else the
 * configured one. */
static inline uint8_t qos_applied_priority(const struct qos_lch *l)
{
    return l->override ? l->override : l->priority;
}

/* Per-UE QoS context: its logical channels + GBR accounting. */
struct qos_ctx {
    /* Indexed BY LCID. TS 38.321 Table 6.2.1-1, "Values of LCID for
     * DL-SCH", gives codepoint 0 as "CCCH" and codepoints "1-32" as the
     * "Identity of the logical channel of DCCH, DTCH and multicast
     * MTCH" -- 33 indices, 0 through 32, which is GNB_MAX_LCH. Sized at
     * a literal 32, logical channel 32 was a legal identity this UE
     * could not be given: qos_lch_config() rejected it, so it never got
     * a priority, a bucket, or a place in the LCP order. */
    struct qos_lch lch[GNB_MAX_LCH];
    uint32_t bucket_ms;        /* the millisecond the buckets are current to (qos_bucket_fold) */
    /* The S-NSSAI of the UE's DRBs (F1 DRB Information, TS 38.473),
     * resolved to an RRM slice entry against the policy in force each
     * time it is needed (gnb_slice_index_of): sst 0 = no S-NSSAI yet. */
    uint8_t  snssai_sst, snssai_sd_present;
    uint32_t snssai_sd;
    uint8_t  lcp_rr;          /* LCP scan origin. TS 38.321 5.4.3.1.3:
                               * channels "are served in a strict
                               * decreasing priority order (regardless
                               * of the value of Bj) until either the
                               * data for that logical channel or the UL
                               * grant is exhausted, whichever comes
                               * first. Logical channels with equal
                               * applied priority should be served
                               * equally" -- so equal-priority ones be
                               * "served equally", so the scan rotates  */
};

/* Configure a logical channel. For SRBs pass fiveqi=0; dyn_pdb_ms and
 * gfbr_kbps 0 when the flow has no Dynamic 5QI Descriptor / is not GBR.
 * Returns 0/-1. */
int qos_lch_config(struct qos_ctx *q, uint8_t lcid, uint8_t lcg,
                   uint8_t priority, uint32_t pbr_kbps, uint16_t bsd_ms,
                   uint8_t fiveqi, uint32_t qfi, uint16_t dyn_pdb_ms, uint32_t gfbr_kbps);

/* Set the SRB1 LCP parameters qos_config_srbs applies. These are
 * the SAME values signalled to the UE in RRCSetup (LogicalChannelConfig
 * priority / prioritisedBitRate / bucketSizeDuration): the UE runs LCP
 * on what it was told and the scheduler on what is set here, so a
 * disagreement serves the two SRBs in an order neither side agreed to.
 * Called once at startup from the Go configuration path. Until it is
 * called SRB1 is unconfigured and carries no traffic. */
/* The logical channel leaves the UE's prioritisation (a released bearer). */
void qos_lch_remove(struct qos_ctx *q, uint8_t lcid);
void qos_srb_defaults(uint8_t prio, uint32_t pbr_kbps, uint16_t bsd_ms);

/* Read back the one configured SRB1 policy for another MAC consumer.
 * The cell scheduler and the per-UE MAC/RLC drain each keep their own
 * LCP state, but both must be initialized from the exact
 * LogicalChannelConfig signalled in RRCSetup. Returns 0 only after the
 * SMO/local configuration path has installed that policy. */
int qos_srb_policy(uint8_t *prio, uint32_t *pbr_kbps, uint16_t *bsd_ms);

/* Apply configured SRB1. SRB2 is installed only when its own RRC
 * configuration arrives; this function does not synthesize one. */
void qos_config_srbs(struct qos_ctx *q);

/* Token bucket. TS 38.321 5.4.3.1.1: "increment Bj by the product
 * PBR x T before every instance of the LCP procedure, where T is the
 * time elapsed since Bj was last incremented".
 * Add the Bj increment for `elapsed_ms`
 * across all channels (called once per slot with the slot duration). */
void qos_bucket_tick(struct qos_ctx *q, uint32_t elapsed_ms);
/* The buckets brought up to now_ms: PBR x the time since they were last
 * incremented, before an LCP instance reads or debits them. */
void qos_bucket_fold(struct qos_ctx *q, uint32_t now_ms);

/* LCP round. TS 38.321 5.4.3.1.3: channels "are served in a strict
 * decreasing priority order (regardless of the value of Bj) until
 * either the data for that logical channel or the UL grant is
 * exhausted, whichever comes first."
 * Highest-priority channel with data
 * and Bj > 0; failing that, highest-priority channel with data at all.
 * Ties rotate, so equal-priority channels are served equally -- which is
 * why `q` is not const. Returns the lcid, or 0xff if nothing has data.
 * `has_data(lcid)` reports whether a channel has anything to send. */
/* Tightest packet delay budget across this UE's active channels, in ms
 * (0 if it has none configured). The scheduling deadline the UE is
 * working against. */
uint16_t qos_ue_pdb_ms(const struct qos_ctx *q);

/* Sum of guaranteed flow bit rates over this UE's GBR channels, kbps.
 * 0 when the UE carries only non-GBR traffic. */
uint32_t qos_ue_gbr_kbps(const struct qos_ctx *q);

uint8_t qos_lcp_pick(struct qos_ctx *q,
                     int (*has_data)(uint8_t lcid, void *arg), void *arg);

/* Configured priority (1 = highest .. 16) of one logical channel, or
 * 0xff if that lcid is not configured on this UE. */
uint8_t qos_lch_priority(const struct qos_ctx *q, uint8_t lcid);

/* Debit `bytes` from a channel's bucket after multiplexing it. */
void qos_lch_debit(struct qos_ctx *q, uint8_t lcid, uint32_t bytes);

/* The UE's scheduling priority for the cell PF metric: the numerically
 * smallest LogicalChannelConfig priority across its CONFIGURED
 * channels == the most urgent (SRB dominates). Lower is more urgent.
 * This is the logical-channel priority TS 38.321 5.4.3.1.1 describes as
 * "priority where an increasing priority value indicates a lower
 * priority level", not the 5QI Default Priority Level of
 * qos_5qi_char.priority_level, and it does not filter on which channels
 * have data -- the caller has already established that the UE does. */
uint8_t qos_ue_priority(const struct qos_ctx *q);

#endif /* GNB_QOS_H */
