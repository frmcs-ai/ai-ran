/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_am_entity.h — TS 38.322 AM RLC entity (§4.2.1.3, §5.2.3, §5.3,
 * §7).
 *
 * Combines the transmit and receive sides of a single AM entity.
 * Virtual-time timers — caller drives via `now_ms` on push / tick.
 *
 * State variables per §7.1:
 *   Tx: TX_Next_Ack, TX_Next, POLL_SN
 *   Rx: RX_Next, RX_Next_Status_Trigger, RX_Highest_Status,
 *       RX_Next_Highest, RX_Next_Discard_Trigger
 *   Counters: PDU_WITHOUT_POLL, BYTE_WITHOUT_POLL, RETX_COUNT
 *
 * Timers per §7.3:
 *   t-PollRetransmit  (tx-side, for poll resend)
 *   t-Reassembly      (rx-side, for STATUS trigger on loss)
 *   t-StatusProhibit  (rx-side, rate-limit STATUS emission)
 *   t-RxDiscard       (rx-side, optional, for SDU discard)
 *
 * Constants per §7.2:
 *   AM_Window_Size = 2048 (12-bit SN) or 131072 (18-bit SN)
 *
 * Parameters per §7.4 (from RRC):
 *   maxRetxThreshold, pollPDU, pollByte, stopReTxDiscardedSDU
 */
#ifndef GNB_RLC_AM_ENTITY_H
#define GNB_RLC_AM_ENTITY_H

#include <stdint.h>
#include "rlc/rlc_codec.h"
#include "rlc/rlc_um_entity.h" /* for rlc_delivered_sdu and shared build capacity */

struct rlc_am_config {
    enum rlc_am_sn_size sn_size;

    /* Timers in ms. t-Reassembly is mandatory and ms0 is a valid
     * configured TS 38.331 value; zero disables only the other timers. */
    uint64_t t_reassembly_ms;
    uint64_t t_poll_retransmit_ms;
    uint64_t t_status_prohibit_ms;
    uint64_t t_rx_discard_ms;       /* 0 = not configured */

    /* RRC parameters (§7.4). 0 for pollPDU/pollByte disables that
     * trigger (§5.3.3.2 — "if PDU_WITHOUT_POLL >= pollPDU" applies
     * only when pollPDU is configured). */
    uint32_t poll_pdu;
    uint32_t poll_byte;
    uint32_t max_retx_threshold;
    /* §7.4.d stopReTxDiscardedSDU. 0 = not configured (retx discarded
     * SDUs as normal — SN-gap avoidance); non-zero = stop retx after
     * PDCP-driven discard (§5.2.3.1.1). */
    uint8_t  stop_retx_discarded_sdu;
};

struct rlc_am_entity;

struct rlc_am_entity *rlc_am_new(const struct rlc_am_config *cfg);
void rlc_am_free(struct rlc_am_entity *e);
void rlc_am_reset(struct rlc_am_entity *e); /* §5.1.2 re-establishment */

/* ─── Transmit side (§5.2.3.1 + §5.3) ──────────────────────────── */

/* Form one AMD PDU carrying a (segment of a) SDU under pdu_budget.
 * Advances TX_Next when the last segment is formed.
 * *last is set when this PDU contains the last byte of the SDU.
 * Polling bit P is set internally per §5.3.3.2. */
int rlc_am_tx_form_pdu(struct rlc_am_entity *e, uint64_t now_ms,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint32_t offset, uint32_t pdu_budget,
                       uint8_t *out, uint32_t cap, uint32_t *out_len,
                       uint32_t *sdu_bytes_consumed, int *last);

/* Indication from the transmit-pipeline that the given SDU has been
 * queued for RLC (called before any form_pdu). The entity tracks it
 * for potential retransmission by SN. Returns the SN assigned (== TX_Next
 * before increment). */
int rlc_am_tx_queue_sdu(struct rlc_am_entity *e,
                        const uint8_t *sdu, uint32_t sdu_len,
                        uint32_t *assigned_sn);

/* Feed a received STATUS PDU (§5.3.3.3 reception of STATUS report +
 * §5.3.2 retransmission). Marks ACK'd SDUs delivered, schedules NACK'd
 * SDUs for retx, advances TX_Next_Ack, and stops t-PollRetransmit if
 * appropriate. *rlf is the number of SDUs whose RETX_COUNT reached
 * maxRetxThreshold with this STATUS PDU, each an indication of its own
 * (§5.3.2: "if RETX_COUNT = maxRetxThreshold: - indicate to upper layers
 * that max retransmission has been reached").
 *
 * §4.3.1 lists among the services RLC provides to upper layers "AM
 * data transfer, including indication of successful delivery of upper
 * layers PDUs". The SNs of newly-ACK'd SDUs are written to
 * delivered_sns[] (up to cap), with *n_delivered set accordingly. Pass
 * NULL/0 to skip this list (diagnostics-only callers). */
int rlc_am_handle_status(struct rlc_am_entity *e, uint64_t now_ms,
                         const uint8_t *status_pdu, uint32_t len,
                         uint32_t *delivered_sns, uint32_t cap,
                         uint32_t *n_delivered, int *rlf);

/* §5.4 SDU discard. Mark the RLC SDU associated with `sn` as discarded.
 * Returns 0 on success (the slot is marked), -ENOENT if no such SN is
 * tracked. Per spec: "shall discard the indicated RLC SDU, if neither
 * the RLC SDU nor a segment thereof has been submitted to the lower
 * layers". In this design the upper-layer SDU buffer lives at PDCP, so
 * once an SN is assigned here the SDU has been submitted — this call
 * flips a flag consulted by §5.3.2 (stopReTxDiscardedSDU) to suppress
 * further retransmissions rather than freeing the slot. */
int rlc_am_tx_discard_sdu(struct rlc_am_entity *e, uint32_t sn);

/* §5.5 data-volume calculation (for MAC BSR). Bytes still owed to the
 * peer: un-ACK'd initial-tx bytes + retx-pending bytes. */
uint32_t rlc_am_tx_data_volume(const struct rlc_am_entity *e);

/* §5.5 delay-critical data volume (R16+). Sum of data volume for SDUs
 * flagged delay-critical via rlc_am_tx_set_sdu_attrs. Used by MAC
 * single-entry delay BSR. */
uint32_t rlc_am_tx_data_volume_delay_critical(const struct rlc_am_entity *e);

/* §5.5 DSR-ReportingThreshold data volume (R17+, multi-entry delay
 * BSR). Sum of data volume for SDUs whose dsr_tier is <= the supplied
 * threshold index. */
uint32_t rlc_am_tx_data_volume_dsr(const struct rlc_am_entity *e,
                                   uint8_t threshold_tier);

/* Annotate an already-queued RLC SDU with delay/DSR attributes. Safe
 * to call between rlc_am_tx_queue_sdu / form_pdu and the ACK arrival.
 * Returns -ENOENT if no slot for `sn`. */
int rlc_am_tx_set_sdu_attrs(struct rlc_am_entity *e, uint32_t sn,
                            uint8_t delay_critical, uint8_t dsr_tier);

/* §5.3.3.2 R19 XR remaining-time-based polling: "if an indication is
 * received from upper layer (e.g., PDCP) that the condition for
 * remaining-time-based RLC polling has been met for an RLC SDU:
 * include a poll in the AMD PDU as described below." Call with the SN
 * of the SDU whose PDCP deadline is approaching. */
int rlc_am_tx_remaining_time_poll(struct rlc_am_entity *e, uint32_t sn);

/* §5.3.2 R19 XR remaining-time-based retransmission: "if the RLC SDU
 * or the RLC SDU segment(s) thereof has been submitted to lower layers
 * but has not been positively acknowledged: consider the RLC SDU or the
 * RLC SDU segment(s) for retransmission." */
int rlc_am_tx_remaining_time_retx(struct rlc_am_entity *e, uint32_t sn);

/* Upper-layer RETX_COUNT reset, of which an R18 LTM (L1/L2-triggered
 * Mobility) cell switch is the occasion. §7.1 c) is the rule: "There is
 * one RETX_COUNT counter maintained per RLC SDU. This counter is reset
 * to zero for each RLC SDU when indicated by upper layer." Does NOT
 * discard buffers — the entity continues on the target cell with the
 * same SN state. */
void rlc_am_tx_ltm_cell_switch(struct rlc_am_entity *e);

/* Diagnostics. */
uint32_t rlc_am_tx_next(const struct rlc_am_entity *e);
uint32_t rlc_am_tx_next_ack(const struct rlc_am_entity *e);
int      rlc_am_t_poll_retransmit_running(const struct rlc_am_entity *e);

/* ─── Receive side (§5.2.3.2 + §5.3.4) ─────────────────────────── */

/* Feed one AMD PDU into the receive path. Delivers zero or more
 * reassembled SDUs. Sets *status_triggered = 1 when a STATUS
 * report should be emitted (and t-StatusProhibit is not running).
 * If status_triggered, caller retrieves the STATUS PDU via
 * rlc_am_rx_build_status. */
int rlc_am_rx_push(struct rlc_am_entity *e, uint64_t now_ms,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_delivered_sdu *out_delivered,
                   uint32_t cap, uint32_t *n_delivered,
                   int *status_triggered);

/* Build a STATUS PDU reflecting current RX state (§5.3.4
 * construction rules). Starts t-StatusProhibit on successful emit. */
int rlc_am_rx_build_status(struct rlc_am_entity *e, uint64_t now_ms,
                           uint8_t *out, uint32_t cap, uint32_t *out_len);

/* Tick — evaluates t-Reassembly, t-StatusProhibit, t-RxDiscard,
 * t-PollRetransmit. Sets *status_triggered when a STATUS needs to
 * be emitted (caller then calls rlc_am_rx_build_status). */
int rlc_am_tick(struct rlc_am_entity *e, uint64_t now_ms,
                struct rlc_delivered_sdu *out_delivered,
                uint32_t cap, uint32_t *n_delivered,
                int *status_triggered);

/* Diagnostics. */
uint32_t rlc_am_rx_next(const struct rlc_am_entity *e);
uint32_t rlc_am_rx_next_highest(const struct rlc_am_entity *e);

#endif /* GNB_RLC_AM_ENTITY_H */
