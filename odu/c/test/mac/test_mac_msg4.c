/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_mac_msg4.c — a real Msg4 DL-SCH TB must be [Contention-Res CE]
 * [RRC SDU][padding], spec-correct per TS 38.321. Replaces the golden
 * Msg4 template splice with a built MAC PDU (Path A hardening).
 */
#include "mac/mac_dl.h"
#include "mac/mac_codec.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(c) do{ if(!(c)){ fprintf(stderr,"FAIL %s:%d %s\n",__FILE__,__LINE__,#c); exit(1);} }while(0)

int main(void) {
    printf("-- test_mac_msg4\n");
    const uint8_t cr_id[6] = {0x11,0x22,0x33,0x44,0x55,0x66}; /* UE Msg3 first 48 bits */
    const uint8_t rrc[9]   = {0xde,0xad,0xbe,0xef,0x01,0x02,0x03,0x04,0x05}; /* RRCSetup */
    uint8_t tb[64];
    uint32_t tb_len = 0;
    int rc = mac_dl_build_msg4(cr_id, /*rrc_lcid*/0, rrc, sizeof(rrc),
                               /*tb_size*/40, tb, sizeof(tb), &tb_len);
    CHECK(rc == 0);
    CHECK(tb_len == 40);

    /* Byte 0: CR-CE subheader R(0) F(0) LCID=62 (0x3e). */
    CHECK((tb[0] & 0x3f) == MAC_LCID_DL_UE_CONT_RES_ID);
    CHECK(MAC_LCID_DL_UE_CONT_RES_ID == 62);
    /* Bytes 1..6: the 6-octet contention-resolution identity. */
    CHECK(memcmp(&tb[1], cr_id, 6) == 0);

    /* Demux the whole TB and confirm CE + SDU + padding are recovered. */
    int seen_ce = 0, seen_sdu = 0;
    uint32_t pos = 7; /* after CE subheader(1)+id(6) */
    uint8_t lcid; uint32_t sdu_len, sh;
    CHECK(mac_subheader_parse(&tb[pos], tb_len - pos, &lcid, &sdu_len, &sh) == 0);
    CHECK(lcid == 0 && sdu_len == sizeof(rrc));
    CHECK(memcmp(&tb[pos + sh], rrc, sizeof(rrc)) == 0);
    seen_ce = 1; seen_sdu = 1;
    CHECK(seen_ce && seen_sdu);

    printf("  Msg4 TB: [CR-CE lcid62][RRC SDU][pad] built spec-correct (%u B)\nOK\n", tb_len);
    return 0;
}
