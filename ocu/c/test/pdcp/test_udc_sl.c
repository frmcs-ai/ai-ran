/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_udc_sl.c — Ph 64 coverage:
 *   1. RoHC UO-0/UO-1 compressed packet types (per-packet gain).
 *   2. UDC DEFLATE engine (byte-continuous buffer, FR, cks desync).
 *   3. Entity-level UDC on the Uu TX/RX path.
 *   4. Sidelink ROHC end-to-end (SL DRB, IP SDU).
 */
#include "pdcp/pdcp_rohc.h"
#include "pdcp/pdcp_udc.h"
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

/* IPv4+UDP builder: 5-tuple fixed, ipid + csum caller-controlled. */
static uint32_t build_udp(uint8_t *out, uint16_t ipid, uint16_t csum) {
    memset(out, 0, 36);
    out[0] = 0x45;
    out[2] = 0; out[3] = 36;
    out[4] = (uint8_t)(ipid >> 8); out[5] = (uint8_t)ipid;
    out[6] = 0x40;
    out[8] = 64; out[9] = 17;
    out[12] = 10; out[15] = 1;
    out[16] = 10; out[19] = 2;
    out[20] = 0x30; out[21] = 0x39;   /* 12345 */
    out[22] = 0xD4; out[23] = 0x31;   /* 54321 */
    out[24] = 0; out[25] = 16;
    out[26] = (uint8_t)(csum >> 8); out[27] = (uint8_t)csum;
    memcpy(out + 28, "payload!", 8);
    return 36;
}

static void test_rohc_uo_gain(void) {
    struct rohc_compressor *c = rohc_compressor_new(16);
    struct rohc_decompressor *d = rohc_decompressor_new(16);
    CHECK(c && d);
    CHECK(rohc_compressor_enable_profile(c, ROHC_PROFILE_UDP_IP) == 0);
    CHECK(rohc_decompressor_enable_profile(d, ROHC_PROFILE_UDP_IP) == 0);

    uint8_t in[64], enc[128], dec[128];
    uint32_t in_len, enc_len, dec_len;

    /* Packet 1: fresh context → IR (large). */
    in_len = build_udp(in, 100, 0xABCD);
    CHECK(rohc_compress(c, in, in_len, enc, sizeof(enc), &enc_len) == 0);
    CHECK(enc[0] == 0xFC);
    CHECK(rohc_decompress(d, enc, enc_len, dec, sizeof(dec), &dec_len) == 0);
    CHECK(dec_len == in_len && memcmp(dec, in, in_len) == 0);
    uint32_t ir_len = enc_len;

    /* Packet 2: IP-ID +1, csum unchanged → UO-0 (3-byte header). */
    in_len = build_udp(in, 101, 0xABCD);
    CHECK(rohc_compress(c, in, in_len, enc, sizeof(enc), &enc_len) == 0);
    CHECK(enc[0] == 0x00);
    CHECK(enc_len == 3u + 8u);          /* header + payload only */
    CHECK(enc_len < ir_len);
    CHECK(rohc_decompress(d, enc, enc_len, dec, sizeof(dec), &dec_len) == 0);
    CHECK(dec_len == in_len && memcmp(dec, in, in_len) == 0);

    /* Packet 3: csum changed → UO-1 (7-byte header). */
    in_len = build_udp(in, 102, 0x1111);
    CHECK(rohc_compress(c, in, in_len, enc, sizeof(enc), &enc_len) == 0);
    CHECK(enc[0] == 0xA0);
    CHECK(enc_len == 7u + 8u);
    CHECK(rohc_decompress(d, enc, enc_len, dec, sizeof(dec), &dec_len) == 0);
    CHECK(dec_len == in_len && memcmp(dec, in, in_len) == 0);

    struct rohc_stats st;
    rohc_compressor_stats(c, &st);
    CHECK(st.udp_ip_uo0 == 1 && st.udp_ip_uo1 == 1);
    rohc_decompressor_stats(d, &st);
    CHECK(st.udp_ip_uo0 == 1 && st.udp_ip_uo1 == 1);

    rohc_compressor_destroy(c);
    rohc_decompressor_destroy(d);
}

static void test_udc_engine(void) {
    struct udc_ctx *tx = udc_ctx_new();
    struct udc_ctx *rx = udc_ctx_new();
    CHECK(tx && rx);

    const char *sdu = "GET /telemetry HTTP/1.1\r\nHost: frmcs.example\r\n\r\n";
    uint32_t sdu_len = (uint32_t)strlen(sdu);
    uint8_t comp[512], plain[512];
    uint32_t comp_len, plain_len;
    int fr; uint8_t cks;

    /* First SDU: FR=1 (fresh buffer). */
    CHECK(udc_compress(tx, (const uint8_t *)sdu, sdu_len,
                       comp, sizeof(comp), &comp_len, &fr, &cks) == 0);
    CHECK(fr == 1);
    CHECK(udc_decompress(rx, fr, cks, comp, comp_len,
                         plain, sizeof(plain), &plain_len) == 0);
    CHECK(plain_len == sdu_len && memcmp(plain, sdu, sdu_len) == 0);
    uint32_t first_len = comp_len;

    /* Repeat SDU: the shared history must shrink it well below the
     * first occurrence — this is UDC's cross-packet gain. */
    CHECK(udc_compress(tx, (const uint8_t *)sdu, sdu_len,
                       comp, sizeof(comp), &comp_len, &fr, &cks) == 0);
    CHECK(fr == 0);
    CHECK(comp_len < first_len);
    CHECK(comp_len < sdu_len / 2);
    CHECK(udc_decompress(rx, fr, cks, comp, comp_len,
                         plain, sizeof(plain), &plain_len) == 0);
    CHECK(plain_len == sdu_len && memcmp(plain, sdu, sdu_len) == 0);

    /* Desync: skip a compressed PDU.
     *
     * TS 38.323 B.2.2.3 makes this a WEAK check by construction: "The
     * checksum is derived from the values of the first 4 bytes and the
     * last 4 bytes in the whole compression buffer", and it is four
     * bits wide. So a loss is only visible when it moves one of those
     * eight bytes -- and the lost PDU has to carry different content
     * for that to happen. Repeating the identical SDU leaves the first
     * four bytes and the last four bytes exactly where they were, so
     * both ends compute the same checksum and the desync is invisible;
     * this test used to feed the same SDU and assert the loss was
     * caught, which the clause does not promise.
     *
     * The substitute below has to differ in its LAST FOUR BYTES, not
     * merely in its content: an "other" that still ended in CRLFCRLF
     * left the buffer tail identical and the checksums still matched.
     * Here the tail is "ical" (nibble sum 6+9+6+3+6+1+6+12 = 49)
     * against the SDU's CRLFCRLF (0+13+0+10+0+13+0+10 = 46), so the
     * two sums differ by 3 and the 4-bit field separates them.
     *
     * Even with different content the check is 4 bits, so a real
     * implementation cannot rely on it alone -- UDC feedback (FU/FR)
     * is what actually recovers. */
    const char *other = "POST /alarm HTTP/1.1\r\nHost: frmcs.example\r\nseverity=critical";
    uint8_t lost[512]; uint32_t lost_len;
    CHECK(udc_compress(tx, (const uint8_t *)other, (uint32_t)strlen(other),
                       lost, sizeof(lost), &lost_len, &fr, &cks) == 0);
    /* ...and the next PDU after the loss: */
    CHECK(udc_compress(tx, (const uint8_t *)sdu, sdu_len,
                       comp, sizeof(comp), &comp_len, &fr, &cks) == 0);
    CHECK(udc_decompress(rx, fr, cks, comp, comp_len,
                         plain, sizeof(plain), &plain_len) == -EBADMSG);

    /* FR reset recovers the pair. */
    CHECK(udc_ctx_reset(tx) == 0);
    CHECK(udc_compress(tx, (const uint8_t *)sdu, sdu_len,
                       comp, sizeof(comp), &comp_len, &fr, &cks) == 0);
    CHECK(fr == 1);
    CHECK(udc_decompress(rx, fr, cks, comp, comp_len,
                         plain, sizeof(plain), &plain_len) == 0);
    CHECK(plain_len == sdu_len && memcmp(plain, sdu, sdu_len) == 0);

    udc_ctx_free(tx);
    udc_ctx_free(rx);
}

static void mk_cfg(struct pdcp_config *cfg, enum pdcp_rb_type rb,
                   uint8_t bearer, uint8_t dir_ul) {
    memset(cfg, 0, sizeof(*cfg));
    cfg->rb_type = rb;
    cfg->rlc_mode = PDCP_RLC_AM;
    cfg->sn_size = PDCP_SN18;
    cfg->cipher_alg = PDCP_NEA0;
    cfg->integ_alg = PDCP_NIA0;
    cfg->bearer = bearer;
    cfg->direction_ul = dir_ul;
}

static void test_entity_udc_path(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, 1, 0);
    cfg.udc_enabled = 1;

    struct pdcp_entity *tx = pdcp_entity_establish(&cfg);
    /* The far end of the flow transmits the opposite direction
     * (TS 33.501 D.2.1.1). */
    struct pdcp_config peer = cfg;
    peer.direction_ul = (uint8_t)!cfg.direction_ul;
    struct pdcp_entity *rx = pdcp_entity_establish(&peer);
    CHECK(tx && rx);

    const char *sdu = "repetitive telemetry frame 0001 repetitive telemetry frame";
    uint32_t sdu_len = (uint32_t)strlen(sdu);
    struct pdcp_delivered_sdu deliv[4];
    uint32_t n; int ifail;

    uint32_t first_pdu_len = 0;
    for (int i = 0; i < 3; i++) {
        uint8_t pdu[2048]; uint32_t pdu_len = 0;
        CHECK(pdcp_tx_submit_sdu(tx, 1000 + i, (const uint8_t *)sdu, sdu_len,
                                 pdu, sizeof(pdu), &pdu_len) == 0);
        if (i == 0) first_pdu_len = pdu_len;
        n = 0; ifail = 0;
        CHECK(pdcp_rx_push(rx, 1000 + i, pdu, pdu_len, deliv, 4, &n, &ifail) == 0);
        CHECK(ifail == 0 && n == 1);
        CHECK(deliv[0].len == sdu_len);
        CHECK(memcmp(deliv[0].sdu, sdu, sdu_len) == 0);
        if (i > 0) CHECK(pdu_len < first_pdu_len);  /* history gain */
    }

    pdcp_entity_release(tx);
    pdcp_entity_release(rx);
}

static int entity_udc_flags(const uint8_t *pdu, uint32_t pdu_len,
                            int *fu, int *fr) {
    struct pdcp_data_hdr hdr;
    const uint8_t *data = NULL, *block = NULL;
    uint32_t data_len = 0, block_len = 0;
    uint8_t checksum = 0;
    int rc = pdcp_data_decode(PDCP_PDU_DRB_MRB_SN18, PDCP_SN18, 0,
                              pdu, pdu_len, &hdr, &data, &data_len);
    if (rc != 0) return rc;
    return pdcp_udc_decode(data, data_len, fu, fr, &checksum,
                           &block, &block_len);
}

static void test_udc_feedback_resets_tx_buffer(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_DRB, 1, 1);
    cfg.udc_enabled = 1;
    struct pdcp_entity *e = pdcp_entity_establish(&cfg);
    CHECK(e);

    const uint8_t sdu[] = "repetitive UDC feedback reset payload";
    uint8_t pdu[512], fb[8];
    uint32_t pdu_len = 0, fb_len = 0, n = 0;
    int fu = 0, fr = 0;

    CHECK(pdcp_tx_submit_sdu(e, 1, sdu, sizeof(sdu) - 1u,
                             pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(entity_udc_flags(pdu, pdu_len, &fu, &fr) == 0);
    CHECK(fu == 1 && fr == 1);

    CHECK(pdcp_tx_submit_sdu(e, 2, sdu, sizeof(sdu) - 1u,
                             pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(entity_udc_flags(pdu, pdu_len, &fu, &fr) == 0);
    CHECK(fu == 1 && fr == 0);

    /* Local TS 38.323 v19.1.0 clause 6.3.14: FE=0 means no error. */
    CHECK(pdcp_udc_fb_encode(0, fb, sizeof(fb), &fb_len) == 0);
    CHECK(pdcp_rx_dispatch_control(e, 3, fb, fb_len, NULL, 0, &n) == 1);
    CHECK(pdcp_tx_submit_sdu(e, 4, sdu, sizeof(sdu) - 1u,
                             pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(entity_udc_flags(pdu, pdu_len, &fu, &fr) == 0);
    CHECK(fu == 1 && fr == 0);

    /* FE=1 requires a compression-buffer reset; the next PDU carries FR=1. */
    CHECK(pdcp_udc_fb_encode(1, fb, sizeof(fb), &fb_len) == 0);
    CHECK(pdcp_rx_dispatch_control(e, 5, fb, fb_len, NULL, 0, &n) == 1);
    CHECK(pdcp_tx_submit_sdu(e, 6, sdu, sizeof(sdu) - 1u,
                             pdu, sizeof(pdu), &pdu_len) == 0);
    CHECK(entity_udc_flags(pdu, pdu_len, &fu, &fr) == 0);
    CHECK(fu == 1 && fr == 1);

    pdcp_entity_release(e);
}

static void test_sidelink_rohc(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, PDCP_RB_SL_DRB, 3, 1);

    struct pdcp_entity *tx = pdcp_entity_establish(&cfg);
    /* The far end of the flow transmits the opposite direction
     * (TS 33.501 D.2.1.1). */
    struct pdcp_config peer = cfg;
    peer.direction_ul = (uint8_t)!cfg.direction_ul;
    struct pdcp_entity *rx = pdcp_entity_establish(&peer);
    CHECK(tx && rx);

    uint8_t ip[64];
    struct pdcp_delivered_sdu deliv[4];
    uint32_t n; int ifail;

    uint32_t first_pdu_len = 0;
    for (int i = 0; i < 3; i++) {
        uint32_t ip_len = build_udp(ip, (uint16_t)(500 + i), 0xBEEF);
        uint8_t pdu[2048]; uint32_t pdu_len = 0;
        CHECK(pdcp_sl_tx_submit_sdu(tx, 2000 + i, PDCP_SDU_IP, /*knrp=*/7,
                                    ip, ip_len, pdu, sizeof(pdu), &pdu_len) == 0);
        if (i == 0) first_pdu_len = pdu_len;
        /* Packets 2+ ride UO-0 (IP-ID +1, csum fixed) → smaller PDU. */
        if (i > 0) CHECK(pdu_len < first_pdu_len);
        n = 0; ifail = 0;
        CHECK(pdcp_rx_push(rx, 2000 + i, pdu, pdu_len, deliv, 4, &n, &ifail) == 0);
        CHECK(ifail == 0 && n == 1);
        CHECK(deliv[0].len == ip_len);
        CHECK(memcmp(deliv[0].sdu, ip, ip_len) == 0);
    }

    pdcp_entity_release(tx);
    pdcp_entity_release(rx);
}

int main(void) {
    test_rohc_uo_gain();    printf("PASS rohc_uo_gain\n");
    test_udc_engine();      printf("PASS udc_engine\n");
    test_entity_udc_path(); printf("PASS entity_udc_path\n");
    test_udc_feedback_resets_tx_buffer(); printf("PASS udc_feedback_reset\n");
    test_sidelink_rohc();   printf("PASS sidelink_rohc\n");
    return 0;
}
