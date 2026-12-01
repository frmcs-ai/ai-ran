/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_um_entity.c — TS 38.322 UM RLC entity procedures, §5.2.2 +
 * §5.2.2.2.2 / .2.3 / .2.4.
 *
 * Reassembly model:
 *  - Slot table keyed by SN with a byte-map of received ranges and
 *    a concatenation buffer. When either (a) a complete-SDU PDU
 *    arrives at SI=00, or (b) first + middle* + last segments all
 *    arrive with no gaps, the SDU is emitted to the caller.
 *  - Window test uses RX_Next_Highest, per §5.2.2.2.
 *  - t-Reassembly state machine per §5.2.2.2.3 / .4.
 *
 * No dynamic allocation after rlc_um_new; fixed buffers per entity.
 */
#include "rlc/rlc_um_entity.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RLC
#include "common/gnb_log.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>

/* §7.2 UM_Window_Size */
static uint32_t um_window_size(enum rlc_um_sn_size s) {
    return (s == RLC_UM_SN6) ? 32u : 2048u;
}
static uint32_t um_sn_mod(enum rlc_um_sn_size s) {
    return (s == RLC_UM_SN6) ? 64u : 4096u;
}

/* Modular distance: returns (b - a) mod M. */
static uint32_t mod_sub(uint32_t a, uint32_t b, uint32_t m) {
    return (b + m - a) % m;
}

struct um_slot {
    uint8_t  used;
    uint8_t  have_first;   /* SI=01 seen                         */
    uint8_t  have_last;    /* SI=10 seen                         */
    uint32_t sn;
    uint32_t total_len;    /* total bytes concatenated so far    */
    uint8_t  data[GNB_RLC_SDU_CAPACITY_BYTES];
    /* Per-segment tracking: we record each received (so, end)
     * range and test for contiguous coverage [0, total_len). */
    uint32_t seg_count;
    struct { uint16_t so; uint16_t end; } segs[16];
};

struct rlc_um_entity {
    struct rlc_um_config cfg;

    /* §7.1 Tx state. */
    uint32_t tx_next;

    /* §7.1 Rx state. */
    uint32_t rx_next_reassembly;
    uint32_t rx_timer_trigger;
    uint32_t rx_next_highest;

    /* §5.1.1 / §7.1: deferred init for sidelink/MBS receive entities.
     * When set, the first SN-bearing UMD PDU seeds RX_Next_Reassembly
     * and RX_Next_Highest to that PDU's SN. Cleared after seeding. */
    uint8_t  pending_first_sn_init;

    /* t-Reassembly (§5.2.2.2.3). */
    int      tr_running;
    uint64_t tr_deadline_ms;

    struct um_slot buf[GNB_RLC_UM_SLOT_CAPACITY];

    /* "Has this SN been reassembled and delivered already?" — lets the
     * RX_Next_Reassembly cascade skip past out-of-order-delivered SNs
     * whose slots were freed on delivery. Sized for the largest 12-bit
     * SN space (4096 bits = 512 bytes). */
    uint8_t delivered_bm[512];
};

static void mark_delivered(struct rlc_um_entity *e, uint32_t sn) {
    e->delivered_bm[(sn >> 3) & 0x1FF] |= (uint8_t)(1u << (sn & 7u));
}
static int  is_delivered(const struct rlc_um_entity *e, uint32_t sn) {
    return (e->delivered_bm[(sn >> 3) & 0x1FF] >> (sn & 7u)) & 1u;
}
static void clear_delivered(struct rlc_um_entity *e, uint32_t sn) {
    e->delivered_bm[(sn >> 3) & 0x1FF] &= (uint8_t)~(1u << (sn & 7u));
}

/* §7.1: "RX_Next_Highest - UM_Window_Size shall be assumed as the modulus
 * base at the receiving UM RLC entity. This modulus base is subtracted
 * from all the values involved, and then an absolute comparison is
 * performed". um_rank() is that subtraction, so every SN comparison in
 * this file is one absolute comparison of ranks and the wrap is handled
 * in exactly one place. Note rank(RX_Next_Highest) == UM_Window_Size, so
 * §5.2.2.2.1's "a SN falls within the reassembly window if
 * (RX_Next_Highest - UM_Window_Size) <= SN < RX_Next_Highest" is simply
 * rank(SN) < UM_Window_Size. */
static uint32_t um_rank(const struct rlc_um_entity *e, uint32_t sn) {
    uint32_t m = um_sn_mod(e->cfg.sn_size);
    uint32_t w = um_window_size(e->cfg.sn_size);
    uint32_t base = (e->rx_next_highest + m - w) % m;
    return (sn + m - base) % m;
}

/* Move RX_Next_Reassembly, retiring the delivery records it passes.
 *
 * The bitmap answers "has this SN already been reassembled and delivered"
 * for the SNs §5.2.2.2.3 and §5.2.2.2.4 still ask about, all of which are
 * at or after RX_Next_Reassembly ("the value of the earliest SN that is
 * still considered for reassembly", §7.1). A record left set behind the
 * cursor is never consulted again in this pass round the SN space, but it
 * is still set when the space wraps onto that SN, and then it reads as
 * "already delivered" for an SDU of which nothing has arrived: the walk
 * steps over it and every later PDU for that SN is discarded by the
 * §5.2.2.2.2 lower-edge test. */
static void um_set_rx_next_reassembly(struct rlc_um_entity *e, uint32_t sn) {
    uint32_t m = um_sn_mod(e->cfg.sn_size);
    uint32_t c = e->rx_next_reassembly;
    for (uint32_t i = 0; i < m && c != sn; i++, c = (c + 1u) % m) {
        clear_delivered(e, c);
    }
    e->rx_next_reassembly = sn;
}

struct rlc_um_entity *rlc_um_new(const struct rlc_um_config *cfg) {
    if (!cfg) return NULL;
    if (cfg->sn_size != RLC_UM_SN6 && cfg->sn_size != RLC_UM_SN12) return NULL;
    struct rlc_um_entity *e = (struct rlc_um_entity *)calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->cfg = *cfg;
    /* §5.1.1 / §7.1: defer state-variable init for sidelink/MBS receive
     * entities until the first SN-bearing UMD arrives. */
    if (cfg->init_mode == RLC_UM_INIT_SIDELINK_BCAST ||
        cfg->init_mode == RLC_UM_INIT_MBS) {
        e->pending_first_sn_init = 1;
    }
    return e;
}

void rlc_um_free(struct rlc_um_entity *e) { free(e); }

void rlc_um_reset(struct rlc_um_entity *e) {
    if (!e) return;
    struct rlc_um_config cfg = e->cfg;
    memset(e, 0, sizeof(*e));
    e->cfg = cfg;
}

/* ─── TX (§5.2.2.1) ────────────────────────────────────────────── */

int rlc_um_tx_form_pdu(struct rlc_um_entity *e,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint32_t offset, uint32_t pdu_budget,
                       uint8_t *out, uint32_t cap, uint32_t *out_len,
                       uint32_t *sdu_bytes_consumed, int *last)
{
    if (!e || !sdu || !out || !out_len || !sdu_bytes_consumed || !last)
        return -EINVAL;
    if (offset > sdu_len) return -EINVAL;
    uint32_t remaining = sdu_len - offset;

    /* Header sizes per §6.2.2.3. */
    uint32_t hdr_complete = 1u;
    uint32_t hdr_first    = (e->cfg.sn_size == RLC_UM_SN6) ? 1u : 2u;
    uint32_t hdr_with_so  = (e->cfg.sn_size == RLC_UM_SN6) ? 3u : 4u;

    /* Choose PDU shape. */
    if (offset == 0 && remaining + hdr_complete <= pdu_budget) {
        /* Whole SDU fits → SI=00, no SN, and TX_Next is NOT advanced.
         * TS 38.322 §5.2.2.1.1 conditions both actions on a segment:
         * "if the UMD PDU contains a segment of an RLC SDU, set the SN
         * of the UMD PDU to TX_Next; if the UMD PDU contains a segment
         * that maps to the last byte of an RLC SDU, then increment
         * TX_Next by one." An unsegmented SDU carries no segment and
         * hence no SN — TS 38.322 §6.2.2.3 "An UMD PDU header contains
         * the SN field only when the corresponding RLC SDU is
         * segmented" — and §6.2.3.3 settles the counting rule: "For
         * RLC UM, the sequence number is incremented by one for every
         * segmented RLC SDU." Incrementing here burned an SN the peer
         * never sees, leaving its reassembly window one behind for
         * every unsegmented SDU sent. */
        int rc = rlc_umd_encode_complete(sdu, remaining, out, cap, out_len);
        if (rc != 0) return rc;
        *sdu_bytes_consumed = remaining;
        *last = 1;
        return 0;
    }

    /* Need to segment. Assign SN to this SDU on the first segment. */
    if (offset == 0) {
        if (pdu_budget <= hdr_first) return -ENOSPC;
        uint32_t take = remaining;
        if (take > pdu_budget - hdr_first) take = pdu_budget - hdr_first;
        int rc = rlc_umd_encode_first(e->cfg.sn_size, e->tx_next,
                                      sdu, take, out, cap, out_len);
        if (rc != 0) return rc;
        *sdu_bytes_consumed = take;
        *last = 0; /* more segments to come */
        return 0;
    }

    /* offset > 0 — this is a middle or last segment carrying SO. */
    if (pdu_budget <= hdr_with_so) return -ENOSPC;
    uint32_t room = pdu_budget - hdr_with_so;
    uint32_t take = remaining;
    enum rlc_si si = RLC_SI_LAST;
    if (take > room) { take = room; si = RLC_SI_MIDDLE; }

    int rc = rlc_umd_encode_with_so(e->cfg.sn_size, si,
                                    e->tx_next, (uint16_t)offset,
                                    sdu + offset, take, out, cap, out_len);
    if (rc != 0) return rc;
    *sdu_bytes_consumed = take;
    *last = (si == RLC_SI_LAST) ? 1 : 0;
    if (*last) e->tx_next = (e->tx_next + 1u) % um_sn_mod(e->cfg.sn_size);
    return 0;
}

/* ─── RX helpers ──────────────────────────────────────────────── */

/* TS 38.322 §5.2.2.2.3 asks whether "there is at least one missing byte
 * segment of the RLC SDU associated with SN = RX_Next_Reassembly before
 * the last byte of all received segments of this RLC SDU". True iff the
 * contiguous coverage from SO=0 stops short of the highest received byte
 * offset (the max segment end). Contiguous segments — even without the
 * true final segment — have no such gap.
 *
 * The coverage is recomputed here from segs[]. It used to be read out of
 * a `last_end` slot field that nothing ever assigned, so the test read a
 * constant 0 and answered "there is a gap" for every slot holding any
 * data at all: t-Reassembly started on contiguous prefixes it should
 * have left alone, and could never satisfy the matching stop condition. */
static int um_has_gap_before_last(const struct um_slot *s) {
    uint32_t max_end = 0;
    for (uint32_t i = 0; i < s->seg_count; i++) {
        if (s->segs[i].end > max_end) max_end = s->segs[i].end;
    }
    if (max_end == 0u) return 0;   /* nothing received → nothing missing */

    uint32_t covered = 0;
    for (uint32_t pass = 0; pass < s->seg_count; pass++) {
        uint32_t best = covered;
        for (uint32_t i = 0; i < s->seg_count; i++) {
            if (s->segs[i].so <= covered && s->segs[i].end > best) {
                best = s->segs[i].end;
            }
        }
        if (best == covered) break;
        covered = best;
    }
    return covered < max_end;
}

static struct um_slot *slot_find(struct rlc_um_entity *e, uint32_t sn) {
    for (uint32_t i = 0; i < GNB_RLC_UM_SLOT_CAPACITY; i++) {
        if (e->buf[i].used && e->buf[i].sn == sn) return &e->buf[i];
    }
    return NULL;
}
static struct um_slot *slot_alloc(struct rlc_um_entity *e, uint32_t sn) {
    for (uint32_t i = 0; i < GNB_RLC_UM_SLOT_CAPACITY; i++) {
        if (!e->buf[i].used) {
            memset(&e->buf[i], 0, sizeof(e->buf[i]));
            e->buf[i].used = 1;
            e->buf[i].sn = sn;
            return &e->buf[i];
        }
    }
    return NULL;
}
static void slot_free(struct um_slot *s) {
    if (s) memset(s, 0, sizeof(*s));
}

/* (Window test is inlined at the call site — the function-form
 * version ended up unused once the decision moved into
 * rlc_um_rx_push directly.) */

/* Record a segment [so, so+len) in the slot. Returns 1 if the SDU
 * is now fully reassembled. */
static int slot_add_segment(struct um_slot *s, enum rlc_si si,
                            uint16_t so, const uint8_t *data, uint32_t len)
{
    if (so + len > GNB_RLC_SDU_CAPACITY_BYTES) return -E2BIG;
    memcpy(s->data + so, data, len);

    if (s->seg_count < sizeof(s->segs) / sizeof(s->segs[0])) {
        s->segs[s->seg_count].so  = so;
        s->segs[s->seg_count].end = (uint16_t)(so + len);
        s->seg_count++;
    }
    if (si == RLC_SI_FIRST) s->have_first = 1;
    if (si == RLC_SI_LAST)  { s->have_last = 1; s->total_len = so + len; }
    if (si == RLC_SI_COMPLETE) {
        s->have_first = s->have_last = 1;
        s->total_len = len;
    }
    /* Contiguous coverage check. Simple O(N^2) sort pass over the
     * small per-SN segment set. */
    if (s->have_first && s->have_last) {
        /* Sort segs by SO (insertion sort). */
        for (uint32_t i = 1; i < s->seg_count; i++) {
            for (uint32_t j = i; j > 0 &&
                 s->segs[j-1].so > s->segs[j].so; j--) {
                uint16_t tmp_so = s->segs[j-1].so;
                uint16_t tmp_en = s->segs[j-1].end;
                s->segs[j-1].so = s->segs[j].so;
                s->segs[j-1].end = s->segs[j].end;
                s->segs[j].so = tmp_so;
                s->segs[j].end = tmp_en;
            }
        }
        uint32_t covered = 0;
        for (uint32_t i = 0; i < s->seg_count; i++) {
            if (s->segs[i].so > covered) return 0; /* gap */
            if (s->segs[i].end > covered) covered = s->segs[i].end;
        }
        if (covered >= s->total_len) return 1;
    }
    return 0;
}

static void deliver_slot(struct rlc_um_entity *e, struct um_slot *s,
                         struct rlc_delivered_sdu *out,
                         uint32_t cap, uint32_t *n)
{
    if (*n < cap) {
        out[*n].sn = s->sn;
        out[*n].segmented = !(s->seg_count == 1 && s->segs[0].so == 0);
        out[*n].len = s->total_len;
        memcpy(out[*n].sdu, s->data, s->total_len);
        (*n)++;
    }
    mark_delivered(e, s->sn);
    slot_free(s);
}

/* §5.2.2.2.3 timer-trigger updates after placing a PDU with SN=x. */
static void update_timer_state(struct rlc_um_entity *e, uint64_t now_ms) {
    uint32_t m = um_sn_mod(e->cfg.sn_size);

    /* Stop/reset conditions per §5.2.2.2.3. The clause lists three,
     * OR'd: "if RX_Timer_Trigger <= RX_Next_Reassembly; or if
     * RX_Timer_Trigger falls outside of the reassembly window and
     * RX_Timer_Trigger is not equal to RX_Next_Highest; or if
     * RX_Next_Highest = RX_Next_Reassembly + 1 and there is no missing
     * byte segment of the RLC SDU associated with SN =
     * RX_Next_Reassembly before the last byte of all received segments
     * of this RLC SDU: stop and reset t-Reassembly." */
    if (e->tr_running) {
        uint32_t w = um_window_size(e->cfg.sn_size);
        /* Both comparisons are made on §7.1 ranks (see um_rank), so
         * "RX_Timer_Trigger <= RX_Next_Reassembly" is the whole first
         * condition and not just its equality case, and "falls outside
         * of the reassembly window" is rank >= UM_Window_Size. */
        if (um_rank(e, e->rx_timer_trigger) <=
            um_rank(e, e->rx_next_reassembly)) {
            e->tr_running = 0;
        } else if (um_rank(e, e->rx_timer_trigger) >= w &&
                   e->rx_timer_trigger != e->rx_next_highest) {
            e->tr_running = 0;
        }
        /* Third condition. It was absent, so a hole filled while the
         * timer ran kept running to expiry, and the expiry action then
         * advanced RX_Next_Reassembly over an SDU that was no longer
         * missing anything. It is the exact negation of the third
         * start condition below, so both go through
         * um_has_gap_before_last(). */
        if (e->tr_running &&
            e->rx_next_highest == ((e->rx_next_reassembly + 1u) % m)) {
            struct um_slot *s = slot_find(e, e->rx_next_reassembly);
            if (!s || !um_has_gap_before_last(s)) e->tr_running = 0;
        }
    }

    /* Start condition. */
    if (!e->tr_running) {
        uint32_t next = (e->rx_next_reassembly + 1u) % m;
        int should_start = 0;
        /* "RX_Next_Highest > RX_Next_Reassembly + 1" on §7.1 ranks.
         * rank(RX_Next_Highest) is UM_Window_Size by construction, so
         * the test is that RX_Next_Reassembly + 1 still ranks below the
         * window's upper edge. */
        if (um_rank(e, next) < um_window_size(e->cfg.sn_size)) {
            /* RX_Next_Highest > RX_Next_Reassembly + 1 */
            should_start = 1;
        } else if (e->rx_next_highest == next) {
            /* RX_Next_Highest == RX_Next_Reassembly + 1: start only if
             * there is at least one missing byte segment of the RLC SDU
             * associated with SN = RX_Next_Reassembly BEFORE THE LAST
             * BYTE of all its received segments (TS 38.322 §5.2.2.2.3).
             * That is exactly: the contiguous coverage from SO=0
             * (last_end) stops short of the highest received byte
             * offset (max segment end) — a hole exists in [0, maxEnd).
             * If the received segments are contiguous up to the last
             * received byte (even with the true final segment still
             * absent), no missing segment lies before that byte, so the
             * timer must NOT start. */
            struct um_slot *s = slot_find(e, e->rx_next_reassembly);
            if (s && um_has_gap_before_last(s)) should_start = 1;
        }
        if (should_start) {
            e->tr_running = 1;
            e->tr_deadline_ms = now_ms + e->cfg.t_reassembly_ms;
            e->rx_timer_trigger = e->rx_next_highest;
        }
    }
}

int rlc_um_rx_push(struct rlc_um_entity *e, uint64_t now_ms,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_delivered_sdu *out_delivered,
                   uint32_t cap, uint32_t *n_delivered)
{
    if (!e || !n_delivered) return -EINVAL;
    *n_delivered = 0;
    /* §5.6.1 silent-discard for zero-length / NULL body. */
    if (!pdu || len == 0) { (void)now_ms; return 0; }

    struct rlc_um_hdr h;
    const uint8_t *data; uint32_t dlen;
    int rc = rlc_umd_decode(e->cfg.sn_size, pdu, len, &h, &data, &dlen);
    if (rc != 0) {
        /* §5.6.1: "discard the received RLC PDU" on reserved/invalid
         * values. Silent — do not propagate the decode error. */
        return 0;
    }

    /* §5.2.2.2.2 "if the UMD PDU header does not contain an SN:
     *   remove the RLC header and deliver the RLC SDU to upper layer" */
    if (!h.has_sn) {
        /* TS 38.322 §6.2.3.2 bounds the Data field: "The maximum Data
         * field size is the maximum size of a PDCP PDU." A UMD PDU
         * claiming more than one SDU buffer's worth is therefore an
         * invalid value, and §5.6.1 says to "discard the received RLC
         * PDU" rather than copy it past the end of out_delivered[].sdu. */
        if (dlen > GNB_RLC_SDU_CAPACITY_BYTES) return 0;
        if (*n_delivered < cap) {
            out_delivered[*n_delivered].sn = 0;
            out_delivered[*n_delivered].segmented = 0;
            out_delivered[*n_delivered].len = dlen;
            if (dlen) memcpy(out_delivered[*n_delivered].sdu, data, dlen);
            (*n_delivered)++;
        }
        return 0;
    }

    /* §5.1.1/§7.1: seed RX_Next_Reassembly and RX_Next_Highest from
     * the first SN-bearing UMD PDU for sidelink groupcast/broadcast,
     * SL-SRB4, and MBS (MCCH/MTCH) receive entities. */
    if (e->pending_first_sn_init) {
        e->rx_next_reassembly     = h.sn;
        e->rx_next_highest        = h.sn;
        e->pending_first_sn_init  = 0;
    }

    /* §5.2.2.2.2: "else if (RX_Next_Highest - UM_Window_Size) <= SN <
     * RX_Next_Reassembly: discard the received UMD PDU. else: place the
     * received UMD PDU in the reception buffer." On §7.1 ranks the lower
     * edge is rank 0, so the discard region is simply rank(SN) below
     * rank(RX_Next_Reassembly). */
    uint32_t m = um_sn_mod(e->cfg.sn_size);
    uint32_t w = um_window_size(e->cfg.sn_size);
    if (um_rank(e, h.sn) < um_rank(e, e->rx_next_reassembly)) return 0;

    /* §5.2.2.2.3 asks whether "x falls outside of the reassembly window",
     * and the window it means is the one in force when the PDU arrives —
     * §5.2.2.2.1 "a SN falls within the reassembly window if
     * (RX_Next_Highest - UM_Window_Size) <= SN < RX_Next_Highest" — so
     * the answer is taken before RX_Next_Highest is allowed to move. */
    int x_outside_window = (um_rank(e, h.sn) >= w);

    /* Place in buffer. */
    struct um_slot *s = slot_find(e, h.sn);
    if (!s) s = slot_alloc(e, h.sn);
    if (!s) return -ENOSPC;

    int done = slot_add_segment(s, h.si, h.has_so ? h.so : 0, data, dlen);
    if (done < 0) return done;

    /* §5.2.2.2.3 is an if / else-if, and the "else" carries real weight:
     * the RX_Next_Highest advance, the outside-window discard and the
     * RX_Next_Reassembly snap all sit under "else if x falls outside of
     * the reassembly window", i.e. they run only when this PDU did NOT
     * complete the SDU. Hoisting the snap out of that branch broke the
     * ordinary case: with everything delivered, RX_Next_Reassembly equals
     * RX_Next_Highest, which the half-open window of §5.2.2.2.1 puts
     * OUTSIDE itself, so the snap fired on a healthy receiver and threw
     * RX_Next_Reassembly a whole UM_Window_Size backwards. From there the
     * §5.2.2.2.2 lower-edge test never discarded anything and the timer
     * start condition was permanently true. */
    if (done == 1) {
        deliver_slot(e, s, out_delivered, cap, n_delivered);
        if (h.sn == e->rx_next_reassembly) {
            /* "update RX_Next_Reassembly to the SN of the first SN >
             * current RX_Next_Reassembly that has not been reassembled
             * and delivered to upper layer." A completed slot is freed
             * the moment it is delivered, so the delivery bitmap is the
             * only record of which SNs have been. */
            uint32_t ns = (e->rx_next_reassembly + 1u) % m;
            for (uint32_t i = 0; i < w && is_delivered(e, ns); i++) {
                ns = (ns + 1u) % m;
            }
            um_set_rx_next_reassembly(e, ns);
        }
    } else if (x_outside_window) {
        /* "update RX_Next_Highest to x + 1;" */
        e->rx_next_highest = (h.sn + 1u) % m;

        /* "discard any UMD PDUs with SN that falls outside of the
         * reassembly window;" — without this a slot left behind by the
         * advancing window survives until the SN space wraps onto it,
         * and its stale bytes are then merged into the new SDU. */
        for (uint32_t i = 0; i < GNB_RLC_UM_SLOT_CAPACITY; i++) {
            if (e->buf[i].used && um_rank(e, e->buf[i].sn) >= w) {
                slot_free(&e->buf[i]);
            }
        }

        /* "if RX_Next_Reassembly falls outside of the reassembly window:
         * set RX_Next_Reassembly to the SN of the first SN >=
         * (RX_Next_Highest - UM_Window_Size) that has not been
         * reassembled and delivered to upper layer." */
        if (um_rank(e, e->rx_next_reassembly) >= w) {
            uint32_t sn = (e->rx_next_highest + m - w) % m;
            for (uint32_t i = 0; i < w && is_delivered(e, sn); i++) {
                sn = (sn + 1u) % m;
            }
            um_set_rx_next_reassembly(e, sn);
        }
    }

    update_timer_state(e, now_ms);
    return 0;
}

int rlc_um_tick(struct rlc_um_entity *e, uint64_t now_ms,
                struct rlc_delivered_sdu *out_delivered,
                uint32_t cap, uint32_t *n_delivered)
{
    if (!e || !n_delivered) return -EINVAL;
    (void)out_delivered; (void)cap;
    *n_delivered = 0;
    if (!e->tr_running || now_ms < e->tr_deadline_ms) return 0;

    /* §5.2.2.2.4 on expiry.
     * "Update RX_Next_Reassembly to the SN of the first SN >=
     *  RX_Timer_Trigger that has not been reassembled;
     *  discard all segments with SN < updated RX_Next_Reassembly."
     */
    uint32_t m = um_sn_mod(e->cfg.sn_size);
    uint32_t w = um_window_size(e->cfg.sn_size);
    /* "the first SN >= RX_Timer_Trigger that has not been reassembled".
     * The delivered bitmap is this entity's record of which SNs have
     * been reassembled, because rlc_um_rx_push frees a slot the moment
     * it completes it — so a live slot is by construction incomplete,
     * and an absent slot means either "already reassembled" (bitmap
     * set) or "nothing received at all". The previous walk tested only
     * for a live incomplete slot, so it stepped straight over SNs for
     * which nothing had arrived — the very SNs that are not
     * reassembled — and dragged RX_Next_Reassembly up to
     * RX_Next_Highest, discarding those SNs' later arrivals. */
    uint32_t cursor = e->rx_timer_trigger;
    for (uint32_t steps = 0; steps < w; steps++) {
        if (!is_delivered(e, cursor)) break;
        cursor = (cursor + 1u) % m;
    }
    um_set_rx_next_reassembly(e, cursor);

    /* "discard all segments with SN < updated RX_Next_Reassembly".
     * §7.1 makes RX_Next_Highest − UM_Window_Size the modulus base for
     * the receiving UM entity, so "SN < RX_Next_Reassembly" is the
     * complement of the UM_Window_Size-wide span starting at
     * RX_Next_Reassembly. UM_Window_Size comes from um_window_size()
     * rather than being re-derived as m/2 here. */
    for (uint32_t i = 0; i < GNB_RLC_UM_SLOT_CAPACITY; i++) {
        if (!e->buf[i].used) continue;
        uint32_t off = mod_sub(e->rx_next_reassembly, e->buf[i].sn, m);
        if (off >= w) {
            slot_free(&e->buf[i]);
        }
    }
    e->tr_running = 0;

    /* Maybe restart if still a gap. */
    update_timer_state(e, now_ms);
    return 0;
}

uint32_t rlc_um_rx_next_reassembly(const struct rlc_um_entity *e) {
    return e ? e->rx_next_reassembly : 0;
}
uint32_t rlc_um_rx_next_highest(const struct rlc_um_entity *e) {
    return e ? e->rx_next_highest : 0;
}
int rlc_um_t_reassembly_running(const struct rlc_um_entity *e) {
    return e ? e->tr_running : 0;
}
