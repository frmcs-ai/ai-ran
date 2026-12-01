/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_entity.h - unified TM/UM/AM handle. TS 38.322 4.2.1:
 * "Functions of the RLC sub layer are performed by RLC entities. For
 * an RLC entity configured at the gNB, there is a peer RLC entity
 * configured at the UE and vice versa." One handle per peer pair, with
 * the lifecycle verbs of §5.1 (establishment, re-establishment,
 * release).
 *
 * This header lets upper layers (PDCP via L2 worker, tests) keep a
 * single `struct rlc_entity *` per (UE, LCID) and not care about the
 * underlying mode. Dispatches into the mode-specific code in
 * rlc_um_entity.c and rlc_am_entity.c, or handles TM inline.
 */
#ifndef GNB_RLC_ENTITY_H
#define GNB_RLC_ENTITY_H

#include <stdint.h>
#include "rlc/rlc_codec.h"
#include "rlc/rlc_um_entity.h"
#include "rlc/rlc_am_entity.h"

enum rlc_mode { RLC_MODE_TM, RLC_MODE_UM, RLC_MODE_AM };

/* Logical-channel binding per mode, each from its own General clause:
 *  §4.2.1.1.1 "A TM RLC entity can be configured to submit/receive RLC
 *             PDUs through the following logical channels: BCCH, DL/UL
 *             CCCH, PCCH, and SBCCH."
 *  §4.2.1.2.1 UM: "DL/UL DTCH, SCCH, STCH, MCCH, and MTCH."
 *  §4.2.1.3.1 AM: "DL/UL DCCH, DL/UL DTCH, SCCH, and STCH."
 * The upper-layer identity is a separate axis — usually PDCP, but can
 * be BAP or SRAP. TS 38.322 §6.2.3.2 states the exception in its NOTE:
 * "the maximum Data field size can be larger than the maximum size of
 * a PDCP PDU." */
enum rlc_upper_layer {
    RLC_UL_PDCP  = 0,  /* default */
    RLC_UL_BAP   = 1,  /* §6.2.3.2 NOTE — IAB backhaul RLC channel  */
    RLC_UL_SRAP  = 2,  /* §6.2.3.2 NOTE — PC5/Uu relay RLC channel  */
};

struct rlc_entity_config {
    enum rlc_mode mode;
    /* One of the mode-specific configs is consulted based on `mode`. */
    struct rlc_um_config um;
    struct rlc_am_config am;

    /* §4.2.1 upper-layer identity. Affects max data-field size gating
     * per §6.2.3.2. */
    enum rlc_upper_layer upper_layer;

    /* R18.2 multi-path relay (N3C) routing hint. 0 = single-path
     * (default). >0 = the path index within a multi-path bundle. The
     * entity itself is single-path by construction; this field lets
     * the L2 worker route PDUs to the correct lower-layer path and
     * aggregate data-volume reporting by path. */
    uint8_t multi_path_index;
};

struct rlc_entity;

/* §5.1.1 establishment. */
struct rlc_entity *rlc_entity_establish(const struct rlc_entity_config *cfg);

/* §5.1.2 re-establishment — discard buffers, reset state. */
void rlc_entity_reestablish(struct rlc_entity *e);

/* §5.1.3 release. */
void rlc_entity_release(struct rlc_entity *e);

enum rlc_mode rlc_entity_mode(const struct rlc_entity *e);

/* Accessors for the config-bound metadata above. Reporting only: nothing
 * calls them today, and neither field changes any behaviour in this
 * entity — the L2 worker does not yet route by path index, and the
 * BAP/SRAP data-field allowance of §6.2.3.2 is not yet applied. The
 * comment here used to say the worker consumed them, which it does
 * not. */
enum rlc_upper_layer rlc_entity_upper_layer(const struct rlc_entity *e);
uint8_t              rlc_entity_path_index(const struct rlc_entity *e);

/* Unified TX: form one PDU carrying (part of) an SDU under a MAC
 * grant budget. For TM, offset must be 0 and the whole SDU must
 * fit — TMD carries no header. */
int rlc_entity_tx_form_pdu(struct rlc_entity *e, uint64_t now_ms,
                           const uint8_t *sdu, uint32_t sdu_len,
                           uint32_t offset, uint32_t pdu_budget,
                           uint8_t *out, uint32_t cap, uint32_t *out_len,
                           uint32_t *sdu_bytes_consumed, int *last);

/* Unified RX: feed one PDU. Delivers reassembled SDU(s) via out.
 * For AM, *status_triggered is set per §5.3.4 rules; caller then
 * invokes rlc_entity_build_status to drain the STATUS PDU. */
int rlc_entity_rx_push(struct rlc_entity *e, uint64_t now_ms,
                       const uint8_t *pdu, uint32_t len,
                       struct rlc_delivered_sdu *out, uint32_t cap,
                       uint32_t *n_delivered,
                       int *status_triggered);

/* AM-only. Returns -ENOTSUP for TM/UM. */
int rlc_entity_build_status(struct rlc_entity *e, uint64_t now_ms,
                            uint8_t *out, uint32_t cap, uint32_t *out_len);

/* AM-only: feed a received STATUS PDU. *rlf is the number of SDUs that
 * reached maxRetxThreshold with it (rlc_am_handle_status). delivered_sns/cap/n_delivered receive the SNs of SDUs whose
 * positive acknowledgement triggers §4.3.1 "indication of successful
 * delivery" — pass NULL/0 to skip. */
int rlc_entity_rx_status(struct rlc_entity *e, uint64_t now_ms,
                         const uint8_t *status_pdu, uint32_t len,
                         uint32_t *delivered_sns, uint32_t cap,
                         uint32_t *n_delivered, int *rlf);

/* §5.4 Upper-layer-initiated SDU discard. AM-only (UM uses PDCP-side
 * buffering; returns 0 as a no-op for UM/TM). */
int rlc_entity_tx_discard_sdu(struct rlc_entity *e, uint32_t sn);

/* §5.5 MAC BSR data volume — bytes of upper-layer PDUs waiting to be
 * or being transmitted by RLC (including retx). */
uint32_t rlc_entity_tx_data_volume(const struct rlc_entity *e);

/* §5.5 delay-critical data volume (R16+). */
uint32_t rlc_entity_tx_data_volume_delay_critical(const struct rlc_entity *e);

/* §5.5 DSR-ReportingThreshold data volume (R17+). */
uint32_t rlc_entity_tx_data_volume_dsr(const struct rlc_entity *e,
                                       uint8_t threshold_tier);

/* Annotate a queued AM SDU with delay-critical flag and DSR tier
 * (AM-only; no-op for UM/TM). */
int rlc_entity_tx_set_sdu_attrs(struct rlc_entity *e, uint32_t sn,
                                uint8_t delay_critical, uint8_t dsr_tier);

/* R19 XR remaining-time indications from upper layer (PDCP).
 * AM-only. */
int rlc_entity_tx_remaining_time_poll (struct rlc_entity *e, uint32_t sn);
int rlc_entity_tx_remaining_time_retx (struct rlc_entity *e, uint32_t sn);

/* R18.1 LTM cell switch notification — reset RETX_COUNT for pending
 * SDUs without discarding buffers (AM-only). */
void rlc_entity_tx_ltm_cell_switch(struct rlc_entity *e);

/* Tick. May deliver from UM/AM reassembly buffers on timer expiry
 * and/or trigger a STATUS. */
int rlc_entity_tick(struct rlc_entity *e, uint64_t now_ms,
                    struct rlc_delivered_sdu *out, uint32_t cap,
                    uint32_t *n_delivered,
                    int *status_triggered);

#endif /* GNB_RLC_ENTITY_H */
