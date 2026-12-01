/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_ent_table.c — per-(UE, RB) PDCP entity registry.
 */
#include "pdcp/pdcp_ent_table.h"
#include "common/ue_table.h"

#include <errno.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

struct slot {
    uint8_t  used;
    uint32_t ue_id;
    uint8_t  rb_id;
    struct pdcp_entity *ent;
};

static struct slot *g_table;
static size_t g_capacity;
static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;

int pdcp_ent_init(uint32_t max_entities_per_ue) {
    pthread_mutex_lock(&g_mu);
    if (g_table) {
        pthread_mutex_unlock(&g_mu);
        return -EALREADY;
    }
    uint32_t max_ues = ue_table_capacity();
    if (max_ues == 0u || max_entities_per_ue == 0u ||
        (size_t)max_ues > SIZE_MAX / (size_t)max_entities_per_ue) {
        pthread_mutex_unlock(&g_mu);
        return -EINVAL;
    }
    g_capacity = (size_t)max_ues * (size_t)max_entities_per_ue;
    g_table = calloc(g_capacity, sizeof(*g_table));
    if (!g_table) {
        g_capacity = 0u;
        pthread_mutex_unlock(&g_mu);
        return -ENOMEM;
    }
    pthread_mutex_unlock(&g_mu);
    return 0;
}
void pdcp_ent_shutdown(void) {
    pthread_mutex_lock(&g_mu);
    for (size_t i = 0; i < g_capacity; i++) {
        if (g_table[i].used && g_table[i].ent) {
            pdcp_entity_release(g_table[i].ent);
        }
    }
    free(g_table);
    g_table = NULL;
    g_capacity = 0u;
    pthread_mutex_unlock(&g_mu);
}

static struct slot *find_locked(uint32_t ue_id, uint8_t rb_id) {
    for (size_t i = 0; i < g_capacity; i++) {
        if (g_table[i].used &&
            g_table[i].ue_id == ue_id && g_table[i].rb_id == rb_id) {
            return &g_table[i];
        }
    }
    return NULL;
}
static struct slot *alloc_locked(uint32_t ue_id, uint8_t rb_id) {
    for (size_t i = 0; i < g_capacity; i++) {
        if (!g_table[i].used) {
            g_table[i].used  = 1;
            g_table[i].ue_id = ue_id;
            g_table[i].rb_id = rb_id;
            g_table[i].ent   = NULL;
            return &g_table[i];
        }
    }
    return NULL;
}

struct pdcp_entity *pdcp_ent_establish(uint32_t ue_id, uint8_t rb_id,
                                       const struct pdcp_config *cfg)
{
    if (!cfg || !ue_get(ue_id)) return NULL;
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (s) {
        if (s->ent) pdcp_entity_release(s->ent);
    } else {
        s = alloc_locked(ue_id, rb_id);
        if (!s) { pthread_mutex_unlock(&g_mu); return NULL; }
    }
    s->ent = pdcp_entity_establish(cfg);
    struct pdcp_entity *out = s->ent;
    pthread_mutex_unlock(&g_mu);
    return out;
}

int pdcp_ent_reestablish(uint32_t ue_id, uint8_t rb_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (!s || !s->ent) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    pdcp_entity_reestablish(s->ent);
    pthread_mutex_unlock(&g_mu);
    return 0;
}

int pdcp_ent_suspend(uint32_t ue_id, uint8_t rb_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (!s || !s->ent) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    pdcp_entity_suspend(s->ent);
    pthread_mutex_unlock(&g_mu);
    return 0;
}

int pdcp_ent_release(uint32_t ue_id, uint8_t rb_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (!s) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    if (s->ent) pdcp_entity_release(s->ent);
    memset(s, 0, sizeof(*s));
    pthread_mutex_unlock(&g_mu);
    return 0;
}

void pdcp_ent_release_ue(uint32_t ue_id) {
    pthread_mutex_lock(&g_mu);
    for (size_t i = 0; i < g_capacity; i++) {
        if (!g_table[i].used || g_table[i].ue_id != ue_id) continue;
        if (g_table[i].ent) pdcp_entity_release(g_table[i].ent);
        memset(&g_table[i], 0, sizeof(g_table[i]));
    }
    pthread_mutex_unlock(&g_mu);
}

struct pdcp_entity *pdcp_ent_find(uint32_t ue_id, uint8_t rb_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    struct pdcp_entity *out = s ? s->ent : NULL;
    pthread_mutex_unlock(&g_mu);
    return out;
}

int pdcp_ent_get_counts(uint32_t ue_id, uint8_t rb_id,
                        uint32_t *tx_next, uint32_t *rx_next)
{
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (!s || !s->ent) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    if (tx_next) *tx_next = pdcp_tx_next(s->ent);
    if (rx_next) *rx_next = pdcp_rx_next(s->ent);
    pthread_mutex_unlock(&g_mu);
    return 0;
}

/* ── Race-safe find+use ──────────────────────────────────────────────
 *
 * pdcp_ent_find returns a raw pointer after dropping the table lock,
 * so the CP-IPC thread's pdcp_ent_release could free the entity while
 * the L2 worker is mid-transform (use-after-free). These wrappers hold
 * the table mutex across the whole submit/push, so a concurrent
 * release (which also takes the lock) can only run before or after,
 * never during. The single L2 worker means the data path never
 * contends with itself; contention is only with rare control ops.
 *
 * Return -ENOENT when no entity is bound so every caller can fail
 * closed; otherwise return the wrapped operation's own result. */
int pdcp_ent_tx_submit(uint32_t ue_id, uint8_t rb_id, uint64_t now_ms,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (!s || !s->ent) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    int rc = pdcp_tx_submit_sdu(s->ent, now_ms, sdu, sdu_len,
                                out, cap, out_len);
    pthread_mutex_unlock(&g_mu);
    return rc;
}

int pdcp_ent_rx_push(uint32_t ue_id, uint8_t rb_id, uint64_t now_ms,
                     const uint8_t *pdu, uint32_t len,
                     struct pdcp_delivered_sdu *out_delivered,
                     uint32_t out_cap, uint32_t *n_delivered,
                     int *integrity_failure) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, rb_id);
    if (!s || !s->ent) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    int rc = pdcp_rx_push(s->ent, now_ms, pdu, len, out_delivered,
                          out_cap, n_delivered, integrity_failure);
    pthread_mutex_unlock(&g_mu);
    return rc;
}
