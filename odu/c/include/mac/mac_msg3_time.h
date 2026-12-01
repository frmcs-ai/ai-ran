/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_msg3_time.h - when the UE transmits Msg3. TS 38.214 §6.1.2.1:
 * "the 'Time domain resource assignment' field value m for the
 * scheduled PUSCH on the serving cell of the DCI or the PUSCH time
 * resource allocation field value m of the RAR UL grant or of the
 * fallbackRAR UL grant provides a row index m + 1 to a resource
 * allocation table".
 *
 * The RAR's UL grant carries a time-domain resource assignment index.
 * That index selects a row of the PUSCH time-domain allocation list --
 * the one SIB1 broadcasts in pusch-ConfigCommon, NOT the default table,
 * whenever the cell provides its own -- and the row's K2 plus a
 * numerology-specific delta gives the slot:
 *
 *     Msg3 slot = RAR slot + K2 + delta
 *
 * TS 38.214 6.1.2.1.1: "Table 6.1.2.1.1-5 defines the additional
 * subcarrier spacing specific slot delay value for the first
 * transmission of PUSCH scheduled by the RAR [...] the delta value
 * specific to the PUSCH subcarrier spacing is applied IN ADDITION to
 * the K2 value."
 *
 * The scheduler previously armed the Msg3 reception a hardcoded 9 slots
 * after the RAR. That is arithmetically right for this cell -- K2 = 6
 * from the broadcast list plus delta = 3 at mu = 1 -- but nothing tied
 * the constant to either input. Change the broadcast K2, the
 * numerology, or the time-domain index in the grant, and the gNB arms a
 * slot the UE does not transmit in: the Msg3 never arrives, the UE
 * never gets contention resolution, and it runs random access forever
 * with no counter explaining why.
 */
#ifndef GNB_MAC_MSG3_TIME_H
#define GNB_MAC_MSG3_TIME_H

#include <stdint.h>

/* TS 38.214 Table 6.1.2.1.1-5 "Definition of value delta", every row
 * the table has:
 *
 *   mu_PUSCH   delta
 *      0         2
 *      1         3
 *      2         4
 *      3         6
 *      5        24
 *      6        48
 *
 * There is no mu = 4 row. The mu = 6 (960 kHz) row IS in the table and
 * was missing from this switch, so that numerology fell through to 0
 * and mac_msg3_slot_offset armed nothing.
 *
 * Returns 0 for a numerology the table does not define, which callers
 * must treat as a misconfiguration rather than "no delay". */
static inline uint8_t mac_msg3_delta(uint8_t mu_pusch)
{
    switch (mu_pusch) {
    case 0: return 2u;
    case 1: return 3u;
    case 2: return 4u;
    case 3: return 6u;
    case 5: return 24u;
    case 6: return 48u;
    default: return 0u;
    }
}

/* Slots from the RAR to the Msg3 PUSCH: K2 + delta.
 *
 * k2 is the K2 of the row the RAR's time-domain index selects, taken
 * from the SAME list SIB1 broadcast to the UE -- that is the whole
 * point, since the UE computes its transmission slot from the list it
 * was given. */
static inline uint8_t mac_msg3_slot_offset(uint8_t k2, uint8_t mu_pusch)
{
    const uint8_t d = mac_msg3_delta(mu_pusch);
    return d ? (uint8_t)(k2 + d) : 0u;
}

#endif /* GNB_MAC_MSG3_TIME_H */
