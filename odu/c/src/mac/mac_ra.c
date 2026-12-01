/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ra.c — TS 38.321 §5.1 Random Access procedure.
 *
 * §5.1.1: "The Random Access procedure described in this clause is
 * initiated by a PDCCH order, by the MAC entity itself, or by RRC for
 * the events in accordance with TS 38.300 [2]. There is only one Random
 * Access procedure ongoing at any point in time in a MAC entity."
 *
 * One at a time per UE — which is what makes a per-TC-RNTI slot the
 * right shape for the gNB's side of it, rather than a queue.
 */
#include "mac/mac_ra.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

#include <errno.h>
#include <string.h>

void mac_ra_init(struct mac_ra_entity *e, const struct mac_ra_config *cfg) {
    if (!e || !cfg) return;
    memset(e, 0, sizeof(*e));
    e->cfg = *cfg;
    e->state = MAC_RA_IDLE;
}

int mac_ra_start(struct mac_ra_entity *e, uint64_t now_ms,
                 uint8_t *out_preamble_id, uint16_t *out_ra_rnti)
{
    if (!e || !out_preamble_id || !out_ra_rnti) return -EINVAL;
    /* This is the UE-side RA state machine (the UE/tester emulation),
     * NOT the gNB's RA handling — the gNB detects the preamble from the
     * real RACH.indication. §5.1.1 initialisation:
     * PREAMBLE_TRANSMISSION_COUNTER = 1 on a new procedure; §5.1.2
     * resource selection picks a preamble index. A deterministic
     * round-robin over 0..63 (rather than the spec's random draw) keeps
     * emulated attaches reproducible for test — a stronger property than
     * randomness here, not a shortcut. */
    if (e->state == MAC_RA_IDLE) {
        e->preamble_tx_counter = 1;
        e->pwr_ramp_counter    = 0;
    }
    e->last_preamble_id = (uint8_t)(e->last_preamble_id + 1) & 0x3Fu;
    *out_preamble_id    = e->last_preamble_id;
    /* §5.1.3 RA-RNTI = 1 + s_id + 14 × t_id + 14×80×f_id + 14×80×8×ul_carrier_id.
     * We don't track sfn/symbol here — emit a synthetic RA-RNTI
     * (caller can override via PHY binding). */
    *out_ra_rnti        = (uint16_t)(0x0001u + e->last_preamble_id);
    e->ra_rnti          = *out_ra_rnti;
    /* Set window deadline for RAR / MSGB. */
    uint32_t win = (e->cfg.type == MAC_RA_TYPE_2STEP) ?
                   e->cfg.msgb_window_ms : e->cfg.rar_window_ms;
    e->window_deadline_ms = now_ms + (uint64_t)win;
    if (e->cfg.type == MAC_RA_TYPE_2STEP) {
        e->state               = MAC_RA_WAIT_MSGB;
        e->msgb_window_running = 1;
        e->rar_window_running  = 0;
    } else {
        e->state              = MAC_RA_WAIT_RAR;
        e->rar_window_running = 1;
        e->msgb_window_running = 0;
    }
    return 0;
}

int mac_ra_on_rar(struct mac_ra_entity *e, uint16_t temp_c_rnti,
                  uint8_t ta_cmd, uint64_t now_ms)
{
    if (!e) return -EINVAL;
    if (e->state != MAC_RA_WAIT_RAR) return -EPROTO;
    e->temp_c_rnti            = temp_c_rnti;
    e->ta_cmd                 = (uint8_t)(ta_cmd & 0x3Fu);
    e->ta_valid               = 1;
    e->rar_window_running     = 0;
    /* §5.1.5 start ra-ContentionResolutionTimer on Msg3 transmission
     * (approximated here: starts on the RAR→Msg3 boundary). */
    e->cont_res_timer_running = 1;
    e->cont_res_timer_deadline =
        now_ms + (uint64_t)e->cfg.cont_res_timer_ms;
    e->state = MAC_RA_MSG3_TX;
    return 0;
}

int mac_ra_on_msgb(struct mac_ra_entity *e, uint16_t c_rnti) {
    if (!e) return -EINVAL;
    if (e->state != MAC_RA_WAIT_MSGB) return -EPROTO;
    e->temp_c_rnti          = c_rnti;
    e->msgb_window_running  = 0;
    e->state                = MAC_RA_SUCCESS;
    return 0;
}

static void mac_ra_fail_or_retry(struct mac_ra_entity *e) {
    e->preamble_tx_counter++;
    if (e->preamble_tx_counter > e->cfg.preamble_tx_max) {
        e->state = MAC_RA_FAILED;
    } else {
        e->state = MAC_RA_IDLE;
    }
    e->cont_res_timer_running = 0;
    e->rar_window_running     = 0;
    e->msgb_window_running    = 0;
}

int mac_ra_on_cont_res(struct mac_ra_entity *e, const uint8_t id[6]) {
    if (!e || !id) return -EINVAL;
    if (!e->cont_res_id_set) return 0; /* no stored ID to match */
    if (memcmp(e->cont_res_id, id, 6) == 0) {
        e->state                  = MAC_RA_SUCCESS;
        e->cont_res_timer_running = 0;
        return 1;
    }
    /* §5.1.5 mismatch → failure on this attempt. */
    mac_ra_fail_or_retry(e);
    return 0;
}

int mac_ra_on_pdcch_c_rnti(struct mac_ra_entity *e, uint16_t c_rnti) {
    if (!e) return -EINVAL;
    if (e->state != MAC_RA_MSG3_TX && e->state != MAC_RA_WAIT_CONT_RES)
        return -EPROTO;
    /* §5.1.5 path: Msg3 that carried a C-RNTI MAC CE resolves via PDCCH
     * addressed to that C-RNTI. */
    (void)c_rnti;
    e->state                  = MAC_RA_SUCCESS;
    e->cont_res_timer_running = 0;
    return 1;
}

int mac_ra_ta_valid(const struct mac_ra_entity *e) {
    return e ? e->ta_valid : 0;
}
uint8_t mac_ra_ta_cmd(const struct mac_ra_entity *e) {
    return e ? e->ta_cmd : 0;
}

void mac_ra_tick(struct mac_ra_entity *e, uint64_t now_ms) {
    if (!e) return;
    /* §5.1.5 ra-ContentionResolutionTimer expiry. */
    if (e->cont_res_timer_running &&
        now_ms >= e->cont_res_timer_deadline) {
        mac_ra_fail_or_retry(e);
        return;
    }
    if (e->state != MAC_RA_WAIT_RAR && e->state != MAC_RA_WAIT_MSGB &&
        e->state != MAC_RA_WAIT_CONT_RES) return;
    if (now_ms < e->window_deadline_ms) return;
    /* §5.1.4 / §5.1.5 window expiry — retry or fail. */
    e->pwr_ramp_counter++;
    mac_ra_fail_or_retry(e);
}

int mac_ra_set_cont_res_id(struct mac_ra_entity *e, const uint8_t id[6]) {
    if (!e || !id) return -EINVAL;
    memcpy(e->cont_res_id, id, 6);
    e->cont_res_id_set = 1;
    return 0;
}

enum mac_ra_state mac_ra_state_of(const struct mac_ra_entity *e) {
    return e ? e->state : MAC_RA_IDLE;
}
