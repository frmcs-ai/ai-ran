/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_ent_table.h — per-(UE, LCID) RLC entity registry.
 *
 * The L2 worker and the CP-IPC control path both need to find "the RLC
 * entity for (ue_id, lcid)". This module owns a small table of handles,
 * created only on an explicit RRC/configuration request. The mutex makes
 * establish/release safe
 * against concurrent L2-worker access.
 */
#ifndef GNB_RLC_ENT_TABLE_H
#define GNB_RLC_ENT_TABLE_H

#include <stdint.h>
#include "rlc/rlc_entity.h"

#include "common/gnb_capacity.h"

#define RLC_ENT_MAX_UES  GNB_MAX_UES
/* One slot for every TS 38.321 Table 6.2.1-1 logical-channel identity.
 * The former value 8 silently rejected otherwise valid configured DRB
 * LCIDs 8..32, even though MAC and F1 accepted them. */
#define RLC_ENT_MAX_LCID GNB_MAX_LCH

int  rlc_ent_init(void);
void rlc_ent_shutdown(void);

/* §5.1.1 establish / §5.1.2 re-establish / §5.1.3 release. */
struct rlc_entity *rlc_ent_establish(uint32_t ue_id, uint8_t lcid,
                                     const struct rlc_entity_config *cfg);
int  rlc_ent_reestablish(uint32_t ue_id, uint8_t lcid);
int  rlc_ent_release(uint32_t ue_id, uint8_t lcid);

/* Get the entity for (ue_id, lcid); returns NULL if not established. */
struct rlc_entity *rlc_ent_find(uint32_t ue_id, uint8_t lcid);

/* Establish attempts refused at the RLC_ENT_MAX_UES×LCID ceiling. */
uint64_t rlc_ent_full_rejects(void);

/* Visit every live (UE, LCID) entity under the table lock — the
 * callback must not call back into rlc_ent_* (deadlock). Used by the
 * L2 worker's slot pass for AM retx/BSR volume accounting. */
void rlc_ent_foreach(void (*fn)(uint32_t ue_id, uint8_t lcid,
                                struct rlc_entity *e, void *arg),
                     void *arg);

/* Explicitly establish SRB1 from the specification-defined default SRB1
 * configuration. This is called as part of UE/MAC establishment, never
 * from a data-path lookup. Local TS 38.322 V19.3.0 clause 5.1.1 requires
 * establishment on the upper-layer request; TS 38.331 clause 9.2.1
 * supplies the named default SRB1 parameter set. */
struct rlc_entity *rlc_ent_establish_srb1_default(uint32_t ue_id);

/* NR sidelink RLC entities are explicitly established by their bridge
 * caller and keyed by source/destination Layer-2 identity plus LCID.
 * No data lookup creates one or supplies an SN/timer policy. */
#define RLC_ENT_MAX_SL 16u

struct rlc_entity *rlc_ent_sl_establish(uint32_t src_l2_id,
                                        uint32_t dst_l2_id,
                                        uint8_t lcid,
                                        const struct rlc_entity_config *cfg);
int rlc_ent_sl_release(uint32_t src_l2_id, uint32_t dst_l2_id,
                       uint8_t lcid);
struct rlc_entity *rlc_ent_sl_find(uint32_t src_l2_id,
                                   uint32_t dst_l2_id,
                                   uint8_t lcid);

#endif /* GNB_RLC_ENT_TABLE_H */
