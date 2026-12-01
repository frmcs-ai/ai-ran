/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_api.c - the scheduler's interface to the modules around it
 * (include/plan/plan.h, second half): configuration, system information,
 * bearers, a UE's share of the dedicated configuration, the L1 helpers,
 * the air frame and the counters by name. Every function forwards to the
 * module that owns the matter; this file is where the outside stops.
 */
#include "sched/gnb_cell_store.h"
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_slotmap.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_pucch.h"
#include "sched/gnb_si_store.h"
#include "sched/gnb_qos.h"
#include "mac/mac_prach_cfg.h"
#include "plan/plan_emit.h"
#include "common/gnb_capacity.h"

#include <errno.h>
#include <string.h>

int plan_configure(const struct gnb_cell_params *cell, const struct gnb_radio_cfg *radio,
                   const struct gnb_sched_policy *policy)
{
    /* Everything is checked before anything is installed. */
    if (cell) {
        struct gnb_cell_params c = *cell;
        c.valid = 0;
        if (gnb_cell_params_validate_and_derive(&c) != 0) return PLAN_CFG_BAD_CELL;
    }
    if (radio && !gnb_radio_cfg_check(radio)) return PLAN_CFG_BAD_RADIO;
    if (policy && !gnb_sched_policy_check(policy)) return PLAN_CFG_BAD_POLICY;
    if ((cell || radio) && plan_running() > 0u) {
        GNB_ERROR("plan-config-busy", "%s change refused: a scheduler is running on the one in force, "
                  "which stays in force; stop the cell (plan_fini) to change it",
                  cell ? "cell" : "radio profile");
        return PLAN_CFG_BUSY;
    }
    if (cell && gnb_cell_store_set(cell) != 0) return PLAN_CFG_BAD_CELL;
    if (radio && gnb_radio_cfg_set(radio) != 0) return PLAN_CFG_BAD_RADIO;
    if (policy && gnb_sched_policy_set(policy) != 0) return PLAN_CFG_BAD_POLICY;
    return PLAN_CFG_OK;
}

int plan_config_get(struct gnb_cell_params *cell, struct gnb_radio_cfg *radio, struct gnb_sched_policy *policy)
{
    int rc = 0;
    if (cell) {
        const struct gnb_cell_params *c = gnb_cell_store_get();
        if (c) *cell = *c; else rc = -ENODATA;
    }
    if (radio) { gnb_radio_cfg_get(radio); if (!gnb_radio_cfg_ready()) rc = -ENODATA; }
    if (policy) { gnb_sched_policy_latest(policy); if (!gnb_sched_policy_ready()) rc = -ENODATA; }
    return rc;
}

int plan_mib_table(const uint8_t *tbl) { return oai_sched_set_mib_table(tbl); }

int plan_si_set(uint8_t si_type, const uint8_t *payload, uint32_t len,
                const struct gnb_si_schedule *schedule, int enable)
{
    int rc = 0;
    if (schedule) rc = gnb_si_schedule_set(si_type, schedule);
    if (rc == 0 && payload) rc = gnb_si_set(si_type, payload, len);
    if (rc == 0 && enable >= 0) rc = gnb_si_enable(si_type, enable);
    return rc;
}

void plan_srb_lcp(uint8_t priority, uint32_t pbr_kbps, uint16_t bsd_ms) { qos_srb_defaults(priority, pbr_kbps, bsd_ms); }

int plan_slice_policy_set(const struct gnb_slice_policy *list, unsigned n)
{
    /* An RB segment inside the carrier: startCellRBAlloc "allowedValues:0 to
     * N_grid_size - 1", numberOfPRBs "1 to N_grid_size-startCellRBAlloc"
     * (o-ran-o1-odu-rballoc). */
    const struct gnb_cell_params *c = gnb_cell_store_get();
    for (unsigned i = 0; c && list && i < n; i++)
        if ((list[i].dl_rb_count && (unsigned)list[i].dl_rb_start + list[i].dl_rb_count > c->dl_grid_size) ||
            (list[i].ul_rb_count && (unsigned)list[i].ul_rb_start + list[i].ul_rb_count > c->ul_grid_size))
            return PLAN_CFG_BAD_SLICES;
    return gnb_slice_policy_set(list, n) == 0 ? PLAN_CFG_OK : PLAN_CFG_BAD_SLICES;
}

unsigned plan_slice_policy_get(struct gnb_slice_policy *out, unsigned cap)
{
    return gnb_slice_policy_get(out, cap);
}

int plan_process_reset(void)
{
    gnb_si_init();
    return 0;
}

/* The RLC entities are the binding's (plan_ops.rlc); this forwards on the
 * plan's thread and drops what the plan queues for the channel. */
int plan_rlc(struct plan *p, uint32_t ue_id, uint8_t lcid, enum plan_rlc_op op, const void *cfg, uint32_t cfg_len)
{
    PLAN_OWNER(p, -EPERM);
    int rc;
    switch (op) {
    case PLAN_RLC_ESTABLISH:
        if (cfg && !cfg_len) return -EINVAL;
        if (!cfg && lcid != 1u) return -EINVAL;   /* the default configuration is SRB1's (TS 38.331 9.2.1) */
        /* An existing entity is replaced: released, with its data (TS 38.322
         * 5.1.3), then established afresh (5.1.1). */
        plan_lc_forget(p, ue_id, lcid, 1);
        return PLAN_RLC(p)->establish(PLAN_RLC(p)->user, ue_id, lcid, cfg, cfg ? cfg_len : 0u);
    case PLAN_RLC_REESTABLISH:
        rc = PLAN_RLC(p)->reestablish(PLAN_RLC(p)->user, ue_id, lcid);
        /* TS 38.322 5.1.2: "discard all RLC SDUs, RLC SDU segments, and RLC
         * PDUs, if any" -- the SDUs the plan still queues for the channel too. */
        if (rc == 0) plan_lc_forget(p, ue_id, lcid, 1);
        return rc;
    case PLAN_RLC_RELEASE:
        plan_lc_forget(p, ue_id, lcid, 1);      /* TS 38.322 5.1.3: the same discard */
        return PLAN_RLC(p)->release(PLAN_RLC(p)->user, ue_id, lcid);
    }
    return -EINVAL;
}

int plan_ue_dedicated_for(uint16_t c_rnti, struct plan_ue_dedicated *out)
{
    if (!out || !gnb_radio_cfg_ready()) return -ENODATA;
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    memset(out, 0, sizeof(*out));
    out->sr_period_slots = r->sr_period_slots;
    {   const int o = gnb_pucch_sr_offset_of(c_rnti);   /* the UE's (gnb_pucch_alloc_sr), the configured one before */
        out->sr_offset_slots = (uint16_t)(o >= 0 ? o : gnb_pucch_sr_offset()); }
    /* The pair the scheduler gave this UE: the cyclic shift of its
     * format-0 resource, or the shift and orthogonal sequence of its
     * format-1 one (TS 38.211 6.3.2.4.1). */
    out->sr_pucch_format = r->pucch_ded_format;
    out->sr_pucch_num_symbols = r->pucch_ded_num_symbols;
    const int occ = r->pucch_ded_format == 1u ? gnb_pucch_f1_occ_of(c_rnti) : -1;
    const int cs = r->pucch_ded_format == 1u ? gnb_pucch_f1_cs_of(c_rnti) : gnb_pucch_f0_cs_of(c_rnti);
    out->sr_pucch_assigned = (uint8_t)(cs >= 0);
    out->sr_pucch_cyclic_shift = (uint8_t)(cs >= 0 ? cs : 0);
    {   const int prb = r->pucch_ded_format == 1u ? -1 : gnb_pucch_f0_prb_of(c_rnti);
        out->sr_pucch_prb = (uint16_t)(prb >= 0 ? prb : r->pucch_ded_prb); }
    out->sr_pucch_time_domain_occ = (uint8_t)(occ >= 0 ? occ : 0);
    out->csi_report_period_slots = r->csi_report_period;
    out->csi_report_offset_slots = gnb_csi_report_offset_for_rnti(c_rnti);
    out->pucch_f2_prb = gnb_pucch_f2_prb_for_rnti(c_rnti);
    out->pucch_f2_second_hop_prb = gnb_pucch_f2_second_hop_for_rnti(c_rnti);
    return 0;
}

int plan_slot_info(uint16_t sfn, uint16_t slot, struct plan_slot_info *out)
{
    const struct gnb_cell_params *c = gnb_cell_store_get();
    if (!c || !out || slot >= gnb_cell_slots_per_frame(c)) return -EINVAL;
    out->direction = (uint8_t)gnb_slot_direction(c, slot);
    out->dl_symbols = gnb_slot_dl_symbols(c, slot);
    out->ul_symbols = gnb_slot_ul_symbols(c, slot);
    out->carries_pdsch = (uint8_t)plan_cell_carries_pdsch(c, gnb_radio_cfg_ready() ? gnb_radio_cfg_active() : NULL,
                                                          slot);
    out->carries_pusch = (uint8_t)(gnb_slot_is_ul(c, slot) != 0);
    { const int fmt = gnb_slot_format_of(c, slot);
      out->slot_format = (uint8_t)(fmt >= 0 && fmt < 255 ? fmt : 255); }
    /* A PRACH slot with a valid occasion the plan arms (TS 38.213 8.1). */
    const struct mac_prach_cfg *pc = mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
    const uint16_t spf = gnb_cell_slots_per_frame(c);
    out->prach_occasion = (uint8_t)(out->direction != GNB_SLOT_DL && gnb_radio_cfg_ready() &&
        mac_prach_is_occasion(pc, sfn, (uint8_t)slot, c->scs_common, c->prach_sub_c_spacing, c->fr2) &&
        plan_prach_first_valid(c, gnb_radio_cfg_active(), spf, (uint64_t)sfn * spf + slot, pc) >= 0);
    return 0;
}

unsigned plan_harq_processes(void) { return gnb_capacity_harq_processes(); }
int plan_capacity_set(unsigned max_ues, unsigned harq_processes)
{
    if (max_ues == 0u || harq_processes == 0u) return -EINVAL;
    return gnb_capacity_set_max_ues(max_ues) == max_ues &&
           gnb_capacity_set_harq_processes(harq_processes) == harq_processes ? 0 : -EINVAL;
}

/* The counters of struct plan_stats, named from the same list. */
static const char *const stat_names[] = {
#define PLAN_STATS_NAME(name) #name,
    PLAN_STATS_FIELDS(PLAN_STATS_NAME)
#undef PLAN_STATS_NAME
};
_Static_assert(sizeof(stat_names) / sizeof(stat_names[0]) * sizeof(uint64_t) == sizeof(struct plan_stats),
               "plan: a counter added to struct plan_stats is named here");
const char *plan_stat_name(unsigned i)
{
    return i < sizeof(stat_names) / sizeof(stat_names[0]) ? stat_names[i] : "";
}
