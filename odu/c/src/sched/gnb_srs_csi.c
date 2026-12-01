/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_srs_csi.c - see gnb_srs_csi.h.
 */
#include "sched/gnb_cell_store.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_pucch.h"
#include "sched/gnb_ue_sched.h"
/* gnb_abs_slot(): the one (SFN, slot) -> absolute-slot fold, built on
 * TS 38.211 Table 4.3.2-1 rather than on a literal 20 per frame. */
#include "sched/gnb_slotmap.h"
#include "sched/gnb_dl_layout.h"
#include "sched/gnb_radio_cfg.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include <stdatomic.h>
#include <string.h>
#include <math.h>
#include <float.h>


void gnb_srs_default(struct srs_cfg *s) {
    memset(s, 0, sizeof(*s));
    if (!gnb_radio_cfg_ready()) return;
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    if (r->srs_nrof_ports == 0u || r->srs_bandwidth_size == 0u) return;
    s->configured = 1u;
    s->resource_type = r->srs_resource_type;
    s->trigger = r->srs_aperiodic_trigger;
    s->slot_offset = r->srs_slot_offset;
    s->n_ports = r->srs_nrof_ports;
    s->n_symbols = r->srs_nrof_symbols;
    s->n_repetitions = r->srs_repetition;
    s->start_sym = r->srs_l0;
    s->comb = r->srs_comb;
    s->prb_start = r->srs_bandwidth_start;
    s->n_prb = r->srs_bandwidth_size;
    /* A periodic resource's period/offset are not in the profile (the
     * RRCSetup configures an aperiodic set); left 0, gnb_srs_due never
     * fires for it. */
}

/* Eigenvalues of a real symmetric n x n matrix (n <= 8) by cyclic Jacobi
 * rotations; the matrix is destroyed, the eigenvalues land on its
 * diagonal. Small and exact enough for a Gram matrix of at most four
 * ports. */
static void jacobi_eigenvalues(double a[8][8], unsigned n)
{
    for (unsigned sweep = 0; sweep < 64u; sweep++) {
        double off = 0.0;
        for (unsigned p = 0; p < n; p++)
            for (unsigned q = p + 1u; q < n; q++) off += a[p][q] * a[p][q];
        if (off < 1e-24) return;
        for (unsigned p = 0; p < n; p++)
            for (unsigned q = p + 1u; q < n; q++) {
                if (a[p][q] == 0.0) continue;
                const double theta = (a[q][q] - a[p][p]) / (2.0 * a[p][q]);
                const double t = (theta >= 0.0 ? 1.0 : -1.0) / (fabs(theta) + sqrt(theta * theta + 1.0));
                const double c = 1.0 / sqrt(t * t + 1.0), s = t * c;
                for (unsigned k = 0; k < n; k++) {
                    const double akp = a[k][p], akq = a[k][q];
                    a[k][p] = c * akp - s * akq;
                    a[k][q] = s * akp + c * akq;
                }
                for (unsigned k = 0; k < n; k++) {
                    const double apk = a[p][k], aqk = a[q][k];
                    a[p][k] = c * apk - s * aqk;
                    a[q][k] = s * apk + c * aqk;
                }
            }
    }
}

/* |det| of the 2x2 principal block (i, j) of a Hermitian matrix G. */
static double gram_det2(double gr[4][4], double gi[4][4], unsigned i, unsigned j)
{
    /* G_ii G_jj - |G_ij|^2, real for a Hermitian G. */
    return gr[i][i] * gr[j][j] - (gr[i][j] * gr[i][j] + gi[i][j] * gi[i][j]);
}

/* ---- TS 38.211 Tables 6.3.1.5-6 / -7: three and four layers over four
 * antenna ports, transform precoding disabled. An entry is 0, 1, -1, j
 * or -j (codes 0..4), the matrix scaled by 1/2 (TPMI 0..2 of both
 * tables), 1/(2 sqrt2) (four layers, TPMI 1..2), 1/(2 sqrt3) (three
 * layers, TPMI 3..6) or 1/4 (four layers, TPMI 3..4). ---- */
enum { E0 = 0, E1 = 1, EM = 2, EJ = 3, EMJ = 4 };
static const uint8_t W3L[7][4][3] = {
    { {E1, E0, E0}, {E0, E1, E0}, {E0, E0, E1}, {E0, E0, E0} },
    { {E1, E0, E0}, {E0, E1, E0}, {E1, E0, E0}, {E0, E0, E1} },
    { {E1, E0, E0}, {E0, E1, E0}, {EM, E0, E0}, {E0, E0, E1} },
    { {E1, E1, E1}, {E1, EM, E1}, {E1, E1, EM}, {E1, EM, EM} },
    { {E1, E1, E1}, {E1, EM, E1}, {EJ, EJ, EMJ}, {EJ, EMJ, EMJ} },
    { {E1, E1, E1}, {EM, E1, EM}, {E1, E1, EM}, {EM, E1, E1} },
    { {E1, E1, E1}, {EM, E1, EM}, {EJ, EJ, EMJ}, {EMJ, EJ, EJ} },
};
static const double W3L_SCALE2[7] = { 1.0 / 4, 1.0 / 4, 1.0 / 4, 1.0 / 12, 1.0 / 12, 1.0 / 12, 1.0 / 12 };  /* |scale|^2 */
static const uint8_t W4L[5][4][4] = {
    { {E1, E0, E0, E0}, {E0, E1, E0, E0}, {E0, E0, E1, E0}, {E0, E0, E0, E1} },
    { {E1, E1, E0, E0}, {E0, E0, E1, E1}, {E1, EM, E0, E0}, {E0, E0, E1, EM} },
    { {E1, E1, E0, E0}, {E0, E0, E1, E1}, {EJ, EMJ, E0, E0}, {E0, E0, EJ, EMJ} },
    { {E1, E1, E1, E1}, {E1, EM, E1, EM}, {E1, E1, EM, EM}, {E1, EM, EM, E1} },
    { {E1, E1, E1, E1}, {E1, EM, E1, EM}, {EJ, EJ, EMJ, EMJ}, {EJ, EMJ, EMJ, EJ} },
};
static const double W4L_SCALE2[5] = { 1.0 / 4, 1.0 / 8, 1.0 / 8, 1.0 / 16, 1.0 / 16 };

static void w_entry(uint8_t code, double *re, double *im)
{
    *re = code == E1 ? 1.0 : code == EM ? -1.0 : 0.0;
    *im = code == EJ ? 1.0 : code == EMJ ? -1.0 : 0.0;
}

/* M = W^H R W for a 4 x nl matrix W of entry codes, R the 4 x 4
 * Hermitian transmit-side Gram matrix, scale2 = |scale|^2. */
static void precoded_gram(const uint8_t *w, unsigned nl, double scale2,
                          double rr[4][4], double ri[4][4], double mr[4][4], double mi[4][4])
{
    for (unsigned a = 0; a < nl; a++)
        for (unsigned b = 0; b < nl; b++) {
            double sr = 0.0, si = 0.0;
            for (unsigned u = 0; u < 4u; u++) {
                double ar, ai; w_entry(w[u * nl + a], &ar, &ai);
                if (ar == 0.0 && ai == 0.0) continue;
                for (unsigned v = 0; v < 4u; v++) {
                    double br, bi; w_entry(w[v * nl + b], &br, &bi);
                    if (br == 0.0 && bi == 0.0) continue;
                    /* conj(W[u][a]) * R[u][v] * W[v][b] */
                    const double tr = ar * rr[u][v] + ai * ri[u][v], ti = ar * ri[u][v] - ai * rr[u][v];
                    sr += tr * br - ti * bi; si += tr * bi + ti * br;
                }
            }
            mr[a][b] = sr * scale2; mi[a][b] = si * scale2;
        }
}

/* det of an n x n Hermitian matrix (real), by elimination with partial
 * pivoting on the complex entries. */
static double herm_det(double mr[4][4], double mi[4][4], unsigned n)
{
    double ar[4][4], ai[4][4], dr = 1.0, di = 0.0;
    for (unsigned i = 0; i < n; i++) for (unsigned j = 0; j < n; j++) { ar[i][j] = mr[i][j]; ai[i][j] = mi[i][j]; }
    for (unsigned k = 0; k < n; k++) {
        unsigned pv = k; double pm = ar[k][k] * ar[k][k] + ai[k][k] * ai[k][k];
        for (unsigned i = k + 1u; i < n; i++) {
            const double mag = ar[i][k] * ar[i][k] + ai[i][k] * ai[i][k];
            if (mag > pm) { pm = mag; pv = i; }
        }
        if (pm <= 0.0) return 0.0;
        if (pv != k) {
            for (unsigned j = 0; j < n; j++) {
                double t = ar[k][j]; ar[k][j] = ar[pv][j]; ar[pv][j] = t;
                t = ai[k][j]; ai[k][j] = ai[pv][j]; ai[pv][j] = t;
            }
            dr = -dr; di = -di;
        }
        const double pr = ar[k][k], pi_ = ai[k][k];
        { const double nr = dr * pr - di * pi_, ni = dr * pi_ + di * pr; dr = nr; di = ni; }
        for (unsigned i = k + 1u; i < n; i++) {
            /* f = a[i][k] / a[k][k] */
            const double fr = (ar[i][k] * pr + ai[i][k] * pi_) / pm, fi = (ai[i][k] * pr - ar[i][k] * pi_) / pm;
            for (unsigned j = k; j < n; j++) {
                ar[i][j] -= fr * ar[k][j] - fi * ai[k][j];
                ai[i][j] -= fr * ai[k][j] + fi * ar[k][j];
            }
        }
    }
    return dr;
}

/* The spread of the layer gains w_k^H R w_k: what separates precoders
 * that tie on the determinant. */
static double layer_spread(double mr[4][4], unsigned n)
{
    double lo = mr[0][0], hi = mr[0][0];
    for (unsigned k = 1; k < n; k++) { if (mr[k][k] < lo) lo = mr[k][k]; if (mr[k][k] > hi) hi = mr[k][k]; }
    return hi - lo;
}

/* The highest TPMI of Tables 6.3.1.5-6/-7 the codebook subset carries
 * (TS 38.212 Table 7.3.1.1.2-2: nonCoherent 0; partialAndNonCoherent
 * 0..2; fullyAndPartialAndNonCoherent 0..6 for three layers, 0..4 for
 * four). */
static unsigned tpmi_top_34(unsigned layers, uint8_t subset)
{
    if (subset == GNB_UL_CB_NONCOH) return 0u;
    if (subset == GNB_UL_CB_PARTIAL) return 2u;
    return layers == 3u ? 6u : 4u;
}

/* SCF 3.4.10.1: a 16-bit sample is int8 I then int8 Q, each / 128; a
 * 32-bit sample int16 I then int16 Q (little-endian), each / 32768.
 * H{PRG p}[u, g] = array[p*Ng*Nu + u*Ng + g] (Table 3.4.10.0C-1), u the
 * UE port, g the gNB antenna.
 *
 * The rank: the eigenmodes of the Gram matrix G = sum_p H_p H_p^H (Nu x
 * Nu) that lie within srs_rank_threshold_db of the strongest (the PHY
 * reports the channel, TS 38.214 6.1.1.1 leaves the rank and TPMI to the
 * gNB; the threshold is deployment policy), capped by the ports on both
 * ends and four (TS 38.211 6.3.1.3). A report without power (a UE that
 * did not sound) measures nothing.
 *
 * The TPMI: one layer takes the port with the most power (TS 38.211
 * Table 6.3.1.5-1 TPMI 0/1 and Table 6.3.1.5-3 TPMI 0..3 are the
 * single-port selections); two layers over two ports take the entry of
 * Table 6.3.1.5-4 (W0 = I/sqrt2, W1 = [1 1; 1 -1]/2, W2 = [1 1; j -j]/2)
 * with the largest |det(W^H G W)|, the high-SNR capacity term, and two
 * layers over four ports the port pair of Table 6.3.1.5-5 TPMI 0..5 with
 * the largest |det| of its block of G. Three layers over four ports take
 * the entry of Table 6.3.1.5-6 with the largest det(W^H R W), R = G^* the
 * transmit-side Gram matrix (H_eff = H W), the layer balance breaking
 * ties; the five entries of Table 6.3.1.5-7 are scaled unitary matrices,
 * so det(W^H R W) = |det W|^2 det R is the same for all of them and the
 * layer balance alone decides four layers. Every choice stays inside the
 * TPMIs the configured codebookSubset carries (TS 38.212 Tables
 * 7.3.1.1.2-2/-4), since the DCI cannot signal another. */
int gnb_srs_parse_iq_report(const uint8_t *v, uint32_t len, struct srs_meas *m)
{
    const struct gnb_radio_cfg *rc = gnb_radio_cfg_active();
    return gnb_srs_parse_iq_report_subset(v, len, rc ? rc->pusch_codebook_subset : (uint8_t)GNB_UL_CB_NONCOH, m);
}

int gnb_srs_parse_iq_report_subset(const uint8_t *v, uint32_t len, uint8_t subset, struct srs_meas *m)
{
    if (!v || !m || len < 9u) return -1;
    const uint8_t iq_repr = v[0];
    const unsigned ng = (unsigned)v[1] | ((unsigned)v[2] << 8);
    const unsigned nu = (unsigned)v[3] | ((unsigned)v[4] << 8);
    const unsigned np = (unsigned)v[7] | ((unsigned)v[8] << 8);
    const unsigned iq_size = (iq_repr == 0u) ? 2u : (iq_repr == 1u) ? 4u : 0u;
    if (iq_size == 0u || ng == 0u || nu == 0u || nu > 4u || np == 0u) return -1;
    if ((uint64_t)9u + (uint64_t)ng * nu * np * iq_size > len) return -1;
    const uint8_t *h = v + 9u;
    double gr[4][4] = {{0}}, gi[4][4] = {{0}};   /* G = sum_p H_p H_p^H */
    for (unsigned p = 0; p < np; p++)
        for (unsigned u = 0; u < nu; u++)
            for (unsigned w = 0; w < nu; w++)
                for (unsigned g = 0; g < ng; g++) {
                    const uint8_t *su = h + ((size_t)p * ng * nu + (size_t)u * ng + g) * iq_size;
                    const uint8_t *sw = h + ((size_t)p * ng * nu + (size_t)w * ng + g) * iq_size;
                    double ui, uq, wi, wq;
                    if (iq_size == 2u) { ui = (int8_t)su[0]; uq = (int8_t)su[1]; wi = (int8_t)sw[0]; wq = (int8_t)sw[1]; }
                    else { ui = (int16_t)((uint16_t)su[0] | ((uint16_t)su[1] << 8)); uq = (int16_t)((uint16_t)su[2] | ((uint16_t)su[3] << 8));
                           wi = (int16_t)((uint16_t)sw[0] | ((uint16_t)sw[1] << 8)); wq = (int16_t)((uint16_t)sw[2] | ((uint16_t)sw[3] << 8)); }
                    /* H[u][g] * conj(H[w][g]) */
                    gr[u][w] += ui * wi + uq * wq;
                    gi[u][w] += uq * wi - ui * wq;
                }
    unsigned best = 0;
    for (unsigned u = 1; u < nu; u++) if (gr[u][u] > gr[best][best]) best = u;
    m->tpmi = (uint8_t)best;
    m->rank = 1u;
    m->rank_measured = 0u;
    m->valid = 1u;
    /* The strongest port's channel over the gNB antennas on the middle
     * PRG, kept for MU-MIMO grouping (gnb_mu_compatible). */
    {   const unsigned pm = np / 2u;
        const unsigned nn = ng < GNB_SRS_CHAN_ANT_MAX ? ng : GNB_SRS_CHAN_ANT_MAX;
        for (unsigned g = 0; g < nn; g++) {
            const uint8_t *sg = h + ((size_t)pm * ng * nu + (size_t)best * ng + g) * iq_size;
            if (iq_size == 2u) { m->chan_re[g] = (int8_t)sg[0]; m->chan_im[g] = (int8_t)sg[1]; }
            else { m->chan_re[g] = (int16_t)((uint16_t)sg[0] | ((uint16_t)sg[1] << 8));
                   m->chan_im[g] = (int16_t)((uint16_t)sg[2] | ((uint16_t)sg[3] << 8)); }
        }
        m->chan_n = (uint8_t)nn; m->chan_valid = 1u;
    }
    if (gr[best][best] <= 0.0) return 0;              /* no power: nothing sounded */
    struct gnb_sched_policy pol;
    if (!gnb_sched_policy_ready()) return 0;
    gnb_sched_policy_get(&pol);
    /* Eigenvalues of the Hermitian G through the real symmetric embedding
     * [Re -Im; Im Re], each eigenvalue of G appearing twice. */
    double a[8][8] = {{0}};
    for (unsigned i = 0; i < nu; i++)
        for (unsigned j = 0; j < nu; j++) {
            a[i][j] = gr[i][j];          a[i][j + nu] = -gi[i][j];
            a[i + nu][j] = gi[i][j];     a[i + nu][j + nu] = gr[i][j];
        }
    jacobi_eigenvalues(a, 2u * nu);
    double lambda[8];
    for (unsigned i = 0; i < 2u * nu; i++) lambda[i] = a[i][i];
    double lmax = lambda[0];
    for (unsigned i = 1; i < 2u * nu; i++) if (lambda[i] > lmax) lmax = lambda[i];
    const double floor_v = lmax * pow(10.0, -(double)pol.srs_rank_threshold_db / 10.0);
    unsigned strong = 0;
    for (unsigned i = 0; i < 2u * nu; i++) if (lambda[i] >= floor_v) strong++;
    unsigned rank = strong / 2u;
    if (rank < 1u) rank = 1u;
    if (rank > nu) rank = nu;
    if (rank > ng) rank = ng;
    if (rank > 4u) rank = 4u;
    m->rank = (uint8_t)rank;
    m->rank_measured = 1u;
    if (rank == 1u) return 0;
    if (nu == 2u) {
        /* Table 6.3.1.5-4: |det(W^H G W)| for W0, W1, W2 with G = [[a, b],
         * [b*, d]]: W0 gives (ad - |b|^2)/4; W1 and W2 map G to the same
         * determinant scaled by 1/16 x 4 = 1/4 as well for unitary-like
         * W (det(W^H G W) = |det W|^2 det G), so the three tie on the
         * determinant; the layer balance separates them: the entry whose
         * two layer gains w_k^H G w_k are closest carries both layers
         * best. */
        const double a0 = gr[0][0], d0 = gr[1][1], br = gr[0][1], bi = gi[0][1];
        /* layer gains: W0: a/2, d/2; W1: (a+d+2br)/4, (a+d-2br)/4;
         * W2 (columns (1,j)/2 and (1,-j)/2): (a+d-2bi)/4, (a+d+2bi)/4. */
        const double g0 = fabs(a0 - d0) / 2.0, g1 = fabs(br), g2 = fabs(bi);
        m->tpmi = (uint8_t)(g0 <= g1 && g0 <= g2 ? 0u : g1 <= g2 ? 1u : 2u);
        /* TPMI 1 and 2 are fully coherent entries (Table 7.3.1.1.2-4). */
        if (subset != GNB_UL_CB_FULLY) m->tpmi = 0u;
        return 0;
    }
    if (nu == 4u && rank == 2u) {
        /* Table 6.3.1.5-5 TPMI 0..5: the port pairs (0,1) (0,2) (0,3)
         * (1,2) (1,3) (2,3); the pair with the largest |det| of its block. */
        static const uint8_t pairs[6][2] = {{0, 1}, {0, 2}, {0, 3}, {1, 2}, {1, 3}, {2, 3}};
        unsigned bp = 0; double bd = -1.0;
        for (unsigned k = 0; k < 6u; k++) {
            const double d = gram_det2(gr, gi, pairs[k][0], pairs[k][1]);
            if (d > bd) { bd = d; bp = k; }
        }
        m->tpmi = (uint8_t)bp;
        return 0;
    }
    m->tpmi = 0u;
    if (nu != 4u || (rank != 3u && rank != 4u)) return 0;
    /* R = G^*: H_eff^H H_eff = W^H (Hc^H Hc) W with Hc[g][u] = H[u][g]. */
    double rr[4][4], ri[4][4], mr[4][4], mi[4][4];
    for (unsigned i = 0; i < 4u; i++) for (unsigned j = 0; j < 4u; j++) { rr[i][j] = gr[i][j]; ri[i][j] = -gi[i][j]; }
    const unsigned top = tpmi_top_34(rank, subset);
    double best_det = -1.0, best_spread = 0.0; unsigned bt = 0;
    for (unsigned k = 0; k <= top; k++) {
        if (rank == 3u) precoded_gram(&W3L[k][0][0], 3u, W3L_SCALE2[k], rr, ri, mr, mi);
        else            precoded_gram(&W4L[k][0][0], 4u, W4L_SCALE2[k], rr, ri, mr, mi);
        /* Four layers: the determinant is common to the table. */
        const double d = rank == 3u ? herm_det(mr, mi, 3u) : 0.0;
        const double sp = layer_spread(mr, rank);
        const double tol = 64.0 * DBL_EPSILON * fabs(best_det);
        if (k == 0u || d > best_det + tol || (d >= best_det - tol && sp < best_spread - 64.0 * DBL_EPSILON * fabs(best_spread))) {
            best_det = d; best_spread = sp; bt = k;
        }
    }
    m->tpmi = (uint8_t)bt;
    return 0;
}

void gnb_csi_default(struct csi_cfg *c, uint16_t rnti) {
    memset(c, 0, sizeof(*c));
    c->configured = 1;
    c->period_slots = CSI_RS_PERIOD_SLOTS;
    c->offset_slots = CSI_RS_OFFSET_SLOTS;
    c->n_ports = CSI_RS_PORTS;
    c->report_period_slots = CSI_REPORT_PERIOD_SLOTS;
    c->report_offset_slots = gnb_csi_report_offset_for_rnti(rnti);
}

/* The report offsets of the period that fall in an uplink slot, in order
 * from the configured offset. */
static unsigned csi_offset_candidate(unsigned k, unsigned *count)
{
    const struct gnb_cell_params *c = gnb_cell_store_get();
    const uint16_t period = CSI_REPORT_PERIOD_SLOTS, base = CSI_REPORT_OFFSET_SLOTS;
    const uint16_t spf = c ? gnb_cell_slots_per_frame(c) : 0u;
    unsigned n = 0, pick = base;
    for (unsigned i = 0; c && spf && i < period; i++) {
        const unsigned o = (base + i) % period;
        if (!gnb_slot_is_ul(c, (uint16_t)(o % spf))) continue;
        if (n == k) pick = o;
        n++;
    }
    if (count) *count = n;
    return pick;
}

unsigned gnb_csi_report_slot_count(void)
{
    unsigned n = 0;
    (void)csi_offset_candidate(0u, &n);
    return n;
}

uint16_t gnb_csi_report_offset_for_rnti(uint16_t rnti)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_active();
    const unsigned m = r->pucch_csi_resources ? r->pucch_csi_resources : 1u;
    unsigned n = 0;
    (void)csi_offset_candidate(0u, &n);
    if (n == 0u) return CSI_REPORT_OFFSET_SLOTS;
    /* The slot of the pair the UE was given (gnb_csi_alloc); the derived
     * one for a C-RNTI not admitted. */
    unsigned k;
    if (gnb_csi_pair_of(rnti, NULL, &k) == 0 && k < n) return (uint16_t)csi_offset_candidate(k, NULL);
    return (uint16_t)csi_offset_candidate((rnti / m) % n, NULL);
}

int gnb_csi_report_slot_claims(uint64_t abs_slot)
{
    const struct gnb_cell_params *c = gnb_cell_store_get();
    const uint16_t period = CSI_REPORT_PERIOD_SLOTS;
    if (!c || period == 0u) return 0;
    const uint16_t spf = gnb_cell_slots_per_frame(c);
    return spf != 0u && gnb_slot_is_ul(c, (uint16_t)((abs_slot % period) % spf));
}

/* The periodic CSI report occasion the cell is CONFIGURED with, which is
 * what the UE's CSI-ReportConfig reportSlotConfig carries. Like the SR
 * offset next door, this was derived from the C-RNTI rather than read,
 * and the two derivations agreed with each other -- which is how SR and
 * CSI came to share a slot. See gnb_pucch_sr_offset. */
uint16_t gnb_csi_report_offset(void) {
    return CSI_REPORT_OFFSET_SLOTS;
}

int gnb_csi_report_due(const struct csi_cfg *c, uint64_t abs_slot) {
    if (!c->configured || c->report_period_slots == 0) return 0;
    /* This UE's offset, not the cell's: see csi_cfg.report_offset_slots. */
    return (abs_slot % c->report_period_slots) == c->report_offset_slots;
}

int gnb_srs_due(const struct srs_cfg *s, uint16_t rnti, uint16_t sfn, uint8_t slot,
                struct srs_grant *g) {
    if (!s || !g || !s->configured) return 0;
    /* Only a periodic resource has occasions of its own (TS 38.211
     * 6.4.1.4.4); an aperiodic one is triggered by DCI. */
    if (s->resource_type != SRS_PERIODIC) return 0;
    if ((s->n_ports != 1u && s->n_ports != 2u && s->n_ports != 4u) ||
        (s->n_symbols != 1u && s->n_symbols != 2u && s->n_symbols != 4u) ||
        (s->n_repetitions != 1u && s->n_repetitions != 2u &&
         s->n_repetitions != 4u) ||
        s->n_repetitions > s->n_symbols ||
        (s->n_symbols % s->n_repetitions) != 0u ||
        (uint16_t)s->start_sym + s->n_symbols > 14u ||
        s->period_slots == 0u || s->offset_slots >= s->period_slots ||
        (s->comb != 2u && s->comb != 4u)) {
        GNB_ERROR("srs-config-invalid",
                  "configured SRS resource is incomplete or internally inconsistent");
        return 0;
    }
    uint32_t abs = gnb_abs_slot(sfn, slot);
    if ((abs % s->period_slots) != s->offset_slots)
        return 0;
    memset(g, 0, sizeof(*g));
    g->valid = 1; g->rnti = rnti; g->sfn = sfn; g->slot = slot;
    g->n_ports = s->n_ports; g->start_sym = s->start_sym;
    g->n_sym = s->n_symbols; g->n_rep = s->n_repetitions; g->comb = s->comb;
    g->period_slots = s->period_slots;
    g->offset_slots = s->offset_slots;
    return 1;
}

int gnb_csi_rs_due(const struct csi_cfg *c, uint16_t sfn, uint8_t slot,
                   struct csi_rs_grant *g) {
    if (!c->configured) return 0;
    uint32_t abs = gnb_abs_slot(sfn, slot);
    if (c->period_slots == 0 || (abs % c->period_slots) != (c->offset_slots % c->period_slots))
        return 0;
    memset(g, 0, sizeof(*g));
    /* The OFDM symbol MUST be the firstOFDMSymbolInTimeDomain the UE was
     * configured with (CSI_RS_SYMBOL, mirrored in rrcsetup.go) — a
     * CSI-RS on any other symbol is invisible to the UE. */
    g->valid = 1; g->sfn = sfn; g->slot = slot; g->n_ports = c->n_ports;
    g->start_sym = CSI_RS_SYMBOL;
    return 1;
}

uint8_t gnb_snr_to_cqi(int16_t snr_q8) {
    struct gnb_sched_policy p;
    if (!gnb_sched_policy_ready()) return 0;
    gnb_sched_policy_get(&p);
    int snr_db = snr_q8 >> 8;
    int cqi = (snr_db - (int)p.snr_cqi_floor_db) *
              (int)p.snr_cqi_slope_num / (int)p.snr_cqi_slope_den;
    if (cqi < 0) cqi = 0;
    if (cqi > 15) cqi = 15;
    return (uint8_t)cqi;
}

/* ---- the sounded channels, by C-RNTI -------------------------------------------
 *
 * A direct-mapped table twice the UEs: the receiver's thread writes a
 * report's channel under a generation count (odd while writing), the
 * scheduler's thread copies it and checks the count held. A report lost
 * to a collision costs one grouping opportunity, nothing else. */
struct chan_slot {
    _Atomic uint32_t gen;
    uint16_t rnti;
    uint8_t  n;
    int32_t  re[GNB_SRS_CHAN_ANT_MAX], im[GNB_SRS_CHAN_ANT_MAX];
};
static struct chan_slot g_chan[2u * GNB_MAX_UES];

void gnb_srs_chan_publish(uint16_t rnti, const struct srs_meas *m)
{
    if (!m || !m->chan_valid || m->chan_n == 0u) return;
    struct chan_slot *s = &g_chan[rnti % (2u * GNB_MAX_UES)];
    atomic_fetch_add_explicit(&s->gen, 1u, memory_order_acq_rel);
    s->rnti = rnti; s->n = m->chan_n;
    memcpy(s->re, m->chan_re, sizeof(s->re)); memcpy(s->im, m->chan_im, sizeof(s->im));
    atomic_fetch_add_explicit(&s->gen, 1u, memory_order_acq_rel);
}

int gnb_srs_chan_take(uint16_t rnti, struct srs_meas *m)
{
    const struct chan_slot *s = &g_chan[rnti % (2u * GNB_MAX_UES)];
    for (unsigned tries = 0; tries < 4u; tries++) {
        const uint32_t g0 = atomic_load_explicit(&s->gen, memory_order_acquire);
        if (g0 & 1u) continue;
        if (s->rnti != rnti || s->n == 0u) return 0;
        int32_t re[GNB_SRS_CHAN_ANT_MAX], im[GNB_SRS_CHAN_ANT_MAX];
        const uint8_t n = s->n;
        memcpy(re, s->re, sizeof(re)); memcpy(im, s->im, sizeof(im));
        atomic_thread_fence(memory_order_acquire);
        if (atomic_load_explicit(&s->gen, memory_order_acquire) != g0) continue;
        memcpy(m->chan_re, re, sizeof(re)); memcpy(m->chan_im, im, sizeof(im));
        m->chan_n = n; m->chan_valid = 1u;
        return 1;
    }
    return 0;
}
