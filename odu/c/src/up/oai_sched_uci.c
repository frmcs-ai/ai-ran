/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * oai_sched_uci.c - the reference signals and the UCI reception of
 * the oai-pnf slot builder: PUCCH, SRS, TRS, PRS and the CSI-RS. See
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
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_srs_csi.h"
#include "sched/gnb_pucch.h"

#include <errno.h>
#include <string.h>

/* -- reference signals & UCI reception ------------------------------ */

int oai_sched_add_pucch(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                        uint16_t rnti, uint8_t format, uint16_t prb,
                        uint8_t freq_hop, uint16_t second_hop_prb, uint16_t hopping_id,
                        uint8_t start_sym, uint8_t n_sym, uint8_t init_cs, uint8_t occ,
                        uint8_t sr_flag, uint16_t bit_len_harq, uint8_t bwp_ded)
{
    if (!c || !ul_tti) return -EINVAL;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_pucch_pdu p;
    memset(&p, 0, sizeof(p));
    p.rnti = rnti;
    /* A dedicated resource is in the UE's own uplink bandwidth part, the
     * common set in the initial one; the configuration names the
     * resource blocks over the carrier, so a dedicated one's index is
     * counted from its part's first block. */
    const uint16_t base = bwp_ded ? gnb_cell_ul_bwp_start(c) : 0u;
    p.bwp_size = bwp_ded ? gnb_cell_ul_bwp_size(c) : c->ul_grid_size;
    p.bwp_start = base;
    if (prb < base || (freq_hop && second_hop_prb < base)) return -ERANGE;
    prb = (uint16_t)(prb - base);
    second_hop_prb = (uint16_t)(second_hop_prb - base);
    p.scs = c->scs_common;
    p.format_type = format;
    p.prb_start = prb; p.prb_size = 1;
    p.start_symbol_index = start_sym; p.nr_of_symbols = n_sym;
    p.freq_hop_flag = freq_hop; p.second_hop_prb = freq_hop ? second_hop_prb : prb;
    p.hopping_id = hopping_id;
    p.initial_cyclic_shift = init_cs;
    /* The time-domain orthogonal cover code of a format-1 resource (TS
     * 38.211 6.3.2.4.1): with the cyclic shift, what tells this UE's
     * transmission from the others' on the same resource block. */
    p.time_domain_occ_idx = format == 1u ? occ : 0u;
    p.sr_flag = sr_flag;
    p.bit_len_harq = bit_len_harq;
    int n = nfapi_pucch_pdu_encode(&p, /*prg_size=*/1, body, sizeof(body));
    if (n <= 0) return -EIO;
    return oai_p7_add_pdu(ul_tti, 2, body, (uint32_t)n);
}

/* PUCCH format 2 reception for a periodic CSI report (TS 38.213
 * §9.2.5.2). The resource is the format-2 one the RRCSetup configured
 * (PUCCH resource 2: PUCCH_CSI_PRB, PUCCH_DED_SYM, 1 symbol, and
 * PUCCH_CSI_NROF_PRB PRBs) and the payload size is the report's CSI
 * part 1 bit length — the PHY needs it to decode, since format 2
 * carries no blind size detection.
 *
 * The PRB count is NOT a constant, here or anywhere: pucchFormat2MinPRBs
 * derives it from the UCI payload and maxCodeRate, and it moves when
 * either does — two CSI-RS ports widen the report and a maxCodeRate of
 * zeroDot80 narrows the resource, so the same cell has been 3 PRBs and
 * 1 PRB. An older version of this comment said "1 PRB" as though it
 * were fixed; the code has always read the configured value. */
/* PUCCH format 2 reception for a HARQ-ACK codebook above two bits on
 * the format-2 resource (TS 38.213 9.2.1, resource set 1). sr_bits is
 * the number of SR bits the UE appends when its SR occasion falls in the
 * slot (9.2.5.1), 0 otherwise. */
/* The UCI of one PUCCH format 2 transmission: HARQ-ACK, then SR, then
 * CSI part 1 (TS 38.212 6.3.1.1; TS 38.213 9.2.5.1 / 9.2.5.2 for a UE
 * provided simultaneousHARQ-ACK-CSI), on the format-2 resource. */
/* The bits of CSI part 2 in a report of `csi_bits` (0 when the report is
 * one part, or when nothing is reported). */
static uint16_t oai_csi_part2_bits(const struct gnb_radio_cfg *radio, uint16_t csi_bits)
{
    if (!radio || csi_bits == 0u || radio->csi_part2_bits >= csi_bits) return 0u;
    return radio->csi_part2_bits;
}

/* The UE's resource-set-1 PUCCH (format 2, 3 or 4) carrying `harq_bits`
 * HARQ-ACK, `sr_bits` SR and a `csi_bits` CSI report, any of them 0. */
static int pucch_set1_add(const struct gnb_cell_params *c, const struct gnb_radio_cfg *radio,
                          struct oai_p7_msg *ul_tti, uint16_t rnti, uint16_t hopping_id,
                          uint16_t harq_bits, uint8_t sr_bits, uint16_t csi_bits)
{
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_pucch_pdu p;
    memset(&p, 0, sizeof(p));
    p.rnti = rnti;
    /* A dedicated resource is in the UE's own uplink bandwidth part
     * (TS 38.331 BWP-UplinkDedicated). */
    p.bwp_size = gnb_cell_ul_bwp_size(c); p.bwp_start = gnb_cell_ul_bwp_start(c);
    p.scs = c->scs_common;
    /* Resource set 1 is format 2 or format 3 (TS 38.213 9.2.1); a
     * format-3 resource is transform precoded, spends whole symbols on
     * DM-RS and may carry pi/2-BPSK (TS 38.211 6.3.2.6). */
    const uint8_t csi_fmt = radio->pucch_csi_format;
    const int csi_long = csi_fmt == 3u || csi_fmt == 4u;
    p.format_type = csi_fmt;
    p.add_dmrs_flag = csi_long ? radio->pucch_csi_add_dmrs : 0u;
    p.pi_2bpsk = csi_long ? radio->pucch_csi_pi2bpsk : 0u;
    /* Format 4 is one resource block whose subcarriers a pre-DFT
     * orthogonal cover code spreads (TS 38.211 6.3.2.6). */
    p.pre_dft_occ_len = csi_fmt == 4u ? radio->pucch_csi_occ_len : 0u;
    p.pre_dft_occ_idx = csi_fmt == 4u ? radio->pucch_csi_occ_idx : 0u;
    if (gnb_pucch_f2_prb_for_rnti(rnti) < gnb_cell_ul_bwp_start(c)) return -ERANGE;
    p.prb_start = (uint16_t)(gnb_pucch_f2_prb_for_rnti(rnti) - gnb_cell_ul_bwp_start(c));
    p.prb_size = PUCCH_CSI_NROF_PRB;
    p.start_symbol_index = radio->pucch_csi_start_symbol;
    p.nr_of_symbols = radio->pucch_csi_num_symbols;
    p.freq_hop_flag = radio->pucch_csi_freq_hop;
    p.second_hop_prb = (uint16_t)(gnb_pucch_f2_second_hop_for_rnti(rnti) - gnb_cell_ul_bwp_start(c));
    p.hopping_id = hopping_id;
    /* The data and DMRS scrambling identities default to the PCI (TS
     * 38.211 6.3.2.5); the payload size drives the rate matching. */
    p.data_scrambling_id = c->phys_cell_id;
    p.dmrs_scrambling_id = c->phys_cell_id;
    p.bit_len_harq = harq_bits;
    /* SCF 222.10.00 PUCCH PDU sr-BitLen-v4, "Valid for all PUCCH formats
     * ... For PUCCH Format 2/3/4: 1 = one SR bit ... 4 = four SR bits";
     * the OAI dialect carries it in the same octet as the format-0/1 SR
     * flag, and its PHY sizes the UCI block with it (pucch_rx.c
     * nr_decode_pucch2: nb_bit = bit_len_harq + sr_flag + bit_len_csi_part1
     * + bit_len_csi_part2). Left at 0 while the UE prepends its SR bit (TS
     * 38.213 9.2.5.1) the PHY decodes a block one bit short: the report
     * comes back as a missed detection and the SR is never seen. */
    p.sr_flag = sr_bits;
    /* The report's two parts (TS 38.212 6.3.1.1.2): the PHY decodes part 1
     * first, and part 2 - the precoding matrix indicator and the second
     * codeword's CQI - behind it. */
    p.bit_len_csi_part1 = csi_bits ? (uint16_t)(csi_bits - oai_csi_part2_bits(radio, csi_bits)) : 0u;
    p.bit_len_csi_part2 = oai_csi_part2_bits(radio, csi_bits);
    int n = nfapi_pucch_pdu_encode(&p, /*prg_size=*/1, body, sizeof(body));
    if (n <= 0) return -EIO;
    return oai_p7_add_pdu(ul_tti, 2, body, (uint32_t)n);
}

int oai_sched_add_pucch_f2_uci(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                               uint16_t rnti, uint16_t hopping_id, uint16_t harq_bits,
                               uint8_t sr_bits, uint16_t csi_bits)
{
    if (!c || !ul_tti || (harq_bits == 0 && csi_bits == 0)) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || radio->pucch_csi_nrof_prb == 0u) return -ENODATA;
    return pucch_set1_add(c, radio, ul_tti, rnti, hopping_id, harq_bits, sr_bits, csi_bits);
}

int oai_sched_add_pucch_f2_harq(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                                uint16_t rnti, uint16_t hopping_id, uint16_t harq_bits,
                                uint8_t sr_bits)
{
    if (!c || !ul_tti || harq_bits == 0) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || radio->pucch_csi_nrof_prb == 0u) return -ENODATA;
    return pucch_set1_add(c, radio, ul_tti, rnti, hopping_id, harq_bits, sr_bits, 0u);
}

int oai_sched_add_pucch_csi(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                            uint16_t rnti, uint16_t hopping_id, uint16_t csi_bits,
                            uint8_t sr_bits)
{
    if (!c || !ul_tti || csi_bits == 0) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    return pucch_set1_add(c, radio, ul_tti, rnti, hopping_id, 0u, sr_bits, csi_bits);
}

int oai_sched_add_srs(const struct gnb_cell_params *c, struct oai_p7_msg *ul_tti,
                      uint16_t rnti, uint8_t n_ports, uint8_t n_sym,
                      uint8_t n_rep, uint8_t start_sym, uint8_t comb,
                      uint8_t resource_type,
                      uint16_t period_slots, uint16_t offset_slots)
{
    if (!c || !ul_tti ||
        (n_ports != 1u && n_ports != 2u && n_ports != 4u) ||
        (n_sym != 1u && n_sym != 2u && n_sym != 4u) ||
        (n_rep != 1u && n_rep != 2u && n_rep != 4u) ||
        n_rep > n_sym || (n_sym % n_rep) != 0u ||
        (uint16_t)start_sym + n_sym > 14u ||
        (comb != 2u && comb != 4u) ||
        resource_type > 2u ||
        /* Periodicity and offset belong to a periodic or semi-persistent
         * resource (TS 38.211 6.4.1.4.4); an aperiodic one has none. */
        (resource_type != 0u && (period_slots == 0u || offset_slots >= period_slots)) ||
        (resource_type == 0u && (period_slots != 0u || offset_slots != 0u)))
        return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) return -ENODATA;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_srs_pdu p;
    memset(&p, 0, sizeof(p));
    p.rnti = rnti;
    /* A dedicated resource is in the UE's own uplink bandwidth part
     * (TS 38.331 BWP-UplinkDedicated). */
    p.bwp_size = gnb_cell_ul_bwp_size(c); p.bwp_start = gnb_cell_ul_bwp_start(c);
    p.scs = c->scs_common;
    /* SCF numAntPorts is an enumeration (0 = 1 port, 1 = 2 ports, 2 = 4
     * ports), as numSymbols and numRepetitions below are. */
    p.num_ant_ports = (uint8_t)(n_ports >= 4u ? 2u : (n_ports >= 2u ? 1u : 0u));
    /* SCF numSymbols is a LOG2 enum (the PHY reports 1<<numSymbols
     * symbols); TS 38.211 §6.4.1.4.3 allows 1, 2 or 4. That clause is
     * the SRS "Mapping to physical resources": "When SRS is transmitted
     * on a given SRS resource, the sequence ... for each OFDM symbol
     * and for each of the antenna ports of the SRS resource shall be
     * multiplied with the amplitude scaling factor" and mapped from
     * there -- so the symbol count is the shape of the mapping, and
     * writing the count where the log2 belongs mis-sizes it. */
    p.num_symbols = (uint8_t)(n_sym >= 4u ? 2u : (n_sym >= 2u ? 1u : 0u));
    /* numRepetitions is the SAME log2 enum as numSymbols (SCF: 0 -> 1,
     * 1 -> 2, 2 -> 4). Writing the repetition COUNT here instead of its
     * log2 told the PHY R = 2 on a 1-symbol resource, which TS 38.211
     * 6.4.1.4.3 forbids (R <= N_symb_SRS) -- OAI rejected every SRS
     * resource with "R 2 can not be greater than N_symb_SRS 1" and
     * generated no SRS signal at all. */
    p.num_repetitions = (uint8_t)(n_rep >= 4u ? 2u : (n_rep >= 2u ? 1u : 0u));
    p.time_start_position = start_sym;
    p.config_index = radio->srs_config_index;
    p.bandwidth_index = radio->srs_bandwidth_index;
    p.sequence_id = radio->srs_sequence_id;      /* the UE's SRS-Resource sequenceId */
    p.comb_size = (uint8_t)(comb >= 4u ? 1u : 0u);   /* SCF: 0 = comb size 2, 1 = comb size 4 */
    /* SCF Table 3.4.3.3-2 resourceType: 0 aperiodic, 1 semi-persistent,
     * 2 periodic (this used to write 1 for a periodic resource). */
    p.resource_type = resource_type;
    /* These fields describe the RRC-configured SRS resource: its
     * periodicity and offset for a periodic or semi-persistent one, and
     * nothing -- zero -- for an aperiodic one, which the DCI places.
     * Using unrelated local literals here made the slot scheduler and
     * the PHY disagree about which resource the UE was transmitting. */
    p.t_srs = period_slots;
    p.t_offset = offset_slots;
    /* FAPI v4 SRS parameters (follow the Rx beamforming block): the
     * sounded bandwidth and one report descriptor per reported symbol.
     * Sequence group/number follow TS 38.211 §6.4.1.4.2 with neither
     * group nor sequence hopping: u = n_ID mod 30, v = 0. The clause:
     * "The sounding reference signal sequence for an SRS resource, or
     * if numberOfHops for SRS-PosResource is provided, for a given hop
     * within an SRS resource, shall be generated according to" the
     * base-sequence formula, whose u and v are what these two fields
     * carry. */
    p.srs_bandwidth_size = radio->srs_bandwidth_size;
    for (unsigned i = 0; i < (1u << p.num_symbols) && i < 4u; i++) {
        /* The resource is in the UE's own uplink bandwidth part, so its
         * first resource block is counted from that part (TS 38.331
         * BWP-UplinkDedicated). */
        p.srs_symbols[i].srs_bandwidth_start =
            (uint16_t)(radio->srs_bandwidth_start - gnb_cell_ul_bwp_start(c));
        p.srs_symbols[i].sequence_group = (uint8_t)(c->phys_cell_id % 30u);
        p.srs_symbols[i].sequence_number = radio->srs_sequence_number;
    }
    /* Report descriptors (the tail OAI's unpack always reads): the
     * configured usage and report type, normalised IQ, the resource's ports
     * as the UE antennas it samples - SCF: "numAntPorts bits are set to '1'
     * in sampledUE-Antennas" - and every receive antenna of the cell as a
     * spatial-stream port. */
    p.usage = radio->srs_usage;
    p.report_type[0] = radio->srs_report_type;
    p.singular_value_representation = 0;
    p.iq_representation = 1;
    p.report_prg_size = radio->srs_report_prg_size;
    p.num_total_ue_antennas = n_ports;
    p.ue_antennas_in_this_srs_resource_set = (uint32_t)((1u << n_ports) - 1u);
    p.sampled_ue_antennas = (uint32_t)((1u << n_ports) - 1u);
    p.report_scope = 0;
    if (c->num_rx_ant == 0u || c->num_rx_ant > 8u) return -ERANGE;
    p.num_ul_spatial_streams_ports = c->num_rx_ant;
    for (unsigned i = 0; i < p.num_ul_spatial_streams_ports && i < 8u; i++)
        p.ul_spatial_stream_ports[i] = (uint8_t)i;
    int n = nfapi_srs_pdu_encode(&p, /*prg_size=*/0, body, sizeof(body));
    if (n <= 0) return -EIO;
    return oai_p7_add_pdu(ul_tti, 3, body, (uint32_t)n);
}

int oai_sched_add_trs(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint8_t symb_l0)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio || !radio->trs_configured) return -ENODATA;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_csi_rs_pdu p;
    memset(&p, 0, sizeof(p));
    p.bwp_size = c->coreset0_bwp_size; p.bwp_start = c->coreset0_bwp_start;
    p.scs = c->scs_common;
    p.start_rb = radio->trs_start_rb;
    p.nr_of_rbs = radio->trs_nrof_rbs;
    p.csi_type = 1;               /* NZP */
    /* SPEC[TS 38.214 5.1.6.1.1]: "a single port CSI-RS resource with density" */
    p.row = csi_rs_table_row(1u, CSI_RS_DENSITY_THREE, /*noCDM*/0u, /*row1*/1u, radio->trs_freq_domain_bitmap);
    if (p.row == 0u) return -ENOTSUP;
    p.freq_density = (uint8_t)CSI_RS_DENSITY_THREE;
    p.freq_domain = radio->trs_freq_domain_bitmap;
    p.symb_l0 = symb_l0; p.symb_l1 = 0;
    p.cdm_type = 0u;
    p.scramb_id = c->phys_cell_id;
    p.power_control_offset = radio->csi_rs_power_control_offset;
    p.power_control_offset_ss = radio->csi_rs_power_control_offset_ss;
    const int n = nfapi_csi_rs_pdu_encode(&p, /*prg_size=*/c->coreset0_bwp_size, body, sizeof(body));
    if (n <= 0) return -EIO;
    return oai_p7_add_pdu(dl_tti, 2, body, (uint32_t)n);
}

uint16_t oai_sched_prs_symbols(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot)
{
    const struct gnb_radio_cfg *r = c ? oai_radio_profile(c) : NULL;
    if (!r || !r->prs_configured) return 0u;
    uint16_t sym = gnb_sym_mask(r->prs_first_symbol, r->prs_num_symbols);
    /* SPEC[TS 38.211 7.4.1.7.3]: "is not used by any SS/PBCH block used by a serving cell for downlink PRS transmitted from the"
     * ... same serving cell: every symbol of a block of this slot is left
     * out (the PHY is told through the PDU's puncturing bitmap). */
    uint16_t crb = 0, n_crb = 0; uint8_t n_sym = 0;
    if (gnb_cell_ssb_span(c, &crb, &n_crb, &n_sym) == 0) {
        const uint64_t abs = (uint64_t)sfn * gnb_cell_slots_per_frame(c) + slot;
        for (unsigned j = 0; j < r->ssb_count && j < GNB_RADIO_MAX_SSB; j++)
            if (abs % r->ssb_period_slots == r->ssb_slot[j]) sym &= (uint16_t)~gnb_sym_mask(r->ssb_first_symbol[j], n_sym);
    }
    return sym;
}

int oai_sched_prs_due(const struct gnb_cell_params *c, uint16_t sfn, uint16_t slot)
{
    const struct gnb_radio_cfg *r = c ? oai_radio_profile(c) : NULL;
    if (!r || !r->prs_configured) return 0;
    /* SPEC[TS 38.211 7.4.1.7.4]: "the UE shall assume the downlink PRS resource being"
     * ... "transmitted when the slot and frame numbers fulfil": the slot
     * counted from the set's and the resource's offsets, modulo the
     * period, is a multiple of the time gap below the repetition factor
     * (no muting option is configured). The period T_per^PRS is prs_period
     * x 2^mu slots. */
    const uint64_t per = (uint64_t)r->prs_period << c->scs_common;
    const uint64_t abs = (uint64_t)sfn * gnb_cell_slots_per_frame(c) + slot;
    const uint64_t off = ((uint64_t)r->prs_slot_offset + r->prs_res_slot_offset) % per;
    const uint64_t phase = (abs + per - off) % per;
    if (phase % r->prs_gap != 0u || phase / r->prs_gap >= r->prs_rep) return 0;
    /* Only in a downlink slot: the broadcast service builds downlink slots,
     * and no symbol of the resource may be an uplink one.
     * SPEC[TS 38.213 11.1]: "the UE does not receive DL PRS in the set of symbols of the slot, if the UE is not provided" */
    if (gnb_slot_direction(c, slot) != GNB_SLOT_DL) return 0;
    return oai_sched_prs_symbols(c, sfn, slot) != 0u;
}

int oai_sched_add_prs(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint16_t sfn, uint16_t slot)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *r = oai_radio_profile(c);
    if (!r || !r->prs_configured) return -ENODATA;
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_prs_pdu p;
    memset(&p, 0, sizeof(p));
    p.scs = c->scs_common;
    p.cyclic_prefix = 0u;
    p.n_id_prs = r->prs_n_id;
    /* SCF 3.4.2.4a pdu-Index: "incremented for each PRS PDU sent in TX
     * control message ... reset every slot" - the one PRS PDU of the slot. */
    p.pdu_index = 0u;
    p.comb_size = r->prs_comb_size;
    p.comb_offset = r->prs_comb_offset;
    p.num_symbols = r->prs_num_symbols;
    p.first_symbol = r->prs_first_symbol;
    p.num_rbs = r->prs_num_rbs;
    p.start_rb = r->prs_start_rb;
    /* SPEC[SCF 222.10 3.4.2.4a]: "A bitmap of PRS symbols that are punctured"
     * ... bit i is symbol i of the slot, 1 transmitted, 0 punctured: the
     * symbols the resource is mapped to less the SS/PBCH block's. */
    p.symbol_puncturing_bitmap = (uint16_t)(oai_sched_prs_symbols(c, sfn, slot) & 0x3fffu);
    p.spatial_stream_index_present = 0u;
    /* SPEC[SCF 222.10 3.4.2.4a]: "Ratio of PRS EPRE to SSS EPRE"
     * ... an int16_t on the wire, carried as its two's complement. */
    p.prs_power_offset = (uint16_t)r->prs_power_offset;
    const int n = nfapi_prs_pdu_encode(&p, /*prg_size=*/r->prs_num_rbs, body, sizeof(body));
    if (n <= 0) return -EIO;
    return oai_p7_add_pdu(dl_tti, 5, body, (uint32_t)n);
}

int oai_sched_add_csi_rs(const struct gnb_cell_params *c, struct oai_p7_msg *dl_tti, uint8_t symb_l0)
{
    if (!c || !dl_tti) return -EINVAL;
    const struct gnb_radio_cfg *radio = oai_radio_profile(c);
    if (!radio) {
        GNB_ERROR("csi-rs-unconfigured",
                  "no cell-compatible radio configuration, so the CSI-RS "
                  "resource is not transmitted");
        return -ENODATA;
    }
    uint8_t body[NFAPI_PDU_MAX_BYTES];
    struct nfapi_csi_rs_pdu p;
    memset(&p, 0, sizeof(p));
    p.bwp_size = c->coreset0_bwp_size; p.bwp_start = c->coreset0_bwp_start;
    p.scs = c->scs_common;
    p.start_rb = radio->csi_rs_start_rb;
    /* The configured bandwidth (CSI-FrequencyOccupation nrofRBs), which
     * is what the UE was told to measure over, clipped to the bandwidth
     * part as the UE clips it (CSI_RS_ACTUAL_RBS). This used to derive
     * its own width from coreset0_bwp_size and ignore the CSI_RS_NROF_RBS
     * beside it -- so the constant was doubly disconnected: unused
     * here, and unchecked against the RRCSetup. The floor (>= 24 and a
     * multiple of 4) is enforced where the value is installed, in
     * gnb_radio_cfg_set. */
    p.nr_of_rbs = CSI_RS_ACTUAL_RBS(radio, c);
    p.csi_type = 1;               /* NZP */
    /* Exactly the resource the UE was configured with in the RRCSetup:
     * every field below is read from the pushed radio configuration, and
     * CheckRadioConfig compares each of them against what the RRCSetup
     * advertises. A CSI-RS that differs from the configured
     * NZP-CSI-RS-Resource is unmeasurable by the UE and silent - so its
     * port count is the row's, the one the UE was told, not the cell's
     * antenna count. */
    p.row = CSI_RS_ROW;
    if (p.row == 0u) {
        /* TS 38.211 Table 7.4.1.5.3-1 has no row for this combination,
         * or this build has not transcribed it. Emitting row 1 anyway
         * puts the reference signal on REs the UE does not read. */
        GNB_ERROR("csi-rs-no-table-row",
                  "no TS 38.211 Table 7.4.1.5.3-1 row for %u port(s), "
                  "density %u, cdm-Type %u: the CSI-RS is not transmitted "
                  "rather than transmitted in the wrong place",
                  (unsigned)CSI_RS_PORTS, (unsigned)CSI_RS_DENSITY,
                  (unsigned)CSI_RS_CDM_TYPE);
        return -ENOTSUP;
    }
    p.freq_density = (uint8_t)CSI_RS_DENSITY;
    p.freq_domain = (uint16_t)CSI_RS_FREQ_DOMAIN;
    p.symb_l0 = symb_l0; p.symb_l1 = 0;
    p.cdm_type = (uint8_t)CSI_RS_CDM_TYPE;
    p.scramb_id = c->phys_cell_id;
    p.power_control_offset = radio->csi_rs_power_control_offset;
    p.power_control_offset_ss = radio->csi_rs_power_control_offset_ss;
    int n = nfapi_csi_rs_pdu_encode(&p, /*prg_size=*/c->coreset0_bwp_size, body, sizeof(body));
    if (n <= 0) return -EIO;
    return oai_p7_add_pdu(dl_tti, 2, body, (uint32_t)n);
}
