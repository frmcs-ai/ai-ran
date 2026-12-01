/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * sdap_ent_table.h — per-(ue_id, pdu_session_id) SDAP entity registry.
 * Mirrors the RLC / PDCP entity tables.
 */
#ifndef GNB_SDAP_ENT_TABLE_H
#define GNB_SDAP_ENT_TABLE_H

#include <stdint.h>
#include "sdap.h"

/* TS 37.324 defines SDAP protocol behavior, not CU-UP storage capacity.
 * max_sessions_per_ue is mandatory local configuration. */
int  sdap_ent_init(uint32_t max_sessions_per_ue);
void sdap_ent_shutdown(void);

struct sdap_entity *sdap_ent_establish(uint32_t ue_id, uint32_t pdu_session_id,
                                       const struct sdap_config *cfg,
                                       sdap_rqi_cb cb, void *cb_user);
int  sdap_ent_release(uint32_t ue_id, uint32_t pdu_session_id);
void sdap_ent_release_ue(uint32_t ue_id);
struct sdap_entity *sdap_ent_find(uint32_t ue_id, uint32_t pdu_session_id);

#endif /* GNB_SDAP_ENT_TABLE_H */
