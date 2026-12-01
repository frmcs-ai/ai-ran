/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_rbg.h - resource block groups of resource allocation type 0 (TS
 * 38.214 5.1.2.2.1 downlink, 6.1.2.2.1 uplink): the nominal size P of
 * Table 5.1.2.2.1-1 (generated, gnb_rbg.gen.h), the groups of a
 * bandwidth part, and the DCI frequency domain resource assignment field
 * (TS 38.212 7.3.1.2.2 / 7.3.1.1.2).
 *
 * SPEC[TS 38.214 5.1.2.2.1]: "the resource block assignment information includes a bitmap indicating the"
 * SPEC[TS 38.214 5.1.2.2.1]: "The RBGs shall be indexed in the order of increasing frequency and starting at the lowest frequency of the bandwidth part. The order of"
 * SPEC[TS 38.214 5.1.2.2.1]: "RBG bitmap is such that RBG 0 to RBG N RBG − 1 are mapped from MSB to LSB. The RBG is allocated to the UE if"
 */
#ifndef GNB_RBG_H
#define GNB_RBG_H

#include <stdint.h>

#include "sched/gnb_rbg.gen.h"

/* The most groups a bandwidth part has: the table's largest part at the
 * smallest P of its row, counting the group a part's start adds. */
#define GNB_RBG_MAX 32u

/* resourceAllocation of PDSCH-Config / PUSCH-Config (TS 38.331). */
enum gnb_ra { GNB_RA_TYPE0 = 0, GNB_RA_TYPE1 = 1, GNB_RA_DYNAMIC = 2 };

/* The nominal RBG size P of a bandwidth part of `bwp_size` PRBs under
 * rbg-Size `rbg_config` (0 config1, 1 config2); 0 outside the table. */
uint8_t gnb_rbg_size(uint16_t bwp_size, uint8_t rbg_config);
/* N_RBG = ceil((N_BWP + (N_BWP_start mod P)) / P). */
uint16_t gnb_rbg_count(uint16_t bwp_size, uint16_t bwp_start, uint8_t p);
/* Group k's first PRB within the part and its size: the first group P -
 * (start mod P), the last (start + size) mod P when that is not 0, the
 * others P. */
uint16_t gnb_rbg_bounds(uint16_t bwp_size, uint16_t bwp_start, uint8_t p, uint16_t k, uint16_t *n);
/* ceil(log2(N(N+1)/2)): the resource indication value's width. */
uint8_t gnb_dci_riv_bits(uint16_t n);
/* The frequency domain resource assignment field's width for the
 * configured resourceAllocation (enum gnb_ra): N_RBG bits for type 0,
 * the RIV's for type 1, the larger plus one for dynamicSwitch. */
uint8_t gnb_dci_fdra_bits(uint16_t bwp_size, uint16_t bwp_start, uint8_t ra, uint8_t rbg_config);
/* The field's value: a type-0 bitmap (bit k of `rbgs` = group k) with
 * group 0 at the most significant of the N_RBG bits, or the RIV; under
 * dynamicSwitch the most significant bit says which (0 type 0, 1 type
 * 1) and the value sits in the low bits. -1 for a form the
 * configuration does not allow. */
int64_t gnb_dci_fdra_value(uint16_t bwp_size, uint16_t bwp_start, uint8_t ra, uint8_t rbg_config,
                           int type0, uint32_t rbgs, uint16_t rb_start, uint16_t rb_size);
/* The groups' PRBs into the SCF rbBitmap (bit i = VRB i of the part: byte
 * i / 8, bit 7 - i mod 8, SCF 222 3.1.6.1) and their count. */
uint16_t gnb_rbg_prb_bitmap(uint16_t bwp_size, uint16_t bwp_start, uint8_t p, uint32_t rbgs, uint8_t out[36]);

#endif /* GNB_RBG_H */
