/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_harq_cb.c - the Type-1 HARQ-ACK codebook's occasions (gnb_harq_cb.h,
 * TS 38.213 9.1.2.1).
 */
#include "sched/gnb_harq_cb.h"
#include "sched/gnb_slotmap.h"

#include <errno.h>
#include <string.h>

/* The rows of the set R left in downlink slot `slot`: a row is removed
 * when "at least one symbol of the PDSCH time resource derived by row r
 * is configured as UL by tdd-UL-DL-ConfigurationCommon" (TS 38.213
 * 9.1.2.1). Returns a mask of row indexes. */
static uint32_t rows_in_slot(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t slot)
{
    const unsigned ul = gnb_slot_ul_symbols(c, slot);
    uint32_t rows = 0u;
    for (unsigned i = 0; i < r->pdsch_list_count && i < GNB_RADIO_MAX_PDSCH_TDA; i++)
        if ((unsigned)r->pdsch_list_start[i] + r->pdsch_list_length[i] <= 14u - ul) rows |= 1u << i;
    return rows;
}

static uint16_t slot_before(const struct gnb_cell_params *c, uint16_t slot, unsigned k)
{
    const unsigned spf = gnb_cell_slots_per_frame(c);
    return (uint16_t)((slot + spf * (k / spf + 1u) - k) % spf);
}

unsigned gnb_type1_k1_set(const struct gnb_radio_cfg *r, uint8_t out[8])
{
    if (!r) return 0u;
    if (r->dci11_bits == 0u) {
        for (unsigned i = 0; i < 8u; i++) out[i] = (uint8_t)(i + 1u);
        return 8u;
    }
    const unsigned n = r->dl_data_to_ul_ack_count <= 8u ? r->dl_data_to_ul_ack_count : 8u;
    for (unsigned i = 0; i < n; i++) out[i] = r->dl_data_to_ul_ack[i];
    return n;
}

int gnb_type1_occasions(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t ul_slot,
                        uint16_t koffset_slots, struct gnb_type1_cb *out)
{
    uint8_t set[8];
    const unsigned n = gnb_type1_k1_set(r, set);
    if (!c || !out || n == 0u) return -EINVAL;
    memset(out, 0, sizeof(*out));
    uint16_t members = 0u;
    for (unsigned i = 0; i < n; i++) if (set[i] < 16u) members |= (uint16_t)(1u << set[i]);
    for (unsigned k1 = 0; k1 < 16u; k1++) out->occ_of_k1[k1] = -1;
    /* "Set k = 0 - index of slot timing values K1,k, in descending order
     * of the slot timing values, in set K1": the largest K1 is the
     * earliest downlink slot, occasion 0. The UE without a capability for
     * more than one unicast PDSCH per slot: "M_A,c = M_A,c U j; j = j + 1"
     * once R is not empty. */
    for (int k1 = 15; k1 >= 0; k1--)
        if ((members & (1u << k1)) && rows_in_slot(c, r, slot_before(c, ul_slot, (unsigned)k1 + koffset_slots)) != 0u)
            out->occ_of_k1[k1] = (int8_t)out->n_occ++;
    return 0;
}

unsigned gnb_type1_slot_groups(const struct gnb_cell_params *c, const struct gnb_radio_cfg *r, uint16_t dl_slot)
{
    if (!c || !r) return 0u;
    uint32_t rows = rows_in_slot(c, r, dl_slot);
    unsigned groups = 0u;
    /* "Set m to the smallest last OFDM symbol index, as determined by the
     * SLIV, among all rows of R"; the rows starting at or before m make
     * one occasion; repeat on the rest. */
    while (rows) {
        unsigned m = 14u;
        for (unsigned i = 0; i < GNB_RADIO_MAX_PDSCH_TDA; i++)
            if ((rows & (1u << i)) && r->pdsch_list_start[i] + r->pdsch_list_length[i] - 1u < m)
                m = r->pdsch_list_start[i] + r->pdsch_list_length[i] - 1u;
        for (unsigned i = 0; i < GNB_RADIO_MAX_PDSCH_TDA; i++)
            if ((rows & (1u << i)) && r->pdsch_list_start[i] <= m) rows &= ~(1u << i);
        groups++;
    }
    return groups;
}
