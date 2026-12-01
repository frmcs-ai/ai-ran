/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * Public CU-UP C API trust-boundary checks for the implemented PDCP
 * algorithm set. The protocol identities remain in the ABI, but this build
 * supports only NEA0/NEA2 and NIA0/NIA2 at the entity boundary.
 */
#include "up_api.h"
#include "pdcp/pdcp_entity.h"

#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

static int establish(uint8_t cipher_alg, uint8_t integ_alg) {
    const uint8_t key[16] = {0};
    return gnb_up_pdcp_establish(
        1u, 1u, PDCP_RB_DRB, PDCP_RLC_AM, PDCP_SN12,
        cipher_alg, key, integ_alg, key,
        0u, 0u, 0u, 0u);
}

int main(void) {
    const gnb_up_config_t cfg = {
        .cmd_ring_slots = 16u,
        .event_ring_slots = 16u,
        .dl_in_ring_slots = 16u,
        .ul_out_ring_slots = 16u,
        .f1u_rx_ring_slots = 16u,
        .n3_rx_ring_slots = 16u,
        .max_active_ues = 16u,
        .ring_slot_bytes = 4096u,
        .max_user_plane_sdu_bytes = 2000u,
        /* Explicit capacities gnb_up_init requires (nothing is defaulted). */
        .teid_table_entries = 64u,
        .teid_allocation_attempts = 4u,
        .pdcp_tx_slots = 16u,
        .pdcp_rx_slots = 16u,
        .pdcp_control_bitmap_bytes = 16u,
        .pdcp_codec_scratch_overhead_bytes = 64u,
        .l2_delivery_batch = 4u,
        .l2_idle_nanoseconds = 1000u,
        .gtpu_datagram_bytes = 2048u,
        .sdap_max_drbs_per_session = 4u,
        .pdcp_max_entities_per_ue = 4u,
        .sdap_max_sessions_per_ue = 2u,
    };
    CHECK(gnb_up_init(&cfg) == 0);

    CHECK(establish(PDCP_NEA1, PDCP_NIA2) == -EINVAL);
    CHECK(establish(PDCP_NEA3, PDCP_NIA2) == -EINVAL);
    CHECK(establish(PDCP_NEA2, PDCP_NIA1) == -EINVAL);
    CHECK(establish(PDCP_NEA2, PDCP_NIA3) == -EINVAL);
    CHECK(establish(PDCP_NEA0, PDCP_NIA0) == 0);
    CHECK(establish(PDCP_NEA2, PDCP_NIA2) == 0);

    gnb_up_shutdown();
    printf("PASS test_security_gate\n");
    return 0;
}
