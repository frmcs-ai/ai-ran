/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * up_state.h — libgnbup process-level singletons.
 *
 * The gnb_up_* API in up_api.h is intentionally stateless from the
 * caller's perspective — all state lives here, in a single struct
 * owned by up_init.c and reachable by the CP-IPC worker.
 */
#ifndef GNB_UP_STATE_H
#define GNB_UP_STATE_H

#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include "common/ring.h"
#include "gnb_cell.h"

struct gnb_up_state {
    gnb_ring_t *cmd_ring;      /* CP -> UP  (Go -> cp_ipc)                */
    gnb_ring_t *event_ring;    /* UP -> CP  (cp_ipc -> Go; eventfd)       */
    gnb_ring_t *l2_in_ring;    /* cp_ipc  -> l2_worker (one ordered stream: DL SDUs, UL TBs, UE control) */
    gnb_ring_t *l2_out_ring;   /* l2_worker -> cp_ipc (UL SDUs)           */
    gnb_ring_t *tx_ring;       /* l2_worker -> nfapi_io                   */
    gnb_ring_t *rx_ring;       /* nfapi_io  -> cp_ipc                     */
    gnb_ring_t *ra_ring;       /* cp_ipc    -> l2_worker (RACH.ind -> RAR)*/

    pthread_t   cp_ipc_thread;
    _Atomic int cp_ipc_stop;
    _Atomic int cp_ipc_spawned;   /* set by launch_workers after pthread_create */

    pthread_t   l2_worker_thread;
    _Atomic int l2_worker_stop;
    _Atomic int l2_worker_spawned;

    pthread_t   nfapi_io_thread;
    _Atomic int nfapi_io_stop;
    _Atomic int nfapi_io_spawned;

    /* Optional F1-U GTP-U socket toward CU-UP. NULL until
     * gnb_up_f1u_open is called. f1u_rx_ring receives decoded
     * UL G-PDU records [4B teid][2B sdu_len][sdu...]. */
    struct gtp_socket *f1u_sock;
    gnb_ring_t        *f1u_rx_ring;
    uint32_t           f1u_rx_ring_slots;

    /* Host-runtime policy copied from gnb_up_config_t. These are local
     * deployment choices, not protocol values. */
    uint16_t          l2_max_catchup_slots;
    uint32_t          worker_idle_sleep_us;
    uint32_t          shutdown_drain_timeout_ms;
    uint32_t          shutdown_drain_poll_us;
    uint32_t          f1u_ddds_period_ms;
    uint32_t          f1u_desired_buffer_bytes;
    uint32_t          ra_load_window_ms;
    uint16_t          oai_stats_log_period_frames;
    uint32_t          emit_timing_log_every_errors;
    uint8_t           gtp_keepalive_enabled;
    uint32_t          gtp_keepalive_poll_ms;
    uint32_t          gtp_keepalive_echo_period_ms;
    uint32_t          gtp_keepalive_miss_threshold;

    /* External nFAPI P7 transport (SCF 222.10 §4.2). When
     * nfapi_external is set the nFAPI I/O thread forwards tx_ring
     * frames to the configured PNF over UDP (nfapi_udp), and a recv
     * thread feeds inbound indications onto rx_ring.
     * NULL / 0 until gnb_up_nfapi_udp_open (driven by init config). */
    struct nfapi_udp *nfapi_udp;
    _Atomic int       nfapi_external;
    uint16_t          nfapi_phy_id;
    uint16_t          nfapi_dl_lead_slots;

    /* oai-pnf peer profile (docs/oai-pnf-profile-design.md §3).
     * When set: egress frames are wrapped 8B->18B OAI header (with
     * sequence + CRC-32 checksum), ingress frames are verified and
     * unwrapped, TIMING_INFO (0x0182) is counted and dropped, and
     * SLOT.indication (0x82) records {sfn u16, slot u16} are pushed
     * onto slot_ring — the L2 worker's external slot clock. */
    _Atomic int       nfapi_oai_profile;
    gnb_ring_t       *slot_ring;      /* nfapi rx -> l2_worker ticks   */
    /* Latest SLOT.indication, published by the nfapi RX thread and read
     * by the L2 worker each pass: bit31 = valid, bits 25..16 = sfn,
     * bits 4..0 = slot. The PHY's CURRENT slot is shared state — reading
     * it here keeps the MAC's clock staleness bounded by one UDP receive
     * instead of the slot_ring queue depth (which grows whenever a
     * faster-than-real-time PHY outruns the MAC pass rate). */
    _Atomic uint32_t  nfapi_last_slot;
    /* Operational liveness of the configured OAI slot-clock peer, not an
     * SCF timing/conformance verdict. Monotonic host time avoids NTP jumps. */
    _Atomic uint64_t  nfapi_slot_rx_count;
    _Atomic uint64_t  nfapi_slot_rx_mono_ns;
    _Atomic uint32_t  nfapi_oai_txseq;    /* egress sequence counter   */
    _Atomic uint64_t  nfapi_oai_timing_rx;/* TIMING_INFO frames seen   */
    _Atomic uint64_t  nfapi_oai_bad_rx;   /* checksum/format drops     */

    /* Active-cell radio parameters (gnb_cell.h) — the DU's cell
     * config, driving the scheduler + PDU encoders + CONFIG.request.
     * Populated by gnb_up_cell_config; `.valid` gates use. */
    struct gnb_cell_params cell;
};

/* Singleton accessor. Returns NULL if gnb_up_init has not been
 * called. */
struct gnb_up_state *up_state(void);

/* Set/clear at init/shutdown — used by up_init.c only. */
void up_state_set(struct gnb_up_state *s);

#endif /* GNB_UP_STATE_H */
