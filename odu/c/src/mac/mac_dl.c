/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_dl.c — DL-SCH MAC PDU builder, TS 38.321 (R19) §6.1.2.
 * One SDU per TB with the §6.2.1 R/F/LCID subheader: 8-bit L when the
 * SDU is ≤255 octets (F=0), 16-bit L otherwise (F=1).
 */
#include "mac/mac_dl.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"
#include "mac/mac_codec.h"

#include <errno.h>
#include <string.h>

/* Real Msg4 MAC PDU = [Contention-Resolution CE][RRC SDU][padding].
 * Uses the spec CE encoder + subheader builder; the CE carries the
 * first 48 bits of the UE's Msg3 (§6.1.3.3 gives the CE).
 *
 * TS 38.321 §5.1.5: "Once Msg3 is transmitted the MAC entity shall:
 * ... start or restart the ra-ContentionResolutionTimer in the first
 * symbol after the end of the Msg3 transmission" and monitor PDCCH
 * while it runs -- so this PDU has to arrive inside that timer, and
 * echo the UE's own bytes back, or the UE concludes it lost. */
int mac_dl_build_msg4(const uint8_t cont_res_id[6],
                      uint8_t rrc_lcid,
                      const uint8_t *rrc, uint32_t rrc_len,
                      uint32_t tb_size,
                      uint8_t *out, uint32_t out_size, uint32_t *out_len)
{
    if (!cont_res_id || !rrc || !out || !out_len) return -EINVAL;
    if (tb_size > out_size) return -ENOSPC;

    uint32_t pos = 0;

    /* 1. UE Contention Resolution Identity CE = fixed-length subheader
     *    (1 octet, R/R/LCID=62) + the 6-octet identity body. */
    int cesh = mac_subheader_build(MAC_LCID_DL_UE_CONT_RES_ID, 0,
                                   out + pos, tb_size - pos);
    if (cesh < 0) return cesh;
    pos += (uint32_t)cesh;
    uint32_t ce_len = 0;
    int rc = mac_ce_cont_res_id_encode(cont_res_id, out + pos,
                                       tb_size - pos, &ce_len);
    if (rc != 0) return rc;
    pos += ce_len;

    /* 2. RRC SDU with its variable-length subheader. */
    int sh = mac_subheader_build(rrc_lcid, rrc_len, out + pos, tb_size - pos);
    if (sh < 0) return sh;
    pos += (uint32_t)sh;
    if (pos + rrc_len > tb_size) return -ENOSPC;
    memcpy(out + pos, rrc, rrc_len);
    pos += rrc_len;

    /* 3. Padding to the transport-block size. */
    if (pos < tb_size) {
        int psh = mac_subheader_build(MAC_LCID_PADDING, 0,
                                      out + pos, tb_size - pos);
        if (psh < 0) return psh;
        pos += (uint32_t)psh;
        if (pos < tb_size) {
            memset(out + pos, 0, tb_size - pos);
            pos = tb_size;
        }
    }
    *out_len = pos;
    return 0;
}
