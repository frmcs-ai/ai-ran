/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_cell.h — active-cell radio parameters (the DU's cell config).
 *
 * Single source of truth for the cell's PHY layout, replacing the
 * hardcoded L2_DL_N_PRB / mu=1 / phy_cell_id=1 literals scattered
 * through the data path. Populated from the DU's configuration
 * (ultimately F1 Setup / OAM), and used to (a) build the SCF
 * CONFIG.request sent to the PHY and (b) drive the scheduler + PDU
 * encoders. Field names/units follow local SCF 222.10.00 §3.3.2.4 CONFIG TLVs.
 */
#ifndef GNB_CELL_H
#define GNB_CELL_H

#include <stdint.h>

/* Local TS 38.211 v19.4.0 clause 4.3.2, Table 4.3.2-1: mu=3 has
 * 80 slots per 10-ms frame. This implementation rejects mu > 3. */
#define GNB_MAX_SLOTS_PER_FRAME 80u
#define GNB_SSB_INDEX_INVALID   0xffu

/* Per-slot TDD direction (SCF SLOT_CONFIG). */
enum gnb_slot_dir { GNB_SLOT_DL = 0, GNB_SLOT_UL = 1, GNB_SLOT_FLEXIBLE = 2 };

struct gnb_cell_params {
    /* Identity + numerology */
    uint16_t phys_cell_id;
    uint8_t  scs_common;          /* mu: 0=15,1=30,2=60,3=120 kHz */
    uint8_t  frame_duplex_type;   /* 0 = FDD, 1 = TDD */

    /* Carrier grid (SCF carrier_config) */
    uint16_t dl_bandwidth_mhz, ul_bandwidth_mhz;
    /* The carrier is in FR2 (a band of TS 38.101-2 Table 5.2-1): the
     * grid is TS 38.101-2 Table 5.3.2-1's, CORESET#0 comes from TS 38.213
     * Tables 13-7..13-10, the PRACH configuration from TS 38.211 Table
     * 6.3.3.2-4 (60 kHz slot numbering), and the SS/PBCH block is type B
     * - offsetToPointA in 60 kHz resource blocks, k_SSB in the common
     * subcarrier spacing (TS 38.211 7.4.3.1). 0: FR1. */
    uint8_t  fr2;
    uint32_t dl_frequency_khz, ul_frequency_khz;
    uint16_t dl_grid_size;        /* N_RB_DL */
    uint16_t ul_grid_size;        /* N_RB_UL */
    uint8_t  num_tx_ant, num_rx_ant;

    /* SSB (SCF ssb_config + ssb_table) */
    uint16_t ssb_offset_point_a;  /* offsetToPointA, in RBs */
    uint8_t  ssb_subcarrier_offset;
    uint8_t  ssb_period;          /* SCF enum: 2 = 20 ms */
    uint8_t  beta_pss;
    int32_t  ss_pbch_power;       /* dBm */
    /* n-TimingAdvanceOffset (TS 38.331 ServingCellConfigCommon(SIB)):
     * N_TA,offset in Tc, one of 0, 25600, 39936 (TS 38.211 4.3.1). */
    uint32_t n_ta_offset;
    /* A non-terrestrial cell (TS 38.331 SIB19 NTN-Config): cellSpecificKoffset,
     * K_offset,cell, and kmac, both in slots of 15 kHz - one millisecond each,
     * 2^mu of this cell's slots per unit (TS 38.213 4.2). Every uplink
     * timeline the scheduler drives is K_offset later (Msg3, PUSCH, HARQ-ACK,
     * SRS; TS 38.213 8.3 / 9, TS 38.214 6.1.2.1) and the RAR window opens
     * k_mac after the PRACH occasion (TS 38.213 8.2). 0: a terrestrial cell. */
    uint16_t ntn_koffset_cell, ntn_kmac;
    /* The cell is part of a non-terrestrial network (it broadcasts SIB19):
     * a UE's Active Time after a Scheduling Request starts a UE-gNB RTT
     * later (TS 38.321 5.7). */
    uint8_t  ntn;
    /* SCF ssb-Mask: MSB->LSB of word 0 maps SSB 0..31 and word 1 maps
     * SSB 32..63. */
    uint32_t ssb_mask[2];

    /* PRACH (SCF prach_config) */
    uint8_t  prach_sequence_length;   /* 0=long(839), 1=short(139) */
    uint8_t  prach_sub_c_spacing;
    uint8_t  restricted_set_config;
    uint8_t  num_prach_fd_occasions;
    uint8_t  prach_config_index;
    uint16_t prach_root_sequence_index;
    uint8_t  num_root_sequences;
    uint8_t  prach_zero_corr_conf;
    uint8_t  ssb_per_rach;            /* SCF enum */
    uint16_t prach_k1;                /* msg1-FrequencyStart, 0..274 */

    /* TDD pattern (SCF tdd_table). tdd_period is the SCF enum; the
     * decoded number of slots per period + per-slot directions are
     * derived at config time. */
    uint8_t  tdd_period;
    uint8_t  slots_per_period;
    uint8_t  slot_dir[GNB_MAX_SLOTS_PER_FRAME]; /* enum gnb_slot_dir */
    /* Leading downlink symbols of each slot (TS 38.331
     * TDD-UL-DL-Pattern nrofDownlinkSymbols in the slot after the full
     * downlink slots, TS 38.213 11.1): 14 in a downlink slot, 0 in an
     * uplink slot, what the pattern gives in the special slot. Derived
     * for DL/UL slots at validation. */
    uint8_t  slot_dl_symbols[GNB_MAX_SLOTS_PER_FRAME];
    /* Trailing uplink symbols of each slot (TDD-UL-DL-Pattern
     * nrofUplinkSymbols in the slot before the full uplink slots, TS
     * 38.213 11.1): 0 in a downlink slot, 14 in an uplink slot, what the
     * pattern gives in the special slot; its other symbols are flexible.
     * Derived for DL/UL slots at validation. */
    uint8_t  slot_ul_symbols[GNB_MAX_SLOTS_PER_FRAME];

    /* Initial DL BWP / CORESET#0 (Type0-PDCCH), where SIB1 + Msg2/4
     * are scheduled. Derived from the MIB pdcch-ConfigSIB1 + SCS. */
    uint16_t pucch_hopping_id;    /* pucch-ConfigCommon.hoppingId (else PCI) */
    uint16_t coreset0_bwp_start;  /* RB offset of CORESET#0 in the carrier */
    uint16_t coreset0_bwp_size;   /* CORESET#0 bandwidth in RBs */
    /* The dedicated bandwidth parts (BWP-Downlink / BWP-Uplink of the
     * ServingCellConfig, TS 38.331): where a UE holding its dedicated
     * configuration is scheduled - the DCI formats 1_1 and 0_1 carry a
     * frequency assignment over these, not over the carrier. A size of 0
     * is the bandwidth part equal to the carrier, which is what a cell
     * without a dedicated one has; the common channels (SS/PBCH block,
     * CORESET#0, SIB1, RAR, Msg3, Msg4) stay on the initial bandwidth
     * part whatever these say. */
    uint16_t dl_bwp_start, dl_bwp_size;
    uint16_t ul_bwp_start, ul_bwp_size;
    /* A second uplink bandwidth part the scheduler can move a UE to
     * (TS 38.213 12: a DCI's bandwidth part indicator names it). It holds
     * as many resource blocks as the first - the DCI's size is the ACTIVE
     * part's, and a part of another width would need the truncation of
     * clause 12 to read the assignment. 0: the cell has one part. */
    uint16_t ul_bwp2_start, ul_bwp2_size;
    /* BWP-Id of each (TS 38.331): what a DCI's bandwidth part indicator
     * carries, "the ascending order of the higher layer parameter
     * BWP-Id" (TS 38.212 7.3.1.1.2). */
    uint8_t  ul_bwp_id, ul_bwp2_id;
    /* controlResourceSetZero as broadcast in the MIB. The bandwidth
     * above and the symbol count both follow from it -- TS 38.213 13:
     * "the UE determines a number of consecutive resource blocks and a
     * number of consecutive symbols for the CORESET of the Type0-PDCCH
     * CSS set from controlResourceSetZero in pdcch-ConfigSIB1" --
     * so carrying the index is what lets the two be checked against
     * what the UE was told rather than assumed. */
    /* TS 38.213 clause 13 begins, "If during cell search a UE determines
     * from MIB that a CORESET for Type0-PDCCH CSS set is present". */
    uint8_t  coreset0_index;
    /* The band's table set: 1 for TS 38.213 Tables 13-5 / 13-6, "for
     * frequency bands with minimum channel bandwidth 40MHz or for the
     * frequency bands defined by note 17 of Table 5.2-1 in [8-1, TS
     * 38.101-1]"; 0 for Tables 13-1..13-4 (minimum channel bandwidth 5 MHz
     * or 10 MHz). The O-DU derives it from the band (TS 38.101-1). */
    uint8_t  coreset0_tables_40mhz;
    uint16_t ssb_scs_khz;         /* SS/PBCH block SCS, for the lookup */

    uint8_t  valid;               /* set only after validation succeeds */
};

/* The dedicated bandwidth part a UE with its own configuration is
 * scheduled in (TS 38.331 BWP-Downlink / BWP-Uplink): the configured one,
 * or the carrier when none is configured. The common channels keep the
 * initial bandwidth part. */
static inline uint16_t gnb_cell_dl_bwp_size(const struct gnb_cell_params *c) {
    return c->dl_bwp_size ? c->dl_bwp_size : c->dl_grid_size;
}
static inline uint16_t gnb_cell_dl_bwp_start(const struct gnb_cell_params *c) {
    return c->dl_bwp_size ? c->dl_bwp_start : 0u;
}
static inline uint16_t gnb_cell_ul_bwp_size(const struct gnb_cell_params *c) {
    return c->ul_bwp_size ? c->ul_bwp_size : c->ul_grid_size;
}
static inline uint16_t gnb_cell_ul_bwp_start(const struct gnb_cell_params *c) {
    return c->ul_bwp_size ? c->ul_bwp_start : 0u;
}
/* The uplink part a UE is in: part 0 is the configured one, part 1 the
 * second (TS 38.213 12). Both hold the same resource blocks, so only the
 * first block differs. */
static inline uint16_t gnb_cell_ul_bwp_start_of(const struct gnb_cell_params *c, uint8_t idx) {
    return idx && c->ul_bwp2_size ? c->ul_bwp2_start : gnb_cell_ul_bwp_start(c);
}
static inline uint16_t gnb_cell_ul_bwp_size_of(const struct gnb_cell_params *c, uint8_t idx) {
    return idx && c->ul_bwp2_size ? c->ul_bwp2_size : gnb_cell_ul_bwp_size(c);
}
static inline uint8_t gnb_cell_ul_bwp_id_of(const struct gnb_cell_params *c, uint8_t idx) {
    return idx && c->ul_bwp2_size ? c->ul_bwp2_id : c->ul_bwp_id;
}
/* Slots per frame for the cell's numerology. */
static inline uint16_t gnb_cell_slots_per_frame(const struct gnb_cell_params *c) {
    return (uint16_t)(10u << c->scs_common);
}

/* Reset storage to the unconfigured state. No operational radio value is
 * supplied by C: every active-cell input must arrive from the resolved
 * SMO/local configuration. */
void gnb_cell_params_reset(struct gnb_cell_params *c);

/* Validate a complete resolved cell at the C trust boundary and derive
 * fields fixed by the configured inputs. In particular, CORESET#0 width is
 * looked up from TS 38.213 rather than trusted from configuration. `valid`
 * is cleared before checking and is set only after every check succeeds.
 * Returns 0 on success or a negative errno value. */
int gnb_cell_params_validate_and_derive(struct gnb_cell_params *c);

/* What an SS/PBCH block takes of the carrier at the common SCS: the
 * common RBs whose subcarriers overlap its 240 (*crb_lo, *crb_n) and the
 * symbols overlapping its 4 (*n_sym, from the candidate's first symbol).
 * TS 38.211 7.4.3.1: k_SSB and N_CRB^SSB (offsetToPointA) are in 15 kHz
 * units for type A blocks; 4.4.4.3: subcarrier 0 of common RB 0 is
 * centred on point A at every SCS. 0, or -EINVAL on a SCS it cannot map. */
int gnb_cell_ssb_span(const struct gnb_cell_params *c, uint16_t *crb_lo, uint16_t *crb_n, uint8_t *n_sym);

/* First transmitted SSB in SCF bitmap order, or GNB_SSB_INDEX_INVALID when
 * the bitmap is empty (or c is NULL). */
uint8_t gnb_cell_first_ssb_index(const struct gnb_cell_params *c);

/* N_CS for the cell PRACH config (TS 38.211 Tables 6.3.3.1-5/6/7): the
 * cyclic-shift size the PHY needs in the PRACH PDU, derived from
 * zeroCorrelationZoneConfig, the preamble sequence length (0 = long 839,
 * 1 = short 139) and restrictedSetConfig. */
uint16_t gnb_cell_prach_num_cs(const struct gnb_cell_params *c);

#endif /* GNB_CELL_H */
