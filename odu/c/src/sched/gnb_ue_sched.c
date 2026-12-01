/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_ue_sched.c - per-UE MAC scheduler model + per-slot engine.
 * See gnb_ue_sched.h. TS 38.321 (HARQ, BSR/SR), TS 38.214 (link
 * adaptation, TBS), TS 38.212 (RIV).
 */
#include "gnb_sched_internal.h"
#include "sched/gnb_cell_store.h"
#include "common/gnb_capacity.h"
/* The PUSCH TDRA row's K2 is the one the RRC layer broadcast, not a
 * second copy kept here. */
#include "sched/gnb_radio_cfg.h"
#include "mac/mac_tbs.h"
/* mac_mcs_from_cqi(): the ONE CQI -> MCS mapping, derived from
 * TS 38.214 Table 5.2.2.1-2 and Table 5.1.3.1-1 rather than tabulated
 * twice. */
#include "mac/mac_sched.h"

#include <string.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

/* ---- lifecycle ---------------------------------------------------- */

void gnb_sched_reset(struct gnb_sched *s) {
    memset(s, 0, sizeof(*s));
    /* A reset with nothing pushed leaves every field zero. Rather than
     * let the cell serve on that -- 0 UEs per slot, 0 layers, 0-byte
     * grants, which reads on air as a broken radio -- it is recorded and
     * gnb_sched_dl/gnb_sched_ul refuse. Both halves are required: the
     * policy says how the cell chooses between UEs, the radio
     * configuration says where the UE was told to transmit, and a cell
     * missing either is not configured. */
    if (!gnb_sched_policy_ready() || !gnb_radio_cfg_ready() ||
        !gnb_cell_store_get()) {
        s->unconfigured = 1;
        GNB_ERROR("sched-unconfigured",
                  "scheduler reset with policy%s, radio config%s, cell%s: "
                  "scheduling remains disabled",
                  gnb_sched_policy_ready() ? " set" : " MISSING",
                  gnb_radio_cfg_ready() ? " set" : " MISSING",
                  gnb_cell_store_get() ? " set" : " MISSING");
        return;
    }
    gnb_sched_policy_refresh(s);
}

uint64_t gnb_sched_ue_full_rejects(void) { return PS()->ue_full_rejects; }

unsigned gnb_sched_ue_used(const struct gnb_sched *s) {
    unsigned n = 0;
    for (unsigned w = 0; w < (GNB_SCHED_MAX_UES + 63u) / 64u; w++) n += (unsigned)__builtin_popcountll(s->used_bits[w]);
    return n;
}

struct gnb_ue_ctx *gnb_sched_ue_add(struct gnb_sched *s, uint16_t rnti, uint32_t ue_id) {
    struct gnb_ue_ctx *slot = NULL;
    /* The ceiling sizes the array; the CONFIGURED capacity is what a
     * deployment (or the SMO) actually allowed. Admission enforces the
     * latter, so maxUEs is a real limit rather than documentation. */
    const unsigned cap = gnb_capacity_max_ues();
    {   struct gnb_ue_ctx *had = gnb_sched_ue_by_rnti(s, rnti);
        if (had) return had; }
    for (unsigned i = 0; i < cap && !slot; i++)
        if (!s->ue[i].used) slot = &s->ue[i];
    if (!slot) {
        /* Every caller treats NULL as "no UE context" and carries on,
         * so a full table is silent: the cell simply stops admitting
         * UEs. Counted here because that is indistinguishable from a
         * quiet cell in every log we have. */
        PS()->ue_full_rejects++;
        GNB_WARN("ue-table-full",
                 "rnti=%#06x refused: the scheduler is holding its "
                 "configured %u UEs", rnti, cap);
        return NULL;
    }
    memset(slot, 0, sizeof(*slot));
    s->idx_by_rnti[rnti] = (uint16_t)(slot - s->ue + 1);
    s->used_bits[(slot - s->ue) / 64] |= 1ull << ((slot - s->ue) % 64);
    s->ue_gen++;
    slot->store = s->store;
    slot->used = 1;
    slot->rnti = rnti;
    slot->ue_id = ue_id;
    slot->link.ph_level = GNB_PH_LEVEL_NONE;
    /* Seed the processing time from the cell floor until this UE's
     * capabilities say otherwise. The floor is derived (TS 38.214
     * Table 5.3-1) and possibly raised by the configured peer minimum,
     * so it is never zero on a configured cell -- the `: 3u` that used
     * to be here was a third place a k1 could come from, and the only
     * one nobody had chosen. */
    slot->min_k1 = s->min_k1;
    return slot;
}

struct gnb_ue_ctx *gnb_sched_ue_by_rnti(struct gnb_sched *s, uint16_t rnti) {
    const uint16_t v = s->idx_by_rnti[rnti];
    if (v == 0u || v > GNB_SCHED_MAX_UES) return NULL;
    struct gnb_ue_ctx *u = &s->ue[v - 1u];
    return u->used && u->rnti == rnti ? u : NULL;
}

void gnb_sched_ue_del(struct gnb_sched *s, uint16_t rnti) {
    struct gnb_ue_ctx *u = gnb_sched_ue_by_rnti(s, rnti);
    if (!u) return;
    for (unsigned i = 0; i < GNB_HARQ_DEPTH; i++) { proc_idle(u, &u->dl[i]); proc_idle(u, &u->ul[i]); }
    s->idx_by_rnti[rnti] = 0u;
    s->used_bits[(u - s->ue) / 64] &= ~(1ull << ((u - s->ue) % 64));
    s->ue_gen++;
    memset(u, 0, sizeof(*u));
}

/* ---- UL demand (TS 38.321 5.4.4 SR, 5.4.5 BSR) -------------------
 *
 * TS 38.321 5.4.4:
 *   "The Scheduling Request (SR) is used for requesting UL-SCH
 *    resources for new transmission."
 *
 * TS 38.321 5.4.5:
 *   "The Buffer Status reporting (BSR) procedure is used to provide the
 *    serving gNB with information about UL data volume in the MAC
 *    entity."
 *
 * The division matters to the scheduler: an SR says only THAT there is
 * data, so the grant answering it is necessarily sized blind (see the
 * minimum grant in gnb_cell_sched.c), and only the BSR carried in that
 * grant can size the next one. */

static void ul_recompute(struct gnb_ue_ctx *u) {
    uint32_t t = 0;
    for (unsigned i = 0; i < GNB_MAX_LCG; i++) t += u->ul_demand.lcg_bytes[i];
    u->ul_demand.pending_bytes = t;
}

void gnb_ul_on_sr(struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot) {
    /* The slot kept is the first SR of the pending period - the one the
     * UE sent with SR_COUNTER 0 - which is where a non-terrestrial cell's
     * Active Time counts from (TS 38.321 5.7); a repeat does not move it.
     * SPEC[TS 38.321 5.7]: "is performed when the SR_COUNTER is 0 for all the SR configurations with pending SR(s) plus the UE-gNB" */
    if (!u->ul_demand.sr_pending) { u->ul_demand.sr_sfn = sfn; u->ul_demand.sr_slot = slot; }
    u->ul_demand.sr_pending = 1;
}

void gnb_ul_on_bsr(struct gnb_ue_ctx *u, uint8_t lcg, uint32_t bytes) {
    if (lcg >= GNB_MAX_LCG) return;
    u->ul_demand.lcg_bytes[lcg] = bytes;
    u->ul_demand.sr_pending = 0;          /* BSR supersedes the SR */
    ul_recompute(u);
}

void gnb_ul_on_pusch_rx(struct gnb_ue_ctx *u, uint32_t bytes) {
    /* The grant is settled. What the PDU took out of the UE's buffer is
     * counted from the PDU itself (gnb_ul_on_pdu_sdus): a BSR it carries
     * already leaves it out, so reducing the demand here as well counted
     * it twice whenever the PDU arrived first. */
    u->ul_demand.granted_unfulfilled =
        (u->ul_demand.granted_unfulfilled > bytes) ? u->ul_demand.granted_unfulfilled - bytes : 0;
}

void gnb_ul_on_pdu_sdus(struct gnb_ue_ctx *u, uint32_t bytes, uint8_t bsr_lcg_mask) {
    /* SPEC[TS 38.321 6.1.3.1]: "The Buffer Size field identifies the total amount of data available according to the data volume calculation procedure in TSs 38.322 [3] and 38.323 [4] across all logical channels of a logical channel group after the MAC PDU has been built" */
    uint32_t rem = bytes;
    for (unsigned i = 0; i < GNB_MAX_LCG && rem; i++) {
        if (bsr_lcg_mask & (1u << i)) continue;
        uint32_t take = (u->ul_demand.lcg_bytes[i] < rem) ? u->ul_demand.lcg_bytes[i] : rem;
        u->ul_demand.lcg_bytes[i] -= take; rem -= take;
    }
    ul_recompute(u);
}

uint32_t gnb_ul_grant_bytes(const struct gnb_sched *s, const struct gnb_ue_ctx *u) {
    /* Retransmission need is handled separately by the HARQ path. */
    if (u->ul_demand.pending_bytes > u->ul_demand.granted_unfulfilled)
        return u->ul_demand.pending_bytes - u->ul_demand.granted_unfulfilled;
    if (u->ul_demand.sr_pending)
        return s->ul_min_grant_bytes;     /* SR -> small grant so a BSR fits */
    return 0;
}

void gnb_ue_set_pdsch_processing_slots(struct gnb_ue_ctx *u, uint8_t slots)
{
    if (!u || slots == 0u) return;
    /* The clause sets a FLOOR; a capability report may raise it, never
     * lower it. TS 38.214 5.3 admits the HARQ-ACK only where the PUCCH
     * starts "no earlier than at symbol L1, where L1 is defined as the
     * next uplink symbol with its CP starting after" T_proc,1, and
     * sched_min_k1_floor() is that bound for this cell's numerology out
     * of Table 5.3-1. This function's contract already said values below
     * it are rejected; it did not enforce it, so a UE reporting a k1 of
     * 1 was believed and then asked for an acknowledgement it cannot
     * produce. */
    const uint8_t floor_k1 = sched_min_k1_floor();
    u->min_k1 = (slots > floor_k1) ? slots : floor_k1;
}

/* ---- per-slot engine --------------------------------------------- */

/* REs per PRB for the standard 13-symbol allocations used here. */
/* N_RE' per PRB for the connected-mode allocation (13 symbols, 3 DMRS
 * symbols, no configured overhead), derived rather than asserted -- see
 * oai_sched.c for the allocation itself.
 *
 * TS 38.214 5.1.3.2 step 1:
 *   "The UE shall first determine the number of REs (NRE) within the
 *    slot. - A UE first determines the number of REs allocated for
 *    PDSCH within a PRB (N'RE) by"
 * and the formula that follows (transcribed, since subscripts do not
 * survive text extraction) is
 *   N'RE = N^RB_sc * N^sh_symb - N^PRB_DMRS - N^PRB_oh
 *
 * The count is therefore a function of the allocation, not a constant.
 * mac_re_per_prb IS that function, which is why changing the symbol or
 * DMRS count cannot leave the transport block size behind. */
/* The configured PDSCH and PUSCH shapes -- the same three values the
 * PDU builder announces to the PHY (oai_sched.c oai_dl_re_per_prb,
 * oai_sched_pusch.c oai_ul_re_per_prb). This used to be the literal (13, 3, 0): on the
 * 100 MHz reference cell the configured downlink row is S = 2, L = 12,
 * so the scheduler sized every transport block against 120 RE/PRB
 * while the PDSCH carried 108, and its allocation could not be trusted
 * by the builder. Now there is one count, and the builder takes the
 * scheduler's PRBs as given. */
static uint32_t sched_dl_re_per_prb(void)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    return mac_re_per_prb(r->dl_data_num_symbols,
                          mac_dmrs_symbols(r->dl_data_dmrs_symb_pos),
                          r->dl_data_x_overhead);
}
static uint32_t sched_ul_re_per_prb(void)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    return mac_re_per_prb(r->ul_data_num_symbols,
                          mac_dmrs_symbols(r->ul_data_dmrs_symb_pos),
                          r->ul_data_x_overhead);
}

int gnb_sched_dl(struct gnb_sched *s, const struct gnb_dl_ask *a, struct gnb_dl_alloc *out) {
    memset(out, 0, sizeof(*out));
    if (!a) return 0;
    const uint16_t rnti = a->rnti; const uint8_t lcid = a->lcid;
    const uint8_t *sdu = a->sdu; const uint32_t sdu_len = a->sdu_len;
    const uint16_t sfn = a->sfn; const uint8_t slot = a->slot, k1 = a->k1, layers = a->layers;
    const uint16_t bwp_rb = a->bwp_rb; const int spread = a->spread;
    uint32_t re_per_prb = a->re_per_prb;
    if (s->unconfigured) {
        GNB_ERROR_UE("sched-dl-unconfigured", rnti,
                     "refusing to schedule downlink: the cell has no "
                     "scheduling policy and/or no radio configuration");
        return 0;
    }
    if (re_per_prb == 0u) re_per_prb = sched_dl_re_per_prb();
    struct gnb_ue_ctx *u = gnb_sched_ue_by_rnti(s, rnti);
    if (!u) return 0;

    /* Retransmission takes priority. TS 38.321 5.4.2.1: "The MAC
     * entity includes a HARQ entity for each Serving Cell with
     * configured uplink ..., which maintains a number of parallel HARQ
     * processes." The pool is finite, and a process holding an
     * unacknowledged TB cannot accept new data -- so serving
     * retransmissions first is what returns processes to the pool. */
    int rpid = gnb_harq_pick_retx(u, GNB_DL);
    if (rpid >= 0) {
        struct gnb_harq_proc *p = &u->dl[rpid];
        const uint8_t was_unsent = p->unsent;
        int rv = gnb_harq_retx(u, GNB_DL, (uint8_t)rpid, sfn, slot);
        if (rv < 0) { /* dropped; fall through to new tx */ }
        else {
            (void)rv;
            out->valid = 1; out->rnti = rnti; out->is_retx = 1; out->was_unsent = was_unsent;
            out->pid = (uint8_t)rpid; out->ndi = p->ndi; out->rv = p->rv;
            out->mcs = p->mcs; out->lcid = p->lcid; out->k1 = k1; out->mcs_table = p->mcs_table;
            out->rb_start = p->rb_start; out->rb_size = p->rb_size;
            out->tb_len = p->tb_len; out->tb = p->tb;
            /* The blocks of the process and which of them go out. */
            out->n_tb = p->n_tb ? p->n_tb : 1u;
            out->send[0] = p->n_tb ? p->tb_sent[0] : 1u;
            out->send[1] = p->n_tb ? p->tb_sent[1] : 0u;
            out->layers = p->layers; out->layers2 = p->layers2;
            out->mcs2 = p->mcs2; out->ndi2 = p->ndi2; out->rv2 = p->rv2;
            out->tb2 = p->tb + p->tb_len; out->tb2_len = p->tb2_len;
            return 1;
        }
    }

    if (!sdu || sdu_len == 0) return 0;

    const uint8_t la_mcs = gnb_link_dl_mcs(u);
    const uint8_t table = u->link.dl_mcs_table;
    uint8_t mcs = la_mcs;
    /* The signalling ceiling is an index of Table 5.1.3.1-1. */
    const uint8_t srb_cap = mac_mcs_translate(0u, table, s->srb_max_mcs);
    if (lcid <= GNB_LCID_SRB_MAX && s->srb_max_mcs && mcs > srb_cap)
        mcs = srb_cap;           /* signalling stays on QPSK */
    /* MAC PDU = subheader(2 for <256B) + SDU; size PRBs to carry it.
     * When no other UE waits for the slot, its spare PRBs are spent on
     * link margin rather than left idle: the lowest MCS that still fits
     * them carries the same bytes at a lower code rate. While another UE
     * waits, the block takes the PRBs it needs at the link's MCS. */
    uint32_t need = ((sdu_len < 256u) ? 2u : 3u) + sdu_len;
    uint32_t rb = 0;
    /* The caller decided the layers from the DCI format and the UE's
     * rank report: one for DCI 1_0 (TS 38.214 5.1.6.2), up to the
     * configured maximum for DCI 1_1. */
    const uint8_t dl_layers = (layers == 0u || layers > s->dl_max_layers)
                              ? gnb_sched_layers(s->dl_max_layers, 1) : layers;
    if (dl_layers == 0u) return 0;
    /* bwp_rb is what the slot still has free, not the whole BWP. */
    if (spread) mcs = gnb_link_spread_mcs(table, mcs, need, bwp_rb, re_per_prb, dl_layers, &rb);
    if (rb == 0) rb = mac_prb_for_bytes_tab(table, mcs, need, re_per_prb, dl_layers);
    if (rb == 0 && mcs > 0) { mcs = 0; rb = mac_prb_for_bytes_tab(table, 0, need, re_per_prb, dl_layers); }
    if (rb == 0 || rb > bwp_rb) return 0;

    int pid = gnb_harq_pick_new(u, GNB_DL);
    if (pid < 0) return 0;
    /* The HARQ process stores the *SDU* payload; the MAC PDU is built by
     * the caller (oai_sched_build_dl_srb) from lcid+sdu. Store the SDU so
     * a retransmission can rebuild the identical MAC PDU. */
    uint8_t ndi = gnb_harq_new_tx(u, GNB_DL, (uint8_t)pid, mcs, 0, (uint16_t)rb,
                                  lcid, sdu, sdu_len, sfn, slot);
    out->valid = 1; out->rnti = rnti; out->is_retx = 0;
    out->pid = (uint8_t)pid; out->ndi = ndi; out->rv = 0;
    out->mcs = mcs; out->lcid = lcid; out->k1 = k1; out->mcs_table = table;
    out->rb_start = 0; out->rb_size = (uint16_t)rb;
    out->tb_len = sdu_len; out->tb = u->dl[pid].tb;
    u->dl[pid].layers = dl_layers;
    u->dl[pid].mcs_table = table;
    u->dl[pid].la[0] = (uint8_t)(mcs == la_mcs);
    out->n_tb = 1u; out->send[0] = 1u; out->send[1] = 0u; out->layers = dl_layers;
    u->dl_bytes_served += sdu_len;
    u->last_dl_sfn = sfn; u->last_dl_slot = slot;
    return 1;
}

int gnb_sched_ul(struct gnb_sched *s, uint16_t rnti,
                 uint16_t sfn, uint8_t slot, uint16_t bwp_rb,
                 struct gnb_ul_alloc *out) {
    memset(out, 0, sizeof(*out));
    if (s->unconfigured) {
        GNB_ERROR_UE("sched-ul-unconfigured", rnti,
                     "refusing to schedule uplink: the cell has no "
                     "scheduling policy and/or no radio configuration");
        return 0;
    }
    struct gnb_ue_ctx *u = gnb_sched_ue_by_rnti(s, rnti);
    if (!u) return 0;

    /* UL retransmission first (adaptive, same allocation). */
    int rpid = gnb_harq_pick_retx(u, GNB_UL);
    if (rpid >= 0) {
        struct gnb_harq_proc *p = &u->ul[rpid];
        int rv = gnb_harq_retx(u, GNB_UL, (uint8_t)rpid, sfn, slot);
        if (rv >= 0) {
            out->valid = 1; out->rnti = rnti; out->is_retx = 1;
            out->pid = (uint8_t)rpid; out->ndi = p->ndi; out->rv = (uint8_t)rv;
            out->mcs = p->mcs; out->rb_start = p->rb_start; out->rb_size = p->rb_size;
            out->tb_bytes = p->tb_len; out->mcs_table = p->mcs_table;
            return 1;
        }
    }

    uint32_t want = gnb_ul_grant_bytes(s, u);
    if (want == 0) return 0;

    uint8_t mcs = gnb_link_ul_mcs(u);
    const uint8_t ul_layers = gnb_sched_layers(s->ul_max_layers, /*single-layer DCI 0_0*/1);
    if (ul_layers == 0u) return 0;
    /* The PRBs that carry the demand at this MCS (TS 38.214 6.1.4.2); a
     * demand no allocation carries (the helper finds none) takes what the
     * slot has free, as does one above it. The block stays within what a
     * HARQ process stores: fewer PRBs rather than no grant. */
    const uint8_t table = u->link.ul_mcs_table;
    uint32_t rb = mac_prb_for_bytes_tab(table, mcs, want, sched_ul_re_per_prb(), ul_layers);
    if (rb == 0 || rb > bwp_rb) rb = bwp_rb;
    if (rb == 0) return 0;
    uint32_t tbs = mac_tbs_std(table, mcs, rb, sched_ul_re_per_prb(), ul_layers);
    while (tbs > GNB_HARQ_TB_CAPACITY_BYTES && rb > 1u) {
        rb--;
        tbs = mac_tbs_std(table, mcs, rb, sched_ul_re_per_prb(), ul_layers);
    }
    if (tbs > GNB_HARQ_TB_CAPACITY_BYTES) return 0;

    int pid = gnb_harq_pick_new(u, GNB_UL);
    if (pid < 0) return 0;
    uint8_t ndi = gnb_harq_new_tx(u, GNB_UL, (uint8_t)pid, mcs, 0, (uint16_t)rb,
                                  0, NULL, tbs, sfn, slot);
    out->sr_was_pending = u->ul_demand.sr_pending ? 1u : 0u;
    out->prev_grant_sfn = u->last_ul_grant_sfn; out->prev_grant_slot = u->last_ul_grant_slot;
    /* The Scheduling Request is answered by this grant — clear it.
     * TS 38.321 §5.4.4: "The Scheduling Request (SR) is used for requesting UL-SCH
     * resources for new transmission." 
     * It requests resources, and these are the resources; nothing about
     * it survives being served. Leaving it pending makes every later grant
     * opportunity fire again, so the cell keeps arming PUSCH receptions
     * the UE has no data for; each unused arm comes back as a CRC
     * failure, is taken for a NACK, and schedules a retransmission of a
     * transport block the UE never sent. */
    u->ul_demand.sr_pending = 0;
    u->ul_demand.granted_unfulfilled += tbs;
    u->ul_bytes_granted += tbs;
    u->ul_grant_count++;
    u->last_ul_grant_sfn = sfn; u->last_ul_grant_slot = slot;

    out->valid = 1; out->rnti = rnti; out->is_retx = 0;
    out->pid = (uint8_t)pid; out->ndi = ndi; out->rv = 0;
    out->mcs = mcs; out->rb_start = 0; out->rb_size = (uint16_t)rb; out->mcs_table = table;
    out->tb_bytes = tbs;
    u->ul[pid].mcs_table = table;
    return 1;
}
