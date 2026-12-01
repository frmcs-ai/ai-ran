/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * mac_rar.h — gNB-side Random Access Response (Msg2) builder.
 *
 * The DU MAC answers a detected preamble (nFAPI RACH.ind from the PHY/
 * PNF) with a MAC RAR. TS 38.321 §5.1.4: "Once the Random Access
 * Preamble is transmitted and regardless of the possible occurrence of
 * a measurement gap, the MAC entity shall" open ra-ResponseWindow and
 * wait for exactly this. Allocate a Temporary C-RNTI,
 * build the RAR MAC subPDU, and (in l2_worker) emit it as DL_TTI.req +
 * TX_Data.req. This is the contention-based RA up to Msg2; Msg3/Msg4
 * contention resolution + RRC ride F1 to the CU.
 */
#ifndef ODU_MAC_RAR_H
#define ODU_MAC_RAR_H

#include <stdint.h>

/* One detected preamble handed from the nFAPI rx path (cp_ipc) to the
 * l2_worker slot loop over ra_ring. Scalars only — no aliasing. */
struct ra_request {
    uint16_t phy_id;         /* echo back on the DL_TTI/TX_Data header */
    uint16_t phy_cell_id;
    uint16_t sfn;            /* RA occasion (from RACH.ind)             */
    uint16_t slot;
    uint16_t timing_adv;     /* measured N_TA → RAR Timing Advance Cmd  */
    uint8_t  preamble_index; /* RAPID for the RAR subheader             */
    uint8_t  freq_index;     /* occasion FDM index (RACH.ind) — the f_id
                              * term of the TS 38.321 5.1.3 identity
                              * "RA-RNTI = 1 + s_id + 14 x t_id +
                              * 14 x 80 x f_id + 14 x 80 x 8 x
                              * ul_carrier_id", where "f_id is the index
                              * of the PRACH occasion in the frequency
                              * domain (0 <= f_id < 8)"              */
    uint8_t  symbol_index;   /* occasion start symbol (RACH.ind) — the
                              * s_id term of RA-RNTI (TS 38.321 5.1.3);
                              * the UE searches the RAR PDCCH under the
                              * RA-RNTI of the occasion it TRANSMITTED
                              * on, so a hardcoded 0 misses every
                              * occasion that starts mid-slot. */
};

/* Allocate the next Temporary C-RNTI. TS 38.321 §7.1: "RNTI values are
 * presented in Table 7.1-1", where 0001-FFF2 is the assignable block --
 * "RA-RNTI, MSGB-RNTI, Temporary C-RNTI, C-RNTI, CI-RNTI" and the rest
 * -- and FFF3-FFFA is Reserved. The range is FFF2, not FFEF; see
 * mac_rnti.h, which owns the allocator.
 * Called on the l2_worker thread only. */
uint16_t mac_rar_alloc_tc_rnti(void);

/* RAR UL grant (TS 38.213 §8.2, 27 bits): the Msg3 PUSCH allocation.
 * The clause covers the whole response -- "In response to a PRACH
 * transmission, a UE attempts to detect a DCI format 1_0 with CRC
 * scrambled by a corresponding RA-RNTI during a window controlled by
 * higher layers" -- and Table 8.2-1 fixes these fields and their
 * order. That table, every row: "Frequency hopping flag" 1 bit; "PUSCH
 * frequency resource allocation" "12, for operation with shared
 * spectrum channel access in FR1 or for FR2-2 when
 * ChannelAccessMode2-r17 is provided", "14, otherwise"; "PUSCH time
 * resource allocation" 4; "MCS" 4; "TPC command for PUSCH" 3; "CSI
 * request" 1; "ChannelAccess-CPext" 2 in those same cases and "0,
 * otherwise".
 *
 * This cell is neither shared-spectrum FR1 nor FR2-2, so the widths
 * below are the 14/0 column and the grant is 27 bits. The other column
 * is not a different value in the same layout -- a 12-bit RIV plus a
 * 2-bit ChannelAccess-CPext moves every field -- so mac_rar_ul_grant_pack
 * would have to change with the cell, not just its inputs.
 *   freq_hop(1) | freq_res RIV(14) | time_res(4) | mcs(4) | tpc(3) | csi_req(1) */
struct mac_rar_ul_grant {
    uint8_t  freq_hop;
    /* RIV over the UL BWP. TS 38.214 §6.1.2.2.2: "In uplink resource
     * allocation of type 1, the resource block assignment information
     * indicates to a scheduled UE a set of" contiguous blocks -- one
     * start and one length, so a fragmented Msg3 allocation cannot be
     * expressed at all. */
    uint16_t freq_riv;
    uint8_t  time_res;   /* PUSCH time-domain allocation index */
    uint8_t  mcs;
    uint8_t  tpc;        /* §8.2 Table 8.2-2: 3 = 0 dB */
    uint8_t  csi_req;
};

/* Pack the 27-bit RAR UL grant per §8.2. */
uint32_t mac_rar_ul_grant_pack(const struct mac_rar_ul_grant *g);

/* Build a MAC RAR subPDU: §6.1.5 subheader + §6.2.3 payload. TS 38.321
 * §6.1.5: "A MAC PDU consists of one or more MAC subPDUs and optionally
 * padding. Each MAC subPDU consists one of the following: - a MAC
 * subheader with Backoff Indicator only; ... - a MAC subheader with
 * RAPID and MAC RAR."
 *
 *   subheader: E=0, T=1, RAPID=preamble_index
 *   payload  : R(1)=0 | Timing Advance Command(12) | UL Grant(27) | TC-RNTI(16)
 * ul_grant = the packed 27-bit Msg3 grant (mac_rar_ul_grant_pack).
 * Writes 8 bytes to out; returns the length, or -1 if cap < 8. */
int mac_rar_build(uint8_t preamble_index, uint16_t timing_adv,
                  uint32_t ul_grant, uint16_t tc_rnti,
                  uint8_t *out, uint32_t cap);

/* Build a complete RAR MAC PDU. Per TS 38.321 §6.1.5, "A MAC subheader
 * with Backoff Indicator consists of five header fields E/T/R/R/BI as
 * described in Figure 6.1.5-1": so a BI subheader (E=1,T=0,BI) followed
 * by one RAR subPDU, then padding to
 * tb_size. Returns bytes written (tb_size) or -1. */
/* One answered preamble. A RAR MAC PDU carries several of these, and
 * each carries its OWN uplink grant: two UEs answered in one occasion
 * and given the same PRBs simply destroy each other's Msg3. */
struct mac_rar_entry {
    uint8_t  preamble_index;   /* RAPID */
    uint16_t timing_adv;
    uint32_t ul_grant;         /* packed, mac_rar_ul_grant_pack */
    uint16_t tc_rnti;
};

/* Build one RAR MAC PDU answering `n` preambles. TS 38.321 6.2.3: "The
 * MAC RAR is of fixed size as depicted in Figure 6.2.3-1" -- so the PDU
 * is a BI subPDU followed by n RAPID subPDUs, E=1 on every subheader
 * but
 * the last. Needs tb_size >= 1 + 8*n. Returns tb_size, or -1. */
int mac_rar_build_multi(uint8_t bi, const struct mac_rar_entry *e, unsigned n,
                        uint32_t tb_size, uint8_t *out, uint32_t cap);

/* Bytes a RAR MAC PDU answering n preambles occupies. */
static inline uint32_t mac_rar_pdu_bytes(unsigned n) { return 1u + 8u * n; }

int mac_rar_build_pdu(uint8_t bi, uint8_t preamble_index, uint16_t timing_adv,
                      uint32_t ul_grant, uint16_t tc_rnti,
                      uint32_t tb_size, uint8_t *out, uint32_t cap);

#endif /* ODU_MAC_RAR_H */
