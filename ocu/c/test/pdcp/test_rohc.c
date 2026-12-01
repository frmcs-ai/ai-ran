/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_rohc.c — RoHCv2 compressor/decompressor unit tests.
 */
#include "pdcp/pdcp_rohc.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

/* Build a minimal IPv4 + UDP packet with 5-tuple
 * src=10.0.0.1:12345 dst=10.0.0.2:54321 and an 8-byte payload. */
static uint32_t build_udp_packet(uint8_t *out) {
    /* IPv4 header (20 bytes, no options). */
    out[0] = 0x45;
    out[1] = 0x00;
    uint16_t total_len = 20 + 8 + 8;
    out[2] = (uint8_t)(total_len >> 8);
    out[3] = (uint8_t)(total_len);
    out[4] = 0x12;
    out[5] = 0x34;
    out[6] = 0x40;
    out[7] = 0x00;
    out[8] = 64;
    out[9] = 17; /* UDP */
    out[10] = 0; out[11] = 0; /* header checksum */
    /* src = 10.0.0.1 */
    out[12] = 10; out[13] = 0; out[14] = 0; out[15] = 1;
    /* dst = 10.0.0.2 */
    out[16] = 10; out[17] = 0; out[18] = 0; out[19] = 2;
    /* UDP header */
    out[20] = (uint8_t)(12345 >> 8);  out[21] = (uint8_t)(12345);
    out[22] = (uint8_t)(54321 >> 8);  out[23] = (uint8_t)(54321);
    out[24] = 0x00; out[25] = 0x10; /* UDP length = 16 */
    out[26] = 0xAB; out[27] = 0xCD; /* UDP checksum */
    /* payload */
    static const uint8_t payload[8] = { 'H','e','l','l','o','!','!','\n' };
    memcpy(out + 28, payload, sizeof(payload));
    return 28u + 8u;
}

static void test_uncompressed_roundtrip(void) {
    struct rohc_compressor *c = rohc_compressor_new(16);
    struct rohc_decompressor *d = rohc_decompressor_new(16);
    CHECK(c != NULL && d != NULL);

    /* Non-UDP packet (only ICMP header, protocol 1) → falls back to
     * profile 0x0000. */
    uint8_t in[64];
    memset(in, 0, sizeof(in));
    in[0] = 0x45; in[9] = 1; /* IPv4 ICMP */
    uint8_t enc[128];
    uint32_t enc_len = 0;
    CHECK(rohc_compress(c, in, 40, enc, sizeof(enc), &enc_len) == 0);
    /* Profile byte must be 0x00. */
    CHECK(enc[2] == 0x00u);
    uint8_t dec[128];
    uint32_t dec_len = 0;
    CHECK(rohc_decompress(d, enc, enc_len, dec, sizeof(dec), &dec_len) == 0);
    CHECK(dec_len == 40);
    CHECK(memcmp(dec, in, 40) == 0);

    rohc_compressor_destroy(c);
    rohc_decompressor_destroy(d);
}

static void test_udp_ip_roundtrip(void) {
    struct rohc_compressor *c = rohc_compressor_new(16);
    struct rohc_decompressor *d = rohc_decompressor_new(16);
    CHECK(c != NULL && d != NULL);
    CHECK(rohc_compressor_enable_profile  (c, ROHC_PROFILE_UDP_IP) == 0);
    CHECK(rohc_decompressor_enable_profile(d, ROHC_PROFILE_UDP_IP) == 0);

    uint8_t in[64];
    uint32_t in_len = build_udp_packet(in);
    uint8_t enc[128];
    uint32_t enc_len = 0;
    CHECK(rohc_compress(c, in, in_len, enc, sizeof(enc), &enc_len) == 0);
    /* Profile byte must be 0x02. */
    CHECK(enc[2] == 0x02u);

    uint8_t dec[128];
    uint32_t dec_len = 0;
    CHECK(rohc_decompress(d, enc, enc_len, dec, sizeof(dec), &dec_len) == 0);
    /* Header should match (UDP/IP 5-tuple + payload bytes). */
    /* Payload at byte 28+ */
    CHECK(dec_len == 28u + 8u);
    CHECK(memcmp(dec + 28, in + 28, 8) == 0);
    /* Verify the 5-tuple round-trips. */
    CHECK(dec[12] == 10 && dec[15] == 1);   /* src IP */
    CHECK(dec[16] == 10 && dec[19] == 2);   /* dst IP */
    uint16_t src_port = ((uint16_t)dec[20] << 8) | dec[21];
    uint16_t dst_port = ((uint16_t)dec[22] << 8) | dec[23];
    CHECK(src_port == 12345);
    CHECK(dst_port == 54321);

    rohc_compressor_destroy(c);
    rohc_decompressor_destroy(d);
}

static void test_crc_failure_detected(void) {
    struct rohc_compressor *c = rohc_compressor_new(16);
    struct rohc_decompressor *d = rohc_decompressor_new(16);
    CHECK(c != NULL && d != NULL);

    uint8_t in[40] = { 0x45, 0x00, 0,40, 0,0,0,0, 64,1, 0,0, 10,0,0,1, 10,0,0,2 };
    uint8_t enc[128];
    uint32_t enc_len = 0;
    CHECK(rohc_compress(c, in, 40, enc, sizeof(enc), &enc_len) == 0);
    /* Corrupt one byte of the payload and try to decode. */
    enc[8] ^= 0xFF;
    uint8_t dec[128]; uint32_t dec_len = 0;
    CHECK(rohc_decompress(d, enc, enc_len, dec, sizeof(dec), &dec_len) != 0);

    rohc_compressor_destroy(c);
    rohc_decompressor_destroy(d);
}

static void test_stats(void) {
    struct rohc_compressor *c = rohc_compressor_new(16);
    CHECK(c != NULL);
    CHECK(rohc_compressor_enable_profile(c, ROHC_PROFILE_UDP_IP) == 0);
    uint8_t in[64];
    uint32_t in_len = build_udp_packet(in);
    uint8_t enc[128]; uint32_t enc_len;
    rohc_compress(c, in, in_len, enc, sizeof(enc), &enc_len);
    rohc_compress(c, in, in_len, enc, sizeof(enc), &enc_len);
    struct rohc_stats st;
    rohc_compressor_stats(c, &st);
    CHECK(st.packets_in == 2);
    CHECK(st.packets_out == 2);
    CHECK(st.profile_udp_ip == 2);
    rohc_compressor_destroy(c);
}

int main(void) {
    test_uncompressed_roundtrip(); printf("PASS uncompressed_roundtrip\n");
    test_udp_ip_roundtrip();       printf("PASS udp_ip_roundtrip\n");
    test_crc_failure_detected();   printf("PASS crc_failure_detected\n");
    test_stats();                  printf("PASS stats\n");
    return 0;
}
