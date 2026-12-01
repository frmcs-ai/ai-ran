/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nru.h — NR User Plane Protocol (TS 38.425 v19.x).
 *
 * F1-U between gNB-CU-UP and gNB-DU carries NR-U frames on top of
 * GTP-U -- not as the T-PDU, but inside a GTP-U extension header.
 * TS 38.425 4.1: "In this version of the present document, NR user
 * plane protocol data is conveyed by GTP-U protocol means, more
 * specifically, by means of the "NR RAN Container" GTP-U extension
 * header as defined in TS 29.281 [2]."
 *
 * The PDU types we support:
 *
 *   PDU Type 0 — DL User Data (CU-UP → DU)
 *     Carries an NR-U "NR-RAN Container" describing the DL PDCP SDU
 *     payload that follows (NR PDCP SN, polling, retransmission flags).
 *
 *   PDU Type 1 — DL Data Delivery Status (DU → CU-UP)
 *     Carries the DU's view of what's been delivered out of the air —
 *     highest delivered NR PDCP SN, lost PDCP SN(s), desired data rate,
 *     buffer size.
 *
 *   PDU Type 2 — Assistance Information Data (DU → CU-UP) [optional]
 *
 * Used by:
 *   - CU-UP DL data path: stamp every G-PDU with a PDU Type 0 frame
 *     so DU's RLC AM has the PDCP SN visible.
 *   - DU UL DDDS originator: periodically send PDU Type 1 frames back
 *     so CU-UP can pace.
 */
#ifndef GNB_NRU_H
#define GNB_NRU_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* Wire codepoints, not choices. TS 38.425 5.5.3.1: "The PDU Type
 * indicates the structure of the NR user plane frame. The field takes
 * the value of the PDU Type it identifies; e.g. "0" for PDU Type 0.
 * The PDU type is in bit 4 to bit 7 in the first octet of the frame."
 * with "Value range: {0=DL USER DATA, 1=DL DATA DELIVERY STATUS, 2=
 * ASSISTANCE INFORMATION DATA, 3-15=reserved for future PDU type
 * extensions}". */
#define NRU_PDU_TYPE_DL_USER_DATA       0u
#define NRU_PDU_TYPE_DL_DELIVERY_STATUS 1u
#define NRU_PDU_TYPE_ASSISTANCE_INFO    2u

/* The GTP-U extension header type that carries an NR-U frame. The
 * codepoint is "1000 0100" in TS 29.281 Figure 5.2.1-3 "Definition of
 * Extension Header Type", i.e. 0x84 -- a wire codepoint, not a choice.
 * TS 29.281 5.2.2.6: "The NR RAN Container has a variable length and
 * its content is specified in 3GPP TS 38.425 [30]. A G-PDU message
 * with this extension header may be sent without a T-PDU."
 *
 * The frame length rule of 5.5.3.24 below is exactly what makes an
 * NR-U frame fit that header. TS 29.281 5.2.1: "The Extension Header
 * Length field specifies the length of the particular Extension header
 * in 4 octets units." One length octet + a (n*4 - 2) octet frame + one
 * next-extension-type octet is n*4 octets on the nose, so the units
 * count is that same n and no octet is ever left over. */
#define GTP_EXT_NR_RAN_CONTAINER 0x84u

/* POLICY: bound on the variable-length report arrays the codec models.
 * The specification's own ceilings are higher and are what the wire
 * allows -- TS 38.425 5.5.3.11 "This parameter indicates the number of
 * NR PDCP PDU blocks to be discarded" with "Value range: {1..244}",
 * and TS 38.425 5.5.3.15 "This parameter indicates the number of NR-U
 * Sequence Number ranges reported to be lost" with "Value range:
 * {1..161}". Codec storage below covers both complete protocol domains. */
/* Local TS 38.425 V19.1.0 clauses 5.5.3.11 and 5.5.3.15 define the
 * complete representable ranges: 1..244 discard blocks and 1..161 lost
 * NR-U SN ranges. Codec storage accepts the full protocol domain. */
#define NRU_MAX_DISCARD_BLOCKS 244u
#define NRU_MAX_LOST_RANGES    161u

/* One DL discard block: a run of NR PDCP PDU SNs the node hosting the
 * PDCP entity asks the corresponding node to discard, from a start SN
 * for a count of PDUs.
 *
 * TS 38.425 5.5.3.10: "This parameter indicates the starting SN of a
 * downlink NR PDCP PDU block to be discarded", "Field length: 3
 * octets"; TS 38.425 5.5.3.12: "This parameter indicates the number of
 * NR PDCP PDUs counted from the starting SN to be discarded", "Field
 * length: 1 octet". */
struct nru_discard_block {
    uint32_t start_pdcp_sn;      /* 18-bit DL discard NR PDCP PDU SN start */
    uint8_t  block_size;         /* Discarded Block size (number of SNs)   */
};

/* One lost NR-U Sequence Number range (TS 38.425 §5.5.3.13/14): the
 * inclusive [start,end] span of NR-U SNs the DU did not receive. */
struct nru_lost_range {
    uint32_t start_sn;           /* 24-bit NR-U SN */
    uint32_t end_sn;             /* 24-bit NR-U SN */
};

/* DL USER DATA frame fields the codec exposes. Figure 5.5.2.1-1 numbers
 * the bits 7 (most significant) down to 0, and puts the flags of the
 * second octet in this order: New IE Flag(7), BSSI(6), TTNBI(5),
 * Request OutofSeq Report(4), Report Delivered(3), User data existence
 * flag(2), Assistance Info. Report Polling Flag(1), Retransmission
 * flag(0).
 *
 * TS 38.425 5.5.2.1: "The New IE Flag in bit 7 of 2nd octet in DL USER
 * DATA (PDU Type 0) indicates if the first octet of New IE Flags Octet
 * is present or not." That sentence is what fixes the numbering end of
 * the octet; bit 7 is NOT a report flag. New IE Flag, BSSI and TTNBI
 * are left at 0 by this codec, so none of the fields they gate is
 * emitted. */
struct nru_dl_user_data {
    uint8_t  pdu_type;           /* = 0 */
    uint8_t  dl_discard_blocks;  /* 0/1 — bit 2 of octet 1 (§5.5.3.9)  */
    uint8_t  dl_flush;           /* 0/1 — bit 1 of octet 1 (§5.5.3.7)  */
    uint8_t  report_polling;     /* 0/1 — bit 0 of octet 1 (§5.5.3.3)  */
    uint8_t  request_oos_report; /* 0/1 — bit 4 of octet 2 (§5.5.3.54) */
    uint8_t  report_delivered;   /* 0/1 — bit 3 of octet 2 (§5.5.3.41) */
    uint8_t  user_data_existence; /* 0/1 — bit 2 of octet 2 (§5.5.3.43) */
    /* Bit 1 of octet 2. The figure names this the "Assistance Info.
     * Report Polling Flag" — TS 38.425 5.5.3.40: "This parameter
     * indicates that the node hosting the NR PDCP entity requests the
     * corresponding node to send an ASSISTANCE INFORMATION DATA PDU."
     * It is not the "Assistance Information Indication" of §5.5.3.45,
     * which belongs to a different frame. */
    uint8_t  assistance_info_indication; /* 0/1 */
    /* Bit 0 of octet 2. TS 38.425 5.5.3.29: "This parameter indicates
     * whether the NR PDCP PDU is a retransmission NR-U packet sent by
     * the node hosting the NR PDCP entity to the corresponding node." */
    uint8_t  retransmission_flag;        /* 0/1 */
    /* TS 38.425 5.5.3.4: "This parameter indicates the NR-U sequence
     * number as assigned by the node hosting the NR PDCP entity",
     * "Value range: {0..224-1}" (2^24-1), "Field length: 3 octets".
     * This is an NR-U SN, not an 18-bit PDCP SN. */
    uint32_t nr_pdcp_sn;         /* 24-bit NR-U Sequence Number */
    /* Present when dl_flush=1. TS 38.425 5.5.3.8: "This parameter
     * indicates the downlink NR discard PDCP PDU sequence number up to
     * and including which all the NR PDCP PDUs should be discarded",
     * "Value range: {0..218-1}" (2^18-1), "Field length: 3 octets". */
    uint32_t dl_discard_pdcp_sn; /* 18-bit, when dl_flush              */
    /* Present when dl_discard_blocks=1: the count then the blocks. */
    uint8_t  num_discard_blocks;
    struct nru_discard_block discard_blocks[NRU_MAX_DISCARD_BLOCKS];
    /* Present when report_delivered=1. TS 38.425 5.5.3.42: "This
     * parameter indicates that the node hosting PDCP entity requests
     * providing the down link delivery status report when the NR PDCP
     * PDU with this sequence number has been successfully delivered",
     * "Field length: 3 octets". */
    uint32_t dl_report_pdcp_sn;  /* 24-bit, when report_delivered      */
};

/* DL Data Delivery Status fields. TS 38.425 5.5.2.2: the frame "is
 * defined to transfer feedback to allow the receiving node (i.e. the
 * node that hosts the PDCP entity) to control the downlink user data
 * flow via the sending node". Including the
 * conditional/variable-length report IEs. */
struct nru_dl_delivery_status {
    uint8_t  pdu_type;            /* = 1 */
    /* Octet 1 indicators, bits 3..0 of Figure 5.5.2.2-1. */
    uint8_t  highest_transmitted_pdcp_sn_ind;  /* bit 3 (§5.5.3.20) */
    uint8_t  highest_delivered_pdcp_sn_ind;    /* bit 2 (§5.5.3.18) */
    uint8_t  final_frame_ind;                  /* bit 1 (§5.5.3.14) */
    uint8_t  lost_packet_report;               /* bit 0 (§5.5.3.13) */
    /* Octet 2 indicators. Figure 5.5.2.2-1 orders them Spare(7),
     * Feedback Delay Ind.(6), NR-U SN Ind.(5), Delivered NR PDCP SN
     * Range Ind(4), Data rate Ind.(3), Retransmitted NR PDCP SN
     * Ind(2), Delivered Retransmitted NR PDCP SN Ind(1), Cause
     * Report(0). Bits 7..4 are left at 0 by this codec, so the IEs
     * they gate are not emitted; bit 7 must stay 0 because
     * TS 38.425 5.5.3.2: "The spare field is set to "0" by the sender
     * and should not be interpreted by the receiver." */
    uint8_t  highest_retransmitted_pdcp_sn_ind;         /* bit 2 (§5.5.3.31) */
    uint8_t  highest_delivered_retransmitted_pdcp_sn_ind; /* bit 1 (§5.5.3.30) */
    uint8_t  cause_report;                              /* bit 0 (§5.5.3.22) */
    uint8_t  data_rate_ind;                             /* bit 3 (§5.5.3.34) */
    /* Mandatory. */
    uint32_t desired_buffer_size_for_drb; /* 32-bit, bytes */
    /* Conditional IEs, in the order Figure 5.5.2.2-1 draws them.
     * Absence shifts what follows -- TS 38.425 5.5.2.2: "The Figure
     * shows an example of how a frame is structured when all optional
     * IEs (i.e. those whose presence is indicated by an associated
     * flag) are present. Absence of such an IE changes the position of
     * all subsequent IEs on octet level." */
    uint32_t desired_data_rate;             /* 32-bit, when data_rate_ind */
    uint8_t  num_lost_ranges;               /* when lost_packet_report    */
    struct nru_lost_range lost_ranges[NRU_MAX_LOST_RANGES];
    uint32_t highest_delivered_pdcp_sn;     /* 18-bit, when delivered_ind */
    uint32_t highest_transmitted_pdcp_sn;   /* 18-bit, when transmitted_ind */
    uint8_t  cause_value;                   /* when cause_report          */
    uint32_t highest_delivered_retransmitted_pdcp_sn; /* 18-bit */
    uint32_t highest_retransmitted_pdcp_sn;           /* 18-bit */
};

/* Local TS 38.425 V19.1.0 clause 5.5.1: "The total size of the frame
 * shall not exceed 1018 octets". This is a protocol limit, not local
 * deployment policy. Encoders must also reject any IE combination that
 * does not fit it. */
#define NRU_MAX_FRAME 1018u

/* Encode a DL USER DATA frame: the two flag octets, the NR-U Sequence
 * Number, then each conditional IE its flag announces, then padding.
 *
 * TS 38.425 5.5.3.24: "The padding is included at the end of the frame
 * to ensure that the NR user plane protocol PDU length (including
 * padding and the Future Extension) is (n*4 2) octets, where n is a
 * positive integer." Both encoders honour that, so a frame whose IEs
 * come to 5 octets is emitted as 6. Returns 0 and *out_len. */
int nru_encode_dl_user_data(const struct nru_dl_user_data *in,
                            uint8_t *out, uint32_t out_size,
                            uint32_t *out_len);

/* Decode a DL User Data frame, including the discard-block tail. */
int nru_decode_dl_user_data(const uint8_t *buf, uint32_t buf_len,
                            struct nru_dl_user_data *out);

/* Encode a DL Data Delivery Status frame: the flag octets + mandatory
 * buffer size + every indicated conditional/variable IE, in the order
 * of Figure 5.5.2.2-1, then padding. Returns 0 and *out_len. */
int nru_encode_dl_delivery_status(const struct nru_dl_delivery_status *in,
                                  uint8_t *out, uint32_t out_size,
                                  uint32_t *out_len);

/* Decode a DL Data Delivery Status frame. Returns 0 on success. */
int nru_decode_dl_delivery_status(const uint8_t *buf, uint32_t buf_len,
                                  struct nru_dl_delivery_status *out);

#ifdef __cplusplus
}
#endif

#endif /* GNB_NRU_H */
