/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_harq_entity.h — TS 38.321 v19.2.0 §5.3.2 (DL) / §5.4.2 (UL)
 * HARQ entity + HARQ process state machines.
 *
 * Up to 16 DL HARQ processes and 16 UL HARQ processes per UE. That
 * count is NOT in §5.3.2.2/§5.4.2.2 -- those are "HARQ process", the
 * per-process state machine. It is in the HARQ Entity clauses, which
 * defer it: §5.3.2.1 "The number of parallel DL HARQ processes per
 * HARQ entity is specified in TS 38.214 [7]" and §5.4.2.1 "The number
 * of parallel UL HARQ processes per HARQ entity is specified in TS
 * 38.214 [7]"; the active count comes from configured RRC and is bounded by
 * the mandatory image-build capacity
 * that supplies the number.
 *
 * Each process tracks (§5.3.2.2 / §5.4.2.2):
 *   - NDI (New Data Indicator) — peer-signalled
 *   - CURRENT_IRV (redundancy version index)
 *   - HARQ_FEEDBACK_ENABLED for configured-grant processes
 *   - Soft buffer reference (size determined by MCS/TBS)
 */
#ifndef GNB_MAC_HARQ_ENTITY_H
#define GNB_MAC_HARQ_ENTITY_H

#include <stdint.h>
#include "common/gnb_capacity.h"

/* TS 38.214 5.1: "For downlink, a maximum of 16 HARQ processes per
 * cell are supported by the UE, or subject to UE capability, a maximum
 * of 32 HARQ processes per cell" -- the specification ceiling for a
 * UE without the 32-process capability, so the entity is sized for
 * the worst case a conformant UE can present without it. TS 38.321
 * §5.3.2.1 and §5.4.2.1 are what point here ("The number of parallel
 * DL HARQ processes per HARQ entity is specified in TS 38.214 [7]").
 *
 * The HARQ TB image capacity is POLICY: the largest transport block this entity
 * will hold, chosen to cover what this cell schedules rather than the
 * maximum the transport block size procedure permits. TS 38.214
 * 5.1.3.2 step 1: "The UE shall first determine the number of REs
 * (NRE) within the slot", and the TBS follows from that -- nothing
 * there bounds a buffer, so this bound is ours. */
enum mac_harq_dir { MAC_HARQ_DL = 0, MAC_HARQ_UL = 1 };

struct mac_harq_process {
    uint8_t  used;
    uint8_t  ndi;               /* last-signalled NDI                    */
    uint8_t  current_irv;       /* 0..3 redundancy version pointer       */
    uint8_t  fb_enabled;        /* §5.4.2.2 HARQ_FEEDBACK_ENABLED        */
    uint32_t tb_len;            /* TB size in bytes                      */
    uint8_t  tb[GNB_HARQ_TB_CAPACITY_BYTES];
};

struct mac_harq_entity {
    struct mac_harq_process dl[GNB_HARQ_DEPTH];
    struct mac_harq_process ul[GNB_HARQ_DEPTH];
};

/* Init the entity (zeroes processes). */
void mac_harq_entity_init(struct mac_harq_entity *e);

/* §5.3.2.2 / §5.4.2.2: new transmission on pid when NDI toggled or
 * process was unused. Returns 1 if the caller should treat this as a
 * new transmission; 0 = retransmission of the stored TB. */
int mac_harq_new_tx_check(struct mac_harq_entity *e, enum mac_harq_dir d,
                          uint8_t pid, uint8_t rcvd_ndi);

/* Stash a TB for potential retransmission (DL) or for reception
 * combining (UL). Resets CURRENT_IRV to 0 on a new TX. */
int mac_harq_tb_store(struct mac_harq_entity *e, enum mac_harq_dir d,
                      uint8_t pid, uint8_t ndi,
                      const uint8_t *tb, uint32_t tb_len);

/* Fetch the stored TB (for retransmission). Returns -ENOENT if the
 * process is idle. */
int mac_harq_tb_fetch(const struct mac_harq_entity *e, enum mac_harq_dir d,
                      uint8_t pid, uint8_t *tb_out, uint32_t cap,
                      uint32_t *tb_len_out);

/* §5.3.2.2 ACK → free the DL process slot. */
int mac_harq_dl_ack(struct mac_harq_entity *e, uint8_t pid);

/* §5.3.2.2 NACK → bump CURRENT_IRV modulo 4, keep TB for retx. */
int mac_harq_dl_nack(struct mac_harq_entity *e, uint8_t pid);

/* Diagnostics. */
int  mac_harq_process_active(const struct mac_harq_entity *e,
                             enum mac_harq_dir d, uint8_t pid);
uint8_t mac_harq_current_irv(const struct mac_harq_entity *e,
                             enum mac_harq_dir d, uint8_t pid);

#endif /* GNB_MAC_HARQ_ENTITY_H */
