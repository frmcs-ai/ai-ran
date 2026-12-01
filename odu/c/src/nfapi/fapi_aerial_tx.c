/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * fapi_aerial_tx.c — see fapi_aerial_tx.h. Fills the generated Aerial
 * FAPI packed structs (fapi_aerial.h). Host byte order (nvIPC shared
 * memory), so plain struct assignment — no serialization.
 */
#include "nfapi/fapi_aerial_tx.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"
#include "nfapi/fapi_aerial.h"

#include <string.h>

int fapi_aerial_build_dl_tti_ssb(const struct gnb_cell_params *cell,
                                 uint16_t sfn, uint16_t slot,
                                 uint8_t ssb_index,
                                 uint8_t *out, uint32_t cap)
{
    if (!cell || !out) return -1;
    if (ssb_index >= 64u ||
        !(cell->ssb_mask[ssb_index / 32u] & (0x80000000u >> (ssb_index % 32u))))
        return -1;
    /* DL_TTI.request = body_header + {sfn,slot,num_pdus,n_group} +
     * one generic PDU wrapper + the SSB PDU (+ single-beam precoding). */
    uint32_t need = sizeof(fapi_aerial_dl_tti_req_t)
                  + sizeof(fapi_aerial_generic_pdu_info_t)
                  + sizeof(fapi_aerial_ssb_pdu_t)
                  + sizeof(fapi_aerial_tx_precoding_beamforming_t);
    if (cap < need) return -1;
    memset(out, 0, need);

    fapi_aerial_dl_tti_req_t *r = (fapi_aerial_dl_tti_req_t *)out;
    r->msg_hdr.type_id = FAPI_MSG_DL_TTI_REQUEST;
    r->sfn = sfn;
    r->slot = slot;
    r->num_pdus = 1;
    r->n_group = 0;

    uint8_t *p = r->payload;
    fapi_aerial_generic_pdu_info_t *g = (fapi_aerial_generic_pdu_info_t *)p;
    g->pdu_type = FAPI_DL_PDU_SSB;
    g->pdu_size = (uint16_t)(sizeof(fapi_aerial_ssb_pdu_t)
                + sizeof(fapi_aerial_tx_precoding_beamforming_t));

    fapi_aerial_ssb_pdu_t *s = (fapi_aerial_ssb_pdu_t *)g->pdu_config;
    s->phys_cell_id          = cell->phys_cell_id;
    s->beta_pss              = cell->beta_pss;
    s->ssb_block_index       = ssb_index;
    s->ssb_subcarrier_offset = cell->ssb_subcarrier_offset;
    s->ssb_offset_point_a    = cell->ssb_offset_point_a;
    s->bch_payload_flag      = 1;
    /* MIB: SFN-MSB octet varies per SSB occasion (matches the nFAPI
     * SSB encoder: bch[2] = (((sfn>>4)&0x3f)<<1)|1). */
    s->mib_pdu = (uint32_t)((((sfn >> 4) & 0x3fu) << 1) | 1u) << 16;

    fapi_aerial_tx_precoding_beamforming_t *bf =
        (fapi_aerial_tx_precoding_beamforming_t *)s->pc_and_bf;
    bf->num_prgs          = 1;
    bf->prg_size          = cell->dl_grid_size;
    bf->dig_bf_interfaces = 1;

    /* body length = everything after the 6-byte body_header. */
    r->msg_hdr.length = need - (uint32_t)sizeof(fapi_aerial_body_header_t);
    return (int)need;
}

int fapi_aerial_parse_slot_ind(const uint8_t *buf, uint32_t len,
                               uint16_t *sfn, uint16_t *slot)
{
    if (!buf || len < sizeof(fapi_aerial_slot_ind_t)) return -1;
    const fapi_aerial_slot_ind_t *si = (const fapi_aerial_slot_ind_t *)buf;
    if (sfn)  *sfn  = si->sfn;
    if (slot) *slot = si->slot;
    return 0;
}
