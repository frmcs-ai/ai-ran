/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_lcp.h — TS 38.321 §5.4.3 Logical Channel Prioritization +
 * §5.4.4 Scheduling Request + §5.4.5 Buffer Status Reporting +
 * §5.4.6 Power Headroom Reporting.
 *
 * §5.4.3.1.1: "The Logical Channel Prioritization (LCP) procedure is
 * applied whenever a new transmission is performed. RRC controls the
 * scheduling of uplink data by signalling for each logical channel per
 * MAC entity: - priority where an increasing priority value indicates a
 * lower priority level." 
 *
 * LCP selects, for a given UL grant, how many bytes per logical
 * channel to multiplex. Per §5.4.3.1:
 *   - each LCH has priority (lower = higher), PBR, BSD, and a token
 *     bucket Bj capped at PBR×BSD;
 *   - Bj accumulates PBR × elapsed each subframe;
 *   - allocation phase 1: serve LCHs in decreasing priority, up to
 *     min(Bj, pending_data) bytes each; decrement Bj;
 *   - allocation phase 2: fill remaining grant by priority order
 *     regardless of Bj.
 *
 * §5.4.4 SR triggering: triggered when a regular BSR is triggered AND
 * no UL grant is available. §5.4.5 BSR triggers include regular BSR
 * (data becomes available for LCH with higher priority than any LCH
 * whose data is waiting), periodic BSR, padding BSR.
 */
#ifndef GNB_MAC_LCP_H
#define GNB_MAC_LCP_H

#include <stdint.h>

/* TS 38.321 Table 6.2.1-1 row "1-32": "Identity of the logical channel
 * of DCCH, DTCH and multicast MTCH", so 32 is the count the
 * specification allows, not a local cap. */
#include "common/gnb_capacity.h"

#define MAC_LCP_MAX_LCH GNB_MAX_LCH

/* prioritisedBitRate = infinity.
 *
 * TS 38.331 LogicalChannelConfig: "prioritisedBitRate ENUMERATED
 * {kBps0, kBps8, kBps16, kBps32, kBps64, kBps128, kBps256, kBps512,
 * kBps1024, kBps2048, kBps4096, kBps8192, kBps16384, kBps32768,
 * kBps65536, infinity}". kBps0 and infinity are two DISTINCT signalled
 * values, so an encoding in which one number means both cannot carry
 * what RRC sent. pbr_bytes_ms == 0 used to be read as infinity, which
 * is the opposite of kBps0's effect under §5.4.3.1.3: an infinite PBR
 * takes all its available data ahead of every lower-priority channel,
 * while kBps0 accumulates no tokens and so takes nothing in phase 1.
 *
 * A sentinel rather than an extra flag because pbr_bytes_ms is already
 * bytes per millisecond and the largest FINITE enumerand, kBps65536, is
 * 65536 bytes/ms -- nowhere near UINT32_MAX, so no legal rate collides
 * with it. */
#define MAC_LCP_PBR_INFINITY 0xFFFFFFFFu

struct mac_lcp_lch {
    uint8_t  used;
    uint8_t  lcid;
    uint8_t  priority;     /* 1..16, lower is higher priority       */
    uint8_t  lcg;          /* 0..7, Logical Channel Group (for BSR) */
    uint32_t pbr_bytes_ms; /* prioritisedBitRate in bytes per ms;
                            * MAC_LCP_PBR_INFINITY = 'infinity',
                            * 0 = the kBps0 enumerand              */
    uint32_t bsd_ms;       /* bucketSizeDuration, ms                 */
    int32_t  bj;           /* token bucket, bytes (signed; capped)  */
    uint32_t pending;      /* bytes pending on this LCH             */
};

struct mac_lcp_state {
    struct mac_lcp_lch lch[MAC_LCP_MAX_LCH];
    uint64_t last_tick_ms;

    /* §5.4.5 trigger state. */
    uint8_t  regular_bsr_pending;
    uint8_t  periodic_bsr_pending;
    uint8_t  padding_bsr_pending;

    /* §5.4.5 timers (periodicBSR-Timer, retxBSR-Timer) + last-fire
     * timestamps. 0 disables the timer. retxBSR-Timer is (re)started when
     * a BSR is transmitted; periodicBSR-Timer runs continuously. */
    uint32_t periodic_bsr_ms;
    uint32_t retx_bsr_ms;
    uint64_t periodic_bsr_deadline;
    uint64_t retx_bsr_deadline;
    uint8_t  retx_bsr_running;

    /* §5.4.4 SR state. */
    uint8_t  sr_pending;
    uint32_t sr_counter;     /* incremented on each transmission */
    uint32_t sr_trans_max;   /* sr-TransMax (0 = no cap)               */
    uint8_t  sr_failure;     /* SR failure latched → upper layer RA    */

    /* §5.4.6 PHR trigger. */
    uint8_t  phr_pending;
};

void mac_lcp_init(struct mac_lcp_state *s);

/* Register / reconfigure a logical channel. `pbr_bytes_ms` carries the
 * signalled prioritisedBitRate in bytes per millisecond, or
 * MAC_LCP_PBR_INFINITY for the 'infinity' enumerand; 0 is kBps0.
 * `bsd_ms` is bucketSizeDuration, whose TS 38.331 enumeration
 * "{ms5, ms10, ms20, ms50, ms100, ms150, ms300, ms500, ms1000, ...}"
 * has no zero -- 0 here therefore means "not signalled", and
 * mac_lcp_tick leaves the bucket uncapped for it. */
int  mac_lcp_add_lch(struct mac_lcp_state *s, uint8_t lcid, uint8_t prio,
                     uint8_t lcg, uint32_t pbr_bytes_ms, uint32_t bsd_ms);

/* Upper layer: update bytes pending on LCH `lcid`. §5.4.5 regular-BSR
 * trigger fires if data arrives on a higher-priority LCH than any
 * current pending LCH (or the LCH belongs to a new LCG with no data). */
int  mac_lcp_set_pending(struct mac_lcp_state *s, uint8_t lcid,
                         uint32_t pending);

/* Periodic tick: accumulates Bj across all LCHs. */
void mac_lcp_tick(struct mac_lcp_state *s, uint64_t now_ms);

/* §5.4.3 allocation: given a grant of `grant_bytes`, fill `out` (up
 * to `n_out` entries) with (lcid, bytes) pairs in allocation order.
 * Returns the number of entries used via *n_filled. */
struct mac_lcp_alloc {
    uint8_t  lcid;
    uint32_t bytes;
};
int mac_lcp_allocate(struct mac_lcp_state *s, uint32_t grant_bytes,
                     struct mac_lcp_alloc *out, uint32_t cap,
                     uint32_t *n_filled);

/* §5.4.5 — build a BSR MAC CE body for the current state.
 * Short/long BSR selection per spec: long if >1 LCG has data. */
int mac_lcp_build_bsr(const struct mac_lcp_state *s, int truncated,
                      uint8_t *out, uint32_t cap, uint32_t *out_len,
                      uint8_t *lcid_out);

/* BSR buffer-size index mapper (§6.1.3.1 Table 6.1.3.1-1 short BSR
 * index → byte ranges). Returns 0..31. */
uint8_t mac_lcp_bs_index(uint32_t bytes);

/* BSR buffer-size index mapper for Long BSR per-LCG field, 8-bit
 * (§6.1.3.1 Table 6.1.3.1-2). Returns 0..254: in that table index 254
 * is "> 81338368" and index 255 is Reserved, so 255 is never produced.
 * §6.1.3.1: "The values for the 8-bit Buffer Size fields in the Long
 * BSR format, the Long Truncated BSR format, the Extended Long BSR
 * format, and the Extended Long Truncated format are shown in Table
 * 6.1.3.1-2." */
uint8_t mac_lcp_bs_index_long(uint32_t bytes);

/* Inverses — byte upper bound of a reported buffer-size index. The
 * gNB grant allocator sizes UL grants from these. */
uint32_t mac_lcp_bs_bytes(uint8_t index);
uint32_t mac_lcp_bs_bytes_long(uint8_t index);

/* §5.4.5 timer configuration. Call after mac_lcp_init.
 * periodic_ms=0 disables periodicBSR-Timer, retx_ms=0 disables retx. */
void mac_lcp_config_timers(struct mac_lcp_state *s,
                           uint32_t periodic_ms, uint32_t retx_ms);

/* §5.4.5 padding-BSR trigger — the L2 worker calls this when the UL
 * grant has sufficient padding to carry a BSR. Internal flag only. */
void mac_lcp_trigger_padding_bsr(struct mac_lcp_state *s);

/* §5.4.5 BSR accounting — called after a BSR is transmitted (any
 * flavour). Clears regular/periodic/padding flags and (re)starts the
 * retxBSR-Timer. */
void mac_lcp_bsr_transmitted(struct mac_lcp_state *s, uint64_t now_ms);

/* §5.4.4 SR state query + drain. sr_sent bumps counter; if counter
 * reaches sr-TransMax, sets sr_failure=1. */
int  mac_lcp_sr_pending(const struct mac_lcp_state *s);
void mac_lcp_sr_sent   (struct mac_lcp_state *s);
int  mac_lcp_sr_failed (const struct mac_lcp_state *s);
void mac_lcp_config_sr (struct mac_lcp_state *s, uint32_t sr_trans_max);

/* Any BSR (regular, periodic, padding) pending. */
int  mac_lcp_bsr_pending(const struct mac_lcp_state *s);

/* §5.4.6 PHR trigger from upper layer (e.g., pathloss change). */
void mac_lcp_phr_trigger(struct mac_lcp_state *s);
int  mac_lcp_phr_pending(const struct mac_lcp_state *s);
void mac_lcp_phr_sent   (struct mac_lcp_state *s);

#endif /* GNB_MAC_LCP_H */
