/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_sched.c — MCS + TBS helpers. TS 38.214 §5.1.3.2 step 1: "The UE shall first determine the number of REs (NRE) within
 * the slot" and quantises N_info to a table entry.
 */
#include "sched/gnb_ctx.h"
#include "mac/mac_sched.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

#include <stddef.h>
#include "mac/mac_tbs.h"

const struct mac_mcs_entry *mac_mcs_entry_tab(uint8_t table, uint8_t mcs) {
    if (table >= MAC_MCS_TABLES || mcs >= 32) return NULL;
    return &mac_mcs_tables[table][mcs];
}

const struct mac_mcs_entry *mac_mcs_entry_mcs1(uint8_t mcs) { return mac_mcs_entry_tab(0u, mcs); }

uint8_t mac_mcs_data_max(uint8_t table) {
    if (table >= MAC_MCS_TABLES) table = 0u;
    uint8_t last = 0u;
    for (uint8_t i = 0; i < 32u; i++) if (mac_mcs_tables[table][i].rate_x2048) last = i;
    return last;
}

/* Qm x R, R x 2048: the spectral efficiency x 2048. */
static uint32_t eff(const struct mac_mcs_entry *e) { return (uint32_t)e->qm * (uint32_t)e->rate_x2048; }

/* The highest data MCS of `table` at or below efficiency `want`, -1 none. */
static int mcs_at_or_below(uint8_t table, uint32_t want) {
    int best = -1;
    const uint8_t max = mac_mcs_data_max(table);
    for (int i = 0; i <= max; i++) if (eff(&mac_mcs_tables[table][i]) <= want) best = i;
    return best;
}

uint8_t mac_mcs_translate(uint8_t from_table, uint8_t to_table, uint8_t mcs) {
    if (from_table >= MAC_MCS_TABLES || to_table >= MAC_MCS_TABLES) return 0u;
    if (from_table == to_table) return mcs;
    const uint8_t m = mcs > mac_mcs_data_max(from_table) ? mac_mcs_data_max(from_table) : mcs;
    const int t = mcs_at_or_below(to_table, eff(&mac_mcs_tables[from_table][m]));
    return t < 0 ? 0u : (uint8_t)t;
}

/* TBS per the FULL TS 38.214 §5.1.3.2 procedure -- the clause's own
 * two-codeword opening ("In case the higher layer parameter
 * maxNrofCodeWordsScheduledByDCI in PDSCH-config indicates that two
 * codeword transmission is enabled") is the caller's, sizing each
 * enabled block on its own MCS and layers; per block what runs is
 * quantisation + TBS-table lookup, delegated to
 * mac_tbs_std_mcs1 — the same
 * computation the UE performs from the DCI, byte-verified against the
 * reference SIB1 (101 B at 16 RB / MCS 4 / 84 REs). The historical
 * step-2 approximation this replaced diverged from the standard TBS by
 * up to a few bytes per allocation. */
uint32_t mac_tbs_compute(uint8_t mcs, uint32_t n_prb, uint32_t n_re_per_prb,
                         uint8_t nof_layers)
{
    return mac_tbs_std_mcs1(mcs, n_prb, n_re_per_prb, nof_layers);
}

/* TS 38.214 Table 5.2.2.1-2, "4-bit CQI Table": what the UE's report
 * MEANS -- a modulation and a code rate, hence a spectral efficiency.
 * Index 0 is "out of range".
 *
 *   1 QPSK 78    2 QPSK 120   3 QPSK 193   4 QPSK 308   5 QPSK 449
 *   6 QPSK 602   7 16QAM 378  8 16QAM 490  9 16QAM 616  10 64QAM 466
 *   11 64QAM 567 12 64QAM 666 13 64QAM 772 14 64QAM 873 15 64QAM 948
 */
/* How much MORE spectral efficiency than the UE reported the scheduler
 * is willing to ask for, in MCS steps. CONFIGURATION, not specification:
 * the clause fixes what a CQI means, never which MCS a gNB picks from
 * it. Zero asks for exactly the reported efficiency.
 *
 * This replaced a hand-written table that sat 2 to 3 steps above the
 * match at almost every index while claiming to be efficiency-matched.
 * No single offset reproduces it exactly (it was +2 at CQI 2, 3 and 9,
 * +3 at CQI 5 and 6), which is itself the tell that it was not derived
 * from anything.
 *
 * There is no built-in value, and zero is not one: zero is a REAL
 * setting here ("ask for exactly what was reported"), so it cannot
 * double as "nobody chose". The flag is what separates them -- without
 * it, a deployment that never mentions the offset and one that
 * deliberately sets it to 0 produce the same scheduler, and only one of
 * them was a decision. */
/* This module's state, one per cell (sched/gnb_ctx.h). */
struct mac_state {
    int8_t  cqi_mcs_offset;
    uint8_t cqi_mcs_offset_configured;
};
static void mac_state_init(void *p)
{
    struct mac_state *s = p;
    (void)s;
}
static struct mac_state *MS(void)
{
    return gnb_ctx_state(GNB_CTX_MAC, sizeof(struct mac_state), mac_state_init);
}

void mac_mcs_cqi_offset_set(int8_t steps) {
    MS()->cqi_mcs_offset = steps;
    MS()->cqi_mcs_offset_configured = 1;
}

int8_t mac_mcs_cqi_offset(void) {
    if (!MS()->cqi_mcs_offset_configured)
        GNB_ERROR("cqi-mcs-offset-unconfigured",
                  "link adaptation read the CQI->MCS offset before any "
                  "deployment set it; 0 is being used but nobody chose "
                  "it. Set scheduler.cqi_mcs_offset.");
    return MS()->cqi_mcs_offset;
}

uint8_t mac_mcs_from_cqi_tab(uint8_t mcs_table, uint8_t cqi_table, uint8_t cqi) {
    if (mcs_table >= MAC_MCS_TABLES || cqi_table >= MAC_CQI_TABLES) return 0u;
    if (cqi > 15u) cqi = 15u;
    const struct mac_mcs_entry *c = &mac_cqi_tables[cqi_table][cqi];
    if (c->rate_x2048 == 0u) return 0u;           /* CQI 0: out of range */
    /* Highest MCS whose spectral efficiency does not exceed the CQI's:
     * Qm x R on both sides, exact integer arithmetic. */
    const int best = mcs_at_or_below(mcs_table, eff(c));
    if (best < 0) return 0u;                      /* below MCS 0 */
    int out = best + (int)MS()->cqi_mcs_offset;
    if (out < 0) out = 0;
    if (out > (int)mac_mcs_data_max(mcs_table)) out = mac_mcs_data_max(mcs_table);
    return (uint8_t)out;
}

uint8_t mac_mcs_from_cqi(uint8_t cqi) { return mac_mcs_from_cqi_tab(0u, 0u, cqi); }

uint32_t mac_prb_for_bytes(uint8_t mcs, uint32_t bytes,
                           uint32_t n_re_per_prb, uint8_t nof_layers)
{
    return mac_prb_for_bytes_std(mcs, bytes, n_re_per_prb, nof_layers);
}
