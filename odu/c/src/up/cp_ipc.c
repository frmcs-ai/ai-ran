/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * cp_ipc.c — CP-IPC worker thread for the ODU.
 *
 * Drains the CP->UP command ring, dispatches to per-command handlers,
 * and pumps downstream rings (rx, l2_out) onto the event ring.
 *
 * ODU scope: no PDCP / SDAP lifecycle handlers — those layers don't
 * exist here.
 */
#include "cp_ipc.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_UP
#include "common/gnb_log.h"
#include "common/cmds.h"
#include "sched/gnb_si_store.h"
#include "mac/mac_rar.h"
#include "events.h"
#include "common/ring.h"
#include "common/ue_table.h"
#include "common/l2_msg.h"
#include "rlc/rlc_entity.h"
#include "nfapi/nfapi_p7.h"
#include "rlc/rlc_ent_table.h"
#include "plan/plan.h"

#include <stdatomic.h>
#include <stdint.h>
#include <string.h>
#include <time.h>

/* One ordered stream to the L2 worker (common/l2_msg.h). */
static void l2_in_push(struct gnb_up_state *s, uint32_t rec_type, const void *rec, uint32_t len)
{
    uint8_t buf[GNB_RING_SLOT_CAPACITY_BYTES];
    if (sizeof(struct l2_in_rec_hdr) + len > sizeof(buf)) return;
    struct l2_in_rec_hdr *h = (struct l2_in_rec_hdr *)buf;
    h->rec_type = rec_type;
    memcpy(buf + sizeof(*h), rec, len);
    (void)gnb_ring_enqueue(s->l2_in_ring, buf, (uint32_t)(sizeof(*h) + len));
}

static void handle_ping(struct gnb_up_state *s, const struct cmd_ping *cp) {
    struct ev_pong ep = {
        .ev_type = EV_PONG,
        .nonce   = cp->nonce,
    };
    (void)gnb_ring_enqueue(s->event_ring, &ep, sizeof(ep));
}

static void post_ue_ack(struct gnb_up_state *s, uint32_t ev_type,
                        uint32_t ue_id, int rc) {
    struct ev_ue_ctx_ack ack = {
        .ev_type = ev_type,
        .ue_id   = ue_id,
        .rc      = (int32_t)rc,
    };
    (void)gnb_ring_enqueue(s->event_ring, &ack, sizeof(ack));
}

static void handle_ue_setup(struct gnb_up_state *s,
                            const uint8_t *buf, uint32_t len) {
    if (len < sizeof(struct cmd_ue_setup_hdr)) return;
    const struct cmd_ue_setup_hdr *h = (const struct cmd_ue_setup_hdr *)buf;
    uint32_t hdr = (uint32_t)sizeof(*h);
    if (len < hdr + h->cfg_len) return;
    const void *cfg = h->cfg_len ? (buf + hdr) : NULL;
    int rc = ue_create(h->ue_id, cfg, h->cfg_len);
    post_ue_ack(s, EV_UE_CONTEXT_SETUP_COMPLETE, h->ue_id, rc);
}

static void handle_ue_release(struct gnb_up_state *s,
                              const struct cmd_ue_release *c) {
    int rc = ue_release(c->ue_id);
    /* HARQ soft buffers belong to the L2 worker thread — route the
     * flush through the UCI ring (op=3) instead of touching the
     * table cross-thread. */
    struct l2_harq_fb_hdr h = { .ue_id = c->ue_id, .op = 3u };
    l2_in_push(s, L2_IN_REC_CTRL, &h, sizeof(h));
    post_ue_ack(s, EV_UE_CONTEXT_RELEASE_COMPLETE, c->ue_id, rc);
}

static void handle_nfapi_tx(struct gnb_up_state *s,
                            const uint8_t *buf, uint32_t len) {
    if (len < sizeof(struct cmd_nfapi_tx_hdr)) return;
    const struct cmd_nfapi_tx_hdr *h = (const struct cmd_nfapi_tx_hdr *)buf;
    uint32_t hdr = (uint32_t)sizeof(*h);
    if (len < hdr + h->body_len) return;
    (void)gnb_ring_enqueue(s->tx_ring, buf + hdr, h->body_len);
}

/* DL SDU lands in cp_ipc, gets re-published onto l2_in_ring stripped
 * of the cmd header. The L2 worker owns everything below (RLC -> MAC
 * -> nFAPI). */
static void handle_dl_sdu(struct gnb_up_state *s,
                          const uint8_t *buf, uint32_t len)
{
    if (len < sizeof(struct cmd_dl_sdu_hdr)) return;
    const struct cmd_dl_sdu_hdr *h = (const struct cmd_dl_sdu_hdr *)buf;
    uint32_t hdr = (uint32_t)sizeof(*h);
    if (len < hdr + h->sdu_len) return;

    uint8_t out[sizeof(struct l2_dl_req_hdr) + 2000];
    if (sizeof(struct l2_dl_req_hdr) + h->sdu_len > sizeof(out)) return;
    struct l2_dl_req_hdr *lh = (struct l2_dl_req_hdr *)out;
    lh->ue_id   = h->ue_id;
    lh->drb_id  = h->drb_id;
    lh->lcid    = h->lcid;
    lh->pdu_len = h->sdu_len;
    if (h->sdu_len) memcpy(out + sizeof(*lh), buf + hdr, h->sdu_len);
    l2_in_push(s, L2_IN_REC_DL_SDU, out, (uint32_t)(sizeof(*lh) + h->sdu_len));
}

/* DL RRC container -> DL pipeline on the SRB's LCID.
 *
 * TS 38.473 §8.4.2: "The purpose of the DL RRC Message Transfer
 * procedure is to transfer an RRC message" and "The gNB-CU initiates
 * the procedure by sending a DL RRC MESSAGE TRANSFER message." The DU
 * is the receiver here, so this is where that message becomes air
 * traffic; SRB->LCID identity per TS 38.321 Table 6.2.1-1. Reuses the
 * l2_dl_req path: drb_id 0 marks an SRB. */
static void handle_dl_rrc(struct gnb_up_state *s,
                          const uint8_t *buf, uint32_t len)
{
    if (len < sizeof(struct cmd_dl_rrc_hdr)) return;
    const struct cmd_dl_rrc_hdr *h = (const struct cmd_dl_rrc_hdr *)buf;
    uint32_t hdr = (uint32_t)sizeof(*h);
    if (len < hdr + h->pdu_len) return;

    uint8_t out[sizeof(struct l2_dl_req_hdr) + 2000];
    if (sizeof(struct l2_dl_req_hdr) + h->pdu_len > sizeof(out)) return;
    struct l2_dl_req_hdr *lh = (struct l2_dl_req_hdr *)out;
    lh->ue_id   = h->ue_id;
    lh->drb_id  = 0;
    lh->lcid    = h->srb_id;
    lh->pdu_len = h->pdu_len;
    if (h->pdu_len) memcpy(out + sizeof(*lh), buf + hdr, h->pdu_len);
    l2_in_push(s, L2_IN_REC_DL_SDU, out, (uint32_t)(sizeof(*lh) + h->pdu_len));
}

static void handle_inject_ul_tb(struct gnb_up_state *s,
                                const uint8_t *buf, uint32_t len)
{
    if (len < sizeof(struct cmd_inject_ul_tb_hdr)) return;
    const struct cmd_inject_ul_tb_hdr *h =
        (const struct cmd_inject_ul_tb_hdr *)buf;
    uint32_t hdr = (uint32_t)sizeof(*h);
    if (len < hdr + h->tb_len) return;

    uint8_t out[sizeof(struct l2_ul_req_hdr) + 2000];
    if (sizeof(struct l2_ul_req_hdr) + h->tb_len > sizeof(out)) return;
    struct l2_ul_req_hdr *lh = (struct l2_ul_req_hdr *)out;
    lh->ue_id    = h->ue_id;
    lh->drb_id   = h->drb_id;
    lh->reserved = 0;
    lh->tb_len   = h->tb_len;
    if (h->tb_len) memcpy(out + sizeof(*lh), buf + hdr, h->tb_len);
    l2_in_push(s, L2_IN_REC_UL_TB, out, (uint32_t)(sizeof(*lh) + h->tb_len));
}

static void handle_harq_feedback(struct gnb_up_state *s,
                                 const uint8_t *buf, uint32_t len,
                                 int nack)
{
    if (len < sizeof(struct cmd_harq_feedback)) return;
    const struct cmd_harq_feedback *c = (const struct cmd_harq_feedback *)buf;
    struct l2_harq_fb_hdr h = {
        .ue_id    = c->ue_id,
        .harq_pid = c->harq_pid,
        .op       = nack ? 1u : 0u,
    };
    l2_in_push(s, L2_IN_REC_CTRL, &h, sizeof(h));
}

/* CQI reports ride the same ring as HARQ feedback (op=2) so all UCI
 * processing stays on the L2 worker thread. */
static void handle_cqi_report(struct gnb_up_state *s,
                              const uint8_t *buf, uint32_t len)
{
    if (len < sizeof(struct cmd_cqi_report)) return;
    const struct cmd_cqi_report *c = (const struct cmd_cqi_report *)buf;
    struct l2_harq_fb_hdr h = {
        .ue_id = c->ue_id,
        .op    = 2u,
        .cqi   = (uint8_t)(c->cqi > 15u ? 15u : c->cqi),
    };
    l2_in_push(s, L2_IN_REC_CTRL, &h, sizeof(h));
}

static void pump_l2_out_ring(struct gnb_up_state *s)
{
    uint8_t in[GNB_RING_SLOT_CAPACITY_BYTES];
    uint32_t in_len = 0;
    if (gnb_ring_dequeue(s->l2_out_ring, in, sizeof(in), &in_len) != 0) {
        return;
    }
    if (in_len < sizeof(uint32_t)) return;
    uint32_t rec_type;
    memcpy(&rec_type, in, sizeof(rec_type));

    switch (rec_type) {
    case L2_OUT_REC_UL_SDU: {
        if (in_len < sizeof(struct l2_ul_sdu_hdr)) return;
        const struct l2_ul_sdu_hdr *lh = (const struct l2_ul_sdu_hdr *)in;
        uint32_t payload_off = (uint32_t)sizeof(*lh);
        if (in_len < payload_off + lh->sdu_len) return;

        uint8_t out[GNB_RING_SLOT_CAPACITY_BYTES];
        if (sizeof(struct ev_ul_sdu_hdr) + lh->sdu_len > sizeof(out)) return;
        struct ev_ul_sdu_hdr *eh = (struct ev_ul_sdu_hdr *)out;
        eh->ev_type  = EV_UL_SDU;
        eh->ue_id    = lh->ue_id;
        eh->drb_id   = lh->drb_id;
        eh->lcid     = lh->lcid;
        eh->sn       = lh->sn;
        eh->sdu_len  = lh->sdu_len;
        eh->reserved = 0;
        if (lh->sdu_len) memcpy(out + sizeof(*eh), in + payload_off, lh->sdu_len);
        (void)gnb_ring_enqueue(s->event_ring, out,
                               (uint32_t)(sizeof(*eh) + lh->sdu_len));
        break;
    }
    case L2_OUT_REC_UL_GRANT: {
        if (in_len < sizeof(struct l2_ul_grant_hdr)) return;
        const struct l2_ul_grant_hdr *gh = (const struct l2_ul_grant_hdr *)in;
        struct ev_ul_grant ev = {
            .ev_type     = EV_UL_GRANT,
            .ue_id       = gh->ue_id,
            .grant_bytes = gh->grant_bytes,
            .mcs         = gh->mcs,
            .n_prb       = gh->n_prb,
            .reserved    = 0,
        };
        (void)gnb_ring_enqueue(s->event_ring, &ev, sizeof(ev));
        break;
    }
    case L2_OUT_REC_RLC_FAILURE: {
        if (in_len < sizeof(struct l2_rlc_failure_hdr)) return;
        const struct l2_rlc_failure_hdr *fh = (const struct l2_rlc_failure_hdr *)in;
        /* maxRetxThreshold is an AM entity's (TS 38.322 5.3.2). */
        struct ev_rlc_failure ev = { .ev_type = EV_RLC_FAILURE, .ue_id = fh->ue_id,
                                     .bearer_id = fh->lcid, .rlc_mode = (uint8_t)RLC_MODE_AM };
        (void)gnb_ring_enqueue(s->event_ring, &ev, sizeof(ev));
        break;
    }
    case L2_OUT_REC_UE_LOST: {
        if (in_len < sizeof(struct l2_ue_lost_hdr)) return;
        const struct l2_ue_lost_hdr *lh = (const struct l2_ue_lost_hdr *)in;
        struct ev_ue_inactivity ev = { .ev_type = EV_UE_INACTIVITY, .ue_id = lh->ue_id };
        (void)gnb_ring_enqueue(s->event_ring, &ev, sizeof(ev));
        break;
    }
    default:
        break;
    }
}

/* RLC entity lifecycle. TS 38.322 §5.1.1: "When upper layers request
 * an RLC entity establishment, the UE shall: - establish a RLC entity;
 * - set the state variables of the RLC entity to initial values" -- the
 * gNB side mirrors it, and "initial values" is the load-bearing half:
 * a reused entity carrying old state desynchronises the peer. Driven by
 * F1AP UE context setup / modify (per-LCID RLC-Config). */
/* The scheduler owns the RLC entities and runs on the L2 worker: the
 * lifecycle rides the worker's ordered stream (plan.h, Threading). */
static void post_rlc(struct gnb_up_state *s, uint32_t ue_id, uint8_t lcid, uint8_t op,
                     const struct rlc_entity_config *cfg)
{
    uint8_t rec[sizeof(struct l2_rlc_rec) + sizeof(struct rlc_entity_config)];
    struct l2_rlc_rec *r = (struct l2_rlc_rec *)rec;
    r->ue_id = ue_id; r->lcid = lcid; r->op = op;
    r->cfg_len = cfg ? (uint16_t)sizeof(*cfg) : 0u;
    if (cfg) memcpy(rec + sizeof(*r), cfg, sizeof(*cfg));
    l2_in_push(s, L2_IN_REC_RLC, rec, (uint32_t)(sizeof(*r) + r->cfg_len));
}

static void handle_rlc_lifecycle(struct gnb_up_state *s,
                                 const uint8_t *buf, uint32_t len,
                                 uint32_t cmd_type)
{
    if (len < sizeof(struct cmd_rlc_lifecycle)) return;
    const struct cmd_rlc_lifecycle *c = (const struct cmd_rlc_lifecycle *)buf;

    if (cmd_type == CMD_RLC_RELEASE) {
        post_rlc(s, c->ue_id, c->lcid, L2_RLC_RELEASE, NULL);
        return;
    }
    if (cmd_type == CMD_RLC_REESTABLISH) {
        post_rlc(s, c->ue_id, c->lcid, L2_RLC_REESTABLISH, NULL);
        return;
    }
    struct rlc_entity_config cfg = {0};
    switch (c->mode) {
    case 0: cfg.mode = RLC_MODE_TM; break;
    case 1: cfg.mode = RLC_MODE_UM; break;
    case 2: cfg.mode = RLC_MODE_AM; break;
    default:
        /* Local TS 38.322 V19.3.0 clauses 4.2.1 and 5.1.1 define
         * distinct TM, UM and AM entity types. An unknown upper-layer
         * value cannot be converted to TM: that changes the on-air PDU
         * format while making establishment appear successful. */
        GNB_ERROR("rlc-establish-invalid-mode",
                  "ue-id=%u lcid=%u mode=%u: refusing unknown RLC mode",
                  c->ue_id, c->lcid, c->mode);
        return;
    }
    if (cfg.mode == RLC_MODE_UM) {
        /* Local TS 38.322 V19.3.0 clause 6.2.3.3: UMD SN length is
         * configurable as 6 or 12 bits. Do not turn every invalid value
         * into 6 bits; the peer would parse a different header. */
        if (c->sn_size == 6u) cfg.um.sn_size = RLC_UM_SN6;
        else if (c->sn_size == 12u) cfg.um.sn_size = RLC_UM_SN12;
        else {
            GNB_ERROR("rlc-establish-invalid-um-sn",
                      "ue-id=%u lcid=%u sn-size=%u: UM requires 6 or 12 bits",
                      c->ue_id, c->lcid, c->sn_size);
            return;
        }
        cfg.um.t_reassembly_ms = c->t_reassembly_ms;
    } else if (cfg.mode == RLC_MODE_AM) {
        /* The same clause fixes the AMD alternatives at 12 or 18 bits. */
        if (c->sn_size == 12u) cfg.am.sn_size = RLC_AM_SN12;
        else if (c->sn_size == 18u) cfg.am.sn_size = RLC_AM_SN18;
        else {
            GNB_ERROR("rlc-establish-invalid-am-sn",
                      "ue-id=%u lcid=%u sn-size=%u: AM requires 12 or 18 bits",
                      c->ue_id, c->lcid, c->sn_size);
            return;
        }
        cfg.am.t_reassembly_ms       = c->t_reassembly_ms;
        cfg.am.t_poll_retransmit_ms  = c->t_poll_retransmit_ms;
        cfg.am.t_status_prohibit_ms  = c->t_status_prohibit_ms;
        cfg.am.poll_pdu              = c->poll_pdu;
        cfg.am.poll_byte             = c->poll_byte;
        cfg.am.max_retx_threshold    = c->max_retx_threshold;
    }
    post_rlc(s, c->ue_id, c->lcid, L2_RLC_ESTABLISH, &cfg);
}

/* MAC entity lifecycle. TS 38.321 §5.11: "When a reconfiguration of
 * the MAC entity is requested by upper layers, the MAC entity shall:
 * 1> initialize the corresponding HARQ entity upon addition of an
 * SCell; ... 1> apply immediately the configurations received from
 * upper layers for other parameters." §5.12 is the reset. */
static void handle_mac_lifecycle(struct gnb_up_state *s,
                                 const uint8_t *buf, uint32_t len,
                                 uint32_t cmd_type)
{
    (void)s;
    if (len < sizeof(struct cmd_mac_lifecycle)) return;
    const struct cmd_mac_lifecycle *c = (const struct cmd_mac_lifecycle *)buf;
    if (cmd_type == CMD_MAC_RELEASE) {
        struct l2_harq_fb_hdr h = { .ue_id = c->ue_id, .op = 3u };
        l2_in_push(s, L2_IN_REC_CTRL, &h, sizeof(h));
        return;
    }
    if (cmd_type == CMD_MAC_RESET) return;   /* TS 38.321 5.12: the UE's MAC resets; the DU keeps its record */
    /* The scheduler core binds the DU UE id to the C-RNTI on its own
     * thread (op 5 on the worker's stream). */
    {
        struct l2_harq_fb_hdr h = { .ue_id = c->ue_id, .op = 5u, .c_rnti = c->c_rnti };
        l2_in_push(s, L2_IN_REC_CTRL, &h, sizeof(h));
    }
    /* RRC connection establishment activates SRB1. Install the local
     * TS 38.331 clause 9.2.1 default at this explicit upper-layer event,
     * which satisfies local TS 38.322 V19.3.0 clause 5.1.1. Data-path
     * lookups are find-only and cannot manufacture an RLC entity. */
    post_rlc(s, c->ue_id, 1u, L2_RLC_SRB1, NULL);
}

static void handle_lch_qos_config(struct gnb_up_state *s,
                                  const uint8_t *buf, uint32_t len)
{
    if (len < sizeof(struct cmd_lch_qos_config)) return;
    const struct cmd_lch_qos_config *c =
        (const struct cmd_lch_qos_config *)buf;
    struct l2_harq_fb_hdr h = {
        .ue_id = c->ue_id, .op = 4u, .c_rnti = c->c_rnti,
        .lcid = c->lcid, .lcg = c->lcg, .priority = c->priority,
        .fiveqi = c->fiveqi, .bsd_ms = c->bsd_ms,
        .pbr_kbps = c->pbr_kbps, .qfi = c->qfi,
        .sst = c->sst, .sd_present = c->sd_present, .sd = c->sd,
    };
    l2_in_push(s, L2_IN_REC_CTRL, &h, sizeof(h));
}

/* Decode an inbound nFAPI RACH.ind and hand each detected preamble to
 * the l2_worker (over ra_ring) to build a Msg2 RAR. tx_ring and the slot
 * clock are l2_worker-owned, so the RAR cannot be emitted from here. The
 * frame is still forwarded to Go as EV_NFAPI_RX by the caller. */
static void route_rach_ind(struct gnb_up_state *s,
                           const uint8_t *frame, uint32_t len) {
    if (len < NFAPI_HDR_LEN) return;
    struct nfapi_hdr h;
    if (nfapi_hdr_decode(frame, len, &h) != 0) return;
    if (h.msg_id != NFAPI_MSG_RACH_IND) return;

    struct nfapi_rach_ind ri;
    if (nfapi_rach_ind_decode(frame + NFAPI_HDR_LEN, len - NFAPI_HDR_LEN, &ri) != 0)
        return;
    for (uint32_t p = 0; p < ri.n_pdus; p++) {
        const struct nfapi_rach_pdu *pd = &ri.pdus[p];
        for (uint32_t k = 0; k < pd->n_preambles; k++) {
            struct ra_request rr = {
                .phy_id         = h.phy_id,
                .phy_cell_id    = pd->phy_cell_id,
                .sfn            = ri.sfn,
                .slot           = ri.slot,
                .timing_adv     = pd->preambles[k].timing_adv,
                .preamble_index = pd->preambles[k].preamble_index,
                .symbol_index   = pd->symbol_index,
                .freq_index     = pd->freq_index,
            };
            (void)gnb_ring_enqueue(s->ra_ring, &rr, sizeof(rr));
        }
    }
}

static void pump_rx_ring(struct gnb_up_state *s) {
    uint8_t body[GNB_RING_SLOT_CAPACITY_BYTES];
    uint32_t body_len = 0;
    if (gnb_ring_dequeue(s->rx_ring, body, sizeof(body), &body_len) != 0) {
        return;
    }
    route_rach_ind(s, body, body_len);
    uint8_t out[GNB_RING_SLOT_CAPACITY_BYTES];
    if (sizeof(struct ev_nfapi_rx_hdr) + body_len > sizeof(out)) return;
    struct ev_nfapi_rx_hdr *eh = (struct ev_nfapi_rx_hdr *)out;
    eh->ev_type  = EV_NFAPI_RX;
    eh->body_len = body_len;
    memcpy(out + sizeof(*eh), body, body_len);
    (void)gnb_ring_enqueue(s->event_ring, out,
                           (uint32_t)(sizeof(*eh) + body_len));
}

void *cp_ipc_loop(void *arg) {
    struct gnb_up_state *s = (struct gnb_up_state *)arg;

    uint8_t buf[GNB_RING_SLOT_CAPACITY_BYTES];
    const uint32_t idle_us = s->worker_idle_sleep_us;
    const struct timespec idle = {
        .tv_sec = (time_t)(idle_us / 1000000u),
        .tv_nsec = (long)(idle_us % 1000000u) * 1000L
    };

    while (!atomic_load_explicit(&s->cp_ipc_stop, memory_order_acquire)) {
        pump_rx_ring(s);
        pump_l2_out_ring(s);

        uint32_t len = 0;
        int rc = gnb_ring_dequeue(s->cmd_ring, buf, sizeof(buf), &len);
        if (rc != 0 || len < sizeof(uint32_t)) {
            nanosleep(&idle, NULL);
            continue;
        }
        uint32_t cmd_type;
        memcpy(&cmd_type, buf, sizeof(uint32_t));
        switch (cmd_type) {
        case CMD_PING:
            if (len >= sizeof(struct cmd_ping)) {
                handle_ping(s, (const struct cmd_ping *)buf);
            }
            break;
        case CMD_UE_CONTEXT_SETUP:
            handle_ue_setup(s, buf, len);
            break;
        case CMD_UE_CONTEXT_RELEASE:
            if (len >= sizeof(struct cmd_ue_release)) {
                handle_ue_release(s, (const struct cmd_ue_release *)buf);
            }
            break;
        case CMD_NFAPI_TX:
            handle_nfapi_tx(s, buf, len);
            break;
        case CMD_DL_SDU:
            handle_dl_sdu(s, buf, len);
            break;
        case CMD_DL_RRC_MESSAGE:
            handle_dl_rrc(s, buf, len);
            break;
        case CMD_SI_BROADCAST:
            if (len >= sizeof(struct cmd_si_broadcast_hdr)) {
                const struct cmd_si_broadcast_hdr *c =
                    (const struct cmd_si_broadcast_hdr *)buf;
                if (len >= sizeof(*c) + c->payload_len) {
                    int rc = c->schedule_present > 1u ? -1 : 0;
                    if (rc == 0 && c->si_type >= 2u &&
                        (c->enable || c->payload_len) &&
                        !c->schedule_present) {
                        /* Other SI cannot be stored or enabled without
                         * the exact SIB1 schedule, even if a malformed
                         * internal command bypasses the public API. */
                        rc = -1;
                    }
                    if (rc == 0) {
                        struct gnb_si_schedule schedule;
                        memcpy(&schedule, &c->schedule, sizeof(schedule));
                        rc = plan_si_set(c->si_type, c->payload_len ? buf + sizeof(*c) : NULL, c->payload_len,
                                         c->schedule_present ? &schedule : NULL, c->enable);
                    }
                }
            }
            break;
        case CMD_INJECT_UL_TB:
            handle_inject_ul_tb(s, buf, len);
            break;
        case CMD_HARQ_ACK:
            handle_harq_feedback(s, buf, len, /*nack=*/0);
            break;
        case CMD_HARQ_NACK:
            handle_harq_feedback(s, buf, len, /*nack=*/1);
            break;
        case CMD_CQI_REPORT:
            handle_cqi_report(s, buf, len);
            break;
        case CMD_RLC_ESTABLISH:
        case CMD_RLC_REESTABLISH:
        case CMD_RLC_RELEASE:
            handle_rlc_lifecycle(s, buf, len, cmd_type);
            break;
        case CMD_MAC_ESTABLISH:
        case CMD_MAC_RESET:
        case CMD_MAC_RELEASE:
            handle_mac_lifecycle(s, buf, len, cmd_type);
            break;
        case CMD_LCH_QOS_CONFIG:
            handle_lch_qos_config(s, buf, len);
            break;
        case CMD_SHUTDOWN:
            atomic_store_explicit(&s->cp_ipc_stop, 1, memory_order_release);
            break;
        default:
            break;
        }
    }

    return NULL;
}
