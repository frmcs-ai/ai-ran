/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * sdap_ent_table.c — per-(UE, PDU session) SDAP entity registry.
 */
#include "sdap_ent_table.h"
#include "common/ue_table.h"

#include <errno.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>

struct slot {
    uint8_t  used;
    uint32_t ue_id;
    uint32_t pdu_session_id;
    struct sdap_entity *ent;
};

static struct slot *g_table;
static size_t g_capacity;
static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;

int sdap_ent_init(uint32_t max_sessions_per_ue) {
    pthread_mutex_lock(&g_mu);
    if (g_table) {
        pthread_mutex_unlock(&g_mu);
        return -EALREADY;
    }
    uint32_t max_ues = ue_table_capacity();
    if (max_ues == 0u || max_sessions_per_ue == 0u ||
        (size_t)max_ues > SIZE_MAX / (size_t)max_sessions_per_ue) {
        pthread_mutex_unlock(&g_mu);
        return -EINVAL;
    }
    g_capacity = (size_t)max_ues * (size_t)max_sessions_per_ue;
    g_table = calloc(g_capacity, sizeof(*g_table));
    if (!g_table) {
        g_capacity = 0u;
        pthread_mutex_unlock(&g_mu);
        return -ENOMEM;
    }
    pthread_mutex_unlock(&g_mu);
    return 0;
}
void sdap_ent_shutdown(void) {
    pthread_mutex_lock(&g_mu);
    for (size_t i = 0; i < g_capacity; i++) {
        if (g_table[i].used && g_table[i].ent) {
            sdap_entity_release(g_table[i].ent);
        }
    }
    free(g_table);
    g_table = NULL;
    g_capacity = 0u;
    pthread_mutex_unlock(&g_mu);
}

static struct slot *find_locked(uint32_t ue, uint32_t sess) {
    for (size_t i = 0; i < g_capacity; i++) {
        if (g_table[i].used &&
            g_table[i].ue_id == ue && g_table[i].pdu_session_id == sess) {
            return &g_table[i];
        }
    }
    return NULL;
}
static struct slot *alloc_locked(uint32_t ue, uint32_t sess) {
    for (size_t i = 0; i < g_capacity; i++) {
        if (!g_table[i].used) {
            g_table[i].used           = 1;
            g_table[i].ue_id          = ue;
            g_table[i].pdu_session_id = sess;
            g_table[i].ent            = NULL;
            return &g_table[i];
        }
    }
    return NULL;
}

struct sdap_entity *sdap_ent_establish(uint32_t ue_id, uint32_t pdu_session_id,
                                       const struct sdap_config *cfg,
                                       sdap_rqi_cb cb, void *cb_user)
{
    if (!cfg || !ue_get(ue_id)) return NULL;
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, pdu_session_id);
    if (s) {
        if (s->ent) sdap_entity_release(s->ent);
    } else {
        s = alloc_locked(ue_id, pdu_session_id);
        if (!s) { pthread_mutex_unlock(&g_mu); return NULL; }
    }
    s->ent = sdap_entity_establish(cfg, cb, cb_user);
    struct sdap_entity *out = s->ent;
    pthread_mutex_unlock(&g_mu);
    return out;
}

int sdap_ent_release(uint32_t ue_id, uint32_t pdu_session_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, pdu_session_id);
    if (!s) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    if (s->ent) sdap_entity_release(s->ent);
    memset(s, 0, sizeof(*s));
    pthread_mutex_unlock(&g_mu);
    return 0;
}

void sdap_ent_release_ue(uint32_t ue_id) {
    pthread_mutex_lock(&g_mu);
    for (size_t i = 0; i < g_capacity; i++) {
        if (!g_table[i].used || g_table[i].ue_id != ue_id) continue;
        if (g_table[i].ent) sdap_entity_release(g_table[i].ent);
        memset(&g_table[i], 0, sizeof(g_table[i]));
    }
    pthread_mutex_unlock(&g_mu);
}

struct sdap_entity *sdap_ent_find(uint32_t ue_id, uint32_t pdu_session_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id, pdu_session_id);
    struct sdap_entity *out = s ? s->ent : NULL;
    pthread_mutex_unlock(&g_mu);
    return out;
}
