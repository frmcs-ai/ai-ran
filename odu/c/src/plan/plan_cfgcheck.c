/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_cfgcheck.c - the radio profile's timing against the cell's TDD
 * slot map, checked as a whole before a plan runs on them. Each value
 * below is valid on its own (gnb_radio_cfg_check, gnb_cell); together
 * with the pattern they can still describe a cell that admits no UE or
 * never schedules one direction. Every finding is logged with the field
 * and the clause; plan_init refuses to run on any (PLAN_CFG_BAD_TIMING).
 */
#include "sched/gnb_cell_store.h"
#include "nfapi/nfapi_dci.h"
#include "sched/gnb_rbg.h"
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "mac/mac_coreset0.h"
#include "mac/mac_tbs.h"
#include "nfapi/nfapi_dci.h"
#include "nfapi/nfapi_msg_enc.h"
#include "mac/mac_msg3_time.h"
#include "mac/mac_prach_cfg.h"
#include "plan/plan_emit.h"
#include <errno.h>

/* SFN values one PRACH configuration can distinguish: n_f mod x = y with
 * x of TS 38.211 Table 6.3.3.2-3 at most 16. */
#define CHK_SFN_SPAN 16u

/* The CCEs a set of candidates takes (L each, at distinct positions),
 * added to `taken` (one bit per CCE of the CORESET, first 64). */
static void mark_cces(uint64_t *taken, const uint8_t *pos, unsigned n, unsigned L)
{
    for (unsigned i = 0; i < n; i++)
        for (unsigned k = 0; k < L && pos[i] + k < 64u; k++) *taken |= 1ull << (pos[i] + k);
}

/* What a UE monitors in a slot, against what it can (TS 38.213 10.1):
 * the PDCCH candidates, and the non-overlapped CCEs - CCEs of candidates
 * in different CORESETs or with different first symbols count apart.
 * SPEC[TS 38.213 10.1]: "CCEs for PDCCH candidates are non-overlapped if they correspond to"
 * SPEC[TS 38.213 10.1]: "Table 10.1-2 provides the maximum number of monitored PDCCH candidates,"
 * The sets: the Type0-PDCCH CSS in a SIB1 occasion (Table 10.1-1 at the
 * common aggregation level), the common set on CORESET#0 in every slot,
 * and the UE-specific SS#5 on CORESET#1 (its levels' CCEs, bounded by the
 * CORESET: where the hash puts them depends on the C-RNTI). A PCell's
 * UE-specific sets may overflow and the UE then drops the last ones
 * (10.1); this gNB does not configure an overflow instead of mirroring
 * the drop. Tables 10.1-2 / 10.1-3, per slot, mu 0..3. */
static int pdcch_over_limit(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, int sib1_slot,
                            uint8_t sib1_first_symbol, unsigned *cand_out, unsigned *cce_out)
{
    static const uint8_t max_cand[4] = { 44u, 36u, 22u, 20u };   /* Table 10.1-2 */
    static const uint8_t max_cce[4]  = { 56u, 56u, 48u, 32u };   /* Table 10.1-3 */
    const struct mac_coreset0 *g = mac_coreset0_lookup(c->coreset0_index, c->ssb_scs_khz, 15u << c->scs_common, c->coreset0_tables_40mhz, c->fr2);
    const unsigned n_cce0 = g ? mac_coreset0_cces(g) : 0u, L = r->common_pdcch_aggregation_level;
    /* Table 10.1-1: 4 candidates at L = 4, 2 at 8, 1 at 16. */
    const unsigned m0 = (L == 4u) ? 4u : (L == 8u) ? 2u : (L == 16u) ? 1u : 0u;
    uint8_t pc[16], p0[16];
    const unsigned nc = oai_sched_css_positions(n_cce0, L, r->common_pdcch_candidates, pc, sizeof(pc));
    const unsigned n0 = sib1_slot ? oai_sched_css_positions(n_cce0, L, m0, p0, sizeof(p0)) : 0u;
    unsigned cand = r->common_pdcch_candidates + (sib1_slot ? m0 : 0u), cce = 0;
    uint64_t common = 0, type0 = 0;
    mark_cces(&common, pc, nc, L);
    mark_cces(&type0, p0, n0, L);
    if (sib1_slot && sib1_first_symbol == r->common_pdcch_start_symbol) common |= type0, type0 = 0;
    cce += (unsigned)__builtin_popcountll(common) + (unsigned)__builtin_popcountll(type0);
    if (r->dci11_bits) {
        cand += r->ss5_al1_candidates + r->ss5_al2_candidates + r->ss5_al4_candidates +
                r->ss5_al8_candidates + r->ss5_al16_candidates;
        const unsigned uss = 1u * r->ss5_al1_candidates + 2u * r->ss5_al2_candidates + 4u * r->ss5_al4_candidates +
                             8u * r->ss5_al8_candidates + 16u * r->ss5_al16_candidates;
        cce += uss < r->coreset1_n_cce ? uss : r->coreset1_n_cce;
    }
    *cand_out = cand; *cce_out = cce;
    const unsigned mu = c->scs_common < 4u ? c->scs_common : 3u;
    return cand > max_cand[mu] || cce > max_cce[mu];
}

static uint64_t gcd64(uint64_t a, uint64_t b)
{
    while (b) { const uint64_t t = a % b; a = b; b = t; }
    return a;
}

/* Every occasion (abs slot = offset mod period) of a periodic resource,
 * over one common period of the resource and the frame, satisfies ok(). */
static int every_occasion(const struct gnb_cell_params *c, uint16_t spf, uint32_t period, uint32_t offset,
                          int (*ok)(const struct gnb_cell_params *, const void *, uint16_t), const void *arg,
                          uint16_t *bad_slot)
{
    const uint64_t span = (uint64_t)period / gcd64(period, spf) * spf;
    for (uint64_t a = offset; a < span; a += period)
        if (!ok(c, arg, (uint16_t)(a % spf))) { *bad_slot = (uint16_t)(a % spf); return 0; }
    return 1;
}

static int ok_ul(const struct gnb_cell_params *c, const void *arg, uint16_t slot)
{
    (void)arg;
    return gnb_slot_is_ul(c, slot);
}

static int ok_csi_rs(const struct gnb_cell_params *c, const void *arg, uint16_t slot)
{
    const struct gnb_radio_cfg *r = arg;
    const enum gnb_slot_dir d = gnb_slot_direction(c, slot);
    return d == GNB_SLOT_DL || (d == GNB_SLOT_FLEXIBLE && r->csi_rs_symbol < gnb_slot_dl_symbols(c, slot));
}

/* ---- the findings ---------------------------------------------------
 *
 * What every finding is asked about: the structures, and what
 * plan_cfg_findings derives from them once. A non-terrestrial cell's
 * offsets in its slots (TS 38.213 4.2): every uplink reach below is
 * 2^mu K_offset,cell later, the RAR window k_mac later. The plan's slot
 * ring holds slot_advance + the longest reach; a K_offset that carries a
 * booking past it is refused here rather than dropped at run time. */
struct plan_cfg_in {
    const struct gnb_cell_params *c;
    const struct gnb_radio_cfg *r;
    const struct gnb_sched_policy *pol;
    uint8_t slot_advance;
    uint16_t spf;
    uint32_t koff, kmac;
};

/* One function per finding, listed in k_plan_cfg_checks (below) in
 * the order they are reported in: each returns its PLAN_CFG_F_ flag when
 * the finding applies (having logged it) and 0 when it does not. */

/* SPEC[TS 38.212 7.3.1.2.2]: "HARQ process number - 5 bits if higher layer parameter harq-ProcessNumberSizeDCI-1-1 or harq-"
 * ... otherwise 4: the field names every configured process. */
static unsigned find_harq_bits(const struct plan_cfg_in *k)
{
    const struct gnb_radio_cfg *r = k->r;
    if (gnb_capacity_harq_processes() > (1u << r->dci_harq_bits)) {
        GNB_ERROR("config-timing", "%u HARQ processes, a DCI process number field of %u bits names %u (TS 38.212 7.3.1.2.2)",
                  gnb_capacity_harq_processes(), (unsigned)r->dci_harq_bits, 1u << r->dci_harq_bits);
        return PLAN_CFG_F_HARQ_BITS;
    }
    return 0u;
}

static unsigned find_ntn_horizon(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    if ((uint32_t)k->slot_advance + 40u + k->koff > PLAN_RING) {
        GNB_ERROR("config-timing", "cellSpecificKoffset %u is %u slots at this numerology: with a slot advance of %u the "
                  "bookings reach past the plan's ring of %u slots (build ODU_BUILD_PLAN_RING deeper)",
                  (unsigned)c->ntn_koffset_cell, (unsigned)k->koff, (unsigned)k->slot_advance, (unsigned)PLAN_RING);
        return PLAN_CFG_F_NTN_HORIZON;
    }
    return 0u;
}

/* The DCI sizes the UE monitors for: the common size is the one
 * CORESET#0's resource blocks give DCI format 1_0 in a common search
 * space (TS 38.212 7.3.1.2.1: the fixed fields plus the frequency
 * domain resource assignment of N_RB^CORESET0). */
static unsigned find_common_dci_size(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    const unsigned want = 28u + nfapi_dci_fsize(c->coreset0_bwp_size);
    if (r->common_dci_payload_bits != want) {
        GNB_ERROR("plan-config-dci-size", "the common DCI payload is %u bits, CORESET#0's %u resource blocks "
                  "give %u (TS 38.212 7.3.1.2.1)", (unsigned)r->common_dci_payload_bits,
                  (unsigned)c->coreset0_bwp_size, want);
        return PLAN_CFG_F_GRID;
    }
    return 0u;
}

/* The profile's resources inside the slot, CORESET#0 and the carrier:
 * without that no PDU of theirs is built, and the cell would start
 * and then emit nothing. */
static unsigned find_grid(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const char *why = oai_radio_cell_misfit(c, k->r);
    if (why) {
        GNB_ERROR("plan-config-grid", "the radio profile does not fit the cell (%u DL / %u UL RBs, CORESET#0 %u RBs): %s",
                  (unsigned)c->dl_grid_size, (unsigned)c->ul_grid_size, (unsigned)c->coreset0_bwp_size, why);
        return PLAN_CFG_F_GRID;
    }
    return 0u;
}

/* A cell needs a slot of each direction. TS 38.213 11.1: "A slot
 * format includes downlink symbols, uplink symbols, and flexible
 * symbols." When this applies nothing below can hold: the table stops
 * at it. */
static unsigned find_directions(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    unsigned n_dl = 0, n_ul = 0;
    for (uint16_t s = 0; s < k->spf; s++) { n_dl += gnb_slot_is_dl(c, s) ? 1u : 0u; n_ul += gnb_slot_is_ul(c, s) ? 1u : 0u; }
    if (n_dl == 0u || n_ul == 0u) {
        GNB_ERROR("config-timing", "the slot map has %u downlink and %u uplink slots per frame: a cell needs both",
                  n_dl, n_ul);
        return PLAN_CFG_F_DIRECTIONS;
    }
    return 0u;
}

/* Msg4 (TS 38.213 8.3) goes out in a downlink slot from which a DCI
 * format 1_0 k1 (1..8, TS 38.213 9.2.3) at or above the UE processing
 * floor lands its HARQ-ACK in an uplink slot: some downlink slot must. */
static unsigned find_msg4_ack_slot(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const uint16_t spf = k->spf;
    const uint8_t floor = k->pol->peer_min_k1_slots ? k->pol->peer_min_k1_slots : 1u;
    int reach = 0;
    for (uint16_t d = 0; d < spf && !reach; d++) {
        if (!gnb_slot_is_dl(c, d)) continue;
        for (uint8_t kk = floor; kk <= 8u && !reach; kk++) reach = gnb_slot_is_ul(c, (uint16_t)((d + kk + k->koff) % spf));
    }
    if (!reach) {
        GNB_ERROR("config-timing", "from no downlink slot does a DCI format 1_0 k1 of %u..8 reach an uplink slot: "
                  "no Msg4 HARQ-ACK has a PUCCH (TS 38.213 9.2.3)", (unsigned)floor);
        return PLAN_CFG_F_MSG4_ACK_SLOT;
    }
    return 0u;
}

/* Msg3: slot n + K2 + delta from the RAR's downlink slot (TS 38.214
 * 6.1.2.1, Table 6.1.2.1.1-5), on some PUSCH row: from some downlink
 * slot one must reach an uplink slot. */
static unsigned find_msg3_reach(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    uint8_t row = 0, k2 = 0;
    const uint8_t delta = mac_msg3_delta(c->scs_common);
    int reach = 0;
    for (uint16_t d = 0; d < k->spf && !reach && delta; d++)
        reach = gnb_slot_is_dl(c, d) &&
                gnb_slot_pick_pusch_row(c, r->pusch_tda_k2, r->pusch_tda_count, d, (uint16_t)(delta + k->koff), &row, &k2) >= 0;
    if (!reach) {
        GNB_ERROR("config-timing", "from no downlink slot does a PUSCH row's K2 + delta %u reach an uplink slot: "
                  "Msg3 has nowhere to go (TS 38.214 6.1.2.1)", (unsigned)delta);
        return PLAN_CFG_F_MSG3_REACH;
    }
    return 0u;
}

/* Msg3's PRBs: the first Msg3 of a slot (the configured start and
 * size) must be one the RAR grant's frequency field names (TS 38.213
 * 8.3, oai_sched_msg3_fdra); otherwise no preamble is answered. */
static unsigned find_msg3_fdra(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_sched_policy *pol = k->pol;
    if (oai_sched_msg3_fdra(c->ul_grid_size, pol->msg3_rb_start, pol->msg3_rb_size, NULL) != 0) {
        GNB_ERROR("config-msg3", "a Msg3 of %u RBs from RB %u on %u RBs: the RAR grant's frequency field cannot name it "
                  "(TS 38.213 8.3)", (unsigned)pol->msg3_rb_size, (unsigned)pol->msg3_rb_start, (unsigned)c->ul_grid_size);
        return PLAN_CFG_F_MSG3_FDRA;
    }
    return 0u;
}

/* PDCCH monitoring: every slot within the limits of TS 38.213
 * Tables 10.1-2 and 10.1-3 - an ordinary slot, and the SIB1 occasion
 * of each transmitted SS/PBCH block. */
static unsigned find_pdcch_limit(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    unsigned cand = 0, cce = 0;
    int over = pdcch_over_limit(c, r, 0, 0u, &cand, &cce);
    for (unsigned j = 0; j < r->ssb_count && j < GNB_RADIO_MAX_SSB && !over; j++)
        over = pdcch_over_limit(c, r, 1, r->sib1_pdcch_first_symbol[j], &cand, &cce);
    if (over) {
        GNB_ERROR("config-pdcch", "a slot's search spaces take %u PDCCH candidates and %u non-overlapped CCEs, more "
                  "than a UE monitors at mu %u (TS 38.213 Tables 10.1-2, 10.1-3)", cand, cce, (unsigned)c->scs_common);
        return PLAN_CFG_F_PDCCH_LIMIT;
    }
    return 0u;
}

/* The PHY's per-slot capability bounds what one slot's messages must
 * carry: the PDSCH transport blocks of a TX_Data.request the plan
 * assembles, the PUSCH PDUs of an UL_TTI.request the PNF groups. */
static unsigned find_slot_pdus(const struct plan_cfg_in *k)
{
    const struct gnb_sched_policy *pol = k->pol;
    if (pol->max_ues_per_slot_dl > PLAN_MAX_TB || pol->max_ues_per_slot_ul > NFAPI_MSG_MAX_PUSCH_PDUS) {
        GNB_ERROR("config-slot-pdus", "max_ues_per_slot_dl %u / max_ues_per_slot_ul %u: a slot carries at most %u transport "
                  "blocks and %u PUSCH PDUs", (unsigned)pol->max_ues_per_slot_dl, (unsigned)pol->max_ues_per_slot_ul,
                  (unsigned)PLAN_MAX_TB, (unsigned)NFAPI_MSG_MAX_PUSCH_PDUS);
        return PLAN_CFG_F_SLOT_PDUS;
    }
    return 0u;
}

/* ... and its PUCCHs (policy max_pucchs_per_slot) beside its PUSCHs and
 * the PRACH have to fit one UL_TTI.request: its PDU count and bytes -
 * the PDUs' encoded sizes, a PUSCH with every optional part. */
static unsigned find_ul_tti_size(const struct plan_cfg_in *k)
{
    const struct gnb_sched_policy *pol = k->pol;
    uint32_t n = 0u;
    const uint32_t bytes = oai_ul_tti_bytes(pol->max_pucchs_per_slot, pol->max_ues_per_slot_ul, &n);
    if (bytes == 0u || n > NFAPI_MSG_MAX_PDUS || bytes > NFAPI_MSG_BUF_BYTES) {
        GNB_ERROR("config-slot-pdus", "max_pucchs_per_slot %u and max_ues_per_slot_ul %u: an UL_TTI.request of %u PDUs "
                  "and %u bytes, over %u PDUs or %u bytes", (unsigned)pol->max_pucchs_per_slot,
                  (unsigned)pol->max_ues_per_slot_ul, (unsigned)n, (unsigned)bytes, (unsigned)NFAPI_MSG_MAX_PDUS,
                  (unsigned)NFAPI_MSG_BUF_BYTES);
        return PLAN_CFG_F_SLOT_PDUS;
    }
    return 0u;
}

/* The largest transport block the configured cell can carry in a HARQ
 * process - TBS_LBRM (TS 38.212 5.4.2.1): n_PRB,LBRM of the carrier, the
 * table's highest modulation, min(layers, 4) per codeword, both codewords
 * above four layers - must fit the build's HARQ store, and a downlink one
 * the slot's TX_Data arena; otherwise every larger block is shrunk to the
 * store and the cell's peak is the build's, not the configuration's.
 * SPEC[TS 38.212 5.4.2.1]: "maximum coding rate of 948/1024;" */
static unsigned find_tb_store(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    const struct gnb_sched_policy *pol = k->pol;
    const uint8_t dl_l = pol->dl_max_layers ? pol->dl_max_layers : 1u, ul_l = pol->ul_max_layers ? pol->ul_max_layers : 1u;
    const uint32_t dl = mac_tbs_lbrm_bytes(c->dl_grid_size, r->pdsch_mcs_table, (uint8_t)(dl_l > 4u ? 4u : dl_l)) / 8u *
                        (dl_l > 4u ? 2u : 1u);
    const uint32_t ul = mac_tbs_lbrm_bytes(c->ul_grid_size, r->pusch_mcs_table, (uint8_t)(ul_l > 4u ? 4u : ul_l)) / 8u;
    if (dl > GNB_HARQ_TB_CAPACITY_BYTES || ul > GNB_HARQ_TB_CAPACITY_BYTES || dl > PLAN_ARENA_BYTES) {
        GNB_WARN("config-tb-store", "the cell's largest transport blocks, %u bytes downlink (%u layers) and %u uplink "
                  "(%u layers, TBS_LBRM, TS 38.212 5.4.2.1), exceed the build's HARQ store of %u bytes or slot arena of "
                  "%u: build with ODU_BUILD_HARQ_TB_BYTES and ODU_BUILD_RING_SLOT_BYTES that hold them",
                  (unsigned)dl, (unsigned)dl_l, (unsigned)ul, (unsigned)ul_l, (unsigned)GNB_HARQ_TB_CAPACITY_BYTES,
                  (unsigned)PLAN_ARENA_BYTES);
        return PLAN_CFG_F_TB_STORE;
    }
    return 0u;
}

/* The keep-alive Timing Advance Command goes out the margin before the
 * timeAlignmentTimer runs out (TS 38.321 5.2), so the margin has to fall
 * inside the timer (a frame is 10 ms, TS 38.211 4.3.1). */
static unsigned find_ta_keepalive(const struct plan_cfg_in *k)
{
    const struct gnb_radio_cfg *r = k->r;
    const struct gnb_sched_policy *pol = k->pol;
    if (r->time_alignment_timer_ms && (uint32_t)pol->ta_keepalive_margin_frames * 10u >= r->time_alignment_timer_ms) {
        GNB_ERROR("config-ta-keepalive", "a keep-alive margin of %u frames is not inside timeAlignmentTimer %u ms",
                  (unsigned)pol->ta_keepalive_margin_frames, (unsigned)r->time_alignment_timer_ms);
        return PLAN_CFG_F_TA_KEEPALIVE;
    }
    return 0u;
}

/* The Type-1 HARQ-ACK codebook (TS 38.213 9.1.2.1). A UE that
 * indicates a capability for more than one unicast PDSCH per slot
 * counts an occasion per group of rows ("Set m to the smallest last
 * OFDM symbol index, as determined by the SLIV, among all rows of
 * R"), one without it one per slot: the scheduler cannot tell them
 * apart, so the rows must group into one occasion in every slot. And
 * each uplink slot's codebook, O_ACK = M_A,c x the bits per occasion,
 * must fit the format-2 PUCCH with the SR bits (9.2.5.2) - the size
 * does not depend on the PDSCHs sent. Two findings, both of a
 * semi-static (Type-1) codebook only. */
static unsigned find_type1_rows(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    if (r->pdsch_harq_ack_codebook == 0u) {
        for (uint16_t s = 0; s < k->spf; s++) {
            const unsigned g = gnb_type1_slot_groups(c, r, s);
            if (g > 1u) {
                GNB_ERROR("config-type1-rows", "slot %u: the PDSCH rows give a UE that receives more than one PDSCH "
                          "per slot %u Type-1 occasions, a UE that does not one (TS 38.213 9.1.2.1)", (unsigned)s, g);
                return PLAN_CFG_F_TYPE1_ROWS;
            }
        }
    }
    return 0u;
}

static unsigned find_type1_size(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    if (r->pdsch_harq_ack_codebook == 0u) {
        const unsigned f2 = gnb_pucch_set1_max_uci_bits(r);  /* format 2, 3 or 4, as configured */
        const unsigned cap = f2 > r->sr_uci_bits ? f2 - r->sr_uci_bits : 0u;
        for (uint16_t s = 0; s < k->spf; s++) {
            struct gnb_type1_cb cb;
            if (!gnb_slot_is_ul(c, s) || gnb_type1_occasions(c, r, s, (uint16_t)k->koff, &cb) != 0) continue;
            const unsigned o_ack = cb.n_occ * gnb_type1_bits_per_occasion(r);
            if (o_ack > 2u && o_ack > cap) {
                GNB_ERROR("config-type1-size", "uplink slot %u: the Type-1 codebook of %u occasions takes %u HARQ-ACK "
                          "bits, the format-%u PUCCH of set 1 holds %u with the SR (TS 38.213 9.1.2.1, 9.2.5.2)",
                          (unsigned)s, (unsigned)cb.n_occ, o_ack, (unsigned)r->pucch_csi_format, cap);
                return PLAN_CFG_F_TYPE1_SIZE;
            }
        }
    }
    return 0u;
}

/* The UE-specific DCIs: the fields the profile names, at their widths,
 * must fit the payload size it names (TS 38.212 7.3.1.2.2 / 7.3.1.1.2:
 * the size is the sum of the fields, padded to the common alignment).
 * The encoders are run once with every field at zero: a profile whose
 * widths exceed its size produced a payload with the fields shifted,
 * which the UE read as other values. */
static unsigned find_dci_size(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    if (r->dci11_bits != 0u) {
        uint8_t dci[8];
        const uint8_t f11 = gnb_dci_fdra_bits(gnb_cell_dl_bwp_size(c), gnb_cell_dl_bwp_start(c),
                                              r->pdsch_resource_allocation, r->pdsch_rbg_size);
        const uint8_t f01 = gnb_dci_fdra_bits(gnb_cell_ul_bwp_size_of(c, 0u), gnb_cell_ul_bwp_start_of(c, 0u),
                                              r->pusch_resource_allocation, r->pusch_rbg_size);
        const int n11 = nfapi_dci_1_1(0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u,
                                      0u, f11, r->dci11_tda_bits, 0u, 0u, 0u, 0u, r->dci11_tb2_bits,
                                      r->dci_harq_bits, r->dci11_dai_bits, r->dci11_k1_bits, r->dci11_ap_bits,
                                      0u, r->dci11_bits, dci);
        const int n01 = nfapi_dci_0_1(0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 0u, 1u,
                                      r->dci01_bwp_bits, f01, r->dci01_tda_bits, r->dci01_fh_bits,
                                      r->dci_harq_bits, r->dci01_dai_bits, r->dci01_sri_bits, r->dci01_prec_bits,
                                      r->dci01_ap_bits, r->dci01_csi_bits, r->dci01_ptrs_dmrs_bits,
                                      r->dci01_dmrs_bits, r->dci01_bits, dci);
        if (f11 == 0u || f01 == 0u || n11 < 0 || n01 < 0) {
            GNB_ERROR("config-dci-size", "the DCI 1_1 / 0_1 fields of the profile do not fit their payload sizes "
                      "(%u / %u bits; frequency fields %u / %u bits, TS 38.212 7.3.1)",
                      (unsigned)r->dci11_bits, (unsigned)r->dci01_bits, (unsigned)f11, (unsigned)f01);
            return PLAN_CFG_F_DCI_SIZE;
        }
    }
    return 0u;
}

/* Uplink data: from some downlink slot a PUSCH row's K2 reaches an
 * uplink slot (TS 38.214 6.1.2.1). Uplink slots no downlink slot
 * reaches are never used. */
static unsigned find_ul_grant_reach(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    const uint16_t spf = k->spf;
    uint16_t reached = 0u; uint8_t hit[GNB_MAX_SLOTS_PER_FRAME] = {0};
    for (uint16_t s = 0; s < spf; s++) {
        if (!gnb_slot_is_dl(c, s)) continue;
        uint8_t row = 0, k2 = 0;
        const int ps = gnb_slot_pick_pusch_row(c, r->pusch_tda_k2, r->pusch_tda_count, s, (uint16_t)k->koff, &row, &k2);
        if (ps >= 0 && (unsigned)ps < GNB_MAX_SLOTS_PER_FRAME && !hit[ps]) { hit[ps] = 1u; reached++; }
    }
    if (reached == 0u) {
        GNB_ERROR("config-timing", "no downlink slot reaches an uplink slot through the PUSCH rows' K2: "
                  "no uplink data can be granted (TS 38.214 6.1.2.1)");
        return PLAN_CFG_F_UL_GRANT_REACH;
    }
    for (uint16_t s = 0; s < spf; s++)
        if (gnb_slot_is_ul(c, s) && !hit[s])
            GNB_WARN("config-timing-unused", "uplink slot %u: no downlink slot reaches it through the "
                     "PUSCH rows' K2 - it carries no PUSCH", (unsigned)s);
    return 0u;
}

/* Downlink data: from a PDSCH slot some k1 of dl-DataToUL-ACK, at least
 * the UE's processing floor, reaches an uplink slot (TS 38.213 9.2.3). */
static unsigned find_harq_ack_reach(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    const uint16_t spf = k->spf;
    const uint8_t floor = k->pol->peer_min_k1_slots ? k->pol->peer_min_k1_slots : 1u;
    unsigned ackable = 0;
    for (uint16_t s = 0; s < spf; s++) {
        if (!plan_cell_carries_pdsch(c, r, s)) continue;
        int ok = 0;
        for (unsigned kk = 0; kk < r->dl_data_to_ul_ack_count && !ok; kk++)
            ok = r->dl_data_to_ul_ack[kk] >= floor && gnb_slot_is_ul(c, (uint16_t)((s + r->dl_data_to_ul_ack[kk] + k->koff) % spf));
        if (ok) ackable++;
        else GNB_WARN("config-timing-unused", "PDSCH slot %u: no k1 of dl-DataToUL-ACK at or above %u reaches an "
                      "uplink slot - it carries no PDSCH of a dedicated UE", (unsigned)s, (unsigned)floor);
    }
    if (ackable == 0u) {
        GNB_ERROR("config-timing", "no PDSCH slot reaches an uplink slot through dl-DataToUL-ACK (k1 >= %u): "
                  "no downlink data can be acknowledged (TS 38.213 9.2.3)", (unsigned)floor);
        return PLAN_CFG_F_HARQ_ACK_REACH;
    }
    return 0u;
}

/* Aperiodic SRS: slot n + slotOffset after the DCI 0_1 that triggers it
 * (TS 38.214 6.2.1), in an uplink slot and clear of that grant's own
 * PUSCH symbols. When no uplink-grant slot allows it no SRS is ever
 * armed and the uplink rank and precoder are never measured - the cell
 * still works, so this is a warning (never a finding). */
static unsigned find_srs_aperiodic(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    const uint16_t spf = k->spf;
    if (r->srs_nrof_ports && r->srs_bandwidth_size && r->srs_resource_type == 0u) {
        const uint16_t srs_sym = gnb_sym_mask(r->srs_l0, r->srs_nrof_symbols);
        const uint16_t data_sym = gnb_sym_mask(r->ul_data_start_symbol, r->ul_data_num_symbols);
        unsigned armable = 0;
        for (uint16_t d = 0; d < spf; d++) {
            if (!gnb_slot_is_dl(c, d)) continue;
            uint8_t row = 0, k2 = 0;
            const int ps = gnb_slot_pick_pusch_row(c, r->pusch_tda_k2, r->pusch_tda_count, d, 0u, &row, &k2);
            if (ps < 0) continue;
            const uint16_t ss = (uint16_t)((d + r->srs_slot_offset) % spf);
            if (gnb_slot_is_ul(c, ss) && !(ss == (uint16_t)ps && (srs_sym & data_sym))) armable++;
        }
        if (armable == 0u)
            GNB_WARN("config-timing-unused", "aperiodic SRS slotOffset %u: from every uplink-grant slot it lands off the "
                     "uplink slots or on that grant's own PUSCH - no SRS is armed (TS 38.214 6.2.1)",
                     (unsigned)r->srs_slot_offset);
    }
    return 0u;
}

/* The UE sends SR and the periodic CSI report on PUCCH at its occasions
 * (TS 38.213 9.2.4, TS 38.214 5.2.1.4): in uplink slots. */
static unsigned find_sr_slot(const struct plan_cfg_in *k)
{
    const struct gnb_radio_cfg *r = k->r;
    if (r->sr_period_slots) {
        uint16_t bad = 0;
        if (!every_occasion(k->c, k->spf, r->sr_period_slots, r->sr_offset_slots, ok_ul, NULL, &bad)) {
            GNB_ERROR("config-timing", "SR occasion (period %u, offset %u) in slot %u, not an uplink slot (TS 38.213 9.2.4)",
                      (unsigned)r->sr_period_slots, (unsigned)r->sr_offset_slots, (unsigned)bad);
            return PLAN_CFG_F_SR_SLOT;
        }
    }
    return 0u;
}

static unsigned find_csi_report_slot(const struct plan_cfg_in *k)
{
    const struct gnb_radio_cfg *r = k->r;
    if (r->csi_report_period) {
        unsigned n = 0;
        for (uint32_t o = 0; o < r->csi_report_period; o++) n += gnb_slot_is_ul(k->c, (uint16_t)(o % k->spf)) ? 1u : 0u;
        if (n == 0u) {
            GNB_ERROR("config-timing", "no CSI report offset of the %u-slot period is an uplink slot (TS 38.214 5.2.1.4)",
                      (unsigned)r->csi_report_period);
            return PLAN_CFG_F_CSI_REPORT_SLOT;
        }
    }
    return 0u;
}

/* The CSI-RS the UE measures is sent in downlink symbols (TS 38.211
 * 7.4.1.5). */
static unsigned find_csi_rs_slot(const struct plan_cfg_in *k)
{
    const struct gnb_radio_cfg *r = k->r;
    if (r->csi_rs_period_slots) {
        uint16_t bad = 0;
        if (!every_occasion(k->c, k->spf, r->csi_rs_period_slots, r->csi_rs_offset_slots, ok_csi_rs, r, &bad)) {
            GNB_ERROR("config-timing", "CSI-RS occasion (period %u, offset %u, symbol %u) in slot %u, not on a downlink "
                      "symbol (TS 38.211 7.4.1.5)", (unsigned)r->csi_rs_period_slots, (unsigned)r->csi_rs_offset_slots,
                      (unsigned)r->csi_rs_symbol, (unsigned)bad);
            return PLAN_CFG_F_CSI_RS_SLOT;
        }
    }
    return 0u;
}

/* The common PUCCH resource set of the Msg4 HARQ-ACK (TS 38.213 9.2.1,
 * both edge blocks) against the dedicated format-0 PRB and the format-2
 * blocks on shared symbols: a UE's Msg4 acknowledgement would land on
 * another UE's SR, HARQ-ACK or CSI report. */
static unsigned find_pucch_overlap(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    unsigned f = 0u;
    uint16_t lo = 0, n = 0; uint8_t cf = 0, cn = 0;
    gnb_pucch_common_span(r->pucch_resource_common, c->ul_grid_size, &lo, &n, &cf, &cn);
    const uint16_t common_sym = gnb_sym_mask(cf, cn);
    const uint16_t blk[2] = { lo, (uint16_t)(c->ul_grid_size - lo - n) };
    for (unsigned e = 0; e < 2u && n; e++) {
        const unsigned a0 = blk[e], a1 = blk[e] + n;
        if ((common_sym & gnb_sym_mask((uint8_t)r->pucch_ded_sym, 1u)) &&
            r->pucch_ded_prb < a1 && a0 < (unsigned)r->pucch_ded_prb + PUCCH_DED_NPRB) {
            GNB_ERROR("config-timing", "the common PUCCH block PRB %u..%u (pucch-ResourceCommon %u) holds the "
                      "dedicated format-0 pool from PRB %u on symbol %u (TS 38.213 9.2.1)", a0, a1 - 1u,
                      (unsigned)r->pucch_resource_common, (unsigned)r->pucch_ded_prb, (unsigned)r->pucch_ded_sym);
            f |= PLAN_CFG_F_PUCCH_OVERLAP;
        }
        if (common_sym & gnb_sym_mask((uint8_t)r->pucch_csi_start_symbol, (uint8_t)r->pucch_csi_num_symbols))
            for (unsigned j = 0; j < r->pucch_csi_resources; j++) {
                const unsigned b0 = r->pucch_csi_prb + j * r->pucch_csi_prb_stride, b1 = b0 + r->pucch_csi_nrof_prb;
                if (b0 < a1 && a0 < b1) {
                    GNB_ERROR("config-timing", "the common PUCCH block PRB %u..%u (pucch-ResourceCommon %u) meets "
                              "format-2 block %u (PRB %u..%u) on a shared symbol (TS 38.213 9.2.1, TS 38.211 6.3.2.5)",
                              a0, a1 - 1u, (unsigned)r->pucch_resource_common, j, b0, b1 - 1u);
                    f |= PLAN_CFG_F_PUCCH_OVERLAP;
                }
            }
    }
    return f;
}

/* The slot format indication (TS 38.213 11.1.1): the cell can only
 * announce formats its own pattern has rows for, and the UEs have to
 * be told in a monitoring occasion that is a downlink slot. */
static unsigned find_sfi(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    if (r->sfi_period_slots != 0u) {
        int bad = r->sfi_offset_slots >= r->sfi_period_slots || r->sfi_rnti == 0u ||
                  r->sfi_dci_payload_bits == 0u ||
                  r->sfi_combination_index >= (1u << (r->sfi_dci_payload_bits > 15u ? 15u : r->sfi_dci_payload_bits));
        for (uint16_t sl = 0; sl < k->spf && !bad; sl++)
            if (gnb_slot_format_of(c, sl) < 0) bad = 1;
        if (!bad && !gnb_slot_is_dl(c, (uint16_t)(r->sfi_offset_slots % k->spf))) bad = 1;
        if (bad) {
            GNB_ERROR("config-timing", "the slot format indication (SFI-RNTI %#06x, every %u slots from %u, "
                      "%u bits) does not fit this cell: a slot of the pattern has no TS 38.213 Table 11.1.1-1 "
                      "row, or the occasion is not a downlink slot",
                      (unsigned)r->sfi_rnti, (unsigned)r->sfi_period_slots, (unsigned)r->sfi_offset_slots,
                      (unsigned)r->sfi_dci_payload_bits);
            return PLAN_CFG_F_SFI;
        }
    }
    return 0u;
}

/* Sub-band CSI reporting (TS 38.214 5.2.1.4): the configured sub-band
 * size is one of the two Table 5.2.1.4-2 gives a bandwidth part of
 * this many PRBs, and a bandwidth part the table has no row for
 * cannot be divided into sub-bands at all. */
static unsigned find_subband(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    if (r->csi_subband_size && !gnb_subband_size_ok(gnb_cell_dl_bwp_size(c), r->csi_subband_size)) {
        GNB_ERROR("config-csi", "sub-band size %u PRBs over a bandwidth part of %u: TS 38.214 Table 5.2.1.4-2 "
                  "gives this bandwidth part another pair of sizes", (unsigned)r->csi_subband_size,
                  (unsigned)gnb_cell_dl_bwp_size(c));
        return PLAN_CFG_F_SUBBAND;
    }
    return 0u;
}

/* PRACH: the slots of the configuration index with a valid occasion
 * (TS 38.213 8.1; plan_prach_first_valid) - uplink slots and special
 * slots whose occasions clear the downlink symbols by N_gap. Its RAR
 * must fit ra-ResponseWindow (TS 38.321 5.1.4) from the first RAR slot
 * the plan can still fill (slot_advance ahead). */
static unsigned find_prach(const struct plan_cfg_in *k)
{
    const struct gnb_cell_params *c = k->c;
    const struct gnb_radio_cfg *r = k->r;
    const uint16_t spf = k->spf;
    const uint8_t slot_advance = k->slot_advance;
    const struct mac_prach_cfg *pc = mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
    unsigned n_occ = 0, n_fit = 0;
    for (uint16_t sfn = 0; sfn < CHK_SFN_SPAN; sfn++)
        for (uint16_t s = 0; s < spf; s++) {
            /* A slot that carries no uplink: on paired spectrum
             * there is none, since every slot carries both. */
            if ((gnb_slot_is_dl(c, s) && !gnb_slot_is_ul(c, s)) ||
                !mac_prach_is_occasion(pc, sfn, (uint8_t)s, c->scs_common, c->prach_sub_c_spacing, c->fr2) ||
                plan_prach_first_valid(c, r, spf, (uint64_t)sfn * spf + s, pc) < 0) continue;
            n_occ++;
            const uint64_t msg1 = (uint64_t)sfn * spf + s;
            /* The window opens k_mac after the occasion in the downlink numbering (TS 38.213 8.2). */
            const uint64_t first = (msg1 + slot_advance + 1u > msg1 + k->kmac) ? msg1 + slot_advance + 1u : msg1 + k->kmac;
            const uint8_t delta = mac_msg3_delta(c->scs_common);
            int fit = 0;
            for (uint64_t a = first; a <= msg1 + k->kmac + r->ra_response_window_slots && !fit && delta; a++) {
                uint8_t row = 0, k2 = 0;
                fit = gnb_slot_is_dl(c, (uint16_t)(a % spf)) &&
                      gnb_slot_pick_pusch_row(c, r->pusch_tda_k2, r->pusch_tda_count, (uint16_t)(a % spf),
                                              (uint16_t)(delta + k->koff), &row, &k2) >= 0;
            }
            if (fit) n_fit++;
            else GNB_WARN("config-timing-unused", "PRACH occasion in slot %u of SFN %u: no downlink slot the plan can "
                          "fill within ra-ResponseWindow %u reaches an uplink slot for Msg3", (unsigned)s,
                          (unsigned)sfn, (unsigned)r->ra_response_window_slots);
        }
    if (n_occ == 0u) {
        GNB_ERROR("config-timing", "prach-ConfigurationIndex %u has no valid occasion in the pattern: "
                  "no UE can start random access (TS 38.213 8.1)", (unsigned)c->prach_config_index);
        return PLAN_CFG_F_PRACH_OCCASION;
    } else if (n_fit == 0u) {
        GNB_ERROR("config-timing", "from no PRACH occasion does a RAR slot fall within ra-ResponseWindow %u slots "
                  "(slot advance %u): every random access fails (TS 38.321 5.1.4)",
                  (unsigned)r->ra_response_window_slots, (unsigned)slot_advance);
        return PLAN_CFG_F_RAR_WINDOW;
    }
    return 0u;
}

/* The findings in reporting order. One of them (the slot map with no
 * slot of a direction) leaves nothing below it to hold: when it
 * applies the walk stops there. */
struct plan_cfg_check {
    unsigned (*find)(const struct plan_cfg_in *k);
    int halts;
};

static const struct plan_cfg_check k_plan_cfg_checks[] = {
    { find_harq_bits,       0 },
    { find_ntn_horizon,     0 },
    { find_common_dci_size, 0 },
    { find_grid,            0 },
    { find_directions,      1 },
    { find_msg4_ack_slot,   0 },
    { find_msg3_reach,      0 },
    { find_msg3_fdra,       0 },
    { find_pdcch_limit,     0 },
    { find_slot_pdus,       0 },
    { find_ul_tti_size,     0 },
    { find_tb_store,        0 },
    { find_ta_keepalive,    0 },
    { find_type1_rows,      0 },
    { find_type1_size,      0 },
    { find_dci_size,        0 },
    { find_ul_grant_reach,  0 },
    { find_harq_ack_reach,  0 },
    { find_srs_aperiodic,   0 },
    { find_sr_slot,         0 },
    { find_csi_report_slot, 0 },
    { find_csi_rs_slot,     0 },
    { find_pucch_overlap,   0 },
    { find_sfi,             0 },
    { find_subband,         0 },
    { find_prach,           0 },
};

unsigned plan_cfg_findings(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r,
                           const struct gnb_sched_policy *pol, uint8_t slot_advance)
{
    if (!c || !r || !pol) return PLAN_CFG_F_INCOMPLETE;
    const uint16_t spf = gnb_cell_slots_per_frame(c);
    unsigned f = 0u;
    if (spf == 0u) return PLAN_CFG_F_INCOMPLETE;
    const struct plan_cfg_in k = {
        c, r, pol, slot_advance, spf,
        (uint32_t)c->ntn_koffset_cell << c->scs_common,
        (uint32_t)c->ntn_kmac << c->scs_common,
    };
    for (unsigned i = 0; i < sizeof(k_plan_cfg_checks) / sizeof(k_plan_cfg_checks[0]); i++) {
        const unsigned found = k_plan_cfg_checks[i].find(&k);
        f |= found;
        if (found && k_plan_cfg_checks[i].halts) break;   /* nothing below can hold */
    }
    return f;
}

int plan_harq_ack_timing_set(uint8_t *k1_out, unsigned cap)
{
    const struct gnb_cell_params *c = gnb_cell_store_get();
    if (!c || !k1_out || !gnb_radio_cfg_ready()) return -ENODATA;
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    struct gnb_sched_policy pol;
    gnb_sched_policy_latest(&pol);
    const uint16_t spf = gnb_cell_slots_per_frame(c);
    /* TS 38.331 PUCCH-Config: dl-DataToUL-ACK SEQUENCE (SIZE (1..8)) OF
     * INTEGER (0..15). */
    enum { K1_MAX = 15, K1_SET_MAX = 8 };
    const uint8_t floor = pol.peer_min_k1_slots ? pol.peer_min_k1_slots : 1u;
    uint32_t used = 0u;
    for (uint16_t s = 0; s < spf; s++) {
        if (!plan_cell_carries_pdsch(c, r, s)) continue;
        for (unsigned k = floor; k <= K1_MAX; k++)
            if (gnb_slot_is_ul(c, (uint16_t)((s + k) % spf))) { used |= 1u << k; break; }
    }
    int n = 0;
    for (unsigned k = 0; k <= K1_MAX; k++) {
        if (!(used & (1u << k))) continue;
        if ((unsigned)n >= cap || n >= K1_SET_MAX) {
            GNB_ERROR("harq-ack-set-too-large", "the pattern needs more than %u k1 values (TS 38.331 dl-DataToUL-ACK)",
                      (unsigned)(cap < K1_SET_MAX ? cap : K1_SET_MAX));
            return -E2BIG;
        }
        k1_out[n++] = (uint8_t)k;
    }
    return n;
}

unsigned plan_config_check(uint8_t slot_advance)
{
    struct gnb_sched_policy pol;
    if (!gnb_sched_policy_ready() || !gnb_radio_cfg_ready() || !gnb_cell_store_get()) return PLAN_CFG_F_INCOMPLETE;
    gnb_sched_policy_latest(&pol);
    return plan_cfg_findings(gnb_cell_store_get(), gnb_radio_cfg_active(), &pol, slot_advance);
}
