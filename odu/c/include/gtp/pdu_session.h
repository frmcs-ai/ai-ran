/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdu_session.h — PDU Session Container (TS 38.415 v19.1.0).
 *
 * The N3 interface (gNB ↔ UPF) carries GTP-U with an extension
 * header of type 0x85 whose content is a PDU Session Information
 * frame. Figures 5.5.2.1-1 and 5.5.2.2-1 number the bits of an octet
 * 7 (most significant, leftmost) down to 0:
 *
 *   PDU Type 0 (DL PDU SESSION INFORMATION) — UPF→gNB on DL.
 *     Octet 1: PDU Type(7-4, =0) | QMP(3) | SNP(2) | MSNP(1) | Spare(0)
 *     Octet 2: PPP(7) | RQI(6) | QoS Flow Identifier(5-0)
 *
 *   PDU Type 1 (UL PDU SESSION INFORMATION) — gNB→UPF on UL.
 *     Octet 1: PDU Type(7-4, =1) | QMP(3) | DL Delay Ind.(2)
 *              | UL Delay Ind.(1) | SNP(0)
 *     Octet 2: N3/N9 Delay Ind.(7) | New IE Flag(6)
 *              | QoS Flow Identifier(5-0)
 *
 * Every one of those flags announces a further field, so this codec
 * emits only the two mandatory octets and leaves the announcing flags
 * clear. An encode that sets one it cannot follow with the field it
 * promises is refused rather than put a malformed container on the
 * wire.
 *
 * Two octets is already a legal frame length -- TS 38.415 5.5.3.5:
 * "The padding is included at the end of the frame to ensure that the
 * PDU Session user plane protocol PDU length (including padding and
 * the future extension) is (n*4 2) octets, where n is a positive
 * integer" -- n=1 gives 2. Inside the GTP-U extension header frame
 * (1 octet of length-in-4-octet-units + content + 1 octet
 * next-extension-type) that is exactly 4 octets, so nothing is added.
 */
#ifndef GNB_PDU_SESSION_H
#define GNB_PDU_SESSION_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

/* The GTP-U extension header type that carries this container. The
 * codepoint is "1000 0101" in TS 29.281 Figure 5.2.1-3 "Definition of
 * Extension Header Type", i.e. 0x85 -- a wire codepoint, not a choice.
 * (There is no "Table 5.2.1-1" in TS 29.281; the earlier citation here
 * named one.) TS 29.281 5.2.2.7: "The PDU Session Container has a
 * variable length and its content is specified in 3GPP TS 38.415
 * [31]." */
#define GTP_EXT_PDU_SESSION_CONTAINER 0x85u

#define PDU_SESS_PDU_TYPE_DL 0u
/* TS 38.415 5.5.2.1 "DL PDU SESSION INFORMATION (PDU
 * Type 0)" and 5.5.2.2 "UL PDU SESSION INFORMATION
 * (PDU Type 1)" -- the numbering is the clause's. */
#define PDU_SESS_PDU_TYPE_UL 1u

struct pdu_session_info {
    uint8_t pdu_type;     /* 0=DL, 1=UL */
    uint8_t qfi;          /* 6-bit QoS Flow Identifier */
    uint8_t rqi;          /* DL only — Reflective QoS Indicator */
    /* Each of the three below announces a field this codec does not
     * emit, so setting one is rejected by pdu_session_encode_ext.
     * TS 38.415 5.5.3.6 (PPP): "This parameter indicates the presence
     * of the Paging Policy Indicator (PPI)"; TS 38.415 5.5.3.17 (SNP):
     * "This parameter indicates the presence of the DL QFI Sequence
     * Number in the DL PDU Session Information frame or the presence
     * of the UL QFI Sequence Number in the UL PDU Session Information
     * frame"; TS 38.415 5.5.3.8 (QMP) "also indicates the presence of
     * the DL Sending Time Stamp in the DL PDU Session Information
     * frame". */
    uint8_t ppp;          /* DL only — Paging Policy Presence */
    uint8_t qmp;          /* QoS Monitoring Packet */
    uint8_t snp;          /* Sequence Number Presence */
};

/* Encode the 4-octet extension-header block (length | payload(2) |
 * next_type=0). Writes 4 bytes at `out`; returns 0 on success,
 * -ENOTSUP when a flag whose field is not modelled is set. */
int pdu_session_encode_ext(const struct pdu_session_info *info,
                           uint8_t out[4]);

/* Decode a 4-octet extension block. Returns 0 on success. */
int pdu_session_decode_ext(const uint8_t in[4],
                           struct pdu_session_info *info);

/* Decode just the container content — the frame that starts at the
 * PDU Type nibble, `len` octets long. This is the form the extension
 * header actually carries, and unlike pdu_session_decode_ext it
 * accepts a container longer than one 4-octet unit: a peer that adds
 * the optional time stamps or sequence numbers still yields its PDU
 * Type, QFI and (on DL) RQI. Returns 0 on success. */
int pdu_session_decode_content(const uint8_t *content, uint32_t len,
                               struct pdu_session_info *info);

/* Encode the extension chain starting from out[0]: writes the 4-octet
 * extension block. Returns the byte count written (always 4). */
uint32_t pdu_session_encode(const struct pdu_session_info *info,
                            uint8_t *out, uint32_t out_size);

#ifdef __cplusplus
}
#endif

#endif /* GNB_PDU_SESSION_H */
