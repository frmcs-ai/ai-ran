/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_rlc_bind.c - the O-DU's RLC entities (odu/c/src/rlc) behind the
 * scheduler's RLC seam (plan.h, struct plan_rlc_api). The scheduler never
 * sees an entity; everything RLC-specific - the entity table, the STATUS
 * PDU routed to the transmitting side, the delivered SDUs - is here.
 */
#include "plan/plan.h"
#include "rlc/rlc_entity.h"
#include "rlc/rlc_ent_table.h"
#include <errno.h>
#include <string.h>

/* The SDUs of the last call, handed to the scheduler by pointer. */
static struct rlc_delivered_sdu g_rx[PLAN_RLC_RX_SDUS];

static void rx_out(struct plan_rlc_rx *out, uint32_t n, int status)
{
    out->n_sdu = n < PLAN_RLC_RX_SDUS ? n : PLAN_RLC_RX_SDUS;
    for (uint32_t i = 0; i < out->n_sdu; i++) { out->sdu[i] = g_rx[i].sdu; out->sdu_len[i] = g_rx[i].len; }
    out->status_due = (uint8_t)(status ? 1u : 0u);
}

static int b_establish(void *user, uint32_t ue_id, uint8_t lcid, const void *cfg, uint32_t cfg_len)
{
    (void)user;
    const uint64_t full = rlc_ent_full_rejects();   /* the table's refusals are counted apart */
    if (!cfg) {
        if (lcid != 1u) return -EINVAL;
        if (rlc_ent_establish_srb1_default(ue_id)) return 0;   /* TS 38.331 9.2.1 */
    } else {
        if (cfg_len != sizeof(struct rlc_entity_config)) return -EINVAL;
        if (rlc_ent_establish(ue_id, lcid, (const struct rlc_entity_config *)cfg)) return 0;
    }
    return rlc_ent_full_rejects() != full ? -ENOSPC : -EINVAL;
}
static int b_reestablish(void *user, uint32_t ue_id, uint8_t lcid) { (void)user; return rlc_ent_reestablish(ue_id, lcid); }
static int b_release(void *user, uint32_t ue_id, uint8_t lcid) { (void)user; return rlc_ent_release(ue_id, lcid); }

static int b_mode(void *user, uint32_t ue_id, uint8_t lcid)
{
    (void)user;
    struct rlc_entity *e = rlc_ent_find(ue_id, lcid);
    if (!e) return PLAN_RLC_NONE;
    switch (rlc_entity_mode(e)) {
    case RLC_MODE_TM: return PLAN_RLC_TM;
    case RLC_MODE_UM: return PLAN_RLC_UM;
    case RLC_MODE_AM: return PLAN_RLC_AM;
    }
    return PLAN_RLC_NONE;
}

static uint32_t b_tx_volume(void *user, uint32_t ue_id, uint8_t lcid)
{
    (void)user;
    struct rlc_entity *e = rlc_ent_find(ue_id, lcid);
    return e ? rlc_entity_tx_data_volume(e) : 0u;
}

static int b_status_pdu(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms, uint32_t room,
                        uint8_t *out, uint32_t *len)
{
    (void)user;
    struct rlc_entity *e = rlc_ent_find(ue_id, lcid);
    return e ? rlc_entity_build_status(e, now_ms, out, room, len) : -ENOENT;
}

static int b_form_pdu(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms,
                      const uint8_t *sdu, uint32_t sdu_len, uint32_t sdu_off, uint32_t room,
                      uint8_t *out, uint32_t cap, uint32_t *len, uint32_t *consumed, int *last)
{
    (void)user;
    struct rlc_entity *e = rlc_ent_find(ue_id, lcid);
    return e ? rlc_entity_tx_form_pdu(e, now_ms, sdu, sdu_len, sdu_off, room, out, cap, len, consumed, last) : -ENOENT;
}

static int b_rx_pdu(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms,
                    const uint8_t *pdu, uint32_t len, struct plan_rlc_rx *out)
{
    (void)user;
    struct rlc_entity *e = rlc_ent_find(ue_id, lcid);
    if (!e) return -ENOENT;
    /* An RLC control PDU on an AM channel is the peer's STATUS report, for
     * this entity's transmitting side (TS 38.322 6.2.3.10: "When the
     * transmitting side of an AM RLC entity receives a STATUS PDU"); the
     * entity tells it from a data PDU (-EBADMSG for D/C = 1). */
    if (rlc_entity_mode(e) == RLC_MODE_AM) {
        int max_retx = 0; uint32_t n_acked = 0;
        if (rlc_entity_rx_status(e, now_ms, pdu, len, NULL, 0u, &n_acked, &max_retx) == 0) {
            out->was_status = 1u;
            /* The SDUs that reached maxRetxThreshold with this STATUS PDU
             * (rlc_entity_rx_status *rlf), each reported. */
            out->max_retx = (uint8_t)(max_retx > UINT8_MAX ? UINT8_MAX : max_retx);
            return 0;
        }
    }
    uint32_t n = 0; int status = 0;
    if (rlc_entity_rx_push(e, now_ms, pdu, len, g_rx, PLAN_RLC_RX_SDUS, &n, &status) != 0) return -EINVAL;
    rx_out(out, n, status);
    return 0;
}

static int b_tick(void *user, uint32_t ue_id, uint8_t lcid, uint64_t now_ms, struct plan_rlc_rx *out)
{
    (void)user;
    struct rlc_entity *e = rlc_ent_find(ue_id, lcid);
    if (!e) return -ENOENT;
    uint32_t n = 0; int status = 0;
    if (rlc_entity_tick(e, now_ms, g_rx, PLAN_RLC_RX_SDUS, &n, &status) != 0) return -EINVAL;
    rx_out(out, n, status);
    return 0;
}

static const struct plan_rlc_api g_api = {
    .user = NULL, .establish = b_establish, .reestablish = b_reestablish, .release = b_release,
    .mode = b_mode, .tx_volume = b_tx_volume, .status_pdu = b_status_pdu, .form_pdu = b_form_pdu,
    .rx_pdu = b_rx_pdu, .tick = b_tick,
};

const struct plan_rlc_api *plan_rlc_bind(void) { return &g_api; }
