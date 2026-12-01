/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * fapi_aerial_tx.h — build Aerial FAPI messages from scheduler
 * decisions (the scheduler-side of the nvIPC seam). These fill the
 * generated packed structs in fapi_aerial.h (host byte order) into a
 * caller buffer that fapi_nvipc_send() ships to cuPHY. Unlike nFAPI
 * there is no serialization: the struct IS the wire format.
 *
 * These builders are the aerial analogue of the nFAPI PDU encoders in
 * l2_worker.c; they are real and unit-tested (test_fapi_aerial_tx.c)
 * even without a cuPHY peer.
 */
#ifndef GNB_FAPI_AERIAL_TX_H
#define GNB_FAPI_AERIAL_TX_H

#include <stdint.h>
#include "gnb_cell.h"

/* SCF FAPI message ids (scf_fapi_message_id_e). */
#define FAPI_MSG_CONFIG_REQUEST 0x02
#define FAPI_MSG_DL_TTI_REQUEST 0x80
#define FAPI_MSG_UL_TTI_REQUEST 0x81
#define FAPI_MSG_SLOT_INDICATION 0x82
#define FAPI_MSG_TX_DATA_REQUEST 0x84

/* DL_TTI / UL_TTI PDU type ids. */
#define FAPI_DL_PDU_PDCCH 0
#define FAPI_DL_PDU_PDSCH 1
#define FAPI_DL_PDU_SSB   3

/* Build a DL_TTI.request carrying a single SSB PDU for {sfn,slot} from
 * the cell params (PCI, SSB PointA/subcarrier offset, MIB with the
 * SFN-dependent third octet). ssb_index is the block of the burst this
 * slot carries (a set bit of ssb_mask; the slot comes from the resolved
 * radio profile). Writes a packed Aerial FAPI buffer to out; returns
 * bytes written or -1 on capacity or an index the mask does not set. */
int fapi_aerial_build_dl_tti_ssb(const struct gnb_cell_params *cell,
                                 uint16_t sfn, uint16_t slot,
                                 uint8_t ssb_index,
                                 uint8_t *out, uint32_t cap);

/* Parse a received SLOT.indication, returning its {sfn,slot}. Returns 0
 * on success (the clock tick the L2 worker runs on in aerial mode). */
int fapi_aerial_parse_slot_ind(const uint8_t *buf, uint32_t len,
                               uint16_t *sfn, uint16_t *slot);

#endif /* GNB_FAPI_AERIAL_TX_H */
