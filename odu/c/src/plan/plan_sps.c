/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_sps.c - semi-persistent downlink scheduling (TS 38.321 5.8.1): the
 * assignment a UE is given, the activation and release PDCCHs on its
 * CS-RNTI (TS 38.213 10.2), the occasions sent with no PDCCH, and the
 * retransmission of a block the UE did not decode (TS 38.321 5.3.1).
 */
#include "plan_internal.h"
#include "sched/gnb_harq_cb.h"
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "plan/plan_emit.h"
#include "mac/mac_tbs.h"

#include <errno.h>
#include <string.h>

/* ---- semi-persistent downlink assignment (TS 38.321 5.8.1) ---------------- */

/* What an occasion's block keeps back from its TBS when it is assembled
 * (the room plan_tb_assemble leaves for the MAC's last subheader). */
#define SPS_ASSEMBLY_RESERVE 3u

uint32_t plan_sps_capacity(struct plan *p, const struct plan_ue_sps *sps)
{
    const uint32_t re_per_prb = oai_sched_dl_re_per_prb(p->cfg.cell, /*fmt11=*/0);
    if (re_per_prb == 0u) return 0u;
    const uint32_t tbs = mac_tbs_std(0u, sps->mcs, sps->rb_size, re_per_prb, 1u);
    return tbs > SPS_ASSEMBLY_RESERVE ? tbs - SPS_ASSEMBLY_RESERVE : 0u;
}

/* The assignment exists for the UE's periodic traffic (TS 38.321 5.8.1:
 * "the MAC entity shall consider sequentially that the Nth downlink
 * assignment occurs in the slot" of each occasion): a DCI sent for that
 * traffic before the occasion empties the buffer the occasion was
 * configured for, and the occasion goes out with nothing - a DCI and its
 * CCEs spent, the occasion's resource blocks idle. The dynamic scheduler
 * leaves the UE's data to the next occasion when that occasion carries all
 * of it (no SRB data, no more than the block holds, its HARQ process free)
 * and comes before the oldest packet's delay budget - the smallest Packet
 * Delay Budget of the UE's channels (TS 23.501 5.7.3.4) - runs out. */
int plan_sps_holds(struct plan *p, struct gnb_ue_ctx *u, struct plan_uex *x, uint64_t abs)
{
    if (x->sps.period_slots == 0u || x->sps_pending || abs < x->sps_from_abs) return 0;
    int srb = 0;
    const uint32_t q = plan_ue_dl_pending(p, u, &srb);
    if (q == 0u || srb || q > plan_sps_capacity(p, &x->sps)) return 0;
    const uint64_t next = abs + (x->sps.offset_slots + x->sps.period_slots - abs % x->sps.period_slots) %
                                x->sps.period_slots;
    if (u->dl[plan_sps_pid(p, &x->sps, next) % gnb_capacity_harq_processes()].state == GNB_HARQ_TX) return 0;
    const unsigned mu = p->cfg.cell->scs_common;
    const uint64_t wait_ms = ((next - abs) + (1u << mu) - 1u) >> mu;
    const struct gnb_cell_ue *e = plan_cue_of(p, u);
    const uint16_t pdb = qos_ue_pdb_ms(&e->qos);
    const uint64_t age = e->dl_hol_valid ? (uint64_t)(uint32_t)((uint32_t)p->sched.now_ms - e->dl_hol_ms) : 0u;
    return pdb != 0u && age + wait_ms < pdb;
}

unsigned plan_semipersistent_at(struct plan *p, const struct gnb_ue_ctx *u, uint64_t abs, int ul,
                                uint16_t rb_start, uint16_t rb_size, int *overlap)
{
    unsigned n = 0u;
    if (overlap) *overlap = 0;
    for (unsigned i = gnb_sched_ue_next(&p->sched.core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&p->sched.core, i + 1u)) {
        const struct plan_uex *x = &p->uex[i];
        if (!x->used || p->sched.core.ue[i].rnti == u->rnti) continue;
        const uint32_t per = ul ? x->cg.period_slots : x->sps.period_slots;
        const uint32_t off = ul ? x->cg.offset_slots : x->sps.offset_slots;
        if (per == 0u || abs % per != off) continue;
        n++;
        const uint32_t s0 = ul ? x->cg.rb_start : x->sps.rb_start, sn = ul ? x->cg.rb_size : x->sps.rb_size;
        if (overlap && (uint32_t)rb_start < s0 + sn && s0 < (uint32_t)rb_start + rb_size) *overlap = 1;
    }
    return n;
}

int plan_ue_sps(struct plan *p, uint32_t ue_id, uint16_t cs_rnti, const struct plan_ue_sps *sps, int activate)
{
    PLAN_OWNER(p, -EPERM);
    struct gnb_ue_ctx *u = plan_ue_by_id(p, ue_id);
    if (!u) return -ENOENT;
    if (cs_rnti == 0u || cs_rnti == u->rnti) return -EINVAL;
    struct plan_uex *x = plan_uex_of(p, u);
    if (activate) {
        const struct gnb_cell_params *c = p->cfg.cell;
        if (!sps || sps->period_slots == 0u || sps->offset_slots >= sps->period_slots ||
            sps->rb_size == 0u || (uint32_t)sps->rb_start + sps->rb_size > c->coreset0_bwp_size ||
            sps->mcs >= 29u || sps->n_harq == 0u || sps->n_harq > gnb_capacity_harq_processes() ||
            sps->k1_index > 7u)
            return -EINVAL;
        /* SPEC[TS 38.213 9.2.3]: "For DCI format 1_0, the PDSCH-to-HARQ_feedback timing indicator field values map to {1, 2, 3, 4, 5, 6, 7, 8}"
         * The activation is a DCI format 1_0, so its K1 is that set's, and
         * the occasion's feedback has to land in an uplink slot. */
        if (!gnb_slot_is_ul(c, (uint16_t)((sps->offset_slots + sps->k1_index + 1u + plan_koffset_cell_slots(p)) % p->spf)))
            return -EINVAL;
        /* The semi-static codebook only: a dynamic one counts the DCIs a
         * downlink assignment carries (the DAI of TS 38.213 9.1.3.1), and
         * an occasion of this assignment has none - its HARQ-ACK is
         * appended to that codebook, which this scheduler does not build. */
        if (p->cfg.radio->pdsch_harq_ack_codebook != 0u) return -EOPNOTSUPP;
        /* Its processes carry HARQ-ACK: an occasion is retransmitted on a
         * NACK (TS 38.321 5.3.1), which a process with downlinkHARQ-
         * FeedbackDisabled never reports. */
        for (unsigned i = 0; i < sps->n_harq; i++)
            if ((p->cfg.radio->dl_harq_feedback_disabled >> (i % 32u)) & 1u) return -EINVAL;
        /* ... whose occasions are the K1 values of its set: a K1 outside it
         * names a HARQ-ACK the codebook has no bit for.
         * SPEC[TS 38.213 9.1.2.1]: "If the UE is configured to monitor PDCCH for DCI format 1_1/1_3 and is not configured to monitor PDCCH" */
        {   uint8_t set[8];
            const unsigned n = gnb_type1_k1_set(p->cfg.radio, set);
            int in = 0;
            for (unsigned i = 0; i < n; i++) in |= set[i] == sps->k1_index + 1u;
            if (!in) return -EINVAL; }
        /* An occasion alone in its slot's codebook is acknowledged with one
         * bit (TS 38.213 9.1.2) on the UE's format-0 resource, in a slot no
         * later booking can move: an assignment whose feedback slots meet
         * another UE's format-0 shifts there - its SR occasion, its own
         * assignment's bit - is refused, over the next sixteen occasions.
         * Format 2 is taken only when a dynamic block joins the occasion's
         * slot, and that booking checks the block then (pucch_clash: another
         * UE's CSI report or format-2 booking); dynamic bookings already made
         * are not structure either - an occasion whose slot one still holds
         * is skipped when served. */
        {   const uint64_t first = p->live + (sps->offset_slots + sps->period_slots - p->live % sps->period_slots) %
                                             sps->period_slots;
            for (unsigned k = 0; k < 16u; k++) {
                const uint64_t occ = first + (uint64_t)k * sps->period_slots;
                const uint64_t fb = occ + sps->k1_index + 1u + plan_koffset_ue_slots(p, u, occ);
                if (plan_uci_clash(p, NULL, u, fb, 0, 1u)) return -EBUSY;
                /* The occasion's PDSCH is one the PHY carries in its slot
                 * (policy max_ues_per_slot_dl) beside the other UEs'
                 * occasions there, on resource blocks none of them holds. */
                int ov = 0;
                const unsigned others = plan_semipersistent_at(p, u, occ, 0, sps->rb_start, sps->rb_size, &ov);
                if (ov || (p->sched.core.max_ues_per_slot_dl && others >= p->sched.core.max_ues_per_slot_dl)) return -EBUSY;
            } }
        x->sps = *sps;
        x->sps_from_abs = UINT64_MAX;      /* until the activation PDCCH goes out */
        x->sps_pending = 1u;
        /* The processes the assignment owns are not the dynamic
         * scheduler's to give (TS 38.321 5.8.1). */
        u->dl_harq_reserved = 0u;
        for (unsigned i = 0; i < sps->n_harq; i++) u->dl_harq_reserved |= 1u << i;
    } else {
        x->sps_pending = 2u;
    }
    x->sps_cs_rnti = cs_rnti;
    GNB_INFO_UE("sps-pending", u->rnti, "%s on CS-RNTI %#06x", activate ? "activation" : "release", cs_rnti);
    return 0;
}

const struct plan_ue_sps *plan_sps_due(const struct plan *p, const struct plan_uex *x, uint64_t abs)
{
    (void)p;
    if (!x->used || x->sps.period_slots == 0u || abs < x->sps_from_abs) return NULL;
    return abs % x->sps.period_slots == x->sps.offset_slots ? &x->sps : NULL;
}

uint8_t plan_sps_pid(const struct plan *p, const struct plan_ue_sps *sps, uint64_t abs)
{
    /* SPEC[TS 38.321 5.8.1]: "For configured downlink assignments without harq-ProcID-Offset, the HARQ Process ID associated with the slot"
     * The periodicity is configured here in slots, and CURRENT_slot is the
     * absolute slot, so the equation is floor(abs / period) modulo the
     * processes. */
    (void)p;
    return (uint8_t)((abs / sps->period_slots) % sps->n_harq);
}

static uint8_t sps_pending(const struct plan_uex *x) { return x->sps_pending; }

static int sps_build(struct plan *p, struct plan_slot *s, const struct plan_uex *x, uint8_t cce)
{
    return oai_sched_add_sps_dci(p->cfg.cell, &s->dl_tti, x->sps_cs_rnti, x->sps_pending == 1u,
                                 x->sps.rb_start, x->sps.rb_size, x->sps.mcs, x->sps.k1_index, cce);
}

static void sps_sent(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, struct plan_uex *x)
{
    if (x->sps_pending == 1u) {
        x->sps_from_abs = s->abs + 1u;
    } else {
        memset(&x->sps, 0, sizeof(x->sps));
        u->dl_harq_reserved = 0u;
    }
    GNB_INFO_UE("sps-dci", u->rnti, "slot %u.%u: %s on CS-RNTI %#06x", s->sfn, s->slot,
                x->sps_pending == 1u ? "activation" : "release", x->sps_cs_rnti);
    x->sps_pending = 0u;
    p->st.sps_dcis++;
}

/* The activation and release PDCCHs of the assignment (TS 38.213 10.2):
 * the configured-scheduling service with the assignment's ops. */
void plan_sps_dci_service(struct plan *p, struct plan_slot *s)
{
    static const struct plan_cs_dci_ops ops = { sps_pending, sps_build, sps_sent };
    plan_cs_dci_service(p, s, &ops);
}

/* The PDSCH of an occasion: the configured assignment, no PDCCH, and the
 * HARQ-ACK on the K1 the activation named. */
int plan_sps_serve_ue(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, const struct plan_ue_sps *sps)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    struct plan_uex *x = plan_uex_of(p, u);
    struct gnb_cell_ue *e = plan_cue_of(p, u);
    const uint16_t dsym = plan_slot_dl_sym(p, s);
    const uint8_t pid = plan_sps_pid(p, sps, s->abs);
    struct gnb_harq_proc *hp = &u->dl[pid % gnb_capacity_harq_processes()];
    if (hp->state == GNB_HARQ_TX) return 0;      /* its last block is still unacknowledged */
    const uint32_t room = plan_sps_capacity(p, sps);
    if (room == 0u) return 0;
    /* In a measurement gap the UE receives nothing on the DL-SCH: the
     * occasion is skipped, the data waits for the next one.
     * SPEC[TS 38.321 5.14]: "not receive on DL-SCH." */
    if (plan_gap(p, u, s->abs, 0u, 14u)) return 0;
    /* The PHY's capability: PDSCHs one slot carries (policy
     * max_ues_per_slot_dl), the slot's broadcast, RAR and Msg4 among them.
     * The data waits for the next occasion or a DCI. */
    {   const unsigned cap = p->sched.core.max_ues_per_slot_dl;
        if ((cap && s->dl_tti.n_type1 >= cap) || plan_slot_tb_room(s) == 0u) {
            GNB_WARN_UE("sps-slot-full", u->rnti, "slot %u.%u: the occasion finds %u PDSCHs of %u there", s->sfn, s->slot,
                        (unsigned)s->dl_tti.n_type1, cap);
            return 0;
        } }
    const uint32_t tbs = room + SPS_ASSEMBLY_RESERVE;
    /* The occasion's HARQ-ACK slot (the K1 the activation named) must
     * have a PUCCH for it (policy max_pucchs_per_slot). */
    if (!plan_uci_pucch_room(p, u, s->abs + (uint64_t)sps->k1_index + 1u + plan_koffset_ue_slots(p, u, s->abs))) return 0;
    /* ... and none of another UE's format-2 PUCCHs on this UE's block: a
     * dynamic booking made before the assignment was activated (a format-2
     * PUCCH separates no UEs, TS 38.211 6.3.2.5). The data waits for the
     * next occasion or a DCI. */
    {   const uint64_t fb = s->abs + (uint64_t)sps->k1_index + 1u + plan_koffset_ue_slots(p, u, s->abs);
        /* Format 0 when the occasion is the only block acknowledged there
         * (TS 38.213 9.1.2), format 2 otherwise. */
        const int alone = gnb_harq_dl_fb_count(u, plan_sfn_of(p, fb), (uint8_t)plan_slot_of(p, fb)) == 0u;
        if (plan_uci_clash(p, plan_slot_get(p, fb), u, fb, !alone, alone ? 1u : 0u)) return 0; }
    uint8_t *sink; uint32_t cap;
    const int pi = plan_slot_tb_open(s, &sink, &cap);
    if (pi < 0 || tbs > cap) return 0;
    struct plan_mark mark; plan_slot_mark(s, &mark);
    /* The assignment's resource blocks, in CORESET#0's window as the
     * activation named them. */
    if (gnb_prb_grid_reserve_sym(&s->dl, (uint16_t)(c->coreset0_bwp_start + sps->rb_start), sps->rb_size, dsym) < 0) {
        p->st.dl_prb_collisions++;
        plan_slot_rollback(s, &mark);
        return 0;
    }
    static _Thread_local struct plan_tb w;
    plan_tb_begin(&w, p, u, x);
    static _Thread_local uint8_t tbuf[PLAN_ARENA_BYTES];
    const uint32_t tb_len = plan_tb_assemble(&w, room, tbuf, cap);
    if (tb_len == 0u) { plan_slot_rollback(s, &mark); return 0; }
    (void)gnb_harq_new_tx(u, GNB_DL, pid, sps->mcs, sps->rb_start, sps->rb_size,
                          PLAN_LCID_RAW, tbuf, tb_len, s->sfn, (uint8_t)s->slot);
    /* No DCI 1_1 scheduled this block (the process may remember one from a
     * dynamic block before): for the Type-1 codebook an SPS PDSCH is one of
     * the receptions alone with which the UE acknowledges only it.
     * SPEC[TS 38.213 9.1.2]: "SPS PDSCH(s) with transport blocks having enabled HARQ-ACK information report, or"
     */
    hp->fmt11 = 0u;
    uint32_t out_tbs = 0;
    if (oai_sched_add_sps_pdsch(c, u->rnti, tbuf, tb_len, sps->mcs, /*rv*/0u, sps->rb_start, sps->rb_size,
                                (uint16_t)pi, &s->dl_tti, sink, cap, &out_tbs) != 0) {
        gnb_harq_dl_hold(u, pid);
        plan_slot_rollback(s, &mark);
        return 0;
    }
    plan_tb_commit(&w, e);
    plan_slot_tb_commit(s, out_tbs, (uint16_t)pi);
    /* The acknowledgement, as a dynamic assignment's: the K1 the activation
     * named, on the UE's PUCCH resource. */
    const uint64_t fb = s->abs + (uint64_t)sps->k1_index + 1u + plan_koffset_ue_slots(p, u, s->abs);   /* DCI 1_0: K1 of {1..8} */
    if (plan_uci_book_dl_ack(p, u, pid, fb, (uint8_t)(sps->k1_index + 1u), 0u, plan_uci_harq_bits(p, u)) != 0)
        GNB_WARN_UE("sps-pucch-unbooked", u->rnti, "HARQ-ACK slot %llu: no PUCCH resource", (unsigned long long)fb);
    p->st.sps_pdschs++; p->st.dl_tbs++; p->st.dl_bytes += out_tbs;
    s->data_prb[0] = (uint16_t)(s->data_prb[0] + sps->rb_size); p->st.dl_data_prbs += sps->rb_size;
    GNB_DEBUG_UE("sps-pdsch", u->rnti, "slot %u.%u: %u B on %u RBs from %u, pid %u", s->sfn, s->slot,
                 out_tbs, sps->rb_size, sps->rb_start, pid);
    x->pdsch_slot1 = s->abs + 1u;
    return 1;
}

/* A semi-persistent block the UE did not decode: it goes out again on the
 * assignment's resource blocks with the next redundancy version, scheduled
 * by a downlink assignment on the UE's CS-RNTI - the only way the UE is
 * told which process a block without an occasion belongs to.
 * SPEC[TS 38.321 5.3.1]: "else if a downlink assignment for this PDCCH occasion has been received for this Serving Cell on the PDCCH"
 * SPEC[TS 38.321 5.3.1]: "for the MAC entity's CS-RNTI or G-CS-RNTI:" */
int plan_sps_retx_ue(struct plan *p, struct plan_slot *s, struct gnb_ue_ctx *u, struct plan_uex *x)
{
    const struct gnb_cell_params *c = p->cfg.cell;
    if (x->sps_cs_rnti == 0u || u->dl_harq_reserved == 0u) return 0;
    struct gnb_harq_proc *hp = NULL;
    uint8_t pid = 0;
    for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
        if (!(u->dl_harq_reserved & (1u << i))) continue;
        if (u->dl[i].state == GNB_HARQ_NACKED && u->dl[i].tb_len > 0u) { hp = &u->dl[i]; pid = (uint8_t)i; break; }
    }
    if (!hp) return 0;
    /* The block keeps the K1 of its first transmission, so the slot it goes
     * out in is one whose acknowledgement reaches an uplink slot. */
    const uint8_t k1 = hp->fb_k1;
    const uint32_t koff = plan_koffset_ue_slots(p, u, s->abs);
    if (k1 == 0u || !gnb_slot_is_ul(c, (uint16_t)((s->slot + k1 + koff) % p->spf))) return 0;
    if (!plan_uci_pucch_room(p, u, s->abs + k1 + koff)) return 0;   /* its HARQ-ACK needs a PUCCH */
    const uint16_t dsym = plan_slot_dl_sym(p, s);
    uint8_t *sink; uint32_t cap;
    const int pi = plan_slot_tb_open(s, &sink, &cap);
    if (pi < 0 || hp->tb_len > cap) return 0;
    struct plan_mark mark; plan_slot_mark(s, &mark);
    if (gnb_prb_grid_reserve_sym(&s->dl, (uint16_t)(c->coreset0_bwp_start + hp->rb_start), hp->rb_size, dsym) < 0) {
        p->st.dl_prb_collisions++;
        plan_slot_rollback(s, &mark);
        return 0;
    }
    const int cce = plan_slot_dci_common(p, s);
    if (cce < 0) { plan_slot_rollback(s, &mark); return 0; }
    const uint32_t tb_len = hp->tb_len;
    static _Thread_local uint8_t tbuf[PLAN_ARENA_BYTES];
    if (tb_len > sizeof(tbuf)) { plan_slot_rollback(s, &mark); return 0; }
    if (!hp->tb) { plan_slot_rollback(s, &mark); return 0; }   /* no block kept (the store was full) */
    memcpy(tbuf, hp->tb, tb_len);
    const uint8_t mcs = hp->mcs;
    const uint16_t rb_start = hp->rb_start;
    const uint16_t rb_size = hp->rb_size;
    const int rv = gnb_harq_retx(u, GNB_DL, pid, s->sfn, (uint8_t)s->slot);
    if (rv < 0) { plan_slot_rollback(s, &mark); return 0; }   /* past maxHARQ-Tx: the block is dropped */
    struct gnb_dl_alloc da = { .pid = pid, .is_retx = 1, .send = { 1u, 0u } };
    uint32_t out_tbs = 0;
    if (oai_sched_add_cs_retx_dci(c, &s->dl_tti, x->sps_cs_rnti, rb_start, rb_size, mcs, (uint8_t)rv,
                                  pid, (uint8_t)(k1 - 1u), (uint8_t)cce) != 0 ||
        oai_sched_add_sps_pdsch(c, u->rnti, tbuf, tb_len, mcs, (uint8_t)rv, rb_start, rb_size,
                                (uint16_t)pi, &s->dl_tti, sink, cap, &out_tbs) != 0) {
        gnb_harq_dl_retx_cancel(u, &da);
        plan_slot_rollback(s, &mark);
        return 0;
    }
    plan_slot_tb_commit(s, out_tbs, (uint16_t)pi);
    const uint64_t fb = s->abs + k1 + koff;
    if (plan_uci_book_dl_ack(p, u, pid, fb, k1, 0u, plan_uci_harq_bits(p, u)) != 0)
        GNB_WARN_UE("sps-retx-pucch-unbooked", u->rnti, "HARQ-ACK slot %llu: no PUCCH resource", (unsigned long long)fb);
    p->st.sps_retxs++; p->st.dl_retx++; p->st.dl_tbs++; p->st.dl_bytes += out_tbs;
    s->data_prb[0] = (uint16_t)(s->data_prb[0] + rb_size); p->st.dl_data_prbs += rb_size;
    GNB_DEBUG_UE("sps-retx", u->rnti, "slot %u.%u: %u B on %u RBs from %u, pid %u rv %d on CS-RNTI %#06x",
                 s->sfn, s->slot, out_tbs, rb_size, rb_start, pid, rv, x->sps_cs_rnti);
    x->pdsch_slot1 = s->abs + 1u;
    return 1;
}
