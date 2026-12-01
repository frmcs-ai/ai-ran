/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * Focused CU-UP local-capacity tests: arbitrary protocol UE identifiers,
 * exact bounded occupancy/reuse, and the configured byte-ring boundary.
 */
#include "common/ring.h"
#include "common/ue_table.h"

#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>

#define CHECK(x) do { if (!(x)) { fprintf(stderr, "CHECK failed %s:%d: %s\n", __FILE__, __LINE__, #x); return 1; } } while (0)

static int test_ring_exact_boundary(void) {
    gnb_ring_t *ring = gnb_ring_create(2u, 64u, 0);
    CHECK(ring != NULL);
    CHECK(gnb_ring_record_capacity(ring) == 60u);

    uint8_t exact[60];
    uint8_t too_large[61];
    uint8_t out[60];
    memset(exact, 0xA5, sizeof(exact));
    memset(too_large, 0x5A, sizeof(too_large));
    CHECK(gnb_ring_enqueue(ring, exact, sizeof(exact)) == 0);
    CHECK(gnb_ring_enqueue(ring, too_large, sizeof(too_large)) == -2);

    uint32_t out_len = 0;
    CHECK(gnb_ring_dequeue(ring, out, sizeof(out), &out_len) == 0);
    CHECK(out_len == sizeof(exact));
    CHECK(memcmp(out, exact, sizeof(exact)) == 0);
    gnb_ring_destroy(ring);
    return 0;
}

static int test_ue_fill_release_reuse(void) {
    const uint8_t first_cfg[] = {1u, 2u, 3u};
    const uint8_t reused_cfg[] = {9u, 8u};

    CHECK(ue_table_init(2u) == 0);
    CHECK(ue_create(0u, NULL, 0u) == -EINVAL);
    CHECK(ue_create(17u, NULL, 1u) == -EINVAL);
    CHECK(ue_create(1u, first_cfg, sizeof(first_cfg)) == 0);
    CHECK(ue_create(UINT32_MAX, NULL, 0u) == 0);
    CHECK(ue_create(1u, NULL, 0u) == -EEXIST);
    CHECK(ue_create(4000000000u, NULL, 0u) == -ENOSPC);

    const struct gnb_ue_ctx *first = ue_get(1u);
    CHECK(first != NULL);
    CHECK(first->cfg_len == sizeof(first_cfg));
    CHECK(memcmp(first->cfg, first_cfg, sizeof(first_cfg)) == 0);

    CHECK(ue_release(1u) == 0);
    CHECK(ue_get(1u) == NULL);
    CHECK(ue_create(4000000000u, reused_cfg, sizeof(reused_cfg)) == 0);
    const struct gnb_ue_ctx *reused = ue_get(4000000000u);
    CHECK(reused != NULL);
    CHECK(reused->cfg_len == sizeof(reused_cfg));
    CHECK(memcmp(reused->cfg, reused_cfg, sizeof(reused_cfg)) == 0);

    CHECK(ue_release(UINT32_MAX) == 0);
    CHECK(ue_release(4000000000u) == 0);
    ue_table_shutdown();
    return 0;
}

int main(void) {
    CHECK(test_ring_exact_boundary() == 0);
    CHECK(test_ue_fill_release_reuse() == 0);
    printf("PASS test_capacity_policy\n");
    return 0;
}
