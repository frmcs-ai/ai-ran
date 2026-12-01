// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"fmt"
	"sort"
)

// SIB1Config is everything the cell broadcasts in SIB1, as the
// deployment states it.
//
// It exists because the SIB1 builder used to carry the values itself.
// odu/internal/sib.DefaultConfig() held sixty-six numbers -- the PLMN,
// the tracking area, the cell identity, every RACH parameter, every UE
// timer, the TDD pattern -- and BuildSIB1 read them unless something
// happened to override them. A built-in value and a configured value are
// indistinguishable once the cell is on the air: the log says the same
// thing, the broadcast says the same thing, and nobody can tell whether
// the operator chose 98 for prach-ConfigurationIndex or merely inherited
// it from the reference deployment that was captured in 2026. That is
// how a cell gets provisioned "successfully" with somebody else's
// parameters.
//
// So there is no built-in cell any more. Every field here is a POINTER,
// nil means the deployment did not state it, and Missing() names every
// one that is nil so bring-up can refuse to start and say exactly which
// keys the file lacks. Zero is a legal value for a great many of these
// -- msg1-FrequencyStart 0, msg1-FDM 0 (one RO), restrictedSetConfig 0
// (unrestrictedSet), bcch-ModificationPeriodCoeff 0 (n2), pucch-
// GroupHopping 0 (neither) -- so "absent" and "zero" cannot share a
// representation.
//
// Ownership of each field is declared in ownership_sib1.go. The short
// version: the checked-in _3gpp-nr-nrm-nrcelldu.yang exposes cell
// identity, PLMN, frequency, bandwidth and SSB leaves, while
// _3gpp-nr-nrm-bwp.yang exposes BWP geometry. Those are the SMO's.
// The checked-in NRM modules expose no matching leaves for the RACH,
// PUCCH-common, search-space, UE-timer or TDD-pattern fields below, so
// those are the local file's.
type SIB1Config struct {
	// ---- PLMN and cell identity (SMO) ----------------------------
	// MCC/MNC are digit strings ("001" / "01"), not numbers: a
	// leading zero is part of the code and an int would eat it. MNC
	// is 2 or 3 digits and the length is itself signalled.
	MCC *string `yaml:"mcc"`
	MNC *string `yaml:"mnc"`
	// TAC is the 24-bit trackingAreaCode. TS 38.331:
	// "TrackingAreaCode ::= BIT STRING (SIZE (24))" -- the width is
	// the ASN.1 definition's, only the value is configured.
	TAC *uint32 `yaml:"tac"`
	// TrackingAreaList is PLMN-IdentityInfo trackingAreaList-r17: the
	// tracking areas a non-terrestrial cell's footprint sweeps (TS 38.331
	// 6.3.1: "List of Tracking Areas to which the cell indicated by
	// cellIdentity field belongs. If this field is present, network does not
	// configure trackingAreaCode ... This field is only present in an NTN
	// cell"), up to maxTAC-r17 = 12 codes of 24 bits. Absent (null): the
	// single trackingAreaCode `tac` is broadcast.
	TrackingAreaList *[]uint32 `yaml:"tracking_area_list" optional:"true"`
	// CellIdentity is the 36-bit NR cell identity. TS 38.331:
	// "CellIdentity ::= BIT STRING (SIZE (36))".
	CellIdentity *uint64 `yaml:"cell_identity"`
	// CellReservedForOperatorUse: ENUMERATED {reserved, notReserved},
	// so 1 = notReserved. A cell that broadcasts `reserved` admits
	// only operator-provisioned UEs, which is a deployment decision
	// and not a value to inherit.
	CellReservedForOperatorUse *int64 `yaml:"cell_reserved_for_operator_use"`
	// Ranac is the RAN area code of the PLMN-IdentityInfo (TS 38.331
	// "ranac RAN-AreaCode OPTIONAL", INTEGER 0..255); absent means the
	// cell belongs to no RAN notification area configuration.
	Ranac *int64 `yaml:"ranac" optional:"true"`

	// ---- Cell selection ------------------------------------------
	// QRxLevMin is Q-RxLevMin in units of 2 dBm (TS 38.331 range
	// -70..-22), the minimum received level a UE needs to consider
	// the cell suitable. Pure deployment: it follows the site's
	// coverage plan.
	QRxLevMin *int64 `yaml:"q_rx_lev_min"`
	// QQualMin is CellSelectionInfo q-QualMin (TS 38.331 INTEGER
	// -43..-12, dB), OPTIONAL: absent means the UE applies no quality
	// criterion. QRxLevMinSUL is the same IE's q-RxLevMinSUL (units of
	// 2 dBm), OPTIONAL: absent means the cell has no supplementary
	// uplink. Both are signalled only when the deployment states them.
	QQualMin     *int64 `yaml:"q_qual_min" optional:"true"`
	QRxLevMinSUL *int64 `yaml:"q_rx_lev_min_sul" optional:"true"`

	// ---- Downlink frequency and bandwidth (SMO) ------------------
	Band           *int64 `yaml:"freq_band_indicator_nr"`
	OffsetToPointA *int64 `yaml:"offset_to_point_a"`
	// OffsetToCarrier was hardcoded to 0 inside the builder and the
	// audit could not see it, because it shares its line with a
	// configured field. TS 38.331 SCS-SpecificCarrier declares it
	// "offsetToCarrier INTEGER (0..2199)": the offset in PRBs
	// between Point A and the lowest usable subcarrier of this
	// carrier. A carrier that does not start at Point A needs a
	// non-zero value, so it is a deployment parameter, not a
	// constant.
	OffsetToCarrier *int64 `yaml:"offset_to_carrier"`
	// SubcarrierSpacing is the SubcarrierSpacing ENUMERATED index
	// (0 = kHz15, 1 = kHz30, ...). The SAME value reaches the PHY in
	// CONFIG.request as scs_common.
	SubcarrierSpacing *int64 `yaml:"subcarrier_spacing"`
	CarrierBandwidth  *int64 `yaml:"carrier_bandwidth"`
	// LocationAndBandwidth is the initial BWP's RIV.
	LocationAndBandwidth *int64 `yaml:"location_and_bandwidth"`

	// ---- CORESET#0 and the common search spaces ------------------
	Coreset0Index      *int64 `yaml:"coreset0_index"`
	SearchSpace0       *int64 `yaml:"search_space0"`
	SIB1SearchSpace    *int64 `yaml:"sib1_search_space"`
	OtherSISearchSpace *int64 `yaml:"other_si_search_space"`
	PagingSearchSpace  *int64 `yaml:"paging_search_space"`
	RASearchSpace      *int64 `yaml:"ra_search_space"`
	// SearchSpaceAL4Candidates is nrofCandidates.aggregationLevel4
	// for the common search spaces. The gNB's own PDCCH allocator
	// picks from these candidates, so a UE told a different count
	// monitors a different set.
	SearchSpaceAL4Candidates *int64 `yaml:"searchspace_al4_candidates"`
	// SearchSpaceMonitoringSymbols is monitoringSymbolsWithinSlot as
	// a 14-bit bitmap, written as an integer whose MSB-of-14 is
	// symbol 0. TS 38.331: "The most significant (left) bit
	// represents the first OFDM in a slot, and the second most
	// significant (left) bit represents the second OFDM symbol in a
	// slot and so on." 0x2000 is symbol 0 alone. Which symbols a
	// cell monitors follows its CORESET#0 duration, so it is not a
	// constant.
	SearchSpaceMonitoringSymbols *uint64 `yaml:"searchspace_monitoring_symbols"`
	// SearchSpaceMonitoringSlots selects the
	// monitoringSlotPeriodicityAndOffset CHOICE arm in TS 38.331
	// declaration order: 0 = sl1, 1 = sl2, 2 = sl4, 3 = sl5, 4 = sl8,
	// 5 = sl10, 6 = sl16, 7 = sl20, 8 = sl40, 9 = sl80, 10 = sl160,
	// 11 = sl320, 12 = sl640, 13 = sl1280, 14 = sl2560.
	SearchSpaceMonitoringSlots *int64 `yaml:"searchspace_monitoring_slot_periodicity"`
	// SearchSpaceMonitoringOffset is the offset inside the selected
	// arm. sl1 carries no offset and ignores this.
	SearchSpaceMonitoringOffset *int64 `yaml:"searchspace_monitoring_slot_offset"`

	// ---- BCCH and paging -----------------------------------------
	BCCHModificationPeriodCoeff *int64 `yaml:"bcch_modification_period_coeff"`
	DefaultPagingCycle          *int64 `yaml:"default_paging_cycle"`
	// PagingNBranch selects the nAndPagingFrameOffset CHOICE arm in
	// TS 38.331 declaration order: 0 = oneT, 1 = halfT, 2 = quarterT,
	// 3 = oneEighthT, 4 = oneSixteenthT. TS 38.331 PCCH-Config: it is
	// "Used to derive the number of total paging frames in T
	// (corresponding to parameter N in TS 38.304 [20]) and paging
	// frame offset (corresponding to parameter PF_offset in TS 38.304
	// [20])" -- both are the operator's paging plan.
	PagingNBranch *int64 `yaml:"paging_n_and_frame_offset_branch"`
	// PagingFrameOffset is PF_offset, the INTEGER inside the arm.
	// oneT carries none and ignores this.
	PagingFrameOffset *int64 `yaml:"paging_frame_offset"`
	// PagingNs is the ENUMERATED {four, two, one} index: paging
	// occasions per paging frame.
	PagingNs *int64 `yaml:"paging_ns"`
	// FirstPDCCHMonitoringOccasionOfPO, 1..4 values. TS 38.331:
	// "Points out the first PDCCH monitoring occasion for paging of
	// each PO of the PF". The CHOICE arm is NOT configured: it is
	// derived from the subcarrier spacing and the N branch, which is
	// what the arm names encode.
	FirstPDCCHMonitoringOccasionOfPO *[]int64 `yaml:"first_pdcch_monitoring_occasion_of_po"`

	// ---- PDSCH / PUSCH time-domain allocation --------------------
	// Rows for the pdsch- and pusch-TimeDomainAllocationList. Absent
	// is not the same as empty: an empty list broadcasts a cell with
	// no allocation at all, which no UE can be scheduled on.
	// Each PUSCH row carries its own k2; the scheduler is pushed the
	// whole ladder and adds the numerology delta to the row it selects
	// for Msg3, so the UE and the gNB read one list.
	PDSCHTimeDomainAlloc *[]TimeDomainAlloc      `yaml:"pdsch_time_domain_allocations"`
	PUSCHTimeDomainAlloc *[]PUSCHTimeDomainAlloc `yaml:"pusch_time_domain_allocations"`

	// ---- RACH-ConfigCommon ---------------------------------------
	// Everything the UE needs to run random access. Each of the first
	// three ALSO reaches the PHY in CONFIG.request, and
	// bridge.CheckRACHConfig fails bring-up when the two disagree.
	PrachConfigurationIndex     *int64 `yaml:"prach_configuration_index"`
	ZeroCorrelationZoneConfig   *int64 `yaml:"zero_correlation_zone_config"`
	PrachRootSequenceIndexL139  *int64 `yaml:"prach_root_sequence_index_l139"`
	PreambleReceivedTargetPower *int64 `yaml:"preamble_received_target_power"`
	RSRPThresholdSSB            *int64 `yaml:"rsrp_threshold_ssb"`
	Msg1FDM                     *int64 `yaml:"msg1_fdm"`
	Msg1FrequencyStart          *int64 `yaml:"msg1_frequency_start"`
	RestrictedSetConfig         *int64 `yaml:"restricted_set_config"`
	PreambleTransMax            *int64 `yaml:"preamble_trans_max"`
	PowerRampingStep            *int64 `yaml:"power_ramping_step"`
	RAResponseWindow            *int64 `yaml:"ra_response_window"`
	RAContentionResolutionTimer *int64 `yaml:"ra_contention_resolution_timer"`
	// SsbPerRACHOccasion selects the
	// ssb-perRACH-OccasionAndCB-PreamblesPerSSB CHOICE arm in TS
	// 38.331 declaration order: 0 oneEighth, 1 oneFourth, 2 oneHalf,
	// 3 one, 4 two, 5 four, 6 eight, 7 sixteen. It is NOT zero-based
	// on "one": a cell meaning one SSB per RACH occasion says 3.
	SsbPerRACHOccasion *int64 `yaml:"ssb_per_rach_occasion"`
	// CBPreamblesPerSSB is the value inside the selected arm.
	CBPreamblesPerSSB *int64 `yaml:"cb_preambles_per_ssb"`
	// TotalNumberOfRAPreambles is OPTIONAL in TS 38.331 and absent
	// means all 64 preambles are contention-based. 0 here means "do
	// not signal it"; 1..63 signals that many.
	TotalNumberOfRAPreambles *int64 `yaml:"total_number_of_ra_preambles"`

	// ---- Uplink power and PUCCH-common ---------------------------
	PMax *int64 `yaml:"p_max"`
	// P0NominalWithGrant is PUSCH-ConfigCommon's p0-NominalWithGrant.
	// PucchP0Nominal is PUCCH-ConfigCommon's p0-nominal. They are two
	// different IEs on two different channels; the builder used to
	// feed BOTH from one field, so a deployment could not set the
	// PUSCH target without moving the PUCCH target with it.
	P0NominalWithGrant *int64 `yaml:"p0_nominal_with_grant"`
	PucchP0Nominal     *int64 `yaml:"pucch_p0_nominal"`
	Msg3DeltaPreamble  *int64 `yaml:"msg3_delta_preamble"`
	// PucchResourceCommon selects the row of TS 38.213 Table 9.2.1-1
	// the UE transmits on and the scheduler listens on: one value,
	// two consumers.
	PucchResourceCommon *int64 `yaml:"pucch_resource_common"`
	PucchGroupHopping   *int64 `yaml:"pucch_group_hopping"`
	// PucchHoppingID is pucch-ConfigCommon hoppingId, OPTIONAL in
	// TS 38.331. TS 38.211 clause 6.3.2.2.1: n_ID "is given by the
	// higher-layer parameter hoppingId if configured, otherwise
	// n_ID = N_ID^cell", so an absent leaf makes the PHY hop on the
	// PCI; cell.Resolve holds radio.pucch_hopping_id to that value.
	PucchHoppingID *int64 `yaml:"pucch_hopping_id" optional:"true"`

	// ---- Access control and emergency ---------------------------
	// IMSEmergencySupport is ims-EmergencySupport: TS 38.331 "Indicates
	// whether the cell supports IMS emergency bearer services for UEs
	// in limited service mode. If absent, IMS emergency call is not
	// supported"; true signals the IE, false omits it.
	IMSEmergencySupport *bool `yaml:"ims_emergency_support"`
	// uac-BarringInfo (TS 38.331 SIB1). The sets are the
	// uac-BarringInfoSetList; the per-category lists reference a set by
	// its 1-based position. An empty set list broadcasts no
	// uac-BarringInfo at all.
	UACBarringInfoSets  *[]UACBarringInfoSet `yaml:"uac_barring_info_sets"`
	UACBarringForCommon *[]UACBarringPerCat  `yaml:"uac_barring_for_common"`
	UACBarringPerPLMN   *[]UACBarringPerPLMN `yaml:"uac_barring_per_plmn"`
	// UACAccessCategory1SelectionAssistanceInfo is the plmnCommon arm
	// of uac-AccessCategory1-SelectionAssistanceInfo, ENUMERATED
	// {a, b, c} as 0..2; absent omits the IE.
	UACAccessCategory1SelectionAssistanceInfo *int64 `yaml:"uac_access_category1_selection_assistance_info" optional:"true"`

	// ---- UE-TimersAndConstants -----------------------------------
	// The UE runs these; the gNB only broadcasts them, so there is no
	// second copy to disagree with -- but a deployment still has to
	// be able to set them, and until now it could not set them
	// without also being handed the reference values.
	T300 *int64 `yaml:"t300"`
	T301 *int64 `yaml:"t301"`
	T310 *int64 `yaml:"t310"`
	N310 *int64 `yaml:"n310"`
	T311 *int64 `yaml:"t311"`
	N311 *int64 `yaml:"n311"`
	T319 *int64 `yaml:"t319"`
	// TimeAlignmentTimer is how long a UE keeps its uplink alignment
	// without a fresh TA command.
	TimeAlignmentTimer *int64 `yaml:"time_alignment_timer"`

	// ---- TDD-UL-DL-ConfigCommon ----------------------------------
	// The PHY gets the same pattern in CONFIG.request.
	TDDPeriodicity *int64 `yaml:"tdd_dl_ul_transmission_periodicity"`
	// TDDPeriodicityV1530 is the Rel-15 extension that carries the two
	// periodicities the original ENUMERATED has no room for. TS 38.331
	// declares "dl-UL-TransmissionPeriodicity-v1530 ENUMERATED {ms3,
	// ms4}" as an extension addition, and when it is present the UE
	// ignores the original field -- so a 3 ms pattern is signalled as
	// ms0p5 plus this. -1 means the extension is not signalled and the
	// original periodicity stands.
	TDDPeriodicityV1530 *int64 `yaml:"tdd_dl_ul_transmission_periodicity_v1530"`
	TDDDLSlots          *int64 `yaml:"tdd_nrof_downlink_slots"`
	TDDDLSymbols        *int64 `yaml:"tdd_nrof_downlink_symbols"`
	TDDULSlots          *int64 `yaml:"tdd_nrof_uplink_slots"`
	TDDULSymbols        *int64 `yaml:"tdd_nrof_uplink_symbols"`
	// TDD pattern2. TS 38.331 makes pattern2 OPTIONAL: a cell whose
	// DL/UL split does not divide evenly into one periodicity states a
	// second one, and the two together tile the frame. The reference
	// cell uses 3 ms + 2 ms, which no single pattern can express, so
	// this is not a corner case.
	TDDPattern2Present     *bool  `yaml:"tdd_pattern2_present"`
	TDDPattern2Periodicity *int64 `yaml:"tdd_pattern2_dl_ul_transmission_periodicity"`
	// -1 = not signalled, as for pattern1.
	TDDPattern2PeriodicityV1530 *int64 `yaml:"tdd_pattern2_dl_ul_transmission_periodicity_v1530"`
	TDDPattern2DLSlots          *int64 `yaml:"tdd_pattern2_nrof_downlink_slots"`
	TDDPattern2DLSymbols        *int64 `yaml:"tdd_pattern2_nrof_downlink_symbols"`
	TDDPattern2ULSlots          *int64 `yaml:"tdd_pattern2_nrof_uplink_slots"`
	TDDPattern2ULSymbols        *int64 `yaml:"tdd_pattern2_nrof_uplink_symbols"`

	// ---- SSB -----------------------------------------------------
	// SSBPeriodicity is the ssb-PeriodicityServingCell ENUMERATED
	// index, the SAME enumeration and the SAME value the PHY gets in
	// the nFAPI SSB_PERIOD TLV.
	SSBPeriodicity *int64 `yaml:"ssb_periodicity_serving_cell"`
	// SSBPositionsInBurst is the inOneGroup 8-bit bitmap, MSB =
	// SSB #0. TS 38.331 declares it "inOneGroup BIT STRING (SIZE
	// (8))"; which beams a site actually radiates is the site's.
	SSBPositionsInBurst *uint64 `yaml:"ssb_positions_in_burst"`
	// SSBGroupPresence is the groupPresence 8-bit bitmap of an FR2 cell,
	// MSB = group 0 ("groupPresence BIT STRING (SIZE (8))", present for FR2
	// only): candidate 8 g + k is transmitted when group g and position k
	// are both set.
	SSBGroupPresence *uint64 `yaml:"ssb_group_presence"`
	SSPBCHBlockPower *int64  `yaml:"ss_pbch_block_power"`
	// NTimingAdvanceOffset is N_TA,offset in Tc, signalled as
	// n-TimingAdvanceOffset: TS 38.331 declares it "n-TimingAdvanceOffset
	// ENUMERATED { n0, n25600, n39936 }". The UE's PUSCH timing, and the
	// scheduler's PUSCH preparation-time check (TS 38.214 6.4), use it.
	NTimingAdvanceOffset *uint32 `yaml:"n_timing_advance_offset"`
	// NTimingAdvanceOffsetSignalled: SIB1 carries it. When not, the UE
	// applies the default of its duplex mode and frequency range (the
	// field description of TS 38.331 points to TS 38.133), and the
	// operator states that default in NTimingAdvanceOffset.
	NTimingAdvanceOffsetSignalled *bool `yaml:"n_timing_advance_offset_signalled"`

	// ---- si-SchedulingInfo ---------------------------------------
	// SIWindowLength is the si-WindowLength ENUMERATED index. TS
	// 38.331 declares it "si-WindowLength ENUMERATED {s5, s10, s20,
	// s40, s80, s160, s320, s640, s1280, s2560-v1710, s5120-v1710}",
	// so 2 is s20 -- an enumeration the operator picks from, which
	// is exactly why it cannot stay a literal in the builder.
	SIWindowLength *int64 `yaml:"si_window_length"`
}

// Missing returns the YAML name of every field the deployment did not
// state, sorted, so bring-up can refuse to start and print the list.
//
// This is the whole point of the pointers. A builder that supplies its
// own value when the file omits one produces a cell that looks
// configured and is not, and nothing at runtime can tell the two apart.
// Naming the keys is the only thing that turns "the cell came up with
// the wrong PLMN" into "the file has no sib1.mcc".
func (c SIB1Config) Missing() []string {
	var out []string
	need := func(name string, set bool) {
		if !set {
			out = append(out, "sib1."+name)
		}
	}
	need("mcc", c.MCC != nil)
	need("mnc", c.MNC != nil)
	need("tac", c.TAC != nil)
	need("cell_identity", c.CellIdentity != nil)
	need("cell_reserved_for_operator_use", c.CellReservedForOperatorUse != nil)
	need("q_rx_lev_min", c.QRxLevMin != nil)

	need("freq_band_indicator_nr", c.Band != nil)
	need("offset_to_point_a", c.OffsetToPointA != nil)
	need("offset_to_carrier", c.OffsetToCarrier != nil)
	need("subcarrier_spacing", c.SubcarrierSpacing != nil)
	need("carrier_bandwidth", c.CarrierBandwidth != nil)
	need("location_and_bandwidth", c.LocationAndBandwidth != nil)

	need("coreset0_index", c.Coreset0Index != nil)
	need("search_space0", c.SearchSpace0 != nil)
	need("sib1_search_space", c.SIB1SearchSpace != nil)
	need("other_si_search_space", c.OtherSISearchSpace != nil)
	need("paging_search_space", c.PagingSearchSpace != nil)
	need("ra_search_space", c.RASearchSpace != nil)
	need("searchspace_al4_candidates", c.SearchSpaceAL4Candidates != nil)
	need("searchspace_monitoring_symbols", c.SearchSpaceMonitoringSymbols != nil)
	need("searchspace_monitoring_slot_periodicity", c.SearchSpaceMonitoringSlots != nil)
	need("searchspace_monitoring_slot_offset", c.SearchSpaceMonitoringOffset != nil)

	need("bcch_modification_period_coeff", c.BCCHModificationPeriodCoeff != nil)
	need("default_paging_cycle", c.DefaultPagingCycle != nil)
	need("paging_n_and_frame_offset_branch", c.PagingNBranch != nil)
	need("paging_frame_offset", c.PagingFrameOffset != nil)
	need("paging_ns", c.PagingNs != nil)
	need("first_pdcch_monitoring_occasion_of_po",
		c.FirstPDCCHMonitoringOccasionOfPO != nil)

	need("pdsch_time_domain_allocations", c.PDSCHTimeDomainAlloc != nil)
	need("pusch_time_domain_allocations", c.PUSCHTimeDomainAlloc != nil)

	need("prach_configuration_index", c.PrachConfigurationIndex != nil)
	need("zero_correlation_zone_config", c.ZeroCorrelationZoneConfig != nil)
	need("prach_root_sequence_index_l139", c.PrachRootSequenceIndexL139 != nil)
	need("preamble_received_target_power", c.PreambleReceivedTargetPower != nil)
	need("rsrp_threshold_ssb", c.RSRPThresholdSSB != nil)
	need("msg1_fdm", c.Msg1FDM != nil)
	need("msg1_frequency_start", c.Msg1FrequencyStart != nil)
	need("restricted_set_config", c.RestrictedSetConfig != nil)
	need("preamble_trans_max", c.PreambleTransMax != nil)
	need("power_ramping_step", c.PowerRampingStep != nil)
	need("ra_response_window", c.RAResponseWindow != nil)
	need("ra_contention_resolution_timer", c.RAContentionResolutionTimer != nil)
	need("ssb_per_rach_occasion", c.SsbPerRACHOccasion != nil)
	need("cb_preambles_per_ssb", c.CBPreamblesPerSSB != nil)
	need("total_number_of_ra_preambles", c.TotalNumberOfRAPreambles != nil)

	need("p_max", c.PMax != nil)
	need("p0_nominal_with_grant", c.P0NominalWithGrant != nil)
	need("pucch_p0_nominal", c.PucchP0Nominal != nil)
	need("msg3_delta_preamble", c.Msg3DeltaPreamble != nil)
	need("pucch_resource_common", c.PucchResourceCommon != nil)
	need("pucch_group_hopping", c.PucchGroupHopping != nil)
	need("ims_emergency_support", c.IMSEmergencySupport != nil)
	need("uac_barring_info_sets", c.UACBarringInfoSets != nil)
	need("uac_barring_for_common", c.UACBarringForCommon != nil)
	need("uac_barring_per_plmn", c.UACBarringPerPLMN != nil)

	need("t300", c.T300 != nil)
	need("t301", c.T301 != nil)
	need("t310", c.T310 != nil)
	need("n310", c.N310 != nil)
	need("t311", c.T311 != nil)
	need("n311", c.N311 != nil)
	need("t319", c.T319 != nil)
	need("time_alignment_timer", c.TimeAlignmentTimer != nil)

	need("tdd_dl_ul_transmission_periodicity", c.TDDPeriodicity != nil)
	need("tdd_dl_ul_transmission_periodicity_v1530", c.TDDPeriodicityV1530 != nil)
	need("tdd_nrof_downlink_slots", c.TDDDLSlots != nil)
	need("tdd_nrof_downlink_symbols", c.TDDDLSymbols != nil)
	need("tdd_nrof_uplink_slots", c.TDDULSlots != nil)
	need("tdd_nrof_uplink_symbols", c.TDDULSymbols != nil)
	need("tdd_pattern2_present", c.TDDPattern2Present != nil)
	need("tdd_pattern2_dl_ul_transmission_periodicity", c.TDDPattern2Periodicity != nil)
	need("tdd_pattern2_dl_ul_transmission_periodicity_v1530",
		c.TDDPattern2PeriodicityV1530 != nil)
	need("tdd_pattern2_nrof_downlink_slots", c.TDDPattern2DLSlots != nil)
	need("tdd_pattern2_nrof_downlink_symbols", c.TDDPattern2DLSymbols != nil)
	need("tdd_pattern2_nrof_uplink_slots", c.TDDPattern2ULSlots != nil)
	need("tdd_pattern2_nrof_uplink_symbols", c.TDDPattern2ULSymbols != nil)

	need("ssb_periodicity_serving_cell", c.SSBPeriodicity != nil)
	need("ssb_positions_in_burst", c.SSBPositionsInBurst != nil)
	need("ss_pbch_block_power", c.SSPBCHBlockPower != nil)
	need("n_timing_advance_offset", c.NTimingAdvanceOffset != nil)
	need("n_timing_advance_offset_signalled", c.NTimingAdvanceOffsetSignalled != nil)

	need("si_window_length", c.SIWindowLength != nil)

	sort.Strings(out)
	return out
}

// Digits parses an MCC or MNC digit string into its digits, rejecting
// anything that is not the length the PLMN identity allows.
//
// A separate function rather than a strconv at the call site because
// "001" is three digits and 1 is one: reading the code as a number
// loses the leading zeros that identify the PLMN, which is a failure
// that produces a valid-looking SIB1 for the wrong network.
func Digits(s string, min, max int) ([]uint8, error) {
	if len(s) < min || len(s) > max {
		return nil, fmt.Errorf("%q has %d digits, want %d..%d",
			s, len(s), min, max)
	}
	out := make([]uint8, 0, len(s))
	for _, r := range s {
		if r < '0' || r > '9' {
			return nil, fmt.Errorf("%q is not all digits", s)
		}
		out = append(out, uint8(r-'0'))
	}
	return out, nil
}

// UACBarringInfoSet is one UAC-BarringInfoSet (TS 38.331): the barring
// factor ENUMERATED {p00, p05, p10, p15, p20, p25, p30, p40, p50, p60,
// p70, p75, p80, p85, p90, p95} as 0..15, the barring time ENUMERATED
// {s4, s8, s16, s32, s64, s128, s256, s512} as 0..7, and the 7-bit
// uac-BarringForAccessIdentity bitmap written as an integer whose MSB
// is the first bit.
type UACBarringInfoSet struct {
	BarringFactor            int64  `yaml:"barring_factor"`
	BarringTime              int64  `yaml:"barring_time"`
	BarringForAccessIdentity uint64 `yaml:"barring_for_access_identity"`
}

// UACBarringPerCat is one UAC-BarringPerCat: an access category
// (1..63) and the 1-based index of the set that bars it.
type UACBarringPerCat struct {
	AccessCategory      int64 `yaml:"access_category"`
	BarringInfoSetIndex int64 `yaml:"barring_info_set_index"`
}

// UACBarringPerPLMN is one UAC-BarringPerPLMN carrying the explicit
// uac-ACBarringListType arm: the 1-based PLMN index into
// plmn-IdentityInfoList and the per-category list for that PLMN.
type UACBarringPerPLMN struct {
	PLMNIdentityIndex int64              `yaml:"plmn_identity_index"`
	ExplicitACBarring []UACBarringPerCat `yaml:"explicit_ac_barring"`
}

// OtherSIConfig is the content of the system information a UE reads
// AFTER SIB1: the cell-reselection parameters in SIB2/3/4 and the NTN
// ephemeris in SIB19.
//
// It exists for the same reason SIB1Config does, only later: this file
// was in no audit at all until 2026-08-26, so twenty-two operator
// values sat in odu/internal/sib.DefaultContent as literals and nobody
// had ever looked at them. They are not defaults. Three deployments
// give three different answers for the same parameters -- our code said
// q-Hyst 4, a vendor reference says 1; our code said q-RxLevMin -65, the
// vendor reference says -22 and a live capture says -60 -- which is what
// a deployment parameter looks like, and what a constant does not.
//
// The SIB19 ephemeris is the clearest case in the whole exercise: a
// satellite's position and velocity can only come from an operator, and
// there is no value to fall back on. Those keys ship UNSET.
type OtherSIConfig struct {
	// ---- SIB2: intra-frequency cell reselection ------------------
	// q-Hyst ENUMERATED {dB0, dB1, dB2, dB3, dB4, dB5, dB6, dB8, dB10,
	// dB12, dB14, dB16, dB18, dB20, dB22, dB24} as 0..15.
	SIB2QHyst *int64 `yaml:"sib2_q_hyst"`
	// threshServingLowP, ReselectionThreshold 0..31 in units of 2 dB.
	SIB2ThreshServingLowP *int64 `yaml:"sib2_thresh_serving_low_p"`
	// cellReselectionPriority 0..7; "Value 0 means lowest priority".
	SIB2CellReselectionPriority *int64 `yaml:"sib2_cell_reselection_priority"`
	// q-RxLevMin of IntraFreqCellReselectionInfo, units of 2 dBm.
	SIB2QRxLevMin *int64 `yaml:"sib2_q_rx_lev_min"`
	// s-IntraSearchP, ReselectionThreshold 0..31 in units of 2 dB.
	SIB2SIntraSearchP *int64 `yaml:"sib2_s_intra_search_p"`
	// t-ReselectionNR, 0..7 seconds.
	SIB2TReselectionNR *int64 `yaml:"sib2_t_reselection_nr"`
	// deriveSSB-IndexFromCell of IntraFreqCellReselectionInfo (TS
	// 38.331): whether the UE may assume the intra-frequency
	// neighbours are SFN-synchronised with the serving cell.
	SIB2DeriveSSBIndexFromCell *bool `yaml:"sib2_derive_ssb_index_from_cell"`
	// speedStateReselectionPars of CellReselectionInfoCommon, OPTIONAL:
	// present when the container is stated.
	SIB2SpeedStateReselection *SIB2SpeedStateReselection `yaml:"sib2_speed_state_reselection" optional:"true"`

	// ---- SIB3: intra-frequency neighbours ------------------------
	SIB3Neighbours *[]IntraFreqNeighbour `yaml:"sib3_intra_freq_neighbours"`
	// intraFreqExcludedCellList (TS 38.331), PCI ranges the UE does
	// not consider for reselection; empty omits the list.
	SIB3ExcludedCells *[]PCIRange `yaml:"sib3_intra_freq_excluded_cells"`

	// ---- SIB4: inter-frequency carriers --------------------------
	SIB4Carriers *[]InterFreqCarrier `yaml:"sib4_inter_freq_carriers"`

	// ---- SIB5: E-UTRA carriers -----------------------------------
	SIB5Carriers *[]EUTRACarrier `yaml:"sib5_eutra_carriers"`
	// t-ReselectionEUTRA, 0..7 seconds, and its OPTIONAL speed-state
	// scale factors.
	SIB5TReselectionEUTRA   *int64                  `yaml:"sib5_t_reselection_eutra"`
	SIB5TReselectionEUTRASF *SpeedStateScaleFactors `yaml:"sib5_t_reselection_eutra_sf" optional:"true"`

	// ---- SIB19: NTN ephemeris ------------------------------------
	SIB19EpochSFN            *int64 `yaml:"sib19_epoch_sfn"`
	SIB19EpochSubframe       *int64 `yaml:"sib19_epoch_subframe"`
	SIB19ValidityDuration    *int64 `yaml:"sib19_ul_sync_validity_duration"`
	SIB19CellSpecificKoffset *int64 `yaml:"sib19_cell_specific_koffset"`
	// kmac-r17 (TS 38.331 NTN-Config): the offset when the downlink and
	// uplink frame timing are not aligned at the gNB, in slots of 15 kHz.
	// Absent (null), the UE assumes 0 and so does the scheduler.
	SIB19Kmac      *int64 `yaml:"sib19_kmac" optional:"true"`
	SIB19PositionX *int64 `yaml:"sib19_position_x"`
	SIB19PositionY *int64 `yaml:"sib19_position_y"`
	SIB19PositionZ *int64 `yaml:"sib19_position_z"`
	SIB19VelocityX *int64 `yaml:"sib19_velocity_x"`
	SIB19VelocityY *int64 `yaml:"sib19_velocity_y"`
	SIB19VelocityZ *int64 `yaml:"sib19_velocity_z"`
}

// SIB2SpeedStateReselection is speedStateReselectionPars (TS 38.331
// SIB2): MobilityStateParameters t-Evaluation and t-HystNormal
// ENUMERATED {s30, s60, s120, s180, s240} as 0..4, n-CellChangeMedium
// and n-CellChangeHigh 1..16, and q-HystSF sf-Medium/sf-High ENUMERATED
// {dB-6, dB-4, dB-2, dB0} as 0..3.
type SIB2SpeedStateReselection struct {
	TEvaluation       int64 `yaml:"t_evaluation"`
	THystNormal       int64 `yaml:"t_hyst_normal"`
	NCellChangeMedium int64 `yaml:"n_cell_change_medium"`
	NCellChangeHigh   int64 `yaml:"n_cell_change_high"`
	QHystSFMedium     int64 `yaml:"q_hyst_sf_medium"`
	QHystSFHigh       int64 `yaml:"q_hyst_sf_high"`
}

// SpeedStateScaleFactors is TS 38.331 SpeedStateScaleFactors: sf-Medium
// and sf-High ENUMERATED {oDot25, oDot5, oDot75, lDot0} as 0..3.
type SpeedStateScaleFactors struct {
	SFMedium int64 `yaml:"sf_medium"`
	SFHigh   int64 `yaml:"sf_high"`
}

// ThreshXQ is the threshX-Q pair of an inter-frequency or E-UTRA
// carrier: threshX-HighQ and threshX-LowQ, ReselectionThresholdQ 0..31
// in dB.
type ThreshXQ struct {
	HighQ int64 `yaml:"high_q"`
	LowQ  int64 `yaml:"low_q"`
}

// PCIRange is TS 38.331 PCI-Range: the first PCI and the OPTIONAL range
// ENUMERATED {n4, n8, n12, n16, n24, n32, n48, n64, n84, n96, n128,
// n168, n252, n504, n1008, spare1} as 0..15; absent means one cell.
type PCIRange struct {
	Start int64  `yaml:"start"`
	Range *int64 `yaml:"range" optional:"true"`
}

// IntraFreqNeighbour is one IntraFreqNeighCellInfo (TS 38.331 SIB3).
type IntraFreqNeighbour struct {
	PhysCellID int64 `yaml:"phys_cell_id"`
	// q-OffsetCell, Q-OffsetRange ENUMERATED {dB-24, dB-22, dB-20,
	// dB-18, dB-16, dB-14, dB-12, dB-10, dB-8, dB-6, dB-5, dB-4, dB-3,
	// dB-2, dB-1, dB0, dB1, dB2, dB3, dB4, dB5, dB6, dB8, dB10, dB12,
	// dB14, dB16, dB18, dB20, dB22, dB24} as 0..30 (15 = dB0).
	QOffsetCell int64 `yaml:"q_offset_cell"`
	// The OPTIONAL per-cell offsets, INTEGER 1..8 in units of 2 dB
	// (q-RxLevMinOffsetCell, q-RxLevMinOffsetCellSUL) and 1 dB
	// (q-QualMinOffsetCell); absent omits each.
	QRxLevMinOffsetCell    *int64 `yaml:"q_rx_lev_min_offset_cell" optional:"true"`
	QRxLevMinOffsetCellSUL *int64 `yaml:"q_rx_lev_min_offset_cell_sul" optional:"true"`
	QQualMinOffsetCell     *int64 `yaml:"q_qual_min_offset_cell" optional:"true"`
}

// InterFreqCarrier is one InterFreqCarrierFreqInfo (TS 38.331 SIB4).
// Every OPTIONAL IE of the ASN.1 is an optional leaf or an empty list
// here; the mandatory ones are plain leaves.
type InterFreqCarrier struct {
	// dl-CarrierFreq, ARFCN-ValueNR.
	ARFCN int64 `yaml:"dl_carrier_freq"`
	// frequencyBandList, the freqBandIndicatorNR of each
	// NR-MultiBandInfo; empty omits the list.
	FrequencyBands []int64 `yaml:"frequency_bands"`
	// ssbSubcarrierSpacing, SubcarrierSpacing ENUMERATED as 0..7.
	SCS int64 `yaml:"ssb_subcarrier_spacing"`
	// deriveSSB-IndexFromCell of this carrier.
	DeriveSSBIndexFromCell bool `yaml:"derive_ssb_index_from_cell"`
	// q-RxLevMin, units of 2 dBm; q-RxLevMinSUL and q-QualMin are
	// OPTIONAL; p-Max is OPTIONAL, dBm.
	QRxLevMin    int64  `yaml:"q_rx_lev_min"`
	QRxLevMinSUL *int64 `yaml:"q_rx_lev_min_sul" optional:"true"`
	QQualMin     *int64 `yaml:"q_qual_min" optional:"true"`
	PMax         *int64 `yaml:"p_max" optional:"true"`
	// t-ReselectionNR, 0..7 seconds, and its OPTIONAL scale factors.
	TReselection   int64                   `yaml:"t_reselection_nr"`
	TReselectionSF *SpeedStateScaleFactors `yaml:"t_reselection_nr_sf" optional:"true"`
	// threshX-HighP and threshX-LowP, ReselectionThreshold 0..31 in
	// units of 2 dB; threshX-Q is OPTIONAL.
	ThreshXHighP int64     `yaml:"thresh_x_high_p"`
	ThreshXLowP  int64     `yaml:"thresh_x_low_p"`
	ThreshXQ     *ThreshXQ `yaml:"thresh_x_q" optional:"true"`
	// cellReselectionPriority 0..7 and cellReselectionSubPriority
	// ENUMERATED {oDot2, oDot4, oDot6, oDot8} as 0..3, both OPTIONAL.
	CellReselectionPriority    *int64 `yaml:"cell_reselection_priority" optional:"true"`
	CellReselectionSubPriority *int64 `yaml:"cell_reselection_sub_priority" optional:"true"`
	// q-OffsetFreq, Q-OffsetRange as 0..30 (15 = dB0), OPTIONAL.
	QOffsetFreq *int64 `yaml:"q_offset_freq" optional:"true"`
	// interFreqNeighCellList and interFreqExcludedCellList; empty
	// omits each.
	Neighbours    []IntraFreqNeighbour `yaml:"neighbours"`
	ExcludedCells []PCIRange           `yaml:"excluded_cells"`
}

// EUTRANeighbour is one EUTRA-FreqNeighCellInfo (TS 38.331 SIB5): the
// E-UTRA PCI, the "dummy" field the ASN.1 keeps in the Q-OffsetRange
// position (EUTRA-Q-OffsetRange as 0..30, 15 = dB0), and the OPTIONAL
// per-cell offsets 1..8.
type EUTRANeighbour struct {
	PhysCellID          int64  `yaml:"phys_cell_id"`
	QOffsetCell         int64  `yaml:"q_offset_cell"`
	QRxLevMinOffsetCell *int64 `yaml:"q_rx_lev_min_offset_cell" optional:"true"`
	QQualMinOffsetCell  *int64 `yaml:"q_qual_min_offset_cell" optional:"true"`
}

// EUTRAPCIRange is TS 38.331 EUTRA-PhysCellIdRange: start 0..503 and
// the OPTIONAL range ENUMERATED {n4, n8, n12, n16, n24, n32, n48, n64,
// n84, n96, n128, n168, n252, n504, spare2, spare1} as 0..15.
type EUTRAPCIRange struct {
	Start int64  `yaml:"start"`
	Range *int64 `yaml:"range" optional:"true"`
}

// EUTRACarrier is one CarrierFreqEUTRA (TS 38.331 SIB5).
type EUTRACarrier struct {
	// carrierFreq, ARFCN-ValueEUTRA.
	CarrierFreq int64 `yaml:"carrier_freq"`
	// eutra-multiBandInfoList, the eutra-FreqBandIndicator of each
	// entry; empty omits the list.
	FrequencyBands []int64 `yaml:"frequency_bands"`
	// eutra-FreqNeighCellList and eutra-ExcludedCellList; empty omits
	// each.
	Neighbours    []EUTRANeighbour `yaml:"neighbours"`
	ExcludedCells []EUTRAPCIRange  `yaml:"excluded_cells"`
	// allowedMeasBandwidth ENUMERATED {mbw6, mbw15, mbw25, mbw50,
	// mbw75, mbw100} as 0..5; presenceAntennaPort1.
	AllowedMeasBandwidth int64 `yaml:"allowed_meas_bandwidth"`
	PresenceAntennaPort1 bool  `yaml:"presence_antenna_port1"`
	// cellReselectionPriority 0..7 and cellReselectionSubPriority
	// as 0..3, both OPTIONAL.
	CellReselectionPriority    *int64 `yaml:"cell_reselection_priority" optional:"true"`
	CellReselectionSubPriority *int64 `yaml:"cell_reselection_sub_priority" optional:"true"`
	// threshX-High and threshX-Low, 0..31 in units of 2 dB.
	ThreshXHigh int64 `yaml:"thresh_x_high"`
	ThreshXLow  int64 `yaml:"thresh_x_low"`
	// q-RxLevMin (-70..-22, units of 2 dBm), q-QualMin (-34..-3 dB),
	// p-MaxEUTRA (dBm); threshX-Q is OPTIONAL.
	QRxLevMin int64     `yaml:"q_rx_lev_min"`
	QQualMin  int64     `yaml:"q_qual_min"`
	PMaxEUTRA int64     `yaml:"p_max_eutra"`
	ThreshXQ  *ThreshXQ `yaml:"thresh_x_q" optional:"true"`
}

func (c OtherSIConfig) Missing() []string {
	out := append(c.MissingFor(2), c.MissingFor(3)...)
	out = append(out, c.MissingFor(4)...)
	out = append(out, c.MissingFor(5)...)
	out = append(out, c.MissingFor(19)...)
	sort.Strings(out)
	return out
}

// MissingFor returns the keys a given SIB type needs and the file does
// not state.
//
// Per-SIB because the SIBs are broadcast independently: a terrestrial
// cell scheduling SIB2/3/4 must not be refused for having no satellite
// ephemeris, and a cell scheduling SIB19 must not be given one.
func (c OtherSIConfig) MissingFor(sibType int64) []string {
	var out []string
	need := func(name string, set bool) {
		if !set {
			out = append(out, "other_si."+name)
		}
	}
	switch sibType {
	case 2:
		need("sib2_q_hyst", c.SIB2QHyst != nil)
		need("sib2_thresh_serving_low_p", c.SIB2ThreshServingLowP != nil)
		need("sib2_cell_reselection_priority", c.SIB2CellReselectionPriority != nil)
		need("sib2_q_rx_lev_min", c.SIB2QRxLevMin != nil)
		need("sib2_s_intra_search_p", c.SIB2SIntraSearchP != nil)
		need("sib2_t_reselection_nr", c.SIB2TReselectionNR != nil)
		need("sib2_derive_ssb_index_from_cell", c.SIB2DeriveSSBIndexFromCell != nil)
	case 3:
		need("sib3_intra_freq_neighbours", c.SIB3Neighbours != nil)
		need("sib3_intra_freq_excluded_cells", c.SIB3ExcludedCells != nil)
	case 4:
		need("sib4_inter_freq_carriers", c.SIB4Carriers != nil)
	case 5:
		need("sib5_eutra_carriers", c.SIB5Carriers != nil)
		need("sib5_t_reselection_eutra", c.SIB5TReselectionEUTRA != nil)
	case 19:
		need("sib19_epoch_sfn", c.SIB19EpochSFN != nil)
		need("sib19_epoch_subframe", c.SIB19EpochSubframe != nil)
		need("sib19_ul_sync_validity_duration", c.SIB19ValidityDuration != nil)
		need("sib19_cell_specific_koffset", c.SIB19CellSpecificKoffset != nil)
		need("sib19_position_x", c.SIB19PositionX != nil)
		need("sib19_position_y", c.SIB19PositionY != nil)
		need("sib19_position_z", c.SIB19PositionZ != nil)
		need("sib19_velocity_x", c.SIB19VelocityX != nil)
		need("sib19_velocity_y", c.SIB19VelocityY != nil)
		need("sib19_velocity_z", c.SIB19VelocityZ != nil)
	}
	sort.Strings(out)
	return out
}
