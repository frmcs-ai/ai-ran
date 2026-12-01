/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_meas_gap.h - a UE's FR1 measurement gaps (TS 38.331 5.5.2.9, GapConfig):
 * "the first subframe of each gap occurs at an SFN and subframe meeting the
 * following condition: SFN mod T = FLOOR(gapOffset/10); subframe = gapOffset
 * mod 10; with T = MGRP/10", the UE starting mgta before it, for mgl. During
 * a gap the UE neither monitors the PDCCH nor receives the DL-SCH, nor sends
 * HARQ feedback, SR, CSI, SRS or UL-SCH (TS 38.321 5.14).
 */
#ifndef GNB_MEAS_GAP_H
#define GNB_MEAS_GAP_H

#include <stdint.h>

struct gnb_meas_gap {
    uint8_t  on;
    uint8_t  offset;            /* gapOffset, 0 .. MGRP - 1 */
    uint16_t mgrp_q, mgl_q, mgta_q;   /* quarters of a ms */
    uint64_t from_abs;          /* the slot from which the UE applies it */
};

/* The gap of GapConfig indexes (mgl, mgrp, mgta: the ENUMERATED values'
 * positions); enable 0 releases it. 0, or -EINVAL for a value GapConfig does
 * not have or a gapOffset outside 0 .. MGRP - 1. */
int gnb_meas_gap_set(struct gnb_meas_gap *g, int enable, uint8_t offset, uint8_t mgl, uint8_t mgrp, uint8_t mgta,
                     uint64_t from_abs);
/* Whether symbols [first, end) of absolute slot abs (numerology mu) overlap
 * a gap the UE applies there. */
int gnb_meas_gap_overlaps(const struct gnb_meas_gap *g, uint8_t mu, uint64_t abs, unsigned first, unsigned end);

#endif /* GNB_MEAS_GAP_H */
