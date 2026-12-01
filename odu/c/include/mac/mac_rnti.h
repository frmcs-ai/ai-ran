/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_rnti.h - RNTI allocation, TS 38.321 Table 7.1-1.
 *
 * One allocator for the identifiers that name a UE on the air. A
 * TC-RNTI handed out for a random access attempt and a C-RNTI held by a
 * connected UE come from the SAME space and must not collide: every
 * per-UE table in this stack is keyed by RNTI, so two UEs sharing one
 * share scheduler state, HARQ processes and PUCCH resources with no
 * error anywhere.
 *
 * Promotion is not an operation here. TS 38.321 5.1.5 -- Contention
 * Resolution, not 5.1.4 where the RAR is received -- has the UE "set
 * the C-RNTI to the value of the TEMPORARY_C-RNTI" once contention is
 * resolved: same value,
 * new meaning -- so the allocation simply persists until release.
 */
#ifndef GNB_MAC_RNTI_H
#define GNB_MAC_RNTI_H

#include <stdint.h>

/* TS 38.321 Table 7.1-1 (Rel-19): 0001-FFF2 is the assignable range.
 * FFF3-FFFA are Reserved, then MCCH/PEI/P-RNTI/SI-RNTI. An earlier
 * comment here said FFF0-FFFE were reserved, which is not what the
 * table says -- checked against specs/3gpp/mac, not from memory. */
#define MAC_RNTI_ASSIGNABLE_MAX 0xFFF2u

/* RA-RNTIs are COMPUTED from the occasion, not allocated, and they come
 * out of this same space (TS 38.321 5.1.3):
 *
 *   RA-RNTI = 1 + s_id + 14*t_id + 14*80*f_id + 14*80*8*ul_carrier_id
 *
 * with s_id < 14, t_id < 80, f_id < 8, ul_carrier_id <= 1. The largest
 * value that can produce is
 *
 *   1 + 13 + 14*79 + 14*80*7 + 14*80*8 = 17920 = 0x4600
 *
 * so a UE identifier at or below 0x4600 can collide with a live
 * RA-RNTI, and a UE would then accept a RAR PDCCH as its own. UE
 * identifiers therefore start one past it. The old allocator used
 * 0x4601 as "a conventional gNB base"; it is not conventional, it is
 * the first safe value, and the derivation belongs next to it. */
#define MAC_RNTI_RA_MAX 0x4600u
#define MAC_RNTI_MIN    (MAC_RNTI_RA_MAX + 1u)
#define MAC_RNTI_MAX    MAC_RNTI_ASSIGNABLE_MAX

void mac_rnti_init(void);

/* Next free identifier, or 0 when the space is exhausted. Rotates
 * rather than reusing the lowest free value, so a late transmission
 * from the previous holder is not attributed to the new one. */
uint16_t mac_rnti_alloc(void);

/* Release. Releasing an identifier that was never allocated is a no-op,
 * so a double release cannot free someone else's. */
void mac_rnti_release(uint16_t rnti);

int      mac_rnti_in_use(uint16_t rnti);
unsigned mac_rnti_used(void);

#endif /* GNB_MAC_RNTI_H */
