/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_harq.c - the HARQ store and the per-UE HARQ processes of the
 * scheduler model (gnb_ue_sched.h): TS 38.321 5.3.2 (downlink), 5.4.2
 * (uplink), TS 38.214 Table 5.1.2.1-2 (redundancy versions).
 */
#include "gnb_sched_internal.h"
#include "common/gnb_capacity.h"
/* gnb_abs_slot(): the one (SFN, slot) -> absolute-slot fold, built on
 * TS 38.211 Table 4.3.2-1 rather than on a literal 20 per frame. */
#include "sched/gnb_slotmap.h"
/* mac_mcs_from_cqi(): the ONE CQI -> MCS mapping, derived from
 * TS 38.214 Table 5.2.2.1-2 and Table 5.1.3.1-1 rather than tabulated
 * twice. */
#include "mac/mac_sched.h"

#include <string.h>
#include <stdlib.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

/* Redundancy versions across repeated transmissions of one TB.
 *
 * TS 38.214 Table 5.1.2.1-2, "Applied redundancy version when
 * pdsch-AggregationFactor, pdsch-AggregationFactor-r19 or
 * repetitionNumber is present", gives the "rvid to be applied to nth
 * transmission occasion". For an rvid of 0 indicated by the DCI, that
 * row reads, for n mod 4 = 0, 1, 2, 3:
 *
 *     0    2    3    1
 *
 * which is this table. Table 6.1.2.1-2 says the same for PUSCH. The
 * order is specified, not a scheduler preference. */
uint8_t gnb_rv_seq(uint8_t nth) {
    static const uint8_t seq[4] = {0u, 2u, 3u, 1u};
    return seq[nth & 3u];
}

/* NDI must persist per HARQ process across free/reuse so that the UE's
 * new-data-vs-retransmission test stays valid. TS 38.321 5.3.2.2:
 *
 *   "For each received TB and associated HARQ information, the HARQ
 *    process shall: 1> if the NDI, when provided, has been toggled
 *    compared to the value of the previous received transmission ..."
 *
 * The comparison is against the previous transmission ON THAT PROCESS,
 * so the value has to survive the process being freed and reused; a
 * reset to zero would make a fresh grant read as a retransmission.
 * The first transmission on a process signals NDI=0 (which the reference
 * VNF uses for the whole registration procedure and the UE decodes);
 * every subsequent NEW TB on that process toggles NDI. We store the
 * "process has carried a TB" flag in the free top bit of `retx` (retx
 * count never exceeds maxHARQ-Tx=4). */
#define PROC_EVER_USED 0x80u

int gnb_harq_store_init(struct gnb_harq_store *h, uint32_t max_active, uint32_t processes)
{
    memset(h, 0, sizeof(*h));
    const uint32_t blocks = max_active * processes;
    if (blocks == 0u) return -1;
    h->max_active = max_active;
    h->mem = calloc((size_t)blocks, GNB_HARQ_TB_CAPACITY_BYTES);
    h->free_idx = calloc(blocks, sizeof(*h->free_idx));
    if (!h->mem || !h->free_idx) { gnb_harq_store_fini(h); return -1; }
    for (uint32_t i = 0; i < blocks; i++) h->free_idx[i] = blocks - 1u - i;
    h->n_free = h->blocks = blocks;
    return 0;
}

void gnb_harq_store_fini(struct gnb_harq_store *h)
{
    free(h->mem); free(h->free_idx);
    memset(h, 0, sizeof(*h));
}

/* A block of the cell's store for downlink process p; 0, or -1 when every
 * block is held (the process is not used for a new transmission). */
static int harq_block_take(struct gnb_ue_ctx *u, struct gnb_harq_proc *p)
{
    if (p->tb) return 0;
    struct gnb_harq_store *h = u->store;
    if (!h || h->n_free == 0u) {
        if (h) h->exhausted++;
        return -1;
    }
    const uint32_t idx = h->free_idx[--h->n_free];
    p->tb = h->mem + (size_t)idx * GNB_HARQ_TB_CAPACITY_BYTES;
    p->tb_block = idx + 1u;
    if (h->blocks - h->n_free > h->in_use_max) h->in_use_max = h->blocks - h->n_free;
    return 0;
}

static void harq_block_give(struct gnb_ue_ctx *u, struct gnb_harq_proc *p)
{
    if (!p->tb_block) return;
    struct gnb_harq_store *h = u->store;
    if (h && h->n_free < h->blocks) h->free_idx[h->n_free++] = p->tb_block - 1u;
    p->tb = NULL; p->tb_block = 0u;
}

/* A process leaving IDLE counts its UE active; the last one back makes it
 * idle again (struct gnb_harq_store: simultaneous users). */
static void proc_busy(struct gnb_ue_ctx *u, struct gnb_harq_proc *p)
{
    if (p->busy) return;
    p->busy = 1u;
    if (u->n_busy++ == 0u && u->store) {
        if (++u->store->active > u->store->active_max_seen) u->store->active_max_seen = u->store->active;
    }
}
void proc_idle(struct gnb_ue_ctx *u, struct gnb_harq_proc *p)
{
    p->state = GNB_HARQ_IDLE;
    harq_block_give(u, p);
    if (!p->busy) return;
    p->busy = 0u;
    if (u->n_busy && --u->n_busy == 0u && u->store && u->store->active) u->store->active--;
}

static struct gnb_harq_proc *pool(struct gnb_ue_ctx *u, enum gnb_harq_dir d) {
    return (d == GNB_DL) ? u->dl : u->ul;
}
static const struct gnb_harq_proc *cpool(const struct gnb_ue_ctx *u, enum gnb_harq_dir d) {
    return (d == GNB_DL) ? u->dl : u->ul;
}

/* ---- HARQ (TS 38.321 5.3.2.1 downlink, 5.4.2.1 uplink) -----------
 *
 * 5.3.2 is a container heading; the text is in 5.3.2.1:
 *   "The MAC entity includes a HARQ entity for each Serving Cell, which
 *    maintains a number of parallel HARQ processes. Each HARQ process
 *    is associated with a HARQ process identifier."
 *
 * and 5.4.2.1 for the uplink:
 *   "The MAC entity includes a HARQ entity for each Serving Cell with
 *    configured uplink (including the case when it is configured with
 *    supplementaryUplink), which maintains a number of parallel HARQ
 *    processes. The number of parallel UL HARQ processes per HARQ
 *    entity is specified in TS 38.214 [7]."
 *
 * Hence one pool per direction, with the count coming from
 * configuration rather than being fixed here. */

static int pick_new_proc(struct gnb_ue_ctx *u, enum gnb_harq_dir d) {
    const struct gnb_harq_proc *p = cpool(u, d);
    /* ... among those the grant's DCI format can name (harq_pid_limit). */
    const unsigned limit = u->harq_pid_limit[d == GNB_UL ? 1 : 0];
    const unsigned processes = limit && limit < gnb_capacity_harq_processes() ? limit : gnb_capacity_harq_processes();
    /* The processes a configured uplink grant owns are not the dynamic
     * scheduler's to give (TS 38.321 5.8.2). */
    const uint32_t reserved = d == GNB_UL ? u->ul_harq_reserved : u->dl_harq_reserved;
    /* 1) a never-used process (keeps the whole first cycle at NDI=0,
     *    exactly like the reference VNF). */
    for (unsigned i = 0; i < processes; i++)
        if (!(reserved & (1u << i)) && p[i].state == GNB_HARQ_IDLE && !(p[i].retx & PROC_EVER_USED)) return (int)i;
    /* 2) any IDLE (freed by ACK/CRC-pass). */
    for (unsigned i = 0; i < processes; i++)
        if (!(reserved & (1u << i)) && p[i].state == GNB_HARQ_IDLE) return (int)i;
    /* Every process is live. Reusing one would overwrite an unacknowledged TB. */
    return -1;
}

int gnb_harq_pick_new(struct gnb_ue_ctx *u, enum gnb_harq_dir d) {
    /* Simultaneous users: a UE with nothing in flight starts a transmission
     * only while fewer than max_active_ues UEs have one; it stays connected
     * and waits otherwise. */
    if (u->n_busy == 0u && u->store && u->store->max_active && u->store->active >= u->store->max_active) {
        u->store->waits++;
        return -1;
    }
    const int i = pick_new_proc(u, d);
    /* A downlink process carries its block's bytes for retransmission: it
     * takes one of the cell's store, or is not used this time. */
    if (i >= 0 && d == GNB_DL && harq_block_take(u, &u->dl[i]) != 0) return -1;
    return i;
}

uint8_t gnb_harq_new_tx(struct gnb_ue_ctx *u, enum gnb_harq_dir d, uint8_t pid,
                        uint8_t mcs, uint16_t rb_start, uint16_t rb_size,
                        uint8_t lcid, const uint8_t *tb, uint32_t tb_len,
                        uint16_t sfn, uint8_t slot) {
    const unsigned processes = gnb_capacity_harq_processes();
    if (processes == 0u || tb_len > GNB_HARQ_TB_CAPACITY_BYTES) {
        GNB_ERROR("harq-storage-capacity",
                  "pid=%u tb=%u exceeds configured/image HARQ storage; transmission refused",
                  pid, tb_len);
        return 0u;
    }
    struct gnb_harq_proc *p = &pool(u, d)[pid % processes];
    /* NDI: first use stays 0, reuse toggles. The UE's test is whether
     * it "has been toggled compared to the value of the previous
     * received transmission" (TS 38.321 5.3.2.2), so the toggle is
     * precisely what makes a reused process read as new data. */
    p->undo_ndi = p->ndi; p->undo_retx = p->retx; p->unsent = 0u;
    if (p->retx & PROC_EVER_USED) p->ndi ^= 1u;
    p->retx = PROC_EVER_USED;      /* retx count 0, ever-used sticky set */
    p->rv   = gnb_rv_seq(0);
    p->mcs  = mcs;
    p->rb_start = rb_start; p->rb_size = rb_size;
    p->lcid = lcid;
    p->tb_len = tb_len;
    if (tb && p->tb_len) {
        if (d == GNB_DL && harq_block_take(u, p) != 0) {
            GNB_ERROR("harq-store-full", "pid=%u: every block of the cell's HARQ store is held; the block is not kept "
                      "for retransmission", pid);
        } else {
            memcpy(p->tb, tb, p->tb_len);
        }
    }
    p->tx_sfn = sfn; p->tx_slot = slot;
    p->state = GNB_HARQ_TX;
    proc_busy(u, p);
    /* One block until gnb_harq_new_tx2 adds the second. */
    p->n_tb = 1u; p->tb2_len = 0u; p->retx2 = 0u; p->la[0] = p->la[1] = 0u;
    p->tb_sent[0] = 1u; p->tb_sent[1] = 0u;
    p->tb_pending[0] = p->tb_pending[1] = 0u;
    p->tb_nack[0] = p->tb_nack[1] = 0u;
    return p->ndi;
}

int gnb_harq_new_tx2(struct gnb_ue_ctx *u, uint8_t pid, uint8_t mcs2, uint8_t layers1,
                     uint8_t layers2, const uint8_t *tb2, uint32_t tb2_len)
{
    const unsigned processes = gnb_capacity_harq_processes();
    if (processes == 0u || !tb2 || tb2_len == 0u) return -1;
    struct gnb_harq_proc *p = &u->dl[pid % processes];
    if (p->state != GNB_HARQ_TX || p->n_tb != 1u) return -1;
    if (p->tb_len + tb2_len > GNB_HARQ_TB_CAPACITY_BYTES) {
        GNB_ERROR("harq-storage-capacity",
                  "pid=%u tb2=%u behind tb1=%u exceeds configured/image HARQ storage; second block refused",
                  pid, tb2_len, p->tb_len);
        return -1;
    }
    /* The second block's NDI toggles on its own history in this process
     * (TS 38.321 5.3.2.2 compares with "the previous received
     * transmission" of that block). */
    if (p->tb2_ever) p->ndi2 ^= 1u;
    p->tb2_ever = 1u;
    p->mcs2 = mcs2; p->rv2 = gnb_rv_seq(0); p->retx2 = 0u;
    p->layers = layers1; p->layers2 = layers2;
    memcpy(p->tb + p->tb_len, tb2, tb2_len);
    p->tb2_len = tb2_len;
    p->n_tb = 2u; p->tb_sent[1] = 1u;
    return (int)p->ndi2;
}

int gnb_harq_pick_retx(struct gnb_ue_ctx *u, enum gnb_harq_dir d) {
    if (!gnb_sched_policy_ready() || u->n_busy == 0u) return -1;   /* every process idle: none NACKed */
    const struct gnb_harq_proc *p = cpool(u, d);
    const uint8_t max_retx = policy()->harq_max_retx;
    /* A block of a configured grant or a semi-persistent assignment is
     * retransmitted by a PDCCH with CS-RNTI (TS 38.321 5.8.1, 5.8.2), not
     * by the dynamic scheduler: its process is not offered here either. */
    const uint32_t reserved = d == GNB_UL ? u->ul_harq_reserved : u->dl_harq_reserved;
    for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
        if (reserved & (1u << i)) continue;
        if (p[i].state != GNB_HARQ_NACKED) continue;
        if (d == GNB_DL && p[i].special_row != u->dl_slot_special) continue;   /* another row's block size */
        if (d == GNB_DL && p[i].n_tb) {
            /* A block still owed a retransmission within its budget. */
            if (p[i].tb_nack[0] && (uint8_t)(p[i].retx & ~PROC_EVER_USED) < max_retx) return (int)i;
            if (p[i].tb_nack[1] && p[i].retx2 < max_retx) return (int)i;
            continue;
        }
        if ((uint8_t)(p[i].retx & ~PROC_EVER_USED) < max_retx) return (int)i;
    }
    return -1;
}

int gnb_harq_retx(struct gnb_ue_ctx *u, enum gnb_harq_dir d, uint8_t pid,
                  uint16_t sfn, uint8_t slot) {
    if (!gnb_sched_policy_ready()) return -1;
    struct gnb_harq_proc *p = &pool(u, d)[pid % gnb_capacity_harq_processes()];
    uint8_t n = (uint8_t)(p->retx & ~PROC_EVER_USED);
    if (d == GNB_DL && p->n_tb) {
        /* Per block: the ones negatively acknowledged go out again with
         * the next RV (TS 38.214 Table 5.1.2.1-2); a block past its
         * budget is dropped; an acknowledged block stays home. */
        const uint8_t max_retx = policy()->harq_max_retx;
        unsigned sent = 0;
        if (p->unsent) {
            /* Held by gnb_harq_dl_hold: the first transmission, as built. */
            p->unsent = 0u;
            p->tb_sent[0] = p->tb_nack[0]; p->tb_sent[1] = p->tb_nack[1];
            p->tb_nack[0] = p->tb_nack[1] = 0u;
            p->tx_sfn = sfn; p->tx_slot = slot;
            p->state = GNB_HARQ_TX;
            return (int)(p->tb_sent[0] ? p->rv : p->rv2);
        }
        p->tb_sent[0] = p->tb_sent[1] = 0u;
        if (p->tb_nack[0]) {
            if (n < max_retx) { n++; p->retx = (uint8_t)(PROC_EVER_USED | n); p->rv = gnb_rv_seq(n); p->tb_sent[0] = 1u; sent++; }
            p->tb_nack[0] = 0u;
        }
        if (p->tb_nack[1]) {
            if (p->retx2 < max_retx) { p->retx2++; p->rv2 = gnb_rv_seq(p->retx2); p->tb_sent[1] = 1u; sent++; }
            p->tb_nack[1] = 0u;
        }
        if (!sent) {
            p->tb_len = 0; p->tb2_len = 0; p->n_tb = 0;
            proc_idle(u, p);              /* give up; keep NDI + ever-used */
            return -1;
        }
        p->tx_sfn = sfn; p->tx_slot = slot;
        p->state = GNB_HARQ_TX;
        return (int)(p->tb_sent[0] ? p->rv : p->rv2);
    }
    if (n >= policy()->harq_max_retx) {
        p->tb_len = 0;
        proc_idle(u, p);                  /* give up; keep NDI + ever-used */
        return -1;
    }
    n++;
    p->retx = (uint8_t)(PROC_EVER_USED | n);
    p->rv = gnb_rv_seq(n);               /* 0,2,3,1 */
    p->tx_sfn = sfn; p->tx_slot = slot;
    p->state = GNB_HARQ_TX;
    return (int)p->rv;
}

/* The process's state once no block awaits feedback. */
static void dl_resolve(struct gnb_ue_ctx *u, struct gnb_harq_proc *p) {
    if (p->tb_pending[0] || p->tb_pending[1]) return;
    if (p->tb_nack[0] || p->tb_nack[1]) { p->state = GNB_HARQ_NACKED; return; }
    p->tb_len = 0; p->tb2_len = 0; p->n_tb = 0;   /* NDI + ever-used persist */
    proc_idle(u, p);
}
void gnb_harq_dl_tb_ack(struct gnb_ue_ctx *u, uint8_t pid, uint8_t tb, int ack) {
    struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    if (p->state == GNB_HARQ_IDLE || tb >= 2u) return;
    if (tb >= (p->n_tb ? p->n_tb : 1u)) return;    /* the NACK a UE reports for an absent block */
    /* A bit for a block that is not outstanding while another one is:
     * the filler the UE reports for a block that stayed home
     * (TS 38.213 9.1.3.1), not a verdict on it. */
    if (!p->tb_pending[tb] && (p->tb_pending[0] || p->tb_pending[1])) return;
    p->tb_pending[tb] = 0u;
    p->tb_nack[tb] = (uint8_t)(ack ? 0u : 1u);
    /* The outer loop learns from the first transmission of a block sent at
     * the link-adaptation MCS only: a retransmission's outcome follows the
     * soft combining, and a block lowered for margin or capped for
     * signalling was not sent at the MCS the loop corrects. */
    const unsigned n_retx = tb == 0u ? (unsigned)(p->retx & ~PROC_EVER_USED) : (unsigned)p->retx2;
    const int evidence = p->la[tb] && n_retx == 0u;
    /* A block whose last allowed transmission is negatively acknowledged
     * (or not at all) is dropped: no retransmission is owed, so the
     * process resolves and takes a new block. Kept negatively
     * acknowledged at the limit it was never picked again. */
    if (!ack && gnb_sched_policy_ready() && n_retx >= policy()->harq_max_retx) p->tb_nack[tb] = 0u;
    if (ack) u->link.dl_acks++; else u->link.dl_nacks++;
    if (evidence) {
        const int reported = (u->link.cqi & 0xfu) != 0u;
        olla_update(&u->link.ol_offset, ack,
                    reported ? mac_mcs_from_cqi_tab(p->mcs_table, cqi_table(), (uint8_t)(u->link.cqi & 0xfu)) : 0, reported);
    }
    dl_resolve(u, p);
}
unsigned gnb_harq_dl_pending(const struct gnb_ue_ctx *u, uint8_t pid) {
    const struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    return (unsigned)p->tb_pending[0] + (unsigned)p->tb_pending[1];
}
void gnb_harq_dl_ack(struct gnb_ue_ctx *u, uint8_t pid) {
    struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    if (p->state == GNB_HARQ_IDLE) return;
    const unsigned n = p->n_tb ? p->n_tb : 1u;
    for (unsigned q = 0; q < n; q++) gnb_harq_dl_tb_ack(u, pid, (uint8_t)q, 1);
}
void gnb_harq_dl_nack(struct gnb_ue_ctx *u, uint8_t pid) {
    struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    if (p->state == GNB_HARQ_IDLE) return;
    const unsigned n = p->n_tb ? p->n_tb : 1u;
    const int any_pending = p->tb_pending[0] || p->tb_pending[1];
    for (unsigned q = 0; q < n; q++)
        if (!any_pending || p->tb_pending[q]) gnb_harq_dl_tb_ack(u, pid, (uint8_t)q, 0);
}

void gnb_harq_dl_hold(struct gnb_ue_ctx *u, uint8_t pid) {
    struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    if (p->state != GNB_HARQ_TX) return;
    p->tb_pending[0] = p->tb_pending[1] = 0u;
    p->tb_nack[0] = p->tb_sent[0]; p->tb_nack[1] = p->n_tb >= 2u ? p->tb_sent[1] : 0u;
    p->unsent = 1u; p->fb_valid = 0u;
    p->state = GNB_HARQ_NACKED;
}
void gnb_harq_dl_retx_cancel(struct gnb_ue_ctx *u, const struct gnb_dl_alloc *da) {
    if (!da || !da->is_retx) return;
    struct gnb_harq_proc *p = &u->dl[da->pid % gnb_capacity_harq_processes()];
    if (p->state != GNB_HARQ_TX) return;
    if (da->was_unsent) { gnb_harq_dl_hold(u, da->pid); return; }
    if (da->send[0]) {
        uint8_t n = (uint8_t)(p->retx & ~PROC_EVER_USED);
        if (n) n--;
        p->retx = (uint8_t)(PROC_EVER_USED | n); p->rv = gnb_rv_seq(n); p->tb_nack[0] = 1u;
    }
    if (da->send[1] && p->n_tb >= 2u) {
        if (p->retx2) p->retx2--;
        p->rv2 = gnb_rv_seq(p->retx2); p->tb_nack[1] = 1u;
    }
    p->tb_pending[0] = p->tb_pending[1] = 0u;
    p->state = GNB_HARQ_NACKED;
}
void gnb_sched_ul_resize(struct gnb_sched *s, uint16_t rnti, struct gnb_ul_alloc *ua, uint32_t tb_bytes) {
    struct gnb_ue_ctx *u = s ? gnb_sched_ue_by_rnti(s, rnti) : NULL;
    if (!u || !ua || !ua->valid || ua->is_retx) return;
    struct gnb_harq_proc *p = &u->ul[ua->pid % gnb_capacity_harq_processes()];
    if (p->state != GNB_HARQ_TX) return;
    u->ul_demand.granted_unfulfilled -= u->ul_demand.granted_unfulfilled < ua->tb_bytes
                                        ? u->ul_demand.granted_unfulfilled : ua->tb_bytes;
    u->ul_bytes_granted -= u->ul_bytes_granted < ua->tb_bytes ? u->ul_bytes_granted : ua->tb_bytes;
    u->ul_demand.granted_unfulfilled += tb_bytes;
    u->ul_bytes_granted += tb_bytes;
    ua->tb_bytes = tb_bytes;
    p->tb_len = tb_bytes;
}
void gnb_sched_ul_cancel(struct gnb_sched *s, uint16_t rnti, const struct gnb_ul_alloc *ua) {
    struct gnb_ue_ctx *u = s ? gnb_sched_ue_by_rnti(s, rnti) : NULL;
    if (!u || !ua || !ua->valid) return;
    struct gnb_harq_proc *p = &u->ul[ua->pid % gnb_capacity_harq_processes()];
    if (p->state != GNB_HARQ_TX) return;
    if (ua->is_retx) {
        uint8_t n = (uint8_t)(p->retx & ~PROC_EVER_USED);
        if (n) n--;
        p->retx = (uint8_t)(PROC_EVER_USED | n); p->rv = gnb_rv_seq(n);
        p->state = GNB_HARQ_NACKED;
        return;
    }
    p->ndi = p->undo_ndi; p->retx = p->undo_retx;
    p->tb_len = 0; proc_idle(u, p);
    u->ul_demand.sr_pending = ua->sr_was_pending;
    u->ul_demand.granted_unfulfilled -= u->ul_demand.granted_unfulfilled < ua->tb_bytes
                                        ? u->ul_demand.granted_unfulfilled : ua->tb_bytes;
    u->ul_bytes_granted -= u->ul_bytes_granted < ua->tb_bytes ? u->ul_bytes_granted : ua->tb_bytes;
    if (u->ul_grant_count) u->ul_grant_count--;
    u->last_ul_grant_sfn = ua->prev_grant_sfn; u->last_ul_grant_slot = ua->prev_grant_slot;
}

void gnb_harq_ul_crc(struct gnb_ue_ctx *u, uint8_t pid, int crc_ok) {
    struct gnb_harq_proc *p = &u->ul[pid % gnb_capacity_harq_processes()];
    if (p->state == GNB_HARQ_IDLE) return;
    /* The uplink outer loop learns from the CRC of a first transmission
     * the grant sent at the link-adaptation MCS (plan_ul.c marks it), as
     * the downlink loop does from HARQ-ACK. The CRC input carries no DTX
     * indication: a UE that missed the DCI counts as a failure. */
    if (p->la[0] && (p->retx & ~PROC_EVER_USED) == 0u && u->link.ul_snr_valid)
        olla_update(&u->link.ul_ol_offset, crc_ok, ul_snr_mcs(u), 1);
    p->la[0] = 0u;
    if (crc_ok) { p->tb_len = 0; proc_idle(u, p); u->link.ul_ok++; return; }
    u->link.ul_crc_fail++;
    /* The block's last allowed transmission failed: it is dropped and the
     * process freed for a new block (a process kept negatively
     * acknowledged at the limit was never picked again, and after a few
     * dozen such blocks the UE had no process left), and the bytes it was
     * granted no longer count as granted: the demand they answered is
     * still there. */
    if (gnb_sched_policy_ready() && (uint8_t)(p->retx & ~PROC_EVER_USED) >= policy()->harq_max_retx) {
        u->ul_demand.granted_unfulfilled -= u->ul_demand.granted_unfulfilled < p->tb_len
                                            ? u->ul_demand.granted_unfulfilled : p->tb_len;
        p->tb_len = 0; proc_idle(u, p);
        return;
    }
    p->state = GNB_HARQ_NACKED;
}

void gnb_harq_dl_expect_fb(struct gnb_ue_ctx *u, uint8_t pid, uint16_t fb_sfn, uint8_t fb_slot,
                           uint8_t dai, uint8_t bits) {
    struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    /* Its place in the slot's codebook: behind the PDSCHs already
     * acknowledging there (TS 38.213 9.1.3.1, counter DAI order). */
    p->fb_valid = 0; p->fb_disabled = 0;
    p->fb_bit_off = (uint8_t)gnb_harq_dl_fb_bits(u, fb_sfn, fb_slot);
    p->fb_valid = 1; p->fb_sfn = fb_sfn; p->fb_slot = fb_slot; p->fb_dai = dai;
    p->fb_bits = bits ? bits : 1u;
    /* The blocks that went out are the ones a report is owed for. */
    const unsigned n = p->n_tb ? p->n_tb : 1u;
    for (unsigned q = 0; q < 2u; q++)
        p->tb_pending[q] = (uint8_t)((q < n && (p->n_tb == 0u || p->tb_sent[q])) ? 1u : 0u);
}

unsigned gnb_harq_dl_fb_count(const struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot) {
    unsigned n = 0;
    for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
        const struct gnb_harq_proc *p = &u->dl[i];
        if (p->state == GNB_HARQ_TX && p->fb_valid && !p->fb_disabled &&
            p->fb_sfn == sfn && p->fb_slot == slot) n++;
    }
    return n;
}
unsigned gnb_harq_dl_fb_bits(const struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot) {
    unsigned n = 0;
    for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
        const struct gnb_harq_proc *p = &u->dl[i];
        if (p->state == GNB_HARQ_TX && p->fb_valid && !p->fb_disabled &&
            p->fb_sfn == sfn && p->fb_slot == slot) n += p->fb_bits ? p->fb_bits : 1u;
    }
    return n;
}
void gnb_harq_dl_fb_disable(struct gnb_ue_ctx *u, uint8_t pid) {
    struct gnb_harq_proc *p = &u->dl[pid % gnb_capacity_harq_processes()];
    p->fb_disabled = 1u; p->fb_bits = 0u;
}
int gnb_harq_dl_pid_for_fb_bit(const struct gnb_ue_ctx *u, uint16_t sfn, uint8_t slot,
                               unsigned bit, uint8_t *tb_out) {
    if (!gnb_sched_policy_ready()) return -1;
    const unsigned max_tol = policy()->harq_feedback_slot_tolerance;
    for (unsigned tol = 0; tol <= max_tol; tol++) {
        /* The PDSCH whose bits of the slot's codebook include this one:
         * each took its place when it was scheduled (fb_bit_off, TS 38.213
         * 9.1.3.1), so a process an earlier bit of the same report has
         * already resolved does not move the others. */
        unsigned seen = 0;
        for (unsigned i = 0; i < gnb_capacity_harq_processes(); i++) {
            const struct gnb_harq_proc *p = &u->dl[i];
            if (!p->fb_valid || p->fb_disabled) continue;
            int32_t d = (int32_t)gnb_abs_slot(sfn, slot) -
                        (int32_t)gnb_abs_slot(p->fb_sfn, p->fb_slot);
            if (d < 0) d = -d;
            if ((unsigned)d > tol) continue;
            /* A process this report already resolved keeps its place: the
             * slot reported, and a bit outside every process's place - the
             * NACK the UE puts in an empty occasion of a Type-1 codebook
             * (TS 38.213 9.1.2.1) - is nobody's, not another slot's. */
            seen++;
            if (p->state != GNB_HARQ_TX) continue;
            const unsigned bits = p->fb_bits ? p->fb_bits : 1u;
            if (bit >= p->fb_bit_off && bit < (unsigned)p->fb_bit_off + bits) {
                if (tb_out) *tb_out = (uint8_t)(bit - p->fb_bit_off);
                return (int)i;
            }
        }
        if (seen) return -1;     /* the slot reported, the bit is not an outstanding one */
    }
    return -1;
}
