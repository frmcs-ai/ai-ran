/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched.c - oai-pnf slot builder: the radio profile and its fit to
 * the cell, the slot's downlink PRB map, the CORESET#0 / CORESET#1
 * PDCCH and PDSCH building blocks and the MCS / TBS helpers the channel
 * builders share (oai_sched_internal.h). The channels are built beside
 * it: oai_sched_bcast.c (SS/PBCH, SIB1, other SI, paging),
 * oai_sched_ra.c (PRACH, RAR, Msg3, Msg4), oai_sched_pdsch.c (the
 * dedicated downlink), oai_sched_pusch.c (the uplink grants) and
 * oai_sched_uci.c (PUCCH, SRS, CSI-RS, TRS, PRS). See oai_sched.h.
 */
#include "sched/gnb_ctx.h"
#include "oai_sched.h"
#include "oai_sched_internal.h"
#include "sched/gnb_dl_layout.h"
#include "sched/gnb_prbgrid.h"
#include "sched/gnb_slotmap.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "nfapi/nfapi_pdu.h"
#include "nfapi/nfapi_dci.h"

#include "mac/mac_coreset0.h"

#include "mac/mac_sched.h"
#include "mac/mac_prach_cfg.h"
#include "mac/mac_tbs.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_rbg.h"
#include "mac/mac_msg3_time.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_pucch.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_ptrs.h"

#include <errno.h>
#include <pthread.h>
#include <stdatomic.h>
#include <string.h>

/* All resource selections below are supplied by the resolved radio
 * profile. This adapter deliberately has no reference-cell fallback:
 * without a complete profile it cannot build a PDU matching the RRC
 * configuration and therefore emits nothing. */

/* frequencyDomainResources of CORESET#1: TS 38.331 ControlResourceSet
 * "the first (left-most / most significant) bit corresponds to the first
 * RB group in the BWP" - bit 44 of the 45-bit value is RB group 0, six
 * resource blocks from the start of the bandwidth part. */
static int coreset1_has_group(const struct gnb_radio_cfg *r, unsigned grp)
{
    return grp < 45u && (r->coreset1_freq_domain & (1ull << (44u - grp))) != 0u;
}

const char *oai_radio_cell_misfit(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r)
{
    const unsigned c0_symbols = coreset0_symbols(c);
    const unsigned c0_cces = coreset0_cces(c);
    if (c0_symbols == 0u || c0_cces == 0u) return "CORESET#0 has no symbols or CCEs";
    if ((unsigned)r->common_pdcch_start_symbol + c0_symbols > 14u) return "the common PDCCH runs past the slot";
    if ((unsigned)r->common_pdcch_first_cce_index + r->common_pdcch_aggregation_level > c0_cces)
        return "the common PDCCH candidate runs past CORESET#0's CCEs";
    if ((uint32_t)r->sib1_rb_start + r->sib1_min_rb_size > c->coreset0_bwp_size) return "the SIB1 PDSCH runs past CORESET#0's RBs";
    if (r->dl_data_rb_start >= c->coreset0_bwp_size) return "the DCI 1_0 data start is outside CORESET#0's RBs";
    if ((uint32_t)r->rar_rb_start + r->rar_rb_step > c->coreset0_bwp_size || r->rar_max_rb_size > c->coreset0_bwp_size)
        return "the RAR PDSCH runs past CORESET#0's RBs";
    if ((uint32_t)r->pucch_csi_prb + (uint32_t)(r->pucch_csi_resources ? r->pucch_csi_resources - 1u : 0u) * r->pucch_csi_prb_stride +
            r->pucch_csi_nrof_prb > c->ul_grid_size || r->pucch_csi_second_hop_prb >= c->ul_grid_size)
        return "a format-2 PUCCH runs past the uplink grid";
    if ((uint32_t)r->srs_bandwidth_start + r->srs_bandwidth_size > c->ul_grid_size) return "the SRS runs past the uplink grid";
    /* The bandwidth part indicator exists exactly when the cell has a
     * second uplink part to name: two parts beside the initial one make
     * the field two bits (TS 38.212 7.3.1.1.2). */
    if ((r->dci01_bwp_bits != 0u) != (c->ul_bwp2_size != 0u) ||
        (c->ul_bwp2_size && r->dci01_bwp_bits != 2u))
        return "the DCI 0_1 bandwidth part indicator does not match the parts the cell holds";
    /* The UE's own uplink resources are in its bandwidth part: the
     * configuration names them over the carrier, so each must lie inside
     * the part they are signalled in (TS 38.331 BWP-UplinkDedicated). */
    if (c->ul_bwp_size) {
        const uint16_t lo = gnb_cell_ul_bwp_start(c), hi = (uint16_t)(lo + gnb_cell_ul_bwp_size(c));
        if (r->pucch_ded_prb < lo || (uint32_t)r->pucch_ded_prb + PUCCH_DED_NPRB > hi)
            return "the dedicated PUCCH resource is outside the uplink bandwidth part";
        if (r->pucch_csi_prb < lo ||
            (uint32_t)r->pucch_csi_prb + (uint32_t)(r->pucch_csi_resources ? r->pucch_csi_resources - 1u : 0u) * r->pucch_csi_prb_stride +
                r->pucch_csi_nrof_prb > hi ||
            r->pucch_csi_second_hop_prb < lo || r->pucch_csi_second_hop_prb >= hi)
            return "a format-2 PUCCH is outside the uplink bandwidth part";
        if (r->srs_bandwidth_start < lo || (uint32_t)r->srs_bandwidth_start + r->srs_bandwidth_size > hi)
            return "the SRS is outside the uplink bandwidth part";
    }
    if ((uint32_t)r->csi_rs_start_rb + CSI_RS_ACTUAL_RBS(r, c) > c->dl_grid_size) return "the CSI-RS runs past the downlink grid";
    if (r->prs_configured) {
        /* The PRS resource set's period in slots is prs_period x 2^mu
         * (TS 38.211 7.4.1.7.4); the offsets are within it, and one
         * instance of the set - the repetitions prs_gap slots apart - too.
         * SPEC[TS 38.214 5.1.6.5]: "expected to exceed the configured value of DL PRS periodicity" */
        const uint32_t per = (uint32_t)r->prs_period << c->scs_common;
        if ((uint32_t)r->prs_slot_offset + r->prs_res_slot_offset >= per) return "the PRS slot offsets are not below the period";
        if ((uint32_t)(r->prs_rep - 1u) * r->prs_gap + 1u > per) return "one instance of the PRS resource set spans more than its period";
        if ((uint32_t)r->prs_start_rb + r->prs_num_rbs > c->dl_grid_size) return "the PRS runs past the downlink grid";
    }
    /* CORESET#1's resource block groups are counted from the first block
     * of the dedicated downlink bandwidth part (TS 38.331
     * ControlResourceSet), so the highest group it names must still be
     * inside that part - a group past its edge is control the UE would
     * look for outside the part it is given. Its CCEs follow from the
     * blocks and the duration (TS 38.211 7.3.2.2: six resource elements
     * per REG, six REGs per CCE). */
    if (r->dci11_bits != 0u && r->coreset1_duration != 0u) {
        unsigned groups = 0u, highest = 0u;
        for (unsigned g = 0; g < 45u; g++)
            if (coreset1_has_group(r, g)) { groups++; highest = g + 1u; }
        if (highest * 6u > gnb_cell_dl_bwp_size(c)) return "CORESET#1 runs past the downlink bandwidth part";
        if (r->coreset1_n_cce != groups * r->coreset1_duration)
            return "CORESET#1's CCEs are not its resource block groups times its duration";
    }
    return NULL;
}

const struct gnb_radio_cfg *oai_radio_profile(
    const struct gnb_cell_params *c)
{
    if (!c || !gnb_radio_cfg_ready()) return NULL;
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const char *why = oai_radio_cell_misfit(c, r);
    if (why) {
        GNB_ERROR("radio-profile-cell-mismatch", "the radio profile does not fit the cell: %s", why);
        return NULL;
    }
    return r;
}

/* DCI formats 0_0 and 1_0 are single-layer formats. The configured cell
 * capability still has to be present, but the format-derived bound is
 * what wins here; no fallback layer count is invented. */
uint8_t oai_dci10_layers(int uplink)
{
    if (!gnb_sched_policy_ready()) return 0u;
    struct gnb_sched_policy p;
    gnb_sched_policy_get(&p);
    const uint8_t configured = uplink ? p.ul_max_layers : p.dl_max_layers;
    return configured ? gnb_sched_layers(configured, 1) : 0u;
}

/* ── The downlink PRB map of a target slot ────────────────────────
 *
 * The map belongs to the plan (plan_slot.c), which creates and plans
 * it (dl_grid_plan: the SS/PBCH block, CSI-RS and the CORESETs on their
 * symbols) and binds it while the slot's producers run. Every producer
 * that puts a PDSCH in the slot -- SIB1, other SI, RAR, Msg4 -- RESERVES
 * the PRBs configuration fixed for it (a refusal is a collision between
 * two producers, logged, and the producer does not transmit); the plan's
 * data producer allocates from the map directly. PRBs are in BWP
 * coordinates; a DCI 1_0 in the common search space numbers its PDSCH
 * from the lowest RB of CORESET#0 (TS 38.214 5.1.2.2.2) and the builders
 * translate. */

static const struct mac_coreset0 *coreset0_geom(const struct gnb_cell_params *c);

/* The PDSCH row of the slot being built: the shared data row, or the
 * row the scheduler bound for a special slot (oai_dl_row_bind, beside
 * oai_dl_prb_bind: the slot's map and the slot's row). */
/* The MAC the RAR, Msg4 and padding bytes are written through (plan_init binds it). */
_Thread_local const struct plan_mac_api *g_mac;   /* the calling plan's (plan_foreign binds it) */
void oai_sched_bind_mac(const struct plan_mac_api *mac) { g_mac = mac; }
static _Thread_local const struct gnb_pdsch_row *g_dl_row;
void oai_dl_row_bind(const struct gnb_pdsch_row *row) { g_dl_row = row; }
/* The PUCCH TPC command (TS 38.213 Table 7.2.1-1 field value) the
 * scheduler chose for the UE whose DCI format 1_0 / 1_1 is being built;
 * unbound (-1), the radio profile's configured field. */
static _Thread_local int g_dl_tpc = -1;   /* bound per build call, on the planning thread */
void oai_dl_tpc_bind(int tpc_field) { g_dl_tpc = tpc_field; }
uint8_t oai_dl_tpc(const struct gnb_radio_cfg *radio)
{
    return g_dl_tpc >= 0 ? (uint8_t)g_dl_tpc : radio->dl_data_tpc;
}
struct gnb_pdsch_row oai_dl_row(const struct gnb_radio_cfg *radio)
{
    return g_dl_row ? *g_dl_row : gnb_radio_pdsch_row(radio, 0);
}

/* The symbols a channel occupies, as the map holds them. */
uint16_t oai_sched_dl_data_sym(const struct gnb_cell_params *c)
{
    const struct gnb_radio_cfg *radio = c ? oai_radio_profile(c) : NULL;
    if (!radio) return GNB_PRB_GRID_ALL_SYM;
    const struct gnb_pdsch_row w = oai_dl_row(radio);
    return gnb_sym_mask(w.start_symbol, w.num_symbols);
}

/* The slot's plan, from configuration alone: what this slot carries
 * because the cell is configured that way, each occupant on the
 * symbols the specification gives it:
 *  - an SS/PBCH block occasion takes the block's 20 RBs (TS 38.211
 *    7.4.3.1) from its CRB (offsetToPointA in 15 kHz RB units for FR1,
 *    TS 38.211 4.4.4.2, so >> mu at the common SCS) on the four
 *    symbols from the candidate's first symbol (TS 38.213 4.1);
 *  - a CSI-RS occasion takes its configured PRBs on its symbol(s)
 *    (TS 38.211 7.4.1.5.3: one symbol, or the time-domain CDM length of
 *    the cdm-Type -- TD2 two, TD4 four -- from firstOFDMSymbolInTimeDomain);
 *  - CORESET#0 takes its PRBs on its N_symb^CORESET symbols from the
 *    common search space's monitoring symbol, and CORESET#1 the RB
 *    groups of its frequencyDomainResources on its duration from
 *    SearchSpace#5's monitoring symbol (TS 38.211 7.3.2.2; TS 38.213
 *    10.1 monitors both in every slot on this cell), so a PDSCH is
 *    placed after the control symbols and never on them.
 * SIB1, other SI, RAR and Msg4 reserve their computed sizes on their
 * TDRA row's symbols when they build; a data PDSCH allocates on its.
 * A PDSCH is not rate-matched around the block or the CSI-RS
 * (TS 38.214 5.1.4): their PRBs are simply not given to it on their
 * symbols.
 *
 * This runs when the slot's map is CREATED, whoever asks for it first.
 * The cursor pass is not the only producer: RAR and Msg4 are built from
 * the RACH and Msg3 events for a slot the cursor has not reached, and
 * SIB1 is emitted ahead of the pass. Planning from the cursor alone
 * put those producers before the plan, so on a configuration whose RAR
 * slot is also an SS/PBCH or CSI-RS slot the RAR would have gone out on
 * the block's PRBs and the collision been logged afterwards. */
static void dl_grid_plan(const struct gnb_cell_params *c, struct gnb_prb_grid *g,
                         uint16_t sfn, uint16_t slot)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return;
    /* Map coordinates are carrier resource blocks: the initial BWP
     * starts at CRB 0 of the carrier grid here, so PRB = CRB. */
    /* CORESET#1's resource block groups count from the first block of the
     * dedicated downlink bandwidth part (TS 38.331 ControlResourceSet:
     * "the first RB group in the BWP"). */
    const uint16_t b1 = gnb_cell_dl_bwp_start(c);
    const uint16_t c1 = (uint16_t)(b1 + gnb_cell_dl_bwp_size(c));
    struct { uint16_t lo, hi, sym; const char *who; } fixed[4 + GNB_RADIO_MAX_SSB];
    unsigned n = 0;
    {   const uint64_t abs = (uint64_t)sfn * gnb_cell_slots_per_frame(c) + slot;
        uint16_t crb = 0, n_crb = 0; uint8_t n_sym = 0;
        (void)gnb_cell_ssb_span(c, &crb, &n_crb, &n_sym);
        for (unsigned j = 0; j < radio->ssb_count && j < GNB_RADIO_MAX_SSB && n_crb; j++) {
            if (abs % radio->ssb_period_slots != radio->ssb_slot[j]) continue;
            fixed[n].lo = crb; fixed[n].hi = (uint16_t)(crb + n_crb);
            fixed[n].sym = gnb_sym_mask(radio->ssb_first_symbol[j], n_sym);
            fixed[n].who = "SS/PBCH block"; n++;
        } }
    if (gnb_csi_rs_slot_claims((uint64_t)sfn * gnb_cell_slots_per_frame(c) + slot)) {
        /* cdm-Type index (TS 38.331 CSI-RS-ResourceMapping): noCDM and
         * fd-CDM2 span one symbol, cdm4-FD2-TD2 two, cdm8-FD2-TD4 four
         * (TS 38.211 Table 7.4.1.5.3-1, the l' index of each). */
        static const uint8_t td_len[CSI_RS_CDM_TYPE_ALTS] = {1u, 1u, 2u, 4u};
        const uint8_t cdm = radio->csi_rs_cdm_type < CSI_RS_CDM_TYPE_ALTS
                            ? radio->csi_rs_cdm_type : 0u;
        fixed[n].lo = radio->csi_rs_start_rb;
        fixed[n].hi = (uint16_t)(radio->csi_rs_start_rb + CSI_RS_ACTUAL_RBS(radio, c));
        fixed[n].sym = gnb_sym_mask((uint8_t)radio->csi_rs_symbol, td_len[cdm]);
        fixed[n].who = "CSI-RS"; n++;
    }
    if (oai_sched_prs_due(c, sfn, slot)) {
        /* The PRS resource's blocks on the symbols it is transmitted on
         * (TS 38.211 7.4.1.7.3, the SS/PBCH block's symbols left out). */
        fixed[n].lo = radio->prs_start_rb;
        fixed[n].hi = (uint16_t)(radio->prs_start_rb + radio->prs_num_rbs);
        fixed[n].sym = oai_sched_prs_symbols(c, sfn, slot);
        fixed[n].who = "PRS"; n++;
    }
    /* The broadcast occupies the carrier whatever the UE's dedicated part
     * is: a PDSCH in CORESET#0's window can reach past that part's end. */
    const uint16_t grid_hi = g->n_prb;
    for (unsigned i = 0; i < n; i++) {
        const uint16_t lo = fixed[i].lo;
        const uint16_t hi = fixed[i].hi < grid_hi ? fixed[i].hi : grid_hi;
        if (lo >= hi || fixed[i].sym == 0u) continue;   /* outside the grid */
        if (gnb_prb_grid_reserve_sym(g, lo, (uint16_t)(hi - lo), fixed[i].sym) < 0)
            GNB_WARN("dl-prb-collision",
                     "%s PRB %u..%u symbols %#x already taken in slot %u.%u",
                     fixed[i].who, lo, hi - 1u, fixed[i].sym, sfn, slot);
    }
    /* The CORESETs are monitoring regions, not transmissions: they may
     * overlap each other (on the reference cell CORESET#1's first RB
     * groups sit on CORESET#0's RBs at symbol 0, as the OAI reference
     * configures too), so they are MARKED, not reserved -- the hold keeps
     * a PDSCH off the control symbols; two DCIs on shared REs are kept
     * apart by oai_sched_uss_conflict_cces. */
    {   const struct mac_coreset0 *g0 = coreset0_geom(c);
        if (g0) {
            const uint16_t lo = c->coreset0_bwp_start;
            const uint16_t hi = (uint16_t)(c->coreset0_bwp_start + c->coreset0_bwp_size);
            if (lo < hi && hi <= grid_hi)
                gnb_prb_grid_mark_sym(g, lo, (uint16_t)(hi - lo),
                                      gnb_sym_mask(radio->common_pdcch_start_symbol, g0->n_symb));
        } }
    if (radio->dci11_bits != 0u && radio->coreset1_duration != 0u) {
        /* frequencyDomainResources: bit 44 - g of the 45-bit value is
         * RB group g, six RBs each from the BWP's first RB (TS 38.211
         * 7.3.2.2, TS 38.331 ControlResourceSet). */
        const uint16_t sym = gnb_sym_mask(radio->ss5_first_symbol, radio->coreset1_duration);
        for (unsigned grp = 0; grp < 45u; grp++) {
            if (!coreset1_has_group(radio, grp)) continue;
            const uint16_t lo = (uint16_t)(b1 + grp * 6u);
            if (lo >= c1) break;
            const uint16_t gn = (uint16_t)((lo + 6u <= c1) ? 6u : (unsigned)(c1 - lo));
            gnb_prb_grid_mark_sym(g, lo, gn, sym);
        }
    }
}

/* CORESET#1 CCEs whose resource elements CORESET#0 also uses: a DCI on
 * them would share REs with any DCI of the common search space in the
 * same slot (CORESET#0 is interleaved, TS 38.211 7.3.2.2, so any of its
 * CCEs may touch any of its RBs), and the common search space is
 * monitored in every slot. Non-interleaved CORESET#1 (TS 38.211 7.3.2.2:
 * "REG bundle i consists of REGs {iL, ..., iL + L - 1}", CCE j = REG
 * bundles 6j/L .. with L = 6 the j-th group of six RBs among the RB
 * groups the CORESET sets, over its duration). The mask names them so
 * the UE-specific search space never uses them. */
uint64_t oai_sched_uss_conflict_cces(const struct gnb_cell_params *c)
{
    const struct gnb_radio_cfg *radio = c ? oai_radio_profile(c) : NULL;
    const struct mac_coreset0 *g0 = c ? coreset0_geom(c) : NULL;
    if (!radio || !g0 || radio->coreset1_duration == 0u || radio->coreset1_n_cce == 0u) return 0ull;
    const uint16_t s0 = gnb_sym_mask(radio->common_pdcch_start_symbol, g0->n_symb);
    const uint16_t s1 = gnb_sym_mask(radio->ss5_first_symbol, radio->coreset1_duration);
    if ((s0 & s1) == 0u) return 0ull;
    const uint16_t c0lo = c->coreset0_bwp_start;
    const uint16_t c0hi = (uint16_t)(c->coreset0_bwp_start + c->coreset0_bwp_size);
    /* RBs per CCE: 6 REGs over the duration. */
    const unsigned rb_per_cce = 6u / radio->coreset1_duration;
    uint64_t mask = 0ull; unsigned cce = 0, rb_in_cce = 0;
    for (unsigned grp = 0; grp < 45u && cce < radio->coreset1_n_cce && cce < 64u; grp++) {
        if (!coreset1_has_group(radio, grp)) continue;
        const unsigned base = gnb_cell_dl_bwp_start(c) + grp * 6u;
        for (unsigned rb = base; rb < base + 6u; rb++) {
            if (rb >= c0lo && rb < c0hi) mask |= 1ull << cce;
            if (++rb_in_cce == rb_per_cce) { rb_in_cce = 0; cce++; if (cce >= 64u) break; }
        }
    }
    return mask;
}

/* The CORESET#1 CCEs that share a resource element with CCEs `used0` of
 * CORESET#0. Both CORESETs map CCEs to REGs by TS 38.211 7.3.2.2:
 * SPEC[TS 38.211 7.3.2.2]: "Resource-element groups within a control-resource set are numbered in increasing order in a time-first manner, starting with 0 for the first OFDM symbol and the lowest-numbered resource block in the control resource set."
 * CORESET#0 interleaved with REG bundles of 6, interleaver size 2 and the
 * shift N_ID^cell (as its PDCCH PDUs are built, dl_pdcch_coreset0_*):
 * bundle x = cR + r maps to f(x) = (rC + c + n_shift) mod (N_REG / 6),
 * C = N_REG / 12, CCE j is bundle f(j); CORESET#1 non-interleaved, CCE j is
 * REGs 6j .. 6j + 5 of its RB groups. A CORESET#0 CCE is counted on every
 * start symbol a common DCI may take (the common search spaces' and each
 * SIB1 occasion's), so the answer holds whichever DCI took it. */
uint64_t oai_sched_uss_conflicts(const struct gnb_cell_params *c, uint64_t used0)
{
    const struct gnb_radio_cfg *radio = c ? oai_radio_profile(c) : NULL;
    const struct mac_coreset0 *g0 = c ? coreset0_geom(c) : NULL;
    if (!used0 || !radio || !g0 || radio->coreset1_duration == 0u || radio->coreset1_n_cce == 0u) return 0ull;
    const unsigned nsym0 = g0->n_symb, n_reg0 = (unsigned)c->coreset0_bwp_size * nsym0;
    if (nsym0 == 0u || n_reg0 == 0u || n_reg0 % 12u) return oai_sched_uss_conflict_cces(c);   /* no integer C: all */
    const unsigned C = n_reg0 / 12u, n_bundles = n_reg0 / 6u;
    uint16_t starts = gnb_sym_mask(radio->common_pdcch_start_symbol, 1u);
    for (unsigned j = 0; j < radio->ssb_count && j < GNB_RADIO_MAX_SSB; j++)
        starts |= gnb_sym_mask(radio->sib1_pdcch_first_symbol[j], 1u);
    /* The cells CORESET#0's used CCEs take: a symbol mask per RB. */
    static _Thread_local uint16_t occ[GNB_PRB_GRID_MAX_PRB];
    memset(occ, 0, sizeof(occ));
    for (unsigned j = 0; j < 64u && j < n_bundles; j++) {
        if (!(used0 >> j & 1u)) continue;
        const unsigned cc = j / 2u, r = j % 2u;
        const unsigned b = (r * C + cc + c->phys_cell_id) % n_bundles;
        for (unsigned k = b * 6u; k < b * 6u + 6u; k++) {
            const unsigned rb = c->coreset0_bwp_start + k / nsym0, rel = k % nsym0;
            if (rb >= GNB_PRB_GRID_MAX_PRB) continue;
            for (unsigned s = 0; s < 14u; s++)
                if (starts >> s & 1u && s + rel < 14u) occ[rb] |= (uint16_t)(1u << (s + rel));
        }
    }
    /* CORESET#1's CCEs over its RB groups, time-first over its duration. */
    const unsigned dur = radio->coreset1_duration;
    uint16_t rbs[45u * 6u]; unsigned n_rb1 = 0;
    for (unsigned grp = 0; grp < 45u; grp++)
        if (coreset1_has_group(radio, grp))
            for (unsigned k = 0; k < 6u; k++)
                rbs[n_rb1++] = (uint16_t)(gnb_cell_dl_bwp_start(c) + grp * 6u + k);
    uint64_t mask = 0ull;
    for (unsigned j = 0; j < radio->coreset1_n_cce && j < 64u; j++)
        for (unsigned k = 6u * j; k < 6u * j + 6u && k / dur < n_rb1; k++) {
            const unsigned rb = rbs[k / dur], sym = radio->ss5_first_symbol + k % dur;
            if (rb < GNB_PRB_GRID_MAX_PRB && sym < 14u && (occ[rb] >> sym & 1u)) { mask |= 1ull << j; break; }
        }
    return mask;
}

/* The plan (plan_slot.c) owns a slot's DL map and binds it while its
 * producers run; a builder reserving PRBs reserves in that map. Without
 * a bound map (the standalone golden-frame tests) nothing is reserved:
 * the map is the plan's, not the builder's. */
static _Thread_local struct { uint32_t abs; struct gnb_prb_grid *g; } g_dl_bound;

void oai_dl_prb_bind(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                     struct gnb_prb_grid *g)
{
    g_dl_bound.abs = c ? (uint32_t)sfn * gnb_cell_slots_per_frame(c) + slot : 0u;
    g_dl_bound.g = g;
}

void oai_dl_prb_plan(const struct gnb_cell_params *c, struct gnb_prb_grid *g,
                     uint16_t sfn, uint16_t slot)
{
    if (c && g) dl_grid_plan(c, g, sfn, slot);
}

struct gnb_prb_grid *dl_grid_for(const struct gnb_cell_params *c,
                                        uint16_t sfn, uint16_t slot)
{
    const uint32_t abs = (uint32_t)sfn * gnb_cell_slots_per_frame(c) + slot;
    return (g_dl_bound.g && g_dl_bound.abs == abs) ? g_dl_bound.g : NULL;
}

int oai_dl_prb_reserve(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                       uint16_t rb_start, uint16_t rb_size, uint16_t sym, const char *who)
{
    if (!c) return -EINVAL;
    struct gnb_prb_grid *g = dl_grid_for(c, sfn, slot);
    if (!g) return 0;
    if (gnb_prb_grid_reserve_sym(g, rb_start, rb_size, sym) < 0) {
        GNB_WARN("dl-prb-collision", "%s at %u.%u: PRB %u+%u on symbols %#x are already held",
                 who ? who : "producer", sfn, slot, rb_start, rb_size, sym);
        return -EBUSY;
    }
    return 0;
}

int oai_dl_prb_is_free(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot,
                       uint16_t rb_start, uint16_t rb_size, uint16_t sym)
{
    if (!c) return 0;
    struct gnb_prb_grid *g = dl_grid_for(c, sfn, slot);
    return g ? gnb_prb_grid_is_free_sym(g, rb_start, rb_size, sym) : 1;
}

uint32_t oai_dl_re_per_prb(const struct gnb_radio_cfg *r)
{
    const struct gnb_pdsch_row w = oai_dl_row(r);
    return mac_re_per_prb(w.num_symbols, mac_dmrs_symbols(w.dmrs), r->dl_data_x_overhead);
}

/* The same row for a block the UE sizes without xOverhead: SI-RNTI,
 * RA-RNTI and P-RNTI blocks, and Msg4, sent before the UE has the
 * PDSCH-ServingCellConfig its RRCSetup carries.
 * SPEC[TS 38.214 5.1.3.2]: "If the PDSCH is scheduled by PDCCH with a CRC scrambled by SI-RNTI, RA-RNTI, MSGB-RNTI or P-RNTI,"
 * SPEC[TS 38.214 5.1.3.2]: "the xOverhead in PDSCH-ServingCellconfig is not configured (a value from 6, 12, or 18), the Noh is set to 0." */
uint32_t oai_row_re_per_prb_common(const struct gnb_pdsch_row *w)
{
    return mac_re_per_prb(w->num_symbols, mac_dmrs_symbols(w->dmrs), 0u);
}
uint32_t oai_dl_re_per_prb_common(const struct gnb_radio_cfg *r)
{
    const struct gnb_pdsch_row w = oai_dl_row(r);
    return oai_row_re_per_prb_common(&w);
}

/* The data row under DCI 1_1: the dedicated DM-RS pattern (TS 38.214
 * 5.1.6.2), so fewer or more DM-RS symbols than the pos2 the format 1_0
 * path assumes -- and a different N_RE per PRB for the TBS (5.1.3.2). */
static uint32_t oai_dl_re_per_prb_dedicated(const struct gnb_radio_cfg *r)
{
    const struct gnb_pdsch_row w = oai_dl_row(r);
    return mac_re_per_prb(w.num_symbols, mac_dmrs_symbols(w.dmrs_dedicated), r->dl_data_x_overhead);
}

uint32_t oai_sched_dl_re_per_prb(const struct gnb_cell_params *c, int dedicated)
{
    const struct gnb_radio_cfg *radio = c ? oai_radio_profile(c) : NULL;
    if (!radio) return 0u;
    return dedicated ? oai_dl_re_per_prb_dedicated(radio) : oai_dl_re_per_prb(radio);
}

/* Qm and R x 2048 of MCS m in MCS table `t` (mac_sched.h; generated from
 * TS 38.214 Tables 5.1.3.1-1 / 5.1.3.1-2). A reserved index keeps its Qm
 * and takes the rate of the table's last data MCS. */
uint16_t oai_mcs_r2048(uint8_t t, uint8_t m)
{
    const uint8_t max = mac_mcs_data_max(t);
    const struct mac_mcs_entry *e = mac_mcs_entry_tab(t, m > max ? max : m);
    return e ? e->rate_x2048 : 0u;
}
uint8_t oai_mcs_qm(uint8_t t, uint8_t m)
{
    const struct mac_mcs_entry *e = mac_mcs_entry_tab(t, m);
    return e ? e->qm : 0u;
}

/* The LDPC base graph of a transport block of tb_bytes at MCS index mcs
 * (TS 38.214 Table 5.1.3.1-1 gives R x 1024). TS 38.212 7.2.2 (DL-SCH)
 * and 6.2.2 (UL-SCH), the same rule: "if A <= 292, or if A <= 3824 and
 * R <= 0.67 , or if R <= 0.25 , LDPC base graph 2 is used; otherwise,
 * LDPC base graph 1 is used, where A is the payload size" - the
 * transport block size in bits. A retransmission keeps its block's graph
 * because it keeps the block's size and MCS. */
uint8_t oai_ldpc_base_graph(uint32_t tb_bytes, uint8_t t, uint8_t mcs)
{
    const uint64_t a = (uint64_t)tb_bytes * 8u, r2048 = oai_mcs_r2048(t, mcs);
    if (a <= 292u || (a <= 3824u && r2048 * 100u <= 67u * 2048u) || r2048 * 100u <= 25u * 2048u) return 2u;
    return 1u;
}
/* The P7 envelope writers (DL_TTI / UL_TTI / UL_DCI / TX_Data) are
 * GENERATED - see nfapi_msg_enc.h. Only the slot-building logic
 * lives here. */

/* -- shared DL building blocks (CORESET#0 / initial DL BWP) ---------- */

/* PDCCH PDU on CORESET#0 (Type0/1 common search space) with one DCI. */
/* CORESET#0 as the MIB describes it. TS 38.213 clause 13: "If during
 * cell search a UE determines from MIB that a CORESET for Type0-PDCCH
 * CSS set is present, as described in clause 4.1, the UE determines a
 * number of consecutive resource blocks and a number of consecutive
 * symbols for the CORESET of the Type0-PDCCH CSS set from
 * controlResourceSetZero in pdcch-ConfigSIB1, as described in Tables"
 * 13-1 to 13-10 -- keyed by the MIB's four-bit index and the
 * SS/PBCH-to-PDCCH subcarrier-spacing pair. NULL means the
 * index or the SCS pair is one this build has no table for, and the
 * caller must refuse rather than assume. */
static const struct mac_coreset0 *coreset0_geom(const struct gnb_cell_params *c)
{
    return mac_coreset0_lookup(c->coreset0_index,
                               c->ssb_scs_khz,
                               15u << c->scs_common,
                               c->coreset0_tables_40mhz, c->fr2);
}

/* The FAPI bitmap has one bit per six-RB frequency-domain group. Its
 * storage width comes from the generated FAPI schema; the number of set
 * bits comes from the locally generated CORESET#0 table. */
int coreset0_fill_frequency_resource(const struct gnb_cell_params *c,
                                             uint8_t *out, size_t out_len)
{
    const struct mac_coreset0 *g = coreset0_geom(c);
    if (!g || !out || out_len == 0u || (g->n_rb % 6u) != 0u)
        return -EINVAL;
    const unsigned groups = g->n_rb / 6u;
    if (groups > out_len * 8u) return -ERANGE;
    memset(out, 0, out_len);
    /* TS 38.331 6.3.2 frequencyDomainResources: "The first (left-most /
     * most significant) bit corresponds to the first RB group in the
     * BWP"; SCF 222.10 PDCCH PDU freqDomainResource carries the "45 bits
     * in the same representation as the RRC parameter" and, for CORESET
     * 0, "always ha[s] bit value 1 at start of bitmap". The OAI L1 reads
     * it that way (get_coreset_rballoc). Filling from the least
     * significant bit put a 24-RB CORESET#0 at RB groups 4..7: the L1
     * transmitted the SI-RNTI PDCCH on RBs 24..47 while the UE, per TS
     * 38.213 Table 13-4 (offset 0 from the SS/PBCH block), decoded RBs
     * 0..23 and never found SIB1. */
    for (unsigned group = 0; group < groups; group++)
        out[group / 8u] |= (uint8_t)(0x80u >> (group % 8u));
    return 0;
}
/* Symbols the CORESET spans. The PDCCH is transmitted over exactly
 * these, and the UE monitors exactly these. */
unsigned coreset0_symbols(const struct gnb_cell_params *c)
{
    const struct mac_coreset0 *g = coreset0_geom(c);
    return g ? g->n_symb : 0u;
}
unsigned oai_sched_coreset0_symbols(const struct gnb_cell_params *c) { return c ? coreset0_symbols(c) : 0u; }

/* CCEs. TS 38.211 7.3.2.2: "A control-channel element consists of 6
 * resource-element groups (REGs) where a resource-element group equals
 * one resource block during one OFDM symbol. Resource-element groups
 * within a control-resource set are numbered in increasing order in a
 * time-first manner, starting with 0 for the first OFDM symbol and the
 * lowest-numbered resource block in the control resource set." */
unsigned coreset0_cces(const struct gnb_cell_params *c)
{
    const struct mac_coreset0 *g = coreset0_geom(c);
    return g ? mac_coreset0_cces(g) : 0u;
}

/* Distinct CCE positions available to a common search space at
 * aggregation level L. TS 38.213 10.1: "A set of PDCCH candidates for a
 * UE to monitor is defined in terms of PDCCH search space sets. A
 * search space set can be a CSS set or a USS set." Here it is the
 * Type1 CSS, so the candidate hash runs with
 * Y = 0. For CORESET#0 at 48 PRBs that is 8 CCEs, and at L = 4 the four
 * candidates collapse onto two positions: 0 and 4. */
unsigned oai_sched_css_positions(unsigned n_cce, unsigned L, unsigned M,
                                 uint8_t *out, unsigned cap)
{
    if (L == 0u || M == 0u || n_cce < L || !out) return 0u;
    const unsigned blocks = n_cce / L;
    unsigned n = 0;
    for (unsigned m = 0; m < M; m++) {
        const unsigned pos = L * (((m * n_cce) / (L * M)) % blocks);
        unsigned k = 0;
        while (k < n && out[k] != pos) k++;
        if (k < n) continue;                 /* candidates m collapse onto one position */
        if (n >= cap) break;
        out[n++] = (uint8_t)pos;
    }
    /* Ascending, so the first free candidate is the lowest CCE. */
    for (unsigned i = 1; i < n; i++)
        for (unsigned j = i; j > 0 && out[j - 1] > out[j]; j--) {
            const uint8_t t = out[j]; out[j] = out[j - 1]; out[j - 1] = t;
        }
    return n;
}

unsigned oai_sched_dl_candidates(const struct gnb_cell_params *c, enum oai_ss ss,
                                 uint8_t *out, unsigned cap)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return 0u;
    const unsigned L = radio->common_pdcch_aggregation_level;
    unsigned M;
    if (ss == OAI_SS_TYPE0)
        /* TS 38.213 Table 10.1-1: CSS sets configured by searchSpaceSIB1
         * (and, per 10.1, the Type0A set): 4 candidates at L = 4, 2 at
         * L = 8, 1 at L = 16, none at other levels. */
        M = (L == 4u) ? 4u : (L == 8u) ? 2u : (L == 16u) ? 1u : 0u;
    else
        M = radio->common_pdcch_candidates;
    return oai_sched_css_positions(coreset0_cces(c), L, M, out, cap);
}

unsigned oai_sched_rar_slots_per_occasion(const struct gnb_cell_params *c)
{
    uint8_t pos[16];
    return oai_sched_dl_candidates(c, OAI_SS_COMMON, pos, sizeof(pos));
}

int dl_pdcch_coreset0_n(const struct gnb_cell_params *c,
                               const uint16_t *rnti, unsigned n, const uint8_t *cces,
                               const uint8_t dci_payload[][8],
                               uint8_t *out, uint32_t cap)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    const unsigned L = radio->common_pdcch_aggregation_level;
    if (n == 0u || !cces) return -ERANGE;
    for (unsigned i = 0; i < n; i++)
        if ((unsigned)cces[i] + L > coreset0_cces(c)) return -ERANGE;

    struct nfapi_pdcch_pdu p;
    memset(&p, 0, sizeof(p));
    p.bwp_size = c->coreset0_bwp_size;
    p.bwp_start = c->coreset0_bwp_start;
    p.scs = c->scs_common;
    p.start_symbol_index = radio->common_pdcch_start_symbol;
    p.duration_symbols = (uint8_t)coreset0_symbols(c);
    if (coreset0_fill_frequency_resource(c, p.freq_domain_resource,
                                          sizeof(p.freq_domain_resource)) != 0) return -EINVAL;
    p.cce_reg_mapping_type = 1;
    p.reg_bundle_size = 6;
    p.interleaver_size = 2;
    p.shift_index = c->phys_cell_id;
    /* One PDCCH PDU carries every RAR DCI of a slot: the PDU's DCI list
     * must hold the most RARs a slot sends. */
    _Static_assert(OAI_RAR_MAX_PER_SLOT <= sizeof(p.dci) / sizeof(p.dci[0]),
                   "a slot's RAR DCIs do not fit one PDCCH PDU");
    if (n > sizeof(p.dci) / sizeof(p.dci[0])) return -ERANGE;
    p.num_dci = (uint16_t)n;
    for (unsigned i = 0; i < n; i++) {
        p.dci[i].rnti = rnti[i];
        p.dci[i].scrambling_id = c->phys_cell_id;
        p.dci[i].aggregation_level =
            radio->common_pdcch_aggregation_level;
        /* Each DCI on the candidate the slot's plan gave it. */
        p.dci[i].cce_index = cces[i];
        p.dci[i].power_control_offset_ss =
            radio->common_pdcch_power_control_offset_ss;
        p.dci[i].payload_size_bits = radio->common_dci_payload_bits;
        memcpy(p.dci[i].payload, dci_payload[i], 8);
    }
    return nfapi_pdcch_pdu_encode(&p, /*prg_size=*/c->coreset0_bwp_size, out, cap);
}

/* One DCI on the CORESET#0 candidate starting at CCE cce: the slot's
 * plan hands out candidates from the search space the RNTI monitors
 * (oai_sched_dl_candidates), so two DCIs of one slot never share CCEs. */
int dl_pdcch_coreset0_cce(const struct gnb_cell_params *c, uint16_t rnti,
                                 const uint8_t dci_payload[8], uint8_t cce,
                                 uint8_t *out, uint32_t cap)
{
    return dl_pdcch_coreset0_n(c, &rnti, 1u, &cce, (const uint8_t (*)[8])dci_payload, out, cap);
}

/* -- the UE-specific search space (TS 38.213 10.1) ------------------- */

/* The DFT-s-OFDM part of a transform-precoded PUSCH PDU (SCF 222.10.00
 * Table 3.4.3.2-8). The DM-RS is the low-PAPR sequence of TS 38.211
 * 6.4.1.1.1.2 with neither group nor sequence hopping (none is
 * configured): group u = n_ID^RS mod 30, sequence v = 0, n_ID^RS the cell
 * identity - DMRS-UplinkConfig carries no nPUSCH-Identity.
 *
 * Its PT-RS, when PTRS-UplinkConfig carries transformPrecoderEnabled,
 * rides this part: the group pattern of TS 38.214 Table 6.2.3.2-1 for
 * the scheduled bandwidth. SCF's two fields are named for the RRC
 * parameters but carry the pattern: "ul-PTRS-SampleDensity ... Number of
 * PTRS groups" and "ul-PTRS-TimeDensityTransformPrecoding ... Number of
 * samples per PTRS group". */
void oai_pusch_dfts(const struct gnb_cell_params *c, struct nfapi_pusch_pdu *p,
                           const struct gnb_radio_cfg *radio, uint8_t ptrs_ue, uint16_t rb_size)
{
    p->pdu_bit_map |= 0x8u;
    p->pusch_identity = c->phys_cell_id;
    p->low_papr_group_number = (uint8_t)(c->phys_cell_id % 30u);
    p->low_papr_sequence_number = 0u;
    if (ptrs_ue) {
        const struct gnb_ptrs_tp t = gnb_ptrs_ul_tp(radio, rb_size);
        p->ul_ptrs_sample_density = t.present ? t.groups : 0u;
        p->ul_ptrs_time_density_transform_precoding = t.present ? t.samples : 0u;
    }
}

static _Thread_local uint8_t g_dl_ptrs_ue;
void oai_dl_ptrs_bind(int configured_ue) { g_dl_ptrs_ue = configured_ue ? 1u : 0u; }

/* The pdschPtrs part (SCF 222.10.00 Table 3.4.2.2-3) of a configured UE's
 * PDSCH: the PT-RS port goes with the lowest DM-RS port of the codeword with
 * the higher MCS (codeword 0 on a tie), TS 38.214 5.1.6.3; the codewords'
 * layers take the DM-RS ports in ascending order (codeword 0 first). */
static void oai_pdsch_ptrs(const struct gnb_radio_cfg *radio, struct nfapi_pdsch_pdu *p,
                           const uint8_t layers[2], uint8_t mcs_table)
{
    const uint8_t ue = g_dl_ptrs_ue;
    g_dl_ptrs_ue = 0u;
    if (!ue) return;
    /* SPEC[TS 38.214 5.1.6.3]: "the PT-RS antenna port is associated with the lowest indexed DM-RS antenna port among the DM-RS antenna ports assigned for the codeword with the higher MCS." */
    const uint8_t q = p->nr_of_codewords == 2u && p->cw[1].mcs_index > p->cw[0].mcs_index ? 1u : 0u;
    const struct gnb_ptrs pt = gnb_ptrs_dl(radio, p->cw[q].mcs_index, mcs_table, p->rb_size, p->nr_of_symbols);
    if (!pt.present) return;
    unsigned skip = q ? layers[0] : 0u, port = 0u;
    for (port = 0u; port < 16u; port++)
        if (p->dmrs_ports & (1u << port)) { if (skip == 0u) break; skip--; }
    if (port >= 16u) return;
    p->pdu_bitmap |= 0x1u;
    p->ptrs_port_index = (uint8_t)(1u << port);          /* bit 0: antenna port 1000 */
    p->ptrs_time_density = gnb_ptrs_time_code(pt.l);
    p->ptrs_freq_density = gnb_ptrs_freq_code(pt.k);
    p->ptrs_re_offset = radio->ptrs_dl_re_offset;
    p->n_epre_ratio_of_pdsch_to_ptrs = radio->ptrs_dl_epre_ratio;
}

int oai_ul_tp(const struct gnb_radio_cfg *r, int dci01)
{
    if (!r) return 0;
    const int msg3 = r->ul_transform_precoding == 0u;          /* FAPI: 0 enabled */
    if (!dci01 || r->pusch_transform_precoder == 0u) return msg3;
    return r->pusch_transform_precoder == 1u;
}

uint8_t oai_ul_mcs_table(const struct gnb_radio_cfg *r, int dci01, int tp, int dedicated)
{
    if (!r) return 0u;
    if (!tp) return dci01 ? r->pusch_mcs_table : 0u;
    if (dci01 && r->pusch_mcs_table_tp) return 1u;
    return dedicated && r->pusch_tp_pi2bpsk ? MAC_MCS_TABLE_TP_PI2 : MAC_MCS_TABLE_TP;
}

uint16_t oai_ul_tp_prbs(uint16_t n)
{
    for (uint16_t m = n; m > 0u; m--) {
        uint16_t x = m;
        while (x % 2u == 0u) x /= 2u;
        while (x % 3u == 0u) x /= 3u;
        while (x % 5u == 0u) x /= 5u;
        if (x == 1u) return m;
    }
    return 0u;
}

int oai_sched_uss_ready(const struct gnb_cell_params *c)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    return radio && radio->dci11_bits != 0u && radio->coreset1_n_cce != 0u;
}

/* Y_p,n for a USS: Y_p,n = (A_p * Y_p,n-1) mod D with Y_p,-1 = n_RNTI,
 * A_p = 39827 / 39829 / 39839 for p mod 3 = 0 / 1 / 2, D = 65537,
 * iterated over the slots of the frame up to n (TS 38.213 10.1). */
uint32_t oai_sched_uss_y(uint8_t coreset_id, uint16_t rnti, uint16_t slot)
{
    static const uint32_t A[3] = { 39827u, 39829u, 39839u };
    const uint32_t a = A[coreset_id % 3u];
    uint32_t y = rnti;
    for (unsigned n = 0; n <= slot; n++) y = (a * y) % 65537u;
    return y;
}

unsigned oai_sched_uss_candidates(const struct gnb_cell_params *c, uint16_t rnti,
                                  uint16_t slot, struct oai_uss_cand *out, unsigned cap)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || !out || radio->coreset1_n_cce == 0u || rnti == 0u) return 0u;
    const unsigned n_cce = radio->coreset1_n_cce;
    const uint32_t y = oai_sched_uss_y(radio->coreset1_id, rnti, slot);
    unsigned n = 0;
    /* The configured levels, the largest first: the plan takes the first
     * free candidate, so a UE gets the most robust level that fits. */
    const struct { uint8_t L, M; } lv[5] = {
        { 16u, radio->ss5_al16_candidates }, { 8u, radio->ss5_al8_candidates },
        { 4u, radio->ss5_al4_candidates }, { 2u, radio->ss5_al2_candidates },
        { 1u, radio->ss5_al1_candidates } };
    for (unsigned k = 0; k < 5u; k++) {
        const unsigned L = lv[k].L, M = lv[k].M;
        if (M == 0u || n_cce < L) continue;
        const unsigned blocks = n_cce / L;
        for (unsigned m = 0; m < M && n < cap; m++) {
            const unsigned pos = L * ((y + (m * n_cce) / (L * M)) % blocks);
            unsigned j = 0;
            while (j < n && !(out[j].L == L && out[j].cce == pos)) j++;
            if (j < n) continue;
            out[n].cce = (uint8_t)pos; out[n].L = (uint8_t)L; n++;
        }
    }
    return n;
}

/* PDCCH PDU on CORESET#1 for one DCI of the UE-specific search space. */
int dl_pdcch_coreset1_cce(const struct gnb_cell_params *c, uint16_t rnti,
                                 const uint8_t *dci_payload, uint8_t dci_bits,
                                 uint8_t cce, uint8_t L, uint8_t *out, uint32_t cap)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || radio->coreset1_n_cce == 0u) return -ENODATA;
    if ((unsigned)cce + L > radio->coreset1_n_cce) return -ERANGE;
    struct nfapi_pdcch_pdu p;
    memset(&p, 0, sizeof(p));
    /* CORESET#1 and the UE-specific search space live in the dedicated
     * downlink bandwidth part (TS 38.331 BWP-Downlink). */
    p.bwp_size = gnb_cell_dl_bwp_size(c);
    p.bwp_start = gnb_cell_dl_bwp_start(c);
    p.scs = c->scs_common;
    p.start_symbol_index = radio->ss5_first_symbol;
    p.duration_symbols = radio->coreset1_duration;
    /* frequencyDomainResources: TS 38.331 "the first (left-most / most
     * significant) bit corresponds to the first RB group in the BWP";
     * bit 44 of the 45-bit value is that first bit. */
    for (unsigned g = 0; g < 45u; g++)
        if (coreset1_has_group(radio, g))
            p.freq_domain_resource[g / 8u] |= (uint8_t)(0x80u >> (g % 8u));
    p.cce_reg_mapping_type = 0;        /* nonInterleaved (TS 38.211 7.3.2.2) */
    p.reg_bundle_size = 6;             /* non-interleaved: L = 6 */
    p.interleaver_size = 0;
    p.coreset_type = 1;
    p.shift_index = c->phys_cell_id;
    p.precoder_granularity = radio->coreset1_precoder_granularity;
    p.num_dci = 1;
    p.dci[0].rnti = rnti;
    p.dci[0].scrambling_id = c->phys_cell_id;   /* pdcch-DMRS-ScramblingID absent: PCI */
    p.dci[0].cce_index = cce;
    p.dci[0].aggregation_level = L;
    p.dci[0].power_control_offset_ss = radio->common_pdcch_power_control_offset_ss;
    p.dci[0].payload_size_bits = dci_bits;
    memcpy(p.dci[0].payload, dci_payload, 8);
    return nfapi_pdcch_pdu_encode(&p, /*prg_size=*/gnb_cell_dl_bwp_size(c), out, cap);
}

/* PDSCH PDU over the whole BWP: one codeword per sent block, the layers,
 * DM-RS ports and CDM groups of the antenna-port row the DCI names
 * (TS 38.212 Tables 7.3.1.2.2-1/2/3/4), on the DM-RS symbols of that
 * row's front-load length (TS 38.211 Tables 7.4.1.1.2-3/-4). */
int dl_pdsch_bwp(const struct gnb_cell_params *c, uint16_t rnti, uint16_t pdu_index,
                        uint16_t rb_start, uint16_t rb_size, uint8_t ra_type0, uint32_t rbg_bitmap,
                        const struct oai_dl_cw *cw, const uint32_t tbs[2], uint8_t *out, uint32_t cap)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    struct nfapi_pdsch_pdu p;
    memset(&p, 0, sizeof(p));
    p.resource_alloc = 1u;                /* type 1 unless the groups say otherwise */
    p.rnti = rnti;
    p.pdu_index = pdu_index;
    /* The block sits in the dedicated bandwidth part, and its frequency
     * assignment is relative to that part's first resource block. */
    p.bwp_size = gnb_cell_dl_bwp_size(c);
    p.bwp_start = gnb_cell_dl_bwp_start(c);
    p.scs = c->scs_common;
    uint8_t layers = 0, n = 0;
    for (uint8_t q = 0; q < 2u; q++) {
        if (!cw->send[q]) continue;
        /* "If only one transport block is enabled, then the enabled
         * transport block is always mapped to the first codeword"
         * (TS 38.214 5.1.3.2). */
        p.cw[n].target_code_rate = (uint16_t)(oai_mcs_r2048(cw->mcs_table, cw->mcs[q]) * 5u);
        p.cw[n].qam_mod_order = oai_mcs_qm(cw->mcs_table, cw->mcs[q]);
        p.cw[n].mcs_index = cw->mcs[q];
        p.cw[n].mcs_table = cw->mcs_table;     /* TS 38.214 5.1.3.1 */
        p.cw[n].rv_index = cw->rv[q];
        p.cw[n].tb_size = tbs[q];
        layers = (uint8_t)(layers + cw->layers[q]);
        n++;
    }
    if (n == 0u || layers == 0u) return -EINVAL;
    p.nr_of_codewords = n;
    p.data_scrambling_id = c->phys_cell_id;
    p.dl_dmrs_scrambling_id = c->phys_cell_id;
    p.nr_of_layers = layers;
    p.ref_point = 0;
    /* The dedicated DM-RS pattern (TS 38.214 5.1.6.2 for DCI 1_1) of the
     * row's front-load length; SCF dmrsConfigType 0 = type 1, 1 = type 2. */
    p.dl_dmrs_symb_pos = cw->dmrs_symb_pos;
    p.dmrs_config_type = (uint8_t)(radio->pdsch_dmrs_type == 2u ? 1u : 0u);
    p.num_dmrs_cdm_grps_no_data = cw->cdm_groups_no_data;
    p.dmrs_ports = cw->dmrs_ports;
    p.rb_start = rb_start;
    p.rb_size = rb_size;
    if (ra_type0) {
        /* Resource allocation type 0 (TS 38.214 5.1.2.2.1): the groups'
         * PRBs as the rbBitmap of VRBs (SCF 222 3.4.2.2); rb_start / rb_size
         * stay the first PRB and the count for the record. */
        p.resource_alloc = 0u;
        if (gnb_rbg_prb_bitmap(p.bwp_size, p.bwp_start, gnb_rbg_size(p.bwp_size, radio->pdsch_rbg_size), rbg_bitmap,
                               p.rb_bitmap) != rb_size)
            return -EINVAL;
    }
    p.start_symbol_index = oai_dl_row(radio).start_symbol;
    p.nr_of_symbols = oai_dl_row(radio).num_symbols;
    /* The PDU has one ldpcBaseGraph (SCF 222.10 maintenance v3) for its
     * codewords: the first codeword's. */
    p.ldpc_base_graph = oai_ldpc_base_graph(p.cw[0].tb_size, cw->mcs_table, p.cw[0].mcs_index);
    /* TS 38.212 5.4.2.1: TBS_LBRM assumes "the maximum number of layers
     * for one TB ... the minimum of X and 4", X = maxMIMO-Layers. */
    /* ... and Qm 8 when PDSCH-Config's mcs-Table is qam256 (TS 38.212 5.4.2.1). */
    p.tb_size_lbrm_bytes = mac_tbs_lbrm_bytes(gnb_cell_dl_bwp_size(c), radio->pdsch_mcs_table,
                                              cw->lbrm_layers ? cw->lbrm_layers : 1u);
    {
        uint8_t lay[2] = { 0u, 0u }, k = 0u;
        for (uint8_t q = 0; q < 2u; q++) if (cw->send[q]) lay[k++] = cw->layers[q];
        oai_pdsch_ptrs(radio, &p, lay, cw->mcs_table);
    }
    return nfapi_pdsch_pdu_encode(&p, /*prg_size=*/rb_size, out, cap);
}

/* PDSCH PDU for an RA/connected-mode DL-SCH TB on the initial DL BWP.
 * `row` (or the slot's bound row) supplies the symbol/DMRS shape; the
 * DCI 1_0 path is single-codeword and single-layer. */

int dl_pdsch_ra(const struct gnb_cell_params *c, uint16_t rnti, uint16_t pdu_index,
                       uint16_t rb_start, uint16_t rb_size, uint32_t tb_size,
                       uint8_t mcs, uint8_t rv, const struct gnb_pdsch_row *row,
                       uint8_t *out, uint32_t cap)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(0);
    if (!radio || layers == 0u) return -ENODATA;
    /* The row the DCI names (TS 38.214 5.1.2.1); NULL, the slot's bound row. */
    const struct gnb_pdsch_row w = row ? *row : oai_dl_row(radio);
    struct nfapi_pdsch_pdu p;
    memset(&p, 0, sizeof(p));
    p.resource_alloc = 1u;                /* type 1 unless the groups say otherwise */
    p.rnti = rnti;
    p.pdu_index = pdu_index;
    p.bwp_size = c->coreset0_bwp_size;
    p.bwp_start = c->coreset0_bwp_start;
    p.scs = c->scs_common;
    p.nr_of_codewords = 1;
    p.cw[0].target_code_rate = (uint16_t)(oai_mcs_r2048(0u, mcs) * 5u);
    p.cw[0].qam_mod_order = oai_mcs_qm(0u, mcs);
    p.cw[0].mcs_index = mcs;
    p.cw[0].rv_index = rv;
    p.cw[0].tb_size = tb_size;
    /* Data + DL DMRS scrambling default to the PCI (TS 38.211). */
    p.data_scrambling_id = c->phys_cell_id;
    p.dl_dmrs_scrambling_id = c->phys_cell_id;
    p.nr_of_layers = layers;
    p.ref_point = 0;
    p.dl_dmrs_symb_pos = w.dmrs;
    p.num_dmrs_cdm_grps_no_data = radio->dl_data_num_dmrs_cdm_groups;
    p.dmrs_ports = 0x0001;
    p.rb_start = rb_start;
    p.rb_size = rb_size;
    p.start_symbol_index = w.start_symbol;
    p.nr_of_symbols = w.num_symbols;
    /* The PDU has one ldpcBaseGraph (SCF 222.10 maintenance v3) for its
     * codewords: the first codeword's. */
    p.ldpc_base_graph = oai_ldpc_base_graph(p.cw[0].tb_size, 0u, p.cw[0].mcs_index);
    p.tb_size_lbrm_bytes =
        mac_tbs_lbrm_bytes(c->dl_grid_size, /*mcs_table=*/0, layers);
    {
        const uint8_t lay[2] = { layers, 0u };
        oai_pdsch_ptrs(radio, &p, lay, 0u);         /* DCI 1_0: Table 5.1.3.1-1 */
    }
    return nfapi_pdsch_pdu_encode(&p, /*prg_size=*/rb_size, out, cap);
}
