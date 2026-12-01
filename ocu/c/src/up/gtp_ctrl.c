/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gtp_ctrl.c — Go-callable GTP-U lifecycle for CU-UP.
 *
 * Opens / closes the F1-U and N3 sockets and exposes the TEID table
 * operations. The recv callbacks marshal G-PDU records onto the
 * f1u_rx_ring / n3_rx_ring for the l2_worker to consume.
 */
#include "up_api.h"
#include "up_state.h"
#include "common/ring.h"
#include "gtp/gtp_socket.h"
#include "gtp/nru.h"
#include "gtp/teid_table.h"

#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <stdlib.h>
#include <string.h>

/* The cgo binary supplies this symbol from cgo_callbacks.go. It is weak so
 * standalone C tests link without inventing a second counter backend. */
extern void mmt_up_on_gtpu_keepalive_miss(void) __attribute__((weak));
extern void mmt_up_on_f1u_rx(uint64_t n) __attribute__((weak));
extern void mmt_up_on_n3_rx(uint64_t n) __attribute__((weak));
extern void mmt_up_on_ul_path(uint32_t stage, uint32_t ue_id,
                             uint8_t drb_id, uint32_t teid,
                             uint32_t bytes, int32_t rc)
    __attribute__((weak));

static void gtpu_peer_state_handler(const struct sockaddr_in *peer, int up,
                                    void *user_ctx) {
    (void)peer;
    (void)user_ctx;
    if (!up && mmt_up_on_gtpu_keepalive_miss != NULL)
        mmt_up_on_gtpu_keepalive_miss();
}

static int start_keepalive(struct gnb_up_state *s, struct gtp_socket *sock) {
    if (!s->gtpu_keepalive_enabled) return 0;
    return gtp_socket_keepalive_start(
        sock, s->gtpu_keepalive_poll_ms,
        s->gtpu_keepalive_echo_period_ms,
        s->gtpu_keepalive_miss_threshold, gtpu_peer_state_handler, s);
}

static int enqueue_gpdu_record(struct gnb_up_state *s, gnb_ring_t *ring,
                               uint32_t teid, const uint8_t *t_pdu,
                               uint32_t t_pdu_len) {
    if (!s || !ring || (t_pdu_len != 0u && !t_pdu) ||
        t_pdu_len > s->max_user_plane_sdu_bytes ||
        t_pdu_len > gnb_ring_record_capacity(ring) - 6u) return -EINVAL;
    uint32_t record_len = 6u + t_pdu_len;
    uint8_t *record = malloc(record_len);
    if (!record) return -ENOMEM;
    memcpy(record, &teid, 4u);
    uint16_t len16 = (uint16_t)t_pdu_len;
    memcpy(record + 4u, &len16, 2u);
    if (t_pdu_len != 0u) memcpy(record + 6u, t_pdu, t_pdu_len);
    int rc = gnb_ring_enqueue(ring, record, record_len);
    free(record);
    return rc;
}

/* N3 DL variant carrying the QFI: [4B teid][2B sdu_len][1B qfi][sdu]. */
static int enqueue_gpdu_record_qfi(struct gnb_up_state *s, gnb_ring_t *ring,
                                   uint32_t teid, uint8_t qfi,
                                   const uint8_t *t_pdu, uint32_t t_pdu_len) {
    if (!s || !ring || (t_pdu_len != 0u && !t_pdu) ||
        t_pdu_len > s->max_user_plane_sdu_bytes ||
        t_pdu_len > gnb_ring_record_capacity(ring) - 7u) return -EINVAL;
    uint32_t record_len = 7u + t_pdu_len;
    uint8_t *record = malloc(record_len);
    if (!record) return -ENOMEM;
    memcpy(record, &teid, 4u);
    uint16_t len16 = (uint16_t)t_pdu_len;
    memcpy(record + 4u, &len16, 2u);
    record[6] = qfi;
    if (t_pdu_len != 0u) memcpy(record + 7u, t_pdu, t_pdu_len);
    int rc = gnb_ring_enqueue(ring, record, record_len);
    free(record);
    return rc;
}

/* The DU's NR-U frames on F1-U. TS 38.425 5.5.2.2 DL DATA DELIVERY STATUS
 * rides in the NR RAN Container extension header, and TS 29.281 5.2.2.6:
 * "A G-PDU message with this extension header may be sent without a T-PDU"
 * - such a datagram carries no PDCP PDU. Before this handler existed the
 * socket, with no NR-U callback, handed the empty T-PDU to the PDCP stage,
 * which reported "accepted no SDU" for every status frame of the DU (139
 * times in one ping on the rig, 2026-10-03). The frame is decoded and
 * reported as its own stage. */
static void f1u_nru_handler(uint32_t teid, const struct sockaddr_in *peer,
                            uint8_t pdu_type, const uint8_t *frame,
                            uint32_t frame_len, void *user_ctx) {
    (void)peer; (void)user_ctx;
    if (pdu_type != NRU_PDU_TYPE_DL_DELIVERY_STATUS) return;
    struct nru_dl_delivery_status st;
    memset(&st, 0, sizeof(st));
    int rc = nru_decode_dl_delivery_status(frame, frame_len, &st);
    if (mmt_up_on_ul_path != NULL)
        mmt_up_on_ul_path(5u, 0u, 0u, teid, frame_len, rc);
}

static void f1u_gpdu_handler(uint32_t teid, const struct sockaddr_in *peer,
                             const uint8_t *t_pdu, uint32_t t_pdu_len,
                             uint8_t qfi, uint8_t rqi, void *user_ctx) {
    (void)peer; (void)qfi; (void)rqi;
    struct gnb_up_state *s = (struct gnb_up_state *)user_ctx;
    if (!s) return;
    if (t_pdu_len == 0u) {
        /* TS 29.281 5.2.2.6: a G-PDU without a T-PDU has nothing for
         * PDCP (an NR-U frame of a type the NR-U handler does not take,
         * or a bare datagram). Reported, not queued. */
        if (mmt_up_on_ul_path != NULL)
            mmt_up_on_ul_path(6u, 0u, 0u, teid, 0u, 0);
        return;
    }
    /* Packet record on f1u_rx_ring: [4B teid][2B sdu_len][sdu...]. */
    int rc = enqueue_gpdu_record(s, s->f1u_rx_ring, teid, t_pdu, t_pdu_len);
    if (rc == 0 && mmt_up_on_f1u_rx != NULL) mmt_up_on_f1u_rx(1u);
    if (mmt_up_on_ul_path != NULL)
        mmt_up_on_ul_path(1u, 0u, 0u, teid, t_pdu_len, rc);
}

static void n3_gpdu_handler(uint32_t teid, const struct sockaddr_in *peer,
                            const uint8_t *t_pdu, uint32_t t_pdu_len,
                            uint8_t qfi, uint8_t rqi, void *user_ctx) {
    (void)peer; (void)rqi;
    struct gnb_up_state *s = (struct gnb_up_state *)user_ctx;
    if (!s) return;
    /* The DL QFI (TS 38.415 §5.5.2.1 PDU Session Container) selects the
     * radio DRB downstream (TS 37.324 §5.2.2). The base record is
     * [4B teid][2B sdu_len][sdu]; prepend the QFI byte so the l2 worker
     * can resolve the DRB without re-parsing the GTP extension header. */
    int rc = enqueue_gpdu_record_qfi(s, s->n3_rx_ring, teid, qfi,
                                     t_pdu, t_pdu_len);
    if (rc == 0 && mmt_up_on_n3_rx != NULL) mmt_up_on_n3_rx(1u);
}

int gnb_up_f1u_open(const char *bind_addr, uint16_t bind_port) {
    struct gnb_up_state *s = up_state();
    if (!s || !bind_addr || !bind_addr[0] || bind_port == 0u) return -EINVAL;
    if (s->f1u_sock) return -EALREADY;
    s->f1u_sock = gtp_socket_create(bind_addr, bind_port,
                                    f1u_gpdu_handler, f1u_nru_handler, s,
                                    s->gtpu_datagram_bytes,
                                    s->gtpu_keepalive_max_peers);
    if (!s->f1u_sock) return -errno;
    int rc = start_keepalive(s, s->f1u_sock);
    if (rc != 0) {
        gtp_socket_destroy(s->f1u_sock);
        s->f1u_sock = NULL;
        return rc;
    }
    return 0;
}

int gnb_up_n3_open(const char *bind_addr, uint16_t bind_port) {
    struct gnb_up_state *s = up_state();
    if (!s || !bind_addr || !bind_addr[0] || bind_port == 0u) return -EINVAL;
    if (s->n3_sock) return -EALREADY;
    s->n3_sock = gtp_socket_create(bind_addr, bind_port,
                                   n3_gpdu_handler, NULL, s,
                                   s->gtpu_datagram_bytes,
                                   s->gtpu_keepalive_max_peers);
    if (!s->n3_sock) return -errno;
    int rc = start_keepalive(s, s->n3_sock);
    if (rc != 0) {
        gtp_socket_destroy(s->n3_sock);
        s->n3_sock = NULL;
        return rc;
    }
    return 0;
}

void gnb_up_f1u_close(void) {
    struct gnb_up_state *s = up_state();
    if (!s || !s->f1u_sock) return;
    gtp_socket_destroy(s->f1u_sock);
    s->f1u_sock = NULL;
}

void gnb_up_n3_close(void) {
    struct gnb_up_state *s = up_state();
    if (!s || !s->n3_sock) return;
    gtp_socket_destroy(s->n3_sock);
    s->n3_sock = NULL;
}

uint32_t gnb_up_teid_alloc(uint32_t ue_id, uint8_t drb_id) {
    return teid_alloc_local(ue_id, drb_id);
}

int gnb_up_teid_bind_remote(uint32_t local_teid, uint32_t remote_teid,
                            const char *peer_addr, uint16_t peer_port) {
    struct gnb_up_state *s = up_state();
    if (!s || !peer_addr || !peer_addr[0] || peer_port == 0u ||
        remote_teid == TEID_INVALID) return -EINVAL;
    struct teid_entry te;
    int rc = teid_lookup_local(local_teid, &te);
    if (rc != 0) return rc;
    /* drb_id 0 is the existing NG-U session-tunnel sentinel; radio DRBs
     * start at one. Supervise the path on the socket that carries it. */
    struct gtp_socket *sock = te.drb_id == 0u ? s->n3_sock : s->f1u_sock;
    if (s->gtpu_keepalive_enabled && !sock) return -ENOTCONN;
    struct sockaddr_in sa;
    memset(&sa, 0, sizeof(sa));
    sa.sin_family = AF_INET;
    sa.sin_port   = htons(peer_port);
    if (inet_pton(AF_INET, peer_addr, &sa.sin_addr) != 1) return -EINVAL;
    rc = teid_table_set_remote(local_teid, remote_teid, &sa);
    if (rc != 0) return rc;
    if (s->gtpu_keepalive_enabled) {
        rc = gtp_socket_keepalive_add_peer(sock, &sa);
        if (rc != 0 && rc != -EALREADY) return rc;
    }
    return 0;
}

int gnb_up_teid_set_qfi(uint32_t local_teid, uint8_t qfi) {
    return teid_table_set_qfi(local_teid, qfi);
}

int gnb_up_teid_release(uint32_t local_teid) {
    return teid_release(local_teid);
}

/* ───── Stats export ─────────────────────────────────────────────── */

#include "sdap_ent_table.h"

int gnb_up_stats_gtp(int which, uint64_t out[GNB_UP_GTP_STATS_FIELDS]) {
    if (!out) return -EINVAL;
    struct gnb_up_state *s = up_state();
    if (!s) return -EINVAL;
    struct gtp_socket *sk = NULL;
    if (which == 0) sk = s->f1u_sock;
    else if (which == 1) sk = s->n3_sock;
    else return -EINVAL;
    if (!sk) {
        for (uint32_t i = 0; i < GNB_UP_GTP_STATS_FIELDS; i++) out[i] = 0;
        return 0;
    }
    struct gtp_socket_stats st;
    gtp_socket_stats_get(sk, &st);
    out[0]  = st.rx_packets;
    out[1]  = st.rx_bytes;
    out[2]  = st.rx_gpdu;
    out[3]  = st.rx_echo_req;
    out[4]  = st.rx_echo_resp;
    out[5]  = st.rx_error_ind;
    out[6]  = st.rx_end_marker;
    out[7]  = st.rx_decode_err;
    out[8]  = st.rx_unknown_teid;
    out[9]  = st.tx_packets;
    out[10] = st.tx_bytes;
    return 0;
}

int gnb_up_stats_rohc_compressor(uint64_t out[GNB_UP_ROHC_STATS_FIELDS]) {
    if (!out) return -EINVAL;
    memset(out, 0, sizeof(uint64_t) * GNB_UP_ROHC_STATS_FIELDS);
    return -ENOTSUP;
}

int gnb_up_stats_rohc_decompressor(uint64_t out[GNB_UP_ROHC_STATS_FIELDS]) {
    if (!out) return -EINVAL;
    memset(out, 0, sizeof(uint64_t) * GNB_UP_ROHC_STATS_FIELDS);
    return -ENOTSUP;
}

int gnb_up_stats_sdap_reflective(uint32_t ue_id, uint32_t pdu_session_id,
                                 uint8_t *out_qfi, uint8_t *out_drb,
                                 uint32_t cap, uint32_t *out_count) {
    if (!out_qfi || !out_drb || !out_count) return -EINVAL;
    struct sdap_entity *e = sdap_ent_find(ue_id, pdu_session_id);
    if (!e) {
        *out_count = 0;
        return -ENOENT;
    }
    return sdap_reflective_snapshot(e, out_qfi, out_drb, cap, out_count);
}

int gnb_up_stats_dp(uint64_t out[GNB_UP_DP_STATS_FIELDS]) {
    if (!out) return -EINVAL;
    struct gnb_up_state *s = up_state();
    if (!s) {
        for (uint32_t i = 0; i < GNB_UP_DP_STATS_FIELDS; i++) out[i] = 0;
        return 0;
    }
    out[0] = atomic_load_explicit(&s->dp_dl_pdus, memory_order_relaxed);
    out[1] = atomic_load_explicit(&s->dp_ul_sdus, memory_order_relaxed);
    out[2] = atomic_load_explicit(&s->dp_ul_integrity_fail,
                                  memory_order_relaxed);
    return 0;
}
