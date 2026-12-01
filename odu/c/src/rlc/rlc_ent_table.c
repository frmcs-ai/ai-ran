/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * rlc_ent_table.c — per-(UE, LCID) entity registry (see header).
 */
#include "rlc/rlc_ent_table.h"

#include <errno.h>
#include <pthread.h>
#include <stdlib.h>
#include <string.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RLC
#include "common/gnb_log.h"

struct ent_slot {
    uint8_t  used;
    uint32_t ue_id;
    uint8_t  lcid;
    struct rlc_entity *ent;
};

#define ENT_TABLE_N (RLC_ENT_MAX_UES * RLC_ENT_MAX_LCID)
static struct ent_slot g_table[ENT_TABLE_N];
static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;

/* The slot of each (ue_id, lcid): g_table index + 1, 0 empty - open
 * addressing with linear probing over twice the table, a power of two.
 * Every slot's data path finds its entities by (UE, LCID); a scan of the
 * table cost each lookup the build's UEs times its LCIDs. */
#define ENT_INDEX_N (2u << (32 - __builtin_clz(ENT_TABLE_N)))
static uint32_t g_index[ENT_INDEX_N];

static uint32_t ent_hash(uint32_t ue_id, uint8_t lcid) {
    return ((ue_id * 2654435761u) ^ ((uint32_t)lcid * 40503u)) & (ENT_INDEX_N - 1u);   /* Knuth's multiplicative hash */
}

static void index_add(uint32_t i) {
    for (uint32_t h = ent_hash(g_table[i].ue_id, g_table[i].lcid); ; h = (h + 1u) & (ENT_INDEX_N - 1u))
        if (g_index[h] == 0u) { g_index[h] = i + 1u; return; }
}

/* Removes table index i; the entries after it in its probe run move back
 * so no lookup stops early at the hole (deletion by backward shift). */
static void index_drop(uint32_t i) {
    uint32_t pos = ent_hash(g_table[i].ue_id, g_table[i].lcid);
    while (g_index[pos] != i + 1u) {
        if (g_index[pos] == 0u) return;
        pos = (pos + 1u) & (ENT_INDEX_N - 1u);
    }
    for (uint32_t j = pos; ; ) {
        j = (j + 1u) & (ENT_INDEX_N - 1u);
        if (g_index[j] == 0u) break;
        const struct ent_slot *e = &g_table[g_index[j] - 1u];
        const uint32_t k = ent_hash(e->ue_id, e->lcid);
        if (pos < j ? (pos < k && k <= j) : (pos < k || k <= j)) continue;   /* k in (pos, j]: it stays */
        g_index[pos] = g_index[j];
        pos = j;
    }
    g_index[pos] = 0u;
}

/* Local TS 38.331 V19.3.0 clause 9.2.1, "Default SRB configurations",
 * SRB1 column. These are specification-mandated defaults, named here so
 * the implementation below cannot drift away from its citation. Zero for
 * pollPDU/pollByte is this RLC implementation's explicit infinity sentinel. */
#define SPEC_SRB1_LCID                    1u
#define SPEC_SRB1_T_REASSEMBLY_MS        35u
#define SPEC_SRB1_T_POLL_RETRANSMIT_MS   45u
#define SPEC_SRB1_T_STATUS_PROHIBIT_MS    0u
#define SPEC_SRB1_POLL_PDU_INFINITY       0u
#define SPEC_SRB1_POLL_BYTE_INFINITY      0u
#define SPEC_SRB1_MAX_RETX_THRESHOLD      8u

static void sl_reset_all(void);

int rlc_ent_init(void) {
    pthread_mutex_lock(&g_mu);
    for (uint32_t i = 0; i < sizeof(g_table)/sizeof(g_table[0]); i++) {
        if (g_table[i].used && g_table[i].ent) {
            rlc_entity_release(g_table[i].ent);
        }
        memset(&g_table[i], 0, sizeof(g_table[i]));
    }
    memset(g_index, 0, sizeof(g_index));
    pthread_mutex_unlock(&g_mu);
    sl_reset_all();
    return 0;
}

void rlc_ent_shutdown(void) { rlc_ent_init(); }

static struct ent_slot *find_locked(uint32_t ue_id, uint8_t lcid) {
    for (uint32_t h = ent_hash(ue_id, lcid); g_index[h] != 0u; h = (h + 1u) & (ENT_INDEX_N - 1u)) {
        struct ent_slot *s = &g_table[g_index[h] - 1u];
        if (s->used && s->ue_id == ue_id && s->lcid == lcid) return s;
    }
    return NULL;
}

static struct ent_slot *alloc_locked(uint32_t ue_id, uint8_t lcid) {
    for (uint32_t i = 0; i < sizeof(g_table)/sizeof(g_table[0]); i++) {
        if (!g_table[i].used) {
            g_table[i].used  = 1;
            g_table[i].ue_id = ue_id;
            g_table[i].lcid  = lcid;
            g_table[i].ent   = NULL;
            index_add(i);
            return &g_table[i];
        }
    }
    return NULL;
}

/* Establish attempts refused at the table ceiling — observable so
 * bearer setup failures aren't silent. */
static uint64_t g_full_rejects;

uint64_t rlc_ent_full_rejects(void) {
    pthread_mutex_lock(&g_mu);
    uint64_t v = g_full_rejects;
    pthread_mutex_unlock(&g_mu);
    return v;
}

struct rlc_entity *rlc_ent_establish(uint32_t ue_id, uint8_t lcid,
                                     const struct rlc_entity_config *cfg)
{
    if (!cfg) return NULL;
    pthread_mutex_lock(&g_mu);
    struct ent_slot *s = find_locked(ue_id, lcid);
    if (s) {
        if (s->ent) rlc_entity_release(s->ent);
    } else {
        s = alloc_locked(ue_id, lcid);
        if (!s) {
            g_full_rejects++;
        GNB_WARN("rlc-entity-table-full",
                 "ue_id=%u lcid=%u refused: %u x %u RLC entity slots in use; "
                 "this bearer will carry no data", ue_id, lcid,
                 (unsigned)RLC_ENT_MAX_UES, (unsigned)RLC_ENT_MAX_LCID);
            pthread_mutex_unlock(&g_mu);
            return NULL;
        }
    }
    s->ent = rlc_entity_establish(cfg);
    struct rlc_entity *out = s->ent;
    pthread_mutex_unlock(&g_mu);
    /* Local TS 38.322 5.1: report the entity lifecycle at the registry,
     * where the real UE/LCID binding is known. ue_id is NOT an RNTI. */
    if (!out) {
        gnb_log_event("ERROR", GNB_MOD_RLC, "rlc-establish-failed",
                      "component=DU ue_id=%u lcid=%u mode=%u reason=entity-allocation-or-configuration impact=bearer-unavailable",
                      ue_id, lcid, (unsigned)cfg->mode);
    } else {
        gnb_log_event("INFO", GNB_MOD_RLC, "rlc-established",
                      "component=DU peer=UE ue_id=%u lcid=%u mode=%u upper_layer=%u path_index=%u action=entity-established",
                      ue_id, lcid, (unsigned)cfg->mode,
                      (unsigned)cfg->upper_layer, cfg->multi_path_index);
    }
    return out;
}

int rlc_ent_reestablish(uint32_t ue_id, uint8_t lcid) {
    pthread_mutex_lock(&g_mu);
    struct ent_slot *s = find_locked(ue_id, lcid);
    if (!s || !s->ent) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    rlc_entity_reestablish(s->ent);
    pthread_mutex_unlock(&g_mu);
    gnb_log_event("INFO", GNB_MOD_RLC, "rlc-reestablished",
                  "component=DU peer=UE ue_id=%u lcid=%u action=reset-RLC-state", ue_id, lcid);
    return 0;
}

int rlc_ent_release(uint32_t ue_id, uint8_t lcid) {
    pthread_mutex_lock(&g_mu);
    struct ent_slot *s = find_locked(ue_id, lcid);
    if (!s) { pthread_mutex_unlock(&g_mu); return -ENOENT; }
    if (s->ent) rlc_entity_release(s->ent);
    index_drop((uint32_t)(s - g_table));
    memset(s, 0, sizeof(*s));
    pthread_mutex_unlock(&g_mu);
    gnb_log_event("INFO", GNB_MOD_RLC, "rlc-released",
                  "component=DU peer=UE ue_id=%u lcid=%u action=release-RLC-entity", ue_id, lcid);
    return 0;
}

struct rlc_entity *rlc_ent_find(uint32_t ue_id, uint8_t lcid) {
    pthread_mutex_lock(&g_mu);
    struct ent_slot *s = find_locked(ue_id, lcid);
    struct rlc_entity *out = s ? s->ent : NULL;
    pthread_mutex_unlock(&g_mu);
    return out;
}

struct rlc_entity *rlc_ent_establish_srb1_default(uint32_t ue_id) {
    /* TS 38.321 Table 6.2.1-1: LCID 1 identifies SRB1's DCCH. */
    const uint8_t lcid = SPEC_SRB1_LCID;
    pthread_mutex_lock(&g_mu);
    struct ent_slot *s = find_locked(ue_id, lcid);
    if (s && s->ent) {
        struct rlc_entity *out = s->ent;
        pthread_mutex_unlock(&g_mu);
        return out;
    }
    if (!s) s = alloc_locked(ue_id, lcid);
    if (!s) {
        g_full_rejects++;
        GNB_WARN("rlc-entity-table-full",
                 "ue_id=%u lcid=%u refused: %u x %u RLC entity slots in use; "
                 "this bearer will carry no data", ue_id, lcid,
                 (unsigned)RLC_ENT_MAX_UES, (unsigned)RLC_ENT_MAX_LCID);
        pthread_mutex_unlock(&g_mu);
        return NULL;
    }
    /* Specification-defined SRB1 AM config.
     * TS 38.331 9.2.1 "Default SRB configurations", SRB1 column:
     *   RLC-Config CHOICE Am
     *   ul-AM-RLC:  sn-FieldLength size12, t-PollRetransmit ms45,
     *               pollPDU infinity, pollByte infinity,
     *               maxRetxThreshold t8
     *   dl-AM-RLC:  sn-FieldLength size12, t-Reassembly ms35,
     *               t-StatusProhibit ms0
     *   logicalChannelIdentity 1, priority 1, prioritisedBitRate
     *               infinity, logicalChannelGroup 0
     * These are SRB1 defaults the specification fixes, not a local choice.
     * pollPDU and pollByte are "infinity" (0 = disabled here); the poll
     * bit is still driven by t-PollRetransmit and the last-PDU /
     * last-segment rules, so the peer is prompted for a STATUS and the
     * UE's ARQ closes. */
    struct rlc_entity_config cfg = {0};
    cfg.mode = RLC_MODE_AM;
    cfg.am.sn_size              = RLC_AM_SN12;
    /* ms35, not the 50 that was here: the dl-AM-RLC row of the SRB1
     * column quoted above fixes t-Reassembly, so this is a CONSTANT of
     * the default configuration and not an operator choice. The code
     * and the comment beside it disagreed. */
    cfg.am.t_reassembly_ms      = SPEC_SRB1_T_REASSEMBLY_MS;
    cfg.am.t_poll_retransmit_ms = SPEC_SRB1_T_POLL_RETRANSMIT_MS;
    cfg.am.t_status_prohibit_ms = SPEC_SRB1_T_STATUS_PROHIBIT_MS;
    cfg.am.poll_pdu             = SPEC_SRB1_POLL_PDU_INFINITY;
    cfg.am.poll_byte            = SPEC_SRB1_POLL_BYTE_INFINITY;
    cfg.am.max_retx_threshold   = SPEC_SRB1_MAX_RETX_THRESHOLD;
    s->ent = rlc_entity_establish(&cfg);
    struct rlc_entity *out = s->ent;
    pthread_mutex_unlock(&g_mu);
    return out;
}

/* Explicit NR sidelink registry. Capacity is a build storage ceiling;
 * every entity's UM/AM mode, SN length and timers arrive in cfg. */
struct sl_slot {
    uint8_t used;
    uint32_t src_l2_id;
    uint32_t dst_l2_id;
    uint8_t lcid;
    struct rlc_entity *ent;
};

static struct sl_slot g_sl_table[RLC_ENT_MAX_SL];
static pthread_mutex_t g_sl_mu = PTHREAD_MUTEX_INITIALIZER;

static void sl_reset_all(void) {
    pthread_mutex_lock(&g_sl_mu);
    for (uint32_t i = 0; i < RLC_ENT_MAX_SL; i++) {
        if (g_sl_table[i].used && g_sl_table[i].ent)
            rlc_entity_release(g_sl_table[i].ent);
        memset(&g_sl_table[i], 0, sizeof(g_sl_table[i]));
    }
    pthread_mutex_unlock(&g_sl_mu);
}

static struct sl_slot *sl_find_locked(uint32_t src, uint32_t dst, uint8_t lcid) {
    for (uint32_t i = 0; i < RLC_ENT_MAX_SL; i++)
        if (g_sl_table[i].used && g_sl_table[i].src_l2_id == src &&
            g_sl_table[i].dst_l2_id == dst && g_sl_table[i].lcid == lcid)
            return &g_sl_table[i];
    return NULL;
}

static struct sl_slot *sl_alloc_locked(uint32_t src, uint32_t dst, uint8_t lcid) {
    for (uint32_t i = 0; i < RLC_ENT_MAX_SL; i++) {
        if (g_sl_table[i].used) continue;
        g_sl_table[i].used = 1;
        g_sl_table[i].src_l2_id = src;
        g_sl_table[i].dst_l2_id = dst;
        g_sl_table[i].lcid = lcid;
        return &g_sl_table[i];
    }
    return NULL;
}

struct rlc_entity *rlc_ent_sl_establish(uint32_t src_l2_id,
                                        uint32_t dst_l2_id,
                                        uint8_t lcid,
                                        const struct rlc_entity_config *cfg) {
    if (!cfg) return NULL;
    pthread_mutex_lock(&g_sl_mu);
    struct sl_slot *s = sl_find_locked(src_l2_id, dst_l2_id, lcid);
    if (s && s->ent) rlc_entity_release(s->ent);
    if (!s) s = sl_alloc_locked(src_l2_id, dst_l2_id, lcid);
    if (!s) {
        pthread_mutex_unlock(&g_sl_mu);
        return NULL;
    }
    s->ent = rlc_entity_establish(cfg);
    struct rlc_entity *out = s->ent;
    pthread_mutex_unlock(&g_sl_mu);
    return out;
}

int rlc_ent_sl_release(uint32_t src_l2_id, uint32_t dst_l2_id, uint8_t lcid) {
    pthread_mutex_lock(&g_sl_mu);
    struct sl_slot *s = sl_find_locked(src_l2_id, dst_l2_id, lcid);
    if (!s) {
        pthread_mutex_unlock(&g_sl_mu);
        return -ENOENT;
    }
    if (s->ent) rlc_entity_release(s->ent);
    memset(s, 0, sizeof(*s));
    pthread_mutex_unlock(&g_sl_mu);
    return 0;
}

struct rlc_entity *rlc_ent_sl_find(uint32_t src_l2_id, uint32_t dst_l2_id,
                                   uint8_t lcid) {
    pthread_mutex_lock(&g_sl_mu);
    struct sl_slot *s = sl_find_locked(src_l2_id, dst_l2_id, lcid);
    struct rlc_entity *out = s ? s->ent : NULL;
    pthread_mutex_unlock(&g_sl_mu);
    return out;
}

void rlc_ent_foreach(void (*fn)(uint32_t ue_id, uint8_t lcid,
                                struct rlc_entity *e, void *arg),
                     void *arg)
{
    if (!fn) return;
    pthread_mutex_lock(&g_mu);
    for (uint32_t i = 0; i < RLC_ENT_MAX_UES * RLC_ENT_MAX_LCID; i++) {
        if (g_table[i].used) {
            fn(g_table[i].ue_id, g_table[i].lcid, g_table[i].ent, arg);
        }
    }
    pthread_mutex_unlock(&g_mu);
}
