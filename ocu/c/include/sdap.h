/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * sdap.h — SDAP codec + entity API (TS 37.324 v19.0.0 R19).
 *
 * §6.2.2 Data PDU formats:
 *   §6.2.2.1 Data PDU without SDAP header — body only (fig 6.2.2.1-1).
 *   §6.2.2.2 DL Data PDU with header     — RDI(1)|RQI(1)|QFI(6) + data.
 *   §6.2.2.3 UL Data PDU with header     — D/C(1)|R(1)|QFI(6) + data.
 *   §6.2.2.4 SL Data PDU unicast header  — D/C(1)|R(1)|PQFI(6) + data.
 *   §6.2.3   End-Marker Control PDU      — D/C(1)|R(1)|QFI/PQFI(6).
 *
 * §6.3 field widths and meanings, each quoted from its own clause:
 *   TS 37.324 6.3.3 D/C, "Length: 1 bit" — "The D/C bit indicates
 *     whether the SDAP PDU is an SDAP Data PDU or an SDAP Control
 *     PDU"; 0 = Control PDU, 1 = Data PDU.
 *   TS 37.324 6.3.4 QFI, "Length: 6 bits" — "The QFI field indicates
 *     the ID of the QoS flow (TS 23.501 [4]) to which the SDAP PDU
 *     belongs."
 *   TS 37.324 6.3.5 R — "Reserved. In this version of the
 *     specification reserved bits shall be set to 0. Reserved bits
 *     shall be ignored by the receiver."
 *   TS 37.324 6.3.6 RQI — "The RQI bit indicates whether NAS should be
 *     informed of the updated of SDF to QoS flow mapping rules";
 *     1 = "To inform NAS that RQI bit is set to 1."
 *   TS 37.324 6.3.7 RDI — "The RDI bit indicates whether QoS flow to
 *     DRB mapping rule should be updated"; 1 = "To store QoS flow to
 *     DRB mapping rule."
 *   TS 37.324 6.3.8 PQFI, "Length: 6 bits" — "The PQFI field indicates
 *     the ID of the PC5 QoS flow (as specified in TS 24.587[6]) to
 *     which the SDAP PDU belongs."
 *
 * Bit ORDER within the octet comes from the figures of §6.2.2 and
 * §6.2.3. Those are drawings: they do not survive text extraction from
 * the PDF, so the order below is NOT re-derivable from the corpus held
 * here and has not been re-verified against it. What §6.3.1 does fix
 * is which end is which -- TS 37.324 6.3.1: "the left most bit is the
 * first and most significant bit and the right most bit is the last
 * and least significant bit."
 */
#ifndef GNB_SDAP_H
#define GNB_SDAP_H

#include <stdint.h>

/* An SDAP header, where one is present at all, is a single octet in
 * every one of the §6.2.2/§6.2.3 formats: one flag pair plus a 6-bit
 * flow identifier. TS 37.324 6.2.1: "A SDAP PDU is a bit string that
 * is byte aligned (i.e. multiple of 8 bits) in length." */
#define SDAP_HEADER_LEN 1u
/* Not a cap of ours. TS 37.324 6.3.4 gives the QFI field "Length: 6
 * bits", and "The QFI field indicates the ID of the QoS flow
 * (TS 23.501 [4]) to which the SDAP PDU belongs" — so 0x3F is the
 * whole space. §6.3.8 gives PQFI the same width. */
#define SDAP_QFI_MAX    0x3Fu

/* Checked-in TS 38.331 v19.3.0 NR-RRC-Definitions ASN.1 defines
 * `maxDRB INTEGER ::= 29` and uses maxDRB for DRB-ToAddModList. This is
 * the standardized radio-bearer ceiling, not deployment policy. */
#define SDAP_MAX_DRBS_PER_SESSION 29u

int sdap_set_max_drbs_per_session(uint32_t max_drbs);
uint32_t sdap_max_drbs_per_session(void);

/* ─── §6.2 codec — explicit kind enumeration per figure. ─────────── */

enum sdap_pdu_kind {
    SDAP_PDU_NO_HEADER     = 0, /* §6.2.2.1 (no hdr, opaque body)   */
    SDAP_PDU_DL_WITH_HDR   = 1, /* §6.2.2.2 RDI|RQI|QFI|data        */
    SDAP_PDU_UL_WITH_HDR   = 2, /* §6.2.2.3 D/C|R|QFI|data          */
    SDAP_PDU_SL_WITH_HDR   = 3, /* §6.2.2.4 D/C|R|PQFI|data         */
    SDAP_PDU_END_MARKER    = 4, /* §6.2.3   D/C=0|R|QFI/PQFI        */
};

/* ─── Individual encoders ─────────────────────────────────────────── */

/* §6.2.2.1 no-header: out == data; *out_len = data_len. Trivial
 * identity, provided for API symmetry. */
int sdap_no_header_encode(const uint8_t *data, uint32_t data_len,
                          uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §6.2.2.2 DL Data PDU with header. */
int sdap_dl_encode(uint8_t qfi, int rdi, int rqi,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §6.2.2.3 UL Data PDU with header. D/C is always 1 for Data PDUs. */
int sdap_ul_encode(uint8_t qfi,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §6.2.2.4 SL Data PDU unicast with header. D/C=1 for Data PDUs. */
int sdap_sl_encode(uint8_t pqfi,
                   const uint8_t *data, uint32_t data_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len);

/* §6.2.3 End-Marker Control PDU (D/C=0). QFI or PQFI (caller selects). */
int sdap_endmarker_encode(uint8_t qfi_or_pqfi,
                          uint8_t *out, uint32_t cap, uint32_t *out_len);

/* ─── Decoders ───────────────────────────────────────────────────── */

/* §6.2.2.2 DL decode. Sets *rdi, *rqi, *qfi and zero-copy *data_out. */
int sdap_dl_decode(const uint8_t *pdu, uint32_t len,
                   int *rdi, int *rqi, uint8_t *qfi,
                   const uint8_t **data_out, uint32_t *data_len);

/* §6.2.2.3 UL Data PDU decode. *dc = 1. */
int sdap_ul_decode_data(const uint8_t *pdu, uint32_t len,
                        uint8_t *qfi,
                        const uint8_t **data_out, uint32_t *data_len);

/* §6.2.2.4 SL unicast decode. *dc = 1. */
int sdap_sl_decode_data(const uint8_t *pdu, uint32_t len,
                        uint8_t *pqfi,
                        const uint8_t **data_out, uint32_t *data_len);

/* §6.2.2.3/§6.2.2.4/§6.2.3 combined decode. Routes by D/C:
 *  *dc = 1 → Data PDU (UL or SL, caller already knows from bearer
 *            config); *qfi holds QFI (UL) or PQFI (SL).
 *  *dc = 0 → End-Marker control PDU; *qfi holds QFI/PQFI. */
int sdap_ul_decode(const uint8_t *pdu, uint32_t pdu_len,
                   int *dc, uint8_t *qfi,
                   const uint8_t **data_out, uint32_t *data_len);

/* ─── §5 entity API (§5.1 lifecycle + §5.2 data transfer +
 *       §5.3/§5.5 mapping + §5.4 RQI) ─────────────────────────── */

/* Per-DRB configuration provided by RRC. The two header switches are
 * separate because SDAP-Config has two -- TS 38.331, sdap-HeaderDL:
 * "Indicates whether or not a SDAP header is present for DL data on
 * this DRB. The field cannot be changed after a DRB is established."
 * and sdap-HeaderUL: "Indicates whether or not a SDAP header is
 * present for UL data on this DRB. The field cannot be changed after a
 * DRB is established. The network sets this field to present if the
 * field defaultDRB is set to true."
 *
 * An SL-DRB has ONE such switch (sl-SDAP-Header), so for a sidelink
 * entity the two fields below describe the same flag and the entity
 * treats either as "present" — see sl_hdr_present in sdap_entity.c. */
struct sdap_drb_cfg {
    uint8_t drb_id;             /* 1..maxDRB                            */
    uint8_t dl_sdap_header;     /* §5.2.2 DL SDAP header configured    */
    uint8_t ul_sdap_header;     /* §5.2.1 UL SDAP header configured    */
    uint8_t default_drb;        /* §5.2.1 "default DRB"                */
};

/* Entity configuration. */
struct sdap_config {
    uint32_t pdu_session_id;    /* Unique key for the entity            */
    /* Runtime policy may select a lower capacity than standardized maxDRB. */
    uint8_t  n_drbs;
    struct sdap_drb_cfg drbs[SDAP_MAX_DRBS_PER_SESSION];

    /* Sidelink: set when entity handles PC5 traffic. */
    uint8_t  sidelink;
    /* Groupcast/broadcast sidelink. TS 37.324 6.2.1: "For groupcast and
     * broadcast of NR sidelink communication, only SDAP data PDU
     * without SDAP header is supported." */
    uint8_t  sidelink_groupcast;
};

struct sdap_entity;

/* §5.4 RQI NAS indication callback. Invoked from sdap_dl_rx when RQI=1. */
typedef void (*sdap_rqi_cb)(void *user, uint8_t qfi);

/* §5.1.1 establish. */
struct sdap_entity *sdap_entity_establish(const struct sdap_config *cfg,
                                          sdap_rqi_cb cb, void *cb_user);

/* §5.1.2 release. */
void sdap_entity_release(struct sdap_entity *e);

/* §5.3.1 configure UL QoS→DRB mapping rule. Triggers an end-marker
 * PDU on the previously-mapped DRB (or default DRB). Returns the
 * end-marker PDU in `endm_out`/`endm_out_len` when one was produced,
 * or *endm_out_len=0 if no end-marker was needed. */
int sdap_set_ul_mapping(struct sdap_entity *e, uint8_t qfi, uint8_t drb_id,
                        uint8_t *endm_out, uint32_t endm_cap,
                        uint32_t *endm_out_len);

/* §5.3.1 release a UL mapping rule. */
int sdap_release_ul_mapping(struct sdap_entity *e, uint8_t qfi);

/* §5.3.3 release a DRB — removes all mappings that used it. */
int sdap_release_drb(struct sdap_entity *e, uint8_t drb_id);

/* §5.5.1 configure PC5 QoS flow → SL-DRB mapping rule. Unicast-only.
 * Emits an end-marker control PDU on the previously-mapped SL-DRB
 * (or the default SL-DRB if none was mapped) per spec. */
int sdap_set_sl_mapping(struct sdap_entity *e, uint8_t pqfi, uint8_t sl_drb_id,
                        uint8_t *endm_out, uint32_t endm_cap,
                        uint32_t *endm_out_len, uint8_t *endm_drb_out);

/* §5.5.1 release a PC5 mapping rule. */
int sdap_release_sl_mapping(struct sdap_entity *e, uint8_t pqfi);

/* §5.5.2 release an SL-DRB — removes all PC5 mappings that used it. */
int sdap_release_sl_drb(struct sdap_entity *e, uint8_t sl_drb_id);

/* §5.2.1 UL TX: SDAP SDU from upper layer (for a QoS flow) → SDAP PDU.
 * Returns the mapped DRB id via *drb_id_out and the encoded PDU in
 * `out`. */
int sdap_tx_ul_sdu(struct sdap_entity *e, uint8_t qfi,
                   const uint8_t *sdu, uint32_t sdu_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len,
                   uint8_t *drb_id_out);

/* §5.2.2 DL RX: SDAP PDU from lower layer on `drb_id` → SDU to upper
 * layer. Performs reflective mapping (§5.3.2) when RDI=1, RQI
 * forwarding (§5.4) when RQI=1, and MRB path (§5.2.2 first bullet).
 *
 * On §5.3.2 reflective change, an end-marker PDU is emitted on the
 * previously-mapped DRB (when that DRB has UL SDAP header configured)
 * per §5.3.2 bullets. The caller provides endm_out/endm_cap and
 * observes *endm_out_len > 0 (+ *endm_drb_out = target DRB) when one
 * was produced. Pass NULL endm_out to skip the emission. */
int sdap_rx_dl_pdu(struct sdap_entity *e, uint8_t drb_id, int is_mrb,
                   const uint8_t *pdu, uint32_t len,
                   const uint8_t **sdu_out, uint32_t *sdu_len,
                   uint8_t *endm_out, uint32_t endm_cap,
                   uint32_t *endm_out_len, uint8_t *endm_drb_out);

/* §5.2.3 SL TX — PC5 flow → SL-DRB. Resolves via the stored PC5
 * mapping rule (§5.5), falling back to `default_sl_drb_id` when no
 * rule is stored. Pass 0 for default_sl_drb_id to require an explicit
 * rule (returns -ENOENT otherwise). Reports the resolved SL-DRB via
 * *sl_drb_id_out. */
int sdap_tx_sl_sdu(struct sdap_entity *e, uint8_t pqfi,
                   uint8_t default_sl_drb_id,
                   const uint8_t *sdu, uint32_t sdu_len,
                   uint8_t *out, uint32_t cap, uint32_t *out_len,
                   uint8_t *sl_drb_id_out);

/* §5.2.4 SL RX. When the SL-DRB has SDAP header configured, *pqfi_out
 * receives the decoded PQFI (§6.2.2.4); otherwise 0. */
int sdap_rx_sl_pdu(struct sdap_entity *e, uint8_t sl_drb_id,
                   const uint8_t *pdu, uint32_t len,
                   const uint8_t **sdu_out, uint32_t *sdu_len,
                   uint8_t *pqfi_out);

/* Diagnostics — look up the currently-mapped DRB for a QoS flow.
 * Returns 0 and writes *drb_id if mapped; -ENOENT otherwise. */
int sdap_lookup_ul_mapping(const struct sdap_entity *e, uint8_t qfi,
                           uint8_t *drb_id_out);

/* Look up the DL-observed reflective mapping (§5.3.2). Returns 0 and
 * fills *drb_id_out when a DL packet with RDI=1 has been received for
 * this QFI, -ENOENT otherwise. */
int sdap_lookup_reflective(const struct sdap_entity *e, uint8_t qfi,
                           uint8_t *drb_id_out);

/* Snapshot of all learned reflective mappings — used by OAM/PM.
 * `out_qfi` / `out_drb` are caller-supplied arrays of at least 64
 * entries; *out_count is set to the number of valid pairs returned. */
int sdap_reflective_snapshot(const struct sdap_entity *e,
                             uint8_t *out_qfi, uint8_t *out_drb,
                             uint32_t cap, uint32_t *out_count);

#endif /* GNB_SDAP_H */
