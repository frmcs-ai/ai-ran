/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * l2_worker.c - the L2 worker thread: the adapter between the O-DU's
 * transport (the rings the CP bridge, the nFAPI receive thread and the
 * F1-U socket feed; the TX ring the nFAPI I/O thread drains) and the
 * scheduler core (plan/plan.h). Every event becomes a plan call on this
 * thread; every P7 request the plan emits becomes a TX ring frame.
 * Nothing here decides what goes on the air.
 *
 * Design: docs/scheduler-greenfield.md §2.11.
 */
#include "l2_worker.h"
#include "common/l2_msg.h"
#include "plan/plan.h"
#include "mac/mac_rar.h"
#include "mac/mac_codec.h"
#include "nfapi/nfapi_p7.h"
#include "nfapi_io.h"
#include "common/ring.h"
#include "common/gnb_capacity.h"
#include "gtp/gtp_socket.h"
#include "gtp/nru.h"
#include "gtp/teid_table.h"
#include "up_api.h"
#include "sched/gnb_slotmap.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_qos.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_pucch.h"
#include "rlc/rlc_ent_table.h"
#include "plan_bind.h"
#include "oai_sched.h"
#define GNB_LOG_MOD GNB_MOD_MAC
#include "common/gnb_log.h"

#include <errno.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

/* ───── the plan and its clock ──────────────────────────────────────── */
static struct plan *g_plan;
/* The RRC Paging encoder the control plane registered (plan_rrc_api). */
static _Atomic(gnb_up_paging_encoder_fn) g_paging_enc;
#define PAGING_FLAT_BYTES (1u + PLAN_PAGING_ID_BYTES + 1u)

void gnb_up_set_paging_encoder(gnb_up_paging_encoder_fn fn)
{
    atomic_store_explicit(&g_paging_enc, fn, memory_order_release);
}

static int rrc_paging_pdu(void *user, const struct plan_paging_record *rec, unsigned n,
                          uint8_t *out, uint32_t cap, uint32_t *len)
{
    (void)user;
    const gnb_up_paging_encoder_fn enc = atomic_load_explicit(&g_paging_enc, memory_order_acquire);
    uint8_t flat[PLAN_PAGING_MAX_RECORDS * PAGING_FLAT_BYTES];
    if (!enc) return -ENOTSUP;
    if (!rec || n == 0u || n > PLAN_PAGING_MAX_RECORDS) return -EINVAL;
    for (unsigned i = 0; i < n; i++) {
        uint8_t *f = flat + i * PAGING_FLAT_BYTES;
        f[0] = rec[i].id_type;
        memcpy(f + 1, rec[i].id, PLAN_PAGING_ID_BYTES);
        f[1 + PLAN_PAGING_ID_BYTES] = rec[i].access_non3gpp;
    }
    return enc(flat, n, out, cap, len);
}
static const struct plan_rrc_api g_rrc_api = { .user = NULL, .paging_pdu = rrc_paging_pdu };
/* SIB1's paging plan and other-SI search space (gnb_up_plan_bcch), for
 * the plan ensure_plan starts: the control plane sets them before the
 * cell, the worker copies them under the lock. */
static pthread_mutex_t g_bcch_mu = PTHREAD_MUTEX_INITIALIZER;
static struct plan_paging_cfg g_bcch_paging;
static struct plan_other_si_cfg g_bcch_other_si;

int gnb_up_plan_bcch(const struct plan_paging_cfg *paging, const struct plan_other_si_cfg *other_si)
{
    pthread_mutex_lock(&g_bcch_mu);
    if (paging) g_bcch_paging = *paging;
    if (other_si) g_bcch_other_si = *other_si;
    pthread_mutex_unlock(&g_bcch_mu);
    return 0;
}
static uint16_t g_spf;                  /* slots per frame of the plan's cell */
static uint16_t g_oai_slot_advance;     /* nfapi.slot_advance (OAI profile)   */
static struct { uint8_t srs, csi_rs, pucch, uci_on_pusch, dfts_ofdm, pusch_ptrs_ports, prs; } g_phy_caps;
static _Atomic uint64_t g_live_pub;     /* the live slot, published          */
static _Atomic uint64_t g_air_ms_pub;   /* air time in ms                    */
static _Atomic uint64_t g_oai_slot_overrun;
static uint64_t g_tx_ring_drops, g_ulout_ring_drops, g_ddds_send_fail, g_ddds_lost_dropped;
static uint64_t g_events_before_plan;   /* events that arrived with no plan */
static void f1u_dd_reset(void);
/* UCI PDUs the receive thread classified (format 0/1, format 2/3/4, PUSCH). */
_Atomic uint64_t g_uci_f01, g_uci_f234, g_uci_pusch;

int l2_set_slot_timing(uint16_t advance, uint8_t timing_window)
{
    /* One lead: at least one slot and strictly inside the P5-negotiated
     * timing window. */
    if (timing_window < 2u || advance < 1u || advance >= timing_window) return -EINVAL;
    g_oai_slot_advance = advance;
    return 0;
}

void l2_oai_set_phy_caps(int srs, int csi_rs, int pucch, int uci_on_pusch, int dfts_ofdm, int pusch_ptrs_ports, int prs)
{
    g_phy_caps.prs = prs ? 1u : 0u;
    g_phy_caps.pusch_ptrs_ports = (uint8_t)(pusch_ptrs_ports < 0 ? 0 : pusch_ptrs_ports > 2 ? 2 : pusch_ptrs_ports);
    g_phy_caps.dfts_ofdm = dfts_ofdm ? 1u : 0u;
    g_phy_caps.srs = srs ? 1u : 0u;
    g_phy_caps.csi_rs = csi_rs ? 1u : 0u;
    g_phy_caps.pucch = pucch ? 1u : 0u;
    g_phy_caps.uci_on_pusch = uci_on_pusch ? 1u : 0u;
}

static uint32_t slot_duration_us(void)
{
    const uint32_t spf = gnb_slots_per_frame_active();
    return spf ? 10000u / spf : 0u;
}

uint64_t l2_air_ms(void) { return atomic_load_explicit(&g_air_ms_pub, memory_order_relaxed); }

int l2_worker_live_sfn_slot(uint16_t *sfn, uint16_t *slot)
{
    const struct gnb_cell_params *cell = gnb_up_cell();
    if (!cell || !sfn || !slot) return -1;
    const uint16_t spf = gnb_cell_slots_per_frame(cell);
    if (spf == 0u) return -1;
    const uint64_t live = atomic_load_explicit(&g_live_pub, memory_order_relaxed);
    *sfn = (uint16_t)((live / spf) % 1024u);
    *slot = (uint16_t)(live % spf);
    return 0;
}

static uint64_t now_us(void)
{
    struct timespec ts; clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000ull + (uint64_t)ts.tv_nsec / 1000ull;
}

/* ───── configuration seams the CP bridge calls (any thread) ────────── */
int l2_set_log_spec(const char *spec)     { return gnb_log_configure(spec); }
int l2_set_log_format(const char *format) { return gnb_log_set_format(format); }
/* The per-UE values come from the scheduler's interface (plan.h):
 * plan_ue_dedicated_for is what the RRC builder's bridge reads. */
static struct plan_ue_dedicated l2_dedicated(uint16_t rnti)
{
    struct plan_ue_dedicated d;
    memset(&d, 0, sizeof(d));
    (void)plan_ue_dedicated_for(rnti, &d);
    return d;
}
unsigned l2_sr_offset(void)              { return l2_dedicated(0u).sr_offset_slots; }
unsigned l2_sr_offset_for(uint16_t rnti) { return l2_dedicated(rnti).sr_offset_slots; }
unsigned l2_sr_period_slots(void)        { return l2_dedicated(0u).sr_period_slots; }
unsigned l2_csi_report_offset(void)      { return gnb_csi_report_offset(); }
unsigned l2_csi_report_offset_for(uint16_t rnti) { return l2_dedicated(rnti).csi_report_offset_slots; }
unsigned l2_pucch_f2_prb_for(uint16_t rnti)      { return l2_dedicated(rnti).pucch_f2_prb; }
int l2_pucch_f0_cs_for(uint16_t rnti)
{
    const struct plan_ue_dedicated d = l2_dedicated(rnti);
    return d.sr_pucch_assigned ? (int)d.sr_pucch_cyclic_shift : -1;
}
int l2_pucch_f0_prb_for(uint16_t rnti)
{
    const struct plan_ue_dedicated d = l2_dedicated(rnti);
    return d.sr_pucch_assigned ? (int)d.sr_pucch_prb : -1;
}
int l2_pucch_f1_occ_for(uint16_t rnti)
{
    const struct plan_ue_dedicated d = l2_dedicated(rnti);
    return d.sr_pucch_assigned && d.sr_pucch_format == 1u ? (int)d.sr_pucch_time_domain_occ : -1;
}
unsigned l2_pucch_f2_second_hop_for(uint16_t rnti) { return l2_dedicated(rnti).pucch_f2_second_hop_prb; }
unsigned l2_set_max_ues(unsigned n)      { return gnb_capacity_set_max_ues(n); }
void l2_srb_lcp(uint8_t prio, uint32_t pbr_kbps, uint16_t bsd_ms) { plan_srb_lcp(prio, pbr_kbps, bsd_ms); }
/* ───── commands from other threads → the plan (mutex-guarded queue) ── */
enum l2_cmd_kind {
    L2C_CRID = 1,      /* rnti, data[6]: the UE Contention Resolution Identity   */
    L2C_DL_SDU,        /* ue_id, rnti, lcid, data: an RRC PDU for an SRB          */
    L2C_DL_RLC_PDU,    /* rnti, lcid, data: an RLC PDU formed elsewhere (STATUS)  */
    L2C_MSG4,          /* rnti, data: the CU's RRCSetup                            */
    L2C_UL_RX_NOTE,    /* rnti, arg = bytes                                         */
    L2C_PDSCH_PROC,    /* rnti, arg = slots                                         */
    L2C_PAGING,        /* ue_id = UE Identity Index, arg = DRX (rf), data[8] = record */
    L2C_SRB_UL,        /* data = struct srb_ul_req *: an SRB uplink RLC PDU        */
    L2C_PLAN_CALL,     /* data = struct plan_call_req *: a RIC / E3 control or read */
};
#define L2_CMD_BYTES GNB_SCHED_PDU_CAPACITY_BYTES
#define L2_CMD_Q     (4u * GNB_MAX_UES)
struct l2_cmd {
    uint8_t  kind, lcid;
    uint16_t rnti;
    uint32_t ue_id, arg, len;
    uint8_t  data[L2_CMD_BYTES];
};
static struct l2_cmd g_cmd[L2_CMD_Q];
static uint32_t g_cmd_head, g_cmd_tail;
static pthread_mutex_t g_cmd_mu = PTHREAD_MUTEX_INITIALIZER;
static uint64_t g_cmd_drops;

static int cmd_push(uint8_t kind, uint16_t rnti, uint32_t ue_id, uint8_t lcid, uint32_t arg,
                    const void *data, uint32_t len)
{
    if (len > L2_CMD_BYTES) return -E2BIG;
    pthread_mutex_lock(&g_cmd_mu);
    if (g_cmd_head - g_cmd_tail >= L2_CMD_Q) { g_cmd_drops++; pthread_mutex_unlock(&g_cmd_mu); return -ENOSPC; }
    struct l2_cmd *c = &g_cmd[g_cmd_head % L2_CMD_Q];
    c->kind = kind; c->rnti = rnti; c->ue_id = ue_id; c->lcid = lcid; c->arg = arg; c->len = len;
    if (len) memcpy(c->data, data, len);
    g_cmd_head++;
    pthread_mutex_unlock(&g_cmd_mu);
    return 0;
}

void l2_set_contention_id(uint16_t rnti, const uint8_t id[6])
{
    (void)cmd_push(L2C_CRID, rnti, 0u, 0u, 0u, id, 6u);
}
int l2_dl_srb_rrc(uint32_t ue_id, uint16_t c_rnti, uint8_t lcid, const uint8_t *rrc, uint32_t len)
{
    return cmd_push(L2C_DL_SDU, c_rnti, ue_id, lcid, 0u, rrc, len);
}
int l2_set_pending_dl_srb(uint16_t rnti, uint8_t lcid, const uint8_t *data, uint32_t len)
{
    if (!data || len == 0u) return -EINVAL;
    return cmd_push(L2C_DL_RLC_PDU, rnti, 0u, lcid, 0u, data, len);
}
int l2_oai_msg4_from_cu(uint16_t rnti, const void *rrc, uint32_t len)
{
    if (!rrc || len == 0u) return -EINVAL;
    return cmd_push(L2C_MSG4, rnti, 0u, 0u, 0u, rrc, len);
}
/* An SRB uplink RLC PDU the CP thread hands the worker, and the worker's
 * answer; the CP thread waits on `done`. */
struct srb_ul_req {
    uint32_t ue_id; uint8_t lcid;
    const void *pdu; size_t pdu_len;
    void *sdu_out; size_t sdu_cap; uint32_t *sdu_len;
    void *status_out; size_t status_cap; uint32_t *status_len;
    int rc, done;
    pthread_mutex_t mu; pthread_cond_t cv;
};

int l2_srb_ul_on_worker(uint32_t ue_id, uint8_t lcid, const void *pdu, size_t pdu_len,
                        void *sdu_out, size_t sdu_cap, uint32_t *sdu_len,
                        void *status_out, size_t status_cap, uint32_t *status_len)
{
    struct srb_ul_req r = { .ue_id = ue_id, .lcid = lcid, .pdu = pdu, .pdu_len = pdu_len,
                            .sdu_out = sdu_out, .sdu_cap = sdu_cap, .sdu_len = sdu_len,
                            .status_out = status_out, .status_cap = status_cap, .status_len = status_len };
    pthread_mutex_init(&r.mu, NULL);
    pthread_cond_init(&r.cv, NULL);
    struct srb_ul_req *rp = &r;
    int rc = cmd_push(L2C_SRB_UL, 0u, ue_id, lcid, 0u, &rp, (uint32_t)sizeof(rp));
    if (rc == 0) {
        pthread_mutex_lock(&r.mu);
        while (!r.done) pthread_cond_wait(&r.cv, &r.mu);
        pthread_mutex_unlock(&r.mu);
        rc = r.rc;
    }
    pthread_cond_destroy(&r.cv);
    pthread_mutex_destroy(&r.mu);
    return rc;
}

/* A RIC / E3 / dApp call the plan runs on its own thread (plan.h: the
 * plan's calls come from the thread that runs it); the caller waits for the
 * plan's verdict. */
enum { PLAN_CALL_LCH_PRIORITY = 1, PLAN_CALL_PRB_CEILING, PLAN_CALL_UE_KPI };
struct plan_call_req {
    uint8_t op, lcid, priority;
    uint16_t max_prb;
    uint32_t ue_id, validity_ms;
    struct plan_ue_kpi *kpi;
    int rc, done;
    pthread_mutex_t mu; pthread_cond_t cv;
};

static int plan_call(struct plan_call_req *r)
{
    pthread_mutex_init(&r->mu, NULL);
    pthread_cond_init(&r->cv, NULL);
    int rc = cmd_push(L2C_PLAN_CALL, 0u, r->ue_id, r->lcid, 0u, &r, (uint32_t)sizeof(r));
    if (rc == 0) {
        pthread_mutex_lock(&r->mu);
        while (!r->done) pthread_cond_wait(&r->cv, &r->mu);
        pthread_mutex_unlock(&r->mu);
        rc = r->rc;
    }
    pthread_cond_destroy(&r->cv);
    pthread_mutex_destroy(&r->mu);
    return rc;
}

static int plan_call_run(const struct plan_call_req *r)
{
    if (!g_plan) return -ENODEV;
    switch (r->op) {
    case PLAN_CALL_LCH_PRIORITY: return plan_lch_priority_set(g_plan, r->ue_id, r->lcid, r->priority, r->validity_ms);
    case PLAN_CALL_PRB_CEILING:  return plan_prb_ceiling_set(g_plan, r->max_prb, r->validity_ms);
    case PLAN_CALL_UE_KPI:       return plan_ue_kpi(g_plan, r->ue_id, r->kpi);
    }
    return -EINVAL;
}

int gnb_up_lch_priority_set(uint32_t ue_id, uint8_t lcid, uint8_t priority, uint32_t validity_ms)
{
    struct plan_call_req r = { .op = PLAN_CALL_LCH_PRIORITY, .ue_id = ue_id, .lcid = lcid,
                               .priority = priority, .validity_ms = validity_ms };
    return plan_call(&r);
}

int gnb_up_prb_ceiling_set(uint16_t max_prb, uint32_t validity_ms)
{
    struct plan_call_req r = { .op = PLAN_CALL_PRB_CEILING, .max_prb = max_prb, .validity_ms = validity_ms };
    return plan_call(&r);
}

int gnb_up_ue_kpi(uint32_t ue_id, struct plan_ue_kpi *out)
{
    if (!out) return -EINVAL;
    struct plan_call_req r = { .op = PLAN_CALL_UE_KPI, .ue_id = ue_id, .kpi = out };
    return plan_call(&r);
}

int gnb_up_paging_add(uint16_t ue_identity_index, uint16_t drx_rf, uint8_t id_type,
                      const uint8_t *id, uint32_t id_len, uint8_t non3gpp)
{
    /* NG-5G-S-TMSI BIT STRING (SIZE (48)), I-RNTI-Value BIT STRING (SIZE (40)) (TS 38.331). */
    const uint32_t want = id_type == PLAN_PAGING_5G_S_TMSI ? 6u : id_type == PLAN_PAGING_FULL_I_RNTI ? 5u : 0u;
    if (!id || want == 0u || id_len != want || ue_identity_index > 1023u) return -EINVAL;
    uint8_t f[PAGING_FLAT_BYTES] = { 0 };
    f[0] = id_type;
    memcpy(f + 1, id, id_len);
    f[1 + PLAN_PAGING_ID_BYTES] = non3gpp ? 1u : 0u;
    return cmd_push(L2C_PAGING, 0u, ue_identity_index, 0u, drx_rf, f, sizeof(f));
}

void l2_ul_rx_note(uint16_t rnti, uint32_t bytes, int crc_ok)
{
    if (crc_ok) (void)cmd_push(L2C_UL_RX_NOTE, rnti, 0u, 0u, bytes, NULL, 0u);
}
void l2_oai_set_ue_pdsch_processing_slots(uint16_t c_rnti, uint8_t slots)
{
    (void)cmd_push(L2C_PDSCH_PROC, c_rnti, 0u, 0u, slots, NULL, 0u);
}

/* ───── PHY feedback from the nFAPI receive thread (SPSC rings) ─────── */
struct l2_fb_ev {
    uint8_t  kind;      /* 0 HARQ-ACK bit, 1 UL CRC, 2 SR, 3 CQI, 4 PUSCH SINR,
                         * 5 TA command, 6 RI, 7 SRS report, 8 PUCCH SINR    */
    uint8_t  val, harq_id, slot;
    uint16_t rnti, sfn;
};
#define L2_FB_RING (GNB_MAX_UES * GNB_HARQ_DEPTH)
static struct l2_fb_ev g_fb[L2_FB_RING];
static _Atomic uint32_t g_fb_head, g_fb_tail;
static _Atomic uint64_t g_fb_drops;

void l2_fb_push(uint8_t kind, uint16_t rnti, uint16_t sfn, uint8_t slot, uint8_t harq_id, uint8_t val)
{
    const uint32_t h = atomic_load_explicit(&g_fb_head, memory_order_relaxed);
    const uint32_t t = atomic_load_explicit(&g_fb_tail, memory_order_acquire);
    if (h - t >= L2_FB_RING) { atomic_fetch_add_explicit(&g_fb_drops, 1, memory_order_relaxed); return; }
    struct l2_fb_ev *e = &g_fb[h % L2_FB_RING];
    e->kind = kind; e->rnti = rnti; e->sfn = sfn; e->slot = slot; e->harq_id = harq_id; e->val = val;
    atomic_store_explicit(&g_fb_head, h + 1u, memory_order_release);
}

struct l2_msg3_ev { uint16_t rnti; uint8_t crid[6]; };
static struct l2_msg3_ev g_m3[GNB_MAX_UES];
static _Atomic uint32_t g_m3_head, g_m3_tail;

void l2_oai_handle_msg3(struct gnb_up_state *s, uint16_t rnti, uint16_t msg3_sfn, const uint8_t ccch6[6])
{
    (void)s; (void)msg3_sfn;
    const uint32_t h = atomic_load_explicit(&g_m3_head, memory_order_relaxed);
    const uint32_t t = atomic_load_explicit(&g_m3_tail, memory_order_acquire);
    if (h - t >= GNB_MAX_UES) return;
    g_m3[h % GNB_MAX_UES].rnti = rnti;
    memcpy(g_m3[h % GNB_MAX_UES].crid, ccch6, 6u);
    atomic_store_explicit(&g_m3_head, h + 1u, memory_order_release);
}

/* Called by gnb_up_init before the workers start: whatever a previous
 * runtime of this process left (its plan bound to freed rings and cell,
 * queued events, F1-U state) is discarded. */
void l2_worker_reset(void)
{
    if (g_plan) plan_fini(g_plan);
    free(g_plan); g_plan = NULL;
    g_spf = 0u; g_oai_slot_advance = 0u;
    pthread_mutex_lock(&g_cmd_mu); g_cmd_head = g_cmd_tail = 0u; pthread_mutex_unlock(&g_cmd_mu);
    atomic_store_explicit(&g_fb_tail, atomic_load_explicit(&g_fb_head, memory_order_acquire), memory_order_release);
    atomic_store_explicit(&g_m3_tail, atomic_load_explicit(&g_m3_head, memory_order_acquire), memory_order_release);
    atomic_store_explicit(&g_live_pub, 0u, memory_order_relaxed);
    atomic_store_explicit(&g_air_ms_pub, 0u, memory_order_relaxed);
    f1u_dd_reset();
    g_tx_ring_drops = g_ulout_ring_drops = g_ddds_send_fail = g_ddds_lost_dropped = g_events_before_plan = g_cmd_drops = 0u;
}

/* ───── the plan's outputs ─────────────────────────────────────────── */
static const char *p7_msg_name(uint16_t id)
{
    switch (id) {
    case NFAPI_MSG_DL_TTI_REQ:  return "DL_TTI.request";
    case NFAPI_MSG_UL_TTI_REQ:  return "UL_TTI.request";
    case NFAPI_MSG_UL_DCI_REQ:  return "UL_DCI.request";
    case NFAPI_MSG_TX_DATA_REQ: return "TX_Data.request";
    default: return "P7";
    }
}

static _Atomic uint64_t g_emit_bad[4];
static void emit_timing_audit(const struct gnb_up_state *s, uint16_t msg_id, const uint8_t *body, uint32_t len)
{
    int idx;
    switch (msg_id) {
    case NFAPI_MSG_DL_TTI_REQ: idx = 0; break;
    case NFAPI_MSG_UL_TTI_REQ: idx = 1; break;
    case NFAPI_MSG_UL_DCI_REQ: idx = 2; break;
    case NFAPI_MSG_TX_DATA_REQ: idx = 3; break;
    default: return;
    }
    if (len < 4u || g_oai_slot_advance == 0u || g_spf == 0u) return;
    const int64_t cycle = 1024ll * g_spf;
    const int64_t tgt = (int64_t)(((uint16_t)body[0] << 8) | body[1]) * g_spf + (int64_t)(((uint16_t)body[2] << 8) | body[3]);
    const int64_t live = (int64_t)(atomic_load_explicit(&g_live_pub, memory_order_relaxed) % (uint64_t)cycle);
    int64_t d = (tgt - live) % cycle;
    if (d > cycle / 2) d -= cycle;
    if (d < -cycle / 2) d += cycle;
    /* The one allowed lead is nfapi.slot_advance. A reception armed
     * further ahead (a PUSCH k2 slots after its DCI) is by design. */
    if (d == (int64_t)g_oai_slot_advance || (msg_id == NFAPI_MSG_UL_TTI_REQ && d > (int64_t)g_oai_slot_advance)) return;
    const uint64_t n = atomic_fetch_add_explicit(&g_emit_bad[idx], 1, memory_order_relaxed);
    const uint32_t every = s ? s->emit_timing_log_every_errors : 0u;
    if (every != 0u && (n % every) == 0u)
        gnb_log_event("WARN", GNB_MOD_NFAPI, "emit-timing-outside-window",
                      "message_id=0x%04x target=%lld.%lld live=%lld.%lld delta_slots=%lld occurrence=%llu configured_lead=%u",
                      msg_id, (long long)(tgt / g_spf), (long long)(tgt % g_spf),
                      (long long)(live / g_spf), (long long)(live % g_spf), (long long)d,
                      (unsigned long long)n, g_oai_slot_advance);
}

static void emit_cb(void *user, uint16_t msg_id, const uint8_t *body, uint32_t body_len)
{
    struct gnb_up_state *s = user;
    uint8_t frame[GNB_RING_SLOT_CAPACITY_BYTES];
    const uint32_t total = NFAPI_HDR_LEN + body_len;
    if (total > sizeof(frame)) { g_tx_ring_drops++; return; }
    emit_timing_audit(s, msg_id, body, body_len);
    /* The builds of slot 0 of each frame only (see slot-indication). */
    if (body_len >= 4u && ((body[2] << 8) | body[3]) == 0 && gnb_log_enabled(GNB_MOD_NFAPI, GNB_LVL_DEBUG))
        gnb_log_event("DEBUG", GNB_MOD_NFAPI, "p7-build", "%s built for sfn=%u slot=%u (%u B)",
                      p7_msg_name(msg_id), (unsigned)((body[0] << 8) | body[1]),
                      (unsigned)((body[2] << 8) | body[3]), (unsigned)body_len);
    frame[0] = (uint8_t)(s->nfapi_phy_id >> 8); frame[1] = (uint8_t)s->nfapi_phy_id;
    frame[2] = (uint8_t)(msg_id >> 8);          frame[3] = (uint8_t)msg_id;
    frame[4] = (uint8_t)(total >> 24); frame[5] = (uint8_t)(total >> 16);
    frame[6] = (uint8_t)(total >> 8);  frame[7] = (uint8_t)total;
    memcpy(frame + NFAPI_HDR_LEN, body, body_len);
    if (gnb_ring_enqueue(s->tx_ring, frame, total) != 0) g_tx_ring_drops++;
}

static void ul_sdu_cb(void *user, uint32_t ue_id, uint8_t drb_id, uint8_t lcid, const uint8_t *sdu, uint32_t len)
{
    struct gnb_up_state *s = user;
    uint8_t out[sizeof(struct l2_ul_sdu_hdr) + GNB_SCHED_PDU_CAPACITY_BYTES];
    if (sizeof(struct l2_ul_sdu_hdr) + len > sizeof(out)) { g_ulout_ring_drops++; return; }
    struct l2_ul_sdu_hdr *oh = (struct l2_ul_sdu_hdr *)out;
    oh->rec_type = L2_OUT_REC_UL_SDU; oh->ue_id = ue_id; oh->drb_id = drb_id; oh->lcid = lcid;
    oh->sn = 0; oh->sdu_len = (uint16_t)len;
    if (len) memcpy(out + sizeof(*oh), sdu, len);
    if (gnb_ring_enqueue(s->l2_out_ring, out, (uint32_t)(sizeof(*oh) + len)) != 0) g_ulout_ring_drops++;
    /* UL F1-U egress toward the CU-UP: a DRB with a bound tunnel forwards
     * the reassembled SDU (the PDCP PDU, TS 38.425) as a G-PDU. */
    if (s->f1u_sock && drb_id > 0u) {
        struct teid_entry te;
        if (teid_lookup_by_ue_drb(ue_id, drb_id, &te) == 0 && te.remote_teid != TEID_INVALID)
            (void)gtp_socket_send_gpdu(s->f1u_sock, &te.remote_addr, te.remote_teid, sdu, len);
    }
}

static void ul_grant_cb(void *user, uint32_t ue_id, uint32_t bytes, uint8_t mcs, uint8_t n_prb)
{
    struct gnb_up_state *s = user;
    struct l2_ul_grant_hdr gh = { .rec_type = L2_OUT_REC_UL_GRANT, .ue_id = ue_id, .grant_bytes = bytes,
                                  .mcs = mcs, .n_prb = n_prb, .reserved = 0 };
    if (gnb_ring_enqueue(s->l2_out_ring, &gh, sizeof(gh)) != 0) g_ulout_ring_drops++;
}

/* The radio link to a UE failed (TS 38.322 5.3.2; the scheduler stopped
 * hearing it): toward the control plane, which asks the CU to release
 * the UE context (TS 38.473 8.3.2). */
static void rlc_failure_cb(void *user, uint32_t ue_id, uint8_t lcid)
{
    struct gnb_up_state *s = user;
    const struct l2_rlc_failure_hdr h = { .rec_type = L2_OUT_REC_RLC_FAILURE, .ue_id = ue_id, .lcid = lcid };
    if (gnb_ring_enqueue(s->l2_out_ring, &h, sizeof(h)) != 0) g_ulout_ring_drops++;
}

static void ue_lost_cb(void *user, uint32_t ue_id, uint16_t rnti, uint8_t cause)
{
    struct gnb_up_state *s = user;
    const struct l2_ue_lost_hdr h = { .rec_type = L2_OUT_REC_UE_LOST, .ue_id = ue_id, .rnti = rnti, .cause = cause };
    if (gnb_ring_enqueue(s->l2_out_ring, &h, sizeof(h)) != 0) g_ulout_ring_drops++;
}

/* ───── the plan's lifetime ─────────────────────────────────────────── */
static int ensure_plan(struct gnb_up_state *s)
{
    if (g_plan) return 1;
    const struct gnb_cell_params *cell = gnb_up_cell();
    if (!cell || !gnb_radio_cfg_ready() || !gnb_sched_policy_ready()) return 0;
    const int oai = atomic_load_explicit(&s->nfapi_oai_profile, memory_order_acquire) ? 1 : 0;
    const uint16_t advance = oai ? g_oai_slot_advance : s->nfapi_dl_lead_slots;
    if (advance == 0u) return 0;
    struct plan *p = calloc(1, plan_size());
    if (!p) return 0;
    struct plan_cfg cfg = {
        .cell = cell, .radio = gnb_radio_cfg_active(), .slot_advance = advance,
        .phy_srs = g_phy_caps.srs, .phy_csi_rs = g_phy_caps.csi_rs, .phy_pucch = g_phy_caps.pucch,
        .phy_uci_on_pusch = g_phy_caps.uci_on_pusch, .phy_dfts_ofdm = g_phy_caps.dfts_ofdm,
        .phy_pusch_ptrs_ports = g_phy_caps.pusch_ptrs_ports, .phy_prs = g_phy_caps.prs,
        .ul_dci_in_dl_tti = (uint8_t)oai,
    };
    pthread_mutex_lock(&g_bcch_mu);
    cfg.paging = g_bcch_paging;
    cfg.other_si = g_bcch_other_si;
    pthread_mutex_unlock(&g_bcch_mu);
    const struct plan_ops ops = { .user = s, .rlc = plan_rlc_bind(), .mac = plan_mac_bind(),
                                  .rrc = atomic_load_explicit(&g_paging_enc, memory_order_acquire) ? &g_rrc_api : NULL,
                                  .emit = emit_cb, .deliver_ul_sdu = ul_sdu_cb,
                                  .rlc_failure = rlc_failure_cb, .ul_grant = ul_grant_cb, .ue_lost = ue_lost_cb };
    const int rc = plan_init(p, &cfg, &ops);
    if (rc != 0) {
        GNB_ERROR("plan-init-failed", "rc=%d advance=%u", rc, advance);
        free(p);
        return 0;
    }
    g_plan = p;
    g_spf = gnb_cell_slots_per_frame(cell);
    GNB_INFO("plan-ready", "scheduler core up: %s clock, advance %u slots, %u slots/frame, phy srs=%u csi-rs=%u pucch=%u uci-on-pusch=%u prs=%u",
             oai ? "PNF" : "internal", advance, g_spf, g_phy_caps.srs, g_phy_caps.csi_rs, g_phy_caps.pucch,
             g_phy_caps.uci_on_pusch, g_phy_caps.prs);
    return 1;
}

/* ───── event drains (worker thread) ────────────────────────────────── */
static void rlc_failure_cb(void *user, uint32_t ue_id, uint8_t lcid);

static int drain_cmds(struct gnb_up_state *s)
{
    int n = 0;
    for (;;) {
        pthread_mutex_lock(&g_cmd_mu);
        if (g_cmd_head == g_cmd_tail) { pthread_mutex_unlock(&g_cmd_mu); break; }
        struct l2_cmd c = g_cmd[g_cmd_tail % L2_CMD_Q];
        g_cmd_tail++;
        pthread_mutex_unlock(&g_cmd_mu);
        n++;
        if (c.kind == L2C_SRB_UL) {               /* the entity is the worker's, plan or not */
            struct srb_ul_req *r;
            memcpy(&r, c.data, sizeof(r));
            unsigned max_retx = 0;
            const int rc = l2_srb_ul_reassemble_now(r->ue_id, r->lcid, r->pdu, r->pdu_len, r->sdu_out, r->sdu_cap,
                                                    r->sdu_len, r->status_out, r->status_cap, r->status_len,
                                                    &max_retx);
            /* An SRB at maxRetxThreshold is reported as the plan reports a
             * DRB's: once per SDU (TS 38.322 5.3.2). */
            for (unsigned k = 0; k < max_retx; k++) rlc_failure_cb(s, r->ue_id, r->lcid);
            pthread_mutex_lock(&r->mu);
            r->rc = rc; r->done = 1;
            pthread_cond_signal(&r->cv);
            pthread_mutex_unlock(&r->mu);
            continue;
        }
        if (c.kind == L2C_PLAN_CALL) {            /* answered, plan or not */
            struct plan_call_req *r;
            memcpy(&r, c.data, sizeof(r));
            const int rc = plan_call_run(r);
            pthread_mutex_lock(&r->mu);
            r->rc = rc; r->done = 1;
            pthread_cond_signal(&r->cv);
            pthread_mutex_unlock(&r->mu);
            continue;
        }
        if (!g_plan) { g_events_before_plan++; continue; }
        switch (c.kind) {
        case L2C_CRID:       plan_on_msg3(g_plan, c.rnti, c.data); break;
        case L2C_DL_SDU:
            (void)plan_on_ue_establish(g_plan, c.ue_id, c.rnti, 0u);
            if (plan_on_dl_sdu(g_plan, c.ue_id, 0u, c.lcid, c.data, c.len) != 0)
                GNB_WARN_UE("dl-rrc-refused", c.rnti, "ue-id=%u lcid=%u bytes=%u", c.ue_id, c.lcid, c.len);
            break;
        case L2C_DL_RLC_PDU: (void)plan_on_dl_rlc_pdu(g_plan, c.rnti, c.lcid, c.data, c.len); break;
        case L2C_MSG4:
            if (plan_on_msg4_rrc(g_plan, c.rnti, c.data, c.len) != 0)
                GNB_WARN_UE("msg4-refused", c.rnti, "bytes=%u: no attempt with a contention identity", c.len);
            break;
        case L2C_UL_RX_NOTE: {
            const struct plan_pusch_ind ind = { .rnti = c.rnti, .parts = PLAN_PUSCH_RX, .rx_bytes = c.arg };
            plan_on_pusch(g_plan, &ind);
            break;
        }
        case L2C_PDSCH_PROC: (void)plan_on_ue_establish(g_plan, PLAN_UE_ID_UNCHANGED, c.rnti, (uint8_t)c.arg); break;
        case L2C_PAGING: {
            struct plan_paging_record r = { .id_type = c.data[0], .access_non3gpp = c.data[1 + PLAN_PAGING_ID_BYTES] };
            memcpy(r.id, c.data + 1, PLAN_PAGING_ID_BYTES);
            const int rc = plan_paging_add(g_plan, (uint16_t)c.ue_id, (uint16_t)c.arg, &r);
            if (rc != 0) GNB_WARN("paging-refused", "UE identity index %u: rc=%d", c.ue_id, rc);
            break;
        }
        default: break;
        }
    }
    return n;
}

static void on_ctrl(const struct l2_harq_fb_hdr *h)
{
    switch (h->op) {
    case 0: case 1: {
        const struct plan_uci u = { .ue_id = h->ue_id, .parts = PLAN_UCI_HARQ_PID,
                                    .harq_pid = h->harq_pid, .pid_ack = (uint8_t)(h->op == 0) };
        plan_on_uci(g_plan, &u);
        break;
    }
    case 2: {
        const struct plan_uci u = { .ue_id = h->ue_id, .parts = PLAN_UCI_CQI, .cqi = h->cqi > 15u ? 15u : h->cqi };
        plan_on_uci(g_plan, &u);
        break;
    }
    case 3: plan_on_ue_release(g_plan, h->ue_id); break;
    case 4: {
        /* The Dynamic 5QI Descriptor and GBR QoS Flow Information do not
         * reach the O-DU yet (F1AP wiring): the flow's 5QI alone. */
        const struct plan_qos qos = { .fiveqi = h->fiveqi, .qfi = h->qfi };
        if (plan_on_lch(g_plan, h->ue_id, h->c_rnti, h->lcid, h->lcg, h->priority, h->pbr_kbps,
                        h->bsd_ms, &qos, h->sst, h->sd_present, h->sd) != 0)
            GNB_ERROR("scheduler-lch-qos-refused", "ue-id=%u c-rnti=%#x lcid=%u: no connected UE", h->ue_id, h->c_rnti, h->lcid);
        break;
    }
    case 5: (void)plan_on_ue_establish(g_plan, h->ue_id, h->c_rnti, 0u); break;
    default: break;
    }
}

/* An RLC entity's lifecycle, on the scheduler's thread. */
static void on_rlc(const struct l2_rlc_rec *r, uint32_t rlen)
{
    int rc = -EINVAL;
    switch (r->op) {
    case L2_RLC_ESTABLISH:
        if (r->cfg_len == sizeof(struct rlc_entity_config) && rlen >= sizeof(*r) + r->cfg_len) {
            struct rlc_entity_config cfg;
            memcpy(&cfg, (const uint8_t *)r + sizeof(*r), sizeof(cfg));
            rc = plan_rlc(g_plan, r->ue_id, r->lcid, PLAN_RLC_ESTABLISH, &cfg, sizeof(cfg));
        }
        break;
    case L2_RLC_SRB1:        rc = plan_rlc(g_plan, r->ue_id, 1u, PLAN_RLC_ESTABLISH, NULL, 0u); break;
    case L2_RLC_REESTABLISH: rc = plan_rlc(g_plan, r->ue_id, r->lcid, PLAN_RLC_REESTABLISH, NULL, 0u); break;
    case L2_RLC_RELEASE:
        /* The logical channel leaves the UE's scheduling with its entity
         * (plan_on_lch_release: its priority, its slice membership). */
        (void)plan_on_lch_release(g_plan, r->ue_id, r->lcid);
        rc = plan_rlc(g_plan, r->ue_id, r->lcid, PLAN_RLC_RELEASE, NULL, 0u);
        break;
    default: break;
    }
    if (rc != 0 && r->op != L2_RLC_RELEASE)
        GNB_ERROR("rlc-lifecycle-refused", "ue-id=%u lcid=%u op=%u rc=%d", r->ue_id, r->lcid, r->op, rc);
}

/* The CP bridge's stream, in its order. */
static int drain_in(struct gnb_up_state *s, int oai)
{
    uint8_t buf[GNB_RING_SLOT_CAPACITY_BYTES];
    int n = 0;
    for (;;) {
        uint32_t len = 0;
        if (gnb_ring_dequeue(s->l2_in_ring, buf, sizeof(buf), &len) != 0) break;
        n++;
        if (len < sizeof(struct l2_in_rec_hdr)) continue;
        const uint32_t type = ((const struct l2_in_rec_hdr *)buf)->rec_type;
        const uint8_t *rec = buf + sizeof(struct l2_in_rec_hdr);
        const uint32_t rlen = len - (uint32_t)sizeof(struct l2_in_rec_hdr);
        if (!g_plan) { g_events_before_plan++; continue; }
        if (type == L2_IN_REC_DL_SDU) {
            if (rlen < sizeof(struct l2_dl_req_hdr)) continue;
            const struct l2_dl_req_hdr *h = (const struct l2_dl_req_hdr *)rec;
            if (rlen < sizeof(*h) + h->pdu_len) continue;
            (void)plan_on_dl_sdu(g_plan, h->ue_id, h->drb_id, h->lcid, rec + sizeof(*h), h->pdu_len);
        } else if (type == L2_IN_REC_UL_TB) {
            if (rlen < sizeof(struct l2_ul_req_hdr)) continue;
            const struct l2_ul_req_hdr *h = (const struct l2_ul_req_hdr *)rec;
            if (rlen < sizeof(*h) + h->tb_len) continue;
            plan_on_ul_tb(g_plan, h->ue_id, h->drb_id, rec + sizeof(*h), h->tb_len);
            /* The internal PHY reports no CRC and the bridge sends no
             * receipt: the injected block is the reception. */
            if (!oai) {
                const struct plan_pusch_ind ind = { .ue_id = h->ue_id, .parts = PLAN_PUSCH_RX, .rx_bytes = h->tb_len };
                plan_on_pusch(g_plan, &ind);
            }
        } else if (type == L2_IN_REC_CTRL) {
            if (rlen >= sizeof(struct l2_harq_fb_hdr)) on_ctrl((const struct l2_harq_fb_hdr *)rec);
        } else if (type == L2_IN_REC_RLC) {
            if (rlen >= sizeof(struct l2_rlc_rec)) on_rlc((const struct l2_rlc_rec *)rec, rlen);
        }
    }
    return n;
}

static int drain_ra(struct gnb_up_state *s)
{
    struct ra_request rr; uint32_t len = 0; int n = 0;
    while (gnb_ring_dequeue(s->ra_ring, &rr, sizeof(rr), &len) == 0) {
        n++;
        if (len != sizeof(rr)) continue;
        if (!g_plan) { g_events_before_plan++; continue; }
        plan_on_rach(g_plan, rr.preamble_index, rr.timing_adv, rr.sfn, rr.slot, rr.symbol_index, rr.freq_index);
    }
    return n;
}

/* One plan call per indication (plan.h: "L1 behind nFAPI P7, one call per
 * indication"): the nFAPI receiver pushes a PDU's fields one after the
 * other, and they are gathered here into one struct plan_uci and one
 * struct plan_pusch_ind per (RNTI, SFN, slot). A field the gathered
 * indication already holds (a second codeword's CQI) or a HARQ-ACK bit
 * that does not continue its run (the PHY's DTX bits are not pushed) starts
 * the next call. */
struct fb_acc { struct plan_uci uci; struct plan_pusch_ind pu; int open; };

static void fb_flush(struct fb_acc *a)
{
    if (a->open && a->uci.parts) plan_on_uci(g_plan, &a->uci);
    if (a->open && a->pu.parts)  plan_on_pusch(g_plan, &a->pu);
    a->open = 0;
}

static void fb_open(struct fb_acc *a, const struct l2_fb_ev *e)
{
    if (a->open && a->uci.rnti == e->rnti && a->uci.sfn == e->sfn && a->uci.slot == e->slot) return;
    fb_flush(a);
    a->uci = (struct plan_uci){ .rnti = e->rnti, .sfn = e->sfn, .slot = e->slot };
    a->pu = (struct plan_pusch_ind){ .rnti = e->rnti, .sfn = e->sfn, .slot = e->slot };
    a->open = 1;
}

/* Room for `part` in the gathered UCI / PUSCH indication, or the next call. */
static void fb_uci_room(struct fb_acc *a, const struct l2_fb_ev *e, uint8_t part)
{
    if (a->uci.parts & part) { fb_flush(a); fb_open(a, e); }
}
static void fb_pu_room(struct fb_acc *a, const struct l2_fb_ev *e, uint8_t part)
{
    if (a->pu.parts & part) { fb_flush(a); fb_open(a, e); }
}

static int drain_fb(void)
{
    const uint32_t h = atomic_load_explicit(&g_fb_head, memory_order_acquire);
    uint32_t t = atomic_load_explicit(&g_fb_tail, memory_order_relaxed);
    int n = 0;
    struct fb_acc a = { .open = 0 };
    for (; t != h; t++) {
        const struct l2_fb_ev *e = &g_fb[t % L2_FB_RING];
        n++;
        if (!g_plan) { g_events_before_plan++; continue; }
        if (e->kind == 7) {   /* SRS.indication: its own call; val = TPMI, harq_id = the rank */
            plan_on_srs_report(g_plan, e->rnti, e->val, e->harq_id);
            continue;
        }
        fb_open(&a, e);
        switch (e->kind) {
        case 0: {   /* codebook bit harq_id (TS 38.213 9.1.3) */
            struct plan_uci *u = &a.uci;
            if ((u->parts & PLAN_UCI_HARQ) &&
                (e->harq_id != (uint8_t)(u->harq_first + u->n_harq) || u->n_harq >= PLAN_UCI_HARQ_BITS)) {
                fb_flush(&a); fb_open(&a, e);
            }
            if (!(u->parts & PLAN_UCI_HARQ)) { u->parts |= PLAN_UCI_HARQ; u->harq_first = e->harq_id; u->n_harq = 0u; }
            u->ack[u->n_harq++] = e->val;
            break;
        }
        case 1: fb_pu_room(&a, e, PLAN_PUSCH_CRC);
                a.pu.parts |= PLAN_PUSCH_CRC; a.pu.harq_id = e->harq_id; a.pu.crc_ok = e->val; break;
        case 2: fb_uci_room(&a, e, PLAN_UCI_SR); a.uci.parts |= PLAN_UCI_SR; break;
        case 3: fb_uci_room(&a, e, PLAN_UCI_CQI);   /* harq_id = the block */
                a.uci.parts |= PLAN_UCI_CQI; a.uci.cqi = e->val; a.uci.cqi_tb = e->harq_id; break;
        case 4: {   /* FAPI ul_cqi: 0.5 dB steps, 0 dB at 128 (SCF 3.4.7) */
            const int snr_db = ((int)e->val - 128) / 2;
            fb_pu_room(&a, e, PLAN_PUSCH_SNR);
            a.pu.parts |= PLAN_PUSCH_SNR; a.pu.snr_q8 = (int16_t)(snr_db * 256); break; }
        case 5: fb_pu_room(&a, e, PLAN_PUSCH_TA); a.pu.parts |= PLAN_PUSCH_TA; a.pu.ta = e->val; break;
        case 6: fb_uci_room(&a, e, PLAN_UCI_RI); a.uci.parts |= PLAN_UCI_RI; a.uci.ri = e->val; break;
        case 8: {   /* the PUCCH PDU's UL SINR, the same FAPI ul_cqi scale as kind 4 */
            const int snr_db = ((int)e->val - 128) / 2;
            fb_uci_room(&a, e, PLAN_UCI_SNR);
            a.uci.parts |= PLAN_UCI_SNR; a.uci.snr_q8 = (int16_t)(snr_db * 256); break; }
        default: break;
        }
    }
    if (g_plan) fb_flush(&a);
    atomic_store_explicit(&g_fb_tail, t, memory_order_release);
    const uint32_t mh = atomic_load_explicit(&g_m3_head, memory_order_acquire);
    uint32_t mt = atomic_load_explicit(&g_m3_tail, memory_order_relaxed);
    for (; mt != mh; mt++) {
        n++;
        if (g_plan) plan_on_msg3(g_plan, g_m3[mt % GNB_MAX_UES].rnti, g_m3[mt % GNB_MAX_UES].crid);
    }
    atomic_store_explicit(&g_m3_tail, mt, memory_order_release);
    return n;
}

/* ───── F1-U: DL G-PDUs in, DL Data Delivery Status out (TS 38.425) ─── */
#define F1U_DD_MAX (RLC_ENT_MAX_UES * RLC_ENT_MAX_LCID)
struct f1u_dd_state {
    uint8_t  in_use, drb_id, poll_pending, backpressure, final_frame;
    uint32_t local_teid, ue_id, highest_rx_sn, highest_tx_sn;
    uint64_t next_report_ms;
    uint8_t  num_lost_ranges;
    struct { uint32_t start_sn, end_sn; } lost_ranges[NRU_MAX_LOST_RANGES];
};
static struct f1u_dd_state g_f1u_dd[F1U_DD_MAX];
static void f1u_dd_reset(void) { memset(g_f1u_dd, 0, sizeof(g_f1u_dd)); }

static struct f1u_dd_state *f1u_dd_get(uint32_t teid, uint32_t ue_id, uint8_t drb_id)
{
    struct f1u_dd_state *free_slot = NULL;
    for (uint32_t i = 0; i < F1U_DD_MAX; i++) {
        if (g_f1u_dd[i].in_use && g_f1u_dd[i].local_teid == teid) return &g_f1u_dd[i];
        if (!g_f1u_dd[i].in_use && !free_slot) free_slot = &g_f1u_dd[i];
    }
    if (!free_slot) return NULL;
    memset(free_slot, 0, sizeof(*free_slot));
    free_slot->in_use = 1; free_slot->local_teid = teid; free_slot->ue_id = ue_id; free_slot->drb_id = drb_id;
    return free_slot;
}

static int service_f1u(struct gnb_up_state *s)
{
    if (!s->f1u_rx_ring) return 0;
    uint8_t rec[6 + GNB_GTP_PACKET_CAPACITY_BYTES];
    uint32_t rec_len = 0;
    if (gnb_ring_dequeue(s->f1u_rx_ring, rec, sizeof(rec), &rec_len) != 0) return 0;
    if (rec_len < 6u) return 1;
    uint32_t teid; uint16_t t_len;
    memcpy(&teid, rec, 4); memcpy(&t_len, rec + 4, 2);
    if (rec_len < 6u + t_len) return 1;
    const uint8_t *t_pdu = rec + 6;
    struct teid_entry te;
    if (teid_lookup_local(teid, &te) != 0) return 1;
    struct nru_dl_user_data ud;
    if (nru_decode_dl_user_data(t_pdu, t_len, &ud) != 0) return 1;
    struct f1u_dd_state *dd = f1u_dd_get(teid, te.ue_id, te.drb_id);
    if (dd) {
        if (ud.nr_pdcp_sn > dd->highest_rx_sn) dd->highest_rx_sn = ud.nr_pdcp_sn;
        if (ud.report_polling) dd->poll_pending = 1;
    }
    if (t_len > 6u) {   /* the PDCP PDU behind the 6-byte NR-U frame */
        if (!gnb_radio_cfg_ready()) return 1;
        const uint16_t mapped_lcid = (uint16_t)te.drb_id + gnb_radio_cfg_active()->drb_lcid_offset;
        if (mapped_lcid >= GNB_MAX_LCH) {
            GNB_ERROR("f1u-drb-lcid-range", "ue_id=%u local_teid=%u DRB %u plus LCID offset exceeds LCID %u; payload dropped",
                      te.ue_id, teid, (unsigned)te.drb_id, (unsigned)(GNB_MAX_LCH - 1u));
            return 1;
        }
        int rc = -ENOENT;
        if (g_plan) rc = plan_on_dl_sdu(g_plan, te.ue_id, te.drb_id, (uint8_t)mapped_lcid, t_pdu + 6u, t_len - 6u);
        if (dd) {
            if (rc == 0) { if (ud.nr_pdcp_sn > dd->highest_tx_sn) dd->highest_tx_sn = ud.nr_pdcp_sn; }
            else dd->backpressure = 1;   /* the next DDDS asks the CU-UP to hold */
        }
    }
    return 1;
}

void l2_f1u_report_lost(uint32_t local_teid, uint32_t start_sn, uint32_t end_sn)
{
    for (uint32_t i = 0; i < F1U_DD_MAX; i++) {
        struct f1u_dd_state *dd = &g_f1u_dd[i];
        if (!dd->in_use || dd->local_teid != local_teid) continue;
        uint8_t n = dd->num_lost_ranges;
        if (n > 0 && dd->lost_ranges[n - 1].end_sn + 1u == start_sn) { dd->lost_ranges[n - 1].end_sn = end_sn; return; }
        if (n >= NRU_MAX_LOST_RANGES) { g_ddds_lost_dropped++; return; }
        dd->lost_ranges[n].start_sn = start_sn; dd->lost_ranges[n].end_sn = end_sn;
        dd->num_lost_ranges = n + 1;
        return;
    }
}

void l2_f1u_mark_final(uint32_t local_teid)
{
    for (uint32_t i = 0; i < F1U_DD_MAX; i++)
        if (g_f1u_dd[i].in_use && g_f1u_dd[i].local_teid == local_teid) { g_f1u_dd[i].final_frame = 1; return; }
}

static void service_f1u_ddds(struct gnb_up_state *s, uint64_t now)
{
    if (!s->f1u_sock) return;
    for (uint32_t i = 0; i < F1U_DD_MAX; i++) {
        struct f1u_dd_state *dd = &g_f1u_dd[i];
        if (!dd->in_use) continue;
        if (!dd->poll_pending && !dd->backpressure && !dd->final_frame && dd->num_lost_ranges == 0 && now < dd->next_report_ms)
            continue;
        struct teid_entry te;
        if (teid_lookup_local(dd->local_teid, &te) != 0 || te.remote_teid == TEID_INVALID) continue;
        struct nru_dl_delivery_status st = {
            .pdu_type = NRU_PDU_TYPE_DL_DELIVERY_STATUS,
            .highest_transmitted_pdcp_sn_ind = 1, .highest_delivered_pdcp_sn_ind = 1,
            .highest_transmitted_pdcp_sn = dd->highest_tx_sn, .highest_delivered_pdcp_sn = dd->highest_tx_sn,
            .desired_buffer_size_for_drb = dd->backpressure ? 0u : s->f1u_desired_buffer_bytes,
            .final_frame_ind = dd->final_frame,
        };
        if (dd->num_lost_ranges > 0) {
            st.lost_packet_report = 1;
            uint8_t n = dd->num_lost_ranges > NRU_MAX_LOST_RANGES ? NRU_MAX_LOST_RANGES : dd->num_lost_ranges;
            st.num_lost_ranges = n;
            for (uint8_t k = 0; k < n; k++) { st.lost_ranges[k].start_sn = dd->lost_ranges[k].start_sn; st.lost_ranges[k].end_sn = dd->lost_ranges[k].end_sn; }
        }
        uint8_t frame[NRU_MAX_FRAME]; uint32_t frame_len = 0;
        if (nru_encode_dl_delivery_status(&st, frame, sizeof(frame), &frame_len) != 0) continue;
        if (gtp_socket_send_nru(s->f1u_sock, &te.remote_addr, te.remote_teid, NRU_PDU_TYPE_DL_DELIVERY_STATUS, frame, frame_len) != 0)
            g_ddds_send_fail++;
        dd->poll_pending = 0; dd->backpressure = 0; dd->num_lost_ranges = 0;
        dd->next_report_ms = now + s->f1u_ddds_period_ms;
    }
}

/* ───── observation ─────────────────────────────────────────────────── */
extern _Atomic uint64_t g_slot_gap_n, g_slot_gap_sum_ns, g_slot_gap_max_ns, g_slot_gap_under, g_slot_gap_over, g_slot_gap_over2ms;

static void stats_tick(const struct gnb_up_state *s, uint16_t sfn, uint16_t slot)
{
    static uint16_t last_sfn = 0xffffu;
    const uint16_t period = s ? s->oai_stats_log_period_frames : 0u;
    if (!g_plan || period == 0u || slot != 0u || sfn == last_sfn || (sfn % period) != 0u) return;
    last_sfn = sfn;
    struct plan_stats st; plan_stats(g_plan, &st);
    gnb_log_event("INFO", GNB_MOD_SCHED, "l2-periodic-counters",
                  "sfn=%u ues=%u slots=%llu emits=%llu ra: preambles=%llu rar=%llu window_missed=%llu msg3 ok/fail=%llu/%llu msg4=%llu abandoned=%llu "
                  "dl: tbs=%llu bytes=%llu retx=%llu bcch=%llu ul: grants=%llu retx=%llu polls=%llu "
                  "fb: ack=%llu nack=%llu dtx=%llu crc ok/fail=%llu/%llu sr=%llu cqi=%llu srs=%llu "
                  "arms: pucch=%llu srs=%llu prach=%llu collisions dl/ul=%llu/%llu no_candidate=%llu tb_overflow=%llu "
                  "drops: dl_sdu=%llu ul_rlc=%llu tx_ring=%llu ulout=%llu fb=%llu cmd=%llu pre_plan=%llu overrun=%llu",
                  sfn, (unsigned)st.ues, (unsigned long long)st.slots_run, (unsigned long long)st.emits,
                  (unsigned long long)st.ra_preambles, (unsigned long long)st.rar_sent, (unsigned long long)st.rar_window_missed,
                  (unsigned long long)st.msg3_ok, (unsigned long long)st.msg3_fail, (unsigned long long)st.msg4_sent,
                  (unsigned long long)st.ra_abandoned, (unsigned long long)st.dl_tbs, (unsigned long long)st.dl_bytes,
                  (unsigned long long)st.dl_retx, (unsigned long long)st.bcch_tbs, (unsigned long long)st.ul_grants,
                  (unsigned long long)st.ul_retx, (unsigned long long)st.ul_polls, (unsigned long long)st.harq_ack,
                  (unsigned long long)st.harq_nack, (unsigned long long)st.harq_dtx, (unsigned long long)st.crc_ok,
                  (unsigned long long)st.crc_fail, (unsigned long long)st.sr, (unsigned long long)st.cqi,
                  (unsigned long long)st.srs_reports, (unsigned long long)st.pucch_armed, (unsigned long long)st.srs_armed,
                  (unsigned long long)st.prach_armed, (unsigned long long)st.dl_prb_collisions,
                  (unsigned long long)st.ul_prb_collisions, (unsigned long long)st.no_candidate,
                  (unsigned long long)st.tb_overflow, (unsigned long long)st.dl_sdu_dropped,
                  (unsigned long long)st.ul_rlc_push_fail, (unsigned long long)g_tx_ring_drops,
                  (unsigned long long)g_ulout_ring_drops,
                  (unsigned long long)atomic_load_explicit(&g_fb_drops, memory_order_relaxed),
                  (unsigned long long)g_cmd_drops, (unsigned long long)g_events_before_plan,
                  (unsigned long long)atomic_load_explicit(&g_oai_slot_overrun, memory_order_relaxed));
    /* The PHY's slot clock as received: the reason behind an overrun. */
    const uint64_t gn = atomic_load_explicit(&g_slot_gap_n, memory_order_relaxed);
    if (gn != 0u)
        gnb_log_event("INFO", GNB_MOD_SCHED, "slot-indication-timing",
                      "SLOT.indication inter-arrival: n=%llu mean_us=%llu max_us=%llu under_250us=%llu over_750us=%llu over_2ms=%llu (nominal %u us)",
                      (unsigned long long)gn,
                      (unsigned long long)(atomic_load_explicit(&g_slot_gap_sum_ns, memory_order_relaxed) / gn / 1000u),
                      (unsigned long long)(atomic_load_explicit(&g_slot_gap_max_ns, memory_order_relaxed) / 1000u),
                      (unsigned long long)atomic_load_explicit(&g_slot_gap_under, memory_order_relaxed),
                      (unsigned long long)atomic_load_explicit(&g_slot_gap_over, memory_order_relaxed),
                      (unsigned long long)atomic_load_explicit(&g_slot_gap_over2ms, memory_order_relaxed),
                      (unsigned)slot_duration_us());
}

static uint64_t plan_stat(size_t off)
{
    if (!g_plan) return 0u;
    struct plan_stats st; plan_stats(g_plan, &st);
    uint64_t v; memcpy(&v, (const uint8_t *)&st + off, sizeof(v));
    return v;
}
uint64_t l2_worker_sched_drops(void)      { return plan_stat(offsetof(struct plan_stats, dl_sdu_dropped)) + g_cmd_drops; }
uint64_t l2_worker_dl_srb_tx(void)        { return plan_stat(offsetof(struct plan_stats, dl_tbs)); }
uint64_t l2_worker_bcch_tx(void)          { return plan_stat(offsetof(struct plan_stats, bcch_tbs)); }
uint64_t l2_worker_tx_ring_drops(void)    { return g_tx_ring_drops; }
uint64_t l2_worker_ulout_ring_drops(void) { return g_ulout_ring_drops; }
uint64_t l2_worker_ul_rlc_push_fail(void) { return plan_stat(offsetof(struct plan_stats, ul_rlc_push_fail)); }
uint64_t l2_worker_ues(void)              { return plan_stat(offsetof(struct plan_stats, ues)); }
uint16_t gnb_up_prb_ceiling_now(void)     { return (uint16_t)plan_stat(offsetof(struct plan_stats, prb_ceiling)); }
uint64_t l2_worker_ddds_send_fail(void)   { return g_ddds_send_fail; }

/* ───── the clock ───────────────────────────────────────────────────── */
/* One live slot for the plan: publishes it, ticks the plan. */
static void tick(struct gnb_up_state *s, uint64_t live)
{
    const uint16_t sfn = (uint16_t)((live / g_spf) % 1024u), slot = (uint16_t)(live % g_spf);
    atomic_store_explicit(&g_live_pub, live, memory_order_relaxed);
    atomic_store_explicit(&g_air_ms_pub, (live * slot_duration_us()) / 1000u, memory_order_relaxed);
    plan_on_slot(g_plan, sfn, slot);
    stats_tick(s, sfn, slot);
}

void *l2_worker_loop(void *arg)
{
    struct gnb_up_state *s = arg;
    const uint32_t idle_us = s->worker_idle_sleep_us;
    const struct timespec idle = { .tv_sec = (time_t)(idle_us / 1000000u), .tv_nsec = (long)(idle_us % 1000000u) * 1000L };
    const int oai = atomic_load_explicit(&s->nfapi_oai_profile, memory_order_acquire) && s->slot_ring != NULL;
    uint64_t host_live = 0, next_slot_us = 0, live_count = 0;
    uint32_t last_enc = 0;
    int primed = 0;
    /* The previous pass's duration: an overrun's reason is a pass that
     * outlasted a slot, and this names how long it took. */
    uint64_t pass_start_us = now_us(), last_pass_us = 0;

    while (!atomic_load_explicit(&s->l2_worker_stop, memory_order_acquire)) {
        const int have_plan = ensure_plan(s);
        int work = 0;
        {
            const uint64_t t = now_us();
            last_pass_us = t - pass_start_us;
            pass_start_us = t;
        }
        /* Events first, in arrival order, so the pass sees the latest state. */
        work += drain_cmds(s);
        work += drain_in(s, oai);
        work += drain_ra(s);
        work += drain_fb();
        work += service_f1u(s);
        if (have_plan) {
            if (oai) {
                /* The PHY's CURRENT slot, from the atomic the receive
                 * thread publishes per SLOT.indication; the tick ring
                 * is drained as an event feed. Slots the worker never
                 * saw are counted as overrun, never replayed. */
                const uint32_t enc = atomic_load_explicit(&s->nfapi_last_slot, memory_order_acquire);
                if ((enc & 0x80000000u) && enc != last_enc) {
                    last_enc = enc;
                    const uint16_t sfn = (uint16_t)((enc >> 16) & 0x3ffu), slot = (uint16_t)(enc & 0x1fu);
                    uint8_t rec[8]; uint32_t rlen = 0;
                    while (gnb_ring_dequeue(s->slot_ring, rec, sizeof(rec), &rlen) == 0) {}
                    const uint64_t cyc = 1024ull * g_spf;
                    const uint64_t cur = (uint64_t)sfn * g_spf + slot;
                    if (primed) {
                        const uint64_t delta = (cur + cyc - live_count % cyc) % cyc;
                        if (delta > 1u) {
                            atomic_fetch_add_explicit(&g_oai_slot_overrun, delta - 1u, memory_order_relaxed);
                            GNB_DEBUG("slot-overrun", "%u slot(s) skipped before %u.%u: the previous worker pass took %llu us (slot %u us)",
                                      (unsigned)(delta - 1u), (unsigned)sfn, (unsigned)slot,
                                      (unsigned long long)last_pass_us, (unsigned)slot_duration_us());
                        }
                        live_count += delta ? delta : cyc;
                    } else { live_count = cur; primed = 1; }
                    tick(s, live_count);
                    work++;
                }
            } else {
                /* The internal PHY: the host slot clock, never behind the
                 * simulator's own live slot. */
                const uint64_t t = now_us();
                const uint32_t slot_us = slot_duration_us();
                if (slot_us) {
                    if (next_slot_us == 0u) next_slot_us = t + slot_us;
                    uint32_t catchup = 0;
                    while (t >= next_slot_us && catchup < s->l2_max_catchup_slots) { host_live++; next_slot_us += slot_us; catchup++; }
                    if (t >= next_slot_us) next_slot_us = t + slot_us;
                    const uint64_t sim = nfapi_io_internal_live_slot();
                    if (sim > host_live) host_live = sim;
                    if (host_live != live_count) { live_count = host_live; tick(s, live_count); work++; }
                }
            }
            service_f1u_ddds(s, l2_air_ms());
        }
        if (!work) nanosleep(&idle, NULL);
    }
    return NULL;
}
