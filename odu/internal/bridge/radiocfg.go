// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package bridge

/*
#cgo CFLAGS: -I${SRCDIR}/../../c/include
#include "sched/gnb_radio_cfg.h"
#include "up_api.h"
*/
import "C"

import "fmt"

// SchedulerRadioResources is the C scheduler's view of the UE radio
// resources: where it arms PUCCH receptions and when it expects CSI.
//
// It is read from the COMPILED library rather than from the header,
// because Go does not invalidate its build cache when a C header
// changes -- a check that read the header could pass against a stale
// copy, which is a guard that cannot fail.
type SchedulerRadioResources struct {
	PUCCHDedicatedPRB      int64
	PUCCHDedicatedPRBCount int64
	PUCCHDedicatedSymbol   int64
	// The format of the dedicated resource of PUCCH resource set 0 and
	// its symbols (TS 38.213 9.2.1: format 0 or format 1).
	PUCCHDedicatedFormat  int64
	PUCCHDedicatedSymbols int64
	// Resource set 1's format and, for format 3, its flags.
	PUCCHCSIFormat        int64
	PUCCHCSIAddDMRS       int64
	PUCCHCSIPi2BPSK       int64
	PUCCHCSIOCCLength     int64
	PUCCHCSIOCCIndex      int64
	CSIPart2Bits          int64
	SFIRNTI               int64
	SFIPeriodSlots        int64
	SFIOffsetSlots        int64
	SFIDCIPayloadBits     int64
	SFICombinationIdx     int64
	PUCCHCSIPRB           int64
	PUCCHCSINrofPRBs      int64
	PUCCHCSIResources     int64
	PUCCHCSIPRBStride     int64
	PUCCHMaxCodeRate      int64
	CSIRSOffsetSlots      int64
	CSIRSPeriodSlots      int64
	CSIRSSymbol           int64
	CSIReportOffsetSlots  int64
	CSIReportPeriodSlots  int64
	SRPeriodSlots         int64
	SROffsetSlots         int64
	SRUCIBits             int64
	RAResponseWindowSlots int64
	RAContResolTimerMs    int64
	PUCCHResourceCommon   int64
	// The CSI-RS resource itself. The scheduler transmits it and the
	// RRCSetup tells the UE to measure it. Before these crossed the
	// seam, the C side held six constants describing a one-port, row-1,
	// density-three, noCDM resource and nothing compared them against
	// what the UE was told -- so a cell reconfigured for two ports
	// would have transmitted the old resource at a UE looking for the
	// new one, and reported nothing anywhere.
	CSIRSNrofPortsIndex   int64
	CSICRIBits            int64
	CSIRIBits             int64
	CSIMaxRank            int64
	CSIReportBits         int64
	CSIRSCdmType          int64
	CSIRSDensity          int64
	CSIRSFreqDomainRow    int64
	CSIRSFreqDomainBitmap int64
	CSIRSNrofRBs          int64
	CSIRSStartRB          int64
	// The SS/PBCH burst and Type0-PDCCH occasions cell.Resolve derived
	// (TS 38.213 clauses 4.1 and 13); entries beyond SSBCount read 0.
	SSBPeriodSlots       int64
	SSBCount             int64
	SSBIndex             [8]int64
	SSBSlot              [8]int64
	SSBFirstSymbol       [8]int64
	SIB1PeriodSlots      int64
	SIB1Slot             [8]int64
	SIB1PDCCHFirstSymbol [8]int64
	// The broadcast PUSCH k2 ladder the scheduler selects rows from;
	// entries beyond PUSCHTDACount read 0.
	PUSCHTDACount               int64
	PUSCHTDAK2                  [16]int64
	Msg4PUCCHNCCE               int64
	Msg4PUCCHCCEIndex           int64
	Msg4PUCCHResourceIndicator  int64
	Msg4MCS                     int64
	Msg4TPC                     int64
	Msg4TimeDomainAssignment    int64
	CommonPDCCHStartSymbol      int64
	CommonPDCCHAggregationLevel int64
	CommonPDCCHFirstCCEIndex    int64
	CommonPDCCHCandidates       int64
	// The UE-specific search space (SearchSpace#5 on CORESET#1) and the
	// DCI 0_1 / 1_1 field widths, projected by the RRC builder from the
	// RRCSetup it emits (TS 38.212 7.3.1.1.2 / 7.3.1.2.2).
	Coreset1ID                                                                                                                                                                                                                                                                                             int64
	Coreset1FreqDomain                                                                                                                                                                                                                                                                                     int64
	Coreset1Duration                                                                                                                                                                                                                                                                                       int64
	Coreset1PrecoderGranularity                                                                                                                                                                                                                                                                            int64
	Coreset1NCCE                                                                                                                                                                                                                                                                                           int64
	SS5AL2Candidates                                                                                                                                                                                                                                                                                       int64
	SS5AL4Candidates                                                                                                                                                                                                                                                                                       int64
	SS5AL1Candidates                                                                                                                                                                                                                                                                                       int64
	SS5AL8Candidates                                                                                                                                                                                                                                                                                       int64
	SS5AL16Candidates                                                                                                                                                                                                                                                                                      int64
	TimeAlignmentTimerMS                                                                                                                                                                                                                                                                                   int64
	PDSCHMCSTable                                                                                                                                                                                                                                                                                          int64
	PUSCHMCSTable                                                                                                                                                                                                                                                                                          int64
	CQITable                                                                                                                                                                                                                                                                                               int64
	SS5FirstSymbol                                                                                                                                                                                                                                                                                         int64
	DLDataToULACKCount                                                                                                                                                                                                                                                                                     int64
	DLDataToULACK                                                                                                                                                                                                                                                                                          [8]int64
	PDSCHHARQACKCodebook                                                                                                                                                                                                                                                                                   int64
	PUSCHTransformPrecoder, PUSCHTpPi2BPSK, PUSCHMCSTableTP, DCI01DMRSBits                                                                                                                                                                                                                                 int64
	TRSConfigured, TRSFirstSymbol, TRSPeriodSlots, TRSOffsetSlots, TRSStartRB, TRSNrofRBs, TRSFreqDomainBitmap                                                                                                                                                                                             int64
	PRSConfigured, PRSNumSymbols, PRSCombSize, PRSCombOffset, PRSFirstSymbol, PRSNumRBs, PRSStartRB, PRSPeriod, PRSSlotOffset, PRSResSlotOffset, PRSRep, PRSGap, PRSNID, PRSPowerOffset                                                                                                                    int64
	PTRSDlConfigured, PTRSDlFreqCount, PTRSDlTimeCount, PTRSDlReOffset, PTRSDlEpreRatio, PTRSDlFreq0, PTRSDlFreq1, PTRSDlTime0, PTRSDlTime1, PTRSDlTime2, PTRSUlConfigured, PTRSUlFreqCount, PTRSUlTimeCount, PTRSUlReOffset, PTRSUlPower, PTRSUlFreq0, PTRSUlFreq1, PTRSUlTime0, PTRSUlTime1, PTRSUlTime2 int64
	// PTRS-UplinkConfig maxNrofPorts and transformPrecoderEnabled: the five
	// sampleDensity thresholds and timeDensityTransformPrecoding (TS 38.331).
	PTRSUlMaxPorts, PTRSUlTPConfigured, PTRSUlTPTimeDensity int64
	/* CSI-ReportConfig reportFreqConfiguration: the PRBs of a sub-band
	 * when the report is per sub-band, 0 when it is wideband. */
	CSISubbandSize int64
	/* PDSCH-Config / PUSCH-Config resourceAllocation (0 type0, 1 type1, 2
	 * dynamicSwitch) and rbg-Size (0 config1, 1 config2): the form of the
	 * DCI 1_1 / 0_1 frequency domain resource assignment (TS 38.214
	 * 5.1.2.2, 6.1.2.2). */
	PDSCHResourceAllocation, PDSCHRBGSize, PUSCHResourceAllocation, PUSCHRBGSize int64
	/* The DCI 0_1 bandwidth part indicator's width and the slots the UE
	 * needs to change its active part (TS 38.213 12). */
	DCI01BWPBits, BWPSwitchDelaySlots                                                     int64
	PTRSUlTPSampleDensity                                                                 [5]int64
	DRXConfigured, DRXLongCycleMS, DRXStartOffsetMS, DRXShortCycleMS, DRXShortCycleTimer  int64
	DRXOnDurationX32, DRXSlotOffsetX32, DRXInactivityMS, DRXHARQRTTSymDL, DRXHARQRTTSymUL int64
	DRXRetxSlotsDL, DRXRetxSlotsUL                                                        int64
	/* The Rel-17 NTN HARQ fields (TS 38.331 6.3.2): the DCI process number
	 * width, downlinkHARQ-FeedbackDisabled and uplinkHARQ-Mode as masks
	 * with their "configured" flags. */
	DCIHARQBits, DLHARQFeedbackDisabled, DLHARQFeedbackDisabledConfigured int64
	ULHARQModeConfigured, ULHARQModeA                                     int64
	PDSCHListCount                                                        int64
	PDSCHListStart                                                        [16]int64
	PDSCHListLength                                                       [16]int64
	DCI11Bits                                                             int64
	DCI11TDABits                                                          int64
	DCI11DAIBits                                                          int64
	DCI11K1Bits                                                           int64
	DCI11APBits                                                           int64
	DCI11TB2Bits                                                          int64
	PUSCHMaxRank                                                          int64
	PUSCHCodebookSubset                                                   int64
	UCIOnPUSCHScaling                                                     int64
	BetaOffsetACKIndex1                                                   int64
	BetaOffsetACKIndex2                                                   int64
	BetaOffsetACKIndex3                                                   int64
	BetaOffsetCSIPart1Index1                                              int64
	BetaOffsetCSIPart1Index2                                              int64
	BetaOffsetCSIPart2Index1                                              int64
	BetaOffsetCSIPart2Index2                                              int64
	DCI01Bits                                                             int64
	DCI01TDABits                                                          int64
	DCI01FHBits                                                           int64
	DCI01DAIBits                                                          int64
	DCI01SRIBits                                                          int64
	DCI01PrecBits                                                         int64
	DCI01APBits                                                           int64
	DCI01CSIBits                                                          int64
	CommonPDCCHPowerControlOffsetSS                                       int64
	CommonDCIPayloadBits                                                  int64
	SIB1RBStart                                                           int64
	SIB1MinRBSize                                                         int64
	SIB1MCS                                                               int64
	SIB1TimeDomainAssignment                                              int64
	SIB1PDSCHStartSymbol                                                  int64
	SIB1PDSCHNumSymbols                                                   int64
	SIB1PDSCHDMRSSymbPos                                                  int64
	SIB1PDSCHNumDMRSCDMGroups                                             int64
	DLDataRBStart                                                         int64
	DLDataTimeDomainAssignment                                            int64
	DLDataStartSymbol                                                     int64
	DLDataNumSymbols                                                      int64
	DLDataDMRSSymbPos                                                     int64
	DLDataDedicatedDMRSSymbPos                                            int64
	DLDataDedicatedDMRS2SymbPos                                           int64
	DLSpecialTimeDomainAssignment                                         int64
	DLSpecialStartSymbol                                                  int64
	DLSpecialNumSymbols                                                   int64
	DLSpecialDMRSSymbPos                                                  int64
	DLSpecialDedicatedDMRSSymbPos                                         int64
	DLSpecialDedicatedDMRS2SymbPos                                        int64
	PDSCHDMRSType                                                         int64
	PDSCHDMRSMaxLength                                                    int64
	PDSCHMaxCodewords                                                     int64
	DLDataTPC                                                             int64
	DLDataPUCCHResourceIndicator                                          int64
	DLDataNumDMRSCDMGroups                                                int64
	DLDataXOverhead                                                       int64
	RARRBStart                                                            int64
	RARRBStep                                                             int64
	RARMaxRBSize                                                          int64
	RARMCS                                                                int64
	RARTimeDomainAssignment                                               int64
	RARTBScaling                                                          int64
	ULDataRBStart                                                         int64
	ULDataStartSymbol                                                     int64
	ULDataNumSymbols                                                      int64
	ULDataDMRSSymbPos                                                     int64
	ULDataNumDMRSCDMGroups                                                int64
	ULTransformPrecoding                                                  int64
	ULDataXOverhead                                                       int64
	Msg3FrequencyHopping                                                  int64
	Msg3CSIRequest                                                        int64
	PUCCHCSIStartSymbol                                                   int64
	PUCCHCSINumSymbols                                                    int64
	PUCCHCSIFreqHop                                                       int64
	PUCCHCSISecondHopPRB                                                  int64
	SRSConfigIndex                                                        int64
	SRSBandwidthIndex                                                     int64
	SRSBandwidthSize                                                      int64
	SRSBandwidthStart                                                     int64
	SRSSequenceNumber                                                     int64
	SRSUsage                                                              int64
	SRSReportType                                                         int64
	SRSReportPRGSize                                                      int64
	SRSNrofPorts                                                          int64
	SRSAperiodicTrigger                                                   int64
	SRSSlotOffset                                                         int64
	SRSL0                                                                 int64
	SRSNrofSymbols                                                        int64
	SRSRepetition                                                         int64
	SRSComb                                                               int64
	SRSResourceType                                                       int64
	SRSSequenceID                                                         int64
	CSIRSPowerControlOffset                                               int64
	CSIRSPowerControlOffsetSS                                             int64
	DRBLCIDOffset                                                         int64
}

// radioKeys is the ONE list of the radio resources that cross this
// seam. Push and compare are both generated from it, which is what
// makes "pushed but never compared" impossible rather than merely
// unlikely: adding a Set without a Get does not compile, and a key that
// appears here is checked in both directions by CheckRadioConfig.
//
// The hand-maintained version of this had exactly that hole. The push
// wrote thirteen fields and the comparison map listed ten, and the
// comparison loop skipped whatever it could not find -- so msg3-k2,
// ra-response-window-slots and ra-cont-resol-timer-ms crossed into the
// scheduler with no guard on them at all, which is the same as not
// having a guard.
type radioKey struct {
	Key string
	Get func(SchedulerRadioResources) int64
	Set func(*C.struct_gnb_radio_cfg, int64)
}

var radioKeys = []radioKey{
	{"pucch-dedicated-prb",
		func(r SchedulerRadioResources) int64 { return r.PUCCHDedicatedPRB },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_ded_prb = C.uint16_t(v) }},
	{"pucch-dedicated-prb-count",
		func(r SchedulerRadioResources) int64 { return r.PUCCHDedicatedPRBCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_ded_nrof_prb = C.uint8_t(v) }},
	{"pucch-dedicated-symbol",
		func(r SchedulerRadioResources) int64 { return r.PUCCHDedicatedSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_ded_sym = C.uint16_t(v) }},
	{"pucch-dedicated-format",
		func(r SchedulerRadioResources) int64 { return r.PUCCHDedicatedFormat },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_ded_format = C.uint8_t(v) }},
	{"pucch-dedicated-symbols",
		func(r SchedulerRadioResources) int64 { return r.PUCCHDedicatedSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_ded_num_symbols = C.uint8_t(v) }},
	{"pucch-csi-format",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIFormat },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_format = C.uint8_t(v) }},
	{"pucch-csi-add-dmrs",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIAddDMRS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_add_dmrs = C.uint8_t(v) }},
	{"pucch-csi-pi2bpsk",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIPi2BPSK },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_pi2bpsk = C.uint8_t(v) }},
	{"sfi-rnti",
		func(r SchedulerRadioResources) int64 { return r.SFIRNTI },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sfi_rnti = C.uint16_t(v) }},
	{"sfi-period-slots",
		func(r SchedulerRadioResources) int64 { return r.SFIPeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sfi_period_slots = C.uint16_t(v) }},
	{"sfi-offset-slots",
		func(r SchedulerRadioResources) int64 { return r.SFIOffsetSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sfi_offset_slots = C.uint16_t(v) }},
	{"sfi-dci-payload-bits",
		func(r SchedulerRadioResources) int64 { return r.SFIDCIPayloadBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sfi_dci_payload_bits = C.uint8_t(v) }},
	{"sfi-combination-index",
		func(r SchedulerRadioResources) int64 { return r.SFICombinationIdx },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sfi_combination_index = C.uint8_t(v) }},
	{"csi-part2-bits",
		func(r SchedulerRadioResources) int64 { return r.CSIPart2Bits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_part2_bits = C.uint16_t(v) }},
	{"pucch-csi-occ-len",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIOCCLength },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_occ_len = C.uint8_t(v) }},
	{"pucch-csi-occ-idx",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIOCCIndex },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_occ_idx = C.uint8_t(v) }},
	{"pucch-csi-prb",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIPRB },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_prb = C.uint16_t(v) }},
	// DERIVED, not configured: pucchFormat2MinPRBs computes it from the
	// UCI payload and maxCodeRate (TS 38.213 9.2.5.2). It crosses here
	// so the scheduler arms the resource the UE was actually given; it
	// is not a number anybody may pick.
	{"pucch-csi-nrof-prbs",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSINrofPRBs },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_nrof_prb = C.uint16_t(v) }},
	{"pucch-csi-resources",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIResources },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_resources = C.uint8_t(v) }},
	{"pucch-csi-prb-stride",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIPRBStride },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_prb_stride = C.uint16_t(v) }},
	{"pucch-max-code-rate",
		func(r SchedulerRadioResources) int64 { return r.PUCCHMaxCodeRate },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_max_code_rate = C.uint8_t(v) }},
	{"csi-rs-offset-slots",
		func(r SchedulerRadioResources) int64 { return r.CSIRSOffsetSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_offset_slots = C.uint16_t(v) }},
	{"csi-rs-period-slots",
		func(r SchedulerRadioResources) int64 { return r.CSIRSPeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_period_slots = C.uint16_t(v) }},
	{"csi-rs-symbol",
		func(r SchedulerRadioResources) int64 { return r.CSIRSSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_symbol = C.uint16_t(v) }},
	{"csi-report-offset",
		func(r SchedulerRadioResources) int64 { return r.CSIReportOffsetSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_report_offset = C.uint16_t(v) }},
	{"csi-report-period",
		func(r SchedulerRadioResources) int64 { return r.CSIReportPeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_report_period = C.uint16_t(v) }},
	{"sr-period-slots",
		func(r SchedulerRadioResources) int64 { return r.SRPeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sr_period_slots = C.uint16_t(v) }},
	{"sr-offset-slots",
		func(r SchedulerRadioResources) int64 { return r.SROffsetSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sr_offset_slots = C.uint16_t(v) }},
	{"sr-uci-bits",
		func(r SchedulerRadioResources) int64 { return r.SRUCIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sr_uci_bits = C.uint16_t(v) }},
	{"ra-response-window-slots",
		func(r SchedulerRadioResources) int64 { return r.RAResponseWindowSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ra_response_window_slots = C.uint16_t(v) }},
	{"ra-cont-resol-timer-ms",
		func(r SchedulerRadioResources) int64 { return r.RAContResolTimerMs },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ra_cont_resol_timer_ms = C.uint16_t(v) }},
	{"pucch-resource-common",
		func(r SchedulerRadioResources) int64 { return r.PUCCHResourceCommon },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_resource_common = C.uint8_t(v) }},
	// nrofPorts travels as the TS 38.331 ENUMERATED INDEX, not a count:
	// it is what the UE is told, and both sides convert it through the
	// same list (nrofPortsCount in odu/internal/sib, csi_rs_port_count
	// in sched/gnb_radio_cfg.h). They must, because the CSI part 1
	// width is derived from the COUNT on both sides -- two ports make
	// it 5 bits rather than 4 -- and two derivations reading different
	// counts size the report PUCCH differently in silence.
	{"csi-rs-nrof-ports",
		func(r SchedulerRadioResources) int64 { return r.CSIRSNrofPortsIndex },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_nrof_ports = C.uint16_t(v) }},
	// The CSI report shape (TS 38.212 6.3.1.1.2): the PHY is armed for
	// csi-report-bits and the scheduler reads the RI after the CRI.
	{"csi-cri-bits",
		func(r SchedulerRadioResources) int64 { return r.CSICRIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_cri_bits = C.uint8_t(v) }},
	{"csi-ri-bits",
		func(r SchedulerRadioResources) int64 { return r.CSIRIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_ri_bits = C.uint8_t(v) }},
	{"csi-max-rank",
		func(r SchedulerRadioResources) int64 { return r.CSIMaxRank },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_max_rank = C.uint8_t(v) }},
	{"csi-report-bits",
		func(r SchedulerRadioResources) int64 { return r.CSIReportBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_report_bits = C.uint16_t(v) }},
	{"csi-rs-cdm-type",
		func(r SchedulerRadioResources) int64 { return r.CSIRSCdmType },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_cdm_type = C.uint16_t(v) }},
	{"csi-rs-density",
		func(r SchedulerRadioResources) int64 { return r.CSIRSDensity },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_density = C.uint16_t(v) }},
	// The alternative and its bitmap travel together: the alternative
	// fixes the bit-string width (row1 4, row2 12, row4 3, other 6), so
	// one without the other is a bitmap the UE reads at a different
	// length than the gNB wrote it.
	{"csi-rs-freq-domain-row",
		func(r SchedulerRadioResources) int64 { return r.CSIRSFreqDomainRow },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_freq_domain_row = C.uint16_t(v) }},
	{"csi-rs-freq-domain-bitmap",
		func(r SchedulerRadioResources) int64 { return r.CSIRSFreqDomainBitmap },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_freq_domain_bitmap = C.uint16_t(v) }},
	{"csi-rs-nrof-rbs",
		func(r SchedulerRadioResources) int64 { return r.CSIRSNrofRBs },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_nrof_rbs = C.uint16_t(v) }},
	{"csi-rs-start-rb",
		func(r SchedulerRadioResources) int64 { return r.CSIRSStartRB },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_start_rb = C.uint16_t(v) }},
	{"ssb-period-slots",
		func(r SchedulerRadioResources) int64 { return r.SSBPeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ssb_period_slots = C.uint32_t(v) }},
	{"ssb-count",
		func(r SchedulerRadioResources) int64 { return r.SSBCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ssb_count = C.uint8_t(v) }},
	{"sib1-period-slots",
		func(r SchedulerRadioResources) int64 { return r.SIB1PeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_period_slots = C.uint32_t(v) }},
	{"pusch-tda-count",
		func(r SchedulerRadioResources) int64 { return r.PUSCHTDACount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_tda_count = C.uint8_t(v) }},
	{"msg4-pucch-n-cce",
		func(r SchedulerRadioResources) int64 { return r.Msg4PUCCHNCCE },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg4_pucch_n_cce = C.uint8_t(v) }},
	{"msg4-pucch-cce-index",
		func(r SchedulerRadioResources) int64 { return r.Msg4PUCCHCCEIndex },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg4_pucch_cce_index = C.uint8_t(v) }},
	{"msg4-pucch-resource-indicator",
		func(r SchedulerRadioResources) int64 { return r.Msg4PUCCHResourceIndicator },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg4_pucch_resource_indicator = C.uint8_t(v) }},
	{"msg4-mcs",
		func(r SchedulerRadioResources) int64 { return r.Msg4MCS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg4_mcs = C.uint8_t(v) }},
	{"msg4-tpc",
		func(r SchedulerRadioResources) int64 { return r.Msg4TPC },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg4_tpc = C.uint8_t(v) }},
	{"msg4-time-domain-assignment",
		func(r SchedulerRadioResources) int64 { return r.Msg4TimeDomainAssignment },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg4_time_domain_assignment = C.uint8_t(v) }},
	{"common-pdcch-start-symbol",
		func(r SchedulerRadioResources) int64 { return r.CommonPDCCHStartSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.common_pdcch_start_symbol = C.uint8_t(v) }},
	{"common-pdcch-aggregation-level",
		func(r SchedulerRadioResources) int64 { return r.CommonPDCCHAggregationLevel },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.common_pdcch_aggregation_level = C.uint8_t(v) }},
	{"common-pdcch-first-cce-index",
		func(r SchedulerRadioResources) int64 { return r.CommonPDCCHFirstCCEIndex },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.common_pdcch_first_cce_index = C.uint8_t(v) }},
	{"common-pdcch-candidates",
		func(r SchedulerRadioResources) int64 { return r.CommonPDCCHCandidates },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.common_pdcch_candidates = C.uint8_t(v) }},
	{"coreset1-id",
		func(r SchedulerRadioResources) int64 { return r.Coreset1ID },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.coreset1_id = C.uint8_t(v) }},
	{"coreset1-freq-domain",
		func(r SchedulerRadioResources) int64 { return r.Coreset1FreqDomain },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.coreset1_freq_domain = C.uint64_t(v) }},
	{"coreset1-duration",
		func(r SchedulerRadioResources) int64 { return r.Coreset1Duration },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.coreset1_duration = C.uint8_t(v) }},
	{"coreset1-precoder-granularity",
		func(r SchedulerRadioResources) int64 { return r.Coreset1PrecoderGranularity },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.coreset1_precoder_granularity = C.uint8_t(v) }},
	{"coreset1-n-cce",
		func(r SchedulerRadioResources) int64 { return r.Coreset1NCCE },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.coreset1_n_cce = C.uint8_t(v) }},
	{"ss5-al2-candidates",
		func(r SchedulerRadioResources) int64 { return r.SS5AL2Candidates },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ss5_al2_candidates = C.uint8_t(v) }},
	{"ss5-al4-candidates",
		func(r SchedulerRadioResources) int64 { return r.SS5AL4Candidates },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ss5_al4_candidates = C.uint8_t(v) }},
	{"ss5-al1-candidates",
		func(r SchedulerRadioResources) int64 { return r.SS5AL1Candidates },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ss5_al1_candidates = C.uint8_t(v) }},
	{"ss5-al8-candidates",
		func(r SchedulerRadioResources) int64 { return r.SS5AL8Candidates },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ss5_al8_candidates = C.uint8_t(v) }},
	{"ss5-al16-candidates",
		func(r SchedulerRadioResources) int64 { return r.SS5AL16Candidates },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ss5_al16_candidates = C.uint8_t(v) }},
	{"time-alignment-timer-ms",
		func(r SchedulerRadioResources) int64 { return r.TimeAlignmentTimerMS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.time_alignment_timer_ms = C.uint16_t(v) }},
	{"pdsch-mcs-table",
		func(r SchedulerRadioResources) int64 { return r.PDSCHMCSTable },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_mcs_table = C.uint8_t(v) }},
	{"pusch-mcs-table",
		func(r SchedulerRadioResources) int64 { return r.PUSCHMCSTable },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_mcs_table = C.uint8_t(v) }},
	{"cqi-table",
		func(r SchedulerRadioResources) int64 { return r.CQITable },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.cqi_table = C.uint8_t(v) }},
	{"ss5-first-symbol",
		func(r SchedulerRadioResources) int64 { return r.SS5FirstSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ss5_first_symbol = C.uint8_t(v) }},
	{"dl-data-to-ul-ack-count",
		func(r SchedulerRadioResources) int64 { return r.DLDataToULACKCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_to_ul_ack_count = C.uint8_t(v) }},
	{"pusch-transform-precoder",
		func(r SchedulerRadioResources) int64 { return r.PUSCHTransformPrecoder },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_transform_precoder = C.uint8_t(v) }},
	{"pusch-tp-pi2bpsk",
		func(r SchedulerRadioResources) int64 { return r.PUSCHTpPi2BPSK },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_tp_pi2bpsk = C.uint8_t(v) }},
	{"pusch-mcs-table-tp",
		func(r SchedulerRadioResources) int64 { return r.PUSCHMCSTableTP },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_mcs_table_tp = C.uint8_t(v) }},
	{"dci-0-1-dmrs-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01DMRSBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_dmrs_bits = C.uint8_t(v) }},
	{"ptrs-dl-configured",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_configured = C.uint8_t(v) }},
	{"ptrs-dl-freq-count",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlFreqCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_freq_count = C.uint8_t(v) }},
	{"ptrs-dl-time-count",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlTimeCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_time_count = C.uint8_t(v) }},
	{"ptrs-dl-re-offset",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlReOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_re_offset = C.uint8_t(v) }},
	{"ptrs-dl-epre-ratio",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlEpreRatio },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_epre_ratio = C.uint8_t(v) }},
	{"ptrs-dl-freq-0",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlFreq0 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_freq[0] = C.uint16_t(v) }},
	{"ptrs-dl-freq-1",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlFreq1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_freq[1] = C.uint16_t(v) }},
	{"ptrs-dl-time-0",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlTime0 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_time[0] = C.uint8_t(v) }},
	{"ptrs-dl-time-1",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlTime1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_time[1] = C.uint8_t(v) }},
	{"ptrs-dl-time-2",
		func(r SchedulerRadioResources) int64 { return r.PTRSDlTime2 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_dl_time[2] = C.uint8_t(v) }},
	{"ptrs-ul-configured",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_configured = C.uint8_t(v) }},
	{"ptrs-ul-freq-count",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlFreqCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_freq_count = C.uint8_t(v) }},
	{"ptrs-ul-time-count",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTimeCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_time_count = C.uint8_t(v) }},
	{"ptrs-ul-re-offset",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlReOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_re_offset = C.uint8_t(v) }},
	{"ptrs-ul-power",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlPower },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_power = C.uint8_t(v) }},
	{"ptrs-ul-freq-0",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlFreq0 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_freq[0] = C.uint16_t(v) }},
	{"ptrs-ul-freq-1",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlFreq1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_freq[1] = C.uint16_t(v) }},
	{"ptrs-ul-time-0",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTime0 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_time[0] = C.uint8_t(v) }},
	{"ptrs-ul-time-1",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTime1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_time[1] = C.uint8_t(v) }},
	{"ptrs-ul-time-2",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTime2 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_time[2] = C.uint8_t(v) }},
	{"dci-0-1-bwp-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01BWPBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_bwp_bits = C.uint8_t(v) }},
	{"bwp-switch-delay-slots",
		func(r SchedulerRadioResources) int64 { return r.BWPSwitchDelaySlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.bwp_switch_delay_slots = C.uint8_t(v) }},
	{"dci-harq-bits",
		func(r SchedulerRadioResources) int64 { return r.DCIHARQBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci_harq_bits = C.uint8_t(v) }},
	{"dl-harq-feedback-disabled",
		func(r SchedulerRadioResources) int64 { return r.DLHARQFeedbackDisabled },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_harq_feedback_disabled = C.uint32_t(v) }},
	{"dl-harq-feedback-disabled-configured",
		func(r SchedulerRadioResources) int64 { return r.DLHARQFeedbackDisabledConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_harq_feedback_disabled_configured = C.uint8_t(v) }},
	{"ul-harq-mode-configured",
		func(r SchedulerRadioResources) int64 { return r.ULHARQModeConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_harq_mode_configured = C.uint8_t(v) }},
	{"ul-harq-mode-a",
		func(r SchedulerRadioResources) int64 { return r.ULHARQModeA },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_harq_mode_a = C.uint32_t(v) }},
	{"csi-subband-size",
		func(r SchedulerRadioResources) int64 { return r.CSISubbandSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_subband_size = C.uint16_t(v) }},
	{"pdsch-resource-allocation",
		func(r SchedulerRadioResources) int64 { return r.PDSCHResourceAllocation },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_resource_allocation = C.uint8_t(v) }},
	{"pdsch-rbg-size",
		func(r SchedulerRadioResources) int64 { return r.PDSCHRBGSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_rbg_size = C.uint8_t(v) }},
	{"pusch-resource-allocation",
		func(r SchedulerRadioResources) int64 { return r.PUSCHResourceAllocation },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_resource_allocation = C.uint8_t(v) }},
	{"pusch-rbg-size",
		func(r SchedulerRadioResources) int64 { return r.PUSCHRBGSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_rbg_size = C.uint8_t(v) }},
	{"ptrs-ul-max-ports",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlMaxPorts },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_max_ports = C.uint8_t(v) }},
	{"ptrs-ul-tp-configured",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_configured = C.uint8_t(v) }},
	{"ptrs-ul-tp-time-density",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPTimeDensity },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_time_density = C.uint8_t(v) }},
	{"ptrs-ul-tp-sample-density-0",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPSampleDensity[0] },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_sample_density[0] = C.uint16_t(v) }},
	{"ptrs-ul-tp-sample-density-1",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPSampleDensity[1] },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_sample_density[1] = C.uint16_t(v) }},
	{"ptrs-ul-tp-sample-density-2",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPSampleDensity[2] },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_sample_density[2] = C.uint16_t(v) }},
	{"ptrs-ul-tp-sample-density-3",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPSampleDensity[3] },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_sample_density[3] = C.uint16_t(v) }},
	{"ptrs-ul-tp-sample-density-4",
		func(r SchedulerRadioResources) int64 { return r.PTRSUlTPSampleDensity[4] },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ptrs_ul_tp_sample_density[4] = C.uint16_t(v) }},
	{"trs-configured",
		func(r SchedulerRadioResources) int64 { return r.TRSConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_configured = C.uint8_t(v) }},
	{"trs-first-symbol",
		func(r SchedulerRadioResources) int64 { return r.TRSFirstSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_first_symbol = C.uint8_t(v) }},
	{"trs-period-slots",
		func(r SchedulerRadioResources) int64 { return r.TRSPeriodSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_period_slots = C.uint16_t(v) }},
	{"trs-offset-slots",
		func(r SchedulerRadioResources) int64 { return r.TRSOffsetSlots },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_offset_slots = C.uint16_t(v) }},
	{"trs-start-rb",
		func(r SchedulerRadioResources) int64 { return r.TRSStartRB },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_start_rb = C.uint16_t(v) }},
	{"trs-nrof-rbs",
		func(r SchedulerRadioResources) int64 { return r.TRSNrofRBs },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_nrof_rbs = C.uint16_t(v) }},
	{"trs-freq-domain-bitmap",
		func(r SchedulerRadioResources) int64 { return r.TRSFreqDomainBitmap },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.trs_freq_domain_bitmap = C.uint16_t(v) }},
	// The downlink PRS resource (TS 38.211 7.4.1.7): configured to the UE by
	// LPP, carried here so the scheduler transmits exactly it.
	{"prs-configured",
		func(r SchedulerRadioResources) int64 { return r.PRSConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_configured = C.uint8_t(v) }},
	{"prs-num-symbols",
		func(r SchedulerRadioResources) int64 { return r.PRSNumSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_num_symbols = C.uint8_t(v) }},
	{"prs-comb-size",
		func(r SchedulerRadioResources) int64 { return r.PRSCombSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_comb_size = C.uint8_t(v) }},
	{"prs-comb-offset",
		func(r SchedulerRadioResources) int64 { return r.PRSCombOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_comb_offset = C.uint8_t(v) }},
	{"prs-first-symbol",
		func(r SchedulerRadioResources) int64 { return r.PRSFirstSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_first_symbol = C.uint8_t(v) }},
	{"prs-num-rbs",
		func(r SchedulerRadioResources) int64 { return r.PRSNumRBs },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_num_rbs = C.uint16_t(v) }},
	{"prs-start-rb",
		func(r SchedulerRadioResources) int64 { return r.PRSStartRB },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_start_rb = C.uint16_t(v) }},
	{"prs-period",
		func(r SchedulerRadioResources) int64 { return r.PRSPeriod },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_period = C.uint16_t(v) }},
	{"prs-slot-offset",
		func(r SchedulerRadioResources) int64 { return r.PRSSlotOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_slot_offset = C.uint16_t(v) }},
	{"prs-res-slot-offset",
		func(r SchedulerRadioResources) int64 { return r.PRSResSlotOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_res_slot_offset = C.uint16_t(v) }},
	{"prs-rep",
		func(r SchedulerRadioResources) int64 { return r.PRSRep },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_rep = C.uint8_t(v) }},
	{"prs-gap",
		func(r SchedulerRadioResources) int64 { return r.PRSGap },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_gap = C.uint8_t(v) }},
	{"prs-n-id",
		func(r SchedulerRadioResources) int64 { return r.PRSNID },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_n_id = C.uint16_t(v) }},
	{"prs-power-offset",
		func(r SchedulerRadioResources) int64 { return r.PRSPowerOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.prs_power_offset = C.int16_t(v) }},
	{"pdsch-harq-ack-codebook",
		func(r SchedulerRadioResources) int64 { return r.PDSCHHARQACKCodebook },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_harq_ack_codebook = C.uint8_t(v) }},
	{"drx-configured",
		func(r SchedulerRadioResources) int64 { return r.DRXConfigured },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_configured = C.uint8_t(v) }},
	{"drx-long-cycle-ms",
		func(r SchedulerRadioResources) int64 { return r.DRXLongCycleMS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_long_cycle_ms = C.uint16_t(v) }},
	{"drx-start-offset-ms",
		func(r SchedulerRadioResources) int64 { return r.DRXStartOffsetMS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_start_offset_ms = C.uint16_t(v) }},
	{"drx-short-cycle-ms",
		func(r SchedulerRadioResources) int64 { return r.DRXShortCycleMS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_short_cycle_ms = C.uint16_t(v) }},
	{"drx-short-cycle-timer",
		func(r SchedulerRadioResources) int64 { return r.DRXShortCycleTimer },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_short_cycle_timer = C.uint8_t(v) }},
	{"drx-on-duration-x32",
		func(r SchedulerRadioResources) int64 { return r.DRXOnDurationX32 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_on_duration_x32 = C.uint16_t(v) }},
	{"drx-slot-offset-x32",
		func(r SchedulerRadioResources) int64 { return r.DRXSlotOffsetX32 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_slot_offset_x32 = C.uint8_t(v) }},
	{"drx-inactivity-ms",
		func(r SchedulerRadioResources) int64 { return r.DRXInactivityMS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_inactivity_ms = C.uint16_t(v) }},
	{"drx-harq-rtt-sym-dl",
		func(r SchedulerRadioResources) int64 { return r.DRXHARQRTTSymDL },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_harq_rtt_sym_dl = C.uint8_t(v) }},
	{"drx-harq-rtt-sym-ul",
		func(r SchedulerRadioResources) int64 { return r.DRXHARQRTTSymUL },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_harq_rtt_sym_ul = C.uint8_t(v) }},
	{"drx-retx-slots-dl",
		func(r SchedulerRadioResources) int64 { return r.DRXRetxSlotsDL },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_retx_slots_dl = C.uint16_t(v) }},
	{"drx-retx-slots-ul",
		func(r SchedulerRadioResources) int64 { return r.DRXRetxSlotsUL },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drx_retx_slots_ul = C.uint16_t(v) }},
	{"pdsch-list-count",
		func(r SchedulerRadioResources) int64 { return r.PDSCHListCount },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_list_count = C.uint8_t(v) }},
	{"dci-1-1-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI11Bits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci11_bits = C.uint8_t(v) }},
	{"dci-1-1-tda-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI11TDABits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci11_tda_bits = C.uint8_t(v) }},
	{"dci-1-1-dai-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI11DAIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci11_dai_bits = C.uint8_t(v) }},
	{"dci-1-1-k1-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI11K1Bits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci11_k1_bits = C.uint8_t(v) }},
	{"dci-1-1-ap-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI11APBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci11_ap_bits = C.uint8_t(v) }},
	{"dci-1-1-tb2-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI11TB2Bits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci11_tb2_bits = C.uint8_t(v) }},
	// PUSCH-Config maxRank and codebookSubset select the DCI 0_1 precoding
	// table (TS 38.212 Tables 7.3.1.1.2-2/3/4/5) with the SRS ports.
	{"pusch-max-rank",
		func(r SchedulerRadioResources) int64 { return r.PUSCHMaxRank },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_max_rank = C.uint8_t(v) }},
	{"pusch-codebook-subset",
		func(r SchedulerRadioResources) int64 { return r.PUSCHCodebookSubset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_codebook_subset = C.uint8_t(v) }},
	// PUSCH-Config uci-OnPUSCH: the alpha and the TS 38.213 Table 9.3-1 /
	// 9.3-2 indexes the PUSCH PDU carries when UCI rides a PUSCH.
	{"uci-on-pusch-scaling",
		func(r SchedulerRadioResources) int64 { return r.UCIOnPUSCHScaling },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.uci_on_pusch_scaling = C.uint8_t(v) }},
	{"beta-offset-ack-index1",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetACKIndex1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_ack_index1 = C.uint8_t(v) }},
	{"beta-offset-ack-index2",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetACKIndex2 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_ack_index2 = C.uint8_t(v) }},
	{"beta-offset-ack-index3",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetACKIndex3 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_ack_index3 = C.uint8_t(v) }},
	{"beta-offset-csi-part1-index1",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetCSIPart1Index1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_csi_part1_index1 = C.uint8_t(v) }},
	{"beta-offset-csi-part1-index2",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetCSIPart1Index2 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_csi_part1_index2 = C.uint8_t(v) }},
	{"beta-offset-csi-part2-index1",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetCSIPart2Index1 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_csi_part2_index1 = C.uint8_t(v) }},
	{"beta-offset-csi-part2-index2",
		func(r SchedulerRadioResources) int64 { return r.BetaOffsetCSIPart2Index2 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.beta_offset_csi_part2_index2 = C.uint8_t(v) }},
	{"dci-0-1-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01Bits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_bits = C.uint8_t(v) }},
	{"dci-0-1-tda-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01TDABits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_tda_bits = C.uint8_t(v) }},
	{"dci-0-1-fh-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01FHBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_fh_bits = C.uint8_t(v) }},
	{"dci-0-1-dai-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01DAIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_dai_bits = C.uint8_t(v) }},
	{"dci-0-1-sri-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01SRIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_sri_bits = C.uint8_t(v) }},
	{"dci-0-1-prec-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01PrecBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_prec_bits = C.uint8_t(v) }},
	{"dci-0-1-ap-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01APBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_ap_bits = C.uint8_t(v) }},
	{"dci-0-1-csi-bits",
		func(r SchedulerRadioResources) int64 { return r.DCI01CSIBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dci01_csi_bits = C.uint8_t(v) }},
	{"common-pdcch-power-control-offset-ss",
		func(r SchedulerRadioResources) int64 { return r.CommonPDCCHPowerControlOffsetSS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.common_pdcch_power_control_offset_ss = C.uint8_t(v) }},
	{"common-dci-payload-bits",
		func(r SchedulerRadioResources) int64 { return r.CommonDCIPayloadBits },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.common_dci_payload_bits = C.uint8_t(v) }},
	{"sib1-rb-start",
		func(r SchedulerRadioResources) int64 { return r.SIB1RBStart },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_rb_start = C.uint16_t(v) }},
	{"sib1-min-rb-size",
		func(r SchedulerRadioResources) int64 { return r.SIB1MinRBSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_min_rb_size = C.uint16_t(v) }},
	{"sib1-mcs",
		func(r SchedulerRadioResources) int64 { return r.SIB1MCS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_mcs = C.uint8_t(v) }},
	{"sib1-time-domain-assignment",
		func(r SchedulerRadioResources) int64 { return r.SIB1TimeDomainAssignment },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_time_domain_assignment = C.uint8_t(v) }},
	{"sib1-pdsch-start-symbol",
		func(r SchedulerRadioResources) int64 { return r.SIB1PDSCHStartSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_pdsch_start_symbol = C.uint8_t(v) }},
	{"sib1-pdsch-num-symbols",
		func(r SchedulerRadioResources) int64 { return r.SIB1PDSCHNumSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_pdsch_num_symbols = C.uint8_t(v) }},
	{"sib1-pdsch-dmrs-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.SIB1PDSCHDMRSSymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_pdsch_dmrs_symb_pos = C.uint16_t(v) }},
	{"sib1-pdsch-num-dmrs-cdm-groups",
		func(r SchedulerRadioResources) int64 { return r.SIB1PDSCHNumDMRSCDMGroups },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_pdsch_num_dmrs_cdm_groups = C.uint8_t(v) }},
	{"dl-data-rb-start",
		func(r SchedulerRadioResources) int64 { return r.DLDataRBStart },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_rb_start = C.uint16_t(v) }},
	{"dl-data-time-domain-assignment",
		func(r SchedulerRadioResources) int64 { return r.DLDataTimeDomainAssignment },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_time_domain_assignment = C.uint8_t(v) }},
	{"dl-data-start-symbol",
		func(r SchedulerRadioResources) int64 { return r.DLDataStartSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_start_symbol = C.uint8_t(v) }},
	{"dl-data-num-symbols",
		func(r SchedulerRadioResources) int64 { return r.DLDataNumSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_num_symbols = C.uint8_t(v) }},
	{"dl-data-dedicated-dmrs-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.DLDataDedicatedDMRSSymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_dedicated_dmrs_symb_pos = C.uint16_t(v) }},
	// The dedicated DM-RS configuration and codeword count travel with
	// the double-symbol mask they imply (TS 38.211 Table 7.4.1.1.2-4).
	{"dl-data-dedicated-dmrs2-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.DLDataDedicatedDMRS2SymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_dedicated_dmrs2_symb_pos = C.uint16_t(v) }},
	// The special slot's PDSCH row (TS 38.213 11.1, TS 38.214 5.1.2.1):
	// num-symbols 0 when the list has no row inside the downlink symbols.
	{"dl-special-time-domain-assignment",
		func(r SchedulerRadioResources) int64 { return r.DLSpecialTimeDomainAssignment },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_special_time_domain_assignment = C.uint8_t(v) }},
	{"dl-special-start-symbol",
		func(r SchedulerRadioResources) int64 { return r.DLSpecialStartSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_special_start_symbol = C.uint8_t(v) }},
	{"dl-special-num-symbols",
		func(r SchedulerRadioResources) int64 { return r.DLSpecialNumSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_special_num_symbols = C.uint8_t(v) }},
	{"dl-special-dmrs-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.DLSpecialDMRSSymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_special_dmrs_symb_pos = C.uint16_t(v) }},
	{"dl-special-dedicated-dmrs-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.DLSpecialDedicatedDMRSSymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_special_dedicated_dmrs_symb_pos = C.uint16_t(v) }},
	{"dl-special-dedicated-dmrs2-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.DLSpecialDedicatedDMRS2SymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_special_dedicated_dmrs2_symb_pos = C.uint16_t(v) }},
	{"pdsch-dmrs-type",
		func(r SchedulerRadioResources) int64 { return r.PDSCHDMRSType },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_dmrs_type = C.uint8_t(v) }},
	{"pdsch-dmrs-max-length",
		func(r SchedulerRadioResources) int64 { return r.PDSCHDMRSMaxLength },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_dmrs_max_length = C.uint8_t(v) }},
	{"pdsch-max-codewords",
		func(r SchedulerRadioResources) int64 { return r.PDSCHMaxCodewords },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_max_codewords = C.uint8_t(v) }},
	{"dl-data-dmrs-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.DLDataDMRSSymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_dmrs_symb_pos = C.uint16_t(v) }},
	{"dl-data-tpc",
		func(r SchedulerRadioResources) int64 { return r.DLDataTPC },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_tpc = C.uint8_t(v) }},
	{"dl-data-pucch-resource-indicator",
		func(r SchedulerRadioResources) int64 { return r.DLDataPUCCHResourceIndicator },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_pucch_resource_indicator = C.uint8_t(v) }},
	{"dl-data-num-dmrs-cdm-groups",
		func(r SchedulerRadioResources) int64 { return r.DLDataNumDMRSCDMGroups },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_num_dmrs_cdm_groups = C.uint8_t(v) }},
	{"dl-data-x-overhead",
		func(r SchedulerRadioResources) int64 { return r.DLDataXOverhead },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_x_overhead = C.uint8_t(v) }},
	{"rar-rb-start",
		func(r SchedulerRadioResources) int64 { return r.RARRBStart },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.rar_rb_start = C.uint16_t(v) }},
	{"rar-rb-step",
		func(r SchedulerRadioResources) int64 { return r.RARRBStep },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.rar_rb_step = C.uint16_t(v) }},
	{"rar-max-rb-size",
		func(r SchedulerRadioResources) int64 { return r.RARMaxRBSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.rar_max_rb_size = C.uint16_t(v) }},
	{"rar-mcs",
		func(r SchedulerRadioResources) int64 { return r.RARMCS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.rar_mcs = C.uint8_t(v) }},
	{"rar-time-domain-assignment",
		func(r SchedulerRadioResources) int64 { return r.RARTimeDomainAssignment },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.rar_time_domain_assignment = C.uint8_t(v) }},
	{"rar-tb-scaling",
		func(r SchedulerRadioResources) int64 { return r.RARTBScaling },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.rar_tb_scaling = C.uint8_t(v) }},
	{"ul-data-rb-start",
		func(r SchedulerRadioResources) int64 { return r.ULDataRBStart },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_data_rb_start = C.uint16_t(v) }},
	{"ul-data-start-symbol",
		func(r SchedulerRadioResources) int64 { return r.ULDataStartSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_data_start_symbol = C.uint8_t(v) }},
	{"ul-data-num-symbols",
		func(r SchedulerRadioResources) int64 { return r.ULDataNumSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_data_num_symbols = C.uint8_t(v) }},
	{"ul-data-dmrs-symb-pos",
		func(r SchedulerRadioResources) int64 { return r.ULDataDMRSSymbPos },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_data_dmrs_symb_pos = C.uint16_t(v) }},
	{"ul-data-num-dmrs-cdm-groups",
		func(r SchedulerRadioResources) int64 { return r.ULDataNumDMRSCDMGroups },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_data_num_dmrs_cdm_groups = C.uint8_t(v) }},
	{"ul-transform-precoding",
		func(r SchedulerRadioResources) int64 { return r.ULTransformPrecoding },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_transform_precoding = C.uint8_t(v) }},
	{"ul-data-x-overhead",
		func(r SchedulerRadioResources) int64 { return r.ULDataXOverhead },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.ul_data_x_overhead = C.uint8_t(v) }},
	{"msg3-frequency-hopping",
		func(r SchedulerRadioResources) int64 { return r.Msg3FrequencyHopping },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg3_frequency_hopping = C.uint8_t(v) }},
	{"msg3-csi-request",
		func(r SchedulerRadioResources) int64 { return r.Msg3CSIRequest },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.msg3_csi_request = C.uint8_t(v) }},
	{"pucch-csi-start-symbol",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIStartSymbol },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_start_symbol = C.uint8_t(v) }},
	{"pucch-csi-num-symbols",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSINumSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_num_symbols = C.uint8_t(v) }},
	{"pucch-csi-freq-hop",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSIFreqHop },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_freq_hop = C.uint8_t(v) }},
	{"pucch-csi-second-hop-prb",
		func(r SchedulerRadioResources) int64 { return r.PUCCHCSISecondHopPRB },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.pucch_csi_second_hop_prb = C.uint16_t(v) }},
	{"srs-config-index",
		func(r SchedulerRadioResources) int64 { return r.SRSConfigIndex },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_config_index = C.uint8_t(v) }},
	{"srs-bandwidth-index",
		func(r SchedulerRadioResources) int64 { return r.SRSBandwidthIndex },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_bandwidth_index = C.uint8_t(v) }},
	{"srs-bandwidth-size",
		func(r SchedulerRadioResources) int64 { return r.SRSBandwidthSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_bandwidth_size = C.uint16_t(v) }},
	{"srs-bandwidth-start",
		func(r SchedulerRadioResources) int64 { return r.SRSBandwidthStart },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_bandwidth_start = C.uint16_t(v) }},
	{"srs-sequence-number",
		func(r SchedulerRadioResources) int64 { return r.SRSSequenceNumber },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_sequence_number = C.uint8_t(v) }},
	{"srs-usage",
		func(r SchedulerRadioResources) int64 { return r.SRSUsage },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_usage = C.uint32_t(v) }},
	{"srs-report-type",
		func(r SchedulerRadioResources) int64 { return r.SRSReportType },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_report_type = C.uint8_t(v) }},
	{"srs-report-prg-size",
		func(r SchedulerRadioResources) int64 { return r.SRSReportPRGSize },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_report_prg_size = C.uint16_t(v) }},
	{"srs-nrof-ports",
		func(r SchedulerRadioResources) int64 { return r.SRSNrofPorts },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_nrof_ports = C.uint8_t(v) }},
	{"srs-aperiodic-trigger",
		func(r SchedulerRadioResources) int64 { return r.SRSAperiodicTrigger },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_aperiodic_trigger = C.uint8_t(v) }},
	{"srs-slot-offset",
		func(r SchedulerRadioResources) int64 { return r.SRSSlotOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_slot_offset = C.uint8_t(v) }},
	{"srs-l0",
		func(r SchedulerRadioResources) int64 { return r.SRSL0 },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_l0 = C.uint8_t(v) }},
	{"srs-nrof-symbols",
		func(r SchedulerRadioResources) int64 { return r.SRSNrofSymbols },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_nrof_symbols = C.uint8_t(v) }},
	{"srs-repetition",
		func(r SchedulerRadioResources) int64 { return r.SRSRepetition },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_repetition = C.uint8_t(v) }},
	{"srs-comb",
		func(r SchedulerRadioResources) int64 { return r.SRSComb },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_comb = C.uint8_t(v) }},
	{"srs-resource-type",
		func(r SchedulerRadioResources) int64 { return r.SRSResourceType },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_resource_type = C.uint8_t(v) }},
	{"srs-sequence-id",
		func(r SchedulerRadioResources) int64 { return r.SRSSequenceID },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.srs_sequence_id = C.uint16_t(v) }},
	{"csi-rs-power-control-offset",
		func(r SchedulerRadioResources) int64 { return r.CSIRSPowerControlOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_power_control_offset = C.uint8_t(v) }},
	{"csi-rs-power-control-offset-ss",
		func(r SchedulerRadioResources) int64 { return r.CSIRSPowerControlOffsetSS },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.csi_rs_power_control_offset_ss = C.uint8_t(v) }},
	{"drb-lcid-offset",
		func(r SchedulerRadioResources) int64 { return r.DRBLCIDOffset },
		func(c *C.struct_gnb_radio_cfg, v int64) { c.drb_lcid_offset = C.uint8_t(v) }},
}

// The indexed members of the seam: one key per array position, so a
// push and its comparison cover every entry the C side can select.
func init() {
	for i := 0; i < 8; i++ {
		i := i
		radioKeys = append(radioKeys,
			radioKey{fmt.Sprintf("ssb-index-%d", i),
				func(r SchedulerRadioResources) int64 { return r.SSBIndex[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.ssb_index[i] = C.uint8_t(v) }},
			radioKey{fmt.Sprintf("ssb-slot-%d", i),
				func(r SchedulerRadioResources) int64 { return r.SSBSlot[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.ssb_slot[i] = C.uint8_t(v) }},
			radioKey{fmt.Sprintf("ssb-first-symbol-%d", i),
				func(r SchedulerRadioResources) int64 { return r.SSBFirstSymbol[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.ssb_first_symbol[i] = C.uint8_t(v) }},
			radioKey{fmt.Sprintf("sib1-slot-%d", i),
				func(r SchedulerRadioResources) int64 { return r.SIB1Slot[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_slot[i] = C.uint16_t(v) }},
			radioKey{fmt.Sprintf("sib1-pdcch-first-symbol-%d", i),
				func(r SchedulerRadioResources) int64 { return r.SIB1PDCCHFirstSymbol[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.sib1_pdcch_first_symbol[i] = C.uint8_t(v) }})
	}
	for i := 0; i < 16; i++ {
		i := i
		radioKeys = append(radioKeys,
			radioKey{fmt.Sprintf("pusch-k2-%d", i),
				func(r SchedulerRadioResources) int64 { return r.PUSCHTDAK2[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.pusch_tda_k2[i] = C.uint8_t(v) }},
			radioKey{fmt.Sprintf("pdsch-list-start-%d", i),
				func(r SchedulerRadioResources) int64 { return r.PDSCHListStart[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_list_start[i] = C.uint8_t(v) }},
			radioKey{fmt.Sprintf("pdsch-list-length-%d", i),
				func(r SchedulerRadioResources) int64 { return r.PDSCHListLength[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.pdsch_list_length[i] = C.uint8_t(v) }})
	}
	for i := 0; i < 8; i++ {
		i := i
		radioKeys = append(radioKeys,
			radioKey{fmt.Sprintf("dl-data-to-ul-ack-%d", i),
				func(r SchedulerRadioResources) int64 { return r.DLDataToULACK[i] },
				func(c *C.struct_gnb_radio_cfg, v int64) { c.dl_data_to_ul_ack[i] = C.uint8_t(v) }})
	}
}

func radioArray8[T ~uint8 | ~uint16](in [8]T) (out [8]int64) {
	for i := range in {
		out[i] = int64(in[i])
	}
	return out
}

func radioArray16[T ~uint8 | ~uint16](in [16]T) (out [16]int64) {
	for i := range in {
		out[i] = int64(in[i])
	}
	return out
}

// SchedulerRadio returns what the running scheduler holds. Before a
// push that is thirteen zeros, not a configuration -- see
// SchedulerRadioReady.
func SchedulerRadio() SchedulerRadioResources {
	var c C.struct_gnb_radio_cfg
	C.gnb_radio_cfg_get(&c)
	return SchedulerRadioResources{
		PUCCHDedicatedPRB:                int64(c.pucch_ded_prb),
		PUCCHDedicatedPRBCount:           int64(c.pucch_ded_nrof_prb),
		PUCCHDedicatedSymbol:             int64(c.pucch_ded_sym),
		PUCCHDedicatedFormat:             int64(c.pucch_ded_format),
		PUCCHCSIFormat:                   int64(c.pucch_csi_format),
		PUCCHCSIAddDMRS:                  int64(c.pucch_csi_add_dmrs),
		PUCCHCSIPi2BPSK:                  int64(c.pucch_csi_pi2bpsk),
		PUCCHCSIOCCLength:                int64(c.pucch_csi_occ_len),
		PUCCHCSIOCCIndex:                 int64(c.pucch_csi_occ_idx),
		CSIPart2Bits:                     int64(c.csi_part2_bits),
		SFIRNTI:                          int64(c.sfi_rnti),
		SFIPeriodSlots:                   int64(c.sfi_period_slots),
		SFIOffsetSlots:                   int64(c.sfi_offset_slots),
		SFIDCIPayloadBits:                int64(c.sfi_dci_payload_bits),
		SFICombinationIdx:                int64(c.sfi_combination_index),
		PUCCHDedicatedSymbols:            int64(c.pucch_ded_num_symbols),
		PUCCHCSIPRB:                      int64(c.pucch_csi_prb),
		PUCCHCSINrofPRBs:                 int64(c.pucch_csi_nrof_prb),
		PUCCHCSIResources:                int64(c.pucch_csi_resources),
		PUCCHCSIPRBStride:                int64(c.pucch_csi_prb_stride),
		PUCCHMaxCodeRate:                 int64(c.pucch_max_code_rate),
		CSIRSOffsetSlots:                 int64(c.csi_rs_offset_slots),
		CSIRSPeriodSlots:                 int64(c.csi_rs_period_slots),
		CSIRSSymbol:                      int64(c.csi_rs_symbol),
		CSIReportOffsetSlots:             int64(c.csi_report_offset),
		CSIReportPeriodSlots:             int64(c.csi_report_period),
		SRPeriodSlots:                    int64(c.sr_period_slots),
		SROffsetSlots:                    int64(c.sr_offset_slots),
		SRUCIBits:                        int64(c.sr_uci_bits),
		RAResponseWindowSlots:            int64(c.ra_response_window_slots),
		RAContResolTimerMs:               int64(c.ra_cont_resol_timer_ms),
		PUCCHResourceCommon:              int64(c.pucch_resource_common),
		CSIRSNrofPortsIndex:              int64(c.csi_rs_nrof_ports),
		CSICRIBits:                       int64(c.csi_cri_bits),
		CSIRIBits:                        int64(c.csi_ri_bits),
		CSIMaxRank:                       int64(c.csi_max_rank),
		CSIReportBits:                    int64(c.csi_report_bits),
		CSIRSCdmType:                     int64(c.csi_rs_cdm_type),
		CSIRSDensity:                     int64(c.csi_rs_density),
		CSIRSFreqDomainRow:               int64(c.csi_rs_freq_domain_row),
		CSIRSFreqDomainBitmap:            int64(c.csi_rs_freq_domain_bitmap),
		CSIRSNrofRBs:                     int64(c.csi_rs_nrof_rbs),
		CSIRSStartRB:                     int64(c.csi_rs_start_rb),
		SSBPeriodSlots:                   int64(c.ssb_period_slots),
		SSBCount:                         int64(c.ssb_count),
		SSBIndex:                         radioArray8(c.ssb_index),
		SSBSlot:                          radioArray8(c.ssb_slot),
		SSBFirstSymbol:                   radioArray8(c.ssb_first_symbol),
		SIB1PeriodSlots:                  int64(c.sib1_period_slots),
		SIB1Slot:                         radioArray8(c.sib1_slot),
		SIB1PDCCHFirstSymbol:             radioArray8(c.sib1_pdcch_first_symbol),
		PUSCHTDACount:                    int64(c.pusch_tda_count),
		PUSCHTDAK2:                       radioArray16(c.pusch_tda_k2),
		Msg4PUCCHNCCE:                    int64(c.msg4_pucch_n_cce),
		Msg4PUCCHCCEIndex:                int64(c.msg4_pucch_cce_index),
		Msg4PUCCHResourceIndicator:       int64(c.msg4_pucch_resource_indicator),
		Msg4MCS:                          int64(c.msg4_mcs),
		Msg4TPC:                          int64(c.msg4_tpc),
		Msg4TimeDomainAssignment:         int64(c.msg4_time_domain_assignment),
		CommonPDCCHStartSymbol:           int64(c.common_pdcch_start_symbol),
		CommonPDCCHAggregationLevel:      int64(c.common_pdcch_aggregation_level),
		CommonPDCCHFirstCCEIndex:         int64(c.common_pdcch_first_cce_index),
		CommonPDCCHCandidates:            int64(c.common_pdcch_candidates),
		Coreset1ID:                       int64(c.coreset1_id),
		Coreset1FreqDomain:               int64(c.coreset1_freq_domain),
		Coreset1Duration:                 int64(c.coreset1_duration),
		Coreset1PrecoderGranularity:      int64(c.coreset1_precoder_granularity),
		Coreset1NCCE:                     int64(c.coreset1_n_cce),
		SS5AL2Candidates:                 int64(c.ss5_al2_candidates),
		SS5AL4Candidates:                 int64(c.ss5_al4_candidates),
		SS5AL1Candidates:                 int64(c.ss5_al1_candidates),
		SS5AL8Candidates:                 int64(c.ss5_al8_candidates),
		SS5AL16Candidates:                int64(c.ss5_al16_candidates),
		TimeAlignmentTimerMS:             int64(c.time_alignment_timer_ms),
		PDSCHMCSTable:                    int64(c.pdsch_mcs_table),
		PUSCHMCSTable:                    int64(c.pusch_mcs_table),
		CQITable:                         int64(c.cqi_table),
		SS5FirstSymbol:                   int64(c.ss5_first_symbol),
		DLDataToULACKCount:               int64(c.dl_data_to_ul_ack_count),
		DLDataToULACK:                    radioArray8(c.dl_data_to_ul_ack),
		PDSCHHARQACKCodebook:             int64(c.pdsch_harq_ack_codebook),
		PUSCHTransformPrecoder:           int64(c.pusch_transform_precoder),
		PUSCHTpPi2BPSK:                   int64(c.pusch_tp_pi2bpsk),
		PUSCHMCSTableTP:                  int64(c.pusch_mcs_table_tp),
		DCI01DMRSBits:                    int64(c.dci01_dmrs_bits),
		TRSConfigured:                    int64(c.trs_configured),
		TRSFirstSymbol:                   int64(c.trs_first_symbol),
		TRSPeriodSlots:                   int64(c.trs_period_slots),
		TRSOffsetSlots:                   int64(c.trs_offset_slots),
		TRSStartRB:                       int64(c.trs_start_rb),
		TRSNrofRBs:                       int64(c.trs_nrof_rbs),
		TRSFreqDomainBitmap:              int64(c.trs_freq_domain_bitmap),
		PRSConfigured:                    int64(c.prs_configured),
		PRSNumSymbols:                    int64(c.prs_num_symbols),
		PRSCombSize:                      int64(c.prs_comb_size),
		PRSCombOffset:                    int64(c.prs_comb_offset),
		PRSFirstSymbol:                   int64(c.prs_first_symbol),
		PRSNumRBs:                        int64(c.prs_num_rbs),
		PRSStartRB:                       int64(c.prs_start_rb),
		PRSPeriod:                        int64(c.prs_period),
		PRSSlotOffset:                    int64(c.prs_slot_offset),
		PRSResSlotOffset:                 int64(c.prs_res_slot_offset),
		PRSRep:                           int64(c.prs_rep),
		PRSGap:                           int64(c.prs_gap),
		PRSNID:                           int64(c.prs_n_id),
		PRSPowerOffset:                   int64(c.prs_power_offset),
		PTRSDlConfigured:                 int64(c.ptrs_dl_configured),
		PTRSDlFreqCount:                  int64(c.ptrs_dl_freq_count),
		PTRSDlTimeCount:                  int64(c.ptrs_dl_time_count),
		PTRSDlReOffset:                   int64(c.ptrs_dl_re_offset),
		PTRSDlEpreRatio:                  int64(c.ptrs_dl_epre_ratio),
		PTRSDlFreq0:                      int64(c.ptrs_dl_freq[0]),
		PTRSDlFreq1:                      int64(c.ptrs_dl_freq[1]),
		PTRSDlTime0:                      int64(c.ptrs_dl_time[0]),
		PTRSDlTime1:                      int64(c.ptrs_dl_time[1]),
		PTRSDlTime2:                      int64(c.ptrs_dl_time[2]),
		PTRSUlConfigured:                 int64(c.ptrs_ul_configured),
		PTRSUlFreqCount:                  int64(c.ptrs_ul_freq_count),
		PTRSUlTimeCount:                  int64(c.ptrs_ul_time_count),
		PTRSUlReOffset:                   int64(c.ptrs_ul_re_offset),
		PTRSUlPower:                      int64(c.ptrs_ul_power),
		PTRSUlFreq0:                      int64(c.ptrs_ul_freq[0]),
		PTRSUlFreq1:                      int64(c.ptrs_ul_freq[1]),
		PTRSUlTime0:                      int64(c.ptrs_ul_time[0]),
		PTRSUlTime1:                      int64(c.ptrs_ul_time[1]),
		PTRSUlTime2:                      int64(c.ptrs_ul_time[2]),
		CSISubbandSize:                   int64(c.csi_subband_size),
		PDSCHResourceAllocation:          int64(c.pdsch_resource_allocation),
		PDSCHRBGSize:                     int64(c.pdsch_rbg_size),
		PUSCHResourceAllocation:          int64(c.pusch_resource_allocation),
		PUSCHRBGSize:                     int64(c.pusch_rbg_size),
		DCI01BWPBits:                     int64(c.dci01_bwp_bits),
		BWPSwitchDelaySlots:              int64(c.bwp_switch_delay_slots),
		DCIHARQBits:                      int64(c.dci_harq_bits),
		DLHARQFeedbackDisabled:           int64(c.dl_harq_feedback_disabled),
		DLHARQFeedbackDisabledConfigured: int64(c.dl_harq_feedback_disabled_configured),
		ULHARQModeConfigured:             int64(c.ul_harq_mode_configured),
		ULHARQModeA:                      int64(c.ul_harq_mode_a),
		PTRSUlMaxPorts:                   int64(c.ptrs_ul_max_ports),
		PTRSUlTPConfigured:               int64(c.ptrs_ul_tp_configured),
		PTRSUlTPTimeDensity:              int64(c.ptrs_ul_tp_time_density),
		PTRSUlTPSampleDensity: [5]int64{int64(c.ptrs_ul_tp_sample_density[0]), int64(c.ptrs_ul_tp_sample_density[1]),
			int64(c.ptrs_ul_tp_sample_density[2]), int64(c.ptrs_ul_tp_sample_density[3]),
			int64(c.ptrs_ul_tp_sample_density[4])},
		DRXConfigured:                   int64(c.drx_configured),
		DRXLongCycleMS:                  int64(c.drx_long_cycle_ms),
		DRXStartOffsetMS:                int64(c.drx_start_offset_ms),
		DRXShortCycleMS:                 int64(c.drx_short_cycle_ms),
		DRXShortCycleTimer:              int64(c.drx_short_cycle_timer),
		DRXOnDurationX32:                int64(c.drx_on_duration_x32),
		DRXSlotOffsetX32:                int64(c.drx_slot_offset_x32),
		DRXInactivityMS:                 int64(c.drx_inactivity_ms),
		DRXHARQRTTSymDL:                 int64(c.drx_harq_rtt_sym_dl),
		DRXHARQRTTSymUL:                 int64(c.drx_harq_rtt_sym_ul),
		DRXRetxSlotsDL:                  int64(c.drx_retx_slots_dl),
		DRXRetxSlotsUL:                  int64(c.drx_retx_slots_ul),
		PDSCHListCount:                  int64(c.pdsch_list_count),
		PDSCHListStart:                  radioArray16(c.pdsch_list_start),
		PDSCHListLength:                 radioArray16(c.pdsch_list_length),
		DCI11Bits:                       int64(c.dci11_bits),
		DCI11TDABits:                    int64(c.dci11_tda_bits),
		DCI11DAIBits:                    int64(c.dci11_dai_bits),
		DCI11K1Bits:                     int64(c.dci11_k1_bits),
		DCI11APBits:                     int64(c.dci11_ap_bits),
		DCI11TB2Bits:                    int64(c.dci11_tb2_bits),
		PUSCHMaxRank:                    int64(c.pusch_max_rank),
		PUSCHCodebookSubset:             int64(c.pusch_codebook_subset),
		UCIOnPUSCHScaling:               int64(c.uci_on_pusch_scaling),
		BetaOffsetACKIndex1:             int64(c.beta_offset_ack_index1),
		BetaOffsetACKIndex2:             int64(c.beta_offset_ack_index2),
		BetaOffsetACKIndex3:             int64(c.beta_offset_ack_index3),
		BetaOffsetCSIPart1Index1:        int64(c.beta_offset_csi_part1_index1),
		BetaOffsetCSIPart1Index2:        int64(c.beta_offset_csi_part1_index2),
		BetaOffsetCSIPart2Index1:        int64(c.beta_offset_csi_part2_index1),
		BetaOffsetCSIPart2Index2:        int64(c.beta_offset_csi_part2_index2),
		DCI01Bits:                       int64(c.dci01_bits),
		DCI01TDABits:                    int64(c.dci01_tda_bits),
		DCI01FHBits:                     int64(c.dci01_fh_bits),
		DCI01DAIBits:                    int64(c.dci01_dai_bits),
		DCI01SRIBits:                    int64(c.dci01_sri_bits),
		DCI01PrecBits:                   int64(c.dci01_prec_bits),
		DCI01APBits:                     int64(c.dci01_ap_bits),
		DCI01CSIBits:                    int64(c.dci01_csi_bits),
		CommonPDCCHPowerControlOffsetSS: int64(c.common_pdcch_power_control_offset_ss),
		CommonDCIPayloadBits:            int64(c.common_dci_payload_bits),
		SIB1RBStart:                     int64(c.sib1_rb_start),
		SIB1MinRBSize:                   int64(c.sib1_min_rb_size),
		SIB1MCS:                         int64(c.sib1_mcs),
		SIB1TimeDomainAssignment:        int64(c.sib1_time_domain_assignment),
		SIB1PDSCHStartSymbol:            int64(c.sib1_pdsch_start_symbol),
		SIB1PDSCHNumSymbols:             int64(c.sib1_pdsch_num_symbols),
		SIB1PDSCHDMRSSymbPos:            int64(c.sib1_pdsch_dmrs_symb_pos),
		SIB1PDSCHNumDMRSCDMGroups:       int64(c.sib1_pdsch_num_dmrs_cdm_groups),
		DLDataRBStart:                   int64(c.dl_data_rb_start),
		DLDataTimeDomainAssignment:      int64(c.dl_data_time_domain_assignment),
		DLDataStartSymbol:               int64(c.dl_data_start_symbol),
		DLDataNumSymbols:                int64(c.dl_data_num_symbols),
		DLDataDMRSSymbPos:               int64(c.dl_data_dmrs_symb_pos),
		DLDataDedicatedDMRSSymbPos:      int64(c.dl_data_dedicated_dmrs_symb_pos),
		DLDataDedicatedDMRS2SymbPos:     int64(c.dl_data_dedicated_dmrs2_symb_pos),
		DLSpecialTimeDomainAssignment:   int64(c.dl_special_time_domain_assignment),
		DLSpecialStartSymbol:            int64(c.dl_special_start_symbol),
		DLSpecialNumSymbols:             int64(c.dl_special_num_symbols),
		DLSpecialDMRSSymbPos:            int64(c.dl_special_dmrs_symb_pos),
		DLSpecialDedicatedDMRSSymbPos:   int64(c.dl_special_dedicated_dmrs_symb_pos),
		DLSpecialDedicatedDMRS2SymbPos:  int64(c.dl_special_dedicated_dmrs2_symb_pos),
		PDSCHDMRSType:                   int64(c.pdsch_dmrs_type),
		PDSCHDMRSMaxLength:              int64(c.pdsch_dmrs_max_length),
		PDSCHMaxCodewords:               int64(c.pdsch_max_codewords),
		DLDataTPC:                       int64(c.dl_data_tpc),
		DLDataPUCCHResourceIndicator:    int64(c.dl_data_pucch_resource_indicator),
		DLDataNumDMRSCDMGroups:          int64(c.dl_data_num_dmrs_cdm_groups),
		DLDataXOverhead:                 int64(c.dl_data_x_overhead),
		RARRBStart:                      int64(c.rar_rb_start),
		RARRBStep:                       int64(c.rar_rb_step),
		RARMaxRBSize:                    int64(c.rar_max_rb_size),
		RARMCS:                          int64(c.rar_mcs),
		RARTimeDomainAssignment:         int64(c.rar_time_domain_assignment),
		RARTBScaling:                    int64(c.rar_tb_scaling),
		ULDataRBStart:                   int64(c.ul_data_rb_start),
		ULDataStartSymbol:               int64(c.ul_data_start_symbol),
		ULDataNumSymbols:                int64(c.ul_data_num_symbols),
		ULDataDMRSSymbPos:               int64(c.ul_data_dmrs_symb_pos),
		ULDataNumDMRSCDMGroups:          int64(c.ul_data_num_dmrs_cdm_groups),
		ULTransformPrecoding:            int64(c.ul_transform_precoding),
		ULDataXOverhead:                 int64(c.ul_data_x_overhead),
		Msg3FrequencyHopping:            int64(c.msg3_frequency_hopping),
		Msg3CSIRequest:                  int64(c.msg3_csi_request),
		PUCCHCSIStartSymbol:             int64(c.pucch_csi_start_symbol),
		PUCCHCSINumSymbols:              int64(c.pucch_csi_num_symbols),
		PUCCHCSIFreqHop:                 int64(c.pucch_csi_freq_hop),
		PUCCHCSISecondHopPRB:            int64(c.pucch_csi_second_hop_prb),
		SRSConfigIndex:                  int64(c.srs_config_index),
		SRSBandwidthIndex:               int64(c.srs_bandwidth_index),
		SRSBandwidthSize:                int64(c.srs_bandwidth_size),
		SRSBandwidthStart:               int64(c.srs_bandwidth_start),
		SRSSequenceNumber:               int64(c.srs_sequence_number),
		SRSUsage:                        int64(c.srs_usage),
		SRSReportType:                   int64(c.srs_report_type),
		SRSReportPRGSize:                int64(c.srs_report_prg_size),
		SRSNrofPorts:                    int64(c.srs_nrof_ports),
		SRSAperiodicTrigger:             int64(c.srs_aperiodic_trigger),
		SRSSlotOffset:                   int64(c.srs_slot_offset),
		SRSL0:                           int64(c.srs_l0),
		SRSNrofSymbols:                  int64(c.srs_nrof_symbols),
		SRSRepetition:                   int64(c.srs_repetition),
		SRSComb:                         int64(c.srs_comb),
		SRSResourceType:                 int64(c.srs_resource_type),
		SRSSequenceID:                   int64(c.srs_sequence_id),
		CSIRSPowerControlOffset:         int64(c.csi_rs_power_control_offset),
		CSIRSPowerControlOffsetSS:       int64(c.csi_rs_power_control_offset_ss),
		DRBLCIDOffset:                   int64(c.drb_lcid_offset),
	}
}

// SchedulerRadioReady reports whether the C scheduler has ACCEPTED a
// radio configuration. It holds none of its own: the struct starts at
// zero and the cell refuses to schedule until this is true.
func SchedulerRadioReady() bool { return C.gnb_radio_cfg_ready() != 0 }

// ApplyRadioConfig installs the UE radio resources the RRCSetup
// advertises into the scheduler, so the two cannot disagree.
//
// The RRC layer owns these values -- it is what tells the UE where to
// transmit -- so it pushes them down rather than both sides keeping
// their own copy. Two copies of the same value is the shape of a silent
// bug: the gNB arms a reception the UE never uses and it presents as a
// UE that simply does not report.
//
// The push is COMPLETE or it does not happen. A missing key used to
// read as zero out of the map and go down as if it had been chosen;
// with no built-in defaults left on the C side that would install a
// zero where a value belongs. So an incomplete map installs nothing,
// the scheduler stays visibly unconfigured, and CheckRadioConfig (which
// callers already run straight afterwards) reports every field.
func ApplyRadioConfig(toUE map[string]int64) error {
	var c C.struct_gnb_radio_cfg
	for _, k := range radioKeys {
		v, ok := toUE[k.Key]
		if !ok {
			return fmt.Errorf("radio profile: %s is not set; nothing was pushed", k.Key)
		}
		k.Set(&c, v)
	}
	if rc := C.gnb_radio_cfg_set(&c); rc != 0 {
		return fmt.Errorf("radio profile refused (rc=%d); the profile in force stays", int(rc))
	}
	return nil
}

// CheckRadioConfig compares what the scheduler now holds against what
// the RRCSetup advertises. After ApplyRadioConfig they are the same
// object, so this is a guard against a future path that sets one
// without the other rather than against hand-mirrored constants.
//
// It reports in three directions, because each of them has been a real
// failure: a value the scheduler holds that the RRCSetup does not
// advertise, a value the RRCSetup advertises that the scheduler cannot
// hold, and the two disagreeing. And before any of that, a scheduler
// that took no configuration at all.
func CheckRadioConfig(toUE map[string]int64) []string {
	var bad []string
	if !SchedulerRadioReady() {
		bad = append(bad,
			"the C scheduler holds NO radio configuration: the push was "+
				"absent, incomplete or rejected, so every field below reads "+
				"0 and the cell will refuse to schedule")
	}
	c := SchedulerRadio()
	inScheduler := make(map[string]int64, len(radioKeys))
	for _, k := range radioKeys {
		inScheduler[k.Key] = k.Get(c)
		if _, ok := toUE[k.Key]; !ok {
			// The other half of the gap. A field the scheduler USES and
			// nothing advertises is not compared by the loop below at
			// all, because that loop walks the RRCSetup's keys -- so it
			// would sit at whatever the push left it.
			bad = append(bad, fmt.Sprintf(
				"%s: the scheduler holds this resource, but the RRCSetup "+
					"advertises no value for it", k.Key))
		}
	}
	for k, ue := range toUE {
		got, ok := inScheduler[k]
		if !ok {
			// A key the RRCSetup advertises with nothing to compare it
			// against is the gap this function exists to close, not a
			// case to skip: silently continuing is how msg3-k2 and the
			// RACH timers went unchecked.
			bad = append(bad, fmt.Sprintf(
				"%s: RRCSetup tells the UE %d, but the scheduler exposes "+
					"no counterpart to compare it against", k, ue))
			continue
		}
		if got != ue {
			bad = append(bad, fmt.Sprintf(
				"%s: RRCSetup tells the UE %d, scheduler uses %d", k, ue, got))
		}
	}
	return bad
}

// SetUEPDSCHProcessingSlots records a UE's PDSCH processing time
// (TS 38.214 §5.3), in slots.
//
// The scheduler schedules HARQ-ACK to a per-UE value and this is the
// seam that sets it. Nothing calls it, and decoding UE-NR-Capability
// out of the F1AP CU-to-DU container would NOT change that — an
// earlier note here claimed it would, which was wrong.
//
// Under PDSCH processing capability 1, TS 38.214 Table 5.3-1 indexes N1
// by numerology and dmrs-AdditionalPosition. Both are OUR configuration,
// so capability 1 yields the same N1 for every UE; nothing a UE signals
// moves it. Capability 2 is not reached by a UE supporting it either —
// clause 5.3: the capability-2 time "is applied if the high layer
// parameter processingType2Enabled in PDSCH-ServingCellConfig is
// configured for the cell and set to 'enable'", which we do not
// configure.
//
// So a per-UE value only becomes meaningful once processingType2 is
// enabled (a configuration decision), or for an operator override. The
// cell-wide floor itself is derived from the spec in
// mac/mac_proc_time.h and guarded by test_mac_proc_time; the value it
// runs at is our peer's constraint, not the spec minimum.
func SetUEPDSCHProcessingSlots(cRNTI uint16, slots uint8) {
	C.l2_oai_set_ue_pdsch_processing_slots(C.uint16_t(cRNTI), C.uint8_t(slots))
}
