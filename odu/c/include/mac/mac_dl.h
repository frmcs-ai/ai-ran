/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_dl.h — DL-SCH MAC PDU builder.
 *
 * Spec: TS 38.321 (R19) §6.1.2, whose title in full is "MAC PDU
 * (DL-SCH and UL-SCH except transparent MAC and Random Access
 * Response)", and §6.2.1 "MAC subheader for DL-SCH and UL-SCH".
 *
 * There is NO §6.1.2.2 in this specification -- §6.1.2 has no
 * subclauses at all, the next heading after it is §6.1.3 "MAC Control
 * Elements (CEs)" -- and this header used to cite one, under the
 * invented title "MAC subheader for MAC SDU". mac_ul.h had already
 * recorded that the clause does not exist; this file kept citing it.
 *
 * Subheader layout (byte 0): R(1) | F(1) | LCID(6). §6.2.1 fixes the F
 * field: "The Format field indicates the size of the Length field.
 * There is one F field per MAC subheader except for subheaders
 * corresponding to fixed-sized MAC CEs, padding, and MAC SDUs
 * containing UL CCCH. The size of the F field is 1 bit. The value 0
 * indicates 8 bits of the Length field. The value 1 indicates 16 bits
 * of the Length field. If the size of the MAC SDU or variable-sized MAC
 * control element is less than 256 bytes, the value of the F field is
 * set to 0, otherwise it is set to 1."
 *
 * Scope: one SDU per TB (no multiplexing), plus mac_dl_build_msg4 for
 * the contention-resolution PDU. Multi-element assembly is
 * mac_pdu_build in mac_codec.h.
 */
#ifndef GNB_MAC_DL_H
#define GNB_MAC_DL_H

#include <stdint.h>

/* Max subheader bytes for a single SDU (2 for F=0, 3 for F=1). */
/* TS 38.321 6.1.2: "A MAC subheader except for fixed sized MAC CE,
 * padding, and a MAC SDU containing UL CCCH consists of the header
 * fields R/F/LCID/(eLCID)/L." The L field is one octet (F=0) or two
 * (F=1), so two or three octets in total, and three is the worst case
 * this builder must reserve. (6.2.1 defines the LCID field itself.) */
#define GNB_MAC_DL_MAX_SUBHDR 3u

/* Build a real Msg4 DL-SCH TB: a UE Contention Resolution Identity CE
 * on LCID 62. TS 38.321 §6.1.3.3: "It has a fixed 48-bit size and
 * consists of a single field defined as follows ... - UE Contention
 * Resolution Identity: This field contains the UL CCCH SDU. If the UL
 * CCCH SDU is longer than 48 bits, this field contains the first 48
 * bits of the UL CCCH SDU." So the six octets are the UE's own Msg3
 * bytes, echoed back followed by the RRC SDU (RRCSetup on the
 * given lcid) and padding to tb_size. This replaces the golden-Msg4
 * template splice with a spec-built MAC PDU. Returns 0 / -errno. */
int mac_dl_build_msg4(const uint8_t cont_res_id[6],
                      uint8_t rrc_lcid,
                      const uint8_t *rrc, uint32_t rrc_len,
                      uint32_t tb_size,
                      uint8_t *out, uint32_t out_size, uint32_t *out_len);

#endif /* GNB_MAC_DL_H */
