/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ent_table.c — per-UE MAC entity registry.
 *
 * TS 38.321 §4.1: "The objective of this clause is to describe the MAC
 * architecture and the MAC entity of the UE from a functional point of
 * view." The gNB mirrors that architecture, one MAC entity per UE per
 * cell group; this table keys those entities by ue_id, bounded at
 * MAC_ENT_MAX_UES.
 */
#include "mac/mac_ent_table.h"
#include "sched/gnb_qos.h"

#include <errno.h>
#include <pthread.h>
#include <string.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

struct slot {
    uint8_t used;
    uint32_t ue_id;
    struct mac_entity ent;
};

static struct slot g_table[MAC_ENT_MAX_UES];
static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;

int mac_ent_init(void) {
    pthread_mutex_lock(&g_mu);
    memset(g_table, 0, sizeof(g_table));
    pthread_mutex_unlock(&g_mu);
    return 0;
}
void mac_ent_shutdown(void) { mac_ent_init(); }

static struct slot *find_locked(uint32_t ue_id) {
    for (uint32_t i = 0; i < MAC_ENT_MAX_UES; i++) {
        if (g_table[i].used && g_table[i].ue_id == ue_id) return &g_table[i];
    }
    return NULL;
}
static struct slot *alloc_locked(uint32_t ue_id) {
    for (uint32_t i = 0; i < MAC_ENT_MAX_UES; i++) {
        if (!g_table[i].used) {
            g_table[i].used = 1;
            g_table[i].ue_id = ue_id;
            return &g_table[i];
        }
    }
    return NULL;
}

/* Establish attempts refused because every slot is occupied — the
 * MAC_ENT_MAX_UES ceiling. Observable so admission control can act
 * on it instead of the failure being silent. */
static uint64_t g_full_rejects;

static int configure_lch(struct mac_entity *ent, uint8_t lcid,
                         uint8_t priority, uint8_t lcg,
                         uint32_t pbr_kbps, uint16_t bsd_ms) {
    /* The configuration boundary expresses PBR in kilobits/s;
     * numerically that is bits/ms. The MAC LCP engine stores bytes/ms,
     * so round upward after the exact /8 conversion. UINT32_MAX is the
     * explicit infinity enumeration selected by configuration. */
    uint32_t pbr_bytes_ms = pbr_kbps == UINT32_MAX
        ? MAC_LCP_PBR_INFINITY
        : pbr_kbps / 8u + (pbr_kbps % 8u != 0u ? 1u : 0u);
    return mac_lcp_add_lch(&ent->lcp, lcid, priority, lcg,
                           pbr_bytes_ms, bsd_ms);
}

uint64_t mac_ent_full_rejects(void) {
    pthread_mutex_lock(&g_mu);
    uint64_t v = g_full_rejects;
    pthread_mutex_unlock(&g_mu);
    return v;
}

struct mac_entity *mac_ent_establish(uint32_t ue_id, uint16_t c_rnti) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id);
    if (!s) {
        s = alloc_locked(ue_id);
        if (!s) {
            g_full_rejects++;
            GNB_WARN("mac-entity-table-full",
                     "ue_id=%u c_rnti=%#06x refused: %u MAC entities in use; "
                     "this UE has no MAC entity and cannot be scheduled",
                     ue_id, c_rnti, (unsigned)MAC_ENT_MAX_UES);
            pthread_mutex_unlock(&g_mu);
            return NULL;
        }
    }
    mac_entity_init(&s->ent, ue_id, c_rnti);
    uint8_t srb1_priority;
    uint32_t srb1_pbr_kbps;
    uint16_t srb1_bsd_ms;
    if (qos_srb_policy(&srb1_priority, &srb1_pbr_kbps,
                       &srb1_bsd_ms) != 0 ||
        /* Local TS 38.321 Table 6.2.1-1 assigns LCID 1 to the DCCH
         * logical channel carrying SRB1; LCG 0 is the value carried in
         * the configured RRCSetup LogicalChannelConfig. */
        configure_lch(&s->ent, 1u, srb1_priority, 0u,
                      srb1_pbr_kbps, srb1_bsd_ms) != 0) {
        GNB_ERROR_UE("mac-srb1-policy-missing", c_rnti,
                     "ue_id=%u refused: configured SRB1 LCP policy is unavailable",
                     ue_id);
        memset(s, 0, sizeof(*s));
        pthread_mutex_unlock(&g_mu);
        return NULL;
    }
    struct mac_entity *out = &s->ent;
    gnb_log_event_ue("INFO", GNB_MOD_MAC, "mac-entity-established", c_rnti,
                     "ue_id=%u from=DU-control to=MAC action=establish srb1_priority=%u srb1_pbr_kbps=%u srb1_bucket_ms=%u",
                     ue_id, (unsigned)srb1_priority, srb1_pbr_kbps,
                     (unsigned)srb1_bsd_ms);
    pthread_mutex_unlock(&g_mu);
    return out;
}

unsigned mac_ent_used(void) {
    unsigned n = 0;
    pthread_mutex_lock(&g_mu);
    for (unsigned i = 0; i < MAC_ENT_MAX_UES; i++)
        if (g_table[i].used) n++;
    pthread_mutex_unlock(&g_mu);
    return n;
}

int mac_ent_release(uint32_t ue_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id);
    if (!s) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    gnb_log_event_ue("INFO", GNB_MOD_MAC, "mac-entity-released", s->ent.c_rnti,
                     "ue_id=%u from=DU-control to=MAC action=release", ue_id);
    memset(s, 0, sizeof(*s));
    pthread_mutex_unlock(&g_mu);
    return 0;
}

struct mac_entity *mac_ent_find(uint32_t ue_id) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id);
    struct mac_entity *out = s ? &s->ent : NULL;
    pthread_mutex_unlock(&g_mu);
    return out;
}

int mac_ent_reset(uint32_t ue_id, uint64_t now_ms) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id);
    if (!s) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    mac_entity_reset(&s->ent, now_ms);
    gnb_log_event_ue("INFO", GNB_MOD_MAC, "mac-entity-reset", s->ent.c_rnti,
                     "ue_id=%u from=DU-control to=MAC action=reset now_ms=%llu",
                     ue_id, (unsigned long long)now_ms);
    pthread_mutex_unlock(&g_mu);
    return 0;
}

int mac_ent_lch_qos(uint32_t ue_id, uint16_t c_rnti, uint8_t lcid,
                    uint8_t lcg, uint8_t priority, uint32_t pbr_kbps,
                    uint16_t bsd_ms) {
    pthread_mutex_lock(&g_mu);
    struct slot *s = find_locked(ue_id);
    if (!s || s->ent.c_rnti != c_rnti) {
        pthread_mutex_unlock(&g_mu);
        return -ENOENT;
    }
    int rc = configure_lch(&s->ent, lcid, priority, lcg,
                           pbr_kbps, bsd_ms);
    gnb_log_event_ue(rc == 0 ? "INFO" : "ERROR", GNB_MOD_MAC,
                     "mac-logical-channel-config", c_rnti,
                     "ue_id=%u from=DU-control to=MAC lcid=%u lcg=%u priority=%u pbr_kbps=%u bucket_ms=%u result=%d",
                     ue_id, (unsigned)lcid, (unsigned)lcg, (unsigned)priority,
                     pbr_kbps, (unsigned)bsd_ms, rc);
    pthread_mutex_unlock(&g_mu);
    return rc;
}

void mac_ent_foreach(void (*fn)(struct mac_entity *e, void *arg), void *arg) {
    if (!fn) return;
    pthread_mutex_lock(&g_mu);
    for (uint32_t i = 0; i < MAC_ENT_MAX_UES; i++) {
        if (g_table[i].used) fn(&g_table[i].ent, arg);
    }
    pthread_mutex_unlock(&g_mu);
}
