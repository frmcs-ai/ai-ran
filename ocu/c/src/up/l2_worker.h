/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * l2_worker.h — CU-UP DL + UL worker.
 *
 * DL pipeline: dl_in_ring (SDU from NGAP/N3 GTP-U) → SDAP encap →
 *   PDCP encrypt + integrity-protect → F1-U GTP-U send to DU.
 *
 * UL pipeline: f1u_rx_ring (G-PDU from DU's RLC) → PDCP decrypt +
 *   integrity-check → SDAP decap → N3 GTP-U send to UPF / UL SDU
 *   event for NGAP DL forwarding when SRB.
 */
#ifndef OCU_L2_WORKER_H
#define OCU_L2_WORKER_H

#include <stdint.h>
#include "up_state.h"

int l2_worker_set_policy(uint32_t delivery_batch);

void *l2_worker_loop(void *arg);

/* ─── Data-path transforms (exposed for the byte-vector test) ──────
 *
 * These realise the pipeline the header describes. They are pure with
 * respect to the socket layer — they read the PDCP/SDAP entity tables
 * and produce bytes — so a test can drive them without opening sockets.
 */

/* DL: SDAP encap (adds the §6.2.2.2 DL header when qfi != 0xFF) then
 * PDCP cipher + integrity (§5.2.1) when a PDCP entity is bound for
 * (ue_id, drb_id). Falls back to pass-through when nothing is bound.
 * Writes the F1-U T-PDU to out/out_len. Returns 0 on success. */
int l2_dl_transform(uint32_t ue_id, uint8_t drb_id, uint8_t qfi,
                    uint64_t now_ms, const uint8_t *sdu, uint32_t sdu_len,
                    uint8_t *out, uint32_t cap, uint32_t *out_len);

/* UL sink — invoked once per recovered SDU (reordering may yield 0..N). */
typedef void (*l2_ul_sink)(void *user, uint32_t ue_id, uint8_t drb_id,
                           const uint8_t *sdu, uint32_t sdu_len);

/* UL: PDCP decipher + MAC-I verify + reorder (§5.2.2) when a PDCP
 * entity is bound, then SDAP decap (strips the §6.2.2.3 UL header when
 * qfi != 0xFF), calling `sink` per recovered SDU. Returns the count of
 * delivered SDUs, or -1 on a PDCP integrity failure (§5.9) — the PDU is
 * dropped in that case. */
int l2_ul_transform(uint32_t ue_id, uint8_t drb_id, uint8_t qfi,
                    uint64_t now_ms, const uint8_t *pdu, uint32_t pdu_len,
                    l2_ul_sink sink, void *user);

#endif /* OCU_L2_WORKER_H */
