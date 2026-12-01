/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gtp_socket.c — UDP socket layer for GTP-U + signalling (TS 29.281).
 * GTP-U runs over UDP port 2152; message types per §6.1, path
 * management (Echo/Recovery) per §7.2, tunnel management (Error
 * Indication, End Marker) per §7.3, and the information elements they
 * carry per §8.
 *
 * TS 29.281 4.4.2.1: "The UDP Destination Port number for GTP-U
 * request messages is 2152. It is the registered port number
 * for GTP-U."
 *
 * One thread per gtp_socket runs a blocking recvfrom loop. On each
 * datagram:
 *   - gtp_decode the header
 *   - if message_type == G_PDU:
 *       walk extension chain; classify PDU Session / NR-U
 *       fire either the G-PDU or NR-U handler
 *   - else dispatch ECHO_REQUEST / ECHO_RESPONSE / END_MARKER /
 *     ERROR_INDICATION internally; counters update for OAM.
 *
 * Recoverable errors (decode failure, unknown TEID) bump counters
 * and continue. Hard errors (EBADF etc.) terminate the loop.
 */
#include "gtp/gtp_socket.h"
#include "common/gnb_capacity.h"
#include "gtp.h"
#include "gtp/pdu_session.h"
#include "gtp/nru.h"

#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/types.h>
#include <time.h>
#include <unistd.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_GTP
#include "common/gnb_log.h"

/* POLICY: datagram staging buffers and the number of paths this build
 * keeps alive. Nothing in TS 29.281 fixes any of the three. */


struct gtp_ka_peer {
    struct sockaddr_in addr;
    uint8_t            in_use;
    uint8_t            up;
    uint8_t            echoed;   /* an Echo Request has gone out on this path */
    uint32_t           consecutive_misses;
    uint64_t           last_echo_resp_count; /* snapshot of stats.rx_echo_resp */
    uint64_t           last_echo_tx_ms;      /* monotonic ms of that Echo      */
};

struct gtp_socket {
    int                 fd;
    pthread_t           thread;
    _Atomic int         stop;
    _Atomic int         started;

    gtp_gpdu_handler_t  gpdu_cb;
    gtp_nru_handler_t   nru_cb;
    void               *user_ctx;

    pthread_mutex_t     stats_mu;
    struct gtp_socket_stats stats;

    /* The Recovery IE's restart counter. TS 29.281 8.2: "The value of
     * the restart counter shall be set to 0 by the sending entity and
     * ignored by the receiving entity. This information element is
     * used in GTP user plane due to backwards compatibility reasons."
     * So this is 0, always, and is kept only to name the field the
     * Echo Response carries. */
    uint8_t             restart_counter;

    /* Keepalive state. */
    pthread_t           ka_thread;
    _Atomic int         ka_stop;
    _Atomic int         ka_started;
    uint32_t            ka_poll_ms;     /* thread tick, local only        */
    uint32_t            ka_echo_period_ms; /* per-path Echo period, >= 60 s */
    uint32_t            ka_miss_threshold;
    gtp_peer_state_cb   ka_state_cb;
    void               *ka_state_user;
    pthread_mutex_t     ka_mu;
    struct gtp_ka_peer  ka_peers[GNB_GTP_KEEPALIVE_PEER_CAPACITY];
};

/* ----- signalling encoders (no IEs beyond what's listed) ----- */

static int send_raw(struct gtp_socket *s, const struct sockaddr_in *peer,
                    const uint8_t *pkt, uint32_t pkt_len) {
    ssize_t n = sendto(s->fd, pkt, pkt_len, 0,
                       (const struct sockaddr *)peer, sizeof(*peer));
    if (n < 0) return -errno;
    pthread_mutex_lock(&s->stats_mu);
    s->stats.tx_packets++;
    s->stats.tx_bytes += pkt_len;
    pthread_mutex_unlock(&s->stats_mu);
    return 0;
}

/* §7.2.1 Echo Request — path management keepalive. The TEID and the S
 * flag are fixed by §5.1 for this message type, so gtp_encode derives
 * both from message_type and neither is set here; the clause is quoted
 * beside that derivation. */
int gtp_socket_send_echo_request(struct gtp_socket *s,
                                 const struct sockaddr_in *peer,
                                 uint16_t seq) {
    struct gtp_u_hdr hdr = {
        .message_type = GTP_MSG_ECHO_REQUEST,
        .seq_num      = seq,
    };
    uint8_t pkt[GTP_HEADER_EXT_LEN];
    uint32_t pkt_len = 0;
    if (gtp_encode(&hdr, NULL, 0, pkt, sizeof(pkt), &pkt_len) != 0) return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

/* §7.2.2 Echo Response — carries the mandatory Recovery IE. The
 * restart counter in it is NOT a restart counter on this interface --
 * TS 29.281 7.2.2: "The Restart Counter value in the Recovery
 * information element shall not be used, i.e. it shall be set to zero
 * by the sender and shall be ignored by the receiver. The Recovery
 * information element is mandatory due to backwards compatibility
 * reasons." So whatever the caller passes, zero goes on the wire. */
int gtp_socket_send_echo_response(struct gtp_socket *s,
                                  const struct sockaddr_in *peer,
                                  uint16_t seq, uint8_t restart_counter) {
    (void)restart_counter;
    /* TEID and S flag again derived by gtp_encode from the message
     * type; the response goes back to the source port of the request,
     * which `peer` already carries -- TS 29.281 4.4.2.2: "The UDP
     * Destination Port value shall be the value of the UDP Source Port
     * of the corresponding request message." */
    struct gtp_u_hdr hdr = {
        .message_type = GTP_MSG_ECHO_RESPONSE,
        .seq_num      = seq,
    };
    /* Recovery IE (§8.2): Type = 14 decimal in a TV encoding, then the
     * restart counter octet. */
    uint8_t payload[2] = { 0x0Eu, 0x00u };
    uint8_t pkt[GTP_HEADER_EXT_LEN + 2];
    uint32_t pkt_len = 0;
    if (gtp_encode(&hdr, payload, sizeof(payload), pkt, sizeof(pkt), &pkt_len) != 0)
        return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

/* §7.3.2 End Marker — TS 29.281 7.3.2.1: "The End Marker message
 * indicates the end of the payload stream on a given tunnel, i.e. a
 * G-PDU that arrives after an End Marker message on this tunnel may be
 * silently discarded." The S flag is clear on the wire because §5.1
 * fixes it so for this message type and gtp_encode derives it; the
 * TEID here is a real tunnel's and is left alone. */
int gtp_socket_send_end_marker(struct gtp_socket *s,
                               const struct sockaddr_in *peer,
                               uint32_t teid) {
    struct gtp_u_hdr hdr = {
        .message_type = GTP_MSG_END_MARKER,
        .teid         = teid,
    };
    uint8_t pkt[GTP_HEADER_MIN_LEN];
    uint32_t pkt_len = 0;
    if (gtp_encode(&hdr, NULL, 0, pkt, sizeof(pkt), &pkt_len) != 0) return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

int gtp_socket_send_error_indication(struct gtp_socket *s,
                                     const struct sockaddr_in *peer,
                                     uint32_t teid_data,
                                     uint32_t gtp_peer_addr) {
    /* Table 7.3.1-1 makes both of these mandatory, and Table 8.1-1
     * fixes their type octets and formats: Tunnel Endpoint Identifier
     * Data I is IE type 16 decimal (0x10) in TV format, so 1 type
     * octet + 4 value octets and no length; GTP-U Peer Address is IE
     * type 133 decimal (0x85) in TLV format, so 1 type octet + a
     * 2-octet length + the address. TS 29.281 8.4: "The GTP-U peer
     * Address information element contains the address of a GTP. The
     * Length field may have only two values (4 or 16) that determine
     * if the Value field contains IPv4 or IPv6 address." They are
     * emitted in this order because TS 29.281 8.1 requires "The
     * information elements shall be sorted, with the Type fields in
     * ascending order, in the signalling messages." */
    /* The header TEID is all zeros and S is 1 for this message type;
     * gtp_encode derives both. The TEID that identifies the offending
     * tunnel travels in the Tunnel Endpoint Identifier Data I IE
     * below, not in the header. */
    struct gtp_u_hdr hdr = {
        .message_type = GTP_MSG_ERROR_IND,
        .seq_num      = 0,
    };
    uint8_t payload[1 + 4 + 1 + 2 + 4];
    payload[0] = 0x10u;
    payload[1] = (uint8_t)(teid_data >> 24);
    payload[2] = (uint8_t)(teid_data >> 16);
    payload[3] = (uint8_t)(teid_data >> 8);
    payload[4] = (uint8_t)(teid_data);
    payload[5] = 0x85u;
    payload[6] = 0x00u;
    payload[7] = 0x04u;
    payload[8] = (uint8_t)(gtp_peer_addr >> 24);
    payload[9] = (uint8_t)(gtp_peer_addr >> 16);
    payload[10] = (uint8_t)(gtp_peer_addr >> 8);
    payload[11] = (uint8_t)(gtp_peer_addr);
    uint8_t pkt[GTP_HEADER_EXT_LEN + sizeof(payload)];
    uint32_t pkt_len = 0;
    if (gtp_encode(&hdr, payload, sizeof(payload), pkt, sizeof(pkt), &pkt_len) != 0)
        return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

int gtp_socket_send_gpdu(struct gtp_socket *s, const struct sockaddr_in *peer,
                         uint32_t teid,
                         const uint8_t *t_pdu, uint32_t t_pdu_len) {
    uint8_t pkt[GNB_GTP_PACKET_CAPACITY_BYTES];
    uint32_t pkt_len = 0;
    if (gtp_encode_gpdu(teid, t_pdu, t_pdu_len, pkt, sizeof(pkt), &pkt_len) != 0)
        return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

int gtp_socket_send_gpdu_pdusess(struct gtp_socket *s,
                                 const struct sockaddr_in *peer,
                                 uint32_t teid, int is_dl,
                                 uint8_t qfi, uint8_t rqi,
                                 const uint8_t *t_pdu, uint32_t t_pdu_len) {
    /* Build a header with E=1 + Next Ext = PDU_SESSION_CONTAINER, then
     * emit the 4-byte extension block, then the T-PDU. */
    struct gtp_u_hdr hdr = {
        .message_type  = GTP_MSG_G_PDU,
        .teid          = teid,
        .flag_e        = 1,
        .next_ext_type = GTP_EXT_PDU_SESSION_CONTAINER,
    };
    struct pdu_session_info info = {
        .pdu_type = is_dl ? PDU_SESS_PDU_TYPE_DL : PDU_SESS_PDU_TYPE_UL,
        .qfi      = qfi,
        .rqi      = rqi,
    };
    uint8_t payload[4 + GNB_GTP_PACKET_CAPACITY_BYTES];
    if (pdu_session_encode(&info, payload, 4u) != 4u) return -EFAULT;
    if (t_pdu_len > sizeof(payload) - 4u) return -E2BIG;
    if (t_pdu_len && t_pdu) memcpy(payload + 4u, t_pdu, t_pdu_len);
    uint8_t pkt[GNB_GTP_PACKET_CAPACITY_BYTES];
    uint32_t pkt_len = 0;
    if (gtp_encode(&hdr, payload, 4u + t_pdu_len, pkt, sizeof(pkt), &pkt_len) != 0)
        return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

int gtp_socket_send_nru(struct gtp_socket *s, const struct sockaddr_in *peer,
                        uint32_t teid, uint8_t pdu_type,
                        const uint8_t *nru_buf, uint32_t nru_len) {
    if (!s || !peer || !nru_buf || nru_len == 0u) return -EINVAL;
    /* The frame already carries its own type, so pdu_type is not a
     * second source of truth -- TS 38.425 5.5.3.1: "The PDU type is in
     * bit 4 to bit 7 in the first octet of the frame." Disagreement
     * means the caller and the encoded frame describe different
     * things; refuse rather than pick one. */
    if ((uint8_t)((nru_buf[0] >> 4) & 0x0Fu) != (uint8_t)(pdu_type & 0x0Fu))
        return -EINVAL;

    /* The frame rides in an NR RAN Container extension header, never as
     * the T-PDU -- TS 38.425 4.1: "In this version of the present
     * document, NR user plane protocol data is conveyed by GTP-U
     * protocol means, more specifically, by means of the "NR RAN
     * Container" GTP-U extension header as defined in TS 29.281 [2]."
     *
     * The block is 1 length octet + the frame + 1 next-extension-type
     * octet, and TS 29.281 5.2.1 requires "The length of the Extension
     * header shall be defined in a variable length of 4 octets, i.e.
     * m+1 = n*4 octets, where n is a positive integer." A frame padded
     * as TS 38.425 5.5.3.24 requires makes that exact, so a length
     * that does not is a frame the NR-U encoder never produced. */
    uint32_t ext_bytes = nru_len + 2u;
    if (ext_bytes % 4u != 0u) return -EINVAL;
    uint32_t units = ext_bytes / 4u;
    if (units > 0xFFu) return -E2BIG;

    struct gtp_u_hdr hdr = {
        .message_type  = GTP_MSG_G_PDU,
        .teid          = teid,
        .flag_e        = 1,
        .next_ext_type = GTP_EXT_NR_RAN_CONTAINER,
    };
    uint8_t payload[GNB_GTP_PACKET_CAPACITY_BYTES];
    if (ext_bytes > sizeof(payload)) return -E2BIG;
    payload[0] = (uint8_t)units;
    memcpy(payload + 1u, nru_buf, nru_len);
    /* No further extension header follows -- TS 29.281 5.2.1: "If no
     * such Header follows, then the value of the Next Extension Header
     * Type shall be 0." And no T-PDU follows either, which
     * TS 29.281 5.2.2.6 allows: "A G-PDU message with this extension
     * header may be sent without a T-PDU." */
    payload[ext_bytes - 1u] = 0x00u;

    uint8_t pkt[GNB_GTP_PACKET_CAPACITY_BYTES];
    uint32_t pkt_len = 0;
    if (gtp_encode(&hdr, payload, ext_bytes, pkt, sizeof(pkt), &pkt_len) != 0)
        return -EFAULT;
    return send_raw(s, peer, pkt, pkt_len);
}

/* ----- recv loop ----- */

/* Locate one extension header by type in the chain that starts at
 * octet 13 of the datagram, returning its content and content length.
 *
 * TS 29.281 5.2.1: "The Extension Header Length field specifies the
 * length of the particular Extension header in 4 octets units. The
 * Next Extension Header Type field specifies the type of any Extension
 * Header that may follow a particular Extension Header. If no such
 * Header follows, then the value of the Next Extension Header Type
 * shall be 0." So each element is length(1) + content + next type(1),
 * and the content is 4*units - 2 octets long. Walking from the raw
 * datagram is the only way to see it: gtp_decode hands back a payload
 * pointer that is already past the whole chain. */
static const uint8_t *find_ext(const uint8_t *pkt, uint32_t pkt_len,
                               const struct gtp_u_hdr *hdr, uint8_t want,
                               uint32_t *content_len) {
    if (!hdr->flag_e) return NULL;
    uint32_t o = GTP_HEADER_EXT_LEN;
    uint8_t next = hdr->next_ext_type;
    while (next != 0) {
        if (o + 1u > pkt_len) return NULL;
        uint8_t units = pkt[o];
        if (units == 0) return NULL;
        uint32_t bytes = (uint32_t)units * 4u;
        if (o + bytes > pkt_len) return NULL;
        if (next == want) {
            *content_len = bytes - 2u;
            return &pkt[o + 1u];
        }
        next = pkt[o + bytes - 1u];
        o += bytes;
    }
    return NULL;
}

static void handle_decoded(struct gtp_socket *s,
                           const struct sockaddr_in *peer,
                           const struct gtp_u_hdr *hdr,
                           const uint8_t *payload, uint32_t payload_len,
                           const uint8_t *raw_pkt, uint32_t raw_pkt_len) {
    switch (hdr->message_type) {
    case GTP_MSG_G_PDU: {
        pthread_mutex_lock(&s->stats_mu);
        s->stats.rx_gpdu++;
        pthread_mutex_unlock(&s->stats_mu);
        uint8_t qfi = 0xFFu, rqi = 0;
        /* gtp_decode already advanced `payload` past every extension
         * header, so what it points at is the T-PDU. The QFI is read
         * out of the chain in place instead: the PDU Session Container
         * may sit behind another extension, and it may be longer than
         * one 4-octet unit when the UPF adds the optional time stamps.
         * TS 29.281 5.2.2.7: "The PDU Session Container has a variable
         * length and its content is specified in 3GPP TS 38.415 [31]." */
        const uint8_t *inner = payload;
        uint32_t inner_len = payload_len;
        uint32_t ext_len = 0;
        const uint8_t *ext = find_ext(raw_pkt, raw_pkt_len, hdr,
                                      GTP_EXT_PDU_SESSION_CONTAINER, &ext_len);
        if (ext) {
            struct pdu_session_info info;
            if (pdu_session_decode_content(ext, ext_len, &info) == 0) {
                qfi = info.qfi;
                rqi = info.rqi;
            }
        }
        /* An NR-U frame is never the T-PDU, so it is looked for in the
         * extension chain and nowhere else -- TS 38.425 4.1: "In this
         * version of the present document, NR user plane protocol data
         * is conveyed by GTP-U protocol means, more specifically, by
         * means of the "NR RAN Container" GTP-U extension header as
         * defined in TS 29.281 [2]." Sniffing the first nibble of the
         * T-PDU instead would read a user packet as a frame header. */
        uint32_t nru_len = 0;
        const uint8_t *nru_frame = find_ext(raw_pkt, raw_pkt_len, hdr,
                                            GTP_EXT_NR_RAN_CONTAINER,
                                            &nru_len);
        int nru_fired = 0;
        if (s->nru_cb && nru_frame && nru_len >= 1u) {
            uint8_t pdu_type = (nru_frame[0] >> 4) & 0x0Fu;
            if (pdu_type == NRU_PDU_TYPE_DL_USER_DATA ||
                pdu_type == NRU_PDU_TYPE_DL_DELIVERY_STATUS) {
                s->nru_cb(hdr->teid, peer, pdu_type, nru_frame, nru_len,
                          s->user_ctx);
                nru_fired = 1;
            }
        }
        /* The container does not consume the T-PDU: TS 29.281 5.2.2.6
         * says a G-PDU with it "may be sent without a T-PDU", so one
         * may equally be sent with it, and a DL USER DATA frame
         * normally travels alongside the PDCP PDU it describes. Deliver
         * whatever T-PDU there is; only a container-only datagram has
         * nothing for the G-PDU handler. */
        if (s->gpdu_cb && !(nru_fired && inner_len == 0u)) {
            s->gpdu_cb(hdr->teid, peer, inner, inner_len, qfi, rqi, s->user_ctx);
        }
        return;
    }
    case GTP_MSG_ECHO_REQUEST:
        pthread_mutex_lock(&s->stats_mu);
        s->stats.rx_echo_req++;
        pthread_mutex_unlock(&s->stats_mu);
        gtp_socket_send_echo_response(s, peer, hdr->seq_num, s->restart_counter);
        return;
    case GTP_MSG_ECHO_RESPONSE:
        pthread_mutex_lock(&s->stats_mu);
        s->stats.rx_echo_resp++;
        pthread_mutex_unlock(&s->stats_mu);
        return;
    case GTP_MSG_ERROR_IND:
        pthread_mutex_lock(&s->stats_mu);
        s->stats.rx_error_ind++;
        pthread_mutex_unlock(&s->stats_mu);
        return;
    case GTP_MSG_END_MARKER:
        pthread_mutex_lock(&s->stats_mu);
        s->stats.rx_end_marker++;
        pthread_mutex_unlock(&s->stats_mu);
        return;
    default:
        return;
    }
}

static void *recv_loop(void *arg) {
    struct gtp_socket *s = (struct gtp_socket *)arg;
    uint8_t buf[GNB_GTP_PACKET_CAPACITY_BYTES];
    while (!atomic_load_explicit(&s->stop, memory_order_acquire)) {
        struct sockaddr_in peer;
        socklen_t plen = sizeof(peer);
        ssize_t n = recvfrom(s->fd, buf, sizeof(buf), 0,
                             (struct sockaddr *)&peer, &plen);
        if (n < 0) {
            if (errno == EINTR) continue;
            if (errno == EAGAIN || errno == EWOULDBLOCK) continue;
            break;
        }
        pthread_mutex_lock(&s->stats_mu);
        s->stats.rx_packets++;
        s->stats.rx_bytes += (uint64_t)n;
        pthread_mutex_unlock(&s->stats_mu);

        struct gtp_u_hdr hdr;
        const uint8_t *payload;
        uint32_t payload_len;
        if (gtp_decode(buf, (uint32_t)n, &hdr, &payload, &payload_len) != 0) {
            pthread_mutex_lock(&s->stats_mu);
            s->stats.rx_decode_err++;
            pthread_mutex_unlock(&s->stats_mu);
            /* A peer sent something this cannot parse. The counter says
             * it happened; the first bytes say what, which is the only
             * way to tell a version mismatch from a corrupt frame. */
            GNB_WARN("gtpu-decode-failed",
                     "%d byte datagram from the user plane did not decode "
                     "as GTP-U and was dropped; first bytes %02x %02x %02x "
                     "%02x", (int)n, n > 0 ? buf[0] : 0, n > 1 ? buf[1] : 0,
                     n > 2 ? buf[2] : 0, n > 3 ? buf[3] : 0);
            continue;
        }
        handle_decoded(s, &peer, &hdr, payload, payload_len, buf, (uint32_t)n);
    }
    return NULL;
}

/* ----- public lifecycle ----- */

struct gtp_socket *gtp_socket_create(const char *bind_addr, uint16_t bind_port,
                                     gtp_gpdu_handler_t gpdu_cb,
                                     gtp_nru_handler_t  nru_cb,
                                     void *user_ctx) {
    if (!gpdu_cb) { errno = EINVAL; return NULL; }
    int fd = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    if (fd < 0) return NULL;
    int one = 1;
    (void)setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof(one));
    struct sockaddr_in addr;
    memset(&addr, 0, sizeof(addr));
    addr.sin_family = AF_INET;
    addr.sin_port   = htons(bind_port);
    if (bind_addr && bind_addr[0]) {
        if (inet_pton(AF_INET, bind_addr, &addr.sin_addr) != 1) {
            close(fd);
            errno = EINVAL;
            return NULL;
        }
    } else {
        addr.sin_addr.s_addr = htonl(INADDR_ANY);
    }
    if (bind(fd, (struct sockaddr *)&addr, sizeof(addr)) != 0) {
        int saved = errno;
        close(fd);
        errno = saved;
        return NULL;
    }
    struct gtp_socket *s = calloc(1, sizeof(*s));
    if (!s) {
        close(fd);
        errno = ENOMEM;
        return NULL;
    }
    s->fd = fd;
    s->gpdu_cb = gpdu_cb;
    s->nru_cb  = nru_cb;
    s->user_ctx = user_ctx;
    pthread_mutex_init(&s->stats_mu, NULL);
    s->restart_counter = 0u;  /* §8.2 — "shall be set to 0" */
    int rc = pthread_create(&s->thread, NULL, recv_loop, s);
    if (rc != 0) {
        close(fd);
        free(s);
        errno = rc;
        return NULL;
    }
    atomic_store_explicit(&s->started, 1, memory_order_release);
    return s;
}

void gtp_socket_destroy(struct gtp_socket *s) {
    if (!s) return;
    /* Tear down keepalive first — it issues sends on the live socket. */
    gtp_socket_keepalive_stop(s);
    atomic_store_explicit(&s->stop, 1, memory_order_release);
    if (s->fd >= 0) {
        shutdown(s->fd, SHUT_RDWR);
        close(s->fd);
        s->fd = -1;
    }
    if (atomic_load_explicit(&s->started, memory_order_acquire)) {
        pthread_join(s->thread, NULL);
    }
    pthread_mutex_destroy(&s->stats_mu);
    free(s);
}

uint16_t gtp_socket_local_port(const struct gtp_socket *s) {
    if (!s || s->fd < 0) return 0;
    struct sockaddr_in addr;
    socklen_t alen = sizeof(addr);
    if (getsockname(s->fd, (struct sockaddr *)&addr, &alen) != 0) return 0;
    return ntohs(addr.sin_port);
}

void gtp_socket_stats_get(const struct gtp_socket *s,
                          struct gtp_socket_stats *out) {
    if (!s || !out) return;
    pthread_mutex_lock((pthread_mutex_t *)&s->stats_mu);
    *out = s->stats;
    pthread_mutex_unlock((pthread_mutex_t *)&s->stats_mu);
}

/* ───── Keepalive ────────────────────────────────────────────────── */

static int peer_addr_eq(const struct sockaddr_in *a,
                        const struct sockaddr_in *b) {
    return a->sin_family == b->sin_family &&
           a->sin_port   == b->sin_port &&
           a->sin_addr.s_addr == b->sin_addr.s_addr;
}

static void ka_sleep_ms(uint32_t ms) {
    struct timespec ts;
    ts.tv_sec  = ms / 1000u;
    ts.tv_nsec = (long)(ms % 1000u) * 1000000L;
    nanosleep(&ts, NULL);
}

static uint64_t ka_now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)ts.tv_nsec / 1000000u;
}

/* One thread tick. Liveness is evaluated and an Echo Request is sent
 * only for a path whose Echo period has elapsed, so the tick rate and
 * the on-wire Echo rate are two different things:
 *
 *   - TS 29.281 7.2.1: "When and how often an Echo Request message may
 *     be sent is implementation specific but an Echo Request shall not
 *     be sent more often than every 60 s on each path." That is a
 *     ceiling on transmissions on a path, and ka_echo_period_ms holds
 *     this node to it. Nothing in the clause touches how often a node
 *     may read its own state, which is what ka_poll_ms sets.
 *
 *   - A "miss" is therefore one Echo Request that drew no Echo
 *     Response before the next one went out, not one silent tick. With
 *     a tick faster than the Echo period the old code counted the same
 *     silence hundreds of times and declared a live path dead.
 *
 * Callbacks are collected and fired after the lock is dropped: the old
 * code unlocked mid-iteration and kept using the peer slot afterwards,
 * which a concurrent remove_peer could have zeroed underneath it. */
static void *ka_loop(void *arg) {
    struct gtp_socket *s = (struct gtp_socket *)arg;
    uint16_t seq = 0;
    while (!atomic_load_explicit(&s->ka_stop, memory_order_acquire)) {
        struct sockaddr_in due[GNB_GTP_KEEPALIVE_PEER_CAPACITY];
        struct sockaddr_in changed[GNB_GTP_KEEPALIVE_PEER_CAPACITY];
        int                changed_up[GNB_GTP_KEEPALIVE_PEER_CAPACITY];
        uint32_t n_due = 0, n_changed = 0;
        uint64_t now = ka_now_ms();

        pthread_mutex_lock(&s->ka_mu);
        uint64_t cur_resp;
        pthread_mutex_lock(&s->stats_mu);
        cur_resp = s->stats.rx_echo_resp;
        pthread_mutex_unlock(&s->stats_mu);
        for (uint32_t i = 0; i < GNB_GTP_KEEPALIVE_PEER_CAPACITY; i++) {
            struct gtp_ka_peer *p = &s->ka_peers[i];
            if (!p->in_use) continue;
            /* Not yet due on this path: nothing to send, and nothing to
             * judge either, because the outstanding Echo may still be
             * in flight. */
            if (p->echoed &&
                now - p->last_echo_tx_ms < (uint64_t)s->ka_echo_period_ms) {
                continue;
            }
            /* Due. Score the previous Echo on this path first. The
             * response demux is not per-peer, so the global counter is
             * a coarse liveness signal across all peers tracked; a
             * richer impl would correlate by peer addr. */
            if (p->echoed) {
                if (cur_resp > p->last_echo_resp_count) {
                    p->consecutive_misses = 0;
                    if (!p->up) {
                        p->up = 1;
                        changed[n_changed]      = p->addr;
                        changed_up[n_changed++] = 1;
                    }
                } else {
                    p->consecutive_misses++;
                    if (p->up &&
                        p->consecutive_misses >= s->ka_miss_threshold) {
                        p->up = 0;
                        changed[n_changed]      = p->addr;
                        changed_up[n_changed++] = 0;
                    }
                }
            }
            p->last_echo_resp_count = cur_resp;
            p->last_echo_tx_ms      = now;
            p->echoed               = 1;
            due[n_due++]            = p->addr;
        }
        uint32_t poll_ms = s->ka_poll_ms;
        gtp_peer_state_cb cb = s->ka_state_cb;
        void *user = s->ka_state_user;
        pthread_mutex_unlock(&s->ka_mu);

        for (uint32_t i = 0; i < n_changed; i++) {
            if (cb) cb(&changed[i], changed_up[i], user);
        }
        for (uint32_t i = 0; i < n_due; i++) {
            gtp_socket_send_echo_request(s, &due[i], seq);
        }
        if (n_due) seq++;
        ka_sleep_ms(poll_ms);
    }
    return NULL;
}

int gtp_socket_keepalive_start(struct gtp_socket *s,
                               uint32_t poll_interval_ms,
                               uint32_t echo_period_ms,
                               uint32_t miss_threshold,
                               gtp_peer_state_cb cb, void *user_ctx) {
    if (!s || poll_interval_ms == 0u ||
        echo_period_ms < GTP_ECHO_MIN_INTERVAL_MS ||
        miss_threshold == 0u) return -EINVAL;
    if (atomic_load_explicit(&s->ka_started, memory_order_acquire)) {
        return -EALREADY;
    }
    /* Poll cadence, Echo cadence and miss count are explicit deployment
     * policy. The only protocol-fixed value here is the checked 60 s
     * minimum between Echo Requests cited above. */
    s->ka_poll_ms = poll_interval_ms;
    s->ka_echo_period_ms = echo_period_ms;
    pthread_mutex_init(&s->ka_mu, NULL);
    s->ka_miss_threshold = miss_threshold;
    s->ka_state_cb       = cb;
    s->ka_state_user     = user_ctx;
    int rc = pthread_create(&s->ka_thread, NULL, ka_loop, s);
    if (rc != 0) return -rc;
    atomic_store_explicit(&s->ka_started, 1, memory_order_release);
    return 0;
}

void gtp_socket_keepalive_stop(struct gtp_socket *s) {
    if (!s) return;
    if (!atomic_load_explicit(&s->ka_started, memory_order_acquire)) return;
    atomic_store_explicit(&s->ka_stop, 1, memory_order_release);
    pthread_join(s->ka_thread, NULL);
    pthread_mutex_destroy(&s->ka_mu);
    atomic_store_explicit(&s->ka_started, 0, memory_order_release);
    atomic_store_explicit(&s->ka_stop, 0, memory_order_release);
}

int gtp_socket_keepalive_add_peer(struct gtp_socket *s,
                                  const struct sockaddr_in *peer) {
    if (!s || !peer) return -EINVAL;
    pthread_mutex_lock(&s->ka_mu);
    /* Already registered? */
    for (uint32_t i = 0; i < GNB_GTP_KEEPALIVE_PEER_CAPACITY; i++) {
        if (s->ka_peers[i].in_use && peer_addr_eq(&s->ka_peers[i].addr, peer)) {
            pthread_mutex_unlock(&s->ka_mu);
            return -EALREADY;
        }
    }
    for (uint32_t i = 0; i < GNB_GTP_KEEPALIVE_PEER_CAPACITY; i++) {
        if (!s->ka_peers[i].in_use) {
            s->ka_peers[i].in_use = 1;
            s->ka_peers[i].up = 1;
            s->ka_peers[i].consecutive_misses = 0;
            s->ka_peers[i].addr = *peer;
            /* No Echo has gone out on this path yet, so the first tick
             * sends one immediately. TS 29.281 7.2.1: "an Echo Request
             * shall not be sent more often than every 60 s on each
             * path" -- that bounds the gap between two Echo Requests on
             * a path, and a path that has sent none has no such gap. */
            s->ka_peers[i].echoed = 0;
            s->ka_peers[i].last_echo_tx_ms = 0;
            pthread_mutex_lock(&s->stats_mu);
            s->ka_peers[i].last_echo_resp_count = s->stats.rx_echo_resp;
            pthread_mutex_unlock(&s->stats_mu);
            pthread_mutex_unlock(&s->ka_mu);
            return 0;
        }
    }
    pthread_mutex_unlock(&s->ka_mu);
    return -ENOSPC;
}

int gtp_socket_keepalive_remove_peer(struct gtp_socket *s,
                                     const struct sockaddr_in *peer) {
    if (!s || !peer) return -EINVAL;
    pthread_mutex_lock(&s->ka_mu);
    for (uint32_t i = 0; i < GNB_GTP_KEEPALIVE_PEER_CAPACITY; i++) {
        if (s->ka_peers[i].in_use && peer_addr_eq(&s->ka_peers[i].addr, peer)) {
            memset(&s->ka_peers[i], 0, sizeof(s->ka_peers[i]));
            pthread_mutex_unlock(&s->ka_mu);
            return 0;
        }
    }
    pthread_mutex_unlock(&s->ka_mu);
    return -ENOENT;
}

int gtp_socket_keepalive_peers(const struct gtp_socket *s,
                               struct sockaddr_in *out_addrs,
                               int *out_states,
                               uint32_t cap, uint32_t *out_count) {
    if (!s || !out_addrs || !out_states || !out_count) return -EINVAL;
    pthread_mutex_lock((pthread_mutex_t *)&s->ka_mu);
    uint32_t n = 0;
    for (uint32_t i = 0; i < GNB_GTP_KEEPALIVE_PEER_CAPACITY; i++) {
        if (!s->ka_peers[i].in_use) continue;
        if (n >= cap) break;
        out_addrs[n]  = s->ka_peers[i].addr;
        out_states[n] = s->ka_peers[i].up;
        n++;
    }
    *out_count = n;
    pthread_mutex_unlock((pthread_mutex_t *)&s->ka_mu);
    return 0;
}
