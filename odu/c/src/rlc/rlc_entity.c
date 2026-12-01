/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_entity.c — §5.1 lifecycle + mode dispatch.
 */
#include "rlc/rlc_entity.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RLC
#include "common/gnb_log.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>

struct rlc_entity {
    enum rlc_mode mode;
    struct rlc_um_entity *um;
    struct rlc_am_entity *am;
    /* TM has no state. */
    struct rlc_entity_config cfg;
};

struct rlc_entity *rlc_entity_establish(const struct rlc_entity_config *cfg) {
    if (!cfg) return NULL;
    struct rlc_entity *e = (struct rlc_entity *)calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->mode = cfg->mode;
    e->cfg  = *cfg;
    if (cfg->mode == RLC_MODE_UM) {
        e->um = rlc_um_new(&cfg->um);
        if (!e->um) { free(e); return NULL; }
    } else if (cfg->mode == RLC_MODE_AM) {
        e->am = rlc_am_new(&cfg->am);
        if (!e->am) { free(e); return NULL; }
    }
    return e;
}

void rlc_entity_reestablish(struct rlc_entity *e) {
    if (!e) return;
    if (e->um) rlc_um_reset(e->um);
    if (e->am) rlc_am_reset(e->am);
}

void rlc_entity_release(struct rlc_entity *e) {
    if (!e) return;
    if (e->um) rlc_um_free(e->um);
    if (e->am) rlc_am_free(e->am);
    free(e);
}

enum rlc_mode rlc_entity_mode(const struct rlc_entity *e) {
    return e ? e->mode : RLC_MODE_TM;
}

enum rlc_upper_layer rlc_entity_upper_layer(const struct rlc_entity *e) {
    return e ? e->cfg.upper_layer : RLC_UL_PDCP;
}

uint8_t rlc_entity_path_index(const struct rlc_entity *e) {
    return e ? e->cfg.multi_path_index : 0u;
}

int rlc_entity_tx_form_pdu(struct rlc_entity *e, uint64_t now_ms,
                           const uint8_t *sdu, uint32_t sdu_len,
                           uint32_t offset, uint32_t pdu_budget,
                           uint8_t *out, uint32_t cap, uint32_t *out_len,
                           uint32_t *consumed, int *last)
{
    if (!e) return -EINVAL;
    switch (e->mode) {
    case RLC_MODE_TM:
        /* §5.2.1.1.1: no segmentation, no headers. Whole SDU must
         * fit in the MAC budget. */
        if (offset != 0) return -EINVAL;
        if (sdu_len > pdu_budget) return -ENOSPC;
        int rc = rlc_tmd_encode(sdu, sdu_len, out, cap, out_len);
        if (rc != 0) return rc;
        *consumed = sdu_len;
        *last = 1;
        (void)now_ms;
        return 0;
    case RLC_MODE_UM:
        return rlc_um_tx_form_pdu(e->um, sdu, sdu_len, offset, pdu_budget,
                                  out, cap, out_len, consumed, last);
    case RLC_MODE_AM:
        return rlc_am_tx_form_pdu(e->am, now_ms, sdu, sdu_len, offset,
                                  pdu_budget, out, cap, out_len,
                                  consumed, last);
    }
    return -EINVAL;
}

int rlc_entity_rx_push(struct rlc_entity *e, uint64_t now_ms,
                       const uint8_t *pdu, uint32_t len,
                       struct rlc_delivered_sdu *out, uint32_t cap,
                       uint32_t *n_delivered, int *status_triggered)
{
    if (!e || !n_delivered || !status_triggered) return -EINVAL;
    *status_triggered = 0;
    switch (e->mode) {
    case RLC_MODE_TM: {
        /* §5.2.1.2.1: "deliver the TMD PDU without any modification to
         * upper layer." §6.2.2.2 "TMD PDU consists only of a Data field
         * and does not consist of any RLC headers", so the whole PDU is
         * the SDU — but §6.2.3.2 still bounds it ("The maximum Data
         * field size is the maximum size of a PDCP PDU"), and anything
         * longer is a §5.6.1 invalid value to "discard", not something
         * to memcpy past the end of out[0].sdu. */
        *n_delivered = 0;
        if (!pdu || len > GNB_RLC_SDU_CAPACITY_BYTES) { (void)now_ms; return 0; }
        if (*n_delivered < cap) {
            out[0].sn = 0;
            out[0].segmented = 0;
            out[0].len = len;
            if (len) memcpy(out[0].sdu, pdu, len);
            *n_delivered = 1;
        }
        (void)now_ms;
        return 0;
    }
    case RLC_MODE_UM:
        return rlc_um_rx_push(e->um, now_ms, pdu, len,
                              out, cap, n_delivered);
    case RLC_MODE_AM:
        return rlc_am_rx_push(e->am, now_ms, pdu, len,
                              out, cap, n_delivered, status_triggered);
    }
    return -EINVAL;
}

int rlc_entity_build_status(struct rlc_entity *e, uint64_t now_ms,
                            uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!e) return -EINVAL;
    if (e->mode != RLC_MODE_AM) return -ENOTSUP;
    return rlc_am_rx_build_status(e->am, now_ms, out, cap, out_len);
}

int rlc_entity_rx_status(struct rlc_entity *e, uint64_t now_ms,
                         const uint8_t *status_pdu, uint32_t len,
                         uint32_t *delivered_sns, uint32_t cap,
                         uint32_t *n_delivered, int *rlf)
{
    if (!e || !rlf) return -EINVAL;
    if (e->mode != RLC_MODE_AM) return -ENOTSUP;
    return rlc_am_handle_status(e->am, now_ms, status_pdu, len,
                                delivered_sns, cap, n_delivered, rlf);
}

int rlc_entity_tx_discard_sdu(struct rlc_entity *e, uint32_t sn) {
    if (!e) return -EINVAL;
    if (e->mode == RLC_MODE_AM) return rlc_am_tx_discard_sdu(e->am, sn);
    /* §5.4 UM/TM: the upper-layer buffer is at PDCP; no-op here. */
    (void)sn;
    return 0;
}

uint32_t rlc_entity_tx_data_volume(const struct rlc_entity *e) {
    if (!e) return 0;
    if (e->mode == RLC_MODE_AM) return rlc_am_tx_data_volume(e->am);
    /* UM/TM have no RLC-side TX buffer in this design. */
    return 0;
}

uint32_t rlc_entity_tx_data_volume_delay_critical(const struct rlc_entity *e) {
    if (!e || e->mode != RLC_MODE_AM) return 0;
    return rlc_am_tx_data_volume_delay_critical(e->am);
}

uint32_t rlc_entity_tx_data_volume_dsr(const struct rlc_entity *e,
                                       uint8_t threshold_tier)
{
    if (!e || e->mode != RLC_MODE_AM) return 0;
    return rlc_am_tx_data_volume_dsr(e->am, threshold_tier);
}

int rlc_entity_tx_set_sdu_attrs(struct rlc_entity *e, uint32_t sn,
                                uint8_t delay_critical, uint8_t dsr_tier)
{
    if (!e) return -EINVAL;
    if (e->mode != RLC_MODE_AM) return 0;
    return rlc_am_tx_set_sdu_attrs(e->am, sn, delay_critical, dsr_tier);
}

int rlc_entity_tx_remaining_time_poll(struct rlc_entity *e, uint32_t sn) {
    if (!e) return -EINVAL;
    if (e->mode != RLC_MODE_AM) return 0;
    return rlc_am_tx_remaining_time_poll(e->am, sn);
}

int rlc_entity_tx_remaining_time_retx(struct rlc_entity *e, uint32_t sn) {
    if (!e) return -EINVAL;
    if (e->mode != RLC_MODE_AM) return 0;
    return rlc_am_tx_remaining_time_retx(e->am, sn);
}

void rlc_entity_tx_ltm_cell_switch(struct rlc_entity *e) {
    if (!e || e->mode != RLC_MODE_AM) return;
    rlc_am_tx_ltm_cell_switch(e->am);
}

int rlc_entity_tick(struct rlc_entity *e, uint64_t now_ms,
                    struct rlc_delivered_sdu *out, uint32_t cap,
                    uint32_t *n_delivered, int *status_triggered)
{
    if (!e || !n_delivered || !status_triggered) return -EINVAL;
    *n_delivered = 0;
    *status_triggered = 0;
    switch (e->mode) {
    case RLC_MODE_TM:
        return 0;
    case RLC_MODE_UM:
        return rlc_um_tick(e->um, now_ms, out, cap, n_delivered);
    case RLC_MODE_AM:
        return rlc_am_tick(e->am, now_ms, out, cap, n_delivered,
                           status_triggered);
    }
    return -EINVAL;
}
