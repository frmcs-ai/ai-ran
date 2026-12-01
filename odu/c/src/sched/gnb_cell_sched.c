/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_cell_sched.c - see gnb_cell_sched.h.
 */
#include "sched/gnb_cell_sched.h"
#include "sched/gnb_slice.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "sched/gnb_slotmap.h"
#include "sched/gnb_radio_cfg.h"
#include "mac/mac_tbs.h"
#include "sched/gnb_dl_layout.h"
#include <string.h>
#include <math.h>

/* N_RE' per PRB for the connected-mode allocation is derived from the
 * resolved radio profile shared with the FAPI PDSCH builder.
 *
 * TS 38.214 5.1.3.2 step 1:
 *   "The UE shall first determine the number of REs (NRE) within the
 *    slot. - A UE first determines the number of REs allocated for
 *    PDSCH within a PRB (N'RE) by"
 * and the formula that follows (transcribed, since subscripts do not
 * survive text extraction) is
 *   N'RE = N^RB_sc * N^sh_symb - N^PRB_DMRS - N^PRB_oh
 *
 * The count is therefore a function of the allocation, not a constant.
 * mac_re_per_prb IS that function, which is why changing the symbol or
 * DMRS count cannot leave the transport block size behind. */
static uint32_t cell_dl_re_per_prb(void)
{
    if (!gnb_radio_cfg_ready()) return 0u;
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    return mac_re_per_prb(r->dl_data_num_symbols,
                          mac_dmrs_symbols(r->dl_data_dmrs_symb_pos),
                          r->dl_data_x_overhead);
}

static uint32_t cell_ul_re_per_prb(void)
{
    if (!gnb_radio_cfg_ready()) return 0u;
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    return mac_re_per_prb(r->ul_data_num_symbols,
                          mac_dmrs_symbols(r->ul_data_dmrs_symb_pos),
                          r->ul_data_x_overhead);
}

uint8_t gnb_ul_layers_new(const struct srs_meas *m, uint8_t pusch_max_rank, uint8_t ul_max_layers)
{
    const uint8_t max_rank = pusch_max_rank ? pusch_max_rank : 1u;
    uint8_t layers = (m && m->valid && m->rank_measured) ? m->rank : 1u;
    if (layers > max_rank) layers = max_rank;
    if (ul_max_layers && layers > ul_max_layers) layers = ul_max_layers;
    return layers ? layers : 1u;
}

void gnb_cell_init(struct gnb_cell *c, uint16_t dl_bwp_rb, uint16_t ul_bwp_rb, uint16_t pucch_hopping_id) {
    memset(c, 0, sizeof(*c));
    gnb_sched_reset(&c->core);
    {   /* The row the UE was told to use, not a second literal: SIB1
         * and this pool must agree or HARQ-ACK is never decoded.
         *
         * Read straight through, with no `?: 0` behind it. Row 0 is a
         * real row of the sixteen, so a fallback to it would be another
         * value nobody chose wearing the clothes of one that was --
         * gnb_radio_cfg_active() never returns NULL, and when nothing
         * has been pushed it has already logged that and
         * gnb_sched_reset() above has already refused the cell. */
        gnb_pucch_init(&c->pucch, ul_bwp_rb, pucch_hopping_id,
                       gnb_radio_cfg_active()->pucch_resource_common);
    }
    c->dl_bwp_rb = dl_bwp_rb; c->ul_bwp_rb = ul_bwp_rb;
}

/* Index of a UE in core.ue[] by rnti (parallel with c->ue[]). */
static void pf_fold(struct gnb_cell *c, struct gnb_cell_ue *e, struct gnb_ue_ctx *u);
static uint32_t achievable_bits(struct gnb_cell *c, struct gnb_ue_ctx *u);
static uint32_t achievable_ul_bits(struct gnb_cell *c, struct gnb_ue_ctx *u, struct gnb_cell_ue *e);

static int ue_idx(struct gnb_cell *c, uint16_t rnti) {
    const struct gnb_ue_ctx *u = gnb_sched_ue_by_rnti(&c->core, rnti);
    return u ? (int)(u - c->core.ue) : -1;
}

struct gnb_ue_ctx *gnb_cell_ue_add(struct gnb_cell *c, uint16_t rnti, uint32_t ue_id) {
    struct gnb_ue_ctx *u = gnb_sched_ue_add(&c->core, rnti, ue_id);
    if (!u) return NULL;
    int i = ue_idx(c, rnti);
    if (i < 0) return u;
    struct gnb_cell_ue *e = &c->ue[i];
    memset(e, 0, sizeof(*e));
    qos_config_srbs(&e->qos);
    gnb_drx_reset(&e->drx);
    /* DRX and SRS remain unconfigured until the UE holds its dedicated
     * configuration (the plan sets them then): a zeroed DRX config means
     * no DRX; zeroed SRS emits nothing. The plan gates each DCI on the
     * UE's Active Time (plan_drx_may_schedule). */
    /* The CSI report pair before the report is configured from it (the
     * random access took it already; an admission without one takes it here). */
    if (gnb_csi_alloc(rnti) < 0)
        GNB_WARN("csi-pairs-full", "rnti=%#06x: every CSI report pair is held, its reports share another UE's", rnti);
    gnb_csi_default(&e->csi_cfg, rnti);
    gnb_srs_default(&e->srs_cfg);
    e->sr_pucch_res = gnb_pucch_alloc_sr(&c->pucch, rnti,
                                         gnb_dl_harq_bits_per_pdsch(gnb_radio_cfg_active()->pdsch_max_codewords));
    if (e->sr_pucch_res < 0) {
        /* Its SR and HARQ-ACK would land on another UE's cyclic shift
         * (TS 38.211 6.3.2.3): a UE the cell cannot hear is not admitted. */
        GNB_WARN("pucch-f0-full", "rnti=%#06x not admitted: all %u cyclic shifts of the %u format-0 PRBs from %u are held",
                 rnti, (unsigned)PUCCH_SR_CS_COUNT, (unsigned)PUCCH_DED_NPRB, (unsigned)PUCCH_DED_PRB);
        memset(e, 0, sizeof(*e));
        gnb_sched_ue_del(&c->core, rnti);
        return NULL;
    }
    e->rate_tick = c->tick;
    e->qos.bucket_ms = c->now_ms;
    /* The averages start when the UE is first ranked (pf_warm): by then
     * its rate is known. */
    e->dl_warm = 1u; e->ul_warm = 1u;
    return u;
}

struct gnb_cell_ue *gnb_cell_ue_ext(struct gnb_cell *c, uint16_t rnti) {
    int i = ue_idx(c, rnti);
    return (i >= 0) ? &c->ue[i] : NULL;
}

void gnb_cell_slot_tick(struct gnb_cell *c, uint16_t sfn, uint8_t slot) {
    c->now_sfn = sfn; c->now_slot = slot;
    struct gnb_sched_policy p;
    const uint32_t spf = gnb_slots_per_frame_active();
    if (!gnb_sched_policy_ready() || spf == 0u) return;
    gnb_sched_policy_get(&p);

    /* A radio frame is 10 ms. Accumulating that numerator preserves the
     * fractional slot duration at mu>0 without inventing a 1-ms slot. */
    c->qos_time_remainder = (uint16_t)(c->qos_time_remainder + 10u);
    const uint32_t elapsed_ms = c->qos_time_remainder / spf;
    c->qos_time_remainder = (uint16_t)(c->qos_time_remainder % spf);
    c->now_ms += elapsed_ms;
    /* The UEs' PF averages and token buckets are not walked here: each is
     * brought up to date when it is next read or served (gnb_cell_rate_fold,
     * qos_bucket_fold), so a slot's cost follows the UEs it serves. */
    c->tick++;
}

/* ---- the proportional-fair average (TS 38.214 has no such average: it
 * is this scheduler's, a per-slot EWMA of the bits served) --------------
 *
 * avg_t = (1 - alpha) avg_{t-1} + alpha bits_t, bits_t the bits served in
 * slot t: for d slots without service the average is avg (1 - alpha)^d,
 * computed when needed by squaring (alpha in Q16, the power in Q16). */
static uint64_t pf_decay_q16(uint32_t alpha_q16, uint64_t dslots)
{
    uint64_t r = 1ull << 16, b = 65536ull - alpha_q16;
    while (dslots && r) {
        if (dslots & 1u) r = (r * b) >> 16;
        b = (b * b) >> 16;
        dslots >>= 1;
    }
    return r;
}

static void pf_fold(struct gnb_cell *c, struct gnb_cell_ue *e, struct gnb_ue_ctx *u)
{
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready()) return;
    gnb_sched_policy_get(&p);
    const uint32_t alpha = p.cell_pf_ewma_alpha_q16;
    const uint64_t d = c->tick > e->rate_tick ? c->tick - e->rate_tick : 0u;
    if (d) {
        const uint64_t k = pf_decay_q16(alpha, d);
        e->dl_avg_q16 = (e->dl_avg_q16 * k) >> 16;
        e->ul_avg_q16 = (e->ul_avg_q16 * k) >> 16;
    }
    e->dl_avg_q16 += (uint64_t)u->dl_bytes_served * 8u * alpha;
    e->ul_avg_q16 += (uint64_t)u->ul_bytes_served * 8u * alpha;
    u->dl_bytes_served = 0u; u->ul_bytes_served = 0u;
    e->rate_tick = c->tick;
}

/* A joining UE's average starts at the cell's equal-time-share
 * equilibrium when it is first ranked: on steady channels the metric
 * r / average settles where every UE's average is the same fraction of
 * its own rate, so the newcomer's average is the others' mean of
 * average / rate, times its rate - its metric ties theirs and the slots
 * alternate from the first one. From zero, r / average would hand it the
 * carrier for as long as the average's window (policy
 * cell_pf_ewma_alpha_q16), a burst no delay budget asked for. The first
 * UE of a cell starts from zero. */
static void pf_warm(struct gnb_cell *c, struct gnb_cell_ue *e, struct gnb_ue_ctx *u, int ul)
{
    uint64_t q = 0u; unsigned n = 0u;
    for (unsigned i = gnb_sched_ue_next(&c->core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&c->core, i + 1u)) {
        struct gnb_cell_ue *o = &c->ue[i];
        if (o == e || !c->core.ue[i].used || (ul ? o->ul_warm : o->dl_warm)) continue;
        pf_fold(c, o, &c->core.ue[i]);
        const uint32_t r = ul ? achievable_ul_bits(c, &c->core.ue[i], o) : achievable_bits(c, &c->core.ue[i]);
        q += (ul ? o->ul_avg_q16 : o->dl_avg_q16) / (r ? r : 1u);
        n++;
    }
    if (n) {
        const uint64_t v = (q / n) * (ul ? achievable_ul_bits(c, u, e) : achievable_bits(c, u));
        if (ul) e->ul_avg_q16 = v; else e->dl_avg_q16 = v;
    }
    if (ul) e->ul_warm = 0u; else e->dl_warm = 0u;
}

void gnb_cell_rate_fold(struct gnb_cell *c, struct gnb_ue_ctx *u)
{
    if (!u || !u->used) return;
    pf_fold(c, &c->ue[u - c->core.ue], u);
}

uint32_t gnb_cell_dl_avg_bits(struct gnb_cell *c, struct gnb_ue_ctx *u)
{
    struct gnb_cell_ue *e = &c->ue[u - c->core.ue];
    if (e->dl_warm) pf_warm(c, e, u, 0);
    pf_fold(c, e, u);
    const uint64_t b = e->dl_avg_q16 >> 16;
    return b > UINT32_MAX ? UINT32_MAX : (uint32_t)b;
}

uint32_t gnb_cell_ul_avg_bits(struct gnb_cell *c, struct gnb_ue_ctx *u)
{
    struct gnb_cell_ue *e = &c->ue[u - c->core.ue];
    if (e->ul_warm) pf_warm(c, e, u, 1);
    pf_fold(c, e, u);
    const uint64_t b = e->ul_avg_q16 >> 16;
    return b > UINT32_MAX ? UINT32_MAX : (uint32_t)b;
}

/* ---- the metric's base term r^beta / average (policy cell_pf_beta_q8) ----
 *
 * In floating point, scaled to an integer the QoS weights multiply and the
 * bonuses add to: beta = 1 (256) is proportional fair, below it the rate
 * counts less than the average (fairer), above it more (opportunistic).
 * A fixed-point r^beta collapsed to zero at a small beta once the average
 * passed the scale, and every UE tied. */
#define PF_BASE_SCALE 16777216.0          /* 2^24: room above for the weights, below for small terms */
static uint64_t pf_base(uint64_t r, uint32_t avg, uint16_t beta_q8)
{
    if (r == 0u) return 0u;
    const double v = pow((double)r, (double)beta_q8 / 256.0) / (double)(avg ? avg : 1u) * PF_BASE_SCALE;
    return v >= 9007199254740992.0 ? (uint64_t)9007199254740992.0 : (uint64_t)v;   /* 2^53: exact in a double */
}

/* Achievable DL bits this slot for the UE from its CQI (rate estimate). */
static uint32_t achievable_bits(struct gnb_cell *c, struct gnb_ue_ctx *u) {
    uint8_t mcs = gnb_link_dl_mcs(u);
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready()) return 0u;
    gnb_sched_policy_get(&p);
    /* estimate a modest allocation for the metric (full BWP would bias
     * toward high-CQI UEs regardless of need). The divisor is local policy. */
    uint32_t rb = c->dl_bwp_rb / p.cell_pf_rate_probe_prb_divisor;
    if (rb == 0u) rb = 1u;
    const uint32_t re_per_prb = cell_dl_re_per_prb();
    if (re_per_prb == 0u || !gnb_radio_cfg_ready()) return 0u;
    /* At the layers the UE would be served with: TS 38.214 5.1.3.2 counts
     * N_RE x the layers, and the served rate the metric divides by counts
     * them too; each codeword at its own MCS. */
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const uint8_t max_cw = r->pdsch_max_codewords ? r->pdsch_max_codewords : 1u;
    struct gnb_dl_layer_split sp;
    if (gnb_dl_layer_split(gnb_dl_layers_new(u->link.ri, p.dl_max_layers, r->pdsch_dmrs_type,
                                             r->pdsch_dmrs_max_length, max_cw), max_cw, &sp) != 0) {
        sp.n_cw = 1u; sp.layers[0] = 1u; sp.layers[1] = 0u;
    }
    const uint8_t t = u->link.dl_mcs_table;
    uint64_t bits = (uint64_t)mac_tbs_std(t, mcs, rb, re_per_prb, sp.layers[0]) * 8u;
    if (sp.n_cw == 2u)
        bits += (uint64_t)mac_tbs_std(t, gnb_link_dl_mcs_cw(u, 1), rb, re_per_prb, sp.layers[1]) * 8u;
    return bits > UINT32_MAX ? UINT32_MAX : (uint32_t)bits;
}

/* Achievable uplink bits this slot for the UE: its uplink MCS (the SNR's
 * and the uplink outer loop's) at the layers its SRS gives, over the
 * probe allocation. */
static uint32_t achievable_ul_bits(struct gnb_cell *c, struct gnb_ue_ctx *u, struct gnb_cell_ue *e)
{
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready() || !gnb_radio_cfg_ready()) return 0u;
    gnb_sched_policy_get(&p);
    uint32_t rb = c->ul_bwp_rb / p.cell_pf_rate_probe_prb_divisor;
    if (rb == 0u) rb = 1u;
    const uint32_t re_per_prb = cell_ul_re_per_prb();
    if (re_per_prb == 0u) return 0u;
    const uint8_t layers = gnb_ul_layers_new(&e->srs, gnb_radio_cfg_active()->pusch_max_rank, p.ul_max_layers);
    return mac_tbs_std(u->link.ul_mcs_table, gnb_link_ul_mcs(u), rb, re_per_prb, layers) * 8u;
}

/* Round robin: slots since the UE was last served, so the one served
 * longest ago ranks first; a UE never served ranks as if served at slot
 * 0 of the SFN cycle, which is at least as long ago as anyone. */
static uint64_t rr_rank(const struct gnb_cell *c, uint16_t last_sfn, uint8_t last_slot)
{
    const uint64_t spf = gnb_slots_per_frame_active();
    if (spf == 0u) return 1u;
    const uint64_t cyc = 1024ull * spf;
    const uint64_t now = (uint64_t)c->now_sfn * spf + c->now_slot;
    const uint64_t last = (uint64_t)last_sfn * spf + last_slot;
    /* An uplink grant is stamped with its PUSCH slot, ahead of the slot
     * being planned: that is "just served", not the oldest. */
    const uint64_t age = (now + cyc - last) % cyc;
    return 1u + (age > cyc / 2u ? 0u : age);
}

/* Scheduling metric for one UE this slot. Proportional fair at the
 * base -- achievable rate over the rate already being served, which is
 * what keeps a good-channel UE from monopolising the cell -- then bent
 * by the two things a bare PF metric cannot see:
 *
 *   Delay budget. A 5QI carries a packet delay budget (TS 23.501
 *   5.7.3.4). A UE whose head-of-line packet has used most of its
 *   budget must be served before one with a better channel and time to
 *   spare, or the cell meets its throughput target while missing every
 *   deadline it agreed to. Urgency rises with the FRACTION of the
 *   budget consumed and goes sharply superlinear past it.
 *
 *   GBR deficit. A guaranteed-bit-rate flow below its GFBR is in
 *   breach; one above it has no claim on priority at all. Weighting by
 *   the deficit is what makes the guarantee mean something rather than
 *   being a number in a table.
 */
static uint64_t gnb_cell_dl_metric(struct gnb_cell *c, struct gnb_ue_ctx *u,
                                   struct gnb_cell_ue *e)
{
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready()) return 0u;
    gnb_sched_policy_get(&p);
    uint32_t avg = gnb_cell_dl_avg_bits(c, u); if (avg == 0) avg = 1;
    const uint64_t base = pf_base(achievable_bits(c, u), avg, p.cell_pf_beta_q8);
    const uint8_t prio = qos_ue_priority(&e->qos);
    if (prio == 0xffu || prio == 0u || prio > 16u) return 0u;
    if (p.sched_policy == GNB_SCHED_POLICY_RR) return rr_rank(c, u->last_dl_sfn, u->last_dl_slot);
    if (p.sched_policy == GNB_SCHED_POLICY_PF) return base;
    const uint64_t qw = 1u +
        (uint64_t)(16u - prio) * p.qos_priority_weight_step;
    uint64_t metric = base > UINT64_MAX / qw ? UINT64_MAX / 2u : base * qw;

    /* Delay budget: scale by how much of it the head-of-line packet has
     * already spent, quadratically. A packet past its budget is late; the
     * urgency stops growing there, so late packets of different UEs weigh
     * alike and proportional fairness shares between them, and the
     * product stays inside 64 bits at every policy value. */
    uint16_t pdb = qos_ue_pdb_ms(&e->qos);
    if (pdb && e->dl_hol_valid) {
        uint32_t waited = c->now_ms - e->dl_hol_ms;
        if (waited > pdb) waited = pdb;
        const uint64_t base = p.qos_urgency_base;
        uint64_t fraction = ((uint64_t)waited * base) / pdb;
        uint64_t urgency = base + fraction * fraction /
                                  p.qos_pdb_urgency_divisor;
        metric = (urgency && metric > UINT64_MAX / urgency) ? UINT64_MAX / base : metric * urgency / base;
    }

    /* GBR deficit: below the guarantee, weight by how far below. */
    uint32_t gbr = qos_ue_gbr_kbps(&e->qos);
    /* The rate served, kbit/s: bits a slot times the slots in a millisecond. */
    const uint32_t spf = gnb_slots_per_frame_active();
    const uint64_t kbps = (uint64_t)avg * spf / 10u;
    if (gbr && kbps < gbr) {
        const uint64_t base = p.qos_urgency_base;
        uint64_t deficit = ((uint64_t)(gbr - kbps) * base) / gbr;
        /* Saturating as the delay-budget weight does: a metric already at
         * that ceiling times a deficit factor of up to 64 x base would
         * wrap round to a small value. */
        const uint64_t factor = base + deficit * p.qos_gbr_deficit_multiplier;
        metric = metric > UINT64_MAX / factor ? UINT64_MAX / base : metric * factor / base;
    }
    return metric;
}

/* Rank of a UE for UL scheduling this slot: higher is served first. A
 * Scheduling Request and a retransmission come first (the bonuses), then
 * proportional fairness as on the downlink: the rate the UE's channel
 * carries over the rate it has been granted. (It used to be the fewest
 * bytes granted since attach: no channel term, so a weak UE took nearly
 * every slot to even out bytes, and the count wrapped at 4 GiB.) */
static uint64_t ul_rank(struct gnb_cell *c, struct gnb_ue_ctx *u, struct gnb_cell_ue *e)
{
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready()) return 0u;
    gnb_sched_policy_get(&p);
    /* Demand: bytes the UE reported (or its SR), or a block of its the
     * PHY did not decode - a retransmission is owed whatever the buffer
     * status says now, and the block is lost if nobody grants it. */
    const uint32_t need = gnb_ul_grant_bytes(&c->core, u);
    const int retx = gnb_harq_pick_retx(u, GNB_UL) >= 0;
    if (need == 0 && !retx) return 0;
    uint64_t r = 1;                                   /* eligible */
    if (u->ul_demand.sr_pending) r += p.ul_sr_priority_bonus;
    if (retx) r += p.ul_retx_priority_bonus;
    /* The configured bonuses are metric values, far above what this term
     * reaches, so no hidden bit-position policy is applied to them. */
    if (p.sched_policy == GNB_SCHED_POLICY_RR)
        return r + rr_rank(c, u->last_ul_grant_sfn, u->last_ul_grant_slot);
    uint32_t avg = gnb_cell_ul_avg_bits(c, u); if (avg == 0) avg = 1;
    /* Below the bonuses, which are full metric values above this term. */
    const uint64_t base = pf_base(achievable_ul_bits(c, u, e), avg, p.cell_pf_beta_q8);
    r += base < p.ul_sr_priority_bonus ? base : p.ul_sr_priority_bonus - 1u;
    return r;
}

/* ---- the ranking: the best k of each slice, merged ---------------------------
 *
 * Every UE with something to send is scored once; only the best policy
 * sched_candidates_per_slot of each slice are kept (an insertion into a
 * short list), and the lists are merged by the metric. The pass serves
 * from the front, so the work past the candidates is never done. */
struct topk { uint64_t rank[UINT8_MAX]; uint16_t rnti[UINT8_MAX]; unsigned n; };

static void topk_put(struct topk *t, unsigned k, uint64_t r, uint16_t rnti)
{
    if (t->n == k && r <= t->rank[k - 1u]) return;
    unsigned i = t->n < k ? t->n++ : k - 1u;
    while (i > 0u && t->rank[i - 1u] < r) { t->rank[i] = t->rank[i - 1u]; t->rnti[i] = t->rnti[i - 1u]; i--; }
    t->rank[i] = r; t->rnti[i] = rnti;
}

static unsigned topk_merge(struct topk *t, uint16_t *out, unsigned max)
{
    unsigned pos[GNB_SLICE_MAX + 1u] = { 0 };
    unsigned n = 0;
    while (n < max) {
        int best = -1;
        for (unsigned s = 0; s <= GNB_SLICE_MAX; s++)
            if (pos[s] < t[s].n && (best < 0 || t[s].rank[pos[s]] > t[best].rank[pos[best]])) best = (int)s;
        if (best < 0) break;
        out[n++] = t[best].rnti[pos[best]++];
    }
    return n;
}

static unsigned slice_bucket(gnb_cell_slice_fn slice_of, uint16_t rnti, void *arg)
{
    const uint8_t sl = slice_of ? slice_of(rnti, arg) : GNB_SLICE_NONE;
    return sl < GNB_SLICE_MAX ? sl : GNB_SLICE_MAX;
}

/* The one ranking: every connected UE scored by `rank` (0: nothing to
 * send, left out), the best k of each slice kept, the lists merged. */
typedef uint64_t (*rank_fn)(struct gnb_cell *c, struct gnb_ue_ctx *u, struct gnb_cell_ue *e,
                            const struct gnb_sched_policy *p, void *ctx);

static unsigned order_by(struct gnb_cell *c, gnb_cell_slice_fn slice_of, void *arg, uint16_t *out, unsigned max,
                         rank_fn rank, void *ctx)
{
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready()) return 0u;
    gnb_sched_policy_get(&p);
    const unsigned k = p.sched_candidates_per_slot ? p.sched_candidates_per_slot : UINT8_MAX;
    struct topk top[GNB_SLICE_MAX + 1u];
    for (unsigned s = 0; s <= GNB_SLICE_MAX; s++) top[s].n = 0u;
    for (unsigned i = gnb_sched_ue_next(&c->core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&c->core, i + 1u)) {
        struct gnb_ue_ctx *u = &c->core.ue[i];
        if (!u->used) continue;
        const uint64_t r = rank(c, u, &c->ue[i], &p, ctx);
        if (r == 0) continue;
        topk_put(&top[slice_bucket(slice_of, u->rnti, arg)], k, r, u->rnti);
    }
    return topk_merge(top, out, max);
}

static uint64_t ul_rank_of(struct gnb_cell *c, struct gnb_ue_ctx *u, struct gnb_cell_ue *e,
                           const struct gnb_sched_policy *p, void *ctx)
{
    (void)p; (void)ctx;
    return ul_rank(c, u, e);
}

unsigned gnb_cell_order_ul(struct gnb_cell *c, gnb_cell_slice_fn slice_of, void *arg, uint16_t *out, unsigned max)
{
    return order_by(c, slice_of, arg, out, max, ul_rank_of, NULL);
}

struct dl_rank_ctx { int (*has_dl_data)(uint16_t rnti, void *arg); void *arg; };

static uint64_t dl_rank_of(struct gnb_cell *c, struct gnb_ue_ctx *u, struct gnb_cell_ue *e,
                           const struct gnb_sched_policy *p, void *ctx)
{
    const struct dl_rank_ctx *d = ctx;
    int has_data = d->has_dl_data && d->has_dl_data(u->rnti, d->arg);
    int has_retx = (gnb_harq_pick_retx(u, GNB_DL) >= 0);
    /* Head-of-line clock: starts when data first appears and stops
     * when the queue drains, so the metric measures how long the
     * OLDEST packet has waited rather than how long this UE has
     * been idle. */
    if (has_data) {
        if (!e->dl_hol_valid) { e->dl_hol_valid = 1; e->dl_hol_ms = c->now_ms; }
    } else {
        e->dl_hol_valid = 0;
    }
    if (!has_data && !has_retx) return 0u;
    uint64_t m = gnb_cell_dl_metric(c, u, e);
    if (has_retx) m += p->dl_retx_priority_bonus;
    return m;
}

unsigned gnb_cell_order_dl(struct gnb_cell *c, int (*has_dl_data)(uint16_t rnti, void *arg),
                           gnb_cell_slice_fn slice_of, void *arg, uint16_t *out, unsigned max)
{
    struct dl_rank_ctx d = { has_dl_data, arg };
    return order_by(c, slice_of, arg, out, max, dl_rank_of, &d);
}

uint16_t gnb_cell_pick_poll(struct gnb_cell *c, uint32_t frame, uint32_t poll_frames) {
    uint16_t best = 0; uint32_t oldest = 0;
    for (unsigned i = gnb_sched_ue_next(&c->core, 0u); i < GNB_SCHED_MAX_UES; i = gnb_sched_ue_next(&c->core, i + 1u)) {
        struct gnb_ue_ctx *u = &c->core.ue[i];
        if (!u->used) continue;
        uint32_t age = frame - u->last_poll_frame;
        if (age < poll_frames) continue;
        if (best == 0 || age > oldest) { oldest = age; best = u->rnti; }
    }
    return best;
}

void gnb_cell_on_srs(struct gnb_cell *c, uint16_t rnti, const struct srs_meas *m) {
    struct gnb_cell_ue *e = gnb_cell_ue_ext(c, rnti);
    struct gnb_ue_ctx  *u = gnb_sched_ue_by_rnti(&c->core, rnti);
    if (!e || !u || !m) return;
    e->srs = *m;
    e->srs_armed = 0u;
    /* A MEASURED UL rank may inform the DL link state by reciprocity
     * (TDD); a rank that is only the configured maxRank may not, and the
     * UE's own RI (TS 38.214 5.2.1.4, its CSI report) is the downlink
     * rank once it reports one. */
    if (m->valid && m->rank_measured && u->link.cqi_report_slot == 0u)
        gnb_link_on_ri(u, m->rank ? m->rank : 1);
}

void gnb_cell_on_beam(struct gnb_cell *c, uint16_t rnti, const int16_t *rsrp, uint8_t n) {
    struct gnb_cell_ue *e = gnb_cell_ue_ext(c, rnti);
    if (e) gnb_beam_report(&e->beam, rsrp, n);
}
