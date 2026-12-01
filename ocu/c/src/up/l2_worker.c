/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * l2_worker.c — CU-UP DL + UL pipeline driver.
 *
 * DL: dl_in_ring (SDU from the CP-IPC injection path) and n3_rx_ring
 *     (G-PDU from the UPF over N3) → SDAP encap → PDCP cipher +
 *     integrity-protect → gtp_socket_send on F1-U toward the DU TEID
 *     for (ue, drb).
 *
 * UL: f1u_rx_ring (G-PDU from the DU's RLC) → PDCP decrypt + MAC-I
 *     verify + reorder → SDAP decap → EV_UL_SDU event on ul_out_ring
 *     for the CU-CP to forward (N3 egress toward the UPF is driven by
 *     the CP once the UL N3 tunnel is bound).
 *
 * The SDAP/PDCP work goes through the entity tables (sdap codec +
 * pdcp_ent_find → pdcp_tx_submit_sdu / pdcp_rx_push). A missing PDCP
 * entity is a local trust-boundary failure: traffic is dropped until
 * the CU-CP explicitly establishes either a null-security or protected
 * entity. The worker never infers NEA0/NIA0 from missing state.
 */
#include "l2_worker.h"
#include <errno.h>
#include "common/cmds.h"
#include "common/ring.h"
#include "events.h"
#include "gtp/teid_table.h"
#include "gtp/gtp_socket.h"
#include "gtp/nru.h"
#include "pdcp/pdcp_entity.h"
#include "pdcp/pdcp_ent_table.h"
#include "pdcp/pdcp_entity.h"
#include "sdap.h"

#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

/* cgo exports this observer. It is weak so the standalone C test binaries
 * keep the same link surface. Stages are decoded by cgo_callbacks.go. */
extern void mmt_up_on_n3_tx(uint64_t n) __attribute__((weak));
extern void mmt_up_on_pdcp_sdu_ul(uint64_t n) __attribute__((weak));
extern void mmt_up_on_ul_path(uint32_t stage, uint32_t ue_id,
                             uint8_t drb_id, uint32_t teid,
                             uint32_t bytes, int32_t rc)
    __attribute__((weak));

static uint32_t g_l2_delivery_batch;

int l2_worker_set_policy(uint32_t delivery_batch) {
    if (delivery_batch == 0u)
        return -EINVAL;
    g_l2_delivery_batch = delivery_batch;
    return 0;
}

static uint64_t l2_now_ms(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)ts.tv_nsec / 1000000u;
}

/* ─── DL transform: SDAP encap + PDCP cipher/integrity ────────────── */

int l2_dl_transform(uint32_t ue_id, uint8_t drb_id, uint8_t qfi,
                    uint64_t now_ms, const uint8_t *sdu, uint32_t sdu_len,
                    uint8_t *out, uint32_t cap, uint32_t *out_len) {
    if (!sdu || !out || !out_len) return -1;

    /* SDAP: add the DL header (§6.2.2.2) when this DRB carries a
     * QoS-flow marking. The header travels inside PDCP to the UE. */
    uint8_t *sdap_buf = NULL;
    const uint8_t *payload = sdu;
    uint32_t payload_len = sdu_len;
    if (qfi != 0xFFu) {
        if (sdu_len == UINT32_MAX) return -1;
        sdap_buf = malloc((size_t)sdu_len + 1u);
        if (!sdap_buf) return -1;
        uint32_t slen = 0;
        if (sdap_dl_encode(qfi, /*rdi=*/0, /*rqi=*/0, sdu, sdu_len,
                           sdap_buf, sdu_len + 1u, &slen) == 0) {
            payload = sdap_buf;
            payload_len = slen;
        }
    }

    /* PDCP: cipher + integrity-protect + form the Data PDU (§5.2.1).
     * The find+submit runs under the entity-table lock so a
     * concurrent CP-IPC pdcp_ent_release can't free the entity mid-
     * transform. -ENOENT is returned unchanged so the caller drops
     * traffic rather than silently treating absent state as NEA0. */
    int rc = pdcp_ent_tx_submit(ue_id, drb_id, now_ms, payload, payload_len,
                                out, cap, out_len);
    free(sdap_buf);
    return rc;
}

/* ─── UL transform: PDCP decipher/verify/reorder + SDAP decap ─────── */

/* Deliver one SDU to the sink, stripping the SDAP UL header (§6.2.2.3)
 * when the DRB carries a QoS-flow marking. */
static void l2_ul_deliver(l2_ul_sink sink, void *user, uint32_t ue_id,
                          uint8_t drb_id, uint8_t qfi,
                          const uint8_t *buf, uint32_t buf_len) {
    const uint8_t *d = buf;
    uint32_t dl = buf_len;
    if (qfi != 0xFFu) {
        uint8_t q;
        const uint8_t *dd;
        uint32_t ddl;
        if (sdap_ul_decode_data(d, dl, &q, &dd, &ddl) == 0) {
            d = dd;
            dl = ddl;
        }
    }
    sink(user, ue_id, drb_id, d, dl);
}

int l2_ul_transform(uint32_t ue_id, uint8_t drb_id, uint8_t qfi,
                    uint64_t now_ms, const uint8_t *pdu, uint32_t pdu_len,
                    l2_ul_sink sink, void *user) {
    if (!pdu || !sink) return -1;

    /* find+push under the entity-table lock so a concurrent
     * CP-IPC release can't free the entity mid-decipher. -ENOENT is
     * returned unchanged; absent state never authorizes plaintext. */
    if (g_l2_delivery_batch == 0u) return -EINVAL;
    struct pdcp_delivered_sdu *delivered =
        calloc(g_l2_delivery_batch, sizeof(*delivered));
    if (!delivered) return -ENOMEM;
    uint32_t n = 0;
    int integrity_fail = 0;
    int rc = pdcp_ent_rx_push(ue_id, drb_id, now_ms, pdu, pdu_len,
                              delivered, g_l2_delivery_batch, &n, &integrity_fail);
    /* TS 38.323 5.8: "if integrity verification fails: ... indicate the
     * integrity verification failure to upper layer" - the PDU is
     * discarded; the result names the reason (EBADMSG, not a bare -1). */
    if (integrity_fail) { free(delivered); return -EBADMSG; }
    if (rc != 0) { free(delivered); return rc; }
    for (uint32_t i = 0; i < n; i++) {
        l2_ul_deliver(sink, user, ue_id, drb_id, qfi,
                      delivered[i].sdu, delivered[i].len);
    }
    free(delivered);
    return (int)n;
}

/* ─── Ring wiring ─────────────────────────────────────────────────── */

/* Forward a DL SDU for (ue, drb): transform then send on F1-U. */
static void dl_forward(struct gnb_up_state *s, uint32_t ue_id,
                       uint8_t drb_id, const uint8_t *sdu, uint32_t sdu_len) {
    if (sdu_len > s->max_user_plane_sdu_bytes) return;
    struct teid_entry te;
    if (teid_lookup_by_ue_drb(ue_id, drb_id, &te) != 0) return;
    if (!s->f1u_sock) return;

    uint8_t *out = s->l2_out_buf;
    uint32_t out_cap = gnb_ring_record_capacity(s->cmd_ring);
    uint32_t out_len = 0;
    if (l2_dl_transform(ue_id, drb_id, te.qfi, l2_now_ms(),
                        sdu, sdu_len, out, out_cap, &out_len) != 0) {
        return;
    }
    atomic_fetch_add_explicit(&s->dp_dl_pdus, 1, memory_order_relaxed);

    /* F1-U DL toward the DU carries the NR User Plane Protocol DL User
     * Data frame (TS 38.425 §5.5.2.1) prepended to the PDCP PDU inside
     * the G-PDU T-PDU: the DU's F1-U receiver (du_gpdu_handler ->
     * service_f1u) decodes the 6-byte frame at the head of the T-PDU and
     * schedules the PDCP PDU that follows. QFI is an N3/N9 concept
     * (TS 38.415 PDU Session Container) and is not sent on F1-U; the DU
     * derives the radio LCID from the F1-U TEID's DRB. */
    struct nru_dl_user_data ud;
    memset(&ud, 0, sizeof(ud));
    ud.pdu_type = NRU_PDU_TYPE_DL_USER_DATA;
    ud.nr_pdcp_sn = atomic_fetch_add_explicit(&s->dl_nru_sn, 1,
                                              memory_order_relaxed) & 0xFFFFFFu;
    uint8_t frame[16u + PDCP_MAX_SUPPORTED_SDU_BYTES];
    uint32_t hdr_len = 0;
    if (nru_encode_dl_user_data(&ud, frame, sizeof(frame), &hdr_len) != 0) return;
    if ((uint64_t)hdr_len + out_len > sizeof(frame)) return;
    memcpy(frame + hdr_len, out, out_len);
    gtp_socket_send_gpdu(s->f1u_sock, &te.remote_addr, te.remote_teid,
                         frame, hdr_len + out_len);
}

static void process_dl_sdu(struct gnb_up_state *s,
                           const uint8_t *buf, uint32_t len) {
    if (len < sizeof(struct cmd_dl_sdu_hdr)) return;
    const struct cmd_dl_sdu_hdr *h = (const struct cmd_dl_sdu_hdr *)buf;
    uint32_t hdr_len = sizeof(*h);
    if (len < hdr_len + h->sdu_len) return;
    dl_forward(s, h->ue_id, h->drb_id, buf + hdr_len, h->sdu_len);
}

/* N3 DL ingress: G-PDU from the UPF. Record layout is
 * [4B teid][2B sdu_len][1B qfi][sdu]. The TEID resolves to the UE's
 * NG-U (N3) tunnel (drb_id == 0); the QFI from the DL PDU Session
 * Container selects the radio DRB (TS 37.324 §5.2.2), so the packet is
 * forwarded on the DRB's F1-U downlink tunnel toward the DU — not back
 * out the N3 tunnel that its own (ue, drb=0) entry would resolve to. */
static void process_n3_rx(struct gnb_up_state *s,
                          const uint8_t *buf, uint32_t len) {
    if (len < 7u) return;
    uint32_t teid;
    memcpy(&teid, buf, sizeof(teid));
    uint16_t sdu_len;
    memcpy(&sdu_len, buf + 4u, sizeof(sdu_len));
    uint8_t qfi = buf[6];
    if (len < 7u + sdu_len || sdu_len > s->max_user_plane_sdu_bytes) return;
    struct teid_entry n3;
    if (teid_lookup_local(teid, &n3) != 0) return;
    struct teid_entry drb;
    if (teid_lookup_dl_by_ue_qfi(n3.ue_id, qfi, &drb) != 0) {
        atomic_fetch_add_explicit(&s->dp_dl_no_drb, 1, memory_order_relaxed);
        return;
    }
    dl_forward(s, drb.ue_id, drb.drb_id, buf + 7u, sdu_len);
}

/* UL SDU event posted on ul_out_ring. The fixed prefix is 12 bytes;
 * the worker enqueues `12 + sdu_len` bytes per record. */
struct ul_sdu_ev_hdr {
    uint32_t ev_type;   /* EV_UL_SDU */
    uint32_t ue_id;
    uint8_t  drb_id;
    uint8_t  reserved;
    uint16_t sdu_len;
} __attribute__((packed));

/* Sink that posts each recovered UL SDU as an EV_UL_SDU event. */
static void ul_event_sink(void *user, uint32_t ue_id, uint8_t drb_id,
                          const uint8_t *sdu, uint32_t sdu_len) {
    struct gnb_up_state *s = (struct gnb_up_state *)user;

    /* N3 egress toward the UPF. TS 29.281 v19.2.0 clause 5.2.2.7 says the
     * PDU Session Container SHALL be transmitted in G-PDUs over N3/N9, and
     * the checked-in TS 38.415 v19.1.0 clauses 5.4.2.1/5.5.2.2 require the
     * UL PDU SESSION INFORMATION frame to carry the packet's QFI. Therefore
     * the recovered SDU (post-PDCP, SDAP-stripped user payload) must never be
     * emitted as a plain 8-byte-header G-PDU. The per-DRB TEID entry is the
     * control-plane-installed source of the QFI; the (ue, drb=0) NG-U entry
     * remains the source of the E1-negotiated UPF address and TEID. */
    if (s->n3_sock) {
        struct teid_entry n3te;
        struct teid_entry drbte;
        int n3_rc = teid_lookup_by_ue_drb(ue_id, 0u, &n3te);
        int drb_rc = teid_lookup_by_ue_drb(ue_id, drb_id, &drbte);
        if (n3_rc == 0 && drb_rc == 0 &&
            n3te.remote_teid != TEID_INVALID &&
            drbte.qfi > 0u && drbte.qfi <= 63u) {
            int send_rc = gtp_socket_send_gpdu_pdusess(
                s->n3_sock, &n3te.remote_addr, n3te.remote_teid,
                /*is_dl=*/0, drbte.qfi, /*rqi=*/0, sdu, sdu_len);
            if (send_rc == 0 && mmt_up_on_n3_tx != NULL) mmt_up_on_n3_tx(1u);
            if (mmt_up_on_ul_path != NULL)
                mmt_up_on_ul_path(4u, ue_id, drb_id, n3te.remote_teid,
                                  sdu_len, send_rc);
        } else if (mmt_up_on_ul_path != NULL) {
            int rc = (n3_rc != 0 || drb_rc != 0) ? -ENOENT : -EPROTO;
            mmt_up_on_ul_path(4u, ue_id, drb_id,
                              n3_rc == 0 ? n3te.remote_teid : 0u,
                              sdu_len, rc);
        }
    }

    if (sdu_len > s->max_user_plane_sdu_bytes ||
        sdu_len > UINT16_MAX ||
        sdu_len > gnb_ring_record_capacity(s->ul_out_ring) -
                      (uint32_t)sizeof(struct ul_sdu_ev_hdr)) return;
    struct ul_sdu_ev_hdr *ev = (struct ul_sdu_ev_hdr *)s->l2_out_buf;
    ev->ev_type  = EV_UL_SDU;
    ev->ue_id    = ue_id;
    ev->drb_id   = drb_id;
    ev->reserved = 0;
    ev->sdu_len  = (uint16_t)sdu_len;
    memcpy(s->l2_out_buf + sizeof(*ev), sdu, sdu_len);
    uint32_t evlen = (uint32_t)sizeof(*ev) + sdu_len;
    if (gnb_ring_enqueue(s->ul_out_ring, s->l2_out_buf, evlen) == 0) {
        atomic_fetch_add_explicit(&s->dp_ul_sdus, 1, memory_order_relaxed);
    }
}

static void process_f1u_rx(struct gnb_up_state *s,
                           const uint8_t *buf, uint32_t len) {
    /* The GTP socket recv loop enqueues records on f1u_rx_ring with
     * the layout: [4B teid][2B sdu_len][...pdu]. */
    if (len < 6u) return;
    uint32_t teid;
    memcpy(&teid, buf, sizeof(teid));
    uint16_t pdu_len;
    memcpy(&pdu_len, buf + 4u, sizeof(pdu_len));
    if (len < 6u + pdu_len || pdu_len > s->max_user_plane_sdu_bytes) return;
    const uint8_t *pdu = buf + 6u;

    struct teid_entry te;
    int lookup_rc = teid_lookup_local(teid, &te);
    if (lookup_rc != 0) {
        if (mmt_up_on_ul_path != NULL)
            mmt_up_on_ul_path(2u, 0u, 0u, teid, pdu_len, lookup_rc);
        return;
    }

    int rc = l2_ul_transform(te.ue_id, te.drb_id, te.qfi, l2_now_ms(),
                             pdu, pdu_len, ul_event_sink, s);
    if (rc > 0 && mmt_up_on_pdcp_sdu_ul != NULL)
        mmt_up_on_pdcp_sdu_ul((uint64_t)rc);
    if (mmt_up_on_ul_path != NULL)
        mmt_up_on_ul_path(3u, te.ue_id, te.drb_id, teid, pdu_len, rc);
    if (rc < 0) {
        atomic_fetch_add_explicit(&s->dp_ul_integrity_fail, 1,
                                  memory_order_relaxed);
    }
}

void *l2_worker_loop(void *arg) {
    struct gnb_up_state *s = (struct gnb_up_state *)arg;
    uint8_t *buf = s->l2_buf;
    struct timespec idle = { .tv_sec = 0, .tv_nsec = (long)s->l2_idle_nanoseconds };
    while (!atomic_load_explicit(&s->l2_worker_stop, memory_order_acquire)) {
        int progress = 0;
        uint32_t len = 0;

        if (gnb_ring_dequeue(s->dl_in_ring, buf, s->ring_slot_bytes,
                             &len) == 0) {
            process_dl_sdu(s, buf, len);
            progress = 1;
        }
        len = 0;
        if (gnb_ring_dequeue(s->n3_rx_ring, buf, s->ring_slot_bytes,
                             &len) == 0) {
            process_n3_rx(s, buf, len);
            progress = 1;
        }
        len = 0;
        if (gnb_ring_dequeue(s->f1u_rx_ring, buf, s->ring_slot_bytes,
                             &len) == 0) {
            process_f1u_rx(s, buf, len);
            progress = 1;
        }
        if (!progress) nanosleep(&idle, NULL);
    }
    return NULL;
}
