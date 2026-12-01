/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_radio_cfg.c - report the UE radio resources the SCHEDULER uses.
 *
 * These same resources are also encoded into the RRCSetup that tells the
 * UE where to transmit (odu/internal/sib). Nothing links the two, and a
 * mismatch is close to silent: the gNB arms a reception the UE never
 * uses, which presents as a UE that simply does not report. Exporting
 * them from the COMPILED library -- rather than letting Go read the
 * header itself -- means the check runs against the values the running
 * scheduler actually holds.
 *
 * NOTHING HERE CHOOSES A VALUE. This file used to open with a
 * g_radio_defaults initialiser holding thirteen numbers -- 8 PRBs, 13
 * symbols, a 40-slot CSI period, a K2 of 6, a 64 ms contention
 * resolution timer -- described as "what odu/internal/sib configures
 * when no operator override is supplied". That fallback is the defect
 * this file now exists without: at run time a compiled-in default is
 * indistinguishable from a value somebody chose, so a scheduler running
 * on one looks exactly like a scheduler running on the operator's
 * configuration. It is how dl_max_layers sat at 1 for a whole test
 * campaign while the RRCSetup told the UE 2, and how the CSI PRB count
 * carried a captured number under a comment claiming it was derived.
 *
 * So the configuration starts EMPTY and says so: gnb_radio_cfg_ready()
 * is false, every read logs an error naming the site, and
 * gnb_sched_reset() marks the cell unconfigured so gnb_sched_dl and
 * gnb_sched_ul refuse to schedule on it.
 */
#include "sched/gnb_pucch.h"
#include "sched/gnb_ctx.h"
#include "mac/mac_sched.h"
#include "sched/gnb_radio_cfg.h"
#include "sched/gnb_dl_layout.h"
#include "sched/gnb_ptrs.h"
#include "sched/gnb_prs.gen.h"
#include "gnb_cell.h"
/* Lines from this file are tagged with this module, so a
 * log can be filtered to one layer. */
#define GNB_LOG_MOD GNB_MOD_SCHED
#include "common/gnb_log.h"

#include <string.h>
#include <errno.h>
#include <stdatomic.h>

/* ---- what the specification fixes, as opposed to what an operator
 *      picks --------------------------------------------------------
 *
 * Two of the thirteen fields are not free numbers. The operator still
 * chooses WHICH value; the specification fixes WHICH VALUES EXIST,
 * because the cell has to broadcast the choice as an enumerant and a
 * number outside the enumeration cannot be broadcast at all. Validating
 * against these is the difference between a configuration error caught
 * at bring-up and a SIB1 the UE decodes into something else.
 */

/* ra-ContentionResolutionTimer. TS 38.331 declares it
 *   ENUMERATED { sf8, sf16, sf24, sf32, sf40, sf48, sf56, sf64 }
 * and its field description reads "The initial value for the contention
 * resolution timer ... Value sf8 corresponds to 8 subframes, value sf16
 * corresponds to 16 subframes, and so on." A subframe is 1 ms, so the
 * eight broadcastable values are these -- 8 ms apart, 8 to 64.
 *
 * TS 38.321 5.1.5 is what makes the choice load-bearing: the UE will
 * "start or restart the ra-ContentionResolutionTimer in the first
 * symbol after the end of the Msg3 transmission" and abandon the
 * attempt when it expires, so the gNB must hold the Temporary C-RNTI
 * for the value it actually broadcast and no longer. */
static const uint16_t k_ra_cont_resol_timer_ms[8] = {
    8u, 16u, 24u, 32u, 40u, 48u, 56u, 64u,
};

/* ra-ResponseWindow. TS 38.331 declares it
 *   ENUMERATED { sl1, sl2, sl4, sl8, sl10, sl20, sl40, sl80 }
 * described as "Msg2 (RAR) window length in number of slots", so a
 * window of 15 slots is not a stricter choice, it is unbroadcastable.
 *
 * TS 38.321 5.1.4 has the UE
 * "start the ra-ResponseWindow configured in RACH-ConfigCommon at the
 * first PDCCH occasion" and stop listening when it closes: the gNB has
 * to stop building RARs at the same point, so it must hold the same
 * enumerant. */
static const uint16_t k_ra_response_window_slots[8] = {
    1u, 2u, 4u, 8u, 10u, 20u, 40u, 80u,
};

/* pucch-ResourceCommon is "An entry into a 16-row table where each row
 * configures a set of cell-specific PUCCH resources/parameters"
 * (TS 38.331), i.e. INTEGER (0..15). The row number is the operator's;
 * that there are sixteen of them is not. */
#define PUCCH_RESOURCE_COMMON_ROWS 16u

/* nrofPRBs of a PUCCH format 2 resource. TS 38.331 bounds the field at
 * INTEGER (1..16); a resource of zero PRBs carries no UCI at all. The
 * VALUE inside that range is not configuration either -- see the note
 * on pucch_csi_nrof_prb in gnb_radio_cfg.h -- this only rejects a
 * transcription that lost the number. */
#define PUCCH_F2_NROF_PRB_MAX 16u

static int in_set(const uint16_t *set, unsigned n, uint16_t v)
{
    for (unsigned i = 0; i < n; i++) if (set[i] == v) return 1;
    return 0;
}

/* The live configuration. Zero until something pushes: there is no
 * second initialiser to drift away from a first one, because there is
 * no first one. */
/* This module's state, one per cell (sched/gnb_ctx.h). */
struct radio_state {
    struct gnb_radio_cfg radio;
    uint8_t configured;
    _Atomic int holds;   /* a running scheduler reads the profile in place */
};
static void radio_state_init(void *p)
{
    struct radio_state *s = p;
    (void)s;
    atomic_init(&s->holds, 0);
}
static struct radio_state *RS(void)
{
    return gnb_ctx_state(GNB_CTX_RADIO, sizeof(struct radio_state), radio_state_init);
}

const struct gnb_radio_cfg *gnb_radio_cfg_active(void)
{
    if (!RS()->configured)
        GNB_ERROR("radio-cfg-unconfigured",
                  "the scheduler was asked for the UE's radio resources "
                  "before the RRC layer pushed them: every field reads 0, "
                  "which is not a configuration. Call "
                  "bridge.ApplyRadioConfig(sib.RadioResourcesToUEConfig(activeRRC, activeSIB1)) "
                  "before the cell serves.");
    return &RS()->radio;
}

int gnb_radio_cfg_ready(void) { return RS()->configured ? 1 : 0; }

/* Reject the whole push rather than install part of it: a radio
 * configuration missing one field still LOOKS configured, and that is
 * exactly the state this file was rewritten to make impossible. */
/* Local TS 38.331 v19.3.0 clause 6.2.2, MIB systemFrameNumber field
 * description, defines a 10-bit SFN; local TS 38.211 v19.4.0 clause
 * 4.3.2 Table 4.3.2-1 gives 80 slots/frame at the highest supported
 * mu=3. Bounding a profile period to one such SFN cycle is this
 * implementation's representation policy, not an on-air periodicity
 * mandated by either specification. */
#define RADIO_PROFILE_PERIOD_SLOTS_MAX (1024u * GNB_MAX_SLOTS_PER_FRAME)

static int aggregation_level_valid(uint8_t v)
{
    return v == 1u || v == 2u || v == 4u || v == 8u || v == 16u;
}

static int x_overhead_valid(uint8_t v)
{
    return v == 0u || v == 6u || v == 12u || v == 18u;
}

static int symbol_shape_valid(uint8_t start, uint8_t count, uint16_t dmrs)
{
    if (count == 0u || start >= 14u || (uint16_t)start + count > 14u ||
        dmrs == 0u || (dmrs & ~0x3fffu) != 0u)
        return 0;
    const uint16_t used =
        (uint16_t)((((uint32_t)1u << count) - 1u) << start);
    return (dmrs & ~used) == 0u;
}
/* TS 38.331 SearchSpace nrofCandidates, each level ENUMERATED {n0, n1, n2,
 * n3, n4, n5, n6, n8}: 7 is not a count the RRCSetup can carry. */
static int nrof_candidates_ok(uint8_t n) { return n <= 8u && n != 7u; }

/* TS 38.331: "TimeAlignmentTimer ::= ENUMERATED {ms500, ms750, ms1280,
 * ms1920, ms2560, ms5120, ms10240, infinity}" - 0 stands for infinity. */
static int tat_ok(uint16_t ms)
{
    static const uint16_t v[] = { 0u, 500u, 750u, 1280u, 1920u, 2560u, 5120u, 10240u };
    for (unsigned i = 0; i < sizeof(v) / sizeof(v[0]); i++) if (v[i] == ms) return 1;
    return 0;
}

static int in_set8(const unsigned char *set, unsigned n, unsigned v)
{
    for (unsigned i = 0; i < n; i++) if (set[i] == v) return 1;
    return 0;
}

static int in_set16(const unsigned short *set, unsigned n, unsigned v)
{
    for (unsigned i = 0; i < n; i++) if (set[i] == v) return 1;
    return 0;
}

/* The downlink PRS resource against TS 38.211 7.4.1.7.3 / 7.4.1.7.4 and
 * TS 38.214 5.1.6.5 (gnb_prs.gen.h holds the clause's sets). */
static int prs_cfg_valid(const struct gnb_radio_cfg *in)
{
    int pair = 0;
    for (unsigned i = 0; i < GNB_PRS_LK_PAIRS; i++)
        if (gnb_prs_lk_pairs[i][0] == in->prs_num_symbols && gnb_prs_lk_pairs[i][1] == in->prs_comb_size) pair = 1;
    /* SPEC[TS 38.211 7.4.1.7.3]: "such that the combination"
     * ... is one of the {L_PRS, K_comb} pairs of the clause; the
     * resource-element offset is below the comb size.
     * SPEC[TS 38.211 7.4.1.7.3]: "is obtained from the higher-layer parameter dl-PRS-" */
    if (!pair || in->prs_comb_offset >= in->prs_comb_size) return 0;
    /* The resource's symbols are within the slot: dl-PRS-ResourceSymbolOffset
     * is 0..12 (SCF 3.4.2.4a firstSymbol) and l_start + L_PRS at most the
     * slot's fourteen symbols (TS 38.211 4.3.2). */
    if (in->prs_first_symbol > 12u || (unsigned)in->prs_first_symbol + in->prs_num_symbols > 14u) return 0;
    /* SPEC[TS 38.214 5.1.6.5]: "parameter has a granularity of 4 PRBs with a minimum of 24 PRBs and a maximum of 272 PRBs"
     * SPEC[TS 38.214 5.1.6.5]: "granularity of one PRB with a minimum value of 0 and a maximum value of 2176 PRBs" */
    if (in->prs_num_rbs < 24u || in->prs_num_rbs > 272u || in->prs_num_rbs % 4u != 0u || in->prs_start_rb > 2176u) return 0;
    /* The periodicity (in units of 2^mu slots), repetition factor and time
     * gap are from the sets of TS 38.211 7.4.1.7.4. */
    if (!in_set16(gnb_prs_periods, GNB_PRS_PERIODS, in->prs_period) ||
        !in_set8(gnb_prs_reps, GNB_PRS_REPS, in->prs_rep) || !in_set8(gnb_prs_gaps, GNB_PRS_GAPS, in->prs_gap)) return 0;
    /* n_ID,seq^PRS is 0..4095 (SCF 3.4.2.4a nId-PRS); -32768 is the
     * reserved power offset. */
    if (in->prs_n_id > 4095u || in->prs_power_offset == -32768) return 0;
    return 1;
}

/* ---- the checks of radio_cfg_valid ---------------------------------
 *
 * One predicate per check, listed in k_radio_checks (below) in the
 * order the profile is reported in. A predicate returns 1 when the
 * profile FAILS it, having logged why under the check's site, and 0
 * when it passes; radio_cfg_valid runs every one, so a rejected push
 * reports everything wrong with it, not the first thing. */

static int ssb_period_outside(const struct gnb_radio_cfg *in)
{
    return in->ssb_period_slots == 0u ||
           in->ssb_period_slots > RADIO_PROFILE_PERIOD_SLOTS_MAX ||
           in->sib1_period_slots == 0u ||
           in->sib1_period_slots > RADIO_PROFILE_PERIOD_SLOTS_MAX ||
           in->ssb_count == 0u || in->ssb_count > GNB_RADIO_MAX_SSB;
}

static int bad_ssb_period(const char *site, const struct gnb_radio_cfg *in)
{
    if (ssb_period_outside(in)) {
        GNB_ERROR(site,
                  "SSB period %u / SIB1 period %u slots with %u blocks is "
                  "outside the local resolved-profile range 1..%u slots "
                  "and 1..%u blocks",
                  (unsigned)in->ssb_period_slots,
                  (unsigned)in->sib1_period_slots,
                  (unsigned)in->ssb_count,
                  (unsigned)RADIO_PROFILE_PERIOD_SLOTS_MAX,
                  (unsigned)GNB_RADIO_MAX_SSB);
        return 1;
    }
    return 0;
}

/* The occasions, once the periods and the count hold. */
static int bad_ssb_occasion(const char *site, const struct gnb_radio_cfg *in)
{
    int bad = 0;
    if (ssb_period_outside(in)) return 0;
    for (unsigned j = 0; j < in->ssb_count; j++) {
        if (in->ssb_index[j] >= GNB_RADIO_MAX_SSB ||
            in->ssb_slot[j] >= in->ssb_period_slots ||
            in->ssb_slot[j] >= GNB_MAX_SLOTS_PER_FRAME ||
            in->sib1_slot[j] >= in->sib1_period_slots ||
            in->sib1_pdcch_first_symbol[j] > 13u ||
            /* Four symbols from the first (TS 38.211 7.4.3.1) must
             * fit the slot. */
            in->ssb_first_symbol[j] > 10u) {
            GNB_ERROR(site,
                      "SS/PBCH block entry %u (index %u, slot %u, first "
                      "symbol %u, SIB1 slot %u, PDCCH symbol %u) lies "
                      "outside its period or the FR1 candidate set",
                      j, (unsigned)in->ssb_index[j],
                      (unsigned)in->ssb_slot[j],
                      (unsigned)in->ssb_first_symbol[j],
                      (unsigned)in->sib1_slot[j],
                      (unsigned)in->sib1_pdcch_first_symbol[j]);
            bad = 1;
        }
    }
    return bad;
}

static int bad_msg4_profile(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->msg4_pucch_n_cce == 0u ||
        in->msg4_pucch_cce_index >= in->msg4_pucch_n_cce ||
        in->msg4_pucch_resource_indicator > 7u ||
        in->msg4_mcs > 28u || in->msg4_tpc > 3u ||
        in->msg4_time_domain_assignment > 15u) {
        GNB_ERROR(site,
                  "Msg4 resource/MCS/TPC/TDRA fields are outside their "
                  "bounded local/wire ranges");
        return 1;
    }
    return 0;
}

static int bad_common_pdcch(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->common_pdcch_start_symbol >= 14u ||
        !aggregation_level_valid(in->common_pdcch_aggregation_level) ||
        in->common_pdcch_power_control_offset_ss > 3u ||
        in->common_dci_payload_bits == 0u ||
        in->common_dci_payload_bits > 64u ||
        (uint16_t)in->common_pdcch_first_cce_index +
            in->common_pdcch_aggregation_level > 255u ||
        in->common_pdcch_candidates == 0u || in->common_pdcch_candidates > 8u) {
        GNB_ERROR(site,
                  "common PDCCH symbol/aggregation/CCE/power/DCI-width profile is invalid");
        return 1;
    }
    return 0;
}

/* The UE-specific search space is optional (dci11_bits 0); when it
 * is projected, every width it names must be one the encoders and
 * the UE can agree on. */
static int bad_ue_search_space(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->dci11_bits != 0u &&
        (in->coreset1_n_cce == 0u || in->coreset1_duration == 0u || in->coreset1_duration > 3u ||
         in->coreset1_freq_domain == 0u || in->coreset1_freq_domain >> 45 ||
         in->ss5_first_symbol > 13u ||
         (in->ss5_al1_candidates == 0u && in->ss5_al2_candidates == 0u && in->ss5_al4_candidates == 0u &&
          in->ss5_al8_candidates == 0u && in->ss5_al16_candidates == 0u) ||
         !nrof_candidates_ok(in->ss5_al1_candidates) || !nrof_candidates_ok(in->ss5_al2_candidates) ||
         !nrof_candidates_ok(in->ss5_al4_candidates) || !nrof_candidates_ok(in->ss5_al8_candidates) ||
         !nrof_candidates_ok(in->ss5_al16_candidates) || !tat_ok(in->time_alignment_timer_ms) ||
         in->pdsch_mcs_table >= MAC_CQI_TABLES || in->pusch_mcs_table >= MAC_CQI_TABLES ||
         in->cqi_table >= MAC_CQI_TABLES ||
         in->dl_data_to_ul_ack_count == 0u || in->dl_data_to_ul_ack_count > 8u ||
         in->dci11_bits > 64u || in->dci01_bits == 0u || in->dci01_bits > 64u ||
         in->dci11_tda_bits > 4u || in->dci11_dai_bits > 2u || in->dci11_k1_bits > 3u ||
         in->dci11_ap_bits < 4u || in->dci11_ap_bits > 6u ||
         in->dci01_tda_bits > 4u || in->dci01_fh_bits > 1u || in->dci01_dai_bits > 2u ||
         in->dci01_ap_bits > 5u || in->dci01_csi_bits > 6u)) {
        GNB_ERROR(site,
                  "the UE-specific search space / DCI 0_1-1_1 width profile is invalid");
        return 1;
    }
    return 0;
}

static int bad_sib1_resource(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->sib1_min_rb_size == 0u || in->sib1_mcs > 28u ||
        in->sib1_time_domain_assignment > 15u ||
        (uint32_t)in->sib1_rb_start + in->sib1_min_rb_size > 275u ||
        !symbol_shape_valid(in->sib1_pdsch_start_symbol,
                            in->sib1_pdsch_num_symbols,
                            in->sib1_pdsch_dmrs_symb_pos) ||
        in->sib1_pdsch_num_dmrs_cdm_groups == 0u ||
        in->sib1_pdsch_num_dmrs_cdm_groups > 3u) {
        GNB_ERROR(site,
                  "SIB1 RB/MCS/TDRA/symbol/DMRS profile is invalid");
        return 1;
    }
    return 0;
}

static int bad_dl_resource(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->dl_data_rb_start >= 275u ||
        in->dl_data_time_domain_assignment > 15u ||
        !symbol_shape_valid(in->dl_data_start_symbol,
                            in->dl_data_num_symbols,
                            in->dl_data_dmrs_symb_pos) ||
        (in->dci11_bits != 0u &&
         !symbol_shape_valid(in->dl_data_start_symbol,
                             in->dl_data_num_symbols,
                             in->dl_data_dedicated_dmrs_symb_pos)) ||
        in->dl_data_num_dmrs_cdm_groups == 0u ||
        in->dl_data_num_dmrs_cdm_groups > 3u ||
        !x_overhead_valid(in->dl_data_x_overhead) ||
        in->dl_data_tpc > 3u ||
        in->dl_data_pucch_resource_indicator > 7u) {
        GNB_ERROR(site,
                  "shared DL RB/TDRA/symbol/DMRS/xOverhead profile is invalid");
        return 1;
    }
    return 0;
}

/* The signalled PDSCH row list: rows inside the slot, and the rows
 * the scheduler sends with among them, with their shapes. */
static int pdsch_list_ok(const struct gnb_radio_cfg *in)
{
    int list_ok = in->pdsch_list_count != 0u && in->pdsch_list_count <= GNB_RADIO_MAX_PDSCH_TDA;
    for (unsigned i = 0; list_ok && i < in->pdsch_list_count; i++)
        list_ok = in->pdsch_list_length[i] != 0u && in->pdsch_list_start[i] + in->pdsch_list_length[i] <= 14u;
    list_ok = list_ok && in->dl_data_time_domain_assignment < in->pdsch_list_count &&
              in->pdsch_list_start[in->dl_data_time_domain_assignment] == in->dl_data_start_symbol &&
              in->pdsch_list_length[in->dl_data_time_domain_assignment] == in->dl_data_num_symbols &&
              in->rar_time_domain_assignment < in->pdsch_list_count &&
              in->msg4_time_domain_assignment < in->pdsch_list_count;
    if (list_ok && in->dl_special_num_symbols != 0u)
        list_ok = in->dl_special_time_domain_assignment < in->pdsch_list_count &&
                  in->pdsch_list_start[in->dl_special_time_domain_assignment] == in->dl_special_start_symbol &&
                  in->pdsch_list_length[in->dl_special_time_domain_assignment] == in->dl_special_num_symbols;
    return list_ok;
}

/* The RAR and the Msg4 go out on the rows their DCIs name (TS 38.214
 * 5.1.2.1), which must be rows whose DM-RS the configuration gives. */
static int bad_ra_row(const char *site, const struct gnb_radio_cfg *in)
{
    struct gnb_pdsch_row row;
    if (pdsch_list_ok(in) && (gnb_radio_list_row(in, in->rar_time_domain_assignment, &row) != 0 ||
                              gnb_radio_list_row(in, in->msg4_time_domain_assignment, &row) != 0)) {
        GNB_ERROR(site,
                  "the RAR row %u / Msg4 row %u is neither the data row %u nor the special row, "
                  "so no DM-RS positions are configured for it",
                  (unsigned)in->rar_time_domain_assignment + 1u, (unsigned)in->msg4_time_domain_assignment + 1u,
                  (unsigned)in->dl_data_time_domain_assignment + 1u);
        return 1;
    }
    return 0;
}

static int bad_pdsch_list(const char *site, const struct gnb_radio_cfg *in)
{
    if (!pdsch_list_ok(in)) {
        GNB_ERROR(site,
                  "the PDSCH row list (%u rows) does not hold the rows the scheduler sends with, or a row leaves the slot",
                  (unsigned)in->pdsch_list_count);
        return 1;
    }
    return 0;
}

/* DRX-Config (TS 38.331): the long cycle holds the start offset and is a
 * multiple of the short one ("If drx-ShortCycle is configured, the
 * value of drx-LongCycle shall be a multiple of the drx-ShortCycle
 * value"), the timers in their fields' ranges. */
static int bad_drx(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->drx_configured > 1u ||
        (in->drx_configured &&
         (in->drx_long_cycle_ms == 0u || in->drx_start_offset_ms >= in->drx_long_cycle_ms ||
          (in->drx_short_cycle_ms && (in->drx_long_cycle_ms % in->drx_short_cycle_ms != 0u ||
                                      in->drx_short_cycle_timer == 0u || in->drx_short_cycle_timer > 16u)) ||
          (!in->drx_short_cycle_ms && in->drx_short_cycle_timer) ||
          in->drx_on_duration_x32 == 0u || in->drx_slot_offset_x32 > 31u ||
          in->drx_harq_rtt_sym_dl > 56u || in->drx_harq_rtt_sym_ul > 56u))) {
        GNB_ERROR(site, "DRX-Config: long cycle %u ms offset %u, short cycle %u ms x %u, onDuration %u/32 ms, "
                  "slot offset %u/32 ms, HARQ RTT %u/%u symbols (TS 38.331)", (unsigned)in->drx_long_cycle_ms,
                  (unsigned)in->drx_start_offset_ms, (unsigned)in->drx_short_cycle_ms, (unsigned)in->drx_short_cycle_timer,
                  (unsigned)in->drx_on_duration_x32, (unsigned)in->drx_slot_offset_x32,
                  (unsigned)in->drx_harq_rtt_sym_dl, (unsigned)in->drx_harq_rtt_sym_ul);
        return 1;
    }
    return 0;
}

/* CSI-RS for tracking (TS 38.214 5.1.6.1.1): the four resources sit in
 * two consecutive slots at l and l + 4, "l in {4,8}, l in {5,9}, or
 * l in {6,10} for frequency range 1 and frequency range 2"; each is a
 * single-port resource of density three (row 1 of TS 38.211 Table
 * 7.4.1.5.3-1), and CSI-FrequencyOccupation carries at least 24 RBs in
 * multiples of four. */
static int bad_trs(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->trs_configured > 1u ||
        (in->trs_configured &&
         (in->trs_first_symbol < 4u || in->trs_first_symbol > 6u ||
          in->trs_period_slots == 0u || in->trs_offset_slots + 1u >= in->trs_period_slots ||
          in->trs_nrof_rbs < 24u || in->trs_nrof_rbs % 4u != 0u ||
          in->trs_freq_domain_bitmap == 0u || in->trs_freq_domain_bitmap > 0xfu))) {
        GNB_ERROR(site, "TRS: first symbol %u (4..6), period %u slots offset %u, %u RBs from %u, "
                  "frequencyDomainAllocation %#x (TS 38.214 5.1.6.1.1)", (unsigned)in->trs_first_symbol,
                  (unsigned)in->trs_period_slots, (unsigned)in->trs_offset_slots, (unsigned)in->trs_nrof_rbs,
                  (unsigned)in->trs_start_rb, (unsigned)in->trs_freq_domain_bitmap);
        return 1;
    }
    return 0;
}

/* SPEC[TS 38.212 7.3.1.2.2]: "HARQ process number - 5 bits if higher layer parameter harq-ProcessNumberSizeDCI-1-1 or harq-" */
static int bad_harq(const char *site, const struct gnb_radio_cfg *in)
{
    if ((in->dci_harq_bits != 4u && in->dci_harq_bits != 5u) || in->ul_harq_mode_configured > 1u ||
        in->dl_harq_feedback_disabled_configured > 1u) {
        GNB_ERROR(site, "DCI HARQ process number field of %u bits (4 or 5), uplinkHARQ-mode %u",
                  (unsigned)in->dci_harq_bits, (unsigned)in->ul_harq_mode_configured);
        return 1;
    }
    return 0;
}

static int bad_prs(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->prs_configured > 1u || (in->prs_configured && !prs_cfg_valid(in))) {
        GNB_ERROR(site, "PRS: L_PRS %u from symbol %u, comb %u offset %u, %u RBs from %u, period %u x 2^mu "
                  "slots, repetition %u gap %u, n_ID %u, power offset %d (TS 38.211 7.4.1.7, TS 38.214 5.1.6.5)",
                  (unsigned)in->prs_num_symbols, (unsigned)in->prs_first_symbol, (unsigned)in->prs_comb_size,
                  (unsigned)in->prs_comb_offset, (unsigned)in->prs_num_rbs, (unsigned)in->prs_start_rb,
                  (unsigned)in->prs_period, (unsigned)in->prs_rep, (unsigned)in->prs_gap, (unsigned)in->prs_n_id,
                  (int)in->prs_power_offset);
        return 1;
    }
    return 0;
}

/* PTRS-DownlinkConfig / PTRS-UplinkConfig (TS 38.331, TS 38.214 5.1.6.3 /
 * 6.2.3.1): frequencyDensity "SIZE (2) OF INTEGER (1..276)", timeDensity
 * "SIZE (3) OF INTEGER (0..29)" in ascending order, the MCS thresholds
 * within the configured table ("provides the parameters ptrs-MCSi,
 * i=1,2,3 and with values in range 0-29 when MCS Table 5.1.3.1-1 or MCS
 * Table 5.1.3.1-3 is used and 0-28 when MCS Table 5.1.3.1-2 is used");
 * epre-Ratio 0..3,
 * resourceElementOffset offset00..offset11, ptrs-Power p00/p01 (p10 and
 * p11 are Reserved in Table 6.2.3.1-3). An uplink PT-RS takes one port
 * per layer up to maxNrofPorts (1 or 2); with two ports the DCI 0_1
 * carries the two-bit PTRS-DMRS association (TS 38.212 7.3.1.1.2),
 * and with one it carries none. The two directions (d 0 downlink, 1
 * uplink) are two checks of one predicate. */
static int bad_ptrs_dir(const char *site, const struct gnb_radio_cfg *in, unsigned d)
{
    const struct { uint8_t on, fn, tn, re, x; const uint16_t *f; const uint8_t *t; uint8_t table; const char *dir; } pt[2] = {
        { in->ptrs_dl_configured, in->ptrs_dl_freq_count, in->ptrs_dl_time_count, in->ptrs_dl_re_offset,
          in->ptrs_dl_epre_ratio, in->ptrs_dl_freq, in->ptrs_dl_time, in->pdsch_mcs_table, "downlink" },
        { in->ptrs_ul_configured, in->ptrs_ul_freq_count, in->ptrs_ul_time_count, in->ptrs_ul_re_offset,
          in->ptrs_ul_power, in->ptrs_ul_freq, in->ptrs_ul_time, in->pusch_mcs_table, "uplink" },
    };
    const uint8_t top = gnb_ptrs_mcs4(pt[d].table);
    const int bad = pt[d].on > 1u ||
        (pt[d].on && ((pt[d].fn != 0u && pt[d].fn != 2u) || (pt[d].tn != 0u && pt[d].tn != 3u) || pt[d].re > 3u ||
                      pt[d].x > (d == 0u ? 3u : 1u) ||
                      (pt[d].fn && (pt[d].f[0] < 1u || pt[d].f[1] > 276u || pt[d].f[0] > pt[d].f[1])) ||
                      (pt[d].tn && (pt[d].t[0] > pt[d].t[1] || pt[d].t[1] > pt[d].t[2] || pt[d].t[2] > top)) ||
                      (d == 1u && (in->ptrs_ul_max_ports == 0u || in->ptrs_ul_max_ports > 2u ||
                                   in->ptrs_ul_max_ports > in->pusch_max_rank)))) ||
        /* The transform-precoded part stands on its own: the
         * thresholds of sampleDensity ascend, and it needs the
         * cell's PUSCH to be transform precoded at all (TS 38.214
         * 6.2.3.2), whether or not the other part is configured. */
        (d == 1u && (in->ptrs_ul_tp_configured > 1u ||
                     (in->ptrs_ul_tp_configured &&
                      (in->ptrs_ul_tp_sample_density[1] < in->ptrs_ul_tp_sample_density[0] ||
                       in->ptrs_ul_tp_sample_density[2] < in->ptrs_ul_tp_sample_density[1] ||
                       in->ptrs_ul_tp_sample_density[3] < in->ptrs_ul_tp_sample_density[2] ||
                       in->ptrs_ul_tp_sample_density[4] < in->ptrs_ul_tp_sample_density[3] ||
                       in->ptrs_ul_tp_time_density > 1u ||
                       (in->pusch_transform_precoder != 1u && in->ul_transform_precoding != 0u))) ||
                     /* DCI 0_1's PTRS-DMRS association: two bits with two
                      * ports, none otherwise - and none without an uplink
                      * PT-RS (TS 38.212 7.3.1.1.2). */
                     in->dci01_ptrs_dmrs_bits !=
                         (pt[d].on && in->ptrs_ul_max_ports == 2u ? 2u : 0u)));
    if (bad) {
        GNB_ERROR(site, "%s PT-RS: frequencyDensity %u of {%u,%u}, timeDensity %u of {%u,%u,%u} "
                  "(MCS up to %u), resourceElementOffset %u, %s %u, maxRank %u (TS 38.331 PTRS-DownlinkConfig / PTRS-UplinkConfig)",
                  pt[d].dir, (unsigned)pt[d].fn, (unsigned)pt[d].f[0], (unsigned)pt[d].f[1], (unsigned)pt[d].tn,
                  (unsigned)pt[d].t[0], (unsigned)pt[d].t[1], (unsigned)pt[d].t[2], (unsigned)top, (unsigned)pt[d].re,
                  d == 0u ? "epre-Ratio" : "ptrs-Power", (unsigned)pt[d].x, (unsigned)in->pusch_max_rank);
        return 1;
    }
    return 0;
}

static int bad_ptrs_dl(const char *site, const struct gnb_radio_cfg *in) { return bad_ptrs_dir(site, in, 0u); }
static int bad_ptrs_ul(const char *site, const struct gnb_radio_cfg *in) { return bad_ptrs_dir(site, in, 1u); }

/* The HARQ-ACK codebook and the DAI fields it sizes (TS 38.212
 * 7.3.1.2.2: "2 bits if only one serving cell is configured in the DL
 * and the higher layer parameter pdsch-HARQ-ACK-Codebook=dynamic";
 * 7.3.1.1.2: "1 bit for semi-static HARQ-ACK codebook"). */
/* resourceAllocation {type0, type1, dynamicSwitch}, rbg-Size {config1, config2} (TS 38.331). */
static int bad_resource_allocation(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pdsch_resource_allocation > 2u || in->pdsch_rbg_size > 1u ||
        in->pusch_resource_allocation > 2u || in->pusch_rbg_size > 1u) {
        GNB_ERROR(site,
                  "resourceAllocation pdsch %u / pusch %u is not type0 (0), type1 (1) or dynamicSwitch (2), or rbg-Size "
                  "pdsch %u / pusch %u is not config1 (0) or config2 (1)",
                  (unsigned)in->pdsch_resource_allocation, (unsigned)in->pusch_resource_allocation,
                  (unsigned)in->pdsch_rbg_size, (unsigned)in->pusch_rbg_size);
        return 1;
    }
    return 0;
}

static int bad_harq_ack_codebook(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pdsch_harq_ack_codebook > 1u ||
        (in->dci11_bits != 0u &&
         (in->dci11_dai_bits != (in->pdsch_harq_ack_codebook ? 2u : 0u) ||
          in->dci01_dai_bits != (in->pdsch_harq_ack_codebook ? 2u : 1u)))) {
        GNB_ERROR(site,
                  "pdsch-HARQ-ACK-Codebook %u with DAI widths %u (DCI 1_1) / %u (DCI 0_1) (TS 38.212 7.3.1)",
                  (unsigned)in->pdsch_harq_ack_codebook, (unsigned)in->dci11_dai_bits, (unsigned)in->dci01_dai_bits);
        return 1;
    }
    return 0;
}

/* The special slot's row, when the list has one: a mapping type A
 * shape with its own DM-RS masks inside it. */
static int bad_dl_special_row(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->dl_special_num_symbols != 0u &&
        (in->dl_special_time_domain_assignment > 15u ||
         !symbol_shape_valid(in->dl_special_start_symbol, in->dl_special_num_symbols, in->dl_special_dmrs_symb_pos) ||
         (in->dci11_bits != 0u &&
          !symbol_shape_valid(in->dl_special_start_symbol, in->dl_special_num_symbols,
                              in->dl_special_dedicated_dmrs_symb_pos)) ||
         (in->pdsch_dmrs_max_length == 2u && in->dci11_bits != 0u &&
          !symbol_shape_valid(in->dl_special_start_symbol, in->dl_special_num_symbols,
                              in->dl_special_dedicated_dmrs2_symb_pos)))) {
        GNB_ERROR(site,
                  "special-slot PDSCH row %u, symbols [%u,%u), DM-RS %#x / %#x / %#x is invalid",
                  (unsigned)in->dl_special_time_domain_assignment, (unsigned)in->dl_special_start_symbol,
                  (unsigned)(in->dl_special_start_symbol + in->dl_special_num_symbols),
                  (unsigned)in->dl_special_dmrs_symb_pos, (unsigned)in->dl_special_dedicated_dmrs_symb_pos,
                  (unsigned)in->dl_special_dedicated_dmrs2_symb_pos);
        return 1;
    }
    return 0;
}

/* The dedicated DM-RS configuration and the codeword count
 * (TS 38.331 DMRS-DownlinkConfig, PDSCH-Config): a double-symbol
 * mask exists exactly when maxLength is 2, the second block's DCI
 * fields exactly when two codewords are configured. */
static int bad_dl_dmrs_codewords(const char *site, const struct gnb_radio_cfg *in)
{
    if ((in->pdsch_dmrs_type != 1u && in->pdsch_dmrs_type != 2u) ||
        (in->pdsch_dmrs_max_length != 1u && in->pdsch_dmrs_max_length != 2u) ||
        (in->pdsch_max_codewords != 1u && in->pdsch_max_codewords != 2u) ||
        ((in->pdsch_dmrs_max_length == 2u) != (in->dl_data_dedicated_dmrs2_symb_pos != 0u)) ||
        (in->pdsch_dmrs_max_length == 2u && in->dci11_bits != 0u &&
         !symbol_shape_valid(in->dl_data_start_symbol, in->dl_data_num_symbols,
                             in->dl_data_dedicated_dmrs2_symb_pos)) ||
        in->dci11_tb2_bits != (in->pdsch_max_codewords == 2u ? 8u : 0u)) {
        GNB_ERROR(site,
                  "dedicated DM-RS type %u / maxLength %u, double-symbol mask %#x, "
                  "%u codeword(s), DCI 1_1 transport-block-2 bits %u are inconsistent",
                  (unsigned)in->pdsch_dmrs_type, (unsigned)in->pdsch_dmrs_max_length,
                  (unsigned)in->dl_data_dedicated_dmrs2_symb_pos,
                  (unsigned)in->pdsch_max_codewords, (unsigned)in->dci11_tb2_bits);
        return 1;
    }
    return 0;
}

/* The uplink codebook: the precoding-field width the RRC projection
 * derived must be the one the tables give for the SRS ports, maxRank
 * and codebookSubset (TS 38.212 7.3.1.1.2); the antenna-port field
 * is the 3-bit one of dmrs-Type 1 / maxLength 1 (Tables -8..-11),
 * the uplink DM-RS this build configures - the 2-bit one of Table
 * 7.3.1.1.2-6 with transform precoding, which carries one layer (TS
 * 38.211 6.3.1.4) and no DMRS sequence initialization bit ("0 bit if
 * transform precoder is enabled by higher layers"). A DCI 0_1 PUSCH is
 * transform-precoded by PUSCH-Config transformPrecoder, or by
 * msg3-transformPrecoder without one (TS 38.214 6.1.3). */
static int bad_ul_codebook(const char *site, const struct gnb_radio_cfg *in)
{
    const int tp01 = in->pusch_transform_precoder == 1u ||
                     (in->pusch_transform_precoder == 0u && in->ul_transform_precoding == 0u);
    if (in->dci01_bits != 0u &&
        (in->pusch_max_rank < 1u || in->pusch_max_rank > 4u || in->pusch_codebook_subset > 2u ||
         (tp01 && in->pusch_max_rank != 1u) ||
         in->dci01_prec_bits != gnb_ul_precoding_bits(in->srs_nrof_ports, in->pusch_max_rank, in->pusch_codebook_subset) ||
         in->dci01_ap_bits != (tp01 ? 2u : gnb_ul_ap_field_bits(1u, 1u)) ||
         in->dci01_dmrs_bits != (tp01 ? 0u : 1u))) {
        GNB_ERROR(site,
                  "srs ports %u, maxRank %u, codebookSubset %u give a precoding field of %u bits "
                  "(TS 38.212 7.3.1.1.2), the configuration says %u; antenna-port field %u, DMRS "
                  "initialization %u, transform precoding %d",
                  (unsigned)in->srs_nrof_ports, (unsigned)in->pusch_max_rank, (unsigned)in->pusch_codebook_subset,
                  (unsigned)gnb_ul_precoding_bits(in->srs_nrof_ports, in->pusch_max_rank, in->pusch_codebook_subset),
                  (unsigned)in->dci01_prec_bits, (unsigned)in->dci01_ap_bits, (unsigned)in->dci01_dmrs_bits, tp01);
        return 1;
    }
    return 0;
}

/* uci-OnPUSCH: SCF 222.10.00 Table 3.4.3.2-6 carries betaOffset-HARQ-ACK
 * as "Value: 0->15" and betaOffset-CSI-part1/2 as "Value: 0->18"
 * (the rows of TS 38.213 Tables 9.3-1 / 9.3-2 below their Reserved
 * entries); alphaScaling "Value: 0 = 0.5 ... 3=1". */
static int bad_uci_on_pusch(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->uci_on_pusch_scaling > 3u ||
        in->beta_offset_ack_index1 > 15u || in->beta_offset_ack_index2 > 15u || in->beta_offset_ack_index3 > 15u ||
        in->beta_offset_csi_part1_index1 > 18u || in->beta_offset_csi_part1_index2 > 18u ||
        in->beta_offset_csi_part2_index1 > 18u || in->beta_offset_csi_part2_index2 > 18u) {
        GNB_ERROR(site,
                  "uci-OnPUSCH scaling %u, betaOffsetACK indexes %u/%u/%u, CSI part 1 %u/%u, part 2 %u/%u: "
                  "scaling is 0..3, HARQ-ACK indexes 0..15 and CSI indexes 0..18 (SCF 222.10.00 Table 3.4.3.2-6)",
                  (unsigned)in->uci_on_pusch_scaling, (unsigned)in->beta_offset_ack_index1,
                  (unsigned)in->beta_offset_ack_index2, (unsigned)in->beta_offset_ack_index3,
                  (unsigned)in->beta_offset_csi_part1_index1, (unsigned)in->beta_offset_csi_part1_index2,
                  (unsigned)in->beta_offset_csi_part2_index1, (unsigned)in->beta_offset_csi_part2_index2);
        return 1;
    }
    return 0;
}

/* The CSI report shape: CRI, RI, then at least the first block's
 * four-bit wideband CQI (TS 38.212 Table 6.3.1.1.2-3). */
static int bad_csi_report(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_ri_bits > 3u || in->csi_max_rank < 1u || in->csi_max_rank > 8u ||
        in->csi_report_bits < (uint16_t)(in->csi_cri_bits + in->csi_ri_bits + 4u) ||
        /* Part 2 is a share of the report, and part 1 still carries the
         * CRI, the rank indicator and the first codeword's CQI
         * (TS 38.212 6.3.1.1.2). */
        (uint32_t)in->csi_part2_bits + in->csi_cri_bits + in->csi_ri_bits + 4u > in->csi_report_bits) {
        GNB_ERROR(site,
                  "CSI report of %u bits (CRI %u, RI %u, ranks up to %u) cannot carry the "
                  "wideband CQI (TS 38.212 6.3.1.1.2)",
                  (unsigned)in->csi_report_bits, (unsigned)in->csi_cri_bits,
                  (unsigned)in->csi_ri_bits, (unsigned)in->csi_max_rank);
        return 1;
    }
    return 0;
}

static int bad_rar_resource(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->rar_rb_step == 0u || in->rar_rb_step > 275u ||
        (uint32_t)in->rar_rb_start + in->rar_rb_step > 275u ||
        in->rar_max_rb_size < in->rar_rb_step ||
        in->rar_max_rb_size > 275u ||
        in->rar_mcs > 28u || in->rar_time_domain_assignment > 15u ||
        in->rar_tb_scaling > 2u) {
        GNB_ERROR(site,
                  "RAR PRB/MCS/TDRA/TB-scaling profile is invalid");
        return 1;
    }
    return 0;
}

static int bad_ul_resource(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->ul_data_rb_start >= 275u ||
        !symbol_shape_valid(in->ul_data_start_symbol,
                            in->ul_data_num_symbols,
                            in->ul_data_dmrs_symb_pos) ||
        in->ul_data_num_dmrs_cdm_groups == 0u ||
        in->ul_data_num_dmrs_cdm_groups > 3u ||
        in->ul_transform_precoding > 1u || in->pusch_transform_precoder > 2u || in->pusch_tp_pi2bpsk > 1u ||
        in->pusch_mcs_table_tp > 1u || in->dci01_dmrs_bits > 1u ||
        !x_overhead_valid(in->ul_data_x_overhead) ||
        /* A hopping Msg3 has a second hop (TS 38.213 Table 8.3-1) the PUSCH
         * PDU of this nFAPI profile cannot name: its maintenance block
         * carries no second-hop PRB (codecs/tools/nfapigen/definitions/
         * p7_pdus.json), so the PHY would receive where the UE did not send. */
        in->msg3_frequency_hopping != 0u ||
        in->msg3_csi_request > 1u) {
        GNB_ERROR(site,
                  "shared UL TDRA/symbol/DMRS/xOverhead/Msg3 profile is invalid");
        return 1;
    }
    return 0;
}

static int bad_csi_pucch_shape(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pucch_csi_num_symbols == 0u ||
        (uint16_t)in->pucch_csi_start_symbol +
            in->pucch_csi_num_symbols > 14u ||
        in->pucch_csi_freq_hop > 1u ||
        in->pucch_csi_second_hop_prb >= 275u ||
        (!in->pucch_csi_freq_hop &&
         in->pucch_csi_second_hop_prb != in->pucch_csi_prb)) {
        GNB_ERROR(site,
                  "CSI PUCCH symbol/hopping profile is invalid");
        return 1;
    }
    return 0;
}

/* The dedicated resource of PUCCH resource set 0 (TS 38.213 9.2.1):
 * format 0 on one or two symbols, or format 1 on a length TS 38.211
 * Table 6.3.2.4.1-1 has - the table gives the orthogonal sequences
 * the resource carries, and a length outside it has none. */
static int bad_dedicated_pucch(const char *site, const struct gnb_radio_cfg *in)
{
    if ((in->pucch_ded_format != 0u && in->pucch_ded_format != 1u) ||
        (in->pucch_ded_format == 0u && (in->pucch_ded_num_symbols == 0u || in->pucch_ded_num_symbols > 2u)) ||
        (in->pucch_ded_format == 1u && gnb_pucch_f1_occ_count(in->pucch_ded_num_symbols) == 0u) ||
        (uint16_t)in->pucch_ded_sym + in->pucch_ded_num_symbols > 14u) {
        GNB_ERROR(site,
                  "PUCCH format %u on %u symbols from symbol %u is not a resource of set 0",
                  (unsigned)in->pucch_ded_format, (unsigned)in->pucch_ded_num_symbols,
                  (unsigned)in->pucch_ded_sym);
        return 1;
    }
    return 0;
}

/* The resource of PUCCH resource set 1 (TS 38.213 9.2.1): format 2,
 * or format 3 on a length TS 38.211 Table 6.4.1.3.3.2-1 has and a
 * resource-block count a transform-precoded channel may use. */
static int bad_csi_pucch_format(const char *site, const struct gnb_radio_cfg *in)
{
    if ((in->pucch_csi_format < 2u || in->pucch_csi_format > 4u) ||
        in->pucch_csi_add_dmrs > 1u || in->pucch_csi_pi2bpsk > 1u ||
        (in->pucch_csi_format == 2u && (in->pucch_csi_add_dmrs || in->pucch_csi_pi2bpsk)) ||
        (in->pucch_csi_format != 4u && (in->pucch_csi_occ_len || in->pucch_csi_occ_idx)) ||
        ((in->pucch_csi_format == 3u || in->pucch_csi_format == 4u) &&
         gnb_pucch_f3_uci_symbols(in->pucch_csi_num_symbols, in->pucch_csi_add_dmrs,
                                  in->pucch_csi_freq_hop) == 0u) ||
        (in->pucch_csi_format == 3u && !gnb_pucch_prbs_dft_ok(in->pucch_csi_nrof_prb)) ||
        /* Format 4 is one resource block, and its pre-DFT orthogonal
         * cover code is n2 or n4 with an index inside it (TS 38.331
         * PUCCH-format4). */
        (in->pucch_csi_format == 4u &&
         (in->pucch_csi_nrof_prb != 1u ||
          (in->pucch_csi_occ_len != 2u && in->pucch_csi_occ_len != 4u) ||
          in->pucch_csi_occ_idx >= in->pucch_csi_occ_len))) {
        GNB_ERROR(site,
                  "PUCCH format %u on %u symbols over %u resource blocks is not a resource of set 1",
                  (unsigned)in->pucch_csi_format, (unsigned)in->pucch_csi_num_symbols,
                  (unsigned)in->pucch_csi_nrof_prb);
        return 1;
    }
    return 0;
}

static int bad_csi_pucch_blocks(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pucch_csi_resources == 0u || in->pucch_csi_resources > GNB_CSI_MAX_BLOCKS ||
        in->csi_report_period > GNB_CSI_MAX_SLOTS || in->pucch_csi_prb_stride < in->pucch_csi_nrof_prb ||
        (uint32_t)in->pucch_csi_prb + (uint32_t)(in->pucch_csi_resources - 1u) * in->pucch_csi_prb_stride +
            in->pucch_csi_nrof_prb > 275u) {
        GNB_ERROR(site,
                  "%u format-2 blocks of %u PRB, %u apart from PRB %u do not form a resource list",
                  (unsigned)in->pucch_csi_resources, (unsigned)in->pucch_csi_nrof_prb,
                  (unsigned)in->pucch_csi_prb_stride, (unsigned)in->pucch_csi_prb);
        return 1;
    }
    return 0;
}

/* The PRBs of the dedicated format-0 pool: one unless configured. */
static unsigned pucch_ded_n(const struct gnb_radio_cfg *in)
{
    return in->pucch_ded_nrof_prb ? in->pucch_ded_nrof_prb : 1u;
}

/* The dedicated format-0 resource and the format-2 blocks are
 * different PUCCH resources of one UE's PUCCH-Config and of different
 * UEs: on shared symbols their PRBs must not meet (TS 38.211 6.3.2:
 * formats 0 and 2 have no common multiplexing). */
static int bad_pucch_resources_overlap(const char *site, const struct gnb_radio_cfg *in)
{
    int bad = 0;
    const unsigned ded_lo = in->pucch_ded_sym;
    const unsigned ded_hi = ded_lo + (in->pucch_ded_num_symbols ? in->pucch_ded_num_symbols : 1u);
    const unsigned csi_lo = in->pucch_csi_start_symbol, csi_hi = csi_lo + in->pucch_csi_num_symbols;
    const unsigned ded_n = pucch_ded_n(in);
    if (ded_lo < csi_hi && csi_lo < ded_hi && in->pucch_csi_prb_stride != 0u)
        for (unsigned j = 0; j < in->pucch_csi_resources; j++) {
            const unsigned lo = in->pucch_csi_prb + j * in->pucch_csi_prb_stride;
            if (in->pucch_ded_prb < lo + in->pucch_csi_nrof_prb && lo < in->pucch_ded_prb + ded_n) {
                GNB_ERROR(site,
                          "format-2 block %u (PRB %u..%u) holds a PRB of the dedicated format-0 pool %u..%u on the same symbol",
                          j, lo, lo + in->pucch_csi_nrof_prb - 1u, (unsigned)in->pucch_ded_prb,
                          (unsigned)in->pucch_ded_prb + ded_n - 1u);
                bad = 1;
            }
        }
    return bad;
}

static int bad_pucch_pool(const char *site, const struct gnb_radio_cfg *in)
{
    const unsigned ded_n = pucch_ded_n(in);
    if (ded_n > PUCCH_F0_MAX_PRB || (unsigned)in->pucch_ded_prb + ded_n > 275u) {
        GNB_ERROR(site, "the dedicated format-0 pool of %u PRBs from %u: at most %u PRBs "
                  "(one shift per UE of %u) and inside 275", ded_n, (unsigned)in->pucch_ded_prb,
                  (unsigned)PUCCH_F0_MAX_PRB, (unsigned)GNB_MAX_UES);
        return 1;
    }
    return 0;
}

static int bad_srs_resource(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->srs_config_index > 63u ||
        in->srs_bandwidth_index > 3u ||
        in->srs_bandwidth_size == 0u ||
        (uint32_t)in->srs_bandwidth_start + in->srs_bandwidth_size > 275u ||
        in->srs_sequence_number > 1u ||
        in->srs_usage == 0u || (in->srs_usage & ~0x0fu) != 0u ||
        (in->srs_usage & (in->srs_usage - 1u)) != 0u ||
        in->srs_report_prg_size == 0u ||
        in->srs_report_prg_size > 275u) {
        GNB_ERROR(site,
                  "SRS bandwidth/sequence/usage/report profile is invalid");
        return 1;
    }
    return 0;
}

/* The configured SRS resource (TS 38.211 6.4.1.4: N_ap in {1,2,4},
 * N_symb in {1,2,4}, R <= N_symb, K_TC in {2,4}, l0 + N_symb within
 * the slot; TS 38.331 SRS-ResourceSet aperiodic: trigger 1..3,
 * slotOffset 1..32). */
static int bad_srs_shape(const char *site, const struct gnb_radio_cfg *in)
{
    if ((in->srs_nrof_ports != 1u && in->srs_nrof_ports != 2u && in->srs_nrof_ports != 4u) ||
        (in->srs_nrof_symbols != 1u && in->srs_nrof_symbols != 2u && in->srs_nrof_symbols != 4u) ||
        (in->srs_repetition != 1u && in->srs_repetition != 2u && in->srs_repetition != 4u) ||
        in->srs_repetition > in->srs_nrof_symbols ||
        (in->srs_comb != 2u && in->srs_comb != 4u) ||
        (uint16_t)in->srs_l0 + in->srs_nrof_symbols > 14u ||
        in->srs_resource_type > 2u ||
        (in->srs_resource_type == 0u &&
         (in->srs_aperiodic_trigger < 1u || in->srs_aperiodic_trigger > 3u ||
          in->srs_slot_offset < 1u || in->srs_slot_offset > 32u))) {
        GNB_ERROR(site,
                  "SRS resource ports %u symbols %u repetition %u comb %u l0 %u "
                  "type %u trigger %u slotOffset %u is outside TS 38.211 6.4.1.4 "
                  "/ TS 38.331 SRS-Config",
                  (unsigned)in->srs_nrof_ports, (unsigned)in->srs_nrof_symbols,
                  (unsigned)in->srs_repetition, (unsigned)in->srs_comb,
                  (unsigned)in->srs_l0, (unsigned)in->srs_resource_type,
                  (unsigned)in->srs_aperiodic_trigger, (unsigned)in->srs_slot_offset);
        return 1;
    }
    return 0;
}

/* The SRS-Resource sequenceId the RRCSetup carries: "sequenceId
 * INTEGER (0..1023)" (TS 38.331 SRS-Resource). */
static int bad_srs_sequence_id(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->srs_sequence_id > 1023u) {
        GNB_ERROR(site,
                  "SRS-Resource sequenceId %u is outside 0..1023 (TS 38.331 SRS-Resource)",
                  (unsigned)in->srs_sequence_id);
        return 1;
    }
    return 0;
}

static int bad_csi_power(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_power_control_offset > 23u ||
        in->csi_rs_power_control_offset_ss > 3u) {
        GNB_ERROR(site,
                  "CSI-RS power-offset encodings exceed local wire ranges");
        return 1;
    }
    return 0;
}

static int bad_drb_lcid_offset(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->drb_lcid_offset < 3u || in->drb_lcid_offset > 31u) {
        GNB_ERROR(site,
                  "DRB LCID offset %u is outside local policy range 3..31",
                  (unsigned)in->drb_lcid_offset);
        return 1;
    }
    return 0;
}

static int bad_cr_timer(const char *site, const struct gnb_radio_cfg *in)
{
    if (!in_set(k_ra_cont_resol_timer_ms, 8u, in->ra_cont_resol_timer_ms)) {
        GNB_ERROR(site,
                  "ra-ContentionResolutionTimer %u ms is not one of the "
                  "eight the cell can broadcast (8..64 ms in steps of 8)",
                  (unsigned)in->ra_cont_resol_timer_ms);
        return 1;
    }
    return 0;
}

static int bad_rar_window(const char *site, const struct gnb_radio_cfg *in)
{
    if (!in_set(k_ra_response_window_slots, 8u, in->ra_response_window_slots)) {
        GNB_ERROR(site,
                  "ra-ResponseWindow %u slots is not one of "
                  "{1,2,4,8,10,20,40,80}",
                  (unsigned)in->ra_response_window_slots);
        return 1;
    }
    return 0;
}

static int bad_pucch_common(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pucch_resource_common >= PUCCH_RESOURCE_COMMON_ROWS) {
        GNB_ERROR(site,
                  "pucch-ResourceCommon %u: the table has %u rows",
                  (unsigned)in->pucch_resource_common,
                  (unsigned)PUCCH_RESOURCE_COMMON_ROWS);
        return 1;
    }
    return 0;
}

static int bad_max_code_rate(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pucch_max_code_rate > 6u) {
        GNB_ERROR(site,
                  "PUCCH maxCodeRate index %u is outside TS 38.213 Table 9.2.5.2-1 (0..6)",
                  (unsigned)in->pucch_max_code_rate);
        return 1;
    }
    return 0;
}

static int bad_csi_prbs(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->pucch_csi_nrof_prb == 0u ||
        in->pucch_csi_nrof_prb > PUCCH_F2_NROF_PRB_MAX) {
        GNB_ERROR(site,
                  "PUCCH format 2 nrofPRBs %u is outside 1..%u -- this "
                  "value is DERIVED by pucchFormat2MinPRBs, so a bad one "
                  "means the push lost it, not that it was mis-chosen",
                  (unsigned)in->pucch_csi_nrof_prb,
                  (unsigned)PUCCH_F2_NROF_PRB_MAX);
        return 1;
    }
    return 0;
}

/* A period of zero is a modulo by zero at every occasion test, and a
 * Msg3 K2 of zero is not a Msg3 timing. Neither is a value an
 * operator could have meant; both are what an unset field looks
 * like. */
static int bad_zero_period(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_period_slots == 0u || in->csi_report_period == 0u ||
        in->sr_period_slots == 0u) {
        GNB_ERROR(site,
                  "CSI-RS/CSI-report/SR periods %u/%u/%u: a periodic "
                  "resource with no period is unconfigured",
                  (unsigned)in->csi_rs_period_slots,
                  (unsigned)in->csi_report_period,
                  (unsigned)in->sr_period_slots);
        return 1;
    }
    return 0;
}

/* TS 38.331 CSI-FrequencyOccupation: startingRB INTEGER (0..274),
 * nrofRBs INTEGER (24..maxNrofPhysicalResourceBlocksPlus1) = 276 - a
 * value above the bandwidth part's width is legal, the UE clips it to
 * the width; the bandwidth-part bound is checked when the profile is
 * installed (CSI_RS_ACTUAL_RBS). */
static int bad_csi_rs_rbs(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_start_rb > 274u || in->csi_rs_nrof_rbs > 276u) {
        GNB_ERROR(site,
                  "CSI-RS startingRB %u / nrofRBs %u outside the ASN.1 "
                  "ranges (0..274, 24..276) of TS 38.331 "
                  "CSI-FrequencyOccupation",
                  (unsigned)in->csi_rs_start_rb, (unsigned)in->csi_rs_nrof_rbs);
        return 1;
    }
    return 0;
}

/* An occasion offset at or beyond its own periodicity never comes
 * round: TS 38.213 9.2.4 and 9.2.5.2 place the occasion where
 * (slot - offset) mod period == 0, so the offset indexes a slot
 * WITHIN one period. TS 38.331 bounds it the same way (SR: sl40 with
 * INTEGER (0..39); CSI: slots40 with INTEGER (0..39)). */
static int bad_sr_offset(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->sr_period_slots != 0u && in->sr_offset_slots >= in->sr_period_slots) {
        GNB_ERROR(site,
                  "SR offset %u is not inside its %u-slot periodicity",
                  (unsigned)in->sr_offset_slots, (unsigned)in->sr_period_slots);
        return 1;
    }
    return 0;
}

static int bad_csi_report_offset(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_report_period != 0u && in->csi_report_offset >= in->csi_report_period) {
        GNB_ERROR(site,
                  "CSI report offset %u is not inside its %u-slot periodicity",
                  (unsigned)in->csi_report_offset, (unsigned)in->csi_report_period);
        return 1;
    }
    return 0;
}

static int bad_csi_rs_offset(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_period_slots != 0u && in->csi_rs_offset_slots >= in->csi_rs_period_slots) {
        GNB_ERROR(site,
                  "CSI-RS offset %u is not inside its %u-slot periodicity",
                  (unsigned)in->csi_rs_offset_slots, (unsigned)in->csi_rs_period_slots);
        return 1;
    }
    return 0;
}

/* SCF 222.10.00 PUCCH PDU sr-BitLen-v4: "Value: 0 = no SR; 1 = one SR
 * bit; ... 4 = four SR bits" and "the maximum number of SR bits
 * expected for a single UE is 4". Zero here means the push lost the
 * count the RRC layer sizes the format-2 payload with. */
static int bad_sr_uci_bits(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->sr_uci_bits == 0u || in->sr_uci_bits > 4u) {
        GNB_ERROR(site,
                  "SR UCI bit count %u is outside 1..4: it is derived by "
                  "the RRC layer from nrofSrConfigs (TS 38.213 9.2.5.1 "
                  "ceil(log2(K+1))), so a bad value means the push lost it",
                  (unsigned)in->sr_uci_bits);
        return 1;
    }
    return 0;
}

static int pusch_tda_count_outside(const struct gnb_radio_cfg *in)
{
    return in->pusch_tda_count == 0u ||
           in->pusch_tda_count > GNB_RADIO_MAX_PUSCH_TDA;
}

static int bad_pusch_tda(const char *site, const struct gnb_radio_cfg *in)
{
    if (pusch_tda_count_outside(in)) {
        GNB_ERROR(site,
                  "PUSCH time-domain list carries %u rows; the broadcast "
                  "list has 1..%u",
                  (unsigned)in->pusch_tda_count,
                  (unsigned)GNB_RADIO_MAX_PUSCH_TDA);
        return 1;
    }
    return 0;
}

/* The rows, once the list's count holds. */
static int bad_pusch_k2(const char *site, const struct gnb_radio_cfg *in)
{
    int bad = 0;
    if (pusch_tda_count_outside(in)) return 0;
    for (unsigned r = 0; r < in->pusch_tda_count; r++) {
        /* gnb_slotmap models one direction per slot, so a row with
         * k2 = 0 (PUSCH in the DCI's own slot) has no slot that can
         * carry both; it would be selected for nothing and a RAR
         * pointing at it would arm nothing. TS 38.331 bounds k2 at
         * 32. */
        if (in->pusch_tda_k2[r] == 0u || in->pusch_tda_k2[r] > 32u) {
            GNB_ERROR(site,
                      "PUSCH row %u k2 %u is outside 1..32",
                      r, (unsigned)in->pusch_tda_k2[r]);
            bad = 1;
        }
    }
    return bad;
}

/* The CSI-RS RESOURCE. Each of these has a bounded set of members
 * (see gnb_radio_cfg.h) and the bounds are the specification's;
 * which member is the operator's. */
static int bad_csi_ports(const char *site, const struct gnb_radio_cfg *in)
{
    if (csi_rs_port_count(in->csi_rs_nrof_ports) == 0u) {
        GNB_ERROR(site,
                  "CSI-RS nrofPorts index %u: the enumeration p1..p32 has "
                  "%u members", (unsigned)in->csi_rs_nrof_ports,
                  (unsigned)CSI_RS_NROF_PORTS_ALTS);
        return 1;
    }
    return 0;
}

static int bad_csi_cdm(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_cdm_type >= CSI_RS_CDM_TYPE_ALTS) {
        GNB_ERROR(site,
                  "CSI-RS cdm-Type %u: the enumeration has %u members",
                  (unsigned)in->csi_rs_cdm_type,
                  (unsigned)CSI_RS_CDM_TYPE_ALTS);
        return 1;
    }
    return 0;
}

static int bad_csi_density(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_density != CSI_RS_DENSITY_ONE &&
        in->csi_rs_density != CSI_RS_DENSITY_THREE) {
        GNB_ERROR(site,
                  "CSI-RS density %u: this cell encodes one (%u) and "
                  "three (%u)", (unsigned)in->csi_rs_density,
                  (unsigned)CSI_RS_DENSITY_ONE,
                  (unsigned)CSI_RS_DENSITY_THREE);
        return 1;
    }
    return 0;
}

/* The bitmap is checked against the width its OWN alternative
 * fixes. A bitmap wider than its alternative is not a stricter
 * configuration, it is one the UE reads at a different length
 * than the gNB wrote it. Three checks, each reached only when the
 * ones before it pass. */
static int bad_csi_fd_row(const char *site, const struct gnb_radio_cfg *in)
{
    const unsigned bits = csi_rs_fd_bits(in->csi_rs_freq_domain_row);
    if (bits == 0u) {
        GNB_ERROR(site,
                  "CSI-RS frequencyDomainAllocation alternative %u: "
                  "row1, row2, row4 and other are named 1, 2, 4 and 0",
                  (unsigned)in->csi_rs_freq_domain_row);
        return 1;
    }
    return 0;
}

static int bad_csi_fd_bitmap(const char *site, const struct gnb_radio_cfg *in)
{
    const unsigned bits = csi_rs_fd_bits(in->csi_rs_freq_domain_row);
    if (bits != 0u && (unsigned)in->csi_rs_freq_domain_bitmap >> bits) {
        GNB_ERROR(site,
                  "CSI-RS frequency-domain bitmap %#x does not fit the "
                  "%u bits alternative %u is defined with",
                  (unsigned)in->csi_rs_freq_domain_bitmap, bits,
                  (unsigned)in->csi_rs_freq_domain_row);
        return 1;
    }
    return 0;
}

static int bad_zero_csi_fd_bitmap(const char *site, const struct gnb_radio_cfg *in)
{
    const unsigned bits = csi_rs_fd_bits(in->csi_rs_freq_domain_row);
    if (bits != 0u && !((unsigned)in->csi_rs_freq_domain_bitmap >> bits) &&
        in->csi_rs_freq_domain_bitmap == 0u) {
        GNB_ERROR(site,
                  "CSI-RS frequency-domain bitmap is 0: no subcarrier "
                  "carries the reference signal, so there is nothing "
                  "for the UE to measure");
        return 1;
    }
    return 0;
}

/* The PHY's own floor on a CSI-RS resource: at least 24 RB and a
 * multiple of 4. TS 38.214 5.2.2.3.1 governs the resource itself --
 * "The UE can be configured with one or more NZP CSI-RS resource
 * set configuration(s) as indicated by the higher layer parameters
 * CSI-ResourceConfig, and NZP-CSI-RS-ResourceSet. Each NZP CSI-RS
 * resource set consists of K>=1 NZP CSI-RS resource(s)." -- and
 * leaves the bandwidth to configuration inside that floor. */
static int bad_csi_rbs(const char *site, const struct gnb_radio_cfg *in)
{
    if (in->csi_rs_nrof_rbs < 24u || (in->csi_rs_nrof_rbs & 3u)) {
        GNB_ERROR(site,
                  "CSI-RS nrofRBs %u must be at least 24 and a multiple "
                  "of 4", (unsigned)in->csi_rs_nrof_rbs);
        return 1;
    }
    return 0;
}

/* The CSI-RS symbol and the two offsets are genuinely free within
 * the slot (0 is a legal symbol and a legal offset), so there is
 * nothing to reject -- and nothing to default to either. They are
 * covered by CheckRadioConfig, which compares every field against
 * the RRCSetup rather than against a number kept here. */

/* The checks, with the site each reports under, in reporting order. */
struct radio_check {
    const char *site;
    int (*fails)(const char *site, const struct gnb_radio_cfg *in);
};

static const struct radio_check k_radio_checks[] = {
    { "radio-cfg-bad-ssb-period",            bad_ssb_period },
    { "radio-cfg-bad-ssb-occasion",          bad_ssb_occasion },
    { "radio-cfg-bad-msg4-profile",          bad_msg4_profile },
    { "radio-cfg-bad-common-pdcch",          bad_common_pdcch },
    { "radio-cfg-bad-ue-search-space",       bad_ue_search_space },
    { "radio-cfg-bad-sib1-resource",         bad_sib1_resource },
    { "radio-cfg-bad-dl-resource",           bad_dl_resource },
    { "radio-cfg-bad-ra-row",                bad_ra_row },
    { "radio-cfg-bad-pdsch-list",            bad_pdsch_list },
    { "radio-cfg-bad-drx",                   bad_drx },
    { "radio-cfg-bad-trs",                   bad_trs },
    { "radio-cfg-bad-harq",                  bad_harq },
    { "radio-cfg-bad-prs",                   bad_prs },
    { "radio-cfg-bad-ptrs",                  bad_ptrs_dl },
    { "radio-cfg-bad-ptrs",                  bad_ptrs_ul },
    { "radio-cfg-bad-resource-allocation",   bad_resource_allocation },
    { "radio-cfg-bad-harq-ack-codebook",     bad_harq_ack_codebook },
    { "radio-cfg-bad-dl-special-row",        bad_dl_special_row },
    { "radio-cfg-bad-dl-dmrs-codewords",     bad_dl_dmrs_codewords },
    { "radio-cfg-bad-ul-codebook",           bad_ul_codebook },
    { "radio-cfg-bad-uci-on-pusch",          bad_uci_on_pusch },
    { "radio-cfg-bad-csi-report",            bad_csi_report },
    { "radio-cfg-bad-rar-resource",          bad_rar_resource },
    { "radio-cfg-bad-ul-resource",           bad_ul_resource },
    { "radio-cfg-bad-csi-pucch-shape",       bad_csi_pucch_shape },
    { "radio-cfg-bad-dedicated-pucch",       bad_dedicated_pucch },
    { "radio-cfg-bad-csi-pucch-format",      bad_csi_pucch_format },
    { "radio-cfg-bad-csi-pucch-blocks",      bad_csi_pucch_blocks },
    { "radio-cfg-pucch-resources-overlap",   bad_pucch_resources_overlap },
    { "radio-cfg-pucch-pool",                bad_pucch_pool },
    { "radio-cfg-bad-srs-resource",          bad_srs_resource },
    { "radio-cfg-bad-srs-shape",             bad_srs_shape },
    { "radio-cfg-bad-srs-sequence-id",       bad_srs_sequence_id },
    { "radio-cfg-bad-csi-power",             bad_csi_power },
    { "radio-cfg-bad-drb-lcid-offset",       bad_drb_lcid_offset },
    { "radio-cfg-bad-cr-timer",              bad_cr_timer },
    { "radio-cfg-bad-rar-window",            bad_rar_window },
    { "radio-cfg-bad-pucch-common",          bad_pucch_common },
    { "radio-cfg-bad-max-code-rate",         bad_max_code_rate },
    { "radio-cfg-bad-csi-prbs",              bad_csi_prbs },
    { "radio-cfg-zero-period",               bad_zero_period },
    { "radio-cfg-bad-csi-rs-rbs",            bad_csi_rs_rbs },
    { "radio-cfg-bad-sr-offset",             bad_sr_offset },
    { "radio-cfg-bad-csi-report-offset",     bad_csi_report_offset },
    { "radio-cfg-bad-csi-rs-offset",         bad_csi_rs_offset },
    { "radio-cfg-bad-sr-uci-bits",           bad_sr_uci_bits },
    { "radio-cfg-bad-pusch-tda",             bad_pusch_tda },
    { "radio-cfg-bad-pusch-k2",              bad_pusch_k2 },
    { "radio-cfg-bad-csi-ports",             bad_csi_ports },
    { "radio-cfg-bad-csi-cdm",               bad_csi_cdm },
    { "radio-cfg-bad-csi-density",           bad_csi_density },
    { "radio-cfg-bad-csi-fd-row",            bad_csi_fd_row },
    { "radio-cfg-bad-csi-fd-bitmap",         bad_csi_fd_bitmap },
    { "radio-cfg-zero-csi-fd-bitmap",        bad_zero_csi_fd_bitmap },
    { "radio-cfg-bad-csi-rbs",               bad_csi_rbs },
};

static int radio_cfg_valid(const struct gnb_radio_cfg *in)
{
    int ok = 1;
    for (unsigned i = 0; i < sizeof(k_radio_checks) / sizeof(k_radio_checks[0]); i++)
        if (k_radio_checks[i].fails(k_radio_checks[i].site, in)) ok = 0;
    return ok;
}

/* A running scheduler reads the radio profile in place: it cannot be
 * replaced under it (a new profile needs the cell restarted). */

void gnb_radio_cfg_hold(int delta)
{
    atomic_fetch_add_explicit(&RS()->holds, delta, memory_order_acq_rel);
}

int gnb_radio_cfg_check(const struct gnb_radio_cfg *in)
{
    return in && radio_cfg_valid(in);
}

int gnb_radio_cfg_set(const struct gnb_radio_cfg *in)
{
    if (atomic_load_explicit(&RS()->holds, memory_order_acquire) > 0) {
        GNB_ERROR("radio-cfg-busy",
                  "radio configuration change refused: a scheduler is running "
                  "on the profile in force, which stays in force; restart the "
                  "cell to change it");
        return -EBUSY;
    }
    if (!in) {
        memset(&RS()->radio, 0, sizeof(RS()->radio));
        RS()->configured = 0;
        GNB_WARN("radio-cfg-cleared",
                 "radio configuration cleared: the scheduler is "
                 "unconfigured again and will refuse to serve");
        return 0;
    }
    if (!radio_cfg_valid(in)) {
        GNB_ERROR("radio-cfg-rejected",
                  "radio configuration rejected in full; the profile in force "
                  "(if any) stays in force, unchanged");
        return -EINVAL;
    }
    RS()->radio = *in;
    RS()->configured = 1;
    GNB_INFO("radio-cfg-applied",
             "radio resources installed from RRC: pucch ded prb=%u+%u sym=%u, "
             "csi prb=%u nrofPRBs=%u, csi-rs %u/%u sym %u, report %u/%u, "
             "pusch rows=%u k2[0]=%u, rar window=%u slots, cr timer=%u ms, "
             "pucch-ResourceCommon=%u",
             (unsigned)RS()->radio.pucch_ded_prb,
             (unsigned)(RS()->radio.pucch_ded_nrof_prb ? RS()->radio.pucch_ded_nrof_prb : 1u),
             (unsigned)RS()->radio.pucch_ded_sym,
             (unsigned)RS()->radio.pucch_csi_prb, (unsigned)RS()->radio.pucch_csi_nrof_prb,
             (unsigned)RS()->radio.csi_rs_offset_slots,
             (unsigned)RS()->radio.csi_rs_period_slots,
             (unsigned)RS()->radio.csi_rs_symbol,
             (unsigned)RS()->radio.csi_report_offset,
             (unsigned)RS()->radio.csi_report_period,
             (unsigned)RS()->radio.pusch_tda_count,
             (unsigned)RS()->radio.pusch_tda_k2[0],
             (unsigned)RS()->radio.ra_response_window_slots,
             (unsigned)RS()->radio.ra_cont_resol_timer_ms,
             (unsigned)RS()->radio.pucch_resource_common);
    return 0;
}

void gnb_radio_cfg_get(struct gnb_radio_cfg *out)
{
    /* Deliberately NOT through gnb_radio_cfg_active(): this is the
     * read the configuration GUARD uses, and a guard that logs an
     * error every time it looks would drown the error that matters.
     * gnb_radio_cfg_ready() is how the guard reports the state. */
    if (out) *out = RS()->radio;
}
