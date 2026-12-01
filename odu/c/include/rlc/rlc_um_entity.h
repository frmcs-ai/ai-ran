/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_um_entity.h — TS 38.322 UM RLC entity (§4.2.1.2, §5.2.2, §7).
 *
 * Virtual-time model: caller drives the timer via `now_ms` on push
 * and via `rlc_um_tick`. This keeps the entity pure and testable
 * without a real clock.
 *
 * §7.1 state variables maintained by this module:
 *   Tx: TX_Next
 *   Rx: RX_Next_Reassembly, RX_Timer_Trigger, RX_Next_Highest
 *
 * §7.2 UM_Window_Size constants: 32 (6-bit SN) or 2048 (12-bit SN).
 * §7.3 t-Reassembly: receiver-side loss-detection timer.
 */
#ifndef GNB_RLC_UM_ENTITY_H
#define GNB_RLC_UM_ENTITY_H

#include <stdint.h>
#include "common/gnb_capacity.h"
#include "rlc/rlc_codec.h"

/* Maximum RLC SDU size. POLICY — the spec sets a ceiling, not a number
 * to store. TS 38.322 §6.2.3.2: "The maximum Data field size is the
 * maximum size of a PDCP PDU"; its NOTE says that for BAP or SRAP,
 * "the maximum Data field size can be larger than the maximum size of
 * a PDCP PDU." TS 38.323 §4.3.1 fixes the PDCP end:
 * "The maximum supported size of a PDCP SDU is 9000 bytes." The host
 * storage ceiling is therefore an explicit image-build capacity.
 *
 * It is also a memory constant: every reception/retransmission slot
 * embeds one of these buffers. Entities are allocated on demand, but the registry
 * ceiling is GNB_MAX_UES × RLC_ENT_MAX_LCID slots — size any change to
 * this constant against that product, not against one entity. */

/* §5.1.1 / §7.1 initial-state modes for the receiving UM RLC entity.
 *  NORMAL          — RX_Next_Reassembly = RX_Next_Highest = 0.
 *  SIDELINK_BCAST  — For groupcast/broadcast NR sidelink and SL-SRB4
 *                    of sidelink discovery: both are initialized to
 *                    the SN of the first received UMD PDU containing
 *                    an SN.
 *  MBS             — For UM RLC entity configured for MCCH/MTCH:
 *                    RX_Next_Highest = SN of first received UMD; the
 *                    UE implementation picks RX_Next_Reassembly to a
 *                    value before RX_Next_Highest. This impl uses the
 *                    same SN for both. */
enum rlc_um_init_mode {
    RLC_UM_INIT_NORMAL        = 0,
    RLC_UM_INIT_SIDELINK_BCAST = 1,
    RLC_UM_INIT_MBS            = 2,
};

struct rlc_um_config {
    enum rlc_um_sn_size sn_size;   /* 6 or 12 bits per RRC */
    uint64_t t_reassembly_ms;      /* TS 38.331 value, including ms0 */
    enum rlc_um_init_mode init_mode; /* §5.1.1 paragraph 2 + §7.1 */
};

/* Opaque — allocated + freed via rlc_um_new/free. */
struct rlc_um_entity;

struct rlc_um_entity *rlc_um_new(const struct rlc_um_config *cfg);
void rlc_um_free(struct rlc_um_entity *e);
void rlc_um_reset(struct rlc_um_entity *e);   /* §5.1.2 re-establishment */

/* ─── Transmit side (§5.2.2.1) ─────────────────────────────────── */

/* Form one UMD PDU from (sdu[off..off+take)) under pdu_budget bytes
 * of total size. *last reports whether this PDU contains the last
 * byte of the SDU. Returns number of SDU bytes consumed (>= 0) or
 * -errno. Sets out/out_len with the encoded PDU.
 *
 * Callers drive segmentation by looping: start with off=0, keep
 * calling until *last is set. TX_Next increments only when the SDU
 * is completed (complete-SDU PDU or last segment). */
int rlc_um_tx_form_pdu(struct rlc_um_entity *e,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint32_t offset, uint32_t pdu_budget,
                       uint8_t *out, uint32_t cap, uint32_t *out_len,
                       uint32_t *sdu_bytes_consumed, int *last);

/* ─── Receive side (§5.2.2.2) ──────────────────────────────────── */

struct rlc_delivered_sdu {
    uint32_t sn;         /* 0 for un-segmented complete SDUs. */
    int      segmented;  /* 1 if reassembled from segments    */
    uint32_t len;
    uint8_t  sdu[GNB_RLC_SDU_CAPACITY_BYTES];
};

/* Feed one UMD PDU into the receive path. Delivers zero or more
 * complete SDUs via `out_delivered`. Returns 0 / -errno. */
int rlc_um_rx_push(struct rlc_um_entity *e, uint64_t now_ms,
                   const uint8_t *pdu, uint32_t len,
                   struct rlc_delivered_sdu *out_delivered,
                   uint32_t cap, uint32_t *n_delivered);

/* Drive the t-Reassembly clock. Call periodically (or when you
 * know time has advanced). May deliver buffered segments per
 * §5.2.2.2.4. */
int rlc_um_tick(struct rlc_um_entity *e, uint64_t now_ms,
                struct rlc_delivered_sdu *out_delivered,
                uint32_t cap, uint32_t *n_delivered);

/* Diagnostics. */
uint32_t rlc_um_rx_next_reassembly(const struct rlc_um_entity *e);
uint32_t rlc_um_rx_next_highest(const struct rlc_um_entity *e);
int      rlc_um_t_reassembly_running(const struct rlc_um_entity *e);

#endif /* GNB_RLC_UM_ENTITY_H */
