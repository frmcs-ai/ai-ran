/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * pdcp_entity.c — TS 38.323 v19.1.0 R19 entity.
 *
 * Procedures implemented here:
 *   §5.1.1  establish      §5.1.2  re-establish
 *   §5.1.3  release        §5.1.4  suspend
 *   §5.1.5  reconfigure    §5.2.1  TX operation
 *   §5.2.2  RX operation   §5.3    SDU discard
 *   §5.4    status report  §5.5    data recovery
 *   §5.6    data volume    §5.10   invalid PDU
 *   §5.11   duplication    §5.15   delay-reporting data volume
 *   §5.16   SN gap report  §5.17   remaining-time → RLC trigger
 *
 * Crypto (§5.7 ROHC/§5.8 cipher/§5.9 integrity/§5.12 EHC/§5.14 UDC)
 * hook into this module; the entity owns the complete TX/RX state machine.
 */
#include "pdcp/pdcp_entity.h"
#include "pdcp/pdcp_codec.h"
#include "pdcp/pdcp_rohc.h"
#include "pdcp/pdcp_udc.h"

#include <errno.h>
#include <stdlib.h>
#include <string.h>

#include <openssl/evp.h>
#include <openssl/params.h>

static uint32_t g_pdcp_tx_slots;
static uint32_t g_pdcp_rx_slots;
static uint32_t g_pdcp_control_bitmap_bytes;
static uint32_t g_pdcp_max_sdu_bytes;
static uint32_t g_pdcp_codec_scratch_overhead_bytes;

int pdcp_entity_set_storage_policy(uint32_t tx_slots, uint32_t rx_slots,
                                   uint32_t control_bitmap_bytes,
                                   uint32_t max_sdu_bytes,
                                   uint32_t codec_scratch_overhead_bytes) {
    if (tx_slots == 0u || rx_slots == 0u || control_bitmap_bytes == 0u ||
        max_sdu_bytes == 0u ||
        max_sdu_bytes > PDCP_MAX_SUPPORTED_SDU_BYTES ||
        codec_scratch_overhead_bytes == 0u ||
        codec_scratch_overhead_bytes > UINT32_MAX - max_sdu_bytes)
        return -EINVAL;
    g_pdcp_tx_slots = tx_slots;
    g_pdcp_rx_slots = rx_slots;
    g_pdcp_control_bitmap_bytes = control_bitmap_bytes;
    g_pdcp_max_sdu_bytes = max_sdu_bytes;
    g_pdcp_codec_scratch_overhead_bytes = codec_scratch_overhead_bytes;
    return 0;
}
/* TS 38.323 v19.1.0 clause 4.3.1: "The maximum supported size of a
 * PDCP SDU is 9000 bytes." This aliases the named protocol limit from
 * the public entity API; deployment policy may configure a smaller
 * accepted SDU at the CU-UP boundary. */
#define PDCP_SDU_MAX   PDCP_MAX_SUPPORTED_SDU_BYTES
/* TS 37.324 clauses 6.2.2 and 6.2.3 encode every present SDAP header in
 * one octet. This is a wire-format size, not a storage policy. */
#define PDCP_SDAP_HEADER_BYTES 1u

struct pdcp_tx_slot {
    uint8_t  used;
    uint8_t  delivered;          /* ACK'd by status report / discarded  */
    uint8_t  submitted_to_rlc;   /* §5.3 / §5.17 gate                   */
    uint8_t  low_importance;     /* §5.2.1 PSI low-importance SDU       */
    uint8_t  delay_critical;     /* §5.15 delay-critical flag           */
    uint8_t  dsr_tier;           /* §5.15 DSR tier 0..8                 */
    uint32_t count;              /* COUNT = (HFN<<SN_LEN)|SN            */
    uint32_t sdu_len;
    uint32_t pdu_len;            /* encoded Data PDU length             */
    uint64_t discard_deadline_ms;/* 0 = no timer                        */
    uint8_t  has_pdu_set;        /* SDU carries a PDU Set identity      */
    uint32_t pdu_set_id;         /* §5.2.1 PDU Set (from SDAP/upper)    */
    uint8_t  sdu[PDCP_SDU_MAX];
    uint8_t *pdu;
    uint32_t pdu_capacity;
};

struct pdcp_rx_slot {
    uint8_t  used;
    /* Already handed to upper layers under §5.2.2.1's outOfOrderDelivery
     * bullet. The slot stays in the buffer so RX_DELIV, the duplicate
     * test and t-Reordering keep seeing this COUNT as received, but no
     * later in-order pass delivers it a second time. */
    uint8_t  delivered;
    uint32_t count;
    uint32_t sdu_len;
    uint8_t  sdu[PDCP_SDU_MAX];
};

struct pdcp_entity {
    struct pdcp_config cfg;

    /* §7.1 state variables. */
    uint32_t tx_next;
    uint32_t rx_next;
    uint32_t rx_deliv;
    uint32_t rx_reord;

    /* §7.3 timers. */
    int      tr_running;          /* t-Reordering */
    uint64_t tr_deadline_ms;

    uint8_t  duplication_active;  /* §5.11 */

    /* §5.4.1 auto-trigger flag — set by reestablish / data recovery /
     * UL data switching; consumed by pdcp_rx_status_triggered(). */
    uint8_t  status_trigger_pending;

    /* §5.13 uplink data switching request bit — caller sets/clears. */
    uint8_t  ul_data_switching;

    /* §5.16 SN gap report auto-trigger: set when TX-side discards
     * SDUs (discardTimer / PSI expiry). Caller queries via
     * pdcp_sn_gap_triggered(). */
    uint8_t  sn_gap_trigger_pending;
    uint8_t  sn_gap_have_report;     /* a report has actually been compiled */
    uint32_t sn_gap_first_discard;   /* FDC field for next report */
    uint8_t *sn_gap_bitmap;
    uint32_t sn_gap_bitmap_capacity;
    uint32_t sn_gap_bitmap_len;

    /* §5.16.2 receive side: the COUNTs a peer's SN gap report told us
     * were discarded and will never arrive. §5.2.2.1 and §5.2.2.2 both
     * say the consecutive run they deliver from "include COUNT value(s)
     * of both the stored PDCP SDU(s) and PDCP SDU(s) which are
     * considered as discarded as specified in clause 5.16.2", so
     * RX_DELIV must be able to step over these. */
    uint32_t *rx_discarded;
    uint32_t rx_discarded_n;

    /* §5.2.1 sticky "next submitted SDU is low-importance" flag —
     * consumed by the next pdcp_tx_submit_sdu() call. */
    uint8_t  next_sdu_low_importance;
    uint8_t  next_has_pdu_set;   /* sticky PDU Set id for the next SDU  */
    uint32_t next_pdu_set_id;

    /* §5.12 EHC context — TX: remember whether peer ACK'd FH once so
     * subsequent packets can ship as CH. RX: remember eth_hdr per CID. */
    uint8_t  ehc_tx_ctx_established;
    uint8_t  ehc_rx_ctx_has_hdr;
    uint8_t *ehc_rx_stored_hdr;
    uint32_t ehc_rx_stored_hdr_capacity;
    uint8_t  ehc_rx_stored_hdr_len;

    /* §5.14 UDC DEFLATE engine — allocated when
     * cfg.udc_enabled; byte-continuous compression buffer. */
    struct udc_ctx *udc;

    /* §5.2.3 sidelink ROHC — allocated for SL DRBs;
     * applies to IP SDUs only (sdu_type == PDCP_SDU_IP). */
    struct rohc_compressor   *sl_rohc_c;
    struct rohc_decompressor *sl_rohc_d;

    uint32_t tx_slot_count;
    uint32_t rx_slot_count;
    struct pdcp_tx_slot *tx;
    struct pdcp_rx_slot *rx;
    uint8_t *tx_pdu_storage;
    uint8_t *scratch_storage;
    uint32_t max_sdu_bytes;
    uint32_t scratch_capacity;
};

/* ── §5.8 NEA2 (AES-128-CTR) + §5.9 NIA2 (AES-CMAC-128) inline.
 *
 * Checked-in TS 33.401 v19.2.0 Annex B.1.3 constructs the 128-EEA2
 * counter blocks, and Annex B.2.3 constructs the 128-EIA2 CMAC input:
 *   NEA2 counter block  T = COUNT(32) | BEARER(5) | DIRECTION(1) | 0^26
 *                           | block index(64)
 *   NIA2 message        M = COUNT(32) | BEARER(5) | DIRECTION(1) | 0^26
 *                           | MESSAGE, with MAC-I equal to the most
 *                           significant 32 CMAC output bits.
 *
 * The input parameters themselves ARE fixed locally. TS 33.501 D.2.1.1:
 * "The input parameters to the ciphering algorithm are a 128-bit cipher
 * key named KEY, a 32-bit COUNT, a 5-bit bearer identity BEARER, the
 * 1-bit direction of the transmission i.e. DIRECTION, and the length of
 * the keystream required i.e. LENGTH. The DIRECTION bit shall be 0 for
 * uplink and 1 for downlink." D.3.1.1 says the same for integrity.
 */
/* Constant-time 4-byte MAC-I compare — verification must not leak
 * the matching-prefix length via early-exit timing (TS 33.501). */
static int pdcp_mac_eq4(const uint8_t a[4], const uint8_t b[4]) {
    uint8_t diff = 0;
    for (int i = 0; i < 4; i++) diff |= (uint8_t)(a[i] ^ b[i]);
    return diff == 0;
}

/* The BEARER|DIRECTION octet shared by the NEA2 counter block and the
 * NIA2 message prefix. Written once so the DIRECTION polarity is one
 * fact in one place.
 *
 * TS 33.501 D.2.1.1: "The DIRECTION bit shall be 0 for uplink and 1
 * for downlink." Our configuration carries direction_ul (1 = the
 * entity's TRANSMIT flow is uplink), so the on-air DIRECTION bit is its
 * complement, not its copy.
 *
 * DIRECTION is a property of the FLOW, not of the entity: the same
 * entity transmits one flow and receives the opposite one (a gNB entity
 * transmits downlink and receives uplink). Every transmit-side call
 * therefore passes cfg.direction_ul and every receive-side call passes
 * its complement (pdcp_rx_direction_ul). The receive legs used to pass
 * cfg.direction_ul too, so a gNB entity deciphered/verified uplink with
 * DIRECTION = 1: interoperable only with a peer making the same
 * mistake, never with a UE built to D.2.1.1. */
static uint8_t pdcp_sec_octet(uint8_t bearer, uint8_t direction_ul) {
    return (uint8_t)(((bearer & 0x1Fu) << 3) |
                     ((direction_ul ? 0u : 1u) << 2));
}

/* The receive leg's direction flag: the flow this entity receives is the
 * opposite of the one it transmits (TS 33.501 D.2.1.1 / D.3.1.1: the
 * receiver reproduces the transmitter's DIRECTION). */
static uint8_t pdcp_rx_direction_ul(const struct pdcp_config *cfg) {
    return (uint8_t)(cfg->direction_ul ? 0u : 1u);
}
static void pdcp_iv_build(uint8_t iv[16], uint32_t count,
                          uint8_t bearer, uint8_t direction_ul)
{
    iv[0] = (uint8_t)(count >> 24);
    iv[1] = (uint8_t)(count >> 16);
    iv[2] = (uint8_t)(count >> 8);
    iv[3] = (uint8_t)(count);
    iv[4] = pdcp_sec_octet(bearer, direction_ul);
    memset(iv + 5, 0, 11);
}

static int pdcp_nea2_apply(const uint8_t key[16], uint32_t count,
                           uint8_t bearer, uint8_t direction_ul,
                           uint8_t *data, uint32_t data_len)
{
    if (data_len == 0) return 0;
    uint8_t iv[16];
    pdcp_iv_build(iv, count, bearer, direction_ul);
    EVP_CIPHER_CTX *ctx = EVP_CIPHER_CTX_new();
    if (!ctx) return -ENOMEM;
    int rc = 0, outlen = 0, finlen = 0;
    if (EVP_EncryptInit_ex(ctx, EVP_aes_128_ctr(), NULL, key, iv) != 1) {
        rc = -EIO; goto out;
    }
    if (EVP_EncryptUpdate(ctx, data, &outlen, data, (int)data_len) != 1) {
        rc = -EIO; goto out;
    }
    (void)EVP_EncryptFinal_ex(ctx, data + outlen, &finlen);
out:
    EVP_CIPHER_CTX_free(ctx);
    return rc;
}

/* MESSAGE is fed as two consecutive segments (`hdr` then `msg`) so the
 * caller can hand over the PDCP header and the data part without
 * splicing them into one buffer first.
 *
 * TS 38.323 5.9: "The data unit that is integrity protected is the PDU
 * header and the data part of the PDU before ciphering." */
static int pdcp_nia2_mac(const uint8_t key[16], uint32_t count,
                         uint8_t bearer, uint8_t direction_ul,
                         const uint8_t *hdr, uint32_t hdr_len,
                         const uint8_t *msg, uint32_t msg_len,
                         uint8_t mac_i_out[4])
{
    /* Prefix = [COUNT(32) | BEARER(5)|DIRECTION(1)|0^26] — 8 bytes. */
    uint8_t prefix[8];
    prefix[0] = (uint8_t)(count >> 24);
    prefix[1] = (uint8_t)(count >> 16);
    prefix[2] = (uint8_t)(count >> 8);
    prefix[3] = (uint8_t)count;
    prefix[4] = pdcp_sec_octet(bearer, direction_ul);
    prefix[5] = 0; prefix[6] = 0; prefix[7] = 0;

    EVP_MAC *m = EVP_MAC_fetch(NULL, "CMAC", NULL);
    if (!m) return -ENOMEM;
    EVP_MAC_CTX *c = EVP_MAC_CTX_new(m);
    if (!c) { EVP_MAC_free(m); return -ENOMEM; }

    int rc = 0;
    uint8_t mac[16]; size_t mac_len = 0;
    char cipher_name[] = "AES-128-CBC";
    OSSL_PARAM params[] = {
        OSSL_PARAM_construct_utf8_string("cipher", cipher_name, 0),
        OSSL_PARAM_construct_end(),
    };
    if (EVP_MAC_init(c, key, 16, params) != 1)               { rc = -EIO; goto out; }
    if (EVP_MAC_update(c, prefix, sizeof(prefix)) != 1)      { rc = -EIO; goto out; }
    if (hdr_len && EVP_MAC_update(c, hdr, hdr_len) != 1)     { rc = -EIO; goto out; }
    if (msg_len && EVP_MAC_update(c, msg, msg_len) != 1)     { rc = -EIO; goto out; }
    if (EVP_MAC_final(c, mac, &mac_len, sizeof(mac)) != 1)   { rc = -EIO; goto out; }
    /* Checked-in TS 33.401 v19.2.0 Annex B.2.3 selects the most
     * significant 32 bits of the 128-bit CMAC output as MAC-I. */
    memcpy(mac_i_out, mac, 4);
out:
    EVP_MAC_CTX_free(c);
    EVP_MAC_free(m);
    return rc;
}

/* TS 38.323 7.2: "This constant indicates the size of the reordering
 * window." Its value is 2^(pdcp-SN-SizeDL - 1) — half the SN space.
 * (The plain-text rendering of the clause loses the superscript and
 * reads "2[pdcp-SN-SizeDL] - 1"; the SN-space halving is what makes
 * the §5.2.2.1 ±Window_Size HFN test work.) Fixed by the spec, so
 * derived from sn_size here rather than configured. */
static uint32_t pdcp_window_size(enum pdcp_sn_size s) {
    return (s == PDCP_SN12) ? (1u << 11) : (1u << 17);
}
static uint32_t pdcp_sn_mod(enum pdcp_sn_size s) {
    return (s == PDCP_SN12) ? (1u << 12) : (1u << 18);
}

/* Whether the security functions run at all on this bearer.
 *
 * TS 38.323 5.8 closes with "The ciphering and deciphering are not
 * applied to MRBs and sidelink SRB4", and §5.9 with "The integrity
 * protection and verification are not applied to MRBs and sidelink
 * SRB4". Both are unconditional, so this is a property of the bearer,
 * not of cipher_alg/integ_alg — an MRB configured with NEA2 still
 * transmits in the clear and carries no MAC-I.
 *
 * Sidelink SRB4 shares PDCP_RB_SL_DRB + sl_groupcast with the sidelink
 * groupcast/broadcast DRBs, because §6.2.2.4 gives them one PDU format
 * and nothing on the wire separates them; this build carries no
 * sidelink SRB identity to test, so SRB4 is not covered here. */
static int pdcp_security_applies(const struct pdcp_config *c) {
    return c->rb_type != PDCP_RB_MRB;
}

/* Implementation-capability gate, not a protocol identity range. The enum
 * retains all standardized identities for ABI/wire decoding, but this build
 * implements only null security plus the AES algorithms described by the
 * checked-in TS 33.401 v19.2.0 Annex B.1 (128-EEA2) and B.2 (128-EIA2).
 * Reject SNOW-3G/ZUC identities before any PDU can be emitted unprotected. */
static int pdcp_security_algorithms_supported(const struct pdcp_config *c) {
    return c != NULL &&
           (c->cipher_alg == PDCP_NEA0 || c->cipher_alg == PDCP_NEA2) &&
           (c->integ_alg == PDCP_NIA0 || c->integ_alg == PDCP_NIA2);
}

/* §5.8's exception, clamped to what is actually present.
 *
 * TS 38.323 5.8: "The data unit that is ciphered is the MAC-I (see
 * clause 6.3.4) and the data part of the PDCP Data PDU (see clause
 * 6.3.3) except the SDAP header and the SDAP Control PDU if included
 * in the PDCP SDU." cfg.sdap_hdr_len is the caller's statement of how
 * many leading octets of the SDU are SDAP's; this returns that many or
 * the whole SDU, whichever is shorter. */
static uint32_t pdcp_sdap_prefix(const struct pdcp_config *c, uint32_t sdu_len)
{
    uint32_t n = c->sdap_hdr_len;
    return n > sdu_len ? sdu_len : n;
}

/* ─── Lifecycle ───────────────────────────────────────────────────── */

static void pdcp_entity_free_storage(struct pdcp_entity *e) {
    if (!e) return;
    free(e->tx_pdu_storage);
    free(e->scratch_storage);
    free(e->ehc_rx_stored_hdr);
    free(e->tx);
    free(e->rx);
    free(e->rx_discarded);
    free(e->sn_gap_bitmap);
}

static void pdcp_reset_tx_slot(struct pdcp_tx_slot *slot) {
    uint8_t *pdu = slot->pdu;
    uint32_t pdu_capacity = slot->pdu_capacity;
    memset(slot, 0, sizeof(*slot));
    slot->pdu = pdu;
    slot->pdu_capacity = pdu_capacity;
}

static void pdcp_reset_tx_slots(struct pdcp_entity *e) {
    for (uint32_t i = 0; i < e->tx_slot_count; i++)
        pdcp_reset_tx_slot(&e->tx[i]);
}

struct pdcp_entity *pdcp_entity_establish(const struct pdcp_config *cfg) {
    if (!cfg) return NULL;
    if (g_pdcp_tx_slots == 0u || g_pdcp_rx_slots == 0u ||
        g_pdcp_control_bitmap_bytes == 0u || g_pdcp_max_sdu_bytes == 0u ||
        g_pdcp_codec_scratch_overhead_bytes == 0u) return NULL;
    if (cfg->sn_size != PDCP_SN12 && cfg->sn_size != PDCP_SN18) return NULL;
    if (cfg->sdap_hdr_len > PDCP_SDAP_HEADER_BYTES) return NULL;
    if (cfg->ehc_enabled &&
        (cfg->ehc_eth_hdr_len == 0u ||
         cfg->ehc_eth_hdr_len > g_pdcp_codec_scratch_overhead_bytes))
        return NULL;
    if (!pdcp_security_algorithms_supported(cfg)) return NULL;
    struct pdcp_entity *e = (struct pdcp_entity *)calloc(1, sizeof(*e));
    if (!e) return NULL;
    e->cfg = *cfg;
    e->tx_slot_count = g_pdcp_tx_slots;
    e->rx_slot_count = g_pdcp_rx_slots;
    e->max_sdu_bytes = g_pdcp_max_sdu_bytes;
    e->scratch_capacity = g_pdcp_max_sdu_bytes +
                          g_pdcp_codec_scratch_overhead_bytes;
    e->tx = calloc(e->tx_slot_count, sizeof(*e->tx));
    e->rx = calloc(e->rx_slot_count, sizeof(*e->rx));
    e->tx_pdu_storage = calloc(e->tx_slot_count, e->scratch_capacity);
    e->scratch_storage = calloc(3u, e->scratch_capacity);
    e->ehc_rx_stored_hdr = calloc(g_pdcp_codec_scratch_overhead_bytes,
                                  sizeof(*e->ehc_rx_stored_hdr));
    e->ehc_rx_stored_hdr_capacity = g_pdcp_codec_scratch_overhead_bytes;
    e->rx_discarded = calloc(e->rx_slot_count, sizeof(*e->rx_discarded));
    e->sn_gap_bitmap = calloc(g_pdcp_control_bitmap_bytes,
                              sizeof(*e->sn_gap_bitmap));
    e->sn_gap_bitmap_capacity = g_pdcp_control_bitmap_bytes;
    if (!e->tx || !e->rx || !e->tx_pdu_storage || !e->scratch_storage ||
        !e->ehc_rx_stored_hdr || !e->rx_discarded || !e->sn_gap_bitmap) {
        pdcp_entity_free_storage(e);
        free(e);
        return NULL;
    }
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        e->tx[i].pdu = e->tx_pdu_storage +
                       (size_t)i * e->scratch_capacity;
        e->tx[i].pdu_capacity = e->scratch_capacity;
    }
    /* §5.14 UDC engine. */
    if (cfg->udc_enabled) {
        e->udc = udc_ctx_new();
        if (!e->udc) {
            pdcp_entity_free_storage(e);
            free(e);
            return NULL;
        }
    }
    /* Checked-in TS 38.323 clause 5.7 requires ROHC configuration from
     * upper layers; an SL-DRB type alone does not enable a profile. The
     * current config ABI has no validated ROHC profile/CID parameters, so
     * the entity remains explicitly uncompressed. */
    return e;
}

/* §5.1.2 PDCP entity re-establishment — full spec flow.
 *
 * Transmitting side:
 *  - UM DRBs + AM DRBs: reset ROHC uplink / EHC UL / UDC if not
 *    configured with drb-Continue* (spec paragraphs 1-3).
 *  - SRBs + UM DRBs: set TX_NEXT = 0.
 *  - SRBs: discard all stored SDUs + PDUs.
 *  - UM DRBs: for each SDU already associated with a SN but whose PDU
 *    has not been submitted to lower layers, re-submit it in ascending
 *    COUNT order without restarting discardTimer.
 *  - AM DRBs (not suspended): from the first SDU whose PDU delivery
 *    has not been confirmed, retransmit or transmit in ascending COUNT
 *    order — SDUs stay in the TX buffer so the caller's
 *    pdcp_tx_data_recovery() walks them out.
 *
 * Receiving side:
 *  - Process any Data PDUs received from lower layers due to the
 *    re-establishment (handled implicitly by subsequent rx_push calls).
 *  - SRBs: discard all stored SDUs + PDUs.
 *  - SRBs + UM DRBs + UM MRBs: stop t-Reordering, deliver stored SDUs
 *    in order (out in caller-supplied buffer when reestablish is
 *    driven via pdcp_entity_reestablish_drain), reset RX_NEXT + RX_DELIV.
 *  - AM DRBs + AM MRBs Uu: perform header decompression on all stored
 *    PDCP SDUs (ROHC/EHC) if drb-Continue* is not configured.
 *  - Reset ROHC downlink / EHC DL as needed.
 *  - Apply new keys supplied by upper layers (already in cfg). */
void pdcp_entity_reestablish(struct pdcp_entity *e) {
    if (!e) return;
    int is_srb = (e->cfg.rb_type == PDCP_RB_SRB);
    int is_um_drb = (e->cfg.rb_type == PDCP_RB_DRB &&
                    e->cfg.rlc_mode == PDCP_RLC_UM);
    int is_um_mrb = (e->cfg.rb_type == PDCP_RB_MRB &&
                    e->cfg.rlc_mode == PDCP_RLC_UM);

    /* TX side. */
    if (is_srb || is_um_drb) {
        e->tx_next = 0;
    }
    if (is_srb) {
        /* Discard all stored SDUs + PDUs. */
        pdcp_reset_tx_slots(e);
    }
    /* For AM DRBs (not suspended) we keep TX slots in place — a caller
     * invocation of pdcp_tx_data_recovery() walks them out. For UM
     * DRBs the submitted_to_rlc==0 slots stay as "to be submitted"
     * (see §5.1.2 bullet "consider the PDCP SDUs as received from
     * upper layer"). */

    /* RX side. */
    if (is_srb) {
        memset(e->rx, 0, (size_t)e->rx_slot_count * sizeof(*e->rx));
    }
    /* §5.1.2: "for SRBs and UM DRBs, set RX_NEXT and RX_DELIV to the
     * initial value". UM MRBs are NOT in that list — they are covered
     * only by the next bullet, and an AM DRB keeps both. */
    if (is_srb || is_um_drb) {
        e->rx_next = 0;
        e->rx_deliv = 0;
    }
    /* §5.1.2: "for UM MRBs and AM MRBs, set RX_NEXT and RX_DELIV to
     * the initial value if initialRX-DELIV is configured in TS 38.331
     * [3]" — conditional, which is why an MRB without it keeps its
     * state variables rather than being zeroed above. */
    if (e->cfg.rb_type == PDCP_RB_MRB && e->cfg.initial_rx_deliv_configured) {
        e->rx_next  = e->cfg.initial_rx_deliv;
        e->rx_deliv = e->cfg.initial_rx_deliv;
    }
    /* §5.1.2: "for SRBs, UM DRBs and UM MRBs, if t-Reordering is
     * running: stop and reset t-Reordering". AM DRBs and AM MRBs are
     * absent from that list, so their timer keeps running across the
     * re-establishment. */
    if (is_srb || is_um_drb || is_um_mrb) {
        e->tr_running = 0;
    }

    /* §5.1.2: reset the EHC TX context so the next TX emits FH again
     * (unless drb-ContinueEHC-UL keeps the context alive). */
    if (!e->cfg.drb_continue_ehc_ul) {
        e->ehc_tx_ctx_established = 0;
    }
    if (!e->cfg.drb_continue_ehc_dl) {
        e->ehc_rx_ctx_has_hdr = 0;
        e->ehc_rx_stored_hdr_len = 0;
    }

    /* §5.1.2: "for AM DRBs, reset the UDC compression buffer to all
     * zeros and prefill the dictionary if drb-ContinueUDC is not
     * configured in TS 38.331 [3]" — so there IS a continue flag, and
     * it gates the reset. On a UM DRB the clause says nothing about
     * UDC, and §5.14 configures UDC on AM DRBs only, so the reset is
     * scoped to AM DRBs too. */
    if (e->udc && e->cfg.rb_type == PDCP_RB_DRB &&
        e->cfg.rlc_mode == PDCP_RLC_AM && !e->cfg.drb_continue_udc) {
        (void)udc_ctx_reset(e->udc);
    }

    /* §5.4.1 lists the triggers per bearer type. For a Uu bearer,
     * "upper layer requests a PDCP entity re-establishment" appears
     * under AM DRBs and under AM MRBs; the UM DRB list holds only
     * "upper layer requests a uplink data switching", so a UM DRB does
     * not report here. Sidelink: "For AM DRBs in the sidelink, the
     * receiving PDCP entity shall trigger a PDCP status report when:
     * upper layer requests a PDCP entity re-establishment."
     * That sidelink sentence carries no statusReportRequired condition,
     * so it is not gated on one here. */
    if (e->cfg.rlc_mode == PDCP_RLC_AM) {
        if (e->cfg.rb_type == PDCP_RB_SL_DRB) {
            e->status_trigger_pending = 1;
        } else if ((e->cfg.rb_type == PDCP_RB_DRB ||
                    e->cfg.rb_type == PDCP_RB_MRB) &&
                   e->cfg.status_report_required) {
            e->status_trigger_pending = 1;
        }
    }
}

/* Forward-declared; implementation below in the RX section. */
static void rx_drain_all(struct pdcp_entity *e,
                         struct pdcp_delivered_sdu *out, uint32_t cap,
                         uint32_t *n_delivered);

/* §5.1.2 drain variant: caller supplies an out buffer for RX SDUs
 * about to be flushed by the re-establishment.
 *
 * TS 38.323 5.1.2 scopes the delivery narrowly — it is a sub-bullet of
 * "for SRBs, UM DRBs and UM MRBs, if t-Reordering is running", reading
 * "for UM DRBs and UM MRBs, deliver all stored PDCP SDUs to the upper
 * layers in ascending order of associated COUNT values after performing
 * header decompression". An AM DRB gets header decompression of its
 * stored SDUs and nothing else, so its reception buffer must survive;
 * its unacknowledged TX side surfaces via pdcp_tx_data_recovery(). */
void pdcp_entity_reestablish_drain(struct pdcp_entity *e,
                                   struct pdcp_delivered_sdu *out,
                                   uint32_t cap, uint32_t *n_delivered)
{
    if (!e) return;
    if (n_delivered) *n_delivered = 0;
    int is_um_drb = (e->cfg.rb_type == PDCP_RB_DRB &&
                     e->cfg.rlc_mode == PDCP_RLC_UM);
    int is_um_mrb = (e->cfg.rb_type == PDCP_RB_MRB &&
                     e->cfg.rlc_mode == PDCP_RLC_UM);
    if ((is_um_drb || is_um_mrb) && e->tr_running && out && n_delivered) {
        rx_drain_all(e, out, cap, n_delivered);
    }
    pdcp_entity_reestablish(e);
}

void pdcp_entity_release(struct pdcp_entity *e) {
    if (!e) return;
    udc_ctx_free(e->udc);
    rohc_compressor_destroy(e->sl_rohc_c);
    rohc_decompressor_destroy(e->sl_rohc_d);
    pdcp_entity_free_storage(e);
    free(e);
}

/* §5.1.3: "for UM DRBs, AM DRBs, UM MRBs, AM MRBs, deliver the PDCP
 * SDUs stored in the receiving PDCP entity to upper layers in
 * ascending order of associated COUNT values after performing header
 * decompression". Then release. */
void pdcp_entity_release_drain(struct pdcp_entity *e,
                               struct pdcp_delivered_sdu *out,
                               uint32_t cap, uint32_t *n_delivered)
{
    if (!e) return;
    if (n_delivered) *n_delivered = 0;
    int rb_needs_drain =
        (e->cfg.rb_type == PDCP_RB_DRB || e->cfg.rb_type == PDCP_RB_MRB ||
         e->cfg.rb_type == PDCP_RB_SL_DRB);
    if (rb_needs_drain && out && n_delivered) {
        rx_drain_all(e, out, cap, n_delivered);
    }
    /* Route through the plain release: it is the one place that frees
     * the UDC and sidelink-ROHC contexts as well as the entity. */
    pdcp_entity_release(e);
}

/* §5.1.4 suspend.
 *
 * TS 38.323 5.1.4, transmitting side: "set TX_NEXT to the initial
 * value; discard all stored PDCP PDUs". PDUs only — §5.1.2's
 * re-establishment path "for AM DRBs for Uu interface whose PDCP
 * entities were suspended, from the first PDCP SDU for which the
 * successful delivery of the corresponding PDCP Data PDU has not been
 * confirmed by lower layers" retransmits the SDUs a suspend would
 * otherwise have thrown away, so the SDU and its associated COUNT stay.
 *
 * Receiving side: "set RX_NEXT and RX_DELIV to the initial value,
 * except for MRB", and, if t-Reordering is running, stop it and deliver
 * the buffer (see pdcp_entity_suspend_drain). */
static void pdcp_suspend_common(struct pdcp_entity *e) {
    e->tx_next = 0;
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (!e->tx[i].used) continue;
        e->tx[i].pdu_len = 0;
        e->tx[i].submitted_to_rlc = 0;
    }
    e->tr_running = 0;
    if (e->cfg.rb_type != PDCP_RB_MRB) {
        e->rx_next = 0;
        e->rx_deliv = 0;
    }
}

void pdcp_entity_suspend(struct pdcp_entity *e) {
    if (!e) return;
    pdcp_suspend_common(e);
}

void pdcp_entity_suspend_drain(struct pdcp_entity *e,
                               struct pdcp_delivered_sdu *out,
                               uint32_t cap, uint32_t *n_delivered)
{
    if (!e) return;
    if (n_delivered) *n_delivered = 0;
    if (e->tr_running && out && n_delivered) {
        rx_drain_all(e, out, cap, n_delivered);
    }
    pdcp_suspend_common(e);
}

/* §5.1.5 reconfigure (DAPS path). Per NOTE 1, state vars and timers
 * keep running — EXCEPT §5.2.2.3: "When the value of the t-Reordering
 * is reconfigured by upper layers while the t-Reordering is running,
 * the receiving PDCP entity shall: update RX_REORD to RX_NEXT; stop
 * and restart t-Reordering." We apply that when the timer value
 * actually changes while the timer is running. */
int pdcp_entity_reconfigure(struct pdcp_entity *e,
                            const struct pdcp_config *new_cfg)
{
    if (!e || !new_cfg || !pdcp_security_algorithms_supported(new_cfg))
        return -EINVAL;
    if (new_cfg->sdap_hdr_len > PDCP_SDAP_HEADER_BYTES) return -EINVAL;
    if (new_cfg->ehc_enabled &&
        (new_cfg->ehc_eth_hdr_len == 0u ||
         new_cfg->ehc_eth_hdr_len > e->ehc_rx_stored_hdr_capacity))
        return -EINVAL;
    uint64_t old_tr = e->cfg.t_reordering_ms;
    /* This API has no caller clock value with which to perform the exact
     * TS 38.323 clause 5.2.2.3 stop-and-restart operation. Reject that
     * live-timer change instead of inventing a deadline from stale state. */
    if (e->tr_running && old_tr != new_cfg->t_reordering_ms)
        return -ENOTSUP;
    e->cfg = *new_cfg;
    return 0;
}

/* ─── COUNT computation (§5.2.2.1) ────────────────────────────────── */

static uint32_t hfn_of(uint32_t count, enum pdcp_sn_size s) {
    return count >> (s == PDCP_SN12 ? 12 : 18);
}
static uint32_t sn_of(uint32_t count, enum pdcp_sn_size s) {
    return count & (pdcp_sn_mod(s) - 1u);
}
static uint32_t compose_count(uint32_t hfn, uint32_t sn,
                              enum pdcp_sn_size s)
{
    return (hfn << (s == PDCP_SN12 ? 12 : 18)) | (sn & (pdcp_sn_mod(s) - 1u));
}

/* §5.2.2.1 determination of RCVD_COUNT:
 *   "if RCVD_SN < SN(RX_DELIV) - Window_Size: RCVD_HFN = HFN(RX_DELIV)
 *    + 1. else if RCVD_SN >= SN(RX_DELIV) + Window_Size: RCVD_HFN =
 *    HFN(RX_DELIV) - 1. else: RCVD_HFN = HFN(RX_DELIV); RCVD_COUNT =
 *    [RCVD_HFN, RCVD_SN]."
 *
 * Returns 0 and leaves *out untouched when the HFN-1 branch is taken
 * at HFN(RX_DELIV) = 0. There is no COUNT below zero — §6.3.5 NOTE:
 * "COUNT does not wrap around" — and letting the subtraction wrap would
 * hand back a COUNT near 2^32 that the "if RCVD_COUNT < RX_DELIV"
 * discard cannot catch, so a single stale SN would push RX_NEXT to the
 * top of the space and stall the entity forever. The caller discards. */
static int rcvd_count(const struct pdcp_entity *e, uint32_t rcvd_sn,
                      uint32_t *out)
{
    uint32_t w   = pdcp_window_size(e->cfg.sn_size);
    uint32_t hfn_deliv = hfn_of(e->rx_deliv, e->cfg.sn_size);
    uint32_t sn_deliv  = sn_of (e->rx_deliv, e->cfg.sn_size);
    uint32_t rcvd_hfn;

    if ((int32_t)(rcvd_sn) <  (int32_t)sn_deliv - (int32_t)w) {
        rcvd_hfn = hfn_deliv + 1u;
    } else if ((int32_t)rcvd_sn >= (int32_t)sn_deliv + (int32_t)w) {
        if (hfn_deliv == 0u) return 0;
        rcvd_hfn = hfn_deliv - 1u;
    } else {
        rcvd_hfn = hfn_deliv;
    }
    *out = compose_count(rcvd_hfn, rcvd_sn, e->cfg.sn_size);
    return 1;
}

/* ─── TX helpers ──────────────────────────────────────────────────── */

/* Two tx slots belong to the same PDU Set when both carry an explicit
 * PDU Set identity and it matches (TS 38.323 §5.2.1, XR PDU Set
 * handling). When a slot has no PDU Set marking, PDU-Set discard falls
 * back to the discard-deadline grouping (SDUs submitted together under
 * one discard timer).
 *
 * TS 38.323 5.2.1: "At reception of a PDCP SDU from upper layers, the
 * transmitting PDCP entity shall" start the discard timer that the
 * fallback grouping keys on. The set identity itself is not carried on
 * the PDCP wire; it reaches us from the upper layer. */
static int pdcp_same_pdu_set(const struct pdcp_tx_slot *a,
                             const struct pdcp_tx_slot *b) {
    if (a->has_pdu_set && b->has_pdu_set) return a->pdu_set_id == b->pdu_set_id;
    if (a->has_pdu_set || b->has_pdu_set) return 0;
    return a->discard_deadline_ms == b->discard_deadline_ms;
}

/* Discard every tx slot in the same PDU Set as `s`. */
static void pdcp_discard_pdu_set(struct pdcp_entity *e, const struct pdcp_tx_slot *s) {
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (e->tx[i].used && pdcp_same_pdu_set(s, &e->tx[i])) e->tx[i].used = 0;
    }
}

static struct pdcp_tx_slot *tx_alloc(struct pdcp_entity *e) {
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (!e->tx[i].used) {
            pdcp_reset_tx_slot(&e->tx[i]);
            e->tx[i].used = 1;
            return &e->tx[i];
        }
    }
    return NULL;
}
static struct pdcp_tx_slot *tx_find(struct pdcp_entity *e, uint32_t count) {
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (e->tx[i].used && e->tx[i].count == count) return &e->tx[i];
    }
    return NULL;
}

/* ─── §5.2.1 transmit operation ───────────────────────────────────── */

static enum pdcp_data_pdu_kind pdu_kind_for(const struct pdcp_config *cfg) {
    switch (cfg->rb_type) {
    case PDCP_RB_SRB:    return PDCP_PDU_SRB;
    case PDCP_RB_DRB:
    case PDCP_RB_MRB:    return cfg->sn_size == PDCP_SN18 ?
                                 PDCP_PDU_DRB_MRB_SN18 : PDCP_PDU_DRB_MRB_SN12;
    case PDCP_RB_SL_SRB: return PDCP_PDU_SL_SRB_UNICAST;
    case PDCP_RB_SL_DRB:
        /* §5.2.4 sidelink groupcast / broadcast / SL-SRB0/4 uses the
         * unified SL DRB groupcast format (§6.2.2.4, no D/C). Unicast
         * uses the 12/18-bit SL DRB unicast formats. */
        if (cfg->sl_groupcast) return PDCP_PDU_SL_DRB_GROUPCAST;
        return cfg->sn_size == PDCP_SN18 ?
               PDCP_PDU_SL_DRB_UNI_SN18 : PDCP_PDU_SL_DRB_UNI_SN12;
    }
    return PDCP_PDU_DRB_MRB_SN12;
}

int pdcp_tx_submit_sdu(struct pdcp_entity *e, uint64_t now_ms,
                       const uint8_t *sdu, uint32_t sdu_len,
                       uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!e || !sdu || !out || !out_len) return -EINVAL;
    if (sdu_len > e->max_sdu_bytes) return -E2BIG;

    struct pdcp_tx_slot *s = tx_alloc(e);
    if (!s) return -ENOSPC;

    /* §5.2.1: associate COUNT=TX_NEXT. */
    s->count   = e->tx_next;
    s->sdu_len = sdu_len;
    if (sdu_len) memcpy(s->sdu, sdu, sdu_len);
    /* Consume sticky low-importance flag, if set by caller pre-submit. */
    if (e->next_sdu_low_importance) {
        s->low_importance = 1;
        e->next_sdu_low_importance = 0;
    }
    /* Consume the sticky PDU Set identity (set via pdcp_tx_set_next_pdu_set
     * from the SDAP/upper-layer PDU Set marking) so pdu-set discard can
     * target the exact set, not the discard-deadline proxy. */
    if (e->next_has_pdu_set) {
        s->has_pdu_set = 1;
        s->pdu_set_id  = e->next_pdu_set_id;
        e->next_has_pdu_set = 0;
    }

    /* §5.3 / §5.2.1: start discardTimer (or discardTimerForLowImportance
     * when the SDU belongs to a low-importance PDU Set per PSI, which
     * the caller tags via pdcp_tx_set_low_importance() before submit). */
    uint64_t dt = e->cfg.discard_timer_ms;
    if (s->low_importance && e->cfg.discard_timer_low_importance_ms > 0) {
        dt = e->cfg.discard_timer_low_importance_ms;
    }
    if (dt > 0) {
        s->discard_deadline_ms = now_ms + dt;
    }

    /* §5.7 ROHC compression is passthrough (spec §5.7.1 defers the
     * RFC framework impl). §5.12 EHC + §5.14 UDC are inline below.
     *
     * The SDAP octets are lifted off the front first and put back after
     * compression, so they reach the wire untouched and the §5.8
     * exclusion below has a fixed offset to work from even when the
     * data part is no longer the SDU byte-for-byte. */
    uint32_t sdap_n = pdcp_sdap_prefix(&e->cfg, sdu_len);
    uint8_t  sdap_pfx[PDCP_SDAP_HEADER_BYTES];
    if (sdap_n) memcpy(sdap_pfx, sdu, sdap_n);

    uint8_t *body = e->scratch_storage;
    uint8_t *work1 = body + e->scratch_capacity;
    uint8_t *work2 = work1 + e->scratch_capacity;
    if (sdu_len > sdap_n) memcpy(body, sdu + sdap_n, sdu_len - sdap_n);
    uint32_t body_len = sdu_len - sdap_n;

    /* §5.12 Annex A: first packet per flow goes FH (full header); once
     * the peer acknowledges via EHC feedback (`ehc_tx_ctx_established`
     * set via pdcp_ehc_feedback_received()), subsequent packets ship
     * as CH. Until feedback arrives we keep sending FH. */
    if (e->cfg.ehc_enabled && body_len >= e->cfg.ehc_eth_hdr_len) {
        enum pdcp_ehc_cid_len cl = (e->cfg.ehc_cid_len == 15) ?
                                    PDCP_EHC_CID15 : PDCP_EHC_CID7;
        uint8_t *packed = work1;
        uint32_t packed_len = 0;
        int rc_e;
        if (e->ehc_tx_ctx_established) {
            rc_e = pdcp_ehc_ch_encode(cl, e->cfg.ehc_cid,
                                      body + e->cfg.ehc_eth_hdr_len,
                                      body_len - e->cfg.ehc_eth_hdr_len,
                                      packed, e->scratch_capacity, &packed_len);
        } else {
            rc_e = pdcp_ehc_fh_encode(cl, e->cfg.ehc_cid,
                                      body, e->cfg.ehc_eth_hdr_len,
                                      body + e->cfg.ehc_eth_hdr_len,
                                      body_len - e->cfg.ehc_eth_hdr_len,
                                      packed, e->scratch_capacity, &packed_len);
        }
        if (rc_e != 0) { s->used = 0; return rc_e; }
        if (packed_len > e->scratch_capacity) { s->used = 0; return -ENOSPC; }
        memcpy(body, packed, packed_len);
        body_len = packed_len;
    }

    /* §5.14 Annex B: DEFLATE via the byte-continuous UDC engine.
     * FU=1 carries the deflated body; FR=1 marks the first PDU after a
     * reset. Codec failure is fail-closed because silently switching
     * representation would desynchronize the peer's configured context. */
    if (e->cfg.udc_enabled && e->udc) {
        uint8_t *comp = work1;
        uint32_t comp_len = 0;
        int fr = 0;
        uint8_t cks = 0;
        int rc_c = udc_compress(e->udc, body, body_len,
                                comp, e->scratch_capacity, &comp_len, &fr, &cks);
        if (rc_c != 0) {
            s->used = 0;
            return rc_c;
        }
        uint8_t *udc = work2;
        uint32_t udc_len = 0;
        int rc_u = pdcp_udc_encode(1, fr, cks,
                                   comp, comp_len,
                                   udc, e->scratch_capacity, &udc_len);
        if (rc_u != 0) { s->used = 0; return rc_u; }
        if (udc_len > e->scratch_capacity) { s->used = 0; return -ENOSPC; }
        memcpy(body, udc, udc_len);
        body_len = udc_len;
    }

    /* Put the SDAP octets back at the front of the data part. From here
     * on body_len is the whole data part and sdap_n is the offset at
     * which §5.8's ciphered run begins. */
    if (sdap_n) {
        if (body_len + sdap_n > e->scratch_capacity) { s->used = 0; return -ENOSPC; }
        memmove(body + sdap_n, body, body_len);
        memcpy(body, sdap_pfx, sdap_n);
        body_len += sdap_n;
    }

    struct pdcp_data_hdr h = {0};
    h.sn    = sn_of(s->count, e->cfg.sn_size);
    h.has_dc = (e->cfg.rb_type != PDCP_RB_SRB) ? 1 : 0;
    h.dc     = 1;
    /* §6.3.4: "For SRBs for Uu interface, the MAC-I field is always
     * present. If integrity protection is not configured, the MAC-I
     * field is still present but should be padded with padding bits set
     * to 0." And: "For DRBs (including sidelink DRBs for unicast), the
     * MAC-I field is present only when the DRB is configured with
     * integrity protection."
     *
     * "Configured with integrity protection" is any algorithm other
     * than NIA0, which is the same test pdcp_rx_push applies. The
     * lifecycle capability gate above makes NIA2 the only reachable
     * non-null integrity algorithm. */
    h.has_mac_i = (e->cfg.rb_type == PDCP_RB_SRB) ||
                  (pdcp_security_applies(&e->cfg) &&
                   e->cfg.integ_alg != PDCP_NIA0);
    memset(h.mac_i, 0, 4);

    /* Assemble the PDU with a zero MAC-I first. Both security steps
     * need the assembled PDU rather than the bare body: integrity spans
     * the header, ciphering spans the MAC-I.
     *
     * TS 38.323 5.9: "The data unit that is integrity protected is the
     * PDU header and the data part of the PDU before ciphering." */
    enum pdcp_data_pdu_kind kind = pdu_kind_for(&e->cfg);
    int rc = pdcp_data_encode(kind, e->cfg.sn_size, &h, body, body_len,
                              out, cap, out_len);
    if (rc != 0) { s->used = 0; return rc; }

    /* Derived, not restated: the codec already decided the header
     * length by choosing the figure for `kind`. */
    uint32_t mac_len = h.has_mac_i ? 4u : 0u;
    uint32_t hdr_len = *out_len - body_len - mac_len;

    /* §5.9 takes no SDAP exception: the whole PDU header and the whole
     * data part, SDAP octets included, go into the MAC-I. */
    if (h.has_mac_i && e->cfg.integ_alg == PDCP_NIA2) {
        int rc_i = pdcp_nia2_mac(e->cfg.integ_key, s->count,
                                 e->cfg.bearer, e->cfg.direction_ul,
                                 out, hdr_len + body_len, NULL, 0,
                                 h.mac_i);
        if (rc_i != 0) { s->used = 0; return rc_i; }
        memcpy(out + hdr_len + body_len, h.mac_i, 4);
    }

    /* TS 38.323 5.8: "The data unit that is ciphered is the MAC-I (see
     * clause 6.3.4) and the data part of the PDCP Data PDU (see clause
     * 6.3.3) except the SDAP header and the SDAP Control PDU if
     * included in the PDCP SDU." So the run starts sdap_n octets into
     * the data part, not at its first octet — the PDU header is
     * excluded, the SDAP header is excluded, the MAC-I is not. */
    uint32_t ciph_len = (body_len - sdap_n) + mac_len;
    if (pdcp_security_applies(&e->cfg) &&
        e->cfg.cipher_alg == PDCP_NEA2 && ciph_len > 0) {
        int rc_c = pdcp_nea2_apply(e->cfg.cipher_key, s->count,
                                   e->cfg.bearer, e->cfg.direction_ul,
                                   out + hdr_len + sdap_n, ciph_len);
        if (rc_c != 0) { s->used = 0; return rc_c; }
    }

    s->pdu_len = *out_len;
    if (s->pdu_len <= s->pdu_capacity) memcpy(s->pdu, out, s->pdu_len);
    s->submitted_to_rlc = 1;

    /* §5.2.1: increment TX_NEXT. */
    e->tx_next++;
    return 0;
}

/* §5.4.2 reception of status report → §5.3 discard acknowledged SDUs. */
int pdcp_tx_rx_status(struct pdcp_entity *e, const uint8_t *status_pdu,
                      uint32_t len)
{
    if (!e || !status_pdu) return -EINVAL;
    uint32_t fmc; const uint8_t *bm; uint32_t bm_len;
    int rc = pdcp_status_decode(status_pdu, len, &fmc, &bm, &bm_len);
    if (rc != 0) return rc;

    /* "Consider for each SDU with associated COUNT < FMC as delivered." */
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (!e->tx[i].used || e->tx[i].delivered) continue;
        if (e->tx[i].count < fmc) e->tx[i].delivered = 1;
    }
    /* Bitmap bits: bit N = SDU with COUNT = FMC + N + 1 received. */
    for (uint32_t bi = 0; bi < bm_len * 8u; bi++) {
        uint8_t byte = bm[bi >> 3];
        int set = (byte >> (7 - (bi & 7))) & 1;
        if (!set) continue;
        uint32_t c = fmc + bi + 1u;
        struct pdcp_tx_slot *s = tx_find(e, c);
        if (s) s->delivered = 1;
    }
    /* Free delivered slots. */
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (e->tx[i].used && e->tx[i].delivered) e->tx[i].used = 0;
    }
    return 0;
}

int pdcp_tx_data_recovery(struct pdcp_entity *e,
                          struct pdcp_retx *out, uint32_t cap,
                          uint32_t *n)
{
    if (!e || !out || !n) return -EINVAL;
    *n = 0;
    /* §5.4.1: data recovery request triggers a status report on the
     * peer's receiving side when statusReportRequired is set. */
    if (e->cfg.status_report_required) e->status_trigger_pending = 1;
    /* §5.5: retransmit all unacked PDUs in ascending COUNT order. */
    uint32_t min_c = UINT32_MAX;
    uint8_t *visited = calloc(e->tx_slot_count, sizeof(*visited));
    if (!visited) return -ENOMEM;
    while (*n < cap) {
        int found = -1;
        min_c = UINT32_MAX;
        for (uint32_t i = 0; i < e->tx_slot_count; i++) {
            if (!e->tx[i].used || e->tx[i].delivered || visited[i]) continue;
            if (e->tx[i].count < min_c) { min_c = e->tx[i].count; found = (int)i; }
        }
        if (found < 0) break;
        out[*n].count   = e->tx[found].count;
        out[*n].pdu_len = e->tx[found].pdu_len;
        if (e->tx[found].pdu_len <= sizeof(out[*n].pdu)) {
            memcpy(out[*n].pdu, e->tx[found].pdu, e->tx[found].pdu_len);
        }
        (*n)++;
        visited[found] = 1;
    }
    free(visited);
    return 0;
}

int pdcp_tx_discard_sdu(struct pdcp_entity *e, uint32_t count) {
    if (!e) return -EINVAL;
    /* §5.3: "For SRBs, when upper layers request a PDCP SDU discard,
     * the PDCP entity shall discard all stored PDCP SDUs and PDCP PDUs."
     * The (count) argument is ignored for SRB. */
    if (e->cfg.rb_type == PDCP_RB_SRB) {
        pdcp_reset_tx_slots(e);
        return 0;
    }
    struct pdcp_tx_slot *s = tx_find(e, count);
    if (!s) return -ENOENT;
    if (e->cfg.pdu_set_discard) {
        pdcp_discard_pdu_set(e, s);
    } else {
        s->used = 0;
    }
    return 0;
}

/* §5.6 data volume. */
uint32_t pdcp_tx_data_volume(const struct pdcp_entity *e) {
    if (!e) return 0;
    uint32_t total = 0;
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (!e->tx[i].used || e->tx[i].delivered) continue;
        total += e->tx[i].sdu_len;
    }
    return total;
}
uint32_t pdcp_tx_data_volume_delay_critical(const struct pdcp_entity *e) {
    if (!e) return 0;
    uint32_t total = 0;
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (!e->tx[i].used || e->tx[i].delivered) continue;
        if (e->tx[i].delay_critical) total += e->tx[i].sdu_len;
    }
    return total;
}
uint32_t pdcp_tx_data_volume_dsr(const struct pdcp_entity *e,
                                 uint8_t threshold_tier)
{
    if (!e || threshold_tier == 0) return 0;
    uint32_t total = 0;
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        if (!e->tx[i].used || e->tx[i].delivered) continue;
        if (e->tx[i].dsr_tier && e->tx[i].dsr_tier <= threshold_tier) {
            total += e->tx[i].sdu_len;
        }
    }
    return total;
}

/* §5.17 R19 XR: scan for SDUs whose remaining time is below the
 * configured thresholds and surface the RLC-side COUNTs. */
int pdcp_tx_check_remaining_time(struct pdcp_entity *e, uint64_t now_ms,
                                 uint32_t *poll_out, uint32_t poll_cap,
                                 uint32_t *n_poll,
                                 uint32_t *retx_out, uint32_t retx_cap,
                                 uint32_t *n_retx)
{
    if (!e || !n_poll || !n_retx) return -EINVAL;
    *n_poll = 0; *n_retx = 0;
    uint32_t poll_thr = e->cfg.remaining_time_threshold_rlc_poll_ms;
    uint32_t retx_thr = e->cfg.remaining_time_threshold_rlc_retx_ms;
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        struct pdcp_tx_slot *s = &e->tx[i];
        if (!s->used || s->delivered || !s->submitted_to_rlc ||
            s->discard_deadline_ms == 0) continue;
        uint64_t remaining = s->discard_deadline_ms > now_ms ?
                             s->discard_deadline_ms - now_ms : 0;
        if (poll_thr && remaining < poll_thr && *n_poll < poll_cap) {
            poll_out[(*n_poll)++] = sn_of(s->count, e->cfg.sn_size);
        }
        if (retx_thr && remaining < retx_thr && *n_retx < retx_cap) {
            retx_out[(*n_retx)++] = sn_of(s->count, e->cfg.sn_size);
        }
    }
    return 0;
}

/* ─── RX side (§5.2.2) ────────────────────────────────────────────── */

static struct pdcp_rx_slot *rx_find(struct pdcp_entity *e, uint32_t count) {
    for (uint32_t i = 0; i < e->rx_slot_count; i++) {
        if (e->rx[i].used && e->rx[i].count == count) return &e->rx[i];
    }
    return NULL;
}
static struct pdcp_rx_slot *rx_alloc(struct pdcp_entity *e, uint32_t count) {
    for (uint32_t i = 0; i < e->rx_slot_count; i++) {
        if (!e->rx[i].used) {
            memset(&e->rx[i], 0, sizeof(e->rx[i]));
            e->rx[i].used = 1;
            e->rx[i].count = count;
            return &e->rx[i];
        }
    }
    return NULL;
}

/* Copy one buffered SDU into the caller's out array without retiring
 * the slot. Used only by the outOfOrderDelivery path. */
static void rx_emit_slot(const struct pdcp_rx_slot *s,
                         struct pdcp_delivered_sdu *out, uint32_t cap,
                         uint32_t *n)
{
    if (*n >= cap) return;
    out[*n].count = s->count;
    out[*n].len   = s->sdu_len;
    if (s->sdu_len) memcpy(out[*n].sdu, s->sdu, s->sdu_len);
    (*n)++;
}

/* Retire one buffered SDU, delivering it upwards unless it already went
 * up out of order. */
static void rx_deliver_slot(struct pdcp_entity *e, struct pdcp_rx_slot *s,
                            struct pdcp_delivered_sdu *out, uint32_t cap,
                            uint32_t *n)
{
    (void)e;
    if (!s->delivered) rx_emit_slot(s, out, cap, n);
    s->used = 0;
    s->delivered = 0;
}

/* Deliver all contiguous SDUs starting at RX_DELIV. Updates RX_DELIV.
 *
 * TS 38.323 5.2.2.1: "deliver to upper layers in ascending order of the
 * associated COUNT value after performing header decompression, if not
 * decompressed before" — walking by COUNT is what makes the order
 * ascending; the slot array is in arrival order and must never be the
 * iteration order. */
static int rx_is_discarded(const struct pdcp_entity *e, uint32_t count) {
    for (uint32_t i = 0; i < e->rx_discarded_n; i++) {
        if (e->rx_discarded[i] == count) return 1;
    }
    return 0;
}

static void rx_drain_in_order(struct pdcp_entity *e,
                              struct pdcp_delivered_sdu *out, uint32_t cap,
                              uint32_t *n)
{
    for (;;) {
        struct pdcp_rx_slot *s = rx_find(e, e->rx_deliv);
        if (s) {
            rx_deliver_slot(e, s, out, cap, n);
            e->rx_deliv++;
            continue;
        }
        /* §5.2.2.1: the run is "all stored PDCP SDU(s) with
         * consecutively associated COUNT value(s) starting from COUNT =
         * RX_DELIV, where consecutively associated COUNT value(s)
         * include COUNT value(s) of both the stored PDCP SDU(s) and
         * PDCP SDU(s) which are considered as discarded as specified in
         * clause 5.16.2" — a hole the peer told us about does not stall
         * delivery. */
        if (rx_is_discarded(e, e->rx_deliv)) { e->rx_deliv++; continue; }
        break;
    }
}

/* The lowest-COUNT used slot strictly below `limit`, or NULL. The two
 * §5.2.2.2 / §5.1.x flush loops both need "next by COUNT". */
static struct pdcp_rx_slot *rx_lowest_below(struct pdcp_entity *e,
                                            uint32_t limit)
{
    struct pdcp_rx_slot *best = NULL;
    for (uint32_t i = 0; i < e->rx_slot_count; i++) {
        if (!e->rx[i].used || e->rx[i].count >= limit) continue;
        if (!best || e->rx[i].count < best->count) best = &e->rx[i];
    }
    return best;
}

/* Deliver every buffered RX SDU upwards, lowest COUNT first, and empty
 * the buffer. §5.1.2, §5.1.3 and §5.1.4 all word this the same way:
 * "deliver all stored PDCP SDUs to the upper layers in ascending order
 * of associated COUNT values after performing header decompression". */
static void rx_drain_all(struct pdcp_entity *e,
                         struct pdcp_delivered_sdu *out, uint32_t cap,
                         uint32_t *n_delivered)
{
    for (;;) {
        struct pdcp_rx_slot *s = rx_lowest_below(e, UINT32_MAX);
        if (!s) break;
        rx_deliver_slot(e, s, out, cap, n_delivered);
    }
}

int pdcp_rx_push(struct pdcp_entity *e, uint64_t now_ms,
                 const uint8_t *pdu, uint32_t len,
                 struct pdcp_delivered_sdu *out_delivered,
                 uint32_t cap, uint32_t *n_delivered,
                 int *integrity_failure)
{
    if (!e || !pdu || !n_delivered || !integrity_failure) return -EINVAL;
    *n_delivered = 0;
    *integrity_failure = 0;

    /* §5.10: reserved/invalid → discard silently. */
    if (len < 2) return 0;

    enum pdcp_data_pdu_kind kind = pdu_kind_for(&e->cfg);
    int expect_mac = (e->cfg.rb_type == PDCP_RB_SRB) ? 1 :
                     (pdcp_security_applies(&e->cfg) &&
                      e->cfg.integ_alg != PDCP_NIA0);

    struct pdcp_data_hdr h;
    const uint8_t *data; uint32_t data_len;
    int rc = pdcp_data_decode(kind, e->cfg.sn_size, expect_mac,
                              pdu, len, &h, &data, &data_len);
    if (rc != 0) return 0; /* silent discard */

    uint32_t rcvd = 0;
    /* No representable COUNT for this SN → §5.10 "discard the received
     * PDU". */
    if (!rcvd_count(e, h.sn, &rcvd)) return 0;

    /* §5.2.2.1 ordering: decipher + verify integrity FIRST. Only if
     * verification succeeds (or is not configured) do we consult
     * RX_DELIV / dedup checks. On verification failure: indicate to
     * upper layer AND discard — per spec regardless of whether the
     * PDU had been received before. */
    /* Mirror of the TX order. The ciphered run is the data part plus
     * the MAC-I, so they are deciphered together; verification then
     * spans the (never-ciphered) PDU header plus the recovered data.
     *
     * TS 38.323 5.8: "The data unit that is ciphered is the MAC-I (see
     * clause 6.3.4) and the data part of the PDCP Data PDU (see clause
     * 6.3.3)". §5.9: "The data unit that is integrity protected is the
     * PDU header and the data part of the PDU before ciphering." */
    uint32_t mac_len = h.has_mac_i ? 4u : 0u;
    uint32_t hdr_len = (uint32_t)(data - pdu);

    uint8_t *body = e->scratch_storage;
    uint8_t *work1 = body + e->scratch_capacity;
    if ((uint64_t)data_len + mac_len > e->scratch_capacity) return 0;
    if (data_len) memcpy(body, data, data_len);
    if (mac_len)  memcpy(body + data_len, h.mac_i, mac_len);
    uint32_t body_len = data_len;

    /* §5.8's "except the SDAP header and the SDAP Control PDU if
     * included in the PDCP SDU" — the mirror of the TX offset. */
    uint32_t sdap_n = pdcp_sdap_prefix(&e->cfg, data_len);
    if (pdcp_security_applies(&e->cfg) && e->cfg.cipher_alg == PDCP_NEA2 &&
        ((body_len - sdap_n) + mac_len) > 0) {
        int rc_c = pdcp_nea2_apply(e->cfg.cipher_key, rcvd, e->cfg.bearer,
                                   pdcp_rx_direction_ul(&e->cfg),
                                   body + sdap_n,
                                   (body_len - sdap_n) + mac_len);
        if (rc_c != 0) return 0;
        if (mac_len) memcpy(h.mac_i, body + data_len, mac_len);
    }
    /* §5.9 spans the whole PDU header and data part, SDAP octets
     * included — a different scope from §5.8 above. */
    if (h.has_mac_i && pdcp_security_applies(&e->cfg) &&
        e->cfg.integ_alg == PDCP_NIA2) {
        uint8_t mac[4];
        int rc_i = pdcp_nia2_mac(e->cfg.integ_key, rcvd, e->cfg.bearer,
                                 pdcp_rx_direction_ul(&e->cfg),
                                 pdu, hdr_len, body, body_len, mac);
        if (rc_i != 0 || !pdcp_mac_eq4(mac, h.mac_i)) {
            /* §5.9 spec: "indicate the integrity verification failure
             * to upper layer" then "discard the PDCP Data PDU." */
            *integrity_failure = 1;
            return 0;
        }
    }

    /* §5.2.2.1 dedup check AFTER verify (spec ordering). */
    if (rcvd < e->rx_deliv) return 0;
    if (rx_find(e, rcvd)) return 0;

    /* Lift the SDAP octets off the front for the duration of header
     * decompression — the TX side never fed them to a compressor, so
     * the decompressors must not see them either. Put back below. */
    uint8_t sdap_pfx[PDCP_SDAP_HEADER_BYTES];
    if (sdap_n) {
        memcpy(sdap_pfx, body, sdap_n);
        memmove(body, body + sdap_n, body_len - sdap_n);
        body_len -= sdap_n;
    }

    /* §5.14 Annex B: strip the UDC header, then inflate FU=1 bodies
     * through the byte-continuous engine. FU=0 passthrough.
     * Checksum/desync failures discard silently — the peer recovers
     * via UDC feedback + FR reset (§5.14.2). */
    if (e->cfg.udc_enabled) {
        int fu = 0, fr = 0; uint8_t cks = 0;
        const uint8_t *db; uint32_t dbl;
        if (pdcp_udc_decode(body, body_len, &fu, &fr, &cks, &db, &dbl) != 0)
            return 0;
        if (fu && e->udc) {
            uint8_t *plain = work1;
            uint32_t plain_len = 0;
            if (udc_decompress(e->udc, fr, cks, db, dbl,
                               plain, e->scratch_capacity, &plain_len) != 0)
                return 0;
            if (plain_len > e->scratch_capacity) return 0;
            memcpy(body, plain, plain_len);
            body_len = plain_len;
        } else {
            if (dbl > e->scratch_capacity) return 0;
            memmove(body, db, dbl);
            body_len = dbl;
        }
    }

    /* §5.12 Annex A: EHC decode. FH installs a stored eth header in
     * the entity + emits a CID-carrying feedback via the RX-side
     * "status_trigger" path (caller drains via pdcp_ehc_feedback_pending).
     * CH prepends the stored header before delivery. */
    if (e->cfg.ehc_enabled) {
        enum pdcp_ehc_cid_len cl = (e->cfg.ehc_cid_len == 15) ?
                                    PDCP_EHC_CID15 : PDCP_EHC_CID7;
        int is_fh = 0; uint16_t cid = 0;
        const uint8_t *eth_hdr_ptr = NULL;
        const uint8_t *payload_ptr = NULL; uint32_t payload_len = 0;
        if (pdcp_ehc_decode(cl, body, body_len, e->cfg.ehc_eth_hdr_len,
                            &is_fh, &cid,
                            &eth_hdr_ptr, &payload_ptr, &payload_len) != 0)
            return 0;
        if (is_fh) {
            if (eth_hdr_ptr && e->cfg.ehc_eth_hdr_len <=
                               e->ehc_rx_stored_hdr_capacity) {
                memcpy(e->ehc_rx_stored_hdr, eth_hdr_ptr,
                       e->cfg.ehc_eth_hdr_len);
                e->ehc_rx_stored_hdr_len = e->cfg.ehc_eth_hdr_len;
                e->ehc_rx_ctx_has_hdr = 1;
            }
        }
        /* Reconstitute the uncompressed SDU = stored eth header +
         * payload for delivery upwards. */
        uint8_t *recon = work1;
        uint32_t recon_len = 0;
        if (e->ehc_rx_ctx_has_hdr) {
            memcpy(recon, e->ehc_rx_stored_hdr, e->ehc_rx_stored_hdr_len);
            recon_len = e->ehc_rx_stored_hdr_len;
        }
        if (payload_len > 0) {
            if (recon_len + payload_len > e->scratch_capacity) return 0;
            memcpy(recon + recon_len, payload_ptr, payload_len);
            recon_len += payload_len;
        }
        if (recon_len > e->scratch_capacity) return 0;
        memcpy(body, recon, recon_len);
        body_len = recon_len;
    }

    /* §5.2.3 sidelink ROHC decompression for IP SDUs. A body
     * without RoHC framing (compressor bypassed) passes through. */
    if (e->cfg.rb_type == PDCP_RB_SL_DRB && e->sl_rohc_d &&
        h.has_sdu_type && h.sdu_type == PDCP_SDU_IP) {
        uint8_t *plain = work1;
        uint32_t plain_len = 0;
        if (rohc_decompress(e->sl_rohc_d, body, body_len,
                            plain, e->scratch_capacity, &plain_len) == 0) {
            if (plain_len > e->scratch_capacity) return 0;
            memcpy(body, plain, plain_len);
            body_len = plain_len;
        }
    }

    /* Put the SDAP octets back at the front so the SDU delivered
     * upwards is the one the peer submitted. */
    if (sdap_n) {
        if (body_len + sdap_n > e->scratch_capacity) return 0;
        memmove(body + sdap_n, body, body_len);
        memcpy(body, sdap_pfx, sdap_n);
        body_len += sdap_n;
    }

    /* Codec scratch may be larger than the standardized PDCP SDU maximum.
     * Discard a decoded result that exceeds the configured SDU acceptance
     * policy rather than overflowing the protocol-sized retained slot. */
    struct pdcp_rx_slot *s = rx_alloc(e, rcvd);
    if (!s) return -ENOSPC;
    if (body_len > e->max_sdu_bytes || body_len > sizeof(s->sdu)) return 0;
    s->sdu_len = body_len;
    if (body_len) memcpy(s->sdu, body, body_len);

    /* §5.2.2.1 RX_NEXT update. */
    if (rcvd >= e->rx_next) e->rx_next = rcvd + 1u;

    /* §5.2.2.1: "if outOfOrderDelivery is configured: deliver the
     * resulting PDCP SDU to upper layers after performing header
     * decompression using EHC." This is one bullet in the list, not an
     * exit from it — the RX_DELIV update and the t-Reordering bullets
     * below still run. The slot therefore stays in the buffer, marked
     * delivered, so RX_DELIV can walk past it exactly once. */
    if (e->cfg.out_of_order_delivery) {
        rx_emit_slot(s, out_delivered, cap, n_delivered);
        s->delivered = 1;
    }

    /* §5.2.2.1: if RCVD_COUNT == RX_DELIV, drain contiguous run and
     * "update RX_DELIV to the COUNT value of the first PDCP SDU which
     * has not been delivered to upper layers". */
    if (rcvd == e->rx_deliv) {
        rx_drain_in_order(e, out_delivered, cap, n_delivered);
    }

    /* §5.2.2.1 t-Reordering stop condition. */
    if (e->tr_running && e->rx_deliv >= e->rx_reord) {
        e->tr_running = 0;
    }
    /* §5.2.2.1 t-Reordering start condition. */
    if (!e->tr_running && e->rx_deliv < e->rx_next &&
        e->cfg.t_reordering_ms > 0) {
        e->rx_reord = e->rx_next;
        e->tr_running = 1;
        e->tr_deadline_ms = now_ms + e->cfg.t_reordering_ms;
    }
    return 0;
}

int pdcp_rx_tick(struct pdcp_entity *e, uint64_t now_ms,
                 struct pdcp_delivered_sdu *out_delivered,
                 uint32_t cap, uint32_t *n_delivered)
{
    if (!e || !n_delivered) return -EINVAL;
    *n_delivered = 0;

    /* §5.3 discardTimer expiry sweep: for each TX slot with a
     * deadline <= now_ms, discard the SDU (+ corresponding Data PDU).
     * If pdu-SetDiscard is configured, also purge siblings in the same
     * PDU Set — approximated here by shared discard_deadline_ms. Each
     * discard also feeds the §5.16 SN gap report: FDC = min COUNT
     * across this sweep's discards, bitmap covers subsequent
     * discarded COUNTs. */
    uint32_t min_discarded = UINT32_MAX;
    uint32_t max_discarded = 0;
    int any_discarded = 0;
    int any_discarded_submitted = 0;
    uint32_t *discarded = calloc(e->tx_slot_count, sizeof(*discarded));
    if (!discarded) return -ENOMEM;
    uint32_t n_disc = 0;
    for (uint32_t i = 0; i < e->tx_slot_count; i++) {
        struct pdcp_tx_slot *s = &e->tx[i];
        if (!s->used || s->delivered) continue;
        if (s->discard_deadline_ms == 0) continue;
        if (now_ms < s->discard_deadline_ms) continue;
        if (e->cfg.pdu_set_discard) {
            for (uint32_t j = 0; j < e->tx_slot_count; j++) {
                if (e->tx[j].used && pdcp_same_pdu_set(s, &e->tx[j])) {
                    if (e->tx[j].count < min_discarded) min_discarded = e->tx[j].count;
                    if (e->tx[j].count > max_discarded) max_discarded = e->tx[j].count;
                    if (n_disc < e->tx_slot_count) discarded[n_disc++] = e->tx[j].count;
                    if (e->tx[j].submitted_to_rlc) any_discarded_submitted = 1;
                    e->tx[j].used = 0;
                    any_discarded = 1;
                }
            }
        } else {
            if (s->count < min_discarded) min_discarded = s->count;
            if (s->count > max_discarded) max_discarded = s->count;
            if (n_disc < e->tx_slot_count) discarded[n_disc++] = s->count;
            if (s->submitted_to_rlc) any_discarded_submitted = 1;
            s->used = 0;
            any_discarded = 1;
        }
    }
    /* §5.16.1 compiles the report: "setting the FDC field to the
     * smallest COUNT value among the COUNT values associated with these
     * discarded PDCP SDU(s)", then a Discard Bitmap only "if more than
     * one PDCP SDU is discarded", covering "the number of COUNT values
     * from and not including the first of these discarded PDCP SDU(s)
     * up to and including the last".
     *
     * The trigger is narrower than "something was discarded". §5.16.1
     * requires all three of: "PDCP SDU(s) are discarded as specified in
     * clause 5.3; and there is at least one stored PDCP SDU(s) which is
     * associated with a COUNT value larger than the COUNT value
     * associated to the discarded PDCP SDU(s); and the discarded PDCP
     * SDU(s) have not been submitted by any RLC entity to lower
     * layers." It is also scoped: "For UM DRBs and AM DRBs configured
     * by upper layers to send a PDCP SN gap report in the uplink
     * (sn-GapReport in TS 38.331 [3])". */
    if (any_discarded) {
        int later_stored = 0;
        for (uint32_t i = 0; i < e->tx_slot_count; i++) {
            if (e->tx[i].used && e->tx[i].count > max_discarded) {
                later_stored = 1;
                break;
            }
        }
        e->sn_gap_trigger_pending =
            (e->cfg.rb_type == PDCP_RB_DRB && e->cfg.sn_gap_report &&
             later_stored && !any_discarded_submitted) ? 1u : 0u;
        e->sn_gap_have_report     = 1;
        e->sn_gap_first_discard   = min_discarded;
        uint32_t span = max_discarded - min_discarded;
        uint32_t bm_len = (span + 7u) / 8u;
        if (bm_len > e->sn_gap_bitmap_capacity) bm_len = e->sn_gap_bitmap_capacity;
        memset(e->sn_gap_bitmap, 0, e->sn_gap_bitmap_capacity);
        for (uint32_t k = 0; k < n_disc; k++) {
            uint32_t off = discarded[k] - min_discarded;
            if (off == 0) continue; /* FDC itself is implicit; bitmap is from FDC+1 */
            uint32_t bi = off - 1u;
            if ((bi >> 3) < bm_len) {
                e->sn_gap_bitmap[bi >> 3] |= (uint8_t)(1u << (7 - (bi & 7)));
            }
        }
        e->sn_gap_bitmap_len = bm_len;
    }

    free(discarded);
    if (!e->tr_running || now_ms < e->tr_deadline_ms) return 0;

    /* §5.2.2.2 expiry. TS 38.323 5.2.2.2: "deliver to upper layers in
     * ascending order of the associated COUNT value after performing
     * header decompression, if not decompressed before: all stored PDCP
     * SDU(s) with associated COUNT value(s) < RX_REORD" — then the
     * contiguous run from RX_REORD. Ascending by COUNT: the slot array
     * is in arrival order, so scanning it directly would hand the upper
     * layer a reordering buffer that does not reorder. */
    for (;;) {
        struct pdcp_rx_slot *s = rx_lowest_below(e, e->rx_reord);
        if (!s) break;
        rx_deliver_slot(e, s, out_delivered, cap, n_delivered);
    }
    e->rx_deliv = e->rx_reord;
    rx_drain_in_order(e, out_delivered, cap, n_delivered);

    e->tr_running = 0;
    if (e->rx_deliv < e->rx_next && e->cfg.t_reordering_ms > 0) {
        e->rx_reord = e->rx_next;
        e->tr_running = 1;
        e->tr_deadline_ms = now_ms + e->cfg.t_reordering_ms;
    }
    return 0;
}

/* §5.4.1 construction of status report. */
int pdcp_rx_build_status(const struct pdcp_entity *e,
                         uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!e || !out || !out_len) return -EINVAL;

    uint32_t fmc = e->rx_deliv;
    uint32_t bm_bits = 0;
    if (e->rx_deliv < e->rx_next) {
        bm_bits = e->rx_next - e->rx_deliv - 1u;
        if (bm_bits > g_pdcp_control_bitmap_bytes * 8u)
            bm_bits = g_pdcp_control_bitmap_bytes * 8u;
    }
    uint32_t bm_bytes = (bm_bits + 7u) / 8u;
    if (bm_bytes > g_pdcp_control_bitmap_bytes)
        bm_bytes = g_pdcp_control_bitmap_bytes;
    bm_bits = bm_bytes * 8u;
    uint8_t *bitmap = calloc(bm_bytes == 0u ? 1u : bm_bytes, sizeof(*bitmap));
    if (!bitmap) return -ENOMEM;
    for (uint32_t bi = 0; bi < bm_bits; bi++) {
        uint32_t c = fmc + bi + 1u;
        struct pdcp_rx_slot *s = rx_find((struct pdcp_entity *)e, c);
        if (s) bitmap[bi >> 3] |= (uint8_t)(1u << (7 - (bi & 7)));
    }
    int rc = pdcp_status_encode(fmc, bitmap, bm_bytes, out, cap, out_len);
    free(bitmap);
    return rc;
}

/* §5.16.1 SN gap report — a TRANSMIT operation ("5.16.1 Transmit
 * operation ... the transmitting PDCP entity shall trigger a PDCP SN
 * gap report"), built from the FDC and bitmap the discardTimer expiry
 * sweep in pdcp_rx_tick() recorded. The trigger flag is separate
 * (consumed by pdcp_sn_gap_triggered) so callers can build the report
 * at their own cadence without racing the flag.
 *
 * With nothing discarded there is no report to build: §6.3.15 defines
 * FDC as "First discarded COUNT. This field indicates the smallest
 * COUNT value among the COUNT value(s) associated with the discarded
 * PDCP SDU(s)", and no state variable of ours is that. Returns
 * -ENODATA rather than inventing one. */
int pdcp_tx_build_sn_gap(const struct pdcp_entity *e,
                         uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!e || !out || !out_len) return -EINVAL;
    if (!e->sn_gap_have_report) return -ENODATA;
    return pdcp_sn_gap_encode(e->sn_gap_first_discard,
                              e->sn_gap_bitmap, e->sn_gap_bitmap_len,
                              out, cap, out_len);
}

/* §5.16 consumer for the auto-trigger flag. */
int pdcp_sn_gap_triggered(struct pdcp_entity *e) {
    if (!e) return 0;
    int r = e->sn_gap_trigger_pending ? 1 : 0;
    e->sn_gap_trigger_pending = 0;
    return r;
}

/* §5.2.1 sticky "next SDU is low-importance" flag for
 * discardTimerForLowImportance selection. */
void pdcp_tx_set_next_low_importance(struct pdcp_entity *e) {
    if (e) e->next_sdu_low_importance = 1;
}

/* Tag the next submitted SDU with its PDU Set identity (from the SDAP /
 * upper-layer PDU Set marking), so PDU-Set discard targets exactly that
 * set. Sticky like the low-importance flag; consumed by the next submit. */
void pdcp_tx_set_next_pdu_set(struct pdcp_entity *e, uint32_t pdu_set_id) {
    if (!e) return;
    e->next_has_pdu_set = 1;
    e->next_pdu_set_id  = pdu_set_id;
}

/* §5.16.2 Receive operation — a RECEIVING-entity procedure. The peer
 * is telling us which COUNTs it threw away, so the reception buffer
 * stops waiting for them.
 *
 * TS 38.323 5.16.2: "consider each PDCP SDU, if any, with the bit in
 * the discard bitmap set to '1', or with the associated COUNT value
 * equal to the value of FDC field as discarded" — note FDC itself is
 * discarded, and there is no "everything below FDC" rule. */
static void rx_mark_discarded(struct pdcp_entity *e, uint32_t count) {
    if (rx_is_discarded(e, count)) return;
    if (e->rx_discarded_n >= e->rx_slot_count) {
        /* Oldest out: the set only has to cover COUNTs at or above
         * RX_DELIV, and RX_DELIV only moves forward. */
        memmove(e->rx_discarded, e->rx_discarded + 1,
                (e->rx_slot_count - 1u) * sizeof(e->rx_discarded[0]));
        e->rx_discarded_n = e->rx_slot_count - 1u;
    }
    e->rx_discarded[e->rx_discarded_n++] = count;
}

int pdcp_rx_sn_gap_report(struct pdcp_entity *e, uint64_t now_ms,
                          const uint8_t *pdu, uint32_t len,
                          struct pdcp_delivered_sdu *out, uint32_t cap,
                          uint32_t *n_delivered)
{
    if (!e || !pdu) return -EINVAL;
    uint32_t local_n = 0;
    if (n_delivered) *n_delivered = 0; else n_delivered = &local_n;

    uint32_t fdc; const uint8_t *bm; uint32_t bm_len;
    int rc = pdcp_sn_gap_decode(pdu, len, &fdc, &bm, &bm_len);
    if (rc != 0) return rc;

    rx_mark_discarded(e, fdc);
    uint32_t last = fdc;
    for (uint32_t bi = 0; bi < bm_len * 8u; bi++) {
        if (((bm[bi >> 3] >> (7 - (bi & 7))) & 1) == 0) continue;
        uint32_t c = fdc + bi + 1u;
        rx_mark_discarded(e, c);
        if (c > last) last = c;
    }

    /* "if RX_DELIV is less than or equal to the largest COUNT value
     * associated with the discarded PDCP SDUs:" */
    if (e->rx_deliv <= last) {
        /* "if RX_NEXT <= COUNT value associated with the last discarded
         * PDCP SDU indicated in the PDCP SN gap report: update RX_NEXT
         * to the largest COUNT value associated with the discarded PDCP
         * SDU + 1". */
        if (e->rx_next <= last) e->rx_next = last + 1u;
        /* "if RX_DELIV is equal to any COUNT value associated with the
         * discarded PDCP SDU(s):" deliver the consecutive run starting
         * at RX_DELIV + 1 and move RX_DELIV past it. rx_drain_in_order
         * steps over discarded COUNTs, so starting it at RX_DELIV does
         * both halves. */
        if (rx_is_discarded(e, e->rx_deliv)) {
            rx_drain_in_order(e, out, cap, n_delivered);
        }
    }

    /* Same t-Reordering tail as §5.2.2.1. */
    if (e->tr_running && e->rx_deliv >= e->rx_reord) e->tr_running = 0;
    if (!e->tr_running && e->rx_deliv < e->rx_next &&
        e->cfg.t_reordering_ms > 0) {
        e->rx_reord = e->rx_next;
        e->tr_running = 1;
        e->tr_deadline_ms = now_ms + e->cfg.t_reordering_ms;
    }
    return 0;
}

void pdcp_duplication_set(struct pdcp_entity *e, uint8_t activate) {
    if (e) e->duplication_active = activate ? 1 : 0;
}

/* §5.11.1 query — caller (L2 worker) checks whether to duplicate the
 * submitted Data PDU across the bearer's RLC entities. */
int pdcp_duplication_active(const struct pdcp_entity *e) {
    return e ? e->duplication_active : 0;
}

/* §5.2.3 sidelink TX operation — caller provides SDU Type + K_NRP-sess
 * ID. The entity builds the SL-specific Data PDU format, applies ROHC
 * only when SDU Type == IP (§5.2.3 bullet), and still runs cipher +
 * integrity as normal. Keeps the mainline pdcp_tx_submit_sdu path
 * clean of the per-packet SDU-Type branching. */
int pdcp_sl_tx_submit_sdu(struct pdcp_entity *e, uint64_t now_ms,
                          uint8_t sdu_type, uint16_t knrp_sess_id,
                          const uint8_t *sdu, uint32_t sdu_len,
                          uint8_t *out, uint32_t cap, uint32_t *out_len)
{
    if (!e || !sdu || !out || !out_len) return -EINVAL;
    if (sdu_len > e->max_sdu_bytes) return -E2BIG;
    /* Sidelink only — refuse non-SL RBs. */
    if (e->cfg.rb_type != PDCP_RB_SL_SRB &&
        e->cfg.rb_type != PDCP_RB_SL_DRB) return -ENOTSUP;

    struct pdcp_tx_slot *s = tx_alloc(e);
    if (!s) return -ENOSPC;
    s->count   = e->tx_next;
    s->sdu_len = sdu_len;
    if (sdu_len) memcpy(s->sdu, sdu, sdu_len);
    if (e->cfg.discard_timer_ms > 0) {
        s->discard_deadline_ms = now_ms + e->cfg.discard_timer_ms;
    }

    /* Same §5.8 exclusion as the Uu path: the SDAP octets are lifted
     * off before compression and put back after, and the ciphered run
     * starts behind them. */
    uint32_t sdap_n = pdcp_sdap_prefix(&e->cfg, sdu_len);
    uint8_t  sdap_pfx[PDCP_SDAP_HEADER_BYTES];
    if (sdap_n) memcpy(sdap_pfx, sdu, sdap_n);

    uint8_t *body = e->scratch_storage;
    uint8_t *work1 = body + e->scratch_capacity;
    if (sdu_len > sdap_n) memcpy(body, sdu + sdap_n, sdu_len - sdap_n);
    uint32_t body_len = sdu_len - sdap_n;

    /* §5.2.3 ROHC applies only to IP SDUs on sidelink DRBs. */
    if (e->cfg.rb_type == PDCP_RB_SL_DRB &&
        sdu_type == PDCP_SDU_IP && e->sl_rohc_c) {
        uint8_t *comp = work1;
        uint32_t comp_len = 0;
        if (rohc_compress(e->sl_rohc_c, body, body_len,
                          comp, e->scratch_capacity, &comp_len) == 0 &&
            comp_len <= e->scratch_capacity) {
            memcpy(body, comp, comp_len);
            body_len = comp_len;
        }
        /* Compression failure → send the SDU uncompressed; the RX
         * side detects the missing RoHC framing and passes through. */
    }

    if (sdap_n) {
        if (body_len + sdap_n > e->scratch_capacity) { s->used = 0; return -ENOSPC; }
        memmove(body + sdap_n, body, body_len);
        memcpy(body, sdap_pfx, sdap_n);
        body_len += sdap_n;
    }

    struct pdcp_data_hdr h = {0};
    h.sn              = sn_of(s->count, e->cfg.sn_size);
    h.has_dc          = (e->cfg.rb_type == PDCP_RB_SL_DRB) ? 1 : 0;
    h.dc              = 1;
    h.has_sdu_type    = (e->cfg.rb_type == PDCP_RB_SL_DRB) ? 1 : 0;
    h.sdu_type        = sdu_type;
    h.has_knrp_sess_id = 1;
    h.knrp_sess_id    = knrp_sess_id;
    /* Same presence test as the Uu path — §6.3.4: "For DRBs (including
     * sidelink DRBs for unicast), the MAC-I field is present only when
     * the DRB is configured with integrity protection." */
    h.has_mac_i       = (e->cfg.integ_alg != PDCP_NIA0);
    memset(h.mac_i, 0, 4);

    enum pdcp_data_pdu_kind kind = pdu_kind_for(&e->cfg);
    /* SL DRB groupcast uses kind 4 (no D/C, no K_NRP). Switch if the
     * caller has configured K_NRP to 0 to imply groupcast. */
    if (e->cfg.rb_type == PDCP_RB_SL_DRB && knrp_sess_id == 0) {
        kind = PDCP_PDU_SL_DRB_GROUPCAST;
        h.has_dc = 0;
        h.has_knrp_sess_id = 0;
    }

    /* Same ordering as the Uu path: assemble first, because §5.9 puts
     * the PDU header inside the integrity input and §5.8 puts the
     * MAC-I inside the ciphered run.
     *
     * TS 38.323 5.9: "The data unit that is integrity protected is the
     * PDU header and the data part of the PDU before ciphering." */
    int rc = pdcp_data_encode(kind, e->cfg.sn_size, &h, body, body_len,
                              out, cap, out_len);
    if (rc != 0) { s->used = 0; return rc; }

    uint32_t mac_len = h.has_mac_i ? 4u : 0u;
    uint32_t hdr_len = *out_len - body_len - mac_len;

    if (h.has_mac_i && e->cfg.integ_alg == PDCP_NIA2) {
        int rc_i = pdcp_nia2_mac(e->cfg.integ_key, s->count,
                                 e->cfg.bearer, e->cfg.direction_ul,
                                 out, hdr_len + body_len, NULL, 0,
                                 h.mac_i);
        if (rc_i != 0) { s->used = 0; return rc_i; }
        memcpy(out + hdr_len + body_len, h.mac_i, 4);
    }
    /* TS 38.323 5.8: "The data unit that is ciphered is the MAC-I (see
     * clause 6.3.4) and the data part of the PDCP Data PDU (see clause
     * 6.3.3) except the SDAP header and the SDAP Control PDU if
     * included in the PDCP SDU." */
    uint32_t ciph_len = (body_len - sdap_n) + mac_len;
    if (e->cfg.cipher_alg == PDCP_NEA2 && ciph_len > 0) {
        int rc_c = pdcp_nea2_apply(e->cfg.cipher_key, s->count,
                                   e->cfg.bearer, e->cfg.direction_ul,
                                   out + hdr_len + sdap_n, ciph_len);
        if (rc_c != 0) { s->used = 0; return rc_c; }
    }
    s->pdu_len = *out_len;
    if (s->pdu_len <= s->pdu_capacity) memcpy(s->pdu, out, s->pdu_len);
    s->submitted_to_rlc = 1;
    e->tx_next++;
    return 0;
}

/* §5.4.1 consumer for the auto-trigger flag. Caller queries this
 * before BuildStatus / SN-gap emission to avoid polling. */
int pdcp_rx_status_triggered(struct pdcp_entity *e) {
    if (!e) return 0;
    int r = e->status_trigger_pending ? 1 : 0;
    e->status_trigger_pending = 0;
    return r;
}

/* §5.13 UL data switching request from upper layers. Per spec, triggers
 * a status report if statusReportRequired and affects data-volume
 * routing in §5.6 (handled by the L2 worker based on the flag). */
void pdcp_ul_data_switching_request(struct pdcp_entity *e, int requested) {
    if (!e) return;
    e->ul_data_switching = requested ? 1 : 0;
    if (e->cfg.status_report_required) e->status_trigger_pending = 1;
}

int pdcp_ul_data_switching_active(const struct pdcp_entity *e) {
    return e ? e->ul_data_switching : 0;
}

/* §5.12 EHC TX: marks the TX side's compression context as
 * established, enabling CH-packet TX on subsequent submit_sdu calls.
 * Caller invokes this when the peer's EHC feedback arrives (either
 * via §6.2.3.3 Control PDU or via §A.2.1.2 EHC feedback packet). */
void pdcp_ehc_feedback_received(struct pdcp_entity *e) {
    if (e) e->ehc_tx_ctx_established = 1;
}

/* §5.2.2.1 control-PDU kind-dispatch on RX. PDCP Data PDU and Control
 * PDU share the top-bit D/C field on octet 0 for DRB/MRB formats
 * (§6.3.7). This helper routes an incoming octet stream to the right
 * decoder + state update. Returns 1 if a Control PDU was consumed,
 * 0 if the caller should treat it as a Data PDU (and fall through to
 * pdcp_rx_push), -errno on malformed. */
int pdcp_rx_dispatch_control(struct pdcp_entity *e, uint64_t now_ms,
                             const uint8_t *pdu, uint32_t len,
                             struct pdcp_delivered_sdu *out, uint32_t cap,
                             uint32_t *n_delivered)
{
    if (n_delivered) *n_delivered = 0;
    if (!e || !pdu || len < 1u) return -EINVAL;
    if (e->cfg.rb_type == PDCP_RB_SRB) return 0; /* SRB has no D/C. */
    if ((pdu[0] & 0x80u) != 0u) return 0;          /* D/C=1 → Data PDU */
    /* D/C=0 → Control PDU. Dispatch by PDU type (§6.3.8). */
    uint8_t pt = (pdu[0] >> 4) & 0x07u;
    switch (pt) {
    case PDCP_CTRL_STATUS:
        /* §5.4.2: consider peer's ACK'd SDUs as delivered. */
        return (pdcp_tx_rx_status(e, pdu, len) == 0) ? 1 : -EINVAL;
    case PDCP_CTRL_ROHC_FB:
        /* Pass-through — we don't host a ROHC compressor. */
        return 1;
    case PDCP_CTRL_EHC_FB: {
        const uint8_t *fb; uint32_t fbl;
        if (pdcp_ehc_fb_decode(pdu, len, &fb, &fbl) == 0) {
            /* Any EHC feedback Control PDU marks the TX context
             * established (CID-specific handling would parse fb). */
            e->ehc_tx_ctx_established = 1;
            return 1;
        }
        return -EINVAL;
    }
    case PDCP_CTRL_UDC_FB: {
        int fe = 0;
        if (pdcp_udc_fb_decode(pdu, len, &fe) == 0) {
            /* Local TS 38.323 v19.1.0 clauses 5.14.8 and 6.3.14:
             * FE=1 is a checksum-error notification and the transmitting
             * entity shall reset its compression buffer. The real DEFLATE
             * context then marks the next compressed packet FR=1. Do not
             * acknowledge a reset that could not be performed. */
            if (fe) {
                if (!e->cfg.udc_enabled || !e->udc) return -EINVAL;
                int rc = udc_ctx_reset(e->udc);
                if (rc != 0) return rc;
            }
            return 1;
        }
        return -EINVAL;
    }
    case PDCP_CTRL_SN_GAP:
        /* §5.16.2 acts on the RECEIVING entity and can release stored
         * SDUs upwards, hence the out buffer. */
        return (pdcp_rx_sn_gap_report(e, now_ms, pdu, len,
                                      out, cap, n_delivered) == 0)
               ? 1 : -EINVAL;
    default:
        /* §5.10: reserved → discard. */
        return 1;
    }
}

/* ─── Diagnostics ─────────────────────────────────────────────────── */
uint32_t pdcp_tx_next  (const struct pdcp_entity *e) { return e ? e->tx_next  : 0; }
uint32_t pdcp_rx_next  (const struct pdcp_entity *e) { return e ? e->rx_next  : 0; }
uint32_t pdcp_rx_deliv (const struct pdcp_entity *e) { return e ? e->rx_deliv : 0; }
uint32_t pdcp_rx_reord (const struct pdcp_entity *e) { return e ? e->rx_reord : 0; }
int pdcp_t_reordering_running(const struct pdcp_entity *e) {
    return e ? e->tr_running : 0;
}
