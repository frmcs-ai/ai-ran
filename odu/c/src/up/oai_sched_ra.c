/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched_ra.c - the random access channels of the oai-pnf slot
 * builder: PRACH, Msg2 / RAR, the Msg3 PUSCH and Msg4. See
 * oai_sched.h.
 */
#include "oai_sched.h"
#include "oai_sched_internal.h"
#include "sched/gnb_prbgrid.h"
#include "sched/gnb_slotmap.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "nfapi/nfapi_pdu.h"
#include "nfapi/nfapi_dci.h"
#include "mac/mac_prach_cfg.h"
#include "mac/mac_tbs.h"
#include "mac/mac_msg3_time.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_ue_sched.h"

#include <errno.h>
#include <string.h>

/* Msg3, initial and retransmitted.
 * SPEC[TS 38.214 6.1.4.2]: "For Msg3 or MsgA PUSCH PRB transmission the Noh is always set to 0." */
static uint32_t oai_msg3_re_per_prb(const struct gnb_radio_cfg *r)
{
    return mac_re_per_prb(r->ul_data_num_symbols, mac_dmrs_symbols(r->ul_data_dmrs_symb_pos), 0u);
}

/* TS 38.214 5.1.3.2 applies the DCI 1_0 RA-RNTI scaling to Ninfo before
 * the normal TBS rounding. The local mac_tbs module transcribes the
 * three defined scaling codepoints; codepoint 3 is rejected at config
 * install. */
static uint32_t oai_rar_tbs(uint8_t mcs, uint16_t rb_size,
                            uint32_t re_per_prb, uint8_t layers,
                            uint8_t scaling)
{
    const uint32_t re = re_per_prb > 156u ? 156u : re_per_prb;
    const uint32_t rate = oai_mcs_r2048(0u, mcs);
    const uint8_t qm = oai_mcs_qm(0u, mcs);
    uint64_t ninfo = ((uint64_t)re * rb_size * rate * qm * layers) >> 11;
    ninfo = mac_tbs_scale_ninfo(ninfo, scaling);
    return ninfo ? mac_tbs_bits_from_ninfo(ninfo, rate) / 8u : 0u;
}

/* -- PRACH ------------------------------------------------------------ */

int oai_sched_add_prach(const struct gnb_cell_params *c, uint8_t first_occasion,
                        struct oai_p7_msg *ul_tti)
{
    if (!c || !ul_tti) return -EINVAL;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_prach_pdu p;
    memset(&p, 0, sizeof(p));
    p.phys_cell_id = c->phys_cell_id;
    /* Everything below comes from the configured
     * prach-ConfigurationIndex (TS 38.211 Table 6.3.3.2-3), not from
     * constants: the same index is forwarded to the PHY in
     * CONFIG.request, so a hardcoded occasion count or starting symbol
     * silently disagrees with it the moment the cell is reconfigured. */
    const struct mac_prach_cfg *pc = mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
    const int fmt = mac_prach_nfapi_format(pc->format);
    if (fmt < 0) return -ENOTSUP;      /* peer cannot receive this format */
    /* The slot's valid occasions, from the first (TS 38.211 6.3.3.2: the
     * occasion n starts l0 + n N_dur). */
    if (first_occasion >= mac_prach_occasions(pc)) return -EINVAL;
    p.num_prach_ocas = (uint8_t)(mac_prach_occasions(pc) - first_occasion);
    p.prach_format = (uint8_t)fmt;
    p.num_ra = 0;                      /* msg1-FDM index of this occasion */
    p.prach_start_symbol = (uint8_t)(pc->start_symbol + first_occasion * pc->duration);
    /* N_CS from TS 38.211 Table 6.3.3.1-7 for the configured
     * zeroCorrelationZoneConfig. */
    p.num_cs = gnb_cell_prach_num_cs(c);
    int n = nfapi_prach_pdu_encode(&p, /*prg_size=*/12, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(ul_tti, 0, body, (uint32_t)n) != 0) return -ENOSPC;
    return 0;
}

int oai_sched_build_prach(const struct gnb_cell_params *c,
                          uint16_t sfn, uint16_t slot,
                          struct oai_p7_msg *ul_tti)
{
    if (!c || !ul_tti) return -EINVAL;
    oai_p7_ul_tti_begin(ul_tti, sfn, slot);
    int rc = oai_sched_add_prach(c, 0u, ul_tti);
    if (rc != 0) return rc;
    oai_p7_finish(ul_tti);
    return 0;
}

/* -- Msg2 / RAR --------------------------------------------------------- */

/* The Msg3 allocation the RAR grant advertises.
 *
 * The UE decodes this from the RAR and transmits accordingly, so the
 * PUSCH reception the gNB arms must be the SAME allocation -- not a
 * second constant that happens to match. The scheduler policy is the
 * single configured source for both sides of that contract; absence is
 * an error, never permission to synthesize a reference-cell grant. */
static int msg3_policy(struct gnb_msg3_grant *out)
{
    if (!out || !gnb_sched_policy_ready()) return -ENODATA;
    struct gnb_sched_policy policy;
    gnb_sched_policy_get(&policy);
    if (policy.msg3_rb_size == 0u || policy.msg3_mcs >= GNB_MSG3_MCS_INDEXES) return -EINVAL;
    *out = (struct gnb_msg3_grant){
        .rb_start = policy.msg3_rb_start,
        .rb_size = policy.msg3_rb_size,
        .mcs = policy.msg3_mcs,
        .rar_tpc = policy.msg3_rar_tpc,
    };
    return 0;
}

const struct gnb_msg3_grant *oai_sched_msg3_grant(void)
{
    static _Thread_local struct gnb_msg3_grant grant;
    if (msg3_policy(&grant) != 0) return NULL;
    return &grant;
}

/* The packed uplink grant a RAR subPDU carries for one UE's Msg3.
 * Exposed so the RA path can give each answered UE its OWN PRBs while
 * the MCS, time-domain row and TPC stay defined in one place. */
int oai_sched_msg3_row(const struct gnb_cell_params *c, uint16_t rar_slot,
                       uint8_t *row, uint8_t *k2)
{
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!c || !radio) return -1;
    const uint8_t delta = mac_msg3_delta(c->scs_common);
    if (delta == 0u) return -1;
    /* ... and 2^mu K_offset,cell later on a non-terrestrial cell (TS 38.213 8.3). */
    const unsigned koff = (unsigned)c->ntn_koffset_cell << c->scs_common;
    return gnb_slot_pick_pusch_row(c, radio->pusch_tda_k2,
                                   radio->pusch_tda_count, rar_slot, (uint16_t)(delta + koff),
                                   row, k2) < 0 ? -1 : 0;
}

/* The RAR UL grant's frequency field (TS 38.213 Table 8.2-1: 14 bits on
 * this cell, mac_rar.h) for a Msg3 on `size` RBs from `start` of an
 * initial UL BWP of n RBs, as the UE reads it (8.3). Up to 180 RBs the UE
 * truncates the field to its F = ceil(log2(n(n+1)/2)) LSBs, which hold
 * any RIV; above, it inserts F - 14 zero bits after the N_UL,hop bits
 * (none: Msg3 does not hop, gnb_radio_cfg.c), so only a RIV below 2^14
 * reaches the UE unchanged.
 * SPEC[TS 38.213 8.3]: "truncate the frequency domain resource assignment field to its"
 * SPEC[TS 38.213 8.3]: "14 most significant bits, otherwise; with value set to '0' after the"
 * 0 with *field (may be NULL), -ERANGE when the field cannot carry it. */
#define RAR_GRANT_FREQ_BITS         14u
#define MSG3_FDRA_TRUNCATE_MAX_RBS  180u
int oai_sched_msg3_fdra(uint16_t n, uint16_t start, uint16_t size, uint16_t *field)
{
    if (size == 0u || (uint32_t)start + size > n) return -EINVAL;
    const uint16_t riv = nfapi_dci_riv(n, start, size);
    if (n > MSG3_FDRA_TRUNCATE_MAX_RBS && riv >= (1u << RAR_GRANT_FREQ_BITS)) return -ERANGE;
    if (field) *field = riv;
    return 0;
}

int oai_sched_msg3_ul_grant(const struct gnb_cell_params *c,
                            uint16_t rb_start, uint16_t rb_size,
                            uint8_t time_res, struct plan_rar_grant *g)
{
    struct gnb_msg3_grant msg3;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!g || !radio || msg3_policy(&msg3) != 0 || rb_size == 0u ||
        (uint32_t)rb_start + rb_size > c->ul_grid_size ||
        time_res >= radio->pusch_tda_count)
        return -EINVAL;
    memset(g, 0, sizeof(*g));
    g->freq_hop = radio->msg3_frequency_hopping;
    if (oai_sched_msg3_fdra(c->ul_grid_size, rb_start, rb_size, &g->riv) != 0) return -ERANGE;
    g->time_res = time_res;
    g->mcs = msg3.mcs;
    g->tpc = msg3.rar_tpc;
    g->csi_req = radio->msg3_csi_request;
    return 0;
}

/* Build ONE DL_TTI for a slot answering `ng` random access occasions,
 * plus the RAR transport blocks to go with it.
 *
 * The PDCCH is a single PDU carrying one DCI per RA-RNTI at distinct
 * CCEs; the PDSCHs are separate PDUs on distinct PRBs. Both live in one
 * DL_TTI.request because the peer keeps one per slot -- emitting a
 * message per occasion is what made all but the last disappear.
 *
 * Returns 0 on success and fills `tx_len` with a TX_Data.request body
 * carrying one RAR per occasion. */
int oai_sched_add_rar_slot(const struct gnb_cell_params *c,
                           uint16_t sfn, uint16_t slot,
                           const struct oai_rar_occasion *occ, unsigned ng,
                           struct oai_p7_msg *dl_tti, const uint8_t *cces, unsigned ncce,
                           uint16_t pdu_base, struct oai_dl_tb *tbs,
                           unsigned *n_built)
{
    if (!c || !dl_tti || !tbs || !n_built || !occ || ng == 0u || !cces) return -EINVAL;
    *n_built = 0;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(0);
    if (!radio || layers == 0u) return -ENODATA;
    /* The row the DCI names (TS 38.214 5.1.2.1): its symbols carry the
     * block, so they size it and are the ones the map reserves. */
    struct gnb_pdsch_row ra_row;
    if (gnb_radio_list_row(radio, radio->rar_time_domain_assignment, &ra_row) != 0) return -EINVAL;
    const uint32_t re_per_prb = oai_row_re_per_prb_common(&ra_row);
    /* One candidate per RA-RNTI: the plan handed the slot's free ones. */
    if (ncce == 0u) return -ENOSPC;
    if (ng > ncce) ng = ncce;
    if (ng > OAI_RAR_MAX_PER_SLOT) ng = OAI_RAR_MAX_PER_SLOT;

    uint8_t  rar[OAI_RAR_MAX_PER_SLOT][1 + 8 * 64];
    uint32_t rar_len[OAI_RAR_MAX_PER_SLOT];
    uint16_t rnti[OAI_RAR_MAX_PER_SLOT];
    uint8_t  dci[OAI_RAR_MAX_PER_SLOT][8];
    uint16_t rb_start[OAI_RAR_MAX_PER_SLOT], rb_size[OAI_RAR_MAX_PER_SLOT];
    uint32_t tb_bits[OAI_RAR_MAX_PER_SLOT];

    /* Lay the PDSCHs out end to end: two RARs on the same PRBs destroy
     * each other exactly as two Msg3s would. */
    uint16_t rb_next = radio->rar_rb_start;
    for (unsigned g = 0; g < ng; g++) {
        const uint32_t need = g_mac->rar_pdu_len(g_mac->user, occ[g].n);
        uint16_t sz = radio->rar_rb_step;
        uint32_t t = oai_rar_tbs(radio->rar_mcs, sz, re_per_prb,
                                 layers, radio->rar_tb_scaling);
        while (t < need && sz < radio->rar_max_rb_size &&
               (uint32_t)rb_next + sz + radio->rar_rb_step <=
                   c->coreset0_bwp_size) {
            sz = (uint16_t)(sz + radio->rar_rb_step);
            t = oai_rar_tbs(radio->rar_mcs, sz, re_per_prb,
                            layers, radio->rar_tb_scaling);
        }
        if (t < need) return -ENOSPC;
        if ((uint32_t)rb_next + sz > c->coreset0_bwp_size) {
            ng = g;
            break;
        }
        rnti[g] = occ[g].ra_rnti;
        rb_start[g] = rb_next; rb_size[g] = sz; tb_bits[g] = t;
        if (oai_dl_prb_reserve(c, sfn, slot, (uint16_t)(c->coreset0_bwp_start + rb_next), sz,
                               gnb_sym_mask(ra_row.start_symbol, ra_row.num_symbols), "RAR") != 0)
            return -EBUSY;
        rb_next = (uint16_t)(rb_next + sz);

        int rl = g_mac->rar_pdu(g_mac->user, occ[g].bi, occ[g].e, occ[g].n, t,
                                rar[g], sizeof(rar[g]));
        if (rl <= 0) return -EIO;
        rar_len[g] = (uint32_t)rl;

        uint8_t fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
        uint16_t riv = nfapi_dci_riv(c->coreset0_bwp_size, rb_start[g], sz);
        memset(dci[g], 0, sizeof(dci[g]));
        if (nfapi_dci_1_0_ra(
                riv, radio->rar_time_domain_assignment, /*vrb*/0,
                radio->rar_mcs, radio->rar_tb_scaling, /*reserved*/0,
                fsize, radio->common_dci_payload_bits, dci[g]) < 0)
            return -EIO;
    }
    if (ng == 0u) return -ENOSPC;

    uint8_t body[NFAPI_PDU_MAX_BYTES];
    int nb = dl_pdcch_coreset0_n(c, rnti, ng, cces, (const uint8_t (*)[8])dci,
                                 body, sizeof(body));
    if (nb <= 0) return nb < 0 ? nb : -EIO;
    if (oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)nb) != 0) return -ENOSPC;
    for (unsigned g = 0; g < ng; g++) {
        if (rar_len[g] > tbs[g].cap) return -E2BIG;
        nb = dl_pdsch_ra(c, rnti[g], (uint16_t)(pdu_base + g), rb_start[g],
                         rb_size[g], tb_bits[g], radio->rar_mcs, 0, &ra_row,
                         body, sizeof(body));
        if (nb <= 0) return -EIO;
        if (oai_p7_add_pdu(dl_tti, 1, body, (uint32_t)nb) != 0) return -ENOSPC;
        memcpy(tbs[g].buf, rar[g], rar_len[g]);
        tbs[g].len = rar_len[g];
    }
    *n_built = ng;
    return 0;
}

int oai_sched_build_rar(const struct gnb_cell_params *c,
                        uint16_t sfn, uint16_t slot,
                        uint16_t ra_rnti, uint8_t preamble_index,
                        uint16_t timing_adv, uint16_t tc_rnti,
                        struct oai_p7_msg *dl_tti,
                        uint8_t *tx_out, uint32_t tx_cap, uint32_t *tx_len, uint8_t bi)
{
    if (!c || !dl_tti || !tx_out || !tx_len) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(0);
    if (!radio || layers == 0u) return -ENODATA;
    /* The row the DCI names (TS 38.214 5.1.2.1): its symbols carry the
     * block, so they size it and are the ones the map reserves. */
    struct gnb_pdsch_row ra_row;
    if (gnb_radio_list_row(radio, radio->rar_time_domain_assignment, &ra_row) != 0) return -EINVAL;
    const uint32_t re_per_prb = oai_row_re_per_prb_common(&ra_row);
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    int n;
    const uint16_t rar_rb_start = radio->rar_rb_start;
    const uint32_t need = g_mac->rar_pdu_len(g_mac->user, 1u);
    uint16_t rar_rb_size = radio->rar_rb_step;
    uint32_t rar_tbs = oai_rar_tbs(
        radio->rar_mcs, rar_rb_size, re_per_prb, layers,
        radio->rar_tb_scaling);
    while (rar_tbs < need &&
           (uint32_t)rar_rb_size + radio->rar_rb_step <=
               radio->rar_max_rb_size &&
           (uint32_t)rar_rb_start + rar_rb_size + radio->rar_rb_step <=
               c->coreset0_bwp_size) {
        rar_rb_size = (uint16_t)(rar_rb_size + radio->rar_rb_step);
        rar_tbs = oai_rar_tbs(radio->rar_mcs, rar_rb_size, re_per_prb,
                              layers, radio->rar_tb_scaling);
    }
    if (rar_tbs < need) return -ENOSPC;
    if (oai_dl_prb_reserve(c, sfn, slot, (uint16_t)(c->coreset0_bwp_start + rar_rb_start), rar_rb_size,
                           gnb_sym_mask(ra_row.start_symbol, ra_row.num_symbols), "RAR") != 0)
        return -EBUSY;

    oai_p7_dl_tti_begin(dl_tti, sfn, slot);

    /* PDCCH: DCI 1_0 scrambled by RA-RNTI. TS 38.212 §7.3.1.2.1: "DCI
     * format 1_0 is used for the scheduling of PDSCH in one DL cell."
     * Its first field is fixed -- "Identifier for DCI formats - 1 bits
     * - The value of this bit field is always set to 1, indicating a DL
     * DCI format". */
    uint8_t fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
    uint16_t riv  = nfapi_dci_riv(c->coreset0_bwp_size, rar_rb_start, rar_rb_size);
    uint8_t dci[8]; memset(dci, 0, sizeof(dci));
    if (nfapi_dci_1_0_ra(
            riv, radio->rar_time_domain_assignment, /*vrb*/0,
            radio->rar_mcs, radio->rar_tb_scaling, /*reserved*/0,
            fsize, radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    n = dl_pdcch_coreset0_cce(c, ra_rnti, dci, radio->common_pdcch_first_cce_index, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) != 0) return -ENOSPC;

    /* PDSCH carrying the RAR MAC PDU. */
    n = dl_pdsch_ra(c, ra_rnti, 0, rar_rb_start, rar_rb_size,
                    rar_tbs, radio->rar_mcs, 0, &ra_row, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(dl_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;
    oai_p7_finish(dl_tti);

    /* RAR MAC PDU: BI + RAR(RAPID, TA, Msg3 grant, TC-RNTI) + padding. */
    struct gnb_msg3_grant msg3;
    uint8_t msg3_row = 0;
    if (msg3_policy(&msg3) != 0 ||
        (uint32_t)msg3.rb_start + msg3.rb_size > c->ul_grid_size ||
        oai_sched_msg3_row(c, slot, &msg3_row, NULL) != 0)
        return -EINVAL;
    /* This RAR is the source of the Msg3 allocation. The configured
     * grant is also used below when arming reception. */
    struct plan_rar_entry re = { .rapid = preamble_index, .timing_adv = timing_adv, .tc_rnti = tc_rnti };
    if (oai_sched_msg3_ul_grant(c, msg3.rb_start, msg3.rb_size, msg3_row, &re.grant) != 0) return -EINVAL;
    uint8_t rar[64];
    /* Backoff Indicator: measured contention, not a constant. This is
     * the only lever the gNB has to slow a UE down after a failed
     * attempt. TS 38.321 5.1.4 is where the UE reads it: "Once the
     * Random Access Preamble is transmitted and regardless of the
     * possible occurrence of a measurement gap, the MAC entity shall"
     * start ra-ResponseWindow and monitor for the RAR
     * -- and sending 0 forever means a
     * contended cell cannot shed load. */
    int rl = g_mac->rar_pdu(g_mac->user, bi, &re, 1u, rar_tbs, rar, sizeof(rar));
    if (rl <= 0) return -EIO;
    *tx_len = oai_p7_tx_data(sfn, slot, 0, rar, (uint32_t)rl, tx_out, tx_cap);
    return *tx_len ? 0 : -ENOSPC;
}

/* -- Msg3 PUSCH ---------------------------------------------------------- */

int oai_sched_build_msg3_pusch(const struct gnb_cell_params *c,
                               uint16_t sfn, uint16_t slot, uint16_t tc_rnti,
                               struct oai_p7_msg *ul_tti)
{
    if (!c || !ul_tti) return -EINVAL;
    oai_p7_ul_tti_begin(ul_tti, sfn, slot);
    const struct gnb_msg3_grant *msg3 = oai_sched_msg3_grant();
    if (!msg3) return -ENODATA;
    int rc = oai_sched_add_msg3_pusch_at(c, tc_rnti, msg3->rb_start,
                                         msg3->rb_size, ul_tti);
    if (rc != 0) return rc;
    oai_p7_finish(ul_tti);
    return 0;
}

int oai_sched_add_msg3_pusch_at(const struct gnb_cell_params *c,
                                uint16_t tc_rnti, uint16_t rb_start,
                                uint16_t rb_size, struct oai_p7_msg *ul_tti)
{
    if (!c || !ul_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(1);
    if (!radio || layers == 0u) return -ENODATA;
    const uint32_t re_per_prb = oai_msg3_re_per_prb(radio);
    struct gnb_msg3_grant msg3;
    if (msg3_policy(&msg3) != 0) return -ENODATA;
    if (rb_size == 0u || (uint32_t)rb_start + rb_size > c->ul_grid_size) return -ERANGE;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_pusch_pdu p;
    memset(&p, 0, sizeof(p));
    p.resource_alloc = 1u;
    p.rnti = tc_rnti;
    p.bwp_size = c->ul_grid_size;
    p.bwp_start = 0;
    p.scs = c->scs_common;
    /* SCF 222.10.00 PUSCH targetCodeRate is per 1024 coded bits
     * "expressed in 0.1 bit units", hence the FAPI x10 scaling. */
    const int tp = oai_ul_tp(radio, 0);
    const uint8_t tbl = oai_ul_mcs_table(radio, 0, tp, 0);
    p.target_code_rate = 5u * oai_mcs_r2048(tbl, msg3.mcs);
    p.qam_mod_order = oai_mcs_qm(tbl, msg3.mcs);
    p.mcs_index = msg3.mcs;
    p.mcs_table = tp ? 3u : 0u;          /* SCF mcsTable: 3 = Table 6.1.4.1-1 */
    p.transform_precoding = radio->ul_transform_precoding;
    /* SPEC[TS 38.214 6.2.3.2]: "The UE shall assume no PT-RS is present when the"
     * ... "or if the RNTI equals TC-RNTI": a Msg3 carries none. */
    if (tp) oai_pusch_dfts(c, &p, radio, /*ptrs_ue*/0u, rb_size);
    /* PUSCH data + UL DMRS scrambling default to the PCI (TS 38.211). */
    p.data_scrambling_id = c->phys_cell_id;
    p.ul_dmrs_scrambling_id = c->phys_cell_id;
    p.nr_of_layers = layers;
    p.ul_dmrs_symb_pos = radio->ul_data_dmrs_symb_pos;
    p.num_dmrs_cdm_grps_no_data = radio->ul_data_num_dmrs_cdm_groups;
    p.dmrs_ports = 0x0001;
    p.rb_start = rb_start;
    p.rb_size = rb_size;
    p.start_symbol_index = radio->ul_data_start_symbol;
    p.nr_of_symbols = radio->ul_data_num_symbols;
    p.pdu_bit_map |= 0x1u;                      /* puschData only: Msg3 carries no UCI */
    p.rv_index = 0;
    p.harq_process_id = 0;
    p.new_data_indicator = 1;
    p.tb_size = mac_tbs_std(tbl, msg3.mcs, rb_size,
                                 re_per_prb, layers);
    /* The code rate of the table the block is sized on (TS 38.212 6.2.2). */
    p.ldpc_base_graph = oai_ldpc_base_graph(p.tb_size, tbl, p.mcs_index);
    p.tb_size_lbrm_bytes = 0;
    int n = nfapi_pusch_pdu_encode(&p, /*prg_size=*/c->ul_grid_size, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(ul_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;
    return 0;
}

/* -- Msg4 ------------------------------------------------------------------ */

int oai_sched_add_msg4(const struct gnb_cell_params *c,
                       uint16_t sfn, uint16_t slot, uint16_t tc_rnti,
                       const uint8_t crid[6],
                       const uint8_t *rrc_setup, uint32_t rrc_len, uint8_t k1,
                       struct oai_p7_msg *dl_tti, uint8_t cce,
                       uint16_t pdu_index, struct oai_dl_tb *tb)
{
    if (!c || !dl_tti || !crid || !rrc_setup || !tb) return -EINVAL;
    tb->len = 0;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(0);
    if (!radio || layers == 0u) return -ENODATA;
    /* The row the DCI names (TS 38.214 5.1.2.1): its symbols carry the
     * block, so they size it and are the ones the map reserves. */
    struct gnb_pdsch_row ra_row;
    if (gnb_radio_list_row(radio, radio->msg4_time_domain_assignment, &ra_row) != 0) return -EINVAL;
    const uint32_t re_per_prb = oai_row_re_per_prb_common(&ra_row);
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    int n;
    /* Size the PDSCH to the DL-SCH MAC PDU: CR-CE (1+6) + RRC subheader
     * (2) + RRCSetup, rounded up to a TBS via the smallest PRB count.
     * TS 38.214 5.1.2.2.2: for a PDSCH scheduled by DCI format 1_0 in a
     * common search space "the RB numbering starts from the lowest RB of
     * the CORESET" and N_RB^BWP is the CORESET 0 size, so the whole
     * transport block has to fit inside CORESET#0's RBs; Msg4 rides CCCH
     * (RLC TM, TS 38.322 5.1.1) and cannot be segmented. The configured
     * msg4_mcs is the floor: the first MCS of TS 38.214 Table 5.1.3.1-1
     * from that floor up to the signalling ceiling (srb_max_mcs) whose
     * transport block fits the CORESET#0 RBs carries it; with a 24-RB
     * CORESET#0 and a 152-byte RRCSetup, MCS 0 needs about twice the
     * RBs. */
    struct gnb_sched_policy policy;
    if (!gnb_sched_policy_ready()) return -ENODATA;
    gnb_sched_policy_get(&policy);
    const uint32_t need = 7u + 2u + rrc_len;
    const uint32_t rb_room = (uint32_t)c->coreset0_bwp_size -
        (radio->dl_data_rb_start < c->coreset0_bwp_size ? radio->dl_data_rb_start : c->coreset0_bwp_size);
    uint8_t mcs = radio->msg4_mcs;
    uint32_t rb_size = 0;
    for (; mcs <= policy.srb_max_mcs; mcs++) {
        rb_size = mac_prb_for_bytes_std(mcs, need, re_per_prb, layers);
        if (rb_size != 0 && rb_size <= rb_room) break;
        rb_size = 0;
    }
    if (rb_size == 0) return -E2BIG;
    /* The first run of rb_size free RBs of CORESET#0's window from the
     * configured data start (another Msg4 of the slot, a semi-persistent
     * occasion there hold theirs); the configured start when the slot's
     * map is not bound. */
    const uint16_t msym = gnb_sym_mask(ra_row.start_symbol, ra_row.num_symbols);
    uint16_t rb0 = radio->dl_data_rb_start;
    {   const struct gnb_prb_grid *g = dl_grid_for(c, sfn, slot);
        if (g) {
            while ((uint32_t)rb0 + rb_size <= c->coreset0_bwp_size &&
                   !gnb_prb_grid_is_free_sym(g, (uint16_t)(c->coreset0_bwp_start + rb0), (uint16_t)rb_size, msym))
                rb0++;
            if ((uint32_t)rb0 + rb_size > c->coreset0_bwp_size) rb0 = radio->dl_data_rb_start;
        } }
    if (oai_dl_prb_reserve(c, sfn, slot, (uint16_t)(c->coreset0_bwp_start + rb0),
                           (uint16_t)rb_size, msym, "Msg4") != 0) return -EBUSY;
    tb->rb_start = rb0; tb->rb_size = (uint16_t)rb_size;
    uint32_t tbs = mac_tbs_std_mcs1(mcs, rb_size, re_per_prb, layers);

    /* PDCCH: DCI 1_0 scrambled by TC-RNTI. Msg4 is a new transmission on
     * HARQ 0 and DAI 0; TPC, PUCCH resource indicator and k1 are the
     * configured msg4_* values. */
    uint8_t fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
    uint16_t riv = nfapi_dci_riv(c->coreset0_bwp_size, rb0, (uint16_t)rb_size);
    uint8_t dci[8]; memset(dci, 0, sizeof(dci));
    if (nfapi_dci_1_0_tc(
            riv, radio->msg4_time_domain_assignment, /*vrb*/0,
            mcs, /*ndi*/0, /*rv*/0, /*harq*/0, /*dai*/0,
            radio->msg4_tpc, radio->msg4_pucch_resource_indicator,
            (uint8_t)(k1 - 1u), fsize,
            radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    n = dl_pdcch_coreset0_cce(c, tc_rnti, dci, cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    if (oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) != 0) return -ENOSPC;

    n = dl_pdsch_ra(c, tc_rnti, pdu_index, rb0,
                    (uint16_t)rb_size, tbs, mcs, 0, &ra_row,
                    body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(dl_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;

    /* DL-SCH MAC PDU: [CR-CE][RRCSetup on CCCH LCID 0][padding to TBS]. */
    uint32_t mac_len = 0;
    if (g_mac->msg4_pdu(g_mac->user, crid, rrc_setup, rrc_len, tbs, tb->buf, tb->cap, &mac_len) != 0) return -EIO;
    tb->len = mac_len;
    return 0;
}

int oai_sched_build_msg4(const struct gnb_cell_params *c,
                         uint16_t sfn, uint16_t slot, uint16_t tc_rnti,
                         const uint8_t crid[6],
                         const uint8_t *rrc_setup, uint32_t rrc_len, uint8_t k1,
                         struct oai_p7_msg *dl_tti,
                         uint8_t *tx_out, uint32_t tx_cap, uint32_t *tx_len)
{
    if (!c || !dl_tti || !crid || !rrc_setup || !tx_out || !tx_len) return -EINVAL;
    uint8_t mac[512];
    struct oai_dl_tb tb = { mac, sizeof(mac), 0, 0, 0 };
    oai_p7_dl_tti_begin(dl_tti, sfn, slot);
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    const int rc = oai_sched_add_msg4(c, sfn, slot, tc_rnti, crid, rrc_setup, rrc_len, k1,
                                      dl_tti, radio->common_pdcch_first_cce_index, 0u, &tb);
    if (rc != 0) return rc;
    oai_p7_finish(dl_tti);
    *tx_len = oai_p7_tx_data(sfn, slot, 0, mac, tb.len, tx_out, tx_cap);
    return *tx_len ? 0 : -ENOSPC;
}
