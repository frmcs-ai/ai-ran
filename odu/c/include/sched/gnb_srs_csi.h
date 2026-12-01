/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * gnb_srs_csi.h - SRS + CSI-RS resource scheduling and SRS-based UL CSI
 * (TS 38.214 §6.2.1: "The UE may be configured with one or more
 * Sounding Reference Signal (SRS) resource sets as configured by the
 * higher layer parameter SRS-ResourceSet or SRS-PosResourceSet";
 * section 5.1.6 CSI-RS; TS 38.211 6.4.1.4
 * SRS, 7.4.1.5 CSI-RS). TS 38.211 6.4.1.4.1: "An SRS resource is
 * configured by the SRS-Resource IE or the SRS-PosResource IE".
 * The scheduler:
 *  - places periodic CSI-RS in the DL grid so the UE can measure and
 *    report CQI/PMI/RI (feeds gnb_link_on_cqi/ri),
 *  - triggers periodic/aperiodic SRS in the UL grid and, from the PHY's
 *    SRS.indication (per-PRB SINR, wideband SNR, timing), derives the UL
 *    link estimate (wideband SINR -> UL MCS, rank).
 */
#ifndef GNB_SRS_CSI_H
#define GNB_SRS_CSI_H

#include "sched/gnb_radio_cfg.h"

#include <stdint.h>

/* Dedicated CSI-RS resource + CQI report parameters. These MUST match
 * the NZP-CSI-RS-Resource and CSI-ReportConfig the RRCSetup hands the
 * UE (odu/internal/sib/rrcsetup.go buildSetupCSIMeas) — the UE can only
 * measure a CSI-RS it was configured with, and only reports on the
 * PUCCH resource / slot the report config names.
 *
 * They are READ from the pushed radio configuration, never written
 * here. This block used to hold six literals describing one port,
 * row 1, density three, noCDM and a 4-bit bitmap, with nothing joining
 * them to what the RRCSetup builds -- so when the cell was configured
 * for two ports the RRCSetup moved and these did not, and the O-DU
 * would have gone on transmitting a resource the UE was not looking
 * for. CheckRadioConfig now compares every one of them.
 *
 * Each is a member of a TS 38.331 information element -- nrofPorts,
 * cdm-Type, density and frequencyDomainAllocation of
 * CSI-RS-ResourceMapping, nrofRBs of CSI-FrequencyOccupation, and the
 * periodicity and offset of CSI-ResourcePeriodicityAndOffset -- so the
 * specification bounds every one of them and chooses none of them. The
 * bounds are enforced where the configuration is installed, in
 * gnb_radio_cfg_set. */
#define CSI_RS_NROF_PORTS_IDX (gnb_radio_cfg_active()->csi_rs_nrof_ports)
#define CSI_RS_PORTS          csi_rs_port_count(CSI_RS_NROF_PORTS_IDX)
#define CSI_RS_FREQ_DOMAIN    (gnb_radio_cfg_active()->csi_rs_freq_domain_bitmap)
#define CSI_RS_FD_ALTERNATIVE (gnb_radio_cfg_active()->csi_rs_freq_domain_row)
#define CSI_RS_DENSITY        (gnb_radio_cfg_active()->csi_rs_density)
#define CSI_RS_CDM_TYPE       (gnb_radio_cfg_active()->csi_rs_cdm_type)
#define CSI_RS_SYMBOL  (gnb_radio_cfg_active()->csi_rs_symbol)        /* firstOFDMSymbolInTimeDomain  */
#define CSI_RS_PERIOD_SLOTS  (gnb_radio_cfg_active()->csi_rs_period_slots)       /* slots40                      */
/* The configured CSI-RS offset is checked against the resolved slot map
 * and the other scheduled resources; no deployment-specific slot list is
 * compiled here. */
#define CSI_RS_OFFSET_SLOTS  (gnb_radio_cfg_active()->csi_rs_offset_slots)
/* CONFIGURATION within a specification floor: TS 38.214 5.2.2.3.1
 * governs the NZP CSI-RS resource -- "The UE can be configured with one
 * or more NZP CSI-RS resource set configuration(s)" -- and the PHY
 * requires at least 24 RB and a multiple of 4. Which width inside that
 * is the deployment's (CSI-FrequencyOccupation nrofRBs), so it arrives
 * with the rest rather than being a 48 written here and a different
 * number in the RRCSetup. */
#define CSI_RS_NROF_RBS       (gnb_radio_cfg_active()->csi_rs_nrof_rbs)

/* The TS 38.211 Table 7.4.1.5.3-1 ROW, which is what FAPI's CSI-RS PDU
 * asks for -- a different thing from the RRC frequencyDomainAllocation
 * alternative above, though both are called a row.
 *
 * It is DERIVED, not configured: the table keys the row on the port
 * count, the density and the CDM type, all three of which the UE has
 * already been told. Table 7.4.1.5.3-1, "CSI-RS locations within a
 * slot", opens with
 *
 *     Row   Ports   Density   cdm-Type
 *      1      1        3       noCDM
 *      2      1     1, 0.5     noCDM
 *      3      2     1, 0.5     fd-CDM2
 *
 * and every later row needs 4 or more ports. Those three are the ones
 * a cell configured for p1 or p2 can reach; anything else returns 0,
 * which the caller must treat as "this build cannot emit that
 * resource" rather than falling back to row 1 -- a wrong row puts the
 * reference signal on REs the UE does not look at.
 *
 * The bit-string width the alternative fixes is the cross-check:
 * TS 38.211 gives "L = [b3]b0" for row 1, "L = [b11]b0" for row 2 and
 * six bits "for all other cases", so row 1 pairs with the RRC row1
 * alternative, row 2 with row2, and row 3 with other. A pair that does
 * not correspond is a configuration the UE and the gNB read
 * differently. */
/* TS 38.211 Table 7.4.1.5.3-1 rows 1-8 and the frequencyDomainAllocation
 * alternative that selects them (7.4.1.5.3: "[b3..b0] for row 1,
 * [b11..b0] for row 2, [b2..b0] for row 4, [b5..b0] for all other
 * cases"). Rows 6 and 7 share ports, density and cdm-Type; they differ
 * in the k_i the bitmap names -- four CDM groups on one symbol (row 6)
 * against two on two symbols (row 7) -- so the set bits tell them
 * apart. cdm-Type is the TS 38.331 enumeration index: 0 noCDM,
 * 1 fd-CDM2, 2 cdm4-FD2-TD2. fd_row is the alternative as configured
 * (1, 2, 4; 0 = other). */
static inline uint8_t csi_rs_table_row(uint8_t ports, uint16_t density,
                                       uint16_t cdm_type, uint16_t fd_row,
                                       uint16_t fd_bitmap)
{
    unsigned set = 0;
    for (unsigned b = fd_bitmap; b; b &= b - 1u) set++;
    if (ports == 1u && density == CSI_RS_DENSITY_THREE && cdm_type == 0u && fd_row == 1u)
        return 1u;
    if (ports == 1u && density == CSI_RS_DENSITY_ONE && cdm_type == 0u && fd_row == 2u)
        return 2u;
    if (ports == 2u && density == CSI_RS_DENSITY_ONE && cdm_type == 1u && fd_row == 0u)
        return 3u;
    if (ports == 4u && density == CSI_RS_DENSITY_ONE && cdm_type == 1u && fd_row == 4u)
        return 4u;
    if (ports == 4u && density == CSI_RS_DENSITY_ONE && cdm_type == 1u && fd_row == 0u)
        return 5u;
    if (ports == 8u && density == CSI_RS_DENSITY_ONE && cdm_type == 1u && fd_row == 0u && set == 4u)
        return 6u;
    if (ports == 8u && density == CSI_RS_DENSITY_ONE && cdm_type == 1u && fd_row == 0u && set == 2u)
        return 7u;
    if (ports == 8u && density == CSI_RS_DENSITY_ONE && cdm_type == 2u && fd_row == 0u && set == 2u)
        return 8u;
    return 0u;
}

/* The row this cell's configured resource sits in. */
#define CSI_RS_ROW  csi_rs_table_row(CSI_RS_PORTS, CSI_RS_DENSITY, CSI_RS_CDM_TYPE, \
                                     CSI_RS_FD_ALTERNATIVE, CSI_RS_FREQ_DOMAIN)
/* Periodic CQI report: PUCCH format 2 on resource 2, every 40 slots at
 * an UL slot of the pattern. Wideband CQI on a 1-port resource is a
 * 4-bit CSI part 1 payload. TS 38.212 6.3.1.1.2 ("CSI only") gives the
 * field widths -- "If CSI-ReportSubConfig is configured, for a
 * corresponding CSI sub-report, the bitwidth of a CSI field of the CSI
 * sub-report is determined following the procedure in this clause
 * 6.3.1.1.2" -- and for one port with one resource CRI, RI and PMI are
 * all zero-width. */
#define CSI_REPORT_PERIOD_SLOTS  (gnb_radio_cfg_active()->csi_report_period)
/* Slot 19 (UL in the DDDDDDDSUU pattern): clear of the HARQ-ACK slot
 * (DL SRB slot 3 + k1 6 = 9) and of the PUSCH slots (8/18). A UE
 * multiplexes all UCI due in a slot into ONE PUCCH. TS 38.213 §9.2.5
 * "is applicable to the case that a UE has resources for PUCCH
 * transmissions or for PUCCH and PUSCH transmissions that overlap in
 * time and each PUCCH transmission is over a single slot without
 * repetitions" -- so a CSI occasion sharing a slot with HARQ-ACK would
 * leave one of the two armed receptions decoding noise. */
#define CSI_REPORT_OFFSET_SLOTS  (gnb_radio_cfg_active()->csi_report_offset)
/* The wideband CSI report the UE was configured to send (TS 38.212
 * 6.3.1.1.2): its width, derived by the RRC projection from the
 * CSI-RS ports, resources, maxMIMO-Layers and codebook (mimo.go) and
 * pushed as csi-report-bits, arms the PHY and sizes the PUCCH. */
#define CSI_REPORT_BITS  (gnb_radio_cfg_active()->csi_report_bits)
/* The report's two parts (TS 38.212 6.3.1.1.2); part 2 is 0 when the
 * report is one part, and part 1 is then the whole of it. */
#define CSI_PART2_BITS   (gnb_radio_cfg_active()->csi_part2_bits)
#define CSI_PART1_BITS   ((uint16_t)(CSI_REPORT_BITS - CSI_PART2_BITS))
/* The CRI and RI widths at the head of that report, and the ranks the
 * UE may report (TS 38.212 Table 6.3.1.1.2-3; the RRC projection
 * derives them with the report width). */
#define CSI_CRI_BITS     (gnb_radio_cfg_active()->csi_cri_bits)
#define CSI_RI_BITS      (gnb_radio_cfg_active()->csi_ri_bits)

/* Does the CSI-RS occasion claim this slot? The DL data scheduler asks
 * rather than repeating the offset, so the occasion has ONE definition.
 *
 * The argument is the ABSOLUTE slot, the same one gnb_csi_rs_due folds
 * the occasion onto. Taking a slot-within-the-frame instead made the
 * claim permanent: with a period of 40 slots and a frame of 20, "slot %
 * 40" is the slot itself, so the offset's slot was withheld from the
 * downlink data scheduler in EVERY frame rather than in the one frame of
 * twenty that carries the occasion. On the 100 MHz reference cell that
 * was the last downlink slot the broadcast, RAR, Msg4 and UL-DCI slots
 * had left, so no RRC or NAS message downstream of Msg4 could be
 * scheduled at all. */
static inline int gnb_csi_rs_slot_claims(uint64_t abs_slot)
{
    const uint16_t period = CSI_RS_PERIOD_SLOTS;
    return period != 0u &&
           (abs_slot % period) == (CSI_RS_OFFSET_SLOTS % period);
}

/* A UE's periodic CSI report occasion (its CSI-ReportConfig
 * reportSlotConfig, TS 38.214 5.2.1.4): the UEs of one format-2 block
 * are spread over the uplink slots of the report period, counted from
 * the configured offset; a pure function of the C-RNTI (see
 * gnb_pucch_f2_prb_for_rnti). */
/* The report slots of the CSI period that are uplink (the pairs' second index). */
unsigned gnb_csi_report_slot_count(void);
uint16_t gnb_csi_report_offset_for_rnti(uint16_t rnti);
/* Whether a slot can be some UE's report occasion: the uplink map holds
 * the format-2 blocks there. */
int gnb_csi_report_slot_claims(uint64_t abs_slot);

/* SCF 222.10.00 Table 3.4.3.3-2 SRS PDU resourceType. */
enum srs_resource_type { SRS_APERIODIC = 0, SRS_SEMI_PERSISTENT = 1, SRS_PERIODIC = 2 };

/* Per-UE SRS configuration (TS 38.331 SRS-Config, one resource in one
 * resource set). A periodic resource has its occasions from
 * period/offset (TS 38.211 6.4.1.4.4); an aperiodic one is transmitted
 * in slot n + slot_offset after a DCI in slot n whose SRS request names
 * the set's trigger state (TS 38.214 6.2.1, TS 38.212 Table
 * 7.3.1.1.2-24). */
struct srs_cfg {
    uint8_t  configured;
    uint8_t  resource_type;   /* enum srs_resource_type                   */
    uint8_t  trigger;         /* aperiodicSRS-ResourceTrigger, 1..3       */
    uint8_t  slot_offset;     /* slotOffset of the aperiodic set          */
    uint16_t prb_start;       /* first sounded RB (TS 38.211 6.4.1.4.3)   */
    uint16_t n_prb;           /* m_SRS,B_SRS                              */
    uint8_t  n_ports;         /* 1,2,4                                    */
    uint8_t  n_symbols;       /* 1,2,4                                    */
    uint8_t  n_repetitions;   /* R: the repetitionFactor of TS 38.331
                               * SRS-Resource.resourceMapping, which is
                               * ENUMERATED {n1, n2, n4}, applied by
                               * TS 38.211 6.4.1.4.3 as the "repetition
                               * factor given by the field
                               * repetitionFactor if configured".
                               * Repeating an SRS symbol is
                               * only meaningful within the resource's
                               * own symbol span, so a repetition factor
                               * above the symbol count is not a tuning
                               * choice the PHY can honour -- it is
                               * malformed, and OAI rejects the whole
                               * resource with "R %d can not be greater
                               * than N_symb_SRS %d". */
    uint8_t  start_sym;       /* within the slot (last symbols)          */
    uint16_t period_slots;    /* SRS periodicity                          */
    uint16_t offset_slots;    /* SRS slot offset                          */
    uint8_t  comb;            /* transmission comb 2/4                    */
};

/* SRS measurement from the PHY's SRS.indication. */
/* The gNB antenna ports a sounded channel is kept over: the most CSI-RS
 * ports a row has (TS 38.211 Table 7.4.1.5.3-1). */
#define GNB_SRS_CHAN_ANT_MAX 32u
struct srs_meas {
    int16_t  wb_snr_q8;       /* wideband SNR in dB, Q8                   */
    uint8_t  rank;            /* UL rank the grant uses, 1..4             */
    uint8_t  rank_measured;   /* 1 when the PHY measured the rank; 0 when
                               * it is the configured maxRank (a
                               * measurement is what may inform the DL
                               * rank by reciprocity, a configuration
                               * is not)                                  */
    uint8_t  tpmi;            /* TPMI of TS 38.211 Table 6.3.1.5-1 for the
                               * DCI 0_1 precoding field                  */
    uint16_t ta;             /* timing advance estimate                  */
    uint8_t  valid;
    uint64_t abs_slot;        /* the slot the measurement was made in     */
    /* The sounded channel of the UE's strongest SRS port over the gNB
     * antennas, the PRG in the middle of the report (SCF 222 3.4.10.1
     * Channel I/Q Matrix), for MU-MIMO grouping by correlation. */
    int32_t  chan_re[GNB_SRS_CHAN_ANT_MAX], chan_im[GNB_SRS_CHAN_ANT_MAX];
    uint8_t  chan_n;          /* gNB antennas sounded, 0 for none */
    uint8_t  chan_valid;
};
/* The sounded channel of a report, published off the scheduler's thread
 * (the nFAPI receiver) and taken on it when the report's TPMI and rank
 * arrive (plan_on_srs_report): m's chan fields filled, 1 when one is
 * held for the C-RNTI. */
void gnb_srs_chan_publish(uint16_t rnti, const struct srs_meas *m);
int  gnb_srs_chan_take(uint16_t rnti, struct srs_meas *m);

/* Per-UE CSI-RS / reporting configuration (TS 38.331 CSI-MeasConfig). */
struct csi_cfg {
    uint8_t  configured;
    uint16_t period_slots;    /* CSI-RS periodicity                       */
    uint16_t offset_slots;
    uint8_t  n_ports;         /* CSI-RS ports (1,2,4,8,...)               */
    /* Periodic CQI/PMI/RI report cadence, in slots. Sixteen bits because
     * TS 38.331 CSI-ReportPeriodicityAndOffset is a CHOICE over slots4,
     * slots5, slots8, slots10, slots16, slots20, slots40, slots80,
     * slots160 and slots320: an eight-bit field silently turned a legal
     * slots320 configuration into 64 and put every UE's report in the
     * wrong slot. */
    uint16_t report_period_slots;
    /* Offset of this UE's report within that cadence. Per UE: TS 38.331
     * makes CSI-ReportConfig.reportSlotConfig dedicated configuration,
     * and a cell-wide offset put every UE's report in one slot -- the
     * same slot Msg3 lands in, which is what capped the cell. */
    uint16_t report_offset_slots;
};

/* A CSI-RS / SRS placement the scheduler emits into the DL / UL grid. */
struct csi_rs_grant { int valid; uint16_t sfn; uint8_t slot; uint8_t n_ports, start_sym; };
struct srs_grant {
    int valid;
    uint16_t rnti, sfn;
    uint8_t slot, n_ports, start_sym, n_sym, n_rep, comb;
    /* The FAPI SRS PDU must describe the same periodic resource whose
     * occasion was selected above; these are not builder fallbacks. */
    uint16_t period_slots, offset_slots;
};

/* Copy the already-pushed CSI radio configuration into a UE context. */
void gnb_csi_default(struct csi_cfg *c, uint16_t rnti);
/* Same for the SRS resource the RRCSetup configures (gnb_radio_cfg
 * srs_*): configured when the profile carries one. */
void gnb_srs_default(struct srs_cfg *s);
/* Read an SRS.indication "Channel I/Q Matrix" report (SCF 222.10.00
 * Table 3.4.10.0C-1, 3.4.10.1 I-Q representation) into a measurement:
 * the TPMI of TS 38.211 Table 6.3.1.5-1 for one layer over the UE's
 * SRS ports (the port with the larger channel power, summed over the
 * gNB antennas and the reported PRGs), rank = 1 (the configured maxRank
 * this cell's DCI 0_1 precoding field names one layer for). Returns 0,
 * or -1 for a report the layout does not describe. */
/* The same with the codebookSubset given (GNB_UL_CB_*), which bounds the
 * TPMIs a choice may fall on; gnb_srs_parse_iq_report takes the active
 * radio configuration's. */
int gnb_srs_parse_iq_report_subset(const uint8_t *v, uint32_t len, uint8_t subset, struct srs_meas *m);
int gnb_srs_parse_iq_report(const uint8_t *v, uint32_t len, struct srs_meas *m);
/* Same, with this UE's own report offset. */
uint16_t gnb_csi_report_offset(void);

/* Is this slot an SRS occasion for the UE? If so fill *g. */
int gnb_srs_due(const struct srs_cfg *s, uint16_t rnti, uint16_t sfn, uint8_t slot,
                struct srs_grant *g);
/* Is this slot a CSI-RS occasion for the cell? If so fill *g. */
/* Is abs_slot a periodic CQI report occasion for this UE's report
 * config (the slot the UE transmits CSI part 1 on PUCCH format 2)? */
int gnb_csi_report_due(const struct csi_cfg *c, uint64_t abs_slot);

int gnb_csi_rs_due(const struct csi_cfg *c, uint16_t sfn, uint8_t slot,
                   struct csi_rs_grant *g);

/* Map an SNR (dB, Q8) to a CQI index, used when deriving a DL CQI from
 * an uplink measurement because the UE has not reported one.
 *
 * POLICY, and the citation here used to say otherwise. It named Table
 * 5.2.2.1-3, which is the 4-bit CQI Table 2; every consumer reads the
 * returned index against Table 5.2.2.1-2, so the comment pointed at a
 * different table from the one the number is spent on. In fact neither
 * table fixes this function. TS 38.214 5.2.2.1 says only that "The CQI
 * indices and their interpretations are given in Table 5.2.2.1-2 or
 * Table 5.2.2.1-4 for reporting CQI based on QPSK, 16QAM and 64QAM" --
 * what an index MEANS. WHICH index a given SINR deserves is a receiver
 * judgement the specification leaves to the UE, and there is no UE
 * report on this path, so the curve is ours. The index it returns is
 * interpreted per Table 5.2.2.1-2. */
uint8_t gnb_snr_to_cqi(int16_t snr_q8);

#endif /* GNB_SRS_CSI_H */
