/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_policy.c - the scheduling policy of the per-UE scheduler model
 * (gnb_ue_sched.h): the store an operator's push lands in, the check
 * of a push, and what a cell's reset takes from the policy in force.
 */
#include "gnb_sched_internal.h"
#include "sched/gnb_ctx.h"
#include "sched/gnb_cell_store.h"
/* The PUSCH TDRA row's K2 is the one the RRC layer broadcast, not a
 * second copy kept here. */
#include "sched/gnb_radio_cfg.h"
/* The HARQ-ACK floor is derived from TS 38.214 Table 5.3-1 at reset,
 * so the reset needs the processing-time tables and the cell's
 * numerology. */
#include "mac/mac_proc_time.h"
#include "gnb_cell.h"

#include <errno.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

/* Arithmetic guard for configured metric bonuses. This is a local
 * representation ceiling, not an operational default. */
#define SCHED_PRIORITY_BONUS_MAX (1ull << 56)

/* THE POLICY HAS NO BUILT-IN VALUES.
 *
 * This is where a k_policy_defaults initialiser used to sit: an SRB MCS
 * cap of 9, a poll period of 4 frames, four UEs per slot each way, ONE
 * spatial layer each way, a peer k1 floor of 3, a 10 per cent BLER
 * target, an 8-byte and a 100-byte grant floor. Every one of those is a
 * decision an operator makes, and holding them here made a configured
 * cell and an unconfigured one indistinguishable at run time -- which is
 * exactly how dl_max_layers stayed at 1 through a whole test campaign
 * while the RRCSetup was telling the UE 2. Nobody could see it, because
 * 1 is what the code says whether or not anybody chose it.
 *
 * So: zero until pushed, loud when read unconfigured, and the cell
 * refuses to schedule rather than serve on zeros. */
static void policy_state_init(void *p)
{
    struct policy_state *s = p;
    (void)s;
    atomic_init(&s->active, -1);
    atomic_init(&s->pinned, -1);
    pthread_mutex_init(&s->mu, NULL);
}
struct policy_state *PS(void)
{
    return gnb_ctx_state(GNB_CTX_POLICY, sizeof(struct policy_state), policy_state_init);
}
static const struct gnb_sched_policy g_pol_none;

static int pol_index(void)
{
    const int i = atomic_load_explicit(&PS()->pinned, memory_order_acquire);
    return i >= 0 ? i : atomic_load_explicit(&PS()->active, memory_order_acquire);
}

const struct gnb_sched_policy *policy(void)
{
    const int i = pol_index();
    if (i < 0) {
        GNB_ERROR("policy-unconfigured",
                  "the scheduling policy was read before anything pushed "
                  "one: every field is 0, which is not a policy. Set the "
                  "scheduler: section of the O-DU configuration so "
                  "bridge.ApplySchedulerPolicy runs at bring-up.");
        return &g_pol_none;
    }
    return &PS()->pol[i];
}

int gnb_sched_policy_ready(void) { return atomic_load_explicit(&PS()->active, memory_order_acquire) >= 0; }

uint32_t gnb_sched_policy_pin(void)
{
    /* Under the writer's mutex: a push chooses its buffer from the active
     * and the pinned ones, so the pin must not change between the two
     * (a push landing between reading the active buffer and pinning it
     * could otherwise pick the buffer being pinned and write into it). */
    pthread_mutex_lock(&PS()->mu);
    const int a = atomic_load_explicit(&PS()->active, memory_order_acquire);
    atomic_store_explicit(&PS()->pinned, a, memory_order_release);
    const uint32_t gen = a >= 0 ? PS()->gen_of[a] : 0u;
    pthread_mutex_unlock(&PS()->mu);
    return gen;
}


/* Every field an operator must choose, checked as a set.
 *
 * Zero is how an unset field arrives -- the bridge builds the struct
 * from a key/value map and an absent key leaves the member at zero --
 * so zero is rejected rather than quietly turned into something.
 * peer_min_k1_slots, msg3_rb_start and msg3_mcs may legitimately be
 * zero; the Go bridge proves those keys were present before this
 * structure crosses the ABI. */
#define POLICY_REQUIRED(X) \
    X(srb_max_mcs) \
    X(poll_frames) \
    X(max_ues_per_slot_dl) \
    X(max_ues_per_slot_ul) \
    X(max_active_ues) \
    X(sched_policy) \
    X(max_pucchs_per_slot) \
    X(dl_max_layers) \
    X(ul_max_layers) \
    X(target_bler_pct) \
    X(ul_min_grant_bytes) \
    X(ul_first_grant_bytes) \
    X(msg3_rb_size) \
    X(harq_max_retx) \
    X(msg3_max_retx) \
    X(olla_step_down_q4) \
    X(msg3_abandon_margin_ms) \
    X(ue_idle_reap_frames) \
    X(snr_cqi_slope_num) \
    X(snr_cqi_slope_den) \
    X(ul_crc_promote_min_ok) \
    X(ul_crc_promote_max_fail_pct) \
    X(cell_pf_ewma_alpha_q16) \
    X(cell_pf_beta_q8) \
    X(sched_candidates_per_slot) \
    X(mu_chan_corr_max_q8) \
    X(cell_pf_rate_probe_prb_divisor) \
    X(qos_priority_weight_step) \
    X(qos_pdb_urgency_divisor) \
    X(qos_gbr_deficit_multiplier) \
    X(ta_command_min_interval_frames) \
    X(ta_keepalive_margin_frames) \
    X(qos_urgency_base) \
    X(dl_retx_priority_bonus) \
    X(ul_sr_priority_bonus) \
    X(ul_retx_priority_bonus)

int gnb_sched_policy_check(const struct gnb_sched_policy *in) {
    if (!in) return 0;
    int ok = 1;
#define POLICY_CHECK(f)                                                    \
    if (!in->f) {                                                         \
        GNB_ERROR("policy-missing-field",                               \
                  "scheduling policy field '%s' was not set; the whole " \
                  "push is rejected rather than applied in part", #f);   \
        ok = 0;                                                           \
    }
    POLICY_REQUIRED(POLICY_CHECK)
#undef POLICY_CHECK
    /* An outer loop settles at up/(up+down) with up = down*t/(100-t), so
     * a target of 100 per cent has no step that reaches it and 0 asks
     * for a link that never errs. Both are configuration mistakes that
     * present as an MCS that will not move. */
    if (in->sched_policy > GNB_SCHED_POLICY_RR) {
        GNB_ERROR("policy-bad-sched-policy",
                  "sched_policy %u is not one of qos (1), pf (2), rr (3)", (unsigned)in->sched_policy);
        ok = 0;
    }
    /* The slot's PDSCHs and PUSCHs are taken from the ranked candidates:
     * fewer candidates than either would leave capability unused. */
    if (in->sched_candidates_per_slot < in->max_ues_per_slot_dl || in->sched_candidates_per_slot < in->max_ues_per_slot_ul) {
        GNB_ERROR("policy-bad-candidates", "sched_candidates_per_slot %u is below max_ues_per_slot_dl %u / _ul %u",
                  (unsigned)in->sched_candidates_per_slot, (unsigned)in->max_ues_per_slot_dl, (unsigned)in->max_ues_per_slot_ul);
        ok = 0;
    }
    if (in->mu_chan_corr_max_q8 > 256u) {
        GNB_ERROR("policy-bad-mu-corr", "mu_chan_corr_max_q8 %u is above 256 (a correlation of one)", (unsigned)in->mu_chan_corr_max_q8);
        ok = 0;
    }
    if (in->target_bler_pct >= 100u) {
        GNB_ERROR("policy-bad-bler",
                  "target BLER %u%% must be below 100", (unsigned)in->target_bler_pct);
        ok = 0;
    }
    /* The RAR grant carries the Msg3 MCS; a larger one reaches the UE
     * truncated and Msg3 goes out at another MCS than the PHY expects.
     * SPEC[TS 38.213 8.2]: "The UE determines the MCS of the PUSCH transmission from the first sixteen indexes of the applicable MCS index table for PUSCH as described in [6, TS 38.214]." */
    if (in->msg3_mcs >= GNB_MSG3_MCS_INDEXES) {
        GNB_ERROR("policy-bad-msg3-mcs",
                  "Msg3 MCS %u is outside the first %u indexes the RAR grant carries (TS 38.213 8.2)",
                  (unsigned)in->msg3_mcs, GNB_MSG3_MCS_INDEXES);
        ok = 0;
    }
    if (in->harq_max_retx > 127u || in->msg3_max_retx > 127u) {
        GNB_ERROR("policy-bad-retry-bound",
                  "HARQ and Msg3 retry bounds must be in local implementation "
                  "range 1..127 (got %u/%u)",
                  (unsigned)in->harq_max_retx,
                  (unsigned)in->msg3_max_retx);
        ok = 0;
    }
    if (in->msg3_rar_tpc > 7u || in->msg3_retx_tpc > 3u) {
        GNB_ERROR("policy-bad-msg3-tpc",
                  "Msg3 TPC encodings exceed their 3-bit/2-bit fields "
                  "(got %u/%u)",
                  (unsigned)in->msg3_rar_tpc,
                  (unsigned)in->msg3_retx_tpc);
        ok = 0;
    }
    if (in->olla_step_down_q4 > 64u) {
        GNB_ERROR("policy-bad-olla-step",
                  "OLLA down-step %u exceeds local implementation range 1..64",
                  (unsigned)in->olla_step_down_q4);
        ok = 0;
    }
    if (in->harq_feedback_slot_tolerance > 8u) {
        GNB_ERROR("policy-bad-feedback-tolerance",
                  "HARQ feedback tolerance %u exceeds local implementation "
                  "range 0..8 slots",
                  (unsigned)in->harq_feedback_slot_tolerance);
        ok = 0;
    }
    if (in->msg3_abandon_margin_ms > 60000u) {
        GNB_ERROR("policy-bad-msg3-margin",
                  "Msg3 abandon margin %u ms exceeds local policy range 1..60000",
                  (unsigned)in->msg3_abandon_margin_ms);
        ok = 0;
    }
    if (in->srs_rank_threshold_db > 60u ||
        in->snr_cqi_floor_db < -64 || in->snr_cqi_floor_db > 63 ||
        in->snr_cqi_slope_num > 64u || in->snr_cqi_slope_den > 64u) {
        GNB_ERROR("policy-bad-link-curve",
                  "link curves exceed local floor -64..63 dB or ratio component 1..64");
        ok = 0;
    }
    if (in->dl_initial_mcs > 28u || in->ul_initial_mcs > 28u ||
        in->ul_snr_mcs_backoff > 28u ||
        in->ul_crc_promote_mcs > 28u) {
        GNB_ERROR("policy-bad-bootstrap-mcs",
                  "DL/UL bootstrap or UL backoff/promotion exceeds protocol table index 0..28 "
                  "(dl=%u ul=%u backoff=%u promote=%u)",
                  (unsigned)in->dl_initial_mcs,
                  (unsigned)in->ul_initial_mcs,
                  (unsigned)in->ul_snr_mcs_backoff,
                  (unsigned)in->ul_crc_promote_mcs);
        ok = 0;
    }
    if (in->ul_crc_promote_max_fail_pct >= 100u) {
        GNB_ERROR("policy-bad-ul-crc-threshold",
                  "UL CRC promotion failure threshold %u%% must be in local range 1..99",
                  (unsigned)in->ul_crc_promote_max_fail_pct);
        ok = 0;
    }
    /* TS 38.321 Table 6.1.3.8-1: PH levels 0..63. */
    if (in->pusch_tpc_min_ph_level > 63u) {
        GNB_ERROR("policy-bad-pusch-ph-level",
                  "PUSCH power loop PH level %u is outside TS 38.321 Table 6.1.3.8-1 (0..63)",
                  (unsigned)in->pusch_tpc_min_ph_level);
        ok = 0;
    }
    if (in->qos_priority_weight_step > 64u ||
        in->qos_gbr_deficit_multiplier > 64u) {
        GNB_ERROR("policy-bad-qos-weight",
                  "QoS priority/GBR weights exceed local range 1..64");
        ok = 0;
    }
    if (in->dl_retx_priority_bonus > SCHED_PRIORITY_BONUS_MAX ||
        in->ul_sr_priority_bonus > SCHED_PRIORITY_BONUS_MAX ||
        in->ul_retx_priority_bonus > SCHED_PRIORITY_BONUS_MAX ||
        in->ul_retx_priority_bonus <= in->ul_sr_priority_bonus) {
        GNB_ERROR("policy-bad-priority-bonus",
                  "priority bonuses must be nonzero, no larger than the "
                  "local 2^56 arithmetic ceiling, and UL retx must exceed SR");
        ok = 0;
    }
    return ok;
}

int gnb_sched_policy_set(const struct gnb_sched_policy *in) {
    if (!in) {
        pthread_mutex_lock(&PS()->mu);
        atomic_store_explicit(&PS()->active, -1, memory_order_release);
        PS()->gen++;
        pthread_mutex_unlock(&PS()->mu);
        GNB_WARN("policy-cleared",
                 "scheduling policy cleared: the cell is unconfigured "
                 "again and the next reset will refuse to serve");
        return 0;
    }
    if (!gnb_sched_policy_check(in)) {
        GNB_ERROR("policy-rejected",
                  "scheduling policy rejected in full; the policy in force "
                  "(if any) stays in force, unchanged");
        return -EINVAL;
    }
    pthread_mutex_lock(&PS()->mu);
    const int a = atomic_load_explicit(&PS()->active, memory_order_acquire);
    const int pn = atomic_load_explicit(&PS()->pinned, memory_order_acquire);
    int b = 0;
    while (b == a || b == pn) b++;
    PS()->pol[b] = *in;
    PS()->gen_of[b] = ++PS()->gen;
    atomic_store_explicit(&PS()->active, b, memory_order_release);
    const struct gnb_sched_policy *g = &PS()->pol[b];
    pthread_mutex_unlock(&PS()->mu);
    GNB_INFO("policy-applied",
             "scheduling policy installed: srb mcs<=%u, poll %u frames, "
             "ues/slot dl %u ul %u, layers dl %u ul %u, peer k1 %u, "
             "target bler %u%%, ul grant floor %u/%u B, "
             "Msg3 PRBs %u..%u MCS %u",
             (unsigned)g->srb_max_mcs, (unsigned)g->poll_frames,
             (unsigned)g->max_ues_per_slot_dl,
             (unsigned)g->max_ues_per_slot_ul,
             (unsigned)g->dl_max_layers, (unsigned)g->ul_max_layers,
             (unsigned)g->peer_min_k1_slots,
             (unsigned)g->target_bler_pct,
             (unsigned)g->ul_min_grant_bytes,
             (unsigned)g->ul_first_grant_bytes,
             (unsigned)g->msg3_rb_start,
             (unsigned)(g->msg3_rb_start + g->msg3_rb_size),
              (unsigned)g->msg3_mcs);
    GNB_INFO("policy-runtime",
             "HARQ retries %u, Msg3 retries %u, RAR/retx TPC %u/%u, "
             "OLLA down Q4 %u, feedback tolerance %u slots",
             (unsigned)g->harq_max_retx,
             (unsigned)g->msg3_max_retx,
             (unsigned)g->msg3_rar_tpc,
             (unsigned)g->msg3_retx_tpc,
             (unsigned)g->olla_step_down_q4,
             (unsigned)g->harq_feedback_slot_tolerance);
    return 0;
}
void gnb_sched_policy_get(struct gnb_sched_policy *out) {
    /* The configuration GUARD reads through here, so it does NOT go via
     * policy(): a guard that logged an error every time it looked would
     * bury the one that matters. gnb_sched_policy_ready() is how the
     * guard learns the state. The policy in force for the slot being
     * planned (the latest accepted before the first slot); any thread. */
    if (!out) return;
    pthread_mutex_lock(&PS()->mu);
    const int i = pol_index();
    *out = i >= 0 ? PS()->pol[i] : g_pol_none;
    pthread_mutex_unlock(&PS()->mu);
}

void gnb_sched_policy_latest(struct gnb_sched_policy *out) {
    if (!out) return;
    pthread_mutex_lock(&PS()->mu);
    const int i = atomic_load_explicit(&PS()->active, memory_order_acquire);
    *out = i >= 0 ? PS()->pol[i] : g_pol_none;
    pthread_mutex_unlock(&PS()->mu);
}

/* The HARQ-ACK floor TS 38.214 Table 5.3-1 fixes for this cell.
 *
 * DERIVED, never configured: N1 follows from the numerology and the
 * DMRS configuration, and a k1 below it asks the UE for a HARQ-ACK it
 * has not had time to produce. gnb_sched_policy.peer_min_k1_slots may raise this
 * to match a peer that needs longer -- our reference UE fixes
 * SLOT_RX_TO_TX = 3 and asserts below it -- but never lower it.
 *
 * The PDSCH here runs 13 symbols from symbol 1, so it ends on symbol
 * 13, and the PUCCH starts at symbol 0 of the feedback slot. d_1,1 is
 * the mapping-type-A term; d_2 and d_3 are zero for this cell (no
 * higher-priority overlap, no NTN offset). */
uint8_t sched_min_k1_floor(void)
{
    const struct gnb_cell_params *c = gnb_cell_store_get();
    /* The numerology is the active cell's. Without one, this derived
     * processing-time floor has no value and scheduling stays disabled. */
    if (!c) {
        GNB_ERROR("k1-floor-no-cell",
                  "the HARQ-ACK floor was computed with no cell "
                  "parameters; no processing-time floor is invented");
        return 0u;
    }
    const uint8_t mu = c->scs_common;
    const uint8_t last_sym = 13u;
    const uint16_t n1_half = mac_pdsch_n1_cap1_half(mu, /*pos0=*/0, /*l1_is_12=*/0);
    const uint8_t d11 = mac_pdsch_d11_type_a(last_sym);
    const uint8_t k1 = mac_pdsch_min_k1_slots(n1_half, d11, /*d2=*/0u, /*d3=*/0u,
                                              last_sym, /*pucch_first=*/0u,
                                              /*symbols_per_slot=*/14u);
    return k1;
}

void gnb_sched_policy_refresh(struct gnb_sched *s) {
    if (!gnb_sched_policy_ready() || !gnb_radio_cfg_ready() || !gnb_cell_store_get()) return;
    s->unconfigured = 0;
    s->srb_max_mcs = policy()->srb_max_mcs;
    s->poll_frames = policy()->poll_frames;
    /* UE PDSCH processing time, in SLOTS.
     *
     * TS 38.214 V19.4.0 Table 5.3-1 gives this as N1 in SYMBOLS for
     * processing capability 1:
     *
     *      mu   dmrs-AdditionalPosition='pos0'   otherwise
     *       0                8                     N1,0
     *       1               10                      13
     *       2               17                      20
     *       3               20                      24
     *
     * We run mu=1 (30 kHz) and do not signal dmrs-AdditionalPosition,
     * which Table 5.3-1 explicitly folds into the right-hand column
     * ('or if none of the higher layer parameters is configured'), so
     * N1 = 13 symbols. At 14 symbols per slot that is a 2-slot floor
     * once d_1,1 and the slot boundary are taken in.
     *
     * The floor is raised by gnb_sched_policy.peer_min_k1_slots, which
     * is CONFIGURATION and is no longer written down here: our reference
     * peer is OAI's UE, which fixes NR_UE_CAPABILITY_SLOT_RX_TO_TX = 3
     * and asserts fatally on any k1 below it, so a deployment against it
     * configures 3. Another peer configures its own number.
     * A UE that reports a real capability overwrites it per-UE through
     * gnb_ue_set_pdsch_processing_slots(); this is only the floor used
     * before capabilities are known. */
    {   /* The clause sets the floor; configuration may only raise it. */
        const uint8_t floor_k1 = sched_min_k1_floor();
        const uint8_t peer = policy()->peer_min_k1_slots;
        s->min_k1 = (peer > floor_k1) ? peer : floor_k1;
    }
    /* PHY capability: what the array and the slot can actually carry.
     * A deployment derives them from its own CONFIG.request
     * (num_tx_ant / num_rx_ant) and scheduler sizing and pushes them
     * through the policy -- there is no reference-cell value here to
     * fall back to, which is the point: dl_max_layers reading 1 now
     * means someone configured 1. */
    s->max_ues_per_slot_dl = policy()->max_ues_per_slot_dl;
    s->max_ues_per_slot_ul = policy()->max_ues_per_slot_ul;
    s->max_pucchs_per_slot = policy()->max_pucchs_per_slot;
    s->dl_max_layers       = policy()->dl_max_layers;
    s->ul_max_layers       = policy()->ul_max_layers;
    s->ul_min_grant_bytes = policy()->ul_min_grant_bytes;
    /* Msg5 (RRCSetupComplete + PDCP/RLC framing) is ~39 B; the NAS
     * Authentication Response and Security Mode Complete are similar.
     * 100 B carries each of them in one AMD PDU. */
    s->ul_first_grant_bytes = policy()->ul_first_grant_bytes;
    /* target_bler_pct is NOT copied here. It is read straight from the
     * policy by the outer loops (olla_update), because a per-cell
     * copy of it was the second spelling of one number and the one
     * nobody read. */
}
