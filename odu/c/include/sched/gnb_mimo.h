/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_mimo.h - beam management. TS 38.213 clause 6, Link recovery
 * procedures: "A UE can be provided, for each BWP of a serving cell, a
 * set of periodic CSI-RS resource configuration indexes by
 * failureDetectionResourcesToAddModList and a set of periodic CSI-RS
 * resource configuration indexes and/or SS/PBCH block indexes by
 * candidateBeamRSList" for radio link quality measurements.
 * The clause says "The physical layer in the UE assesses the radio link
 * quality" against the configured resources.
 * TS 38.321 5.17 defines the UE-side procedure:
 * "The MAC entity may be configured by RRC per Serving Cell or per
 * BFD-RS set with a beam failure recovery procedure which is used for
 * indicating to the serving gNB of a new SSB or CSI-RS when beam
 * failure is detected" and identifies BFI_COUNTER among "The following
 * UE variables". This gNB therefore consumes UE/L1 beam reports; it does
 * not run a second UE BFI counter or invent beamFailureInstanceMaxCount.
 * MU-MIMO pairing follows TS 38.214 5.1, the "UE procedure for receiving
 * the physical downlink shared channel". Beam management tracks the best
 * SSB/CSI-RS beam per UE from L1-RSRP reports; MU-MIMO pairs spatially-
 * separable UEs to co-schedule on the same PRBs.
 */
#ifndef GNB_MIMO_H
#define GNB_MIMO_H

#include <stdint.h>
#include "common/gnb_capacity.h"

/* How many SS/PBCH beams a per-UE L1-RSRP report can carry.
 *
 * TS 38.331 ServingCellConfigCommonSIB fixes the representation:
 *
 *   ssb-PositionsInBurst              CHOICE {
 *          shortBitmap                       BIT STRING (SIZE (4)),
 *          mediumBitmap                      BIT STRING (SIZE (8)),
 *          longBitmap                        BIT STRING (SIZE (64))
 *
 * -- so 64 is the representation ceiling. The configured ssb_mask and
 * report length select active beams; this constant is only buffer
 * capacity, not an operational cell default. */
#define GNB_SSB_BEAM_INDEX_COUNT 64u

/* Per-UE beam state. */
struct beam_state {
    uint8_t  best_ssb;              /* index of the strongest SSB beam    */
    int16_t  ssb_rsrp_dbm[GNB_SSB_BEAM_INDEX_COUNT]; /* L1-RSRP per beam         */
    uint8_t  tci_state;            /* active DL TCI (beam) for PDSCH/PDCCH*/
    uint16_t pmi;                  /* reported precoder (for MU pairing)  */
    uint8_t  rank;                 /* reported rank                       */
};

/* Fold an L1-RSRP report (per SSB beam) and pick the best beam +
 * update the active TCI. rsrp is dBm per SSB index (n up to 8). */
void gnb_beam_report(struct beam_state *b, const int16_t *rsrp_dbm, uint8_t n);


/* Whether two rank-one UEs can share resource blocks in a slot: by the
 * normalised correlation of their sounded channels (SRS Channel I/Q
 * Matrix, srs_meas.chan_*) when both were sounded over the same
 * antennas - at most corr_max_q8 / 256 - else by their beams (gnb_mu_pair).
 * srs_a / srs_b may be NULL. */
struct srs_meas;
int gnb_mu_compatible(const struct beam_state *a, const struct srs_meas *sa,
                      const struct beam_state *b, const struct srs_meas *sb, uint16_t corr_max_q8);

/* MU-MIMO pairing: given N UEs' beam states, decide whether ue_a and
 * ue_b can be co-scheduled on the same PRBs this slot - true when they
 * use sufficiently different beams (different best_ssb) or orthogonal
 * precoders (different PMI) and both are rank-1. */
int gnb_mu_pair(const struct beam_state *a, const struct beam_state *b);

#endif /* GNB_MIMO_H */
