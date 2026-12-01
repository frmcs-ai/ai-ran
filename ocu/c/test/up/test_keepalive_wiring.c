/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * Proves that CU-UP runtime configuration starts path supervision on
 * both GTP-U sockets and that remote TEID binding registers the peer on
 * the correct path. The checked-in TS 29.281 clause 7.2.1 allows the
 * first Echo immediately and requires subsequent Echo Requests on the
 * same path to be at least 60 seconds apart.
 */
#include "up_api.h"

#include <arpa/inet.h>
#include <netinet/in.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

/* Reserve two distinct kernel-selected ports, release them immediately
 * before the CU-UP sockets bind, and avoid a fixed host-port assumption
 * in the test itself. */
static int reserve_port(uint16_t *port) {
    int fd = socket(AF_INET, SOCK_DGRAM, 0);
    if (fd < 0) return -1;
    struct sockaddr_in addr = {
        .sin_family = AF_INET,
        .sin_port = 0,
        .sin_addr.s_addr = htonl(INADDR_LOOPBACK),
    };
    if (bind(fd, (const struct sockaddr *)&addr, sizeof(addr)) != 0) return -1;
    socklen_t len = sizeof(addr);
    if (getsockname(fd, (struct sockaddr *)&addr, &len) != 0) return -1;
    *port = ntohs(addr.sin_port);
    return fd;
}

int main(void) {
    const gnb_up_config_t cfg = {
        .cmd_ring_slots = 64u,
        .event_ring_slots = 64u,
        .dl_in_ring_slots = 64u,
        .ul_out_ring_slots = 64u,
        .f1u_rx_ring_slots = 64u,
        .n3_rx_ring_slots = 64u,
        .max_active_ues = 1024u,
        .ring_slot_bytes = 4096u,
        .max_user_plane_sdu_bytes = 2000u,
        /* Explicit capacities gnb_up_init requires (nothing is defaulted). */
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
        .gtpu_keepalive_enabled = 1u,
        .gtpu_keepalive_poll_ms = 10u,
        .gtpu_keepalive_echo_period_ms = 60000u,
        .gtpu_keepalive_miss_threshold = 3u,
        .gtpu_keepalive_max_peers = 8u,
    };
    CHECK(gnb_up_init(&cfg) == 0);
    CHECK(gnb_up_f1u_open("127.0.0.1", 0) != 0);
    CHECK(gnb_up_n3_open("127.0.0.1", 0) != 0);

    /* The public runtime API refuses implicit port selection. */
    uint16_t f1u_port = 0, n3_port = 0;
    int f1u_reservation = reserve_port(&f1u_port);
    int n3_reservation = reserve_port(&n3_port);
    CHECK(f1u_reservation >= 0);
    CHECK(n3_reservation >= 0);
    close(f1u_reservation);
    close(n3_reservation);
    CHECK(gnb_up_f1u_open("127.0.0.1", f1u_port) == 0);
    CHECK(gnb_up_n3_open("127.0.0.1", n3_port) == 0);

    uint32_t f1u_teid = gnb_up_teid_alloc(1u, 1u);
    uint32_t n3_teid = gnb_up_teid_alloc(1u, 0u);
    CHECK(f1u_teid != 0u);
    CHECK(n3_teid != 0u);
    CHECK(gnb_up_teid_bind_remote(f1u_teid, 101u, "127.0.0.1", f1u_port) == 0);
    CHECK(gnb_up_teid_bind_remote(n3_teid, 102u, "127.0.0.1", n3_port) == 0);

    struct timespec wait = { .tv_sec = 0, .tv_nsec = 100 * 1000 * 1000 };
    nanosleep(&wait, NULL);

    uint64_t f1u_stats[GNB_UP_GTP_STATS_FIELDS] = {0};
    uint64_t n3_stats[GNB_UP_GTP_STATS_FIELDS] = {0};
    CHECK(gnb_up_stats_gtp(0, f1u_stats) == 0);
    CHECK(gnb_up_stats_gtp(1, n3_stats) == 0);
    CHECK(f1u_stats[3] == 1u);
    CHECK(f1u_stats[4] == 1u);
    CHECK(f1u_stats[9] == 2u);
    CHECK(n3_stats[3] == 1u);
    CHECK(n3_stats[4] == 1u);
    CHECK(n3_stats[9] == 2u);

    gnb_up_n3_close();
    gnb_up_f1u_close();
    gnb_up_shutdown();
    printf("PASS test_keepalive_wiring\n");
    return 0;
}
