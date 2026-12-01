/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_slot.c - the per-slot object (docs/scheduler-greenfield.md §2.2):
 * the maps, the CCE maps, the transport-block arena, the receptions
 * booked for the slot, and its emission. Planned with the fixed
 * occupants on creation (§2.4).
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "mac/mac_prach_cfg.h"
#include <string.h>
#include <errno.h>

uint16_t plan_slot_dl_sym(const struct plan *p, const struct plan_slot *s)
{
    const struct gnb_pdsch_row w = gnb_radio_pdsch_row(p->cfg.radio, s->special_pdsch);
    return gnb_sym_mask(w.start_symbol, w.num_symbols);
}
/* A slot that carries PDSCH: a downlink slot, or a special slot whose
 * leading downlink symbols (TS 38.213 11.1) hold the special row. */
int plan_cell_carries_pdsch(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t slot)
{
    if (gnb_slot_is_dl(c, slot)) return 1;
    return r && gnb_slot_direction(c, slot) == GNB_SLOT_FLEXIBLE &&
           gnb_radio_special_row_fits(r, gnb_slot_dl_symbols(c, slot));
}
int plan_slot_carries_pdsch(const struct plan *p, uint16_t slot)
{
    return plan_cell_carries_pdsch(p->cfg.cell, p->cfg.radio, slot);
}
/* Whether an uplink slot can be the HARQ-ACK slot of some PDSCH slot: a
 * PDSCH-carrying slot k1 earlier for a k1 of either DCI format's set
 * (TS 38.213 9.2.3) at or above the processing floor. */
static int slot_carries_harq_ack(const struct plan *p, uint16_t ul_slot, uint8_t min_k1)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (!gnb_slot_is_ul(p->cfg.cell, ul_slot)) return 0;
    if (min_k1 < 1u) min_k1 = 1u;
    for (unsigned k1 = min_k1; k1 <= 8u; k1++)
        if (plan_slot_carries_pdsch(p, (uint16_t)((ul_slot + p->spf - (k1 % p->spf)) % p->spf))) return 1;
    for (unsigned i = 0; i < r->dl_data_to_ul_ack_count; i++) {
        const unsigned k1 = r->dl_data_to_ul_ack[i];
        if (k1 < min_k1) continue;
        if (plan_slot_carries_pdsch(p, (uint16_t)((ul_slot + p->spf - (k1 % p->spf)) % p->spf))) return 1;
    }
    return 0;
}

uint16_t plan_ul_data_sym(const struct plan *p)
{
    return gnb_sym_mask(p->cfg.radio->ul_data_start_symbol, p->cfg.radio->ul_data_num_symbols);
}

/* The UE processing floor the HARQ-ACK rules use for the cell (the
 * peer's minimum, TS 38.214 5.3, from policy; a UE's own capability
 * raises it per UE). */
static uint8_t plan_min_k1(const struct plan *p)
{
    struct gnb_sched_policy pol;
    (void)p;
    if (!gnb_sched_policy_ready()) return 0u;
    gnb_sched_policy_get(&pol);
    return pol.peer_min_k1_slots;
}

uint16_t plan_room_in_window(struct plan *p, struct plan_slot *s, int ul, uint8_t slice,
                             uint16_t wlo, uint16_t whi, uint16_t sym)
{
    struct gnb_prb_grid *g = ul ? &s->ul : &s->dl;
    uint16_t room = gnb_prb_grid_free_in_sym(g, wlo, whi, sym);
    const uint16_t slice_room = gnb_prb_grid_slice_room(g, wlo, whi, slice, ul ? &p->slice_view_ul : &p->slice_view_dl, sym);
    if (slice_room < room) room = slice_room;
    const uint16_t ceiling = plan_ctrl_room(p, s, ul);   /* the PRB ceiling for UE data */
    if (ceiling < room) room = ceiling;
    return room;
}

/* Fixed uplink occupants (§2.4), on the symbols each occupies. */
void plan_slot_ul_plan(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (s->ul_planned) return;
    s->ul_planned = 1u;
    gnb_prb_grid_reset(&s->ul, c->ul_grid_size);
    if (!plan_slot_any_ul(p, s)) return;

    /* The configured uplink grants of this slot (TS 38.321 5.8.2): their
     * resource blocks are the UE's whether it transmits or not, so they are
     * reserved with the slot's map, before any dynamic grant is placed. */
    plan_cg_service(p, s);
    /* PRACH occasion: N_RB^RA from msg1-FrequencyStart (TS 38.211 Table
     * 6.3.3.2-1) on the symbols of the valid occasions the plan arms (Table
     * 6.3.3.2-3 from the starting symbol, N_dur^RA each; TS 38.213 8.1). */
    const struct mac_prach_cfg *pc = mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
    const int first = mac_prach_is_occasion(pc, s->sfn, (uint8_t)s->slot, c->scs_common, c->prach_sub_c_spacing, c->fr2)
                    ? plan_prach_first_valid(c, p->cfg.radio, p->spf, s->abs, pc) : -1;
    if (first >= 0) {
        const uint8_t w = mac_prach_rb_width(c->prach_sequence_length == 0, c->prach_sub_c_spacing, c->scs_common);
        const uint16_t psym = pc->duration
            ? gnb_sym_mask((uint8_t)(pc->start_symbol + (unsigned)first * pc->duration),
                           (uint8_t)((mac_prach_occasions(pc) - (unsigned)first) * pc->duration))
            : (uint16_t)GNB_PRB_GRID_ALL_SYM;
        if (w && gnb_prb_grid_reserve_sym(&s->ul, c->prach_k1, w, psym) < 0) {
            p->st.ul_prb_collisions++;
            GNB_DEBUG("ul-prb-collision", "PRACH occasion PRB %u+%u symbols 0x%x already taken in slot %u",
                      (unsigned)c->prach_k1, (unsigned)w, (unsigned)psym, (unsigned)s->slot);
        }
    }
    /* The PUCCH resources of the cell, in the slots configuration gives
     * them (TS 38.213 9.2): the dedicated format-0 resource in the SR
     * occasion and in every slot a HARQ-ACK can land in under the k1
     * rule; the format-2 resource in the CSI report slot and in the
     * HARQ-ACK slots (resource set 1 for codebooks above two bits,
     * 9.2.1); the common resource set's two edge blocks in the Msg4
     * acknowledgement slot. Each on its own symbols. */
    const uint8_t k1_floor = plan_min_k1(p);
    /* A HARQ-ACK slot under the k1 rule; in a CSI report occasion the
     * HARQ-ACK of a reporting UE rides with its report (plan_uci). */
    const int harq_slot = slot_carries_harq_ack(p, s->slot, k1_floor);
    const int sr_slot = gnb_pucch_sr_slot_any(&p->sched.pucch, s->abs);
    const uint16_t ded_sym = gnb_sym_mask((uint8_t)r->pucch_ded_sym, 1u);
    const uint16_t csi_sym = gnb_sym_mask((uint8_t)r->pucch_csi_start_symbol, (uint8_t)r->pucch_csi_num_symbols);
    /* Marked, not reserved: a reservation takes nothing when any part of
     * the range is held, and a PUCCH resource left out of the map is
     * handed to a PUSCH (plan_config_check refuses resources that
     * overlap each other). */
    if (sr_slot || harq_slot)
        gnb_prb_grid_mark_sym(&s->ul, r->pucch_ded_prb, (uint16_t)PUCCH_DED_NPRB, ded_sym);
    if (gnb_csi_report_slot_claims(s->abs) || harq_slot)
        for (unsigned j = 0; j < (r->pucch_csi_resources ? r->pucch_csi_resources : 1u); j++)
            gnb_prb_grid_mark_sym(&s->ul, (uint16_t)(r->pucch_csi_prb + j * r->pucch_csi_prb_stride),
                                  r->pucch_csi_nrof_prb, csi_sym);
    /* The common PUCCH of a Msg4's HARQ-ACK (TS 38.213 9.2.1), in the slot
     * its Msg4 chose. */
    int msg4_ack = 0;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES && !msg4_ack; i = gnb_sched_ue_next(&p->sched.core, i + 1u))
        msg4_ack = p->uex[i].used && p->uex[i].msg4_fb_abs == s->abs;
    if (msg4_ack) {
        uint16_t lo = 0, n = 0; uint8_t cf = 0, cn = 0;
        gnb_pucch_common_prb_span(&p->sched.pucch, &lo, &n);
        gnb_pucch_common_sym_span(&p->sched.pucch, &cf, &cn);
        if (n && (uint32_t)lo + n <= s->ul.n_prb) {
            gnb_prb_grid_mark_sym(&s->ul, lo, n, gnb_sym_mask(cf, cn));
            gnb_prb_grid_mark_sym(&s->ul, (uint16_t)(s->ul.n_prb - lo - n), n, gnb_sym_mask(cf, cn));
        }
    }
    /* Periodic SRS occasions of admitted UEs (TS 38.211 6.4.1.4.4) on
     * the resource's symbols; aperiodic ones are booked when triggered. */
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        if (!p->sched.core.ue[i].used) continue;
        struct srs_grant sg;
        if (!gnb_srs_due(&p->sched.ue[i].srs_cfg, p->sched.core.ue[i].rnti, s->sfn, (uint8_t)s->slot, &sg)) continue;
        if ((uint32_t)r->srs_bandwidth_start + r->srs_bandwidth_size <= s->ul.n_prb)
            (void)gnb_prb_grid_reserve_sym(&s->ul, r->srs_bandwidth_start, r->srs_bandwidth_size,
                                           gnb_sym_mask(sg.start_sym, sg.n_sym));
        break;
    }
}

static void plan_slot_init(struct plan *p, struct plan_slot *s, uint64_t abs)
{
    memset(s, 0, sizeof(*s));
    s->abs = abs; s->valid = 1u;
    s->sfn = plan_sfn_of(p, abs); s->slot = plan_slot_of(p, abs);
    s->dir = (uint8_t)gnb_slot_direction(p->cfg.cell, s->slot);
    oai_p7_dl_tti_begin(&s->dl_tti, s->sfn, s->slot);
    oai_p7_ul_dci_begin(&s->ul_dci, s->sfn, s->slot);
    /* The DL map, planned from configuration alone (SS/PBCH block,
     * CSI-RS, the CORESETs, on their symbols). */
    gnb_prb_grid_reset(&s->dl, p->cfg.cell->dl_grid_size);
    oai_dl_prb_plan(p->cfg.cell, &s->dl, s->sfn, s->slot);
    /* A special slot: only its leading downlink symbols are downlink (TS
     * 38.213 11.1); the rest is never given to a PDSCH. */
    if (s->dir == GNB_SLOT_FLEXIBLE) {
        const uint8_t d = gnb_slot_dl_symbols(p->cfg.cell, s->slot);
        s->special_pdsch = (uint8_t)(gnb_radio_special_row_fits(p->cfg.radio, d) ? 1u : 0u);
        /* A UE whose TDD-UL-DL-ConfigDedicated takes more of the slot's
         * flexible symbols downlink has them: only the symbols no UE owns
         * are closed to a PDSCH (TS 38.213 11.1). */
        const uint8_t most = plan_tdd_dl_symbols_max(p, s->slot);
        if (most < GNB_PRB_GRID_SYMBOLS)
            gnb_prb_grid_mark_sym(&s->dl, 0u, s->dl.n_prb,
                                  gnb_sym_mask(most, (uint8_t)(GNB_PRB_GRID_SYMBOLS - most)));
    }
    plan_slot_ul_plan(p, s);
}

struct plan_slot *plan_slot_peek(struct plan *p, uint64_t abs)
{
    struct plan_slot *s = &p->slots[abs % PLAN_RING];
    return (s->valid && s->abs == abs) ? s : NULL;
}

struct plan_slot *plan_slot_get(struct plan *p, uint64_t abs)
{
    struct plan_slot *s = &p->slots[abs % PLAN_RING];
    if (s->valid && s->abs == abs) return s;
    if (s->valid && s->abs >= p->live) {
        /* A slot still ahead of the PHY would be evicted by one a whole
         * ring further: the reach a producer asked for exceeds the ring.
         * Refused rather than overwritten (the SFN-wrap class of defect). */
        GNB_ERROR("plan-slot-ring-overrun",
                  "slot %llu asked for ring index %u that holds live slot %llu",
                  (unsigned long long)abs, (unsigned)(abs % PLAN_RING),
                  (unsigned long long)s->abs);
        return NULL;
    }
    plan_slot_init(p, s, abs);
    return s;
}

void plan_slot_mark(const struct plan_slot *s, struct plan_mark *m)
{
    m->len = s->dl_tti.len; m->n_pdus = s->dl_tti.n_pdus;
    m->n_type0 = s->dl_tti.n_type0; m->n_type1 = s->dl_tti.n_type1; m->n_type2 = s->dl_tti.n_type2;
    m->n_data = s->dl_tti.n_data_pdus;
    m->cce0 = s->cce[0]; m->cce1 = s->cce[1]; m->n_tb = s->n_tb; m->arena_used = s->arena_used;
    m->ul_dci_len = s->ul_dci.len; m->ul_dci_n_pdus = s->ul_dci.n_pdus;
    m->dl = s->dl;
}
void plan_slot_rollback(struct plan_slot *s, const struct plan_mark *m)
{
    s->dl_tti.len = m->len; s->dl_tti.n_pdus = m->n_pdus;
    s->dl_tti.n_type0 = m->n_type0; s->dl_tti.n_type1 = m->n_type1; s->dl_tti.n_type2 = m->n_type2;
    s->dl_tti.n_data_pdus = m->n_data;
    s->cce[0] = m->cce0; s->cce[1] = m->cce1; s->n_tb = m->n_tb; s->arena_used = m->arena_used;
    s->ul_dci.len = m->ul_dci_len; s->ul_dci.n_pdus = m->ul_dci_n_pdus;
    s->dl = m->dl;
}

/* A common-search-space candidate of CORESET#0 (TS 38.213 10.1, Y = 0,
 * the configured aggregation level and candidate count): the first
 * whose CCEs are free in this slot. */
int plan_slot_dci_common(struct plan *p, struct plan_slot *s)
{
    const unsigned L = p->cfg.radio->common_pdcch_aggregation_level;
    /* A candidate whose REGs (CORESET#0 interleaved, TS 38.211 7.3.2.2)
     * meet a UE-specific DCI already placed in CORESET#1 is skipped. */
    uint8_t pos[16];
    const unsigned n = oai_sched_dl_candidates(p->cfg.cell, OAI_SS_COMMON, pos, 16u);
    for (unsigned i = 0; i < n; i++) {
        const uint64_t mask = ((L >= 64u) ? ~0ull : ((1ull << L) - 1ull)) << pos[i];
        if (s->cce[0] & mask) continue;
        if (s->cce[1] & oai_sched_uss_conflicts(p->cfg.cell, mask)) continue;
        s->cce[0] |= mask;
        return (int)pos[i];
    }
    p->st.no_candidate++;
    GNB_DEBUG("pdcch-no-candidate", "slot %u.%u: no free common-search-space candidate of AL %u (CORESET#0 CCEs 0x%llx)",
              s->sfn, s->slot, L, (unsigned long long)s->cce[0]);
    return -1;
}

/* A UE-specific candidate of CORESET#1 (Y_p,n of the C-RNTI, TS 38.213
 * 10.1). A CCE that shares a resource element with the CORESET#0 CCEs a
 * DCI of this slot took is out; the rest of CORESET#1 is free, the
 * overlap of two CORESETs only matters where both are transmitted on. */
int plan_slot_dci_uss(struct plan *p, struct plan_slot *s, uint16_t rnti, uint8_t *L_out)
{
    struct oai_uss_cand cand[OAI_USS_CANDIDATES_MAX];
    const unsigned n = oai_sched_uss_candidates(p->cfg.cell, rnti, s->slot, cand, OAI_USS_CANDIDATES_MAX);
    /* the CORESET#1 CCEs sharing a resource element with the CORESET#0 CCEs taken in this slot */
    const uint64_t conflict = s->cce[0] ? oai_sched_uss_conflicts(p->cfg.cell, s->cce[0]) : 0ull;
    for (unsigned i = 0; i < n; i++) {
        const uint64_t mask = ((1ull << cand[i].L) - 1ull) << cand[i].cce;
        if ((s->cce[1] | conflict) & mask) continue;
        s->cce[1] |= mask;
        if (L_out) *L_out = cand[i].L;
        return (int)cand[i].cce;
    }
    p->st.no_candidate++;
    GNB_DEBUG_UE("pdcch-no-candidate", rnti, "slot %u.%u: none of %u UE-specific candidates free (CORESET#1 CCEs 0x%llx, "
                 "CORESET#0 conflicts 0x%llx)", s->sfn, s->slot, n, (unsigned long long)s->cce[1], (unsigned long long)conflict);
    return -1;
}

void plan_slot_dci_release(struct plan_slot *s, unsigned coreset, int cce, uint8_t L)
{
    if (cce < 0 || coreset > 1u) return;
    s->cce[coreset] &= ~((((L >= 64u) ? ~0ull : ((1ull << L) - 1ull))) << (unsigned)cce);
}

int plan_slot_tb_open(struct plan_slot *s, uint8_t **buf, uint32_t *cap)
{
    if (s->n_tb >= PLAN_MAX_TB || s->arena_used >= PLAN_ARENA_BYTES) return -1;
    *buf = s->arena + s->arena_used;
    *cap = PLAN_ARENA_BYTES - s->arena_used;
    return (int)s->n_tb;
}
void plan_slot_tb_commit(struct plan_slot *s, uint32_t len, uint16_t pdu_index)
{
    if (s->n_tb >= PLAN_MAX_TB || s->arena_used + len > PLAN_ARENA_BYTES) return;
    s->tb_off[s->n_tb] = s->arena_used; s->tb_len[s->n_tb] = len; s->tb_pdu_index[s->n_tb] = pdu_index;
    s->arena_used += len; s->n_tb++;
}
uint32_t plan_slot_tb_room(const struct plan_slot *s)
{
    if (s->n_tb >= PLAN_MAX_TB) return 0u;
    return PLAN_ARENA_BYTES - s->arena_used;
}

/* ---- bookings for the slot's UL_TTI ---------------------------------------- */
int plan_slot_book_pusch(struct plan *p, struct plan_slot *s, const struct plan_pusch *b)
{
    if (s->n_pusch >= PLAN_MAX_PUSCH) return -ENOSPC;
    plan_slot_ul_plan(p, s);
    s->pusch[s->n_pusch++] = *b;
    return 0;
}

int plan_slot_book_pucch(struct plan *p, struct plan_slot *s, const struct pucch_grant *g, int harq)
{
    plan_slot_ul_plan(p, s);
    const uint16_t sym = gnb_sym_mask(g->start_sym, g->n_sym);
    const uint16_t n = g->n_prb ? g->n_prb : 1u;
    /* One PUCCH with HARQ-ACK per UE per slot (TS 38.213 9.2.3): a
     * booking for the same UE widens to the larger codebook and moves
     * to its resource. */
    if (harq) {
        for (unsigned i = 0; i < s->n_pucch; i++) {
            struct plan_pucch *b = &s->pucch[i];
            if (!b->harq || b->g.rnti != g->rnti) continue;
            if (g->n_harq_bits > b->g.n_harq_bits) {
                if (g->format != b->g.format || g->prb != b->g.prb) {
                    (void)gnb_prb_grid_reserve_sym(&s->ul, g->prb, n, sym);
                    if (g->freq_hop) (void)gnb_prb_grid_reserve_sym(&s->ul, g->second_hop_prb, n, sym);
                }
                b->g = *g;
            }
            return 0;
        }
    }
    /* The slot's PUCCH receptions: the plan's table, and the PHY's
     * capability (policy max_pucchs_per_slot) counting the periodic SR and
     * CSI occasions the slot carries besides the bookings - this UE's own
     * ride on the booking. */
    if (s->n_pucch >= PLAN_MAX_PUCCH ||
        s->n_pucch + plan_uci_periodic_count(p, s, g->rnti) >= p->sched.core.max_pucchs_per_slot) return -ENOSPC;
    /* Into the map; a resource the plan already holds is that hold. */
    if (!gnb_prb_grid_is_free_sym(&s->ul, g->prb, n, sym)) {
        const struct gnb_radio_cfg *r = p->cfg.radio;
        /* A common resource of pucch-ResourceCommon (TS 38.213 Table 9.2.1-1)
         * is shared the same way: format 0 or 1, the UEs of one occasion told
         * apart by the cyclic shift r_PUCCH gives each (TS 38.213 9.2.1). */
        const int planned = (g->common && (g->format == PUCCH_F0 || g->format == PUCCH_F1)) ||
                            (g->prb >= r->pucch_ded_prb && g->prb < r->pucch_ded_prb + PUCCH_DED_NPRB && n == 1u) ||
                            (n == r->pucch_csi_nrof_prb && g->prb >= r->pucch_csi_prb && r->pucch_csi_prb_stride &&
                             (g->prb - r->pucch_csi_prb) % r->pucch_csi_prb_stride == 0u &&
                             (g->prb - r->pucch_csi_prb) / r->pucch_csi_prb_stride < r->pucch_csi_resources);
        if (!planned) {
            p->st.ul_prb_collisions++;
            GNB_DEBUG("ul-prb-collision", "PUCCH PRB %u+%u symbols 0x%x already taken in slot %u (not the dedicated or a CSI PUCCH PRB)",
                      (unsigned)g->prb, (unsigned)n, (unsigned)sym, (unsigned)s->slot);
        }
    } else {
        (void)gnb_prb_grid_reserve_sym(&s->ul, g->prb, n, sym);
        if (g->freq_hop) (void)gnb_prb_grid_reserve_sym(&s->ul, g->second_hop_prb, n, sym);
    }
    s->pucch[s->n_pucch].g = *g;
    s->pucch[s->n_pucch].harq = (uint8_t)(harq ? 1u : 0u);
    s->n_pucch++;
    return 0;
}

int plan_slot_book_srs(struct plan *p, struct plan_slot *s, const struct plan_srs_rx *r)
{
    if (s->n_srs >= PLAN_MAX_SRS) return -ENOSPC;
    plan_slot_ul_plan(p, s);
    const struct gnb_radio_cfg *rc = p->cfg.radio;
    if ((uint32_t)rc->srs_bandwidth_start + rc->srs_bandwidth_size <= s->ul.n_prb)
        (void)gnb_prb_grid_reserve_sym(&s->ul, rc->srs_bandwidth_start, rc->srs_bandwidth_size,
                                       gnb_sym_mask(r->sg.start_sym, r->sg.n_sym));
    s->srs[s->n_srs++] = *r;
    return 0;
}

/* ---- emission ----------------------------------------------------------------- */
void plan_slot_emit(struct plan *p, struct plan_slot *s)
{
    if (!s->valid) return;
    if (s->dl_tti.n_pdus) {
        oai_p7_finish(&s->dl_tti);
        p->ops.emit(p->ops.user, NFAPI_MSG_DL_TTI_REQ, s->dl_tti.buf, s->dl_tti.len);
        if (s->n_tb) {
            struct nfapi_msg_tx_data_req_pdu pdus[PLAN_MAX_TB];
            for (unsigned i = 0; i < s->n_tb; i++)
                pdus[i] = (struct nfapi_msg_tx_data_req_pdu){ s->tb_pdu_index[i], s->arena + s->tb_off[i], s->tb_len[i] };
            uint8_t tx[GNB_RING_SLOT_CAPACITY_BYTES - NFAPI_HDR_LEN];
            const uint32_t n = nfapi_msg_tx_data_req_multi(s->sfn, s->slot, pdus, s->n_tb, tx, sizeof(tx));
            if (n) p->ops.emit(p->ops.user, NFAPI_MSG_TX_DATA_REQ, tx, n);
            else { p->st.tb_overflow++;
                   GNB_ERROR("plan-tx-data-overflow", "slot %u.%u: %u transport blocks do not fit one TX_Data",
                             s->sfn, s->slot, s->n_tb); }
        }
        if (s->emitted) p->st.reemits++; else p->st.emits++;
        s->emitted = 1u;
    }
    if (!p->cfg.ul_dci_in_dl_tti && s->ul_dci.n_pdus) {
        oai_p7_finish(&s->ul_dci);
        p->ops.emit(p->ops.user, NFAPI_MSG_UL_DCI_REQ, s->ul_dci.buf, s->ul_dci.len);
        oai_p7_ul_dci_begin(&s->ul_dci, s->sfn, s->slot);
    }
}

void plan_slot_expire(struct plan *p)
{
    for (unsigned i = 0; i < PLAN_RING; i++) {
        struct plan_slot *s = &p->slots[i];
        if (!s->valid || s->abs >= p->live) continue;
        s->valid = 0u;
    }
}

void plan_slice_view_fill(struct plan *p, int ul, uint16_t n_prb, const uint16_t *order, unsigned n)
{
    struct gnb_prb_slice_view *v = ul ? &p->slice_view_ul : &p->slice_view_dl;
    struct gnb_slice_prb *prb = ul ? p->slice_ul : p->slice_dl;
    v->n = gnb_slice_prb_table(ul ? 1 : 0, n_prb, prb, GNB_SLICE_MAX);
    v->prb = prb;
    v->demand = 0u;
    for (unsigned i = 0; i < n && v->n; i++) {
        struct gnb_ue_ctx *u = plan_ue_by_rnti(p, order[i]);
        const uint8_t sl = u ? plan_slice_of(p, u) : GNB_SLICE_NONE;
        if (sl < GNB_SLICE_MAX) v->demand |= 1u << sl;
    }
}

void plan_slice_segment(const struct plan *p, uint8_t slice, int ul, uint16_t *lo, uint16_t *hi)
{
    const struct gnb_prb_slice_view *v = ul ? &p->slice_view_ul : &p->slice_view_dl;
    if (slice >= v->n || !v->prb[slice].seg) return;
    if (v->prb[slice].seg_lo > *lo) *lo = v->prb[slice].seg_lo;
    if (v->prb[slice].seg_hi < *hi) *hi = v->prb[slice].seg_hi;
    if (*hi < *lo) *hi = *lo;
}
