/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_slice.h - the RRM slice policy the scheduler applies per slot:
 * the RRMPolicyRatio entries of the NRCellDU with resourceType PRB,
 * PRB_DL or PRB_UL (local codecs/api/yang/3gpp/_3gpp-nr-nrm-rrmpolicy.yang,
 * TS 28.541 RRMPolicyRatio), one entry per S-NSSAI of a
 * rRMPolicyMemberList.
 *
 *   rRMPolicyMaxRatio       "the maximum percentage of radio resource
 *                            that can be used by the associated
 *                            rRMPolicyMemberList"
 *   rRMPolicyMinRatio       "the minimum percentage of radio resources
 *                            that can be used by the associated
 *                            rRMPolicyMemberList. The minimum percentage
 *                            of radio resources including at least one
 *                            of prioritized resources and dedicated
 *                            resources."
 *   rRMPolicyDedicatedRatio "the percentage of radio resource that
 *                            dedicatedly used by the associated
 *                            rRMPolicyMemberList"
 *
 * Per slot and direction the percentages become PRB counts of the grid
 * (rounded down): a slice never allocates above its max; the dedicated
 * PRBs of every other slice are never given away; the prioritized PRBs
 * of another slice (its min above its dedicated share) are kept for it
 * while a UE of that slice has something to send in the slot, and free
 * for everybody otherwise. The YANG's sums ("The sum of the
 * rRMPolicyMinRatio values ... shall be less or equal 100", the same for
 * the dedicated ratios) are the validation.
 */
#ifndef GNB_SLICE_H
#define GNB_SLICE_H

#include <stdint.h>
#include "common/gnb_capacity.h"

#define GNB_SLICE_MAX   GNB_PRB_GRID_SLICE_CAPACITY   /* policy entries the build carries */
#define GNB_SLICE_NONE  0xffu                         /* a UE with no policy entry */

/* One RRMPolicyRatio member: its S-NSSAI (TS 23.003 28.4.2: SST, SD
 * present or absent) and the three ratios per direction (percent). */
struct gnb_slice_policy {
    uint8_t  sst;
    uint8_t  sd_present;
    uint32_t sd;                       /* 24 bits */
    uint8_t  dl_max_pct, dl_min_pct, dl_dedicated_pct;
    uint8_t  ul_max_pct, ul_min_pct, ul_dedicated_pct;
    /* The O-RAN RRMPolicyRBAlloc of the S-NSSAI per direction
     * (o-ran-o1-odu-rballoc: "the resource segment defined as the
     * combination of starting position of common resource block (CRB)
     * allocation and number of physical resource blocks"), as carrier PRBs:
     * the S-NSSAI's PDSCHs / PUSCHs lie in [rb_start, rb_start + rb_count).
     * rb_count 0: no segment. */
    uint16_t dl_rb_start, dl_rb_count, ul_rb_start, ul_rb_count;
};

/* The PRB counts of one slice for one direction and grid. */
struct gnb_slice_prb {
    uint16_t max, min, dedicated;
    uint8_t  seg;                      /* an RB segment confines the slice ... */
    uint16_t seg_lo, seg_hi;           /* ... to [seg_lo, seg_hi) of the grid */
};

/* Install the policy (a copy; 0 entries clears it). Refused (-1) when an
 * entry repeats an S-NSSAI, a ratio is above 100, dedicated exceeds min
 * or min exceeds max for a direction, or the sums of the min or the
 * dedicated ratios of a direction exceed 100. */
int      gnb_slice_policy_set(const struct gnb_slice_policy *list, unsigned n);
unsigned gnb_slice_policy_get(struct gnb_slice_policy *out, unsigned cap);
/* The scheduler's worker, once per slot: the table in force for the slot
 * being planned becomes the latest accepted. */
void     gnb_slice_pin(void);
unsigned gnb_slice_policy_count(void);

/* The entry an S-NSSAI belongs to, GNB_SLICE_NONE without one. */
uint8_t  gnb_slice_index_of(uint8_t sst, uint8_t sd_present, uint32_t sd);

/* The PRB counts of every entry for a direction (0 = downlink, 1 =
 * uplink) on a grid of n_prb PRBs; returns the number of entries. */
unsigned gnb_slice_prb_table(int uplink, uint16_t n_prb, struct gnb_slice_prb *out, unsigned cap);

#endif /* GNB_SLICE_H */
