/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_security_scope.c — the parts of TS 38.323 where "which bytes"
 * is the whole answer, plus the delivery-order rules that a slot-array
 * scan silently breaks.
 *
 *  1. §5.8 ciphers "the MAC-I ... and the data part of the PDCP Data
 *     PDU ... except the SDAP header and the SDAP Control PDU if
 *     included in the PDCP SDU" — the SDAP octet must appear on the
 *     wire in the clear, and the rest must not.
 *  2. §5.9 takes no such exception: "the PDU header and the data part
 *     of the PDU before ciphering" — flipping the cleartext SDAP octet
 *     must fail integrity verification.
 *  3. §5.8/§5.9 both end "not applied to MRBs and sidelink SRB4": an
 *     MRB configured with NEA2/NIA2 still ships plaintext and no MAC-I.
 *  4. §5.2.2.2 delivers "in ascending order of the associated COUNT
 *     value", not in arrival order.
 *  5. §5.2.2.1's outOfOrderDelivery bullet does not stop RX_DELIV from
 *     advancing, and no SDU is delivered twice.
 */
#include "pdcp/pdcp_entity.h"
#include "pdcp/pdcp_codec.h"

#include <errno.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

/* The one octet an SDAP header occupies in every §6.2.2/§6.2.3 format
 * (TS 37.324). Spelled out here rather than including sdap.h so the
 * PDCP tests do not reach up a layer. */
#define SDAP_HDR 1u

static void mk_cfg(struct pdcp_config *cfg, enum pdcp_rb_type rb,
                   enum pdcp_rlc_mode mode, int secure)
{
    memset(cfg, 0, sizeof(*cfg));
    cfg->rb_type      = rb;
    cfg->rlc_mode     = mode;
    cfg->sn_size      = PDCP_SN12;
    cfg->bearer       = 2;          /* already RB identity - 1 (§5.8) */
    cfg->direction_ul = 0;
    if (secure) {
        cfg->cipher_alg = PDCP_NEA2;
        cfg->integ_alg  = PDCP_NIA2;
        for (int i = 0; i < 16; i++) {
            cfg->cipher_key[i] = (uint8_t)(0xA0 + i);
            cfg->integ_key[i]  = (uint8_t)(0x50 + i);
        }
    } else {
        cfg->cipher_alg = PDCP_NEA0;
        cfg->integ_alg  = PDCP_NIA0;
    }
}

/* The enum preserves standardized wire identities, but this build has only
 * null security plus the checked-in TS 33.401 Annex B AES algorithms.
 * Establish and reconfigure must fail closed instead of emitting plaintext
 * or a zero MAC-I for SNOW-3G/ZUC selections. */
static void test_algorithm_capability_gate(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, PDCP_RLC_AM, /*secure=*/1);

    struct pdcp_config bad = cfg;
    bad.cipher_alg = PDCP_NEA1;
    CHECK(pdcp_entity_establish(&bad) == NULL);
    bad.cipher_alg = PDCP_NEA3;
    CHECK(pdcp_entity_establish(&bad) == NULL);
    bad = cfg;
    bad.integ_alg = PDCP_NIA1;
    CHECK(pdcp_entity_establish(&bad) == NULL);
    bad.integ_alg = PDCP_NIA3;
    CHECK(pdcp_entity_establish(&bad) == NULL);

    struct pdcp_entity *tx = pdcp_entity_establish(&cfg);
    /* The far end of the flow: it transmits the opposite direction
     * (TS 33.501 D.2.1.1), so its receive leg reproduces our DIRECTION. */
    struct pdcp_config peer = cfg;
    peer.direction_ul = (uint8_t)!cfg.direction_ul;
    struct pdcp_entity *rx = pdcp_entity_establish(&peer);
    CHECK(tx && rx);

    /* A rejected reconfiguration leaves the last valid configuration
     * active. A round trip proves it did not install either unsupported ID. */
    bad = cfg;
    bad.cipher_alg = PDCP_NEA1;
    bad.integ_alg = PDCP_NIA1;
    CHECK(pdcp_entity_reconfigure(tx, &bad) == -EINVAL);

    const uint8_t sdu[] = "capability gate";
    uint8_t pdu[128];
    uint32_t pdu_len = 0;
    CHECK(pdcp_tx_submit_sdu(tx, 1, sdu, (uint32_t)sizeof(sdu),
                             pdu, sizeof(pdu), &pdu_len) == 0);
    struct pdcp_delivered_sdu delivered[1];
    uint32_t n = 0;
    int integrity_failure = 0;
    CHECK(pdcp_rx_push(rx, 1, pdu, pdu_len, delivered, 1, &n,
                       &integrity_failure) == 0);
    CHECK(integrity_failure == 0 && n == 1);
    CHECK(delivered[0].len == sizeof(sdu));
    CHECK(memcmp(delivered[0].sdu, sdu, sizeof(sdu)) == 0);

    pdcp_entity_release(tx);
    pdcp_entity_release(rx);
    printf("PASS algorithm_capability_gate\n");
}

/* §5.8: the SDAP header rides in the clear, the payload does not. */
static void test_sdap_header_not_ciphered(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, PDCP_RLC_AM, /*secure=*/1);
    cfg.sdap_hdr_len = SDAP_HDR;

    struct pdcp_entity *tx = pdcp_entity_establish(&cfg);
    /* The far end of the flow: it transmits the opposite direction
     * (TS 33.501 D.2.1.1), so its receive leg reproduces our DIRECTION. */
    struct pdcp_config peer = cfg;
    peer.direction_ul = (uint8_t)!cfg.direction_ul;
    struct pdcp_entity *rx = pdcp_entity_establish(&peer);
    CHECK(tx && rx);

    /* SDAP DL header octet (RDI|RQI|QFI = 0|0|9) then the SDAP SDU. */
    uint8_t sdu[41];
    sdu[0] = 0x09;
    memcpy(sdu + 1, "the quick brown fox jumps over a dog!", 37);
    uint32_t sdu_len = 38;

    uint8_t pdu[256]; uint32_t pdu_len = 0;
    CHECK(pdcp_tx_submit_sdu(tx, 1000, sdu, sdu_len,
                             pdu, sizeof(pdu), &pdu_len) == 0);

    /* 2 octets of §6.2.2.2 header, then the data part, then MAC-I. */
    CHECK(pdu_len == 2u + sdu_len + 4u);
    CHECK(pdu[2] == 0x09);                       /* SDAP header, cleartext */
    CHECK(memcmp(pdu + 3, sdu + 1, 37) != 0);    /* payload ciphered       */

    struct pdcp_delivered_sdu deliv[4];
    uint32_t n = 0; int ifail = 0;
    CHECK(pdcp_rx_push(rx, 1000, pdu, pdu_len, deliv, 4, &n, &ifail) == 0);
    CHECK(ifail == 0 && n == 1);
    CHECK(deliv[0].len == sdu_len);
    CHECK(memcmp(deliv[0].sdu, sdu, sdu_len) == 0);

    /* §5.9 covers the SDAP octet even though §5.8 does not: flipping
     * the cleartext header must be caught, not silently accepted. */
    pdu[2] ^= 0x20;
    struct pdcp_entity *rx2 = pdcp_entity_establish(&peer);
    CHECK(rx2);
    n = 0; ifail = 0;
    CHECK(pdcp_rx_push(rx2, 1000, pdu, pdu_len, deliv, 4, &n, &ifail) == 0);
    CHECK(ifail == 1 && n == 0);

    pdcp_entity_release(tx);
    pdcp_entity_release(rx);
    pdcp_entity_release(rx2);
    printf("PASS sdap_header_not_ciphered\n");
}

/* With no SDAP header configured the whole data part is ciphered — the
 * exception must not fire on a bearer that has no SDAP header. */
static void test_no_sdap_header_all_ciphered(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, PDCP_RLC_AM, /*secure=*/1);
    cfg.sdap_hdr_len = 0;

    struct pdcp_entity *tx = pdcp_entity_establish(&cfg);
    CHECK(tx);
    const uint8_t sdu[] = "no sdap header on this bearer at all";
    uint32_t sdu_len = (uint32_t)sizeof(sdu) - 1;
    uint8_t pdu[256]; uint32_t pdu_len = 0;
    CHECK(pdcp_tx_submit_sdu(tx, 1000, sdu, sdu_len,
                             pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(pdu[2] != sdu[0] || memcmp(pdu + 2, sdu, sdu_len) != 0);
    pdcp_entity_release(tx);
    printf("PASS no_sdap_header_all_ciphered\n");
}

/* §5.8 / §5.9: "not applied to MRBs and sidelink SRB4". */
static void test_mrb_has_no_security(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_MRB, PDCP_RLC_UM, /*secure=*/1);

    struct pdcp_entity *tx = pdcp_entity_establish(&cfg);
    /* The far end of the flow: it transmits the opposite direction
     * (TS 33.501 D.2.1.1), so its receive leg reproduces our DIRECTION. */
    struct pdcp_config peer = cfg;
    peer.direction_ul = (uint8_t)!cfg.direction_ul;
    struct pdcp_entity *rx = pdcp_entity_establish(&peer);
    CHECK(tx && rx);

    const uint8_t sdu[] = "multicast payload in the clear";
    uint32_t sdu_len = (uint32_t)sizeof(sdu) - 1;
    uint8_t pdu[256]; uint32_t pdu_len = 0;
    CHECK(pdcp_tx_submit_sdu(tx, 1000, sdu, sdu_len,
                             pdu, sizeof(pdu), &pdu_len) == 0);

    /* No MAC-I trailer and no ciphering, despite NEA2/NIA2 in cfg. */
    CHECK(pdu_len == 2u + sdu_len);
    CHECK(memcmp(pdu + 2, sdu, sdu_len) == 0);

    struct pdcp_delivered_sdu deliv[4];
    uint32_t n = 0; int ifail = 0;
    CHECK(pdcp_rx_push(rx, 1000, pdu, pdu_len, deliv, 4, &n, &ifail) == 0);
    CHECK(ifail == 0 && n == 1 && deliv[0].len == sdu_len);

    pdcp_entity_release(tx);
    pdcp_entity_release(rx);
    printf("PASS mrb_has_no_security\n");
}

/* Build a §6.2.2.2 Data PDU carrying `sn` and a one-byte body equal to
 * the SN, on an unprotected bearer. */
static uint32_t mk_pdu(uint8_t *out, uint32_t sn) {
    out[0] = (uint8_t)(0x80u | ((sn >> 8) & 0x0Fu));
    out[1] = (uint8_t)(sn & 0xFFu);
    out[2] = (uint8_t)sn;
    return 3u;
}

/* §5.2.2.2 must deliver by COUNT, not by buffer slot. The PDUs are fed
 * 3, 2, 1 so slot order and COUNT order disagree. */
static void test_reordering_expiry_is_ascending(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, PDCP_RLC_AM, /*secure=*/0);
    cfg.t_reordering_ms = 50;

    struct pdcp_entity *e = pdcp_entity_establish(&cfg);
    CHECK(e);

    struct pdcp_delivered_sdu deliv[8];
    uint32_t n = 0; int ifail = 0;
    uint8_t pdu[8];
    for (uint32_t sn = 3; sn >= 1; sn--) {
        uint32_t len = mk_pdu(pdu, sn);
        CHECK(pdcp_rx_push(e, 100, pdu, len, deliv, 8, &n, &ifail) == 0);
        CHECK(n == 0);        /* COUNT 0 is missing, nothing delivers */
    }
    CHECK(pdcp_t_reordering_running(e));

    n = 0;
    CHECK(pdcp_rx_tick(e, 200, deliv, 8, &n) == 0);
    CHECK(n == 3);
    CHECK(deliv[0].count == 1 && deliv[1].count == 2 && deliv[2].count == 3);
    CHECK(pdcp_rx_deliv(e) == 4);

    pdcp_entity_release(e);
    printf("PASS reordering_expiry_is_ascending\n");
}

/* §5.2.2.1: the outOfOrderDelivery bullet is one of the list, not an
 * exit from it — RX_DELIV still advances and nothing is delivered
 * twice. */
static void test_out_of_order_advances_rx_deliv(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, PDCP_RLC_UM, /*secure=*/0);
    cfg.t_reordering_ms = 50;
    cfg.out_of_order_delivery = 1;

    struct pdcp_entity *e = pdcp_entity_establish(&cfg);
    CHECK(e);

    struct pdcp_delivered_sdu deliv[8];
    uint32_t n = 0; int ifail = 0;
    uint8_t pdu[8];

    /* SN 1 first: delivered immediately, but RX_DELIV stays at 0. */
    uint32_t len = mk_pdu(pdu, 1);
    CHECK(pdcp_rx_push(e, 100, pdu, len, deliv, 8, &n, &ifail) == 0);
    CHECK(n == 1 && deliv[0].count == 1);
    CHECK(pdcp_rx_deliv(e) == 0);
    CHECK(pdcp_rx_next(e) == 2);

    /* SN 0 closes the gap: it is delivered, and RX_DELIV walks past
     * both — without re-delivering COUNT 1. */
    n = 0;
    len = mk_pdu(pdu, 0);
    CHECK(pdcp_rx_push(e, 110, pdu, len, deliv, 8, &n, &ifail) == 0);
    CHECK(n == 1 && deliv[0].count == 0);
    CHECK(pdcp_rx_deliv(e) == 2);
    CHECK(!pdcp_t_reordering_running(e));

    pdcp_entity_release(e);
    printf("PASS out_of_order_advances_rx_deliv\n");
}

/* §5.16.2: a peer's SN gap report unblocks RX_DELIV over the COUNTs it
 * says were discarded, rather than being applied to our TX buffer. */
static void test_sn_gap_report_unblocks_rx(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, PDCP_RLC_AM, /*secure=*/0);
    cfg.t_reordering_ms = 50;

    struct pdcp_entity *e = pdcp_entity_establish(&cfg);
    CHECK(e);

    struct pdcp_delivered_sdu deliv[8];
    uint32_t n = 0; int ifail = 0;
    uint8_t pdu[8];

    /* COUNT 1 arrives, COUNT 0 never will. */
    uint32_t len = mk_pdu(pdu, 1);
    CHECK(pdcp_rx_push(e, 100, pdu, len, deliv, 8, &n, &ifail) == 0);
    CHECK(n == 0 && pdcp_rx_deliv(e) == 0);

    /* Peer reports FDC = 0 with an empty discard bitmap: COUNT 0 is
     * discarded (§5.16.2 counts FDC itself as discarded). */
    uint8_t rep[16]; uint32_t rep_len = 0;
    CHECK(pdcp_sn_gap_encode(0, NULL, 0, rep, sizeof(rep), &rep_len) == 0);

    n = 0;
    CHECK(pdcp_rx_dispatch_control(e, 120, rep, rep_len,
                                   deliv, 8, &n) == 1);
    CHECK(n == 1 && deliv[0].count == 1);
    CHECK(pdcp_rx_deliv(e) == 2);
    CHECK(!pdcp_t_reordering_running(e));

    pdcp_entity_release(e);
    printf("PASS sn_gap_report_unblocks_rx\n");
}

int main(void) {
    /* The entity refuses to establish without a storage policy (TS
     * 38.323 sizes nothing; the CU-UP states its own at gnb_up_init).
     * The test states one explicitly: slot counts sized for these
     * round trips, the SN-gap bitmap covering the rx slots, the
     * 38.323 §4.3.1 9000-byte SDU ceiling, and a scratch overhead above
     * the largest EHC-stored header (18 octets, 802.1Q). */
    CHECK(pdcp_entity_set_storage_policy(64u, 64u, 64u,
                                         PDCP_MAX_SUPPORTED_SDU_BYTES, 64u) == 0);
    test_algorithm_capability_gate();
    test_sdap_header_not_ciphered();
    test_no_sdap_header_all_ciphered();
    test_mrb_has_no_security();
    test_reordering_expiry_is_ascending();
    test_out_of_order_advances_rx_deliv();
    test_sn_gap_report_unblocks_rx();
    return 0;
}
