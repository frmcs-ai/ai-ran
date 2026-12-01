/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * ue_table.h — C-owned UE context table.
 *
 * Go never holds a pointer into this table. CP->UP commands mutate
 * entries via the CP-IPC thread; L2 workers (future milestones) read
 * with acquire loads.
 *
 * Protocol UE identifiers are selectors, not storage indexes. The table
 * therefore keeps a deployment-sized set of active entries and accepts
 * every non-zero uint32_t identifier. The capacity is local physical
 * process policy; the checked-in service-profile YANG maxNumberofUEs is
 * slice admission intent and does not size this process allocation.
 */
#ifndef GNB_UE_TABLE_H
#define GNB_UE_TABLE_H

#include <stdint.h>
#include <stddef.h>
#include <stdatomic.h>

struct gnb_ue_ctx {
    _Atomic uint8_t active; /* 0 = free slot, 1 = in use */
    uint32_t ue_id;
    uint32_t cfg_len;
    uint8_t *cfg;
};

/* Lifecycle — called by up_init / up_shutdown. */
int  ue_table_init(uint32_t max_active_ues);
void ue_table_shutdown(void);

/* Operations. All return 0 on success, -errno on failure. */
int  ue_create (uint32_t ue_id, const void *cfg, uint32_t cfg_len);
int  ue_release(uint32_t ue_id);

/* Lookup. Returns NULL if not active. The returned pointer is stable
 * for the lifetime of the entry (until ue_release). Do not store it
 * across potential release events. */
const struct gnb_ue_ctx *ue_get(uint32_t ue_id);

/* Dense storage slot for legacy per-UE helpers. Callers must not expose this
 * as a protocol identifier and must clear slot-owned state before release. */
int      ue_table_slot(uint32_t ue_id, uint32_t *slot_out);
uint32_t ue_table_capacity(void);

#endif /* GNB_UE_TABLE_H */
