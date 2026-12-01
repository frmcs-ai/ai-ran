/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_cell.c — active-cell validation and derived parameters. See
 * gnb_cell.h. Operational values are supplied by the resolved SMO/local
 * configuration; this module contains no deployment profile.
 */
#include "gnb_cell.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_UP
#include "common/gnb_log.h"
#include "mac/mac_coreset0.h"
#include "mac/mac_prach_cfg.h"
#include "mac/mac_tbs.h"
#include "gnb_nrb_table.gen.h"

#include <errno.h>
#include <string.h>

/* A refused cell says which field and why: the configuration came from
 * the operator, and a bare -EINVAL leaves them nothing to correct. */
#define CELL_REFUSE(...) do { GNB_ERROR("cell-config-refused", __VA_ARGS__); return -EINVAL; } while (0)

void gnb_cell_params_reset(struct gnb_cell_params *c)
{
    if (!c) return;
    memset(c, 0, sizeof(*c));
}

/* SPEC[TS 38.101-1 5.3.2]: "The maximum transmission bandwidth configuration NRB for each UE channel bandwidth and subcarrier spacing is specified in Table 5.3.2-1."
 * The carrier's grid is that N_RB for its bandwidth at the common SCS
 * (the table generated from the local TS 38.101-1, gnb_nrb_table.gen.h). */
static int bandwidth_grid_supported(uint8_t mu, uint16_t bandwidth_mhz, uint16_t grid_size, int fr2)
{
    if (grid_size == 0u) return 0;
    if (fr2) {
        /* SPEC[TS 38.101-2 5.3.2]: "The maximum transmission bandwidth configuration NRB for each UE channel bandwidth and subcarrier spacing is specified in Table 5.3.2-1" */
        if (mu < 2u || mu > 3u) return 0;
        for (unsigned i = 0; i < GNB_NRB_FR2_BANDWIDTHS; i++)
            if (gnb_nrb_fr2_bandwidth_mhz[i] == bandwidth_mhz) return gnb_nrb_fr2[mu - 2u][i] == grid_size;
        return 0;
    }
    if (mu > 2u) return 0;
    for (unsigned i = 0; i < GNB_NRB_BANDWIDTHS; i++)
        if (gnb_nrb_bandwidth_mhz[i] == bandwidth_mhz) return gnb_nrb_fr1[mu][i] == grid_size;
    return 0;
}

/* SPEC[TS 38.211 7.4.3.1]: "In the time domain, an SS/PBCH block consists of 4 OFDM symbols"
 * SPEC[TS 38.211 7.4.3.1]: "In the frequency domain, an SS/PBCH block consists of 240 contiguous subcarriers"
 * SPEC[TS 38.211 7.4.3.1]: "expressed in terms of 15 kHz subcarrier spacing"
 * SPEC[TS 38.211 7.4.3.1]: "part of a common resource block partially or fully overlapping with an SS/PBCH block"
 * SPEC[TS 38.211 4.4.4.3]: "The center of subcarrier 0 of common resource block 0 for subcarrier spacing configuration"
 * Frequencies are counted in half-15 kHz units (7.5 kHz), where every
 * edge and centre of both grids is an integer: common RB r spans
 * [12u.r - u/2, 12u.(r + 1) - u/2) for a common subcarrier of u units,
 * the block [f0 - b/2, f0 + 239b + b/2) for one of b units, its
 * subcarrier 0 centred on f0 = 2 (12 offsetToPointA + k_SSB). */
#define SSB_SYMBOLS     4
#define SSB_SUBCARRIERS 240
int gnb_cell_ssb_span(const struct gnb_cell_params *c, uint16_t *crb_lo, uint16_t *crb_n, uint8_t *n_sym)
{
    if (!c || !crb_lo || !crb_n || !n_sym || c->ssb_scs_khz == 0u || c->ssb_scs_khz % 15u) return -EINVAL;
    /* Type A blocks are 15 / 30 kHz, type B (FR2) 120 / 240 kHz (TS 38.211 7.4.3.1). */
    if (c->fr2 ? (c->ssb_scs_khz != 120u && c->ssb_scs_khz != 240u) : (c->ssb_scs_khz != 15u && c->ssb_scs_khz != 30u))
        return -EINVAL;
    const int32_t scs_c = 15 << c->scs_common, scs_b = (int32_t)c->ssb_scs_khz;
    const int32_t u = scs_c * 2 / 15, b = scs_b * 2 / 15, rb = (int32_t)MAC_SC_PER_PRB * u;
    /* SPEC[TS 38.211 7.4.3.1]: "for SS/PBCH block type B in FR2-1 and FR2-NTN"
     * ... k_SSB "expressed in terms of the subcarrier spacing provided by the higher-layer parameter subCarrierSpacingCommon"
     * and N_CRB^SSB "expressed in terms of 60 kHz subcarrier spacing": in
     * 15 kHz units, a 60 kHz resource block is 12 x 4 and k_SSB counts in
     * common subcarriers; type A (FR1) has both in 15 kHz. */
    const int32_t pa_units = c->fr2 ? 4 : 1, k_units = c->fr2 ? (scs_c / 15) : 1;
    const int32_t f0 = 2 * ((int32_t)MAC_SC_PER_PRB * pa_units * c->ssb_offset_point_a + k_units * c->ssb_subcarrier_offset);
    const int32_t lo = f0 - b / 2 + u / 2, hi = f0 + (SSB_SUBCARRIERS - 1) * b + b / 2 + u / 2 - 1;
    const int32_t first = lo < 0 ? 0 : lo / rb, last = hi / rb;
    *crb_lo = (uint16_t)first;
    *crb_n = (uint16_t)(last - first + 1);
    *n_sym = (uint8_t)((SSB_SYMBOLS * scs_c + scs_b - 1) / scs_b);
    return 0;
}

uint8_t gnb_cell_first_ssb_index(const struct gnb_cell_params *c)
{
    if (!c) return GNB_SSB_INDEX_INVALID;
    for (unsigned word = 0; word < 2u; word++) {
        for (unsigned bit = 0; bit < 32u; bit++) {
            if (c->ssb_mask[word] & (0x80000000u >> bit))
                return (uint8_t)(word * 32u + bit);
        }
    }
    return GNB_SSB_INDEX_INVALID;
}

int gnb_cell_params_validate_and_derive(struct gnb_cell_params *c)
{
    /* SCF 222.10 Tables 3.3.2.4-2 through -13 provide the scalar ranges
     * checked below. Cross-field checks come from the cited 3GPP tables
     * represented by the generated CORESET and PRACH data. */
    static const uint16_t tdd_period_eighth_ms[8] =
        {4, 5, 8, 10, 16, 20, 40, 80};
    const struct mac_coreset0 *coreset0;
    unsigned slots_numerator;
    unsigned expected_slots;

    if (!c) return -EINVAL;
    c->valid = 0;

    /* SPEC[TS 38.331 6.3.2]: "n-TimingAdvanceOffset ENUMERATED { n0, n25600, n39936 }" */
    if (c->n_ta_offset != 0u && c->n_ta_offset != 25600u && c->n_ta_offset != 39936u)
        CELL_REFUSE("n-TimingAdvanceOffset %u Tc: not one of n0, n25600, n39936 (TS 38.331)", (unsigned)c->n_ta_offset);
    /* SPEC[TS 38.331 6.3.2]: "cellSpecificKoffset-r17        INTEGER(1..1023)"
     * SPEC[TS 38.331 6.3.2]: "kmac-r17                       INTEGER(1..512)"
     * (0: the field is absent, the UE assumes 0). */
    if (c->ntn_koffset_cell > 1023u || c->ntn_kmac > 512u)
        CELL_REFUSE("NTN cellSpecificKoffset %u / kmac %u: outside INTEGER (1..1023) / (1..512) (TS 38.331 NTN-Config)",
                    (unsigned)c->ntn_koffset_cell, (unsigned)c->ntn_kmac);
    /* FR1 numerologies (TS 38.211 Table 4.2-1: mu 0, 1, 2 carry 15, 30 and
     * 60 kHz); the CORESET#0 tables below refuse a numerology the SS/PBCH
     * block cannot pair with (TS 38.213 13). Either duplex mode: paired
     * spectrum (0) gives every slot both directions, unpaired (1) the
     * pattern's.
     * SPEC[TS 38.213 8.1]: "For paired spectrum or supplementary uplink band all PRACH occasions are valid." */
    /* FR1 runs at 15, 30 or 60 kHz (SS/PBCH blocks pair with 15 / 30 kHz
     * PDCCH, TS 38.213 clause 13); FR2 at 60 or 120 kHz (Tables 13-7..13-10). */
    if (c->phys_cell_id > 1007u || c->fr2 > 1u || (c->fr2 ? (c->scs_common < 2u || c->scs_common > 3u) : c->scs_common > 2u) ||
        c->frame_duplex_type > 1u)
        CELL_REFUSE("PCI %u, scs_common %u, frame_duplex_type %u: FDD (0) or TDD (1) at 15, 30 or 60 kHz (0..2), PCI 0..1007", (unsigned)c->phys_cell_id, (unsigned)c->scs_common, (unsigned)c->frame_duplex_type);
    if (!bandwidth_grid_supported(c->scs_common, c->dl_bandwidth_mhz, c->dl_grid_size, c->fr2) ||
        !bandwidth_grid_supported(c->scs_common, c->ul_bandwidth_mhz, c->ul_grid_size, c->fr2))
        CELL_REFUSE("DL %u MHz / %u RB, UL %u MHz / %u RB: not the N_RB of TS 38.101-1 Table 5.3.2-1 for the bandwidth at mu %u", (unsigned)c->dl_bandwidth_mhz, (unsigned)c->dl_grid_size, (unsigned)c->ul_bandwidth_mhz, (unsigned)c->ul_grid_size, (unsigned)c->scs_common);
    if (c->dl_frequency_khz < 450000u ||
        c->dl_frequency_khz > 52600000u ||
        c->ul_frequency_khz < 450000u ||
        c->ul_frequency_khz > 52600000u)
        CELL_REFUSE("DL %u kHz / UL %u kHz: outside 450 MHz .. 52.6 GHz", (unsigned)c->dl_frequency_khz, (unsigned)c->ul_frequency_khz);
    /* Zero is meaningful in SCF's array form for an unused numerology or
     * port set. This structure describes the one active numerology. */
    if (c->dl_grid_size == 0u || c->dl_grid_size > 275u ||
        c->ul_grid_size == 0u || c->ul_grid_size > 275u ||
        c->num_tx_ant == 0u || c->num_rx_ant == 0u)
        CELL_REFUSE("grid DL %u / UL %u RB (1..275), antennas tx %u / rx %u (at least 1)", (unsigned)c->dl_grid_size, (unsigned)c->ul_grid_size, (unsigned)c->num_tx_ant, (unsigned)c->num_rx_ant);

    /* The dedicated downlink bandwidth part (BWP-Downlink, TS 38.331):
     * inside the carrier, and at least wide enough to hold a resource
     * block. A size of 0 is the part equal to the carrier. */
    if (c->dl_bwp_size &&
        ((uint32_t)c->dl_bwp_start + c->dl_bwp_size > c->dl_grid_size || c->dl_bwp_size > 275u))
        CELL_REFUSE("downlink bandwidth part of %u RB from RB %u does not fit the %u-RB carrier (TS 38.331 BWP-Downlink)",
                    (unsigned)c->dl_bwp_size, (unsigned)c->dl_bwp_start, (unsigned)c->dl_grid_size);
    if (c->ul_bwp_size &&
        ((uint32_t)c->ul_bwp_start + c->ul_bwp_size > c->ul_grid_size || c->ul_bwp_size > 275u))
        CELL_REFUSE("uplink bandwidth part of %u RB from RB %u does not fit the %u-RB carrier (TS 38.331 BWP-Uplink)",
                    (unsigned)c->ul_bwp_size, (unsigned)c->ul_bwp_start, (unsigned)c->ul_grid_size);
    /* The second uplink part: inside the carrier, and as wide as the
     * first, since a DCI carries the size of the ACTIVE part and reading
     * an assignment written for a part of another width needs the
     * truncation of TS 38.213 12, which this scheduler does not do. */
    if (c->ul_bwp2_size &&
        ((uint32_t)c->ul_bwp2_start + c->ul_bwp2_size > c->ul_grid_size ||
         c->ul_bwp2_size != gnb_cell_ul_bwp_size(c)))
        CELL_REFUSE("second uplink bandwidth part of %u RB from RB %u: it must fit the %u-RB carrier and hold "
                    "as many resource blocks as the first (%u)", (unsigned)c->ul_bwp2_size,
                    (unsigned)c->ul_bwp2_start, (unsigned)c->ul_grid_size, (unsigned)gnb_cell_ul_bwp_size(c));
    /* Each part is named by its BWP-Id, which a DCI's indicator carries
     * (TS 38.212 7.3.1.1.2); the initial part is 0. */
    if (c->ul_bwp2_size &&
        (c->ul_bwp_id == 0u || c->ul_bwp_id > 4u || c->ul_bwp2_id == 0u || c->ul_bwp2_id > 4u ||
         c->ul_bwp_id == c->ul_bwp2_id))
        CELL_REFUSE("uplink bandwidth part identifiers %u and %u: each is 1..4 and they differ (TS 38.331 BWP-Id)",
                    (unsigned)c->ul_bwp_id, (unsigned)c->ul_bwp2_id);
    if (c->ssb_offset_point_a > 2199u ||
        c->ssb_subcarrier_offset > 15u || c->ssb_period > 5u ||
        c->beta_pss > 1u || c->ss_pbch_power < -60 ||
        c->ss_pbch_power > 50 ||
        gnb_cell_first_ssb_index(c) == GNB_SSB_INDEX_INVALID)
        CELL_REFUSE("SS/PBCH: offsetToPointA %u (<= 2199), k_SSB %u (<= 15), period %u (<= 5), betaPss %u (<= 1), power %d (-60..50), ""or ssb_mask names no block", (unsigned)c->ssb_offset_point_a, (unsigned)c->ssb_subcarrier_offset, (unsigned)c->ssb_period, (unsigned)c->beta_pss, (int)c->ss_pbch_power);
    /* The bitmap storage covers all 64 SCF positions; TS 38.213 clause
     * 4.1 gives the FR1 cases A, B and C at most 8 candidates, so bits
     * beyond the first eight name blocks this FR1 carrier cannot send.
     * The slot of every set bit comes from the resolved radio profile
     * (gnb_radio_cfg ssb_slot[]). */
    if ((c->ssb_mask[0] & 0x00ffffffu) != 0u || c->ssb_mask[1] != 0u)
        CELL_REFUSE("ssb_mask names SS/PBCH blocks beyond the first eight: TS 38.213 4.1 gives FR1 at most 8 candidates");

    /* The resolved configuration surface supports the L_RA=139,
     * unrestricted PRACH form. Its four SCF SCS enums are 0..3 and the
     * PRACH/PUSCH numerologies are the same in this active-cell model. */
    if (c->prach_sequence_length != 1u ||
        c->prach_sub_c_spacing > 3u ||
        c->prach_sub_c_spacing != c->scs_common ||
        c->restricted_set_config != 0u ||
        c->num_prach_fd_occasions != 1u ||
        c->prach_root_sequence_index > 137u ||
        c->prach_zero_corr_conf > 15u || c->ssb_per_rach > 7u ||
        c->prach_k1 > 274u)
        CELL_REFUSE("PRACH: sequence length %u (1 = L_RA 139), PRACH SCS %u (= scs_common %u), restricted set %u (0), FD occasions %u (1), ""root %u (<= 137), zeroCorrelationZoneConfig %u (<= 15), ssb-perRACH %u (<= 7), msg1-FrequencyStart %u (<= 274)", (unsigned)c->prach_sequence_length, (unsigned)c->prach_sub_c_spacing, (unsigned)c->scs_common, (unsigned)c->restricted_set_config, (unsigned)c->num_prach_fd_occasions, (unsigned)c->prach_root_sequence_index, (unsigned)c->prach_zero_corr_conf, (unsigned)c->ssb_per_rach, (unsigned)c->prach_k1);
    {
        const struct mac_prach_cfg *prach =
            mac_prach_cfg_get_fr(c->prach_config_index, c->fr2, c->frame_duplex_type == 0u);
        /* TS 38.211 Table 6.3.3.2-3 indices select the preamble
         * format independently of sequenceLength. Keep those two
         * configuration inputs coherent, and never admit a short
         * format the local OAI nFAPI peer cannot encode. */
        if (prach->format <= MAC_PRACH_FMT_3 ||
            prach->format >= MAC_PRACH_FMT_A1_B1 ||
            mac_prach_nfapi_format(prach->format) < 0)
            CELL_REFUSE("prach-ConfigurationIndex %u: preamble format %u is not a short format the nFAPI peer encodes (TS 38.211 Table 6.3.3.2-3)", (unsigned)c->prach_config_index, (unsigned)prach->format);
    }
    {
        /* TS 38.211 6.3.3.1: 64 preambles are filled by floor(L_RA/N_CS)
         * cyclic shifts per root (one when N_CS is zero). The number of
         * roots is consequently derived from zeroCorrelationZoneConfig. */
        /* Extra preambles "are obtained from the root sequences with the
         * consecutive logical indexes" until all 64 sequences are found. */
        const unsigned ncs = gnb_cell_prach_num_cs(c);
        const unsigned per_root = ncs ? 139u / ncs : 1u;
        const unsigned roots = (64u + per_root - 1u) / per_root;
        if (c->num_root_sequences != roots) CELL_REFUSE("num_root_sequences %u: TS 38.211 6.3.3.1 gives %u for zeroCorrelationZoneConfig %u", (unsigned)c->num_root_sequences, roots, (unsigned)c->prach_zero_corr_conf);
    }
    /* msg1-FrequencyStart is the first UL-BWP RB. Use the same
     * TS 38.211 Table 6.3.3.2-1 width lookup as the scheduler reservation. */
    {
        const uint8_t prach_width = mac_prach_rb_width(
            0, c->prach_sub_c_spacing, c->scs_common);
        if (prach_width == 0u ||
            (uint32_t)c->prach_k1 + prach_width >
                (uint32_t)c->ul_grid_size)
            CELL_REFUSE("PRACH at msg1-FrequencyStart %u (+%u RB) runs past the %u-RB uplink grid", (unsigned)c->prach_k1, (unsigned)prach_width, (unsigned)c->ul_grid_size);
    }
    {
        if (c->tdd_period > 7u) CELL_REFUSE("tdd_period %u is not an SCF 222.10 enum 0..7", (unsigned)c->tdd_period);
        slots_numerator = (unsigned)tdd_period_eighth_ms[c->tdd_period]
                        * (1u << c->scs_common);
        if ((slots_numerator % 8u) != 0u) CELL_REFUSE("tdd_period %u does not hold a whole number of slots at scs_common %u (TS 38.213 11.1)", (unsigned)c->tdd_period, (unsigned)c->scs_common);
        expected_slots = slots_numerator / 8u;
        if (expected_slots == 0u ||
            expected_slots > GNB_MAX_SLOTS_PER_FRAME ||
            c->slots_per_period != expected_slots)
            CELL_REFUSE("slots_per_period %u: the period holds %u slots", (unsigned)c->slots_per_period, expected_slots);
        for (unsigned s = 0; s < expected_slots; s++)
            if (c->slot_dir[s] > GNB_SLOT_FLEXIBLE) CELL_REFUSE("slot_dir[%u] = %u is not DL, UL or flexible", s, (unsigned)c->slot_dir[s]);
        for (unsigned s = 0; s < GNB_MAX_SLOTS_PER_FRAME; s++) {
            const uint8_t d = c->slot_dir[s % expected_slots];
            if (d == GNB_SLOT_DL) { c->slot_dl_symbols[s] = 14u; c->slot_ul_symbols[s] = 0u; }
            else if (d == GNB_SLOT_UL) { c->slot_dl_symbols[s] = 0u; c->slot_ul_symbols[s] = 14u; }
            else if (c->slot_dl_symbols[s % expected_slots] > 13u) CELL_REFUSE("slot_dl_symbols[%u] = %u: a flexible slot has at most 13 downlink symbols", s % expected_slots, (unsigned)c->slot_dl_symbols[s % expected_slots]);
            else if (c->slot_dl_symbols[s % expected_slots] + c->slot_ul_symbols[s % expected_slots] > 14u)
                CELL_REFUSE("slot %u: %u downlink and %u uplink symbols exceed the slot's 14 (TS 38.213 11.1)", s % expected_slots,
                            (unsigned)c->slot_dl_symbols[s % expected_slots], (unsigned)c->slot_ul_symbols[s % expected_slots]);
            else {
                c->slot_dl_symbols[s] = c->slot_dl_symbols[s % expected_slots];
                c->slot_ul_symbols[s] = c->slot_ul_symbols[s % expected_slots];
            }
        }
    }

    if (c->pucch_hopping_id > 1023u || c->coreset0_index > 15u || c->coreset0_tables_40mhz > 1u)
        CELL_REFUSE("pucch_hopping_id %u (<= 1023), coreset0_index %u (<= 15) or coreset0_tables_40mhz %u (0..1) out of range", (unsigned)c->pucch_hopping_id, (unsigned)c->coreset0_index, (unsigned)c->coreset0_tables_40mhz);
    coreset0 = mac_coreset0_lookup(c->coreset0_index, c->ssb_scs_khz,
                                   15u << c->scs_common, c->coreset0_tables_40mhz, c->fr2);
    if (!coreset0)
        CELL_REFUSE("CORESET#0 index %u has no row for SS/PBCH SCS %u kHz and PDCCH SCS %u kHz in the %s set (TS 38.213 13)", (unsigned)c->coreset0_index, (unsigned)c->ssb_scs_khz, 15u << c->scs_common, c->coreset0_tables_40mhz ? "40 MHz" : "5/10 MHz");
    {
        /* TS 38.213 clause 13 defines the table offset at PDCCH SCS,
         * from the smallest CORESET RB to the common RB overlapping the
         * first SS/PBCH RB. offsetToPointA is in 15 kHz resource blocks in
         * FR1 and in 60 kHz ones in FR2 (TS 38.211 7.4.3.1: N_CRB^SSB
         * "expressed in terms of 60 kHz subcarrier spacing" for a type B
         * block). */
        /* That offset runs "from the smallest RB index of the CORESET" to
         * the common RB overlapping the first SS/PBCH RB. */
        const uint32_t pdcch_scs_khz = 15u << c->scs_common;
        const uint32_t ssb_first_common_rb =
            (uint32_t)c->ssb_offset_point_a * (c->fr2 ? 60u : 15u) / pdcch_scs_khz;
        if (ssb_first_common_rb < (uint32_t)coreset0->offset_rb ||
            c->coreset0_bwp_start !=
                ssb_first_common_rb - (uint32_t)coreset0->offset_rb ||
            (uint32_t)c->coreset0_bwp_start + (uint32_t)coreset0->n_rb >
                (uint32_t)c->dl_grid_size)
            CELL_REFUSE("CORESET#0 (index %u, %u RB from BWP RB %u) does not start at the SS/PBCH common RB less its TS 38.213 13 offset, ""or runs past the %u-RB grid", (unsigned)c->coreset0_index, (unsigned)coreset0->n_rb, (unsigned)c->coreset0_bwp_start, (unsigned)c->dl_grid_size);
    }

    c->coreset0_bwp_size = coreset0->n_rb;
    c->valid = 1;
    return 0;
}
/* TS 38.211 Table 6.3.3.1-7: N_CS for preamble formats with
 * delta_f_RA = 15 * 2^mu kHz (the short/A-B formats). */
static const uint16_t k_ncs_short[16] =
    {0, 2, 4, 6, 8, 10, 12, 13, 15, 17, 19, 23, 27, 34, 46, 69};
/* Table 6.3.3.1-5: delta_f_RA = 1.25 kHz (long formats 0-2). */
static const uint16_t k_ncs_long_125[16] =
    {0, 13, 15, 18, 22, 26, 32, 38, 46, 59, 76, 93, 119, 167, 279, 419};
static const uint16_t k_ncs_long_125_a[15] =
    {15, 18, 22, 26, 32, 38, 46, 55, 68, 82, 100, 128, 158, 202, 237};
static const uint16_t k_ncs_long_125_b[13] =
    {15, 18, 22, 26, 32, 38, 46, 55, 68, 82, 100, 118, 137};

uint16_t gnb_cell_prach_num_cs(const struct gnb_cell_params *c)
{
    if (!c) return 0;
    uint8_t i = c->prach_zero_corr_conf;
    if (c->prach_sequence_length != 0) {
        /* short preamble (L_RA = 139) */
        return (i < 16u) ? k_ncs_short[i] : 0u;
    }
    if (c->prach_sub_c_spacing != 4u) return 0u;
    switch (c->restricted_set_config) {
    case 1:  return (i < 15u) ? k_ncs_long_125_a[i] : 0u;
    case 2:  return (i < 13u) ? k_ncs_long_125_b[i] : 0u;
    case 0:  return (i < 16u) ? k_ncs_long_125[i] : 0u;
    default: return 0u;
    }
}
