/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * ue_table.h — C-owned UE context table.
 *
 * Go never holds a pointer into this table. CP->UP commands mutate
 * entries via the CP-IPC thread; L2 workers (future milestones) read
 * with acquire loads.
 *
 * Milestone 2: direct-index by ue_id with bounds check. Capacity is
 * a compile-time constant (GNB_MAX_UES). Milestone 3+ replaces this
 * with a proper hash table + RCU publish when real C-RNTI / AMF-UE-
 * NGAP-ID ranges arrive.
 */
#ifndef GNB_UE_TABLE_H
#define GNB_UE_TABLE_H

#include <stdint.h>
#include "common/gnb_capacity.h"
#include <stddef.h>

#include "common/gnb_capacity.h"

/* Per-UE CONFIG BLOB image-build capacity, not a UE count. */

struct gnb_ue_ctx {
    uint8_t  active;      /* 0 = free slot, 1 = in use */
    uint32_t ue_id;
    uint32_t cfg_len;
    uint8_t  cfg[GNB_UE_CFG_CAPACITY_BYTES];
};

/* Lifecycle — called by up_init / up_shutdown. */
int  ue_table_init(void);
void ue_table_shutdown(void);

/* Operations. All return 0 on success, -errno on failure. */
int  ue_create (uint32_t ue_id, const void *cfg, uint32_t cfg_len);
int  ue_release(uint32_t ue_id);

/* Lookup. Returns NULL if not active. The returned pointer is stable
 * for the lifetime of the entry (until ue_release). Do not store it
 * across potential release events. */
const struct gnb_ue_ctx *ue_get(uint32_t ue_id);

#endif /* GNB_UE_TABLE_H */
