/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_io.c — nFAPI I/O thread with real SCF 222.10.x P7 dispatch.
 *
 * The thread drains `tx_ring` (MAC → nFAPI), parses the common header
 * and routes per-message.
 *
 * Two build modes (see c/CMakeLists.txt option GNB_WITH_PHY):
 *
 *   GNB_WITH_PHY=ON
 *     Each decoded P7 request is handed to the independent libgnbphy
 *     module (../../../c-phy/). Indications come back through the
 *     phy_rx_sink callback and are enqueued onto rx_ring.
 *
 *   GNB_WITH_PHY=OFF (explicit simulator or external P7)
 *     Two sub-profiles select the P7 peer at runtime:
 *       - Internal PHY simulator: a local typed-P7 dispatch —
 *           TX_Data.req → RX_Data.ind (echo payload)
 *           DL_TTI.req  → Slot.ind (ack the scheduled slot)
 *           UL_TTI.req  → (no echo; MAC emits UL stream explicitly)
 *           UL_DCI.req  → (no echo)
 *       - External transport: the P7 frames are
 *         forwarded to a real external PHY over UDP per SCF 222.10 §4.2
 *         — this is the nfapi_udp.c datagram link driving the OAI PNF
 *         (the oai-pnf profile). Runtime configuration selects exactly
 *         one mode; neither mode falls back to the other.
 */
#include "nfapi_io.h"
#include "nfapi/nfapi_p7.h"
#include "nfapi/nfapi_timing.h"
#include "nfapi/nfapi_udp.h"
#include "common/ring.h"

#ifdef GNB_WITH_PHY
#include "phy/phy.h"
#endif

#include <errno.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"

/* §C8 clinical audit: drop counters are exposed so tests can observe
 * silently-ignored frames instead of guessing. Thread-safe via
 * atomics; updated on every dispatch of an unhandled or malformed
 * frame. */
static _Atomic uint64_t g_drops_bad_header  = 0;
static _Atomic uint64_t g_drops_unknown_id  = 0;
static _Atomic uint64_t g_drops_length_mismatch = 0;
static _Atomic uint64_t g_external_tx_fail = 0;

/* §3.4.1 timing-window violations (see nfapi_timing.h). A late or
 * early slot message is discarded — exactly what a real PHY does —
 * and the violation is observable here instead of silent. */
static _Atomic uint64_t g_timing_late    = 0;
static _Atomic uint64_t g_timing_early   = 0;
static _Atomic uint64_t g_timing_k2_viol = 0;
static _Atomic uint64_t g_bad_n_ue       = 0;

uint64_t nfapi_io_timing_late(void) {
    return atomic_load_explicit(&g_timing_late, memory_order_relaxed);
}
uint64_t nfapi_io_timing_early(void) {
    return atomic_load_explicit(&g_timing_early, memory_order_relaxed);
}
uint64_t nfapi_io_timing_k2_viol(void) {
    return atomic_load_explicit(&g_timing_k2_viol, memory_order_relaxed);
}
uint64_t nfapi_io_bad_n_ue(void) {
    return atomic_load_explicit(&g_bad_n_ue, memory_order_relaxed);
}

uint64_t nfapi_io_drops_bad_header(void) {
    return atomic_load_explicit(&g_drops_bad_header, memory_order_relaxed);
}
void nfapi_io_count_bad_header(void) {
    atomic_fetch_add_explicit(&g_drops_bad_header, 1, memory_order_relaxed);
}
uint64_t nfapi_io_drops_unknown_id(void) {
    return atomic_load_explicit(&g_drops_unknown_id, memory_order_relaxed);
}
uint64_t nfapi_io_drops_length_mismatch(void) {
    return atomic_load_explicit(&g_drops_length_mismatch, memory_order_relaxed);
}
uint64_t nfapi_io_external_tx_fail(void) {
    return atomic_load_explicit(&g_external_tx_fail, memory_order_relaxed);
}
void nfapi_io_reset_counters(void) {
    atomic_store_explicit(&g_drops_bad_header,       0, memory_order_relaxed);
    atomic_store_explicit(&g_drops_unknown_id,       0, memory_order_relaxed);
    atomic_store_explicit(&g_drops_length_mismatch,  0, memory_order_relaxed);
    atomic_store_explicit(&g_external_tx_fail,       0, memory_order_relaxed);
    atomic_store_explicit(&g_timing_late,            0, memory_order_relaxed);
    atomic_store_explicit(&g_timing_early,           0, memory_order_relaxed);
    atomic_store_explicit(&g_timing_k2_viol,         0, memory_order_relaxed);
    atomic_store_explicit(&g_bad_n_ue,               0, memory_order_relaxed);
}

static uint64_t io_now_us(void) {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000ull + (uint64_t)ts.tv_nsec / 1000ull;
}

/* Count one timing verdict; returns non-zero when the message must
 * be discarded (§3.4.1: outside the window). */
static int timing_reject(enum nfapi_timing_verdict v) {
    switch (v) {
    case NFAPI_TIMING_LATE:
        atomic_fetch_add_explicit(&g_timing_late, 1, memory_order_relaxed);
        return 1;
    case NFAPI_TIMING_EARLY:
        atomic_fetch_add_explicit(&g_timing_early, 1, memory_order_relaxed);
        return 1;
    case NFAPI_TIMING_K2_VIOL:
        atomic_fetch_add_explicit(&g_timing_k2_viol, 1, memory_order_relaxed);
        return 1;
    default:
        return 0;
    }
}

#ifdef GNB_WITH_PHY

int nfapi_io_internal_configure(const struct nfapi_timing_cfg *timing,
                                uint16_t pending_entries)
{
    struct nfapi_timing check;
    if (pending_entries == 0u) return -EINVAL;
    return nfapi_timing_init(&check, timing, 0u);
}

void nfapi_io_internal_cleanup(void) {}
uint64_t nfapi_io_internal_live_slot(void) { return 0u; }

/* PHY-mode rx sink: hand encoded indications from libgnbphy back to
 * the MAC via rx_ring. */
static int phy_sink_to_rx_ring(void *ud, const uint8_t *frame, uint32_t len) {
    struct gnb_up_state *s = (struct gnb_up_state *)ud;
    return gnb_ring_enqueue(s->rx_ring, frame, len);
}

static void phy_one_time_init(struct gnb_up_state *s) {
    if (!s || !s->cell.valid) {
        GNB_ERROR("phy-cell-missing",
                  "integrated PHY not started: resolved cell is unavailable");
        return;
    }
    static _Atomic int inited = 0;
    int expected = 0;
    if (!atomic_compare_exchange_strong_explicit(
            &inited, &expected, 1,
            memory_order_acq_rel, memory_order_acquire)) {
        /* Someone else already initialised PHY for this process. Just
         * (re)bind the sink so the active up_state receives frames. */
        phy_set_rx_sink(phy_sink_to_rx_ring, s);
        return;
    }
    struct phy_cfg cfg = {
        .phy_id       = s->nfapi_phy_id,
        .phy_cell_id  = s->cell.phys_cell_id,
        .mu           = s->cell.scs_common,
        .n_rx_ant     = s->cell.num_rx_ant,
        .n_tx_ant     = s->cell.num_tx_ant,
        .n_prb_dl     = s->cell.dl_grid_size,
        .n_prb_ul     = s->cell.ul_grid_size,
    };
    int rc = phy_init(&cfg);
    if (rc != 0) {
        GNB_ERROR("phy-init-failed", "configured integrated PHY rejected: rc=%d", rc);
        return;
    }
    phy_set_rx_sink(phy_sink_to_rx_ring, s);
}

#else  /* GNB_WITH_PHY off → typed internal-PHY simulator */

/* SCF 222.10.00 section 2.2.1.2: the internal PHY applies the configured
 * numerology and Receive Timing Window to every MAC-to-PHY slot message.
 * Indications stay queued until their configured target slot starts. */
static struct nfapi_timing g_internal_timing;
static struct nfapi_timing_cfg g_internal_timing_cfg;
static int g_internal_timing_up = 0;
static _Atomic uint64_t g_internal_live_slot = 0;
static _Atomic int g_internal_clock_ready = 0;

struct internal_pending_ind {
    uint8_t  used;
    uint8_t  kind;      /* 0 = Slot.ind, 1 = SRS.ind */
    uint16_t phy_id;
    uint16_t sfn, slot;
    uint32_t handle;    /* SRS only */
    uint16_t rnti;      /* SRS only */
    uint64_t due_us;
};
static struct internal_pending_ind *g_internal_pending;
static uint32_t g_internal_pending_cap;

int nfapi_io_internal_configure(const struct nfapi_timing_cfg *timing,
                                uint16_t pending_entries)
{
    if (!timing || pending_entries == 0u) return -EINVAL;
    struct nfapi_timing check;
    int rc = nfapi_timing_init(&check, timing, 0u);
    if (rc != 0) return rc;
    struct internal_pending_ind *pending =
        calloc(pending_entries, sizeof(*pending));
    if (!pending) return -ENOMEM;
    free(g_internal_pending);
    g_internal_pending = pending;
    g_internal_pending_cap = pending_entries;
    g_internal_timing_cfg = *timing;
    memset(&g_internal_timing, 0, sizeof(g_internal_timing));
    g_internal_timing_up = 0;
    atomic_store_explicit(&g_internal_live_slot, 0u, memory_order_relaxed);
    atomic_store_explicit(&g_internal_clock_ready, 0, memory_order_release);
    return 0;
}

void nfapi_io_internal_cleanup(void)
{
    free(g_internal_pending);
    g_internal_pending = NULL;
    g_internal_pending_cap = 0u;
    memset(&g_internal_timing_cfg, 0, sizeof(g_internal_timing_cfg));
    memset(&g_internal_timing, 0, sizeof(g_internal_timing));
    g_internal_timing_up = 0;
    atomic_store_explicit(&g_internal_live_slot, 0u, memory_order_relaxed);
    atomic_store_explicit(&g_internal_clock_ready, 0, memory_order_release);
}

uint64_t nfapi_io_internal_live_slot(void)
{
    if (!atomic_load_explicit(&g_internal_clock_ready, memory_order_acquire))
        return 0u;
    return atomic_load_explicit(&g_internal_live_slot, memory_order_relaxed);
}

static int internal_timing_ensure(uint64_t now_us)
{
    if (g_internal_timing_up) return 0;
    if (!g_internal_pending || g_internal_pending_cap == 0u) return -EINVAL;
    if (nfapi_timing_init(&g_internal_timing, &g_internal_timing_cfg, now_us) != 0)
        return -EINVAL;
    memset(g_internal_pending, 0,
           g_internal_pending_cap * sizeof(*g_internal_pending));
    g_internal_timing_up = 1;
    atomic_store_explicit(&g_internal_live_slot, 0u, memory_order_relaxed);
    atomic_store_explicit(&g_internal_clock_ready, 1, memory_order_release);
    return 0;
}

static uint64_t internal_now_slot(uint64_t now_us)
{
    uint64_t slot = nfapi_timing_now_slot(&g_internal_timing, now_us);
    atomic_store_explicit(&g_internal_live_slot, slot, memory_order_relaxed);
    return slot;
}

static int internal_schedule_ind(uint8_t kind, uint16_t phy_id,
                                 uint16_t sfn, uint16_t slot,
                                 uint32_t handle, uint16_t rnti,
                                 uint64_t due_us)
{
    for (uint32_t i = 0; i < g_internal_pending_cap; i++) {
        if (g_internal_pending[i].used) continue;
        g_internal_pending[i] = (struct internal_pending_ind){
            .used = 1, .kind = kind, .phy_id = phy_id,
            .sfn = sfn, .slot = slot,
            .handle = handle, .rnti = rnti, .due_us = due_us,
        };
        return 0;
    }
    /* Configured capacity is a hard bound; excess work is dropped. */
    GNB_WARN("internal-phy-pending-full",
             "configured internal-PHY pending capacity %u is exhausted; indication dropped",
             (unsigned)g_internal_pending_cap);
    return -ENOSPC;
}

/* Emit every indication whose slot has started. Called each io-loop
 * Polling cadence is independent of the configured slot duration. */
static void internal_flush_due(struct gnb_up_state *s, uint64_t now_us) {
    if (!g_internal_timing_up) return;
    (void)internal_now_slot(now_us);
    for (uint32_t i = 0; i < g_internal_pending_cap; i++) {
        struct internal_pending_ind *p = &g_internal_pending[i];
        if (!p->used || now_us < p->due_us) continue;
        uint8_t buf[NFAPI_HDR_LEN + 64];
        uint32_t n = 0;
        if (p->kind == 0) {
            struct nfapi_slot_ind out = { .sfn = p->sfn, .slot = p->slot };
            if (nfapi_slot_ind_encode(p->phy_id, &out, buf, sizeof(buf),
                                      &n) == 0) {
                (void)gnb_ring_enqueue(s->rx_ring, buf, n);
            }
        } else {
            struct nfapi_srs_ind out = {
                .sfn = p->sfn, .slot = p->slot, .n_pdus = 1,
            };
            out.pdus[0].handle        = p->handle;
            out.pdus[0].rnti          = p->rnti;
            out.pdus[0].timing_adv    = 0;
            out.pdus[0].num_symbols   = 1;
            out.pdus[0].wide_band_snr = 200; /* deterministic simulator SNR */
            out.pdus[0].num_reported_symbols = 1;
            if (nfapi_srs_ind_encode(p->phy_id, &out, buf, sizeof(buf),
                                     &n) == 0) {
                (void)gnb_ring_enqueue(s->rx_ring, buf, n);
            }
        }
        p->used = 0;
    }
}

/* Due time for a validated target (sfn, slot): the start of that
 * slot, resolved against the current clock. */
static uint64_t internal_due_us(uint64_t now_us, uint16_t sfn, uint16_t slot) {
    uint64_t now_slot = internal_now_slot(now_us);
    int32_t d = nfapi_timing_delta(&g_internal_timing, now_slot, sfn, slot);
    if (d <= 0) return now_us;
    return nfapi_timing_slot_start_us(&g_internal_timing,
                                      now_slot + (uint32_t)d);
}

/* The envelopes the O-DU emits (SCF 222.10.00 3.4.2, 3.4.3, 3.4.6; the
 * builders in nfapi/nfapi_msg_enc.c). Every value is big-endian. */
static uint16_t rd16(const uint8_t *b) { return (uint16_t)(((uint16_t)b[0] << 8) | b[1]); }
static uint32_t rd32(const uint8_t *b) { return ((uint32_t)b[0] << 24) | ((uint32_t)b[1] << 16) | ((uint32_t)b[2] << 8) | b[3]; }

/* DL_TTI: SFN u16, Slot u16, nPDUs u8, nGroup u8, PDUs. UL_TTI: SFN,
 * Slot, nPDUs u8, RachPresent u8, nULSCH u8, nULCCH u8, nGroup u8, PDUs.
 * Each PDU: PDUType u16, PDUSize u16 (header included), body. */
struct scf_tti { uint16_t sfn, slot; uint8_t n_pdus; uint32_t first; };
static int scf_tti_head(const uint8_t *b, uint32_t len, int uplink, struct scf_tti *t)
{
    const uint32_t head = uplink ? 9u : 6u;
    if (len < head) return -EBADMSG;
    t->sfn = rd16(b); t->slot = rd16(b + 2); t->n_pdus = b[4]; t->first = head;
    return 0;
}
/* The i-th PDU of a TTI: type and body; returns 0, or -EBADMSG. */
static int scf_tti_pdu(const uint8_t *b, uint32_t len, const struct scf_tti *t, unsigned i,
                       uint16_t *type, const uint8_t **body, uint32_t *body_len)
{
    uint32_t off = t->first;
    for (unsigned k = 0; k <= i; k++) {
        if (off + 4u > len) return -EBADMSG;
        const uint16_t pt = rd16(b + off), ps = rd16(b + off + 2);
        if (ps < 4u || off + ps > len) return -EBADMSG;
        if (k == i) { *type = pt; *body = b + off + 4u; *body_len = ps - 4u; return 0; }
        off += ps;
    }
    return -EBADMSG;
}

/* Deterministic internal-PHY mapping used by simulator tests: a valid
 * TX_Data.request produces RX_Data.indication at the addressed slot.
 * TX_Data (3.4.6, the OAI dialect the PNF takes): SFN u16, Slot u16,
 * nPDUs u16; per PDU: PDU_Length u32, PDU_Index u16, numTLV u32, tag
 * u16, length u32, value as 32-bit words in host order. */
static void internal_tx_data_to_rx_ind(struct gnb_up_state *s,
                                       const struct nfapi_hdr *h,
                                       const uint8_t *body, uint32_t body_len)
{
    if (body_len < 6u) {
        GNB_WARN("nfapi-decode-failed", "TX_Data.request: %u byte body is shorter than its head", body_len);
        return;
    }
    const uint16_t sfn = rd16(body), slot = rd16(body + 2), n_pdus = rd16(body + 4);
    /* §3.4.1 window check against the internal-PHY slot clock. */
    uint64_t now_us = io_now_us();
    if (internal_timing_ensure(now_us) != 0) return;
    if (timing_reject(nfapi_timing_check_dl(&g_internal_timing, internal_now_slot(now_us), sfn, slot))) return;

    static uint8_t bytes[GNB_NFAPI_PDU_CAPACITY][GNB_NFAPI_BODY_CAPACITY_BYTES];
    struct nfapi_rx_data_ind out = { .sfn = sfn, .slot = slot, .n_pdus = 0 };
    uint32_t off = 6u;
    for (uint16_t i = 0; i < n_pdus && i < GNB_NFAPI_PDU_CAPACITY; i++) {
        if (off + 16u > body_len) break;
        const uint16_t pdu_index = rd16(body + off + 4);
        const uint32_t plen = rd32(body + off + 12);
        const uint32_t words = (plen + 3u) / 4u;
        const uint8_t *value = body + off + 16u;
        if (off + 16u + words * 4u > body_len || plen > sizeof(bytes[0])) break;
        for (uint32_t k = 0; k < plen; k++) bytes[i][k] = value[4u * (k / 4u) + (3u - (k % 4u))];
        out.pdus[out.n_pdus].handle     = ((uint32_t)pdu_index << 16) | 0xA11Du;
        out.pdus[out.n_pdus].rnti       = 0;
        out.pdus[out.n_pdus].harq_id    = 0;
        out.pdus[out.n_pdus].pdu_tag    = 0;
        out.pdus[out.n_pdus].pdu_length = plen;
        out.pdus[out.n_pdus].data       = bytes[i];
        out.n_pdus++;
        off += 16u + words * 4u;
    }
    if (out.n_pdus == 0u) return;
    uint8_t buf[NFAPI_HDR_LEN + GNB_NFAPI_BODY_CAPACITY_BYTES];
    uint32_t n = 0;
    if (nfapi_rx_data_ind_encode(h->phy_id, &out, buf, sizeof(buf), &n) != 0) return;
    (void)gnb_ring_enqueue(s->rx_ring, buf, n);
}

/* Validate a DL_TTI.req against the timing window and schedule the
 * Slot.ind for the start of its target slot — this is how MAC
 * recovers slot flow control in internal-PHY mode. */
static void slot_from_dl_tti(struct gnb_up_state *s,
                             const struct nfapi_hdr *h,
                             const uint8_t *body, uint32_t body_len)
{
    (void)s;
    struct scf_tti t;
    if (scf_tti_head(body, body_len, 0, &t) != 0) {
        GNB_WARN("nfapi-decode-failed", "DL_TTI.request: %u byte body is shorter than its head", body_len);
        return;
    }
    /* The UE groups address PDUs: more groups than PDUs, or a PDU past
     * the body, is a malformed request (3.4.2). */
    if (body[5] > t.n_pdus) {
        atomic_fetch_add_explicit(&g_bad_n_ue, 1, memory_order_relaxed);
        return;
    }
    for (unsigned i = 0; i < t.n_pdus; i++) {
        uint16_t type; const uint8_t *pb; uint32_t pl;
        if (scf_tti_pdu(body, body_len, &t, i, &type, &pb, &pl) != 0) {
            atomic_fetch_add_explicit(&g_bad_n_ue, 1, memory_order_relaxed);
            return;
        }
    }
    uint64_t now_us = io_now_us();
    if (internal_timing_ensure(now_us) != 0) return;
    if (timing_reject(nfapi_timing_check_dl(&g_internal_timing, internal_now_slot(now_us), t.sfn, t.slot))) return;
    internal_schedule_ind(0, h->phy_id, t.sfn, t.slot, 0, 0, internal_due_us(now_us, t.sfn, t.slot));
}

/* UL_TTI.req: enforce the window plus the k2 floor. TS 38.214
 * 6.1.2.1: the time-domain field "provides a row index m + 1 to a
 * resource allocation table", and k2 is read from that row -- the
 * floor, and synthesise an SRS.ind at the target slot for every SRS
 * PDU (SCF pduType 3) — closing the sounding loop. The SRS PDU body
 * starts with RNTI u16, Handle u32 (3.4.3.3). */
#define NFAPI_UL_TTI_PDU_TYPE_SRS 3u

static void handle_ul_tti(struct gnb_up_state *s,
                          const struct nfapi_hdr *h,
                          const uint8_t *body, uint32_t body_len)
{
    (void)s;
    struct scf_tti t;
    if (scf_tti_head(body, body_len, 1, &t) != 0) {
        GNB_WARN("nfapi-decode-failed", "UL_TTI.request: %u byte body is shorter than its head", body_len);
        return;
    }
    uint64_t now_us = io_now_us();
    if (internal_timing_ensure(now_us) != 0) return;
    if (timing_reject(nfapi_timing_check_ul(&g_internal_timing, internal_now_slot(now_us), t.sfn, t.slot))) return;
    uint64_t due = internal_due_us(now_us, t.sfn, t.slot);
    for (unsigned i = 0; i < t.n_pdus; i++) {
        uint16_t type; const uint8_t *pb; uint32_t pl;
        if (scf_tti_pdu(body, body_len, &t, i, &type, &pb, &pl) != 0) {
            atomic_fetch_add_explicit(&g_bad_n_ue, 1, memory_order_relaxed);
            return;
        }
        if (type != NFAPI_UL_TTI_PDU_TYPE_SRS || pl < 6u) continue;
        internal_schedule_ind(1, h->phy_id, t.sfn, t.slot, rd32(pb + 2), rd16(pb), due);
    }
}

#endif /* GNB_WITH_PHY */

static void dispatch(struct gnb_up_state *s,
                     const uint8_t *msg, uint32_t len)
{
    /* External-PHY mode (SCF 222.10 §4.2): tx_ring frames are already
     * complete SCF messages — forward verbatim to the PNF over UDP and
     * bypass the internal PHY. The PNF owns Slot.ind. */
    if (atomic_load_explicit(&s->nfapi_external, memory_order_acquire)) {
        const int rc = gnb_up_nfapi_udp_send(s, msg, len);
        if (rc != 0) {
            const uint64_t n = atomic_fetch_add_explicit(
                &g_external_tx_fail, 1, memory_order_relaxed);
            if (n < 5u) {
                GNB_ERROR("external-p7-send-failed",
                          "configured P7 transport rejected %u-byte frame: rc=%d",
                          len, rc);
            }
        }
        return;
    }

    struct nfapi_hdr h;
    if (nfapi_hdr_decode(msg, len, &h) != 0) {
        atomic_fetch_add_explicit(&g_drops_bad_header, 1, memory_order_relaxed);
        return;
    }
    if (h.message_length != len) {
        atomic_fetch_add_explicit(&g_drops_length_mismatch, 1, memory_order_relaxed);
        return;
    }
    const uint8_t *body = msg + NFAPI_HDR_LEN;
    uint32_t body_len = len - NFAPI_HDR_LEN;

#ifdef GNB_WITH_PHY
    /* Route through the independent PHY module. Decoded structs alias
     * `body`, which stays valid for the duration of dispatch() (the
     * same-thread rule in nfapi_p7.h). */
    switch (h.msg_id) {
    case NFAPI_MSG_DL_TTI_REQ: {
        struct nfapi_dl_tti_req m;
        if (nfapi_dl_tti_req_decode(body, body_len, &m) == 0)
            (void)phy_handle_dl_tti_req(h.phy_id, &m);
        break;
    }
    case NFAPI_MSG_TX_DATA_REQ: {
        struct nfapi_tx_data_req m;
        if (nfapi_tx_data_req_decode(body, body_len, &m) == 0)
            (void)phy_handle_tx_data_req(h.phy_id, &m);
        break;
    }
    case NFAPI_MSG_UL_TTI_REQ: {
        struct nfapi_ul_tti_req m;
        if (nfapi_ul_tti_req_decode(body, body_len, &m) == 0)
            (void)phy_handle_ul_tti_req(h.phy_id, &m);
        break;
    }
    case NFAPI_MSG_UL_DCI_REQ: {
        struct nfapi_ul_dci_req m;
        if (nfapi_ul_dci_req_decode(body, body_len, &m) == 0)
            (void)phy_handle_ul_dci_req(h.phy_id, &m);
        break;
    }
    default:
        atomic_fetch_add_explicit(&g_drops_unknown_id, 1, memory_order_relaxed);
        break;
    }
#else
    switch (h.msg_id) {
    case NFAPI_MSG_DL_TTI_REQ:  slot_from_dl_tti(s, &h, body, body_len); break;
    case NFAPI_MSG_TX_DATA_REQ:
        internal_tx_data_to_rx_ind(s, &h, body, body_len);
        break;
    case NFAPI_MSG_UL_TTI_REQ:  handle_ul_tti(s, &h, body, body_len); break;
    case NFAPI_MSG_UL_DCI_REQ:  /* simulator has no UL-DCI response */  break;
    default:
        atomic_fetch_add_explicit(&g_drops_unknown_id, 1, memory_order_relaxed);
        break;
    }
#endif /* GNB_WITH_PHY */
}

void *nfapi_io_loop(void *arg) {
    struct gnb_up_state *s = (struct gnb_up_state *)arg;
    uint8_t buf[GNB_RING_SLOT_CAPACITY_BYTES];
    const uint32_t idle_us = s->worker_idle_sleep_us;
    const struct timespec idle = {
        .tv_sec = (time_t)(idle_us / 1000000u),
        .tv_nsec = (long)(idle_us % 1000000u) * 1000L
    };

#ifdef GNB_WITH_PHY
    phy_one_time_init(s);
#else
    /* The L2 slot clock starts when its worker is launched. Anchor the
     * internal PHY at worker startup too: lazily starting its epoch on the
     * first TX request makes a legitimate first burst appear many slots
     * early whenever UE/RLC setup occurs between launch and first traffic.
     * SCF 222.10 section 3.4.1 timing is one shared MAC/PHY timeline. */
    if (!atomic_load_explicit(&s->nfapi_external, memory_order_acquire) &&
        internal_timing_ensure(io_now_us()) != 0) {
        GNB_ERROR("internal-phy-timing-init-failed",
                  "configured internal PHY timing could not be started");
    }
#endif

    while (!atomic_load_explicit(&s->nfapi_io_stop, memory_order_acquire)) {
#ifndef GNB_WITH_PHY
        /* Stub Slot.ind generation is disabled in external mode — the
         * PNF is the slot-clock master and delivers Slot.ind over UDP. */
        if (!atomic_load_explicit(&s->nfapi_external, memory_order_acquire))
            internal_flush_due(s, io_now_us());
#endif
        uint32_t len = 0;
        int rc = gnb_ring_dequeue(s->tx_ring, buf, sizeof(buf), &len);
        if (rc != 0 || len == 0) {
            nanosleep(&idle, NULL);
            continue;
        }
        dispatch(s, buf, len);
    }
    return NULL;
}
