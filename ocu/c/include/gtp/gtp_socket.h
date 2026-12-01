/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gtp_socket.h — UDP socket layer for GTP-U.
 *
 * Spec: TS 29.281 §4.4.2 — well-known UDP port 2152 for GTPv1-U.
 *
 * TS 29.281 4.4.2.1: "The UDP Destination Port number for GTP-U
 * request messages is 2152. It is the registered port number
 * for GTP-U."
 *
 * Responsibilities:
 *   - Bind a UDP/IPv4 socket on a caller-supplied local addr/port.
 *   - Run a recv loop on a dedicated thread, decoding each datagram
 *     with gtp_decode and dispatching by message type.
 *   - Send G-PDU + signalling messages via gtp_socket_send_*.
 *   - Keep alive (periodic ECHO REQUEST) when configured.
 *
 * The socket can be used either by the DU (for F1-U toward CU-UP) or
 * by the CU-UP (for F1-U toward DU and N3 toward UPF). Each end
 * instantiates one gtp_socket per logical interface.
 */
#ifndef GNB_GTP_SOCKET_H
#define GNB_GTP_SOCKET_H

#include "gtp.h"

#include <netinet/in.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

struct gtp_socket;

/* Callback fired by the recv loop for every decoded G-PDU.
 *
 *   teid       — destination TEID from the header
 *   peer       — sockaddr of the originator (for reply / errind)
 *   t_pdu      — pointer to the inner T-PDU bytes (do not retain)
 *   t_pdu_len  — length of the T-PDU
 *   ext_qfi    — PDU Session Container QFI if present, 0xFF otherwise
 *   ext_rqi    — Reflective QoS Indicator (0/1), valid if ext_qfi != 0xFF
 *   user_ctx   — opaque caller context registered at gtp_socket_create
 */
typedef void (*gtp_gpdu_handler_t)(uint32_t teid,
                                   const struct sockaddr_in *peer,
                                   const uint8_t *t_pdu, uint32_t t_pdu_len,
                                   uint8_t ext_qfi, uint8_t ext_rqi,
                                   void *user_ctx);

/* Callback for received NR-U PDU Type 0 / 1 frames, classified from
 * the leading nibble of the frame. nru_payload points at the frame,
 * i.e. at the octet carrying the PDU Type.
 *
 * TS 38.425 5.5.3.1: "The PDU Type indicates the structure of the NR
 * user plane frame. The field takes the value of the PDU Type it
 * identifies; e.g. "0" for PDU Type 0. The PDU type is in bit 4 to bit
 * 7 in the first octet of the frame." */
typedef void (*gtp_nru_handler_t)(uint32_t teid,
                                  const struct sockaddr_in *peer,
                                  uint8_t pdu_type,
                                  const uint8_t *nru_payload,
                                  uint32_t nru_len,
                                  void *user_ctx);

/* Bind a UDP/IPv4 socket and start the recv loop on a new thread.
 *
 *   bind_addr  — dotted-quad IPv4 (empty / NULL → 0.0.0.0).
 *   bind_port  — typically GTP_U_UDP_PORT (2152); 0 → OS-chosen ephemeral.
 *   gpdu_cb    — required; invoked for every G-PDU.
 *   nru_cb     — optional; invoked when the extension chain carries
 *                NR-U PDU Type 0 / 1.
 *   user_ctx   — opaque pointer threaded to both callbacks.
 *
 * Returns a handle on success, NULL on failure. errno is set.
 */
struct gtp_socket *gtp_socket_create(const char *bind_addr, uint16_t bind_port,
                                     gtp_gpdu_handler_t gpdu_cb,
                                     gtp_nru_handler_t  nru_cb,
                                     void *user_ctx,
                                     uint32_t datagram_bytes,
                                     uint32_t keepalive_peer_capacity);

/* Stop the recv loop, join the thread, close the fd, free state. */
void gtp_socket_destroy(struct gtp_socket *s);

/* Return the bound local port (resolved from getsockname; useful when
 * the caller passed bind_port=0). */
uint16_t gtp_socket_local_port(const struct gtp_socket *s);

/* Send a G-PDU to `peer` (address and port as supplied) carrying the
 * supplied T-PDU on the given TEID. The S/PN/E flags default to zero;
 * TS 29.281 5.1 leaves that open for a G-PDU: "Since the use of
 * Sequence Numbers is optional for G-PDUs, the PGW, SGW, ePDG, eNodeB
 * and TWAN should set the flag to '0'." */
int gtp_socket_send_gpdu(struct gtp_socket *s, const struct sockaddr_in *peer,
                         uint32_t teid,
                         const uint8_t *t_pdu, uint32_t t_pdu_len);

/* Send a G-PDU with a PDU Session Container extension header carrying
 * the supplied QFI + reflective-QoS indicator. is_dl=1 → DL PDU
 * Session Information (PDU type 0); is_dl=0 → UL (PDU type 1). */
int gtp_socket_send_gpdu_pdusess(struct gtp_socket *s,
                                 const struct sockaddr_in *peer,
                                 uint32_t teid, int is_dl,
                                 uint8_t qfi, uint8_t rqi,
                                 const uint8_t *t_pdu, uint32_t t_pdu_len);

/* Send a G-PDU carrying an NR-U PDU Type 0 (DL USER DATA) or PDU
 * Type 1 (DL DATA DELIVERY STATUS) frame in an NR RAN Container
 * extension header. The frame is NOT the T-PDU: TS 38.425 4.1 says
 * "NR user plane protocol data is conveyed by GTP-U protocol means,
 * more specifically, by means of the "NR RAN Container" GTP-U
 * extension header as defined in TS 29.281 [2]", and this call sends
 * no T-PDU at all -- TS 29.281 5.2.2.6: "A G-PDU message with this
 * extension header may be sent without a T-PDU."
 *
 * TS 38.425 5.5.3.1: "Value range: {0=DL USER DATA, 1=DL DATA
 * DELIVERY STATUS, 2= ASSISTANCE INFORMATION DATA, 3-15=reserved for
 * future PDU type extensions}". pdu_type ∈ {0,1} and must agree with
 * the type nibble already in nru_buf[0], which is the frame the codec
 * of gtp/nru.h produced; a disagreement is refused rather than
 * guessed at. */
int gtp_socket_send_nru(struct gtp_socket *s, const struct sockaddr_in *peer,
                        uint32_t teid, uint8_t pdu_type,
                        const uint8_t *nru_buf, uint32_t nru_len);

/* Send a GTPv1-U ECHO REQUEST to the named peer. */
int gtp_socket_send_echo_request(struct gtp_socket *s,
                                 const struct sockaddr_in *peer,
                                 uint16_t seq);

/* Send a GTPv1-U ECHO RESPONSE to the named peer. */
int gtp_socket_send_echo_response(struct gtp_socket *s,
                                  const struct sockaddr_in *peer,
                                  uint16_t seq, uint8_t restart_counter);

/* Send a GTPv1-U END MARKER on the named TEID. Used at handover so
 * the receiver knows no more PDUs will arrive on this tunnel. */
int gtp_socket_send_end_marker(struct gtp_socket *s,
                               const struct sockaddr_in *peer,
                               uint32_t teid);

/* Send a GTPv1-U ERROR INDICATION reporting an unknown TEID on the
 * named peer. teid_data is the TEID-data-I (32 bits) and
 * gtp_peer_addr is the GTP-U Peer Address IE value (IPv4 in network
 * byte order). */
int gtp_socket_send_error_indication(struct gtp_socket *s,
                                     const struct sockaddr_in *peer,
                                     uint32_t teid_data,
                                     uint32_t gtp_peer_addr);

/* Counters surface for OAM. */
struct gtp_socket_stats {
    uint64_t rx_packets;
    uint64_t rx_bytes;
    uint64_t rx_gpdu;
    uint64_t rx_echo_req;
    uint64_t rx_echo_resp;
    uint64_t rx_error_ind;
    uint64_t rx_end_marker;
    uint64_t rx_decode_err;
    uint64_t rx_unknown_teid;
    uint64_t tx_packets;
    uint64_t tx_bytes;
};

void gtp_socket_stats_get(const struct gtp_socket *s,
                          struct gtp_socket_stats *out);

/* ───── Keepalive (periodic ECHO + dead-peer detection) ─────────── */

typedef void (*gtp_peer_state_cb)(const struct sockaddr_in *peer,
                                  int up /* 1 up, 0 down */,
                                  void *user_ctx);

/* TS 29.281 7.2.1 in the checked-in local specification: an Echo
 * Request shall not be sent more often than every 60 s on each path. */
#define GTP_ECHO_MIN_INTERVAL_MS 60000u

/* Start the keepalive thread.
 *
 * poll_interval_ms is NOT the Echo Request period. It is POLICY: how
 * often this thread wakes to look at its own liveness state, which
 * TS 29.281 does not constrain because nothing of it reaches a peer.
 * echo_period_ms is explicit deployment policy above the normative
 * floor -- TS 29.281 7.2.1: "When and how often an Echo Request
 * message may be sent is implementation specific but an Echo Request
 * shall not be sent more often than every 60 s on each path." Values
 * below that floor are rejected rather than silently raised, and
 * miss_threshold counts Echo Requests actually sent that drew no
 * response, not thread ticks. Zero is invalid for every value. */
int  gtp_socket_keepalive_start(struct gtp_socket *s,
                                uint32_t poll_interval_ms,
                                uint32_t echo_period_ms,
                                uint32_t miss_threshold,
                                gtp_peer_state_cb cb, void *user_ctx);
void gtp_socket_keepalive_stop(struct gtp_socket *s);
int  gtp_socket_keepalive_add_peer(struct gtp_socket *s,
                                   const struct sockaddr_in *peer);
int  gtp_socket_keepalive_remove_peer(struct gtp_socket *s,
                                      const struct sockaddr_in *peer);
int  gtp_socket_keepalive_peers(const struct gtp_socket *s,
                                struct sockaddr_in *out_addrs,
                                int *out_states,
                                uint32_t cap, uint32_t *out_count);

#ifdef __cplusplus
}
#endif

#endif /* GNB_GTP_SOCKET_H */
