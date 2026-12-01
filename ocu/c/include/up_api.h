/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * up_api.h — public API of the libgnbup C library.
 *
 * This is the ONLY header cgo (in internal/bridge) is allowed to
 * #include. Everything the Go control plane needs to drive the C
 * user plane lives here. Keep it narrow.
 *
 * Design rules:
 *   - All calls validate inputs then enqueue commands on the CP->UP
 *     ring. They do NOT mutate live L2 state.
 *   - All buffers passed from Go are copied by C if C retains them
 *     past the call return.
 *   - No Go pointers stored in any C struct — not even via
 *     cgo.Handle.
 */
#ifndef GNB_UP_API_H
#define GNB_UP_API_H

#include <stdint.h>
#include <stddef.h>

#ifdef __cplusplus
extern "C" {
#endif

/* Config struct. Layout is C-owned; fields added here are mirrored
 * in up.Config (internal/up/up.go). Every ring depth is explicit local
 * deployment policy; zero, NULL, and non-powers-of-two are rejected. */
typedef struct gnb_up_config {
    uint32_t cmd_ring_slots;   /* CP->UP command ring depth (power of 2) */
    uint32_t event_ring_slots; /* UP->CP event ring depth (power of 2) */
    uint32_t dl_in_ring_slots; /* transformed DL work queue */
    uint32_t ul_out_ring_slots; /* transformed UL work queue */
    uint32_t f1u_rx_ring_slots; /* F1-U ingress queue */
    uint32_t n3_rx_ring_slots; /* N3 ingress queue */

    /* Local physical process policy. max_active_ues sizes the bounded
     * active-entry table; protocol UE IDs remain arbitrary non-zero values.
     * ring_slot_bytes includes the uint32_t ring length prefix.
     *
     * Checked-in TS 38.323 6.3.3: "Length: Variable" for Data; clause 4.3.1:
     * "The maximum supported size of a PDCP SDU is 9000 bytes."
     * max_user_plane_sdu_bytes is deployment policy beneath that protocol cap.
     * Go validates that the configured SDU plus its command/event header fits
     * the one configured ring envelope. */
    uint32_t max_active_ues;
    uint32_t ring_slot_bytes;
    uint32_t max_user_plane_sdu_bytes;
    uint32_t teid_table_entries;       /* local concurrent-tunnel capacity */
    uint32_t teid_allocation_attempts; /* local collision retry budget */
    uint32_t pdcp_tx_slots;
    uint32_t pdcp_rx_slots;
    uint32_t pdcp_control_bitmap_bytes;
    uint32_t pdcp_codec_scratch_overhead_bytes;
    uint32_t l2_delivery_batch;
    uint32_t l2_idle_nanoseconds;
    uint32_t gtpu_datagram_bytes;
    uint32_t sdap_max_drbs_per_session;
    uint32_t pdcp_max_entities_per_ue;
    uint32_t sdap_max_sessions_per_ue;

    /* GTP-U path supervision is explicit local deployment policy. When
     * enabled, all three values are mandatory; when disabled, all three
     * must be zero. The on-wire Echo period is additionally constrained
     * by the checked-in TS 29.281 clause 7.2.1. */
    uint8_t  gtpu_keepalive_enabled;
    uint32_t gtpu_keepalive_poll_ms;
    uint32_t gtpu_keepalive_echo_period_ms;
    uint32_t gtpu_keepalive_miss_threshold;
    uint32_t gtpu_keepalive_max_peers;
} gnb_up_config_t;

/* Lifecycle */
int  gnb_up_init(const gnb_up_config_t *cfg);
int  gnb_up_launch_workers(void);
void gnb_up_shutdown(void);

/* Event-drain integration. Returns the eventfd the Go drain
 * goroutine should block on, or -1 if not yet initialised. */
int  gnb_up_event_fd(void);

/* Drain one event off the UP->CP ring into caller buffer.
 * Returns 0 on success and sets *out_len; -1 if ring is empty. */
int  gnb_up_event_drain(void *buf, uint32_t bufsz, uint32_t *out_len);

/* Round-trip smoke test: enqueue CMD_PING. The CP-IPC worker will
 * post an EV_PONG with the same nonce onto the event ring. */
int  gnb_up_ping(uint32_t nonce);

/* Milestone 3 loopback. `body` is a complete nfapi_p7_hdr + payload
 * (see c/src/nfapi/nfapi_msg.h). The nFAPI I/O thread echoes it back
 * as LOOPBACK_RSP, which surfaces on the event ring as EV_NFAPI_RX. */
int  gnb_up_nfapi_loopback_tx(const void *body, size_t body_len);

/* Milestone 4: inject a DL SDU into the L2 pipeline (PDCP -> RLC
 * UM -> MAC -> nFAPI). Loopback mode echoes the TB back as an
 * EV_NFAPI_RX LOOPBACK_RSP event. */
int  gnb_up_dl_sdu(uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                   const void *sdu, size_t sdu_len);

/* Milestone 7: simulate PHY delivering an UL TB to L2. The TB is a
 * MAC PDU (same layout as what the DL path produces). ue_id +
 * drb_id are attached so PDCP can credit the right entity. SDU
 * surfaces as an EV_UL_SDU event on the drain goroutine. */
int  gnb_up_inject_ul_tb(uint32_t ue_id, uint8_t drb_id,
                         const void *tb, size_t tb_len);

/* Milestone 9 HARQ feedback. The L2 worker stashes every emitted TB
 * in the HARQ table. nack=0 frees the slot; nack=1 retransmits the
 * stashed TB. */
int  gnb_up_harq_feedback(uint32_t ue_id, uint8_t harq_pid, int nack);

/* UE context */
int  gnb_up_ue_context_setup  (uint32_t ue_id, const void *cfg, size_t cfg_len);
int  gnb_up_ue_context_modify (uint32_t ue_id, const void *delta, size_t delta_len);
int  gnb_up_ue_context_release(uint32_t ue_id);

/* DL RRC PDU — copied by C before return. */
int  gnb_up_dl_rrc_message(uint32_t ue_id, uint8_t srb_id,
                           const void *pdu, size_t len);

/* Security keys (KRRCenc, KRRCint, KUPenc, KUPint — 16 B each). */
int  gnb_up_security_key_update(uint32_t ue_id, const uint8_t keys[4][16]);

/* Cell config push (mirrors RRC system information / nFAPI P5 CONFIG). */
int  gnb_up_cell_config(uint32_t cell_id, const void *cfg, size_t cfg_len);

/* RRC-driven RLC entity lifecycle (TS 38.322 §5.1). Mode: 0=TM, 1=UM,
 *
 * TS 38.322 5.1.1: "When upper layers request an RLC entity
 * establishment, the UE shall: - establish a RLC entity; - set
 * the state variables of the RLC entity to initial values".
 * 2=AM. sn_size in bits (UM:6/12, AM:12/18). Timer + RRC-param fields
 * carry the RRC RLC-Config (TS 38.331). */
int  gnb_up_rlc_establish(uint32_t ue_id, uint8_t lcid, uint8_t mode,
                          uint8_t sn_size,
                          uint32_t t_reassembly_ms,
                          uint32_t t_poll_retransmit_ms,
                          uint32_t t_status_prohibit_ms,
                          uint32_t poll_pdu, uint32_t poll_byte,
                          uint32_t max_retx_threshold);
int  gnb_up_rlc_reestablish(uint32_t ue_id, uint8_t lcid);
int  gnb_up_rlc_release    (uint32_t ue_id, uint8_t lcid);

/* PDCP entity lifecycle (TS 38.323 §5.1). rb_type: 0=SRB 1=DRB 2=MRB
 *
 * TS 38.323 5.1.1: "When upper layers request a PDCP entity
 * establishment for a radio bearer for Uu or PC5 interface"
 * the entity starts with its state variables at initial values.
 * 3=SL_SRB 4=SL_DRB. sn_size: 12/18. This build rejects every
 * cipher_alg except 0 (NEA0) / 2 (NEA2), and every integ_alg except
 * 0 (NIA0) / 2 (NIA2), before enqueue. Keys = 16 bytes. */
int  gnb_up_pdcp_establish(uint32_t ue_id, uint8_t rb_id, uint8_t rb_type,
                           uint8_t rlc_mode, uint8_t sn_size,
                           uint8_t cipher_alg, const uint8_t cipher_key[16],
                           uint8_t integ_alg, const uint8_t integ_key[16],
                           uint8_t bearer, uint8_t direction_ul,
                           uint32_t discard_timer_ms,
                           uint32_t t_reordering_ms);
int  gnb_up_pdcp_reestablish(uint32_t ue_id, uint8_t rb_id);
int  gnb_up_pdcp_suspend    (uint32_t ue_id, uint8_t rb_id);
int  gnb_up_pdcp_release    (uint32_t ue_id, uint8_t rb_id);

/* Snapshot the live TS 38.323 §7.1 COUNT state (TX_NEXT / RX_NEXT)
 *
 * TS 38.323 7.1: "This clause describes the state variables
 * used in PDCP entities in order to specify the PDCP protocol.
 * The state variables defined in this clause are normative."
 * of one PDCP entity — the data-path source for the E1/Xn counter
 * check procedures (TS 37.483 §8.3.9, TS 38.423 §8.3.8).
 *
 * TS 37.483 8.3.9: "This procedure is initiated by the
 * gNB-CU-UP to request the gNB-CU-CP to execute a counter
 * check procedure to verify the value of the PDCP COUNTs
 * associated with DRBs established in the gNB-CU-UP."
 * TS 38.423 8.3.8 is the XnAP counterpart, initiated by the
 * S-NG-RAN node.
 * Synchronous read (not ring-queued); returns 0 or -ENOENT. */
int  gnb_up_pdcp_get_counts(uint32_t ue_id, uint8_t rb_id,
                            uint32_t *tx_next, uint32_t *rx_next);

/* SDAP entity lifecycle (TS 37.324 §5.1). drb_cfgs carries N × 4-byte
 *
 * TS 37.324 5.1.1: "When RRC (TS 38.331 [3]) requests an SDAP
 * entity establishment, the UE shall: - establish an SDAP
 * entity; - follow the procedures in clause 5.2.1 and 5.2.2."
 * records: {drb_id, dl_sdap_hdr, ul_sdap_hdr, default_drb}. */
int  gnb_up_sdap_establish(uint32_t ue_id, uint32_t pdu_session_id,
                           uint8_t n_drbs, const uint8_t *drb_cfgs,
                           uint8_t sidelink, uint8_t sidelink_groupcast);
int  gnb_up_sdap_release  (uint32_t ue_id, uint32_t pdu_session_id);
int  gnb_up_sdap_map_qfi  (uint32_t ue_id, uint32_t pdu_session_id,
                           uint8_t qfi, uint8_t drb_id);
int  gnb_up_sdap_unmap_qfi(uint32_t ue_id, uint32_t pdu_session_id,
                           uint8_t qfi);

/* MAC entity lifecycle (TS 38.321 §5.11 / §5.12).
 *
 * TS 38.321 5.11: "When a reconfiguration of the MAC entity is
 * requested by upper layers, the MAC entity shall: ... apply
 * immediately the configurations received from upper layers".
 */
int  gnb_up_mac_establish(uint32_t ue_id, uint16_t c_rnti);
int  gnb_up_mac_reset    (uint32_t ue_id);
int  gnb_up_mac_release  (uint32_t ue_id);

/* ───── GTP-U socket lifecycle + TEID management ─────────────────
 *
 * Bring up the F1-U socket (typically 0.0.0.0:2152) and N3 socket
 * (toward UPF). Each returns 0 on success. After F1-U is open the
 * CU-UP can allocate / bind TEIDs and the L2 worker will send DL
 * G-PDUs through it. */
int  gnb_up_f1u_open(const char *bind_addr, uint16_t bind_port);
int  gnb_up_n3_open (const char *bind_addr, uint16_t bind_port);
void gnb_up_f1u_close(void);
void gnb_up_n3_close (void);

/* Allocate a fresh local F1-U TEID bound to (ue, drb). Returns the
 * 32-bit TEID on success, 0 on failure. */
uint32_t gnb_up_teid_alloc(uint32_t ue_id, uint8_t drb_id);

/* Bind the remote-end TEID + addr discovered from the DU's F1AP
 * UEContextSetup response (the DU's UL TEID is the CU-UP DL TEID). */
int  gnb_up_teid_bind_remote(uint32_t local_teid, uint32_t remote_teid,
                             const char *peer_addr, uint16_t peer_port);

/* Optional: stamp every DL G-PDU on this TEID with the given QFI in
 * a PDU Session Container extension header. Pass 0xFF to disable. */
int  gnb_up_teid_set_qfi(uint32_t local_teid, uint8_t qfi);

/* Release one TEID binding. */
int  gnb_up_teid_release(uint32_t local_teid);

/* ───── Stats export (cgo-friendly) ───────────────────────────────
 *
 * Each accessor fills a fixed-size uint64_t array the Go bridge
 * publishes to PM/Prometheus. Stable indexes — add new fields at end. */

/* GTP socket counters: rx_packets, rx_bytes, rx_gpdu, rx_echo_req,
 * rx_echo_resp, rx_error_ind, rx_end_marker, rx_decode_err,
 * rx_unknown_teid, tx_packets, tx_bytes. which: 0=F1U, 1=N3. */
#define GNB_UP_GTP_STATS_FIELDS 11u
int  gnb_up_stats_gtp(int which, uint64_t out[GNB_UP_GTP_STATS_FIELDS]);

/* PDCP RoHC counters: packets_in, packets_out, bytes_in, bytes_out,
 * crc_failures, context_misses, profile_uncompressed, profile_udp_ip. */
#define GNB_UP_ROHC_STATS_FIELDS 8u
int  gnb_up_stats_rohc_compressor  (uint64_t out[GNB_UP_ROHC_STATS_FIELDS]);
int  gnb_up_stats_rohc_decompressor(uint64_t out[GNB_UP_ROHC_STATS_FIELDS]);

/* SDAP reflective-mapping snapshot for one (ue, pdu_session). */
int  gnb_up_stats_sdap_reflective(uint32_t ue_id, uint32_t pdu_session_id,
                                  uint8_t *out_qfi, uint8_t *out_drb,
                                  uint32_t cap, uint32_t *out_count);

/* L2 data-path counters: dl_pdus (DL PDCP Data PDUs sent on F1-U),
 * ul_sdus (UL SDUs recovered + delivered), ul_integrity_fail (UL PDUs
 * dropped on PDCP MAC-I failure, TS 38.323 §5.9).
 *
 * TS 38.323 5.9: "The integrity protection function includes
 * both integrity protection and integrity verification and is
 * performed in PDCP, if configured."
  */
#define GNB_UP_DP_STATS_FIELDS 3u
int  gnb_up_stats_dp(uint64_t out[GNB_UP_DP_STATS_FIELDS]);

#ifdef __cplusplus
}
#endif

#endif /* GNB_UP_API_H */
