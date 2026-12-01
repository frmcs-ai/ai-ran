/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_entity.h — TS 38.323 v19.1.0 R19 entity (§4.2 + §5.1 + §5.2 +
 * §7). Unified TX+RX state machine with virtual-time timers driven
 * by a caller-supplied `now_ms`.
 *
 * State variables (§7.1):
 *   TX_NEXT  — COUNT of next PDCP SDU to be transmitted
 *   RX_NEXT  — COUNT of next expected PDCP SDU; RX_NEXT = 1 + max COUNT so far
 *   RX_DELIV — COUNT of first missing SDU (lower edge of reordering window)
 *   RX_REORD — COUNT following the PDU that triggered t-Reordering
 *
 * Constants (§7.2):
 *   Window_Size = 2^11 (SN12) or 2^17 (SN18)
 *
 * Timers (§7.3):
 *   discardTimer — TX-side, per-SDU (§5.3)
 *   t-Reordering — RX-side (§5.2.2)
 */
#ifndef GNB_PDCP_ENTITY_H
#define GNB_PDCP_ENTITY_H

#include <stdint.h>
#include "pdcp/pdcp_codec.h"

/* Checked-in TS 38.323 v19.1.0 clause 4.3.1:
 * "The maximum supported size of a PDCP SDU is 9000 bytes."
 * This is the protocol ceiling. Deployments may configure a lower local
 * process envelope through cu_up_max_user_plane_sdu_bytes. */
#define PDCP_MAX_SUPPORTED_SDU_BYTES 9000u

/* Runtime storage policy: TS 38.323 does not select entity queue sizes. */
int pdcp_entity_set_storage_policy(uint32_t tx_slots, uint32_t rx_slots,
                                   uint32_t control_bitmap_bytes,
                                   uint32_t max_sdu_bytes,
                                   uint32_t codec_scratch_overhead_bytes);

/* Radio bearer type (§4.2.2). */
enum pdcp_rb_type {
    PDCP_RB_SRB        = 0, /* SRB0-3 (Uu) */
    PDCP_RB_DRB        = 1, /* Uu DRB (UM or AM) */
    PDCP_RB_MRB        = 2, /* MBS radio bearer */
    PDCP_RB_SL_SRB     = 3, /* sidelink SRB0-4 */
    PDCP_RB_SL_DRB     = 4, /* sidelink DRB (unicast / groupcast / broadcast) */
};

/* Underlying RLC mode (§4.3.2) — affects t-Reordering semantics and
 * status reporting eligibility. */
enum pdcp_rlc_mode { PDCP_RLC_TM = 0, PDCP_RLC_UM = 1, PDCP_RLC_AM = 2 };

/* §5.8 ciphering / §5.9 integrity algorithm IDs. Match TS 33.501. */
enum pdcp_cipher_alg {
    PDCP_NEA0 = 0, PDCP_NEA1 = 1, PDCP_NEA2 = 2, PDCP_NEA3 = 3
};
enum pdcp_integ_alg {
    PDCP_NIA0 = 0, PDCP_NIA1 = 1, PDCP_NIA2 = 2, PDCP_NIA3 = 3
};

struct pdcp_config {
    enum pdcp_rb_type    rb_type;
    enum pdcp_rlc_mode   rlc_mode;
    enum pdcp_sn_size    sn_size;

    /* Ciphering + integrity. The algorithm IDs, not key byte contents,
     * select null versus protected operation; an all-zero key is valid.
     *
     * Neither is consulted on an MRB: TS 38.323 5.8 ends "The ciphering
     * and deciphering are not applied to MRBs and sidelink SRB4" and
     * §5.9 ends "The integrity protection and verification are not
     * applied to MRBs and sidelink SRB4". That is fixed by the
     * specification, so rb_type — not these fields — decides it. */
    enum pdcp_cipher_alg cipher_alg;
    uint8_t              cipher_key[16];
    enum pdcp_integ_alg  integ_alg;
    uint8_t              integ_key[16];

    /* §5.8 exception: the leading octets of every PDCP SDU on this
     * bearer that belong to SDAP and are therefore NOT ciphered.
     *
     * TS 38.323 5.8: "The data unit that is ciphered is the MAC-I (see
     * clause 6.3.4) and the data part of the PDCP Data PDU (see clause
     * 6.3.3) except the SDAP header and the SDAP Control PDU if
     * included in the PDCP SDU."
     *
     * §5.9 is a DIFFERENT scope and takes no such exception: "The data
     * unit that is integrity protected is the PDU header and the data
     * part of the PDU before ciphering" — the SDAP header IS integrity
     * protected. The entity implements the two scopes separately.
     *
     * What the caller must pass: the octet length of the SDAP header
     * this bearer carries, or 0 when it carries none. Whether a header
     * is present at all is an operator/deployment choice — TS 38.331
     * SDAP-Config field descriptions, sdap-HeaderDL: "Indicates whether
     * or not a SDAP header is present for DL data on this DRB. The
     * field cannot be changed after a DRB is established." — hence
     * configuration rather than a constant here. The length itself is
     * one octet in every SDAP format: TS 37.324 6.2.1 requires "A SDAP
     * PDU is a bit string that is byte aligned (i.e. multiple of 8
     * bits) in length", and the header fields it can hold are one bit
     * each (D/C, R, RQI, RDI) plus a six-bit QFI/PQFI. So SRBs, MRBs
     * and header-less DRBs pass 0 and every other bearer passes 1 —
     * SDAP_HEADER_LEN in include/sdap.h.
     *
     * An SDAP Control PDU needs no separate flag: the End-Marker
     * carries only D/C, R and QFI, i.e. exactly the same single octet,
     * so excluding sdap_hdr_len octets excludes the whole Control PDU.
     * These octets are also held aside from ROHC/EHC/UDC compression,
     * which is what makes the exclusion well defined once the data part
     * is no longer the SDU byte-for-byte. */
    uint8_t sdap_hdr_len;

    /* BEARER and DIRECTION flavour the cipher/integrity input.
     *
     * TS 38.323 5.8: "BEARER (defined as the radio bearer identifier
     * in TS 33.501 [6]. It will use the value RB identity -1 as in TS
     * 38.331 [3])" — so this field is already RB-identity minus one,
     * 0..31, and the entity uses it as given.
     *
     * `direction_ul` is this build's flag for the flow this entity
     * TRANSMITS (1 = uplink, i.e. a UE-side entity; 0 = downlink, i.e.
     * the gNB/CU-UP entity); it is NOT the on-air DIRECTION bit. TS
     * 33.501 D.2.1.1: "The DIRECTION bit shall be 0 for uplink and 1
     * for downlink", so the entity inverts it when building the counter
     * block / MAC prefix, and uses the OPPOSITE flow on its receive leg
     * (the gNB entity receives uplink, DIRECTION 0). One entity per
     * radio bearer therefore serves both legs, as TS 38.323 §4.2.2
     * defines it ("each PDCP entity ... associated with ... one radio
     * bearer" carrying both directions). */
    uint8_t bearer;      /* 0..31, already RB identity − 1 */
    uint8_t direction_ul;/* transmit flow: 0 on the gNB (DL), 1 on the UE (UL) */

    /* Virtual-time timers (ms). 0 disables the timer (permitted for
     * t-Reordering per §5.1 NOTE; discardTimer 0 = "infinity"). */
    uint64_t discard_timer_ms;
    uint64_t t_reordering_ms;

    /* R19 / XR (§5.17) remaining-time thresholds; 0 = not configured. */
    uint32_t remaining_time_threshold_rlc_retx_ms;
    uint32_t remaining_time_threshold_rlc_poll_ms;

    /* §5.2.2 outOfOrderDelivery — skip reorder buffer, deliver as-is. */
    uint8_t  out_of_order_delivery;

    /* §5.12 EHC (Annex A) — enable + CID length (7 or 15 bits). */
    uint8_t  ehc_enabled;
    uint8_t  ehc_cid_len;      /* 7 or 15 */
    uint16_t ehc_cid;          /* fixed CID for this entity (test-friendly) */
    uint8_t  ehc_eth_hdr_len;  /* 14 (Ethernet II) or 18 (802.1Q) */

    /* §5.14 UDC (Annex B) — enable. Passthrough body (FU=0) for now. */
    uint8_t  udc_enabled;

    /* §5.3 pdu-SetDiscard — when configured, discardTimer expiry
     * discards all SDUs in the same PDU Set. */
    uint8_t  pdu_set_discard;

    /* §5.11 duplication count (0/1 = no dup, 2..4 = N-way duplication). */
    uint8_t  duplication_count;

    /* §5.1.2 re-establishment continuation flags per TS 38.331. When
     * set, the corresponding compression-protocol state survives the
     * re-establishment. When clear, §5.1.2 resets ROHC/EHC/UDC. */
    uint8_t drb_continue_rohc;
    uint8_t drb_continue_ehc_ul;
    uint8_t drb_continue_ehc_dl;
    uint8_t drb_continue_udc;

    /* §5.4.1 statusReportRequired — receiving entity triggers a PDCP
     * status report on §5.1.2 re-establishment / §5.5 data recovery /
     * §5.13 UL data switching. */
    uint8_t status_report_required;

    /* §5.16.1 sn-GapReport. TS 38.323 5.16.1: "For UM DRBs and AM DRBs
     * configured by upper layers to send a PDCP SN gap report in the
     * uplink (sn-GapReport in TS 38.331 [3]), the transmitting PDCP
     * entity shall trigger a PDCP SN gap report when: ..." — an
     * upper-layer configuration choice, so it comes from here rather
     * than being assumed on every DRB. */
    uint8_t sn_gap_report;

    /* §5.1.2: "for UM MRBs and AM MRBs, set RX_NEXT and RX_DELIV to
     * the initial value if initialRX-DELIV is configured." 0 = not
     * configured. */
    uint32_t initial_rx_deliv;
    uint8_t  initial_rx_deliv_configured;

    /* §5.2.1 discardTimerForLowImportance (§7.3 timer). Used for SDUs
     * belonging to a low-importance PDU Set per PSI. 0 = not
     * configured (fall back to discardTimer). */
    uint64_t discard_timer_low_importance_ms;

    /* §5.2.4 sidelink groupcast/broadcast — affects PDU-kind selection
     * on RX (no D/C field, no K_NRP-sess ID). */
    uint8_t  sl_groupcast;

    /* §5.11.2 state: activated by MAC CE via pdcp_duplication_set. */
};

struct pdcp_entity;

/* §5.1.1 establish. */
struct pdcp_entity *pdcp_entity_establish(const struct pdcp_config *cfg);

/* §5.1.2 re-establish. Resets TX state vars (for SRB/UM DRB), reapplies
 * security keys from cfg, and for UM preserves delivered PDUs. */
void pdcp_entity_reestablish(struct pdcp_entity *e);

/* §5.1.2 full variant: drains stored RX SDUs to `out` (UM DRBs/MRBs)
 * before resetting RX state, then performs the reestablish. */
struct pdcp_delivered_sdu;
void pdcp_entity_reestablish_drain(struct pdcp_entity *e,
                                   struct pdcp_delivered_sdu *out,
                                   uint32_t cap, uint32_t *n_delivered);

/* §5.1.3 release variant: delivers stored RX SDUs per spec
 * ("for UM/AM DRBs/MRBs, deliver the PDCP SDUs stored in the
 * receiving PDCP entity to upper layers in ascending order") THEN
 * releases. Caller must not use `e` after this returns. */
void pdcp_entity_release_drain(struct pdcp_entity *e,
                               struct pdcp_delivered_sdu *out,
                               uint32_t cap, uint32_t *n_delivered);

/* §5.1.3 release. Discards buffers, frees entity. */
void pdcp_entity_release(struct pdcp_entity *e);

/* §5.1.4 suspend. TS 38.323 5.1.4: "set TX_NEXT to the initial value;
 * discard all stored PDCP PDUs" — PDUs, not SDUs. The stored SDUs and
 * the COUNT already associated with them survive, because §5.1.2's
 * re-establishment path for "AM DRBs for Uu interface whose PDCP
 * entities were suspended" retransmits exactly those.
 *
 * On the receiving side §5.1.4 also says "if t-Reordering is running:
 * stop and reset t-Reordering; deliver all stored PDCP SDUs to the
 * upper layers in ascending order of associated COUNT values after
 * performing header decompression". This plain form has nowhere to put
 * them, so it drops the delivery; use pdcp_entity_suspend_drain when
 * the caller can take the SDUs. */
void pdcp_entity_suspend(struct pdcp_entity *e);

/* §5.1.4 drain variant — same as pdcp_entity_suspend but hands the
 * stored RX SDUs back in ascending COUNT order first. */
void pdcp_entity_suspend_drain(struct pdcp_entity *e,
                               struct pdcp_delivered_sdu *out,
                               uint32_t cap, uint32_t *n_delivered);

/* §5.1.5 reconfigure — DAPS on/off, optionally new keys/algs. Timers
 * keep running per NOTE 1. */
/* Returns 0 on success or -EINVAL when the new configuration cannot be
 * enforced by this build. The existing configuration remains active on
 * rejection. */
int pdcp_entity_reconfigure(struct pdcp_entity *e,
                            const struct pdcp_config *new_cfg);

/* ─── TX side (§5.2.1 + §5.3 + §5.5 + §5.6) ─────────────────────── */

/* Submit one upper-layer SDU. §5.2.1: associate COUNT=TX_NEXT, compress
 * (ROHC/EHC/UDC), integrity-protect, cipher, form Data PDU. Returns 0
 * on success; the resulting Data PDU is written to out/out_len. */
int pdcp_tx_submit_sdu(struct pdcp_entity *e, uint64_t now_ms,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §5.3 PDCP status report received. Mark ACK'd SDUs as delivered. */
int pdcp_tx_rx_status(struct pdcp_entity *e, const uint8_t *status_pdu,
                      uint32_t len);

/* §5.5 data recovery — caller drains (sn, pdu_bytes) pairs for retx. */
struct pdcp_retx {
    uint32_t count;
    uint32_t pdu_len;
    uint8_t  pdu[PDCP_MAX_SUPPORTED_SDU_BYTES];
};
int pdcp_tx_data_recovery(struct pdcp_entity *e,
                          struct pdcp_retx *out, uint32_t cap,
                          uint32_t *n);

/* §5.6 / §5.15 data volume for MAC BSR. */
uint32_t pdcp_tx_data_volume(const struct pdcp_entity *e);
uint32_t pdcp_tx_data_volume_delay_critical(const struct pdcp_entity *e);
uint32_t pdcp_tx_data_volume_dsr(const struct pdcp_entity *e,
                                 uint8_t threshold_tier);

/* ─── RX side (§5.2.2 + §5.4 + §5.16 + §5.10) ───────────────────── */

struct pdcp_delivered_sdu {
    uint32_t count;          /* COUNT of the SDU                       */
    uint32_t len;
    uint8_t  sdu[PDCP_MAX_SUPPORTED_SDU_BYTES];
};

/* §5.2.3 sidelink TX: caller supplies the SDU + its PDCP SDU Type
 * (§6.3.12 IP/Non-IP/Ethernet/Unstructured/ARP). The entity selects
 * the appropriate sidelink PDU kind based on rb_type and applies ROHC
 * only when SDU Type = IP per §5.2.3 bullet. */
int pdcp_sl_tx_submit_sdu(struct pdcp_entity *e, uint64_t now_ms,
                          uint8_t sdu_type, uint16_t knrp_sess_id,
                          const uint8_t *sdu, uint32_t sdu_len,
                          uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §5.2.2.1 feed one Data PDU. Computes RCVD_COUNT, deciphers, verifies
 * MAC-I, places in reorder buffer, delivers in order. out_delivered is
 * written with zero or more SDUs in ascending COUNT order. Sets
 * *integrity_failure = 1 on MAC-I verification failure (§5.9). */
int pdcp_rx_push(struct pdcp_entity *e, uint64_t now_ms,
                 const uint8_t *pdu, uint32_t len,
                 struct pdcp_delivered_sdu *out_delivered,
                 uint32_t cap, uint32_t *n_delivered,
                 int *integrity_failure);

/* §5.2.2.2 drive t-Reordering expiry. May deliver additional SDUs. */
int pdcp_rx_tick(struct pdcp_entity *e, uint64_t now_ms,
                 struct pdcp_delivered_sdu *out_delivered,
                 uint32_t cap, uint32_t *n_delivered);

/* §5.4.1 build PDCP status report. Returns the length of the written
 * Control PDU in *out_len. */
int pdcp_rx_build_status(const struct pdcp_entity *e,
                         uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §5.16.1 build the PDCP SN gap report. The clause heading is "5.16.1
 * Transmit operation" and its body reads "the transmitting PDCP entity
 * shall trigger a PDCP SN gap report", so this is the TX side.
 * Returns -ENODATA when no SDU has been discarded and there is
 * therefore no FDC to report. */
int pdcp_tx_build_sn_gap(const struct pdcp_entity *e,
                         uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §5.16.2 Receive operation — act on a peer's SN gap report. The
 * clause is a receiving-entity procedure: it marks the indicated
 * COUNTs discarded, may advance RX_NEXT and RX_DELIV, and may release
 * stored SDUs upwards ("deliver to upper layers in ascending order of
 * the associated COUNT value after performing header decompression"),
 * which is why it takes the delivery buffer and the clock. `out` may
 * be NULL when the caller cannot take SDUs. */
int pdcp_rx_sn_gap_report(struct pdcp_entity *e, uint64_t now_ms,
                          const uint8_t *pdu, uint32_t len,
                          struct pdcp_delivered_sdu *out, uint32_t cap,
                          uint32_t *n_delivered);

/* §5.3 SDU discard indication from upper layer. */
int pdcp_tx_discard_sdu(struct pdcp_entity *e, uint32_t count);

/* §5.17 R19 XR trigger check — called on tick. Returns the number of
 * remaining-time indications that were raised; the indications are
 * delivered via caller-supplied out arrays. When invoked, the entity
 * queries its discardTimer deadlines against the configured
 * remainingTimeThresholdRLC-Poll / ReTx and emits (count) tuples. */
int pdcp_tx_check_remaining_time(struct pdcp_entity *e, uint64_t now_ms,
                                 uint32_t *poll_out, uint32_t poll_cap,
                                 uint32_t *n_poll,
                                 uint32_t *retx_out, uint32_t retx_cap,
                                 uint32_t *n_retx);

/* §5.11 duplication activation/deactivation from MAC CE. */
void pdcp_duplication_set(struct pdcp_entity *e, uint8_t activate);
int  pdcp_duplication_active(const struct pdcp_entity *e);

/* §5.2.1 tag the next-submitted SDU as low-importance so the entity
 * picks discardTimerForLowImportance when starting its discard timer. */
void pdcp_tx_set_next_low_importance(struct pdcp_entity *e);

/* Tag the next submitted SDU with its PDU Set identity (SDAP/upper
 * layer). PDU-Set discard then removes exactly the matching set. */
void pdcp_tx_set_next_pdu_set(struct pdcp_entity *e, uint32_t pdu_set_id);

/* §5.16 consume the SN gap auto-trigger flag. Returns 1 once per
 * discard burst. */
int pdcp_sn_gap_triggered(struct pdcp_entity *e);

/* §5.4.1: consume the "status report should be triggered" flag. Set
 * by §5.1.2 re-establishment, §5.5 data recovery and §5.13 UL data
 * switching when statusReportRequired is configured. Returns 1 once
 * per trigger event and then self-clears. */
int pdcp_rx_status_triggered(struct pdcp_entity *e);

/* §5.13 Uplink data switching — upper-layer request (e.g., RRC).
 * Caller sets on handover decision; L2 worker consults `active` to
 * decide which MAC entity gets each PDCP Data PDU. */
void pdcp_ul_data_switching_request(struct pdcp_entity *e, int requested);
int  pdcp_ul_data_switching_active (const struct pdcp_entity *e);

/* §5.12 EHC: marks TX-side compression context established on peer
 * feedback — subsequent submits emit CH (compressed header) packets. */
void pdcp_ehc_feedback_received(struct pdcp_entity *e);

/* §5.2.2.1 control-PDU dispatch. Route an incoming Data-or-Control PDU:
 *   ret > 0 — Control PDU consumed (status / ROHC fb / EHC fb / UDC fb
 *             / SN gap)
 *   ret = 0 — caller should pass to pdcp_rx_push as a Data PDU
 *   ret < 0 — malformed.
 * out/cap/n_delivered carry the SDUs an SN gap report (§5.16.2) can
 * release upwards; pass NULL/0 when the caller cannot take any. */
int pdcp_rx_dispatch_control(struct pdcp_entity *e, uint64_t now_ms,
                             const uint8_t *pdu, uint32_t len,
                             struct pdcp_delivered_sdu *out, uint32_t cap,
                             uint32_t *n_delivered);

/* Diagnostics. */
uint32_t pdcp_tx_next   (const struct pdcp_entity *e);
uint32_t pdcp_rx_next   (const struct pdcp_entity *e);
uint32_t pdcp_rx_deliv  (const struct pdcp_entity *e);
uint32_t pdcp_rx_reord  (const struct pdcp_entity *e);
int      pdcp_t_reordering_running(const struct pdcp_entity *e);

#endif /* GNB_PDCP_ENTITY_H */
