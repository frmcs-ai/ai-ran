/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_drx.c - the dedicated UE's DRX in the plan (sched/gnb_drx.h, TS
 * 38.321 5.7): a DCI goes to a UE only in a PDCCH monitoring occasion it
 * monitors, the timers follow each DCI, HARQ feedback and PUSCH, and a
 * periodic CSI report is expected only while drx-onDurationTimer runs
 * (the RRCSetup sends csi-Mask with DRX-Config).
 */
#include "plan_internal.h"
#include "plan/plan_emit.h"
#include "sched/gnb_drx.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <errno.h>

/* The UE-gNB RTT as the scheduler knows it: the UE's reported Timing
 * Advance and k_mac, both in slots of 15 kHz - milliseconds (TS 38.321 3.1:
 * "the sum of the UE's Timing Advance value" and kmac). Without a report
 * only k_mac (SIB19 ta-Report asks the UE for one at access). */
static uint64_t ue_rtt_ms(struct plan *p, struct gnb_ue_ctx *u)
{
    const struct plan_uex *x = plan_uex_of(p, u);
    return (uint64_t)(x && x->ta_reported ? x->ta_report_slots : 0u) + p->cfg.cell->ntn_kmac;
}

static int drx_on(struct plan *p, struct gnb_ue_ctx *u)
{
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    return e && e->drx_cfg.configured;
}

static uint64_t tc_of(struct plan *p, uint64_t abs, unsigned sym)
{
    return (uint64_t)gnb_sym_start_tc(abs + sym / 14u, sym % 14u, p->cfg.cell->scs_common);
}

/* The UE's PDCCH monitoring occasion in slot abs: its search space's first
 * symbol and CORESET duration - SearchSpace#5 on CORESET#1 once the
 * UE-specific search space serves it, the common search space on CORESET#0
 * otherwise. */
static void pdcch_span(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs, uint64_t *from, uint64_t *to)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    unsigned first, n;
    if (e->dedicated_ready && oai_sched_uss_ready(p->cfg.cell)) { first = r->ss5_first_symbol; n = r->coreset1_duration; }
    else { first = r->common_pdcch_start_symbol; n = oai_sched_coreset0_symbols(p->cfg.cell); }
    *from = tc_of(p, abs, first);
    *to = tc_of(p, abs, first + n);
}

void plan_drx_configure(struct plan *p, struct gnb_ue_ctx *u)
{
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    gnb_drx_cfg_from_radio(&e->drx_cfg, p->cfg.radio, p->cfg.cell->scs_common);
    gnb_drx_reset(&e->drx);
}

int plan_gap(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs, unsigned first, unsigned end)
{
    return gnb_meas_gap_overlaps(&plan_uex_of(p, u)->gap, p->cfg.cell->scs_common, abs, first, end);
}

int plan_ue_meas_gap(struct plan *p, uint32_t ue_id, int enable, uint8_t gap_offset, uint8_t mgl, uint8_t mgrp,
                     uint8_t mgta, uint64_t from_abs)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    const int rc = gnb_meas_gap_set(&plan_uex_of(p, u)->gap, enable, gap_offset, mgl, mgrp, mgta, from_abs);
    if (rc == 0)
        GNB_INFO_UE("meas-gap", u->rnti, "%s: offset %u, mgl %u, mgrp %u, mgta %u from slot %llu",
                    enable ? "set" : "released", gap_offset, mgl, mgrp, mgta, (unsigned long long)from_abs);
    return rc;
}

int plan_drx_may_schedule(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs)
{
    /* No DCI in a measurement gap: "not monitor the PDCCH" and "not receive
     * on DL-SCH" (TS 38.321 5.14) - from the search space's first symbol to
     * the slot's end, the PDSCH (K0 0) included. */
    {
        const struct gnb_radio_cfg *r = p->cfg.radio;
        const struct gnb_cell_ue *e = plan_cue_of(p, u);
        const unsigned first = e->dedicated_ready && oai_sched_uss_ready(p->cfg.cell) ? r->ss5_first_symbol
                                                                                     : r->common_pdcch_start_symbol;
        if (plan_gap(p, u, abs, first, 14u)) return 0;
    }
    if (!drx_on(p, u)) return 1;
    /* "the Active Time ... includes the time while: ... a Scheduling
     * Request is sent on PUCCH and is pending". */
    if (u->ul_demand.sr_pending) {
        /* SPEC[TS 38.321 5.7]: "Cell is part of a non-terrestrial network, the Active Time is started after the Scheduling Request transmission that"
         * ... plus the UE-gNB RTT. */
        if (!p->cfg.cell->ntn) return 1;
        /* From the end of the SR's PUCCH (the UE's dedicated resource) plus
         * the RTT; a poll's stand-in SR names a PUSCH slot, same symbols. */
        const struct gnb_cell_ue *ce = plan_cue_of(p, u);
        unsigned end = 14u;
        if (ce && ce->sr_pucch_res > 0 && ce->sr_pucch_res < (int)PUCCH_MAX_RES) {
            const struct pucch_res *sr = &p->sched.pucch.res[ce->sr_pucch_res];
            end = (unsigned)sr->start_sym + sr->n_sym;
        }
        const uint64_t from = tc_of(p, plan_abs_of(p, u->ul_demand.sr_sfn, u->ul_demand.sr_slot), end) +
                              ue_rtt_ms(p, u) * gnb_drx_ms_tc();
        uint64_t a0, b0;
        pdcch_span(p, u, abs, &a0, &b0);
        if (a0 >= from) return 1;
    }
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    uint64_t a, b;
    pdcch_span(p, u, abs, &a, &b);
    return gnb_drx_active_span(&e->drx_cfg, &e->drx, a, b);
}

void plan_drx_on_dci(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs, int new_tx)
{
    if (!drx_on(p, u)) return;
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    uint64_t a, b;
    pdcch_span(p, u, abs, &a, &b);
    gnb_drx_on_pdcch(&e->drx_cfg, &e->drx, b, new_tx);
}

/* The last symbol (exclusive) of the transmission carrying the UE's HARQ
 * feedback in slot fb: its PUSCH when the UCI rides one, else its PUCCH. */
static unsigned fb_end_sym(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb)
{
    const struct plan_slot *fs = plan_slot_peek(p, fb);
    const struct gnb_radio_cfg *r = p->cfg.radio;
    for (unsigned i = 0; fs && i < fs->n_pusch; i++)
        if (fs->pusch[i].rnti == u->rnti && fs->pusch[i].uci_harq_bits)
            return (unsigned)r->ul_data_start_symbol + r->ul_data_num_symbols;
    for (unsigned i = 0; fs && i < fs->n_pucch; i++)
        if (fs->pucch[i].harq && fs->pucch[i].g.rnti == u->rnti)
            return (unsigned)fs->pucch[i].g.start_sym + fs->pucch[i].g.n_sym;
    return 14u;
}

void plan_drx_feedback(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb)
{
    if (!drx_on(p, u)) return;
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    const uint16_t sfn = plan_sfn_of(p, fb); const uint8_t slot = (uint8_t)plan_slot_of(p, fb);
    const unsigned end = fb_end_sym(p, u, fb);
    /* Every process whose feedback that transmission carries. */
    for (unsigned i = 0; i < gnb_capacity_harq_processes() && i < GNB_DRX_HARQ; i++) {
        const struct gnb_harq_proc *h = &u->dl[i];
        /* ... with HARQ feedback enabled (TS 38.321 5.7: the RTT timer is per process "configured with HARQ feedback enabled"). */
        /* SPEC[TS 38.321 5.7]: "if this Serving Cell is configured with downlinkHARQ-FeedbackDisabled:"
         * ... the HARQ-RTT-TimerDL-NTN, the RTT timer plus the UE-gNB RTT. */
        const uint64_t rtt = p->cfg.radio->dl_harq_feedback_disabled_configured ? ue_rtt_ms(p, u) * gnb_drx_ms_tc() : 0u;
        if (h->state == GNB_HARQ_TX && h->fb_valid && !h->fb_disabled && h->fb_sfn == sfn && h->fb_slot == slot)
            gnb_drx_dl_tx(&e->drx_cfg, &e->drx, i, fb, end, rtt);
    }
}

void plan_drx_dl_nack(struct plan *p, struct gnb_ue_ctx *u, int pid)
{
    if (!drx_on(p, u) || pid < 0) return;
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    gnb_drx_dl_nack(&e->drx_cfg, &e->drx, (unsigned)pid);
}

void plan_drx_ul(struct plan *p, struct gnb_ue_ctx *u, int pid, uint64_t pusch_abs)
{
    if (!drx_on(p, u) || pid < 0) return;
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    const struct gnb_radio_cfg *r = p->cfg.radio;
    /* SPEC[TS 38.321 5.7]: "if this Serving Cell is configured with uplinkHARQ-Mode:"
     * ... a HARQmodeA process runs the HARQ-RTT-TimerUL-NTN (the RTT timer
     * plus the UE-gNB RTT); a HARQmodeB process runs no RTT timer, so no
     * retransmission timer follows. */
    uint64_t rtt = 0u;
    if (r->ul_harq_mode_configured) {
        if (!((r->ul_harq_mode_a >> ((unsigned)pid % 32u)) & 1u)) return;
        rtt = ue_rtt_ms(p, u) * gnb_drx_ms_tc();
    }
    gnb_drx_ul_tx(&e->drx_cfg, &e->drx, (unsigned)pid, pusch_abs,
                  (unsigned)r->ul_data_start_symbol + r->ul_data_num_symbols, rtt);
}

int plan_drx_csi_reported(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    /* "not perform the transmission of CSI" in a measurement gap (TS 38.321 5.14). */
    if (plan_gap(p, u, abs, r->pucch_csi_start_symbol, (unsigned)r->pucch_csi_start_symbol + r->pucch_csi_num_symbols))
        return 0;
    if (!drx_on(p, u)) return 1;
    /* csi-Mask: "if drx-onDurationTimer of a DRX group would not be running
     * considering grants/assignments ... received until 4 ms prior to
     * symbol n ... not report CSI on PUCCH" - checked on every symbol of the
     * report's PUCCH. */
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    for (unsigned l = r->pucch_csi_start_symbol; l < (unsigned)r->pucch_csi_start_symbol + r->pucch_csi_num_symbols; l++) {
        const uint64_t t = tc_of(p, abs, l);
        const uint64_t cut = t > gnb_drx_4ms_tc() ? t - gnb_drx_4ms_tc() : 0u;
        if (!gnb_drx_on_duration(&e->drx_cfg, &e->drx, t, cut)) return 0;
    }
    return 1;
}
