/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ra.h — TS 38.321 §5.1 Random Access procedure. §5.1.1: "There is
 * only one Random Access procedure ongoing at any point in time in a
 * MAC entity." 
 *
 * 4-step and 2-step RA variants:
 *   §5.1.1  initialisation
 *   §5.1.1a type-specific variable init
 *   §5.1.1b resource-set selection
 *   §5.1.1d feature-prioritisation
 *   §5.1.2  resource selection (4-step)
 *   §5.1.2a resource selection (2-step)
 *   §5.1.3  preamble transmission (Msg1)
 *   §5.1.3a MSGA transmission (2-step)
 *   §5.1.4  RAR reception
 *   §5.1.4a MSGB reception + contention resolution (2-step)
 *   §5.1.5  contention resolution (4-step)
 *   §5.1.6  completion
 */
#ifndef GNB_MAC_RA_H
#define GNB_MAC_RA_H

#include <stdint.h>

enum mac_ra_type { MAC_RA_TYPE_4STEP = 0, MAC_RA_TYPE_2STEP = 1 };

enum mac_ra_state {
    MAC_RA_IDLE                = 0,
    MAC_RA_PREAMBLE_TX         = 1, /* Msg1 / MSGA preamble submitted       */
    MAC_RA_WAIT_RAR            = 2, /* awaiting Msg2 (RAR)                  */
    MAC_RA_WAIT_MSGB           = 3, /* 2-step: awaiting MSGB                */
    MAC_RA_MSG3_TX             = 4, /* 4-step: Msg3 submitted               */
    MAC_RA_WAIT_CONT_RES       = 5, /* 4-step: awaiting Msg4 Contention Res */
    MAC_RA_SUCCESS             = 6,
    MAC_RA_FAILED              = 7,
};

struct mac_ra_config {
    enum mac_ra_type type;
    uint8_t  preamble_tx_max;    /* §7.1 preambleTransMax                   */
    uint8_t  preamble_initial_pwr; /* preambleReceivedTargetPower            */
    uint8_t  preamble_pwr_ramp;  /* powerRampingStep                         */
    uint8_t  rar_window_ms;      /* ra-ResponseWindow                        */
    uint8_t  msgb_window_ms;     /* msgB-ResponseWindow (2-step)             */
    uint8_t  cont_res_timer_ms;  /* ra-ContentionResolutionTimer             */
};

struct mac_ra_entity {
    struct mac_ra_config cfg;
    enum mac_ra_state    state;
    uint32_t             preamble_tx_counter; /* PREAMBLE_TRANSMISSION_COUNTER */
    uint32_t             pwr_ramp_counter;    /* PREAMBLE_POWER_RAMPING_COUNTER */
    uint8_t              last_preamble_id;
    uint16_t             ra_rnti;
    uint16_t             temp_c_rnti;
    uint64_t             window_deadline_ms;
    uint8_t              cont_res_id[6]; /* UE Contention Resolution ID       */
    uint8_t              cont_res_id_set;

    /* §5.1.4 timing advance captured from RAR. */
    uint8_t              ta_cmd;   /* 0..63                 */
    uint8_t              ta_valid;

    /* §5.1.5 ra-ContentionResolutionTimer bookkeeping. */
    uint8_t              cont_res_timer_running;
    uint64_t             cont_res_timer_deadline;

    /* §5.7-relevant flags consumed by DRX active-time predicate. */
    uint8_t              rar_window_running;
    uint8_t              msgb_window_running;
};

void mac_ra_init(struct mac_ra_entity *e, const struct mac_ra_config *cfg);

/* §5.1.1 + §5.1.3 / §5.1.3a: start a new RA attempt. Generates a
 * preamble index (out_preamble_id) and RA-RNTI. */
int  mac_ra_start(struct mac_ra_entity *e, uint64_t now_ms,
                  uint8_t *out_preamble_id, uint16_t *out_ra_rnti);

/* §5.1.4: RAR received — supply the Temp C-RNTI + TA command from the
 * MAC RAR PDU. Starts ra-ContentionResolutionTimer per §5.1.5. */
int  mac_ra_on_rar(struct mac_ra_entity *e, uint16_t temp_c_rnti,
                   uint8_t ta_cmd, uint64_t now_ms);

/* §5.1.4a: MSGB received (2-step) — supply the assigned C-RNTI. */
int  mac_ra_on_msgb(struct mac_ra_entity *e, uint16_t c_rnti);

/* §5.1.5: Contention Resolution MAC CE received with 6-byte id.
 * Returns 1 if the id matches the UE's stored CCCH SDU (success),
 * 0 if mismatch (failed, retry or fail per §5.1.6). */
int  mac_ra_on_cont_res(struct mac_ra_entity *e, const uint8_t id[6]);

/* §5.1.5 Contention Resolution via C-RNTI MAC CE path: when Msg3
 * included a C-RNTI MAC CE and PDCCH is received addressed to that
 * C-RNTI, the procedure completes successfully. Returns 1 on success. */
int  mac_ra_on_pdcch_c_rnti(struct mac_ra_entity *e, uint16_t c_rnti);

/* Accessors for RAR-derived TA command (§5.1.4). */
int  mac_ra_ta_valid(const struct mac_ra_entity *e);
uint8_t mac_ra_ta_cmd(const struct mac_ra_entity *e);

/* Drive timers. If the current window expires before success, the
 * procedure either retries (counter++) or fails when
 * PREAMBLE_TRANSMISSION_COUNTER >= preamble_tx_max. */
void mac_ra_tick(struct mac_ra_entity *e, uint64_t now_ms);

/* §5.1.5 stash the CCCH SDU (for 4-step contention resolution ID). */
int  mac_ra_set_cont_res_id(struct mac_ra_entity *e, const uint8_t id[6]);

enum mac_ra_state mac_ra_state_of(const struct mac_ra_entity *e);

#endif /* GNB_MAC_RA_H */
