/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched_pdsch.c - the dedicated downlink of the oai-pnf slot
 * builder: DCI 1_1 data, SRB data under DCI 1_0, semi-persistent
 * scheduling, the slot format indication and the PDCCH order. See
 * oai_sched.h.
 */
#include "oai_sched.h"
#include "oai_sched_internal.h"
#include "sched/gnb_dl_layout.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"
#include "nfapi/nfapi_pdu.h"
#include "nfapi/nfapi_dci.h"
#include "mac/mac_tbs.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_rbg.h"

#include <errno.h>
#include <string.h>

int oai_sched_add_dl_data_11(const struct gnb_cell_params *c, const struct oai_dl_tx *t,
                             const struct oai_dl_cw *cw, struct oai_p7_msg *dl_tti,
                             uint8_t *mac_out0, uint32_t mac_cap0,
                             uint8_t *mac_out1, uint32_t mac_cap1, uint32_t tbs_out[2])
{
    if (!c || !t || !dl_tti || !cw || !tbs_out) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || radio->dci11_bits == 0u) return -ENODATA;
    if ((uint32_t)t->rb_start + t->rb_size > gnb_cell_dl_bwp_size(c)) return -ERANGE;
    if (t->k1_idx >= radio->dl_data_to_ul_ack_count) return -ERANGE;
    if (cw->n_cw < 1u || cw->n_cw > 2u || cw->re_per_prb == 0u) return -EINVAL;
    if (cw->n_cw == 1u && (!cw->send[0] || cw->send[1])) return -EINVAL;
    uint8_t *mac_out[2] = { mac_out0, mac_out1 };
    const uint32_t mac_cap[2] = { mac_cap0, mac_cap1 };
    uint32_t tbs[2] = { 0u, 0u };
    for (uint8_t q = 0; q < 2u; q++) {
        tbs_out[q] = 0u;
        if (!cw->send[q]) continue;
        if (!cw->mac[q] || cw->mac_len[q] == 0u || !mac_out[q] || cw->layers[q] == 0u) return -EINVAL;
        /* Each block's size from its own MCS and layers over the shared
         * PRBs and N_RE (TS 38.214 5.1.3.2). */
        tbs[q] = mac_tbs_std(cw->mcs_table, cw->mcs[q], t->rb_size, cw->re_per_prb, cw->layers[q]);
        if (tbs[q] == 0u || tbs[q] > mac_cap[q]) return -E2BIG;
        if (cw->mac_len[q] > tbs[q]) return -E2BIG;
    }
    /* DCI 1_1 (TS 38.212 7.3.1.2.2) with the widths the RRC projection
     * derived from this UE's configuration. Transport block 2's fields
     * are present with maxNrofCodeWordsScheduledByDCI = n2; a block that
     * stays home is "disabled ... if I_MCS = 26 and if rv_id = 1"
     * (TS 38.214 5.1.3.2). */
    uint8_t mcs[2], ndi[2], rv[2];
    for (uint8_t q = 0; q < 2u; q++) {
        ndi[q] = cw->ndi[q];
        if (cw->send[q]) { mcs[q] = cw->mcs[q]; rv[q] = cw->rv[q]; }
        else { mcs[q] = GNB_DL_TB_DISABLED_MCS; rv[q] = GNB_DL_TB_DISABLED_RV; }
    }
    const uint8_t tb2 = (uint8_t)((mcs[1] << 3) | ((ndi[1] & 1u) << 2) | (rv[1] & 3u));
    /* The frequency domain resource assignment in the form and width
     * PDSCH-Config's resourceAllocation gives (TS 38.212 7.3.1.2.2). */
    const uint8_t fsize = gnb_dci_fdra_bits(gnb_cell_dl_bwp_size(c), gnb_cell_dl_bwp_start(c),
                                            radio->pdsch_resource_allocation, radio->pdsch_rbg_size);
    const int64_t freq = gnb_dci_fdra_value(gnb_cell_dl_bwp_size(c), gnb_cell_dl_bwp_start(c),
                                            radio->pdsch_resource_allocation, radio->pdsch_rbg_size,
                                            t->ra_type0, t->rbg_bitmap, t->rb_start, t->rb_size);
    if (freq < 0 || fsize == 0u) return -EINVAL;
    const uint32_t riv = (uint32_t)freq;
    uint8_t dci[8]; memset(dci, 0, sizeof(dci));
    if (nfapi_dci_1_1(/*bwp*/0, riv, oai_dl_row(radio).tda, /*vrb*/0,
                      /*bundling*/0, /*rm*/0, /*zp*/0, mcs[0], ndi[0], rv[0], tb2, t->harq_pid,
                      (uint8_t)(t->dai & ((1u << radio->dci11_dai_bits) - 1u)),
                      oai_dl_tpc(radio), radio->dl_data_pucch_resource_indicator, t->k1_idx,
                      cw->ap_value, /*tci*/0, /*srs_request*/0, /*dmrs_seq_init*/0,
                      /*bwp_bits*/0, fsize, radio->dci11_tda_bits, /*vrb_bits*/0,
                      /*bundle_bits*/0, /*rm_bits*/0, /*zp_bits*/0, radio->dci11_tb2_bits,
                      radio->dci_harq_bits, radio->dci11_dai_bits, radio->dci11_k1_bits, radio->dci11_ap_bits,
                      /*tci_bits*/0, radio->dci11_bits, dci) < 0)
        return -EIO;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    int n = dl_pdcch_coreset1_cce(c, t->rnti, dci, radio->dci11_bits, t->cce, t->L, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    if (oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) != 0) return -ENOSPC;
    n = dl_pdsch_bwp(c, t->rnti, t->pdu_index, t->rb_start, t->rb_size, t->ra_type0, t->rbg_bitmap, cw, tbs, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(dl_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;
    for (uint8_t q = 0; q < 2u; q++) {
        if (!cw->send[q]) continue;
        memset(mac_out[q], 0, tbs[q]);
        memcpy(mac_out[q], cw->mac[q], cw->mac_len[q]);
        if (cw->mac_len[q] < tbs[q] && g_mac->dl_pad(g_mac->user, mac_out[q], cw->mac_len[q], tbs[q]) != 0)
            return -EIO;                                   /* padding, TS 38.321 6.1.2 */
        tbs_out[q] = tbs[q];
    }
    return 0;
}

int oai_sched_add_sps_pdsch(const struct gnb_cell_params *c, uint16_t c_rnti, const uint8_t *sdu, uint32_t sdu_len,
                            uint8_t mcs, uint8_t rv, uint16_t rb_start, uint16_t rb_size, uint16_t pdu_index,
                            struct oai_p7_msg *dl_tti, uint8_t *mac_out, uint32_t mac_cap, uint32_t *tbs_out)
{
    if (!c || !dl_tti || !sdu || sdu_len == 0u || !mac_out || !tbs_out) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(0);
    if (!radio || layers == 0u) return -ENODATA;
    if (rb_size == 0u || (uint32_t)rb_start + rb_size > c->coreset0_bwp_size) return -ERANGE;
    const uint32_t re_per_prb = oai_dl_re_per_prb(radio);
    const uint32_t tbs = mac_tbs_std_mcs1(mcs, rb_size, re_per_prb, layers);
    if (tbs == 0u || tbs > mac_cap || sdu_len > tbs) return -E2BIG;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    const int n = dl_pdsch_ra(c, c_rnti, pdu_index, rb_start, rb_size, tbs, mcs, rv, NULL, body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(dl_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;
    memset(mac_out, 0, tbs);
    memcpy(mac_out, sdu, sdu_len);
    if (sdu_len < tbs && g_mac->dl_pad(g_mac->user, mac_out, sdu_len, tbs) != 0) return -EIO;
    *tbs_out = tbs;
    return 0;
}

int oai_sched_add_sps_dci(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint16_t cs_rnti,
                          int activate, uint16_t rb_start, uint16_t rb_size, uint8_t mcs, uint8_t k1_index,
                          uint8_t cce)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    const uint8_t fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
    uint16_t riv;
    uint8_t m;
    if (activate) {
        if (rb_size == 0u || (uint32_t)rb_start + rb_size > c->coreset0_bwp_size) return -ERANGE;
        riv = nfapi_dci_riv(c->coreset0_bwp_size, rb_start, rb_size);
        m = mcs;
    } else {
        riv = (uint16_t)((1u << fsize) - 1u);
        m = 0x1fu;
    }
    uint8_t dci[8];
    memset(dci, 0, sizeof(dci));
    if (nfapi_dci_1_0_tc(riv, oai_dl_row(radio).tda, /*vrb*/0u, m, /*ndi*/0u, /*rv*/0u, /*harq_pid*/0u,
                         /*dai*/0u, oai_dl_tpc(radio), radio->dl_data_pucch_resource_indicator, k1_index,
                         fsize, radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    const int n = dl_pdcch_coreset0_cce(c, cs_rnti, dci, cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    return oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) == 0 ? 0 : -ENOSPC;
}

int oai_sched_add_cs_retx_dci(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint16_t cs_rnti,
                              uint16_t rb_start, uint16_t rb_size, uint8_t mcs, uint8_t rv, uint8_t harq_pid,
                              uint8_t k1_index, uint8_t cce)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    if (rb_size == 0u || (uint32_t)rb_start + rb_size > c->coreset0_bwp_size) return -ERANGE;
    const uint8_t fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
    const uint16_t riv = nfapi_dci_riv(c->coreset0_bwp_size, rb_start, rb_size);
    uint8_t dci[8];
    memset(dci, 0, sizeof(dci));
    /* SPEC[TS 38.321 5.3.1]: "if the NDI in the received HARQ information is 1:"
     * SPEC[TS 38.321 5.3.1]: "consider the NDI for the corresponding HARQ process not to have been toggled;" */
    if (nfapi_dci_1_0_tc(riv, oai_dl_row(radio).tda, /*vrb*/0u, mcs, /*ndi*/1u, rv, harq_pid,
                         /*dai*/0u, oai_dl_tpc(radio), radio->dl_data_pucch_resource_indicator, k1_index,
                         fsize, radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    const int n = dl_pdcch_coreset0_cce(c, cs_rnti, dci, cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    return oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) == 0 ? 0 : -ENOSPC;
}

int oai_sched_add_sfi_dci(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint8_t cce)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || radio->sfi_period_slots == 0u || radio->sfi_dci_payload_bits == 0u) return -ENODATA;
    uint8_t dci[16];
    memset(dci, 0, sizeof(dci));
    /* SPEC[TS 38.213 11.1.1]: "a mapping for the slot format combination provided by slotFormats to a corresponding SFI-index field value"
     * The field is the combination's position in the list the UE was
     * given (SlotFormatIndicator), so its width is that list's. */
    /* The field is dci-PayloadSize wide, and the PDCCH PDU of this
     * profile declares one payload size for every DCI of the common
     * search space, so the indication is padded to it. */
    if (radio->sfi_dci_payload_bits > radio->common_dci_payload_bits) return -ERANGE;
    if (nfapi_dci_2_0(radio->sfi_combination_index, radio->sfi_dci_payload_bits,
                      radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    const int n = dl_pdcch_coreset0_cce(c, radio->sfi_rnti, dci, cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    return oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) == 0 ? 0 : -ENOSPC;
}

int oai_sched_add_pdcch_order(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti,
                              uint16_t c_rnti, uint8_t preamble, uint8_t ssb_index, uint8_t prach_mask,
                              uint8_t cce, uint8_t L, int dedicated)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    if (preamble > 63u || ssb_index > 63u || prach_mask > 15u) return -ERANGE;
    /* SPEC[TS 38.212 7.3.1.2.1]: "are of all ones, the DCI format 1_0 is for random access procedure initiated by a PDCCH order, with all remaining" */
    /* DCI format 1_0 carries the frequency-domain assignment of the
     * initial downlink bandwidth part wherever it is monitored (TS 38.212
     * 7.3.1.0), so the field is CORESET#0's in the UE's search space too. */
    const uint8_t fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
    const uint16_t all_ones = (uint16_t)((1u << fsize) - 1u);
    uint8_t dci[8];
    memset(dci, 0, sizeof(dci));
    if (nfapi_dci_1_0_order(all_ones, preamble, /*ul_sul (reserved: no supplementaryUplink)*/0u, ssb_index, prach_mask,
                            fsize, radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    const int n = dedicated ? dl_pdcch_coreset1_cce(c, c_rnti, dci, radio->common_dci_payload_bits, cce, L, body, sizeof(body))
                            : dl_pdcch_coreset0_cce(c, c_rnti, dci, cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    return oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) == 0 ? 0 : -ENOSPC;
}

int oai_sched_add_dl_srb(const struct gnb_cell_params *c, const struct oai_dl_tx *t,
                         uint8_t lcid, const uint8_t *sdu, uint32_t sdu_len,
                         struct oai_p7_msg *dl_tti,
                         uint8_t *mac_out, uint32_t mac_cap, uint32_t *tbs_out)
{
    if (!c || !t || !dl_tti || !sdu || sdu_len == 0 || !mac_out || !tbs_out) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    const uint8_t layers = oai_dci10_layers(0);
    if (!radio || layers == 0u) return -ENODATA;
    const uint32_t re_per_prb = oai_dl_re_per_prb(radio);
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    int n;
    /* The allocation is the SCHEDULER's: gnb_sched_dl sized rb_size
     * against the same configured PDSCH shape this builder announces,
     * and the slot's PRB map placed it at rb_start. lcid 0xff marks an
     * SDU that is ALREADY a complete MAC PDU (DRB user plane multiplexed
     * upstream): place it verbatim. */
    int raw_mac = (lcid == 0xffu);
    uint32_t sh = raw_mac ? 0u : ((sdu_len < 256u) ? 2u : 3u);
    uint32_t need = sh + sdu_len;
    if (t->rb_size == 0 || (uint32_t)t->rb_start + t->rb_size > c->coreset0_bwp_size)
        return -E2BIG;
    uint32_t tbs = mac_tbs_std_mcs1(t->mcs, t->rb_size, re_per_prb, layers);
    if (tbs < need) return -E2BIG;
    uint8_t  fsize = nfapi_dci_fsize(c->coreset0_bwp_size);
    uint16_t riv = nfapi_dci_riv(c->coreset0_bwp_size, t->rb_start, t->rb_size);
    uint8_t dci[8];
    memset(dci, 0, sizeof(dci));
    if (nfapi_dci_1_0_tc(
            riv, oai_dl_row(radio).tda, /*vrb*/0,
            t->mcs, t->ndi, t->rv, t->harq_pid, (uint8_t)(t->dai & 3u), oai_dl_tpc(radio),
            radio->dl_data_pucch_resource_indicator, t->k1_idx, fsize,
            radio->common_dci_payload_bits, dci) < 0)
        return -EIO;
    n = dl_pdcch_coreset0_cce(c, t->rnti, dci, t->cce, body, sizeof(body));
    if (n <= 0) return n < 0 ? n : -EIO;
    if (oai_p7_add_pdu(dl_tti, 0, body, (uint32_t)n) != 0) return -ENOSPC;
    n = dl_pdsch_ra(c, t->rnti, t->pdu_index, t->rb_start, t->rb_size, tbs, t->mcs, t->rv, NULL,
                    body, sizeof(body));
    if (n <= 0) return -EIO;
    if (oai_p7_add_pdu(dl_tti, 1, body, (uint32_t)n) != 0) return -ENOSPC;
    /* DL-SCH MAC PDU: [subheader][SDU][padding subheader + zeros]. */
    if (tbs > mac_cap) return -E2BIG;
    memset(mac_out, 0, tbs);
    uint32_t used;
    if (raw_mac) {
        memcpy(mac_out, sdu, sdu_len);
        used = sdu_len;
    } else {
        const struct plan_mac_sdu el = { .lcid = lcid, .len = sdu_len, .data = sdu };
        if (g_mac->dl_pdu(g_mac->user, &el, 1u, mac_out, mac_cap, &used) != 0 || used == 0u) return -EIO;
    }
    /* TS 38.321 6.1.2: "A MAC PDU consists of one or more MAC subPDUs.
     * Each MAC subPDU consists of one of the following: - A MAC
     * subheader only (including padding); ... - A MAC subheader and
     * padding." LCID 0x3f is that padding subheader. */
    if (used < tbs && g_mac->dl_pad(g_mac->user, mac_out, used, tbs) != 0) return -EIO;
    *tbs_out = tbs;
    return 0;
}
