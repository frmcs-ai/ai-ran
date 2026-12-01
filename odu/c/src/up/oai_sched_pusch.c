/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched_pusch.c - the uplink of the oai-pnf slot builder: the
 * DCI 0_0 / 0_1 grants, the configured-grant DCI and the PUSCH
 * reception they arm. See oai_sched.h.
 */
#include "oai_sched.h"
#include "oai_sched_internal.h"
#include "sched/gnb_slotmap.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "nfapi/nfapi_pdu.h"
#include "nfapi/nfapi_dci.h"
#include "mac/mac_sched.h"
#include "mac/mac_tbs.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_rbg.h"
#include "sched/gnb_ue_sched.h"
#include "sched/gnb_ptrs.h"

#include <errno.h>
#include <string.h>

static uint32_t oai_ul_re_per_prb(const struct gnb_radio_cfg *r)
{
    return mac_re_per_prb(r->ul_data_num_symbols,
                          mac_dmrs_symbols(r->ul_data_dmrs_symb_pos),
                          r->ul_data_x_overhead);
}

int oai_sched_add_ul_dci_01(const struct gnb_cell_params *c, struct oai_p7_msg *msg, const struct oai_ul_grant *g)
{
    if (!c || !msg || !g || g->rb_size == 0) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || radio->dci01_bits == 0u) return -ENODATA;
    if (g->bwp_idx && !c->ul_bwp2_size) return -EINVAL;
    if (g->switching && radio->dci01_bwp_bits == 0u) return -EINVAL;
    if ((uint32_t)g->rb_start + g->rb_size > gnb_cell_ul_bwp_size_of(c, g->bwp_idx)) return -ERANGE;
    if (g->time_res >= radio->pusch_tda_count) return -ERANGE;
    if (radio->dci01_dai_bits < 8u && g->dai >= (1u << radio->dci01_dai_bits)) return -ERANGE;
    /* The precoding field indexes Table 7.3.1.1.2-5 (one layer, TPMI
     * from the SRS measurement); the SRS request field is Table
     * 7.3.1.1.2-24 (the aperiodic set's trigger state, or 0). */
    if (radio->dci01_prec_bits < 8u && g->precoding >= (1u << radio->dci01_prec_bits)) return -ERANGE;
    if (g->srs_request > 3u) return -ERANGE;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    /* The frequency domain resource assignment in the form and width
     * PUSCH-Config's resourceAllocation gives (TS 38.212 7.3.1.1.2). */
    const uint8_t fsize = gnb_dci_fdra_bits(gnb_cell_ul_bwp_size_of(c, g->bwp_idx), gnb_cell_ul_bwp_start_of(c, g->bwp_idx),
                                            radio->pusch_resource_allocation, radio->pusch_rbg_size);
    const int64_t freq = gnb_dci_fdra_value(gnb_cell_ul_bwp_size_of(c, g->bwp_idx), gnb_cell_ul_bwp_start_of(c, g->bwp_idx),
                                            radio->pusch_resource_allocation, radio->pusch_rbg_size,
                                            g->ra_type0, g->rbg_bitmap, g->rb_start, g->rb_size);
    if (freq < 0 || fsize == 0u) return -EINVAL;
    const uint32_t riv = (uint32_t)freq;
    /* Antenna ports: the row of TS 38.212 Tables 7.3.1.1.2-8..-11 for the
     * rank (gnb_ul_antenna_ports), two CDM groups without data -- the
     * shape the PUSCH TBS is computed with.
     * 1st DAI: the caller's field (TS 38.213 Table 9.1.3-2: the PDSCHs
     * acknowledged in the PUSCH slot; all ones = T-DAI,UL 4, with which
     * a UE that received no such PDCCH multiplexes no HARQ-ACK in the
     * PUSCH, 9.1.3.2). */
    uint8_t dci[8]; memset(dci, 0, sizeof(dci));
    /* The bandwidth part indicator names the part this grant is for
     * (TS 38.212 7.3.1.1.2: "the ascending order of the higher layer
     * parameter BWP-Id"); a cell with one part carries no such field. */
    const uint8_t bwp_ind = radio->dci01_bwp_bits ? gnb_cell_ul_bwp_id_of(c, g->bwp_idx) : 0u;
    if (radio->dci01_bwp_bits && bwp_ind >= (1u << radio->dci01_bwp_bits)) return -ERANGE;
    if (nfapi_dci_0_1(bwp_ind, riv, g->time_res, /*fh*/0, g->mcs, g->ndi, g->rv, g->harq_pid,
                      g->dai, g->tpc,
                      /*sri*/0, g->precoding, g->antenna_ports, g->srs_request,
                      /*csi_request*/0,
                      /* PTRS-DMRS association (TS 38.212 Tables 7.3.1.1.2-25
                       * and 7.3.1.1.2-26): with one PT-RS port, value 0 is
                       * "1st scheduled DMRS port"; with two, the most
                       * significant bit names the DM-RS port sharing PT-RS
                       * port 0 and the least significant the one sharing
                       * port 1, and one layer each makes both the first of
                       * their group - so the field is zero either way. */
                      /*ptrs_dmrs*/0u,
                      /*dmrs_seq_init*/0, /*ulsch*/1,
                      radio->dci01_bwp_bits, fsize, radio->dci01_tda_bits, radio->dci01_fh_bits,
                      radio->dci_harq_bits, radio->dci01_dai_bits, radio->dci01_sri_bits, radio->dci01_prec_bits,
                      radio->dci01_ap_bits, radio->dci01_csi_bits, radio->dci01_ptrs_dmrs_bits,
                      radio->dci01_dmrs_bits, radio->dci01_bits, dci) < 0)
        return -EIO;
    int n = dl_pdcch_coreset1_cce(c, g->rnti, dci, radio->dci01_bits, g->cce, g->L, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    if (oai_p7_add_pdu(msg, 0, body, (uint32_t)n) != 0) return -ENOSPC;
    return 0;
}

/* -- connected mode --------------------------------------------------- */

int oai_sched_build_ul_grant(const struct gnb_cell_params *c,
                             uint16_t dci_sfn, uint16_t dci_slot,
                             uint16_t pusch_sfn, uint16_t pusch_slot,
                             uint16_t c_rnti, uint16_t rb_size,
                             uint8_t harq_pid, uint8_t ndi, uint8_t tpc,
                             struct oai_p7_msg *ul_dci,
                             struct oai_p7_msg *ul_tti)
{
    if (!c || !ul_dci || !ul_tti || rb_size == 0) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    struct gnb_sched_policy policy;
    if (!radio || !gnb_sched_policy_ready()) return -ENODATA;
    gnb_sched_policy_get(&policy);
    if ((uint32_t)radio->ul_data_rb_start + rb_size > c->ul_grid_size)
        return -ERANGE;
    /* The row the DCI names is the first of the broadcast ladder that
     * reaches an UL slot from dci_slot; the PUSCH slot the caller arms
     * must be that row's slot or the UE transmits elsewhere. */
    uint8_t tda_row = 0, k2 = 0;
    const int pusch = gnb_slot_pick_pusch_row(c, radio->pusch_tda_k2,
                                              radio->pusch_tda_count,
                                              dci_slot, 0u, &tda_row, &k2);
    if (pusch < 0 || (uint16_t)pusch != pusch_slot) return -EINVAL;
    oai_p7_ul_dci_begin(ul_dci, dci_sfn, dci_slot);
    const struct oai_ul_grant g = { .rnti = c_rnti, .rb_start = radio->ul_data_rb_start, .rb_size = rb_size,
                                    .harq_pid = harq_pid, .ndi = ndi, .mcs = policy.ul_initial_mcs, .rv = 0, .tpc = tpc,
                                    .time_res = tda_row, .cce = radio->common_pdcch_first_cce_index };
    int rc = oai_sched_add_ul_dci(c, ul_dci, &g);
    if (rc != 0) return rc;
    oai_p7_finish(ul_dci);
    oai_p7_ul_tti_begin(ul_tti, pusch_sfn, pusch_slot);
    const struct oai_pusch_rx rx = {
        .rnti = c_rnti, .rb_start = radio->ul_data_rb_start, .rb_size = rb_size, /* type 1 */
        .harq_pid = harq_pid, .ndi = ndi, .mcs = policy.ul_initial_mcs,
        .mcs_table = oai_ul_mcs_table(radio, 0, oai_ul_tp(radio, 0), 0), .tp = (uint8_t)oai_ul_tp(radio, 0),
        .rv = 0u, .layers = 1u /* one layer (DCI 0_0) */, .dmrs_ports = 0x0001u };
    rc = oai_sched_add_pusch_grant(c, &rx, ul_tti);
    if (rc != 0) return rc;
    oai_p7_finish(ul_tti);
    return 0;
}

int oai_sched_add_ul_dci(const struct gnb_cell_params *c, struct oai_p7_msg *msg, const struct oai_ul_grant *g)
{
    if (!c || !msg || !g || g->rb_size == 0) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    if ((uint32_t)g->rb_start + g->rb_size > c->ul_grid_size) return -ERANGE;
    if (g->time_res >= radio->pusch_tda_count) return -ERANGE;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    uint8_t  fsize = nfapi_dci_fsize(c->ul_grid_size);
    uint16_t riv   = nfapi_dci_riv(c->ul_grid_size, g->rb_start, g->rb_size);
    uint8_t dci[8];
    memset(dci, 0, sizeof(dci));
    if (nfapi_dci_0_0(riv, g->time_res,
                      radio->msg3_frequency_hopping, g->mcs, g->ndi, g->rv,
                      g->harq_pid, g->tpc, fsize,
                      radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    int n = dl_pdcch_coreset0_cce(c, g->rnti, dci, g->cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    if (oai_p7_add_pdu(msg, 0, body, (uint32_t)n) != 0) return -ENOSPC;
    return 0;
}

uint32_t oai_ul_tti_bytes(unsigned pucchs, unsigned puschs, uint32_t *n_pdus)
{
    static struct oai_p7_msg m;
    oai_p7_ul_tti_begin(&m, 0u, 0u);
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_pucch_pdu pc; memset(&pc, 0, sizeof(pc));
    struct nfapi_pusch_pdu pu; memset(&pu, 0, sizeof(pu)); pu.resource_alloc = 1u;
    struct nfapi_prach_pdu pr; memset(&pr, 0, sizeof(pr));
    pu.pdu_bit_map = 0xFu; pu.num_ptrs_ports = 2u;
    const int a = nfapi_pucch_pdu_encode(&pc, 1u, body, sizeof(body));
    const int b = nfapi_pusch_pdu_encode(&pu, 1u, body, sizeof(body));
    const int d = nfapi_prach_pdu_encode(&pr, 1u, body, sizeof(body));
    if (a < 0 || b < 0 || d < 0) return 0u;
    if (n_pdus) *n_pdus = pucchs + puschs + 1u;
    /* Each PDU: type and size (four octets) and its body; the group list two
     * octets per PUSCH. */
    return m.len + pucchs * (4u + (uint32_t)a) + puschs * (4u + (uint32_t)b + 2u) + 4u + (uint32_t)d;
}

int oai_sched_add_pusch_grant(const struct gnb_cell_params *c, const struct oai_pusch_rx *g,
                              struct oai_p7_msg *ul_tti)
{
    if (!g) return -EINVAL;
    uint8_t layers = g->layers; uint16_t dmrs_ports = g->dmrs_ports;
    if (!c || !ul_tti || g->rb_size == 0) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    /* The layers and DM-RS ports the DCI named (TS 38.212 Tables
     * 7.3.1.1.2-8..-11); a caller without them gets the one-layer shape. */
    if (layers == 0u) { layers = oai_dci10_layers(1); dmrs_ports = 0x0001u; }
    if (!radio || layers == 0u || layers > 4u) return -ENODATA;
    /* A grant of DCI 0_1 or a configured grant is in the UE's own uplink
     * bandwidth part; a Msg3 or a DCI 0_0 grant in the initial one. */
    const uint16_t bwp_size = g->bwp_ded ? gnb_cell_ul_bwp_size_of(c, g->bwp_idx) : c->ul_grid_size;
    const uint16_t bwp_start = g->bwp_ded ? gnb_cell_ul_bwp_start_of(c, g->bwp_idx) : 0u;
    if ((uint32_t)g->rb_start + g->rb_size > bwp_size) return -ERANGE;
    const uint32_t re_per_prb = oai_ul_re_per_prb(radio);
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_pusch_pdu p;
    memset(&p, 0, sizeof(p));
    p.resource_alloc = 1u;
    p.rnti = g->rnti;
    p.bwp_size = bwp_size;
    p.bwp_start = bwp_start;
    p.scs = c->scs_common;
    p.target_code_rate = (uint16_t)(oai_mcs_r2048(g->mcs_table, g->mcs) * 5u);
    p.qam_mod_order = oai_mcs_qm(g->mcs_table, g->mcs);
    p.mcs_index = g->mcs;
    /* TS 38.214 6.1.4.1; SCF mcsTable 3 names Table 6.1.4.1-1. */
    p.mcs_table = g->mcs_table == MAC_MCS_TABLE_TP || g->mcs_table == MAC_MCS_TABLE_TP_PI2 ? 3u : g->mcs_table;
    p.transform_precoding = g->tp ? 0u : 1u;   /* SCF: 0 enabled, 1 disabled */
    if (g->tp) oai_pusch_dfts(c, &p, radio, g->ptrs_ue, g->rb_size);
    /* PUSCH data + UL DMRS scrambling default to the PCI (TS 38.211). */
    p.data_scrambling_id = c->phys_cell_id;
    p.ul_dmrs_scrambling_id = c->phys_cell_id;
    p.nr_of_layers = layers;
    p.ul_dmrs_symb_pos = radio->ul_data_dmrs_symb_pos;
    p.num_dmrs_cdm_grps_no_data = radio->ul_data_num_dmrs_cdm_groups;
    p.dmrs_ports = dmrs_ports;
    p.rb_start = g->rb_start;
    p.rb_size = g->rb_size;
    if (g->ra_type0) {
        /* Resource allocation type 0 (TS 38.214 6.1.2.2.1): the groups'
         * PRBs as the rbBitmap of VRBs (SCF 222 3.4.3.2). */
        p.resource_alloc = 0u;
        if (gnb_rbg_prb_bitmap(bwp_size, bwp_start, gnb_rbg_size(bwp_size, radio->pusch_rbg_size), g->rbg_bitmap,
                               p.rb_bitmap) != g->rb_size)
            return -EINVAL;
    }
    p.start_symbol_index = radio->ul_data_start_symbol;
    p.nr_of_symbols = radio->ul_data_num_symbols;
    p.pdu_bit_map |= 0x1u;                      /* puschData (SCF 3.4.3.2) */
    p.rv_index = g->rv;
    p.harq_process_id = g->harq_pid;
    p.new_data_indicator = g->ndi;
    p.tb_size = mac_tbs_std(g->mcs_table, g->mcs, g->rb_size, re_per_prb, layers);
    if (g->uci_harq_bits || g->uci_csi1_bits) {
        /* puschUci (Table 3.4.3.2-6): the offsets of TS 38.213 9.3 by
         * payload size. "betaOffsetACK-Index1, betaOffsetACK-Index2, and
         * betaOffsetACK-Index3 respectively provide indexes ... for the
         * UE to use if the UE multiplexes up to 2 HARQ-ACK information
         * bits, more than 2 and up to 11 HARQ-ACK information bits, and
         * more than 11 bits in the PUSCH, respectively." "The
         * betaOffsetCSI-Part1-Index1 and betaOffsetCSI-Part2-Index1
         * respectively provide indexes ... if the UE multiplexes up to
         * 11 bits for Part 1 CSI reports or Part 2 CSI reports";
         * Index2 "more than 11 bits". alpha: "configured by higher layer
         * parameter scaling" (TS 38.212 6.3.2.4.1.1). The report's part 2,
         * when it has one, rides behind part 1. */
        p.pdu_bit_map |= 0x2u;
        p.harq_ack_bit_length = g->uci_harq_bits;
        p.csi_part1_bit_length = g->uci_csi1_bits;
        /* SPEC[TS 38.212 6.3.1.1.2]: "If at least one of the CSI reports for transmission on a PUCCH is of two parts, two UCI bit sequences are generated," */
        p.csi_part2_bit_length = g->uci_csi2_bits;
        p.alpha_scaling = radio->uci_on_pusch_scaling;
        p.beta_offset_harq_ack = g->uci_harq_bits <= 2u ? radio->beta_offset_ack_index1
                               : g->uci_harq_bits <= 11u ? radio->beta_offset_ack_index2
                               : radio->beta_offset_ack_index3;
        p.beta_offset_csi1 = g->uci_csi1_bits <= 11u ? radio->beta_offset_csi_part1_index1
                           : radio->beta_offset_csi_part1_index2;
        p.beta_offset_csi2 = g->uci_csi2_bits <= 11u ? radio->beta_offset_csi_part2_index1
                           : radio->beta_offset_csi_part2_index2;
    }
    p.ldpc_base_graph = oai_ldpc_base_graph(p.tb_size, g->mcs_table, p.mcs_index);
    p.tb_size_lbrm_bytes = 0;
    /* PT-RS of a configured UE's PUSCH without transform precoding (TS
     * 38.214 6.2.3.1; PTRS-UplinkConfig transformPrecoderEnabled is not
     * signalled): one PT-RS port (maxNrofPorts n1) with the PUSCH's
     * lowest DM-RS port - DCI 0_0's port 0, DCI 0_1's first scheduled
     * one (one layer) - its k_ref^RE (TS 38.211 Table 6.4.1.2.2.1-1) and
     * the PUSCH-to-PT-RS power of one layer, 0 dB (Table 6.2.3.1-3). */
    if (g->ptrs_ue && !g->tp) {
        const struct gnb_ptrs pt = gnb_ptrs_ul(radio, g->mcs, g->mcs_table, g->rb_size, p.nr_of_symbols);
        /* One PT-RS port on the PUSCH's lowest DM-RS port, or - with
         * maxNrofPorts n2 over more than one layer - one on each of the
         * two ports the DCI's PTRS-DMRS association named (TS 38.211
         * 6.4.1.2.2, TS 38.212 Table 7.3.1.1.2-25). */
        const unsigned want = (radio->ptrs_ul_max_ports == 2u && layers > 1u) ? 2u : 1u;
        unsigned port[2] = { 0u, 0u }, found = 0u;
        for (unsigned q = 0; q < 12u && found < want; q++)
            if (dmrs_ports & (1u << q)) port[found++] = q;
        if (pt.present && found == want) {
            unsigned n_ok = 0u;
            for (unsigned q = 0; q < want; q++) {
                const int kref = gnb_ptrs_kref_ul(p.dmrs_config_type ? 2u : 1u, (uint8_t)port[q],
                                                  radio->ptrs_ul_re_offset);
                if (kref < 0) break;
                p.ptrs_ports[q].ptrs_port_index = (uint16_t)(1u << q);
                p.ptrs_ports[q].ptrs_dmrs_port = (uint8_t)port[q];
                p.ptrs_ports[q].ptrs_re_offset = (uint8_t)kref;
                n_ok++;
            }
            if (n_ok == want) {
                p.pdu_bit_map |= 0x4u;
                p.num_ptrs_ports = (uint8_t)n_ok;
                p.ptrs_time_density = gnb_ptrs_time_code(pt.l);
                p.ptrs_freq_density = gnb_ptrs_freq_code(pt.k);
                /* The configured ptrs-Power codepoint; the ratio itself
                 * is the UE's to apply (TS 38.214 6.2.3.1). */
                p.ul_ptrs_power = radio->ptrs_ul_power;
            }
        }
    }
    int n = nfapi_pusch_pdu_encode(&p, /*prg_size=*/c->ul_grid_size, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(ul_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;
    return 0;
}

int oai_sched_add_cg_dci(const struct gnb_cell_params *c, struct oai_p7_msg *msg, uint16_t cs_rnti,
                         int activate, uint16_t rb_start, uint16_t rb_size, uint8_t mcs,
                         uint8_t time_res, uint8_t tpc, uint8_t cce)
{
    if (!c || !msg) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    if (time_res >= radio->pusch_tda_count) return -ERANGE;
    const uint8_t fsize = nfapi_dci_fsize(c->ul_grid_size);
    /* SPEC[TS 38.213 10.2]: "If validation is achieved, the UE considers the information in the DCI format as a valid activation or valid release of DL" */
    uint16_t riv;
    uint8_t m;
    if (activate) {
        if (rb_size == 0u || (uint32_t)rb_start + rb_size > c->ul_grid_size) return -ERANGE;
        riv = nfapi_dci_riv(c->ul_grid_size, rb_start, rb_size);
        m = mcs;
    } else {
        riv = (uint16_t)((1u << fsize) - 1u);        /* all ones: the release's FDRA */
        m = 0x1fu;                                   /* all ones: the release's MCS  */
    }
    uint8_t dci[8];
    memset(dci, 0, sizeof(dci));
    if (nfapi_dci_0_0(riv, time_res, radio->msg3_frequency_hopping, m, /*ndi*/0u, /*rv*/0u,
                      /*harq_pid*/0u, tpc, fsize, radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    const int n = dl_pdcch_coreset0_cce(c, cs_rnti, dci, cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    return oai_p7_add_pdu(msg, 0, body, (uint32_t)n) == 0 ? 0 : -ENOSPC;
}
