/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * up_init.c — liboduup lifecycle.
 *
 * ODU scope: L2 only (MAC + RLC + sched + nFAPI P7). Local TS 37.324
 * V19.0.0 clause 4.2.2 places one SDAP entity per PDU session at the
 * node hosting SDAP, while local TS 38.425 V19.1.0 clause 4.1 makes the
 * O-DU the F1-U corresponding node. Therefore PDCP/SDAP/RRC terminate in
 * the CU and no lifecycle command for those layers enters this binary.
 */
#include "up_api.h"
#include "plan/plan.h"
#include "sched/gnb_cell_store.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_UP
#include "common/gnb_log.h"
#include "up_state.h"
#include "cp_ipc.h"
#include "common/cmds.h"
#include "common/ring.h"
#include "common/ue_table.h"
#include "nfapi_io.h"
#include "nfapi/nfapi_counters.h"
#include "nfapi/nfapi_p7.h"
#include "nfapi/nfapi_udp.h"
#include "sched/gnb_si_store.h"
#include "gtp/gtp_socket.h"
#include "l2_worker.h"
#include "plan/plan.h"
#include "rlc/rlc_ent_table.h"
#include "gnb_cell.h"

#include <errno.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>
#include "rlc/rlc_entity.h"
#include "rlc/rlc_um_entity.h"

/* ----- singleton ------------------------------------------------ */

static struct gnb_up_state *g_state = NULL;

struct gnb_up_state *up_state(void) { return g_state; }
void up_state_set(struct gnb_up_state *s) { g_state = s; }
/* Local implementation bounds for host-runtime deployment policy. They
 * protect arithmetic and prevent a malformed configuration from creating
 * an effectively unbounded worker delay; no on-air specification assigns
 * these values. */
#define HOST_IDLE_SLEEP_US_MAX       1000000u
#define HOST_DRAIN_TIMEOUT_MS_MAX      60000u
#define HOST_DRAIN_POLL_US_MAX       1000000u
#define HOST_L2_CATCHUP_SLOTS_MAX       1024u
#define HOST_F1U_DDDS_PERIOD_MS_MAX     60000u
#define HOST_OAI_STATS_PERIOD_FRAMES_MAX 1024u
#define HOST_GTP_KEEPALIVE_POLL_MS_MAX  60000u
#define HOST_GTP_KEEPALIVE_ECHO_MS_MAX  86400000u
#define HOST_GTP_KEEPALIVE_MISSES_MAX   255u



/* ----- public API ----------------------------------------------- */

int gnb_up_init(const gnb_up_config_t *cfg) {
    if (g_state) return -EALREADY;

    if (!cfg || cfg->max_ues == 0u || cfg->max_ues > GNB_MAX_UES ||
        cfg->harq_processes == 0u || cfg->harq_processes > GNB_HARQ_DEPTH ||
        cfg->ra_load_window_ms == 0u ||
        cfg->cmd_ring_slots == 0u || cfg->event_ring_slots == 0u ||
        (cfg->cmd_ring_slots & (cfg->cmd_ring_slots - 1u)) ||
        (cfg->event_ring_slots & (cfg->event_ring_slots - 1u)) ||
        cfg->nfapi_phy_id == 0u || cfg->nfapi_internal_mu > 4u ||
        cfg->nfapi_phy_supports_srs > 1u ||
        cfg->nfapi_phy_supports_csi_rs > 1u ||
        cfg->nfapi_phy_supports_pucch > 1u ||
        cfg->nfapi_phy_supports_uci_on_pusch > 1u ||
        cfg->nfapi_phy_supports_prs > 1u ||
        cfg->oai_stats_log_period_frames > HOST_OAI_STATS_PERIOD_FRAMES_MAX ||
        cfg->nfapi_timing_window == 0u ||
        cfg->nfapi_slot_advance == 0u ||
        cfg->nfapi_slot_advance >= cfg->nfapi_timing_window ||
        cfg->nfapi_internal_ul_k2_min > cfg->nfapi_timing_window ||
        (!cfg->nfapi_external && cfg->nfapi_internal_pending_entries == 0u) ||
        (cfg->nfapi_external && cfg->nfapi_internal_pending_entries != 0u) ||
        cfg->f1u_rx_ring_slots == 0u ||
        (cfg->f1u_rx_ring_slots & (cfg->f1u_rx_ring_slots - 1u)) ||
        cfg->l2_max_catchup_slots == 0u ||
        cfg->l2_max_catchup_slots > HOST_L2_CATCHUP_SLOTS_MAX ||
        cfg->worker_idle_sleep_us == 0u ||
        cfg->worker_idle_sleep_us > HOST_IDLE_SLEEP_US_MAX ||
        cfg->shutdown_drain_timeout_ms == 0u ||
        cfg->shutdown_drain_timeout_ms > HOST_DRAIN_TIMEOUT_MS_MAX ||
        cfg->shutdown_drain_poll_us == 0u ||
        cfg->shutdown_drain_poll_us > HOST_DRAIN_POLL_US_MAX ||
        cfg->shutdown_drain_poll_us >
            (uint64_t)cfg->shutdown_drain_timeout_ms * 1000u ||
        cfg->f1u_ddds_period_ms == 0u ||
        cfg->f1u_ddds_period_ms > HOST_F1U_DDDS_PERIOD_MS_MAX ||
        cfg->f1u_desired_buffer_bytes == 0u ||
        cfg->gtp_keepalive_enabled > 1u ||
        (cfg->gtp_keepalive_enabled &&
         (cfg->gtp_keepalive_poll_ms == 0u ||
          cfg->gtp_keepalive_poll_ms > HOST_GTP_KEEPALIVE_POLL_MS_MAX ||
          cfg->gtp_keepalive_echo_period_ms < GTP_ECHO_MIN_INTERVAL_MS ||
          cfg->gtp_keepalive_echo_period_ms > HOST_GTP_KEEPALIVE_ECHO_MS_MAX ||
          cfg->gtp_keepalive_miss_threshold == 0u ||
          cfg->gtp_keepalive_miss_threshold > HOST_GTP_KEEPALIVE_MISSES_MAX)) ||
        (!cfg->gtp_keepalive_enabled &&
         (cfg->gtp_keepalive_poll_ms != 0u ||
          cfg->gtp_keepalive_echo_period_ms != 0u ||
          cfg->gtp_keepalive_miss_threshold != 0u))) return -EINVAL;

    /* The scheduler's capacity, through its interface (plan.h): the UE and
     * HARQ process counts are fixed once, before the first plan exists. */
    if (plan_capacity_set(cfg->max_ues, cfg->harq_processes) != 0)
        return -ERANGE;

    uint32_t cmd_slots = cfg->cmd_ring_slots;
    uint32_t event_slots = cfg->event_ring_slots;

    struct gnb_up_state *s = calloc(1, sizeof(*s));
    if (!s) return -ENOMEM;
    s->f1u_rx_ring_slots = cfg->f1u_rx_ring_slots;
    s->l2_max_catchup_slots = cfg->l2_max_catchup_slots;
    s->worker_idle_sleep_us = cfg->worker_idle_sleep_us;
    s->shutdown_drain_timeout_ms = cfg->shutdown_drain_timeout_ms;
    s->shutdown_drain_poll_us = cfg->shutdown_drain_poll_us;
    s->f1u_ddds_period_ms = cfg->f1u_ddds_period_ms;
    s->f1u_desired_buffer_bytes = cfg->f1u_desired_buffer_bytes;
    s->ra_load_window_ms = cfg->ra_load_window_ms;
    s->oai_stats_log_period_frames = cfg->oai_stats_log_period_frames;
    s->emit_timing_log_every_errors = cfg->emit_timing_log_every_errors;
    s->gtp_keepalive_enabled = cfg->gtp_keepalive_enabled;
    s->gtp_keepalive_poll_ms = cfg->gtp_keepalive_poll_ms;
    s->gtp_keepalive_echo_period_ms = cfg->gtp_keepalive_echo_period_ms;
    s->gtp_keepalive_miss_threshold = cfg->gtp_keepalive_miss_threshold;

    s->cmd_ring     = gnb_ring_create(cmd_slots,   /*with_notify=*/0);
    s->event_ring   = gnb_ring_create(event_slots, /*with_notify=*/1);
    s->l2_in_ring   = gnb_ring_create(event_slots, /*with_notify=*/0);
    s->l2_out_ring  = gnb_ring_create(event_slots, /*with_notify=*/0);
    s->tx_ring      = gnb_ring_create(event_slots, /*with_notify=*/0);
    s->rx_ring      = gnb_ring_create(event_slots, /*with_notify=*/0);
    s->ra_ring      = gnb_ring_create(event_slots, /*with_notify=*/0);
    if (!s->cmd_ring || !s->event_ring || !s->l2_in_ring || !s->l2_out_ring ||
        !s->tx_ring  || !s->rx_ring || !s->ra_ring) {
        gnb_ring_destroy(s->cmd_ring);
        gnb_ring_destroy(s->event_ring);
        gnb_ring_destroy(s->l2_in_ring);
        gnb_ring_destroy(s->l2_out_ring);
        gnb_ring_destroy(s->tx_ring);
        gnb_ring_destroy(s->rx_ring);
        gnb_ring_destroy(s->ra_ring);
        free(s);
        return -ENOMEM;
    }

    ue_table_init();
    rlc_ent_init();
    l2_worker_reset();

    g_state = s;

    /* No cell is active until a complete SMO/local configuration passes
     * the C boundary validation in gnb_up_cell_config(). */
    gnb_cell_params_reset(&s->cell);
    s->nfapi_phy_id = cfg->nfapi_phy_id;
    s->nfapi_dl_lead_slots = cfg->nfapi_slot_advance;

    /* SCF 222.10.00 section 2.2.1.2 defines the receive timing window;
     * the configured window, numerology and K2 floor are passed intact. */
    const struct nfapi_timing_cfg internal_timing = {
        .mu = cfg->nfapi_internal_mu,
        .ahead_max = cfg->nfapi_timing_window,
        .ul_k2_min = cfg->nfapi_internal_ul_k2_min,
    };
    l2_oai_set_phy_caps(cfg->nfapi_phy_supports_srs,
                        cfg->nfapi_phy_supports_csi_rs,
                        cfg->nfapi_phy_supports_pucch,
                        cfg->nfapi_phy_supports_uci_on_pusch,
                        cfg->nfapi_phy_supports_dfts_ofdm,
                        cfg->nfapi_phy_pusch_max_ptrs_ports,
                        cfg->nfapi_phy_supports_prs);

    if (!cfg->nfapi_external) {
        int rc = nfapi_io_internal_configure(
            &internal_timing, cfg->nfapi_internal_pending_entries);
        if (rc != 0) {
            gnb_up_shutdown();
            return rc;
        }
    }

    /* oai-pnf peer profile: must be armed BEFORE the UDP transport
     * opens — its rx thread reads the flag and slot_ring from the
     * first datagram. slot_ring carries {sfn u16, slot u16} ticks
     * from the PNF's SLOT.indication to the L2 worker. */
    if (cfg->nfapi_oai_profile) {
        if (cfg->nfapi_slot_ring_slots == 0u ||
            (cfg->nfapi_slot_ring_slots & (cfg->nfapi_slot_ring_slots - 1u))) {
            gnb_up_shutdown();
            return -EINVAL;
        }
        s->slot_ring = gnb_ring_create(cfg->nfapi_slot_ring_slots, /*with_notify=*/0);
        if (!s->slot_ring) {
            gnb_up_shutdown();
            return -ENOMEM;
        }
        /* Deployment timing is mandatory for the OAI-PNF profile. */
        if (l2_set_slot_timing(cfg->nfapi_slot_advance,
                               cfg->nfapi_timing_window) != 0) {
            gnb_up_shutdown();
            return -EINVAL;
        }
        atomic_store_explicit(&s->nfapi_oai_profile, 1,
                              memory_order_release);
    }

    /* External nFAPI P7 transport: bridge tx_ring/rx_ring to the
     * configured PHY/PNF over UDP. It is opened before any worker so
     * the selected mode is fixed from the first dispatch. Failure aborts
     * initialisation; external mode never activates the internal PHY. */
    if (cfg->nfapi_external) {
        int rc = gnb_up_nfapi_udp_open(s, cfg->nfapi_bind_addr,
                                       cfg->nfapi_bind_port,
                                       cfg->nfapi_peer_addr,
                                       cfg->nfapi_peer_port);
        if (rc != 0) {
            gnb_up_shutdown();
            return rc;
        }
    }

    return 0;
}

int gnb_up_launch_workers(void) {
    struct gnb_up_state *s = g_state;
    if (!s) return -EINVAL;
    if (atomic_load_explicit(&s->cp_ipc_spawned, memory_order_acquire)) {
        return -EALREADY;
    }

    int rc = pthread_create(&s->cp_ipc_thread, NULL, cp_ipc_loop, s);
    if (rc != 0) return -rc;
    atomic_store_explicit(&s->cp_ipc_spawned, 1, memory_order_release);

    rc = pthread_create(&s->l2_worker_thread, NULL, l2_worker_loop, s);
    if (rc != 0) {
        struct cmd_shutdown c = { .cmd_type = CMD_SHUTDOWN };
        (void)gnb_ring_enqueue(s->cmd_ring, &c, sizeof(c));
        atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
        pthread_join(s->cp_ipc_thread, NULL);
        atomic_store_explicit(&s->cp_ipc_spawned, 0, memory_order_release);
        return -rc;
    }
    atomic_store_explicit(&s->l2_worker_spawned, 1, memory_order_release);

    rc = pthread_create(&s->nfapi_io_thread, NULL, nfapi_io_loop, s);
    if (rc != 0) {
        atomic_store_explicit(&s->l2_worker_stop, 1, memory_order_release);
        pthread_join(s->l2_worker_thread, NULL);
        atomic_store_explicit(&s->l2_worker_spawned, 0, memory_order_release);
        struct cmd_shutdown c = { .cmd_type = CMD_SHUTDOWN };
        (void)gnb_ring_enqueue(s->cmd_ring, &c, sizeof(c));
        atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
        pthread_join(s->cp_ipc_thread, NULL);
        atomic_store_explicit(&s->cp_ipc_spawned, 0, memory_order_release);
        return -rc;
    }
    atomic_store_explicit(&s->nfapi_io_spawned, 1, memory_order_release);
    return 0;
}

/* Bounded wait for a set of rings to drain before stopping their
 * consumer — graceful shutdown instead of stranding queued work.
 * Timeout and poll cadence are explicit local deployment policy and
 * were validated at initialization. */
static void drain_wait(const struct gnb_up_state *s,
                       gnb_ring_t *const *rings, uint32_t n_rings)
{
    const uint64_t limit_us =
        (uint64_t)s->shutdown_drain_timeout_ms * 1000u;
    const uint32_t poll_us = s->shutdown_drain_poll_us;
    const struct timespec tick = {
        .tv_sec = (time_t)(poll_us / 1000000u),
        .tv_nsec = (long)(poll_us % 1000000u) * 1000L
    };
    for (uint64_t waited_us = 0; waited_us < limit_us;
         waited_us += poll_us) {
        int busy = 0;
        for (uint32_t i = 0; i < n_rings; i++) {
            if (rings[i] && gnb_ring_has_data(rings[i])) { busy = 1; break; }
        }
        if (!busy) return;
        nanosleep(&tick, NULL);
    }
}

void gnb_up_shutdown(void) {
    struct gnb_up_state *s = g_state;
    if (!s) return;

    /* Stop the external nFAPI transport first: clears nfapi_external
     * (so any residual tx_ring drain reverts to the stub) and joins the
     * UDP recv thread before the rings it feeds are torn down. */
    gnb_up_nfapi_udp_close(s);

    /* Stop order follows the data flow — CP intake first, then L2,
     * then nFAPI I/O — with a bounded drain ahead of each join so
     * in-flight work completes instead of being stranded in a ring
     * whose consumer is already gone. */
    if (atomic_load_explicit(&s->cp_ipc_spawned, memory_order_acquire)) {
        struct cmd_shutdown c = { .cmd_type = CMD_SHUTDOWN };
        (void)gnb_ring_enqueue(s->cmd_ring, &c, sizeof(c));
        atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
        pthread_join(s->cp_ipc_thread, NULL);
    }
    if (atomic_load_explicit(&s->l2_worker_spawned, memory_order_acquire)) {
        gnb_ring_t *const l2_in[] = { s->l2_in_ring };
        drain_wait(s, l2_in, 1);
        atomic_store_explicit(&s->l2_worker_stop, 1, memory_order_release);
        pthread_join(s->l2_worker_thread, NULL);
    }
    if (atomic_load_explicit(&s->nfapi_io_spawned, memory_order_acquire)) {
        gnb_ring_t *const tx[] = { s->tx_ring };
        drain_wait(s, tx, 1);
        atomic_store_explicit(&s->nfapi_io_stop, 1, memory_order_release);
        pthread_join(s->nfapi_io_thread, NULL);
    }

    nfapi_io_internal_cleanup();

    rlc_ent_shutdown();
    ue_table_shutdown();

    gnb_ring_destroy(s->cmd_ring);
    gnb_ring_destroy(s->event_ring);
    gnb_ring_destroy(s->l2_in_ring);
    gnb_ring_destroy(s->l2_out_ring);
    gnb_ring_destroy(s->tx_ring);
    gnb_ring_destroy(s->rx_ring);
    gnb_ring_destroy(s->ra_ring);
    gnb_ring_destroy(s->slot_ring);
    free(s);
    g_state = NULL;
}

int gnb_up_event_fd(void) {
    return g_state ? gnb_ring_notify_fd(g_state->event_ring) : -1;
}

int gnb_up_event_drain(void *buf, uint32_t bufsz, uint32_t *out_len) {
    if (!g_state) return -1;
    return gnb_ring_dequeue(g_state->event_ring, buf, bufsz, out_len);
}

int gnb_up_ping(uint32_t nonce) {
    if (!g_state) return -EINVAL;
    struct cmd_ping c = { .cmd_type = CMD_PING, .nonce = nonce };
    return gnb_ring_enqueue(g_state->cmd_ring, &c, sizeof(c));
}

/* A lifecycle command (UE context, MAC and RLC entity establishment and
 * release, a logical channel's QoS, an SRB PDU) must not be lost to a
 * ring the data path has filled: the UE's record would outlive it. The
 * producer waits for room, as long as the consumer is given to drain the
 * ring at shutdown (shutdown_drain_timeout_ms, polled every
 * shutdown_drain_poll_us); data SDUs keep the immediate refusal, which
 * their callers count as a drop. */
static int cmd_enqueue_control(const void *data, uint32_t len)
{
    const uint64_t budget_us = (uint64_t)g_state->shutdown_drain_timeout_ms * 1000u;
    const uint64_t poll_us = g_state->shutdown_drain_poll_us;
    for (uint64_t waited = 0;; waited += poll_us) {
        const int rc = gnb_ring_enqueue(g_state->cmd_ring, data, len);
        if (rc != -1 || waited >= budget_us) return rc;
        struct timespec ts = { (time_t)(poll_us / 1000000u), (long)((poll_us % 1000000u) * 1000u) };
        nanosleep(&ts, NULL);
    }
}

static int rlc_lifecycle_enqueue(uint32_t ue_id, uint8_t lcid, uint32_t cmd,
                                 uint8_t mode, uint8_t sn_size,
                                 uint32_t tr, uint32_t tpr, uint32_t tsp,
                                 uint32_t poll_pdu, uint32_t poll_byte,
                                 uint32_t max_retx)
{
    if (!g_state) return -EINVAL;
    struct cmd_rlc_lifecycle c = {
        .cmd_type              = cmd,
        .ue_id                 = ue_id,
        .lcid                  = lcid,
        .mode                  = mode,
        .sn_size               = sn_size,
        .t_reassembly_ms       = tr,
        .t_poll_retransmit_ms  = tpr,
        .t_status_prohibit_ms  = tsp,
        .poll_pdu              = poll_pdu,
        .poll_byte             = poll_byte,
        .max_retx_threshold    = max_retx,
    };
    return cmd_enqueue_control(&c, sizeof(c));
}

int gnb_up_rlc_establish(uint32_t ue_id, uint8_t lcid, uint8_t mode,
                         uint8_t sn_size, uint32_t t_reassembly_ms,
                         uint32_t t_poll_retransmit_ms,
                         uint32_t t_status_prohibit_ms,
                         uint32_t poll_pdu, uint32_t poll_byte,
                         uint32_t max_retx_threshold)
{
    return rlc_lifecycle_enqueue(ue_id, lcid, CMD_RLC_ESTABLISH,
                                 mode, sn_size, t_reassembly_ms,
                                 t_poll_retransmit_ms, t_status_prohibit_ms,
                                 poll_pdu, poll_byte, max_retx_threshold);
}
int gnb_up_rlc_reestablish(uint32_t ue_id, uint8_t lcid) {
    return rlc_lifecycle_enqueue(ue_id, lcid, CMD_RLC_REESTABLISH,
                                 0, 0, 0, 0, 0, 0, 0, 0);
}
int gnb_up_rlc_release(uint32_t ue_id, uint8_t lcid) {
    return rlc_lifecycle_enqueue(ue_id, lcid, CMD_RLC_RELEASE,
                                 0, 0, 0, 0, 0, 0, 0, 0);
}

static int mac_lifecycle_enqueue(uint32_t cmd, uint32_t ue_id, uint16_t c_rnti) {
    if (!g_state) return -EINVAL;
    struct cmd_mac_lifecycle c = {
        .cmd_type = cmd, .ue_id = ue_id, .c_rnti = c_rnti,
    };
    return cmd_enqueue_control(&c, sizeof(c));
}
int gnb_up_mac_establish(uint32_t ue_id, uint16_t c_rnti) {
    return mac_lifecycle_enqueue(CMD_MAC_ESTABLISH, ue_id, c_rnti);
}
int gnb_up_mac_reset(uint32_t ue_id) {
    return mac_lifecycle_enqueue(CMD_MAC_RESET, ue_id, 0);
}
int gnb_up_mac_release(uint32_t ue_id) {
    return mac_lifecycle_enqueue(CMD_MAC_RELEASE, ue_id, 0);
}

int gnb_up_ue_context_setup(uint32_t ue_id, const void *cfg, size_t cfg_len) {
    if (!g_state) return -EINVAL;
    if (cfg_len > GNB_UE_CFG_CAPACITY_BYTES) return -E2BIG;

    uint8_t buf[sizeof(struct cmd_ue_setup_hdr) + GNB_UE_CFG_CAPACITY_BYTES];
    struct cmd_ue_setup_hdr *h = (struct cmd_ue_setup_hdr *)buf;
    h->cmd_type = CMD_UE_CONTEXT_SETUP;
    h->ue_id    = ue_id;
    h->cfg_len  = (uint32_t)cfg_len;
    if (cfg_len && cfg) memcpy(buf + sizeof(*h), cfg, cfg_len);
    uint32_t total = (uint32_t)(sizeof(*h) + cfg_len);
    return cmd_enqueue_control(buf, total);
}

int gnb_up_ue_context_modify(uint32_t u, const void *p, size_t n)
    { (void)u; (void)p; (void)n; return -ENOSYS; }

int gnb_up_ue_context_release(uint32_t ue_id) {
    if (!g_state) return -EINVAL;
    struct cmd_ue_release c = {
        .cmd_type = CMD_UE_CONTEXT_RELEASE,
        .ue_id    = ue_id,
    };
    return cmd_enqueue_control(&c, sizeof(c));
}

int gnb_up_nfapi_tx(const void *frame, size_t frame_len) {
    if (!g_state) return -EINVAL;
    if (!frame || frame_len < NFAPI_HDR_LEN) {
        nfapi_io_count_bad_header();
        return -EINVAL;
    }
    if (frame_len > GNB_RING_SLOT_CAPACITY_BYTES)
        return -EINVAL;

    uint8_t buf[sizeof(struct cmd_nfapi_tx_hdr) + GNB_RING_SLOT_CAPACITY_BYTES];
    struct cmd_nfapi_tx_hdr *h = (struct cmd_nfapi_tx_hdr *)buf;
    h->cmd_type = CMD_NFAPI_TX;
    h->body_len = (uint32_t)frame_len;
    memcpy(buf + sizeof(*h), frame, frame_len);
    uint32_t total = (uint32_t)(sizeof(*h) + frame_len);
    return gnb_ring_enqueue(g_state->cmd_ring, buf, total);
}

int gnb_up_dl_sdu(uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                  const void *sdu, size_t sdu_len) {
    if (!g_state) return -EINVAL;
    if (sdu_len > 2000) return -E2BIG;

    uint8_t buf[sizeof(struct cmd_dl_sdu_hdr) + 2000];
    struct cmd_dl_sdu_hdr *h = (struct cmd_dl_sdu_hdr *)buf;
    h->cmd_type = CMD_DL_SDU;
    h->ue_id    = ue_id;
    h->drb_id   = drb_id;
    h->lcid     = lcid;
    h->sdu_len  = (uint16_t)sdu_len;
    if (sdu_len && sdu) memcpy(buf + sizeof(*h), sdu, sdu_len);
    uint32_t total = (uint32_t)(sizeof(*h) + sdu_len);
    return gnb_ring_enqueue(g_state->cmd_ring, buf, total);
}

int gnb_up_inject_ul_tb(uint32_t ue_id, uint8_t drb_id,
                        const void *tb, size_t tb_len) {
    if (!g_state) return -EINVAL;
    if (tb_len > 2000) return -E2BIG;

    uint8_t buf[sizeof(struct cmd_inject_ul_tb_hdr) + 2000];
    struct cmd_inject_ul_tb_hdr *h = (struct cmd_inject_ul_tb_hdr *)buf;
    h->cmd_type = CMD_INJECT_UL_TB;
    h->ue_id    = ue_id;
    h->drb_id   = drb_id;
    h->reserved = 0;
    h->tb_len   = (uint16_t)tb_len;
    if (tb_len && tb) memcpy(buf + sizeof(*h), tb, tb_len);
    uint32_t total = (uint32_t)(sizeof(*h) + tb_len);
    return gnb_ring_enqueue(g_state->cmd_ring, buf, total);
}

/* Synchronous SRB (DCCH) uplink RLC-AM reassembly, callable directly
 * from the CP (Go bridge) thread — NOT via the cmd_ring/l2_worker
 * pipeline. The oai-pnf profile's UL arrives already MAC-demuxed on the
 * Go side (RX_Data.ind → MACPDUParse), so the cleanest place to run the
 * per-(UE,LCID) AM entity is right there: push the AMD PDU, recover the
 * reassembled RRC container (AMD header stripped), and, per §5.3.4,
 * hand back the STATUS PDU the receiver owes so the DU can send it DL
 * and close the UE's ARQ. Delivers at most one SDU per call (SRB RRC
 * PDUs are unsegmented at this MTU); a duplicate SN re-delivers nothing,
 * which naturally dedups the UE's pre-ACK retransmit flood.
 *
 * Returns 0 on success (sdu_len/status_len may be 0), <0 on error.
 *
 * The SRB's AM entity is also the one the scheduler forms downlink AMD
 * PDUs from on the L2 worker, so the entity is touched there only: the
 * CP thread's call waits while the worker runs this (l2_srb_ul_on_worker),
 * one thread per entity as plan.h requires. */
int gnb_up_srb_ul_reassemble(uint32_t ue_id, uint8_t lcid,
                             const void *pdu, size_t pdu_len,
                             void *sdu_out, size_t sdu_cap, uint32_t *sdu_len,
                             void *status_out, size_t status_cap,
                             uint32_t *status_len)
{
    return l2_srb_ul_on_worker(ue_id, lcid, pdu, pdu_len, sdu_out, sdu_cap, sdu_len,
                               status_out, status_cap, status_len);
}

/* The body of gnb_up_srb_ul_reassemble, on the L2 worker. */
int l2_srb_ul_reassemble_now(uint32_t ue_id, uint8_t lcid,
                             const void *pdu, size_t pdu_len,
                             void *sdu_out, size_t sdu_cap, uint32_t *sdu_len,
                             void *status_out, size_t status_cap,
                             uint32_t *status_len, unsigned *max_retx)
{
    if (sdu_len) *sdu_len = 0;
    if (max_retx) *max_retx = 0;
    if (status_len) *status_len = 0;
    struct rlc_entity *ent = rlc_ent_find(ue_id, lcid);
    if (!ent) return -EINVAL;

    /* Protocol time is AIR time (slot count from the PHY's slot
     * indications), never the host clock: under a simulated PHY that
     * runs faster or slower than wall time, host-ms timers stretch
     * relative to the air interface. */
    uint64_t l2_air_ms(void);
    uint64_t now_ms = l2_air_ms();

    /* TS 38.322 §6.2.2.4: "An AMD PDU header contains a D/C, a P, a SI,
     * and a SN", and D/C=0 marks a control (STATUS) PDU FROM the UE,
     * acknowledging OUR downlink AMD PDUs. It belongs to the AM entity's
     * TX side (rlc_entity_rx_status), not the reassembly RX side —
     * rx_push would parse it as an AMD PDU and silently discard it, so
     * our DL SN=0 stayed un-ACKed forever, t-PollRetransmit fired, and
     * every later DL SDU (Security Mode Command, ...) was pre-empted by
     * the SN=0 retransmission and dropped in gnb_up_dl_srb_rrc. */
    const uint8_t *pp = (const uint8_t *)pdu;
    if (pdu_len >= 1 && (pp[0] & 0x80u) == 0) {
        int rlf = 0;
        if (rlc_entity_rx_status(ent, now_ms, pp, (uint32_t)pdu_len,
                                 NULL, 0, NULL, &rlf) == 0 && max_retx)
            *max_retx = (unsigned)rlf;
        return 0;
    }
    struct rlc_delivered_sdu delivered[4];
    uint32_t n = 0;
    int status_trig = 0;
    if (rlc_entity_rx_push(ent, now_ms, (const uint8_t *)pdu, (uint32_t)pdu_len,
                           delivered, 4, &n, &status_trig) != 0) {
        return -EIO;
    }
    if (n > 0 && sdu_out && sdu_len &&
        delivered[0].len > 0 && delivered[0].len <= sdu_cap) {
        memcpy(sdu_out, delivered[0].sdu, delivered[0].len);
        *sdu_len = delivered[0].len;
    }
    /* Local TS 38.322 V19.3.0 clause 5.3.4 permits STATUS construction
     * only after status reporting is triggered (peer polling, expiry of
     * t-Reassembly, or expiry of t-RxDiscard), and then at the first
     * transmission opportunity allowed by t-StatusProhibit. Generating
     * a STATUS for every AMD PDU was a peer-specific shortcut and changed
     * protocol behavior even when P=0. The entity owns those trigger and
     * timer rules; this adapter merely forwards its decision. */
    if (status_trig && status_out && status_len) {
        uint32_t sl = 0;
        if (rlc_entity_build_status(ent, now_ms, (uint8_t *)status_out,
                                    (uint32_t)status_cap, &sl) == 0) {
            *status_len = sl;
        }
    }
    return 0;
}

int gnb_up_harq_feedback(uint32_t ue_id, uint8_t harq_pid, int nack) {
    if (!g_state) return -EINVAL;
    struct cmd_harq_feedback c = {
        .cmd_type = (uint32_t)(nack ? CMD_HARQ_NACK : CMD_HARQ_ACK),
        .ue_id    = ue_id,
        .harq_pid = harq_pid,
    };
    return gnb_ring_enqueue(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_cqi_report(uint32_t ue_id, uint8_t cqi) {
    if (!g_state) return -EINVAL;
    if (cqi > 15) return -EINVAL;
    struct cmd_cqi_report c = {
        .cmd_type = CMD_CQI_REPORT,
        .ue_id    = ue_id,
        .cqi      = cqi,
    };
    return gnb_ring_enqueue(g_state->cmd_ring, &c, sizeof(c));
}

/* DL RRC container toward the UE's SRB. TS 38.473 §8.4.2:
 * "The purpose of the DL RRC Message Transfer procedure is to transfer
 * an RRC message The procedure uses UE-associated signalling."
 * Rides the CP->UP ring; the CP-IPC worker forwards it into the DL
 * pipeline on the SRB's LCID (TS 38.321 Table 6.2.1-1). */
int gnb_up_dl_srb_pdu(uint32_t ue_id, uint8_t srb_id,
                      const void *pdu, size_t pdu_len) {
    if (!g_state) return -EINVAL;
    if (srb_id > 3) return -EINVAL;
    if (pdu_len > 2000) return -E2BIG;
    uint8_t buf[sizeof(struct cmd_dl_rrc_hdr) + 2000];
    struct cmd_dl_rrc_hdr *h = (struct cmd_dl_rrc_hdr *)buf;
    h->cmd_type = CMD_DL_RRC_MESSAGE;
    h->ue_id    = ue_id;
    h->srb_id   = srb_id;
    h->reserved = 0;
    h->pdu_len  = (uint16_t)pdu_len;
    if (pdu_len && pdu) memcpy(buf + sizeof(*h), pdu, pdu_len);
    return cmd_enqueue_control(buf,
                            (uint32_t)(sizeof(*h) + pdu_len));
}

/* oai-pnf M5 stage 2b: forward the UE Contention Resolution Identity
 * to the l2_worker's per-RNTI store (defined in l2_worker.c). No ring
 * hop — the store is mutex-guarded and read on the l2_worker thread. */
void l2_set_contention_id(uint16_t c_rnti, const uint8_t id[6]);
void gnb_up_set_contention_id(uint16_t c_rnti, const uint8_t id[6]) {
    l2_set_contention_id(c_rnti, id);
}

/* Stage a downlink SRB RLC PDU formed on this thread (an RLC-AM STATUS
 * the reassembly path owes the UE, TS 38.322 5.3.4). */
int l2_set_pending_dl_srb(uint16_t rnti, uint8_t lcid,
                          const uint8_t *data, uint32_t len);
/* Connected-mode DL RRC (CU -> UE on SRB1/SRB2). Local TS 38.473
 * v19.3.0 defines RRC-Container as DL-DCCH encapsulated in a PDCP PDU.
 * PDCP terminates at CU-CP; the DU owns RLC/MAC: the scheduler core
 * forms the RLC PDUs from this SDU when it schedules the UE. */
int l2_dl_srb_rrc(uint32_t ue_id, uint16_t c_rnti, uint8_t lcid,
                  const uint8_t *rrc, uint32_t len);
int gnb_up_dl_srb_rrc(uint32_t ue_id, uint16_t c_rnti, uint8_t srb_id,
                      const void *rrc, size_t rrc_len)
{
    if (!rrc || rrc_len == 0 || rrc_len > GNB_SCHED_PDU_CAPACITY_BYTES) return -EINVAL;
    /* SRB0 (CCCH, RLC-TM) is Msg4/RRCSetup and is handled by the RA path
     * from the CU's RRCSetup and the live contention identity. */
    if (srb_id == 0) return 0;
    if (srb_id > PLAN_LCID_SRB_MAX) return -EINVAL;
    return l2_dl_srb_rrc(ue_id, c_rnti, srb_id, (const uint8_t *)rrc, (uint32_t)rrc_len);
}

int gnb_up_mib_table(const void *tbl /* 64 * 3 bytes */) {
    return plan_mib_table((const uint8_t *)tbl);
}

int gnb_up_slice_policy_set(const struct gnb_slice_policy *list, unsigned n) {
    return plan_slice_policy_set(list, n) == PLAN_CFG_OK ? 0 : -EINVAL;
}


int gnb_up_lch_qos(uint32_t ue_id, uint16_t c_rnti,
                   uint8_t lcid, uint8_t lcg, uint8_t prio,
                   uint32_t pbr_kbps, uint16_t bsd_ms, uint8_t fiveqi, uint32_t qfi,
                   uint8_t sst, uint8_t sd_present, uint32_t sd) {
    if (!g_state) return -EINVAL;
    if (sst && ((sd_present && sd > 0xffffffu) || (!sd_present && sd != 0u))) return -EINVAL;
    /* TS 38.321 Table 6.2.1-1 assigns logical-channel identities through
     * 32. This is a protocol-domain bound, not deployment configuration. */
    if (c_rnti == 0u || lcid > 32u || lcg > 7u ||
        prio == 0u || prio > 16u || bsd_ms == 0u)
        return -EINVAL;
    struct cmd_lch_qos_config c = {
        .cmd_type = CMD_LCH_QOS_CONFIG,
        .ue_id = ue_id,
        .c_rnti = c_rnti,
        .lcid = lcid,
        .lcg = lcg,
        .priority = prio,
        .fiveqi = fiveqi,
        .bsd_ms = bsd_ms,
        .pbr_kbps = pbr_kbps,
        .qfi = qfi,
        .sst = sst, .sd_present = (uint8_t)!!sd_present, .sd = sd,
    };
    return cmd_enqueue_control(&c, sizeof(c));
}

void l2_ul_rx_note(uint16_t rnti, uint32_t bytes, int crc_ok);
void gnb_up_ul_rx_note(uint16_t c_rnti, uint32_t bytes, int crc_ok) {
    l2_ul_rx_note(c_rnti, bytes, crc_ok);
}

int l2_oai_msg4_from_cu(uint16_t rnti, const void *rrc, uint32_t len);
int gnb_up_msg4_from_cu(uint16_t c_rnti, const void *rrc, size_t len) {
    return l2_oai_msg4_from_cu(c_rnti, rrc, (uint32_t)len);
}

int gnb_up_set_pending_dl_srb(uint16_t c_rnti, uint8_t lcid,
                              const void *data, size_t len) {
    if (len > UINT32_MAX) return -E2BIG;
    return l2_set_pending_dl_srb(c_rnti, lcid,
                                 (const uint8_t *)data, (uint32_t)len);
}

/* Store/toggle Other SI for periodic BCCH. Local TS 38.473 v19.3.0
 * §8.6.1 requires requested Other SI broadcast, while local TS 38.331
 * v19.3.0 §5.2.2.3.2 derives its window from the SIB1 schedule. Thus
 * types 2..32 carry exact configuration and have no compiled cadence.
 * Type 1 remains the separately scheduled SIB1 payload store. */
int gnb_up_si_broadcast(uint8_t si_type, int enable,
                        const void *payload, size_t payload_len,
                        const struct gnb_si_schedule *schedule) {
    const struct gnb_cell_params *cell = NULL;
    uint8_t buf[sizeof(struct cmd_si_broadcast_hdr) + 1000];
    struct cmd_si_broadcast_hdr *h = (struct cmd_si_broadcast_hdr *)buf;

    if (!g_state) return -EINVAL;
    if (si_type < 1u || si_type > GNB_MAC_SI_TYPE_CODEPOINTS) return -EINVAL;
    if (payload_len > 1000u) return -E2BIG;
    if (payload_len && !payload) return -EINVAL;

    if (si_type == 1u) {
        /* SIB1 is stored here but emitted on the separately configured
         * SSB/SIB1 cadence; it is not an Other-SI schedule entry. */
        if (enable || schedule) return -EINVAL;
    } else {
        if ((enable || payload_len) && !schedule) return -EINVAL;
        if (schedule) {
            if (!gnb_si_schedule_is_valid(schedule)) return -EINVAL;
            cell = gnb_up_cell();
            if (!cell ||
                schedule->slots_per_frame != gnb_cell_slots_per_frame(cell))
                return -EINVAL;
        }
    }

    memset(h, 0, sizeof(*h));
    h->cmd_type = CMD_SI_BROADCAST;
    h->si_type = si_type;
    h->enable = enable ? 1u : 0u;
    h->payload_len = (uint16_t)payload_len;
    h->schedule_present = schedule ? 1u : 0u;
    if (schedule) h->schedule = *schedule;
    if (payload_len) memcpy(buf + sizeof(*h), payload, payload_len);
    return gnb_ring_enqueue(g_state->cmd_ring, buf,
                            (uint32_t)(sizeof(*h) + payload_len));
}

/* Validate and apply cell radio parameters (SCF CONFIG.request-equivalent)
 * to the active cell. Rejected candidates never modify the installed cell;
 * NULL is not configuration and is rejected. */
int gnb_up_cell_config(uint32_t cell_id, const void *p, size_t n) {
    struct gnb_cell_params candidate;
    int rc;

    (void)cell_id;
    if (!g_state) return -EINVAL;
    if (!p || n != sizeof(candidate)) return -EINVAL;
    memcpy(&candidate, p, sizeof(candidate));
    rc = gnb_cell_store_set(&candidate);                  /* the scheduler's cell store */
    if (rc != 0) return rc;
    memcpy(&g_state->cell, gnb_cell_store_get(), sizeof(candidate));
    return 0;
}

/* Read-only accessor for the active cell (scheduler/encoders). */
const struct gnb_cell_params *gnb_up_cell(void) {
    return gnb_cell_store_get();
}

int gnb_up_live_sfn_slot(uint16_t *sfn, uint16_t *slot)
{
    return l2_worker_live_sfn_slot(sfn, slot);
}
