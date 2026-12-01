/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_entity.h — TS 38.321 v19.2.0 per-UE MAC entity.
 *
 * Holds:
 *   - §5.3/§5.4 HARQ entity (DL + UL)
 *   - §5.4.3 LCP state + §5.4.4/5/6 SR/BSR/PHR triggers
 *   - §5.1   Random Access entity
 *   - §5.7   DRX state
 *   - §5.12  MAC Reset bookkeeping
 */
#ifndef GNB_MAC_ENTITY_H
#define GNB_MAC_ENTITY_H

#include <stdint.h>
#include "mac/mac_harq_entity.h"
#include "mac/mac_lcp.h"
#include "mac/mac_ra.h"
#include "mac/mac_drx.h"

struct mac_entity {
    uint32_t ue_id;
    uint16_t c_rnti;
    uint8_t  cqi;

    struct mac_harq_entity harq;
    struct mac_lcp_state   lcp;
    struct mac_ra_entity   ra;
    struct mac_drx_state   drx;

    /* §5.12 reset flag — cleared by next submit/push cycle. */
    uint8_t reset_pending;
};

void mac_entity_init(struct mac_entity *e, uint32_t ue_id, uint16_t c_rnti);

/* §5.11 reconfiguration — reapply config without resetting HARQ. */
void mac_entity_reconfigure(struct mac_entity *e);

/* §5.12 MAC Reset — full reset, resets HARQ, timers, cancels pending
 * BSR/SR/PHR. The MAC entity object is retained; SN-like state in
 * upper layers is handled there. */
void mac_entity_reset(struct mac_entity *e, uint64_t now_ms);

/* §5.13 invalid PDU handling — discard silently. Exposed as a helper
 * so the L2 worker can delegate unrecognized fixed-LCID CEs. */
int  mac_entity_invalid_pdu(struct mac_entity *e);

/* Convenience: L2 worker builds a UL MAC PDU using LCP allocation + a
 * BSR CE when a BSR is triggered. `out_tb` receives the assembled TB. */
int  mac_entity_build_ul_tb(struct mac_entity *e, uint32_t grant_bytes,
                            int include_bsr, int include_phr,
                            uint8_t ph, uint8_t p_cmax,
                            const uint8_t *ul_sdu_by_lcid[32],
                            uint32_t ul_sdu_len_by_lcid[32],
                            uint8_t *out_tb, uint32_t cap,
                            uint32_t *tb_len);

#endif /* GNB_MAC_ENTITY_H */
