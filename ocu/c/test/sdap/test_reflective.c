/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * test_reflective.c — SDAP §5.3.2 reflective-QoS lookups.
 *
 * Drives sdap_rx_dl_pdu with a DL header carrying RDI=1 and verifies
 * that sdap_lookup_reflective and sdap_reflective_snapshot return the
 * learned QFI→DRB binding.
 */
#include "sdap.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define CHECK(cond) do { \
    if (!(cond)) { \
        fprintf(stderr, "FAIL: %s:%d %s\n", __FILE__, __LINE__, #cond); \
        exit(1); \
    } \
} while (0)

int main(void) {
    /* sdap_entity_establish refuses until the CU-UP states its
     * DRBs-per-session capacity (gnb_up_init does it in production); the
     * test states one covering its two DRBs. */
    CHECK(sdap_set_max_drbs_per_session(4u) == 0);
    struct sdap_config cfg;
    memset(&cfg, 0, sizeof(cfg));
    cfg.pdu_session_id = 1;
    cfg.n_drbs = 2;
    cfg.drbs[0].drb_id = 1;
    cfg.drbs[0].dl_sdap_header = 1;
    cfg.drbs[0].ul_sdap_header = 1;
    cfg.drbs[0].default_drb = 1;
    cfg.drbs[1].drb_id = 2;
    cfg.drbs[1].dl_sdap_header = 1;
    cfg.drbs[1].ul_sdap_header = 1;
    struct sdap_entity *e = sdap_entity_establish(&cfg, NULL, NULL);
    CHECK(e != NULL);

    /* Encode a DL Data PDU with RDI=1, RQI=0, QFI=7, body "hi". */
    uint8_t pdu[16];
    uint32_t pdu_len = 0;
    int rc = sdap_dl_encode(/*qfi=*/7, /*rdi=*/1, /*rqi=*/0,
                            (const uint8_t *)"hi", 2,
                            pdu, sizeof(pdu), &pdu_len);
    CHECK(rc == 0);
    CHECK(pdu_len == 3);

    /* Deliver on DRB 2 so the reflective rule binds QFI=7 → DRB=2. */
    const uint8_t *sdu_out = NULL;
    uint32_t sdu_len = 0;
    uint8_t endm[16]; uint32_t endm_len = 0; uint8_t endm_drb = 0;
    rc = sdap_rx_dl_pdu(e, /*drb_id=*/2, /*is_mrb=*/0,
                        pdu, pdu_len, &sdu_out, &sdu_len,
                        endm, sizeof(endm), &endm_len, &endm_drb);
    CHECK(rc == 0);
    CHECK(sdu_len == 2);

    /* Lookup the learned mapping. */
    uint8_t drb = 0;
    CHECK(sdap_lookup_reflective(e, 7, &drb) == 0);
    CHECK(drb == 2);

    /* Snapshot should list exactly one pair. */
    uint8_t qfis[8], drbs[8];
    uint32_t n = 0;
    CHECK(sdap_reflective_snapshot(e, qfis, drbs, 8, &n) == 0);
    CHECK(n == 1);
    CHECK(qfis[0] == 7);
    CHECK(drbs[0] == 2);

    /* QFI without a reflective rule yet → ENOENT. */
    CHECK(sdap_lookup_reflective(e, 5, &drb) == -2 /* ENOENT */);

    sdap_entity_release(e);
    printf("PASS sdap_reflective\n");
    return 0;
}
