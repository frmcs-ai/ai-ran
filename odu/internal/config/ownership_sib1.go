// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

// Who owns each value the cell broadcasts in SIB1.
//
// Appended to Registry from here rather than written into
// ownership.go, so the SIB1 surface can be added, argued about and
// changed without touching the entries the rest of the DU depends on.
//
// The names are the YAML paths ("sib1.tac"), not bare parameter names.
// That is deliberate: some of these parameters ALSO have a home in the
// radio: block, which reaches the PHY through CONFIG.request, and the
// registry must be able to say something about the sib1: key without
// claiming to be a second answer for the radio: one. cfgowner.Validate
// rejects a duplicate name, and a duplicate is exactly what "two places
// one value can live" looks like from here.
//
// The rule for SMO vs Local is the registry's, not convenience: a
// parameter the generated NRM models (codecs/gen/o1/o1-data-models) is
// the SMO's and names its attribute; one the NRM does not model is the
// local file's and has to say which part of the standard leaves it to
// us. Checked against the generated NRCellDU / NRSectorCarrier / BWP
// attribute sets, which carry cellLocalId, nRTAC, pLMNInfoList, the
// ARFCNs, bSChannelBwDL/UL, ssbOffset, ssbPeriodicity,
// ssbSubCarrierSpacing and the BWP's startRB/numberOfRBs -- and carry
// NOTHING for RACH, PUCCH-common, the search-space layout, the UE
// timers, the paging split or the TDD pattern.
func init() { Registry = append(Registry, sib1Params...) }

var sib1Params = []Param{
	// ---- SMO: the NRM models these ------------------------------
	{Name: "sib1.mcc", NRMAttr: "PLMNInfoList", Owner: OwnerSMO},
	{Name: "sib1.mnc", NRMAttr: "PLMNInfoList", Owner: OwnerSMO},
	{Name: "sib1.tac", NRMAttr: "NRTAC", Owner: OwnerSMO},
	{Name: "sib1.cell_identity", NRMAttr: "CellLocalId", Owner: OwnerSMO},
	{Name: "sib1.subcarrier_spacing", NRMAttr: "BWP.SubCarrierSpacing",
		Owner: OwnerSMO},
	// The BWP IOC supplies PRB-domain values. NumberOfRBs is not generally
	// carrier width; bootstrap accepts it here only after proving the current
	// full-grid initial BWP equals the locally configured PHY grid.
	{Name: "sib1.carrier_bandwidth", NRMAttr: "BWP.NumberOfRBs",
		Owner: OwnerSMO},
	// locationAndBandwidth is the RIV encoding of exactly the two BWP
	// attributes the NRM does model.
	{Name: "sib1.location_and_bandwidth", NRMAttr: "BWP.startRB/numberOfRBs",
		Owner: OwnerSMO},
	{Name: "sib1.ssb_periodicity_serving_cell", NRMAttr: "SsbPeriodicity",
		Owner: OwnerSMO},

	// ---- Local: the NRM models none of these --------------------
	// Cell access and selection.
	{Name: "sib1.cell_reserved_for_operator_use", Owner: OwnerLocal,
		Why: "CellAccessRelatedInfo (38.331); not an NRM attribute"},
	{Name: "sib1.q_qual_min", Owner: OwnerLocal,
		Why: "CellSelectionInfo q-QualMin (38.331); not an NRM attribute"},
	{Name: "sib1.q_rx_lev_min_sul", Owner: OwnerLocal,
		Why: "CellSelectionInfo q-RxLevMinSUL (38.331); not an NRM attribute"},
	{Name: "sib1.tracking_area_list", Owner: OwnerLocal,
		Why: "PLMN-IdentityInfo trackingAreaList-r17 (38.331), the tracking areas of a non-terrestrial cell; the NRM's NRTAC is one code"},
	{Name: "sib1.ranac", Owner: OwnerLocal,
		Why: "PLMN-IdentityInfo ranac (38.331); the NRM models no RAN area code on the NRCellDU"},
	{Name: "sib1.ims_emergency_support", Owner: OwnerLocal,
		Why: "SIB1 ims-EmergencySupport (38.331); not an NRM attribute"},
	{Name: "sib1.uac_barring_info_sets", Owner: OwnerLocal,
		Why: "SIB1 uac-BarringInfo uac-BarringInfoSetList (38.331); not an NRM attribute"},
	{Name: "sib1.uac_barring_for_common", Owner: OwnerLocal,
		Why: "SIB1 uac-BarringInfo uac-BarringForCommon (38.331); not an NRM attribute"},
	{Name: "sib1.uac_barring_per_plmn", Owner: OwnerLocal,
		Why: "SIB1 uac-BarringInfo uac-BarringPerPLMN-List (38.331); not an NRM attribute"},
	{Name: "sib1.uac_access_category1_selection_assistance_info", Owner: OwnerLocal,
		Why: "SIB1 uac-AccessCategory1-SelectionAssistanceInfo plmnCommon (38.331); not an NRM attribute"},
	{Name: "sib1.q_rx_lev_min", Owner: OwnerLocal,
		Why: "CellSelectionInfo (38.331); the NRM models no cell-selection threshold"},

	// Frequency. The generated NRCellDU and NRSectorCarrier attribute
	// sets carry arfcnDL/arfcnUL and bSChannelBwDL/UL but no band
	// indicator, so an O1 write cannot reach it.
	{Name: "sib1.freq_band_indicator_nr", Owner: OwnerLocal,
		Why: "FrequencyInfoDL-SIB freqBandIndicatorNR (38.331); no NRM band attribute on NRCellDU or NRSectorCarrier"},
	{Name: "sib1.offset_to_carrier", Owner: OwnerDerived,
		Why: "SCS-SpecificCarrier offsetToCarrier (38.331) = startRB of the initial BWP (TS 28.541 BWP)"},
	{Name: "sib1.offset_to_point_a", Owner: OwnerLocal,
		Why: "FrequencyInfoDL-SIB offsetToPointA (38.331); NRM SsbOffset is a time-domain measurement-window offset"},

	// CORESET#0 and the common search spaces. 3GPP leaves the layout
	// to the implementation and the NRM models nothing of it.
	{Name: "sib1.coreset0_index", Owner: OwnerLocal,
		Why: "PDCCH-ConfigCommon controlResourceSetZero (38.331); not an NRM attribute"},
	{Name: "sib1.search_space0", Owner: OwnerLocal,
		Why: "PDCCH-ConfigCommon searchSpaceZero (38.331); not an NRM attribute"},
	{Name: "sib1.sib1_search_space", Owner: OwnerLocal,
		Why: "PDCCH-ConfigCommon searchSpaceSIB1 (38.331); not an NRM attribute"},
	{Name: "sib1.other_si_search_space", Owner: OwnerLocal,
		Why: "PDCCH-ConfigCommon searchSpaceOtherSystemInformation (38.331); not an NRM attribute"},
	{Name: "sib1.paging_search_space", Owner: OwnerLocal,
		Why: "PDCCH-ConfigCommon pagingSearchSpace (38.331); not an NRM attribute"},
	{Name: "sib1.ra_search_space", Owner: OwnerLocal,
		Why: "PDCCH-ConfigCommon ra-SearchSpace (38.331); not an NRM attribute"},
	{Name: "sib1.searchspace_al4_candidates", Owner: OwnerLocal,
		Why: "SearchSpace nrofCandidates (38.331); also the gNB's PDCCH allocator, so one value with two consumers"},
	{Name: "sib1.searchspace_monitoring_symbols", Owner: OwnerLocal,
		Why: "SearchSpace monitoringSymbolsWithinSlot (38.331), which follows the CORESET duration; not an NRM attribute"},
	{Name: "sib1.searchspace_monitoring_slot_periodicity", Owner: OwnerLocal,
		Why: "SearchSpace monitoringSlotPeriodicityAndOffset (38.331); not an NRM attribute"},
	{Name: "sib1.searchspace_monitoring_slot_offset", Owner: OwnerLocal,
		Why: "SearchSpace monitoringSlotPeriodicityAndOffset offset (38.331); not an NRM attribute"},

	// Broadcast control and paging.
	{Name: "sib1.bcch_modification_period_coeff", Owner: OwnerLocal,
		Why: "BCCH-Config (38.331); not an NRM attribute"},
	{Name: "sib1.default_paging_cycle", Owner: OwnerLocal,
		Why: "PCCH-Config defaultPagingCycle (38.331), 'used to derive T in TS 38.304'; not an NRM attribute"},
	{Name: "sib1.paging_n_and_frame_offset_branch", Owner: OwnerLocal,
		Why: "PCCH-Config nAndPagingFrameOffset (38.331), parameter N of TS 38.304; not an NRM attribute"},
	{Name: "sib1.paging_frame_offset", Owner: OwnerLocal,
		Why: "PCCH-Config nAndPagingFrameOffset offset (38.331), PF_offset of TS 38.304; not an NRM attribute"},
	{Name: "sib1.paging_ns", Owner: OwnerLocal,
		Why: "PCCH-Config ns (38.331), paging occasions per paging frame; not an NRM attribute"},
	{Name: "sib1.first_pdcch_monitoring_occasion_of_po", Owner: OwnerLocal,
		Why: "PCCH-Config firstPDCCH-MonitoringOccasionOfPO (38.331); not an NRM attribute"},

	// Time-domain resource allocation.
	{Name: "sib1.pdsch_time_domain_allocations", Owner: OwnerLocal,
		Why: "PDSCH-TimeDomainResourceAllocationList (38.331); not an NRM attribute"},
	{Name: "sib1.pusch_time_domain_allocations", Owner: OwnerLocal,
		Why: "PUSCH-TimeDomainResourceAllocationList (38.331) with each row's k2; the scheduler selects rows from this same list, so one list with two consumers; not an NRM attribute"},

	// Random access. TS 38.331 carries these in RACH-ConfigCommon,
	// which the NRM does not surface as cell attributes.
	{Name: "sib1.prach_configuration_index", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric prach-ConfigurationIndex (38.331); not an NRM attribute"},
	{Name: "sib1.zero_correlation_zone_config", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric zeroCorrelationZoneConfig (38.331); not an NRM attribute"},
	{Name: "sib1.prach_root_sequence_index_l139", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon prach-RootSequenceIndex l139 (38.331); not an NRM attribute"},
	{Name: "sib1.preamble_received_target_power", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric preambleReceivedTargetPower (38.331); not an NRM attribute"},
	{Name: "sib1.rsrp_threshold_ssb", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon rsrp-ThresholdSSB (38.331); not an NRM attribute"},
	{Name: "sib1.msg1_fdm", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric msg1-FDM (38.331); not an NRM attribute"},
	{Name: "sib1.msg1_frequency_start", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric msg1-FrequencyStart (38.331); not an NRM attribute"},
	{Name: "sib1.restricted_set_config", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon restrictedSetConfig (38.331); not an NRM attribute"},
	{Name: "sib1.preamble_trans_max", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric preambleTransMax (38.331); not an NRM attribute"},
	{Name: "sib1.power_ramping_step", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric powerRampingStep (38.331); not an NRM attribute"},
	{Name: "sib1.ra_response_window", Owner: OwnerLocal,
		Why: "RACH-ConfigGeneric ra-ResponseWindow (38.331); also the gNB's RAR deadline, so one value with two consumers"},
	{Name: "sib1.ra_contention_resolution_timer", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon ra-ContentionResolutionTimer (38.331); also the gNB's Temporary C-RNTI lifetime"},
	{Name: "sib1.ssb_per_rach_occasion", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon ssb-perRACH-OccasionAndCB-PreamblesPerSSB (38.331); not an NRM attribute"},
	{Name: "sib1.cb_preambles_per_ssb", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon cb-PreamblesPerSSB (38.331); not an NRM attribute"},
	{Name: "sib1.total_number_of_ra_preambles", Owner: OwnerLocal,
		Why: "RACH-ConfigCommon totalNumberOfRA-Preambles (38.331), OPTIONAL; not an NRM attribute"},

	// Uplink power and PUCCH-common.
	{Name: "sib1.p_max", Owner: OwnerLocal,
		Why: "FrequencyInfoUL-SIB p-Max (38.331), the UE's transmit ceiling; not an NRM attribute"},
	{Name: "sib1.p0_nominal_with_grant", Owner: OwnerLocal,
		Why: "PUSCH-ConfigCommon p0-NominalWithGrant (38.331); not an NRM attribute"},
	{Name: "sib1.pucch_p0_nominal", Owner: OwnerLocal,
		Why: "PUCCH-ConfigCommon p0-nominal (38.331), a different IE on a different channel from p0-NominalWithGrant"},
	{Name: "sib1.msg3_delta_preamble", Owner: OwnerLocal,
		Why: "PUSCH-ConfigCommon msg3-DeltaPreamble (38.331); not an NRM attribute"},
	{Name: "sib1.pucch_resource_common", Owner: OwnerLocal,
		Why: "PUCCH-ConfigCommon pucch-ResourceCommon (38.331), the 38.213 Table 9.2.1-1 row; also the scheduler's"},
	{Name: "sib1.pucch_group_hopping", Owner: OwnerLocal,
		Why: "PUCCH-ConfigCommon pucch-GroupHopping (38.331); also the PHY's base sequence"},
	{Name: "sib1.pucch_hopping_id", Owner: OwnerLocal,
		Why: "PUCCH-ConfigCommon hoppingId (38.331); also the PHY's"},

	// UE timers the cell broadcasts.
	{Name: "sib1.t300", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.t301", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.t310", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.n310", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.t311", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.n311", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.t319", Owner: OwnerLocal, Why: "UE-TimersAndConstants (38.331)"},
	{Name: "sib1.time_alignment_timer", Owner: OwnerLocal,
		Why: "TimeAlignmentTimer (38.331), timeAlignmentTimerCommon; not an NRM attribute"},

	// Frame structure. The NRM has no TDD pattern attribute; the UE
	// learns it from SIB1 and the PHY from CONFIG.request.
	{Name: "sib1.tdd_dl_ul_transmission_periodicity", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_nrof_downlink_slots", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_nrof_downlink_symbols", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_nrof_uplink_slots", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_nrof_uplink_symbols", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_dl_ul_transmission_periodicity_v1530", Owner: OwnerLocal,
		Why: "TDD-UL-DL-Pattern dl-UL-TransmissionPeriodicity-v1530 (38.331), the Rel-15 addition carrying ms3/ms4; not an NRM attribute"},
	{Name: "sib1.tdd_pattern2_present", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 is OPTIONAL (38.331); whether a cell needs a second pattern is its DL/UL split, not a constant"},
	{Name: "sib1.tdd_pattern2_dl_ul_transmission_periodicity", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_pattern2_dl_ul_transmission_periodicity_v1530", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 dl-UL-TransmissionPeriodicity-v1530 (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_pattern2_nrof_downlink_slots", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_pattern2_nrof_downlink_symbols", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_pattern2_nrof_uplink_slots", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 (38.331); not an NRM attribute"},
	{Name: "sib1.tdd_pattern2_nrof_uplink_symbols", Owner: OwnerLocal,
		Why: "TDD-UL-DL-ConfigCommon pattern2 (38.331); not an NRM attribute"},

	// ---- Other system information: SIB2/3/4/19 ------------------
	// These were in NO audit until 2026-08-26 and had never been
	// looked at. The NRM models cell identity, frequencies, bandwidth
	// and SSB; it models nothing of cell reselection, and nothing at
	// all of NTN, so every one of them is the local file's.
	{Name: "other_si.sib2_q_hyst", Owner: OwnerLocal,
		Why: "SIB2 CellReselectionInfoCommon q-Hyst (38.331); not an NRM attribute"},
	{Name: "other_si.sib2_thresh_serving_low_p", Owner: OwnerLocal,
		Why: "SIB2 CellReselectionServingFreqInfo threshServingLowP (38.331); not an NRM attribute"},
	{Name: "other_si.sib2_cell_reselection_priority", Owner: OwnerLocal,
		Why: "SIB2 cellReselectionPriority (38.331), 'Value 0 means lowest priority'; not an NRM attribute"},
	{Name: "other_si.sib2_q_rx_lev_min", Owner: OwnerLocal,
		Why: "SIB2 IntraFreqCellReselectionInfo q-RxLevMin (38.331); a different parameter from SIB1's, and not an NRM attribute"},
	{Name: "other_si.sib2_s_intra_search_p", Owner: OwnerLocal,
		Why: "SIB2 s-IntraSearchP (38.331); not an NRM attribute"},
	{Name: "other_si.sib2_t_reselection_nr", Owner: OwnerLocal,
		Why: "SIB2 t-ReselectionNR (38.331); not an NRM attribute"},
	{Name: "other_si.sib3_intra_freq_neighbours", Owner: OwnerLocal,
		Why: "SIB3 intraFreqNeighCellList (38.331); the NRM models neighbour RELATIONS for handover, not the broadcast reselection list"},
	{Name: "other_si.sib4_inter_freq_carriers", Owner: OwnerLocal,
		Why: "SIB4 interFreqCarrierFreqList (38.331); not an NRM attribute"},
	{Name: "other_si.sib2_derive_ssb_index_from_cell", Owner: OwnerLocal,
		Why: "SIB2 IntraFreqCellReselectionInfo deriveSSB-IndexFromCell (38.331); not an NRM attribute"},
	{Name: "other_si.sib2_speed_state_reselection", Owner: OwnerLocal,
		Why: "SIB2 speedStateReselectionPars (38.331): MobilityStateParameters and q-HystSF; not an NRM attribute"},
	{Name: "other_si.sib3_intra_freq_excluded_cells", Owner: OwnerLocal,
		Why: "SIB3 intraFreqExcludedCellList (38.331); not an NRM attribute"},
	{Name: "other_si.sib5_eutra_carriers", Owner: OwnerLocal,
		Why: "SIB5 carrierFreqListEUTRA (38.331); the NRM models no E-UTRA reselection carriers on the NRCellDU"},
	{Name: "other_si.sib5_t_reselection_eutra", Owner: OwnerLocal,
		Why: "SIB5 t-ReselectionEUTRA (38.331); not an NRM attribute"},
	{Name: "other_si.sib5_t_reselection_eutra_sf", Owner: OwnerLocal,
		Why: "SIB5 t-ReselectionEUTRA-SF (38.331); not an NRM attribute"},
	{Name: "other_si.sib19_epoch_sfn", Owner: OwnerLocal,
		Why: "SIB19 epochTime-r17 (38.331); the NRM models no NTN ephemeris"},
	{Name: "other_si.sib19_epoch_subframe", Owner: OwnerLocal,
		Why: "SIB19 epochTime-r17 (38.331); the NRM models no NTN ephemeris"},
	{Name: "other_si.sib19_ul_sync_validity_duration", Owner: OwnerLocal,
		Why: "SIB19 ntn-UlSyncValidityDuration-r17 (38.331); the NRM models no NTN ephemeris"},
	{Name: "other_si.sib19_cell_specific_koffset", Owner: OwnerLocal,
		Why: "SIB19 cellSpecificKoffset-r17 (38.331), in slots at 15 kHz; the NRM models no NTN ephemeris"},
	{Name: "other_si.sib19_kmac", Owner: OwnerLocal,
		Why: "SIB19 kmac-r17 (38.331), in slots at 15 kHz, when downlink and uplink frame timing are not aligned at the gNB"},
	{Name: "other_si.sib19_position_x", Owner: OwnerLocal,
		Why: "SIB19 positionX-r17 (38.331), step 1.3 m; a satellite's position is the operator's and nobody else's"},
	{Name: "other_si.sib19_position_y", Owner: OwnerLocal,
		Why: "SIB19 positionY-r17 (38.331), step 1.3 m; a satellite's position is the operator's and nobody else's"},
	{Name: "other_si.sib19_position_z", Owner: OwnerLocal,
		Why: "SIB19 positionZ-r17 (38.331), step 1.3 m; a satellite's position is the operator's and nobody else's"},
	{Name: "other_si.sib19_velocity_x", Owner: OwnerLocal,
		Why: "SIB19 velocityVX-r17 (38.331), step 0.06 m/s; a satellite's velocity is the operator's and nobody else's"},
	{Name: "other_si.sib19_velocity_y", Owner: OwnerLocal,
		Why: "SIB19 velocityVY-r17 (38.331), step 0.06 m/s; a satellite's velocity is the operator's and nobody else's"},
	{Name: "other_si.sib19_velocity_z", Owner: OwnerLocal,
		Why: "SIB19 velocityVZ-r17 (38.331), step 0.06 m/s; a satellite's velocity is the operator's and nobody else's"},

	// SSB. ssbPeriodicity is the SMO's (above); which beams the site
	// radiates and at what power are not modelled.
	{Name: "sib1.ssb_positions_in_burst", Owner: OwnerLocal,
		Why: "ServingCellConfigCommonSIB ssb-PositionsInBurst inOneGroup (38.331); the NRM models ssbPeriodicity/ssbOffset/ssbDuration but not the beam bitmap"},
	{Name: "sib1.n_timing_advance_offset", Owner: OwnerLocal,
		Why: "ServingCellConfigCommonSIB n-TimingAdvanceOffset (38.331), N_TA,offset in Tc; the NRM does not model it"},
	{Name: "sib1.n_timing_advance_offset_signalled", Owner: OwnerLocal,
		Why: "whether SIB1 carries n-TimingAdvanceOffset; absent, the UE applies its default (38.331 field description)"},
	{Name: "sib1.ss_pbch_block_power", Owner: OwnerLocal,
		Why: "ServingCellConfigCommonSIB ss-PBCH-BlockPower (38.331), EPRE the UE assumes; NRSectorCarrier models configuredMaxTxPower, not this"},

	// Other system information.
	{Name: "sib1.si_window_length", Owner: OwnerLocal,
		Why: "SI-SchedulingInfo si-WindowLength (38.331), an ENUMERATED the operator picks from; not an NRM attribute"},
	{Name: "sib.other_si.sibs", Owner: OwnerLocal,
		Why: "SI-SchedulingInfo SIB-Mapping/SIB-Mapping-v1700 (local TS 38.331 v19.3.0 clause 6.3.2); not an NRCellDU attribute"},
	{Name: "sib.other_si.periodicity_rf", Owner: OwnerLocal,
		Why: "physical SI-message periodicity rf8..rf512 (local TS 38.331 v19.3.0 clause 6.3.2); not an NRCellDU attribute"},
	{Name: "sib.other_si.value_tags", Owner: OwnerLocal,
		Why: "SIB-TypeInfo valueTag (38.331), the operator's content version of each scheduled SIB; not an NRCellDU attribute"},
	{Name: "sib.other_si.area_scope", Owner: OwnerLocal,
		Why: "SIB-TypeInfo areaScope (38.331), whether the scheduled SIBs are area specific; not an NRCellDU attribute"},

	// ---- Derived: computed, never set ---------------------------
	// The values that stay in the builder. Each is fixed by a clause
	// or by another configured value, so there is nothing here for a
	// deployment to set and no second copy to disagree with.
	{Name: "common_search_space_coreset_id", Owner: OwnerDerived,
		Why: "SIB1 configures no commonControlResourceSet, so CORESET#0 is the only one a common search space can name; 38.331 SearchSpace controlResourceSetId: 'Value 0 identifies the common CORESET#0 configured in MIB and in ServingCellConfigCommon'"},
	{Name: "common_search_space_list", Owner: OwnerDerived,
		Why: "the list is the set of search-space ids SIB1 already names for SIB1/other-SI/paging/RA; 38.331 PDCCH-ConfigCommon: 'A list of additional common search spaces. If the network configures this field, it uses the SearchSpaceIds other than 0'"},
	{Name: "first_pdcch_monitoring_occasion_of_po_branch", Owner: OwnerDerived,
		Why: "38.331 names each firstPDCCH-MonitoringOccasionOfPO alternative for the (SCS, N) pairs it serves, so the arm follows subcarrier_spacing and paging_n_and_frame_offset_branch"},
	{Name: "msg1_subcarrier_spacing", Owner: OwnerDerived,
		Why: "the PRACH is transmitted on this cell's numerology, so it follows subcarrier_spacing"},
	{Name: "si_broadcast_status", Owner: OwnerDerived,
		Why: "the DU broadcasts every SI message it schedules, so 38.331's 'Indicates if the SI message is being broadcasted or not' is answered by the schedule itself"},
	{Name: "si_broadcast_status_r17", Owner: OwnerDerived,
		Why: "the Rel-17 field of the same name and the same clause: the DU broadcasts every SI message it schedules"},
	{Name: "si_window_position_r17", Owner: OwnerDerived,
		Why: "local TS 38.331 v19.3.0 clause 5.2.2.3.2 uses one-based list order for Rel-15 and explicit si-WindowPosition for Rel-17; the DU derives non-overlapping positions from the actual encoded lists"},
	{Name: "si_window_length_slots", Owner: OwnerDerived,
		Why: "physical w derived from the configured si-WindowLength ENUMERATED by local TS 38.331 v19.3.0 clause 6.3.2"},
	{Name: "si_slots_per_frame", Owner: OwnerDerived,
		Why: "physical N is the resolved cell slots-per-radio-frame used by the local TS 38.331 v19.3.0 clause 5.2.2.3.2 formula"},
	{Name: "si_periodicity_enum", Owner: OwnerDerived,
		Why: "ASN.1 si-Periodicity index is encoded from configured physical periodicity_rf at the SIB1 codec boundary"},
}
