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

#include <errno.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>

static struct gnb_ue_ctx *g_table;
static uint32_t g_capacity;

int ue_table_init(uint32_t max_active_ues) {
    if (g_table) return -EALREADY;
    if (max_active_ues == 0u) return -EINVAL;
    g_table = calloc((size_t)max_active_ues, sizeof(*g_table));
    if (!g_table) return -ENOMEM;
    g_capacity = max_active_ues;
    return 0;
}

void ue_table_shutdown(void) {
    if (!g_table) return;
    for (uint32_t i = 0; i < g_capacity; i++) free(g_table[i].cfg);
    free(g_table);
    g_table = NULL;
    g_capacity = 0u;
}

int ue_create(uint32_t ue_id, const void *cfg, uint32_t cfg_len) {
    if (!g_table) return -EINVAL;
    if (ue_id == 0u || (cfg_len != 0u && !cfg)) return -EINVAL;

    struct gnb_ue_ctx *free_entry = NULL;
    for (uint32_t i = 0; i < g_capacity; i++) {
        struct gnb_ue_ctx *e = &g_table[i];
        uint8_t active = atomic_load_explicit(&e->active, memory_order_acquire);
        if (active && e->ue_id == ue_id) return -EEXIST;
        if (!active && !free_entry) free_entry = e;
    }
    if (!free_entry) return -ENOSPC;

    uint8_t *cfg_copy = NULL;
    if (cfg_len != 0u) {
        cfg_copy = malloc(cfg_len);
        if (!cfg_copy) return -ENOMEM;
        memcpy(cfg_copy, cfg, cfg_len);
    }

    free_entry->ue_id   = ue_id;
    free_entry->cfg_len = cfg_len;
    free_entry->cfg     = cfg_copy;
    /* Publish the entry — release ensures the payload writes above
     * are visible before a reader sees active=1. */
    atomic_store_explicit(&free_entry->active, 1u, memory_order_release);
    return 0;
}

int ue_release(uint32_t ue_id) {
    if (!g_table || ue_id == 0u) return -EINVAL;
    for (uint32_t i = 0; i < g_capacity; i++) {
        struct gnb_ue_ctx *e = &g_table[i];
        if (!atomic_load_explicit(&e->active, memory_order_acquire) ||
            e->ue_id != ue_id) continue;

        /* Clear active first so new lookups stop finding the entry, then
         * reclaim its deployment-sized configuration allocation. */
        atomic_store_explicit(&e->active, 0u, memory_order_release);
        free(e->cfg);
        e->cfg     = NULL;
        e->ue_id   = 0u;
        e->cfg_len = 0u;
        return 0;
    }
    return -ENOENT;
}

const struct gnb_ue_ctx *ue_get(uint32_t ue_id) {
    if (!g_table || ue_id == 0u) return NULL;
    for (uint32_t i = 0; i < g_capacity; i++) {
        const struct gnb_ue_ctx *e = &g_table[i];
        uint8_t active = atomic_load_explicit(&e->active, memory_order_acquire);
        if (active && e->ue_id == ue_id) return e;
    }
    return NULL;
}

int ue_table_slot(uint32_t ue_id, uint32_t *slot_out) {
    if (!slot_out) return -EINVAL;
    if (!g_table || ue_id == 0u) return -ENOENT;
    for (uint32_t i = 0; i < g_capacity; i++) {
        const struct gnb_ue_ctx *e = &g_table[i];
        uint8_t active = atomic_load_explicit(&e->active, memory_order_acquire);
        if (active && e->ue_id == ue_id) {
            *slot_out = i;
            return 0;
        }
    }
    return -ENOENT;
}

uint32_t ue_table_capacity(void) {
    return g_capacity;
}
