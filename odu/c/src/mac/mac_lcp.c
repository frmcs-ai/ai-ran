/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_lcp.c — TS 38.321 §5.4.3 LCP + §5.4.4 SR + §5.4.5 BSR + §5.4.6
 * PHR.
 *
 * §5.4.3.1.1: "The Logical Channel Prioritization (LCP) procedure is
 * applied whenever a new transmission is performed. RRC controls the
 * scheduling of uplink data by signalling for each logical channel per
 * MAC entity: - priority where an increasing priority value indicates a
 * lower priority level." Every knob below is one the network signalled,
 * so the gNB scheduling against different values schedules against a
 * UE that is not there.
 */
#include "mac/mac_lcp.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"
#include "mac/mac_codec.h"

#include <errno.h>
#include <string.h>

void mac_lcp_init(struct mac_lcp_state *s) {
    if (s) memset(s, 0, sizeof(*s));
}

static struct mac_lcp_lch *lch_find(struct mac_lcp_state *s, uint8_t lcid) {
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        if (s->lch[i].used && s->lch[i].lcid == lcid) return &s->lch[i];
    }
    return NULL;
}

int mac_lcp_add_lch(struct mac_lcp_state *s, uint8_t lcid, uint8_t prio,
                    uint8_t lcg, uint32_t pbr_bytes_ms, uint32_t bsd_ms)
{
    if (!s) return -EINVAL;
    struct mac_lcp_lch *l = lch_find(s, lcid);
    if (!l) {
        for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
            if (!s->lch[i].used) { l = &s->lch[i]; break; }
        }
        if (!l) return -ENOSPC;
        memset(l, 0, sizeof(*l));
        l->used = 1;
    }
    l->lcid         = lcid;
    l->priority     = prio;
    l->lcg          = lcg;
    l->pbr_bytes_ms = pbr_bytes_ms;
    l->bsd_ms       = bsd_ms;
    /* §5.4.3.1.1: "The MAC entity shall initialize Bj of the logical
     * channel to zero when the logical channel is established", and
     * "if the value of Bj is greater than the bucket size (i.e. PBR ×
     * BSD): set Bj to the bucket size" -- the cap applied in
     * mac_lcp_tick. (An earlier comment here attributed a sentence to
     * a "§5.4.3.1 NOTE" that does not exist in the clause; the two
     * above are the verbatim rules.) */
    l->bj = 0;
    return 0;
}

int mac_lcp_set_pending(struct mac_lcp_state *s, uint8_t lcid,
                        uint32_t pending)
{
    if (!s) return -EINVAL;
    struct mac_lcp_lch *l = lch_find(s, lcid);
    if (!l) return -ENOENT;

    /* §5.4.5 Regular-BSR trigger, verbatim: "UL data, for a logical
     * channel which belongs to an LCG, becomes available to the MAC
     * entity; and either - this UL data belongs to a logical channel
     * with higher priority than the priority of any logical channel
     * containing available UL data which belong to any LCG; or - none
     * of the logical channels which belong to an LCG contains any
     * available UL data. in which case the BSR is referred below to as
     * 'Regular BSR'".
     *
     * What is implemented is a deliberate SUPERSET of that, not the
     * clause exactly: leg (a) treats equal priority as not-higher, and
     * leg (b) tests only the arriving LCH's own LCG rather than every
     * LCG. Both err towards triggering, and an extra Regular BSR costs
     * a subheader plus one octet, while a missed one stalls the uplink
     * until the periodic timer fires. */
    if (pending > 0 && l->pending == 0) {
        int higher_prio_has_data = 0;
        int lcg_had_data = 0;
        for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
            const struct mac_lcp_lch *o = &s->lch[i];
            if (!o->used || o->lcid == lcid) continue;
            if (o->pending > 0 && o->priority < l->priority) {
                higher_prio_has_data = 1;
            }
            if (o->pending > 0 && o->lcg == l->lcg) {
                lcg_had_data = 1;
            }
        }
        if (!higher_prio_has_data || !lcg_had_data) {
            s->regular_bsr_pending = 1;
        }
    }
    l->pending = pending;
    return 0;
}

void mac_lcp_tick(struct mac_lcp_state *s, uint64_t now_ms) {
    if (!s) return;
    if (s->last_tick_ms == 0) { s->last_tick_ms = now_ms; return; }
    if (now_ms <= s->last_tick_ms) return;
    uint64_t delta = now_ms - s->last_tick_ms;
    s->last_tick_ms = now_ms;
    /* §5.4.3.1.1 (NOT §5.4.3.1.2, which is "Selection of logical
     * channels"): "increment Bj by the product PBR × T before every
     * instance of the LCP procedure, where T is the time elapsed since
     * Bj was last incremented" and "if the value of Bj is greater than
     * the bucket size (i.e. PBR × BSD): set Bj to the bucket size". */
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        struct mac_lcp_lch *l = &s->lch[i];
        /* kBps0 accumulates nothing (PBR x T is zero), and an infinite
         * PBR has no bucket to fill -- mac_lcp_allocate never consults
         * Bj for it. Both are skipped, for different reasons. */
        if (!l->used) continue;
        if (l->pbr_bytes_ms == 0u ||
            l->pbr_bytes_ms == MAC_LCP_PBR_INFINITY) continue;
        int64_t  inc = (int64_t)l->pbr_bytes_ms * (int64_t)delta;
        int64_t  cap_b = (int64_t)l->pbr_bytes_ms * (int64_t)l->bsd_ms;
        int64_t  nbj = (int64_t)l->bj + inc;
        if (cap_b > 0 && nbj > cap_b) nbj = cap_b;
        l->bj = (int32_t)nbj;
    }
    /* §5.4.5: "periodicBSR-Timer expires, in which case the BSR is
     * referred below to as 'Periodic BSR'" -- a Periodic BSR, not a
     * Regular one, so it never raises an SR. The clause attaches NO
     * data condition to this trigger; the any_data test below is a
     * local restriction that suppresses the all-zero report, and it is
     * the one place this file is narrower than the clause. */
    if (s->periodic_bsr_ms > 0 && now_ms >= s->periodic_bsr_deadline) {
        int any_data = 0;
        for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
            if (s->lch[i].used && s->lch[i].pending > 0) { any_data = 1; break; }
        }
        if (any_data) s->periodic_bsr_pending = 1;
        s->periodic_bsr_deadline = now_ms + s->periodic_bsr_ms;
    }
    /* §5.4.5, verbatim: "retxBSR-Timer expires, and at least one of the
     * logical channels which belong to an LCG contains UL data, in
     * which case the BSR is referred below to as 'Regular BSR'". */
    if (s->retx_bsr_running && now_ms >= s->retx_bsr_deadline) {
        int any_data = 0;
        for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
            if (s->lch[i].used && s->lch[i].pending > 0) { any_data = 1; break; }
        }
        if (any_data) s->regular_bsr_pending = 1;
        s->retx_bsr_running = 0; /* retriggered on next BSR tx */
    }
}

static int cmp_priority_asc(const void *a, const void *b) {
    const struct mac_lcp_lch *x = *(const struct mac_lcp_lch *const *)a;
    const struct mac_lcp_lch *y = *(const struct mac_lcp_lch *const *)b;
    if (x->priority != y->priority) return x->priority - y->priority;
    return x->lcid - y->lcid;
}

#include <stdlib.h>

int mac_lcp_allocate(struct mac_lcp_state *s, uint32_t grant_bytes,
                     struct mac_lcp_alloc *out, uint32_t cap,
                     uint32_t *n_filled)
{
    if (!s || !out || !n_filled) return -EINVAL;
    *n_filled = 0;

    /* Collect active LCHs with pending data. */
    struct mac_lcp_lch *active[MAC_LCP_MAX_LCH];
    uint32_t n_active = 0;
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        if (s->lch[i].used && s->lch[i].pending > 0) {
            active[n_active++] = &s->lch[i];
        }
    }
    if (n_active == 0) return 0;
    qsort(active, n_active, sizeof(active[0]), cmp_priority_asc);

    /* The caller's array bounds how many logical channels this grant can
     * carry. Serving more than that used to DEDUCT from l->pending
     * without recording an entry, so those bytes were removed from the
     * channel's buffer and never put in a MAC PDU -- data destroyed
     * inside the allocator, invisible to every layer above. `cap` now
     * bounds the channels considered instead, in the priority order
     * §5.4.3.1.3 fixes, so what is dropped is the LOWEST-priority
     * channels and it is dropped by not being served at all. */
    if (n_active > cap) n_active = cap;

    uint32_t left = grant_bytes;

    /* First allocation pass, TS 38.321 §5.4.3.1.3: "logical channels selected in
     * clause 5.4.3.1.2 for the UL grant with Bj > 0 are allocated
     * resources in a decreasing priority order. If the PBR of a logical
     * channel is set to infinity, the MAC entity shall allocate
     * resources for all the data that is available for transmission on
     * the logical channel before meeting the PBR of the lower priority
     * logical channel(s)".
     *
     * The 'infinity' exemption is the SECOND sentence and it needs its
     * own encoding: TS 38.331 LogicalChannelConfig declares
     * "prioritisedBitRate ENUMERATED {kBps0, kBps8, kBps16, kBps32,
     * kBps64, kBps128, kBps256, kBps512, kBps1024, kBps2048, kBps4096,
     * kBps8192, kBps16384, kBps32768, kBps65536, infinity}", so kBps0
     * and infinity are two DIFFERENT signalled values. pbr_bytes_ms == 0
     * used to mean infinity here, which left kBps0 -- a bearer the
     * network deliberately gave no prioritised rate -- inexpressible,
     * and gave it the whole grant ahead of every other channel instead
     * of nothing. Zero is now literally kBps0; infinity is
     * MAC_LCP_PBR_INFINITY. */
    for (uint32_t i = 0; i < n_active && left > 0; i++) {
        struct mac_lcp_lch *l = active[i];
        int32_t take = (int32_t)left;
        if ((int32_t)l->pending < take) take = (int32_t)l->pending;
        if (l->pbr_bytes_ms != MAC_LCP_PBR_INFINITY && l->bj < take)
            take = l->bj > 0 ? l->bj : 0;
        if (take <= 0) continue;
        out[*n_filled].lcid  = l->lcid;
        out[*n_filled].bytes = (uint32_t)take;
        (*n_filled)++;
        /* §5.4.3.1.3, the step between the two allocations: "decrement
         * Bj by the total size of MAC SDUs served to logical channel j
         * above". "above" is this phase, and this is the only decrement
         * the clause has. */
        l->bj      -= take;
        l->pending -= (uint32_t)take;
        left       -= (uint32_t)take;
    }

    /* Remaining-resource pass, TS 38.321 §5.4.3.1.3: "if any resources remain: ... all
     * the logical channels selected in clause 5.4.3.1.2 are served in a
     * strict decreasing priority order (regardless of the value of Bj)
     * until either the data for that logical channel or the UL grant is
     * exhausted, whichever comes first. Logical channels with equal
     * applied priority should be served equally."
     *
     * Bj is NOT touched here. The clause orders its steps
     * allocate / "decrement Bj by the total size of MAC SDUs served to
     * logical channel j above" / "if any resources remain", so the
     * decrement is scoped to phase 1 by both position and the word
     * "above". This loop used to decrement too -- a local choice, and
     * one with a cost: bytes that phase 2 hands out "regardless of the
     * value of Bj" were charged to the bucket, so a channel that took
     * leftover capacity in one grant got a smaller prioritised share in
     * the next. Nothing in the clause asks for that.
     *
     * "NOTE 1: The value of Bj can be negative." still holds under the
     * clause: a real UE serves whole MAC SDUs, so the last SDU of phase
     * 1 can overshoot the remaining Bj. This allocator deals in byte
     * counts rather than SDUs and so stops exactly at Bj; that is a
     * fidelity limit of the interface, not a reason to drain the bucket
     * somewhere the clause does not.
     *
     * "should be served equally" is not honoured either: cmp_priority_asc
     * breaks a priority tie by LCID, so equal-priority channels are
     * served in LCID order and the lowest LCID can exhaust the grant.
     * The clause says "should", not "shall". */
    for (uint32_t i = 0; i < n_active && left > 0; i++) {
        struct mac_lcp_lch *l = active[i];
        if (l->pending == 0) continue;
        uint32_t take = (l->pending < left) ? l->pending : left;
        /* Merge into an existing entry for the same LCID if present. */
        int merged = 0;
        for (uint32_t k = 0; k < *n_filled; k++) {
            if (out[k].lcid == l->lcid) {
                out[k].bytes += take;
                merged = 1; break;
            }
        }
        if (!merged) {
            out[*n_filled].lcid  = l->lcid;
            out[*n_filled].bytes = take;
            (*n_filled)++;
        }
        l->pending -= take;
        left       -= take;
    }
    return 0;
}

/* TS 38.321 Table 6.1.3.1-1 "Buffer size levels (in bytes) for 5-bit
 * Buffer Size field". Index to BS value, checked against the clause in
 * full: 0 0, 1 10, 2 14, 3 20, 4 28, 5 38, 6 53, 7 74, 8 102, 9 142,
 * 10 198, 11 276, 12 384, 13 535, 14 745, 15 1038, 16 1446, 17 2014,
 * 18 2806, 19 3909, 20 5446, 21 7587, 22 10570, 23 14726, 24 20516,
 * 25 28581, 26 39818, 27 55474, 28 77284, 29 107669, 30 150000,
 * 31 "> 150000".
 *
 * Shared by the bytes->index mapper and its index->bytes inverse. A
 * wrong entry does not fail: it silently mis-sizes every uplink grant
 * the BSR asks for. */
static const uint32_t g_bs_thresh[31] = {
    0,     10,    14,    20,    28,    38,    53,    74,
    102,   142,   198,   276,   384,   535,   745,   1038,
    1446,  2014,  2806,  3909,  5446,  7587,  10570, 14726,
    20516, 28581, 39818, 55474, 77284, 107669, 150000
};

uint8_t mac_lcp_bs_index(uint32_t bytes) {
    for (int i = 30; i >= 0; i--) {
        if (bytes > g_bs_thresh[i]) return (uint8_t)(i + 1);
    }
    return 0;
}

/* Inverse of mac_lcp_bs_index: the byte upper bound of the reported
 * range — what the gNB assumes the UE has buffered when sizing a
 * grant from a Short BSR. Index 31 means "> 150000 bytes"; clamp to
 * the boundary so one report never sizes more than one max range. */
uint32_t mac_lcp_bs_bytes(uint8_t index) {
    if (index == 0) return 0;
    if (index >= 31) return 150000u;
    return g_bs_thresh[index];
}

/* TS 38.321 Table 6.1.3.1-2 "Buffer size levels (in bytes) for 8-bit
 * Buffer Size field", transcribed value by value from the clause.
 * §6.1.3.1: "The values for the 8-bit Buffer Size fields in the Long
 * BSR format, the Long Truncated BSR format, the Extended Long BSR
 * format, and the Extended Long Truncated format are shown in Table
 * 6.1.3.1-2."
 *
 * Index 0 is 0 bytes; indexes 1..253 are the levels below; index 254
 * is "> 81338368" and index 255 is Reserved -- so 254, not 255, is the
 * overflow codepoint and 255 must never be signalled.
 *
 * This used to be SYNTHESISED from a geometric progression of ratio
 * 1.05 anchored at 10. The specification's progression is ~1.065, so
 * every index above the first few was wrong -- index 64 came out 216
 * against the table's 560 -- and the gNB sizes UL grants straight off
 * mac_lcp_bs_bytes_long(), so a whole cell's uplink allocation was
 * derived from numbers that are not in any table.
 *
 * TS 38.321 Table 6.1.3.1-2, index 0 first: */
static const uint32_t g_bs_long_thresh[254] = {
           0,       10,       11,       12,       13,       14,       15,       16,
          17,       18,       19,       20,       22,       23,       25,       26,
          28,       30,       32,       34,       36,       38,       40,       43,
          46,       49,       52,       55,       59,       62,       66,       71,
          75,       80,       85,       91,       97,      103,      110,      117,
         124,      132,      141,      150,      160,      170,      181,      193,
         205,      218,      233,      248,      264,      281,      299,      318,
         339,      361,      384,      409,      436,      464,      494,      526,
         560,      597,      635,      677,      720,      767,      817,      870,
         926,      987,     1051,     1119,     1191,     1269,     1351,     1439,
        1532,     1631,     1737,     1850,     1970,     2098,     2234,     2379,
        2533,     2698,     2873,     3059,     3258,     3469,     3694,     3934,
        4189,     4461,     4751,     5059,     5387,     5737,     6109,     6506,
        6928,     7378,     7857,     8367,     8910,     9488,    10104,    10760,
       11458,    12202,    12994,    13838,    14736,    15692,    16711,    17795,
       18951,    20181,    21491,    22885,    24371,    25953,    27638,    29431,
       31342,    33376,    35543,    37850,    40307,    42923,    45709,    48676,
       51836,    55200,    58784,    62599,    66663,    70990,    75598,    80505,
       85730,    91295,    97221,   103532,   110252,   117409,   125030,   133146,
      141789,   150992,   160793,   171231,   182345,   194182,   206786,   220209,
      234503,   249725,   265935,   283197,   301579,   321155,   342002,   364202,
      387842,   413018,   439827,   468377,   498780,   531156,   565634,   602350,
      641449,   683087,   727427,   774645,   824928,   878475,   935498,   996222,
     1060888,  1129752,  1203085,  1281179,  1364342,  1452903,  1547213,  1647644,
     1754595,  1868488,  1989774,  2118933,  2256475,  2402946,  2558924,  2725027,
     2901912,  3090279,  3290873,  3504487,  3731968,  3974215,  4232186,  4506902,
     4799451,  5110989,  5442750,  5796046,  6172275,  6572925,  6999582,  7453933,
     7937777,  8453028,  9001725,  9586039, 10208280, 10870913, 11576557, 12328006,
    13128233, 13980403, 14887889, 15854280, 16883401, 17979324, 19146385, 20389201,
    21712690, 23122088, 24622972, 26221280, 27923336, 29735875, 31666069, 33721553,
    35910462, 38241455, 40723756, 43367187, 46182206, 49179951, 52372284, 55771835,
    59392055, 63247269, 67352729, 71724679, 76380419, 81338368,
};

/* Inverse of mac_lcp_bs_index_long -- byte upper bound of the reported
 * range per LCG. Index 254 means "> 81338368 bytes"; clamp to the
 * boundary so one report never sizes more than one maximum range.
 * Index 255 is Reserved and cannot appear in a conformant CE; it is
 * clamped the same way rather than indexing past the table. */
uint32_t mac_lcp_bs_bytes_long(uint8_t index) {
    if (index == 0) return 0;
    if (index >= 254) return g_bs_long_thresh[253];
    return g_bs_long_thresh[index];
}

/* §6.1.3.1 Table 6.1.3.1-2 -- 8-bit long-BSR buffer-size index. Same
 * convention as the 5-bit mapper: the reported index is the SMALLEST
 * one whose BS value is at least the buffered byte count, because
 * §6.1.3.1 says "The Buffer Size field identifies the total amount of
 * data available" -- a level below the true occupancy under-reports it
 * and the grant that comes back is short. */
uint8_t mac_lcp_bs_index_long(uint32_t bytes) {
    if (bytes == 0) return 0;
    if (bytes > g_bs_long_thresh[253]) return 254; /* "> 81338368" */
    /* Binary search for the smallest idx with thresh[idx] >= bytes. */
    int lo = 1, hi = 253;
    while (lo < hi) {
        int mid = (lo + hi) / 2;
        if (g_bs_long_thresh[mid] >= bytes) hi = mid; else lo = mid + 1;
    }
    return (uint8_t)lo;
}

void mac_lcp_config_timers(struct mac_lcp_state *s,
                           uint32_t periodic_ms, uint32_t retx_ms)
{
    if (!s) return;
    s->periodic_bsr_ms = periodic_ms;
    s->retx_bsr_ms     = retx_ms;
    if (periodic_ms > 0) {
        s->periodic_bsr_deadline = s->last_tick_ms + periodic_ms;
    }
}

void mac_lcp_trigger_padding_bsr(struct mac_lcp_state *s) {
    if (s) s->padding_bsr_pending = 1;
}

void mac_lcp_bsr_transmitted(struct mac_lcp_state *s, uint64_t now_ms) {
    if (!s) return;
    s->regular_bsr_pending  = 0;
    s->periodic_bsr_pending = 0;
    s->padding_bsr_pending  = 0;
    /* §5.4.5: restart periodicBSR-Timer and retxBSR-Timer on TX. */
    if (s->periodic_bsr_ms > 0) {
        s->periodic_bsr_deadline = now_ms + s->periodic_bsr_ms;
    }
    if (s->retx_bsr_ms > 0) {
        s->retx_bsr_running  = 1;
        s->retx_bsr_deadline = now_ms + s->retx_bsr_ms;
    }
}

int mac_lcp_build_bsr(const struct mac_lcp_state *s, int truncated,
                      uint8_t *out, uint32_t cap, uint32_t *out_len,
                      uint8_t *lcid_out)
{
    if (!s || !out || !out_len || !lcid_out) return -EINVAL;

    /* Sum pending per LCG. */
    uint32_t per_lcg[8] = {0};
    uint32_t lcgs_with_data = 0;
    for (uint32_t i = 0; i < MAC_LCP_MAX_LCH; i++) {
        const struct mac_lcp_lch *l = &s->lch[i];
        if (!l->used || l->pending == 0) continue;
        if (l->lcg >= 8) continue;
        if (per_lcg[l->lcg] == 0) lcgs_with_data++;
        per_lcg[l->lcg] += l->pending;
    }

    if (lcgs_with_data <= 1) {
        /* Short (truncated) BSR: 1 octet, LCG index + BS index. */
        int lcg = -1;
        for (int i = 0; i < 8; i++) if (per_lcg[i] > 0) { lcg = i; break; }
        if (lcg < 0) lcg = 0;
        *lcid_out = truncated ? MAC_LCID_UL_SHORT_TRUNC_BSR
                              : MAC_LCID_UL_SHORT_BSR;
        return mac_ce_short_bsr_encode((uint8_t)lcg,
                                       mac_lcp_bs_index(per_lcg[lcg]),
                                       out, cap, out_len);
    }
    /* Long BSR (§6.1.3.1): LCG bitmap + per-LCG 8-bit BS index per
     * Table 6.1.3.1-2. */
    struct mac_long_bsr b = {0};
    for (int i = 0; i < 8; i++) {
        if (per_lcg[i] > 0) {
            b.lcg_bitmap |= (uint8_t)(1u << i);
            b.bs_index[i] = mac_lcp_bs_index_long(per_lcg[i]);
        }
    }
    *lcid_out = truncated ? MAC_LCID_UL_LONG_TRUNC_BSR
                          : MAC_LCID_UL_LONG_BSR;
    return mac_ce_long_bsr_encode(&b, out, cap, out_len);
}

int  mac_lcp_sr_pending(const struct mac_lcp_state *s) {
    return s ? (s->sr_pending || s->regular_bsr_pending) : 0;
}
void mac_lcp_sr_sent(struct mac_lcp_state *s) {
    if (!s) return;
    s->sr_pending = 0;
    s->sr_counter++;
    /* §5.4.4: the SR is only signalled while "SR_COUNTER <
     * sr-TransMax"; on the else branch the MAC entity shall "initiate a
     * Random Access procedure (see clause 5.1) on the SpCell and cancel
     * all pending SRs". Latched via sr_failure for the upper layer.
     *
     * "cancel all pending SRs" is exactly that -- SRs. The Regular BSR
     * flag is cleared because mac_lcp_sr_pending() reads it as a
     * pending SR, so leaving it set would leave an SR pending after the
     * clause says to cancel them. The PERIODIC BSR flag used to be
     * cleared here too: a Periodic BSR is not an SR (§5.4.5 gives it
     * its own name and it never triggers one), so cancelling it dropped
     * a report the clause never asked to drop. */
    if (s->sr_trans_max > 0 && s->sr_counter >= s->sr_trans_max) {
        s->sr_failure          = 1;
        s->regular_bsr_pending = 0;
    }
}
int mac_lcp_sr_failed(const struct mac_lcp_state *s) {
    return s ? s->sr_failure : 0;
}
void mac_lcp_config_sr(struct mac_lcp_state *s, uint32_t sr_trans_max) {
    if (s) s->sr_trans_max = sr_trans_max;
}

int mac_lcp_bsr_pending(const struct mac_lcp_state *s) {
    return s ? (s->regular_bsr_pending || s->periodic_bsr_pending ||
                s->padding_bsr_pending) : 0;
}

void mac_lcp_phr_trigger(struct mac_lcp_state *s) {
    if (s) s->phr_pending = 1;
}
int  mac_lcp_phr_pending(const struct mac_lcp_state *s) {
    return s ? s->phr_pending : 0;
}
void mac_lcp_phr_sent(struct mac_lcp_state *s) {
    if (s) s->phr_pending = 0;
}
