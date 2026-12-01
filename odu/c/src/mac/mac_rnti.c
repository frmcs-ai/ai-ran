/* Copyright (c) 2026 MakeMyTechnology. All rights reserved. */
#include "mac/mac_rnti.h"

#include <pthread.h>
#include <string.h>

/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_RA
#include "common/gnb_log.h"

/* One bit per identifier. 64 KiB of identifiers is 8 KiB of bitmap --
 * cheaper than any structure that would need searching, and it makes
 * "is this in use" exact rather than inferred from some other table. */
/* One bit per 16-bit RNTI value. TS 38.321 7.1: "RNTI values are
 * presented in Table 7.1-1", which spans 0000 to FFFF, so the
 * bitmap covers the whole space and the assignable range is
 * enforced by the allocator rather than by the array size. */
#define RNTI_WORDS (0x10000u / 32u)
static uint32_t g_used[RNTI_WORDS];
static uint32_t g_cursor = MAC_RNTI_MIN;
static unsigned g_count;
static pthread_mutex_t g_mu = PTHREAD_MUTEX_INITIALIZER;

static inline int bit_get(uint16_t r) {
    return (g_used[r >> 5] >> (r & 31u)) & 1u;
}
static inline void bit_set(uint16_t r) { g_used[r >> 5] |= 1u << (r & 31u); }
static inline void bit_clr(uint16_t r) { g_used[r >> 5] &= ~(1u << (r & 31u)); }

void mac_rnti_init(void)
{
    pthread_mutex_lock(&g_mu);
    memset(g_used, 0, sizeof(g_used));
    g_cursor = MAC_RNTI_MIN;
    g_count = 0;
    pthread_mutex_unlock(&g_mu);
}

uint16_t mac_rnti_alloc(void)
{
    uint16_t out = 0;
    pthread_mutex_lock(&g_mu);
    const uint32_t span = MAC_RNTI_MAX - MAC_RNTI_MIN + 1u;
    for (uint32_t i = 0; i < span; i++) {
        uint32_t c = g_cursor + i;
        /* Wrap within the assignable range, never onto the reserved
         * values at the top or onto 0. */
        while (c > MAC_RNTI_MAX) c -= span;
        if (c < MAC_RNTI_MIN) c = MAC_RNTI_MIN;
        if (!bit_get((uint16_t)c)) {
            out = (uint16_t)c;
            bit_set(out);
            g_count++;
            g_cursor = (c + 1u > MAC_RNTI_MAX) ? MAC_RNTI_MIN : c + 1u;
            break;
        }
    }
    pthread_mutex_unlock(&g_mu);
    if (out)
        GNB_INFO("rnti-alloc", "rnti=%#06x allocated, %u in use of %u",
                 out, g_count, MAC_RNTI_MAX - MAC_RNTI_MIN + 1u);
    if (out == 0)
        GNB_ERROR("rnti-space-exhausted",
                  "no free RNTI in 0x%04x..0x%04x: %u in use. New UEs "
                  "cannot be addressed until some are released",
                  MAC_RNTI_MIN, MAC_RNTI_MAX, g_count);
    return out;
}

void mac_rnti_release(uint16_t rnti)
{
    if (rnti < MAC_RNTI_MIN || rnti > MAC_RNTI_MAX) return;
    pthread_mutex_lock(&g_mu);
    const int was = bit_get(rnti);
    if (was) { bit_clr(rnti); if (g_count) g_count--; }
    const unsigned now = g_count;
    pthread_mutex_unlock(&g_mu);
    if (was) {
        GNB_INFO("rnti-release", "rnti=%#06x released, %u still in use",
                 rnti, now);
    } else {
        /* Releasing something never allocated means an ownership bug
         * upstream: some path believes it owns an identifier it does
         * not, and the real owner is about to lose it. */
        GNB_WARN("rnti-double-release",
                 "rnti=%#06x released but was not allocated", rnti);
    }
}

int mac_rnti_in_use(uint16_t rnti)
{
    if (rnti < MAC_RNTI_MIN || rnti > MAC_RNTI_MAX) return 0;
    pthread_mutex_lock(&g_mu);
    int v = bit_get(rnti);
    pthread_mutex_unlock(&g_mu);
    return v;
}

unsigned mac_rnti_used(void)
{
    pthread_mutex_lock(&g_mu);
    unsigned v = g_count;
    pthread_mutex_unlock(&g_mu);
    return v;
}
