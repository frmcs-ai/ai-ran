/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_slotmap.h - resource map DERIVED from the cell's TDD pattern.
 *
 * Everything here answers "what can this slot carry?" from the decoded
 * TDD-UL-DL-ConfigCommon the cell already broadcasts (gnb_cell_params
 * slot_dir[] / slots_per_period), instead of from constants chosen to
 * match one deployment. A constant that happens to agree with the
 * broadcast pattern is still a hardcoded allocation: it silently
 * becomes wrong the moment the pattern, the numerology or the TDRA row
 * changes, and nothing fails loudly when it does.
 */
#ifndef GNB_SLOTMAP_H
#define GNB_SLOTMAP_H

#include <stdint.h>
#include "gnb_cell.h"

/* Slots per frame for the RUNNING cell, and the (SFN, slot) <-> absolute
 * slot index fold built on it.
 *
 * SPEC-FIXED by the numerology. TS 38.211 Table 4.3.2-1, "Number of OFDM
 * symbols per slot, slots per frame, and slots per subframe for normal
 * cyclic prefix", gives mu = 0,1,2,3 -> 10, 20, 40, 80 slots per frame,
 * which is exactly what gnb_cell_slots_per_frame() computes as
 * 10 << scs_common. That accessor is the single definition; these
 * wrappers exist so no caller has to reach for the cell to use it, and
 * so the fold itself is written once.
 *
 * Sites in this directory used to fold the index by hand as
 * `sfn * 20u + slot`. 20 is right only at mu = 1: at mu = 0 or mu = 2
 * every one of them mislabels the slot, silently, and they fail
 * together -- the HARQ-ACK is armed in the wrong slot and the SRS and
 * CSI-RS occasions land in the wrong one. gnb_pucch.c, gnb_srs_csi.c and
 * gnb_ue_sched.c fold and unfold entirely within one function, so they
 * now use these and are correct at any mu.
 *
 * DRX timer arming and querying use this same fold, so a numerology
 * change cannot place the two ends on different absolute-slot scales.
 *
 * If no validated cell is active, this returns 0. There is no operational
 * numerology to guess; callers must fail closed until configuration has
 * crossed the C validation boundary. */
uint16_t gnb_slots_per_frame_active(void);
uint32_t gnb_abs_slot(uint16_t sfn, uint8_t slot);
void     gnb_abs_slot_split(uint32_t abs, uint16_t *sfn, uint8_t *slot);

/* Direction of `slot` within the frame. TS 38.213 11.1: "A slot format
 * includes downlink symbols, uplink symbols, and flexible symbols", and
 * "If a UE is provided tdd-UL-DL-ConfigurationCommon, the UE sets the
 * slot format per slot over a number of slots as indicated by
 * tdd-UL-DL-ConfigurationCommon". Slots beyond
 * the configured pattern repeat it, which is what the pattern means. */
enum gnb_slot_dir gnb_slot_direction(const struct gnb_cell_params *c, uint16_t slot);
/* The slot format of TS 38.213 Table 11.1.1-1 (generated) whose symbols
 * are the slot's: downlink where the pattern gives downlink symbols,
 * uplink where it gives uplink ones, flexible in between. -1 when the
 * table has no such row. */
int gnb_slot_format_of(const struct gnb_cell_params *c, uint16_t slot);

/* Leading downlink symbols of `slot` (TS 38.213 11.1): 14, 0, or the
 * special slot's nrofDownlinkSymbols. */
uint8_t gnb_slot_dl_symbols(const struct gnb_cell_params *c, uint16_t slot);
/* The start of OFDM symbol l (0..14; 14 is the next slot's start) of
 * absolute slot abs at numerology mu, in Tc from the start of slot 0 (TS
 * 38.211 5.3.1): each symbol (2048 + 144) kappa 2^-mu, the first of each
 * half subframe 16 kappa longer; kappa 64. */
int64_t gnb_sym_start_tc(uint64_t abs, unsigned l, unsigned mu);
/* Trailing uplink symbols of `slot` (TS 38.213 11.1). */
uint8_t gnb_slot_ul_symbols(const struct gnb_cell_params *c, uint16_t slot);

int gnb_slot_is_dl(const struct gnb_cell_params *c, uint16_t slot);
int gnb_slot_is_ul(const struct gnb_cell_params *c, uint16_t slot);

/* UL grant opportunity test. A DL slot can carry a DCI 0_0 whose PUSCH
 * lands k2 slots later; the opportunity exists only if that slot is UL.
 * Returns the PUSCH slot within the frame, or -1 if `dci_slot` cannot
 * host a grant. Deriving this yields every opportunity the pattern
 * offers rather than a fixed pair, which is what sets the cell's grant
 * ceiling. TS 38.214 6.1.2.1: the "PUSCH time resource allocation
 * field value m of the RAR UL grant or of the fallbackRAR UL grant
 * provides a row index m + 1 to a resource allocation table", and k2
 * comes from that row. */
int gnb_slot_ul_opportunity(const struct gnb_cell_params *c,
                            uint16_t dci_slot, uint16_t k2);

/* Find the first absolute DL slot in [first_abs, last_abs] that can carry
 * DCI 0_0 for a PUSCH k2 slots later under the configured duplex pattern.
 * Returns UINT64_MAX if the window contains no such slot. This is a
 * derived search, not a deployment-specific slot list. */
uint64_t gnb_slot_next_ul_dci_target(const struct gnb_cell_params *c,
                                     uint64_t first_abs,
                                     uint64_t last_abs,
                                     uint8_t k2);

/* HARQ-ACK timing for a PDSCH in `pdsch_slot`: the smallest k1 of the
 * DCI 1_0 set {1..8} that lands on an UL slot AND is
 * at least `min_k1` slots away -- TS 38.213 9.2.3 covers both choices
 * at once, being written "for the purpose of determining a PUCCH
 * resource for a PUCCH transmission in a slot using a PUCCH resource
 * indicator field in a DCI format that schedules a PDSCH reception, and
 * for the purpose of determining the slot for the PUCCH transmission".
 * Returns k1, or -1 if no k1 in the set
 * satisfies both.
 *
 * min_k1 is the UE's PDSCH processing time expressed in slots (TS
 * 38.214 5.3): a gNB may not ask for an acknowledgement before the UE
 * can produce one. This is not advisory -- a real UE that is asked too
 * early cannot answer, and OAI's UE treats it as fatal:
 *
 *     PDSCH to HARQ feedback time (2) needs to be higher than
 *     DURATION_RX_TO_TX (3).  Exiting execution
 *
 * which terminates the UE process outright. Picking merely the EARLIEST
 * uplink slot did exactly that, and the resulting silence looked like an
 * uplink fault (every subsequent grant failing CRC) rather than a
 * downlink scheduling error.
 *
 * avoid_slot (0xffff for none) is a slot the acknowledgement must NOT
 * land in. When HARQ-ACK and a periodic CSI report fall in the same
 * slot the UE multiplexes both onto ONE PUCCH resource (TS 38.213
 * 9.2.5), and a resource sized for CSI alone then cannot carry the
 * pair -- OAI's UE aborts in compute_pucch_prb_size() when the payload
 * exceeds what the configured PRBs hold. The scheduler chooses the
 * PDSCH slot and k1, so it is the scheduler's job not to create the
 * collision. */
int gnb_slot_pick_k1(const struct gnb_cell_params *c, uint16_t pdsch_slot,
                     uint8_t min_k1, uint16_t avoid_slot);

/* Whether ul_slot is a HARQ-ACK slot of some downlink slot under the
 * same k1 rule: the uplink map holds the dedicated PUCCH PRB in exactly
 * these slots (and in the SR occasion). */
int gnb_slot_carries_harq_ack(const struct gnb_cell_params *c, uint16_t ul_slot,
                              uint8_t min_k1, uint16_t avoid_slot);

/* Number of UL grant opportunities the pattern offers per frame, for
 * the given k2. This is the cell's grant ceiling per frame. */
uint16_t gnb_slot_ul_opportunities_per_frame(const struct gnb_cell_params *c,
                                             uint8_t k2);

/* Select the broadcast PUSCH time-domain row for a DCI in dci_slot:
 * the first of the n rows whose k2 (plus extra slots -- the TS 38.214
 * Table 6.1.2.1.1-5 Msg3 delta for a RAR grant, 0 for a DCI 0_0) lands
 * on an UL slot of the pattern. TS 38.214 6.1.2.1: the time domain
 * resource assignment field "provides a row index m + 1 to an
 * allocated table", and "the slot where the UE shall transmit the
 * PUSCH is determined by K2". Returns the PUSCH slot within the frame
 * and stores the row and its k2, or -1 when no row reaches an UL slot
 * from here. */
int gnb_slot_pick_pusch_row(const struct gnb_cell_params *c,
                            const uint8_t *k2s, uint8_t n,
                            uint16_t dci_slot, uint16_t extra,
                            uint8_t *row, uint8_t *k2);

#endif /* GNB_SLOTMAP_H */
