/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_ul.c - uplink grants (docs/scheduler-greenfield.md §2.8) and the
 * slot's receptions (§2.9). A grant is a DCI in a downlink slot for a
 * PUSCH k2 slots later on the row of the broadcast ladder that reaches
 * an uplink slot (TS 38.214 6.1.2.1); its size follows the UE's demand
 * (TS 38.321 5.4.4 SR, 5.4.5 BSR) and the link (TS 38.214 6.1.4); the
 * reception is booked in the PUSCH slot's object and armed in that
 * slot's UL_TTI together with the PRACH occasion, the PUCCH resources
 * and the SRS.
 */
#include "plan_internal.h"
#include <errno.h>
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "mac/mac_tbs.h"
#include "sched/gnb_dl_layout.h"
#include "sched/gnb_rbg.h"


static uint32_t ul_re_per_prb(const struct plan *p)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    return mac_re_per_prb(r->ul_data_num_symbols, mac_dmrs_symbols(r->ul_data_dmrs_symb_pos), r->ul_data_x_overhead);
}

/* The HARQ-ACK bits booked on the UE's PUCCH of the slot (one PUCCH with
 * HARQ-ACK per UE per slot, TS 38.213 9.2.3), 0 without one; *any_out
 * says whether the UE has any PUCCH there at all. */
static uint16_t ue_pucch_harq_bits(const struct plan_slot *s, uint16_t rnti, int *any_out)
{
    uint16_t bits = 0; int any = 0;
    for (unsigned i = 0; i < s->n_pucch; i++)
        if (s->pucch[i].g.rnti == rnti) { any = 1; if (s->pucch[i].harq) bits = s->pucch[i].g.n_harq_bits; }
    if (any_out) *any_out = any;
    return bits;
}

/* The 1st downlink assignment index of the DCI 0_1 (TS 38.212 7.3.1.1.2,
 * 2 bits for the dynamic codebook): TS 38.213 Table 9.1.3-2 maps the
 * number Y of PDCCH monitoring occasions with a PDSCH acknowledged in
 * the slot to the field as (Y - 1) mod 4 + 1 = 1..4; with the field at
 * 4 and no such PDCCH received "the UE does not multiplex HARQ-ACK
 * information ... in the PUSCH transmission" (9.1.3.2), which is the
 * value of a PUSCH without HARQ-ACK. */
static uint8_t ul_dai_field(const struct plan *p, unsigned n_pdsch)
{
    const unsigned bits = p->cfg.radio->dci01_dai_bits;
    if (bits == 0u) return 0u;
    const unsigned all = (1u << bits) - 1u;
    return n_pdsch == 0u ? (uint8_t)all : (uint8_t)((n_pdsch - 1u) & all);
}

/* A grant that cannot go out: the HARQ entity forgets it and the slot is
 * as it was before the attempt. */
static int ul_abort(struct plan *p, struct plan_slot *s, const struct plan_mark *mark,
                    struct gnb_ue_ctx *u, struct gnb_ul_alloc *ua)
{
    gnb_sched_ul_cancel(&p->sched.core, u->rnti, ua);
    plan_slot_rollback(s, mark);
    return 0;
}

/* One UE's grant: DCI in s, PUSCH in ps; share: the UEs the slot can still
 * take, this one included. spread: the grant may spend the
 * PUSCH slot's spare PRBs on margin (the UE is the last it grants). */
/* One grant's pass, as it settles: the admission, the window and the
 * allocation (ul_grant_ue), then its place (ul_place) and its build
 * (ul_emit). */
struct ul_pass {
    struct plan *p; struct plan_slot *s, *ps; struct gnb_ue_ctx *u;
    const struct gnb_cell_params *c; struct gnb_cell *cell; struct gnb_cell_ue *e; struct plan_uex *x;
    const struct gnb_radio_cfg *r;
    uint8_t row, k2; uint16_t usym, uci_harq; int csi_due;
    uint8_t slice; int uss, switching; uint8_t bwp_idx; uint16_t bwp_lo, wlo, whi; int tp;
    struct plan_mark mark; uint8_t L; int cce;
    struct gnb_ul_alloc ua; uint16_t rb; uint32_t re_per_prb; uint8_t layers; struct gnb_dl_ap_row ap; uint8_t precoding;
    struct gnb_harq_proc *hp;
    /* settled by ul_place */
    uint8_t tpc; struct gnb_prb_grid ul_before; int start; uint32_t rbgs; uint8_t ra0;
};

/* Where the PUSCH goes: a run of whole resource block groups under type 0,
 * the same resource for a retransmission, the slice-admitted run otherwise;
 * the grant's start, form and groups into the HARQ process. 0: no room
 * (the grant cancelled, the slot rolled back). */
static int ul_place(struct ul_pass *d)
{
    struct plan *p = d->p; struct plan_slot *s = d->s; struct plan_slot *ps = d->ps; struct gnb_ue_ctx *u = d->u;
    const struct gnb_cell_params *c = d->c; struct gnb_cell *cell = d->cell; const struct gnb_radio_cfg *r = d->r;
    const uint16_t usym = d->usym, bwp_lo = d->bwp_lo, wlo = d->wlo, whi = d->whi;
    const uint8_t slice = d->slice, bwp_idx = d->bwp_idx, layers = d->layers;
    const int uss = d->uss, tp = d->tp; const uint32_t re_per_prb = d->re_per_prb;
    (void)s; (void)layers; (void)re_per_prb; (void)cell;
    d->tpc = plan_pusch_tpc(p, u);   /* TS 38.213 7.1.1: this DCI's PUSCH command */
    d->ul_before = ps->ul;     /* given back when the DCI is not built */
    /* Resource allocation type 0 (TS 38.214 6.1.2.2.1) for a DCI 0_1 grant
     * without transform precoding when PUSCH-Config says so: the grant
     * takes a run of whole resource block groups holding its PRBs - a
     * retransmission the groups it had. dynamicSwitch takes type 1 here:
     * the uplink has no per-group measurement to choose groups by. */
    const uint16_t ul_bwp_size = gnb_cell_ul_bwp_size_of(c, bwp_idx);
    const uint8_t rbg_p = uss && !tp && r->pusch_resource_allocation == GNB_RA_TYPE0 ? gnb_rbg_size(ul_bwp_size, r->pusch_rbg_size) : 0u;
    const uint16_t n_rbg = rbg_p ? gnb_rbg_count(ul_bwp_size, bwp_lo, rbg_p) : 0u;
    d->rbgs = 0u; d->ra0 = 0u;
    if (n_rbg && n_rbg <= GNB_RBG_MAX) {
        d->ra0 = 1u;
        if (d->ua.is_retx && d->hp->ra_type0) {
            d->rbgs = d->hp->rbg_bitmap;
            d->start = -1;
            int all = 1;
            for (uint16_t k = 0; k < n_rbg && all; k++) {
                if (!(d->rbgs & (1u << k))) continue;
                uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(ul_bwp_size, bwp_lo, rbg_p, k, &n));
                if (!gnb_prb_grid_is_free_sym(&ps->ul, first, n, usym)) all = 0;
            }
            if (all) {
                uint16_t got = 0u;
                for (uint16_t k = 0; k < n_rbg; k++) {
                    if (!(d->rbgs & (1u << k))) continue;
                    uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(ul_bwp_size, bwp_lo, rbg_p, k, &n));
                    (void)gnb_prb_grid_reserve_sym(&ps->ul, first, n, usym);
                    if (d->start < 0) d->start = (int)first;
                    got = (uint16_t)(got + n);
                }
                d->rb = got;
                gnb_prb_grid_slice_charge(&ps->ul, slice, d->rb);
            }
        } else {
            /* The lowest run of free whole groups inside the window that
             * holds d->rb PRBs, within what the slice may take. */
            const uint16_t sl = gnb_prb_grid_slice_room(&ps->ul, wlo, whi, slice, &p->slice_view_ul, usym);
            d->start = -1;
            uint32_t run = 0u; uint16_t got = 0u; int run_first = -1;
            for (uint16_t k = 0; k < n_rbg; k++) {
                uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(ul_bwp_size, bwp_lo, rbg_p, k, &n));
                const int ok = n && first >= wlo && first + n <= whi && gnb_prb_grid_is_free_sym(&ps->ul, first, n, usym);
                if (!ok) { run = 0u; got = 0u; run_first = -1; continue; }
                if (run_first < 0) run_first = (int)first;
                run |= 1u << k; got = (uint16_t)(got + n);
                if (got >= d->rb) break;
            }
            if (got >= d->rb && got <= sl) {
                for (uint16_t k = 0; k < n_rbg; k++) {
                    if (!(run & (1u << k))) continue;
                    uint16_t n = 0; const uint16_t first = (uint16_t)(bwp_lo + gnb_rbg_bounds(ul_bwp_size, bwp_lo, rbg_p, k, &n));
                    (void)gnb_prb_grid_reserve_sym(&ps->ul, first, n, usym);
                }
                ps->ul.used_ues++;
                d->rbgs = run; d->rb = got; d->start = run_first;
                gnb_prb_grid_slice_charge(&ps->ul, slice, d->rb);
                if (!d->ua.is_retx) { d->hp->rb_size = d->rb; gnb_sched_ul_resize(&cell->core, u->rnti, &d->ua, mac_tbs_std(d->ua.mcs_table, d->ua.mcs, d->rb, re_per_prb, layers)); }
            } else if (p->slice_view_ul.n && got >= d->rb) {
                p->st.ul_slice_refusals++;
            }
        }
    } else if (d->ua.is_retx) {
        /* The same resource (TS 38.321 5.4.2.2); charged to the slice,
         * not refused by the policy: the block is owed. */
        d->start = gnb_prb_grid_reserve_sym(&ps->ul, (uint16_t)(bwp_lo + d->ua.rb_start), d->rb, usym) < 0
            ? -1 : (int)(bwp_lo + d->ua.rb_start);
        if (d->start >= 0) gnb_prb_grid_slice_charge(&ps->ul, slice, d->rb);
    } else {
        /* The RRM slice policy (gnb_slice.h): within the slice's maximum,
         * leaving the other slices' dedicated PRBs and, while they have
         * demand for the slot, their prioritized PRBs. */
        d->start = gnb_prb_grid_alloc_slice_in_sym(&ps->ul, wlo, whi, d->rb, slice, &p->slice_view_ul, usym);
        if (d->start < 0 && p->slice_view_ul.n &&
            !gnb_prb_grid_slice_admits(&ps->ul, wlo, whi, d->rb, slice, &p->slice_view_ul, usym))
            p->st.ul_slice_refusals++;
    }
    if (d->start < 0) {
        GNB_DEBUG_UE("ul-grant-no-room", u->rnti, "pusch slot %llu: %u PRB wanted", (unsigned long long)ps->abs, d->rb);
        return ul_abort(p, s, &d->mark, u, &d->ua);
    }
    d->ua.rb_start = (uint16_t)(d->start - bwp_lo);
    d->hp->rb_start = d->ua.rb_start;
    d->hp->ra_type0 = d->ra0; d->hp->rbg_bitmap = d->rbgs;
    return 1;
}

/* The grant's DCI into the slot, the PUSCH booked in its slot, the DRX
 * timers started, the statistics: 1 when the grant went out. */
static int ul_emit(struct ul_pass *d)
{
    struct plan *p = d->p; struct plan_slot *s = d->s; struct plan_slot *ps = d->ps; struct gnb_ue_ctx *u = d->u;
    const struct gnb_cell_params *c = d->c; struct gnb_cell_ue *e = d->e; struct plan_uex *x = d->x;
    const uint8_t row = d->row, k2 = d->k2, bwp_idx = d->bwp_idx, layers = d->layers, precoding = d->precoding, L = d->L;
    const int uss = d->uss, tp = d->tp, switching = d->switching, cce = d->cce, csi_due = d->csi_due;
    const uint16_t uci_harq = d->uci_harq; const uint32_t re_per_prb = d->re_per_prb;
    const struct gnb_dl_ap_row ap = d->ap;
    struct nfapi_msg_acc *msg = p->cfg.ul_dci_in_dl_tti ? &s->dl_tti : &s->ul_dci;
    /* The grant as settled: the resource, the process, this DCI's power
     * command, the time-domain row and the candidate; a DCI 0_1 adds the
     * assignment index, the precoder, the ports and the SRS request. */
    struct oai_ul_grant g = { .rnti = u->rnti, .rb_start = d->ua.rb_start, .rb_size = d->rb,
                              .ra_type0 = d->ra0, .rbg_bitmap = d->rbgs,
                              .harq_pid = d->ua.pid, .ndi = d->ua.ndi, .mcs = d->ua.mcs, .rv = d->ua.rv,
                              .tpc = d->tpc, .time_res = row, .cce = (uint8_t)cce, .L = L,
                              .bwp_idx = bwp_idx, .switching = switching };
    int rc; int srs_req = 0;
    if (uss) {
        srs_req = plan_uci_srs_request(p, u, s->abs, ps->abs);
        uint8_t dai;
        if (plan_uci_type1(p, u)) {
            /* The 1-bit DAI of a semi-static codebook (TS 38.213 9.1.2.2):
             * "the UE generates the HARQ-ACK codebook as described in clause
             * 9.1.2.1 when a value of the DAI field is V_T-DAI^UL = 1" ...
             * "The UE does not generate a HARQ-ACK codebook for
             * multiplexing in the PUSCH transmission when V_T-DAI^UL = 0
             * unless the UE receives only one of" ... the DCI 1_0 PDSCH
             * with counter DAI 1, whose one bit it sends either way. */
            int fallback = 0;
            (void)plan_uci_type1_layout(p, u, ps->abs, 0, &fallback);
            dai = (uint8_t)(uci_harq && !fallback);
        } else
            dai = ul_dai_field(p, uci_harq ? gnb_harq_dl_fb_count(u, ps->sfn, (uint8_t)ps->slot) : 0u);
        g.dai = dai; g.precoding = precoding; g.antenna_ports = ap.value; g.srs_request = (uint8_t)srs_req;
        rc = oai_sched_add_ul_dci_01(c, msg, &g);
    } else {
        rc = oai_sched_add_ul_dci(c, msg, &g);
    }
    if (rc != 0) {
        GNB_ERROR_UE("ul-dci-build-failed", u->rnti, "slot %u.%u rc=%d prb=%u+%u", s->sfn, s->slot, rc, d->ua.rb_start, d->rb);
        if (srs_req) plan_uci_srs_request_undo(p, u);
        ps->ul = d->ul_before;
        return ul_abort(p, s, &d->mark, u, &d->ua);
    }
    plan_pusch_tpc_sent(p, u, d->tpc);
    struct plan_pusch b = { .rnti = u->rnti, .kind = PLAN_PUSCH_GRANT, .rb_start = d->ua.rb_start, .rb_size = d->rb,
                            .ra_type0 = d->ra0, .rbg_bitmap = d->rbgs,
                            .pid = d->ua.pid, .ndi = d->ua.ndi, .mcs = d->ua.mcs, .rv = d->ua.rv, .mcs_table = d->ua.mcs_table,
                            .tp = (uint8_t)tp, .ptrs_ue = e->dedicated_ready, .bwp_ded = (uint8_t)uss,
                            .bwp_idx = bwp_idx,
                            .layers = uss ? layers : 1u, .dmrs_ports = uss ? ap.ports : 0x0001u,
                            .tb_bytes = mac_tbs_std(d->ua.mcs_table, d->ua.mcs, d->rb, re_per_prb, uss ? layers : 1u),
                            .uci_harq_bits = uci_harq,
                            .uci_csi1_bits = csi_due ? (uint16_t)CSI_PART1_BITS : 0u,
                            .uci_csi2_bits = csi_due ? (uint16_t)CSI_PART2_BITS : 0u };
    (void)plan_slot_book_pusch(p, ps, &b);
    /* The UE has the new part from this grant's own slot (TS 38.213 12). */
    if (switching) {
        x->ul_bwp_idx = bwp_idx;
        x->ul_bwp_from_abs = ps->abs;
        p->st.ul_bwp_switches++;
        GNB_INFO_UE("ul-bwp-switch", u->rnti, "to part %u from slot %llu (k2 %u, delay %u slots)",
                    (unsigned)bwp_idx, (unsigned long long)ps->abs, (unsigned)k2,
                    (unsigned)p->cfg.radio->bwp_switch_delay_slots);
    }
    /* The DRX timers the DCI and the PUSCH start (TS 38.321 5.7); the HARQ
     * feedback of the slot now rides this PUSCH. */
    plan_drx_on_dci(p, u, s->abs, !d->ua.is_retx);
    plan_bfr_on_dci(p, u);
    plan_drx_ul(p, u, (int)d->ua.pid, ps->abs);
    if (uci_harq) plan_drx_feedback(p, u, ps->abs);
    if (uci_harq || csi_due) p->st.uci_on_pusch++;
    if (p->ops.ul_grant && x->ue_id_bound) p->ops.ul_grant(p->ops.user, x->ue_id, b.tb_bytes, d->ua.mcs, (uint8_t)(d->rb > 255u ? 255u : d->rb));
    p->st.ul_grants++; if (d->ua.is_retx) p->st.ul_retx++;
    /* A grant on symbols the pattern leaves flexible and this UE's
     * TDD-UL-DL-ConfigDedicated makes uplink (TS 38.213 11.1). */
    if (!gnb_slot_is_ul(c, (uint16_t)ps->slot) &&
        plan_ue_ul_symbols(p, x, (uint16_t)ps->slot) > gnb_slot_ul_symbols(c, (uint16_t)ps->slot))
        p->st.tdd_ded_puschs++;
    if (!d->ua.is_retx) u->ul_bytes_served += b.tb_bytes;     /* the PF average, folded now */
    gnb_cell_rate_fold(&p->sched, u);
    ps->data_prb[1] = (uint16_t)(ps->data_prb[1] + d->rb); p->st.ul_data_prbs += d->rb;
    x->kpi.ul_tbs++; x->kpi.ul_prbs += d->rb;
    if (d->ua.is_retx) x->kpi.ul_retx++; else { x->kpi.ul_bytes += b.tb_bytes; x->kpi.ul_mcs = d->ua.mcs; }
    GNB_DEBUG_UE("ul-grant", u->rnti, "dci=%u.%u pusch=%llu k2=%u row=%u prb=%u+%u mcs=%u pid=%u ndi=%u rv=%u layers=%u %s%s uci=%u+%u",
                 s->sfn, s->slot, (unsigned long long)ps->abs, k2, row, d->ua.rb_start, d->rb, d->ua.mcs, d->ua.pid, d->ua.ndi, d->ua.rv,
                 uss ? layers : 1u, uss ? "dci=0_1" : "dci=0_0", d->ua.is_retx ? " retransmission" : "",
                 b.uci_harq_bits, b.uci_csi1_bits);
    return 1;
}

static int ul_grant_ue(struct plan *p, struct plan_slot *s, struct plan_slot *ps, struct gnb_ue_ctx *u,
                       uint8_t row, uint8_t k2, int poll, int spread, unsigned share)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    struct gnb_cell *cell = &p->sched;
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    struct plan_uex *x = plan_uex_of(p, u);
    const uint16_t usym = plan_ul_data_sym(p);
    /* Until contention resolution has succeeded the identity is a
     * Temporary C-RNTI: a DCI 0_0 addressed to it schedules a Msg3
     * retransmission and nothing else (TS 38.213 8.3, TS 38.321 5.1.5),
     * and the Msg4 acknowledgement's PUCCH slot is not known before the
     * Msg4 is placed. No grant of the UE's own before then. */
    if (plan_ra_by_tc(p, u->rnti)) return 0;
    /* Only in a PDCCH monitoring occasion in the UE's DRX Active Time, out
     * of its measurement gaps - and a PUSCH out of them too: "not transmit on
     * UL-SCH" (TS 38.321 5.14). */
    if (!plan_drx_may_schedule(p, u, s->abs)) return 0;
    if (plan_gap(p, u, ps->abs, 0u, 14u)) return 0;
    /* The UE's UCI of the PUSCH slot. TS 38.213 clause 9: "If a UE would
     * multiplex UCI in a PUCCH transmission that overlaps with a PUSCH
     * transmission, and the PUSCH and PUCCH transmissions fulfil the
     * conditions in clause 9.2.5 for UCI multiplexing, the UE
     * multiplexes only HARQ-ACK information, UEIRI and CSI reports, if
     * any, from the UCI in the PUSCH transmission and does not transmit
     * the PUCCH if the UE does not multiplex aperiodic or semi-persistent
     * CSI reports in the PUSCH." The HARQ-ACK codebook booked on the
     * UE's PUCCH there and its periodic CSI report ride the PUSCH (the
     * PDU's puschUci part, SCF 3.4.3.2), the PUCCH is not armed; the DCI
     * 0_1's DAI states the codebook (9.1.3.2). A PHY without a UCI-on-
     * PUSCH receiver gets no such grant: the UE's PUSCH stays out of a
     * slot with its PUCCH. */
    int has_pucch = 0;
    const uint16_t uci_harq = ue_pucch_harq_bits(ps, u->rnti, &has_pucch);
    const int csi_due = plan_uci_csi_due(p, u, ps->abs);
    if (!p->cfg.phy_uci_on_pusch && (has_pucch || csi_due)) return 0;
    for (unsigned i = 0; i < ps->n_pusch; i++) if (ps->pusch[i].rnti == u->rnti) return 0;
    /* The free run of the PUSCH slot, within what the RRM slice policy
     * leaves the UE's slice (gnb_slice.h). */
    const uint8_t slice = plan_slice_of(p, u);
    /* The DCI format the grant will take is also the bandwidth part it is
     * in: a UE holding its dedicated configuration is granted by DCI 0_1
     * in its own part (TS 38.214 6.1.2.2.2), a UE without one over the
     * initial part. The grid is the carrier's, so the part's first
     * resource block is what the grant's own start counts from. */
    const int uss = e->dedicated_ready && oai_sched_uss_ready(c);
    /* A UE told to change part takes the new one from the slot this
     * grant's own assignment points at, which must leave it the slots its
     * capability needs to retune (TS 38.213 12). Until such a grant can
     * be placed the UE keeps the part it has. */
    const int switching = uss && x->ul_bwp_want != x->ul_bwp_idx &&
                          k2 + plan_koffset_ue_slots(p, u, s->abs) >= p->cfg.radio->bwp_switch_delay_slots &&
                          p->cfg.radio->dci01_bwp_bits != 0u;
    const uint8_t bwp_idx = switching ? x->ul_bwp_want : x->ul_bwp_idx;
    const uint16_t bwp_lo = uss ? gnb_cell_ul_bwp_start_of(c, bwp_idx) : 0u;
    const uint16_t whi_ded = (uint16_t)(bwp_lo + gnb_cell_ul_bwp_size_of(c, bwp_idx));
    uint16_t wlo = bwp_lo, whi = uss ? whi_ded : ps->ul.n_prb;
    if (whi > ps->ul.n_prb) whi = ps->ul.n_prb;
    plan_slice_segment(p, slice, 1, &wlo, &whi);
    uint16_t slot_free = plan_room_in_window(p, ps, 1, slice, wlo, whi, usym);
    const uint16_t ceiling = plan_ctrl_room(p, ps, 1);   /* the PRB ceiling for UE data */
    /* While other UEs with demand wait for this slot (`share` of them,
     * this one included, as many as its PUSCHs take), a grant takes an
     * equal part of the free PRBs, not the whole slot: a full buffer would
     * otherwise leave one UE a slot and every other UE's delay-bound
     * packet waiting. What a UE needs less leaves the rest to the next;
     * the last UE the slot grants keeps the spare PRBs (spread). */
    if (!spread && share > 1u) {
        const uint16_t part = (uint16_t)(slot_free / share);
        slot_free = part ? part : 1u;
    }
    if (slot_free == 0u) return 0;
    /* The PDCCH candidate first (TS 38.213 10.1): a grant without a DCI
     * would leave its HARQ process waiting on a PUSCH nobody armed. */
    /* The MCS table of the grant (TS 38.214 6.1.4.1): Table 5.1.3.1-2 for
     * DCI 0_1 when PUSCH-Config's mcs-Table is qam256 (transform precoding
     * is disabled in this cell), else 5.1.3.1-1.
     * SPEC[TS 38.214 6.1.4.1]: "elseif mcs-Table in pusch-Config is set to 'qam256', and PUSCH is scheduled by a PDCCH with DCI format 0_1" */
    /* Transform precoding (TS 38.214 6.1.3) and the table it selects
     * (6.1.4.1: Table 6.1.4.1-1, q = 1 under tp-pi2BPSK).
     * SPEC[TS 38.214 6.1.3]: "If the DCI with the scheduling grant was received with DCI format 0_0, the UE shall, for this PUSCH" */
    const int tp = oai_ul_tp(p->cfg.radio, uss);
    u->link.ul_mcs_table = oai_ul_mcs_table(p->cfg.radio, uss, tp, e->dedicated_ready);
    struct plan_mark mark; plan_slot_mark(s, &mark);
    uint8_t L = 0;
    const int cce = uss ? plan_slot_dci_uss(p, s, u->rnti, &L) : plan_slot_dci_common(p, s);
    if (cce < 0) return 0;
    struct gnb_ul_alloc ua;
    /* A DCI format 0_0 names a process below 16 (its 4-bit field, TS 38.212 7.3.1.1.1). */
    u->harq_pid_limit[1] = uss ? 0u : 16u;
    int have = gnb_sched_ul(&cell->core, u->rnti, ps->sfn, (uint8_t)ps->slot, slot_free, &ua);
    if (!have && poll) {
        /* A polling grant for a quiet UE (a lost SR is invisible, TS
         * 38.321 5.4.4): demand is what an SR would have been. */
        gnb_ul_on_sr(u, ps->sfn, (uint8_t)ps->slot);
        have = gnb_sched_ul(&cell->core, u->rnti, ps->sfn, (uint8_t)ps->slot, slot_free, &ua);
        if (have) p->st.ul_polls++;
    }
    if (!have) { plan_slot_rollback(s, &mark); return 0; }
    uint16_t rb = ua.rb_size;
    const uint32_t re_per_prb = ul_re_per_prb(p);
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    const struct gnb_radio_cfg *r = p->cfg.radio;
    struct gnb_harq_proc *hp = &u->ul[ua.pid % gnb_capacity_harq_processes()];
    /* The rank: what the PHY measured on the UE's SRS (TS 38.214 6.1.1.1,
     * codebook-based: the DCI's precoding field carries layers and TPMI),
     * capped by PUSCH-Config maxRank and the receive array; one layer
     * without a measurement. A retransmission repeats its layers. */
    const uint8_t max_rank = r->pusch_max_rank ? r->pusch_max_rank : 1u;
    uint8_t layers = gnb_ul_layers_new(&e->srs, r->pusch_max_rank, pol.ul_max_layers);
    if (!uss || tp) layers = 1u;                     /* DCI 0_0: one layer, port 0 (TS 38.214 6.1.1); transform
                                                      * precoding: one layer (TS 38.211 6.3.1.4, "= 1") */
    if (ua.is_retx && hp->layers) layers = hp->layers;
    struct gnb_dl_ap_row ap = { .value = 2u, .ports = 0x0001u, .cdm_groups_no_data = 2u, .front_load_symbols = 1u };
    /* The precoding field for (layers, TPMI) in the configured table
     * (TS 38.212 Tables 7.3.1.1.2-2/3/4/5); a TPMI the codebook subset
     * does not carry at this rank falls back to one layer with TPMI 0,
     * the selection vector every subset has. */
    uint8_t precoding = 0;
    const uint8_t tpmi = e->srs.valid ? e->srs.tpmi : 0u;
    if (uss && gnb_ul_precoding_field(r->srs_nrof_ports, max_rank, r->pusch_codebook_subset, layers, tpmi, &precoding) != 0) {
        if (!ua.is_retx) layers = 1u;
        if (gnb_ul_precoding_field(r->srs_nrof_ports, max_rank, r->pusch_codebook_subset, layers, 0u, &precoding) != 0) precoding = 0u;
    }
    /* With transform precoding the DCI 0_1 antenna ports are Table
     * 7.3.1.1.2-6's (dmrs-Type 1, maxLength 1): value 0, port 0, two CDM
     * groups without data. */
    if (uss && tp) ap = (struct gnb_dl_ap_row){ .value = 0u, .ports = 0x0001u, .cdm_groups_no_data = 2u, .front_load_symbols = 1u };
    if (re_per_prb == 0u || (uss && !tp && gnb_ul_antenna_ports(1u, 1u, layers, &ap) != 0)) {
        return ul_abort(p, s, &mark, u, &ua);
    }
    if (!ua.is_retx) {
        /* A fresh grant carries at least the configured floor (one RRC
         * or NAS message unsegmented); the last UE the slot grants spends
         * its spare PRBs on margin, the others take what they need. */
        uint32_t want = mac_tbs_std(ua.mcs_table, ua.mcs, rb, re_per_prb, layers);
        if (want < pol.ul_first_grant_bytes) want = pol.ul_first_grant_bytes;
        uint32_t srb = 0;
        const uint8_t smcs = spread ? gnb_link_spread_mcs(ua.mcs_table, ua.mcs, want, slot_free, re_per_prb, layers, &srb)
                                    : ua.mcs;
        if (!spread) srb = mac_prb_for_bytes_tab(ua.mcs_table, ua.mcs, want, re_per_prb, layers);
        if (srb > 0 && srb <= slot_free) { ua.mcs = smcs; rb = (uint16_t)srb; }
        /* SPEC[TS 38.211 6.3.1.4]: "represents the bandwidth of the PUSCH in terms of resource blocks, and shall fulfil" */
        if (tp) rb = oai_ul_tp_prbs(rb);            /* M_RB = 2^a2 3^a3 5^a5 */
        if (rb == 0u) return ul_abort(p, s, &mark, u, &ua);
        hp->rb_size = rb; hp->mcs = ua.mcs;
        gnb_sched_ul_resize(&cell->core, u->rnti, &ua, mac_tbs_std(ua.mcs_table, ua.mcs, rb, re_per_prb, layers));
        hp->layers = layers;
        /* The uplink outer loop's evidence: a first transmission at the
         * link-adaptation MCS, not one lowered to spend spare PRBs. */
        hp->la[0] = (uint8_t)(u->link.ul_snr_valid && ua.mcs == gnb_link_ul_mcs(u));
    }
    if (ua.is_retx && rb > ceiling) {
        /* The retransmission keeps its PRB count (TS 38.321 5.4.2.2); it
         * waits for a slot the ceiling leaves room in. */
        return ul_abort(p, s, &mark, u, &ua);
    }
    /* What the slot's work on this grant has settled so far, for its place
     * and its build (ul_place, ul_emit). */
    struct ul_pass d = { .p = p, .s = s, .ps = ps, .u = u, .c = c, .cell = cell, .e = e, .x = x, .r = r,
                         .row = row, .k2 = k2, .usym = usym, .uci_harq = uci_harq, .csi_due = csi_due,
                         .slice = slice, .uss = uss, .switching = switching, .bwp_idx = bwp_idx, .bwp_lo = bwp_lo,
                         .wlo = wlo, .whi = whi, .tp = tp, .mark = mark, .L = L, .cce = cce, .ua = ua, .rb = rb,
                         .re_per_prb = re_per_prb, .layers = layers, .ap = ap, .precoding = precoding, .hp = hp };
    if (!ul_place(&d)) return 0;
    return ul_emit(&d);
}

static uint8_t ul_slice_of_rnti(uint16_t rnti, void *arg)
{
    struct plan *p = arg;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, rnti);
    return u ? plan_slice_of(p, u) : GNB_SLICE_NONE;
}

/* Whether a downlink slot after dci_slot and before the uplink slot k2
 * later can also reach it on some PUSCH row: then that later slot grants
 * it. Granting from the latest slot leaves every PDSCH sent before the
 * grant free to acknowledge in the uplink slot, its HARQ-ACK riding the
 * PUSCH the grant's DAI counts (TS 38.213 9.1.3.2); a PDSCH after it
 * cannot: "the UE does not expect to detect a first DCI format scheduling
 * a PDSCH reception and indicating a resource for a PUCCH transmission
 * with corresponding HARQ-ACK information that would be included in a
 * HARQ-ACK codebook in a slot if the UE" ... "previously detects a second
 * DCI format scheduling the PUSCH transmission in the slot, and" ...
 * "multiplexes the HARQ-ACK codebook in the PUSCH transmission in the
 * slot." (TS 38.213 9). The latest such slot is the UE's own: the one
 * whose K2 still leaves it its preparation time (ul_grant_from_here). */
static void ul_service_target(struct plan *p, struct plan_slot *s, uint8_t row, uint8_t k2);
static int ul_grant_from_here(const struct plan *p, const struct plan_uex *x, uint64_t dci_abs, uint8_t k2, uint32_t koff);

void plan_ul_service(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (s->dir != GNB_SLOT_DL) return;
    /* A PUSCH is 2^mu K_offset slots after n + K2 on a non-terrestrial cell.
     * SPEC[TS 38.214 6.1.2.1]: "is a parameter configured by higher layer as specified in clause 4.2 of [6 TS 38.213]" */
    const uint32_t koff = plan_koffset_cell_slots(p);   /* a TC-RNTI grant: the cell's K_offset */
    /* Msg3 retransmissions keep the first row that reaches an uplink slot. */
    {
        uint8_t row = 0, k2 = 0;
        const int pslot = gnb_slot_pick_pusch_row(c, r->pusch_tda_k2, r->pusch_tda_count, s->slot, (uint16_t)koff, &row, &k2);
        if (pslot >= 0) {
            struct plan_slot *ps = plan_slot_get(p, s->abs + k2 + koff);
            if (ps && plan_slot_is_ul(p, ps)) plan_ra_msg3_retx(p, s, row, k2, (uint8_t)pslot);
        }
    }
    /* Every uplink slot this is the latest downlink slot to reach, each on
     * the first row with that K2 (TS 38.214 6.1.2.1). */
    uint64_t served = 0u;
    for (unsigned i = 0; i < r->pusch_tda_count; i++) {
        const uint8_t k2 = r->pusch_tda_k2[i];
        if (k2 == 0u || k2 >= 64u || (served & (1ull << k2))) continue;
        served |= 1ull << k2;
        /* Each UE's slot n + K2 + 2^mu K_offset is found in the service: an
         * uplink slot of the pattern, or a flexible slot its own
         * TDD-UL-DL-ConfigDedicated gives it (TS 38.213 11.1). */
        ul_service_target(p, s, (uint8_t)i, k2);
    }
}

/* The grants of one uplink slot, from this downlink slot on `row`: each
 * UE's PUSCH slot is n + K2 + 2^mu K_offset with its own K_offset (TS
 * 38.214 6.1.2.1; the cell's, less a Differential Koffset it holds), so
 * the slot is found per UE. */
static void ul_service_target(struct plan *p, struct plan_slot *s, uint8_t row, uint8_t k2)
{
    uint16_t order[GNB_SCHED_MAX_UES];
    unsigned n = gnb_cell_order_ul(&p->sched, ul_slice_of_rnti, p, order, GNB_SCHED_MAX_UES);
    /* The PUSCH slots' slice view: the policy's PRB counts on the uplink
     * grid and the entries with a UE that has uplink demand now. */
    plan_slice_view_fill(p, 1, p->cfg.cell->ul_grid_size, order, n);
    /* The PHY's capability: PUSCHs one uplink slot carries, policy
     * max_ues_per_slot_ul; the Msg3 receptions booked there count. */
    const unsigned cap = p->sched.core.max_ues_per_slot_ul;
    for (unsigned i = 0; i < n; i++) {
        struct gnb_ue_ctx *u = plan_ue_by_rnti(p, order[i]);
        if (!u || !plan_uex_of(p, u)->used) continue;
        const uint32_t koff = plan_koffset_ue_slots(p, u, s->abs);
        struct plan_slot *ps = plan_slot_get(p, s->abs + k2 + koff);
        if (!ps) continue;
        /* An uplink slot of the pattern, or a flexible slot this UE's
         * TDD-UL-DL-ConfigDedicated gives it (TS 38.213 11.1). */
        const int ded = !plan_slot_is_ul(p, ps);
        if (ded && !plan_tdd_pusch_fits(p, plan_uex_of(p, u), (uint16_t)ps->slot)) continue;
        if (cap && ps->n_pusch >= cap) { GNB_DEBUG("ul-slot-full", "pusch slot %llu holds %u receptions, cap %u", (unsigned long long)ps->abs, ps->n_pusch, cap); continue; }
        if (!ul_grant_from_here(p, plan_uex_of(p, u), s->abs, k2, koff)) continue;
        /* Spare PRBs go to margin only for the last UE the slot grants. */
        int later = 0;
        for (unsigned j = i + 1u; j < n && !later; j++) {
            struct gnb_ue_ctx *v = plan_ue_by_rnti(p, order[j]);
            later = v && plan_uex_of(p, v)->used;
        }
        /* The UEs this slot can still take: those after this one in the
         * order, this one included, up to the PUSCHs it has left. */
        unsigned share = n - i;
        if (cap && cap > ps->n_pusch && cap - ps->n_pusch < share) share = cap - ps->n_pusch;
        (void)ul_grant_ue(p, s, ps, u, row, k2, 0, !later || (cap && ps->n_pusch + 1u >= cap), share);
    }
    /* Nobody with demand: the connected UE most overdue a poll. */
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    if (n == 0u && pol.poll_frames) {
        const uint16_t w = gnb_cell_pick_poll(&p->sched, (uint32_t)(s->abs / p->spf), pol.poll_frames);
        struct gnb_ue_ctx *u = w ? plan_ue_by_rnti(p, w) : NULL;
        if (!u || !plan_uex_of(p, u)->used) return;
        const uint32_t koff = plan_koffset_ue_slots(p, u, s->abs);
        struct plan_slot *ps = plan_slot_get(p, s->abs + k2 + koff);
        if (!ps) return;
        const int ded = !plan_slot_is_ul(p, ps);
        if (!(cap && ps->n_pusch >= cap) &&
            (!ded || plan_tdd_pusch_fits(p, plan_uex_of(p, u), (uint16_t)ps->slot)) &&
            ul_grant_from_here(p, plan_uex_of(p, u), s->abs, k2, koff)) {
            /* The poll is spent by the grant, not the attempt: a slot the
             * UE cannot be granted in (its DRX, a gap, a full slot) leaves it
             * due, so the next slot tries again. */
            const uint32_t fr = (uint32_t)(s->abs / p->spf);
            if (ul_grant_ue(p, s, ps, u, row, k2, 1, 1, 1u)) u->last_poll_frame = fr ? fr : 1u;
        }
    }
}

/* SPEC[TS 38.214 6.4]: "is no earlier than at symbol L2, where L2 is defined as the next uplink symbol with its CP starting"
 * SPEC[TS 38.214 6.4]: "after the end of the reception of the last symbol of the PDCCH"
 * SPEC[TS 38.214 6.4]: "If the first symbol of the PUSCH allocation consists of DM-RS only, then d2,1 = 0, otherwise d2,1 = 1."
 * T_proc,2 = (N2 + d2,1)(2048 + 144) kappa 2^-mu Tc (T_ext, T_switch, d2,2
 * .. d4 are 0 on this cell). N2, Table 6.4-1 (processing capability 1:
 * processingType2Enabled is not configured), by mu:
 * SPEC[TS 38.214 6.4]: "Table 6.4-1: PUSCH preparation time for PUSCH timing capability 1"
 * The PUSCH's first symbol is sent (N_TA + N_TA,offset) Tc ahead of the
 * downlink timing (TS 38.211 4.3.1); the propagation delay is common to the
 * PDCCH's arrival and that timing, so it cancels. A DMRS-only first symbol:
 * DM-RS there and both CDM groups of DM-RS type 1 without data. */
int plan_pusch_prep_ok(const struct plan *p, int64_t n_ta_tc, uint64_t dci_abs, uint8_t pdcch_last_sym, unsigned k2)
{
    static const uint8_t n2_cap1[4] = { 10u, 12u, 23u, 36u };
    const struct gnb_radio_cfg *r = p->cfg.radio;
    const unsigned mu = p->cfg.cell->scs_common < 4u ? p->cfg.cell->scs_common : 3u;
    const unsigned s = r->ul_data_start_symbol;
    const int dmrs_only = (r->ul_data_dmrs_symb_pos >> s & 1u) && r->ul_data_num_dmrs_cdm_groups >= 2u;
    const int64_t t_proc2 = (int64_t)(n2_cap1[mu] + (dmrs_only ? 0u : 1u)) * (2048 + 144) * 64 / (1 << mu);
    const int64_t pdcch_end = gnb_sym_start_tc(dci_abs, (unsigned)pdcch_last_sym + 1u, mu);
    const int64_t pusch = gnb_sym_start_tc(dci_abs + k2, s, mu) - n_ta_tc - (int64_t)p->cfg.cell->n_ta_offset;
    return pusch >= pdcch_end + t_proc2;
}

/* The last symbol of the PDCCH of a UE-specific DCI (SS#5 on CORESET#1). */
static uint8_t uss_pdcch_last_symbol(const struct gnb_radio_cfg *r)
{
    return (uint8_t)(r->ss5_first_symbol + (r->coreset1_duration ? r->coreset1_duration : 1u) - 1u);
}

/* A UE takes its grant for an uplink slot from the latest downlink slot
 * whose K2 leaves it its preparation time: from this one only if no later
 * one does (TS 38.214 6.1.2.1, 6.4). */
static int ul_grant_from_here(const struct plan *p, const struct plan_uex *x, uint64_t dci_abs, uint8_t k2, uint32_t koff)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    const int64_t n_ta = x->n_ta_tc > x->n_ta_prev_tc ? x->n_ta_tc : x->n_ta_prev_tc;
    const uint8_t last = uss_pdcch_last_symbol(r);
    if (!plan_pusch_prep_ok(p, n_ta, dci_abs, last, k2 + koff)) return 0;
    for (unsigned d = 1; d < k2; d++) {
        if (gnb_slot_direction(c, (uint16_t)((dci_abs + d) % p->spf)) != GNB_SLOT_DL) continue;
        for (unsigned i = 0; i < r->pusch_tda_count; i++)
            if (r->pusch_tda_k2[i] == k2 - d && plan_pusch_prep_ok(p, n_ta, dci_abs + d, last, k2 - d + koff))
                return 0;
    }
    return 1;
}

/* The slot's UL_TTI: PRACH, the booked PUSCHs, PUCCH and SRS. */
void plan_ul_rx_service(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    if (!plan_slot_any_ul(p, s)) return;
    static _Thread_local struct nfapi_msg_acc ul;
    oai_p7_ul_tti_begin(&ul, s->sfn, s->slot);
    int any = 0;
    /* A PRACH slot, uplink or special: its valid occasions (TS 38.213 8.1). */
    const struct mac_prach_cfg *pc = mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
    if (mac_prach_is_occasion(pc, s->sfn, (uint8_t)s->slot, c->scs_common, c->prach_sub_c_spacing, c->fr2)) {
        const int first = plan_prach_first_valid(c, p->cfg.radio, p->spf, s->abs, pc);
        if (first >= 0 && oai_sched_add_prach(c, (uint8_t)first, &ul) == 0) { any = 1; p->st.prach_armed++; }
    }
    /* A configured-grant occasion carries the UE's UCI of the slot; the UE
     * SPEC[TS 38.213 9]: "multiplexes only HARQ-ACK information, UEIRI and CSI reports, if any, from the UCI in the PUSCH transmission and does not transmit the PUCCH if the UE does not multiplex aperiodic or semi-persistent CSI reports in the PUSCH."
     * (the conditions of 9.2.5 hold: one slot, overlapping). With no DCI granting the PUSCH, the
     * HARQ-ACK codebook it carries is the one the PUCCH would have
     * carried (the booked one). A PHY that cannot decode UCI on PUSCH
     * receives none of it: the UE still sends no PUCCH, so none is armed
     * (plan_uci_pick_k1 keeps HARQ-ACK out of such slots; a periodic CSI
     * report there is lost, and said so). */
    for (unsigned i = 0; i < s->n_pusch; i++) {
        struct plan_pusch *b = &s->pusch[i];
        if (b->kind != PLAN_PUSCH_CG) continue;
        struct gnb_ue_ctx *cu = plan_ue_by_rnti(p, b->rnti);
        int has = 0;
        const uint16_t harq = ue_pucch_harq_bits(s, b->rnti, &has);
        const int csi = cu && plan_uci_csi_due(p, cu, s->abs);
        if (!harq && !csi) continue;
        if (p->cfg.phy_uci_on_pusch) {
            b->uci_harq_bits = harq;
            b->uci_csi1_bits = csi ? (uint16_t)CSI_PART1_BITS : 0u;
            b->uci_csi2_bits = csi ? (uint16_t)CSI_PART2_BITS : 0u;
            p->st.uci_on_pusch++;
        } else {
            b->uci_unreceivable = 1u;
            GNB_WARN_UE("cg-uci-unreceivable", b->rnti, "slot %u.%u: %u HARQ-ACK bits%s on the configured-grant PUSCH, "
                        "and the PHY decodes no UCI on PUSCH", s->sfn, s->slot, harq, csi ? " and a CSI report" : "");
        }
    }
    for (unsigned i = 0; i < s->n_pusch; i++) {
        const struct plan_pusch *b = &s->pusch[i];
        const int rc = b->kind == PLAN_PUSCH_MSG3
            ? oai_sched_add_msg3_pusch_at(c, b->rnti, b->rb_start, b->rb_size, &ul)
            : oai_sched_add_pusch_grant(c, &(const struct oai_pusch_rx){
                  .rnti = b->rnti, .rb_start = b->rb_start, .rb_size = b->rb_size,
                  .ra_type0 = b->ra_type0, .rbg_bitmap = b->rbg_bitmap,
                  .harq_pid = b->pid, .ndi = b->ndi, .mcs = b->mcs, .mcs_table = b->mcs_table,
                  .tp = b->tp, .ptrs_ue = b->ptrs_ue, .rv = b->rv, .layers = b->layers, .dmrs_ports = b->dmrs_ports,
                  .uci_harq_bits = b->uci_harq_bits, .uci_csi1_bits = b->uci_csi1_bits, .uci_csi2_bits = b->uci_csi2_bits,
                  .bwp_ded = b->bwp_ded, .bwp_idx = b->bwp_idx }, &ul);
        if (rc == 0) any = 1;
        else GNB_WARN_UE("ul-rx-arm-failed", b->rnti, "slot %u.%u kind=%u rc=%d", s->sfn, s->slot, b->kind, rc);
    }
    plan_uci_service(p, s, &ul, &any);
    if (!any) return;
    oai_p7_finish(&ul);
    p->ops.emit(p->ops.user, NFAPI_MSG_UL_TTI_REQ, ul.buf, ul.len);
    p->st.emits++;
    s->emitted = 1u;
}

int plan_ue_ul_bwp(struct plan *p, uint32_t ue_id, uint8_t index)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    const struct gnb_cell_params *c = p->cfg.cell;
    /* SPEC[TS 38.213 12]: "If a bandwidth part indicator field is configured in a DCI format, the bandwidth part indicator field value indicates the"
     * A part the cell does not hold, or a profile whose DCI carries no
     * indicator, leaves the UE nothing to be told. */
    if (index > 1u || (index && (!c->ul_bwp2_size || p->cfg.radio->dci01_bwp_bits == 0u))) return -EINVAL;
    struct plan_uex *x = plan_uex_of(p, u);
    x->ul_bwp_want = index;
    GNB_INFO_UE("ue-ul-bwp", u->rnti, "uplink bandwidth part %u wanted (holding %u)",
                (unsigned)index, (unsigned)x->ul_bwp_idx);
    return 0;
}

int plan_ue_ul_bwp_now(struct plan *p, uint16_t c_rnti, uint64_t *from_abs)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, c_rnti);
    if (!u) return -ENOENT;
    const struct plan_uex *x = plan_uex_of(p, u);
    if (from_abs) *from_abs = x->ul_bwp_from_abs;
    return (int)x->ul_bwp_idx;
}
