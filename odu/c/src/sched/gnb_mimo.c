/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_mimo.c - see gnb_mimo.h.
 */
#include "sched/gnb_mimo.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <string.h>

/* Beam failure in the specification is not a gNB-local RSRP floor.
 * TS 38.213 6 measures against configured resources -- "A UE can be
 * provided, for each BWP of a serving cell, a set of periodic CSI-RS
 * resource configuration indexes by failureDetectionResourcesToAddModList
 * and a set of periodic CSI-RS resource configuration indexes and/or
 * SS/PBCH block indexes by candidateBeamRSList". TS 38.321 5.17 says
 * recovery is "used for indicating to the serving gNB of a new SSB or
 * CSI-RS" and explicitly calls BFI_COUNTER a UE variable. The unused
 * gNB-side counter and its fixed trigger were therefore removed instead
 * of being disguised as a deployment setting for a procedure this side
 * does not execute.
 *
 * The clause says "The physical layer in the UE assesses the radio link
 * quality" using configured RS sets, not a module-local RF floor. */

void gnb_beam_report(struct beam_state *b, const int16_t *rsrp_dbm, uint8_t n) {
    if (n > GNB_SSB_BEAM_INDEX_COUNT) return;
    uint8_t best = 0; int16_t best_rsrp = -32768;
    for (uint8_t i = 0; i < n; i++) {
        b->ssb_rsrp_dbm[i] = rsrp_dbm[i];
        if (rsrp_dbm[i] > best_rsrp) { best_rsrp = rsrp_dbm[i]; best = i; }
    }
    b->best_ssb = best;
    b->tci_state = best;   /* activate the TCI state mapped to the best beam */
}


int gnb_mu_pair(const struct beam_state *a, const struct beam_state *b) {
    /* Co-schedule only rank-1 UEs (single-layer each) whose spatial
     * signatures separate: different SSB beam, or same beam but different
     * reported precoder. Anything higher rank keeps the PRBs to itself. */
    if (a->rank > 1 || b->rank > 1) return 0;
    if (a->best_ssb != b->best_ssb) return 1;
    if (a->pmi != b->pmi) return 1;
    return 0;
}

#include "sched/gnb_srs_csi.h"

int gnb_mu_compatible(const struct beam_state *a, const struct srs_meas *sa,
                      const struct beam_state *b, const struct srs_meas *sb, uint16_t corr_max_q8)
{
    if (a->rank > 1 || b->rank > 1) return 0;
    if (sa && sb && sa->chan_valid && sb->chan_valid && sa->chan_n && sa->chan_n == sb->chan_n) {
        /* |h_a^H h_b|^2 <= thr^2 |h_a|^2 |h_b|^2: the samples are 16-bit, so
         * a dot product over 32 antennas holds in 64 bits; the squares in
         * doubles. */
        int64_t re = 0, im = 0, pa = 0, pb = 0;
        for (unsigned g = 0; g < sa->chan_n; g++) {
            const int64_t ar = sa->chan_re[g], ai = sa->chan_im[g], br = sb->chan_re[g], bi = sb->chan_im[g];
            re += ar * br + ai * bi; im += ai * br - ar * bi;
            pa += ar * ar + ai * ai; pb += br * br + bi * bi;
        }
        if (pa > 0 && pb > 0) {
            const double c2 = ((double)re * (double)re + (double)im * (double)im) / ((double)pa * (double)pb);
            const double t = (double)corr_max_q8 / 256.0;
            return c2 <= t * t;
        }
    }
    return gnb_mu_pair(a, b);
}
