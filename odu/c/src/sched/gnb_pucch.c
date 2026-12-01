/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_pucch.c - see gnb_pucch.h. TS 38.213 §9.2: "UCI types reported
 * in a PUCCH include HARQ-ACK information, SR, LRR, UEIRI, and CSI",
 * and its sub-clauses §9.2.1, §9.2.3 and §9.2.4 are cited at the code
 * that relies on each. TS 38.211
 * 6.3.2 for the channel itself. 6.3.2 is a container heading; 6.3.2.1
 * carries the text: "The physical uplink control channel supports
 * multiple formats as shown in Table 6.3.2.1-1." Only formats 0, 1
 * and 2 are generated here.
 */
#include "sched/gnb_ctx.h"
#include "sched/gnb_pucch.h"
#include "sched/gnb_pucch_common.gen.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_cell_store.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_slotmap.h"
#include "gnb_cell.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <stdatomic.h>
#include <string.h>

/* The C-RNTI holding each format-0 cyclic shift (0: free), for readers
 * on other threads (gnb_pucch_f0_cs_of); the pool is the owner's. */
/* This module's state, one per cell (sched/gnb_ctx.h). */
struct pucch_state {
    /* Each admitted UE's SR occasion and format-0 resource, by C-RNTI, for
     * the readers of any thread (the RRC builder) and the scheduler's per-slot
     * checks alike - a lookup, not a scan of the UEs: 1 << 48 | offset << 32 |
     * (PRB + 1) << 16 | (shift + 1); PRB and shift 0 for a format-1 UE; 0 for
     * none. (UEs whose SR occasions fall in different slots share a format-0
     * PRB and shift: there is no per-(PRB, shift) holder.) */
    _Atomic uint64_t sr_by_rnti[1u << 16];
    /* Each admitted UE's periodic CSI report pair, by C-RNTI:
     * (block + 1) << 16 | (report slot + 1), 0 for none. */
    _Atomic uint32_t csi_by_rnti[1u << 16];
    /* The C-RNTI holding each (cyclic shift, OCC) pair of the format-1
     * resource, for the same readers. */
    _Atomic uint16_t f1_holder[PUCCH_SR_CS_COUNT][PUCCH_F1_MAX_OCC];
    /* The C-RNTI holding each periodic CSI report pair (format-2 block,
     * report slot of the period), for the same readers. */
    _Atomic uint16_t csi_holder[GNB_CSI_MAX_BLOCKS][GNB_CSI_MAX_SLOTS];
};
static void pucch_state_init(void *p)
{
    struct pucch_state *s = p;
    (void)s;
}
static struct pucch_state *US(void)
{
    return gnb_ctx_state(GNB_CTX_PUCCH, sizeof(struct pucch_state), pucch_state_init);
}

/* TS 38.213 Table 9.2.1-1: PUCCH resource sets before dedicated PUCCH
 * resource configuration. pucch-ResourceCommon (SIB1) selects ONE row;
 * r_PUCCH then selects PRB / cyclic shift / hop within it. The rows are
 * generated from the local clause (gnb_pucch_common.gen.h,
 * tools/spec-fetch/gen-pucch-common.py). */
struct common_row {
    uint8_t fmt, first_sym, n_sym, rb_off_kind; /* rb_off_kind 0xff = floor(N_BWP/4) */
    uint8_t n_cs; uint8_t cs[4];
};
/* The readers below index the table with "& 15u": sixteen rows, and the
 * formula offset's marker is the 0xff the readers compare against. */
_Static_assert(GNB_PUCCH_COMMON_ROWS == 16, "pucch-ResourceCommon indexes a 16-row table");
_Static_assert(GNB_PUCCH_COMMON_RB_OFF_BWP_QUARTER == 0xff, "rb_off_kind 0xff = floor(N_BWP/4)");
static const struct common_row k_rows[GNB_PUCCH_COMMON_ROWS] = GNB_PUCCH_COMMON_TABLE;

void gnb_pucch_init(struct gnb_pucch_pool *p, uint16_t bwp_rb,
                    uint16_t hopping_id, uint8_t common_idx) {
    memset(p, 0, sizeof(*p));
    p->bwp_rb = bwp_rb;
    p->hopping_id = hopping_id;
    p->common_idx = (uint8_t)(common_idx & 15u);
    /* TS 38.213 9.2.1 ends its list of the common resource derivation
     * with "the UE does not expect pucch-ResourceCommon to indicate
     * index 15" -- row 15 is the only one whose PRB offset is
     * N_BWP_size/4 rather than a fixed number, and a UE is entitled not
     * to handle it. The row is still derived rather than substituted,
     * because silently using a different resource from the one SIB1
     * broadcast is the worse failure; but the cell is told. */
    if (p->common_idx == 15u)
        GNB_WARN("pucch-resource-common-15",
                 "pucch-ResourceCommon 15 is configured, and TS 38.213 9.2.1 "
                 "says a UE does not expect it: Msg4 HARQ-ACK may never be "
                 "decoded");
    /* The common regime is computed per PDCCH (gnb_pucch_harq); the
     * pool's indexed slots are all dedicated. Index 0 is reserved so a
     * valid dedicated index is always > 0 (callers test "> 0"). */
    p->res[0].used = 1;
    p->n_common = 1;
    for (unsigned b = 0; b < GNB_CSI_MAX_BLOCKS; b++)
        for (unsigned k = 0; k < GNB_CSI_MAX_SLOTS; k++) atomic_store(&US()->csi_holder[b][k], 0u);
    for (unsigned k = 0; k < PUCCH_SR_CS_COUNT; k++) {
        for (unsigned o = 0; o < PUCCH_F1_MAX_OCC; o++) atomic_store(&US()->f1_holder[k][o], 0u);
    }
    for (unsigned r = 0; r < (1u << 16); r++) { atomic_store(&US()->sr_by_rnti[r], 0u); atomic_store(&US()->csi_by_rnti[r], 0u); }
}

int gnb_pucch_harq(struct gnb_pucch_pool *p, uint16_t rnti,
                   uint8_t n_cce, uint8_t n_cce_total, uint8_t pri,
                   uint8_t n_harq_bits, uint16_t pdsch_sfn, uint8_t pdsch_slot,
                   uint8_t k1, struct pucch_grant *g) {
    if (!p || !g || p->bwp_rb == 0u || n_cce_total == 0u) return -1;
    const struct common_row *row = &k_rows[p->common_idx & 15u];
    /* TS 38.213 9.2.1: "If a UE does not have dedicated PUCCH
     * resource configuration, provided by PUCCH-ResourceSet in
     * PUCCH-Config, a PUCCH resource set is provided by
     * pucch-ResourceCommon through an index to a row of Table 9.2.1-1
     * for transmission of HARQ-ACK information on PUCCH in an initial
     * UL BWP" -- which is the Msg4 case, before RRCSetup has given the
     * UE anything of its own. The resource within that set is
     * (transcribed; the clause states it with subscripts):
     *
     *     r_PUCCH = floor(2 * n_CCE,0 / N_CCE) + 2 * PRI
     *
     * so it is derived from where the PDCCH landed rather than
     * allocated -- both ends compute it and neither signals it. */
    unsigned r = (2u * n_cce) / n_cce_total + 2u * pri;
    r &= 15u;
    uint16_t rb_off = (row->rb_off_kind == 0xffu) ? (uint16_t)(p->bwp_rb / 4u)
                                                  : row->rb_off_kind;
    const uint16_t n_bwp = p->bwp_rb;
    const unsigned ncs = row->n_cs;
    if (ncs == 0u) return -1; /* impossible for a validated table row */
    uint16_t prb, hop;
    uint8_t cs;
    if (r < 8u) {
        prb = (uint16_t)(rb_off + r / ncs);
        hop = (uint16_t)(n_bwp - 1u - rb_off - r / ncs);
        cs  = row->cs[r % ncs];
    } else {
        unsigned rr = r - 8u;
        prb = (uint16_t)(n_bwp - 1u - rb_off - rr / ncs);
        hop = (uint16_t)(rb_off + rr / ncs);
        cs  = row->cs[rr % ncs];
    }
    /* The HARQ-ACK lands k1 slots after the PDSCH. Fold through the one
     * definition of slots-per-frame (TS 38.211 Table 4.3.2-1) so the
     * carry into the next frame is right at any numerology. */
    uint32_t abs = gnb_abs_slot(pdsch_sfn, pdsch_slot) + k1;
    memset(g, 0, sizeof(*g));
    g->valid = 1; g->rnti = rnti; g->format = row->fmt; g->common = 1u;
    g->prb = prb; g->start_sym = row->first_sym; g->n_sym = row->n_sym;
    /* TS 38.213 9.2.1: "The UE transmits a PUCCH using frequency hopping
     * if not provided useInterlacePUCCH-PUSCH in BWP-UplinkCommon;
     * otherwise, the UE transmits a PUCCH without frequency hopping."
     * So hopping is the DEFAULT, not an unconditional rule: it is on
     * here because this cell does not broadcast useInterlacePUCCH-PUSCH,
     * and the second hop is the one Table 9.2.1-1's two-hop derivation
     * above produced. A cell that ever broadcasts interlaced PUCCH must
     * clear this, and the branch above with it -- the interlaced case
     * has its own resource derivation in the same clause. */
    g->freq_hop = 1; g->second_hop_prb = hop;
    g->init_cs = cs;
    gnb_abs_slot_split(abs, &g->sfn, &g->slot);
    g->n_harq_bits = n_harq_bits;
    return 0;
}

/* TS 38.213 Table 9.2.5.2-1, x100. */
static const uint16_t k_pucch_code_rate_x100[7] = {8u, 15u, 25u, 35u, 45u, 60u, 80u};

static uint16_t uci_crc_bits(uint16_t o)
{
    return o <= 11u ? 0u : (o <= 19u ? 6u : 11u);
}

/* The largest O_UCI with O_UCI + O_CRC <= re x Q_m x r, re the control
 * resource elements (x100 from Table 9.2.5.2-1's rate). */
static uint16_t uci_bits_within(uint32_t re, uint8_t qm, uint8_t rate_idx)
{
    if (re == 0u || qm == 0u || rate_idx > 6u) return 0u;
    const uint32_t cap_x100 = re * qm * k_pucch_code_rate_x100[rate_idx];
    uint16_t best = 0u;
    for (uint16_t o = 1u; o <= 1706u; o++) {
        if ((uint32_t)(o + uci_crc_bits(o)) * 100u > cap_x100) break;
        best = o;
    }
    return best;
}

uint16_t gnb_pucch_f2_max_uci_bits(uint16_t n_prb, uint8_t n_sym, uint8_t rate_idx)
{
    if (n_prb == 0u || n_sym == 0u) return 0u;
    /* N_PRB x (12 - 4) subcarriers x N_symb x Q_m (2) x r.
     * SPEC[TS 38.213 9.2.5.2]: "Qm =1 if pi/2-BPSK is the modulation scheme and Qm = 2 if QPSK is the modulation scheme as indicated by" */
    return uci_bits_within((uint32_t)n_prb * 8u * n_sym, 2u, rate_idx);
}

uint16_t gnb_pucch_set1_max_uci_bits(const struct gnb_radio_cfg *r)
{
    if (!r) return 0u;
    if (r->pucch_csi_format == 2u)
        return gnb_pucch_f2_max_uci_bits(r->pucch_csi_nrof_prb, (uint8_t)r->pucch_csi_num_symbols, r->pucch_max_code_rate);
    if (r->pucch_csi_format != 3u && r->pucch_csi_format != 4u) return 0u;
    /* Formats 3 and 4: every subcarrier of the PRBs, over the UCI symbols
     * (the length less the DM-RS symbols of TS 38.211 Table 6.4.1.3.3.2-1);
     * format 4 on one PRB spread by its orthogonal cover.
     * SPEC[TS 38.213 9.2.5.2]: "4 provided by nrofSymbols in PUCCH-format3 or nrofSymbols in PUCCH-format4, respectively, after excluding" */
    const unsigned uci_sym = gnb_pucch_f3_uci_symbols((uint8_t)r->pucch_csi_num_symbols, r->pucch_csi_add_dmrs != 0u,
                                                      r->pucch_csi_freq_hop != 0u);
    const uint8_t qm = r->pucch_csi_pi2bpsk ? 1u : 2u;
    uint32_t re = 12u * uci_sym;
    if (r->pucch_csi_format == 3u) re *= r->pucch_csi_nrof_prb;
    else if (r->pucch_csi_occ_len == 2u || r->pucch_csi_occ_len == 4u) re /= r->pucch_csi_occ_len;
    else return 0u;
    return uci_bits_within(re, qm, r->pucch_max_code_rate);
}

static unsigned csi_blocks(void)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const unsigned m = r->pucch_csi_resources ? r->pucch_csi_resources : 1u;
    return m < GNB_CSI_MAX_BLOCKS ? m : GNB_CSI_MAX_BLOCKS;
}

int gnb_csi_pair_of(uint16_t rnti, unsigned *block, unsigned *slot_idx)
{
    if (rnti == 0u) return -1;
    const uint32_t v = atomic_load(&US()->csi_by_rnti[rnti]);
    if (!v) return -1;
    if (block) *block = (v >> 16) - 1u;
    if (slot_idx) *slot_idx = (v & 0xffffu) - 1u;
    return 0;
}

int gnb_csi_alloc(uint16_t rnti)
{
    if (rnti == 0u) return -1;
    if (gnb_csi_pair_of(rnti, NULL, NULL) == 0) return 0;
    const unsigned m = csi_blocks();
    unsigned n = gnb_csi_report_slot_count();
    if (n > GNB_CSI_MAX_SLOTS) n = GNB_CSI_MAX_SLOTS;
    if (n == 0u) return -1;
    /* The pair the C-RNTI names (block rnti mod m, slot rnti / m mod n:
     * consecutive C-RNTIs fill the blocks of a slot, then the next slot),
     * else the first free one. */
    unsigned b = rnti % m, k = (rnti / m) % n;
    if (atomic_load(&US()->csi_holder[b][k]) != 0u) {
        int found = 0;
        for (unsigned kk = 0; kk < n && !found; kk++)
            for (unsigned bb = 0; bb < m && !found; bb++)
                if (atomic_load(&US()->csi_holder[bb][kk]) == 0u) { b = bb; k = kk; found = 1; }
        if (!found) return -1;
    }
    atomic_store(&US()->csi_holder[b][k], rnti);
    atomic_store(&US()->csi_by_rnti[rnti], ((b + 1u) << 16) | (k + 1u));
    return 0;
}

void gnb_csi_free(uint16_t rnti)
{
    unsigned b, k;
    if (gnb_csi_pair_of(rnti, &b, &k) == 0) {
        atomic_store(&US()->csi_holder[b][k], 0u);
        atomic_store(&US()->csi_by_rnti[rnti], 0u);
    }
}

static uint16_t f2_block_shift(uint16_t rnti)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    unsigned b;
    if (gnb_csi_pair_of(rnti, &b, NULL) != 0) b = rnti % csi_blocks();   /* not admitted: the derived block */
    return (uint16_t)(b * r->pucch_csi_prb_stride);
}
uint16_t gnb_pucch_f2_prb_for_rnti(uint16_t rnti)
{
    return (uint16_t)(gnb_radio_cfg_active()->pucch_csi_prb + f2_block_shift(rnti));
}
uint16_t gnb_pucch_f2_second_hop_for_rnti(uint16_t rnti)
{
    return (uint16_t)(gnb_radio_cfg_active()->pucch_csi_second_hop_prb + f2_block_shift(rnti));
}

int gnb_pucch_harq_dedicated(struct gnb_pucch_pool *p, uint16_t rnti,
                             int res_idx, uint8_t n_harq_bits,
                             uint16_t sfn, uint8_t slot, struct pucch_grant *g) {
    return gnb_pucch_harq_uci(p, rnti, res_idx, n_harq_bits, 0, sfn, slot, g);
}

/* force_f2: the HARQ-ACK shares the PUCCH with a CSI report (TS 38.213
 * 9.2.5.2), so O_UCI is above two bits whatever the codebook size and
 * the resource comes from set 1 (9.2.1). */
int gnb_pucch_harq_uci(struct gnb_pucch_pool *p, uint16_t rnti,
                       int res_idx, uint8_t n_harq_bits, int force_f2,
                       uint16_t sfn, uint8_t slot, struct pucch_grant *g) {
    if (!g || res_idx <= 0 || res_idx >= (int)PUCCH_MAX_RES || !p->res[res_idx].used)
        return -1;
    memset(g, 0, sizeof(*g));
    g->valid = 1; g->rnti = rnti;
    g->sfn = sfn; g->slot = slot;
    g->n_harq_bits = n_harq_bits;
    /* TS 38.213 9.2.1: "a first set of PUCCH resources with
     * pucch-ResourceSetId = 0 if O_UCI <= 2 including 1 or 2 HARQ-ACK
     * information bits", "a second set of PUCCH resources with
     * pucch-ResourceSetId = 1, if provided by higher layers, if 2 < O_UCI
     * <= N_2". This cell's set 0 holds the UE's format-0 resource and
     * set 1 the format-2 resource (the one its CSI reports use), so a
     * codebook above two bits lands on the format-2 resource. */
    if (n_harq_bits > 2u || force_f2) {
        if (!gnb_radio_cfg_ready()) return -1;
        const struct gnb_radio_cfg *radio = gnb_radio_cfg_active();
        if (radio->pucch_csi_nrof_prb == 0u) return -1;
        g->format = PUCCH_F2;
        g->prb = gnb_pucch_f2_prb_for_rnti(rnti); g->n_prb = radio->pucch_csi_nrof_prb;
        g->start_sym = (uint8_t)radio->pucch_csi_start_symbol;
        g->n_sym = (uint8_t)radio->pucch_csi_num_symbols;
        g->freq_hop = radio->pucch_csi_freq_hop;
        g->second_hop_prb = gnb_pucch_f2_second_hop_for_rnti(rnti);
        return 0;
    }
    const struct pucch_res *rr = &p->res[res_idx];
    g->format = rr->format;
    g->prb = rr->prb; g->start_sym = rr->start_sym; g->n_sym = rr->n_sym;
    g->freq_hop = rr->freq_hop; g->second_hop_prb = rr->second_hop_prb;
    g->init_cs = rr->init_cs;
    return 0;
}

/* m_CS by HARQ-ACK value. TS 38.213 Table 9.2.3-3 (one bit: 0, 1),
 * Table 9.2.3-4 (two bits: {0,0} {0,1} {1,1} {1,0}), Table 9.2.5-1 and
 * Table 9.2.5-2 (the same with positive SR); 9.2.4: "For a positive SR
 * transmission using PUCCH format 0, the UE transmits the PUCCH as
 * described in [4, TS 38.211] by obtaining m0 as described for HARQ-ACK
 * information in clause 9.2.3 and by setting mCS = 0." */
static const uint8_t k_f0_mcs_ack1[2]    = {0u, 6u};
static const uint8_t k_f0_mcs_ack2[4]    = {0u, 3u, 6u, 9u};
static const uint8_t k_f0_mcs_ack1_sr[2] = {3u, 9u};
static const uint8_t k_f0_mcs_ack2_sr[4] = {1u, 4u, 7u, 10u};
static const uint8_t k_f0_mcs_sr         = 0u;

uint16_t gnb_pucch_f0_shifts(uint8_t m0, uint8_t n_harq_bits, int sr)
{
    uint16_t m = 0u;
#define F0_ADD(tab) for (unsigned i = 0; i < sizeof(tab) / sizeof(tab[0]); i++) \
        m |= (uint16_t)(1u << ((m0 + tab[i]) % PUCCH_SR_CS_COUNT))
    if (n_harq_bits == 1u) { F0_ADD(k_f0_mcs_ack1); if (sr) F0_ADD(k_f0_mcs_ack1_sr); }
    else if (n_harq_bits >= 2u) { F0_ADD(k_f0_mcs_ack2); if (sr) F0_ADD(k_f0_mcs_ack2_sr); }
    else if (sr) m |= (uint16_t)(1u << ((m0 + k_f0_mcs_sr) % PUCCH_SR_CS_COUNT));
#undef F0_ADD
    return m;
}

unsigned gnb_pucch_f1_occ_count(uint8_t n_symbols)
{
    for (unsigned i = 0; i < sizeof(gnb_pucch_f1_occ) / sizeof(gnb_pucch_f1_occ[0]); i++)
        if (gnb_pucch_f1_occ[i].n_symbols == n_symbols) return gnb_pucch_f1_occ[i].n_sf;
    return 0u;
}

int gnb_pucch_f1_occ_of(uint16_t rnti)
{
    if (rnti == 0u) return -1;
    for (unsigned k = 0; k < PUCCH_SR_CS_COUNT; k++)
        for (unsigned o = 0; o < PUCCH_F1_MAX_OCC; o++)
            if (atomic_load(&US()->f1_holder[k][o]) == rnti) return (int)o;
    return -1;
}

unsigned gnb_pucch_f3_uci_symbols(uint8_t n_symbols, int add_dmrs, int hopping)
{
    for (unsigned i = 0; i < sizeof(gnb_pucch_f3_dmrs) / sizeof(gnb_pucch_f3_dmrs[0]); i++) {
        if (gnb_pucch_f3_dmrs[i].n_symbols != n_symbols) continue;
        const uint8_t d = gnb_pucch_f3_dmrs[i].n_dmrs[add_dmrs ? 1 : 0][hopping ? 1 : 0];
        return d < n_symbols ? (unsigned)(n_symbols - d) : 0u;
    }
    return 0u;
}

int gnb_pucch_prbs_dft_ok(uint16_t n)
{
    /* SPEC[TS 38.211 6.3.1.4]: "represents the bandwidth of the PUSCH in terms of resource blocks, and shall fulfil"
     * The same 2^a2 3^a3 5^a5 bandwidths, which a format-3 PUCCH shares:
     * it is transform precoded. */
    if (n == 0u) return 0;
    uint16_t m = n;
    while (m % 2u == 0u) m /= 2u;
    while (m % 3u == 0u) m /= 3u;
    while (m % 5u == 0u) m /= 5u;
    return m == 1u;
}

int gnb_pucch_f1_cs_of(uint16_t rnti)
{
    if (rnti == 0u) return -1;
    for (unsigned k = 0; k < PUCCH_SR_CS_COUNT; k++)
        for (unsigned o = 0; o < PUCCH_F1_MAX_OCC; o++)
            if (atomic_load(&US()->f1_holder[k][o]) == rnti) return (int)k;
    return -1;
}

/* The UE's dedicated format-1 resource (TS 38.211 6.3.2.4): on the same
 * resource block, a UE is told apart from the others by its cyclic shift
 * AND the time-domain orthogonal cover code, so the cell holds one
 * resource per (shift, sequence) pair - and a cell whose shifts are all
 * taken can still admit a UE on the next sequence. */
static int alloc_f1(struct gnb_pucch_pool *p, uint16_t rnti)
{
    const uint8_t nsym = PUCCH_DED_NSYM;
    const unsigned n_occ = gnb_pucch_f1_occ_count(nsym);
    if (n_occ == 0u) {
        GNB_WARN("pucch-f1-length", "rnti=%#06x not admitted: %u symbols is not a PUCCH format 1 length",
                 rnti, nsym);
        return -1;
    }
    for (unsigned o = 0; o < n_occ && o < PUCCH_F1_MAX_OCC; o++) {
        for (unsigned cs = 0; cs < PUCCH_SR_CS_COUNT; cs++) {
            int free_res = -1;
            unsigned taken = 0;
            for (unsigned i = p->n_common; i < PUCCH_MAX_RES; i++) {
                if (p->res[i].used) {
                    if (p->res[i].format == PUCCH_F1 && p->res[i].init_cs == cs && p->res[i].occ == o) taken = 1;
                } else if (free_res < 0) {
                    free_res = (int)i;
                }
            }
            if (taken || free_res < 0) continue;
            struct pucch_res *r = &p->res[free_res];
            r->used = 1; r->format = PUCCH_F1; r->prb = PUCCH_DED_PRB;
            r->start_sym = (uint8_t)PUCCH_DED_SYM; r->n_sym = nsym;
            r->init_cs = (uint8_t)cs; r->occ = (uint8_t)o; r->rnti = rnti;
            r->freq_hop = 0; r->second_hop_prb = 0;
            atomic_store(&US()->f1_holder[cs][o], rnti);
            return free_res;
        }
    }
    GNB_WARN("pucch-f1-full", "rnti=%#06x not admitted: all %u cyclic shifts x %u sequences of the "
             "format-1 resource on PRB %u are held", rnti, (unsigned)PUCCH_SR_CS_COUNT, n_occ,
             (unsigned)PUCCH_DED_PRB);
    return -1;
}

int gnb_pucch_f0_cs_of(uint16_t rnti)
{
    if (rnti == 0u) return -1;
    const uint64_t v = atomic_load(&US()->sr_by_rnti[rnti]);
    return (v & 0xffu) ? (int)(v & 0xffu) - 1 : -1;
}

int gnb_pucch_f0_prb_of(uint16_t rnti)
{
    if (rnti == 0u) return -1;
    const uint64_t v = atomic_load(&US()->sr_by_rnti[rnti]);
    return ((v >> 16) & 0xffffu) ? (int)((v >> 16) & 0xffffu) - 1 : -1;
}

static int alloc_sr_res(struct gnb_pucch_pool *p, uint16_t rnti, uint8_t harq_bits_per_pdsch, uint16_t sr_offset) {
    /* The UE's dedicated format-0 resource (rrcsetup.go res0 — also
     * resource set 0 for HARQ-ACK <= 2 bits): PRB PUCCH_DED_PRB, one
     * symbol at PUCCH_DED_SYM, no hopping, and THIS UE's cyclic shift.
     * The shift is what separates one UE's SR occasion from another's on
     * the shared PRB: with a single shared value, a stale context's
     * armed occasion collects the live UE's Scheduling Requests, they
     * are attributed to a UE the scheduler has no data for, never get a
     * grant, and the live UE's SR_COUNTER runs to sr-TransMax — at which
     * point TS 38.321 §5.4.4 makes it abandon PUCCH and start another
     * Random Access. The clause: "The Scheduling Request (SR) is used for requesting UL-SCH
     * resources for new transmission."  */
    /* Every shift already held, and the order of the free ones: first
     * those whose mask with one PDSCH's HARQ-ACK and an SR (the UE's
     * transmission in its SR occasion) meets none of the earlier ones in
     * the order, so the first UEs never meet whatever they send; then the
     * rest, whose positive SR alone is still apart from every other. */
    uint16_t held = 0u;
    for (unsigned i = p->n_common; i < PUCCH_MAX_RES; i++)
        if (p->res[i].used && p->res[i].rnti == rnti &&
            (p->res[i].format == PUCCH_F0 || p->res[i].format == PUCCH_F1)) return (int)i;
    if (PUCCH_DED_FORMAT == 1u) return alloc_f1(p, rnti);
    /* PRB by PRB of the pool: a UE goes on the first block with a shift
     * free, so the blocks fill one after another (TS 38.211 6.3.2.3: the
     * sequence and its shifts are per resource block). A (PRB, shift) no
     * UE holds first - the UE's own, in every slot; only when the pool has
     * none left, one held by UEs whose SR occasion is in another slot
     * (gnb_pucch_alloc_sr): their SRs never meet, and a HARQ-ACK two such
     * UEs would send in one slot is kept apart slot by slot (pucch_clash),
     * which can refuse a semi-persistent occasion its acknowledgement. */
    int cs = -1;
    unsigned blk = 0;
    for (unsigned pass = 0; pass < 2u && cs < 0; pass++)
    for (unsigned b = 0; b < PUCCH_DED_NPRB && b < PUCCH_F0_MAX_PRB && cs < 0; b++) {
        held = 0u;
        for (unsigned i = p->n_common; i < PUCCH_MAX_RES; i++)
            if (p->res[i].used && p->res[i].format == PUCCH_F0 && p->res[i].prb == PUCCH_DED_PRB + b &&
                (pass == 0u || p->res[i].sr_offset == sr_offset))
                held |= (uint16_t)(1u << p->res[i].init_cs);
        uint16_t apart = 0u;
        for (unsigned k = 0; k < PUCCH_SR_CS_COUNT && cs < 0; k++) {
            const uint16_t m = gnb_pucch_f0_shifts((uint8_t)k, harq_bits_per_pdsch, 1);
            if (apart & m) continue;
            apart |= m;
            if (!(held & (1u << k))) cs = (int)k;
        }
        for (unsigned k = 0; k < PUCCH_SR_CS_COUNT && cs < 0; k++)
            if (!(held & (1u << k))) cs = (int)k;
        blk = b;
    }
    if (cs < 0) return -1;
    for (unsigned i = p->n_common; i < PUCCH_MAX_RES; i++) {
        if (!p->res[i].used) {
            p->res[i].used = 1;
            p->res[i].format = PUCCH_F0;
            p->res[i].prb = (uint16_t)(PUCCH_DED_PRB + blk);
            p->res[i].start_sym = (uint8_t)PUCCH_DED_SYM;
            /* The symbols the UE's PUCCH-Resource carries (nrofSymbols),
             * not one: a resource armed on fewer symbols than the UE
             * transmits on is a reception the PHY cannot combine. */
            p->res[i].n_sym = PUCCH_DED_NSYM ? PUCCH_DED_NSYM : 1u;
            p->res[i].init_cs = (uint8_t)cs;
            p->res[i].rnti = rnti;
            p->res[i].freq_hop = 0; p->res[i].second_hop_prb = 0;
            p->res[i].sr_offset = sr_offset;
            return (int)i;
        }
    }
    return -1;
}

/* The SR occasions one slot takes: the PUCCHs the PHY receives in a slot
 * (policy max_pucchs_per_slot) less those a slot's HARQ-ACKs may need -
 * one per PDSCH of each downlink slot dl-DataToUL-ACK reaches it from,
 * max_ues_per_slot_dl a slot - and the format-2 blocks' CSI reports.
 * A UE's SR goes in the configured offset while it has room, then in the
 * next uplink slot of the SR period that has (TS 38.331
 * SchedulingRequestResourceConfig periodicityAndOffset is per UE). */
static unsigned sr_offset_room(void)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    struct gnb_sched_policy pol;
    if (!gnb_sched_policy_ready()) return GNB_MAX_UES;
    gnb_sched_policy_get(&pol);
    const unsigned harq = (unsigned)r->dl_data_to_ul_ack_count * pol.max_ues_per_slot_dl;
    const unsigned csi = r->pucch_csi_resources ? r->pucch_csi_resources : 1u;
    return pol.max_pucchs_per_slot > harq + csi ? pol.max_pucchs_per_slot - harq - csi : 1u;
}

static uint16_t sr_offset_choose(const struct gnb_pucch_pool *p, int self)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const struct gnb_cell_params *c = gnb_cell_store_get();
    const uint16_t period = r->sr_period_slots, base = r->sr_offset_slots;
    const uint16_t spf = c ? gnb_cell_slots_per_frame(c) : 0u;
    if (!c || !spf || period == 0u) return base;
    const unsigned room = sr_offset_room();
    for (unsigned i = 0; i < period; i++) {
        const uint16_t o = (uint16_t)((base + i) % period);
        if (!gnb_slot_is_ul(c, (uint16_t)(o % spf))) continue;
        unsigned n = 0;
        for (unsigned k = p->n_common; k < PUCCH_MAX_RES; k++)
            if ((int)k != self && p->res[k].used && p->res[k].sr_offset == o &&
                (p->res[k].format == PUCCH_F0 || p->res[k].format == PUCCH_F1)) n++;
        if (n < room) return o;
    }
    return base;
}

int gnb_pucch_alloc_sr(struct gnb_pucch_pool *p, uint16_t rnti, uint8_t harq_bits_per_pdsch) {
    for (unsigned i = p->n_common; i < PUCCH_MAX_RES; i++)
        if (p->res[i].used && p->res[i].rnti == rnti &&
            (p->res[i].format == PUCCH_F0 || p->res[i].format == PUCCH_F1)) return (int)i;
    /* The SR occasion first, then a (PRB, shift) of the pool no UE with an
     * SR occasion in the same slot holds: a resource is the UE's own only
     * where its SR is sent; in another slot another UE's SR may use it, and
     * the HARQ-ACKs two such UEs send in one slot are kept apart slot by
     * slot (pucch_clash). The pool then holds ceil(UEs per SR slot / 12)
     * PRBs, not ceil(UEs / 12). */
    const uint16_t off = sr_offset_choose(p, -1);
    const int i = alloc_sr_res(p, rnti, harq_bits_per_pdsch, off);
    if (i > 0) {
        p->res[i].sr_offset = off;
        const struct pucch_res *r = &p->res[i];
        const uint64_t f0 = r->format == PUCCH_F0 ? ((uint64_t)(r->prb + 1u) << 16) | (uint64_t)(r->init_cs + 1u) : 0u;
        atomic_store(&US()->sr_by_rnti[rnti], (1ull << 48) | ((uint64_t)off << 32) | f0);
    }
    return i;
}

int gnb_pucch_sr_offset_of(uint16_t rnti)
{
    if (rnti == 0u) return -1;
    const uint64_t v = atomic_load(&US()->sr_by_rnti[rnti]);
    return v ? (int)((v >> 32) & 0xffffu) : -1;
}

uint16_t gnb_pucch_sr_offset_res(const struct gnb_pucch_pool *p, int res_idx)
{
    if (!p || res_idx <= 0 || res_idx >= (int)PUCCH_MAX_RES || !p->res[res_idx].used) return gnb_pucch_sr_offset();
    return p->res[res_idx].sr_offset;
}

int gnb_pucch_sr_slot_any(const struct gnb_pucch_pool *p, uint64_t t)
{
    const uint16_t period = gnb_radio_cfg_active()->sr_period_slots;
    if (!p || period == 0u) return 0;
    const uint16_t o = (uint16_t)(t % period);
    for (unsigned k = p->n_common; k < PUCCH_MAX_RES; k++)
        if (p->res[k].used && p->res[k].sr_offset == o &&
            (p->res[k].format == PUCCH_F0 || p->res[k].format == PUCCH_F1)) return 1;
    return 0;
}

/* The SR occasion offset the cell is CONFIGURED with, and therefore the
 * one the RRCSetup signals and the scheduler arms.
 *
 * This used to ignore the configured offset and return the (rnti % n)-th
 * uplink-capable slot of the period instead. Both ends stayed consistent
 * -- the same value went into the UE's SchedulingRequestResourceConfig --
 * so nothing looked wrong, but the operator's srOffsetSlots was dead
 * configuration, and the rule that replaced it put SR and the periodic
 * CSI report on the SAME slot: both periods are 40, so both derivations
 * picked the same candidate. Per TS 38.213 9.2.5.1 the UE then sends one
 * PUCCH -- the format-2 CSI resource, carrying the SR bits -- and the
 * format-0 SR resource the gNB listens on stays empty. On the AWS rig
 * all 13854 format-0 receptions reported SR not detected while the UE's
 * SR_COUNTER ran to sr-TransMax and it fell back to random access.
 *
 * Sharing one occasion is not what separates two UEs: the SR resource is
 * one PRB and TS 38.211 6.3.2.2.2 gives it twelve cyclic shifts, which
 * gnb_pucch_alloc_sr assigns one per admitted UE. */
uint16_t gnb_pucch_sr_offset(void)
{
    return gnb_radio_cfg_active()->sr_offset_slots;
}

int gnb_pucch_sr(struct gnb_pucch_pool *p, uint16_t rnti, int res_idx,
                 uint16_t sfn, uint8_t slot, struct pucch_grant *g) {
    if (res_idx <= 0 || res_idx >= (int)PUCCH_MAX_RES || !p->res[res_idx].used) return -1;
    const struct pucch_res *rr = &p->res[res_idx];
    memset(g, 0, sizeof(*g));
    g->valid = 1; g->rnti = rnti; g->format = rr->format;
    g->prb = rr->prb; g->start_sym = rr->start_sym; g->n_sym = rr->n_sym;
    g->freq_hop = rr->freq_hop; g->second_hop_prb = rr->second_hop_prb;
    g->init_cs = rr->init_cs; g->occ = rr->occ;
    g->sfn = sfn; g->slot = slot; g->sr = 1;
    return 0;
}

/* The PRBs the common PUCCH resource set can land on, lower edge:
 * TS 38.213 9.2.1 puts r_PUCCH < 8 at RB_BWP^offset + floor(r_PUCCH /
 * N_CS), so the block is N_CS-dependent in width; the upper-edge block
 * for r_PUCCH >= 8 is its mirror. Any UE's Msg4 HARQ-ACK lands in one of
 * them in whichever uplink slot its k1 names, so the uplink map holds
 * them in every uplink slot. */
void gnb_pucch_common_span(uint8_t common_idx, uint16_t bwp_rb, uint16_t *lo, uint16_t *n,
                           uint8_t *first_sym, uint8_t *n_sym)
{
    const struct common_row *row = &k_rows[common_idx & 15u];
    *lo = (row->rb_off_kind == 0xffu) ? (uint16_t)(bwp_rb / 4u) : row->rb_off_kind;
    *n = (uint16_t)(row->n_cs ? 7u / row->n_cs + 1u : 0u);
    *first_sym = row->first_sym;
    *n_sym = row->n_sym;
}

void gnb_pucch_common_prb_span(const struct gnb_pucch_pool *p, uint16_t *lo, uint16_t *n)
{
    uint8_t f = 0, ns = 0;
    gnb_pucch_common_span(p->common_idx, p->bwp_rb, lo, n, &f, &ns);
}

void gnb_pucch_common_sym_span(const struct gnb_pucch_pool *p, uint8_t *first, uint8_t *n)
{
    const struct common_row *row = &k_rows[p->common_idx & 15u];
    *first = row->first_sym;
    *n = row->n_sym;
}

void gnb_pucch_free_rnti(struct gnb_pucch_pool *p, uint16_t rnti) {
    gnb_csi_free(rnti);
    for (unsigned i = p->n_common; i < PUCCH_MAX_RES; i++)
        if (p->res[i].used && p->res[i].rnti == rnti) gnb_pucch_free_ue(p, (int)i);
}

void gnb_pucch_free_ue(struct gnb_pucch_pool *p, int res_idx) {
    if (res_idx >= (int)p->n_common && res_idx < (int)PUCCH_MAX_RES) {
        const struct pucch_res *r = &p->res[res_idx];
        if (r->used && r->init_cs < PUCCH_SR_CS_COUNT) {
            if (r->format == PUCCH_F1 && r->occ < PUCCH_F1_MAX_OCC)
                atomic_store(&US()->f1_holder[r->init_cs][r->occ], 0u);
        }
        if (r->used && (r->format == PUCCH_F0 || r->format == PUCCH_F1))
            atomic_store(&US()->sr_by_rnti[r->rnti], 0u);
        p->res[res_idx].used = 0;
    }
}
