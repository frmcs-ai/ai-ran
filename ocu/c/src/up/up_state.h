/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * up_state.h — CU-UP process-level singletons.
 *
 * Scope: PDCP + SDAP + GTP-U (F1-U toward DU + N3 toward UPF). RRC
 * + MAC + RLC live elsewhere (RRC in CU-CP, MAC/RLC in DU).
 */
#ifndef OCU_UP_STATE_H
#define OCU_UP_STATE_H

#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include "common/ring.h"

struct gtp_socket;

struct gnb_up_state {
    gnb_ring_t *cmd_ring;       /* Go -> cp_ipc */
    gnb_ring_t *event_ring;     /* cp_ipc -> Go (eventfd) */
    gnb_ring_t *dl_in_ring;     /* cp_ipc -> l2_worker (DL SDU from NGAP/N3) */
    gnb_ring_t *ul_out_ring;    /* l2_worker -> cp_ipc (UL SDU after PDCP/SDAP) */
    gnb_ring_t *f1u_rx_ring;    /* gtp_socket(F1U) -> l2_worker (UL G-PDU from DU) */
    gnb_ring_t *n3_rx_ring;     /* gtp_socket(N3) -> l2_worker (DL G-PDU from UPF) */

    /* One local record envelope is shared by all in-process rings. The
     * scratch buffers are allocated during init so allocation failure is
     * synchronous rather than appearing after worker launch. */
    uint32_t ring_slot_bytes;
    uint32_t max_user_plane_sdu_bytes;
    uint32_t l2_delivery_batch;
    uint32_t l2_idle_nanoseconds;
    uint32_t gtpu_datagram_bytes;
    uint32_t sdap_max_drbs_per_session;
    uint8_t *cp_ipc_buf;
    uint8_t *l2_buf;
    uint8_t *l2_out_buf;

    /* GTP-U sockets: F1-U on bind port 2152 (toward DU); N3 on a
     * separate port (toward UPF). Either may be NULL if disabled. */
    struct gtp_socket *f1u_sock;
    struct gtp_socket *n3_sock;

    /* Explicit local GTP-U path-supervision policy copied from the
     * validated public configuration before either socket opens. */
    uint8_t  gtpu_keepalive_enabled;
    uint32_t gtpu_keepalive_poll_ms;
    uint32_t gtpu_keepalive_echo_period_ms;
    uint32_t gtpu_keepalive_miss_threshold;
    uint32_t gtpu_keepalive_max_peers;

    pthread_t   cp_ipc_thread;
    _Atomic int cp_ipc_stop;
    _Atomic int cp_ipc_spawned;

    pthread_t   l2_worker_thread;
    _Atomic int l2_worker_stop;
    _Atomic int l2_worker_spawned;

    /* Data-path counters (l2_worker). dp_dl_pdus: DL PDCP Data PDUs
     * sent on F1-U; dp_ul_sdus: UL SDUs recovered + delivered;
     * dp_ul_integrity_fail: UL PDUs dropped on PDCP MAC-I failure
     * (TS 38.323 §5.9).
     *
     * TS 38.323 5.9: "The integrity protection function includes
     * both integrity protection and integrity verification and is
     * performed in PDCP, if configured."
      */
    _Atomic uint64_t dp_dl_pdus;
    _Atomic uint64_t dp_ul_sdus;
    _Atomic uint64_t dp_ul_integrity_fail;
    /* N3 DL G-PDUs dropped because the carried QFI matched no radio DRB
     * for the UE (TS 37.324 §5.2.2 QoS-flow -> DRB mapping absent). */
    _Atomic uint64_t dp_dl_no_drb;
    /* NR-U DL sequence number for F1-U DL User Data frames (TS 38.425
     * §5.5.3.4). Monotonic across the CU-UP; the DU uses it only for
     * Delivery Status reporting, so a shared 24-bit counter suffices for
     * the single-DRB bring-up. */
    _Atomic uint32_t dl_nru_sn;
};

struct gnb_up_state *up_state(void);
void up_state_set(struct gnb_up_state *s);

#endif /* OCU_UP_STATE_H */
