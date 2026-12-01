/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_uci.c - uplink control bookings (docs/scheduler-greenfield.md
 * §2.7): the HARQ-ACK slot and codebook per PDSCH (TS 38.213 9.2.3,
 * 9.1.3), the PUCCH resource by codebook size (9.2.1), the SR and CSI
 * occasions and the SRS receptions of a slot's UL_TTI, and the SRS
 * request of a DCI 0_1 (TS 38.214 6.2.1).
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "sched/gnb_dl_layout.h"

#include <errno.h>

static int ue_has_pusch(const struct plan_slot *s, uint16_t rnti)
{
    for (unsigned i = 0; i < s->n_pusch; i++) if (s->pusch[i].rnti == rnti) return 1;
    return 0;
}

/* The UE's PUSCH of the slot carries its UCI (TS 38.213 clause 9: "the
 * UE multiplexes only HARQ-ACK information, UEIRI and CSI reports, if
 * any, from the UCI in the PUSCH transmission and does not transmit the
 * PUCCH"): no PUCCH is armed for it. */
static int ue_uci_on_pusch(const struct plan_slot *s, uint16_t rnti)
{
    for (unsigned i = 0; i < s->n_pusch; i++)
        if (s->pusch[i].rnti == rnti &&
            (s->pusch[i].uci_harq_bits || s->pusch[i].uci_csi1_bits || s->pusch[i].uci_unreceivable)) return 1;
    return 0;
}

uint8_t plan_uci_harq_bits(struct plan *p, struct gnb_ue_ctx *u)
{
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    return e->dedicated_ready ? gnb_dl_harq_bits_per_pdsch(p->cfg.radio->pdsch_max_codewords) : 1u;
}

/* ---- a UE's own measurement resources (TS 38.331 5.3.5) ------------------ */

/* Whether `offset` of a `period`-slot cycle always falls in a slot of
 * direction `dir` of the TDD pattern: the cycle repeats over the frame,
 * so every slot the occasion can land in is checked. */
static int res_cycle_dir(const struct plan *p, uint16_t period, uint16_t offset, int ul)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    if (period == 0u || offset >= period || p->spf == 0u) return 0;
    for (uint32_t abs = offset; abs < (uint32_t)period * p->spf; abs += period) {
        const uint16_t slot = (uint16_t)(abs % p->spf);
        if (ul ? !gnb_slot_is_ul(c, slot) : !gnb_slot_is_dl(c, slot)) return 0;
    }
    return 1;
}

int plan_ue_res(struct plan *p, uint32_t ue_id, const struct plan_ue_res *res, uint64_t from_abs)
{
    PLAN_OWNER(p, -EPERM);
    if (!res) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    /* SPEC[TS 38.214 5.2.1.4]: "are configured by the higher layer parameter reportSlotConfig. Unless specified otherwise, the UE shall transmit" */
    if (res->csi_report_period_slots != 0u &&
        !res_cycle_dir(p, res->csi_report_period_slots, res->csi_report_offset_slots, 1))
        return -EINVAL;
    if (res->csi_rs_period_slots != 0u &&
        !res_cycle_dir(p, res->csi_rs_period_slots, res->csi_rs_offset_slots, 0))
        return -EINVAL;
    if (res->srs_period_slots != 0u) {
        /* SPEC[TS 38.211 6.4.1.4.4]: "For an SRS resource configured as periodic or semi-persistent by the higher-layer parameter resourceType, a periodicity"
         * The resource keeps the profile's ports, comb and bandwidth, so
         * only its occasions have to fit the uplink slot's symbols. */
        if (!res_cycle_dir(p, res->srs_period_slots, res->srs_offset_slots, 1)) return -EINVAL;
        if ((uint16_t)r->srs_l0 + r->srs_nrof_symbols > 14u || r->srs_nrof_ports == 0u ||
            r->srs_bandwidth_size == 0u)
            return -EINVAL;
    }
    struct plan_uex *x = plan_uex_of(p, u);
    x->res = *res;
    x->res_from_abs = from_abs;
    x->res_pending = 1u;
    GNB_INFO_UE("ue-res-pending", u->rnti, "from slot %llu: CSI report %u/%u, CSI-RS %u/%u, SRS %u/%u",
                (unsigned long long)from_abs, res->csi_report_period_slots, res->csi_report_offset_slots,
                res->csi_rs_period_slots, res->csi_rs_offset_slots, res->srs_period_slots, res->srs_offset_slots);
    return 0;
}

void plan_res_apply(struct plan *p, uint64_t abs)
{
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        struct plan_uex *x = &p->uex[k];
        if (!x->used || !x->res_pending || abs < x->res_from_abs) continue;
        struct gnb_ue_ctx *u = plan_ue_by_id(p, x->ue_id);
        if (!u) { x->res_pending = 0u; continue; }
        struct gnb_cell_ue *e = plan_cue_of(p, u);
        if (!e) { x->res_pending = 0u; continue; }
        if (x->res.csi_report_period_slots) {
            e->csi_cfg.report_period_slots = x->res.csi_report_period_slots;
            e->csi_cfg.report_offset_slots = x->res.csi_report_offset_slots;
        }
        if (x->res.csi_rs_period_slots) {
            e->csi_cfg.period_slots = x->res.csi_rs_period_slots;
            e->csi_cfg.offset_slots = x->res.csi_rs_offset_slots;
        }
        if (x->res.srs_period_slots) {
            e->srs_cfg.resource_type = SRS_PERIODIC;
            e->srs_cfg.period_slots = x->res.srs_period_slots;
            e->srs_cfg.offset_slots = x->res.srs_offset_slots;
        }
        x->res_pending = 0u;
        p->st.ue_reconfigs++;
        GNB_INFO_UE("ue-res", u->rnti, "slot %llu: CSI report every %u from %u, CSI-RS every %u from %u, SRS every %u from %u",
                    (unsigned long long)abs, e->csi_cfg.report_period_slots, e->csi_cfg.report_offset_slots,
                    e->csi_cfg.period_slots, e->csi_cfg.offset_slots, e->srs_cfg.period_slots, e->srs_cfg.offset_slots);
    }
}

/* The UE sends its periodic CSI report in this slot: it has applied the
 * dedicated configuration (the report and simultaneousHARQ-ACK-CSI come
 * with it) and the slot is its report occasion (TS 38.214 5.2.1.4). */
int plan_uci_book_dl_ack(struct plan *p, struct gnb_ue_ctx *u, uint8_t pid, uint64_t fb, uint8_t k1,
                         uint8_t dai, uint8_t fb_bits)
{
    const uint16_t fb_sfn = plan_sfn_of(p, fb);
    const uint8_t fb_slot = (uint8_t)plan_slot_of(p, fb);
    gnb_harq_dl_expect_fb(u, pid, fb_sfn, fb_slot, dai, fb_bits);
    /* SPEC[TS 38.331 6.3.2]: "Used to disable the DL HARQ feedback, sent in the uplink, per HARQ process ID. The first/leftmost bit corresponds to HARQ process ID 0, the next bit to HARQ process ID 1"
     * ... no PUCCH is booked for the block; it is taken as delivered when
     * its HARQ-ACK slot passes (plan_harq_expire). */
    if ((p->cfg.radio->dl_harq_feedback_disabled >> (pid % 32u)) & 1u) { gnb_harq_dl_fb_disable(u, pid); return 0; }
    u->dl[pid % gnb_capacity_harq_processes()].fb_k1 = k1;
    /* The codebook of the HARQ-ACK slot: Type-2, the bits of the PDSCHs
     * there in DAI order; Type-1, the slot's occasions (TS 38.213 9.1.2). */
    const unsigned cb_bits = plan_uci_type1(p, u) ? plan_uci_type1_layout(p, u, fb, 1, NULL)
                                                  : gnb_harq_dl_fb_bits(u, fb_sfn, fb_slot);
    return plan_uci_book_harq(p, u, fb, (uint8_t)cb_bits) == 0 ? 0 : -1;
}

int plan_uci_csi_due(struct plan *p, struct gnb_ue_ctx *u, uint64_t abs)
{
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    /* ... while drx-onDurationTimer runs, with DRX (csi-Mask). */
    return e && e->dedicated_ready && gnb_csi_report_due(&e->csi_cfg, abs) && plan_drx_csi_reported(p, u, abs);
}

/* HARQ-ACK bits one slot's PUCCH carries for a UE: two on the format-0
 * resource of set 0; on the format-2 resource of set 1 what its PRBs,
 * symbols and maxCodeRate hold (TS 38.213 9.2.5.2) less the SR bits an
 * SR occasion in the slot appends (9.2.5.1). In the UE's CSI report
 * slot the HARQ-ACK rides with the report in one format-2 PUCCH (the UE
 * is provided simultaneousHARQ-ACK-CSI, 9.2.5.2): what the resource
 * holds less the SR bits and the report. */
static unsigned max_codebook_bits(const struct plan *p, int with_csi)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    const unsigned f2 = gnb_pucch_set1_max_uci_bits(r);     /* the set-1 resource's, whatever its format */
    if (with_csi) {
        const unsigned other = (unsigned)r->sr_uci_bits + CSI_REPORT_BITS;
        return f2 > other ? f2 - other : 0u;
    }
    unsigned max_bits = 2u;
    if (f2 > r->sr_uci_bits && f2 - r->sr_uci_bits > 2u) max_bits = f2 - r->sr_uci_bits;
    return max_bits;
}

/* Whether slot t is the SR occasion of the UE whose record is e (its
 * offset, gnb_pucch_alloc_sr). */
static int ue_sr_at(const struct plan *p, const struct gnb_cell_ue *e, uint64_t t)
{
    if (!e || e->sr_pucch_res <= 0) return 0;
    return gnb_pucch_is_sr_occasion_ue(t, gnb_pucch_sr_offset_res(&p->sched.pucch, e->sr_pucch_res));
}

/* The PRB of the format-0 resource of the UE whose record is e, -1 for none. */
static int f0_prb(const struct plan *p, const struct gnb_cell_ue *e)
{
    if (!e || e->sr_pucch_res <= 0 || e->sr_pucch_res >= (int)PUCCH_MAX_RES) return -1;
    const struct pucch_res *r = &p->sched.pucch.res[e->sr_pucch_res];
    return r->used && r->format == PUCCH_F0 ? (int)r->prb : -1;
}

/* The format-0 cyclic shifts of the UE whose record is e. */
static int f0_cs(const struct plan *p, const struct gnb_cell_ue *e)
{
    if (!e || e->sr_pucch_res <= 0 || e->sr_pucch_res >= (int)PUCCH_MAX_RES) return -1;
    const struct pucch_res *r = &p->sched.pucch.res[e->sr_pucch_res];
    return r->used && r->format == PUCCH_F0 ? (int)r->init_cs : -1;
}

/* UE idx's semi-persistent assignment acknowledges an occasion in slot fb:
 * the occasion is K1 + K_offset slots before it, K1 the one its
 * activation named (TS 38.213 9.2.3, 4.2). An assignment whose activation
 * is still pending counts: its occasions are coming. */
static int sps_feedback_at(struct plan *p, unsigned idx, uint64_t fb)
{
    const struct plan_uex *x = &p->uex[idx];
    if (!x->used || x->sps.period_slots == 0u) return 0;
    const uint64_t back = (uint64_t)x->sps.k1_index + 1u + plan_koffset_ue_slots(p, &p->sched.core.ue[idx], fb);
    return fb >= back && (fb - back) % x->sps.period_slots == x->sps.offset_slots;
}

/* The UEs whose PUCCH in slot s another UE's can meet without a booking:
 * an SR occasion or a CSI report its configuration puts there, or a
 * semi-persistent assignment's HARQ-ACK. Inside a pass, the slot's list,
 * built once a pass and again when a UE comes or goes (the questions below
 * are asked per candidate HARQ-ACK slot of every UE scheduled, and a walk
 * of every connected UE there made a slot's work the UEs scheduled times
 * the UEs connected); outside, every UE. Callers keep their exact tests:
 * the list holds every UE those tests can find. */
struct per_it { const struct plan_slot *s; unsigned c; };
static unsigned per_next(struct plan *p, struct per_it *it, unsigned i)
{
    if (!it->s) return gnb_sched_ue_next(&p->sched.core, i + 1u);
    return ++it->c < it->s->n_per ? it->s->per[it->c] : GNB_SCHED_MAX_UES;
}
static unsigned per_first(struct plan *p, const struct plan_slot *cs, uint64_t abs, struct per_it *it)
{
    it->s = NULL; it->c = 0u;
    if (!cs || cs->abs != abs || !p->in_pass) return gnb_sched_ue_next(&p->sched.core, 0u);
    struct plan_slot *s = (struct plan_slot *)cs;      /* a slot of the plan's ring; the list is its memo */
    if (s->per_gen != p->per_gen || s->per_ue_gen != p->sched.core.ue_gen) {
        s->n_per = 0u;
        for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
            const struct gnb_cell_ue *e = &p->sched.ue[i];
            if (!p->sched.core.ue[i].used || !p->uex[i].used) continue;
            if (ue_sr_at(p, e, s->abs) || gnb_csi_report_due(&e->csi_cfg, s->abs) || p->uex[i].sps.period_slots != 0u)
                s->per[s->n_per++] = (uint16_t)i;
        }
        s->per_gen = p->per_gen; s->per_ue_gen = p->sched.core.ue_gen;
    }
    it->s = s;
    return s->n_per ? s->per[0] : GNB_SCHED_MAX_UES;
}

/* Another UE's PUCCH on the resource this UE's HARQ-ACK would take in
 * the slot. Format 2 separates no UEs (TS 38.211 6.3.2.5): the same
 * format-2 block - booked for HARQ-ACK or due for the other UE's CSI
 * report - is a collision. Format 0 separates them by cyclic shift on
 * one PRB (6.3.2.3), and a UE sends m0 + m_CS, m_CS set by its HARQ-ACK
 * values and a positive SR (TS 38.213 9.2.3, 9.2.5): every shift this
 * UE may send with `bits` HARQ-ACK bits must be apart from every shift
 * each other UE may send there - its booked HARQ-ACK and, in an SR
 * occasion, its SR. */
static int pucch_clash(struct plan *p, const struct plan_slot *fs, struct gnb_ue_ctx *u, uint64_t fb, int f2,
                       unsigned bits)
{
    if (!f2) {
        const int my_cs = f0_cs(p, plan_cue_of(p, u));
        if (my_cs < 0) return 1;
        /* Shifts separate UEs on one block of the pool only. */
        const int my_prb = f0_prb(p, plan_cue_of(p, u));
        const uint16_t mine = gnb_pucch_f0_shifts((uint8_t)my_cs, (uint8_t)bits, ue_sr_at(p, plan_cue_of(p, u), fb));
        uint16_t others = 0u;
        for (unsigned i = 0; fs && i < fs->n_pucch; i++) {
            const struct pucch_grant *g = &fs->pucch[i].g;
            if (g->rnti == u->rnti || g->format != PUCCH_F0 || (int)g->prb != my_prb) continue;
            struct gnb_ue_ctx *gu = plan_ue_by_rnti(p, g->rnti);
            others |= gnb_pucch_f0_shifts(g->init_cs, g->n_harq_bits,
                                          g->sr || (gu && ue_sr_at(p, plan_cue_of(p, gu), fb)));
        }
        struct per_it it;
        for (unsigned i = per_first(p, fs, fb, &it); i < GNB_SCHED_MAX_UES; i = per_next(p, &it, i)) {
            const struct gnb_ue_ctx *o = &p->sched.core.ue[i];
            if (!o->used || !p->uex[i].used || o->rnti == u->rnti) continue;
            const int cs = f0_cs(p, &p->sched.ue[i]);
            if (cs < 0 || f0_prb(p, &p->sched.ue[i]) != my_prb) continue;
            const int sr_slot = ue_sr_at(p, &p->sched.ue[i], fb);
            if (sr_slot) others |= gnb_pucch_f0_shifts((uint8_t)cs, 0u, 1);
            /* Its semi-persistent occasion's HARQ-ACK, whose slot no booking
             * can move: the one bit of the codebook an occasion alone gives
             * (TS 38.213 9.1.2) on its format-0 resource. */
            if (sps_feedback_at(p, i, fb)) others |= gnb_pucch_f0_shifts((uint8_t)cs, 1u, sr_slot);
        }
        return (mine & others) != 0u;
    }
    return plan_uci_f2_others(p, fs, u, fb);
}

int plan_uci_clash(struct plan *p, const struct plan_slot *fs, struct gnb_ue_ctx *u, uint64_t fb, int f2, unsigned bits)
{
    return pucch_clash(p, fs, u, fb, f2, bits);
}

int plan_uci_f2_others(struct plan *p, const struct plan_slot *fs, struct gnb_ue_ctx *u, uint64_t fb)
{
    const uint16_t my_prb = gnb_pucch_f2_prb_for_rnti(u->rnti);
    for (unsigned i = 0; fs && i < fs->n_pucch; i++) {
        const struct pucch_grant *g = &fs->pucch[i].g;
        if (g->rnti == u->rnti) continue;
        if (g->format == PUCCH_F2 && g->prb == my_prb) return 1;
    }
    struct per_it it;
    for (unsigned i = per_first(p, fs, fb, &it); i < GNB_SCHED_MAX_UES; i = per_next(p, &it, i)) {
        struct gnb_ue_ctx *o = &p->sched.core.ue[i];
        if (!o->used || !p->uex[i].used || o->rnti == u->rnti) continue;
        if (gnb_pucch_f2_prb_for_rnti(o->rnti) != my_prb) continue;
        /* Its periodic report there, which no booking can move. Its
         * semi-persistent occasion's HARQ-ACK alone is one bit on format 0
         * (TS 38.213 9.1.2, pucch_clash); with a dynamic block it is a
         * format-2 booking, found above. */
        if (plan_uci_csi_due(p, o, fb)) return 1;
    }
    return 0;
}

int plan_uci_type1(struct plan *p, struct gnb_ue_ctx *u)
{
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    return p->cfg.radio->pdsch_harq_ack_codebook == 0u && e && e->dedicated_ready;
}

/* The occasion of slot timing value k1 in the Type-1 codebook of uplink
 * slot fb (TS 38.213 9.1.2.1), or -1. */
static int type1_occasion(struct plan *p, uint64_t fb, uint8_t k1, unsigned *n_occ)
{
    struct gnb_type1_cb cb;
    if (gnb_type1_occasions(p->cfg.cell, p->cfg.radio, plan_slot_of(p, fb), (uint16_t)plan_koffset_cell_slots(p), &cb) != 0) return -1;
    if (n_occ) *n_occ = cb.n_occ;
    return k1 < 16u ? cb.occ_of_k1[k1] : -1;
}

unsigned plan_uci_type1_layout(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb, int apply, int *fallback)
{
    const uint16_t sfn = plan_sfn_of(p, fb); const uint8_t slot = (uint8_t)plan_slot_of(p, fb);
    const unsigned bpo = gnb_type1_bits_per_occasion(p->cfg.radio);
    unsigned n = 0, n_occ = 0; int last = -1;
    for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
        const struct gnb_harq_proc *h = &u->dl[i];
        if (h->state == GNB_HARQ_TX && h->fb_valid && !h->fb_disabled && h->fb_sfn == sfn && h->fb_slot == slot) { n++; last = (int)i; }
    }
    if (fallback) *fallback = 0;
    if (n == 0u) return 0u;
    /* TS 38.213 9.1.2: the UE "reports HARQ-ACK information in a PUCCH
     * only for one of" ... "a PDSCH reception" ... "scheduled by DCI
     * format 1_0" ... "with counter DAI field value of 1 on the PCell"
     * ... "in which case the UE generates a HARQ-ACK information only"
     * ... "for the PDSCH reception": its one block, one bit. */
    if (n == 1u && !u->dl[last].fmt11 && u->dl[last].fb_dai == 0u) {
        if (fallback) *fallback = 1;
        if (apply) { u->dl[last].fb_bit_off = 0u; u->dl[last].fb_bits = 1u; }
        return 1u;
    }
    (void)type1_occasion(p, fb, 0u, &n_occ);
    if (apply)
        for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
            struct gnb_harq_proc *h = &u->dl[i];
            if (!(h->state == GNB_HARQ_TX && h->fb_valid && !h->fb_disabled && h->fb_sfn == sfn && h->fb_slot == slot)) continue;
            const int occ = type1_occasion(p, fb, h->fb_k1, NULL);
            /* Its bits at its occasion: a block per codeword configured, a
             * NACK in the second's place for a PDSCH with one (9.1.2.1). */
            h->fb_bit_off = (uint8_t)((occ < 0 ? 0 : occ) * bpo);
            h->fb_bits = (uint8_t)bpo;
        }
    return n_occ * bpo;
}

int plan_uci_pick_k1(struct plan *p, struct gnb_ue_ctx *u, uint64_t pdsch_abs, int dci11, int fb_disabled,
                     uint8_t *dai_out, uint8_t *k1_idx_out)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    uint8_t min_k1 = u->min_k1 ? u->min_k1 : pol.peer_min_k1_slots;
    if (min_k1 < 1u) min_k1 = 1u;
    /* The k1 set is the DCI's: {1..8} for format 1_0, dl-DataToUL-ACK for
     * format 1_1 (TS 38.213 9.2.3); the DCI carries the index. */
    static const uint8_t k1_10[8] = {1, 2, 3, 4, 5, 6, 7, 8};
    const uint8_t *set = dci11 ? r->dl_data_to_ul_ack : k1_10;
    const unsigned n_set = dci11 ? r->dl_data_to_ul_ack_count : 8u;
    const unsigned bpp = plan_uci_harq_bits(p, u);
    const int type1 = plan_uci_type1(p, u);
    /* SPEC[TS 38.213 9]: "for a PUCCH transmission or PUSCH transmission corresponds to a slot"
     * ... n + k + 2^mu K_offset on a non-terrestrial cell. */
    const uint32_t koff = plan_koffset_ue_slots(p, u, pdsch_abs);
    for (unsigned ki = 0; ki < n_set; ki++) {
        const uint8_t k1 = set[ki];
        if (k1 < min_k1) continue;
        const uint64_t fb = pdsch_abs + k1 + koff;
        const uint16_t fslot = plan_slot_of(p, fb);
        if (!gnb_slot_is_ul(c, fslot)) continue;
        /* "not perform the transmission of HARQ feedback" in a measurement
         * gap (TS 38.321 5.14). */
        if (plan_gap(p, u, fb, 0u, 14u)) continue;
        /* A block without HARQ-ACK (downlinkHARQ-FeedbackDisabled) only
         * needs its slot: the UE is assumed to generate the feedback for the
         * timing of TS 38.214 5.1, sends none, and a Type-2 codebook does
         * not count it (TS 38.213 9.1.3.1). */
        if (fb_disabled) {
            if (dai_out) *dai_out = (uint8_t)gnb_harq_dl_fb_count(u, plan_sfn_of(p, fb), (uint8_t)fslot);
            if (k1_idx_out) *k1_idx_out = (uint8_t)ki;
            return (int)k1;
        }
        /* A slot whose PUCCHs the PHY cannot all receive cannot carry it. */
        if (!plan_uci_pucch_room(p, u, fb)) continue;
        /* In the UE's CSI report occasion (TS 38.214 5.2.1.4: slot
         * (n_f N + n_s - T_offset) mod T_CSI = 0) the codebook shares the
         * format-2 PUCCH with the report. */
        const unsigned max_bits = max_codebook_bits(p, plan_uci_csi_due(p, u, fb));
        /* PDSCHs already acknowledging there (the counter DAI this one
         * gets) and the HARQ-ACK bits they take (TS 38.213 9.1.3.1). */
        const unsigned n = gnb_harq_dl_fb_count(u, plan_sfn_of(p, fb), (uint8_t)fslot);
        unsigned bits = gnb_harq_dl_fb_bits(u, plan_sfn_of(p, fb), (uint8_t)fslot) + bpp;
        if (type1) {
            /* The Type-1 codebook (TS 38.213 9.1.2.1): K1 is dl-DataToUL-
             * ACK for DCI 1_1, and "the UE does not expect to be indicated
             * by DCI format 1_0 a slot timing value for transmission of
             * HARQ-ACK information that does not belong to the
             * intersection of the set of slot timing values {1, 2, 3, 4,
             * 5, 6, 7, 8}" ... "and the set of slot timing values provided
             * by K1"; the PDSCH's slot is an occasion of the uplink slot.
             * Its size is the uplink slot's, O_ACK - or one bit for a DCI
             * 1_0 PDSCH alone there (9.1.2). */
            unsigned n_occ = 0;
            if (type1_occasion(p, fb, k1, &n_occ) < 0) continue;
            bits = (n == 0u && !dci11) ? 1u : n_occ * gnb_type1_bits_per_occasion(p->cfg.radio);
        }
        if (bits > max_bits) continue;
        const struct plan_slot *fs = plan_slot_peek(p, fb);
        /* A PUSCH already granted there: its DCI was sent, or is being
         * sent in this slot. TS 38.213 clause 9: "the UE does not expect
         * to detect a first DCI format scheduling a PDSCH reception and
         * indicating a resource for a PUCCH transmission with
         * corresponding HARQ-ACK information that would be included in a
         * HARQ-ACK codebook in a slot if the UE previously detects a
         * second DCI format scheduling the PUSCH transmission in the
         * slot, and multiplexes the HARQ-ACK codebook in the PUSCH
         * transmission in the slot" (no enableType2HARQ-ACK-MuxForDL-
         * AssignmentAfterUL-Grant is configured); the DCI 0_1's DAI has
         * already stated that codebook. */
        if (fs && ue_has_pusch(fs, u->rnti)) continue;
        /* The UE's configured-grant occasion: the HARQ-ACK would ride its
         * PUSCH (TS 38.213 9.2.5), which a PHY without a UCI-on-PUSCH
         * receiver cannot decode - another slot carries it. */
        if (!p->cfg.phy_uci_on_pusch && plan_cg_occasion_at(p, u, fb)) continue;
        if (plan_cue_of(p, u)->dedicated_ready &&
            pucch_clash(p, fs, u, fb, bits > 2u || plan_uci_csi_due(p, u, fb), bits)) continue;
        if (dai_out) *dai_out = (uint8_t)n;
        if (k1_idx_out) *k1_idx_out = (uint8_t)ki;
        return (int)k1;
    }
    return -1;
}

int plan_uci_book_harq(struct plan *p, struct gnb_ue_ctx *u, uint64_t fb_abs, uint8_t codebook_bits)
{
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    struct plan_slot *fs = plan_slot_get(p, fb_abs);
    if (!e || !fs) return -1;
    struct pucch_grant pg;
    if (gnb_pucch_harq_uci(&p->sched.pucch, u->rnti, e->sr_pucch_res, codebook_bits, plan_uci_csi_due(p, u, fb_abs),
                           plan_sfn_of(p, fb_abs), (uint8_t)plan_slot_of(p, fb_abs), &pg) != 0 || !pg.valid)
        return -1;
    return plan_slot_book_pucch(p, fs, &pg, 1);
}

/* The SRS request of a DCI 0_1 (TS 38.212 Table 7.3.1.1.2-24): the set's
 * trigger state when the PHY receives SRS, the UE has no measurement
 * younger than its CSI report period, no trigger is pending, slot n +
 * slotOffset is uplink (TS 38.214 6.2.1) and no PUSCH of the UE covers
 * the SRS symbols there. */
int plan_uci_srs_request(struct plan *p, struct gnb_ue_ctx *u, uint64_t dci_abs, uint64_t pusch_abs)
{
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    /* A trigger whose SRS slot passed without a report (the UE missed
     * the DCI, or the PHY reported nothing) is over once that slot's
     * indication would have arrived: the next grant may trigger again. */
    if (e->srs_armed) {
        struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
        if (dci_abs > e->srs_armed_abs + pol.harq_feedback_slot_tolerance + p->ind_lag_max) e->srs_armed = 0u;
    }
    if (!p->cfg.phy_srs || !e->srs_cfg.configured || e->srs_cfg.resource_type != SRS_APERIODIC || e->srs_armed)
        return 0;
    const int stale = !e->srs.valid ||
        (e->csi_cfg.report_period_slots != 0u && dci_abs - e->srs.abs_slot >= e->csi_cfg.report_period_slots);
    if (!stale) return 0;
    /* An SRS triggered by a DCI: its slot is n + slotOffset + 2^mu K_offset (TS 38.213 9). */
    const uint64_t srs_abs = dci_abs + e->srs_cfg.slot_offset + plan_koffset_ue_slots(p, u, dci_abs);
    if (!gnb_slot_is_ul(p->cfg.cell, plan_slot_of(p, srs_abs))) return 0;
    if (plan_gap(p, u, srs_abs, 0u, 14u)) return 0;          /* "not report SRS" (TS 38.321 5.14) */
    const uint16_t ssym = gnb_sym_mask(e->srs_cfg.start_sym, e->srs_cfg.n_symbols);
    struct plan_slot *ss = plan_slot_get(p, srs_abs);
    if (!ss) return 0;
    if ((srs_abs == pusch_abs || ue_has_pusch(ss, u->rnti)) && (ssym & plan_ul_data_sym(p))) return 0;
    struct plan_srs_rx rx = { .rnti = u->rnti, .resource_type = SRS_APERIODIC };
    rx.sg = (struct srs_grant){ .valid = 1, .rnti = u->rnti, .sfn = plan_sfn_of(p, srs_abs),
                                .slot = (uint8_t)plan_slot_of(p, srs_abs), .n_ports = e->srs_cfg.n_ports,
                                .start_sym = e->srs_cfg.start_sym, .n_sym = e->srs_cfg.n_symbols,
                                .n_rep = e->srs_cfg.n_repetitions, .comb = e->srs_cfg.comb };
    if (plan_slot_book_srs(p, ss, &rx) != 0) return 0;
    e->srs_armed = 1u; e->srs_armed_abs = srs_abs;
    return e->srs_cfg.trigger;
}

/* The DCI that carried the request was not built: the reception booked
 * for it goes, and the trigger is free again. */
void plan_uci_srs_request_undo(struct plan *p, struct gnb_ue_ctx *u)
{
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    if (!e || !e->srs_armed) return;
    struct plan_slot *ss = plan_slot_get(p, e->srs_armed_abs);
    if (ss)
        for (unsigned i = 0; i < ss->n_srs; i++)
            if (ss->srs[i].rnti == u->rnti && ss->srs[i].resource_type == SRS_APERIODIC) {
                ss->srs[i] = ss->srs[ss->n_srs - 1u]; ss->n_srs--;
                break;
            }
    e->srs_armed = 0u;
}

/* The PUCCH and SRS receptions of a slot's UL_TTI. */
/* The PUCCH receptions a slot carries without a booking: each connected
 * UE's SR occasion or CSI report (one PUCCH carries both), except a UE
 * whose HARQ-ACK booking absorbs them and, at a booking, the UE being
 * booked (`except_rnti`, 0 for none). */
unsigned plan_uci_periodic_count(struct plan *p, struct plan_slot *s, uint16_t except_rnti)
{
    if (!p->cfg.phy_pucch) return 0u;
    unsigned n = 0;
    struct per_it it;
    for (unsigned i = per_first(p, s, s->abs, &it); i < GNB_SCHED_MAX_UES; i = per_next(p, &it, i)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        const struct gnb_cell_ue *e = &p->sched.ue[i];
        if (!u->used || !p->uex[i].used || u->rnti == except_rnti) continue;
        int booked = 0;
        for (unsigned k = 0; k < s->n_pucch && !booked; k++) booked = s->pucch[k].g.rnti == u->rnti;
        if (booked) continue;
        if (ue_sr_at(p, e, s->abs) || plan_uci_csi_due(p, u, s->abs)) n++;
    }
    return n;
}

/* Whether the slot at `fb` can take this UE's HARQ-ACK PUCCH: its own
 * booking there absorbs it; otherwise the slot's bookings and periodic
 * occasions must leave the PHY room (policy max_pucchs_per_slot) and the
 * plan's table a place. Asked before a PDSCH is built, so a block never
 * goes out with an acknowledgement nobody listens for (TS 38.213 9.2.3). */
int plan_uci_pucch_room(struct plan *p, const struct gnb_ue_ctx *u, uint64_t fb)
{
    struct plan_slot *s = plan_slot_get(p, fb);
    if (!s) return 0;
    for (unsigned i = 0; i < s->n_pucch; i++)
        if (s->pucch[i].harq && s->pucch[i].g.rnti == u->rnti) return 1;
    if (s->n_pucch >= PLAN_MAX_PUCCH) return 0;
    return s->n_pucch + plan_uci_periodic_count(p, s, u->rnti) < p->sched.core.max_pucchs_per_slot;
}

void plan_uci_service(struct plan *p, struct plan_slot *s, struct nfapi_msg_acc *ul, int *any)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (!p->cfg.phy_pucch) return;
    /* The PHY receives so many PUCCHs in a slot (policy max_pucchs_per_slot):
     * the bookings were admitted against it, and a periodic occasion beyond
     * it is not armed - the UE's SR or report goes unheard this once. */
    const unsigned cap = p->sched.core.max_pucchs_per_slot;
    unsigned armed = 0;
    uint16_t sr_done[GNB_SCHED_MAX_UES]; unsigned n_sr_done = 0;
    uint16_t csi_done[GNB_SCHED_MAX_UES]; unsigned n_csi_done = 0;
    /* Booked HARQ-ACK receptions; an SR occasion rides on them (TS 38.213
     * 9.2.5.1): the format-0 cyclic shift, or the appended SR bits on
     * format 2. */
    for (unsigned i = 0; i < s->n_pucch; i++) {
        const struct pucch_grant *g = &s->pucch[i].g;
        struct gnb_ue_ctx *u = plan_ue_by_rnti(p, g->rnti);
        struct gnb_cell_ue *e = u ? plan_cue_of(p, u) : NULL;
        if (ue_uci_on_pusch(s, g->rnti)) continue;          /* the HARQ-ACK rides the PUSCH */
        uint8_t sr = g->sr;
        if (!sr && ue_sr_at(p, e, s->abs) && n_sr_done < GNB_SCHED_MAX_UES) { sr = 1u; sr_done[n_sr_done++] = g->rnti; }
        int rc;
        /* The UE's CSI report of this slot rides in the same PUCCH (TS
         * 38.213 9.2.5.2), HARQ-ACK first, then SR, then the report (TS
         * 38.212 6.3.1.1). */
        const int mux = u && g->n_harq_bits && plan_uci_csi_due(p, u, s->abs);
        if (mux && n_csi_done < GNB_SCHED_MAX_UES) csi_done[n_csi_done++] = g->rnti;
        if (mux || (g->format == PUCCH_F2 && g->n_harq_bits))
            rc = oai_sched_add_pucch_f2_uci(c, ul, g->rnti, p->sched.pucch.hopping_id, g->n_harq_bits,
                                            sr ? (uint8_t)r->sr_uci_bits : 0u, mux ? CSI_REPORT_BITS : 0u);
        else
            rc = oai_sched_add_pucch(c, ul, g->rnti, g->format, g->prb, g->freq_hop, g->second_hop_prb,
                                     p->sched.pucch.hopping_id, g->start_sym, g->n_sym, g->init_cs, g->occ,
                                     sr, g->n_harq_bits, (uint8_t)!g->common);
        if (rc == 0) { *any = 1; p->st.pucch_armed++; armed++; }
        else GNB_WARN_UE("pucch-arm-failed", g->rnti, "slot %u.%u: the booked PUCCH does not fit the UL_TTI.request "
                         "(%u bytes, %u PDUs): rc=%d", s->sfn, s->slot, ul->len, ul->n_pdus, rc);
    }
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        struct gnb_cell_ue *e = &p->sched.ue[i];
        if (!u->used || !p->uex[i].used) continue;
        int done = 0;
        for (unsigned k = 0; k < n_sr_done; k++) if (sr_done[k] == u->rnti) done = 1;
        /* Periodic CSI report on the format-2 resource (TS 38.214
         * 5.2.1.4); an SR occasion prepends its bits (TS 38.213 9.2.5.1). */
        int csi_sent = 0;
        for (unsigned k = 0; k < n_csi_done; k++) if (csi_done[k] == u->rnti) csi_sent = 1;
        if (!csi_sent && plan_uci_csi_due(p, u, s->abs) && !ue_uci_on_pusch(s, u->rnti)) {
            uint8_t sr_bits = 0;
            if (!done && ue_sr_at(p, e, s->abs)) { sr_bits = (uint8_t)r->sr_uci_bits; done = 1; }
            if (armed >= cap) { p->st.pucch_capped++; continue; }
            const int rc = oai_sched_add_pucch_csi(c, ul, u->rnti, p->sched.pucch.hopping_id, CSI_REPORT_BITS, sr_bits);
            if (rc == 0) { *any = 1; p->st.pucch_armed++; armed++; }
            else {
                p->st.pucch_capped++;
                GNB_WARN_UE("pucch-arm-failed", u->rnti, "slot %u.%u: the CSI report's PUCCH does not fit the "
                            "UL_TTI.request (%u bytes, %u PDUs): rc=%d", s->sfn, s->slot, ul->len, ul->n_pdus, rc);
            }
        }
        /* The SR occasion alone - unless the UE transmits a PUSCH in the
         * slot: "the PUCCH resource for the SR transmission occasion does
         * not overlap with a UL-SCH resource" is a condition of sending an
         * SR (TS 38.321 5.4.4), and the PUSCH carries the BSR. */
        if (!done && ue_sr_at(p, e, s->abs) && !ue_has_pusch(s, u->rnti)) {
            struct pucch_grant sg;
            if (armed >= cap) { p->st.pucch_capped++; continue; }
            if (gnb_pucch_sr(&p->sched.pucch, u->rnti, e->sr_pucch_res, s->sfn, (uint8_t)s->slot, &sg) == 0) {
                const int rc = oai_sched_add_pucch(c, ul, u->rnti, sg.format, sg.prb, sg.freq_hop, sg.second_hop_prb,
                                                   p->sched.pucch.hopping_id, sg.start_sym, sg.n_sym, sg.init_cs, sg.occ,
                                                   1u, 0u, (uint8_t)!sg.common);
                if (rc == 0) { *any = 1; p->st.pucch_armed++; armed++; }
                else {
                    p->st.pucch_capped++;
                    GNB_WARN_UE("pucch-arm-failed", u->rnti, "slot %u.%u: the SR occasion's PUCCH does not fit the "
                                "UL_TTI.request (%u bytes, %u PDUs): rc=%d", s->sfn, s->slot, ul->len, ul->n_pdus, rc);
                }
            }
        }
        /* Periodic SRS occasions (TS 38.211 6.4.1.4.4). */
        if (p->cfg.phy_srs) {
            struct srs_grant sg;
            if (gnb_srs_due(&e->srs_cfg, u->rnti, s->sfn, (uint8_t)s->slot, &sg) &&
                oai_sched_add_srs(c, ul, sg.rnti, sg.n_ports, sg.n_sym, sg.n_rep, sg.start_sym, sg.comb,
                                  SRS_PERIODIC, sg.period_slots, sg.offset_slots) == 0)
                { *any = 1; p->st.srs_armed++; }
        }
    }
    /* Triggered (aperiodic) SRS booked for this slot. */
    if (p->cfg.phy_srs)
        for (unsigned i = 0; i < s->n_srs; i++) {
            const struct plan_srs_rx *x = &s->srs[i];
            if (oai_sched_add_srs(c, ul, x->rnti, x->sg.n_ports, x->sg.n_sym, x->sg.n_rep, x->sg.start_sym,
                                  x->sg.comb, x->resource_type, 0u, 0u) == 0)
                { *any = 1; p->st.srs_armed++; }
        }
}
