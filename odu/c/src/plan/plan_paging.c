/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_paging.c - paging (TS 38.304 7.1, TS 38.213 10.1): the paging
 * frame and occasion of every UE paged, the records of one occasion
 * grouped in one Paging message (encoded by the RRC, plan_rrc_api), sent
 * with DCI format 1_0 scrambled by the P-RNTI in every PDCCH monitoring
 * occasion of that paging occasion.
 *
 * SPEC[TS 38.304 7.1]: "The UE monitors one paging occasion (PO) per DRX cycle."
 * SPEC[TS 38.304 7.1]: "In multi-beam operations, the UE assumes that the same paging message and the same Short Message are repeated in all transmitted beams"
 */
#include "plan_internal.h"
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "sched/gnb_slotmap.h"
#include <string.h>
#include <errno.h>

/* The PDCCH monitoring occasions of the paging search space, in slots.
 *
 * pagingSearchSpace other than 0: the slots of its
 * monitoringSlotPeriodicityAndOffset, one monitoring symbol each (the
 * common search spaces' symbol on CORESET#0), except those whose CORESET
 * symbols are not all downlink; they are numbered from zero from the first
 * one in the paging frame.
 * SPEC[TS 38.304 7.1]: "The PDCCH monitoring occasions for paging which do not overlap with UL symbols (determined according to tdd-UL-DL-ConfigurationCommon) are sequentially numbered from zero starting from the first PDCCH monitoring occasion for paging in the PF."
 */
static int paging_mo(const struct plan *p, uint64_t abs)
{
    const struct plan_paging_cfg *g = &p->cfg.paging;
    if (abs % g->ss_period_slots != g->ss_offset_slots) return 0;
    const struct gnb_cell_params *c = p->cfg.cell;
    const unsigned end = (unsigned)p->cfg.radio->common_pdcch_start_symbol + oai_sched_coreset0_symbols(c);
    return gnb_slot_dl_symbols(c, (uint16_t)(abs % p->spf)) >= end;
}

/* The PDCCH monitoring occasions of paging occasion i_s of the paging
 * frame `pf` (an absolute frame), in order: S*X of them, the [x*S+K]th for
 * the Kth transmitted SS/PBCH block. The count, or -1 when the occasion
 * does not exist within one default paging cycle of the frame.
 * SPEC[TS 38.304 7.1]: "A PO is a set of 'S*X ' consecutive PDCCH monitoring occasions where 'S' is the number of actual transmitted SSBs determined according to ssb-PositionsInBurst in SIB1 and X is the nrofPDCCH-MonitoringOccasionPerSSB-InPO if configured or is equal to 1 otherwise."
 * SPEC[TS 38.304 7.1]: "When firstPDCCH-MonitoringOccasionOfPO (or pagingAdaptFirstPDCCH-MonitoringOccasionOfPO for paging adaptation) is present, the starting PDCCH monitoring occasion number of (i_s + 1)th PO is the (i_s + 1)th value of the firstPDCCH-MonitoringOccasionOfPO (or pagingAdaptFirstPDCCH-MonitoringOccasionOfPO for paging adaptation) parameter; otherwise, it is equal to i_s * S*X."
 *
 * pagingSearchSpace 0: the Type0-PDCCH occasions, SIB1's (one per block),
 * inside the frame (Ns 1) or its half (Ns 2).
 * SPEC[TS 38.304 7.1]: "When SearchSpaceId = 0 is configured for pagingSearchSpace, the PDCCH monitoring occasions for paging are same as for RMSI as defined in clause 13 in TS 38.213 [4]."
 * SPEC[TS 38.304 7.1]: "For Ns = 1, there is only one PO which starts from the first PDCCH monitoring occasion for paging in the PF. For Ns = 2, PO is either in the first half frame (i_s = 0) or the second half frame (i_s = 1) of the PF."
 */
static int po_slots(const struct plan *p, uint64_t pf, unsigned i_s, uint64_t *out, unsigned cap)
{
    const struct plan_paging_cfg *g = &p->cfg.paging;
    const struct gnb_radio_cfg *r = p->cfg.radio;
    const unsigned S = r->ssb_count, X = g->mo_per_ssb ? g->mo_per_ssb : 1u;
    const uint64_t frame0 = pf * p->spf;
    if (g->search_space_id == 0u) {
        const uint64_t lo = g->ns == 1u ? frame0 : frame0 + i_s * (p->spf / 2u);
        const uint64_t hi = g->ns == 1u ? frame0 + p->spf : lo + p->spf / 2u;
        if (S > cap) return -1;
        for (unsigned j = 0; j < S; j++) {
            const uint32_t per = r->sib1_period_slots;
            uint64_t a = (lo / per) * per + r->sib1_slot[j];
            if (a < lo) a += per;
            if (a >= hi) return -1;
            out[j] = a;
        }
        /* in time order */
        for (unsigned i = 1; i < S; i++)
            for (unsigned k = i; k > 0 && out[k - 1] > out[k]; k--) { const uint64_t t = out[k]; out[k] = out[k - 1]; out[k - 1] = t; }
        return (int)S;
    }
    const unsigned need = S * X;
    const unsigned first = g->n_first_mo ? g->first_mo[i_s] : i_s * need;
    if (need > cap) return -1;
    const uint64_t bound = frame0 + (uint64_t)g->default_cycle_rf * p->spf;
    unsigned k = 0, n = 0;
    for (uint64_t a = frame0; a < bound && n < need; a++) {
        if (!paging_mo(p, a)) continue;
        if (k >= first) out[n++] = a;
        k++;
    }
    return n == need ? (int)n : -1;
}

/* The paging frame and occasion of a UE.
 * SPEC[TS 38.304 7.1]: "(SFN + PF_offset) mod T = (T div N)*(UE_ID mod N)"
 * SPEC[TS 38.304 7.1]: "i_s = floor (UE_ID/N) mod Ns"
 * T is the shorter of the UE's own cycle and the default; N follows from T
 * and the nAndPagingFrameOffset arm (T div N is the arm's divisor).
 * SPEC[TS 38.304 7.1]: "T is determined by the shortest of the UE specific DRX value configured by RRC (if any), the UE specific DRX value configured by upper layers (if any), and a default DRX value broadcast in system information."
 */
static void ue_paging(const struct plan *p, uint16_t ue_id, uint16_t drx_rf,
                      unsigned *t_out, unsigned *want_out, unsigned *i_s_out)
{
    const struct plan_paging_cfg *g = &p->cfg.paging;
    const unsigned T = (drx_rf && drx_rf < g->default_cycle_rf) ? drx_rf : g->default_cycle_rf;
    const unsigned N = T / g->n_divisor;
    *t_out = T;
    *want_out = g->n_divisor * (ue_id % N);
    *i_s_out = (ue_id / N) % g->ns;
}

static int same_identity(const struct plan_paging_record *a, const struct plan_paging_record *b)
{
    return a->id_type == b->id_type && memcmp(a->id, b->id, sizeof(a->id)) == 0;
}

/* Queue a record in the UE's first paging occasion that starts at or after
 * `from` and has room. */
static int page_queue(struct plan *p, uint16_t ue_id, uint16_t drx_rf, const struct plan_paging_record *rec,
                      uint64_t from)
{
    unsigned T, want, i_s;
    ue_paging(p, ue_id, drx_rf, &T, &want, &i_s);
    const uint64_t f_now = from / p->spf;
    /* An occasion may start after its frame: begin one cycle back. */
    const uint64_t f0 = f_now >= T ? f_now - T : 0u;
    for (uint64_t f = f0; f <= f_now + 3u * T; f++) {
        if ((f + p->cfg.paging.pf_offset) % T != want) continue;
        uint64_t mo[PLAN_PO_MO_MAX];
        const int n = po_slots(p, f, i_s, mo, PLAN_PO_MO_MAX);
        if (n <= 0 || mo[0] < from) continue;
        struct plan_po *free_po = NULL, *po = NULL;
        for (unsigned i = 0; i < PLAN_PAGING_POS; i++) {
            struct plan_po *e = &p->po[i];
            if (e->used && e->mo[0] == mo[0]) { po = e; break; }
            if (!e->used && !free_po) free_po = e;
        }
        if (po) {
            for (unsigned i = 0; i < po->n; i++) if (same_identity(&po->page[i].rec, rec)) return 0;
            if (po->n >= PLAN_PAGING_RECS || po->pdu_len) {
                /* full, or its message is already formed: the next cycle */
                p->st.paging_deferred++;
                continue;
            }
        } else {
            if (!free_po) return -ENOSPC;
            po = free_po;
            memset(po, 0, sizeof(*po));
            po->used = 1u;
            po->n_mo = (uint8_t)n;
            memcpy(po->mo, mo, (size_t)n * sizeof(mo[0]));
        }
        po->page[po->n].ue_id = ue_id;
        po->page[po->n].drx_rf = drx_rf;
        po->page[po->n].rec = *rec;
        po->n++;
        return 0;
    }
    return -ENOSPC;
}

int plan_paging_add(struct plan *p, uint16_t ue_id, uint16_t drx_rf, const struct plan_paging_record *rec)
{
    PLAN_OWNER(p, -EPERM);
    if (!p->cfg.paging.default_cycle_rf || !p->ops.rrc || !p->ops.rrc->paging_pdu) return -ENOTSUP;
    /* UE_ID: 5G-S-TMSI mod 1024 (without eDRX); the F1AP cycles are the
     * PagingCycle values. */
    if (!rec || ue_id >= 1024u || rec->id_type > PLAN_PAGING_FULL_I_RNTI) return -EINVAL;
    if (drx_rf && drx_rf != 32u && drx_rf != 64u && drx_rf != 128u && drx_rf != 256u) return -EINVAL;
    if (!p->aligned) return -EAGAIN;
    return page_queue(p, ue_id, drx_rf, rec, p->next_target);
}

/* The next modification period boundary after absolute frame f: SFN mod m
 * = 0 (TS 38.331 5.2.2.2.2; the SFN is the frame mod 1024, TS 38.211 4.3.1). */
static uint64_t mod_boundary_after(const struct plan *p, uint64_t f)
{
    const uint64_t m = p->cfg.paging.mod_period_rf;
    for (uint64_t b = f + 1u;; b++)
        if ((b % 1024u) % m == 0u) return b;
}

int plan_paging_short_message(struct plan *p, uint8_t bits, uint64_t *end_abs)
{
    PLAN_OWNER(p, -EPERM);
    const struct plan_paging_cfg *g = &p->cfg.paging;
    if (!g->default_cycle_rf || !g->mod_period_rf) return -ENOTSUP;
    if (!bits) return -EINVAL;
    if (!p->aligned) return -EAGAIN;
    /* From the first frame no slot of which is planned yet. */
    const uint64_t from = (p->next_target + p->spf - 1u) / p->spf;
    uint64_t end = mod_boundary_after(p, from);
    /* SPEC[TS 38.304 7.1]: "The UE monitors one paging occasion (PO) per DRX cycle." */
    if (end - from < g->default_cycle_rf) end = mod_boundary_after(p, end);
    if (p->sm_bits && p->sm_end_frame > p->live / p->spf) {
        p->sm_bits |= bits;
        if (end > p->sm_end_frame) p->sm_end_frame = end;
    } else {
        p->sm_bits = bits; p->sm_from_frame = from; p->sm_end_frame = end;
    }
    if (end_abs) *end_abs = p->sm_end_frame * p->spf;
    GNB_INFO("paging-short-message", "Short Message 0x%02x in every paging occasion of frames %llu..%llu",
             (unsigned)p->sm_bits, (unsigned long long)p->sm_from_frame, (unsigned long long)p->sm_end_frame);
    return 0;
}

/* At the start of frame f: while a Short Message runs, each paging
 * occasion of f, if f is a paging frame, carries it - records or not. The
 * paging frames of any UE_ID are the frames with (SFN + PF_offset) mod
 * (T div N) = 0.
 * SPEC[TS 38.331 5.2.2.2.2]: "UEs in RRC_IDLE or in RRC_INACTIVE while SDT procedure is not ongoing shall monitor for SI change indication in its own paging occasion(s)"
 */
static void short_message_pos(struct plan *p, uint64_t f)
{
    const struct plan_paging_cfg *g = &p->cfg.paging;
    if (!p->sm_bits || f < p->sm_from_frame || f >= p->sm_end_frame) return;
    if ((f + g->pf_offset) % g->n_divisor != 0u) return;
    for (unsigned i_s = 0; i_s < g->ns; i_s++) {
        uint64_t mo[PLAN_PO_MO_MAX];
        const int n = po_slots(p, f, i_s, mo, PLAN_PO_MO_MAX);
        if (n <= 0) continue;
        struct plan_po *po = NULL, *free_po = NULL;
        for (unsigned i = 0; i < PLAN_PAGING_POS; i++) {
            struct plan_po *e = &p->po[i];
            if (e->used && e->mo[0] == mo[0]) { po = e; break; }
            if (!e->used && !free_po) free_po = e;
        }
        if (!po) {
            if (!free_po) {
                GNB_WARN("paging-short-message-lost", "frame %llu occasion %u: no room", (unsigned long long)f, i_s);
                continue;
            }
            po = free_po;
            memset(po, 0, sizeof(*po));
            po->used = 1u;
            po->n_mo = (uint8_t)n;
            memcpy(po->mo, mo, (size_t)n * sizeof(mo[0]));
        }
        po->short_msg = p->sm_bits;
    }
}

/* Occasions whose monitoring occasions have all passed: their records are
 * done, or, when one of them could not be sent, go to the UE's next one. */
void plan_paging_expire(struct plan *p, uint64_t abs)
{
    for (unsigned i = 0; i < PLAN_PAGING_POS; i++) {
        struct plan_po *e = &p->po[i];
        if (!e->used || e->mo[e->n_mo - 1u] >= abs) continue;
        int all = !e->failed;
        for (unsigned m = 0; m < e->n_mo; m++) all &= e->sent[m];
        struct plan_page again[PLAN_PAGING_RECS];
        const unsigned n = e->n;
        memcpy(again, e->page, n * sizeof(again[0]));
        e->used = 0u;
        if (all) { p->st.paging_records += n; continue; }
        for (unsigned k = 0; k < n; k++) {
            p->st.paging_deferred++;
            if (page_queue(p, again[k].ue_id, again[k].drx_rf, &again[k].rec, abs) != 0)
                GNB_WARN("paging-lost", "UE_ID %u: no paging occasion has room", again[k].ue_id);
        }
    }
}

/* The Paging message in this slot, for every occasion one of whose
 * monitoring occasions it is. */
void plan_paging_service(struct plan *p, struct plan_slot *s)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    if (s->abs % p->spf == 0u) short_message_pos(p, s->abs / p->spf);
    for (unsigned i = 0; i < PLAN_PAGING_POS; i++) {
        struct plan_po *e = &p->po[i];
        if (!e->used) continue;
        unsigned m = 0;
        while (m < e->n_mo && e->mo[m] != s->abs) m++;
        if (m == e->n_mo || e->sent[m]) continue;
        if (e->n && !e->pdu_len) {
            struct plan_paging_record rec[PLAN_PAGING_RECS];
            for (unsigned k = 0; k < e->n; k++) rec[k] = e->page[k].rec;
            uint32_t len = 0;
            if (p->ops.rrc->paging_pdu(p->ops.rrc->user, rec, e->n, e->pdu, sizeof(e->pdu), &len) != 0 ||
                len == 0u || len > sizeof(e->pdu)) {
                GNB_WARN("paging-encode-failed", "slot %u.%u: %u records", s->sfn, s->slot, e->n);
                e->failed = 1u;
                continue;
            }
            e->pdu_len = len;
        }
        struct plan_mark mark; plan_slot_mark(s, &mark);
        /* A candidate of the paging search space. */
        uint8_t pos[16];
        const unsigned nc = oai_sched_dl_candidates(c, p->cfg.paging.search_space_id == 0u ? OAI_SS_TYPE0 : OAI_SS_COMMON,
                                                    pos, 16u);
        const unsigned L = p->cfg.radio->common_pdcch_aggregation_level;
        int cce = -1;
        for (unsigned k = 0; k < nc; k++) {
            const uint64_t msk = ((L >= 64u) ? ~0ull : ((1ull << L) - 1ull)) << pos[k];
            if (s->cce[0] & msk) continue;
            s->cce[0] |= msk; cce = (int)pos[k]; break;
        }
        int rc;
        if (!e->n) {
            /* Only the Short Message: a PDCCH, no PDSCH (TS 38.212 Table 7.3.1.2.1-1). */
            rc = cce < 0 ? -1 : oai_sched_add_paging(c, s->sfn, s->slot, NULL, 0u, 0u, 0u, e->short_msg,
                                                     &s->dl_tti, (uint8_t)cce, 0u, NULL);
            if (rc != 0) {
                plan_slot_rollback(s, &mark);
                GNB_WARN("paging-slot-busy", "slot %u.%u: Short Message cce=%d rc=%d", s->sfn, s->slot, cce, rc);
                e->failed = 1u;
                continue;
            }
            e->sent[m] = 1u;
            p->st.paging_short_messages++;
            continue;
        }
        /* The first PRBs of CORESET#0's bandwidth free on the slot's data
         * symbols. */
        const uint16_t n_rb = oai_sched_paging_prbs(c, e->pdu_len);
        const uint16_t sym = oai_sched_dl_data_sym(c);
        int rb = -1;
        for (uint16_t k = 0; n_rb && k + n_rb <= c->coreset0_bwp_size; k++)
            if (gnb_prb_grid_is_free_sym(&s->dl, (uint16_t)(c->coreset0_bwp_start + k), n_rb, sym)) { rb = k; break; }
        uint8_t *buf; uint32_t cap;
        const int pi = (cce < 0 || rb < 0) ? -1 : plan_slot_tb_open(s, &buf, &cap);
        struct oai_dl_tb tb = { buf, cap, 0, 0, 0 };
        rc = pi < 0 ? -1 : oai_sched_add_paging(c, s->sfn, s->slot, e->pdu, e->pdu_len, (uint16_t)rb, n_rb,
                                                e->short_msg, &s->dl_tti, (uint8_t)cce, (uint16_t)pi, &tb);
        if (rc != 0) {
            plan_slot_rollback(s, &mark);
            GNB_WARN("paging-slot-busy", "slot %u.%u: cce=%d rb=%d pdu=%d rc=%d", s->sfn, s->slot, cce, rb, pi, rc);
            e->failed = 1u;
            continue;
        }
        plan_slot_tb_commit(s, tb.len, (uint16_t)pi);
        e->sent[m] = 1u;
        p->st.paging_tbs++;
        if (e->short_msg) p->st.paging_short_messages++;
    }
}

/* The paging configuration against the cell: every paging occasion of
 * every paging frame exists and each of its monitoring occasions is a slot
 * that can carry the message. 0, or -1 with the reason logged. */
int plan_paging_check(const struct plan *p)
{
    const struct plan_paging_cfg *g = &p->cfg.paging;
    if (!g->default_cycle_rf) return 0;
    /* SPEC[TS 38.331 6.3.2]: "PagingCycle ::= ENUMERATED {rf32, rf64, rf128, rf256}" */
    const unsigned T = g->default_cycle_rf;
    if (T != 32u && T != 64u && T != 128u && T != 256u) {
        GNB_ERROR("paging-config-refused", "defaultPagingCycle %u is not a PagingCycle value", T);
        return -1;
    }
    /* nAndPagingFrameOffset: oneT NULL, halfT INTEGER (0..1), quarterT (0..3), oneEighthT (0..7),
     * oneSixteenthT (0..15) -- T div N and PF_offset below it. */
    const unsigned d = g->n_divisor;
    if ((d != 1u && d != 2u && d != 4u && d != 8u && d != 16u) || g->pf_offset >= d) {
        GNB_ERROR("paging-config-refused", "nAndPagingFrameOffset: T div N %u with PF_offset %u", d, g->pf_offset);
        return -1;
    }
    /* SPEC[TS 38.331 6.3.2]: "ns ENUMERATED {four, two, one}," */
    if (g->ns != 1u && g->ns != 2u && g->ns != 4u) {
        GNB_ERROR("paging-config-refused", "ns %u", g->ns);
        return -1;
    }
    if (g->n_first_mo && g->n_first_mo != g->ns) {
        /* one starting occasion per PO of the frame */
        GNB_ERROR("paging-config-refused", "firstPDCCH-MonitoringOccasionOfPO has %u values for Ns %u", g->n_first_mo, g->ns);
        return -1;
    }
    if (g->mo_per_ssb > 4u || p->cfg.radio->ssb_count * (g->mo_per_ssb ? g->mo_per_ssb : 1u) > PLAN_PO_MO_MAX) {
        GNB_ERROR("paging-config-refused", "nrofPDCCH-MonitoringOccasionPerSSB-InPO %u", g->mo_per_ssb);
        return -1;
    }
    /* SPEC[TS 38.331 6.3.2]: "modificationPeriodCoeff ENUMERATED {n2, n4, n8, n16}," - m = coeff x T */
    if (g->mod_period_rf) {
        const unsigned k = g->mod_period_rf / T;
        if (g->mod_period_rf % T || (k != 2u && k != 4u && k != 8u && k != 16u)) {
            GNB_ERROR("paging-config-refused", "modification period %u frames is not n2..n16 x defaultPagingCycle %u",
                      (unsigned)g->mod_period_rf, T);
            return -1;
        }
    }
    if (g->search_space_id == 0u) {
        /* SPEC[TS 38.304 7.1]: "When SearchSpaceId = 0 is configured for pagingSearchSpace, Ns is either 1 or 2." */
        if (g->ns > 2u || g->n_first_mo) {
            GNB_ERROR("paging-config-refused", "pagingSearchSpace 0 with Ns %u / firstPDCCH-MonitoringOccasionOfPO", g->ns);
            return -1;
        }
    } else if (g->ss_period_slots == 0u || g->ss_offset_slots >= g->ss_period_slots) {
        GNB_ERROR("paging-config-refused", "pagingSearchSpace %u: period %u offset %u", g->search_space_id,
                  g->ss_period_slots, g->ss_offset_slots);
        return -1;
    }
    /* Paging frames are the frames with (SFN + PF_offset) mod (T div N) = 0,
     * whatever T is; the pattern and the occasions repeat within 1024 frames. */
    for (uint64_t f = 0; f < 1024u; f++) {
        if ((f + g->pf_offset) % d != 0u) continue;
        for (unsigned i_s = 0; i_s < g->ns; i_s++) {
            uint64_t mo[PLAN_PO_MO_MAX];
            const int n = po_slots(p, f, i_s, mo, PLAN_PO_MO_MAX);
            if (n <= 0) {
                GNB_ERROR("paging-config-refused", "paging frame %llu has no paging occasion %u within %u frames",
                          (unsigned long long)f, i_s, T);
                return -1;
            }
            for (int k = 0; k < n; k++) {
                const uint16_t sl = (uint16_t)(mo[k] % p->spf);
                if (!plan_slot_carries_pdsch(p, sl)) {
                    GNB_ERROR("paging-config-refused", "paging occasion %u of frame %llu monitors slot %u, "
                              "which carries no PDSCH", i_s, (unsigned long long)f, sl);
                    return -1;
                }
            }
        }
    }
    return 0;
}
