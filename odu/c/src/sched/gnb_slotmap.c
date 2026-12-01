/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_slotmap.c - see gnb_slotmap.h.
 */
#include "sched/gnb_prbgrid.h"
/* TS 38.213 Table 11.1.1-1, generated: the slot formats. */
#include "sched/gnb_slot_format.gen.h"
#include "sched/gnb_cell_store.h"
#include "sched/gnb_slotmap.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

/* The one fold. TS 38.211 Table 4.3.2-1, "Number of OFDM symbols per
 * slot, slots per frame, and slots per subframe for normal cyclic
 * prefix", fixes slots-per-frame at 10, 20, 40, 80 for mu = 0..3, i.e.
 * 10 << mu, which gnb_cell_slots_per_frame() is the definition of. */
uint16_t gnb_slots_per_frame_active(void)
{
    const struct gnb_cell_params *c = gnb_cell_store_get();
    /* No operational numerology exists until a validated cell is active. */
    return c ? gnb_cell_slots_per_frame(c) : 0u;
}

uint32_t gnb_abs_slot(uint16_t sfn, uint8_t slot)
{
    const uint32_t spf = gnb_slots_per_frame_active();
    return spf ? (uint32_t)sfn * spf + slot : 0u;
}

/* The inverse. The system frame number is ten bits wide, so it wraps at
 * 1024 and not at the width of the variable holding it; every
 * (sfn, slot) pair this stack passes around is already reduced that
 * way. */
void gnb_abs_slot_split(uint32_t abs, uint16_t *sfn, uint8_t *slot)
{
    const uint32_t spf = gnb_slots_per_frame_active();
    if (spf == 0u) {
        if (sfn)  *sfn = 0u;
        if (slot) *slot = 0u;
        return;
    }
    if (sfn)  *sfn  = (uint16_t)((abs / spf) % 1024u);
    if (slot) *slot = (uint8_t)(abs % spf);
}

/* SPEC[TS 38.211 4.3.2]: "Number of OFDM symbols per slot, slots per frame, and slots per subframe for normal"
 * On paired spectrum every symbol of every slot belongs to its own
 * carrier's direction; under TDD the pattern says how many of each. */
uint8_t gnb_slot_dl_symbols(const struct gnb_cell_params *c, uint16_t slot)
{
    if (!c || c->slots_per_period == 0u) return 0u;
    if (c->frame_duplex_type == 0u) return GNB_PRB_GRID_SYMBOLS;
    return c->slot_dl_symbols[slot % c->slots_per_period];
}

int64_t gnb_sym_start_tc(uint64_t abs, unsigned l, unsigned mu)
{
    const int64_t kappa = 64, sym = (2048 + 144) * kappa / (1 << mu), per_sf = 14u << mu;
    const int64_t sf = (int64_t)(abs >> mu), j = (int64_t)(abs & ((1u << mu) - 1u)) * 14 + (int64_t)l;
    const int64_t sf_tc = per_sf * sym + 2 * 16 * kappa;   /* one subframe: 1 ms */
    return sf * sf_tc + j * sym + 16 * kappa * ((j > 0) + (j > per_sf / 2));
}

uint8_t gnb_slot_ul_symbols(const struct gnb_cell_params *c, uint16_t slot)
{
    if (!c || c->slots_per_period == 0u) return 0u;
    if (c->frame_duplex_type == 0u) return GNB_PRB_GRID_SYMBOLS;
    return c->slot_ul_symbols[slot % c->slots_per_period];
}

int gnb_slot_format_of(const struct gnb_cell_params *c, uint16_t slot)
{
    if (!c) return -1;
    const unsigned dl = gnb_slot_dl_symbols(c, slot), ul = gnb_slot_ul_symbols(c, slot);
    if (dl + ul > GNB_PRB_GRID_SYMBOLS) return -1;
    /* The leading symbols are downlink and the trailing ones uplink
     * (TS 38.213 11.1: a slot's downlink part, its guard period and its
     * uplink part in that order). */
    const uint16_t dl_mask = (uint16_t)((1u << dl) - 1u);
    const uint16_t ul_mask = (uint16_t)(ul ? (((1u << ul) - 1u) << (GNB_PRB_GRID_SYMBOLS - ul)) : 0u);
    for (unsigned i = 0; i < sizeof(gnb_slot_formats) / sizeof(gnb_slot_formats[0]); i++)
        if (gnb_slot_formats[i].dl == dl_mask && gnb_slot_formats[i].ul == ul_mask) return (int)i;
    return -1;
}

enum gnb_slot_dir gnb_slot_direction(const struct gnb_cell_params *c, uint16_t slot)
{
    if (!c) return GNB_SLOT_FLEXIBLE;
    /* Paired spectrum has no pattern: every slot carries the downlink,
     * and the uplink on its own carrier (gnb_slot_is_ul). */
    if (c->frame_duplex_type == 0u) return GNB_SLOT_DL;
    uint16_t per = c->slots_per_period;
    if (per == 0 || per > GNB_MAX_SLOTS_PER_FRAME)
        return GNB_SLOT_FLEXIBLE;
    return (enum gnb_slot_dir)c->slot_dir[slot % per];
}

/* FDD gives every slot both directions. Under TDD a slot counts for a
 * direction only if the pattern assigns it there: a FLEXIBLE (special)
 * slot is deliberately neither, because it carries a DL portion, a
 * guard period and a short UL portion, and a full-slot PDSCH or PUSCH
 * fits in none of them. Treating it as usable in both directions was
 * the first bug these tests caught. */
int gnb_slot_is_dl(const struct gnb_cell_params *c, uint16_t slot)
{
    if (!c) return 0;
    if (c->frame_duplex_type == 0) return 1;
    return gnb_slot_direction(c, slot) == GNB_SLOT_DL;
}

int gnb_slot_is_ul(const struct gnb_cell_params *c, uint16_t slot)
{
    if (!c) return 0;
    if (c->frame_duplex_type == 0) return 1;
    return gnb_slot_direction(c, slot) == GNB_SLOT_UL;
}

int gnb_slot_ul_opportunity(const struct gnb_cell_params *c,
                            uint16_t dci_slot, uint16_t k2)
{
    if (!c || k2 == 0) return -1;
    uint16_t spf = gnb_cell_slots_per_frame(c);
    if (spf == 0) return -1;
    if (!gnb_slot_is_dl(c, dci_slot)) return -1;   /* no PDCCH here */
    uint16_t pusch = (uint16_t)((dci_slot + k2) % spf);
    if (!gnb_slot_is_ul(c, pusch)) return -1;
    return (int)pusch;
}

uint64_t gnb_slot_next_ul_dci_target(const struct gnb_cell_params *c,
                                     uint64_t first_abs,
                                     uint64_t last_abs,
                                     uint8_t k2)
{
    if (!c || first_abs > last_abs) return UINT64_MAX;
    const uint16_t spf = gnb_cell_slots_per_frame(c);
    if (spf == 0u) return UINT64_MAX;

    for (uint64_t abs = first_abs;; abs++) {
        const uint16_t slot = (uint16_t)(abs % spf);
        if (gnb_slot_ul_opportunity(c, slot, k2) >= 0) return abs;
        if (abs == last_abs) break;
    }
    return UINT64_MAX;
}
/* The converse of gnb_slot_pick_k1: whether an uplink slot can be the
 * HARQ-ACK slot of some downlink slot of the pattern -- a downlink slot
 * k1 earlier for some k1 the DCI 1_0 set {1..8} (TS 38.213 9.2.3,
 * mu <= 3) allows at or above the UE's processing floor, and one
 * gnb_slot_pick_k1 would not refuse (avoid_slot). The uplink map holds
 * the dedicated PUCCH PRB in exactly these slots. */
int gnb_slot_carries_harq_ack(const struct gnb_cell_params *c, uint16_t ul_slot,
                              uint8_t min_k1, uint16_t avoid_slot)
{
    if (!c) return 0;
    const uint16_t spf = gnb_cell_slots_per_frame(c);
    if (spf == 0 || ul_slot >= spf) return 0;
    if (!gnb_slot_is_ul(c, ul_slot) || ul_slot == avoid_slot) return 0;
    if (min_k1 < 1u) min_k1 = 1u;
    for (uint8_t k1 = min_k1; k1 <= 8u; k1++) {
        const uint16_t d = (uint16_t)((ul_slot + spf - (k1 % spf)) % spf);
        if (gnb_slot_is_dl(c, d)) return 1;
    }
    return 0;
}

int gnb_slot_pick_k1(const struct gnb_cell_params *c, uint16_t pdsch_slot,
                     uint8_t min_k1, uint16_t avoid_slot)


{
    if (!c) return -1;
    uint16_t spf = gnb_cell_slots_per_frame(c);
    if (spf == 0) return -1;
    if (min_k1 < 1u) min_k1 = 1u;
    /* TS 38.213 9.2.3: "For DCI format 1_0, the PDSCH-to-HARQ_feedback
     * timing indicator field values map to {1, 2, 3, 4, 5, 6, 7, 8} for
     * SCS configuration of PUCCH transmission" mu <= 3, "to {7, 8, 12,
     * 16, 20, 24, 28, 32} for" mu = 5 "and to {13, 16, 24, 32, 40, 48,
     * 56, 64} for" mu = 6. Every cell this scheduler serves is FR1, so
     * mu <= 3 and the search bound is 8; an FR2-2 numerology would need
     * the other two rows here and in PUCCH_DCI10_K1_BASE. Start at the
     * UE's processing time, not at 1. */
    for (uint8_t k1 = min_k1; k1 <= 8u; k1++) {
        uint16_t fb = (uint16_t)((pdsch_slot + k1) % spf);
        if (!gnb_slot_is_ul(c, fb)) continue;
        if (fb == avoid_slot) continue;   /* would multiplex with CSI */
        return (int)k1;
    }
    return -1;
}

uint16_t gnb_slot_ul_opportunities_per_frame(const struct gnb_cell_params *c,
                                             uint8_t k2)
{
    if (!c) return 0;
    uint16_t spf = gnb_cell_slots_per_frame(c), n = 0;
    for (uint16_t s = 0; s < spf; s++)
        if (gnb_slot_ul_opportunity(c, s, k2) >= 0) n++;
    return n;
}

int gnb_slot_pick_pusch_row(const struct gnb_cell_params *c,
                            const uint8_t *k2s, uint8_t n,
                            uint16_t dci_slot, uint16_t extra,
                            uint8_t *row, uint8_t *k2)
{
    if (!c || !k2s) return -1;
    for (uint8_t r = 0; r < n; r++) {
        if (k2s[r] == 0u) continue;
        const int pusch = gnb_slot_ul_opportunity(c, dci_slot, (uint16_t)(k2s[r] + extra));
        if (pusch < 0) continue;
        if (row) *row = r;
        if (k2) *k2 = k2s[r];
        return pusch;
    }
    return -1;
}
