/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * cp_ipc.c — CU-UP CP-IPC worker.
 *
 * Polls cmd_ring + ul_out_ring; dispatches commands to PDCP / SDAP /
 * UE tables; forwards UL SDUs back as events.
 */
#include "cp_ipc.h"
#include "common/cmds.h"
#include "common/ue_table.h"
#include "events.h"
#include "common/ring.h"
#include "pdcp/pdcp_ent_table.h"
#include "pdcp/pdcp_entity.h"
#include "sdap_ent_table.h"
#include "gtp/teid_table.h"

#include <stdatomic.h>
#include <errno.h>
#include <stdint.h>
#include <string.h>
#include <time.h>

/* Optional Go logging bridge. Weak linkage keeps the standalone C tests and
 * static archive independent of cgo. Only lifecycle metadata crosses this
 * boundary; user-plane and NAS payload bytes never do. */
extern void mmt_up_on_lifecycle(uint32_t event, uint32_t ue_id,
                                uint8_t bearer_id, uint32_t pdu_session_id,
                                int32_t rc) __attribute__((weak));

enum mmt_up_lifecycle_event {
    MMT_UP_UE_SETUP = 1,
    MMT_UP_UE_RELEASE = 2,
    MMT_UP_PDCP_ESTABLISH = 10,
    MMT_UP_PDCP_REESTABLISH = 11,
    MMT_UP_PDCP_SUSPEND = 12,
    MMT_UP_PDCP_RELEASE = 13,
    MMT_UP_SDAP_ESTABLISH = 20,
    MMT_UP_SDAP_RELEASE = 21,
};

static void emit_lifecycle(uint32_t event, uint32_t ue_id,
                           uint8_t bearer_id, uint32_t pdu_session_id,
                           int rc) {
    if (mmt_up_on_lifecycle != NULL)
        mmt_up_on_lifecycle(event, ue_id, bearer_id, pdu_session_id,
                            (int32_t)rc);
}

static void handle_ping(struct gnb_up_state *s, const struct cmd_ping *cp) {
    struct {
        uint32_t ev_type;
        uint32_t nonce;
    } __attribute__((packed)) ep = { .ev_type = EV_PONG, .nonce = cp->nonce };
    (void)gnb_ring_enqueue(s->event_ring, &ep, sizeof(ep));
}

static void post_ack(struct gnb_up_state *s, uint32_t ev_type,
                     uint32_t ue_id, int rc) {
    struct {
        uint32_t ev_type;
        uint32_t ue_id;
        int32_t  rc;
    } __attribute__((packed)) ack = {
        .ev_type = ev_type, .ue_id = ue_id, .rc = (int32_t)rc,
    };
    (void)gnb_ring_enqueue(s->event_ring, &ack, sizeof(ack));
}

static void handle_ue_setup(struct gnb_up_state *s,
                            const uint8_t *buf, uint32_t len) {
    if (len < sizeof(struct cmd_ue_setup_hdr)) return;
    const struct cmd_ue_setup_hdr *h = (const struct cmd_ue_setup_hdr *)buf;
    uint32_t hdr = sizeof(*h);
    if (len < hdr + h->cfg_len) return;
    const void *cfg = h->cfg_len ? (buf + hdr) : NULL;
    int rc = ue_create(h->ue_id, cfg, h->cfg_len);
    emit_lifecycle(MMT_UP_UE_SETUP, h->ue_id, 0, 0, rc);
    post_ack(s, EV_UE_CONTEXT_SETUP_COMPLETE, h->ue_id, rc);
}

static void handle_ue_release(struct gnb_up_state *s,
                              const struct cmd_ue_release *c) {
    /* Release all GTP-U tunnels + UE entry. PDCP/SDAP entities are
     * released by explicit PDCP_RELEASE / SDAP_RELEASE commands ahead
     * of UE_CONTEXT_RELEASE. */
    teid_release_ue(c->ue_id);
    pdcp_ent_release_ue(c->ue_id);
    sdap_ent_release_ue(c->ue_id);
    int rc = ue_release(c->ue_id);
    emit_lifecycle(MMT_UP_UE_RELEASE, c->ue_id, 0, 0, rc);
    post_ack(s, EV_UE_CONTEXT_RELEASE_COMPLETE, c->ue_id, rc);
}

static void handle_pdcp_lifecycle(struct gnb_up_state *s,
                                  const struct cmd_pdcp_lifecycle *c) {
    int rc = 0;
    switch (c->cmd_type) {
    case CMD_PDCP_ESTABLISH: {
        struct pdcp_config pcfg;
        memset(&pcfg, 0, sizeof(pcfg));
        pcfg.rb_type      = (enum pdcp_rb_type)c->rb_type;
        pcfg.rlc_mode     = (enum pdcp_rlc_mode)c->rlc_mode;
        pcfg.sn_size      = (enum pdcp_sn_size)c->sn_size;
        pcfg.cipher_alg   = (enum pdcp_cipher_alg)c->cipher_alg;
        pcfg.integ_alg    = (enum pdcp_integ_alg)c->integ_alg;
        pcfg.bearer       = c->bearer;
        pcfg.direction_ul = c->direction_ul;
        memcpy(pcfg.cipher_key, c->cipher_key, sizeof(pcfg.cipher_key));
        memcpy(pcfg.integ_key,  c->integ_key,  sizeof(pcfg.integ_key));
        pcfg.discard_timer_ms = c->discard_timer_ms;
        pcfg.t_reordering_ms  = c->t_reordering_ms;
        struct pdcp_entity *ent = pdcp_ent_establish(c->ue_id, c->rb_id, &pcfg);
        rc = ent ? 0 : -1;
        break;
    }
    case CMD_PDCP_REESTABLISH:
        rc = pdcp_ent_reestablish(c->ue_id, c->rb_id);
        break;
    case CMD_PDCP_SUSPEND:
        rc = pdcp_ent_suspend(c->ue_id, c->rb_id);
        break;
    case CMD_PDCP_RELEASE:
        rc = pdcp_ent_release(c->ue_id, c->rb_id);
        break;
    }
    uint32_t event = 0;
    switch (c->cmd_type) {
    case CMD_PDCP_ESTABLISH:   event = MMT_UP_PDCP_ESTABLISH; break;
    case CMD_PDCP_REESTABLISH: event = MMT_UP_PDCP_REESTABLISH; break;
    case CMD_PDCP_SUSPEND:     event = MMT_UP_PDCP_SUSPEND; break;
    case CMD_PDCP_RELEASE:     event = MMT_UP_PDCP_RELEASE; break;
    default: break;
    }
    if (event != 0)
        emit_lifecycle(event, c->ue_id, c->rb_id, 0, rc);
    (void)s; (void)rc;
}

static void handle_sdap_lifecycle(struct gnb_up_state *s,
                                  const struct cmd_sdap_lifecycle *c) {
    (void)s;
    int rc = 0;
    if (c->cmd_type == CMD_SDAP_RELEASE) {
        rc = sdap_ent_release(c->ue_id, c->pdu_session_id);
        emit_lifecycle(MMT_UP_SDAP_RELEASE, c->ue_id, 0,
                       c->pdu_session_id, rc);
    } else if (c->cmd_type == CMD_SDAP_ESTABLISH) {
        /* Establish is deliberately not claimed as success until the richer
         * SDAP config command is implemented below. */
        rc = -ENOSYS;
        emit_lifecycle(MMT_UP_SDAP_ESTABLISH, c->ue_id, 0,
                       c->pdu_session_id, rc);
    }
    /* SDAP_ESTABLISH would call sdap_ent_establish — the symbol lives
     * in sdap_ent_table.h with a richer signature; wire it in here when
     * the higher-level establish API is finalised. */
    (void)rc;
}

static void handle_dl_sdu(struct gnb_up_state *s,
                          const uint8_t *buf, uint32_t len) {
    if (len < sizeof(struct cmd_dl_sdu_hdr)) return;
    const struct cmd_dl_sdu_hdr *h = (const struct cmd_dl_sdu_hdr *)buf;
    uint32_t hdr = sizeof(*h);
    if (len < hdr + h->sdu_len) return;
    /* Forward the entire command record (including header) onto the
     * DL pipeline ring; l2_worker consumes from dl_in_ring. */
    (void)gnb_ring_enqueue(s->dl_in_ring, buf, len);
}

static void dispatch_cmd(struct gnb_up_state *s,
                         const uint8_t *buf, uint32_t len) {
    if (len < 4u) return;
    uint32_t cmd_type;
    memcpy(&cmd_type, buf, sizeof(cmd_type));
    switch (cmd_type) {
    case CMD_PING:
        if (len >= sizeof(struct cmd_ping))
            handle_ping(s, (const struct cmd_ping *)buf);
        break;
    case CMD_UE_CONTEXT_SETUP:
        handle_ue_setup(s, buf, len);
        break;
    case CMD_UE_CONTEXT_RELEASE:
        if (len >= sizeof(struct cmd_ue_release))
            handle_ue_release(s, (const struct cmd_ue_release *)buf);
        break;
    case CMD_PDCP_ESTABLISH:
    case CMD_PDCP_REESTABLISH:
    case CMD_PDCP_SUSPEND:
    case CMD_PDCP_RELEASE:
        if (len >= sizeof(struct cmd_pdcp_lifecycle))
            handle_pdcp_lifecycle(s, (const struct cmd_pdcp_lifecycle *)buf);
        break;
    case CMD_SDAP_ESTABLISH:
    case CMD_SDAP_RELEASE:
        if (len >= sizeof(struct cmd_sdap_lifecycle))
            handle_sdap_lifecycle(s, (const struct cmd_sdap_lifecycle *)buf);
        break;
    case CMD_DL_SDU:
        handle_dl_sdu(s, buf, len);
        break;
    case CMD_SHUTDOWN:
        atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
        break;
    default:
        break; /* unknown / not handled here */
    }
}

static void forward_ul_sdus(struct gnb_up_state *s, uint8_t *buf) {
    for (;;) {
        uint32_t len = 0;
        if (gnb_ring_dequeue(s->ul_out_ring, buf, s->ring_slot_bytes,
                             &len) != 0) break;
        (void)gnb_ring_enqueue(s->event_ring, buf, len);
    }
}

void *cp_ipc_loop(void *arg) {
    struct gnb_up_state *s = (struct gnb_up_state *)arg;
    uint8_t *buf = s->cp_ipc_buf;
    struct timespec idle = { .tv_sec = 0, .tv_nsec = (long)s->l2_idle_nanoseconds };
    while (!atomic_load_explicit(&s->cp_ipc_stop, memory_order_acquire)) {
        int progress = 0;
        uint32_t len = 0;
        if (gnb_ring_dequeue(s->cmd_ring, buf, s->ring_slot_bytes,
                             &len) == 0) {
            dispatch_cmd(s, buf, len);
            progress = 1;
        }
        forward_ul_sdus(s, buf);
        if (!progress) nanosleep(&idle, NULL);
    }
    return NULL;
}
