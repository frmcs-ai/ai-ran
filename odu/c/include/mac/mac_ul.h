/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_ul.h — UL-SCH MAC PDU demultiplexer.
 *
 * Spec: TS 38.321 (R19) §6.1.2, the reverse of mac_dl.c. (There is no
 * §6.1.2.2 in this specification -- 6.1.2 has no subclauses -- and this
 * header used to cite one.) §6.1.2: "A MAC PDU consists of one or more
 * MAC subPDUs. Each MAC subPDU consists of one of the following: - A
 * MAC subheader only (including padding); - A MAC subheader and a MAC
 * SDU; - A MAC subheader and a MAC CE; - A MAC subheader and padding."
 *
 * mac_ul_demux_tb walks all four. mac_ul_demux below is the older
 * one-SDU-per-TB entry point and handles only the second.
 */
#ifndef GNB_MAC_UL_H
#define GNB_MAC_UL_H

#include <stdint.h>

/* Parse a single-SDU MAC PDU. On success, *sdu_out is set to point
 * *inside* tb (no copy) with *sdu_len bytes, and *lcid_out is filled.
 * Returns 0 / -errno.
 *
 * Assumes the subheader carries an L field, so it covers only the first
 * of the three forms §6.1.2 lists: "A MAC subheader except for fixed
 * sized MAC CE, padding, and a MAC SDU containing UL CCCH consists of
 * the header fields R/F/LCID/(eLCID)/L." A fixed-size MAC CE and a UL
 * CCCH SDU have no L to read; both must go through mac_ul_demux_tb,
 * which knows all three forms. Nothing in this tree calls this entry
 * point -- the L2 worker runs mac_ul_demux_tb. */
int mac_ul_demux(const uint8_t *tb, uint32_t tb_len,
                 uint8_t *lcid_out,
                 const uint8_t **sdu_out, uint32_t *sdu_len);

/* Full §6.1.2 UL-SCH TB walk: every subPDU in order — MAC CEs
 * (fixed- and variable-size subheaders per §6.1.2/§6.2.1) and
 * SDUs. Payload pointers alias `tb` (no copy). Padding (LCID 63)
 * terminates the walk and is not reported. Returns 0 / -errno;
 * -ENOSPC when more than `cap` subPDUs are present. */
struct mac_ul_subpdu {
    uint8_t        lcid;
    const uint8_t *payload;
    uint32_t       len;
};
int mac_ul_demux_tb(const uint8_t *tb, uint32_t tb_len,
                    struct mac_ul_subpdu *out, uint32_t cap,
                    uint32_t *n_out);

#endif /* GNB_MAC_UL_H */
