/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_am_entity.c — TS 38.322 AM RLC entity procedures.
 *
 * Cross-references every block against the spec section that
 * justifies it. The entity is single-threaded (consumed on the L2
 * worker).
 */
#include "rlc/rlc_am_entity.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RLC
#include "common/gnb_log.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>

/* §7.2 AM_Window_Size. */
static uint32_t am_window_size(enum rlc_am_sn_size s) {
    return (s == RLC_AM_SN12) ? 2048u : 131072u;
}
static uint32_t am_sn_mod(enum rlc_am_sn_size s) {
    return (s == RLC_AM_SN12) ? 4096u : 262144u;
}

static uint32_t mod_sub(uint32_t a, uint32_t b, uint32_t m) {
    return (b + m - a) % m;
}

struct am_rx_slot {
    uint8_t  used;
    uint8_t  complete;       /* all bytes of this SDU received */
    uint32_t sn;
    uint32_t total_len;
    uint8_t  data[GNB_RLC_SDU_CAPACITY_BYTES];
    uint32_t seg_count;
    struct { uint16_t so; uint16_t end; } segs[16];
    uint8_t  have_first, have_last;
};

struct am_tx_slot {
    uint8_t  used;
    uint8_t  acked;             /* positively ACK'd                   */
    uint8_t  retx_pending;      /* NACK'd, awaiting retx              */
    uint8_t  has_been_retx;     /* set when retx_pending cleared via retx */
    uint8_t  bumped_this_status;/* §5.3.2 per-STATUS dedup of RETX_COUNT++ */
    uint8_t  discarded;         /* §5.4 upper-layer discarded         */
    uint8_t  needs_poll_on_retx;/* §5.3.3.4 t-PollRetransmit expiry →
                                  * force P=1 on the next retx PDU   */
    uint8_t  submitted;         /* any segment submitted to MAC      */
    uint8_t  delay_critical;    /* §5.5 delay-critical (R16+)        */
    uint8_t  dsr_tier;          /* §5.5 DSR-ReportingThreshold index
                                   (R17+, 0=none, 1..15 per tier)   */
    uint32_t sn;
    uint32_t sdu_len;
    uint32_t retx_so;           /* §4.2.1.3.2 cursor within SDU for
                                   segmented retx (re-segmentation)  */
    uint32_t retx_count;        /* §7.1 RETX_COUNT                    */
    uint8_t  sdu[GNB_RLC_SDU_CAPACITY_BYTES];
};

struct rlc_am_entity {
    struct rlc_am_config cfg;
    /* The tx[] slots in use: a scan of every slot (each the size of an
     * SDU) for an entity with nothing to send was the per-slot data-volume
     * query's whole cost for an idle UE. */
    uint32_t tx_used;

    /* §7.1 TX state. */
    uint32_t tx_next_ack;
    uint32_t tx_next;
    uint32_t poll_sn;
    uint32_t pdu_without_poll;
    uint32_t byte_without_poll;

    /* §7.1 c) defines POLL_SN as "the value of the highest SN of the
     * AMD PDU among the AMD PDUs submitted to lower layer when POLL_SN
     * is set according to clause 5.3.3.2" — so setting the poll needs
     * that running maximum, not the SN of the PDU carrying the poll.
     * `highest_sn_submitted_valid` distinguishes "SN 0 submitted" from
     * "nothing submitted yet". */
    uint32_t highest_sn_submitted;
    uint8_t  highest_sn_submitted_valid;

    /* §5.3.3.2 third poll trigger: "if an indication is received from
     * upper layer (e.g., PDCP) that the condition for remaining-time-
     * based RLC polling has been met for an RLC SDU: include a poll in
     * the AMD PDU". Entity-level because the indication can arrive for
     * an SDU that no longer has a TX slot. */
    uint8_t  force_poll_next;

    /* §5.3.4: a trigger that lands while t-StatusProhibit runs is not
     * lost — the clause requires "at the first transmission opportunity
     * indicated by lower layer after t-StatusProhibit expires, construct
     * a single STATUS PDU even if status reporting was triggered several
     * times while t-StatusProhibit was running". This latch is that
     * "single". */
    uint8_t  status_pending;

    /* §5.3.4 delayed poll: the SN of a poll whose STATUS report is not
     * yet allowed to be triggered, and whether one is outstanding. */
    uint8_t  poll_delayed;
    uint32_t poll_delayed_sn;

    /* §7.1 RX state. */
    uint32_t rx_next;
    uint32_t rx_next_status_trigger;
    uint32_t rx_highest_status;
    uint32_t rx_next_highest;
    uint32_t rx_next_discard_trigger;

    /* Timers. */
    int tr_running;   uint64_t tr_deadline_ms;   /* t-Reassembly      */
    int sp_running;   uint64_t sp_deadline_ms;   /* t-StatusProhibit  */
    int pr_running;   uint64_t pr_deadline_ms;   /* t-PollRetransmit  */
    int rd_running;   uint64_t rd_deadline_ms;   /* t-RxDiscard       */

    struct am_rx_slot rx[GNB_RLC_AM_RX_SLOT_CAPACITY];
    struct am_tx_slot tx[GNB_RLC_AM_TX_SLOT_CAPACITY];
};

struct rlc_am_entity *rlc_am_new(const struct rlc_am_config *cfg) {
    if (!cfg) return NULL;
    if (cfg->sn_size != RLC_AM_SN12 && cfg->sn_size != RLC_AM_SN18) return NULL;
    struct rlc_am_entity *e = (struct rlc_am_entity *)calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->cfg = *cfg;
    return e;
}

void rlc_am_free(struct rlc_am_entity *e) { free(e); }

void rlc_am_reset(struct rlc_am_entity *e) {
    if (!e) return;
    struct rlc_am_config cfg = e->cfg;
    memset(e, 0, sizeof(*e));
    e->cfg = cfg;
}

/* ─── TX path helpers ────────────────────────────────────────── */

static struct am_tx_slot *tx_find(struct rlc_am_entity *e, uint32_t sn) {
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) {
        if (e->tx[i].used && e->tx[i].sn == sn) return &e->tx[i];
    }
    return NULL;
}
static struct am_tx_slot *tx_alloc(struct rlc_am_entity *e, uint32_t sn) {
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) {
        if (!e->tx[i].used) {
            memset(&e->tx[i], 0, sizeof(e->tx[i]));
            e->tx[i].used = 1;
            e->tx[i].sn = sn;
            e->tx_used++;
            return &e->tx[i];
        }
    }
    return NULL;
}

int rlc_am_tx_queue_sdu(struct rlc_am_entity *e,
                        const uint8_t *sdu, uint32_t sdu_len,
                        uint32_t *assigned_sn)
{
    if (!e || !sdu || !assigned_sn) return -EINVAL;
    if (sdu_len > GNB_RLC_SDU_CAPACITY_BYTES) return -E2BIG;

    /* §5.2.3.1.1: associate SN = TX_Next, increment TX_Next. */
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    /* Window check: §5.2.3.1.1 "shall not submit to lower layer any
     * AMD PDU whose SN falls outside of the transmitting window". */
    uint32_t w = am_window_size(e->cfg.sn_size);
    uint32_t off = mod_sub(e->tx_next_ack, e->tx_next, m);
    if (off >= w) return -EBUSY; /* window stall */

    struct am_tx_slot *s = tx_alloc(e, e->tx_next);
    if (!s) return -ENOSPC;
    s->sdu_len = sdu_len;
    if (sdu_len) memcpy(s->sdu, sdu, sdu_len);

    *assigned_sn = e->tx_next;
    e->tx_next = (e->tx_next + 1u) % m;
    return 0;
}

/* §5.3.3.2 "Transmission of a AMD PDU" — polling logic.
 *
 * Counters PDU_WITHOUT_POLL / BYTE_WITHOUT_POLL increment for every AMD
 * PDU that carries not-previously-transmitted byte segments — that is,
 * every first-transmission segment regardless of whether it's the first
 * segment of the SDU. Retransmissions do not advance these counters. */
static int should_poll(struct rlc_am_entity *e,
                       uint32_t bytes_this_pdu, int is_retx,
                       int last_segment_of_sdu,
                       int window_stall_after)
{
    int poll = 0;

    /* The pollPDU / pollByte paragraph opens "for each AMD PDU submitted
     * for transmission such that the AMD PDU contains either a not
     * previously transmitted RLC SDU or an RLC SDU segment containing not
     * previously transmitted byte segment", so a retransmission neither
     * advances the counters nor consults them. */
    if (!is_retx) {
        e->pdu_without_poll += 1;
        e->byte_without_poll += bytes_this_pdu;
        if (e->cfg.poll_pdu  && e->pdu_without_poll  >= e->cfg.poll_pdu)  poll = 1;
        if (e->cfg.poll_byte && e->byte_without_poll >= e->cfg.poll_byte) poll = 1;
    }

    /* The paragraph below it does NOT carry that qualifier — it opens
     * "Upon notification of a transmission opportunity by lower layer,
     * for each AMD PDU submitted for transmission" — so its three
     * triggers apply to retransmissions too. Returning 0 for every retx
     * dropped them: the retransmission that empties the buffers is
     * exactly the PDU whose acknowledgement is wanted, and without a poll
     * on it the ARQ waited out a whole t-PollRetransmit.
     *
     * §5.3.3.2 third trigger, standing since the upper-layer indication
     * arrived: "if an indication is received from upper layer (e.g.,
     * PDCP) that the condition for remaining-time-based RLC polling has
     * been met for an RLC SDU: include a poll in the AMD PDU as described
     * below." */
    if (e->force_poll_next) { poll = 1; e->force_poll_next = 0; }

    /* §5.3.3.2 buffer-empty trigger: "if both the transmission buffer
     * and the retransmission buffer becomes empty (excluding transmitted
     * RLC SDUs or RLC SDU segments awaiting acknowledgements ...) after
     * the transmission of the AMD PDU ... include a poll in the AMD PDU".
     *
     * POLICY, and deliberately conservative: what is tested here is the
     * last segment of the SDU being formed, which is implied by the
     * buffer going empty but is not equivalent to it — with several SDUs
     * queued this polls on each one's last segment rather than only on
     * the final one. Polling more often than the clause compels is a
     * choice the clause leaves open (its NOTE: "Empty RLC buffer ...
     * should not lead to unnecessary polling when data awaits in the
     * upper layer. Details are left up to UE implementation."), and it
     * is the side to err on for an SRB, where t-StatusProhibit is ms0
     * and a missed poll costs a t-PollRetransmit round trip. It is not a
     * conformance gap; it is extra STATUS traffic. */
    if (last_segment_of_sdu) poll = 1;
    /* §5.3.3.2: "if no new RLC SDU can be transmitted after the
     * transmission of the AMD PDU (e.g. due to window stalling)". */
    if (window_stall_after) poll = 1;

    return poll;
}

/* Project whether the transmitting window will stall after this PDU is
 * submitted. §5.3.3.2 "if no new RLC SDU can be transmitted after the
 * transmission of the AMD PDU (e.g. due to window stalling): include a
 * poll". For new transmissions of the last segment we'd next need SN =
 * tx_next; if that sits on or past (tx_next_ack + AM_Window_Size) we
 * stall. */
static int window_will_stall(const struct rlc_am_entity *e, int last_segment)
{
    if (!last_segment) return 0;
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    uint32_t w = am_window_size(e->cfg.sn_size);
    uint32_t next_sn = e->tx_next; /* post-increment by tx_queue_sdu */
    uint32_t off = mod_sub(e->tx_next_ack, next_sn, m);
    return off >= w;
}

/* Record that an AMD PDU with this SN has been submitted to lower layer,
 * keeping the running maximum §7.1 c) needs. Modular: "TX_Next_Ack shall
 * be assumed as the modulus base at the transmitting side" (§7.1). */
static void am_note_submitted(struct rlc_am_entity *e, uint32_t sn) {
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    uint32_t w = am_window_size(e->cfg.sn_size);
    uint32_t cur = mod_sub(e->tx_next_ack, e->highest_sn_submitted, m);
    uint32_t nw  = mod_sub(e->tx_next_ack, sn, m);
    /* cur >= w means the stored maximum has slid out of the transmitting
     * window — §5.2.3.1.1 "a SN falls within the transmitting window if
     * TX_Next_Ack <= SN < TX_Next_Ack + AM_Window_Size" — so it has been
     * acknowledged and no longer bounds anything; take the new SN. */
    if (!e->highest_sn_submitted_valid || cur >= w || nw > cur) {
        e->highest_sn_submitted = sn;
        e->highest_sn_submitted_valid = 1;
    }
}

/* §5.3.3.2 "Upon submission of an AMD PDU including a poll to lower
 * layer, the transmitting side of an AM RLC entity shall: set POLL_SN to
 * the highest SN of the AMD PDU among the AMD PDUs submitted to lower
 * layer; if t-PollRetransmit is not running: start t-PollRetransmit.
 * else: restart t-PollRetransmit."
 *
 * POLL_SN is the highest SN submitted, NOT the SN of the PDU that
 * carries the poll. Setting it to the latter under-reported POLL_SN
 * whenever the poll rode on a retransmission of an older SN, and
 * §5.3.3.3 then stopped t-PollRetransmit on a STATUS that had not in
 * fact acknowledged everything outstanding. Call after
 * am_note_submitted() for the PDU being formed. */
static void am_include_poll(struct rlc_am_entity *e, uint64_t now_ms) {
    e->pdu_without_poll  = 0;
    e->byte_without_poll = 0;
    e->poll_sn = e->highest_sn_submitted;
    if (e->cfg.t_poll_retransmit_ms > 0) {
        e->pr_running = 1;
        e->pr_deadline_ms = now_ms + e->cfg.t_poll_retransmit_ms;
    }
}

/* §5.2.3.1.1: "shall prioritize transmission of ... AMD PDUs containing
 * previously transmitted RLC SDUs or RLC SDU segments over transmission
 * of AMD PDUs containing not previously transmitted RLC SDUs". Return a
 * slot to retransmit, or NULL if none pending. */
static struct am_tx_slot *tx_pick_retx(struct rlc_am_entity *e) {
    struct am_tx_slot *pick = NULL;
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    for (uint32_t sn = e->tx_next_ack; sn != e->tx_next;
         sn = (sn + 1u) % m) {
        struct am_tx_slot *s = tx_find(e, sn);
        if (!s || !s->retx_pending || s->acked) continue;
        /* §5.3.2: only skip discarded SDUs when stopReTxDiscardedSDU
         * is configured; otherwise retransmit to preserve SN continuity. */
        if (s->discarded && e->cfg.stop_retx_discarded_sdu) continue;
        pick = s;
        break;
    }
    return pick;
}

int rlc_am_tx_form_pdu(struct rlc_am_entity *e, uint64_t now_ms,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint32_t offset, uint32_t pdu_budget,
                       uint8_t *out, uint32_t cap, uint32_t *out_len,
                       uint32_t *sdu_bytes_consumed, int *last)
{
    if (!e || !out || !out_len || !sdu_bytes_consumed || !last)
        return -EINVAL;

    /* Header sizes per §6.2.2.4. */
    uint32_t hdr_no_so  = (e->cfg.sn_size == RLC_AM_SN12) ? 2u : 3u;
    uint32_t hdr_w_so   = (e->cfg.sn_size == RLC_AM_SN12) ? 4u : 5u;

    struct rlc_am_hdr h = {0};
    h.dc = 1;

    /* §5.2.3.1.1 priority: retx before new transmission.
     * §4.2.1.3.2 / §5.3.2: if the remaining bytes plus header don't
     * fit in pdu_budget, re-segment — produce a FIRST/MIDDLE/LAST
     * fragment, advance retx_so, keep retx_pending for the next call.
     * retx_pending only clears when the last byte of the SDU has been
     * submitted. */
    struct am_tx_slot *retx = tx_pick_retx(e);
    if (retx && offset == 0) {
        uint32_t remaining = retx->sdu_len - retx->retx_so;
        int is_mid_retx = (retx->retx_so != 0);
        uint32_t hdr = is_mid_retx ? hdr_w_so : hdr_no_so;
        if (pdu_budget <= hdr) return -ENOSPC;
        uint32_t take = pdu_budget - hdr;
        if (take > remaining) take = remaining;
        int seg_last = (take == remaining);

        h.sn = retx->sn;
        if (!is_mid_retx && seg_last) {
            h.si = RLC_SI_COMPLETE;
        } else if (!is_mid_retx) {
            h.si = RLC_SI_FIRST;
        } else if (seg_last) {
            h.si     = RLC_SI_LAST;
            h.has_so = 1;
            h.so     = (uint16_t)retx->retx_so;
        } else {
            h.si     = RLC_SI_MIDDLE;
            h.has_so = 1;
            h.so     = (uint16_t)retx->retx_so;
        }

        /* Force P=1 on the retx if t-PollRetransmit expiry flagged it.
         * Otherwise the §5.3.3.2 second-paragraph triggers still apply to
         * a retransmission; seg_last stands in for its buffer-emptying
         * condition on the same POLICY grounds set out at should_poll(),
         * and a retransmission consumes no new SN so it cannot stall the
         * transmitting window. */
        int force_poll = retx->needs_poll_on_retx;
        h.p = force_poll ? 1 :
              should_poll(e, take, /*is_retx=*/1, /*last_of_buf=*/seg_last,
                          /*stall=*/0);

        int rc = rlc_amd_encode(e->cfg.sn_size, &h,
                                retx->sdu + retx->retx_so, take,
                                out, cap, out_len);
        if (rc != 0) return rc;
        *sdu_bytes_consumed = 0;    /* caller's SDU untouched */
        *last = 1;                  /* this form_pdu call is done */

        retx->retx_so += take;
        if (seg_last) {
            retx->retx_pending      = 0;
            retx->retx_so           = 0;
            retx->has_been_retx     = 1;
            retx->needs_poll_on_retx = 0;
        } else {
            /* More fragments coming; don't clear the poll flag until
             * we've actually emitted the last one. */
        }

        am_note_submitted(e, h.sn);
        if (h.p) {
            am_include_poll(e, now_ms);
            /* Consumed the needs_poll flag on this PDU. The entity-level
             * §5.3.3.2 remaining-time latch is discharged too: the poll
             * it asked for has been included in an AMD PDU, and
             * should_poll() never sees it on the retransmission path. */
            e->force_poll_next = 0;
            if (force_poll) retx->needs_poll_on_retx = 0;
        }
        return 0;
    }

    if (!sdu) return -EINVAL;
    if (offset > sdu_len) return -EINVAL;

    uint32_t remaining = sdu_len - offset;

    int is_first_tx = (offset == 0);
    uint32_t sn_for_pdu;

    if (is_first_tx) {
        int rc = rlc_am_tx_queue_sdu(e, sdu, sdu_len, &sn_for_pdu);
        if (rc != 0) return rc;
    } else {
        /* Mid-segment first-tx path — reuse the SN assigned on the
         * first segment. */
        sn_for_pdu = (e->tx_next - 1u) % am_sn_mod(e->cfg.sn_size);
    }
    h.sn = sn_for_pdu;

    uint32_t take, hdr;
    if (offset == 0 && remaining + hdr_no_so <= pdu_budget) {
        h.si = RLC_SI_COMPLETE;
        hdr = hdr_no_so;
        take = remaining;
        *last = 1;
    } else if (offset == 0) {
        h.si = RLC_SI_FIRST;
        hdr = hdr_no_so;
        if (pdu_budget <= hdr) return -ENOSPC;
        take = pdu_budget - hdr;
        if (take > remaining) take = remaining;
        *last = 0;
    } else {
        hdr = hdr_w_so;
        if (pdu_budget <= hdr) return -ENOSPC;
        take = pdu_budget - hdr;
        if (take >= remaining) { h.si = RLC_SI_LAST;   take = remaining; *last = 1; }
        else                   { h.si = RLC_SI_MIDDLE; *last = 0; }
        h.has_so = 1;
        h.so = (uint16_t)offset;
    }

    h.p = should_poll(e, take, /*is_retx=*/0, *last,
                      window_will_stall(e, *last));

    int rc = rlc_amd_encode(e->cfg.sn_size, &h, sdu + offset, take,
                            out, cap, out_len);
    if (rc != 0) return rc;
    *sdu_bytes_consumed = take;

    /* Mark the slot as submitted (§5.4 discard gating + R19 remaining-
     * time retx require "at least one segment submitted to lower layers"). */
    struct am_tx_slot *tx_slot = tx_find(e, sn_for_pdu);
    if (tx_slot) tx_slot->submitted = 1;
    am_note_submitted(e, h.sn);

    /* §5.3.3.2 "To include a poll in an AMD PDU, the transmitting side
     * of an AM RLC entity shall: set the P field of the AMD PDU to "1";
     * set PDU_WITHOUT_POLL to 0; set BYTE_WITHOUT_POLL to 0." */
    if (h.p) am_include_poll(e, now_ms);
    return 0;
}

/* §5.3.2: an SDU with SN < ACK_SN is positively acknowledged only
 * when it is NOT reported in the NACK list of the same STATUS PDU. */
static int sn_in_nack_list(const struct rlc_nack *nacks, uint32_t n_nacks,
                           uint32_t sn, uint32_t m)
{
    for (uint32_t i = 0; i < n_nacks; i++) {
        uint32_t count = nacks[i].has_range ? nacks[i].nack_range : 1u;
        if (mod_sub(nacks[i].nack_sn, sn, m) < count) return 1;
    }
    return 0;
}

int rlc_am_handle_status(struct rlc_am_entity *e, uint64_t now_ms,
                         const uint8_t *status_pdu, uint32_t len,
                         uint32_t *delivered_sns, uint32_t cap,
                         uint32_t *n_delivered, int *rlf)
{
    if (!e || !status_pdu || !rlf) return -EINVAL;
    *rlf = 0;
    if (n_delivered) *n_delivered = 0;

    uint32_t ack_sn;
    struct rlc_nack nacks[32];
    uint32_t n_nacks = 0;
    int rc = rlc_status_decode_full(e->cfg.sn_size, status_pdu, len,
                                    &ack_sn, nacks,
                                    sizeof(nacks) / sizeof(nacks[0]),
                                    &n_nacks);
    if (rc != 0) return rc;

    uint32_t m = am_sn_mod(e->cfg.sn_size);

    /* §5.2.3.1.1: "When receiving a positive acknowledgement for an
     * RLC SDU with SN = x, set TX_Next_Ack equal to the SN of the
     * RLC SDU with the smallest SN, whose SN falls within the range
     * TX_Next_Ack <= SN <= TX_Next and for which a positive
     * acknowledgment has not been received yet." */
    /* The walk stops at TX_Next as well as at ACK_SN. §6.2.3.10 has the
     * transmitter read ACK_SN as "all RLC SDUs up to but not including
     * the RLC SDU with SN = ACK_SN have been received by its peer AM RLC
     * entity", and an SN at or beyond TX_Next — "the SN to be assigned
     * for the next newly generated AMD PDU" (§7.1 b) — names an SDU this
     * entity has never generated. Unbounded, a corrupt ACK_SN off the
     * wire ran this loop over the whole SN space: 262143 iterations of a
     * slot-table scan for an 18 bit SN. */
    uint32_t ack_span = mod_sub(e->tx_next_ack, ack_sn, m);
    uint32_t tx_span  = mod_sub(e->tx_next_ack, e->tx_next, m);
    if (ack_span > tx_span) ack_span = tx_span;
    for (uint32_t i = 0, sn = e->tx_next_ack; i < ack_span;
         i++, sn = (sn + 1u) % m) {
        if (sn_in_nack_list(nacks, n_nacks, sn, m)) continue;
        struct am_tx_slot *s = tx_find(e, sn);
        if (s && !s->acked) {
            s->acked = 1;
            /* §4.3.1 deliver-indication (ACK is positive acknowledgement
             * of the full RLC SDU — the peer has reassembled it). */
            if (delivered_sns && n_delivered && *n_delivered < cap) {
                delivered_sns[*n_delivered] = sn;
                (*n_delivered)++;
            }
        }
    }

    /* §5.3.2 NACK handling. Clear per-STATUS dedup flags first. */
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) e->tx[i].bumped_this_status = 0;

    for (uint32_t i = 0; i < n_nacks; i++) {
        uint32_t first = nacks[i].nack_sn;
        uint32_t count = nacks[i].has_range ? nacks[i].nack_range : 1u;
        for (uint32_t k = 0; k < count; k++) {
            uint32_t sn = (first + k) % m;
            struct am_tx_slot *s = tx_find(e, sn);
            if (!s) continue;
            /* §5.3.2: "if stopReTxDiscardedSDU is configured and no
             * discard indication for the RLC SDU has been received
             * from upper layer, or if stopReTxDiscardedSDU is not
             * configured: consider ... for retx." Only skip retx when
             * stopReTxDiscardedSDU is configured AND this SDU was
             * flagged discarded. Without the flag, the retx must
             * proceed to preserve SN continuity with the peer. */
            if (s->discarded && e->cfg.stop_retx_discarded_sdu) continue;

            if (s->retx_pending) continue; /* already scheduled */

            if (!s->has_been_retx) {
                /* §5.3.2 "considered for retransmission for the first time
                 * → set RETX_COUNT = 0." */
                s->retx_count = 0;
                s->retx_pending = 1;
                s->bumped_this_status = 1;
            } else if (!s->bumped_this_status) {
                /* Not pending, not already incremented by another NACK in
                 * this STATUS → increment RETX_COUNT. */
                s->retx_count++;
                s->retx_pending = 1;
                s->bumped_this_status = 1;
                if (e->cfg.max_retx_threshold &&
                    s->retx_count == e->cfg.max_retx_threshold) {
                    (*rlf)++;   /* one indication per SDU (§5.3.2) */
                }
            } else {
                s->retx_pending = 1; /* still mark for retx, no bump */
            }
        }
    }

    /* Advance TX_Next_Ack past contiguous ACKs, per the §5.2.3.1.1 rule
     * quoted above: the smallest SN in TX_Next_Ack <= SN <= TX_Next for
     * which a positive acknowledgment has not been received yet. An SN
     * with no slot holds no un-acknowledged RLC SDU, so it cannot be
     * that smallest SN — step over it. Breaking there pinned
     * TX_Next_Ack and stalled the transmitting window for good. */
    while (e->tx_next_ack != e->tx_next) {
        struct am_tx_slot *s = tx_find(e, e->tx_next_ack);
        if (s) {
            if (!s->acked) break;
            memset(s, 0, sizeof(*s));
            e->tx_used--;
        }
        e->tx_next_ack = (e->tx_next_ack + 1u) % m;
    }

    /* §5.3.3.3: if STATUS covers POLL_SN, stop t-PollRetransmit. */
    if (e->pr_running) {
        /* Either ACK_SN > POLL_SN, or any NACK covers POLL_SN → the
         * peer has "acknowledged" (positively or negatively). */
        uint32_t a = mod_sub(e->poll_sn, ack_sn, m);
        uint32_t w = am_window_size(e->cfg.sn_size);
        if (a > 0u && a < w) {
            e->pr_running = 0;
        } else {
            for (uint32_t i = 0; i < n_nacks; i++) {
                uint32_t first = nacks[i].nack_sn;
                uint32_t cnt = nacks[i].has_range ? nacks[i].nack_range : 1u;
                for (uint32_t k = 0; k < cnt; k++) {
                    if ((first + k) % m == e->poll_sn) {
                        e->pr_running = 0;
                        break;
                    }
                }
                if (!e->pr_running) break;
            }
        }
    }
    (void)now_ms;
    return 0;
}

/* ─── RX path helpers ────────────────────────────────────────── */

static struct am_rx_slot *rx_find(struct rlc_am_entity *e, uint32_t sn) {
    for (uint32_t i = 0; i < GNB_RLC_AM_RX_SLOT_CAPACITY; i++) {
        if (e->rx[i].used && e->rx[i].sn == sn) return &e->rx[i];
    }
    return NULL;
}
static struct am_rx_slot *rx_alloc(struct rlc_am_entity *e, uint32_t sn) {
    for (uint32_t i = 0; i < GNB_RLC_AM_RX_SLOT_CAPACITY; i++) {
        if (!e->rx[i].used) {
            memset(&e->rx[i], 0, sizeof(e->rx[i]));
            e->rx[i].used = 1;
            e->rx[i].sn = sn;
            return &e->rx[i];
        }
    }
    return NULL;
}
static void rx_free(struct am_rx_slot *s) {
    if (s) memset(s, 0, sizeof(*s));
}

/* Returns 1 if the received bytes of this slot form a contiguous range
 * [0, max_end) with no holes. Used by §5.2.3.2.3 t-Reassembly stop
 * condition "no missing byte segment of the SDU ... before the last
 * byte of all received segments." */
static int rx_contiguous_from_zero(const struct am_rx_slot *s) {
    if (!s->seg_count) return 0;
    uint32_t covered = 0;
    for (uint32_t pass = 0; pass < s->seg_count; pass++) {
        uint32_t best_end = covered;
        for (uint32_t i = 0; i < s->seg_count; i++) {
            uint32_t a = s->segs[i].so, b = s->segs[i].end;
            if (a <= covered && b > best_end) best_end = b;
        }
        if (best_end == covered) return 0;
        covered = best_end;
    }
    return 1;
}

/* Returns 1 if the new byte range [so, so+len) is fully contained in
 * the union of already-received segments (§5.2.3.2.2 "byte segments y
 * to z have been received before" → discard). 0 otherwise. */
static int rx_segment_is_duplicate(const struct am_rx_slot *s,
                                   uint16_t so, uint32_t len)
{
    if (!s->seg_count || len == 0) return 0;
    uint32_t range_end = (uint32_t)so + len;
    uint32_t covered = so;
    for (uint32_t pass = 0; pass < s->seg_count && covered < range_end; pass++) {
        uint32_t best_end = covered;
        for (uint32_t i = 0; i < s->seg_count; i++) {
            uint32_t a = s->segs[i].so, b = s->segs[i].end;
            if (a <= covered && b > best_end) best_end = b;
        }
        if (best_end == covered) return 0;
        covered = best_end;
    }
    return covered >= range_end;
}

static int rx_add_segment(struct am_rx_slot *s, enum rlc_si si,
                          uint16_t so, const uint8_t *data, uint32_t len)
{
    if ((uint32_t)so + len > GNB_RLC_SDU_CAPACITY_BYTES) return -E2BIG;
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
    if (s->have_first && s->have_last) {
        for (uint32_t i = 1; i < s->seg_count; i++) {
            for (uint32_t j = i; j > 0 &&
                 s->segs[j-1].so > s->segs[j].so; j--) {
                uint16_t a = s->segs[j-1].so, b = s->segs[j-1].end;
                s->segs[j-1].so = s->segs[j].so; s->segs[j-1].end = s->segs[j].end;
                s->segs[j].so = a; s->segs[j].end = b;
            }
        }
        uint32_t covered = 0;
        for (uint32_t i = 0; i < s->seg_count; i++) {
            if (s->segs[i].so > covered) return 0;
            if (s->segs[i].end > covered) covered = s->segs[i].end;
        }
        if (covered >= s->total_len) { s->complete = 1; return 1; }
    }
    return 0;
}

/* Hand one reassembled SDU up. The slot is NOT freed here: §5.2.3.2.3
 * delivers an SDU the moment its last byte arrives, which can be well
 * ahead of RX_Next, and every state-variable walk afterwards
 * (next_not_fully_received, the RX_Next advance, the t-Reassembly and
 * t-RxDiscard conditions) asks "have all bytes of the SDU with SN = x
 * been received". The slot is reclaimed when RX_Next passes it, or when
 * t-RxDiscard discards it. */
static void am_deliver(struct am_rx_slot *s,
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
}

/* §5.3.4 Status reporting — trigger + prohibit handling.
 *
 * The trigger itself is unconditional; only the transmission is gated.
 * "When STATUS reporting has been triggered, the receiving side of an
 * AM RLC entity shall: if t-StatusProhibit is not running: at the first
 * transmission opportunity indicated by lower layer, construct a STATUS
 * PDU and submit it to lower layer. else: at the first transmission
 * opportunity indicated by lower layer after t-StatusProhibit expires,
 * construct a single STATUS PDU ... and submit it to lower layer."
 * Returning 0 while prohibited used to drop the trigger outright, so a
 * report owed to the peer was never sent once t-StatusProhibit expired
 * unless some later event happened to re-trigger it. The latch keeps
 * the obligation; rlc_am_tick releases it when the timer expires. */
static int trigger_status_if_allowed(struct rlc_am_entity *e) {
    e->status_pending = 1;
    if (e->sp_running) return 0;
    return 1;
}

/* §5.3.4, polling trigger: "When an AMD PDU with SN = x and the P field
 * set to "1" is received from lower layer, the receiving side of an AM
 * RLC entity shall: ... else: delay triggering the STATUS report until
 * x < RX_Highest_Status or x >= RX_Next + AM_Window_Size."
 *
 * "Delay" is an obligation that outlives the PDU that carried the poll,
 * so x is held and the condition re-tested after every update of RX_Next
 * and RX_Highest_Status. Dropping the poll instead left it answered only
 * if t-Reassembly happened to expire; when the gap filled first the
 * peer's poll went unanswered until t-PollRetransmit. The lowest pending
 * SN is the one kept, because its condition becomes true first and one
 * STATUS report discharges every poll outstanding. */
static void am_poll_latch(struct rlc_am_entity *e, uint32_t sn) {
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    /* §7.1: "RX_Next shall be assumed as the modulus base ... at the
     * receiving side of an AM RLC entity". */
    if (!e->poll_delayed ||
        mod_sub(e->rx_next, sn, m) <
        mod_sub(e->rx_next, e->poll_delayed_sn, m)) {
        e->poll_delayed_sn = sn;
    }
    e->poll_delayed = 1;
}

static int am_poll_due(struct rlc_am_entity *e) {
    if (!e->poll_delayed) return 0;
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    uint32_t w = am_window_size(e->cfg.sn_size);
    uint32_t x   = mod_sub(e->rx_next, e->poll_delayed_sn, m);
    uint32_t rhs = mod_sub(e->rx_next, e->rx_highest_status, m);
    if (x < rhs || x >= w) { e->poll_delayed = 0; return 1; }
    return 0;
}

/* Walk the RX buffer and return the SN of the first SDU with SN > `from`
 * for which not all bytes have been received. Used to step RX_Highest_Status
 * (§5.2.3.2.3) and RX_Next (§5.2.3.2.3) forward. */
static uint32_t next_not_fully_received(const struct rlc_am_entity *e,
                                        uint32_t from)
{
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    /* §5.2.3.2.1 bounds how far this can run: "a SN falls within the
     * receiving window if RX_Next <= SN < RX_Next + AM_Window_Size; a SN
     * falls outside of the receiving window otherwise", and a PDU
     * outside the window is discarded by §5.2.3.2.2 — so no SN beyond
     * AM_Window_Size can be fully received, and the walk must stop
     * there. Scanning the whole SN space instead meant 262144 passes
     * over the slot table per received PDU for an 18-bit SN. */
    uint32_t w = am_window_size(e->cfg.sn_size);
    uint32_t sn = (from + 1u) % m;
    for (uint32_t i = 0; i < w; i++) {
        const struct am_rx_slot *s = NULL;
        for (uint32_t j = 0; j < GNB_RLC_AM_RX_SLOT_CAPACITY; j++) {
            if (e->rx[j].used && e->rx[j].sn == sn) { s = &e->rx[j]; break; }
        }
        if (!s || !s->complete) return sn;
        sn = (sn + 1u) % m;
    }
    return sn;
}

/* §5.2.3.2.3 t-Reassembly start/stop/restart state machine, invoked
 * after an AMD PDU has been placed in the reception buffer. */
static void am_reassembly_state_machine(struct rlc_am_entity *e, uint64_t now_ms)
{
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    uint32_t w = am_window_size(e->cfg.sn_size);

    if (e->tr_running) {
        /* §5.2.3.2.3 stop conditions. */
        int stop = 0;
        if (e->rx_next_status_trigger == e->rx_next) {
            stop = 1;
        } else if (e->rx_next_status_trigger == ((e->rx_next + 1u) % m)) {
            const struct am_rx_slot *s = rx_find((struct rlc_am_entity *)e,
                                                 e->rx_next);
            /* "no missing byte segment of the SDU associated with SN =
             * RX_Next before the last byte of all received segments." */
            if (s && rx_contiguous_from_zero(s)) stop = 1;
        } else {
            uint32_t trig_off = mod_sub(e->rx_next, e->rx_next_status_trigger, m);
            if (trig_off >= w &&
                e->rx_next_status_trigger != (e->rx_next + w) % m) {
                stop = 1;
            }
        }
        if (stop) e->tr_running = 0;
    }

    if (!e->tr_running) {
        /* §5.2.3.2.3 start conditions. */
        uint32_t rnh_off = mod_sub(e->rx_next, e->rx_next_highest, m);
        int start = 0;
        if (rnh_off > 1u && rnh_off < w) {
            start = 1;                     /* RX_Next_Highest > RX_Next + 1 */
        } else if (e->rx_next_highest == ((e->rx_next + 1u) % m)) {
            const struct am_rx_slot *s = rx_find((struct rlc_am_entity *)e,
                                                 e->rx_next);
            /* Symmetric to the stop clause: start only when there's an
             * actual missing byte in the contiguous prefix. */
            if (s && !rx_contiguous_from_zero(s)) start = 1;
        }
        if (start) {
            e->tr_running = 1;
            e->tr_deadline_ms = now_ms + e->cfg.t_reassembly_ms;
            e->rx_next_status_trigger = e->rx_next_highest;
        }
    }
}

/* §5.2.3.2.3 t-RxDiscard state machine — structurally identical to
 * t-Reassembly's, but pivots on RX_Next_Discard_Trigger. Only runs
 * when t-RxDiscard is configured. */
static void am_rxdiscard_state_machine(struct rlc_am_entity *e, uint64_t now_ms)
{
    if (e->cfg.t_rx_discard_ms == 0) return;
    uint32_t m = am_sn_mod(e->cfg.sn_size);
    uint32_t w = am_window_size(e->cfg.sn_size);

    if (e->rd_running) {
        int stop = 0;
        if (e->rx_next_discard_trigger == e->rx_next) {
            stop = 1;
        } else if (e->rx_next_discard_trigger == ((e->rx_next + 1u) % m)) {
            const struct am_rx_slot *s = rx_find(e, e->rx_next);
            if (s && rx_contiguous_from_zero(s)) stop = 1;
        } else {
            uint32_t d_off = mod_sub(e->rx_next, e->rx_next_discard_trigger, m);
            if (d_off >= w &&
                e->rx_next_discard_trigger != (e->rx_next + w) % m) {
                stop = 1;
            }
        }
        if (stop) e->rd_running = 0;
    }

    if (!e->rd_running) {
        uint32_t rnh_off = mod_sub(e->rx_next, e->rx_next_highest, m);
        int start = 0;
        if (rnh_off > 1u && rnh_off < w) {
            start = 1;
        } else if (e->rx_next_highest == ((e->rx_next + 1u) % m)) {
            const struct am_rx_slot *s = rx_find(e, e->rx_next);
            if (s && !rx_contiguous_from_zero(s)) start = 1;
        }
        if (start) {
            e->rd_running = 1;
            e->rd_deadline_ms = now_ms + e->cfg.t_rx_discard_ms;
            e->rx_next_discard_trigger = e->rx_next_highest;
        }
    }
}

int rlc_am_rx_push(struct rlc_am_entity *e, uint64_t now_ms,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_delivered_sdu *out_delivered,
                   uint32_t cap, uint32_t *n_delivered,
                   int *status_triggered)
{
    if (!e || !n_delivered || !status_triggered) return -EINVAL;
    *n_delivered = 0;
    *status_triggered = 0;
    /* §5.6.1 silent-discard for zero-length / NULL body. */
    if (!pdu || len == 0) { (void)now_ms; return 0; }

    struct rlc_am_hdr h;
    const uint8_t *data; uint32_t dlen;
    int rc = rlc_amd_decode(e->cfg.sn_size, pdu, len, &h, &data, &dlen);
    if (rc != 0) {
        /* §5.6.1: "discard the received RLC PDU" on reserved/invalid
         * values. Silent — do not propagate the decode error. */
        return 0;
    }

    uint32_t m = am_sn_mod(e->cfg.sn_size);
    uint32_t w = am_window_size(e->cfg.sn_size);

    /* §5.2.3.2.2 window check. */
    uint32_t off = mod_sub(e->rx_next, h.sn, m);
    if (off >= w) {
        /* §5.3.4: a poll P=1 with x outside the window still triggers
         * STATUS — the peer needs to know we're stuck. */
        if (h.p) *status_triggered = trigger_status_if_allowed(e);
        (void)now_ms;
        return 0;
    }

    /* §5.2.3.2.2 duplicate detection: if every byte of this segment has
     * been received before, discard the AMD PDU. */
    struct am_rx_slot *s = rx_find(e, h.sn);
    uint16_t seg_so = h.has_so ? h.so : 0;
    if (s && rx_segment_is_duplicate(s, seg_so, dlen)) {
        /* §5.3.4: "if the AMD PDU is to be discarded as specified in
         * clause 5.2.3.2.2; or if x < RX_Highest_Status or x >= RX_Next
         * + AM_Window_Size: trigger a STATUS report." Those are OR'd, so
         * being discarded is on its own enough — a duplicate carrying a
         * poll triggers whatever its SN is, and the SN test that used to
         * gate this could withhold the report the peer is asking for. */
        if (h.p) *status_triggered = trigger_status_if_allowed(e);
        (void)now_ms;
        return 0;
    }

    if (!s) s = rx_alloc(e, h.sn);
    if (!s) return -ENOSPC;

    int done = rx_add_segment(s, h.si, seg_so, data, dlen);
    if (done < 0) return done;

    /* §5.2.3.2.3 if x >= RX_Next_Highest: update RX_Next_Highest to x+1. */
    uint32_t cand_highest = (h.sn + 1u) % m;
    uint32_t adv = mod_sub(e->rx_next_highest, cand_highest, m);
    if (adv > 0u && adv < w) e->rx_next_highest = cand_highest;

    if (done == 1) {
        /* §5.2.3.2.3: "if all bytes of the RLC SDU with SN = x are
         * received: reassemble the RLC SDU from AMD PDU(s) with SN = x,
         * remove RLC headers when doing so and deliver the reassembled
         * RLC SDU to upper layer". That bullet carries no condition on x
         * — only the two bullets under it do — and §4.2.1.3.3 says the
         * receiving side shall "reassemble RLC SDUs from the received
         * AMD PDUs and deliver the RLC SDUs to upper layer as soon as
         * they are available". Gating delivery on x = RX_Next made AM an
         * in-order channel and held every completed SDU behind the gap
         * ahead of it; in NR the reordering belongs to PDCP. */
        am_deliver(s, out_delivered, cap, n_delivered);

        /* "if x = RX_Highest_Status: update RX_Highest_Status to the SN
         * of the first RLC SDU with SN > current RX_Highest_Status for
         * which not all bytes have been received." */
        if (h.sn == e->rx_highest_status) {
            e->rx_highest_status = next_not_fully_received(e,
                                                           e->rx_highest_status);
        }
        /* "if x = RX_Next: update RX_Next to the SN of the first RLC SDU
         * with SN > current RX_Next for which not all bytes have been
         * received." Everything RX_Next steps over is complete and has
         * already been delivered, so its slot is reclaimed here. */
        if (h.sn == e->rx_next) {
            for (;;) {
                struct am_rx_slot *cur = rx_find(e, e->rx_next);
                if (!cur || !cur->complete) break;
                rx_free(cur);
                e->rx_next = (e->rx_next + 1u) % m;
            }
        }
    }

    am_reassembly_state_machine(e, now_ms);
    am_rxdiscard_state_machine(e, now_ms);

    /* §5.3.4 poll-trigger, evaluated against RX_Next and
     * RX_Highest_Status as this PDU has just left them. A poll whose
     * condition is not met yet is held by am_poll_latch and re-tested
     * here on every later PDU, which is what "delay triggering the
     * STATUS report until ..." asks for. */
    if (h.p) am_poll_latch(e, h.sn);
    if (am_poll_due(e)) *status_triggered = trigger_status_if_allowed(e);
    return 0;
}

/* Build the partial-SDU NACKs (with SOstart/SOend) for the holes in a
 * partially-received slot. §5.3.4 "for a continuous sequence of byte
 * segments of a partly received RLC SDU that have not been received yet:
 * include in the STATUS PDU a set of NACK_SN, SOstart and SOend."
 *
 * They are produced into the caller's scratch array rather than straight
 * into the report, because an SDU's hole list is all-or-nothing: a report
 * that carried only some of the holes would leave the rest looking
 * received. The caller commits the whole set or none of it. At most
 * seg_count + 1 = 17 entries. */
static void nacks_append_partial(struct rlc_nack *nacks, uint32_t *n,
                                 uint32_t cap, uint32_t sn,
                                 const struct am_rx_slot *s)
{
    /* Sort-on-write: copy the segments and insertion-sort by so. */
    struct { uint16_t so, end; } sorted[16];
    uint32_t nseg = s->seg_count;
    if (nseg > 16) nseg = 16;
    for (uint32_t i = 0; i < nseg; i++) {
        sorted[i].so  = s->segs[i].so;
        sorted[i].end = s->segs[i].end;
    }
    for (uint32_t i = 1; i < nseg; i++) {
        for (uint32_t j = i; j > 0 && sorted[j-1].so > sorted[j].so; j--) {
            uint16_t a = sorted[j-1].so, b = sorted[j-1].end;
            sorted[j-1].so  = sorted[j].so;
            sorted[j-1].end = sorted[j].end;
            sorted[j].so = a; sorted[j].end = b;
        }
    }

    uint32_t covered = 0;
    for (uint32_t i = 0; i < nseg && *n < cap; i++) {
        if (sorted[i].so > covered) {
            nacks[*n].nack_sn   = sn;
            nacks[*n].has_so    = 1;
            nacks[*n].so_start  = (uint16_t)covered;
            nacks[*n].so_end    = (uint16_t)(sorted[i].so - 1u);
            nacks[*n].has_range = 0;
            (*n)++;
        }
        if (sorted[i].end > covered) covered = sorted[i].end;
    }
    /* Trailing gap. Known length iff we've seen LAST; otherwise SOend
     * = 0xFFFF (per §6.2.3.15 "missing portion extends to the last
     * byte of the RLC SDU"). */
    if (s->have_last) {
        if (covered < s->total_len && *n < cap) {
            nacks[*n].nack_sn   = sn;
            nacks[*n].has_so    = 1;
            nacks[*n].so_start  = (uint16_t)covered;
            nacks[*n].so_end    = (uint16_t)(s->total_len - 1u);
            nacks[*n].has_range = 0;
            (*n)++;
        }
    } else if (*n < cap) {
        nacks[*n].nack_sn   = sn;
        nacks[*n].has_so    = 1;
        nacks[*n].so_start  = (uint16_t)covered;
        nacks[*n].so_end    = 0xFFFF;
        nacks[*n].has_range = 0;
        (*n)++;
    }
}

int rlc_am_rx_build_status(struct rlc_am_entity *e, uint64_t now_ms,
                           uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!e || !out || !out_len) return -EINVAL;

    uint32_t m = am_sn_mod(e->cfg.sn_size);

    /* §5.3.4 NACK iteration range: RX_Next <= SN < RX_Highest_Status.
     * Classify each SN in the range:
     *  - complete  → skip
     *  - no slot   → fully missing (coalesce into NACK range)
     *  - partial   → emit partial-SDU NACK(s) with SOstart/SOend
     * Consecutive fully-missing SNs coalesce into one NACK with
     * nack_range per §5.3.4 / §6.2.3.x. */
    struct rlc_nack nacks[32];
    const uint32_t nack_cap = sizeof(nacks) / sizeof(nacks[0]);
    uint32_t n_nacks = 0;

    /* Index in nacks[] of the run of fully-missing SNs still growing, or
     * -1. The entry is written the moment the run opens and widened in
     * place, so the report's encoded size is always known exactly. */
    int32_t run_idx = -1;

    /* §5.3.4 has the receiving side walk "starting with SN = RX_Next up
     * to the point where the resulting STATUS PDU still fits to the
     * total size of RLC PDU(s) indicated by lower layer" — `cap` is that
     * size. Tracking the encoded length as the report is built is what
     * makes the walk stop at the right SN; asking rlc_status_encode_full
     * afterwards only yields -ENOSPC, and returning that sends the peer
     * no STATUS at all, which is the outcome §5.3.4 is written to
     * avoid. */
    uint32_t bytes = rlc_status_encoded_len(e->cfg.sn_size, NULL, 0);

    /* §5.3.4: "set the ACK_SN to the SN of the next not received RLC SDU
     * which is not indicated as missing and is not discarded due to the
     * expiry of t-RxDiscard in the resulting STATUS PDU."
     *
     * "in the resulting STATUS PDU" is load-bearing. If the report runs
     * out of room before RX_Highest_Status is reached, the SDUs beyond
     * that point are missing but NOT indicated as missing in this PDU,
     * and §6.2.3.10 then has the transmitter interpret "that all RLC SDUs
     * up to but not including the RLC SDU with SN = ACK_SN have been
     * received by its peer AM RLC entity, excluding those RLC SDUs
     * indicated in the STATUS PDU with NACK_SN" — it would free SDUs
     * that never arrived. ACK_SN therefore comes down to the first SN
     * this report cannot speak for. */
    uint32_t ack_sn = e->rx_highest_status;

    for (uint32_t sn = e->rx_next; sn != e->rx_highest_status;
         sn = (sn + 1u) % m) {
        struct am_rx_slot *s = rx_find(e, sn);

        if (s == NULL) {                       /* fully missing */
            /* §6.2.3.17 caps one range: "NACK range field / Length: 8
             * bits / This NACK range field is the number of
             * consecutively lost RLC SDUs starting from and including
             * NACK_SN" — at most 255 SDUs, so a longer gap is split
             * across NACKs. */
            if (run_idx >= 0 && nacks[run_idx].nack_range < 255u) {
                /* Widening costs the NACK range byte only the first
                 * time, when the run goes from one SDU to two. */
                uint32_t add = nacks[run_idx].has_range ? 0u : 1u;
                if (bytes + add > cap) { ack_sn = sn; break; }
                bytes += add;
                nacks[run_idx].has_range  = 1;
                nacks[run_idx].nack_range =
                    (uint8_t)(nacks[run_idx].nack_range + 1u);
                continue;
            }
            struct rlc_nack open = {0};
            open.nack_sn    = sn;
            open.nack_range = 1;
            uint32_t add = rlc_status_nack_len(e->cfg.sn_size, &open);
            if (n_nacks >= nack_cap || bytes + add > cap) {
                ack_sn = sn;
                break;
            }
            bytes += add;
            nacks[n_nacks] = open;
            run_idx = (int32_t)n_nacks;
            n_nacks++;
            continue;
        }

        run_idx = -1;                          /* the run, if any, ends here */

        if (!s->complete) {                    /* partly received */
            struct rlc_nack holes[17];
            uint32_t n_holes = 0;
            nacks_append_partial(holes, &n_holes,
                                 sizeof(holes) / sizeof(holes[0]), sn, s);
            uint32_t add = 0;
            for (uint32_t i = 0; i < n_holes; i++) {
                add += rlc_status_nack_len(e->cfg.sn_size, &holes[i]);
            }
            if (n_nacks + n_holes > nack_cap || bytes + add > cap) {
                /* The hole list for this SDU cannot be carried whole, so
                 * the report cannot fully describe SN either. Let ACK_SN
                 * stop at SN — everything from SN on is then simply
                 * unacknowledged, which is what §6.2.3.10 makes of an SN
                 * at or above ACK_SN. */
                ack_sn = sn;
                break;
            }
            for (uint32_t i = 0; i < n_holes; i++) nacks[n_nacks++] = holes[i];
            bytes += add;
        }
        /* complete → nothing to report */
    }

    int rc = rlc_status_encode_full(e->cfg.sn_size, ack_sn,
                                    nacks, n_nacks, out, cap, out_len);
    if (rc != 0) return rc;

    /* §5.3.4: "When a STATUS PDU has been submitted to lower layer, the
     * receiving side of an AM RLC entity shall: start t-StatusProhibit."
     * The obligation latched by trigger_status_if_allowed is discharged
     * by this PDU. */
    e->status_pending = 0;
    e->poll_delayed   = 0;   /* one report answers every poll outstanding */
    if (e->cfg.t_status_prohibit_ms > 0) {
        e->sp_running = 1;
        e->sp_deadline_ms = now_ms + e->cfg.t_status_prohibit_ms;
    }
    return 0;
}

int rlc_am_tick(struct rlc_am_entity *e, uint64_t now_ms,
                struct rlc_delivered_sdu *out_delivered,
                uint32_t cap, uint32_t *n_delivered,
                int *status_triggered)
{
    if (!e || !status_triggered) return -EINVAL;
    if (n_delivered) *n_delivered = 0;
    *status_triggered = 0;
    (void)out_delivered;
    (void)cap;

    /* t-StatusProhibit (§5.3.4). On expiry, release any trigger latched
     * while the timer was running — one STATUS PDU, however many times
     * reporting was triggered meanwhile. */
    if (e->sp_running && now_ms >= e->sp_deadline_ms) {
        e->sp_running = 0;
        if (e->status_pending) *status_triggered = 1;
    }

    /* t-Reassembly (§5.2.3.2.4). On expiry:
     *  - update RX_Highest_Status to the SN of the first SDU with
     *    SN >= RX_Next_Status_Trigger for which not all bytes received;
     *  - if RX_Next_Highest > RX_Highest_Status + 1, or =+1 with a gap
     *    inside the SDU at RX_Highest_Status: restart t-Reassembly and
     *    set RX_Next_Status_Trigger to RX_Next_Highest;
     *  - trigger STATUS per §5.3.4 detection of reception failure. */
    if (e->tr_running && now_ms >= e->tr_deadline_ms) {
        uint32_t m = am_sn_mod(e->cfg.sn_size);
        uint32_t w = am_window_size(e->cfg.sn_size);
        e->tr_running = 0;

        /* Bounded by AM_Window_Size for the §5.2.3.2.1 reason given at
         * next_not_fully_received(): nothing beyond the receiving window
         * can be fully received. */
        uint32_t cursor = e->rx_next_status_trigger;
        for (uint32_t i = 0; i < w; i++) {
            struct am_rx_slot *s = rx_find(e, cursor);
            if (!s || !s->complete) break;
            cursor = (cursor + 1u) % m;
        }
        e->rx_highest_status = cursor;

        uint32_t rnh_off = mod_sub(e->rx_highest_status, e->rx_next_highest, m);
        int restart = 0;
        if (rnh_off > 1u && rnh_off < w) {
            restart = 1;
        } else if (e->rx_next_highest == ((e->rx_highest_status + 1u) % m)) {
            /* §5.2.3.2.4 asks for "at least one missing byte segment of
             * the SDU associated with SN = RX_Highest_Status before the
             * last byte of all received segments of this SDU" — a hole
             * inside the received prefix, not merely an incomplete SDU.
             * Testing !complete restarted the timer for an SDU whose
             * segments are contiguous and simply still short of their
             * last segment, which is the case the clause excludes. The
             * other three sites of this test already use
             * rx_contiguous_from_zero(); this one did not. */
            struct am_rx_slot *s = rx_find(e, e->rx_highest_status);
            if (s && !rx_contiguous_from_zero(s)) restart = 1;
        }
        if (restart) {
            e->tr_running = 1;
            e->tr_deadline_ms = now_ms + e->cfg.t_reassembly_ms;
            e->rx_next_status_trigger = e->rx_next_highest;
        }

        if (trigger_status_if_allowed(e)) *status_triggered = 1;
    }

    /* t-PollRetransmit (§5.3.3.4). Flag unacked slots for retx and
     * require the next retx PDU to carry P=1 (spec: "include a poll
     * in an AMD PDU as described in section 5.3.3.2"). */
    if (e->pr_running && now_ms >= e->pr_deadline_ms) {
        e->pr_running = 0;
        uint32_t m = am_sn_mod(e->cfg.sn_size);
        int first_marked = 0;
        for (uint32_t sn = e->tx_next_ack; sn != e->tx_next;
             sn = (sn + 1u) % m) {
            struct am_tx_slot *s = tx_find(e, sn);
            if (s && !s->acked) {
                s->retx_pending = 1;
                /* Attach the mandatory poll to the first SDU scheduled
                 * — that is the one the retx loop will emit first. */
                if (!first_marked) { s->needs_poll_on_retx = 1; first_marked = 1; }
            }
        }
    }

    /* t-RxDiscard (§5.2.3.2.5). On expiry:
     *  - discard AMD PDU(s) in the reception buffer with SN <
     *    RX_Next_Discard_Trigger;
     *  - update RX_Next to the SN of the first SDU with SN >=
     *    RX_Next_Discard_Trigger for which not all bytes received;
     *  - if RX_Highest_Status falls outside the receiving window,
     *    update RX_Highest_Status to RX_Next;
     *  - conditionally restart t-RxDiscard. */
    if (e->rd_running && now_ms >= e->rd_deadline_ms) {
        uint32_t m = am_sn_mod(e->cfg.sn_size);
        uint32_t w = am_window_size(e->cfg.sn_size);
        e->rd_running = 0;

        /* Free slots with SN in [RX_Next, RX_Next_Discard_Trigger). */
        for (uint32_t sn = e->rx_next;
             sn != e->rx_next_discard_trigger;
             sn = (sn + 1u) % m) {
            struct am_rx_slot *s = rx_find(e, sn);
            if (s) rx_free(s);
        }

        /* Walk RX_Next to the first not-fully-received SN at or beyond
         * RX_Next_Discard_Trigger. */
        uint32_t cursor = e->rx_next_discard_trigger;
        for (uint32_t i = 0; i < w; i++) {   /* §5.2.3.2.1 window bound */
            struct am_rx_slot *s = rx_find(e, cursor);
            if (!s || !s->complete) break;
            cursor = (cursor + 1u) % m;
        }
        e->rx_next = cursor;

        /* If RX_Highest_Status fell outside the window after RX_Next
         * moved, snap it to RX_Next. */
        uint32_t rhs_off = mod_sub(e->rx_next, e->rx_highest_status, m);
        if (rhs_off >= w) e->rx_highest_status = e->rx_next;

        /* Restart conditions (§5.2.3.2.5). */
        uint32_t rnh_off = mod_sub(e->rx_next, e->rx_next_highest, m);
        int restart = 0;
        if (rnh_off > 1u && rnh_off < w) {
            restart = 1;
        } else if (e->rx_next_highest == ((e->rx_next + 1u) % m)) {
            struct am_rx_slot *s = rx_find(e, e->rx_next);
            if (s && !rx_contiguous_from_zero(s)) restart = 1;
        }
        if (restart && e->cfg.t_rx_discard_ms > 0) {
            e->rd_running = 1;
            e->rd_deadline_ms = now_ms + e->cfg.t_rx_discard_ms;
            e->rx_next_discard_trigger = e->rx_next_highest;
        }

        /* §5.3.4 "Detection of discard of an AMD PDU" — trigger STATUS. */
        if (trigger_status_if_allowed(e)) *status_triggered = 1;
    }
    return 0;
}

int rlc_am_tx_discard_sdu(struct rlc_am_entity *e, uint32_t sn) {
    if (!e) return -EINVAL;
    struct am_tx_slot *s = tx_find(e, sn);
    if (!s) return -ENOENT;
    /* §5.4: "shall not introduce an RLC SN gap when discarding." Once
     * the SN is in our table it has an assigned SN, so we keep the
     * slot but flag it — §5.3.2 + stopReTxDiscardedSDU causes subsequent
     * NACKs to be ignored for this SN, and the slot is reclaimed when
     * TX_Next_Ack naturally crosses it. */
    s->discarded = 1;
    s->retx_pending = 0;
    return 0;
}

/* §5.5 counts three things and only three: "RLC SDUs and RLC SDU
 * segments that have not yet been included in an RLC data PDU; RLC data
 * PDUs that are pending for initial transmission; RLC data PDUs that are
 * pending for retransmission (RLC AM)."
 *
 * An SDU already submitted to lower layers and merely awaiting its
 * acknowledgement is in none of those three, so it is not data volume.
 * Counting every un-ACK'd slot at full length — which is what this used
 * to do — reported the whole un-ACK'd window to MAC and inflated the
 * BSR by the entire flight of outstanding AM data.
 *
 * NOT implemented, and deliberately: the §5.5 closing paragraph adds the
 * estimated size of a pending STATUS PDU to the volume. That paragraph,
 * like the rest of §5.5, is addressed to the UE ("the UE shall estimate
 * the size of the STATUS PDU that will be transmitted in the next
 * transmission opportunity") and exists to size a MAC BSR. This entity
 * runs on the gNB side, which schedules its own STATUS PDUs directly
 * rather than asking for a grant, so there is nothing here for the
 * estimate to feed. */
static uint32_t am_slot_pending_bytes(const struct am_tx_slot *s) {
    if (!s->used || s->acked || s->discarded) return 0;
    if (!s->submitted) return s->sdu_len;   /* pending initial transmission */
    if (s->retx_pending) {
        /* Pending retransmission: what the retx cursor has still to
         * re-emit of this SDU. */
        return (s->retx_so < s->sdu_len) ? (s->sdu_len - s->retx_so) : 0u;
    }
    return 0;                               /* awaiting acknowledgement */
}

uint32_t rlc_am_tx_data_volume(const struct rlc_am_entity *e) {
    if (!e || e->tx_used == 0u) return 0;
    uint32_t total = 0;
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) {
        total += am_slot_pending_bytes(&e->tx[i]);
    }
    return total;
}

/* §5.5, delay-critical list: "delay-critical RLC SDUs and delay-critical
 * RLC SDU segments that have not yet been included in an RLC data PDU;
 * RLC data PDUs pending for initial transmission, and containing a
 * delay-critical RLC SDU or a delay-critical RLC SDU segment; RLC data
 * PDUs that are pending for retransmission (RLC AM)." Note the third
 * bullet is not qualified by delay-critical — every AM retransmission
 * counts. */
uint32_t rlc_am_tx_data_volume_delay_critical(const struct rlc_am_entity *e) {
    if (!e || e->tx_used == 0u) return 0;
    uint32_t total = 0;
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) {
        const struct am_tx_slot *s = &e->tx[i];
        if (!s->delay_critical && !s->retx_pending) continue;
        total += am_slot_pending_bytes(s);
    }
    return total;
}

/* §5.5, i:th DSR-ReportingThreshold: the SDU or its segments "that has
 * not yet been included in an RLC data PDU", plus "the corresponding RLC
 * data PDUs pending for initial transmission", plus — "if i=1, RLC data
 * PDUs that are pending for retransmission (RLC AM)". Retransmissions
 * therefore land in the first tier only, not in every tier at or above
 * the SDU's own. */
uint32_t rlc_am_tx_data_volume_dsr(const struct rlc_am_entity *e,
                                   uint8_t threshold_tier)
{
    if (!e || threshold_tier == 0 || e->tx_used == 0u) return 0;
    uint32_t total = 0;
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) {
        const struct am_tx_slot *s = &e->tx[i];
        int in_tier = (s->dsr_tier != 0 && s->dsr_tier <= threshold_tier);
        int retx_first_tier = (s->retx_pending && threshold_tier == 1u);
        if (!in_tier && !retx_first_tier) continue;
        total += am_slot_pending_bytes(s);
    }
    return total;
}

int rlc_am_tx_set_sdu_attrs(struct rlc_am_entity *e, uint32_t sn,
                            uint8_t delay_critical, uint8_t dsr_tier)
{
    if (!e) return -EINVAL;
    struct am_tx_slot *s = tx_find(e, sn);
    if (!s) return -ENOENT;
    s->delay_critical = delay_critical ? 1 : 0;
    s->dsr_tier       = dsr_tier;
    return 0;
}

/* §5.3.3.2 R19 XR remaining-time polling indication from PDCP: "if an
 * indication is received from upper layer (e.g., PDCP) that the
 * condition for remaining-time-based RLC polling has been met for an
 * RLC SDU: include a poll in the AMD PDU as described below." The
 * obligation is to poll, and the clause does not make it conditional on
 * pollPDU or pollByte, so it is carried on a dedicated entity-level
 * latch consumed by should_poll(). The old fallback inflated
 * PDU_WITHOUT_POLL / BYTE_WITHOUT_POLL past their thresholds, which does
 * nothing at all when pollPDU and pollByte are "infinity" — which is
 * exactly the default SRB1 configuration this gNB installs only at the
 * explicit upper-layer establishment event (see
 * rlc_ent_establish_srb1_default in rlc_ent_table.c) — so the indication was
 * silently dropped on every SRB. The per-slot flag still forces P=1 on
 * a retransmission of that SN, which may come first. */
int rlc_am_tx_remaining_time_poll(struct rlc_am_entity *e, uint32_t sn) {
    if (!e) return -EINVAL;
    e->force_poll_next = 1;
    struct am_tx_slot *s = tx_find(e, sn);
    if (s) s->needs_poll_on_retx = 1;
    return 0;
}

/* §5.3.2 R19 XR remaining-time retransmission indication from PDCP.
 * If the SDU has been submitted to lower layers and not yet ACK'd,
 * schedule it for retx. */
int rlc_am_tx_remaining_time_retx(struct rlc_am_entity *e, uint32_t sn) {
    if (!e) return -EINVAL;
    struct am_tx_slot *s = tx_find(e, sn);
    if (!s) return -ENOENT;
    if (s->acked || s->discarded) return 0;
    if (!s->submitted) return 0;  /* nothing to retx — never sent */
    if (!s->retx_pending) {
        s->retx_pending = 1;
        /* Per §5.3.2 "considered for retransmission for the first time":
         * if this is the first-ever retx, RETX_COUNT stays 0; otherwise
         * the handle_status logic already handles increment on next NACK.
         * Here we just mark it pending. */
    }
    return 0;
}

/* Upper-layer RETX_COUNT reset, which an R18 LTM cell switch is the
 * occasion for. The rule is TS 38.322 §7.1 c): "This counter counts the
 * number of retransmissions of an RLC SDU or RLC SDU segment (see clause
 * 5.3.2). There is one RETX_COUNT counter maintained per RLC SDU. This
 * counter is reset to zero for each RLC SDU when indicated by upper
 * layer." So the reset is an upper-layer indication, not something RLC
 * decides; the specification body has no LTM clause at all (the phrase
 * appears only in the Annex A change history, "Clarification on
 * RETX_COUNT during an LTM cell switch"), so it cannot be cited for
 * behaviour. Buffers and SN state persist — this is not a
 * re-establishment; the same AM entity continues across cells. */
void rlc_am_tx_ltm_cell_switch(struct rlc_am_entity *e) {
    if (!e) return;
    for (uint32_t i = 0; i < GNB_RLC_AM_TX_SLOT_CAPACITY; i++) {
        struct am_tx_slot *s = &e->tx[i];
        if (!s->used) continue;
        s->retx_count    = 0;
        s->has_been_retx = 0;
    }
}

uint32_t rlc_am_tx_next(const struct rlc_am_entity *e)     { return e ? e->tx_next : 0; }
uint32_t rlc_am_tx_next_ack(const struct rlc_am_entity *e) { return e ? e->tx_next_ack : 0; }
uint32_t rlc_am_rx_next(const struct rlc_am_entity *e)     { return e ? e->rx_next : 0; }
uint32_t rlc_am_rx_next_highest(const struct rlc_am_entity *e) {
    return e ? e->rx_next_highest : 0;
}
int rlc_am_t_poll_retransmit_running(const struct rlc_am_entity *e) {
    return e ? e->pr_running : 0;
}
