/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_gtp_modules.c — byte-vector tests for the new GTP-U modules:
 *   - gtp_codec (encode/decode round-trip + ECHO + END_MARKER)
 *   - pdu_session container codec
 *   - nru DL User Data + DL Delivery Status codecs
 *   - teid_table allocate / bind / lookup / release
 *
 * Compiled and run by `make test` per the CMakeLists; exits 0 on
 * success, non-zero on any FAIL.
 */
#include "gtp.h"
#include <errno.h>
#include "gtp/pdu_session.h"
#include "gtp/nru.h"
#include "gtp/teid_table.h"
#include "gtp/gtp_socket.h"

#include <arpa/inet.h>
#include <assert.h>
#include <netinet/in.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#define TEST_NRU_BUFFER_BYTES 1024u

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static void test_gtp_gpdu_roundtrip(void) {
    const uint8_t payload[] = { 'h','e','l','l','o',0,1,2,3,4 };
    uint8_t pkt[64];
    uint32_t pkt_len = 0;
    CHECK(gtp_encode_gpdu(0xCAFEBABEu, payload, sizeof(payload),
                          pkt, sizeof(pkt), &pkt_len) == 0);
    CHECK(pkt_len == GTP_HEADER_MIN_LEN + sizeof(payload));

    struct gtp_u_hdr hdr;
    const uint8_t *back;
    uint32_t back_len = 0;
    CHECK(gtp_decode(pkt, pkt_len, &hdr, &back, &back_len) == 0);
    CHECK(hdr.message_type == GTP_MSG_G_PDU);
    CHECK(hdr.teid == 0xCAFEBABEu);
    CHECK(back_len == sizeof(payload));
    CHECK(memcmp(back, payload, sizeof(payload)) == 0);
}

static void test_pdu_session_roundtrip(void) {
    /* DL: QFI=9, RQI=1, PPP=0 */
    struct pdu_session_info dl = {
        .pdu_type = PDU_SESS_PDU_TYPE_DL, .qfi = 9, .rqi = 1,
    };
    uint8_t ext[4];
    CHECK(pdu_session_encode_ext(&dl, ext) == 0);
    CHECK(ext[0] == 0x01u);                /* length in 4-octet units */
    struct pdu_session_info dec;
    CHECK(pdu_session_decode_ext(ext, &dec) == 0);
    CHECK(dec.pdu_type == PDU_SESS_PDU_TYPE_DL);
    CHECK(dec.qfi == 9);
    CHECK(dec.rqi == 1);

    /* UL: QFI=63 (max) */
    struct pdu_session_info ul = {
        .pdu_type = PDU_SESS_PDU_TYPE_UL, .qfi = 63,
    };
    CHECK(pdu_session_encode_ext(&ul, ext) == 0);
    CHECK(pdu_session_decode_ext(ext, &dec) == 0);
    CHECK(dec.pdu_type == PDU_SESS_PDU_TYPE_UL);
    CHECK(dec.qfi == 63);
}

static void test_nru_dl_user_data(void) {
    struct nru_dl_user_data in = {
        .pdu_type = NRU_PDU_TYPE_DL_USER_DATA,
        .report_polling = 1,
        .nr_pdcp_sn = 0x12345u,
    };
    uint8_t buf[TEST_NRU_BUFFER_BYTES];
    uint32_t n = 0;
    CHECK(nru_encode_dl_user_data(&in, buf, sizeof(buf), &n) == 0);
    /* Fixed part is 5 octets, but TS 38.425 5.5.3.24 requires the frame
     * length be "(n*4 - 2) octets, where n is a positive integer", so one
     * padding octet follows: 6 = 2*4 - 2. This used to assert 5, a length
     * the clause does not permit. */
    CHECK(n == 6u);
    struct nru_dl_user_data dec;
    CHECK(nru_decode_dl_user_data(buf, n, &dec) == 0);
    CHECK(dec.pdu_type == NRU_PDU_TYPE_DL_USER_DATA);
    CHECK(dec.report_polling == 1);
    CHECK(dec.nr_pdcp_sn == 0x12345u);
    CHECK(dec.dl_discard_blocks == 0);

    /* With DL discard blocks: 5-byte header + 1 count + N×4. */
    in.dl_discard_blocks   = 1;
    in.num_discard_blocks  = 2;
    in.discard_blocks[0]   = (struct nru_discard_block){ .start_pdcp_sn = 0x100u, .block_size = 3 };
    in.discard_blocks[1]   = (struct nru_discard_block){ .start_pdcp_sn = 0x3FFFFu, .block_size = 1 };
    CHECK(nru_encode_dl_user_data(&in, buf, sizeof(buf), &n) == 0);
    /* 5 + 1 + 8 = 14 = 4*4 - 2: already conformant, so no padding. */
    CHECK(n == 5u + 1u + 2u * 4u);
    CHECK(nru_decode_dl_user_data(buf, n, &dec) == 0);
    CHECK(dec.dl_discard_blocks == 1 && dec.num_discard_blocks == 2);
    CHECK(dec.discard_blocks[0].start_pdcp_sn == 0x100u && dec.discard_blocks[0].block_size == 3);
    CHECK(dec.discard_blocks[1].start_pdcp_sn == 0x3FFFFu && dec.discard_blocks[1].block_size == 1);
}

static void test_nru_dl_delivery_status(void) {
    /* Minimal: flags + mandatory buffer size + the two SNs the
     * indications above announce. */
    struct nru_dl_delivery_status in = {
        .pdu_type = NRU_PDU_TYPE_DL_DELIVERY_STATUS,
        .highest_transmitted_pdcp_sn_ind = 1,
        .highest_delivered_pdcp_sn_ind = 1,
        .highest_transmitted_pdcp_sn = 0x1ABCDu,
        .highest_delivered_pdcp_sn   = 0x1ABCAu,
        .desired_buffer_size_for_drb = 65536u,
    };
    uint8_t buf[TEST_NRU_BUFFER_BYTES];
    uint32_t n = 0;
    CHECK(nru_encode_dl_delivery_status(&in, buf, sizeof(buf), &n) == 0);
    /* 2 flags + 4 buffer + 3 delivered + 3 transmitted = 12, plus the
     * 2 padding octets 5.5.3.24 requires to reach 14 = 4*4 - 2. */
    CHECK(n == 14u);
    struct nru_dl_delivery_status dec;
    CHECK(nru_decode_dl_delivery_status(buf, n, &dec) == 0);
    CHECK(dec.highest_transmitted_pdcp_sn == 0x1ABCDu);
    CHECK(dec.highest_delivered_pdcp_sn   == 0x1ABCAu);
    CHECK(dec.desired_buffer_size_for_drb == 65536u);

    /* Full: every conditional IE + lost ranges + data rate + cause. */
    in.lost_packet_report = 1;
    in.num_lost_ranges = 2;
    in.lost_ranges[0] = (struct nru_lost_range){ .start_sn = 10, .end_sn = 12 };
    in.lost_ranges[1] = (struct nru_lost_range){ .start_sn = 0xFFFFFEu, .end_sn = 0xFFFFFFu };
    in.data_rate_ind = 1; in.desired_data_rate = 0xDEADBEEFu;
    in.cause_report = 1; in.cause_value = 7;
    in.highest_retransmitted_pdcp_sn_ind = 1; in.highest_retransmitted_pdcp_sn = 0x2222u;
    in.highest_delivered_retransmitted_pdcp_sn_ind = 1; in.highest_delivered_retransmitted_pdcp_sn = 0x1111u;
    in.final_frame_ind = 1;
    CHECK(nru_encode_dl_delivery_status(&in, buf, sizeof(buf), &n) == 0);
    /* 2(flags) + 4(buf) + 4(rate) + 1+2*6(lost=13) + 3(dlv) + 3(tx)
     * + 1(cause) + 3(dlv-retx) + 3(retx) = 36, + 2 padding = 38 */
    CHECK(n == 38u);
    CHECK(nru_decode_dl_delivery_status(buf, n, &dec) == 0);
    CHECK(dec.final_frame_ind == 1);
    CHECK(dec.data_rate_ind == 1 && dec.desired_data_rate == 0xDEADBEEFu);
    CHECK(dec.num_lost_ranges == 2);
    CHECK(dec.lost_ranges[0].start_sn == 10 && dec.lost_ranges[0].end_sn == 12);
    CHECK(dec.lost_ranges[1].start_sn == 0xFFFFFEu && dec.lost_ranges[1].end_sn == 0xFFFFFFu);
    CHECK(dec.cause_report == 1 && dec.cause_value == 7);
    CHECK(dec.highest_retransmitted_pdcp_sn == 0x2222u);
    CHECK(dec.highest_delivered_retransmitted_pdcp_sn == 0x1111u);

    /* Truncated frame must be rejected, not over-read. The last two
     * octets are 5.5.3.24 padding, which carries nothing, so the frame
     * has to lose three before a field is actually cut. */
    CHECK(nru_decode_dl_delivery_status(buf, n - 3u, &dec) == -EBADMSG);
}

static void test_teid_table(void) {
    assert(teid_table_init(4096u, 64u) == 0);
    uint32_t t1 = teid_alloc_local(42, 1);
    uint32_t t2 = teid_alloc_local(42, 2);
    CHECK(t1 != TEID_INVALID);
    CHECK(t2 != TEID_INVALID);
    CHECK(t1 != t2);

    struct sockaddr_in peer;
    memset(&peer, 0, sizeof(peer));
    peer.sin_family = AF_INET;
    peer.sin_port = htons(2152);
    inet_pton(AF_INET, "10.1.2.3", &peer.sin_addr);
    CHECK(teid_table_set_remote(t1, 0xAABBCCDDu, &peer) == 0);
    CHECK(teid_table_set_qfi(t1, 5) == 0);

    struct teid_entry e;
    CHECK(teid_lookup_local(t1, &e) == 0);
    CHECK(e.remote_teid == 0xAABBCCDDu);
    CHECK(e.qfi == 5);
    CHECK(e.ue_id == 42);
    CHECK(e.drb_id == 1);

    CHECK(teid_lookup_by_ue_drb(42, 2, &e) == 0);
    CHECK(e.local_teid == t2);

    CHECK(teid_release(t1) == 0);
    CHECK(teid_lookup_local(t1, &e) == -2 /* ENOENT */);

    CHECK(teid_release_ue(42) == 1);  /* t2 still bound */
    teid_table_shutdown();
}

/* An NR-U frame must reach the peer in an NR RAN Container extension
 * header, not as the T-PDU -- TS 38.425 4.1: "In this version of the
 * present document, NR user plane protocol data is conveyed by GTP-U
 * protocol means, more specifically, by means of the "NR RAN
 * Container" GTP-U extension header as defined in TS 29.281 [2]." The
 * test sends one to a loopback socket and inspects what arrives. */
static uint8_t  g_nru_seen[TEST_NRU_BUFFER_BYTES];
static uint32_t g_nru_seen_len = 0;
static uint8_t  g_nru_seen_type = 0xFFu;
static int      g_gpdu_calls = 0;

static void nru_sink(uint32_t teid, const struct sockaddr_in *peer,
                     uint8_t pdu_type, const uint8_t *frame, uint32_t len,
                     void *user_ctx) {
    (void)teid; (void)peer; (void)user_ctx;
    g_nru_seen_type = pdu_type;
    g_nru_seen_len  = len < sizeof(g_nru_seen) ? len : (uint32_t)sizeof(g_nru_seen);
    memcpy(g_nru_seen, frame, g_nru_seen_len);
}

static void gpdu_sink(uint32_t teid, const struct sockaddr_in *peer,
                      const uint8_t *t_pdu, uint32_t t_pdu_len,
                      uint8_t qfi, uint8_t rqi, void *user_ctx) {
    (void)teid; (void)peer; (void)t_pdu; (void)t_pdu_len;
    (void)qfi; (void)rqi; (void)user_ctx;
    g_gpdu_calls++;
}

static void test_nru_over_ran_container(void) {
    struct nru_dl_delivery_status st = {
        .pdu_type = NRU_PDU_TYPE_DL_DELIVERY_STATUS,
        .highest_delivered_pdcp_sn_ind = 1,
        .highest_delivered_pdcp_sn     = 0x2ABCu,
        .desired_buffer_size_for_drb   = 4096u,
    };
    uint8_t frame[TEST_NRU_BUFFER_BYTES];
    uint32_t frame_len = 0;
    CHECK(nru_encode_dl_delivery_status(&st, frame, sizeof(frame),
                                        &frame_len) == 0);
    /* 2 flag octets + 4 buffer size + 3 delivered SN = 9, padded to
     * 10 = 3*4 - 2 by TS 38.425 5.5.3.24. */
    CHECK(frame_len == 10u);

    struct gtp_socket *s = gtp_socket_create("127.0.0.1", 0,
                                             gpdu_sink, nru_sink, NULL,
                                             4096u, 32u);
    CHECK(s != NULL);
    uint16_t port = gtp_socket_local_port(s);
    CHECK(port != 0);
    struct sockaddr_in self;
    memset(&self, 0, sizeof(self));
    self.sin_family = AF_INET;
    self.sin_port   = htons(port);
    inet_pton(AF_INET, "127.0.0.1", &self.sin_addr);

    /* A pdu_type that disagrees with the frame is refused, not sent. */
    CHECK(gtp_socket_send_nru(s, &self, 0x1234u, NRU_PDU_TYPE_DL_USER_DATA,
                              frame, frame_len) == -EINVAL);
    /* So is a frame whose length cannot fill whole 4-octet units:
     * TS 29.281 5.2.1 requires "m+1 = n*4 octets, where n is a positive
     * integer", and 1 + len + 1 has to be that n*4. */
    CHECK(gtp_socket_send_nru(s, &self, 0x1234u,
                              NRU_PDU_TYPE_DL_DELIVERY_STATUS,
                              frame, frame_len - 1u) == -EINVAL);

    CHECK(gtp_socket_send_nru(s, &self, 0x1234u,
                              NRU_PDU_TYPE_DL_DELIVERY_STATUS,
                              frame, frame_len) == 0);
    for (int i = 0; i < 200 && g_nru_seen_len == 0; i++) {
        struct timespec ts = { .tv_sec = 0, .tv_nsec = 5 * 1000 * 1000 };
        nanosleep(&ts, NULL);
    }
    CHECK(g_nru_seen_type == NRU_PDU_TYPE_DL_DELIVERY_STATUS);
    CHECK(g_nru_seen_len == frame_len);
    CHECK(memcmp(g_nru_seen, frame, frame_len) == 0);
    /* No T-PDU accompanied it, which TS 29.281 5.2.2.6 allows: "A
     * G-PDU message with this extension header may be sent without a
     * T-PDU." So the G-PDU handler must not have been called with an
     * empty payload. */
    CHECK(g_gpdu_calls == 0);

    struct gtp_socket_stats stats;
    gtp_socket_stats_get(s, &stats);
    CHECK(stats.rx_gpdu == 1);
    gtp_socket_destroy(s);
}

int main(void) {
    test_gtp_gpdu_roundtrip();     printf("PASS gtp_gpdu_roundtrip\n");
    test_pdu_session_roundtrip();  printf("PASS pdu_session_roundtrip\n");
    test_nru_dl_user_data();       printf("PASS nru_dl_user_data\n");
    test_nru_dl_delivery_status(); printf("PASS nru_dl_delivery_status\n");
    test_nru_over_ran_container(); printf("PASS nru_over_ran_container\n");
    test_teid_table();             printf("PASS teid_table\n");
    return 0;
}
