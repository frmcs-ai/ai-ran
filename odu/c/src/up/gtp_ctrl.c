/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gtp_ctrl.c — Go-callable GTP-U F1-U lifecycle for the DU. It carries
 * NR user data as GTP-U G-PDUs (checked-in TS 29.281) over the per-DRB
 * TEID tunnels.
 *
 * The DU opens one GTP-U socket toward CU-UP. UL G-PDU records the
 * worker has assembled are sent through gtp_socket_send_gpdu against
 * the (ue, drb) TEID resolved from teid_table.
 */
#include "up_api.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_UP
#include "common/gnb_log.h"
#include "up_state.h"
#include "common/ring.h"
#include "gtp/gtp_socket.h"
#include "gtp/teid_table.h"
#include "l2_worker.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_si_store.h"
#include "nfapi/nfapi_counters.h"
#include "nfapi_io.h"
#include "rlc/rlc_ent_table.h"

#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <stdlib.h>
#include <string.h>

static void du_gpdu_handler(uint32_t teid, const struct sockaddr_in *peer,
                            const uint8_t *t_pdu, uint32_t t_pdu_len,
                            uint8_t qfi, uint8_t rqi, void *user_ctx) {
    (void)peer; (void)qfi; (void)rqi;
    struct gnb_up_state *s = (struct gnb_up_state *)user_ctx;
    if (!s || !s->f1u_rx_ring) return;
    uint8_t rec[6 + GNB_GTP_PACKET_CAPACITY_BYTES];
    if (t_pdu_len > sizeof(rec) - 6u) return;
    memcpy(rec, &teid, 4);
    uint16_t l = (uint16_t)t_pdu_len;
    memcpy(rec + 4, &l, 2);
    if (t_pdu_len && t_pdu) memcpy(rec + 6, t_pdu, t_pdu_len);
    (void)gnb_ring_enqueue(s->f1u_rx_ring, rec, 6u + t_pdu_len);
}

int gnb_up_f1u_open(const char *bind_addr, uint16_t bind_port) {
    struct gnb_up_state *s = up_state();
    if (!s || !bind_addr || !bind_addr[0] || bind_port == 0u) return -EINVAL;
    if (s->f1u_sock) return -EALREADY;
    if (!s->f1u_rx_ring) {
        s->f1u_rx_ring = gnb_ring_create(s->f1u_rx_ring_slots, 0);
        if (!s->f1u_rx_ring) return -ENOMEM;
    }
    /* Ensure the TEID table is initialised on first use — up_init.c
     * doesn't call teid_table_init() in the existing DU build. */
    static int teid_inited = 0;
    if (!teid_inited) {
        teid_table_init();
        teid_inited = 1;
    }
    s->f1u_sock = gtp_socket_create(bind_addr, bind_port,
                                    du_gpdu_handler, NULL, s);
    if (!s->f1u_sock) return -errno;
    if (s->gtp_keepalive_enabled) {
        int rc = gtp_socket_keepalive_start(
            s->f1u_sock, s->gtp_keepalive_poll_ms,
            s->gtp_keepalive_echo_period_ms,
            s->gtp_keepalive_miss_threshold, NULL, NULL);
        if (rc != 0) {
            gtp_socket_destroy(s->f1u_sock);
            s->f1u_sock = NULL;
            return rc;
        }
    }
    return 0;
}

void gnb_up_f1u_close(void) {
    struct gnb_up_state *s = up_state();
    if (!s) return;
    if (s->f1u_sock) {
        gtp_socket_destroy(s->f1u_sock);
        s->f1u_sock = NULL;
    }
    if (s->f1u_rx_ring) {
        gnb_ring_destroy(s->f1u_rx_ring);
        s->f1u_rx_ring = NULL;
    }
}

uint32_t gnb_up_teid_alloc(uint32_t ue_id, uint8_t drb_id) {
    return teid_alloc_local(ue_id, drb_id);
}

int gnb_up_teid_bind_remote(uint32_t local_teid, uint32_t remote_teid,
                            const char *peer_addr, uint16_t peer_port) {
    struct gnb_up_state *s = up_state();
    if (!s || !peer_addr || !peer_addr[0] || peer_port == 0u) return -EINVAL;
    if (s->gtp_keepalive_enabled && !s->f1u_sock) return -ENOTCONN;
    struct sockaddr_in sa;
    memset(&sa, 0, sizeof(sa));
    sa.sin_family = AF_INET;
    sa.sin_port   = htons(peer_port);
    if (inet_pton(AF_INET, peer_addr, &sa.sin_addr) != 1) return -EINVAL;
    int rc = teid_table_set_remote(local_teid, remote_teid, &sa);
    if (rc != 0) return rc;
    if (s->gtp_keepalive_enabled) {
        rc = gtp_socket_keepalive_add_peer(s->f1u_sock, &sa);
        if (rc != 0 && rc != -EALREADY) return rc;
    }
    return 0;
}

int gnb_up_teid_release(uint32_t local_teid) {
    return teid_release(local_teid);
}

int gnb_up_teid_release_ue_drb(uint32_t ue_id, uint8_t drb_id) {
    struct teid_entry te;
    int rc = teid_lookup_by_ue_drb(ue_id, drb_id, &te);
    if (rc != 0) return rc;
    return teid_release(te.local_teid);
}

/* ───── Stats export ─────────────────────────────────────────────── */

int gnb_up_stats_gtp(int which, uint64_t out[GNB_UP_GTP_STATS_FIELDS]) {
    if (!out) return -EINVAL;
    struct gnb_up_state *s = up_state();
    if (!s) return -EINVAL;
    if (which != 0) return -EINVAL;
    if (!s->f1u_sock) {
        for (uint32_t i = 0; i < GNB_UP_GTP_STATS_FIELDS; i++) out[i] = 0;
        return 0;
    }
    struct gtp_socket_stats st;
    gtp_socket_stats_get(s->f1u_sock, &st);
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

int gnb_up_stats_dp(uint64_t out[GNB_UP_DP_STATS_FIELDS]) {
    if (!out) return -EINVAL;
    for (uint32_t i = 0; i < GNB_UP_DP_STATS_FIELDS; i++) out[i] = 0;

    struct gnb_up_state *s = up_state();
    if (s && s->f1u_sock) {
        struct gtp_socket_stats st;
        gtp_socket_stats_get(s->f1u_sock, &st);
        out[DP_GTP_RX_GPDU]      = st.rx_gpdu;
        out[DP_GTP_RX_BYTES]     = st.rx_bytes;
        out[DP_GTP_TX_PACKETS]   = st.tx_packets;
        out[DP_GTP_TX_BYTES]     = st.tx_bytes;
        out[DP_GTP_DECODE_ERR]   = st.rx_decode_err;
        out[DP_GTP_UNKNOWN_TEID] = st.rx_unknown_teid;
        out[DP_GTP_END_MARKER]   = st.rx_end_marker;
    }

    out[DP_NFAPI_TIMING_LATE]  = nfapi_io_timing_late();
    out[DP_NFAPI_TIMING_EARLY] = nfapi_io_timing_early();
    out[DP_NFAPI_TIMING_K2]    = nfapi_io_timing_k2_viol();
    out[DP_NFAPI_BAD_NUE]      = nfapi_io_bad_n_ue();
    out[DP_NFAPI_DROP_UNKNOWN] = nfapi_io_drops_unknown_id();
    out[DP_NFAPI_EXTERNAL_TX_FAIL] = nfapi_io_external_tx_fail();

    out[DP_SCHED_UES]           = l2_worker_ues();
    out[DP_SCHED_UE_REJECTS]    = gnb_sched_ue_full_rejects();
    out[DP_SCHED_DROPS]         = l2_worker_sched_drops();
    out[DP_RLC_ENT_REJECTS]     = rlc_ent_full_rejects();
    out[DP_DL_SRB_TX]           = l2_worker_dl_srb_tx();
    out[DP_BCCH_TX]             = l2_worker_bcch_tx();
    out[DP_SI_NO_PAYLOAD]       = gnb_si_pending_no_payload();
    out[DP_TX_RING_DROPS]       = l2_worker_tx_ring_drops();
    out[DP_ULOUT_RING_DROPS]    = l2_worker_ulout_ring_drops();
    out[DP_UL_RLC_PUSH_FAIL]    = l2_worker_ul_rlc_push_fail();
    out[DP_DDDS_SEND_FAIL]      = l2_worker_ddds_send_fail();
    return 0;
}
