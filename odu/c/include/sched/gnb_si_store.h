/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_si.h — BCCH Other-SI store and window scheduler.
 *
 * Local TS 38.331 v19.3.0 §5.2.2.3.2 derives each SI-window
 * start from its SIB1 periodicity, window position, window length and
 * the cell's slots per frame. Local TS 38.473 v19.3.0 §8.6.1 requires
 * the gNB-DU to broadcast Other SI requested by the gNB-CU. Therefore
 * an Other-SI type is never enabled until its exact SIB1 schedule has
 * been installed; no type-based cadence or slot fallback is used.
 *
 * Threading: enqueue/set/enable are called from the CP-IPC worker,
 * serve from the L2 worker slot loop; state is guarded by a mutex.
 */
#ifndef GNB_SI_STORE_H
#define GNB_SI_STORE_H

#include <stdint.h>
#include "common/gnb_capacity.h"
#include "gnb_si.h"          /* struct gnb_si_schedule */

#ifdef __cplusplus
extern "C" {
#endif

/* SItype 1..32. TS 38.473 §9.4.7 Constant Definitions bounds the list:
 *   maxnoofSITypes INTEGER ::= 32
 *   maxnoofPagingCells INTEGER ::= 512
 *   maxnoofTNLAssociations INTEGER ::= 32
 * and the §9.4.5 ASN.1 declares SItype ::= INTEGER (1..32, ...).
 * (Not §9.3.1.71, which is RRC Delivery Status.) */
#define GNB_MAC_SI_TYPE_CODEPOINTS 32u

void gnb_si_init(void);

/* Store an SI payload for one SItype (1..32). Replaces any previous
 * payload; does not enable broadcast by itself. */
int  gnb_si_set(uint8_t si_type, const void *payload, uint32_t len);

/* Install the exact SIB1 schedule for Other SI type 2..32. Invalid
 * replacement clears the type's schedule and disables it. */
int  gnb_si_schedule_set(uint8_t si_type,
                         const struct gnb_si_schedule *schedule);

/* Enable / disable periodic broadcast of a stored SItype. Enabling an
 * Other-SI type without a valid installed schedule fails closed. An
 * enabled type with no stored payload is remembered but not served
 * (counted via gnb_si_pending_no_payload). */
int  gnb_si_enable(uint8_t si_type, int enable);

/* Which transmitted SS/PBCH block (0-based) the slot serves as an other-SI
 * PDCCH monitoring occasion of the SI-window that starts at slot
 * `window_start` of the SFN cycle, or -1 when it is not an occasion.
 * Called with the store locked: it must not call the store. */
typedef int (*gnb_si_occasion_fn)(void *arg, uint64_t window_start, uint32_t sfn, uint32_t slot);

/* Serve one slot: when (sfn, slot) lies in an enabled SItype's SI
 * window (TS 38.331 5.2.2.3.2) and is an occasion of a block the window
 * has not been served on yet, copy its payload into out (cap bytes),
 * set *out_k to the block and return the payload length; else 0. occ
 * NULL: every slot offered is an occasion of the one block. Offer
 * downlink slots only. Call once per (sfn, slot) until 0. */
uint32_t gnb_si_serve(uint32_t sfn, uint32_t slot, gnb_si_occasion_fn occ, void *occ_arg, int *out_k,
                      uint8_t *out_type, uint8_t *out, uint32_t cap);

/* Read a stored SItype's payload (enabled or not) into out; returns the
 * copied length, 0 when nothing is stored. Lets the broadcaster use an
 * OAM-generated SIB1 in place of the compiled-in default. */
uint32_t gnb_si_get(uint8_t si_type, uint8_t *out, uint32_t cap);

/* Give a served window back: the caller could not build the transport
 * block in that slot, so the message has not gone out and the window is
 * not spent. The UE monitors the whole window (TS 38.331 5.2.2.3.2), so
 * a later slot of it carries the message. */
void gnb_si_release(uint8_t si_type, int k);

/* Counter (monotonic; BCCH emission is counted by the caller). */
uint64_t gnb_si_pending_no_payload(void);  /* enabled type, no payload */

#ifdef __cplusplus
}
#endif

#endif /* GNB_SI_STORE_H */
