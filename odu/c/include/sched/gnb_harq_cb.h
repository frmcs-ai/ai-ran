/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_harq_cb.h - the Type-1 HARQ-ACK codebook of the cell (TS 38.213
 * 9.1.2.1): the occasions for candidate PDSCH receptions a UE counts in
 * the codebook of an uplink slot, from the cell's configuration alone.
 *
 * The cell's case of the clause's pseudo-code: one serving cell, a DL
 * and an UL BWP of one SCS (2^(mu_DL - mu_UL) = 1, so N_k = 1 and every
 * slot timing value counts), no subslotLengthForPUCCH, no
 * ca-SlotOffset, no PDSCH repetition (N_PDSCH^repeat,max = 1), no
 * multi-PDSCH lists or time-domain bundling, no BWP change, and
 * tdd-UL-DL-ConfigurationCommon only.
 */
#ifndef GNB_HARQ_CB_H
#define GNB_HARQ_CB_H

#include <stdint.h>
#include "gnb_cell.h"
#include "sched/gnb_radio_cfg.h"

/* The occasions of one uplink slot n_U. */
struct gnb_type1_cb {
    uint8_t n_occ;         /* M_A,c: the codebook's occasions */
    /* By slot timing value K1 (0..15): the occasion of a PDSCH in slot
     * n_U - K1, or -1 when K1 is not in the set or that slot is none. */
    int8_t  occ_of_k1[16];
};

/* The set K1 (TS 38.213 9.1.2.1 a): dl-DataToUL-ACK for a UE that
 * monitors DCI format 1_1 (the cell has a UE-specific search space,
 * dci11_bits != 0), "{1, 2, 3, 4, 5, 6, 7, 8}" for one that monitors DCI
 * format 1_0 only. Returns the count, values in out[]. */
unsigned gnb_type1_k1_set(const struct gnb_radio_cfg *r, uint8_t out[8]);

/* The occasions of uplink slot `ul_slot` (slot of the frame): the downlink
 * slots K1 before it - on a non-terrestrial cell 2^mu K_offset slots earlier
 * still, koffset_slots (TS 38.213 9: a reference to slot n_U - K1 is slot
 * n_U - K1 - 2^mu K_offset). 0, or -EINVAL without a configuration. */
int gnb_type1_occasions(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t ul_slot,
                        uint16_t koffset_slots, struct gnb_type1_cb *out);

/* The occasions the pseudo-code gives downlink slot `dl_slot` for a UE
 * that indicates a capability to receive more than one unicast PDSCH per
 * slot (the rows grouped by their last symbol); a UE without it counts
 * one when any row fits. The codebook is the same for every UE only when
 * this is at most 1 in every slot. */
unsigned gnb_type1_slot_groups(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t dl_slot);

/* HARQ-ACK bits per occasion: two with maxNrofCodeWordsScheduledByDCI
 * n2 (no harq-ACK-SpatialBundlingPUCCH is configured), else one. */
static inline unsigned gnb_type1_bits_per_occasion(const struct gnb_radio_cfg *r)
{
    return r && r->pdsch_max_codewords == 2u ? 2u : 1u;
}

#endif /* GNB_HARQ_CB_H */
