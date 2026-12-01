/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_cg.c - transmission without dynamic grant, uplink (TS 38.321 5.8.2):
 * "configured grant Type 1 where an uplink grant is provided by RRC, and
 * stored as configured uplink grant". The scheduler arms the reception of
 * every occasion of the configured periodicity - no DCI goes out for it -
 * on the configured resource blocks and MCS, with the HARQ process the
 * clause's equation gives.
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "sched/gnb_prbgrid.h"
#include "sched/gnb_slotmap.h"
#include "plan/plan_emit.h"
#include "mac/mac_prach_cfg.h"

#include <errno.h>
#include <string.h>

/* SPEC[TS 38.321 5.8.2]: "HARQ Process ID = [floor(CURRENT_symbol/periodicity)] modulo nrofHARQ-Processes"
 * SPEC[TS 38.321 5.8.2]: "where CURRENT_symbol refers to the first symbol of the first transmission occasion of a repetition bundle that takes place."
 * The periodicity is configured in slots here, so it is that many symbols
 * of the normal cyclic prefix; harq_offset is harq-ProcID-Offset2. */
static uint8_t cg_harq_pid(const struct plan_ue_cg *cg, uint64_t abs, unsigned first_symbol)
{
    /* SPEC[TS 38.211 4.3.2]: "Number of OFDM symbols per slot, slots per frame, and slots per subframe for normal"
     * (14 for the normal cyclic prefix, whatever the numerology). */
    const uint64_t symbols_per_slot = 14u;
    const uint64_t current_symbol = abs * symbols_per_slot + first_symbol;
    const uint64_t periodicity = (uint64_t)cg->period_slots * symbols_per_slot;
    return (uint8_t)((current_symbol / periodicity) % cg->n_harq + cg->harq_offset);
}

int plan_ue_cg(struct plan *p, uint32_t ue_id, const struct plan_ue_cg *cg, uint64_t from_abs)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    struct plan_uex *x = plan_uex_of(p, u);
    if (!cg || cg->period_slots == 0u) {           /* released */
        memset(&x->cg, 0, sizeof(x->cg));
        u->ul_harq_reserved = 0u;
        return 0;
    }
    const struct gnb_cell_params *c = p->cfg.cell;
    if (cg->offset_slots >= cg->period_slots || cg->rb_size == 0u ||
        (uint32_t)cg->rb_start + cg->rb_size > c->ul_grid_size ||
        cg->n_harq == 0u || (uint32_t)cg->n_harq + cg->harq_offset > gnb_capacity_harq_processes() ||
        cg->mcs >= 29u)
        return -EINVAL;
    /* Its occasions' PUSCHs are ones the PHY receives in their slots
     * (policy max_ues_per_slot_ul) beside the other UEs' configured grants
     * there, on resource blocks none of them holds: over the next sixteen
     * occasions, as an SPS assignment's are checked. */
    {   const uint64_t base = from_abs == UINT64_MAX || p->live > from_abs ? p->live : from_abs;
        const uint64_t first = base + (cg->offset_slots + cg->period_slots - base % cg->period_slots) % cg->period_slots;
        for (unsigned k = 0; k < 16u; k++) {
            int ov = 0;
            const unsigned others = plan_semipersistent_at(p, u, first + (uint64_t)k * cg->period_slots, 1,
                                                           cg->rb_start, cg->rb_size, &ov);
            if (ov || (p->sched.core.max_ues_per_slot_ul && others >= p->sched.core.max_ues_per_slot_ul)) return -EBUSY;
            /* A PRACH occasion there keeps its PRBs (plan_slot_ul_plan
             * reserves them after the configured grants). */
            const uint64_t a = first + (uint64_t)k * cg->period_slots;
            const struct mac_prach_cfg *pc = mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
            if (pc && mac_prach_is_occasion(pc, plan_sfn_of(p, a), (uint8_t)plan_slot_of(p, a), c->scs_common,
                                            c->prach_sub_c_spacing, c->fr2) &&
                plan_prach_first_valid(c, p->cfg.radio, p->spf, a, pc) >= 0) {
                const uint32_t w = mac_prach_rb_width(c->prach_sequence_length == 0, c->prach_sub_c_spacing, c->scs_common);
                if ((uint32_t)cg->rb_start < (uint32_t)c->prach_k1 + w && (uint32_t)c->prach_k1 < (uint32_t)cg->rb_start + cg->rb_size)
                    return -EBUSY;
            }
        } }
    x->cg = *cg;
    x->cg_from_abs = from_abs;
    u->ul_harq_reserved = 0u;
    for (unsigned i = 0; i < cg->n_harq; i++) u->ul_harq_reserved |= 1u << (cg->harq_offset + i);
    GNB_INFO_UE("cg-configured", u->rnti, "every %u slots from offset %u: %u RBs from %u at MCS %u, %u HARQ processes",
                cg->period_slots, cg->offset_slots, cg->rb_size, cg->rb_start, cg->mcs, cg->n_harq);
    return 0;
}

int plan_ue_cg2(struct plan *p, uint32_t ue_id, uint16_t cs_rnti, const struct plan_ue_cg *cg, int activate)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    if (cs_rnti == 0u || cs_rnti == u->rnti) return -EINVAL;
    struct plan_uex *x = plan_uex_of(p, u);
    if (activate) {
        /* The grant itself is checked as type 1's is; its occasions start
         * after the activation PDCCH reaches the UE. An activation carries a
         * grant - no period is plan_ue_cg's release, not an activation. */
        if (!cg || cg->period_slots == 0u) return -EINVAL;
        const int rc = plan_ue_cg(p, ue_id, cg, UINT64_MAX);
        if (rc != 0) return rc;
        x->cg_pending = 1u;
    } else {
        x->cg_pending = 2u;
    }
    x->cg_cs_rnti = cs_rnti;
    GNB_INFO_UE("cg2-pending", u->rnti, "%s on CS-RNTI %#06x", activate ? "activation" : "release", cs_rnti);
    return 0;
}

/* The activation and release PDCCHs of a configured scheduling due in
 * this slot (TS 38.213 10.2) - the semi-persistent assignment's and the
 * type-2 grant's, through their ops (plan_cs_dci_ops). */
void plan_cs_dci_service(struct plan *p, struct plan_slot *s, const struct plan_cs_dci_ops *ops)
{
    if (s->dir != GNB_SLOT_DL) return;
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        struct plan_uex *x = &p->uex[k];
        if (!x->used || !ops->pending(x)) continue;
        struct gnb_ue_ctx *u = plan_ue_by_id(p, x->ue_id);
        if (!u) continue;
        /* The activation or release is a PDCCH: outside its DRX Active
         * Time or in a measurement gap the UE does not monitor it (TS
         * 38.321 5.7, 5.14), so it waits for a slot the UE does. */
        if (!plan_drx_may_schedule(p, u, s->abs)) continue;
        struct plan_mark mark; plan_slot_mark(s, &mark);
        const int cce = plan_slot_dci_common(p, s);
        /* The common search space's candidates are taken this slot: the
         * other pending activations wait for the next one. */
        if (cce < 0) { plan_slot_rollback(s, &mark); break; }
        if (ops->build(p, s, x, (uint8_t)cce) != 0) {
            plan_slot_rollback(s, &mark);
            continue;
        }
        ops->sent(p, s, u, x);
    }
}

static uint8_t cg_pending(const struct plan_uex *x) { return x->cg_pending; }

static int cg_build(struct plan *p, struct plan_slot *s, const struct plan_uex *x, uint8_t cce)
{
    return oai_sched_add_cg_dci(p->cfg.cell, &s->dl_tti, x->cg_cs_rnti, x->cg_pending == 1u,
                                x->cg.rb_start, x->cg.rb_size, x->cg.mcs, /*time_res*/0u,
                                /*tpc*/1u, cce);
}

static void cg_sent(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, struct plan_uex *x)
{
    if (x->cg_pending == 1u) {
        /* The UE stores the grant when it reads the PDCCH: its
         * occasions from the next slot on are the configured ones. */
        x->cg_from_abs = s->abs + 1u;
    } else {
        memset(&x->cg, 0, sizeof(x->cg));
        u->ul_harq_reserved = 0u;
    }
    GNB_INFO_UE("cg2-dci", u->rnti, "slot %u.%u: %s on CS-RNTI %#06x", s->sfn, s->slot,
                x->cg_pending == 1u ? "activation" : "release", x->cg_cs_rnti);
    x->cg_pending = 0u;
    p->st.cg_dcis++;
}

/* The activation and release PDCCHs due in this slot (TS 38.213 10.2). */
void plan_cg_dci_service(struct plan *p, struct plan_slot *s)
{
    static const struct plan_cs_dci_ops ops = { cg_pending, cg_build, cg_sent };
    plan_cs_dci_service(p, s, &ops);
}

int plan_cg_occasion_at(struct plan *p, const struct gnb_ue_ctx *u, uint64_t abs)
{
    const struct plan_uex *x = plan_uex_of(p, u);
    return x && x->used && x->cg.period_slots != 0u && abs >= x->cg_from_abs &&
           abs % x->cg.period_slots == x->cg.offset_slots;
}

void plan_cg_service(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    if (!gnb_slot_is_ul(c, s->slot)) return;
    for (unsigned k = gnb_sched_ue_next(&p->sched.core, 0u); k < GNB_SCHED_MAX_UES; k = gnb_sched_ue_next(&p->sched.core, k + 1u)) {
        struct plan_uex *x = &p->uex[k];
        if (!x->used || x->cg.period_slots == 0u || s->abs < x->cg_from_abs) continue;
        if (s->abs % x->cg.period_slots != x->cg.offset_slots) continue;
        struct gnb_ue_ctx *u = plan_ue_by_id(p, x->ue_id);
        if (!u) continue;
        /* In a measurement gap the UE sends nothing on the UL-SCH: the
         * occasion is not armed (a reception of nothing), the UE's data
         * waits for the next one.
         * SPEC[TS 38.321 5.14]: "not transmit on UL-SCH except for Msg3" */
        if (plan_gap(p, u, s->abs, p->cfg.radio->ul_data_start_symbol,
                     (unsigned)p->cfg.radio->ul_data_start_symbol + p->cfg.radio->ul_data_num_symbols)) continue;
        const uint16_t sym = plan_ul_data_sym(p);
        /* The PHY's capability: PUSCHs one slot carries (policy
         * max_ues_per_slot_ul), a Msg3 booked there among them. */
        if (p->sched.core.max_ues_per_slot_ul && s->n_pusch >= p->sched.core.max_ues_per_slot_ul) {
            GNB_WARN_UE("cg-slot-full", u->rnti, "slot %u.%u: the configured-grant occasion finds %u PUSCHs of %u there",
                        s->sfn, s->slot, s->n_pusch, (unsigned)p->sched.core.max_ues_per_slot_ul);
            continue;
        }
        struct plan_mark mark; plan_slot_mark(s, &mark);
        if (gnb_prb_grid_reserve_sym(&s->ul, x->cg.rb_start, x->cg.rb_size, sym) < 0) {
            /* The occasion's resource blocks are taken: nothing is armed
             * there, and the UE's transmission is lost. The configuration
             * put the grant where something else already is. */
            p->st.ul_prb_collisions++;
            GNB_DEBUG("ul-prb-collision", "configured grant PRB %u+%u of ue %u already taken in slot %u",
                      (unsigned)x->cg.rb_start, (unsigned)x->cg.rb_size, (unsigned)x->ue_id, (unsigned)s->slot);
            plan_slot_rollback(s, &mark);
            continue;
        }
        struct plan_pusch b = { .rnti = u->rnti, .kind = PLAN_PUSCH_CG,
                                .rb_start = x->cg.rb_start, .rb_size = x->cg.rb_size,
                                .pid = cg_harq_pid(&x->cg, s->abs, p->cfg.radio->ul_data_start_symbol),
                                .ndi = 0u, .mcs = x->cg.mcs, .rv = 0u,
                                .mcs_table = oai_ul_mcs_table(p->cfg.radio, 0, oai_ul_tp(p->cfg.radio, 0), 1),
                                .tp = (uint8_t)oai_ul_tp(p->cfg.radio, 0),
                                .ptrs_ue = plan_cue_of(p, u)->dedicated_ready, .bwp_ded = 1u,
                                .layers = 1u, .dmrs_ports = 0x0001u };
        if (plan_slot_book_pusch(p, s, &b) != 0) { plan_slot_rollback(s, &mark); continue; }
        p->st.cg_occasions++;
        /* The occasion is the UE's chance to send what it has - a poll
         * needs no DCI for it: a lost SR is no longer invisible, the BSR
         * rides the occasion (TS 38.321 5.4.5). The polling clock restarts. */
        {   const uint32_t fr = (uint32_t)(s->abs / p->spf);
            u->last_poll_frame = fr ? fr : 1u; }
    }
}
