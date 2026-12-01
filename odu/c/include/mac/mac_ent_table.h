/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ent_table.h — per-UE MAC entity registry.
 */
#ifndef GNB_MAC_ENT_TABLE_H
#define GNB_MAC_ENT_TABLE_H

#include <stdint.h>
#include "mac/mac_entity.h"

#include "common/gnb_capacity.h"

#define MAC_ENT_MAX_UES GNB_MAX_UES

int  mac_ent_init(void);
void mac_ent_shutdown(void);

struct mac_entity *mac_ent_establish(uint32_t ue_id, uint16_t c_rnti);
int  mac_ent_release(uint32_t ue_id);
struct mac_entity *mac_ent_find(uint32_t ue_id);
int  mac_ent_reset(uint32_t ue_id, uint64_t now_ms);
int  mac_ent_lch_qos(uint32_t ue_id, uint16_t c_rnti, uint8_t lcid,
                     uint8_t lcg, uint8_t priority, uint32_t pbr_kbps,
                     uint16_t bsd_ms);

/* Establish attempts refused at the MAC_ENT_MAX_UES ceiling. */
uint64_t mac_ent_full_rejects(void);

/* Entities in use right now. A table that fills with abandoned random
 * access attempts and never drains reads the same as a busy cell if
 * only refusals are counted. */
unsigned mac_ent_used(void);

/* Visit every live entity under the table lock — the callback must
 * not call back into mac_ent_* (deadlock). L2-worker slot pass. */
void mac_ent_foreach(void (*fn)(struct mac_entity *e, void *arg), void *arg);

#endif /* GNB_MAC_ENT_TABLE_H */
