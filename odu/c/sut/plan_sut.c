/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_sut.c - the scheduler's test ABI.
 *
 * This file belongs to the gNB, next to the library it exposes: it is the
 * seam a tester binds to (odu/c/build/libplan_sut.so and the generated
 * plan_sut.h), and the testers themselves are their own components
 * (components/mmt-studio-sched-tester). A change to plan.h is carried
 * here, the ABI version is raised, and every tester sees it at load time.
 *
 * A flat C ABI around the `plan` library (odu/c/include/plan/plan.h) for a
 * test harness written in any language: the harness plays everything
 * around the scheduler - the configuration source, L1 behind nFAPI P7,
 * the UE's MAC, the DU's F1 termination - through function calls, and reads back exactly
 * what the scheduler hands its PHY: the P7 request bodies, in order.
 *
 *   configuration   sut_reset() loads the reference cell, radio profile
 *                   and scheduling policy of odu/c/test/cell_fixture.h;
 *                   sut_set()/sut_get() override any scalar member of
 *                   the three structures by name (the table is generated
 *                   from the headers, sut_fields.gen.h); sut_start()
 *                   validates them the way the O-DU does and creates the
 *                   scheduler.
 *   stimuli         sut_slot() (SLOT.indication), sut_rach(), sut_crc(),
 *                   sut_uci_*(), sut_srs(), sut_ul_tb() (RX_Data: a MAC
 *                   PDU the harness built), the DU's F1 termination (UE, logical
 *                   channels, downlink SDUs, RRC for Msg4).
 *   observations    sut_pop_msg(): DL_TTI / UL_TTI / UL_DCI / TX_Data
 *                   bodies as emitted; sut_pop_ul_sdu(): uplink SDUs
 *                   delivered towards F1-U; sut_stat(): the counters.
 *   instances       two schedulers, each with its configuration context,
 *                   plan and observations; sut_select() picks the calling
 *                   thread's (0 until it selects another).
 *
 * Nothing here decides anything: every function forwards to the library.
 */
#include "sched/gnb_qos.h"
#include "plan/plan.h"            /* the scheduler's interface: all this file calls */
#include "sched/gnb_ctx.h"        /* the instances' configuration contexts */
#include "cell_fixture.h"         /* the reference configuration (values only) */
#include "sched/gnb_ue_sched.h"   /* struct gnb_sched_policy, for the field table */
#include "gnb_si.h"               /* struct gnb_si_schedule */
#include "gnb_cell.h"             /* gnb_cell_slots_per_frame */
#include "sched/gnb_srs_csi.h"     /* the SRS channel matrix -> TPMI / rank (off the scheduler's thread) */
#include "common/gnb_log.h"
#include "common/gnb_capacity.h"

#include <stddef.h>
#include <stdio.h>
#include <stdlib.h>
#include <errno.h>
#include <stdatomic.h>
#include <string.h>

#define SUT_API __attribute__((visibility("default")))

/* The version of this ABI: raised whenever an entry is renamed, removed or
 * re-typed (adding one does not break a tester bound to fewer). The tester
 * checks it at load time, so a stale library fails loudly. */
#define SUT_ABI_VERSION 35

SUT_API unsigned sut_abi_version(void) { return SUT_ABI_VERSION; }

/* ---- configuration under test ------------------------------------------------ */
#define SUT_MSG_CAP   4096u
/* The largest message the plan emits: one ring slot (a slot's TX_Data holds the build's largest block). */
#define SUT_MSG_BYTES GNB_RING_SLOT_CAPACITY_BYTES
struct sut_msg { uint16_t msg_id; uint32_t len; uint8_t body[SUT_MSG_BYTES]; };
struct sut_sdu { uint32_t ue_id; uint8_t drb_id, lcid; uint32_t len; uint8_t data[9000]; };
#define SUT_SDU_CAP 1024u
/* The scheduler's reports to the CU side, in order: RLC failure
 * (plan_ops.rlc_failure, kind 1) and UE lost (plan_ops.ue_lost, kind 2). */
struct sut_report { uint8_t kind, lcid, cause; uint16_t rnti; uint32_t ue_id; };
#define SUT_REPORT_CAP 256u

/* ---- instances ----------------------------------------------------------------
 * Two schedulers in one process (plan_cfg.ctx, sched/gnb_ctx.h): each
 * instance has its configuration context, its plan and its observations.
 * sut_select picks the calling thread's instance (0 unless it selects
 * another) and binds the thread to that instance's context. */
#define SUT_INSTANCES 2u
struct sut_inst {
    struct gnb_ctx *ctx;
    struct gnb_cell_params cell;
    struct gnb_radio_cfg radio;
    struct gnb_sched_policy policy;
    struct plan *plan;
    struct sut_msg *msgs; unsigned msg_head, msg_tail;
    /* The harness's own counters: written on the plan's thread, read by
     * sut_stat from any (as plan_stats may be), so atomic. */
    _Atomic uint64_t msg_lost;
    struct sut_sdu *sdus; unsigned sdu_head, sdu_tail;
    _Atomic uint64_t grant_count, grant_bytes, rlc_failures;
    struct sut_report reports[SUT_REPORT_CAP]; unsigned report_head, report_tail;
    struct plan_rlc_api rlc_api;
    struct plan_mac_api mac_api;
    struct plan_rrc_api rrc_api; int rrc_bound;
    struct plan_paging_cfg paging;
    struct plan_other_si_cfg other_si;
};
static struct sut_inst g_inst[SUT_INSTANCES];
static _Thread_local struct sut_inst *t_inst;
static struct sut_inst *current_inst(void) { return t_inst ? t_inst : &g_inst[0]; }
#define I (current_inst())

/* The configuration entries (no plan in hand: plan_configure, plan_si_set,
 * the cell's PUCCH resources, ...) work on the instance's context, bound
 * for the call and restored when it returns, as the O-DU's configuration
 * path does; the entries into a plan bind nothing, the plan binds its own
 * (plan_cfg.ctx) - so a thread that drives both instances reaches each
 * plan with whatever binding the other left. */
static void ctx_restore(struct gnb_ctx **prev) { (void)gnb_ctx_bind(*prev); }
#define use_ctx()     struct gnb_ctx *sut_prev_ctx_ __attribute__((cleanup(ctx_restore))) = gnb_ctx_bind(I->ctx)

/* The calling thread works on instance i from now on: 0 the process's
 * default context, 1 a context of its own. 0, -EINVAL or -ENOMEM. */
SUT_API int sut_select(unsigned i)
{
    if (i >= SUT_INSTANCES) return -EINVAL;
    struct sut_inst *n = &g_inst[i];
    if (i && !n->ctx && !(n->ctx = gnb_ctx_new())) return -ENOMEM;
    t_inst = n;
    return 0;
}
SUT_API unsigned sut_instances(void) { return SUT_INSTANCES; }
static int                     g_up;

struct sut_field { const char *st, *name; size_t off, elem, count; int is_signed; };
#define SUT_F(ST, TYPE, M, SIGNED) \
    { ST, #M, offsetof(TYPE, M), sizeof(((TYPE *)0)->M), 1u, SIGNED },
#define SUT_A(ST, TYPE, M, SIGNED) \
    { ST, #M, offsetof(TYPE, M), sizeof(((TYPE *)0)->M[0]), sizeof(((TYPE *)0)->M) / sizeof(((TYPE *)0)->M[0]), SIGNED },
static const struct sut_field g_fields[] = {
#include "sut_fields.gen.h"
    { NULL, NULL, 0u, 0u, 0u, 0 }
};

static void *base_of(const char *st)
{
    if (strcmp(st, "cell") == 0) return &I->cell;
    if (strcmp(st, "radio") == 0) return &I->radio;
    if (strcmp(st, "policy") == 0) return &I->policy;
    return NULL;
}
static const struct sut_field *field_of(const char *st, const char *name)
{
    for (const struct sut_field *f = g_fields; f->st; f++)
        if (strcmp(f->st, st) == 0 && strcmp(f->name, name) == 0) return f;
    return NULL;
}

/* ---- observations ------------------------------------------------------------ */

static void on_emit(void *user, uint16_t msg_id, const uint8_t *body, uint32_t len)
{
    struct sut_inst *u = user;
    if (len > SUT_MSG_BYTES || (u->msg_head + 1u) % SUT_MSG_CAP == u->msg_tail) { u->msg_lost++; return; }
    struct sut_msg *m = &u->msgs[u->msg_head];
    m->msg_id = msg_id; m->len = len; memcpy(m->body, body, len);
    u->msg_head = (u->msg_head + 1u) % SUT_MSG_CAP;
}
static void on_ul_sdu(void *user, uint32_t ue_id, uint8_t drb_id, uint8_t lcid, const uint8_t *sdu, uint32_t len)
{
    struct sut_inst *u = user;
    if (len > sizeof(u->sdus[0].data) || (u->sdu_head + 1u) % SUT_SDU_CAP == u->sdu_tail) return;
    struct sut_sdu *s = &u->sdus[u->sdu_head];
    s->ue_id = ue_id; s->drb_id = drb_id; s->lcid = lcid; s->len = len; memcpy(s->data, sdu, len);
    u->sdu_head = (u->sdu_head + 1u) % SUT_SDU_CAP;
}
static void report_push(struct sut_inst *u, struct sut_report r)
{
    if ((u->report_head + 1u) % SUT_REPORT_CAP == u->report_tail) return;
    u->reports[u->report_head] = r; u->report_head = (u->report_head + 1u) % SUT_REPORT_CAP;
}
/* The RLC entities are the tester's (sut_bind_rlc): the scheduler reaches
 * them only through this table, and the library links no RLC. */
struct sut_rlc_cfg { uint32_t mode, sn_bits, t_reassembly_ms, t_poll_retransmit_ms, t_status_prohibit_ms, max_retx_threshold; };
SUT_API int sut_bind_rlc(const struct plan_rlc_api *api)
{
    use_ctx();
    if (!api) return -1;
    I->rlc_api = *api;
    return 0;
}
/* The MAC (PDUs, CEs, RAR, Msg4, the RNTI pool) is the tester's too. */
SUT_API int sut_bind_mac(const struct plan_mac_api *api)
{
    use_ctx();
    if (!api) return -1;
    I->mac_api = *api;
    return 0;
}

/* The RRC (Paging messages) is the tester's too, and optional: unbound
 * (NULL), the scheduler pages no one, as the O-DU does before its control
 * plane registers a Paging encoder. */
SUT_API int sut_bind_rrc(const struct plan_rrc_api *api)
{
    use_ctx();
    I->rrc_bound = api != NULL;
    if (api) I->rrc_api = *api;
    return 0;
}

/* The cell's paging configuration as SIB1 broadcasts it (plan_cfg.paging),
 * staged for the next sut_start; default_cycle_rf 0 = no paging. first_mo
 * holds n_first_mo values. */
SUT_API int sut_paging_config(uint16_t default_cycle_rf, uint8_t n_divisor, uint8_t pf_offset, uint8_t ns,
                              uint8_t mo_per_ssb, uint8_t search_space_id, uint16_t ss_period_slots,
                              uint16_t ss_offset_slots, uint8_t n_first_mo, const uint16_t *first_mo)
{
    use_ctx();
    if (n_first_mo > 4u || (n_first_mo && !first_mo)) return -1;
    memset(&I->paging, 0, sizeof(I->paging));
    I->paging.default_cycle_rf = default_cycle_rf; I->paging.n_divisor = n_divisor; I->paging.pf_offset = pf_offset;
    I->paging.ns = ns; I->paging.mo_per_ssb = mo_per_ssb; I->paging.search_space_id = search_space_id;
    I->paging.ss_period_slots = ss_period_slots; I->paging.ss_offset_slots = ss_offset_slots;
    I->paging.n_first_mo = n_first_mo;
    for (unsigned i = 0; i < n_first_mo; i++) I->paging.first_mo[i] = first_mo[i];
    return 0;
}

/* SIB1's searchSpaceOtherSystemInformation (plan_cfg.other_si), before
 * the start. */
SUT_API int sut_other_si_config(uint8_t search_space_id, uint16_t ss_period_slots, uint16_t ss_offset_slots)
{
    use_ctx();
    I->other_si = (struct plan_other_si_cfg){ .set = 1u, .search_space_id = search_space_id,
                                             .ss_period_slots = ss_period_slots, .ss_offset_slots = ss_offset_slots };
    return 0;
}

/* F1AP PAGING for one UE (plan_paging_add): the UE Identity Index value,
 * the UE's paging cycle (0 none), the paging identity (6 octets, most
 * significant first) and its type, accessType non3GPP. */
/* The BCCH modification period (plan_cfg.paging.mod_period_rf), after
 * sut_paging_config, for the next start. */
SUT_API void sut_paging_mod_period(uint16_t mod_period_rf) { use_ctx(); I->paging.mod_period_rf = mod_period_rf; }

SUT_API int sut_paging_short_message(uint8_t bits, uint64_t *end_abs)
{
    return I->plan ? plan_paging_short_message(I->plan, bits, end_abs) : -1;
}

SUT_API int sut_paging_add(uint16_t ue_id, uint16_t drx_rf, uint8_t id_type, const uint8_t *id, uint8_t non3gpp)
{
    if (!I->plan || !id) return -1;
    struct plan_paging_record r;
    memset(&r, 0, sizeof(r));
    r.id_type = id_type; r.access_non3gpp = non3gpp;
    memcpy(r.id, id, sizeof(r.id));
    return plan_paging_add(I->plan, ue_id, drx_rf, &r);
}

/* RIC / E3 / dApp control and the per-UE measurements (plan.h). */
SUT_API int sut_lch_priority_set(uint32_t ue_id, uint8_t lcid, uint8_t priority, uint32_t validity_ms)
{
    return I->plan ? plan_lch_priority_set(I->plan, ue_id, lcid, priority, validity_ms) : -1;
}
/* The UE's measurement gaps (plan_ue_meas_gap): GapConfig's gapOffset and
 * the ENUMERATED positions of mgl, mgrp, mgta, from slot from_abs. */
SUT_API int sut_ue_meas_gap(uint32_t ue_id, int enable, uint8_t gap_offset, uint8_t mgl, uint8_t mgrp, uint8_t mgta,
                            uint64_t from_abs)
{
    return I->plan ? plan_ue_meas_gap(I->plan, ue_id, enable, gap_offset, mgl, mgrp, mgta, from_abs) : -1;
}
/* A contention-free preamble for the UE, with or without a PDCCH order
 * (plan_ue_cfra); preamble 0xff releases it. */
SUT_API int sut_ue_cfra(uint32_t ue_id, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask, int order)
{
    return I->plan ? plan_ue_cfra(I->plan, ue_id, preamble, ssb_index, prach_mask, order) : -1;
}
/* A Differential Koffset MAC CE for the UE (plan_ue_koffset), and the Timing
 * Advance the UE last reported (plan_ue_ta_report; negative: none). */
SUT_API int sut_ue_koffset(uint32_t ue_id, uint8_t differential)
{
    return I->plan ? plan_ue_koffset(I->plan, ue_id, differential) : -1;
}
SUT_API int sut_ue_ta_report(uint16_t rnti) { return I->plan ? plan_ue_ta_report(I->plan, rnti) : -1; }
/* A configured uplink grant of type 1 for the UE (plan_ue_cg); a period of
 * 0 releases it. */
SUT_API int sut_ue_cg(uint32_t ue_id, uint16_t period_slots, uint16_t offset_slots, uint16_t rb_start,
                      uint16_t rb_size, uint8_t mcs, uint8_t n_harq, uint8_t harq_offset, uint64_t from_abs)
{
    const struct plan_ue_cg cg = { .period_slots = period_slots, .offset_slots = offset_slots,
                                   .rb_start = rb_start, .rb_size = rb_size, .mcs = mcs,
                                   .n_harq = n_harq, .harq_offset = harq_offset };
    return I->plan ? plan_ue_cg(I->plan, ue_id, &cg, from_abs) : -1;
}
/* A configured uplink grant of type 2 for the UE: its activation (or, with
 * activate 0, its release) PDCCH on the CS-RNTI (plan_ue_cg2). */
SUT_API int sut_ue_cg2(uint32_t ue_id, uint16_t cs_rnti, uint16_t period_slots, uint16_t offset_slots,
                       uint16_t rb_start, uint16_t rb_size, uint8_t mcs, uint8_t n_harq, int activate)
{
    const struct plan_ue_cg cg = { .period_slots = period_slots, .offset_slots = offset_slots,
                                   .rb_start = rb_start, .rb_size = rb_size, .mcs = mcs,
                                   .n_harq = n_harq, .harq_offset = 0u };
    return I->plan ? plan_ue_cg2(I->plan, ue_id, cs_rnti, &cg, activate) : -1;
}
/* A semi-persistent downlink assignment for the UE: its activation (or,
 * with activate 0, its release) PDCCH on the CS-RNTI (plan_ue_sps). */
SUT_API int sut_ue_sps(uint32_t ue_id, uint16_t cs_rnti, uint16_t period_slots, uint16_t offset_slots,
                       uint16_t rb_start, uint16_t rb_size, uint8_t mcs, uint8_t n_harq, uint8_t k1_index,
                       int activate)
{
    const struct plan_ue_sps sps = { .period_slots = period_slots, .offset_slots = offset_slots,
                                     .rb_start = rb_start, .rb_size = rb_size, .mcs = mcs,
                                     .n_harq = n_harq, .k1_index = k1_index };
    return I->plan ? plan_ue_sps(I->plan, ue_id, cs_rnti, &sps, activate) : -1;
}
/* The UE's own measurement resources from a given slot (plan_ue_res). */
SUT_API int sut_ue_res(uint32_t ue_id, uint16_t csi_report_period, uint16_t csi_report_offset,
                       uint16_t csi_rs_period, uint16_t csi_rs_offset, uint16_t srs_period,
                       uint16_t srs_offset, uint64_t from_abs)
{
    const struct plan_ue_res res = { .csi_report_period_slots = csi_report_period,
                                     .csi_report_offset_slots = csi_report_offset,
                                     .csi_rs_period_slots = csi_rs_period,
                                     .csi_rs_offset_slots = csi_rs_offset,
                                     .srs_period_slots = srs_period,
                                     .srs_offset_slots = srs_offset };
    return I->plan ? plan_ue_res(I->plan, ue_id, &res, from_abs) : -1;
}
/* The UE's TDD-UL-DL-ConfigDedicated (plan_ue_tdd): `n` slot
 * configurations, each an index into the pattern's period and its
 * downlink first and uplink last symbols, passed as three flat arrays. */
SUT_API int sut_ue_tdd(uint32_t ue_id, const uint16_t *slot_index, const uint8_t *dl_symbols,
                       const uint8_t *ul_symbols, uint8_t n)
{
    struct plan_tdd_slot slots[GNB_MAX_SLOTS_PER_FRAME];
    if (n > GNB_MAX_SLOTS_PER_FRAME) return -1;
    if (n && (!slot_index || !dl_symbols || !ul_symbols)) return -1;
    for (unsigned i = 0; i < n; i++) {
        slots[i].slot_index = slot_index[i];
        slots[i].dl_symbols = dl_symbols[i];
        slots[i].ul_symbols = ul_symbols[i];
    }
    return I->plan ? plan_ue_tdd(I->plan, ue_id, slots, n) : -1;
}
/* Move the UE to another uplink bandwidth part (plan_ue_ul_bwp), and the
 * part it holds now with the slot it has held it from. */
SUT_API int sut_ue_ul_bwp(uint32_t ue_id, uint8_t index)
{
    return I->plan ? plan_ue_ul_bwp(I->plan, ue_id, index) : -1;
}
SUT_API int sut_ue_ul_bwp_now(uint16_t rnti, uint64_t *from_abs)
{
    use_ctx();
    return I->plan ? plan_ue_ul_bwp_now(I->plan, rnti, from_abs) : -ENODATA;
}
/* The contention-free resource of a beam failure recovery (plan_ue_bfr). */
SUT_API int sut_ue_bfr(uint32_t ue_id, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask)
{
    return I->plan ? plan_ue_bfr(I->plan, ue_id, preamble, ssb_index, prach_mask) : -1;
}
/* An L1-RSRP report per SS/PBCH beam for the UE (plan_on_beam_report). */
SUT_API int sut_beam_report(uint16_t rnti, const int16_t *rsrp_dbm, uint8_t n)
{
    return I->plan ? plan_on_beam_report(I->plan, rnti, rsrp_dbm, n) : -1;
}
SUT_API int sut_prb_ceiling_set(uint16_t max_prb, uint32_t validity_ms)
{
    return I->plan ? plan_prb_ceiling_set(I->plan, max_prb, validity_ms) : -1;
}
SUT_API int sut_ue_kpi(uint32_t ue_id, struct plan_ue_kpi *out)
{
    return I->plan ? plan_ue_kpi(I->plan, ue_id, out) : -1;
}

static void on_rlc_failure(void *user, uint32_t ue_id, uint8_t lcid)
{
    struct sut_inst *u = user; u->rlc_failures++;
    report_push(u, (struct sut_report){ .kind = 1u, .ue_id = ue_id, .lcid = lcid });
}
static void on_ue_lost(void *user, uint32_t ue_id, uint16_t rnti, uint8_t cause)
{
    struct sut_inst *u = user;
    report_push(u, (struct sut_report){ .kind = 2u, .ue_id = ue_id, .rnti = rnti, .cause = cause });
}
static void on_ul_grant(void *user, uint32_t ue_id, uint32_t bytes, uint8_t mcs, uint8_t n_prb)
{ struct sut_inst *u = user; (void)ue_id; (void)mcs; (void)n_prb; u->grant_count++; u->grant_bytes += bytes; }

/* ---- lifecycle ------------------------------------------------------------------ */

/* The reference configuration; every call starts a new scenario. */
SUT_API int sut_reset(void)
{
    use_ctx();
    (void)plan_slice_policy_set(NULL, 0u);
    if (!I->msgs) I->msgs = calloc(SUT_MSG_CAP, sizeof(*I->msgs));
    if (!I->sdus) I->sdus = calloc(SUT_SDU_CAP, sizeof(*I->sdus));
    if (!I->msgs || !I->sdus) return -1;
    I->msg_head = I->msg_tail = I->sdu_head = I->sdu_tail = 0u; I->msg_lost = 0u;
    I->grant_count = I->grant_bytes = I->rlc_failures = 0u;
    I->report_head = I->report_tail = 0u;
    memset(&I->paging, 0, sizeof(I->paging)); I->rrc_bound = 0;
    if (I->plan) plan_fini(I->plan);
    free(I->plan); I->plan = NULL;
    if (!g_up) { gnb_log_configure("error"); g_up = 1; }   /* no O-DU process: the scheduler alone */
    {   /* The reference capacities, every scenario (a case may raise the HARQ
         * process count with sut_harq_processes_set). */
        const gnb_up_config_t up = test_loopback_up_config();
        gnb_capacity_harq_processes_unset();
        gnb_capacity_max_ues_unset();
        if (plan_capacity_set(up.max_ues, up.harq_processes) != 0) return -2;
    }
    if (test_reference_cell(&I->cell) != 0) return -3;
    I->radio = test_reference_radio_config();
    plan_srb_lcp(1u, 0xffffffffu, 1000u);
    I->policy = (struct gnb_sched_policy){
        .srb_max_mcs = 9u, .poll_frames = 4u, .max_ues_per_slot_dl = 4u, .max_ues_per_slot_ul = 4u, .max_active_ues = GNB_MAX_UES,
        .dl_max_layers = 1u, .ul_max_layers = 1u, .peer_min_k1_slots = 3u, .target_bler_pct = 10u,
        .ul_min_grant_bytes = 8u, .ul_first_grant_bytes = 100u, .msg3_rb_start = 0u, .msg3_rb_size = 8u,
        .msg3_mcs = 1u, .harq_max_retx = 3u, .msg3_max_retx = 3u, .msg3_rar_tpc = 3u, .msg3_retx_tpc = 1u,
        .olla_step_down_q4 = 8u, .harq_feedback_slot_tolerance = 1u, .msg3_abandon_margin_ms = 32u,
        .ue_idle_reap_frames = 800u, .srs_rank_threshold_db = 10u,
        .snr_cqi_floor_db = -6, .snr_cqi_slope_num = 10u, .snr_cqi_slope_den = 19u, .ul_snr_mcs_backoff = 2u,
        .ul_crc_promote_min_ok = 9u, .ul_crc_promote_max_fail_pct = 10u, .ul_crc_promote_mcs = 4u,
        
        .cell_pf_ewma_alpha_q16 = 66u, .cell_pf_beta_q8 = 256u, .cell_pf_rate_probe_prb_divisor = 4u,
        .sched_candidates_per_slot = 16u, .mu_chan_corr_max_q8 = 179u,
        .qos_priority_weight_step = 1u, .qos_pdb_urgency_divisor = 4u, .qos_gbr_deficit_multiplier = 2u,
        .ta_command_min_interval_frames = 20u, .ta_keepalive_margin_frames = 10u, .ul_initial_mcs = 0u,
        .qos_urgency_base = 16u, .dl_retx_priority_bonus = 1ull << 40, .ul_sr_priority_bonus = 1ull << 40,
        .ul_retx_priority_bonus = 1ull << 48,
        .sched_policy = GNB_SCHED_POLICY_QOS, .max_pucchs_per_slot = 128u,   /* the plan's PUCCH table at 64 UEs */
    };
    /* Identities, system information and entities of the previous scenario. */
    if (plan_process_reset() != 0) return -4;
    return 0;
}

/* Members of the three structures by name; idx for array members. */
SUT_API int sut_set(const char *st, const char *name, unsigned idx, int64_t value)
{
    use_ctx();
    const struct sut_field *f = field_of(st, name);
    uint8_t *b = base_of(st);
    if (!f || !b || idx >= f->count) return -1;
    uint8_t *p = b + f->off + idx * f->elem;
    switch (f->elem) {
    case 1: { uint8_t v = (uint8_t)value; memcpy(p, &v, 1); break; }
    case 2: { uint16_t v = (uint16_t)value; memcpy(p, &v, 2); break; }
    case 4: { uint32_t v = (uint32_t)value; memcpy(p, &v, 4); break; }
    case 8: { uint64_t v = (uint64_t)value; memcpy(p, &v, 8); break; }
    default: return -2;
    }
    return 0;
}
SUT_API int sut_get(const char *st, const char *name, unsigned idx, int64_t *value)
{
    use_ctx();
    const struct sut_field *f = field_of(st, name);
    const uint8_t *b = base_of(st);
    if (!f || !b || !value || idx >= f->count) return -1;
    const uint8_t *p = b + f->off + idx * f->elem;
    switch (f->elem) {
    case 1: { uint8_t v; memcpy(&v, p, 1); *value = f->is_signed ? (int64_t)(int8_t)v : (int64_t)v; break; }
    case 2: { uint16_t v; memcpy(&v, p, 2); *value = f->is_signed ? (int64_t)(int16_t)v : (int64_t)v; break; }
    case 4: { uint32_t v; memcpy(&v, p, 4); *value = f->is_signed ? (int64_t)(int32_t)v : (int64_t)v; break; }
    case 8: { uint64_t v; memcpy(&v, p, 8); *value = (int64_t)v; break; }
    default: return -2;
    }
    return 0;
}
/* What the scheduler has installed (plan_config_get), by member name: the
 * value in force, not the one staged here. */
SUT_API int sut_active_get(const char *st, const char *name, unsigned idx, int64_t *value)
{
    use_ctx();
    static _Thread_local struct gnb_cell_params c; static _Thread_local struct gnb_radio_cfg r;
    static _Thread_local struct gnb_sched_policy pol;
    const struct sut_field *f = field_of(st, name);
    const uint8_t *b = NULL;
    if (strcmp(st, "cell") == 0) { if (plan_config_get(&c, NULL, NULL) == 0) b = (const uint8_t *)&c; }
    else if (strcmp(st, "radio") == 0) { if (plan_config_get(NULL, &r, NULL) == 0) b = (const uint8_t *)&r; }
    else if (strcmp(st, "policy") == 0) { if (plan_config_get(NULL, NULL, &pol) == 0) b = (const uint8_t *)&pol; }
    if (!f || !b || !value || idx >= f->count) return -1;
    const uint8_t *p = b + f->off + idx * f->elem;
    switch (f->elem) {
    case 1: { uint8_t v; memcpy(&v, p, 1); *value = f->is_signed ? (int64_t)(int8_t)v : (int64_t)v; break; }
    case 2: { uint16_t v; memcpy(&v, p, 2); *value = f->is_signed ? (int64_t)(int16_t)v : (int64_t)v; break; }
    case 4: { uint32_t v; memcpy(&v, p, 4); *value = f->is_signed ? (int64_t)(int32_t)v : (int64_t)v; break; }
    case 8: { uint64_t v; memcpy(&v, p, 8); *value = (int64_t)v; break; }
    default: return -2;
    }
    return 0;
}

/* The staged structures pushed to the scheduler while it runs (or not):
 * plan_configure with only that structure. Returns its result. */
SUT_API int sut_policy_apply(void) { use_ctx(); return plan_configure(NULL, NULL, &I->policy); }
SUT_API int sut_radio_apply(void)  { use_ctx(); return plan_configure(NULL, &I->radio, NULL); }
SUT_API int sut_cell_apply(void)   { use_ctx(); return plan_configure(&I->cell, NULL, NULL); }
/* All three at once, as one configuration (atomic: all or nothing). */
SUT_API int sut_config_apply(void) { use_ctx(); return plan_configure(&I->cell, &I->radio, &I->policy); }
/* The scheduler stops (plan_fini); a new one is started with sut_start. */
SUT_API void sut_stop(void) { if (I->plan) plan_fini(I->plan); free(I->plan); I->plan = NULL; }

/* The n-th member name of a structure ("" past the end): the harness
 * lists what it can configure. */
SUT_API const char *sut_field_name(const char *st, unsigned n, unsigned *count)
{
    for (const struct sut_field *f = g_fields; f->st; f++) {
        if (strcmp(f->st, st) != 0) continue;
        if (n-- == 0u) { if (count) *count = (unsigned)f->count; return f->name; }
    }
    return "";
}

/* The library's log filter ("error", "warn,sched=debug", ...), text on
 * stderr: for reading a scenario, not for asserting on. */
SUT_API void sut_log(const char *spec) { gnb_log_set_format("text"); gnb_log_configure(spec); }

/* SIB1 / other SI as the RRC store would hold them (si_type 1 = SIB1). */
SUT_API int sut_si_set(uint8_t si_type, const uint8_t *payload, uint32_t len) { use_ctx(); return plan_si_set(si_type, payload, len, NULL, -1); }
/* The SI message's schedule as SIB1 announces it (si-Periodicity in radio
 * frames, si-WindowPosition, si-WindowLength in slots; TS 38.331 5.2.2.3.2)
 * and whether it is broadcast at all. */
SUT_API int sut_si_schedule(uint8_t si_type, uint16_t periodicity_rf, uint16_t window_position, uint16_t window_length_slots)
{
    use_ctx();
    const struct gnb_si_schedule s = { .periodicity_rf = periodicity_rf, .window_position = window_position,
                                       .window_length_slots = window_length_slots,
                                       .slots_per_frame = gnb_cell_slots_per_frame(&I->cell) };
    return plan_si_set(si_type, NULL, 0u, &s, -1);
}
SUT_API int sut_si_enable(uint8_t si_type, int enable) { use_ctx(); return plan_si_set(si_type, NULL, 0u, NULL, enable); }

/* Validates the configuration as the O-DU does and creates the scheduler.
 * Negative: the verdict of plan_configure / plan_init (a PLAN_CFG_* code,
 * or a negative errno value). */
SUT_API int sut_start(uint16_t slot_advance, int phy_srs, int phy_csi_rs, int phy_pucch, int ul_dci_in_dl_tti,
                      int phy_uci_on_pusch, int phy_dfts_ofdm, int phy_pusch_ptrs_ports, int phy_mu_mimo, int phy_prs)
{
    use_ctx();
    const int rc = plan_configure(&I->cell, &I->radio, &I->policy);
    if (rc != PLAN_CFG_OK) return rc;
    uint8_t tbl[64][3];
    for (unsigned i = 0; i < 64u; i++) { tbl[i][0] = (uint8_t)(0x01u | (i << 1)); tbl[i][1] = 0x06; tbl[i][2] = 0x06; }
    { const int m = plan_mib_table(&tbl[0][0]); if (m != 0) return m; }
    if (I->plan) plan_fini(I->plan);
    free(I->plan);
    I->plan = calloc(1, plan_size());
    if (!I->plan) return -ENOMEM;
    const struct plan_cfg cfg = { .cell = NULL, .radio = NULL, .slot_advance = slot_advance,   /* the installed ones */
                                  .phy_srs = (uint8_t)!!phy_srs, .phy_csi_rs = (uint8_t)!!phy_csi_rs,
                                  .phy_pucch = (uint8_t)!!phy_pucch, .ul_dci_in_dl_tti = (uint8_t)!!ul_dci_in_dl_tti,
                                  .phy_uci_on_pusch = (uint8_t)!!phy_uci_on_pusch,
                                  .phy_dfts_ofdm = (uint8_t)!!phy_dfts_ofdm,
                                  .phy_pusch_ptrs_ports = (uint8_t)phy_pusch_ptrs_ports,
                                  .phy_mu_mimo = (uint8_t)!!phy_mu_mimo, .phy_prs = (uint8_t)!!phy_prs, .paging = I->paging,
                                  .other_si = I->other_si, .ctx = gnb_ctx_current() };
    const struct plan_ops ops = { .user = I, .rlc = &I->rlc_api, .mac = &I->mac_api,
                                  .rrc = I->rrc_bound ? &I->rrc_api : NULL, .emit = on_emit, .deliver_ul_sdu = on_ul_sdu,
                                  .rlc_failure = on_rlc_failure, .ul_grant = on_ul_grant,
                                  .ue_lost = on_ue_lost };
    const int irc = plan_init(I->plan, &cfg, &ops);
    return irc;
}

/* The HARQ-ACK timing set the installed pattern needs (plan_harq_ack_timing_set). */
SUT_API int sut_harq_ack_timing_set(uint8_t *k1_out, unsigned cap)
{
    use_ctx();
    if (plan_configure(&I->cell, &I->radio, &I->policy) != PLAN_CFG_OK) return -1;
    return plan_harq_ack_timing_set(k1_out, cap);
}

/* The findings of plan_config_check for the scenario's configuration,
 * installed first (a plan that runs refuses the install: stop it). */
SUT_API unsigned sut_config_check(uint16_t slot_advance)
{
    use_ctx();
    if (plan_configure(&I->cell, &I->radio, &I->policy) != PLAN_CFG_OK) return ~0u;
    return plan_config_check((uint8_t)slot_advance);
}

/* ---- L1 -> scheduler -------------------------------------------------------------- */
SUT_API void sut_slot(uint16_t sfn, uint16_t slot) { if (I->plan) plan_on_slot(I->plan, sfn, slot); }
/* The clock as the scheduler reads it back: the live slot as an absolute
 * index and as SFN / slot (0 when none yet). */
SUT_API uint64_t sut_live(void) { uint64_t a = 0; if (I->plan) (void)plan_live(I->plan, &a, NULL, NULL); return a; }
SUT_API int sut_live_sfn_slot(uint16_t *sfn, uint16_t *slot) { return I->plan ? plan_live(I->plan, NULL, sfn, slot) : -1; }
/* The MIB table installed while the scheduler runs (plan_mib_table): the
 * SS/PBCH blocks of the slots planned from then on carry it. */
SUT_API int sut_set_mib_table(const uint8_t *tbl) { return I->plan ? plan_mib_table(tbl) : -1; }
SUT_API int sut_rach(uint8_t preamble, uint16_t ta, uint16_t sfn, uint16_t slot, uint8_t symbol, uint8_t fdm)
{ return I->plan ? plan_on_rach(I->plan, preamble, ta, sfn, slot, symbol, fdm) : -ENODATA; }
SUT_API int sut_crc(uint16_t rnti, uint8_t harq_id, int ok, uint16_t sfn, uint16_t slot)
{ const struct plan_pusch_ind i = { .rnti = rnti, .sfn = sfn, .slot = slot, .parts = PLAN_PUSCH_CRC, .harq_id = harq_id, .crc_ok = (uint8_t)!!ok };
  return I->plan ? plan_on_pusch(I->plan, &i) : -ENODATA; }
/* HARQ-ACK for a downlink process by its id: a PHY that reports per process. */
SUT_API int sut_harq_result(uint32_t ue_id, uint8_t pid, int ack)
{ const struct plan_uci u = { .ue_id = ue_id, .parts = PLAN_UCI_HARQ_PID, .harq_pid = pid, .pid_ack = (uint8_t)!!ack };
  return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA; }
SUT_API int sut_uci_harq(uint16_t rnti, uint16_t sfn, uint16_t slot, uint8_t bit_index, int ack)
{ const struct plan_uci u = { .rnti = rnti, .sfn = sfn, .slot = slot, .parts = PLAN_UCI_HARQ, .harq_first = bit_index, .n_harq = 1u, .ack = { (uint8_t)!!ack } };
  return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA; }
SUT_API int sut_uci_sr(uint16_t rnti, uint16_t sfn, uint16_t slot)
{ const struct plan_uci u = { .rnti = rnti, .sfn = sfn, .slot = slot, .parts = PLAN_UCI_SR }; return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA; }
SUT_API int sut_uci_cqi(uint16_t rnti, uint8_t cqi, uint8_t tb)
{ const struct plan_uci u = { .rnti = rnti, .parts = PLAN_UCI_CQI, .cqi = cqi, .cqi_tb = tb }; return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA; }
/* A CSI report carrying one CQI per sub-band (TS 38.214 5.2.1.4): the
 * wideband CQI and the two-bit differential of each sub-band. */
SUT_API int sut_uci_cqi_subband(uint16_t rnti, uint8_t cqi, const uint8_t *diffs, uint8_t n)
{
    struct plan_uci u = { .rnti = rnti, .parts = PLAN_UCI_CQI | PLAN_UCI_CQI_SB, .cqi = cqi };
    if (n > GNB_MAX_SUBBANDS || (n && !diffs)) return -EINVAL;
    for (unsigned i = 0; i < n; i++) u.sb_diff[i] = diffs[i];
    u.n_sb = n;
    return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA;
}
/* The sub-band CQI indices the scheduler holds for the UE (TS 38.214
 * 5.2.1.4), so a report and what it became are both observable. */
SUT_API int sut_ue_subband_cqi(uint16_t rnti, uint8_t *out, uint8_t max)
{
    use_ctx();
    return I->plan ? plan_ue_subband_cqi(I->plan, rnti, out, max) : -ENODATA;
}
SUT_API int sut_uci_ri(uint16_t rnti, uint8_t ri)
{ const struct plan_uci u = { .rnti = rnti, .parts = PLAN_UCI_RI, .ri = ri }; return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA; }
SUT_API int sut_ul_snr(uint16_t rnti, int16_t snr_q8)
{ const struct plan_pusch_ind i = { .rnti = rnti, .parts = PLAN_PUSCH_SNR, .snr_q8 = snr_q8 }; return I->plan ? plan_on_pusch(I->plan, &i) : -ENODATA; }
SUT_API int sut_pucch_snr(uint16_t rnti, int16_t snr_q8)
{ const struct plan_uci u = { .rnti = rnti, .parts = PLAN_UCI_SNR, .snr_q8 = snr_q8 }; return I->plan ? plan_on_uci(I->plan, &u) : -ENODATA; }
SUT_API int sut_ta(uint16_t rnti, uint8_t ta_cmd)
{ const struct plan_pusch_ind i = { .rnti = rnti, .parts = PLAN_PUSCH_TA, .ta = ta_cmd }; return I->plan ? plan_on_pusch(I->plan, &i) : -ENODATA; }
SUT_API int sut_srs(uint16_t rnti, uint8_t tpmi, uint8_t rank) { return I->plan ? plan_on_srs_report(I->plan, rnti, tpmi, rank) : -ENODATA; }
/* The SRS channel matrix as the PHY reports it (SCF 3.4.10.1): parsed by
 * the scheduler's own estimator, then reported. Returns the rank. */
SUT_API int sut_srs_iq(uint16_t rnti, const uint8_t *report, uint32_t len)
{
    uint8_t tpmi = 0, rank = 0;
    struct srs_meas m;
    memset(&m, 0, sizeof(m));
    if (!I->plan || gnb_srs_parse_iq_report(report, len, &m) != 0) return -1;
    tpmi = m.tpmi; rank = (uint8_t)(m.rank_measured ? m.rank : 0u);
    gnb_srs_chan_publish(rnti, &m);
    plan_on_srs_report(I->plan, rnti, tpmi, rank);
    return (int)rank;
}
/* RX_Data: the MAC PDU of a PUSCH, as the UE built it. */
SUT_API int sut_ul_tb(uint32_t ue_id, uint8_t drb_id, const uint8_t *tb, uint32_t len)
{ return I->plan ? plan_on_ul_tb(I->plan, ue_id, drb_id, tb, len) : -ENODATA; }
SUT_API int sut_ul_rx(uint16_t rnti, uint32_t bytes)
{ const struct plan_pusch_ind i = { .rnti = rnti, .parts = PLAN_PUSCH_RX, .rx_bytes = bytes }; return I->plan ? plan_on_pusch(I->plan, &i) : -ENODATA; }

/* ---- random access and the DU's F1 termination -> scheduler -------------------------- */
SUT_API int sut_msg3(uint16_t tc_rnti, const uint8_t *crid6) { return I->plan ? plan_on_msg3(I->plan, tc_rnti, crid6) : -ENODATA; }
SUT_API int sut_msg4_rrc(uint16_t rnti, const uint8_t *rrc, uint32_t len) { return I->plan ? plan_on_msg4_rrc(I->plan, rnti, rrc, len) : -1; }
SUT_API int sut_ue_establish(uint32_t ue_id, uint16_t rnti) { return I->plan ? plan_on_ue_establish(I->plan, ue_id, rnti, 0u) : -1; }
SUT_API int sut_ue_release(uint32_t ue_id) { return I->plan ? plan_on_ue_release(I->plan, ue_id) : -ENODATA; }
SUT_API void sut_ue_pdsch_processing(uint16_t rnti, uint8_t slots) { if (I->plan) (void)plan_on_ue_establish(I->plan, PLAN_UE_ID_UNCHANGED, rnti, slots); }
/* A logical channel and its RLC entity (mode 0 TM, 1 UM, 2 AM; the
 * timers and SN size of the RLC-BearerConfig the DU applies). */
SUT_API int sut_rlc(uint32_t ue_id, uint8_t lcid, uint8_t mode, uint8_t sn_bits, uint32_t t_reassembly_ms,
                    uint32_t t_poll_retx_ms, uint32_t t_status_prohibit_ms, uint32_t max_retx)
{
    /* The configuration as the tester's RLC reads it (struct sut_rlc_cfg):
     * the scheduler forwards it unread. */
    const struct sut_rlc_cfg cfg = { .mode = mode, .sn_bits = sn_bits, .t_reassembly_ms = t_reassembly_ms,
                                     .t_poll_retransmit_ms = t_poll_retx_ms, .t_status_prohibit_ms = t_status_prohibit_ms,
                                     .max_retx_threshold = max_retx };
    return I->plan ? plan_rlc(I->plan, ue_id, lcid, PLAN_RLC_ESTABLISH, &cfg, sizeof(cfg)) : -1;
}
/* The oldest report not yet read: 1 = RLC failure (ue_id, lcid), 2 = UE
 * lost (ue_id, rnti, cause); 0 = none left. */
SUT_API int sut_pop_report(uint32_t *ue_id, uint16_t *rnti, uint8_t *lcid, uint8_t *cause)
{
    use_ctx();
    if (I->report_tail == I->report_head) return 0;
    const struct sut_report r = I->reports[I->report_tail];
    I->report_tail = (I->report_tail + 1u) % SUT_REPORT_CAP;
    if (ue_id) *ue_id = r.ue_id;
    if (rnti) *rnti = r.rnti;
    if (lcid) *lcid = r.lcid;
    if (cause) *cause = r.cause;
    return r.kind;
}
SUT_API int sut_rlc_srb1(uint32_t ue_id) { return I->plan ? plan_rlc(I->plan, ue_id, 1u, PLAN_RLC_ESTABLISH, NULL, 0u) : -1; }
SUT_API int sut_rlc_reestablish(uint32_t ue_id, uint8_t lcid) { return I->plan ? plan_rlc(I->plan, ue_id, lcid, PLAN_RLC_REESTABLISH, NULL, 0u) : -1; }
SUT_API int sut_rlc_release(uint32_t ue_id, uint8_t lcid) { return I->plan ? plan_rlc(I->plan, ue_id, lcid, PLAN_RLC_RELEASE, NULL, 0u) : -1; }
/* A logical channel leaves the UE (F1AP DRB to Be Released). */
SUT_API int sut_lch_release(uint32_t ue_id, uint8_t lcid) { return I->plan ? plan_on_lch_release(I->plan, ue_id, lcid) : -1; }
/* The calling thread becomes the plan's (plan_bind_thread). */
SUT_API int sut_bind_thread(void) { return I->plan ? plan_bind_thread(I->plan) : -1; }
/* An RLC PDU already formed for an SRB (the CU's, or an RLC control PDU),
 * multiplexed as it is under lcid. */
SUT_API int sut_dl_rlc_pdu(uint16_t rnti, uint8_t lcid, const uint8_t *pdu, uint32_t len)
{ return I->plan ? plan_on_dl_rlc_pdu(I->plan, rnti, lcid, pdu, len) : -1; }
SUT_API int sut_lch(uint32_t ue_id, uint16_t rnti, uint8_t lcid, uint8_t lcg, uint8_t priority, uint32_t pbr_kbps,
                    uint16_t bsd_ms, uint8_t fiveqi, uint32_t qfi, uint8_t dynamic, uint16_t pdb_half_ms,
                    uint8_t gbr, uint64_t gfbr_dl_bps, uint8_t sst, uint8_t sd_present, uint32_t sd)
{
    const struct plan_qos qos = { .fiveqi = fiveqi, .qfi = qfi, .dynamic = dynamic, .pdb_half_ms = pdb_half_ms,
                                  .gbr = gbr, .gfbr_dl_bps = gfbr_dl_bps };
    return I->plan ? plan_on_lch(I->plan, ue_id, rnti, lcid, lcg, priority, pbr_kbps, bsd_ms,
                                fiveqi ? &qos : NULL, sst, sd_present, sd) : -1;
}

/* The RRM slice policy: `n` entries of struct gnb_slice_policy laid out
 * as the tester packs them (sst u8, sd_present u8, sd u32, then the six
 * ratios dl max/min/dedicated, ul max/min/dedicated as u8), 12 bytes
 * each. Returns PLAN_CFG_OK or PLAN_CFG_BAD_SLICES. */
SUT_API int sut_slice_policy_set(const uint8_t *flat, unsigned n)
{
    use_ctx();
    struct gnb_slice_policy list[GNB_SLICE_MAX];
    if (n > GNB_SLICE_MAX) return PLAN_CFG_BAD_SLICES;
    for (unsigned i = 0; i < n; i++) {
        const uint8_t *e = flat + 20u * i;
        list[i].sst = e[0]; list[i].sd_present = e[1];
        list[i].sd = (uint32_t)e[2] | ((uint32_t)e[3] << 8) | ((uint32_t)e[4] << 16) | ((uint32_t)e[5] << 24);
        list[i].dl_max_pct = e[6]; list[i].dl_min_pct = e[7]; list[i].dl_dedicated_pct = e[8];
        list[i].ul_max_pct = e[9]; list[i].ul_min_pct = e[10]; list[i].ul_dedicated_pct = e[11];
        /* the RB segments (RRMPolicyRBAlloc), carrier PRBs, little-endian */
        list[i].dl_rb_start = (uint16_t)(e[12] | (e[13] << 8)); list[i].dl_rb_count = (uint16_t)(e[14] | (e[15] << 8));
        list[i].ul_rb_start = (uint16_t)(e[16] | (e[17] << 8)); list[i].ul_rb_count = (uint16_t)(e[18] | (e[19] << 8));
    }
    return plan_slice_policy_set(list, n);
}
SUT_API unsigned sut_slice_policy_count(void) { use_ctx(); return plan_slice_policy_get(NULL, 0u) ? 0u : gnb_slice_policy_count(); }
SUT_API int sut_dl_sdu(uint32_t ue_id, uint8_t drb_id, uint8_t lcid, const uint8_t *sdu, uint32_t len)
{ return I->plan ? plan_on_dl_sdu(I->plan, ue_id, drb_id, lcid, sdu, len) : -1; }
SUT_API uint32_t sut_dl_queued(uint32_t ue_id, uint8_t lcid) { return I->plan ? plan_dl_queued_bytes(I->plan, ue_id, lcid) : 0u; }

/* ---- observations -------------------------------------------------------------------- */
/* The largest message sut_pop_msg hands over: a reader's buffer of this size never misses one. */
SUT_API unsigned sut_msg_bytes(void) { return SUT_MSG_BYTES; }
SUT_API int sut_pop_msg(uint16_t *msg_id, uint8_t *body, uint32_t cap, uint32_t *len)
{
    use_ctx();
    if (I->msg_tail == I->msg_head) return 0;
    const struct sut_msg *m = &I->msgs[I->msg_tail];
    if (m->len > cap) return -1;
    *msg_id = m->msg_id; *len = m->len; memcpy(body, m->body, m->len);
    I->msg_tail = (I->msg_tail + 1u) % SUT_MSG_CAP;
    return 1;
}
SUT_API int sut_pop_ul_sdu(uint32_t *ue_id, uint8_t *drb_id, uint8_t *lcid, uint8_t *data, uint32_t cap, uint32_t *len)
{
    use_ctx();
    if (I->sdu_tail == I->sdu_head) return 0;
    const struct sut_sdu *s = &I->sdus[I->sdu_tail];
    if (s->len > cap) return -1;
    *ue_id = s->ue_id; *drb_id = s->drb_id; *lcid = s->lcid; *len = s->len; memcpy(data, s->data, s->len);
    I->sdu_tail = (I->sdu_tail + 1u) % SUT_SDU_CAP;
    return 1;
}

/* The scheduler's counters by name, then the shim's own. */
static const char *const g_extra[4] = { "sut_msgs_lost", "sut_ul_grants_seen", "sut_ul_grant_bytes", "sut_rlc_failures" };
/* The aggregate statistics structure (plan_stats) by field index, in the
 * order of the names plan_stat_name gives: the two readbacks must agree. */
/* The number of counters: the names plan_stat_name gives. */
static unsigned plan_stat_total(void)
{
    unsigned n = 0;
    while (plan_stat_name(n)[0]) n++;
    return n;
}
SUT_API uint64_t sut_stats_field(unsigned i)
{
    use_ctx();
    struct plan_stats st;
    if (!I->plan || i >= plan_stat_total()) return 0u;
    plan_stats(I->plan, &st);
    return ((const uint64_t *)&st)[i];
}
SUT_API unsigned sut_stat_count(void) { use_ctx(); return plan_stat_total() + 4u; }
SUT_API const char *sut_stat_name(unsigned i)
{
    use_ctx();
    const unsigned n = plan_stat_total();
    return i < n ? plan_stat_name(i) : i < n + 4u ? g_extra[i - n] : "";
}
SUT_API uint64_t sut_stat(unsigned i)
{
    use_ctx();
    const unsigned n = plan_stat_total();
    if (i < n) return sut_stats_field(i);
    const uint64_t extra[4] = { I->msg_lost, I->grant_count, I->grant_bytes, I->rlc_failures };
    return i < n + 4u ? extra[i - n] : 0u;
}
/* nrofHARQ-ProcessesForPDSCH as the O-DU is built / configured. */
SUT_API unsigned sut_harq_processes(void) { use_ctx(); return plan_harq_processes(); }
/* The HARQ process count of the next start (nrofHARQ-ProcessesForPDSCH, up
 * to the build's GNB_HARQ_DEPTH): 0, or -EINVAL. */
SUT_API int sut_harq_processes_set(unsigned n)
{
    use_ctx();
    if (I->plan) return -EBUSY;
    const gnb_up_config_t up = test_loopback_up_config();
    gnb_capacity_harq_processes_unset();
    return plan_capacity_set(up.max_ues, n);
}
SUT_API unsigned sut_ue_count(void) { struct plan_stats st; if (!I->plan) return 0u; plan_stats(I->plan, &st); return (unsigned)st.ues; }
SUT_API uint16_t sut_rnti_of_ue(uint32_t ue_id) { struct plan_ue_kpi k; return I->plan && plan_ue_kpi(I->plan, ue_id, &k) == 0 ? k.c_rnti : 0u; }

/* ---- what the configuration implies, for the harness's UE and L1 models -------------
 * (the values the RRC configuration tells the UE, the air frame) */
static struct plan_ue_dedicated dedicated(uint16_t rnti)
{
    struct plan_ue_dedicated d; memset(&d, 0, sizeof(d));
    (void)plan_ue_dedicated_for(rnti, &d);
    return d;
}
static struct plan_slot_info slot_info(uint16_t sfn, uint16_t slot)
{
    struct plan_slot_info i; memset(&i, 0, sizeof(i));
    (void)plan_slot_info(sfn, slot, &i);
    return i;
}
SUT_API unsigned sut_csi_report_offset_for(uint16_t rnti) { use_ctx(); return dedicated(rnti).csi_report_offset_slots; }
SUT_API unsigned sut_pucch_f2_prb_for(uint16_t rnti) { use_ctx(); return dedicated(rnti).pucch_f2_prb; }
SUT_API int sut_pucch_f0_cs_for(uint16_t rnti)
{
    use_ctx();
    const struct plan_ue_dedicated d = dedicated(rnti);
    return d.sr_pucch_assigned ? (int)d.sr_pucch_cyclic_shift : -1;
}
/* The UEs the build holds (ODU_BUILD_MAX_UES): a case for more needs a larger build. */
/* The UEs the cell admits (cell.max_ues: connected users), and the build's ceiling on it (ODU_BUILD_MAX_UES). */
SUT_API unsigned sut_max_ues(void) { use_ctx(); return gnb_capacity_max_ues(); }
/* The characteristics the scheduler holds for a standardised 5QI (TS 23.501
 * Table 5.7.4-1, generated): resource type (0 non-GBR, 1 GBR, 2 delay-critical
 * GBR), default priority level, packet delay budget in ms, packet error rate
 * exponent; -ENOENT for a 5QI it does not know. */
SUT_API int sut_fiveqi_char(unsigned fiveqi, unsigned *type, unsigned *prio, unsigned *pdb_ms, unsigned *per_exp)
{
    const struct qos_5qi_char *q = fiveqi <= 255u ? qos_5qi((uint8_t)fiveqi) : NULL;
    if (!q) return -ENOENT;
    if (type) *type = q->resource_type;
    if (prio) *prio = q->priority_level;
    if (pdb_ms) *pdb_ms = q->pdb_ms;
    if (per_exp) *per_exp = q->per_exp;
    return 0;
}
SUT_API unsigned sut_build_max_ues(void) { return GNB_MAX_UES; }
/* The connected users of the next start, at most the build's ceiling: 0, or the refusal. */
SUT_API int sut_max_ues_set(unsigned n)
{
    use_ctx();
    const unsigned harq = gnb_capacity_harq_processes();
    gnb_capacity_max_ues_unset();
    return plan_capacity_set(n, harq);
}
/* The PRB of the UE's format-0 resource in the pool, -1 when it holds none (plan_ue_dedicated). */
SUT_API int sut_pucch_f0_prb_for(uint16_t rnti)
{
    use_ctx();
    const struct plan_ue_dedicated d = dedicated(rnti);
    return d.sr_pucch_assigned ? (int)d.sr_pucch_prb : -1;
}
/* The time-domain orthogonal cover code of the UE's format-1 resource,
 * -1 when it holds none (plan_ue_dedicated). */
SUT_API int sut_pucch_f1_occ_for(uint16_t rnti)
{
    use_ctx();
    const struct plan_ue_dedicated d = dedicated(rnti);
    return d.sr_pucch_assigned && d.sr_pucch_format == 1u ? (int)d.sr_pucch_time_domain_occ : -1;
}
SUT_API unsigned sut_sr_offset_for(uint16_t rnti) { use_ctx(); return dedicated(rnti).sr_offset_slots; }
SUT_API unsigned sut_slot_dl_symbols(uint16_t slot) { use_ctx(); return slot_info(0u, slot).dl_symbols; }
SUT_API unsigned sut_slot_ul_symbols(uint16_t slot) { use_ctx(); return slot_info(0u, slot).ul_symbols; }
/* Whether the slot carries uplink: on paired spectrum every slot does
 * (TS 38.211 4.1), under TDD the pattern's uplink slots. */
/* The slot's row of TS 38.213 Table 11.1.1-1, -1 when it has none. */
SUT_API int sut_slot_format(uint16_t slot)
{
    use_ctx();
    const unsigned f = slot_info(0u, slot).slot_format;
    return f == 255u ? -1 : (int)f;
}
SUT_API int sut_slot_is_ul(uint16_t slot) { use_ctx(); return slot_info(0u, slot).carries_pusch; }
SUT_API int sut_slot_dir(uint16_t slot) { use_ctx(); return (int)slot_info(0u, slot).direction; }
SUT_API int sut_slot_carries_pdsch(uint16_t slot) { use_ctx(); return (int)slot_info(0u, slot).carries_pdsch; }
