/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ptrs.c - PT-RS presence and densities (TS 38.214 5.1.6.3, 6.2.3.1).
 */
#include "sched/gnb_ptrs.h"
/* TS 38.214 Table 6.2.3.2-1, generated. */
#include "sched/gnb_ptrs_tp.gen.h"
#include "sched/gnb_radio_cfg.h"
#include "gnb_ptrs_kref.gen.h"

uint8_t gnb_ptrs_mcs4(uint8_t table)
{
    /* SPEC[TS 38.214 5.1.6.3]: "ptrs-MCS4 is not explicitly configured by higher layers but assumed 29 when MCS Table 5.1.3.1-1 or MCS Table 5.1.3.1-3 is used and 28 when MCS Table 5.1.3.1-2 is used" */
    return table == 1u ? 28u : 29u;
}

/* Tables 5.1.6.3-1/-2 (6.2.3.1-1/-2): L_PT-RS by the MCS against
 * ptrs-MCS1..4, K_PT-RS by the resource blocks against N_RB0, N_RB1; an
 * absent timeDensity gives L 1, an absent frequencyDensity K 2. Equal
 * thresholds leave their row empty ("the time density ... of the
 * associated row where both these thresholds appear ... is disabled"). */
static struct gnb_ptrs densities(uint8_t freq_n, const uint16_t f[2], uint8_t time_n, const uint8_t t[3],
                                 uint8_t mcs, uint8_t table, uint16_t n_rb)
{
    const struct gnb_ptrs none = { 0u, 0u, 0u };
    uint8_t l = 1u, k = 2u;
    if (time_n) {
        if (mcs < t[0]) return none;
        if (mcs < t[1]) l = 4u;
        else if (mcs < t[2]) l = 2u;
        else if (mcs < gnb_ptrs_mcs4(table)) l = 1u;
        else return none;                         /* no row of Table 5.1.6.3-1 */
    }
    if (freq_n) {
        if (n_rb < f[0]) return none;
        k = n_rb < f[1] ? 2u : 4u;
    }
    return (struct gnb_ptrs){ 1u, l, k };
}

struct gnb_ptrs gnb_ptrs_dl(const struct gnb_radio_cfg *r, uint8_t mcs, uint8_t table, uint16_t n_rb, uint8_t n_sym)
{
    const struct gnb_ptrs none = { 0u, 0u, 0u };
    /* SPEC[TS 38.214 5.1.6.3]: "If a UE is not configured with the higher layer parameter phaseTrackingRS in DMRS-DownlinkConfig, the UE assumes PT-RS is not present." */
    if (!r || !r->ptrs_dl_configured) return none;
    struct gnb_ptrs o;
    if (!r->ptrs_dl_time_count && !r->ptrs_dl_freq_count) {
        /* SPEC[TS 38.214 5.1.6.3]: "the scheduled MCS from Table 5.1.3.1-1 is smaller than 10, or" */
        /* SPEC[TS 38.214 5.1.6.3]: "the scheduled MCS from Table 5.1.3.1-2 is smaller than 5, or" */
        /* SPEC[TS 38.214 5.1.6.3]: "the number of scheduled RBs is smaller than 3, or" */
        if ((table == 0u && mcs < 10u) || (table == 1u && mcs < 5u) || n_rb < 3u) return none;
        o = (struct gnb_ptrs){ 1u, 1u, 2u };
    } else {
        o = densities(r->ptrs_dl_freq_count, r->ptrs_dl_freq, r->ptrs_dl_time_count, r->ptrs_dl_time, mcs, table, n_rb);
    }
    /* SPEC[TS 38.214 5.1.6.3]: "When the UE is receiving a PDSCH with allocation duration of 2 symbols as defined in Clause 7.4.1.1.2 of [4, TS 38.211] and if LPT-RS is set to 2 or 4, the UE shall assume PT-RS is not transmitted." */
    if (o.present && ((n_sym == 2u && o.l >= 2u) || (n_sym == 4u && o.l == 4u))) return none;
    return o;
}

struct gnb_ptrs_tp gnb_ptrs_ul_tp(const struct gnb_radio_cfg *r, uint16_t n_rb)
{
    struct gnb_ptrs_tp out = { 0u, 0u, 0u };
    if (!r || !r->ptrs_ul_tp_configured) return out;
    /* SPEC[TS 38.214 6.2.3.2]: "The UE shall assume no PT-RS is present when the"
     * the scheduled resource blocks are below the first threshold and
     * that threshold is above one. */
    if (n_rb < r->ptrs_ul_tp_sample_density[0] && r->ptrs_ul_tp_sample_density[0] > 1u) return out;
    unsigned band = 0u;
    for (unsigned i = 1; i < 5u; i++)
        if (n_rb >= r->ptrs_ul_tp_sample_density[i]) band = i;
    /* SPEC[TS 38.214 6.2.3.2]: "if the higher layer parameter sampleDensity indicates that the sample density thresholds NRB,i = NRB,i+1, then the"
     * a band between equal thresholds is empty, so the row above it
     * carries the bandwidth. */
    while (band + 1u < 5u && r->ptrs_ul_tp_sample_density[band] == r->ptrs_ul_tp_sample_density[band + 1u] &&
           n_rb >= r->ptrs_ul_tp_sample_density[band + 1u])
        band++;
    out.present = 1u;
    out.groups = gnb_ptrs_tp_groups[band].groups;
    out.samples = gnb_ptrs_tp_groups[band].samples;
    return out;
}

struct gnb_ptrs gnb_ptrs_ul(const struct gnb_radio_cfg *r, uint8_t mcs, uint8_t table, uint16_t n_rb, uint8_t n_sym)
{
    const struct gnb_ptrs none = { 0u, 0u, 0u };
    /* SPEC[TS 38.214 6.2.3]: "If a UE is not configured with the higher layer parameter phaseTrackingRS in the respective DMRS-UplinkConfig, the UE shall not transmit PT-RS." */
    if (!r || !r->ptrs_ul_configured) return none;
    /* SPEC[TS 38.214 6.2.3.1]: "if none of the higher layer parameters timeDensity and frequencyDensity in PTRS-UplinkConfig are configured, the UE shall assume LPT-RS = 1 and KPT-RS = 2." */
    struct gnb_ptrs o = densities(r->ptrs_ul_freq_count, r->ptrs_ul_freq, r->ptrs_ul_time_count, r->ptrs_ul_time,
                                  mcs, table, n_rb);
    /* SPEC[TS 38.214 6.2.3.1]: "When a UE is scheduled to transmit PUSCH with allocation duration of 2 symbols or less, and if LPT-RS is set to 2 or 4, the UE shall not transmit PT-RS." */
    if (o.present && ((n_sym <= 2u && o.l >= 2u) || (n_sym <= 4u && o.l == 4u))) return none;
    return o;
}

uint8_t gnb_ptrs_time_code(uint8_t l) { return l == 4u ? 2u : l == 2u ? 1u : 0u; }
uint8_t gnb_ptrs_freq_code(uint8_t k) { return k == 4u ? 1u : 0u; }

int gnb_ptrs_kref_ul(uint8_t dmrs_type, uint8_t port, uint8_t re_offset)
{
    if (dmrs_type < 1u || dmrs_type > 2u || port >= GNB_PTRS_KREF_PORTS || re_offset > 3u) return -1;
    const unsigned char v = gnb_ptrs_kref_ul_table[dmrs_type - 1u][port][re_offset];
    return v == 0xffu ? -1 : (int)v;
}
