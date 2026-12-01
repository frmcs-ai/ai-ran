/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_radio_cfg.h - the UE radio resources the scheduler uses, so the
 * RRC configuration sent to the UE can be checked against them.
 */
#ifndef GNB_RADIO_CFG_H
#define GNB_RADIO_CFG_H

#include <stdint.h>

/* TS 38.213 clause 4.1: at most 8 candidate SS/PBCH blocks in FR1
 * (cases A, B, C). TS 38.331 maxNrofUL-Allocations: 16 PUSCH rows. */
#define GNB_RADIO_MAX_SSB       8u
#define GNB_RADIO_MAX_PUSCH_TDA 16u
#define GNB_RADIO_MAX_PDSCH_TDA 16u

struct gnb_radio_cfg {
    uint16_t pucch_ded_prb;        /* SR + HARQ-ACK resource of set 0   */
    /* The resource blocks of the dedicated format-0 pool, from
     * pucch_ded_prb up (0 reads as 1): each UE is given one of them and a
     * cyclic shift on it - twelve UEs per block (TS 38.211 6.3.2.3). */
    uint8_t  pucch_ded_nrof_prb;
    uint16_t pucch_ded_sym;
    /* The format of that resource (TS 38.213 9.2.1: resource set 0 holds
     * PUCCH format 0 or format 1) and its symbols - one or two for
     * format 0, four to fourteen for format 1, which separates the UEs
     * sharing the resource block by a time-domain orthogonal cover code
     * on top of the cyclic shift (TS 38.211 6.3.2.4). */
    uint8_t  pucch_ded_format;     /* 0 or 1                            */
    uint8_t  pucch_ded_num_symbols;
    uint16_t pucch_csi_prb;        /* format-2 CSI resource             */
    /* PUCCH format 2 has no multiplexing between UEs (TS 38.211
     * 6.3.2.5), so UEs are spread over pucch_csi_resources blocks of
     * pucch_csi_nrof_prb PRBs, pucch_csi_prb_stride PRBs apart from
     * pucch_csi_prb; a UE's PUCCH-Config carries its own block
     * (gnb_pucch_f2_prb_for_rnti). */
    uint8_t  pucch_csi_resources;   /* 1.. */
    uint16_t pucch_csi_prb_stride;  /* >= pucch_csi_nrof_prb */
    /* nrofPRBs of the format-2 CSI resource. NOT a choice, here or
     * anywhere else in C: it is the smallest PRB count that satisfies
     * the maxCodeRate inequality of TS 38.213 9.2.5.2 -- "A UE is
     * configured by maxCodeRate a code rate for multiplexing HARQ-ACK,
     * SR, and CSI report(s) in a PUCCH transmission using PUCCH format
     * 2, PUCCH format 3, or PUCCH format 4" -- for the UCI payload this
     * cell configures. pucchFormat2MinPRBs in odu/internal/sib COMPUTES
     * it; this field only carries the answer down so the scheduler arms
     * the resource the UE was actually given. An operator who wants a
     * different number must change the payload or the code rate, not
     * this field. */
    uint16_t pucch_csi_nrof_prb;
    /* The format of that resource (TS 38.213 9.2.1: resource set 1 holds
     * PUCCH format 2, 3 or 4) and, for format 3, its additionalDMRS and
     * pi/2-BPSK flags: format 3 spends whole symbols on DM-RS (TS 38.211
     * Table 6.4.1.3.3.2-1), so they decide how many symbols carry UCI. */
    uint8_t  pucch_csi_format;      /* 2, 3 or 4                         */
    /* Format 4's pre-DFT orthogonal cover code (TS 38.211 6.3.2.6): its
     * length spreads one resource block's subcarriers over that many
     * UEs, and the index is the sequence this cell's resource uses. */
    uint8_t  pucch_csi_occ_len;     /* 2 or 4                            */
    uint8_t  pucch_csi_occ_idx;
    uint8_t  pucch_csi_add_dmrs;
    uint8_t  pucch_csi_pi2bpsk;
    /* PUCCH-FormatConfig maxCodeRate of the format-2 resource, as the
     * index of TS 38.213 Table 9.2.5.2-1 (0: 0.08 ... 6: 0.80). With the
     * resource's PRBs and symbols it bounds the UCI a HARQ-ACK codebook
     * above two bits may carry on it (9.2.5.2). */
    uint8_t  pucch_max_code_rate;
    uint16_t csi_rs_offset_slots;
    uint16_t csi_rs_period_slots;
    uint16_t csi_rs_symbol;
    /* CSI-FrequencyOccupation.startingRB (TS 38.331), the common
     * resource block the resource starts in. Configured; it used to be
     * pinned to the CORESET#0 start in the PDU builder while the UE was
     * told the configured value. */
    uint16_t csi_rs_start_rb;
    uint16_t csi_report_offset;
    uint16_t csi_report_period;
    /* Exact SchedulingRequestResourceConfig periodicity signalled to the
     * UE. Zero is unconfigured; no C-side deployment default exists. */
    uint16_t sr_period_slots;
    /* Exact SchedulingRequestResourceConfig offset signalled to the UE,
     * in slots within sr_period_slots. Configuration, not a derived
     * value: TS 38.213 9.2.4 places the occasion at the configured
     * periodicity and offset, and the UE applies what it was told. */
    uint16_t sr_offset_slots;
    /* SR bits multiplexed into a PUCCH format 2/3/4 when an SR occasion
     * shares the slot with a CSI report: TS 38.213 9.2.5.1 prepends
     * ceil(log2(K+1)) bits for the K configured SRs to the CSI bits,
     * and SCF 222.10.00 (PUCCH PDU, sr-BitLen-v4) is how the PHY is told
     * to expect them. Sized by the RRC layer from nrofSrConfigs, the
     * same count it sizes the format-2 payload with; 1..4. */
    uint16_t sr_uci_bits;


    /* ---- the CSI-RS RESOURCE itself ----------------------------------
     *
     * These describe the signal the gNB transmits, and a UE can only
     * measure a CSI-RS it was configured with. They lived in
     * sched/gnb_srs_csi.h as CSI_RS_PORTS / CSI_RS_ROW / CSI_RS_DENSITY
     * / CSI_RS_CDM_TYPE / CSI_RS_FREQ_DOMAIN / CSI_RS_NROF_RBS -- six
     * constants describing one port, row 1, density three, noCDM -- with
     * nothing joining them to the NZP-CSI-RS-Resource the RRCSetup
     * builds. When the cell moved to two ports the RRCSetup moved and
     * they did not, so the O-DU would have gone on transmitting a
     * one-port row-1 resource at a UE told to measure a two-port one.
     * That presents as a UE which simply never reports, and no counter
     * anywhere says why. */

    /* nrofPorts as the TS 38.331 CSI-RS-ResourceMapping ENUMERATED
     * INDEX (0 = p1, 1 = p2, ...), not as a count: the index is what
     * the UE was told, and the count follows from it through one
     * table -- see CSI_RS_PORTS in sched/gnb_srs_csi.h. */
    uint16_t csi_rs_nrof_ports;
    /* The wideband CSI report the UE was configured to send (TS 38.212
     * 6.3.1.1.2, Table 6.3.1.1.2-7 order): its CRI and RI widths, the
     * ranks it may report (typeI-SinglePanel-ri-Restriction, TS 38.214
     * 5.2.2.2.1) and its total width, which sizes the PUCCH resource
     * (TS 38.213 9.2.5.2) and the PHY's UCI arm. The gNB reads the RI
     * after the CRI and the wideband CQI(s) from the tail: the report
     * ends "Wideband CQI for the first TB, Wideband CQI for the second
     * TB (RI > 4)". */
    uint8_t  csi_cri_bits;
    uint8_t  csi_ri_bits;
    uint8_t  csi_max_rank;
    uint16_t csi_report_bits;
    /* Of those, the bits of CSI part 2 (TS 38.212 6.3.1.1.2: a report on
     * PUCCH format 2, 3 or 4 splits into part 1 - CRI, RI and the first
     * codeword's CQI - and part 2, the precoding matrix indicator and the
     * second codeword's CQI). 0: the report is one part. */
    uint16_t csi_part2_bits;
    /* CSI-ReportConfig reportFreqConfiguration (TS 38.214 5.2.1.4): with
     * cqi-FormatIndicator subbandCQI the report carries one CQI per
     * sub-band of the reporting band, a sub-band being this many
     * contiguous PRBs - one of the two sizes Table 5.2.1.4-2 gives the
     * bandwidth part. 0: the report is wideband. */
    uint16_t csi_subband_size;
    /* The bandwidth part indicator of DCI format 0_1 (TS 38.212 7.3.1.1.2:
     * 0, 1 or 2 bits by the parts configured) and the slots the UE needs
     * to change its active part, which its capability gives (TS 38.213
     * 12 refers it to TS 38.133): the assignment of a DCI that switches
     * must point at least that far ahead. */
    uint8_t  dci01_bwp_bits;
    uint8_t  bwp_switch_delay_slots;
    /* cdm-Type. The same index on both sides: TS 38.331 orders the
     * alternatives noCDM, fd-CDM2, cdm4-FD2-TD2, cdm8-FD2-TD4 and the
     * FAPI CSI-RS PDU's cdmType uses those four codepoints in that
     * order. */
    uint16_t csi_rs_cdm_type;
    /* density, as the TS 38.331 CHOICE alternative the RRC builder
     * encodes: 2 = one, 3 = three. */
    uint16_t csi_rs_density;
    /* frequencyDomainAllocation: WHICH alternative (1, 2, 4, or 0 for
     * "other") and the bitmap carried in it. The alternative fixes the
     * bit-string width, so the two travel together or the UE reads the
     * bitmap at a different length than the gNB wrote it. */
    uint16_t csi_rs_freq_domain_row;
    uint16_t csi_rs_freq_domain_bitmap;
    /* CSI-FrequencyOccupation nrofRBs: how much of the carrier the
     * reference signal covers. */
    uint16_t csi_rs_nrof_rbs;
    /* CSI-RS for tracking (TS 38.214 5.1.6.1.1): an NZP-CSI-RS-ResourceSet
     * with trs-Info - four single-port resources of density three in two
     * consecutive slots, two per slot, at l and l + 4 (l is 4, 5 or 6 in
     * FR1). trs_configured 0: none. The period and offset are the
     * resources' CSI-ResourcePeriodicityAndOffset, in slots; the bitmap is
     * frequencyDomainAllocation row1 (b3..b0). */
    uint8_t  trs_configured, trs_first_symbol;
    uint16_t trs_period_slots, trs_offset_slots;
    uint16_t trs_start_rb, trs_nrof_rbs, trs_freq_domain_bitmap;
    /* Downlink positioning reference signal (TS 38.211 7.4.1.7, TS 38.214
     * 5.1.6.5): one DL PRS resource, the only member of its resource set,
     * transmitted from this serving cell. prs_configured 0: none.
     * The resource set's periodicity T_per^PRS is prs_period x 2^mu slots
     * (mu the common subcarrier spacing; prs_period one of the values of
     * 7.4.1.7.4), its slot offset prs_slot_offset; the resource's own slot
     * offset is prs_res_slot_offset, its repetition factor prs_rep with
     * prs_gap slots between repetitions (7.4.1.7.4). prs_num_symbols is
     * L_PRS from symbol prs_first_symbol (l_start), prs_comb_size K_comb
     * with resource-element offset prs_comb_offset (7.4.1.7.3);
     * prs_num_rbs resource blocks from prs_start_rb, counted from the
     * cell's point A (dl-PRS-StartPRB, dl-PRS-ResourceBandwidth). prs_n_id
     * is n_ID,seq^PRS (7.4.1.7.2); prs_power_offset the PRS-to-SSS EPRE
     * ratio as the PHY takes it (SCF 3.4.2.4a prsPowerOffset, 0.001 dB).
     * No muting option is built: the resource is transmitted in every
     * instance (7.4.1.7.4, "dl-PRS-MutingOption1 and dl-PRS-MutingOption2
     * are not provided"). */
    uint8_t  prs_configured, prs_comb_size, prs_comb_offset, prs_num_symbols, prs_first_symbol, prs_rep, prs_gap;
    uint16_t prs_n_id, prs_num_rbs, prs_start_rb, prs_period, prs_slot_offset, prs_res_slot_offset;
    int16_t  prs_power_offset;
    /* ra-ResponseWindow in slots, as broadcast. The gNB must stop
     * building RARs exactly when the UE stops listening. */
    uint16_t ra_response_window_slots;
    /* ra-ContentionResolutionTimer as broadcast, in milliseconds.
     * TS 38.331 gives it as ENUMERATED {sf8, sf16, sf24, sf32, sf40,
     * sf48, sf56, sf64} -- subframes, so milliseconds -- and TS 38.321
     * 5.1.5 has the UE "start or restart the
     * ra-ContentionResolutionTimer in the first symbol after the end of
     * the Msg3 transmission" and give up when it expires. The gNB must
     * not hold the Temporary C-RNTI meaningfully longer: a context the
     * UE has abandoned still collects its PUCCH occasions. */
    uint16_t ra_cont_resol_timer_ms;
    /* pucch-ResourceCommon: the row of TS 38.213 Table 9.2.1-1 the UE
     * was told to use. The pool must be built from the SAME row or the
     * gNB listens on PRBs nothing transmits on. */
    uint8_t  pucch_resource_common;
    /* The slot format indication the cell sends (TS 38.213 11.1.1, DCI
     * format 2_0 on the SFI-RNTI): the identity, the monitoring
     * periodicity and offset in slots, the payload the UE is told to
     * expect (SlotFormatIndicator dci-PayloadSize) and the index of the
     * combination in its list. Period 0: the cell sends none. */
    uint16_t sfi_rnti;
    uint16_t sfi_period_slots, sfi_offset_slots;
    uint8_t  sfi_dci_payload_bits;
    uint8_t  sfi_combination_index;
    /* ---- resolved OAI/SCF radio profile ------------------------------
     *
     * These are resource selections shared with the RRC/cell profile.
     * C does not supply defaults. Several wire encodings legitimately use
     * zero, so the Go boundary must prove key presence; this boundary
     * validates ranges and relationships and otherwise fails closed. */
    /* SS/PBCH burst and Type0-PDCCH occasions, derived by the resolver
     * from ssb-PositionsInBurst, the TS 38.213 clause 4.1 case and
     * Table 13-11. The burst repeats every ssb_period_slots: block
     * ssb_index[j] is transmitted in slot ssb_slot[j] of the period.
     * Its SIB1 goes out in slot sib1_slot[j] of every sib1_period_slots
     * (the two-frame window of the clause 13 SFN-parity rule), the
     * PDCCH starting at symbol sib1_pdcch_first_symbol[j]. Entries at
     * and beyond ssb_count are unused. */
    uint32_t ssb_period_slots;            /* 1..81920 */
    uint8_t  ssb_count;                   /* 1..GNB_RADIO_MAX_SSB */
    uint8_t  ssb_index[GNB_RADIO_MAX_SSB]; /* 0..7 */
    uint8_t  ssb_slot[GNB_RADIO_MAX_SSB];  /* < ssb_period_slots */
    /* The block's first OFDM symbol in that slot: the candidate's
     * symbol of TS 38.213 clause 4.1 ({2, 8} + 14n for cases A and C,
     * {4, 8, 16, 20} + 28n for case B) folded into the slot. The block
     * spans four symbols from it (TS 38.211 7.4.3.1), which the slot's
     * DL map holds so a PDSCH on other symbols may still use its PRBs. */
    uint8_t  ssb_first_symbol[GNB_RADIO_MAX_SSB]; /* 0..10 */
    uint32_t sib1_period_slots;           /* 1..81920 */
    uint16_t sib1_slot[GNB_RADIO_MAX_SSB]; /* < sib1_period_slots */
    uint8_t  sib1_pdcch_first_symbol[GNB_RADIO_MAX_SSB]; /* 0..13 */
    /* Msg4 DCI 1_0 and common-PUCCH selection. The RAR and Msg4 slots
     * and the Msg4 k1 are chosen per access (plan_ra.c). */
    uint8_t  msg4_pucch_n_cce;            /* 1..255 */
    uint8_t  msg4_pucch_cce_index;        /* < N_CCE */
    uint8_t  msg4_pucch_resource_indicator; /* 0..7 */
    uint8_t  msg4_mcs;                    /* table-1 index 0..28 */
    uint8_t  msg4_tpc;                    /* DCI encoding 0..3 */
    uint8_t  msg4_time_domain_assignment; /* DCI encoding 0..15 */

    /* Type0/Type1 common-search-space profile. The CORESET geometry and
     * REG mapping remain derived from controlResourceSetZero. */
    uint8_t  common_pdcch_start_symbol;         /* resolved CSS symbol 0..13 */
    uint8_t  common_pdcch_aggregation_level;    /* one of 1,2,4,8,16 */
    uint8_t  common_pdcch_first_cce_index;      /* zero is valid */
    uint8_t  common_pdcch_candidates;           /* nrofCandidates the UE monitors
                                                 * at that level in the common
                                                 * search spaces: 1..8 */

    /* The UE-specific search space (SearchSpace#5 on CORESET#1, DCI
     * formats 0_1/1_1) and the DCI field widths, projected by the RRC
     * builder from the RRCSetup it sends (TS 38.212 7.3.1.1.2/7.3.1.2.2,
     * TS 38.213 10.1). Zero dci11_bits means no such search space. */
    uint8_t  coreset1_id;                       /* controlResourceSetId p (hash A_p) */
    uint64_t coreset1_freq_domain;              /* 45-bit RB-group bitmap, MSB first */
    uint8_t  coreset1_duration;                 /* 1..3 symbols */
    uint8_t  coreset1_precoder_granularity;     /* 0 sameAsREG-bundle, 1 allContiguousRBs */
    uint8_t  coreset1_n_cce;                    /* RB groups x duration */
    /* SS#5 nrofCandidates per aggregation level, n0..n8 (TS 38.331
     * SearchSpace aggregationLevel1..16). */
    uint8_t  ss5_al2_candidates, ss5_al4_candidates;
    uint8_t  ss5_al1_candidates, ss5_al8_candidates, ss5_al16_candidates;
    /* TAG-Config timeAlignmentTimer of the UE's TAG 0 (TS 38.331
     * TimeAlignmentTimer ENUMERATED {ms500, ms750, ms1280, ms1920, ms2560,
     * ms5120, ms10240, infinity}), in ms; 0 = infinity. */
    uint16_t time_alignment_timer_ms;
    /* MAC-CellGroupConfig drx-Config (TS 38.331 DRX-Config, sent with
     * csi-Mask true), in the units its field descriptions give; the
     * scheduler keeps each dedicated UE's Active Time (TS 38.321 5.7). */
    uint8_t  drx_configured;              /* 0: no DRX                          */
    uint16_t drx_long_cycle_ms, drx_start_offset_ms;
    uint16_t drx_short_cycle_ms;          /* 0: no shortDRX                      */
    uint8_t  drx_short_cycle_timer;       /* 1..16 short cycles                  */
    uint16_t drx_on_duration_x32;         /* 1/32 ms                             */
    uint8_t  drx_slot_offset_x32;         /* 0..31, 1/32 ms                      */
    uint16_t drx_inactivity_ms;
    uint8_t  drx_harq_rtt_sym_dl, drx_harq_rtt_sym_ul;   /* 0..56 symbols    */
    uint16_t drx_retx_slots_dl, drx_retx_slots_ul;       /* slot lengths     */
    /* The MCS tables of the UE's data (TS 38.214 5.1.3.1 / 6.1.4.1): 0 the
     * qam64 Table 5.1.3.1-1, 1 qam256 (Table 5.1.3.1-2) - PDSCH-Config /
     * PUSCH-Config mcs-Table, applied to DCI 1_1 / 0_1 with the C-RNTI; and
     * CSI-ReportConfig cqi-Table: 0 table1 (5.2.2.1-2), 1 table2 (5.2.2.1-3). */
    uint8_t  pdsch_mcs_table, pusch_mcs_table, cqi_table;
    uint8_t  ss5_first_symbol;                  /* 0..13 */
    uint8_t  dl_data_to_ul_ack_count;           /* 1..8 */
    uint8_t  dl_data_to_ul_ack[8];              /* the k1 set DCI 1_1 indexes */
    /* PhysicalCellGroupConfig pdsch-HARQ-ACK-Codebook (TS 38.331): 0
     * semiStatic, the Type-1 codebook of TS 38.213 9.1.2; 1 dynamic, the
     * Type-2 codebook of 9.1.3. The DAI widths follow it (TS 38.212
     * 7.3.1.2.2 / 7.3.1.1.2): DCI 1_1 2 bits dynamic, 0 semi-static; DCI
     * 0_1 2 bits dynamic, 1 semi-static. */
    uint8_t  pdsch_harq_ack_codebook;
    /* PDSCH-ConfigCommon pdsch-TimeDomainAllocationList as SIB1 signals
     * it (no PDSCH-Config list is sent): each row's start symbol and
     * length from its SLIV (TS 38.214 5.1.2.1). Every PDSCH of a UE uses
     * one of these rows, and the Type-1 codebook counts them all (TS
     * 38.213 9.1.2.1, the set R). */
    uint8_t  pdsch_list_count;                  /* 1..GNB_RADIO_MAX_PDSCH_TDA */
    uint8_t  pdsch_list_start[GNB_RADIO_MAX_PDSCH_TDA];
    uint8_t  pdsch_list_length[GNB_RADIO_MAX_PDSCH_TDA];
    uint8_t  dci11_bits, dci11_tda_bits, dci11_dai_bits, dci11_k1_bits, dci11_ap_bits;
    uint8_t  dci11_tb2_bits;   /* 8 with maxNrofCodeWordsScheduledByDCI = n2, else 0 */
    /* PDSCH-Config resourceAllocation (TS 38.331: 0 resourceAllocationType0,
     * 1 resourceAllocationType1, 2 dynamicSwitch) and rbg-Size (0 config1,
     * 1 config2): the form and width of DCI 1_1's frequency domain
     * resource assignment (TS 38.212 7.3.1.2.2) and the resource block
     * groups of type 0 (TS 38.214 5.1.2.2.1, Table 5.1.2.2.1-1). Under
     * dynamicSwitch a new transmission takes type 0 for a UE that reports
     * sub-band CQI, type 1 otherwise. */
    uint8_t  pdsch_resource_allocation;
    uint8_t  pdsch_rbg_size;
    /* The HARQ process number field of DCI formats 0_1 and 1_1: 4 bits, or
     * 5 with harq-ProcessNumberSizeDCI-0-1 / -1-1 (32 processes,
     * nrofHARQ-ProcessesForPDSCH-v1700 n32; TS 38.331).
     * SPEC[TS 38.212 7.3.1.2.2]: "HARQ process number - 5 bits if higher layer parameter harq-ProcessNumberSizeDCI-1-1 or harq-"
     * ... "otherwise 4 bits". DCI formats 0_0 / 1_0 keep 4 bits, so a
     * grant in those formats names a process below 16. */
    uint8_t  dci_harq_bits;
    /* downlinkHARQ-FeedbackDisabled (TS 38.331 PDSCH-ServingCellConfig):
     * bit i set = DL process i carries no HARQ-ACK (TS 38.213 9.1.2.1 /
     * 9.1.3.1: the UE reports a NACK in its Type-1 place, multiplexes no
     * bit in a Type-2 codebook); the scheduler books no PUCCH for it and
     * takes the block as delivered at its HARQ-ACK slot. The bits of
     * processes the cell does not have are ignored. */
    uint32_t dl_harq_feedback_disabled;
    /* ... and whether the field is configured at all: with it a UE with DRX
     * runs the HARQ-RTT-TimerDL-NTN (the RTT timer plus its UE-gNB RTT) for
     * its processes with feedback, without it the plain timer (TS 38.321
     * 5.7). */
    uint8_t  dl_harq_feedback_disabled_configured;
    /* uplinkHARQ-mode (TS 38.331 PUSCH-ServingCellConfig): when configured,
     * bit i set = UL process i in HARQmodeA, clear = HARQmodeB; a mode-A
     * process runs the HARQ-RTT-TimerUL-NTN, a mode-B one no
     * retransmission timer at all (TS 38.321 5.7). */
    uint8_t  ul_harq_mode_configured;
    uint32_t ul_harq_mode_a;
    /* PUSCH-Config maxRank (1..4) and codebookSubset (0 fullyAndPartial-
     * AndNonCoherent, 1 partialAndNonCoherent, 2 nonCoherent): with
     * srs_nrof_ports they select the DCI 0_1 precoding table (TS 38.212
     * Tables 7.3.1.1.2-2/3/4/5) whose width dci01_prec_bits carries. */
    uint8_t  pusch_max_rank;
    uint8_t  pusch_codebook_subset;
    /* PUSCH-Config uci-OnPUSCH (TS 38.331): betaOffsets = semiStatic, so
     * DCI 0_1 has no beta_offset indicator and the PUSCH PDU carries the
     * configured indexes of TS 38.213 Tables 9.3-1 / 9.3-2 by payload
     * size, and scaling, the alpha of TS 38.212 6.3.2.4.1 (0..3 =
     * f0p5, f0p65, f0p8, f1; the FAPI alphaScaling encoding). */
    uint8_t  uci_on_pusch_scaling;                    /* 0..3 */
    uint8_t  beta_offset_ack_index1;                  /* up to 2 HARQ-ACK bits, Table 9.3-1 index 0..15 */
    uint8_t  beta_offset_ack_index2;                  /* 3..11 bits */
    uint8_t  beta_offset_ack_index3;                  /* above 11 bits */
    uint8_t  beta_offset_csi_part1_index1;            /* up to 11 CSI part 1 bits, Table 9.3-2 index 0..18 */
    uint8_t  beta_offset_csi_part1_index2;            /* above 11 bits */
    uint8_t  beta_offset_csi_part2_index1;
    uint8_t  beta_offset_csi_part2_index2;
    uint8_t  dci01_bits, dci01_tda_bits, dci01_fh_bits, dci01_dai_bits,
             dci01_sri_bits, dci01_prec_bits, dci01_ap_bits, dci01_csi_bits;
    /* PUSCH-Config resourceAllocation and rbg-Size, as PDSCH-Config's for
     * DCI 0_1 (TS 38.212 7.3.1.1.2) and the groups of TS 38.214 6.1.2.2.1;
     * type 0 is given to a grant without transform precoding, dynamicSwitch
     * takes type 1. */
    uint8_t  pusch_resource_allocation;
    uint8_t  pusch_rbg_size;
    uint8_t  common_pdcch_power_control_offset_ss; /* wire 0..3 */
    uint8_t  common_dci_payload_bits;           /* 1..64 */

    /* SIB1 PDSCH resource matching the broadcast Type0 assignment. */
    uint16_t sib1_rb_start;
    uint16_t sib1_min_rb_size;            /* 1..initial-DL-BWP */
    uint8_t  sib1_mcs;                    /* table-1 index 0..28 */
    uint8_t  sib1_time_domain_assignment; /* DCI encoding 0..15 */
    uint8_t  sib1_pdsch_start_symbol;      /* 0..13 */
    uint8_t  sib1_pdsch_num_symbols;       /* 1..14 */
    uint16_t sib1_pdsch_dmrs_symb_pos;     /* non-empty 14-bit mask */
    uint8_t  sib1_pdsch_num_dmrs_cdm_groups; /* 1..3 */

    /* Shared DL-SCH resource used by RAR, Msg4, SI, and connected data. */
    uint16_t dl_data_rb_start;
    uint8_t  dl_data_time_domain_assignment; /* DCI encoding 0..15 */
    uint8_t  dl_data_start_symbol;        /* 0..13 */
    uint8_t  dl_data_num_symbols;         /* 1..14 */
    uint16_t dl_data_dmrs_symb_pos;       /* non-empty 14-bit mask */
    /* The same row's DM-RS symbols under DCI format 1_1: the dedicated
     * dmrs-AdditionalPosition applies (TS 38.214 5.1.6.2), so the
     * UE-specific PDSCH is sent and sized on this mask. */
    uint16_t dl_data_dedicated_dmrs_symb_pos; /* non-empty 14-bit mask */
    /* The dedicated DM-RS configuration (TS 38.331 DMRS-DownlinkConfig
     * of the PDSCH-Config): dmrs-Type 1 or 2, maxLength 1 or 2. A row
     * of TS 38.212 Tables 7.3.1.2.2-1/2/3/4 is picked per transmission
     * from these; a double-symbol row (Table 7.3.1.2.2-2/-4, "Number
     * of front-load symbols" 2) is sent and sized on the double-symbol
     * positions of TS 38.211 Table 7.4.1.1.2-4. */
    /* The PDSCH row of the special slot: the row of the same
     * pdsch-TimeDomainAllocationList that fits inside the slot's
     * downlink symbols (TS 38.213 11.1, TS 38.214 5.1.2.1), with the
     * DM-RS positions of its own duration (TS 38.211 Table 7.4.1.1.2-3
     * / -4). dl_special_num_symbols 0: the list has no such row and
     * the special slot carries no PDSCH. */
    uint8_t  dl_special_time_domain_assignment; /* DCI encoding 0..15 */
    uint8_t  dl_special_start_symbol;
    uint8_t  dl_special_num_symbols;
    uint16_t dl_special_dmrs_symb_pos;
    uint16_t dl_special_dedicated_dmrs_symb_pos;
    uint16_t dl_special_dedicated_dmrs2_symb_pos;
    uint8_t  pdsch_dmrs_type;               /* 1 (absent) or 2          */
    uint8_t  pdsch_dmrs_max_length;         /* 1 (absent) or 2          */
    uint16_t dl_data_dedicated_dmrs2_symb_pos; /* double-symbol mask; 0 unless maxLength 2 */
    /* PDSCH-Config maxNrofCodeWordsScheduledByDCI: 1 (absent, n1) or 2
     * (n2). With 2 the DCI 1_1 carries the second block's MCS/NDI/RV
     * (TS 38.212 7.3.1.2.2) and every PDSCH takes two HARQ-ACK bits
     * (TS 38.213 9.1.3.1). */
    uint8_t  pdsch_max_codewords;
    uint8_t  dl_data_tpc;                 /* DCI encoding 0..3 */
    uint8_t  dl_data_pucch_resource_indicator; /* DCI encoding 0..7 */
    uint8_t  dl_data_num_dmrs_cdm_groups; /* 1..3 */
    uint8_t  dl_data_x_overhead;          /* configured RE/PRB: 0,6,12,18 */

    /* RAR allocation policy inside the initial DL BWP. */
    uint16_t rar_rb_start;                /* zero is valid */
    uint16_t rar_rb_step;                 /* local policy: 1..275 */
    uint16_t rar_max_rb_size;             /* >= step, <=275 */
    uint8_t  rar_mcs;                     /* table-1 index 0..28 */
    uint8_t  rar_time_domain_assignment;  /* DCI encoding 0..15 */
    uint8_t  rar_tb_scaling;              /* defined DCI encoding 0..2 */

    /* The broadcast pusch-TimeDomainAllocationList k2 ladder. The
     * scheduler selects, per DCI slot, the first row whose k2 reaches
     * an UL slot (gnb_slot_pick_pusch_row); the DCI time-domain
     * assignment is that row's index, and Msg3 lands k2 plus the
     * TS 38.214 Table 6.1.2.1.1-5 delta after the RAR. Rows at and
     * beyond pusch_tda_count are unused. Every row shares the symbol
     * shape below, which the Go projection enforces. */
    uint8_t  pusch_tda_count;             /* 1..GNB_RADIO_MAX_PUSCH_TDA */
    uint8_t  pusch_tda_k2[GNB_RADIO_MAX_PUSCH_TDA]; /* each 1..32 */
    uint16_t ul_data_rb_start;             /* zero valid, < initial UL BWP */
    uint8_t  ul_data_start_symbol;        /* 0..13 */
    uint8_t  ul_data_num_symbols;         /* 1..14 */
    uint16_t ul_data_dmrs_symb_pos;       /* non-empty 14-bit mask */
    uint8_t  ul_data_num_dmrs_cdm_groups; /* 1..3 */
    /* RACH-ConfigCommon msg3-transformPrecoder, FAPI encoding: 0 enabled,
     * 1 disabled (absent: "If the field is absent, the UE disables the
     * transformer precoder"). The Msg3 and every DCI 0_0 PUSCH follow it,
     * and a DCI 0_1 one when PUSCH-Config has no transformPrecoder (TS
     * 38.214 6.1.3). */
    uint8_t  ul_transform_precoding;
    /* PUSCH-Config transformPrecoder (0 absent, 1 enabled, 2 disabled),
     * tp-pi2BPSK (Table 6.1.4.1-1's q = 1) and mcs-TableTransformPrecoder
     * (0 absent: Table 6.1.4.1-1, 1 qam256: Table 5.1.3.1-2), TS 38.214
     * 6.1.4.1. */
    uint8_t  pusch_transform_precoder, pusch_tp_pi2bpsk, pusch_mcs_table_tp;
    /* DCI 0_1's DMRS sequence initialization: "0 bit if transform
     * precoder is enabled by higher layers ... 1 bit if transform precoder
     * is disabled by higher layers" (TS 38.212 7.3.1.1.2). */
    uint8_t  dci01_dmrs_bits;
    /* PT-RS (TS 38.214 5.1.6.3, 6.2.3.1): DMRS-DownlinkConfig /
     * DMRS-UplinkConfig phaseTrackingRS (PTRS-DownlinkConfig,
     * PTRS-UplinkConfig transformPrecoderDisabled); *_configured 0: none.
     * "the higher layer parameters timeDensity and frequencyDensity in
     * PTRS-DownlinkConfig indicate the threshold values" of Tables
     * 5.1.6.3-1/-2 (6.2.3.1-1/-2 for PTRS-UplinkConfig).
     * frequencyDensity N_RB0, N_RB1 (count 0: absent) and timeDensity
     * ptrs-MCS1..3 (count 0: absent); resourceElementOffset 0 (offset00,
     * the absent value) .. 3 (offset11); DL epre-Ratio 0..3; UL ptrs-Power
     * 0 p00, 1 p01, maxNrofPorts n1. */
    uint8_t  ptrs_dl_configured, ptrs_dl_freq_count, ptrs_dl_time_count, ptrs_dl_re_offset, ptrs_dl_epre_ratio;
    uint16_t ptrs_dl_freq[2];
    uint8_t  ptrs_dl_time[3];
    uint8_t  ptrs_ul_configured, ptrs_ul_freq_count, ptrs_ul_time_count, ptrs_ul_re_offset, ptrs_ul_power;
    /* PTRS-UplinkConfig maxNrofPorts (1 or 2). With two ports a PUSCH of
     * more than one layer carries a PT-RS on each of two scheduled DM-RS
     * ports, which the DCI's PTRS-DMRS association names (TS 38.212
     * Table 7.3.1.1.2-25); that field is then 2 bits wide, and 0 with
     * one port or transform precoding. */
    uint8_t  ptrs_ul_max_ports;
    /* PTRS-UplinkConfig transformPrecoderEnabled (TS 38.214 6.2.3.2): the
     * sampleDensity thresholds N_RB,0..N_RB,4 that pick the PT-RS group
     * pattern of a transform-precoded PUSCH by its scheduled bandwidth,
     * and timeDensityTransformPrecoding (L = 2 when set, 1 otherwise).
     * ptrs_ul_tp_configured 0: a transform-precoded PUSCH carries no
     * PT-RS at all. */
    uint8_t  ptrs_ul_tp_configured;
    uint16_t ptrs_ul_tp_sample_density[5];
    uint8_t  ptrs_ul_tp_time_density;
    uint8_t  dci01_ptrs_dmrs_bits;
    uint16_t ptrs_ul_freq[2];
    uint8_t  ptrs_ul_time[3];
    uint8_t  ul_data_x_overhead;          /* configured RE/PRB: 0,6,12,18 */
    uint8_t  msg3_frequency_hopping;      /* RAR encoding 0..1 */
    uint8_t  msg3_csi_request;            /* RAR encoding 0..1 */

    /* Periodic CSI PUCCH resource shape beyond PRB/start already above. */
    uint8_t  pucch_csi_start_symbol;      /* 0..13 */
    uint8_t  pucch_csi_num_symbols;       /* 1..14 */
    uint8_t  pucch_csi_freq_hop;          /* 0..1 */
    uint16_t pucch_csi_second_hop_prb;

    /* SRS resource and PHY report request. Period/offset, ports, symbols,
     * repetitions and comb remain per-UE srs_cfg inputs. */
    uint8_t  srs_config_index;             /* C_SRS: 0..63 */
    uint8_t  srs_bandwidth_index;          /* B_SRS: 0..3 */
    uint16_t srs_bandwidth_size;           /* local PHY range 1..275 RB */
    uint16_t srs_bandwidth_start;          /* < UL grid */
    uint8_t  srs_sequence_number;          /* local PHY encoding 0..1 */
    uint32_t srs_usage;                    /* non-empty FAPI usage bitmap */
    uint8_t  srs_report_type;              /* local PHY report encoding */
    uint16_t srs_report_prg_size;          /* local policy: 1..275 RB */
    /* The SRS resource the RRCSetup configures (TS 38.331 SRS-Resource
     * and its SRS-ResourceSet), projected by the RRC builder from the
     * IEs it sends: ports, the set's aperiodic trigger state and
     * slotOffset (TS 38.214 6.2.1), the first symbol l0 = N_symb_slot -
     * 1 - startPosition (TS 38.211 6.4.1.4.1), symbols, repetition, comb,
     * and the SCF resourceType (0 aperiodic, 1 semi-persistent, 2
     * periodic). The PRBs it sounds are srs_bandwidth_start/size, which
     * the projection checks against Table 6.4.1.4.3-1. */
    uint8_t  srs_nrof_ports;               /* 1, 2, 4 */
    uint8_t  srs_aperiodic_trigger;        /* 1..3 for an aperiodic set */
    uint8_t  srs_slot_offset;              /* 1..32 for an aperiodic set */
    uint8_t  srs_l0;                       /* 0..13 */
    uint8_t  srs_nrof_symbols;             /* 1, 2, 4 */
    uint8_t  srs_repetition;               /* 1, 2, 4, <= nrof symbols */
    uint8_t  srs_comb;                     /* 2, 4 */
    uint8_t  srs_resource_type;            /* SCF: 0, 1, 2 */
    /* The SRS-Resource sequenceId the RRCSetup gives the UE: its SRS
     * sequence identity n_ID^SRS (TS 38.211 6.4.1.4.2: "is given by the
     * higher layer parameter sequenceId in the SRS-Resource IE"), which
     * the PHY needs to correlate against the sequence the UE sends. */
    uint16_t srs_sequence_id;              /* 0..1023 (TS 38.331 SRS-Resource) */

    /* FAPI encodings of the RRC-configured CSI-RS power offsets. */
    uint8_t  csi_rs_power_control_offset;    /* local wire range 0..23 */
    uint8_t  csi_rs_power_control_offset_ss; /* local wire range 0..3 */

    /* Local F1-U/MAC namespace mapping. Go validates each configured
     * DRB ID plus this offset against the MAC LCID ceiling; C repeats
     * that relation at the packet boundary. */
    uint8_t  drb_lcid_offset;              /* local policy: 3..31 */
};

/* ---- what the specification bounds in the CSI-RS resource ----------
 *
 * The operator picks a member; the specification decides which members
 * exist. Kept here, beside the fields they bound, so the validator and
 * every consumer read one statement of them.
 *
 * TS 38.331 CSI-RS-ResourceMapping declares
 *   nrofPorts ENUMERATED {p1, p2, p4, p8, p12, p16, p24, p32}
 *   cdm-Type  ENUMERATED {noCDM, fd-CDM2, cdm4-FD2-TD2, cdm8-FD2-TD4}
 * so the two indices run 0..7 and 0..3. */
#define CSI_RS_NROF_PORTS_ALTS  8u
#define CSI_RS_CDM_TYPE_ALTS    4u

/* nrofPorts index -> port COUNT, the one table that converts between
 * them. It is the same list odu/internal/sib carries as
 * nrofPortsCount, and it has to be: the CSI part 1 width is derived
 * from the count on both sides, and two derivations reading different
 * counts size the PUCCH differently without saying so. */
static inline uint8_t csi_rs_port_count(uint16_t nrof_ports_index)
{
    static const uint8_t n[CSI_RS_NROF_PORTS_ALTS] = {
        1u, 2u, 4u, 8u, 12u, 16u, 24u, 32u,
    };
    return (nrof_ports_index < CSI_RS_NROF_PORTS_ALTS)
           ? n[nrof_ports_index] : 0u;
}

/* density, as the TS 38.331 CHOICE alternative:
 *   density CHOICE { dot5 ENUMERATED {evenPRBs, oddPRBs}, one NULL,
 *                    three NULL, ... }
 * numbered in the order the clause lists them. dot5 is not offered --
 * it needs an evenPRBs/oddPRBs choice the RRCSetup builder has nowhere
 * to carry, so it refuses to encode one, and a density the RRCSetup
 * cannot express is a density the UE was never told. The FAPI CSI-RS
 * PDU happens to use the same two codepoints for one and three, which
 * is why nothing converts between them; the validator pins the pair to
 * exactly these two so that coincidence cannot quietly widen. */
#define CSI_RS_DENSITY_ONE      2u
#define CSI_RS_DENSITY_THREE    3u

/* Width of the frequencyDomainAllocation bit string, which follows the
 * alternative rather than being configured beside it. TS 38.331:
 *   frequencyDomainAllocation CHOICE { row1 BIT STRING (SIZE (4)),
 *     row2 BIT STRING (SIZE (12)), row4 BIT STRING (SIZE (3)),
 *     other BIT STRING (SIZE (6)) }
 * The alternatives are named 1, 2, 4 and 0. Returns 0 for a name that
 * is not one of them, which callers treat as a misconfiguration --
 * guessing an alternative changes how the UE reads every RE position. */
static inline unsigned csi_rs_fd_bits(uint16_t alternative)
{
    switch (alternative) {
    case 1u: return 4u;
    case 2u: return 12u;
    case 4u: return 3u;
    case 0u: return 6u;   /* "other" */
    default: return 0u;
    }
}

/* The active configuration. Read by every scheduler site that needs to
 * know where the UE's resources are, so there is ONE copy at run time
 * rather than a constant in each place that has to be kept in step.
 *
 * There is no built-in configuration behind this. Before a push the
 * whole structure is zero and gnb_radio_cfg_ready() is false, and every
 * read of it logs an error naming the caller's site. That is deliberate:
 * a compiled-in default is indistinguishable at run time from a value an
 * operator chose, which is how dl_max_layers sat at 1 for a whole test
 * campaign while the RRCSetup told the UE 2. A zero is at least
 * visibly wrong. */
const struct gnb_radio_cfg *gnb_radio_cfg_active(void);

/* Has a configuration been pushed and accepted? Callers that must not
 * run on numbers nobody chose test this and refuse. */
int gnb_radio_cfg_ready(void);

/* Install the configuration. The RRC layer owns these values -- it is
 * what tells the UE where to transmit -- so it pushes them down and the
 * scheduler consumes them, instead of both holding their own copy and
 * hoping the two agree.
 *
 * The push is ALL OR NOTHING. Every field is validated first (see the
 * enumerant tables in gnb_radio_cfg.c); if any one is not a value this
 * cell could broadcast, nothing is installed, the configuration stays
 * unconfigured and each offending field is logged. A half-applied radio
 * configuration is worse than none: it looks configured.
 *
 * Passing NULL returns to the unconfigured state. It does NOT restore
 * defaults, because there are none to restore. */
/* Install a validated profile: 0, -EINVAL (refused: the profile in force
 * stays), -EBUSY (a scheduler is running on the profile in force). */
int gnb_radio_cfg_set(const struct gnb_radio_cfg *in);
/* The same checks, installing nothing: 1 when `in` would be accepted. */
int gnb_radio_cfg_check(const struct gnb_radio_cfg *in);
/* A scheduler holds the profile while it runs (+1 at start, -1 at stop). */
void gnb_radio_cfg_hold(int delta);

void gnb_radio_cfg_get(struct gnb_radio_cfg *out);

/* One PDSCH time-domain row as the scheduler uses it. */
struct gnb_pdsch_row {
    uint8_t  tda, start_symbol, num_symbols;
    uint16_t dmrs, dmrs_dedicated, dmrs_dedicated2;
};
static inline struct gnb_pdsch_row gnb_radio_pdsch_row(const struct gnb_radio_cfg *r, int special)
{
    struct gnb_pdsch_row w;
    if (special) {
        w.tda = r->dl_special_time_domain_assignment; w.start_symbol = r->dl_special_start_symbol;
        w.num_symbols = r->dl_special_num_symbols; w.dmrs = r->dl_special_dmrs_symb_pos;
        w.dmrs_dedicated = r->dl_special_dedicated_dmrs_symb_pos; w.dmrs_dedicated2 = r->dl_special_dedicated_dmrs2_symb_pos;
    } else {
        w.tda = r->dl_data_time_domain_assignment; w.start_symbol = r->dl_data_start_symbol;
        w.num_symbols = r->dl_data_num_symbols; w.dmrs = r->dl_data_dmrs_symb_pos;
        w.dmrs_dedicated = r->dl_data_dedicated_dmrs_symb_pos; w.dmrs_dedicated2 = r->dl_data_dedicated_dmrs2_symb_pos;
    }
    return w;
}
/* The row `tda` of pdsch-TimeDomainAllocationList with the DM-RS it is
 * sent with: the data row or the special row, the two whose DM-RS positions
 * the configuration carries (TS 38.211 7.4.1.1.2 places them by the row's
 * duration). 0, or -1 for any other row. */
static inline int gnb_radio_list_row(const struct gnb_radio_cfg *r, uint8_t tda, struct gnb_pdsch_row *out)
{
    if (tda == r->dl_data_time_domain_assignment) { *out = gnb_radio_pdsch_row(r, 0); return 0; }
    if (r->dl_special_num_symbols != 0u && tda == r->dl_special_time_domain_assignment) {
        *out = gnb_radio_pdsch_row(r, 1);
        return 0;
    }
    return -1;
}
/* Whether `slot`'s leading downlink symbols (dl_symbols) hold the
 * special row. */
static inline int gnb_radio_special_row_fits(const struct gnb_radio_cfg *r, uint8_t dl_symbols)
{
    return r && r->dl_special_num_symbols != 0u && dl_symbols < 14u &&
           (unsigned)r->dl_special_start_symbol + r->dl_special_num_symbols <= dl_symbols;
}

#endif /* GNB_RADIO_CFG_H */
