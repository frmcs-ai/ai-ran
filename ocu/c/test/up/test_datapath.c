/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_datapath.c — end-to-end CU-UP L2 worker transform test.
 *
 * Proves the P0 fix: the DL/UL data-path transforms (l2_dl_transform /
 * l2_ul_transform) actually apply SDAP encap/decap and real PDCP
 * ciphering + integrity (NEA2 / NIA2, TS 33.501) — not pass-through.
 *
 *   DL: plaintext → l2_dl_transform (SDAP §6.2.2.2 + PDCP §5.2.1) →
 *       ciphertext; a peer PDCP-RX entity deciphers + verifies MAC-I,
 *       SDAP-decodes back to the plaintext + QFI. A tampered byte is
 *       caught as an integrity failure (§5.9).
 *   UL: a peer PDCP-TX entity builds a ciphered UL PDU over an SDAP
 *       UL header; l2_ul_transform deciphers + strips SDAP → plaintext.
 */
#include "l2_worker.h"
#include "up_api.h"
#include "pdcp/pdcp_ent_table.h"
#include "pdcp/pdcp_entity.h"
#include "pdcp/pdcp_codec.h"
#include "common/ue_table.h"
#include "common/cmds.h"
#include "sdap.h"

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

static const uint8_t CK[16] = { 0x11,0x22,0x33,0x44,0x55,0x66,0x77,0x88,
                                0x99,0xaa,0xbb,0xcc,0xdd,0xee,0xff,0x00 };
static const uint8_t IK[16] = { 0xa0,0xb1,0xc2,0xd3,0xe4,0xf5,0x06,0x17,
                                0x28,0x39,0x4a,0x5b,0x6c,0x7d,0x8e,0x9f };

static void activate_test_ues(void) {
    const uint32_t ids[] = {1u, 2u, 3u, 10u, 11u, 50u, 51u};
    for (size_t i = 0; i < sizeof(ids) / sizeof(ids[0]); i++) {
        CHECK(ue_create(ids[i], NULL, 0u) == 0);
    }
}

static void mk_cfg(struct pdcp_config *c, uint8_t bearer, uint8_t dir_ul) {
    memset(c, 0, sizeof(*c));
    c->rb_type      = PDCP_RB_DRB;
    c->rlc_mode     = PDCP_RLC_AM;
    c->sn_size      = PDCP_SN12;
    c->cipher_alg   = PDCP_NEA2;
    memcpy(c->cipher_key, CK, 16);
    c->integ_alg    = PDCP_NIA2;
    memcpy(c->integ_key, IK, 16);
    c->bearer       = bearer;
    c->direction_ul = dir_ul;
}

/* mem-contains: is `needle` present as a contiguous run in `hay`? */
static int contains(const uint8_t *hay, uint32_t hlen,
                    const uint8_t *needle, uint32_t nlen) {
    if (nlen == 0 || nlen > hlen) return 0;
    for (uint32_t i = 0; i + nlen <= hlen; i++)
        if (memcmp(hay + i, needle, nlen) == 0) return 1;
    return 0;
}

/* UL sink capture. */
struct cap { uint8_t buf[4096]; uint32_t len; uint32_t n; uint32_t ue; uint8_t drb; };
static void cap_sink(void *user, uint32_t ue, uint8_t drb,
                     const uint8_t *sdu, uint32_t len) {
    struct cap *c = (struct cap *)user;
    c->ue = ue; c->drb = drb;
    if (len <= sizeof(c->buf)) { memcpy(c->buf, sdu, len); c->len = len; }
    c->n++;
}

static void test_dl(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, /*bearer=*/2, /*dir_ul=*/0);   /* gNB entity: transmits DL */

    /* gNB entity (found by l2_dl_transform) and the UE's entity for the
     * same bearer: same keys, opposite transmit flow (TS 33.501 D.2.1.1
     * — the UE transmits uplink and so receives our downlink with
     * DIRECTION 1). */
    CHECK(pdcp_ent_establish(1, 3, &cfg) != NULL);
    struct pdcp_config ue_cfg;
    mk_cfg(&ue_cfg, /*bearer=*/2, /*dir_ul=*/1);
    struct pdcp_entity *ue_rx = pdcp_ent_establish(2, 3, &ue_cfg);
    CHECK(ue_rx != NULL);

    const uint8_t plain[] = "the quick brown fox jumps over 5G";
    const uint32_t plen = (uint32_t)sizeof(plain) - 1;
    const uint8_t qfi = 5;

    uint8_t out[4096];
    uint32_t out_len = 0;
    CHECK(l2_dl_transform(1, 3, qfi, /*now=*/1000, plain, plen,
                          out, sizeof(out), &out_len) == 0);

    /* Ciphered + framed: longer than the SDU and the plaintext must
     * not appear verbatim (SDAP header + payload are enciphered). */
    CHECK(out_len > plen);
    CHECK(!contains(out, out_len, plain, plen));

    /* Peer deciphers + verifies MAC-I → recovers the SDAP DL PDU. */
    struct pdcp_delivered_sdu deliv[4];
    uint32_t n = 0; int ifail = 0;
    CHECK(pdcp_rx_push(ue_rx, 1000, out, out_len, deliv, 4, &n, &ifail) == 0);
    CHECK(ifail == 0);
    CHECK(n == 1);

    /* SDAP-decode the delivered PDU → original plaintext + QFI. */
    int rdi, rqi; uint8_t got_qfi; const uint8_t *data; uint32_t dlen;
    CHECK(sdap_dl_decode(deliv[0].sdu, deliv[0].len,
                         &rdi, &rqi, &got_qfi, &data, &dlen) == 0);
    CHECK(got_qfi == qfi);
    CHECK(dlen == plen);
    CHECK(memcmp(data, plain, plen) == 0);

    /* Tamper detection: flip a byte, feed a fresh RX entity → MAC-I
     * failure (§5.9). */
    struct pdcp_entity *ue_rx2 = pdcp_ent_establish(3, 3, &cfg);
    CHECK(ue_rx2 != NULL);
    uint8_t bad[4096];
    memcpy(bad, out, out_len);
    bad[out_len - 1] ^= 0xFF;
    n = 0; ifail = 0;
    (void)pdcp_rx_push(ue_rx2, 1000, bad, out_len, deliv, 4, &n, &ifail);
    CHECK(ifail == 1);

    /* Ph 63: the counter-check COUNT snapshot tracks the traffic —
     * the gNB TX entity advanced TX_NEXT, the UE RX entity RX_NEXT. */
    uint32_t tx_next = 0, rx_next = 0;
    CHECK(pdcp_ent_get_counts(1, 3, &tx_next, &rx_next) == 0);
    CHECK(tx_next == 1);
    CHECK(pdcp_ent_get_counts(2, 3, &tx_next, &rx_next) == 0);
    CHECK(rx_next == 1);
    CHECK(pdcp_ent_get_counts(99, 3, &tx_next, &rx_next) != 0); /* no entity */

    printf("  DL: SDAP+PDCP(NEA2/NIA2) applied, round-trip OK, tamper caught\n");
}

static void test_ul(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, /*bearer=*/4, /*dir_ul=*/0);   /* gNB entity: receives UL */

    /* gNB entity (found by l2_ul_transform) receives the uplink with
     * DIRECTION 0; the UE's entity transmits it (dir_ul = 1). */
    CHECK(pdcp_ent_establish(10, 4, &cfg) != NULL);
    struct pdcp_config ue_cfg;
    mk_cfg(&ue_cfg, /*bearer=*/4, /*dir_ul=*/1);
    struct pdcp_entity *ue_tx = pdcp_ent_establish(11, 4, &ue_cfg);
    CHECK(ue_tx != NULL);

    const uint8_t plain[] = "uplink payload from the UE";
    const uint32_t plen = (uint32_t)sizeof(plain) - 1;
    const uint8_t qfi = 6;

    /* UE builds the UL PDU: SDAP UL header (§6.2.2.3) then PDCP TX. */
    uint8_t sdap_pdu[4096]; uint32_t sdap_len = 0;
    CHECK(sdap_ul_encode(qfi, plain, plen, sdap_pdu, sizeof(sdap_pdu),
                         &sdap_len) == 0);
    uint8_t ul_pdu[4096]; uint32_t ul_len = 0;
    CHECK(pdcp_tx_submit_sdu(ue_tx, 2000, sdap_pdu, sdap_len,
                             ul_pdu, sizeof(ul_pdu), &ul_len) == 0);
    CHECK(!contains(ul_pdu, ul_len, plain, plen));   /* ciphered */

    /* gNB UL transform: decipher + verify + SDAP-decap → plaintext. */
    struct cap c; memset(&c, 0, sizeof(c));
    int rc = l2_ul_transform(10, 4, qfi, 2000, ul_pdu, ul_len, cap_sink, &c);
    CHECK(rc == 1);
    CHECK(c.n == 1);
    CHECK(c.len == plen);
    CHECK(memcmp(c.buf, plain, plen) == 0);

    printf("  UL: PDCP decipher/verify + SDAP decap, round-trip OK\n");
}

/* Ph 70: the race-safe find+transform wrappers — -ENOENT when no
 * entity is bound, real transform when bound.
 * The lock they hold closes the CP-IPC-release-vs-L2-worker-use UAF. */
static void test_locked_wrappers(void) {
    struct pdcp_config cfg;
    mk_cfg(&cfg, /*bearer=*/2, /*dir_ul=*/0);
    const uint8_t sdu[] = "locked-wrapper-payload";
    const uint32_t slen = (uint32_t)sizeof(sdu) - 1;
    uint8_t out[512];
    uint32_t out_len = 0;

    /* No entity for (99,9): both the table wrapper and public transform
     * fail closed. Missing state must never be inferred as NEA0/NIA0. */
    CHECK(pdcp_ent_tx_submit(99, 9, 1000, sdu, slen,
                             out, sizeof(out), &out_len) == -ENOENT);
    CHECK(l2_dl_transform(99, 9, 0xFFu, 1000, sdu, slen,
                          out, sizeof(out), &out_len) == -ENOENT);
    struct cap missing = {0};
    CHECK(l2_ul_transform(99, 9, 0xFFu, 1000, sdu, slen,
                          cap_sink, &missing) == -ENOENT);
    CHECK(missing.n == 0);

    /* Bound entity: the submit ciphers + frames (output != plaintext). */
    CHECK(pdcp_ent_establish(50, 6, &cfg) != NULL);
    CHECK(pdcp_ent_tx_submit(50, 6, 1000, sdu, slen,
                             out, sizeof(out), &out_len) == 0);
    CHECK(out_len > slen);
    CHECK(!contains(out, out_len, sdu, slen));

    /* Round-trip through the RX wrapper (matching keys/bearer/dir). */
    struct pdcp_entity *rx = pdcp_ent_establish(51, 6, &cfg);
    CHECK(rx != NULL);
    struct pdcp_delivered_sdu deliv[4];
    uint32_t n = 0; int ifail = 0;
    /* rx entity is (51,6); push into it directly via the wrapper. */
    CHECK(pdcp_ent_rx_push(51, 6, 1000, out, out_len,
                           deliv, 4, &n, &ifail) == 0);
    CHECK(ifail == 0 && n == 1);
    CHECK(deliv[0].len == slen);
    CHECK(memcmp(deliv[0].sdu, sdu, slen) == 0);

    /* Unknown RX entity → -ENOENT. */
    CHECK(pdcp_ent_rx_push(77, 6, 1000, out, out_len,
                           deliv, 4, &n, &ifail) == -ENOENT);

    printf("  wrappers: missing entity dropped, cipher+round-trip bound\n");
}

/* The SDU envelope is DERIVED from the CU-UP's own rule, not restated:
 * gnb_up_init accepts max_user_plane_sdu_bytes up to ring_slot_bytes −
 * sizeof(uint32_t) − sizeof(struct cmd_dl_sdu_hdr), and refuses a ring
 * slot smaller than its largest fixed command. A 128-byte slot used to
 * be enough for that command set; it no longer is, so the test states a
 * 256-byte slot and computes the boundary from the header size. */
#define ENV_RING_SLOT_BYTES 256u
#define ENV_SDU_BYTES (ENV_RING_SLOT_BYTES - (uint32_t)sizeof(uint32_t) - \
                       (uint32_t)sizeof(struct cmd_dl_sdu_hdr))

static void test_configured_payload_envelope(void) {
    const gnb_up_config_t cfg = {
        .cmd_ring_slots = 8u,
        .event_ring_slots = 8u,
        .dl_in_ring_slots = 8u,
        .ul_out_ring_slots = 8u,
        .f1u_rx_ring_slots = 8u,
        .n3_rx_ring_slots = 8u,
        .max_active_ues = 2u,
        .ring_slot_bytes = ENV_RING_SLOT_BYTES,
        .max_user_plane_sdu_bytes = ENV_SDU_BYTES,
        /* gnb_up_init validates every capacity explicitly (no defaults);
         * the envelope test only needs them consistent with its SDU
         * ceiling and ring slot. */
        .teid_table_entries = 16u,
        .teid_allocation_attempts = 4u,
        .pdcp_tx_slots = 8u,
        .pdcp_rx_slots = 8u,
        .pdcp_control_bitmap_bytes = 8u,
        .pdcp_codec_scratch_overhead_bytes = 64u,
        .l2_delivery_batch = 4u,
        .l2_idle_nanoseconds = 1000u,
        .gtpu_datagram_bytes = ENV_SDU_BYTES,
        .sdap_max_drbs_per_session = 4u,
        .pdcp_max_entities_per_ue = 4u,
        .sdap_max_sessions_per_ue = 2u,
    };
    gnb_up_config_t invalid = cfg;
    invalid.max_user_plane_sdu_bytes = ENV_SDU_BYTES + 1u;
    invalid.gtpu_datagram_bytes = ENV_SDU_BYTES + 1u;
    CHECK(gnb_up_init(&invalid) == -EINVAL);
    invalid.ring_slot_bytes = 16384u;
    invalid.max_user_plane_sdu_bytes =
        PDCP_MAX_SUPPORTED_SDU_BYTES + 1u;
    invalid.gtpu_datagram_bytes = invalid.max_user_plane_sdu_bytes;
    CHECK(gnb_up_init(&invalid) == -EINVAL);
    CHECK(gnb_up_init(&cfg) == 0);

    uint8_t payload[ENV_SDU_BYTES + 1u];
    memset(payload, 0, sizeof(payload));
    CHECK(gnb_up_dl_sdu(UINT32_MAX, 1u, 1u, payload, ENV_SDU_BYTES) == 0);
    CHECK(gnb_up_dl_sdu(UINT32_MAX, 1u, 1u, payload, ENV_SDU_BYTES + 1u) == -E2BIG);
    CHECK(gnb_up_ue_context_setup(UINT32_MAX, payload, ENV_SDU_BYTES) == 0);
    CHECK(gnb_up_ue_context_setup(UINT32_MAX, payload, ENV_SDU_BYTES + 1u) == -E2BIG);
    gnb_up_shutdown();
    printf("  envelope: exact boundary accepted, N+1 rejected\n");
}

int main(void) {
    const gnb_up_config_t cfg = {
        .cmd_ring_slots = 64u,
        .event_ring_slots = 256u,
        .dl_in_ring_slots = 256u,
        .ul_out_ring_slots = 256u,
        .f1u_rx_ring_slots = 256u,
        .n3_rx_ring_slots = 256u,
        .max_active_ues = 1024u,
        .ring_slot_bytes = 4096u,
        .max_user_plane_sdu_bytes = 2000u,
        /* Explicit capacities gnb_up_init requires (it validates each
         * one; nothing is defaulted). */
        .teid_table_entries = 4096u,
        .teid_allocation_attempts = 8u,
        .pdcp_tx_slots = 64u,
        .pdcp_rx_slots = 64u,
        .pdcp_control_bitmap_bytes = 64u,
        .pdcp_codec_scratch_overhead_bytes = 64u,
        .l2_delivery_batch = 8u,
        .l2_idle_nanoseconds = 1000u,
        .gtpu_datagram_bytes = 2048u,
        .sdap_max_drbs_per_session = 4u,
        .pdcp_max_entities_per_ue = 8u,
        .sdap_max_sessions_per_ue = 4u,
    };
    gnb_up_config_t invalid = cfg;
    invalid.dl_in_ring_slots = 63u;
    gnb_up_config_t invalid_keepalive = cfg;
    invalid_keepalive.gtpu_keepalive_enabled = 1u;
    invalid_keepalive.gtpu_keepalive_poll_ms = 5000u;
    invalid_keepalive.gtpu_keepalive_echo_period_ms = 59999u;
    invalid_keepalive.gtpu_keepalive_miss_threshold = 3u;
    gnb_up_config_t invalid_disabled = cfg;
    invalid_disabled.gtpu_keepalive_poll_ms = 5000u;
    CHECK(gnb_up_init(NULL) == -EINVAL);
    CHECK(gnb_up_init(&invalid) == -EINVAL);
    CHECK(gnb_up_init(&invalid_keepalive) == -EINVAL);
    CHECK(gnb_up_init(&invalid_disabled) == -EINVAL);
    test_configured_payload_envelope();
    CHECK(gnb_up_init(&cfg) == 0);
    activate_test_ues();
    test_dl();
    test_ul();
    test_locked_wrappers();
    gnb_up_shutdown();
    printf("PASS test_datapath\n");
    return 0;
}
