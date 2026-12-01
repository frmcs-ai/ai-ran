/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_grant_ddds.c — Ph 69: byte-vector coverage for the two paths
 * the audit flagged as untested at the C level:
 *
 *   1. BSR → UL grant sizing: the §6.1.3.1 buffer-size index chain
 *      through CQI→MCS (TS 38.214 §5.1.3.1) → PRB sizing → TBS
 *      (§5.1.3.2) that service_ul_grants runs per pending UE.
 *   2. F1-U DDDS Type-1 (TS 38.425 §5.5.2.2): the exact frame the
 *      worker emits, including the backpressure (desired buffer 0)
 *      and normal (256 KiB window) flavours.
 */
#include "mac/mac_lcp.h"
#include "mac/mac_sched.h"
#include "gtp/nru.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

/* Mirror of the worker's grid constants (l2_worker.c). */
#define N_RE_PER_PRB 156u
#define NOF_LAYERS   1u
#define N_PRB_GRID   106u
#define TB_OVERHEAD  8u

/* The worker's per-UE grant computation, verbatim shape:
 * bytes → mcs(cqi) → prb → tbs. */
static uint32_t grant_tbs(uint8_t cqi, uint32_t bytes, uint32_t *n_prb_out) {
    uint8_t  mcs   = mac_mcs_from_cqi(cqi);
    uint32_t n_prb = mac_prb_for_bytes(mcs, bytes + TB_OVERHEAD,
                                       N_RE_PER_PRB, NOF_LAYERS);
    if (n_prb == 0) return 0;
    if (n_prb > N_PRB_GRID) n_prb = N_PRB_GRID;
    if (n_prb_out) *n_prb_out = n_prb;
    return mac_tbs_compute(mcs, n_prb, N_RE_PER_PRB, NOF_LAYERS);
}

static void test_bsr_grant_sizing(void) {
    /* Every short-BSR index maps to a byte ceiling; a healthy-CQI
     * grant must cover it (§5.4.5 → the grant loop's contract). */
    for (uint8_t idx = 1; idx <= 20; idx++) {
        uint32_t bytes = mac_lcp_bs_bytes(idx);
        CHECK(bytes > 0);
        uint32_t n_prb = 0;
        uint32_t tbs = grant_tbs(/*cqi=*/12, bytes, &n_prb);
        CHECK(tbs > 0);
        CHECK(n_prb >= 1 && n_prb <= N_PRB_GRID);
        if (bytes + TB_OVERHEAD <= mac_tbs_compute(mac_mcs_from_cqi(12),
                                                   N_PRB_GRID, N_RE_PER_PRB,
                                                   NOF_LAYERS)) {
            /* Fits the grid → the grant must cover the report. */
            CHECK(tbs >= bytes);
        }
    }

    /* Low CQI degrades MCS → more PRBs for the same volume. */
    uint32_t prb_hi = 0, prb_lo = 0;
    (void)grant_tbs(15, 1000, &prb_hi);
    (void)grant_tbs(3, 1000, &prb_lo);
    CHECK(prb_lo > prb_hi);

    /* Monotone in the BSR index. */
    CHECK(mac_lcp_bs_bytes(10) > mac_lcp_bs_bytes(5));
}

static void test_ddds_type1_frames(void) {
    /* Normal report: the worker's 256 KiB / 64 KiB window pair. */
    struct nru_dl_delivery_status st = {
        .pdu_type                        = NRU_PDU_TYPE_DL_DELIVERY_STATUS,
        .highest_transmitted_pdcp_sn_ind = 1,
        .highest_delivered_pdcp_sn_ind   = 1,
        .highest_transmitted_pdcp_sn     = 4242,
        .highest_delivered_pdcp_sn       = 4242,
        .desired_buffer_size_for_drb     = 256u * 1024u,
    };
    uint8_t frame[NRU_MAX_FRAME];
    uint32_t n = 0;
    CHECK(nru_encode_dl_delivery_status(&st, frame, sizeof(frame), &n) == 0);
    CHECK(n > 0);

    struct nru_dl_delivery_status back;
    memset(&back, 0, sizeof(back));
    CHECK(nru_decode_dl_delivery_status(frame, n, &back) == 0);
    CHECK(back.highest_transmitted_pdcp_sn == 4242);
    CHECK(back.desired_buffer_size_for_drb == 256u * 1024u);

    /* Backpressure flavour: desired buffer 0 tells the CU-UP to
     * stop sending (TS 38.425 §5.4.2.1). */
    st.desired_buffer_size_for_drb = 0;
    CHECK(nru_encode_dl_delivery_status(&st, frame, sizeof(frame), &n) == 0);
    memset(&back, 0, sizeof(back));
    CHECK(nru_decode_dl_delivery_status(frame, n, &back) == 0);
    CHECK(back.desired_buffer_size_for_drb == 0);
}

int main(void) {
    test_bsr_grant_sizing();  printf("PASS bsr_grant_sizing\n");
    test_ddds_type1_frames(); printf("PASS ddds_type1_frames\n");
    return 0;
}
