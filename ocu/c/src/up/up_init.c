/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * up_init.c — libocuup lifecycle + every gnb_up_* C entry point.
 *
 * Lifecycle:
 *   gnb_up_init           — allocate rings, init entity tables.
 *   gnb_up_launch_workers — spawn cp_ipc + l2_worker threads.
 *   gnb_up_shutdown       — signal stop, join, free.
 *
 * Each gnb_up_* call validates inputs, packs a command struct, and
 * enqueues it on the CP→UP ring. The cp_ipc worker dispatches.
 */
#include "up_api.h"
#include "up_state.h"
#include "cp_ipc.h"
#include "l2_worker.h"
#include "common/cmds.h"
#include "common/ring.h"
#include "common/ue_table.h"
#include "events.h"
#include "pdcp/pdcp_entity.h"
#include "pdcp/pdcp_ent_table.h"
#include "sdap_ent_table.h"
#include "gtp/gtp_socket.h"
#include "gtp/teid_table.h"

#include <errno.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

static struct gnb_up_state *g_state = NULL;

struct gnb_up_state *up_state(void) { return g_state; }
void up_state_set(struct gnb_up_state *s) { g_state = s; }

static int is_power_of_two(uint32_t v) {
    return v != 0u && (v & (v - 1u)) == 0u;
}

static uint32_t max_u32(uint32_t a, uint32_t b) {
    return a > b ? a : b;
}

/* Structural command ABI, not deployment policy. Keep the configured record
 * envelope large enough for every fixed-size public command. */
static uint32_t largest_fixed_command(void) {
    uint32_t n = (uint32_t)sizeof(struct cmd_ping);
    n = max_u32(n, (uint32_t)sizeof(struct cmd_ue_release));
    n = max_u32(n, (uint32_t)sizeof(struct cmd_security_key));
    n = max_u32(n, (uint32_t)sizeof(struct cmd_pdcp_lifecycle));
    n = max_u32(n, (uint32_t)sizeof(struct cmd_sdap_lifecycle));
    n = max_u32(n, (uint32_t)sizeof(struct cmd_sdap_map_qfi));
    return n;
}

int gnb_up_init(const gnb_up_config_t *cfg) {
    if (g_state) return -EALREADY;
    if (!cfg || !is_power_of_two(cfg->cmd_ring_slots) ||
        !is_power_of_two(cfg->event_ring_slots) ||
        !is_power_of_two(cfg->dl_in_ring_slots) ||
        !is_power_of_two(cfg->ul_out_ring_slots) ||
        !is_power_of_two(cfg->f1u_rx_ring_slots) ||
        !is_power_of_two(cfg->n3_rx_ring_slots) ||
        cfg->max_active_ues == 0u ||
        cfg->teid_table_entries == 0u ||
        cfg->teid_allocation_attempts == 0u ||
        cfg->pdcp_tx_slots == 0u ||
        cfg->pdcp_rx_slots == 0u ||
        cfg->pdcp_control_bitmap_bytes == 0u ||
        cfg->pdcp_control_bitmap_bytes > cfg->max_user_plane_sdu_bytes ||
        cfg->pdcp_codec_scratch_overhead_bytes == 0u ||
        cfg->pdcp_codec_scratch_overhead_bytes >
            UINT32_MAX - cfg->max_user_plane_sdu_bytes ||
        cfg->l2_delivery_batch == 0u ||
        cfg->l2_delivery_batch > cfg->pdcp_rx_slots ||
        cfg->l2_idle_nanoseconds == 0u ||
        cfg->l2_idle_nanoseconds >= 1000000000u ||
        cfg->gtpu_datagram_bytes < cfg->max_user_plane_sdu_bytes ||
        cfg->sdap_max_drbs_per_session == 0u ||
        cfg->sdap_max_drbs_per_session > SDAP_MAX_DRBS_PER_SESSION ||
        cfg->pdcp_max_entities_per_ue == 0u ||
        cfg->sdap_max_sessions_per_ue == 0u ||
        cfg->ring_slot_bytes <= sizeof(uint32_t) ||
        cfg->max_user_plane_sdu_bytes == 0u ||
        cfg->max_user_plane_sdu_bytes > PDCP_MAX_SUPPORTED_SDU_BYTES ||
        cfg->ring_slot_bytes - (uint32_t)sizeof(uint32_t) <
            largest_fixed_command() ||
        cfg->max_user_plane_sdu_bytes >
            cfg->ring_slot_bytes - (uint32_t)sizeof(uint32_t) -
                (uint32_t)sizeof(struct cmd_dl_sdu_hdr) ||
        cfg->gtpu_keepalive_enabled > 1u ||
        (cfg->gtpu_keepalive_enabled &&
         (cfg->gtpu_keepalive_poll_ms == 0u ||
          cfg->gtpu_keepalive_echo_period_ms < GTP_ECHO_MIN_INTERVAL_MS ||
          cfg->gtpu_keepalive_poll_ms >
              cfg->gtpu_keepalive_echo_period_ms ||
          cfg->gtpu_keepalive_miss_threshold == 0u ||
          cfg->gtpu_keepalive_max_peers == 0u)) ||
        (!cfg->gtpu_keepalive_enabled &&
         (cfg->gtpu_keepalive_poll_ms != 0u ||
          cfg->gtpu_keepalive_echo_period_ms != 0u ||
          cfg->gtpu_keepalive_miss_threshold != 0u ||
          cfg->gtpu_keepalive_max_peers != 0u)))
        return -EINVAL;

    int rc = pdcp_entity_set_storage_policy(cfg->pdcp_tx_slots,
                                             cfg->pdcp_rx_slots,
                                             cfg->pdcp_control_bitmap_bytes,
                                             cfg->max_user_plane_sdu_bytes,
                                             cfg->pdcp_codec_scratch_overhead_bytes);
    if (rc != 0) return rc;
    rc = l2_worker_set_policy(cfg->l2_delivery_batch);
    if (rc != 0) return rc;
    rc = sdap_set_max_drbs_per_session(cfg->sdap_max_drbs_per_session);
    if (rc != 0) return rc;

    struct gnb_up_state *s = calloc(1, sizeof(*s));
    if (!s) return -ENOMEM;
    s->ring_slot_bytes = cfg->ring_slot_bytes;
    s->max_user_plane_sdu_bytes = cfg->max_user_plane_sdu_bytes;
    s->l2_delivery_batch = cfg->l2_delivery_batch;
    s->l2_idle_nanoseconds = cfg->l2_idle_nanoseconds;
    s->gtpu_datagram_bytes = cfg->gtpu_datagram_bytes;
    s->sdap_max_drbs_per_session = cfg->sdap_max_drbs_per_session;
    s->cp_ipc_buf = malloc(cfg->ring_slot_bytes);
    s->l2_buf = malloc(cfg->ring_slot_bytes);
    s->l2_out_buf = malloc(cfg->ring_slot_bytes);
    if (!s->cp_ipc_buf || !s->l2_buf || !s->l2_out_buf) {
        free(s->cp_ipc_buf);
        free(s->l2_buf);
        free(s->l2_out_buf);
        free(s);
        return -ENOMEM;
    }
    s->gtpu_keepalive_enabled = cfg->gtpu_keepalive_enabled;
    s->gtpu_keepalive_poll_ms = cfg->gtpu_keepalive_poll_ms;
    s->gtpu_keepalive_echo_period_ms = cfg->gtpu_keepalive_echo_period_ms;
    s->gtpu_keepalive_miss_threshold = cfg->gtpu_keepalive_miss_threshold;
    s->gtpu_keepalive_max_peers = cfg->gtpu_keepalive_max_peers;

    s->cmd_ring = gnb_ring_create(cfg->cmd_ring_slots, cfg->ring_slot_bytes,
                                  /*with_notify=*/0);
    s->event_ring = gnb_ring_create(cfg->event_ring_slots, cfg->ring_slot_bytes,
                                    /*with_notify=*/1);
    s->dl_in_ring = gnb_ring_create(cfg->dl_in_ring_slots, cfg->ring_slot_bytes,
                                    /*with_notify=*/0);
    s->ul_out_ring = gnb_ring_create(cfg->ul_out_ring_slots, cfg->ring_slot_bytes,
                                     /*with_notify=*/0);
    s->f1u_rx_ring = gnb_ring_create(cfg->f1u_rx_ring_slots,
                                     cfg->ring_slot_bytes, /*with_notify=*/0);
    s->n3_rx_ring = gnb_ring_create(cfg->n3_rx_ring_slots, cfg->ring_slot_bytes,
                                    /*with_notify=*/0);
    if (!s->cmd_ring || !s->event_ring || !s->dl_in_ring ||
        !s->ul_out_ring || !s->f1u_rx_ring || !s->n3_rx_ring) {
        gnb_ring_destroy(s->cmd_ring);
        gnb_ring_destroy(s->event_ring);
        gnb_ring_destroy(s->dl_in_ring);
        gnb_ring_destroy(s->ul_out_ring);
        gnb_ring_destroy(s->f1u_rx_ring);
        gnb_ring_destroy(s->n3_rx_ring);
        free(s->cp_ipc_buf);
        free(s->l2_buf);
        free(s->l2_out_buf);
        free(s);
        return -ENOMEM;
    }
    rc = ue_table_init(cfg->max_active_ues);
    if (rc != 0) {
        gnb_ring_destroy(s->cmd_ring);
        gnb_ring_destroy(s->event_ring);
        gnb_ring_destroy(s->dl_in_ring);
        gnb_ring_destroy(s->ul_out_ring);
        gnb_ring_destroy(s->f1u_rx_ring);
        gnb_ring_destroy(s->n3_rx_ring);
        free(s->cp_ipc_buf);
        free(s->l2_buf);
        free(s->l2_out_buf);
        free(s);
        return rc;
    }
    if ((rc = teid_table_init(cfg->teid_table_entries,
                              cfg->teid_allocation_attempts)) != 0) {
        ue_table_shutdown();
        gnb_ring_destroy(s->cmd_ring);
        gnb_ring_destroy(s->event_ring);
        gnb_ring_destroy(s->dl_in_ring);
        gnb_ring_destroy(s->ul_out_ring);
        gnb_ring_destroy(s->f1u_rx_ring);
        gnb_ring_destroy(s->n3_rx_ring);
        free(s->cp_ipc_buf);
        free(s->l2_buf);
        free(s->l2_out_buf);
        free(s);
        return rc;
    }
    if ((rc = pdcp_ent_init(cfg->pdcp_max_entities_per_ue)) != 0 ||
        (rc = sdap_ent_init(cfg->sdap_max_sessions_per_ue)) != 0) {
        sdap_ent_shutdown();
        pdcp_ent_shutdown();
        teid_table_shutdown();
        ue_table_shutdown();
        gnb_ring_destroy(s->cmd_ring);
        gnb_ring_destroy(s->event_ring);
        gnb_ring_destroy(s->dl_in_ring);
        gnb_ring_destroy(s->ul_out_ring);
        gnb_ring_destroy(s->f1u_rx_ring);
        gnb_ring_destroy(s->n3_rx_ring);
        free(s->cp_ipc_buf);
        free(s->l2_buf);
        free(s->l2_out_buf);
        free(s);
        return rc;
    }

    g_state = s;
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
        atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
        pthread_join(s->cp_ipc_thread, NULL);
        atomic_store_explicit(&s->cp_ipc_spawned, 0, memory_order_release);
        return -rc;
    }
    atomic_store_explicit(&s->l2_worker_spawned, 1, memory_order_release);
    return 0;
}

void gnb_up_shutdown(void) {
    struct gnb_up_state *s = g_state;
    if (!s) return;
    if (atomic_load_explicit(&s->l2_worker_spawned, memory_order_acquire)) {
        atomic_store_explicit(&s->l2_worker_stop, 1, memory_order_release);
        pthread_join(s->l2_worker_thread, NULL);
    }
    if (atomic_load_explicit(&s->cp_ipc_spawned, memory_order_acquire)) {
        atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
        pthread_join(s->cp_ipc_thread, NULL);
    }
    sdap_ent_shutdown();
    pdcp_ent_shutdown();
    teid_table_shutdown();
    ue_table_shutdown();

    gnb_ring_destroy(s->cmd_ring);
    gnb_ring_destroy(s->event_ring);
    gnb_ring_destroy(s->dl_in_ring);
    gnb_ring_destroy(s->ul_out_ring);
    gnb_ring_destroy(s->f1u_rx_ring);
    gnb_ring_destroy(s->n3_rx_ring);
    free(s->cp_ipc_buf);
    free(s->l2_buf);
    free(s->l2_out_buf);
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

static int enqueue_command(gnb_ring_t *ring, const void *record,
                           uint32_t record_len) {
    int rc = gnb_ring_enqueue(ring, record, record_len);
    if (rc == -2) return -E2BIG;
    if (rc == -1) return -ENOSPC;
    return rc;
}

static int enqueue_payload_command(gnb_ring_t *ring,
                                   const void *header, uint32_t header_len,
                                   const void *payload, size_t payload_len) {
    if (!ring || !header || (payload_len != 0u && !payload)) return -EINVAL;
    if (payload_len > UINT32_MAX - header_len) return -E2BIG;
    uint32_t record_len = header_len + (uint32_t)payload_len;
    if (record_len > gnb_ring_record_capacity(ring)) return -E2BIG;

    uint8_t *record = malloc(record_len);
    if (!record) return -ENOMEM;
    memcpy(record, header, header_len);
    if (payload_len != 0u) {
        memcpy(record + header_len, payload, payload_len);
    }
    int rc = enqueue_command(ring, record, record_len);
    free(record);
    return rc;
}

int gnb_up_ping(uint32_t nonce) {
    if (!g_state) return -EINVAL;
    struct cmd_ping c = { .cmd_type = CMD_PING, .nonce = nonce };
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

/* ----- UE context ----- */

int gnb_up_ue_context_setup(uint32_t ue_id, const void *cfg, size_t cfg_len) {
    if (!g_state || ue_id == 0u) return -EINVAL;
    if (cfg_len > UINT32_MAX) return -E2BIG;
    const struct cmd_ue_setup_hdr h = {
        .cmd_type = CMD_UE_CONTEXT_SETUP,
        .ue_id = ue_id,
        .cfg_len = (uint32_t)cfg_len,
    };
    return enqueue_payload_command(g_state->cmd_ring, &h, sizeof(h),
                                   cfg, cfg_len);
}

int gnb_up_ue_context_modify(uint32_t u, const void *p, size_t n) {
    (void)u; (void)p; (void)n; return -ENOSYS;
}

int gnb_up_ue_context_release(uint32_t ue_id) {
    if (!g_state || ue_id == 0u) return -EINVAL;
    struct cmd_ue_release c = { .cmd_type = CMD_UE_CONTEXT_RELEASE, .ue_id = ue_id };
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_dl_rrc_message(uint32_t ue_id, uint8_t srb_id,
                          const void *pdu, size_t len) {
    if (!g_state || ue_id == 0u) return -EINVAL;
    if (len > UINT32_MAX) return -E2BIG;
    struct cmd_dl_rrc_hdr h;
    memset(&h, 0, sizeof(h));
    h.cmd_type = CMD_DL_RRC_MESSAGE;
    h.ue_id    = ue_id;
    h.srb_id   = srb_id;
    h.pdu_len  = (uint32_t)len;
    return enqueue_payload_command(g_state->cmd_ring, &h, sizeof(h),
                                   pdu, len);
}

int gnb_up_security_key_update(uint32_t ue_id, const uint8_t keys[4][16]) {
    if (!g_state || ue_id == 0u || !keys) return -EINVAL;
    struct cmd_security_key c;
    c.cmd_type = CMD_SECURITY_KEY_UPDATE;
    c.ue_id    = ue_id;
    memcpy(c.keys, keys, sizeof(c.keys));
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_cell_config(uint32_t cell_id, const void *cfg, size_t cfg_len) {
    if (!g_state) return -EINVAL;
    if (cfg_len > UINT32_MAX) return -E2BIG;
    const struct cmd_cell_config_hdr h = {
        .cmd_type = CMD_CELL_CONFIG,
        .cell_id = cell_id,
        .cfg_len = (uint32_t)cfg_len,
    };
    return enqueue_payload_command(g_state->cmd_ring, &h, sizeof(h),
                                   cfg, cfg_len);
}

/* ----- PDCP entity lifecycle ----- */

int gnb_up_pdcp_establish(uint32_t ue_id, uint8_t rb_id, uint8_t rb_type,
                          uint8_t rlc_mode, uint8_t sn_size,
                          uint8_t cipher_alg, const uint8_t cipher_key[16],
                          uint8_t integ_alg, const uint8_t integ_key[16],
                          uint8_t bearer, uint8_t direction_ul,
                          uint32_t discard_timer_ms,
                          uint32_t t_reordering_ms) {
    if (!g_state ||
        (cipher_alg != PDCP_NEA0 && cipher_alg != PDCP_NEA2) ||
        (integ_alg != PDCP_NIA0 && integ_alg != PDCP_NIA2))
        return -EINVAL;
    struct cmd_pdcp_lifecycle c;
    memset(&c, 0, sizeof(c));
    c.cmd_type        = CMD_PDCP_ESTABLISH;
    c.ue_id           = ue_id;
    c.rb_id           = rb_id;
    c.rb_type         = rb_type;
    c.rlc_mode        = rlc_mode;
    c.sn_size         = sn_size;
    c.cipher_alg      = cipher_alg;
    c.integ_alg       = integ_alg;
    c.bearer          = bearer;
    c.direction_ul    = direction_ul;
    if (cipher_key) memcpy(c.cipher_key, cipher_key, sizeof(c.cipher_key));
    if (integ_key)  memcpy(c.integ_key,  integ_key,  sizeof(c.integ_key));
    c.discard_timer_ms = discard_timer_ms;
    c.t_reordering_ms  = t_reordering_ms;
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

static int pdcp_lifecycle_short(uint32_t cmd, uint32_t ue_id, uint8_t rb_id) {
    if (!g_state) return -EINVAL;
    struct cmd_pdcp_lifecycle c;
    memset(&c, 0, sizeof(c));
    c.cmd_type = cmd;
    c.ue_id    = ue_id;
    c.rb_id    = rb_id;
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_pdcp_reestablish(uint32_t ue_id, uint8_t rb_id) {
    return pdcp_lifecycle_short(CMD_PDCP_REESTABLISH, ue_id, rb_id);
}
int gnb_up_pdcp_suspend(uint32_t ue_id, uint8_t rb_id) {
    return pdcp_lifecycle_short(CMD_PDCP_SUSPEND, ue_id, rb_id);
}
int gnb_up_pdcp_release(uint32_t ue_id, uint8_t rb_id) {
    return pdcp_lifecycle_short(CMD_PDCP_RELEASE, ue_id, rb_id);
}

/* Counter-check COUNT snapshot — synchronous read of the entity
 * table (mutex-guarded), not a ring command: the caller wants the
 * value now, and a one-packet lag vs the worker is acceptable for
 * COUNT verification (TS 37.483 §8.3.9 / TS 38.423 §8.3.8).
 *
 * TS 37.483 8.3.9: "This procedure is initiated by the
 * gNB-CU-UP to request the gNB-CU-CP to execute a counter
 * check procedure to verify the value of the PDCP COUNTs
 * associated with DRBs established in the gNB-CU-UP."
 * TS 38.423 8.3.8 is the XnAP counterpart, initiated by the
 * S-NG-RAN node.
  */
int gnb_up_pdcp_get_counts(uint32_t ue_id, uint8_t rb_id,
                           uint32_t *tx_next, uint32_t *rx_next) {
    if (!g_state) return -EINVAL;
    return pdcp_ent_get_counts(ue_id, rb_id, tx_next, rx_next);
}

/* ----- SDAP entity lifecycle ----- */

int gnb_up_sdap_establish(uint32_t ue_id, uint32_t pdu_session_id,
                          uint8_t n_drbs, const uint8_t *drb_cfgs,
                          uint8_t sidelink, uint8_t sidelink_groupcast) {
    struct gnb_up_state *s = g_state;
    if (!s) return -EINVAL;
    if (n_drbs > s->sdap_max_drbs_per_session) return -E2BIG;
    struct cmd_sdap_lifecycle c;
    memset(&c, 0, sizeof(c));
    c.cmd_type            = CMD_SDAP_ESTABLISH;
    c.ue_id               = ue_id;
    c.pdu_session_id      = pdu_session_id;
    c.n_drbs              = n_drbs;
    c.sidelink            = sidelink;
    c.sidelink_groupcast  = sidelink_groupcast;
    if (drb_cfgs && n_drbs) memcpy(c.drbs, drb_cfgs, (size_t)n_drbs * 4u);
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_sdap_release(uint32_t ue_id, uint32_t pdu_session_id) {
    if (!g_state) return -EINVAL;
    struct cmd_sdap_lifecycle c;
    memset(&c, 0, sizeof(c));
    c.cmd_type       = CMD_SDAP_RELEASE;
    c.ue_id          = ue_id;
    c.pdu_session_id = pdu_session_id;
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_sdap_map_qfi(uint32_t ue_id, uint32_t pdu_session_id,
                        uint8_t qfi, uint8_t drb_id) {
    if (!g_state) return -EINVAL;
    struct cmd_sdap_map_qfi c;
    memset(&c, 0, sizeof(c));
    c.cmd_type       = CMD_SDAP_MAP_QFI;
    c.ue_id          = ue_id;
    c.pdu_session_id = pdu_session_id;
    c.qfi            = qfi;
    c.drb_id         = drb_id;
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

int gnb_up_sdap_unmap_qfi(uint32_t ue_id, uint32_t pdu_session_id, uint8_t qfi) {
    if (!g_state) return -EINVAL;
    struct cmd_sdap_map_qfi c;
    memset(&c, 0, sizeof(c));
    c.cmd_type       = CMD_SDAP_UNMAP_QFI;
    c.ue_id          = ue_id;
    c.pdu_session_id = pdu_session_id;
    c.qfi            = qfi;
    return enqueue_command(g_state->cmd_ring, &c, sizeof(c));
}

/* ----- RLC + MAC: accepted on the CU-UP API surface for symmetry
 *       with the DU, but they're no-ops here since RLC/MAC live on
 *       the DU side. The cp_ipc dispatcher ignores them. ----- */

int gnb_up_rlc_establish(uint32_t ue_id, uint8_t lcid, uint8_t mode,
                         uint8_t sn_size, uint32_t t_reassembly_ms,
                         uint32_t t_poll_retransmit_ms,
                         uint32_t t_status_prohibit_ms,
                         uint32_t poll_pdu, uint32_t poll_byte,
                         uint32_t max_retx_threshold) {
    (void)ue_id; (void)lcid; (void)mode; (void)sn_size;
    (void)t_reassembly_ms; (void)t_poll_retransmit_ms;
    (void)t_status_prohibit_ms; (void)poll_pdu; (void)poll_byte;
    (void)max_retx_threshold;
    return 0;
}
int gnb_up_rlc_reestablish(uint32_t ue_id, uint8_t lcid) {
    (void)ue_id; (void)lcid; return 0;
}
int gnb_up_rlc_release(uint32_t ue_id, uint8_t lcid) {
    (void)ue_id; (void)lcid; return 0;
}

int gnb_up_mac_establish(uint32_t ue_id, uint16_t c_rnti) {
    (void)ue_id; (void)c_rnti; return 0;
}
int gnb_up_mac_reset(uint32_t ue_id)   { (void)ue_id; return 0; }
int gnb_up_mac_release(uint32_t ue_id) { (void)ue_id; return 0; }

/* ----- Data path ----- */

int gnb_up_dl_sdu(uint32_t ue_id, uint8_t drb_id, uint8_t lcid,
                  const void *sdu, size_t sdu_len) {
    if (!g_state || ue_id == 0u) return -EINVAL;
    if (sdu_len > g_state->max_user_plane_sdu_bytes) return -E2BIG;
    const struct cmd_dl_sdu_hdr h = {
        .cmd_type = CMD_DL_SDU,
        .ue_id = ue_id,
        .drb_id = drb_id,
        .lcid = lcid,
        .sdu_len = (uint16_t)sdu_len,
    };
    return enqueue_payload_command(g_state->cmd_ring, &h, sizeof(h),
                                   sdu, sdu_len);
}

/* The CU-UP has no nFAPI surface — these are stubs declared in
 * up_api.h purely to keep symmetry with the DU header. */
int gnb_up_nfapi_loopback_tx(const void *body, size_t body_len) {
    (void)body; (void)body_len; return -ENOSYS;
}
int gnb_up_inject_ul_tb(uint32_t ue_id, uint8_t drb_id,
                        const void *tb, size_t tb_len) {
    (void)ue_id; (void)drb_id; (void)tb; (void)tb_len; return -ENOSYS;
}
int gnb_up_harq_feedback(uint32_t ue_id, uint8_t harq_pid, int nack) {
    (void)ue_id; (void)harq_pid; (void)nack; return -ENOSYS;
}
