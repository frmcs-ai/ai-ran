/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * teid_table.c — TEID lifecycle table. Each F1-U/N3 DRB tunnel gets a
 * locally-unique TEID that the peer stamps on every G-PDU toward us.
 *
 * TS 29.281 5.1: "Tunnel Endpoint Identifier (TEID): This field
 * unambiguously identifies a tunnel endpoint in the receiving GTP-U
 * protocol entity. The receiving end side of a GTP tunnel locally
 * assigns the TEID value the transmitting side has to use." That is
 * why the value in this table is ours to choose and the peer's is not.
 *
 * Linear-probe hash by local_teid (sized by validated local configuration); slot index
 * derived from the random TEID itself. Allocation strategy: pick a
 * fresh random TEID until the slot is empty. The collision retry budget is
 * validated local configuration because TS 29.281 does not select one.
 */
#include "gtp/teid_table.h"

#include <errno.h>
#include <pthread.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

static struct teid_entry *g_table = NULL;
static uint32_t g_table_entries = 0;
static uint32_t g_allocation_attempts = 0;
static pthread_mutex_t   g_mu = PTHREAD_MUTEX_INITIALIZER;
static unsigned long     g_rng_state = 0;

static uint32_t rand32(void) {
    /* Lightweight xorshift seeded from CLOCK_MONOTONIC. We don't need
     * cryptographic strength; we just need TEIDs that don't collide
     * across reboots / repeated UE establish cycles. */
    if (g_rng_state == 0) {
        struct timespec ts;
        clock_gettime(CLOCK_MONOTONIC, &ts);
        g_rng_state = (unsigned long)ts.tv_nsec ^ ((unsigned long)ts.tv_sec << 24) ^ 0x9E3779B97F4A7C15uL;
        if (g_rng_state == 0) g_rng_state = 0xDEADBEEF;
    }
    unsigned long x = g_rng_state;
    x ^= x << 13;
    x ^= x >> 7;
    x ^= x << 17;
    g_rng_state = x;
    return (uint32_t)x;
}

static uint32_t slot_for(uint32_t teid) {
    return teid % g_table_entries;
}

int teid_table_init(uint32_t entries, uint32_t allocation_attempts) {
    if (entries == 0u || allocation_attempts == 0u) return -EINVAL;
    pthread_mutex_lock(&g_mu);
    if (g_table) {
        pthread_mutex_unlock(&g_mu);
        return -EALREADY;
    }
    g_table = calloc(entries, sizeof(*g_table));
    if (!g_table) {
        pthread_mutex_unlock(&g_mu);
        return -ENOMEM;
    }
    g_table_entries = entries;
    g_allocation_attempts = allocation_attempts;
    pthread_mutex_unlock(&g_mu);
    return 0;
}

void teid_table_shutdown(void) {
    pthread_mutex_lock(&g_mu);
    free(g_table);
    g_table = NULL;
    g_table_entries = 0;
    g_allocation_attempts = 0;
    pthread_mutex_unlock(&g_mu);
}

uint32_t teid_alloc_local(uint32_t ue_id, uint8_t drb_id) {
    pthread_mutex_lock(&g_mu);
    if (!g_table) {
        pthread_mutex_unlock(&g_mu);
        return TEID_INVALID;
    }
    for (uint32_t attempt = 0; attempt < g_allocation_attempts; attempt++) {
        uint32_t teid = rand32();
        if (teid == TEID_INVALID) continue;
        uint32_t slot = slot_for(teid);
        for (uint32_t i = 0; i < g_table_entries; i++) {
            uint32_t idx = (slot + i) % g_table_entries;
            if (!g_table[idx].in_use) {
                g_table[idx] = (struct teid_entry){
                    .local_teid  = teid,
                    .remote_teid = TEID_INVALID,
                    .ue_id       = ue_id,
                    .drb_id      = drb_id,
                    .qfi         = 0xFFu,
                    .in_use      = 1,
                };
                pthread_mutex_unlock(&g_mu);
                return teid;
            }
            if (g_table[idx].local_teid == teid) break; /* try a different TEID */
        }
    }
    pthread_mutex_unlock(&g_mu);
    return TEID_INVALID;
}

static int find_slot_by_teid(uint32_t teid, uint32_t *out_idx) {
    if (!g_table || g_table_entries == 0u) return -ESHUTDOWN;
    uint32_t slot = slot_for(teid);
    for (uint32_t i = 0; i < g_table_entries; i++) {
        uint32_t idx = (slot + i) % g_table_entries;
        if (!g_table[idx].in_use) return -ENOENT;
        if (g_table[idx].local_teid == teid) {
            *out_idx = idx;
            return 0;
        }
    }
    return -ENOENT;
}

int teid_table_set_remote(uint32_t local_teid, uint32_t remote_teid,
                          const struct sockaddr_in *remote_addr) {
    if (!remote_addr) return -EINVAL;
    pthread_mutex_lock(&g_mu);
    uint32_t idx;
    int rc = find_slot_by_teid(local_teid, &idx);
    if (rc == 0) {
        g_table[idx].remote_teid  = remote_teid;
        g_table[idx].remote_addr  = *remote_addr;
    }
    pthread_mutex_unlock(&g_mu);
    return rc;
}

int teid_table_set_qfi(uint32_t local_teid, uint8_t qfi) {
    pthread_mutex_lock(&g_mu);
    uint32_t idx;
    int rc = find_slot_by_teid(local_teid, &idx);
    if (rc == 0) g_table[idx].qfi = qfi;
    pthread_mutex_unlock(&g_mu);
    return rc;
}

int teid_lookup_local(uint32_t local_teid, struct teid_entry *out) {
    if (!out) return -EINVAL;
    pthread_mutex_lock(&g_mu);
    uint32_t idx;
    int rc = find_slot_by_teid(local_teid, &idx);
    if (rc == 0) *out = g_table[idx];
    pthread_mutex_unlock(&g_mu);
    return rc;
}

int teid_lookup_by_ue_drb(uint32_t ue_id, uint8_t drb_id,
                          struct teid_entry *out) {
    if (!out) return -EINVAL;
    pthread_mutex_lock(&g_mu);
    int rc = -ENOENT;
    for (uint32_t i = 0; i < g_table_entries; i++) {
        if (g_table[i].in_use &&
            g_table[i].ue_id == ue_id &&
            g_table[i].drb_id == drb_id) {
            *out = g_table[i];
            rc = 0;
            break;
        }
    }
    pthread_mutex_unlock(&g_mu);
    return rc;
}

/* Downlink SDAP QoS-flow -> DRB resolution (TS 37.324 §5.2.2): a DL
 * G-PDU arriving on the NG-U (N3) tunnel carries its QFI in the PDU
 * Session Container; the receiving gNB maps that QFI to the radio DRB
 * that carries the flow. Here the F1-U DRB TEID entries (drb_id != 0)
 * hold the per-DRB QFI stamped at Bearer Context Setup, so the DL DRB is
 * the radio-bearer entry for this UE whose QFI matches. */
int teid_lookup_dl_by_ue_qfi(uint32_t ue_id, uint8_t qfi,
                             struct teid_entry *out) {
    if (!out) return -EINVAL;
    pthread_mutex_lock(&g_mu);
    int rc = -ENOENT;
    for (uint32_t i = 0; i < g_table_entries; i++) {
        if (g_table[i].in_use &&
            g_table[i].ue_id == ue_id &&
            g_table[i].drb_id != 0u &&
            g_table[i].qfi == qfi) {
            *out = g_table[i];
            rc = 0;
            break;
        }
    }
    pthread_mutex_unlock(&g_mu);
    return rc;
}

int teid_release(uint32_t local_teid) {
    pthread_mutex_lock(&g_mu);
    uint32_t idx;
    int rc = find_slot_by_teid(local_teid, &idx);
    if (rc == 0) memset(&g_table[idx], 0, sizeof(g_table[idx]));
    pthread_mutex_unlock(&g_mu);
    return rc;
}

int teid_release_ue(uint32_t ue_id) {
    pthread_mutex_lock(&g_mu);
    int n = 0;
    for (uint32_t i = 0; i < g_table_entries; i++) {
        if (g_table[i].in_use && g_table[i].ue_id == ue_id) {
            memset(&g_table[i], 0, sizeof(g_table[i]));
            n++;
        }
    }
    pthread_mutex_unlock(&g_mu);
    return n;
}
