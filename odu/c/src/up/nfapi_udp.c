/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * nfapi_udp.c — external nFAPI P7 transport over UDP (SCF 222.10 §4.2).
 *
 * Implements the explicitly selected external datagram link to a
 * PHY/PNF. tx_ring frames are sent to
 * the peer by the nFAPI I/O thread (gnb_up_nfapi_udp_send, called from
 * dispatch()); a dedicated recv thread reads peer datagrams and enqueues
 * them onto rx_ring, so the CP-IPC worker forwards them to Go as
 * EV_NFAPI_RX unchanged.
 *
 * One datagram == one nFAPI frame. No encode/decode: tx_ring frames are
 * already complete 8-byte-header SCF messages, and inbound datagrams are
 * handed to rx_ring verbatim.
 */
#include "up_state.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_NFAPI
#include "common/gnb_log.h"
#include "nfapi/nfapi_udp.h"
#include "nfapi/nfapi_oai_frame.h"
#include "nfapi/nfapi_ind.h"
#include "sched/gnb_srs_csi.h"
#include "plan/plan.h"
#include "oai_sched.h"
#include "mac/mac_rar.h"
#include "nfapi/nfapi_p7.h"
#include "common/ring.h"
#include "l2_worker.h"

/* SLOT.indication inter-arrival statistics (read by the periodic counters). */
_Atomic uint64_t g_slot_gap_n, g_slot_gap_sum_ns, g_slot_gap_max_ns, g_slot_gap_under, g_slot_gap_over, g_slot_gap_over2ms;

#include <arpa/inet.h>
#include <errno.h>
#include <stdio.h>
#include <netinet/in.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

/* oai-pnf M5 stage 2b fast-path Msg3→Msg4 (defined in l2_worker.c). */
void l2_oai_handle_msg3(struct gnb_up_state *s, uint16_t rnti,
                        uint16_t msg3_sfn, const uint8_t ccch6[6]);

struct nfapi_udp {
    int                  fd;
    struct sockaddr_in   peer;
    pthread_t            rx_thread;
    _Atomic int          stop;
    _Atomic int          spawned;
    struct gnb_up_state *s;
    _Atomic uint_least64_t tx_frames;
    _Atomic uint_least64_t rx_frames;
};

/* The HARQ-ACK part of a UCI PDU: bit k of the payload is the k-th bit
 * of the codebook (TS 38.213 9.1.3: the TB whose DCI carried counter
 * DAI k), read as oai_uci_bit says; it rides in the harq_id field. */
static void uci_push_harq(uint16_t rnti, uint16_t sfn, uint8_t slot, const uint8_t *payload, uint16_t bit_len)
{
    for (uint16_t bit = 0; bit < bit_len; bit++)
        l2_fb_push(0, rnti, sfn, slot, (uint8_t)bit, oai_uci_bit(payload, bit_len, bit));
}

/* The CSI part 1 of a UCI PDU: TS 38.212 Table 6.3.1.1.2-7 (wideband
 * report): CRI, RI, [LI], padding, [PMI], wideband CQI for the first
 * TB, wideband CQI for the second TB (RI > 4). Read at the shape the UE
 * was configured with: the RI right after the CRI (its value maps to
 * the allowed ranks in increasing order), the CQIs from the tail. Bit k
 * of the payload per oai_uci_bit. */
static void uci_push_csi_part1(uint16_t rnti, uint16_t sfn, uint8_t slot, const uint8_t *payload, uint16_t len)
{
    if (len < 4u) return;
    const unsigned cri_bits = CSI_CRI_BITS, ri_bits = CSI_RI_BITS;
    unsigned ri_val = 0;
    for (unsigned k = 0; k < ri_bits; k++)
        ri_val = (ri_val << 1) | oai_uci_bit(payload, len, (uint16_t)(cri_bits + k));
    const uint8_t ri = (uint8_t)(ri_val + 1u);
    const unsigned n_cqi = ri > 4u ? 2u : 1u;
    if (len < cri_bits + ri_bits + 4u * n_cqi) return;
    for (unsigned q2 = 0; q2 < n_cqi; q2++) {
        const uint16_t at = (uint16_t)(len - 4u * (n_cqi - q2));
        uint8_t cqi = 0;
        for (unsigned k = 0; k < 4u; k++)
            cqi |= (uint8_t)(oai_uci_bit(payload, len, (uint16_t)(at + k)) << (3u - k));
        l2_fb_push(3, rnti, sfn, slot, (uint8_t)q2, cqi);
    }
    if (ri_bits) l2_fb_push(6, rnti, sfn, slot, 0, ri);
}

/* Recv thread: blocking recv with a 200 ms timeout so it can observe
 * the stop flag; every datagram is one nFAPI frame → straight to
 * rx_ring. */
static void *nfapi_udp_rx_loop(void *arg) {
    struct nfapi_udp *u = (struct nfapi_udp *)arg;
    struct gnb_up_state *s = u->s;
    uint8_t buf[GNB_RING_SLOT_CAPACITY_BYTES];
    uint8_t inner[GNB_RING_SLOT_CAPACITY_BYTES];
    while (!atomic_load_explicit(&u->stop, memory_order_acquire)) {
        struct sockaddr_in sender;
        socklen_t sender_len = sizeof(sender);
        ssize_t n = recvfrom(u->fd, buf, sizeof(buf), 0,
                             (struct sockaddr *)&sender, &sender_len);
        if (n <= 0) {
            /* timeout / interrupt / peer-side close → re-check stop */
            continue;
        }
        if (atomic_load_explicit(&s->nfapi_oai_profile, memory_order_acquire)) {
            /* oai-pnf dialect: verify + strip the 18-byte OAI header
             * back to our 8-byte form, absorb the nFAPI-only streams. */
            uint32_t inner_len = 0;
            uint16_t msg_id    = 0;
            int rc = nfapi_oai_unwrap(buf, (uint32_t)n, inner, sizeof(inner),
                                      &inner_len, &msg_id);
            if (rc != 0) {
                uint64_t bad = atomic_fetch_add_explicit(&s->nfapi_oai_bad_rx,
                                                         1, memory_order_relaxed);
                if (bad == 0) {
                    GNB_WARN("oai-rx-decode-failed",
                             "rc=%d datagram_bytes=%zd message_id=0x%04x; datagram dropped",
                             rc, n, msg_id);
                }
                continue;
            }
            atomic_fetch_add_explicit(&u->rx_frames, 1, memory_order_relaxed);
            /* Every P7 message id the PNF sends, announced once. A
             * handler whose guard silently rejects the message (wrong
             * id, short body) is otherwise indistinguishable from a PHY
             * that never sent it — that ambiguity has cost real
             * debugging time on both the UCI and SRS paths. */
            { static _Atomic uint32_t seen[256];
              uint8_t k = (uint8_t)(msg_id & 0xffu);
              if (atomic_fetch_add_explicit(&seen[k], 1, memory_order_relaxed) == 0)
                  GNB_DEBUG("p7-message-first-seen",
                            "message_id=0x%04x frame_bytes=%u", msg_id, inner_len); }
            if (msg_id == NFAPI_OAI_MSG_TIMING_INFO) {
                atomic_fetch_add_explicit(&s->nfapi_oai_timing_rx, 1,
                                          memory_order_relaxed);
                continue;
            }
            if (msg_id == NFAPI_MSG_SLOT_IND) {
                /* {sfn u16, slot u16} BE — the L2 worker's external
                 * slot clock. Not forwarded to rx_ring: no other
                 * consumer exists and the tick path must stay short. */
                if (inner_len >= 12 && s->slot_ring) {
                    static _Atomic uint64_t forked;
                    uint32_t sfn  = (uint32_t)((inner[8] << 8) | inner[9]);
                    uint32_t slot = (uint32_t)((inner[10] << 8) | inner[11]);
                    /* Publish the PHY's CURRENT slot for the L2 worker's
                     * clock (bounded staleness: one UDP receive). The
                     * ring stays as the per-tick event feed. */
                    atomic_store_explicit(&s->nfapi_last_slot,
                                          0x80000000u | ((sfn & 0x3ffu) << 16)
                                                      | (slot & 0x1fu),
                                          memory_order_release);
                    struct timespec observed;
                    if (sender.sin_addr.s_addr == u->peer.sin_addr.s_addr &&
                        sender.sin_port == u->peer.sin_port &&
                        sfn < 1024 && slot < gnb_cell_slots_per_frame(&s->cell) &&
                        clock_gettime(CLOCK_MONOTONIC, &observed) == 0) {
                        const uint64_t now_ns = (uint64_t)observed.tv_sec * 1000000000ull + (uint64_t)observed.tv_nsec;
                        /* The slot clock's inter-arrival as this thread sees
                         * it: a skipped slot in the worker (slot-overrun) is
                         * the PHY's indications bunching when the gaps here
                         * are under half a slot and over a slot and a half,
                         * and the worker's own absence otherwise. */
                        const uint64_t prev_ns = atomic_load_explicit(&s->nfapi_slot_rx_mono_ns, memory_order_relaxed);
                        if (prev_ns != 0u && now_ns > prev_ns) {
                            const uint64_t gap = now_ns - prev_ns;
                            atomic_fetch_add_explicit(&g_slot_gap_n, 1, memory_order_relaxed);
                            atomic_fetch_add_explicit(&g_slot_gap_sum_ns, gap, memory_order_relaxed);
                            if (gap > atomic_load_explicit(&g_slot_gap_max_ns, memory_order_relaxed))
                                atomic_store_explicit(&g_slot_gap_max_ns, gap, memory_order_relaxed);
                            if (gap < 250000u) atomic_fetch_add_explicit(&g_slot_gap_under, 1, memory_order_relaxed);
                            if (gap > 750000u) atomic_fetch_add_explicit(&g_slot_gap_over, 1, memory_order_relaxed);
                            if (gap > 2000000u) atomic_fetch_add_explicit(&g_slot_gap_over2ms, 1, memory_order_relaxed);
                        }
                        atomic_store_explicit(&s->nfapi_slot_rx_mono_ns, now_ns, memory_order_release);
                        atomic_fetch_add_explicit(&s->nfapi_slot_rx_count, 1, memory_order_relaxed);
                    }
                    (void)gnb_ring_enqueue(s->slot_ring, inner + 8, 4);
                    /* The received slot clock, in the log at DEBUG (module
                     * nfapi); the module's configured level is the only
                     * filter. The MAC logs every P7 message it builds the
                     * same way (p7-build). */
                    /* Once per frame: the clock's line for every slot (2000
                     * a second at 30 kHz, with the P7 builds and submissions
                     * beside it) had journald suppressing 67k lines per
                     * interval on the rig, the failures among them. */
                    if (slot == 0u && gnb_log_enabled(GNB_MOD_NFAPI, GNB_LVL_DEBUG))
                        gnb_log_event("DEBUG", GNB_MOD_NFAPI, "slot-indication",
                                      "SLOT.indication received sfn=%u slot=%u",
                                      (unsigned)sfn, (unsigned)slot);
                    if (atomic_fetch_add_explicit(&forked, 1,
                                                  memory_order_relaxed) == 0) {
                        GNB_INFO("slot-indication-clock-active",
                                 "SLOT.indication drives slot_ring: sfn=%u slot=%u",
                                 (unsigned)sfn, (unsigned)slot);
                    }
                }
                continue;
            }
            if (msg_id == NFAPI_MSG_RX_DATA_IND && inner_len >= 14) {
                /* Translate OAI's RX_Data.indication PDU prefix into
                 * our codec's form. Shared: sfn u16 | slot u16 |
                 * n_pdus u16. Per-PDU: OAI = handle u32, rnti u16,
                 * harq u8, pdu_len u32, ul_cqi u8, TA u16, rssi u16,
                 * payload; ours = handle u32, rnti u16, harq u8,
                 * pdu_tag u8 (=0), pdu_len u32, payload. */
                uint8_t xl[GNB_RING_SLOT_CAPACITY_BYTES];
                const uint8_t *in8 = inner + 8;
                uint32_t blen = inner_len - 8;
                uint32_t npdus = ((uint32_t)in8[4] << 8) | in8[5];
                /* our codec's head is sfn2 slot2 npdu2 pad2 (8B); OAI's
                 * is sfn2 slot2 npdu2 (6B) — insert the pad. */
                uint32_t ro = 6, wo = 8;
                memcpy(xl + 8, in8, 6);
                xl[8 + 6] = 0; xl[8 + 7] = 0;
                int ok = 1;
                for (uint32_t i = 0; i < npdus && ok; i++) {
                    if (ro + 16 > blen) { ok = 0; break; }
                    uint32_t plen = ((uint32_t)in8[ro + 7] << 24) |
                                    ((uint32_t)in8[ro + 8] << 16) |
                                    ((uint32_t)in8[ro + 9] << 8)  |
                                    in8[ro + 10];
                    if (ro + 16 + plen > blen ||
                        wo + 12 + plen > sizeof(xl) - 8) { ok = 0; break; }
                    GNB_DEBUG_RATED_UE("rx-data-pdu", (uint16_t)((in8[ro + 4] << 8) | in8[ro + 5]),
                                      "RX_Data.indication from=PNF to=DU-MAC sfn=%u slot=%u pdu_index=%u harq_id=%u payload_bytes=%u next=MAC-PDU-dispatch",
                                      (unsigned)((in8[0] << 8) | in8[1]),
                                      (unsigned)((in8[2] << 8) | in8[3]),
                                      (unsigned)i, (unsigned)in8[ro + 6], plen);
                    memcpy(xl + 8 + wo, in8 + ro, 7);   /* handle+rnti+harq */
                    xl[8 + wo + 7] = 0;                 /* pdu_tag          */
                    memcpy(xl + 8 + wo + 8, in8 + ro + 7, 4); /* pdu_len    */
                    memcpy(xl + 8 + wo + 12, in8 + ro + 16, plen);
                    ro += 16 + plen;
                    wo += 12 + plen;
                }
                if (ok) {
                    uint32_t tlen = 8 + wo;
                    memcpy(xl, inner, 4);
                    xl[4] = (uint8_t)(tlen >> 24); xl[5] = (uint8_t)(tlen >> 16);
                    xl[6] = (uint8_t)(tlen >> 8);  xl[7] = (uint8_t)tlen;
                    { static _Atomic uint64_t n;
                      if (atomic_fetch_add_explicit(&n, 1, memory_order_relaxed) == 0)
                        GNB_INFO("rx-data-indication-active",
                                 "first RX_Data.indication from PNF: pdus=%u translated_bytes=%u",
                                 npdus, tlen); }
                    /* Fast-path Msg3→Msg4: the first PDU's MAC PDU, if a
                     * 48-bit CCCH (subheader 0x34, LCID 52), is Msg3.
                     * Answer with Msg4 immediately (see
                     * l2_oai_handle_msg3). in8: sfn2 slot2 npdu2, pdu:
                     * handle4 rnti2 harq1 pdulen4 cqi1 ta2 rssi2 pay. */
                    if (npdus >= 1 && blen >= 6 + 16 + 7) {
                        uint16_t rnti = (uint16_t)((in8[6+4] << 8) | in8[6+5]);
                        const uint8_t *pay = in8 + 6 + 16;
                        uint16_t m3sfn = (uint16_t)((in8[0] << 8) | in8[1]);
                        if (pay[0] == 0x34) /* R|F|LCID=52 (CCCH48) */
                            l2_oai_handle_msg3(s, rnti, m3sfn, pay + 1);
                    }
                    (void)gnb_ring_enqueue(s->rx_ring, xl, tlen);
                } else {
                    atomic_fetch_add_explicit(&s->nfapi_oai_bad_rx, 1,
                                              memory_order_relaxed);
                    GNB_WARN("rx-data-pdu-invalid",
                             "RX_Data.indication from=PNF to=DU-MAC advertised_pdus=%u body_bytes=%u input_offset=%u output_offset=%u cause=truncated-or-oversized-PDU impact=indication-dropped",
                             npdus, blen, ro, wo);
                }
                continue;
            }
            if (msg_id == NFAPI_MSG_CRC_IND && inner_len >= 14) {
                /* Decoded by the GENERATED decoder. The code-block
                 * status bitmap between num_cb and ul_cqi is
                 * variable-length, so every field after it moves with
                 * the code-block count -- that belongs in the field
                 * table, not in pointer arithmetic here. */
                const uint8_t *in8 = inner + 8; uint32_t blen = inner_len - 8;
                uint16_t sfn = (uint16_t)((in8[0] << 8) | in8[1]);
                uint16_t slot = (uint16_t)((in8[2] << 8) | in8[3]);
                uint32_t n = ((uint32_t)in8[4] << 8) | in8[5];
                uint32_t ro = 6;
                for (uint32_t i = 0; i < n; i++) {
                    struct nfapi_crc_ind_entry ce;
                    int used = nfapi_crc_ind_entry_pdu_decode(in8 + ro, blen - ro, &ce);
                    if (used <= 0) {
                        GNB_WARN("crc-pdu-invalid",
                                 "CRC.indication from=PNF to=DU-MAC sfn=%u slot=%u pdu_index=%u remaining_bytes=%u decoder_result=%d impact=remaining-feedback-not-processed",
                                 (unsigned)sfn, (unsigned)slot, (unsigned)i,
                                 blen - ro, used);
                        break;
                    }
                    ro += (uint32_t)used;
                    /* ul_cqi (SCF 3.4.8: SNR = -64 + 0.5 x value dB, 255 =
                     * not measured) and rssi tell a failed block that was
                     * never received (no energy) from one received and
                     * not decoded - the reason behind a CRC failure. */
                    GNB_DEBUG_RATED_UE("crc-pdu-feedback", ce.rnti,
                                      "CRC.indication from=PNF to=DU-MAC sfn=%u slot=%u harq_id=%u tb_crc_status=%u timing_advance=%u ul_cqi=%u rssi=%u next=HARQ-feedback",
                                      (unsigned)sfn, (unsigned)slot,
                                      (unsigned)ce.harq_id, (unsigned)ce.tb_crc_status,
                                      (unsigned)ce.timing_advance, (unsigned)ce.ul_cqi, (unsigned)ce.rssi);
                    /* A failure is rare and is the line that explains a
                     * retransmission: never rate-limited away. */
                    if (ce.tb_crc_status != 0)
                        GNB_DEBUG_UE("crc-fail", ce.rnti,
                                     "PUSCH sfn=%u slot=%u harq_id=%u not decoded: ul_cqi=%u (SNR %d dB, 255 = not measured) rssi=%u timing_advance=%u",
                                     (unsigned)sfn, (unsigned)slot, (unsigned)ce.harq_id, (unsigned)ce.ul_cqi,
                                     ce.ul_cqi == 255u ? 0 : -64 + (int)ce.ul_cqi / 2, (unsigned)ce.rssi,
                                     (unsigned)ce.timing_advance);
                    l2_fb_push(1, ce.rnti, sfn, (uint8_t)slot, ce.harq_id,
                               ce.tb_crc_status == 0 ? 1u : 0u);
                    /* TimingAdvance 0..63 is the TA command the UE needs
                     * (31 = no change); 0xffff means not measured. */
                    if (ce.tb_crc_status == 0 && ce.timing_advance <= 63u)
                        l2_fb_push(5, ce.rnti, sfn, (uint8_t)slot, 0,
                                   (uint8_t)ce.timing_advance);
                }
                { static _Atomic uint64_t c;
                  if (atomic_fetch_add_explicit(&c, 1, memory_order_relaxed) == 0)
                    GNB_INFO("crc-indication-active",
                             "first CRC.indication from PNF: entries=%u sfn=%u slot=%u",
                             n, sfn, slot); }
                continue;
            }
            /* UCI CRC field (format 2/3/4 and PUSCH parts): 0 = CRC
             * pass, 1 = missed detection (nothing received), 2 = no CRC
             * in the code used, i.e. a short Reed-Muller block that WAS
             * decoded. Only 1 means "no payload". */
#define UCI_CRC_MISSED 1u
            if (msg_id == NFAPI_MSG_UCI_IND && inner_len >= 14) {
                /* OAI UCI.indication: sfn2 slot2 num_ucis2 | per UCI:
                 * pdu_type2 pdu_size2 then the PUCCH body: for format 0/1
                 * (pdu_type 1): pduBitmap1 handle4 rnti2 pucch_format1
                 * ul_cqi1 ta2 rssi2 [SR: ind1 conf1] [HARQ: num1 conf1
                 * harq_value[num]] (SCF 3.4.9, OAI pack_nr_uci_pucch_0_1).
                 * harq_value 0 = ACK? no: SCF HarqValue 0 = pass/ACK,
                 * 1 = fail/NACK, 2 = not present (DTX). */
                const uint8_t *in8 = inner + 8; uint32_t blen = inner_len - 8;
                uint16_t sfn = (uint16_t)((in8[0] << 8) | in8[1]);
                uint16_t slot = (uint16_t)((in8[2] << 8) | in8[3]);
                uint32_t n = ((uint32_t)in8[4] << 8) | in8[5];
                uint32_t ro = 6;
                /* Log only decoded envelope metadata. UCI bodies may carry
                 * UE control information and are never hex-dumped. */
                GNB_DEBUG("uci-indication-rx",
                          "sfn=%u slot=%u ucis=%u body_bytes=%u",
                          sfn, slot, n, blen);
                for (uint32_t i = 0; i < n; i++) {
                    if (ro + 4 > blen) break;
                    uint16_t ptype = (uint16_t)((in8[ro] << 8) | in8[ro + 1]);
                    uint16_t psize = (uint16_t)((in8[ro + 2] << 8) | in8[ro + 3]);
                    (void)psize;   /* informational only — see below */
                    /* pdu_size on this dialect is the SENDER'S in-memory
                     * struct size (sizeof nfapi_nr_uci_pucch_pdu_*), NOT
                     * the packed length: a 15-byte format-0/1 body is
                     * declared 24 and a 17-byte format-2 body 80. Using
                     * it to bound or to advance therefore rejects whole
                     * PDUs and desynchronises every PDU after the first.
                     * The packed length is recoverable from the PDU
                     * itself — a 13-byte head plus exactly the optional
                     * parts pduBitmap announces — so bound by what the
                     * datagram actually holds and advance by what we
                     * consumed. */
                    const uint8_t *u = in8 + ro + 4;
                    uint32_t ul = blen - (ro + 4);
                    uint32_t q = 0;
                    /* Both PDU types share the 13-byte head (pduBitmap,
                     * handle, rnti, format, ul_cqi, TA, RSSI); the
                     * OPTIONAL parts differ (SCF 3.4.9):
                     *   type 1 (format 0/1): SR = indication+confidence,
                     *     HARQ = count+confidence+values;
                     *   type 2 (format 2/3/4): every part is
                     *     [crc] + bit_len(u16) + ceil(bits/8) payload,
                     *     and CSI part 1 carries the periodic report. */
                    if (ptype == 2 && ul >= 13) {
                        const uint16_t uci_rnti = (uint16_t)((u[5] << 8) | u[6]);
                        GNB_DEBUG_RATED_UE("uci-pucch-234-rx", uci_rnti,
                                     "sfn=%u slot=%u format=%u bitmap=0x%x body_bytes=%u declared_pdu_size=%u",
                                     sfn, slot, u[7], u[0], ul, psize);
                    }
                    { extern _Atomic uint64_t g_uci_f01, g_uci_f234;
                      if (ptype == 1) atomic_fetch_add_explicit(&g_uci_f01, 1, memory_order_relaxed);
                      else if (ptype == 2) atomic_fetch_add_explicit(&g_uci_f234, 1, memory_order_relaxed); }
                    /* SCF 3.4.9 pduType: 0 PUSCH, 1 PUCCH format 0/1,
                     * 2 PUCCH format 2/3/4. */
                    /* A UCI.indication with neither SR nor HARQ set is a
                     * DTX report: the PHY ran the reception and found
                     * nothing. Log the ones that DO carry something, so
                     * an all-DTX stream is distinguishable from a parse
                     * fault. */
                    if (ptype == 1 && ul >= 13 && u[0] != 0) {
                        const uint16_t uci_rnti = (uint16_t)((u[5] << 8) | u[6]);
                        GNB_DEBUG_RATED_UE("uci-pucch-01-rx", uci_rnti,
                                     "sfn=%u slot=%u bitmap=0x%x format=%u ul_cqi=%u body_bytes=%u short=%s",
                                     sfn, slot, u[0], u[7], u[8], ul,
                                     ul >= 15 ? "false" : "true");
                    }
                    /* Decode with the GENERATED decoder rather than
                     * walking the bytes here. This block used to be a
                     * second, independent parser of the same PDUs --
                     * the other lives in nfapi_p7.c -- and both of the
                     * bugs that cost the most time this session were in
                     * it: crc == 2 read as failure when it means "this
                     * code carries no CRC", and a payload read MSB-first
                     * when the dialect packs it LSB-first. The layout
                     * now has one description, in
                     * codecs/tools/nfapigen/definitions/p7_indications.json,
                     * checked against captured frames. */
                    if (ptype == 1 && ul >= 13) {
                        struct nfapi_uci_pucch_0_1 d;
                        if (nfapi_uci_pucch_0_1_pdu_decode(u, ul, &d) < 0) goto uci_done;
                        if (d.ul_cqi != 0xffu)   /* the PUCCH's SINR: the PUCCH power loop's input */
                            l2_fb_push(8, d.rnti, sfn, (uint8_t)slot, 0, d.ul_cqi);
                        if (d.timing_advance <= 63u)
                            l2_fb_push(5, d.rnti, sfn, (uint8_t)slot, 0, (uint8_t)d.timing_advance);
                        if ((d.pdu_bitmap & 0x01u) && d.sr_indication)
                            l2_fb_push(2, d.rnti, sfn, (uint8_t)slot, 0, 1);
                        if (d.pdu_bitmap & 0x02u) {
                            for (uint8_t k = 0; k < d.num_harq && k < 2u; k++) {
                                uint8_t hv = d.harq_value[k].value;
                                /* 0 = ACK, 1 = NACK, 2 = DTX.
                                 *
                                 * That is OAI's convention and it is the
                                 * INVERSE of the spec: SCF 222.10.00
                                 * Table 3.4.9.4-2 defines 0 = NACK,
                                 * 1 = ACK. Verified in both directions
                                 * -- the local SCF text, and OAI's
                                 * pucch_rx.c which prints
                                 * harq_value == 0 as "ACK". Following
                                 * OAI is right against this peer and
                                 * WRONG against a conformant PHY, so
                                 * whoever brings up UCI on the
                                 * Aerial/cuPHY path must map it the SCF
                                 * way or every acknowledgement becomes a
                                 * negative one. DTX is not a NACK; the
                                 * timer path handles it. */
                                /* Bit k of the codebook is the TB whose
                                 * DCI carried counter DAI k (TS 38.213
                                 * 9.1.3): it rides in the harq_id field. */
                                if (hv == 0u)      l2_fb_push(0, d.rnti, sfn, (uint8_t)slot, k, 1);
                                else if (hv == 1u) l2_fb_push(0, d.rnti, sfn, (uint8_t)slot, k, 0);
                            }
                        }
                        q = (uint32_t)nfapi_uci_pucch_0_1_pdu_decode(u, ul, &d);
                    } else if (ptype == 2 && ul >= 13) {
                        struct nfapi_uci_pucch_2_3_4 d;
                        int consumed = nfapi_uci_pucch_2_3_4_pdu_decode(u, ul, &d);
                        if (consumed < 0) goto uci_done;
                        if (d.ul_cqi != 0xffu)   /* the PUCCH's SINR: the PUCCH power loop's input */
                            l2_fb_push(8, d.rnti, sfn, (uint8_t)slot, 0, d.ul_cqi);
                        if (d.timing_advance <= 63u)
                            l2_fb_push(5, d.rnti, sfn, (uint8_t)slot, 0, (uint8_t)d.timing_advance);
                        if ((d.pdu_bitmap & 0x01u) && d.sr_bit_len) {
                            uint32_t nb = (d.sr_bit_len + 7u) / 8u;
                            for (uint32_t k = 0; k < nb && k < sizeof(d.sr_payload); k++)
                                if (d.sr_payload[k]) { l2_fb_push(2, d.rnti, sfn, (uint8_t)slot, 0, 1); break; }
                        }
                        /* crc: 1 = missed detection (no payload); 0 = CRC
                         * passed; 2 = the code carries no CRC, i.e. a
                         * short block that WAS decoded. */
                        if ((d.pdu_bitmap & 0x02u) && d.harq_crc != UCI_CRC_MISSED)
                            uci_push_harq(d.rnti, sfn, (uint8_t)slot, d.harq_payload, d.harq_bit_len);
                        if ((d.pdu_bitmap & 0x04u) && d.csi_part1_crc != UCI_CRC_MISSED)
                            uci_push_csi_part1(d.rnti, sfn, (uint8_t)slot, d.csi_part1_payload, d.csi_part1_bit_len);
                        q = (uint32_t)consumed;
                    } else if (ptype == 0 && ul >= 12) {
                        /* UCI the PHY decoded from a PUSCH whose PDU carried
                         * the puschUci part (SCF 3.4.9.1): the HARQ-ACK
                         * codebook and the CSI report the UE multiplexed
                         * there instead of on its PUCCH (TS 38.213 9.2.5),
                         * the same parts as the format 2/3/4 PDU. */
                        struct nfapi_uci_pusch d;
                        int consumed = nfapi_uci_pusch_pdu_decode(u, ul, &d);
                        if (consumed < 0) goto uci_done;
                        { extern _Atomic uint64_t g_uci_pusch;
                          atomic_fetch_add_explicit(&g_uci_pusch, 1, memory_order_relaxed); }
                        GNB_DEBUG_RATED_UE("uci-pusch-rx", d.rnti,
                                     "sfn=%u slot=%u bitmap=0x%x harq_bits=%u csi1_bits=%u body_bytes=%u",
                                     sfn, slot, d.pdu_bitmap, d.harq_bit_len, d.csi_part1_bit_len, ul);
                        if (d.ul_cqi != 0xffu)
                            l2_fb_push(4, d.rnti, sfn, (uint8_t)slot, 0, d.ul_cqi);
                        if ((d.pdu_bitmap & 0x02u) && d.harq_crc != UCI_CRC_MISSED)
                            uci_push_harq(d.rnti, sfn, (uint8_t)slot, d.harq_payload, d.harq_bit_len);
                        if ((d.pdu_bitmap & 0x04u) && d.csi_part1_crc != UCI_CRC_MISSED)
                            uci_push_csi_part1(d.rnti, sfn, (uint8_t)slot, d.csi_part1_payload, d.csi_part1_bit_len);
                        q = (uint32_t)consumed;
                    }
uci_done:
                    /* q is what this PDU actually occupied; 0 means we
                     * could not parse it (unknown type or a short head),
                     * and consuming the remainder ends the loop rather
                     * than walking into misaligned bytes. */
                    ro += 4 + (q ? q : ul);
                }
                { static _Atomic uint64_t c;
                  if (atomic_fetch_add_explicit(&c, 1, memory_order_relaxed) == 0)
                    GNB_INFO("uci-indication-active",
                             "first UCI.indication from PNF: ucis=%u sfn=%u slot=%u",
                             n, sfn, slot); }
                continue;
            }
            if (msg_id == NFAPI_MSG_SRS_IND && inner_len >= 15) {
                /* Decoded by the GENERATED decoder, which steps over the
                 * report TLV by its own declared length: that body is
                 * vendor and report-type specific, and the fixed part
                 * carries what timing actually needs. */
                const uint8_t *in8 = inner + 8; uint32_t blen = inner_len - 8;
                uint16_t sfn = (uint16_t)((in8[0] << 8) | in8[1]);
                uint16_t slot = (uint16_t)((in8[2] << 8) | in8[3]);
                uint32_t np = in8[6], ro = 7;
                for (uint32_t i = 0; i < np; i++) {
                    struct nfapi_srs_ind_pdu se;
                    const uint32_t at = ro;
                    int used = nfapi_srs_ind_pdu_pdu_decode(in8 + ro, blen - ro, &se);
                    if (used <= 0) break;
                    ro += (uint32_t)used;
                    if (se.timing_advance_offset <= 63u)
                        l2_fb_push(5, se.rnti, sfn, (uint8_t)slot, 0,
                                   (uint8_t)se.timing_advance_offset);
                    /* The report itself (SCF Table 3.4.10-2, tag 0: the
                     * value follows the 18-byte fixed part in place):
                     * report type bit 0 is the Channel I/Q Matrix (Table
                     * 3.4.10.0C-1), from which the UL TPMI is chosen. */
                    if (se.report_tag == 0u && (se.report_type & 0x01u) &&
                        se.report_length != 0u && at + 18u + se.report_length <= blen) {
                        /* The channel matrix reduced to TPMI and rank off the
                         * scheduler's thread (sched/gnb_srs_csi.h). */
                        struct srs_meas sm;
                        memset(&sm, 0, sizeof(sm));
                        const int srs_ok = gnb_srs_parse_iq_report(in8 + at + 18u, se.report_length, &sm) == 0;
                        const uint8_t srs_tpmi = sm.tpmi, srs_rank = (uint8_t)(sm.rank_measured ? sm.rank : 0u);
                        if (srs_ok) {
                            gnb_srs_chan_publish(se.rnti, &sm);   /* for MU-MIMO grouping, read on the plan's thread */
                            /* The rank beside the TPMI, each whole: four ports
                             * have TPMI 0..27 (TS 38.211 Table 6.3.1.5-3). */
                            l2_fb_push(7, se.rnti, sfn, (uint8_t)slot,
                                       srs_rank, srs_tpmi);
                        }
                    }
                }
                { static _Atomic uint64_t c;
                  if (atomic_fetch_add_explicit(&c, 1, memory_order_relaxed) == 0)
                    GNB_INFO("srs-indication-active",
                             "first SRS.indication from PNF: pdus=%u sfn=%u slot=%u",
                             np, sfn, slot); }
                continue;
            }
            if (msg_id == NFAPI_MSG_RACH_IND && inner_len >= 13) {
                /* Decoded by the GENERATED decoder and turned straight
                 * into RA requests.
                 *
                 * This used to re-serialise the OAI layout into our SCF
                 * dialect so that cp_ipc could decode it AGAIN with a
                 * hand-written decoder and pull the same fields out --
                 * two hand-written layouts and a round trip to move a
                 * preamble index across a ring. Decoding once, here,
                 * removes both. cp_ipc's path stays for the in-process
                 * PHY, which really does deliver SCF-dialect frames. */
                const uint8_t *in8 = inner + 8; uint32_t blen = inner_len - 8;
                uint16_t sfn  = (uint16_t)((in8[0] << 8) | in8[1]);
                uint16_t slot = (uint16_t)((in8[2] << 8) | in8[3]);
                uint32_t np = in8[4], ro = 5;
                for (uint32_t i = 0; i < np; i++) {
                    struct nfapi_rach_ind_pdu rp;
                    int used = nfapi_rach_ind_pdu_pdu_decode(in8 + ro, blen - ro, &rp);
                    if (used <= 0) break;
                    ro += (uint32_t)used;
                    for (uint8_t k = 0; k < rp.num_preamble && k < 4u; k++) {
                        struct ra_request rr = {
                            .phy_id         = 1u,
                            .phy_cell_id    = rp.phy_cell_id,
                            .sfn            = sfn,
                            .slot           = slot,
                            .timing_adv     = rp.preamble[k].timing_advance,
                            .preamble_index = rp.preamble[k].preamble_index,
                            .freq_index     = rp.freq_index,
                            .symbol_index   = rp.symbol_index,
                        };
                        (void)gnb_ring_enqueue(s->ra_ring, &rr, sizeof(rr));
                    }
                }
                { static _Atomic uint64_t c;
                  if (atomic_fetch_add_explicit(&c, 1, memory_order_relaxed) == 0)
                    GNB_INFO("rach-indication-active",
                             "first RACH.indication from PNF: pdus=%u sfn=%u slot=%u",
                             np, sfn, slot); }
                continue;
            }
            (void)gnb_ring_enqueue(s->rx_ring, inner, inner_len);
            continue;
        }
        (void)gnb_ring_enqueue(s->rx_ring, buf, (uint32_t)n);
        atomic_fetch_add_explicit(&u->rx_frames, 1, memory_order_relaxed);
    }
    return NULL;
}

/* Read the OAI-profile receive clock; no wall-clock tick, process liveness or
 * packet-capture process may manufacture a positive observation here. */
int gnb_up_p7_liveness(uint64_t *count, int64_t *age_ms) {
    if (!count || !age_ms) return -1;
    *count = 0;
    *age_ms = -1;
    struct gnb_up_state *s = up_state();
    if (!s) return -1;
    *count = atomic_load_explicit(&s->nfapi_slot_rx_count, memory_order_acquire);
    uint64_t last = atomic_load_explicit(&s->nfapi_slot_rx_mono_ns, memory_order_acquire);
    if (!last) return 0;
    struct timespec now;
    if (clock_gettime(CLOCK_MONOTONIC, &now) != 0) return -1;
    uint64_t ns = (uint64_t)now.tv_sec * 1000000000ull + (uint64_t)now.tv_nsec;
    if (ns < last) return -1;
    *age_ms = (int64_t)((ns - last) / 1000000ull);
    return 0;
}

int gnb_up_nfapi_udp_open(struct gnb_up_state *s,
                          const char *bind_addr, uint16_t bind_port,
                          const char *peer_addr, uint16_t peer_port)
{
    if (!s || !peer_addr || !peer_addr[0]) return -EINVAL;
    if (s->nfapi_udp) return -EALREADY;

    struct nfapi_udp *u = calloc(1, sizeof(*u));
    if (!u) return -ENOMEM;
    u->s = s;

    u->fd = socket(AF_INET, SOCK_DGRAM, IPPROTO_UDP);
    if (u->fd < 0) { int e = -errno; free(u); return e; }

    struct sockaddr_in la;
    memset(&la, 0, sizeof(la));
    la.sin_family      = AF_INET;
    la.sin_port        = htons(bind_port);
    la.sin_addr.s_addr = htonl(INADDR_ANY);
    if (bind_addr && bind_addr[0] &&
        inet_pton(AF_INET, bind_addr, &la.sin_addr) != 1) {
        close(u->fd); free(u); return -EINVAL;
    }
    if (bind(u->fd, (struct sockaddr *)&la, sizeof(la)) != 0) {
        int e = -errno; close(u->fd); free(u); return e;
    }

    memset(&u->peer, 0, sizeof(u->peer));
    u->peer.sin_family = AF_INET;
    u->peer.sin_port   = htons(peer_port);
    if (inet_pton(AF_INET, peer_addr, &u->peer.sin_addr) != 1) {
        close(u->fd); free(u); return -EINVAL;
    }

    /* 200 ms recv timeout so the rx thread polls the stop flag. */
    struct timeval tv = { .tv_sec = 0, .tv_usec = 200 * 1000 };
    (void)setsockopt(u->fd, SOL_SOCKET, SO_RCVTIMEO, &tv, sizeof(tv));

    s->nfapi_udp = u;
    atomic_store_explicit(&s->nfapi_external, 1, memory_order_release);

    if (pthread_create(&u->rx_thread, NULL, nfapi_udp_rx_loop, u) != 0) {
        atomic_store_explicit(&s->nfapi_external, 0, memory_order_release);
        s->nfapi_udp = NULL;
        close(u->fd); free(u);
        return -EAGAIN;
    }
    atomic_store_explicit(&u->spawned, 1, memory_order_release);
    gnb_log_event("INFO", GNB_MOD_NFAPI, "p7-udp-ready",
                  "P7 UDP socket bound configured_bind=%s:%u configured_pnf=%s:%u state=socket-ready peer_readiness=not-observed",
                  bind_addr && bind_addr[0] ? bind_addr : "wildcard",
                  (unsigned)bind_port, peer_addr, (unsigned)peer_port);
    return 0;
}

/* True iff frame carries the SCF 8-byte header (phy_id u16 | msg_id
 * u16 | total_len u32, big-endian, total includes the header). The
 * any non-SCF private framing fails the length
 * check. */
static int is_scf_frame(const uint8_t *f, uint32_t len)
{
    if (len < 8) return 0;
    uint32_t total = ((uint32_t)f[4] << 24) | ((uint32_t)f[5] << 16) |
                     ((uint32_t)f[6] << 8) | f[7];
    return total == len;
}

int gnb_up_nfapi_udp_send(struct gnb_up_state *s,
                          const void *frame, uint32_t len)
{
    if (!s || !s->nfapi_udp || !frame || len == 0) return -EINVAL;
    struct nfapi_udp *u = s->nfapi_udp;
    if (atomic_load_explicit(&s->nfapi_oai_profile, memory_order_acquire)) {
        /* The pinned oai-pnf contract accepts only complete SCF frames.
         * Malformed internal input is an explicit transport failure. */
        if (!is_scf_frame(frame, len)) {
            GNB_ERROR("p7-invalid-egress-frame",
                      "P7 TX rejected from=DU to=PNF frame_bytes=%u cause=invalid-SCF-envelope impact=frame-not-sent", len);
            return -EPROTO;
        }
        uint8_t out[GNB_RING_SLOT_CAPACITY_BYTES + 16];
        uint32_t out_len = 0;
        uint8_t seq = (uint8_t)atomic_fetch_add_explicit(
            &s->nfapi_oai_txseq, 1, memory_order_relaxed);
        if (nfapi_oai_wrap(frame, len, seq, out, sizeof(out), &out_len) != 0) {
            GNB_ERROR("p7-wrap-failed",
                      "P7 TX rejected from=DU to=PNF frame_bytes=%u sequence=%u cause=OAI-envelope-encoding impact=frame-not-sent", len, (unsigned)seq);
            return -EINVAL;
        }
        ssize_t wn = sendto(u->fd, out, out_len, 0,
                            (struct sockaddr *)&u->peer, sizeof(u->peer));
        if (wn < 0) {
            int error_number = errno;
            GNB_WARN("p7-datagram-send-failed",
                     "P7 TX failed from=DU to=PNF message_id=0x%02x%02x wire_bytes=%u errno=%d impact=datagram-not-submitted",
                     out[2], out[3], out_len, error_number);
            return -error_number;
        }
        /* One in a frame's worth of datagrams (see slot-indication). */
        if ((seq % 20u) == 0u)
            GNB_DEBUG("p7-datagram-submitted",
                      "P7 TX submitted from=DU to=PNF message_id=0x%02x%02x sequence=%u wire_bytes=%zd peer_receipt=not-observed",
                      out[2], out[3], (unsigned)seq, wn);
        if (atomic_fetch_add_explicit(&u->tx_frames, 1,
                                      memory_order_relaxed) == 0) {
            GNB_INFO("oai-p7-egress-active",
                     "first SCF frame wrapped and sent to PNF: message_id=0x%02x%02x frame_bytes=%u",
                     out[2], out[3], out_len);
        }
        return 0;
    }
    ssize_t n = sendto(u->fd, frame, len, 0,
                       (struct sockaddr *)&u->peer, sizeof(u->peer));
    if (n < 0) return -errno;
    atomic_fetch_add_explicit(&u->tx_frames, 1, memory_order_relaxed);
    return 0;
}

void gnb_up_nfapi_udp_close(struct gnb_up_state *s)
{
    if (!s || !s->nfapi_udp) return;
    struct nfapi_udp *u = s->nfapi_udp;
    atomic_store_explicit(&s->nfapi_external, 0, memory_order_release);
    atomic_store_explicit(&u->stop, 1, memory_order_release);
    if (atomic_load_explicit(&u->spawned, memory_order_acquire)) {
        pthread_join(u->rx_thread, NULL);
    }
    if (u->fd >= 0) close(u->fd);
    s->nfapi_udp = NULL;
    free(u);
}
