/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_ent_table.h — per-(UE, RB) PDCP entity registry. Mirrors the
 * RLC entity table. Driven by CP-IPC verbs from the Go RRC FSM.
 */
#ifndef GNB_PDCP_ENT_TABLE_H
#define GNB_PDCP_ENT_TABLE_H

#include <stdint.h>
#include "pdcp/pdcp_entity.h"

/* TS 38.323 defines PDCP bearer behavior, not CU-UP storage capacity.
 * max_entities_per_ue is therefore mandatory local configuration. */
int  pdcp_ent_init(uint32_t max_entities_per_ue);
void pdcp_ent_shutdown(void);

struct pdcp_entity *pdcp_ent_establish(uint32_t ue_id, uint8_t rb_id,
                                       const struct pdcp_config *cfg);
int  pdcp_ent_reestablish(uint32_t ue_id, uint8_t rb_id);
int  pdcp_ent_suspend    (uint32_t ue_id, uint8_t rb_id);
int  pdcp_ent_release    (uint32_t ue_id, uint8_t rb_id);
void pdcp_ent_release_ue (uint32_t ue_id);
struct pdcp_entity *pdcp_ent_find(uint32_t ue_id, uint8_t rb_id);

/* Snapshot the TS 38.323 §7.1 COUNT state (TX_NEXT / RX_NEXT) for the
 * counter-check procedures. Read under the table mutex; values may lag
 * in-flight worker updates by a packet — acceptable for COUNT
 * verification. Returns 0, or -ENOENT when no entity is bound.
 *
 * TS 38.323 7.1: "This clause describes the state variables
 * used in PDCP entities in order to specify the PDCP protocol.
 * The state variables defined in this clause are normative."
 *
 * The E1 consumer is §8.3.9 gNB-CU-UP Counter Check — not §8.3.4,
 * which is Bearer Context Release.
 * TS 37.483 8.3.9: "This procedure is initiated by the
 * gNB-CU-UP to request the gNB-CU-CP to execute a counter
 * check procedure to verify the value of the PDCP COUNTs
 * associated with DRBs established in the gNB-CU-UP."
 *
 * TS 38.423 8.3.8 is the XnAP counterpart: "This procedure is
 * initiated by the S-NG-RAN node to request the M-NG-RAN node
 * to execute a counter check procedure to verify the value of
 * the PDCP COUNTs associated with SN terminated bearers
 * established in the S-NG-RAN node." */
int  pdcp_ent_get_counts(uint32_t ue_id, uint8_t rb_id,
                         uint32_t *tx_next, uint32_t *rx_next);

/* Race-safe find+transform (Ph 70): find the entity and run the
 * TX submit / RX push under the table mutex so a concurrent
 * pdcp_ent_release on another thread cannot free it mid-use. Return
 * -ENOENT when no entity is bound (callers drop/fail closed rather than
 * bypassing PDCP), else the wrapped operation's return. */
struct pdcp_delivered_sdu; /* fwd */
int pdcp_ent_tx_submit(uint32_t ue_id, uint8_t rb_id, uint64_t now_ms,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len);
int pdcp_ent_rx_push(uint32_t ue_id, uint8_t rb_id, uint64_t now_ms,
                     const uint8_t *pdu, uint32_t len,
                     struct pdcp_delivered_sdu *out_delivered,
                     uint32_t out_cap, uint32_t *n_delivered,
                     int *integrity_failure);

#endif /* GNB_PDCP_ENT_TABLE_H */
