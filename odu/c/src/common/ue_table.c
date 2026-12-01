/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * ue_table.c — milestone-2 UE context table.
 *
 * Single writer (CP-IPC worker). Readers (L2 workers in later
 * milestones) use an acquire load on `active`. For milestone 2 there
 * are no readers yet.
 */
#include "common/ue_table.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_COMMON
#include "common/gnb_log.h"

#include <errno.h>
#include <stdatomic.h>
#include <string.h>

static struct gnb_ue_ctx g_table[GNB_MAX_UES];

int ue_table_init(void) {
    memset(g_table, 0, sizeof(g_table));
    return 0;
}

void ue_table_shutdown(void) {
    memset(g_table, 0, sizeof(g_table));
}

static int in_range(uint32_t ue_id) {
    return ue_id < GNB_MAX_UES;
}

int ue_create(uint32_t ue_id, const void *cfg, uint32_t cfg_len) {
    if (!in_range(ue_id)) return -ERANGE;
    if (cfg_len > GNB_UE_CFG_CAPACITY_BYTES) return -E2BIG;

    struct gnb_ue_ctx *e = &g_table[ue_id];
    /* Writer-only path — no CAS needed. */
    if (e->active) return -EEXIST;

    e->ue_id   = ue_id;
    e->cfg_len = cfg_len;
    if (cfg_len && cfg) memcpy(e->cfg, cfg, cfg_len);
    /* Publish the entry — release ensures the payload writes above
     * are visible before a reader sees active=1. */
    atomic_store_explicit((_Atomic uint8_t *)&e->active, 1, memory_order_release);
    return 0;
}

int ue_release(uint32_t ue_id) {
    if (!in_range(ue_id)) return -ERANGE;

    struct gnb_ue_ctx *e = &g_table[ue_id];
    if (!e->active) return -ENOENT;

    /* Clear active first with release so readers don't observe a
     * half-zeroed entry. Then scrub. */
    atomic_store_explicit((_Atomic uint8_t *)&e->active, 0, memory_order_release);
    e->ue_id   = 0;
    e->cfg_len = 0;
    memset(e->cfg, 0, sizeof(e->cfg));
    return 0;
}

const struct gnb_ue_ctx *ue_get(uint32_t ue_id) {
    if (!in_range(ue_id)) return NULL;
    const struct gnb_ue_ctx *e = &g_table[ue_id];
    uint8_t active = atomic_load_explicit(
        (const _Atomic uint8_t *)&e->active, memory_order_acquire);
    return active ? e : NULL;
}
