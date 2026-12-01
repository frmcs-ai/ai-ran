/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mmt_up_counters.h
 *
 * C-side callback contract for the OCU-UP user-plane Go counter
 * feed. The Go layer exports four exact symbols via cgo (see
 * ocu/internal/up/cgo_callbacks.go):
 *
 *   void mmt_up_on_n3_rx(uint64_t n);
 *   void mmt_up_on_n3_tx(uint64_t n);
 *   void mmt_up_on_f1u_rx(uint64_t n);
 *   void mmt_up_on_f1u_tx(uint64_t n);
 *   void mmt_up_on_pdcp_sdu_dl(uint64_t n);
 *   void mmt_up_on_pdcp_sdu_ul(uint64_t n);
 *   void mmt_up_on_pdcp_mac_failure(uint64_t n);
 *   void mmt_up_on_gtpu_keepalive_miss(void);
 *
 * The C user-plane #includes this header and calls the
 * appropriate function on every counted event. Each call is a
 * single atomic add on the Go side — cheap enough to run on the
 * fast path.
 *
 * Pass n=0 to mean "single event" (matches the variadic Go side
 * default) or pass the batch size when draining multiple frames
 * per syscall.
 *
 * Thread-safety: every export is goroutine-safe and may be
 * called from any C thread. No global lock; only atomic adds.
 */

#ifndef MMT_UP_COUNTERS_H
#define MMT_UP_COUNTERS_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* N3 interface (CU-UP ↔ UPF, GTP-U over UDP). */
void mmt_up_on_n3_rx(uint64_t n);
void mmt_up_on_n3_tx(uint64_t n);

/* F1-U interface (CU-UP ↔ DU, GTP-U over UDP). */
void mmt_up_on_f1u_rx(uint64_t n);
void mmt_up_on_f1u_tx(uint64_t n);

/* PDCP layer (TS 38.323). SDU counts include decipher +
 * integrity pass; MAC failure increments when MAC-I check fails
 * on either direction. */
void mmt_up_on_pdcp_sdu_dl(uint64_t n);
void mmt_up_on_pdcp_sdu_ul(uint64_t n);
void mmt_up_on_pdcp_mac_failure(uint64_t n);

/* GTP-U Echo Request went unanswered past
 * keepalive_miss_threshold * keepalive_echo_period_ms (see GTPU
 * config in ocu/internal/config/config.go). */
void mmt_up_on_gtpu_keepalive_miss(void);

/* Structured CU-UP UL path observation. `stage` identifies F1-U ingress,
 * TEID resolution, PDCP/SDAP transform, or N3 egress; rc is the exact
 * result from that boundary. This supplements counters with the per-UE,
 * per-DRB and per-TEID reason required to diagnose a dropped PDU. */
void mmt_up_on_ul_path(uint32_t stage, uint32_t ue_id, uint8_t drb_id,
                       uint32_t teid, uint32_t bytes, int32_t rc);

#ifdef __cplusplus
}
#endif

#endif /* MMT_UP_COUNTERS_H */
