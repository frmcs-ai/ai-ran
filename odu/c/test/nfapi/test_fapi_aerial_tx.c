/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_fapi_aerial_tx.c — the scheduler-side Aerial FAPI builders must
 * fill the packed structs correctly from cell params. This is the
 * testable half of the nvIPC seam (the transport to a live cuPHY awaits
 * GPU hardware); it proves our side produces spec-correct Aerial FAPI.
 */
#include "nfapi/fapi_aerial_tx.h"
#include "nfapi/fapi_aerial.h"
#include "gnb_cell.h"
#include "../cell_fixture.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(c) do{ if(!(c)){ fprintf(stderr,"FAIL %s:%d %s\n",__FILE__,__LINE__,#c); exit(1);} }while(0)

int main(void) {
    printf("-- test_fapi_aerial_tx\n");
    struct gnb_cell_params cell;
    CHECK(test_reference_cell(&cell) == 0);

    uint8_t buf[256];
    int n = fapi_aerial_build_dl_tti_ssb(&cell, /*sfn*/32, /*slot*/0, /*ssb*/0, buf, sizeof(buf));
    CHECK(n > 0);

    const fapi_aerial_dl_tti_req_t *r = (const fapi_aerial_dl_tti_req_t *)buf;
    CHECK(r->msg_hdr.type_id == FAPI_MSG_DL_TTI_REQUEST);
    CHECK(r->sfn == 32 && r->slot == 0);
    CHECK(r->num_pdus == 1);

    const fapi_aerial_generic_pdu_info_t *g =
        (const fapi_aerial_generic_pdu_info_t *)r->payload;
    CHECK(g->pdu_type == FAPI_DL_PDU_SSB);

    const fapi_aerial_ssb_pdu_t *s =
        (const fapi_aerial_ssb_pdu_t *)g->pdu_config;
    CHECK(s->phys_cell_id == 0);
    CHECK(s->ssb_offset_point_a == 86);
    CHECK(s->ssb_block_index == 0);
    CHECK(s->bch_payload_flag == 1);
    /* MIB SFN-MSB octet for sfn=32: (((32>>4)&0x3f)<<1)|1 = (2<<1)|1 = 5. */
    CHECK(((s->mib_pdu >> 16) & 0xff) == 5);

    /* round-trip a SLOT.indication through the parse path */
    fapi_aerial_slot_ind_t si; memset(&si, 0, sizeof(si));
    si.sfn = 123; si.slot = 7;
    uint16_t psfn = 0, pslot = 0;
    CHECK(fapi_aerial_parse_slot_ind((uint8_t *)&si, sizeof(si), &psfn, &pslot) == 0);
    CHECK(psfn == 123 && pslot == 7);

    printf("  aerial DL_TTI(SSB) built from cell params; SLOT.ind parsed\nOK\n");
    return 0;
}
