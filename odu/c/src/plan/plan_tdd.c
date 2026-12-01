/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_tdd.c - the shape of the TDD slots (TS 38.213 11.1): the slot
 * configurations of TDD-UL-DL-ConfigDedicated that give one UE the
 * flexible symbols of the cell's pattern, the questions the downlink and
 * uplink passes ask of them, and the slot format indication that tells
 * the UEs the pattern (11.1.1, DCI format 2_0).
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"

#include <errno.h>
#include <string.h>

int plan_ue_tdd(struct plan *p, uint32_t ue_id, const struct plan_tdd_slot *slots, uint8_t n)
{
    PLAN_OWNER(p, -EPERM);
    if (n && !slots) return -EINVAL;
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    const struct gnb_cell_params *c = p->cfg.cell;
    /* SPEC[TS 38.211 4.1]: "frame structure type 2 is applicable to TDD"
     * A paired cell has no pattern, so there are no flexible symbols to
     * override. */
    if (!c || c->frame_duplex_type == 0u) return -EINVAL;
    const uint16_t per = c->slots_per_period;
    if (per == 0u || per > GNB_MAX_SLOTS_PER_FRAME) return -EINVAL;
    /* SPEC[TS 38.213 11.1]: "overrides only flexible symbols per slot over the number of slots as provided by tdd-UL-DL-"
     * One entry per slot of the pattern's period at most. */
    if (n > per) return -EINVAL;
    struct plan_uex *x = plan_uex_of(p, u);
    uint8_t set[GNB_MAX_SLOTS_PER_FRAME], dl[GNB_MAX_SLOTS_PER_FRAME], ul[GNB_MAX_SLOTS_PER_FRAME];
    memset(set, 0, sizeof(set));
    memset(dl, 0, sizeof(dl));
    memset(ul, 0, sizeof(ul));
    for (unsigned i = 0; i < n; i++) {
        const uint16_t idx = slots[i].slot_index;
        if (idx >= per || set[idx]) return -EINVAL;
        /* SPEC[TS 38.213 11.1]: "if symbols = explicit, nrofDownlinkSymbols provides a number of downlink first symbols in the slot and"
         * The downlink first symbols and the uplink last ones cannot
         * overlap; what is left between them stays flexible. */
        if ((unsigned)slots[i].dl_symbols + slots[i].ul_symbols > GNB_PRB_GRID_SYMBOLS) return -EINVAL;
        /* Only the pattern's flexible symbols are the configuration's to
         * take: an entry that gives the slot fewer downlink or uplink
         * symbols than the pattern already assigns would move a symbol
         * the common configuration owns. */
        if (slots[i].dl_symbols < gnb_slot_dl_symbols(c, idx) ||
            slots[i].ul_symbols < gnb_slot_ul_symbols(c, idx))
            return -EINVAL;
        set[idx] = 1u;
        dl[idx] = slots[i].dl_symbols;
        ul[idx] = slots[i].ul_symbols;
    }
    memcpy(x->tdd_set, set, sizeof(set));
    memcpy(x->tdd_dl, dl, sizeof(dl));
    memcpy(x->tdd_ul, ul, sizeof(ul));
    GNB_INFO_UE("ue-tdd-dedicated", u->rnti, "%u slot configuration(s) over a period of %u slots",
                (unsigned)n, (unsigned)per);
    return 0;
}

uint8_t plan_tdd_dl_symbols_max(const struct plan *p, uint16_t slot)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    uint8_t most = gnb_slot_dl_symbols(c, slot);
    const uint16_t per = c->slots_per_period;
    if (per == 0u) return most;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        const struct plan_uex *x = &p->uex[i];
        if (!x->used || !x->tdd_set[slot % per]) continue;
        if (x->tdd_dl[slot % per] > most) most = x->tdd_dl[slot % per];
    }
    return most;
}

/* A flexible slot some UE's configuration makes wholly downlink: the
 * downlink pass runs there a second time, with the cell's downlink row
 * bound, and serves those UEs alone. The cell configures two PDSCH rows -
 * the downlink slot's and the pattern's special one - so a configuration
 * that takes only SOME of the flexible symbols is still served by the
 * special row, which the pattern's own symbols size. */
int plan_tdd_any_dl(const struct plan *p, uint16_t slot)
{
    const uint16_t per = p->cfg.cell->slots_per_period;
    if (per == 0u) return 0;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        const struct plan_uex *x = &p->uex[i];
        if (x->used && x->tdd_set[slot % per] &&
            x->tdd_dl[slot % per] >= GNB_PRB_GRID_SYMBOLS)
            return 1;
    }
    return 0;
}

/* Whether the configured PUSCH's symbols lie in the uplink LAST symbols
 * the UE has in the slot (TS 38.213 11.1). An uplink slot gives it all
 * fourteen, so this is only ever a question in a flexible one. */
int plan_tdd_pusch_fits(const struct plan *p, const struct plan_uex *x, uint16_t slot)
{
    const uint8_t n = plan_ue_ul_symbols(p, x, slot);
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (n == 0u) return 0;
    return r->ul_data_start_symbol >= (unsigned)(GNB_PRB_GRID_SYMBOLS - n) &&
           (unsigned)r->ul_data_start_symbol + r->ul_data_num_symbols <= GNB_PRB_GRID_SYMBOLS;
}

/* The slot format indication of TS 38.213 11.1.1: in each monitoring
 * occasion the cell tells the UEs which of the slot format combinations
 * they were given applies from here (DCI format 2_0 on the SFI-RNTI).
 * The formats themselves are the cell's own pattern - the RRCSetup names
 * them - so nothing here chooses a slot's shape; it announces it. */
void plan_sfi_service(struct plan *p, struct plan_slot *s)
{
    const struct gnb_radio_cfg *r = p->cfg.radio;
    if (s->dir != GNB_SLOT_DL || r->sfi_period_slots == 0u) return;
    if (s->abs % r->sfi_period_slots != r->sfi_offset_slots) return;
    struct plan_mark mark; plan_slot_mark(s, &mark);
    const int cce = plan_slot_dci_common(p, s);
    if (cce < 0 || oai_sched_add_sfi_dci(p->cfg.cell, &s->dl_tti, (uint8_t)cce) != 0) {
        plan_slot_rollback(s, &mark);
        return;
    }
    p->st.sfi_dcis++;
    GNB_DEBUG("sfi-dci", "slot %u.%u: slot format combination %u on SFI-RNTI %#06x",
              s->sfn, s->slot, r->sfi_combination_index, r->sfi_rnti);
}
