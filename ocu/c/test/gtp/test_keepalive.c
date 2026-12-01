/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_keepalive.c — GTP-U keepalive peer-registration + dead-peer
 * detection.
 *
 * Spins up one GTP-U socket bound on a loopback ephemeral port, then
 * registers itself as a peer (the recv loop on the same socket
 * answers ECHO REQUEST with ECHO RESPONSE — confirming liveness).
 * Then unregisters and verifies the cleanup.
 *
 * The 200 ms passed to gtp_socket_keepalive_start is the POLLING
 * cadence, not the configured 60 s Echo Request period. The checked-in
 * TS 29.281 7.2.1 says "an Echo
 * Request shall not be sent more often than every 60 s on each path",
 * and the API rejects any configured period below that floor. A fast
 * poll makes the FIRST Echo on a freshly registered path go out within
 * one tick; the floor bounds the gap between two
 * Echo Requests on a path, and a path that has sent none has no such
 * gap. So the test below asserts exactly one Echo Request on the wire
 * after a second of ticking, which is what the clause permits, and
 * that the peer is nonetheless marked up from its response.
 */
#include "gtp/gtp_socket.h"

#include <arpa/inet.h>
#include <errno.h>
#include <netinet/in.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <unistd.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static void noop_gpdu(uint32_t teid, const struct sockaddr_in *peer,
                     const uint8_t *t_pdu, uint32_t t_pdu_len,
                     uint8_t qfi, uint8_t rqi, void *user_ctx) {
    (void)teid; (void)peer; (void)t_pdu; (void)t_pdu_len;
    (void)qfi; (void)rqi; (void)user_ctx;
}

static int g_state_changes = 0;
static void state_cb(const struct sockaddr_in *peer, int up, void *user_ctx) {
    (void)peer; (void)user_ctx;
    g_state_changes++;
    fprintf(stderr, "state-cb: peer up=%d (change #%d)\n", up, g_state_changes);
}

int main(void) {
    /* Bind on 127.0.0.1:0 (ephemeral). */
    struct gtp_socket *s = gtp_socket_create("127.0.0.1", 0, noop_gpdu, NULL, NULL, 4096u, 32u);
    CHECK(s != NULL);
    uint16_t port = gtp_socket_local_port(s);
    CHECK(port != 0);

    /* Register self as peer. */
    struct sockaddr_in peer;
    memset(&peer, 0, sizeof(peer));
    peer.sin_family = AF_INET;
    peer.sin_port = htons(port);
    inet_pton(AF_INET, "127.0.0.1", &peer.sin_addr);

    CHECK(gtp_socket_keepalive_add_peer(s, &peer) == -EINVAL);
    CHECK(gtp_socket_keepalive_start(s, 0, 60000, 3,
                                     state_cb, NULL) == -EINVAL);
    CHECK(gtp_socket_keepalive_start(s, 200, 59999, 3,
                                     state_cb, NULL) == -EINVAL);
    CHECK(gtp_socket_keepalive_start(s, /*poll_interval_ms=*/200,
                                     /*echo_period_ms=*/60000,
                                     /*miss_threshold=*/3, state_cb, NULL) == 0);
    CHECK(gtp_socket_keepalive_add_peer(s, &peer) == 0);
    /* Re-add should fail. */
    CHECK(gtp_socket_keepalive_add_peer(s, &peer) == -114 /* EALREADY */);

    /* Five poll ticks. The first sends the path's first Echo Request;
     * the other four must not, because 60 s has not passed. */
    struct timespec ts = { .tv_sec = 1, .tv_nsec = 0 };
    nanosleep(&ts, NULL);

    /* Verify the peer is listed. A path whose single outstanding Echo
     * is still inside its 60 s period is neither confirmed nor missed,
     * so it stays at the "up" it was registered with; no miss may have
     * been counted against it in the meantime. */
    struct sockaddr_in addrs[4];
    int states[4];
    uint32_t n = 0;
    CHECK(gtp_socket_keepalive_peers(s, addrs, states, 4, &n) == 0);
    CHECK(n == 1);
    CHECK(states[0] == 1); /* up */
    CHECK(g_state_changes == 0); /* never went down under a fast poll */

    /* Exactly one Echo Request went out, and the loopback recv loop
     * answered it: sending a second inside the same minute is what
     * TS 29.281 7.2.1 forbids. */
    struct gtp_socket_stats st;
    gtp_socket_stats_get(s, &st);
    CHECK(st.rx_echo_req == 1);
    CHECK(st.rx_echo_resp == 1);
    CHECK(st.tx_packets == 2); /* the request and its response */

    /* Remove + verify. */
    CHECK(gtp_socket_keepalive_remove_peer(s, &peer) == 0);
    CHECK(gtp_socket_keepalive_remove_peer(s, &peer) == -2 /* ENOENT */);
    CHECK(gtp_socket_keepalive_peers(s, addrs, states, 4, &n) == 0);
    CHECK(n == 0);

    /* Teardown must not wait for the poll tick: with a 5 s poll (the
     * package's keepalive_poll_ms) the CU-UP took 10 s to stop, one full
     * tick per socket. Stop, restart with the long tick, and time destroy. */
    gtp_socket_keepalive_stop(s);
    CHECK(gtp_socket_keepalive_start(s, /*poll_interval_ms=*/5000,
                                     /*echo_period_ms=*/60000, 3,
                                     state_cb, NULL) == 0);
    struct timespec t0, t1;
    clock_gettime(CLOCK_MONOTONIC, &t0);
    gtp_socket_destroy(s);
    clock_gettime(CLOCK_MONOTONIC, &t1);
    long stop_ms = (long)(t1.tv_sec - t0.tv_sec) * 1000L +
                   (t1.tv_nsec - t0.tv_nsec) / 1000000L;
    printf("destroy with a 5000 ms poll pending took %ld ms\n", stop_ms);
    CHECK(stop_ms < 1000L);
    printf("PASS keepalive_self_echo\n");
    return 0;
}
