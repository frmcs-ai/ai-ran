/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_bcast.c - the slot's fixed downlink content from the RRC stores:
 * SS/PBCH block and SIB1 on their occasions (TS 38.213 4.1, clause 13),
 * other SI in the first downlink slot of its window (TS 38.331
 * 5.2.2.3.2), the CSI-RS occasion (TS 38.211 7.4.1.5).
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "sched/gnb_si_store.h"
#include <string.h>

/* The next occasion of a period at or after `floor`. */
static uint64_t next_periodic(uint64_t floor, uint32_t period, uint32_t offset)
{
    if (period == 0u) return UINT64_MAX;
    const uint64_t base = (floor / period) * period + offset;
    return base >= floor ? base : base + period;
}

int plan_bcast_is_broadcast_slot(const struct plan *p, uint64_t abs)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    for (unsigned j = 0; j < r->ssb_count && j < GNB_RADIO_MAX_SSB; j++) {
        if (next_periodic(abs, r->ssb_period_slots, r->ssb_slot[j]) == abs) return 1;
        if (next_periodic(abs, r->sib1_period_slots, r->sib1_slot[j]) == abs) return 1;
    }
    return 0;
}

/* An other-SI PDCCH monitoring occasion, slot `a` of the SFN cycle:
 * searchSpaceOtherSystemInformation 0, SIB1's occasions (one per block);
 * otherwise the slots of its monitoringSlotPeriodicityAndOffset whose
 * CORESET symbols are all downlink.
 * SPEC[TS 38.331 5.2.2.3.2]: "If searchSpaceOtherSystemInformation is set to zero, PDCCH monitoring occasions for SI message reception in SI-window are same as PDCCH monitoring occasions for SIB1 where the mapping between PDCCH monitoring occasions and SSBs is specified in TS 38.213[13]."
 * SPEC[TS 38.331 5.2.2.3.2]: "PDCCH monitoring occasions for SI message which are not overlapping with UL symbols (determined according to tdd-UL-DL-ConfigurationCommon) are sequentially numbered from one in the SI window." */
static int si_mo(const struct plan *p, uint64_t a)
{
    const struct plan_other_si_cfg *g = &p->cfg.other_si;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (g->search_space_id == 0u) {
        for (unsigned j = 0; j < r->ssb_count && j < GNB_RADIO_MAX_SSB; j++)
            if (r->sib1_period_slots && a % r->sib1_period_slots == r->sib1_slot[j]) return 1;
        return 0;
    }
    if (g->ss_period_slots == 0u || a % g->ss_period_slots != g->ss_offset_slots) return 0;
    const unsigned end = (unsigned)r->common_pdcch_start_symbol + oai_sched_coreset0_symbols(p->cfg.cell);
    return gnb_slot_dl_symbols(p->cfg.cell, (uint16_t)(a % p->spf)) >= end;
}


/* A broadcast block's PDCCH candidate and transport block in the slot: the
 * first free Type0-PDCCH common search space candidate at the common
 * aggregation level (its CCEs taken), and an open TX_Data entry for the
 * block. pi < 0 (and cce < 0) when the slot has no candidate or no room. */
static void bcast_open(struct plan *p, struct plan_slot *s, const struct gnb_cell_params *c,
                       int *cce, int *pi, unsigned *L, struct oai_dl_tb *tb)
{
    uint8_t pos[16];
    const unsigned n = oai_sched_dl_candidates(c, OAI_SS_TYPE0, pos, 16u);
    *L = p->cfg.radio->common_pdcch_aggregation_level;
    *cce = -1;
    for (unsigned i = 0; i < n; i++) {
        const uint64_t m = ((*L >= 64u) ? ~0ull : ((1ull << *L) - 1ull)) << pos[i];
        if (s->cce[0] & m) continue;
        s->cce[0] |= m; *cce = (int)pos[i]; break;
    }
    uint8_t *buf = NULL; uint32_t cap = 0;
    *pi = *cce < 0 ? -1 : plan_slot_tb_open(s, &buf, &cap);
    const struct oai_dl_tb t = { buf, cap, 0, 0, 0 };
    *tb = t;
}

/* The block (0-based) whose occasion slot (sfn, slot) is in the window
 * from `ws`: occasion m of the window (from one) is the ((m-1) mod N)th. */
static int si_occasion(void *arg, uint64_t ws, uint32_t sfn, uint32_t slot)
{
    const struct plan *p = arg;
    const uint64_t cycle = 1024ull * p->spf;
    const uint64_t cs = (uint64_t)sfn * p->spf + slot;
    if (!si_mo(p, cs)) return -1;
    const uint64_t span = (cs + cycle - ws) % cycle;
    uint64_t m = 0;
    for (uint64_t t = 0; t <= span; t++)
        if (si_mo(p, (ws + t) % cycle)) m++;
    const unsigned n = p->cfg.radio->ssb_count ? p->cfg.radio->ssb_count : 1u;
    return (int)((m - 1u) % n);
}

void plan_bcast_service(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    if (s->dir != GNB_SLOT_DL) return;
    if (plan_bcast_is_broadcast_slot(p, s->abs)) {
        static _Thread_local uint8_t sib1[GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES];
        const uint32_t sib1_len = gnb_si_get(1u, sib1, sizeof(sib1));
        if (sib1_len) {
            struct plan_mark mark; plan_slot_mark(s, &mark);
            /* The Type0-PDCCH common search space's candidate for SIB1. */
            int cce, pi; unsigned L; struct oai_dl_tb tb;
            bcast_open(p, s, c, &cce, &pi, &L, &tb);
            int rc = pi < 0 ? -1 : oai_sched_add_ssb_sib1(c, s->sfn, s->slot, /*with_sib1=*/1, sib1, sib1_len, &s->dl_tti,
                                                          (uint8_t)cce, (uint16_t)pi, &tb);
            if (rc != 0) {
                /* The SIB1 of this occasion could not be placed (its PRBs
                 * are the SS/PBCH block's, or it does not fit CORESET#0).
                 * The block itself does not depend on it and a cell that
                 * stops transmitting it is invisible, so the occasion is
                 * built again without the SIB1 and the cause is reported. */
                plan_slot_rollback(s, &mark);
                plan_slot_mark(s, &mark);
                tb.len = 0;
                const int only = oai_sched_add_ssb_sib1(c, s->sfn, s->slot, /*with_sib1=*/0, sib1, sib1_len, &s->dl_tti,
                                                        (uint8_t)cce, (uint16_t)pi, &tb);
                GNB_ERROR("sib1-not-placed", "slot %u.%u: the SIB1 of this occasion was not placed (rc=%d); "
                          "the SS/PBCH block%s", s->sfn, s->slot, rc, only == 0 ? " still goes out" : " was lost too");
                if (only != 0) plan_slot_rollback(s, &mark);
            }
            else if (tb.len) { plan_slot_tb_commit(s, tb.len, (uint16_t)pi); p->st.bcch_tbs++; }
            else plan_slot_dci_release(s, 0u, cce, (uint8_t)L);   /* a block-only slot */
        }
    }
    /* Other SI: once per SS/PBCH block in each window, in an occasion of
     * the block (unconfigured: once, in the window's first downlink slot). */
    uint8_t type = 0; int k = 0;
    static _Thread_local uint8_t si[GNB_MAC_SI_PAYLOAD_CAPACITY_BYTES];
    const uint32_t n = gnb_si_serve(s->sfn, s->slot, p->cfg.other_si.set ? si_occasion : NULL, p, &k,
                                    &type, si, sizeof(si));
    if (n && type != 1u) {
        struct plan_mark mark; plan_slot_mark(s, &mark);
        int cce, pi; unsigned L; struct oai_dl_tb tb;
        bcast_open(p, s, c, &cce, &pi, &L, &tb);
        (void)L;
        int rc = pi < 0 ? -1 : oai_sched_add_si(c, s->sfn, s->slot, si, n, &s->dl_tti, (uint8_t)cce, (uint16_t)pi, &tb);
        if (rc != 0) {
            plan_slot_rollback(s, &mark);
            /* The window is not spent: this slot could not carry the
             * message (its PRBs are taken by the SS/PBCH block and SIB1,
             * or no candidate was free), and the UE monitors PDCCH for
             * SI-RNTI in every slot of the SI-window, so a later slot of
             * the same window carries it.
             * SPEC[TS 38.331 5.2.2.3.2]: "the SI-window starts at the slot #a, where a = x mod N, in the radio frame for which SFN mod T ="
             */
            gnb_si_release(type, k);
            GNB_DEBUG("si-slot-busy", "slot %u.%u si_type=%u len=%u cce=%d pdu=%d rc=%d", s->sfn, s->slot, type, n, cce, pi, rc);
        }
        else { plan_slot_tb_commit(s, tb.len, (uint16_t)pi); p->st.bcch_tbs++; }
    }
    /* CSI-RS for tracking (TS 38.214 5.1.6.1.1): four resources in two
     * consecutive slots, two per slot at l and l + 4, while a UE is
     * connected to measure them. */
    if (p->cfg.phy_csi_rs && p->cfg.radio->trs_configured && s->dir == GNB_SLOT_DL) {
        const struct gnb_radio_cfg *r = p->cfg.radio;
        const uint64_t phase = s->abs % r->trs_period_slots;
        if (phase == r->trs_offset_slots || phase == (uint64_t)r->trs_offset_slots + 1u) {
            int any = 0;
            for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES && !any; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) any = p->sched.core.ue[i].used;
            if (any) {
                struct plan_mark mark; plan_slot_mark(s, &mark);
                const uint8_t l0 = r->trs_first_symbol;
                if (oai_sched_add_trs(c, &s->dl_tti, l0) == 0 &&
                    oai_sched_add_trs(c, &s->dl_tti, (uint8_t)(l0 + 4u)) == 0) {
                    p->st.trs_resources += 2u;
                } else {
                    plan_slot_rollback(s, &mark);
                }
            }
        }
    }
    /* Downlink PRS (TS 38.211 7.4.1.7): the configured resource in each
     * slot its resource set's pattern names (7.4.1.7.4), off the SS/PBCH
     * block's symbols (7.4.1.7.3). Its resource blocks were reserved when
     * the slot's map was planned (dl_grid_plan), so no PDSCH is on them. */
    if (p->cfg.phy_prs && p->cfg.radio->prs_configured && oai_sched_prs_due(c, s->sfn, s->slot)) {
        if (oai_sched_add_prs(c, &s->dl_tti, s->sfn, s->slot) == 0) p->st.prs_resources++;
        else GNB_ERROR("prs-not-placed", "slot %u.%u: the PRS resource was not placed", s->sfn, s->slot);
    }
    /* CSI-RS occasion (cell-wide, once). */
    if (p->cfg.phy_csi_rs) {
        for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
            if (!p->sched.core.ue[i].used) continue;
            struct csi_rs_grant cg;
            if (gnb_csi_rs_due(&p->sched.ue[i].csi_cfg, s->sfn, (uint8_t)s->slot, &cg)) {
                (void)oai_sched_add_csi_rs(c, &s->dl_tti, cg.start_sym);
                break;
            }
        }
    }
}
