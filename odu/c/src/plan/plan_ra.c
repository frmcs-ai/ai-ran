/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_ra.c - random access (docs/scheduler-greenfield.md §2.5): the
 * fixed choreography preamble -> RAR -> Msg3 -> Msg4 -> acknowledgement,
 * every position from configuration.
 */
#include "mac/mac_coreset0.h"
#include "plan_internal.h"
#include "sched/gnb_dl_layout.h"
#define GNB_LOG_MOD GNB_MOD_RA
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "mac/mac_msg3_time.h"
#include "mac/mac_ra_backoff.h"
#include <string.h>
#include <errno.h>

struct plan_ra *plan_ra_by_tc(struct plan *p, uint16_t tc_rnti)
{
    for (unsigned k = 0; k < PLAN_MAX_RA; k++)
        if (p->ra[k].used && p->ra[k].tc_rnti == tc_rnti) return &p->ra[k];
    return NULL;
}

/* The first downlink slot at or after `from` from which a Msg4 HARQ-ACK
 * can land: a k1 of DCI format 1_0 at or above the UE processing floor
 * (the peer's; the UE's own capability comes with its RRC setup) whose
 * slot is uplink with its common PUCCH free (msg4_ack_room: no PUSCH, no
 * other Msg4's HARQ-ACK - each takes the resource of its DCI's first CCE,
 * TS 38.213 9.2.1, which two Msg4s of different slots may share). *k1 the
 * one taken; UINT64_MAX within two frames none.
 * SPEC[TS 38.213 9.2.3]: "For DCI format 1_0, the PDSCH-to-HARQ_feedback timing indicator field values map to {1, 2, 3, 4, 5, 6, 7, 8}"
 */
/* Room for a Msg4's HARQ-ACK on the common PUCCH (TS 38.213 9.2.1) in
 * uplink slot fb: its PRBs, at both ends of the band, held by nothing
 * else (a PUSCH granted before the Msg4 was placed); `mark` keeps later
 * grants off them. */
static int msg4_ack_room(struct plan *p, uint64_t fb, int mark)
{
    struct plan_slot *fs = plan_slot_get(p, fb);
    if (!fs) return 0;
    uint16_t lo = 0, n = 0; uint8_t cf = 0, cn = 0;
    gnb_pucch_common_prb_span(&p->sched.pucch, &lo, &n);
    gnb_pucch_common_sym_span(&p->sched.pucch, &cf, &cn);
    if (!n || (uint32_t)lo + n > fs->ul.n_prb) return 1;
    const uint16_t sym = gnb_sym_mask(cf, cn), hi = (uint16_t)(fs->ul.n_prb - lo - n);
    if (!gnb_prb_grid_is_free_sym(&fs->ul, lo, n, sym) || !gnb_prb_grid_is_free_sym(&fs->ul, hi, n, sym)) return 0;
    if (mark) { gnb_prb_grid_mark_sym(&fs->ul, lo, n, sym); gnb_prb_grid_mark_sym(&fs->ul, hi, n, sym); }
    return 1;
}

uint64_t plan_msg4_slot(struct plan *p, uint64_t from, uint8_t *k1)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    const uint8_t floor = pol.peer_min_k1_slots ? pol.peer_min_k1_slots : 1u;
    for (uint64_t a = from; a < from + 2u * p->spf; a++) {
        if (!gnb_slot_is_dl(c, plan_slot_of(p, a))) continue;
        for (uint8_t k = floor; k <= 8u; k++) {
            if (!gnb_slot_is_ul(c, plan_slot_of(p, a + k))) continue;
            if (msg4_ack_room(p, a + k, 0)) {
                *k1 = k;
                (void)msg4_ack_room(p, a + k, 1);
                return a;
            }
        }
    }
    return UINT64_MAX;
}

int plan_ue_cfra(struct plan *p, uint32_t ue_id, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask, int order)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    struct plan_uex *x = plan_uex_of(p, u);
    /* An ordinary contention-free resource replaces whatever the UE had,
     * a recovery resource included: plan_ue_bfr marks its own after this. */
    if (preamble == PLAN_CFRA_NONE) { x->cfra_preamble = PLAN_CFRA_NONE; x->cfra_order = 0u; x->cfra_bfr = 0u; return 0; }
    /* SPEC[TS 38.212 7.3.1.2.1]: "Random Access Preamble index - 6 bits according to ra-PreambleIndex in Clause 5.1.2 of [8, TS38.321]" */
    if (preamble > 63u || ssb_index > 63u || prach_mask > 15u) return -EINVAL;
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        const struct plan_uex *o = &p->uex[k];
        if (o->used && o != x && o->cfra_preamble == preamble) return -EBUSY;
    }
    x->cfra_preamble = preamble; x->cfra_ssb = ssb_index; x->cfra_mask = prach_mask;
    x->cfra_order = order ? 1u : 0u;
    x->cfra_bfr = 0u;
    GNB_INFO_UE("cfra-assigned", u->rnti, "preamble %u of the occasion SS/PBCH %u mask %u%s",
                preamble, ssb_index, prach_mask, order ? ", by PDCCH order" : "");
    return 0;
}

/* The UE a preamble belongs to (TS 38.321 5.1.1: one the network assigned),
 * or NULL for a contention-based preamble. */
int plan_ue_bfr(struct plan *p, uint32_t ue_id, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask)
{
    PLAN_OWNER(p, -EPERM);
    const int rc = plan_ue_cfra(p, ue_id, preamble, ssb_index, prach_mask, 0);
    if (rc != 0) return rc;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    struct plan_uex *x = plan_uex_of(p, u);
    x->cfra_bfr = (uint8_t)(preamble != PLAN_CFRA_NONE);
    if (!x->cfra_bfr) x->bfr_pending = 0u;
    return 0;
}

/* The recovery a PDCCH addressed to the UE's C-RNTI completes
 * (TS 38.321 5.17); every DCI the plan sends a UE passes here. */
void plan_bfr_on_dci(struct plan *p, struct gnb_ue_ctx *u)
{
    struct plan_uex *x = plan_uex_of(p, u);
    if (!x || !x->bfr_pending) return;
    x->bfr_pending = 0u;
    p->st.bfr_done++;
    GNB_INFO_UE("bfr-done", u->rnti, "recovery complete on a PDCCH to its C-RNTI");
}

static struct gnb_ue_ctx *ra_cfra_ue(struct plan *p, uint8_t preamble)
{
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        struct plan_uex *x = &p->uex[k];
        if (x->used && x->cfra_preamble == preamble) return plan_ue_by_id(p, x->ue_id);
    }
    return NULL;
}

/* The PDCCH orders due in this slot (TS 38.212 7.3.1.2.1). */
static void ra_service_orders(struct plan *p, struct plan_slot *s)
{
    if (s->dir != GNB_SLOT_DL) return;
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        struct plan_uex *x = &p->uex[k];
        if (!x->used || !x->cfra_order || x->cfra_preamble == PLAN_CFRA_NONE) continue;
        struct gnb_ue_ctx *u = plan_ue_by_id(p, x->ue_id);
        if (!u) continue;
        /* Outside its DRX Active Time or in a measurement gap the UE does
         * not monitor the PDCCH (TS 38.321 5.7, 5.14): the order waits. */
        if (!plan_drx_may_schedule(p, u, s->abs)) continue;
        const struct gnb_cell_ue *e = plan_cue_of(p, u);
        const int uss = e->dedicated_ready && oai_sched_uss_ready(p->cfg.cell);
        struct plan_mark mark; plan_slot_mark(s, &mark);
        uint8_t L = p->cfg.radio->common_pdcch_aggregation_level;
        const int cce = uss ? plan_slot_dci_uss(p, s, u->rnti, &L) : plan_slot_dci_common(p, s);
        if (cce < 0 ||
            oai_sched_add_pdcch_order(p->cfg.cell, &s->dl_tti, u->rnti, x->cfra_preamble, x->cfra_ssb,
                                      x->cfra_mask, (uint8_t)cce, L, uss) != 0) {
            plan_slot_rollback(s, &mark);
            continue;
        }
        x->cfra_order = 0u;
        p->st.pdcch_orders++;
        GNB_INFO_UE("pdcch-order", u->rnti, "slot %u.%u: preamble %u, SS/PBCH %u, mask %u",
                    s->sfn, s->slot, x->cfra_preamble, x->cfra_ssb, x->cfra_mask);
    }
}

int plan_on_rach(struct plan *p, uint8_t preamble, uint16_t timing_adv,
                  uint16_t sfn, uint16_t slot, uint8_t symbol, uint8_t fdm)
{
    PLAN_OWNER(p, -EPERM);
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    p->st.ra_preambles++;
    /* The occasion's absolute slot: the SFN/slot the PHY reports, at or
     * before the live slot within the SFN cycle. */
    const uint64_t cyc = 1024ull * p->spf;
    uint64_t msg1 = (p->live / cyc) * cyc + (uint64_t)sfn * p->spf + slot;
    if (msg1 > p->live && msg1 >= cyc) msg1 -= cyc;
    /* RAR: the first downlink slot the pass can still fill, inside
     * ra-ResponseWindow (TS 38.213 8.2, TS 38.321 5.1.4), from which a
     * PUSCH row's K2 + delta puts Msg3 in an uplink slot (TS 38.213 8.3,
     * TS 38.214 Table 6.1.2.1.1-5). (It was one configured slot of the
     * frame, which the window could miss.) */
    uint64_t floor = p->next_target > p->live + p->cfg.slot_advance ? p->next_target : p->live + p->cfg.slot_advance;
    /* On a non-terrestrial cell the UE opens its window T_TA + k_mac after
     * the occasion; its uplink runs T_TA ahead of the downlink it reads, so
     * in these downlink slots the window opens k_mac after the occasion.
     * SPEC[TS 38.213 8.2]: "is not zero, the window starts after an additional"
     * ... T_TA + k_mac msec. */
    const uint64_t kmac = plan_kmac_slots(p), koff = plan_koffset_cell_slots(p);
    const uint64_t win_lo = msg1 + kmac, win_hi = msg1 + kmac + r->ra_response_window_slots;
    if (floor < win_lo) floor = win_lo;
    uint64_t rar_abs = UINT64_MAX;
    uint8_t row = 0, k2 = 0;
    for (uint64_t a = floor; a <= win_hi; a++) {
        const uint16_t sl = plan_slot_of(p, a);
        /* Not the SS/PBCH + SIB1 slot: SIB1 holds CORESET#0's blocks there and the RAR PDSCH would not fit. */
        if (gnb_slot_is_dl(c, sl) && !plan_bcast_is_broadcast_slot(p, a) && oai_sched_msg3_row(c, sl, &row, &k2) == 0) { rar_abs = a; break; }
    }
    if (rar_abs == UINT64_MAX) {
        p->st.rar_window_missed++;
        GNB_WARN("rar-window-missed", "preamble %u at slot %llu: no downlink slot from %llu within the window of %u "
                 "slots reaches an uplink slot for Msg3", preamble, (unsigned long long)msg1,
                 (unsigned long long)floor, r->ra_response_window_slots);
        return -ETIME;
    }
    const uint8_t off = mac_msg3_slot_offset(k2, c->scs_common);
    if (off == 0u) return -EINVAL;
    /* Msg3 in slot n + K2 + delta + 2^mu K_offset,cell from the RAR's slot n
     * (the RAR grant is a TC-RNTI grant, TS 38.214 6.1.2.1).
     * SPEC[TS 38.213 8.3]: "is provided by cellSpecificKoffset; otherwise, if" */
    const uint64_t msg3_abs = rar_abs + off + koff;
    if (!gnb_slot_is_ul(c, plan_slot_of(p, msg3_abs))) {
        GNB_ERROR("msg3-slot-invalid", "k2=%u: Msg3 slot %u is not uplink in the TDD pattern", k2, plan_slot_of(p, msg3_abs));
        return -EINVAL;
    }
    const struct gnb_msg3_grant *m3 = oai_sched_msg3_grant();
    if (!m3 || m3->rb_size == 0u) { GNB_ERROR("msg3-policy-missing", "the Msg3 grant is not configured"); return -EINVAL; }
    /* RA-RNTI (TS 38.321 5.1.3): 1 + s_id + 14 t_id + 14 x 80 f_id + 14 x 80 x 8 ul_carrier_id. */
    const uint16_t ra_rnti = (uint16_t)(1u + symbol + 14u * (slot % 80u) + 14u * 80u * fdm);
    /* Each Msg3 of one PUSCH slot gets its own PRBs (TS 38.213 8.2: the
     * RAR grant's allocation), whatever occasion or RA-RNTI it answers:
     * the first block of the configured size, counted from the configured
     * start, that no attempt in flight holds in that slot. */
    uint32_t m3_start = m3->rb_start;
    for (;; m3_start += m3->rb_size) {
        int held = 0;
        for (unsigned k = 0; k < PLAN_MAX_RA && !held; k++)
            held = p->ra[k].used && p->ra[k].msg3_abs == msg3_abs && p->ra[k].m3_rb_start == m3_start;
        if (!held) break;
    }
    if (m3_start + m3->rb_size > c->ul_grid_size) { GNB_WARN("ra-occasion-full", "ra-rnti=%#06x: no uplink room for another Msg3", ra_rnti); return -ENOSPC; }
    /* ... and one the RAR grant can name (TS 38.213 8.3): the RIV grows
     * with the start, so none further up can. */
    if (oai_sched_msg3_fdra(c->ul_grid_size, (uint16_t)m3_start, m3->rb_size, NULL) != 0) {
        GNB_WARN("ra-msg3-unexpressible", "ra-rnti=%#06x: a Msg3 of %u RBs from RB %u has no RAR frequency field (TS 38.213 8.3)",
                 ra_rnti, (unsigned)m3->rb_size, (unsigned)m3_start);
        return -ERANGE;
    }
    struct plan_ra *e = NULL;
    for (unsigned k = 0; k < PLAN_MAX_RA; k++) if (!p->ra[k].used) { e = &p->ra[k]; break; }
    if (!e) { GNB_WARN("ra-table-full", "%u random access attempts in flight", (unsigned)PLAN_MAX_RA); return -ENOSPC; }
    /* A preamble the network gave a UE (TS 38.321 5.1.1): its own random
     * access, answered with a Random Access Response and complete there -
     * no temporary C-RNTI, no Msg3, no contention resolution. */
    struct gnb_ue_ctx *cu = ra_cfra_ue(p, preamble);
    if (cu) {
        mac_ra_load_note(&p->ra_load, plan_abs_ms(p, p->live));
        memset(e, 0, sizeof(*e));
        e->used = 1u; e->st = PLAN_RA_PREAMBLE; e->cfra = 1u;
        e->tc_rnti = cu->rnti; e->ra_rnti = ra_rnti; e->preamble = preamble; e->symbol = symbol; e->fdm = fdm;
        e->ta = timing_adv; e->msg1_abs = msg1; e->rar_abs = rar_abs; e->msg3_abs = msg3_abs;
        e->m3_rb_start = (uint16_t)m3_start; e->m3_rb_size = m3->rb_size; e->m3_mcs = m3->mcs;
        e->m3_k2 = k2; e->m3_row = row; e->bi = mac_ra_load_bi(&p->ra_load);
        /* The attempt lives until its Random Access Response goes out; the
         * response window bounds it (TS 38.321 5.1.4), and the expiry pass
         * takes it if the slot passes without one. */
        e->deadline_abs = win_hi;
        GNB_INFO_UE("ra-preamble-cfra", cu->rnti, "preamble=%u at %u.%u: RAR at slot %llu, no Msg3",
                    preamble, sfn, slot, (unsigned long long)rar_abs);
        return 0;
    }
    const uint16_t tc = PLAN_MAC(p)->rnti_alloc(PLAN_MAC(p)->user);
    if (tc == 0u) return -ENOSPC;
    /* The UE's own format-0 resource, before the RAR: the RRC builder
     * reads it when Msg3 arrives (plan_ue_dedicated_for). None left, no
     * RAR - the UE could send neither SR nor HARQ-ACK apart from the UEs
     * already here (TS 38.211 6.3.2.3). */
    if (gnb_pucch_alloc_sr(&p->sched.pucch, tc, gnb_dl_harq_bits_per_pdsch(r->pdsch_max_codewords)) < 0) {
        GNB_WARN_UE("ra-no-pucch", tc, "preamble %u not answered: all %u cyclic shifts of the %u format-0 PRBs from %u are held",
                    preamble, (unsigned)PUCCH_SR_CS_COUNT, (unsigned)PUCCH_DED_NPRB, (unsigned)r->pucch_ded_prb);
        PLAN_MAC(p)->rnti_release(PLAN_MAC(p)->user, tc);
        p->st.ra_abandoned++;
        return -ENOSPC;
    }
    /* ... and its periodic CSI report pair (gnb_csi_alloc): with every pair
     * held its report would land on another UE's format-2 PUCCH. */
    if (gnb_csi_alloc(tc) < 0) {
        GNB_WARN_UE("ra-no-csi", tc, "preamble %u not answered: all %u CSI report pairs (%u format-2 blocks x %u report slots "
                    "of the %u-slot period) are held", preamble,
                    (unsigned)((r->pucch_csi_resources ? r->pucch_csi_resources : 1u) * gnb_csi_report_slot_count()),
                    (unsigned)(r->pucch_csi_resources ? r->pucch_csi_resources : 1u), gnb_csi_report_slot_count(),
                    (unsigned)r->csi_report_period);
        gnb_pucch_free_rnti(&p->sched.pucch, tc);
        PLAN_MAC(p)->rnti_release(PLAN_MAC(p)->user, tc);
        p->st.ra_abandoned++;
        return -ENOSPC;
    }
    mac_ra_load_note(&p->ra_load, plan_abs_ms(p, p->live));
    memset(e, 0, sizeof(*e));
    e->used = 1u; e->st = PLAN_RA_PREAMBLE;
    e->tc_rnti = tc; e->ra_rnti = ra_rnti; e->preamble = preamble; e->symbol = symbol; e->fdm = fdm;
    e->ta = timing_adv; e->msg1_abs = msg1; e->rar_abs = rar_abs; e->msg3_abs = msg3_abs;
    e->m3_rb_start = (uint16_t)m3_start; e->m3_rb_size = m3->rb_size; e->m3_mcs = m3->mcs;
    e->m3_k2 = k2; e->m3_row = row; e->bi = mac_ra_load_bi(&p->ra_load);
    {   struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
        /* The UE's timer starts after its Msg3 plus the UE-gNB RTT, T_TA +
         * k_mac; in these downlink slots that is k_mac after the Msg3 slot
         * (the RAR slot bounds it from below, as before).
         * SPEC[TS 38.321 5.1.5]: "plus the UE-gNB RTT."
         * SPEC[TS 38.321 3.1]: "UE-gNB RTT: For non-terrestrial networks, the sum of the UE's Timing Advance value (see TS 38.211 [8] clause" */
        e->deadline_abs = rar_abs + kmac + plan_ms_to_slots(p, (uint32_t)r->ra_cont_resol_timer_ms + pol.msg3_abandon_margin_ms); }
    GNB_INFO_UE("ra-preamble", tc, "preamble=%u at %u.%u (symbol %u, fdm %u): RAR at slot %llu, Msg3 at %llu PRB %u+%u",
                preamble, sfn, slot, symbol, fdm, (unsigned long long)rar_abs, (unsigned long long)msg3_abs,
                e->m3_rb_start, e->m3_rb_size);
    return 0;
}

/* An attempt that ends: its temporary C-RNTI and, unless a UE record
 * took it over, the format-0 resource reserved for it. */
void plan_ra_drop(struct plan *p, struct plan_ra *e)
{
    e->used = 0u;
    if (e->cfra) return;          /* the C-RNTI and the PUCCH resource are the UE's */
    if (!plan_ue_by_rnti(p, e->tc_rnti)) gnb_pucch_free_rnti(&p->sched.pucch, e->tc_rnti);
    PLAN_MAC(p)->rnti_release(PLAN_MAC(p)->user, e->tc_rnti);
}

/* RARs due in this slot, one RAR MAC PDU per RA-RNTI (TS 38.321 6.1.5). */
static void ra_service_rar(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    struct oai_rar_occasion occ[OAI_RAR_MAX_PER_SLOT];
    struct plan_rar_entry ent[OAI_RAR_MAX_PER_SLOT][GNB_MAX_UES];
    unsigned nocc = 0;
    for (unsigned k = 0; k < PLAN_MAX_RA; k++) {
        struct plan_ra *e = &p->ra[k];
        if (!e->used || e->st != PLAN_RA_PREAMBLE || e->rar_abs != s->abs) continue;
        unsigned g = 0;
        for (; g < nocc; g++) if (occ[g].ra_rnti == e->ra_rnti) break;
        if (g == nocc) {
            if (nocc >= OAI_RAR_MAX_PER_SLOT || nocc >= oai_sched_rar_slots_per_occasion(c)) {
                GNB_WARN_UE("rar-slot-full", e->tc_rnti, "slot %u.%u answers %u RA-RNTIs already", s->sfn, s->slot, nocc);
                plan_ra_drop(p, e); continue;
            }
            occ[nocc] = (struct oai_rar_occasion){ .ra_rnti = e->ra_rnti, .bi = e->bi, .n = 0, .e = ent[nocc] };
            nocc++;
        }
        if (occ[g].n >= GNB_MAX_UES) continue;
        ent[g][occ[g].n] = (struct plan_rar_entry){ .rapid = e->preamble, .timing_adv = e->ta, .tc_rnti = e->tc_rnti };
        if (oai_sched_msg3_ul_grant(c, e->m3_rb_start, e->m3_rb_size, e->m3_row, &ent[g][occ[g].n].grant) != 0) continue;
        occ[g].n++;
    }
    if (nocc == 0u) return;
    struct plan_mark mark; plan_slot_mark(s, &mark);
    uint8_t cces[OAI_RAR_MAX_PER_SLOT]; unsigned ncce = 0;
    struct oai_dl_tb tbs[OAI_RAR_MAX_PER_SLOT];
    const int pdu_base = (int)s->n_tb;
    for (unsigned g = 0; g < nocc; g++) {
        const int cce = plan_slot_dci_common(p, s);
        uint8_t *buf; uint32_t cap;
        if (cce < 0 || plan_slot_tb_open(s, &buf, &cap) < 0) break;
        cces[ncce++] = (uint8_t)cce;
        tbs[g] = (struct oai_dl_tb){ buf, cap, 0, 0, 0 };
        /* Each occasion's TB is committed after the build; open the next
         * sink past the room this one may take. */
        plan_slot_tb_commit(s, 0u, (uint16_t)s->n_tb);
    }
    unsigned built = 0;
    int rc = ncce == nocc ? oai_sched_add_rar_slot(c, s->sfn, s->slot, occ, nocc, &s->dl_tti, cces, ncce,
                                                    (uint16_t)pdu_base, tbs, &built) : -ENOSPC;
    if (rc != 0 || built == 0u) {
        plan_slot_rollback(s, &mark);
        for (unsigned k = 0; k < PLAN_MAX_RA; k++) {
            struct plan_ra *e = &p->ra[k];
            if (!e->used || e->st != PLAN_RA_PREAMBLE || e->rar_abs != s->abs) continue;
            GNB_WARN_UE("rar-build-failed", e->tc_rnti, "slot %u.%u rc=%d: this UE retries", s->sfn, s->slot, rc);
            plan_ra_drop(p, e);
        }
        return;
    }
    /* The TB sinks were opened with zero length: record the built sizes. */
    s->n_tb = (unsigned)pdu_base;
    {   uint32_t used = mark.arena_used;
        for (unsigned g = 0; g < built; g++) {
            s->tb_off[s->n_tb] = (uint32_t)(tbs[g].buf - s->arena);
            s->tb_len[s->n_tb] = tbs[g].len;
            s->tb_pdu_index[s->n_tb] = (uint16_t)(pdu_base + g);   /* the PDSCH's pduIndex (SCF 222.10 3.4.6) */
            s->n_tb++;
            used = s->tb_off[s->n_tb - 1u] + tbs[g].len;
        }
        s->arena_used = used; }
    for (unsigned g = 0; g < nocc; g++) {
        for (unsigned i = 0; i < occ[g].n; i++) {
            struct plan_ra *e = plan_ra_by_tc(p, occ[g].e[i].tc_rnti);
            if (!e) continue;
            if (g >= built) { plan_ra_drop(p, e); continue; }
            if (e->cfra) {
                /* SPEC[TS 38.321 5.1.4]: "consider the Random Access procedure successfully completed." */
                struct gnb_ue_ctx *cu = plan_ue_by_rnti(p, e->tc_rnti);
                if (cu) {
                    struct plan_uex *x = plan_uex_of(p, cu);
                    /* SPEC[TS 38.321 5.2]: "when a Timing Advance Command is received in a Random Access Response message for a Serving Cell belonging to a TAG or in a MSGB" */
                    x->tat_start_abs = s->abs;
                    /* A recovery resource: the candidate beam it names is
                     * the UE's beam from now on, and the recovery waits
                     * for a PDCCH to its C-RNTI (TS 38.321 5.17). */
                    if (x->cfra_bfr) {
                        struct gnb_cell_ue *ce = plan_cue_of(p, cu);
                        if (ce) { ce->beam.best_ssb = x->cfra_ssb; ce->beam.tci_state = x->cfra_ssb; }
                        x->bfr_pending = 1u;
                        x->cfra_bfr = 0u;
                        p->st.bfr_preambles++;
                        /* Something to send the UE, so a PDCCH follows: a
                         * grant for the uplink it was told to recover on. */
                        gnb_ul_on_sr(cu, s->sfn, (uint8_t)s->slot);
                        GNB_INFO_UE("bfr-preamble", cu->rnti, "recovery on candidate SS/PBCH %u", x->cfra_ssb);
                    }
                    x->cfra_preamble = PLAN_CFRA_NONE;
                }
                p->st.rar_sent++;
                p->st.cfra_done++;
                plan_ra_drop(p, e);
                continue;
            }
            e->st = PLAN_RA_RAR_SENT;
            struct plan_slot *m3s = plan_slot_get(p, e->msg3_abs);
            if (!m3s) continue;
            /* The Msg3 reception on exactly the granted PRBs (TS 38.213 8.2). */
            if (gnb_prb_grid_reserve_sym(&m3s->ul, e->m3_rb_start, e->m3_rb_size, plan_ul_data_sym(p)) < 0) {
                p->st.ul_prb_collisions++;
                GNB_DEBUG("ul-prb-collision", "Msg3 PRB %u+%u of TC-RNTI 0x%x already taken in its slot (the grant was sized before the slot was planned)",
                          (unsigned)e->m3_rb_start, (unsigned)e->m3_rb_size, (unsigned)e->tc_rnti);
            }
            struct plan_pusch b = { .rnti = e->tc_rnti, .kind = PLAN_PUSCH_MSG3,
                                    .rb_start = e->m3_rb_start, .rb_size = e->m3_rb_size,
                                    .pid = 0, .ndi = 0, .mcs = e->m3_mcs, .rv = 0, .tb_bytes = 0 };
            (void)plan_slot_book_pusch(p, m3s, &b);
            p->st.rar_sent++;
        }
    }
}

/* A Msg3 retransmission (TS 38.321 5.4.2.2; TS 38.213 8.3: DCI format
 * 0_0 with the temporary C-RNTI) at this DCI slot's PUSCH row. */
void plan_ra_msg3_retx(struct plan *p, struct plan_slot *s, uint8_t row, uint8_t k2, uint8_t pusch_slot)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    struct gnb_sched_policy pol; gnb_sched_policy_get(&pol);
    (void)pusch_slot;
    /* The last symbol of a common DCI: CORESET#0's, from the CSS start. */
    const struct mac_coreset0 *g0 = mac_coreset0_lookup(c->coreset0_index, c->ssb_scs_khz, 15u << c->scs_common, c->coreset0_tables_40mhz, c->fr2);
    const uint8_t css_last = (uint8_t)(p->cfg.radio->common_pdcch_start_symbol + (g0 ? g0->n_symb : 1u) - 1u);
    for (unsigned k = 0; k < PLAN_MAX_RA; k++) {
        struct plan_ra *e = &p->ra[k];
        if (!e->used || e->st != PLAN_RA_MSG3_RETX) continue;
        /* The DCI format 0_0 leaves the UE its PUSCH preparation time (TS
         * 38.214 6.4) at the RAR's timing advance; otherwise a later slot. */
        const uint32_t koff = plan_koffset_cell_slots(p);   /* a TC-RNTI grant: the cell's K_offset */
        if (!plan_pusch_prep_ok(p, plan_n_ta_of_rar(p, e->ta), s->abs, css_last, k2 + koff)) continue;
        struct plan_slot *ps = plan_slot_get(p, s->abs + k2 + koff);
        if (!ps) continue;
        if (!gnb_prb_grid_is_free_sym(&ps->ul, e->m3_rb_start, e->m3_rb_size, plan_ul_data_sym(p))) continue;
        const int cce = plan_slot_dci_common(p, s);
        if (cce < 0) continue;
        const uint8_t rv = gnb_rv_seq((uint8_t)(e->m3_retx + 1u));
        struct nfapi_msg_acc *msg = p->cfg.ul_dci_in_dl_tti ? &s->dl_tti : &s->ul_dci;
        const struct oai_ul_grant g = { .rnti = e->tc_rnti, .rb_start = e->m3_rb_start, .rb_size = e->m3_rb_size,
                                        .harq_pid = 0u, .ndi = 0u, .mcs = e->m3_mcs, .rv = rv,
                                        .tpc = pol.msg3_retx_tpc, .time_res = row, .cce = (uint8_t)cce };
        if (oai_sched_add_ul_dci(c, msg, &g) != 0) {
            plan_slot_dci_release(s, 0u, cce, p->cfg.radio->common_pdcch_aggregation_level);
            continue;
        }
        (void)gnb_prb_grid_reserve_sym(&ps->ul, e->m3_rb_start, e->m3_rb_size, plan_ul_data_sym(p));
        struct plan_pusch b = { .rnti = e->tc_rnti, .kind = PLAN_PUSCH_GRANT,
                                .rb_start = e->m3_rb_start, .rb_size = e->m3_rb_size,
                                .pid = 0, .ndi = 0, .mcs = e->m3_mcs, .rv = rv, .tb_bytes = 0 };
        (void)plan_slot_book_pusch(p, ps, &b);
        e->m3_retx++; e->st = PLAN_RA_RAR_SENT;
        GNB_INFO_UE("msg3-retx", e->tc_rnti, "retransmission %u: DCI at %u.%u, PUSCH slot %llu rv=%u",
                    e->m3_retx, s->sfn, s->slot, (unsigned long long)ps->abs, rv);
    }
}

int plan_on_msg3(struct plan *p, uint16_t tc_rnti, const uint8_t crid[6])
{
    PLAN_OWNER(p, -EPERM);
    if (!crid) return -EINVAL;
    struct plan_ra *e = plan_ra_by_tc(p, tc_rnti);
    if (!e) {
        GNB_WARN_UE("msg3-untracked", tc_rnti, "Msg3 for an identity with no attempt in flight");
        p->st.unknown_rnti++;
        return -ENOENT;
    }
    e->crid_valid = 1u; e->st = PLAN_RA_MSG3_OK;
    /* The UE record exists from here (TS 38.321 5.1.5: the temporary
     * C-RNTI becomes the C-RNTI when contention resolution succeeds). */
    struct gnb_ue_ctx *u = plan_ue_create(p, tc_rnti);
    if (!u) {
        GNB_WARN_UE("msg3-not-admitted", tc_rnti, "no UE context for the identity: contention resolution is not sent");
        plan_ra_drop(p, e);
        p->st.ra_abandoned++;
        return -ENOSPC;
    }
    struct plan_uex *x = plan_uex_of(p, u);
    memcpy(x->crid, crid, 6u); x->crid_valid = 1u;
    /* N_TA from the RAR's timing advance command (TS 38.213 4.2). */
    x->n_ta_tc = x->n_ta_prev_tc = plan_n_ta_of_rar(p, e->ta);
    /* The UE started its timeAlignmentTimer on the RAR's Timing Advance
     * Command (TS 38.321 5.1.4, 5.2). */
    x->tat_start_abs = e->rar_abs;
    GNB_INFO_UE("ra-msg3", tc_rnti, "Msg3 received, contention resolution identity recorded");
    return 0;
}

int plan_on_msg4_rrc(struct plan *p, uint16_t c_rnti, const uint8_t *rrc, uint32_t len)
{
    PLAN_OWNER(p, -EPERM);
    if (!rrc || len == 0u || len > sizeof(((struct plan_uex *)0)->msg4_rrc)) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_rnti(p, c_rnti);
    struct plan_ra *e = plan_ra_by_tc(p, c_rnti);
    if (!u || !e || !e->crid_valid) return -ENOENT;
    struct plan_uex *x = plan_uex_of(p, u);
    memcpy(x->msg4_rrc, rrc, len); x->msg4_rrc_len = (uint16_t)len; x->msg4_pending = 1u;
    const uint64_t floor = p->next_target > p->live + p->cfg.slot_advance ? p->next_target : p->live + p->cfg.slot_advance;
    x->msg4_abs = plan_msg4_slot(p, floor, &x->msg4_k1);
    x->msg4_fb_abs = x->msg4_abs == UINT64_MAX ? 0u : x->msg4_abs + x->msg4_k1;
    return 0;
}

static void ra_service_msg4(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        struct gnb_ue_ctx *u = &p->sched.core.ue[i];
        struct plan_uex *x = &p->uex[i];
        if (!u->used || !x->used || !x->msg4_pending || x->msg4_abs != s->abs) continue;
        struct plan_ra *e = plan_ra_by_tc(p, u->rnti);
        if (!e) { x->msg4_pending = 0u; continue; }
        struct plan_mark mark; plan_slot_mark(s, &mark);
        const int cce = plan_slot_dci_common(p, s);
        uint8_t *buf; uint32_t cap;
        const int pi = cce < 0 ? -1 : plan_slot_tb_open(s, &buf, &cap);
        struct oai_dl_tb tb = { buf, cap, 0, 0, 0 };
        int rc = pi < 0 ? -ENOSPC : oai_sched_add_msg4(c, s->sfn, s->slot, u->rnti, x->crid, x->msg4_rrc, x->msg4_rrc_len,
                                                        x->msg4_k1, &s->dl_tti, (uint8_t)cce, (uint16_t)pi, &tb);
        if (rc != 0) {
            plan_slot_rollback(s, &mark);
            GNB_WARN_UE("msg4-build-failed", u->rnti, "slot %u.%u rc=%d", s->sfn, s->slot, rc);
            /* The next slot that can carry it, while the contention timer allows. */
            x->msg4_abs = plan_msg4_slot(p, s->abs + 1u, &x->msg4_k1);
            x->msg4_fb_abs = x->msg4_abs == UINT64_MAX ? 0u : x->msg4_abs + x->msg4_k1;
            continue;
        }
        plan_slot_tb_commit(s, tb.len, (uint16_t)pi);
        x->msg4_pending = 0u; e->st = PLAN_RA_MSG4_SENT;
        /* The HARQ process carries the Msg4 (lcid 0xff marks it), its
         * acknowledgement lands k1 (chosen with the slot) later on the common PUCCH
         * resource of TS 38.213 9.2.1 derived from THIS DCI's first CCE. */
        u->harq_pid_limit[0] = 16u;   /* Msg4 is a DCI format 1_0: a 4-bit field (TS 38.212 7.3.1.2.1) */
        const int pid = gnb_harq_pick_new(u, GNB_DL);
        if (pid >= 0) {
            /* The process stores the Msg4 MAC PDU as built: a NACK
             * retransmits that block (TS 38.321 5.3.2.2) as a raw PDU. */
            /* ... with the PRBs it took: a retransmission (TS 38.321 5.3.2.2)
             * is a run of that count. Recorded as 0, the retransmission of a
             * negatively acknowledged Msg4 was allocated nothing and never
             * built, and contention resolution failed on every NACK. */
            gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, r->msg4_mcs, tb.rb_start, tb.rb_size, PLAN_LCID_MSG4,
                            tb.buf, tb.len, s->sfn, (uint8_t)s->slot);
            const uint64_t fb = s->abs + x->msg4_k1;
            /* One HARQ-ACK bit: the UE has no PDSCH-Config yet (the Msg4
             * carries it), so no second-codeword bit (TS 38.213 9.1.3.1). */
            gnb_harq_dl_expect_fb(u, (uint8_t)pid, plan_sfn_of(p, fb), (uint8_t)plan_slot_of(p, fb), 0u, 1u);
            struct pucch_grant pg;
            if (gnb_pucch_harq(&p->sched.pucch, u->rnti, (uint8_t)cce, r->msg4_pucch_n_cce,
                               r->msg4_pucch_resource_indicator, 1u, s->sfn, (uint8_t)s->slot,
                               x->msg4_k1, &pg) == 0 && pg.valid) {
                struct plan_slot *fs = plan_slot_get(p, fb);
                if (fs) (void)plan_slot_book_pucch(p, fs, &pg, 1);
            }
        }
        p->st.msg4_sent++;
        GNB_INFO_UE("ra-msg4-built", u->rnti, "slot %u.%u rrc_bytes=%u cce=%d", s->sfn, s->slot, x->msg4_rrc_len, cce);
    }
}

void plan_ra_service(struct plan *p, struct plan_slot *s)
{
    ra_service_orders(p, s);
    plan_cg_dci_service(p, s);     /* the type-2 grant's activation / release PDCCH */
    plan_sps_dci_service(p, s);    /* the downlink assignment's                     */
    plan_sfi_service(p, s);        /* the slot format indication (TS 38.213 11.1.1) */
    if (s->dir != GNB_SLOT_DL) return;
    ra_service_rar(p, s);
    ra_service_msg4(p, s);
}

void plan_ra_expire(struct plan *p)
{
    for (unsigned k = 0; k < PLAN_MAX_RA; k++) {
        struct plan_ra *e = &p->ra[k];
        if (!e->used || p->live < e->deadline_abs) continue;
        /* Contention resolution did not complete (TS 38.321 5.1.5): the
         * temporary identity is released; a UE record that never
         * acknowledged its Msg4 goes with it. */
        struct gnb_ue_ctx *u = plan_ue_by_rnti(p, e->tc_rnti);
        if (u) {
            struct plan_uex *x = plan_uex_of(p, u);
            if (x->st == PLAN_UE_DEDICATED) { e->used = 0u; continue; }
            plan_ue_destroy(p, u);      /* releases the RNTI and the entry */
        } else {
            plan_ra_drop(p, e);
        }
        p->st.ra_abandoned++;
        GNB_INFO("ra-abandoned", "tc-rnti=%#06x: contention resolution did not complete", e->tc_rnti);
    }
}

/* The first valid PRACH occasion of a PRACH slot (0-based), or -1: one
 * that starts at least N_gap symbols after the last downlink symbol (of
 * this slot, or of the previous one when this slot has none) and after
 * the last symbol of an SS/PBCH block of the slot. The later occasions
 * of the slot are valid with it. The branch "within UL symbols" needs
 * the special slot's uplink symbols, which the cell does not carry: an
 * occasion valid only through it is not armed.
 * SPEC[TS 38.213 8.1]: "if a UE is provided tdd-UL-DL-ConfigurationCommon or sib1-tdd-UL-DL-ConfigurationCommon for a cell, a PRACH occasion for the cell in a PRACH slot is valid if"
 * SPEC[TS 38.213 8.1]: "it does not precede a SS/PBCH block in the PRACH slot and starts at least"
 * N_gap, Table 8.1-2, by preamble SCS: the long formats' 1.25 and 5 kHz
 * 0; msg1-SubcarrierSpacing 15, 30, 60, 120 kHz 2; 480 kHz 8; 960 kHz 16.
 * SPEC[TS 38.213 8.1]: "1.25 kHz or 5 kHz 0 15 kHz or 30 kHz or 60 kHz or 120 kHz 2 480 kHz 8 960 kHz 16" */
int plan_prach_first_valid(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t spf,
                           uint64_t abs, const struct mac_prach_cfg *pc)
{
    const uint16_t slot = (uint16_t)(abs % spf);
    /* SPEC[TS 38.213 8.1]: "For paired spectrum or supplementary uplink band all PRACH occasions are valid."
     * The downlink symbols and the SS/PBCH block are on the other
     * carrier, so nothing bounds the occasions here. */
    if (c->frame_duplex_type == 0u) return mac_prach_occasions(pc) ? 0 : -1;
    const unsigned scs_khz = 15u << c->prach_sub_c_spacing;
    const int n_gap = pc->format <= MAC_PRACH_FMT_3 ? 0
                    : scs_khz <= 120u ? 2 : scs_khz == 480u ? 8 : 16;
    const unsigned dl = gnb_slot_dl_symbols(c, slot);
    const unsigned prev = (slot + spf - 1u) % spf;
    int bound = dl ? (int)dl - 1 : (gnb_slot_direction(c, (uint16_t)prev) == GNB_SLOT_DL ? -1 : -1 - n_gap - 1);
    uint16_t crb, n_crb; uint8_t n_sym = 0;
    (void)gnb_cell_ssb_span(c, &crb, &n_crb, &n_sym);   /* the block's symbols at the common SCS */
    for (unsigned j = 0; j < r->ssb_count && j < GNB_RADIO_MAX_SSB; j++)
        if (r->ssb_period_slots && n_sym && abs % r->ssb_period_slots == r->ssb_slot[j] &&
            (int)r->ssb_first_symbol[j] + n_sym - 1 > bound)
            bound = (int)r->ssb_first_symbol[j] + n_sym - 1;
    const unsigned nt = mac_prach_occasions(pc);
    for (unsigned n = 0; n < nt; n++)
        if ((int)(pc->start_symbol + n * pc->duration) >= bound + 1 + n_gap) return (int)n;
    return -1;
}
