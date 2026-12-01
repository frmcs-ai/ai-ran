/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_link.c - link adaptation of the per-UE scheduler model
 * (gnb_ue_sched.h): CQI/RI reports, the downlink and uplink MCS, the
 * outer loops. TS 38.214 5.2.2.1 (CQI), Table 5.1.3.1-1 (MCS).
 */
#include "gnb_sched_internal.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_radio_cfg.h"
#include "mac/mac_tbs.h"
/* mac_mcs_from_cqi(): the ONE CQI -> MCS mapping, derived from
 * TS 38.214 Table 5.2.2.1-2 and Table 5.1.3.1-1 rather than tabulated
 * twice. */
#include "mac/mac_sched.h"

/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

/* Outer-loop link adaptation. POLICY: TS 38.214 fixes only what a CQI
 * index means; the residual block error rate a cell runs at is the
 * operator's target_bler_pct, t. The offset is kept in 1/GNB_OLLA_PER_MCS
 * of an MCS index (Q4 x 100) so that both steps are whole numbers: a
 * success raises it by olla_step_down_q4 x t, a failure lowers it by
 * olla_step_down_q4 x (100 - t). A loop moving up by u on success and
 * down by d on failure settles where (1 - b) u == b d, at
 * b == u / (u + d) == t / 100 exactly. (It used to round u to a whole Q4
 * step, d t / (100 - t): 10 % settled at 11.1 %, 1 % at 11 %.) The span
 * sets how fast the offset moves, not where it settles. Only first
 * transmissions at the link-adaptation MCS are evidence (the callers).
 * The offset stops where it no longer moves the MCS: the index the
 * measurement maps to plus the offset stays inside MCS 0..28 (TS 38.214
 * Table 5.1.3.1-1; 29..31 are reserved), so a bad spell does not hold
 * the UE at MCS 0 long after the channel recovered; before the first
 * measurement only the table's span bounds it. */
void olla_update(int32_t *off, int success, int base, int have_base)
{
    const struct gnb_sched_policy *pp = policy();
    const int32_t t = pp->target_bler_pct, span = pp->olla_step_down_q4;
    /* gnb_sched_policy_set() refuses 0 and 100 and above: without a
     * policy there is no target to settle at. */
    if (t <= 0 || t >= 100) return;
    *off += success ? span * t : -(span * (100 - t));
    const int32_t lo = (have_base ? -base : -28) * GNB_OLLA_PER_MCS;
    const int32_t hi = (28 - (have_base ? base : 0)) * GNB_OLLA_PER_MCS;
    if (*off < lo) *off = lo;
    if (*off > hi) *off = hi;
}

/* The whole MCS steps of an offset, rounded down. */
static int olla_steps(int32_t off)
{
    return off >= 0 ? (int)(off / GNB_OLLA_PER_MCS)
                    : -(int)((-off + GNB_OLLA_PER_MCS - 1) / GNB_OLLA_PER_MCS);
}

/* The uplink MCS the measured SNR maps to, before the outer loop: the
 * configured SNR-to-CQI curve, the CQI-to-MCS table, the backoff. */
int ul_snr_mcs(const struct gnb_ue_ctx *u)
{
    /* The SNR curve (gnb_snr_to_cqi, policy: no UE reports a CQI for its
     * uplink) gives a CQI index, read in the CQI table of the uplink's MCS
     * table - Table 5.2.2.1-3 with qam256, whose top is 256QAM - and the MCS
     * is the one of that table at the index's efficiency. */
    const uint8_t t = u->link.ul_mcs_table;
    /* CQI Table 5.2.2.1-3 with the 256QAM MCS table, 5.2.2.1-2 otherwise
     * (the transform-precoding tables reach 64QAM). */
    const int mcs = (int)mac_mcs_from_cqi_tab(t, t == 1u ? 1u : 0u, gnb_snr_to_cqi(u->link.ul_snr_q8)) -
                    (int)policy()->ul_snr_mcs_backoff;
    return mcs < 0 ? 0 : mcs;
}

/* The CQI table the UE reports in (CSI-ReportConfig cqi-Table). */
uint8_t cqi_table(void)
{
    const struct gnb_radio_cfg *r = gnb_radio_cfg_ready() ? gnb_radio_cfg_active() : NULL;
    return r ? r->cqi_table : 0u;
}

/* ---- link adaptation (TS 38.214 5.2.2.1, CQI) --------------------
 *
 * 5.2.2 is a container heading; the text is in 5.2.2.1:
 *   "The CQI indices and their interpretations are given in Table
 *    5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI based on QPSK,
 *    16QAM and 64QAM."
 *
 * So the specification fixes what a CQI index MEANS -- a modulation,
 * code rate and spectral efficiency. It does not fix the gNB's choice
 * of MCS given that index: that is scheduler policy. Ours matches on
 * spectral efficiency, and lives in exactly one place -- see below. */

/* CQI (table 1, wideband) -> a spectral-efficiency-matched MCS (table 1)
 * is mac_mcs_from_cqi(), which DERIVES the answer by comparing Qm x R
 * across TS 38.214 Table 5.2.2.1-2 and Table 5.1.3.1-1. It is not
 * repeated here.
 *
 * A hand-written copy used to live at this point and had drifted: it
 * gave CQI 2 -> MCS 2, but Table 5.2.2.1-2 puts CQI 2 at "QPSK 120",
 * spectral efficiency 0.2344, and Table 5.1.3.1-1 puts that same
 * "2 / 120 / 0.2344" at MCS 0 -- MCS 2 is 0.3770, an efficiency the UE
 * never reported it could decode. Every index from 2 to 12 was one CQI
 * step too aggressive in exactly the same way, so the whole downlink ran
 * above the reported channel and paid for it in HARQ NACKs, which the
 * outer loop then had to claw back. Two copies of one mapping is what
 * let that happen; there is now one. */

void gnb_link_on_cqi(struct gnb_ue_ctx *u, uint8_t cqi) { u->link.cqi = (cqi > 15) ? 15 : cqi; }

void gnb_link_on_cqi_report(struct gnb_ue_ctx *u, uint8_t cqi, uint64_t abs_slot) {
    gnb_link_on_cqi(u, cqi);
    u->link.cqi_report_slot = abs_slot ? abs_slot : 1u;
}

void gnb_link_on_subband_cqi(struct gnb_ue_ctx *u, uint8_t wideband_cqi,
                             const uint8_t *diffs, unsigned n, uint64_t abs_slot)
{
    /* The wideband CQI of the same report carries the link adaptation, as
     * it does without sub-bands; the differentials are what places the
     * block (TS 38.214 5.2.1.4, Table 5.2.2.1-1). */
    gnb_link_on_cqi_report(u, wideband_cqi, abs_slot);
    if (n > GNB_MAX_SUBBANDS) n = GNB_MAX_SUBBANDS;
    for (unsigned i = 0; i < n; i++)
        u->link.sb_cqi[i] = gnb_subband_cqi(wideband_cqi, diffs ? diffs[i] : 0u);
    u->link.sb_n = (uint8_t)n;
}

void gnb_link_on_ri(struct gnb_ue_ctx *u, uint8_t ri)   { u->link.ri = ri; }
void gnb_link_on_cqi2(struct gnb_ue_ctx *u, uint8_t cqi2) { u->link.cqi2 = cqi2; }

uint8_t gnb_link_spread_mcs(uint8_t table, uint8_t mcs_max, uint32_t bytes,
                            uint32_t free_prbs, uint32_t re_per_prb,
                            uint8_t layers, uint32_t *rb_out)
{
    if (rb_out) *rb_out = 0;
    if (bytes == 0 || free_prbs == 0) return mcs_max;
    if (layers == 0u) layers = 1u;
    for (uint8_t m = 0; m <= mcs_max; m++) {
        /* At the layers the block goes out with: TS 38.214 5.1.3.2 counts
         * N_RE x nu, so a spread sized at one layer over-provisions a
         * multi-layer block by the layer count. */
        uint32_t rb = mac_prb_for_bytes_tab(table, m, bytes, re_per_prb, layers);
        if (rb == 0 || rb > free_prbs) continue;   /* does not fit yet */
        if (rb_out) *rb_out = rb;
        return m;                                  /* lowest that fits */
    }
    return mcs_max;
}

static uint8_t dl_mcs_from_cqi(const struct gnb_ue_ctx *u, uint8_t cqi) {
    const uint8_t t = u->link.dl_mcs_table;
    /* The CQI read in the UE's CQI table, the MCS in the table of its next
     * transmission, both by spectral efficiency (mac_mcs_from_cqi_tab). */
    int base = mac_mcs_from_cqi_tab(t, cqi_table(), (uint8_t)(cqi & 0xf));
    int mcs = base + olla_steps(u->link.ol_offset);   /* apply outer loop */
    /* CQI 0 is out-of-range, not an MCS choice. Until CSI arrives use
     * the explicit deployment bootstrap (an index of Table 5.1.3.1-1);
     * never infer DL quality from UL SINR because TS 38.214 clause 5.2
     * makes CSI a UE report. */
    if (cqi == 0) mcs = mac_mcs_translate(0u, t, policy()->dl_initial_mcs);
    if (mcs < 0) mcs = 0;
    /* The rows after the table's last data MCS read "reserved": a
     * modulation order for a retransmission and no rate, so not an MCS
     * link adaptation may select. */
    if (mcs > (int)mac_mcs_data_max(t)) mcs = mac_mcs_data_max(t);
    return (uint8_t)mcs;
}
uint8_t gnb_link_dl_mcs(const struct gnb_ue_ctx *u) { return dl_mcs_from_cqi(u, u->link.cqi); }
uint8_t gnb_link_dl_mcs_cw(const struct gnb_ue_ctx *u, uint8_t cw) {
    /* TS 38.214 5.2.2.1 / TS 38.212 Table 6.3.1.1.2-3: the second
     * block's wideband CQI exists in the report only for RI > 4. */
    return dl_mcs_from_cqi(u, (cw == 1u && u->link.cqi2) ? u->link.cqi2 : u->link.cqi);
}

void gnb_link_on_ul_snr(struct gnb_ue_ctx *u, int16_t snr_q8) {
    u->link.ul_snr_q8 = snr_q8; u->link.ul_snr_valid = 1; u->link.pusch_snr_fresh = 1u;
}

uint8_t gnb_link_ul_mcs(const struct gnb_ue_ctx *u) {
    if (!gnb_sched_policy_ready()) return 0u;
    const struct gnb_sched_policy *p = policy();

    /* With measured UL SINR, map to an MCS via the configured SNR curve
     * then the CQI->MCS table. Before a measurement exists, the explicit
     * bootstrap and configured CRC-evidence promotion policy apply.
     *
     * TS 38.214 5.2.2.1: "The CQI indices and their interpretations are
     * given in Table 5.2.2.1-2 or Table 5.2.2.1-4 for reporting CQI
     * based on QPSK, 16QAM and 64QAM." The index carries a spectral
     * efficiency; the SINR-to-index curve is ours, because the
     * specification leaves CQI selection to the UE and there is no UE
     * CQI report on this path. */
    if (u->link.ul_snr_valid) {
        /* Corrected by the uplink outer loop, within MCS 0..28 (TS 38.214
         * Table 5.1.3.1-1: 29..31 carry no code rate). */
        int mcs = ul_snr_mcs(u) + olla_steps(u->link.ul_ol_offset);
        if (mcs < 0) mcs = 0;
        if (mcs > (int)mac_mcs_data_max(u->link.ul_mcs_table)) mcs = mac_mcs_data_max(u->link.ul_mcs_table);
        return (uint8_t)mcs;
    }
    /* The bootstrap and the promotion are indexes of Table 5.1.3.1-1. */
    int mcs = p->ul_initial_mcs;
    if (u->link.ul_ok >= p->ul_crc_promote_min_ok &&
        (uint64_t)u->link.ul_crc_fail * 100u <
            (uint64_t)u->link.ul_ok * p->ul_crc_promote_max_fail_pct)
        mcs = p->ul_crc_promote_mcs;
    return mac_mcs_translate(0u, u->link.ul_mcs_table, (uint8_t)mcs);
}
