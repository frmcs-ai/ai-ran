// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

// Sections of the O-CU configuration the SMO manages over O1 as vendor
// augmentation containers (o1scope.go). Their field comments are the
// leaf descriptions of vendor-mmt-ocu-extension.yang.

// RRCProcedureTimers are the guard timers the O-CU-CP RRC layer runs
// on its own procedures (TS 38.331 clause 7.1 names the UE-side timers;
// the network-side supervision durations are operator policy). YANG has
// no duration type, so every value is a millisecond count.
type RRCProcedureTimers struct {
	// T300GuardMs bounds the wait for RRCSetupComplete after RRCSetup.
	T300GuardMs uint32 `yaml:"t300_guard_ms"`
	// T301GuardMs bounds the wait for RRCReestablishmentComplete.
	T301GuardMs uint32 `yaml:"t301_guard_ms"`
	// T304GuardMs bounds the wait for RRCReconfigurationComplete after a handover command.
	T304GuardMs uint32 `yaml:"t304_guard_ms"`
	// T319GuardMs bounds the wait for RRCResumeComplete after RRCResume.
	T319GuardMs uint32 `yaml:"t319_guard_ms"`
}

// NGSetupPolicy is the content of the NG Setup Request (TS 38.413 clause
// 9.2.6.1) that TS 28.541 does not model: the supported tracking areas
// with their broadcast PLMN and slice support, and the default paging
// DRX. The Global RAN Node ID and the RAN node name are the
// GNBCUCPFunction attributes gNBId, gNBIdLength, pLMNId and gNBCUName.
type NGSetupPolicy struct {
	// PagingDRX is the DefaultPagingDRX IE (TS 38.413 clause 9.3.1.90).
	PagingDRX string `yaml:"paging_drx" o1enum:"v32,v64,v128,v256"`
	// TAs is the Supported TA List (TS 38.413 clause 9.3.4.13), one entry per tracking area code; at least one.
	TAs []TAConfig `yaml:"tas"`
}

// TAConfig is one Supported TA Item of the NG Setup Request.
type TAConfig struct {
	// PLMN is the broadcast PLMN identity as 5 or 6 decimal digits (TS 23.003 clause 2.2).
	PLMN string `yaml:"plmn"`
	// TAC is the 3-octet Tracking Area Code as six hexadecimal digits.
	TAC string `yaml:"tac"`
	// Slices is the TAI Slice Support List of the PLMN (TS 38.413 clause 9.3.1.24); at least one S-NSSAI.
	Slices []SliceConfig `yaml:"slices"`
}

// SliceConfig is one S-NSSAI (TS 23.003 clause 28.4.2).
type SliceConfig struct {
	// SST is the Slice/Service Type, non-zero.
	SST uint8 `yaml:"sst"`
	// SD is the Slice Differentiator as xx:xx:xx, the form of the TS 28.541 pLMNInfoList sd; absent for an SD-less slice. FF:FF:FF is the reserved "no SD" value and is not accepted.
	SD *string `yaml:"sd" optional:"true"`
}

// MobilityPolicyConfig is the RAN procedure policy of the O-CU-CP. Applied
// on commit: the next conditional handover preparation and the next
// RRC_INACTIVE suspension use the committed values.
type MobilityPolicyConfig struct {
	// CHOCandidateTTLMs is the retention of a prepared conditional-handover candidate before the O-CU-CP releases it (TS 38.331 conditional reconfiguration; the guard duration is local policy), in milliseconds, non-zero.
	CHOCandidateTTLMs uint32 `yaml:"cho_candidate_ttl_ms"`
	// RANPagingCycle is the ran-PagingCycle placed in SuspendConfig when a UE is moved to RRC_INACTIVE (TS 38.331 SuspendConfig, PagingCycle).
	RANPagingCycle string `yaml:"ran_paging_cycle" o1enum:"rf32,rf64,rf128,rf256"`
	// CHOTriggerEvent is the execution condition the conditional reconfiguration names for its candidates (TS 38.331 CondTriggerConfig-r16 condEventId): none (no condExecutionCond, the candidates alone), condEventD1 (distance from two reference locations, TS 38.331 5.5.4.15) or condEventT1 (a time window, 5.5.4.16) - the triggers of a non-terrestrial cell.
	CHOTriggerEvent string `yaml:"cho_trigger_event" o1enum:"none,condEventD1,condEventT1"`
	// CHOTriggerSSBARFCN is the absoluteFrequencySSB (ARFCN-ValueNR, 0..3279165) of the MeasObjectNR the execution condition's measId binds; the measId is what condExecutionCond names.
	CHOTriggerSSBARFCN uint32 `yaml:"cho_trigger_ssb_arfcn"`
	// CHOD1DistanceThresh1 / 2 are condEventD1 distanceThreshFromReference1 / 2 (TS 38.331 6.3.2: "Each step represents 50m", 0..65525), from referenceLocation1 (the serving cell's) and referenceLocation2 (the candidate's).
	CHOD1DistanceThresh1 uint32 `yaml:"cho_d1_distance_thresh_1"`
	CHOD1DistanceThresh2 uint32 `yaml:"cho_d1_distance_thresh_2"`
	// CHOD1ReferenceLocation1 / 2 are condEventD1 referenceLocation1 / 2 as hexadecimal octets: TS 38.331 ReferenceLocation-r17, "The value of the field is same as Ellipsoid-Point defined in TS37.355" (the O-CU carries the octets as given).
	CHOD1ReferenceLocation1 string `yaml:"cho_d1_reference_location_1"`
	CHOD1ReferenceLocation2 string `yaml:"cho_d1_reference_location_2"`
	// CHOD1HysteresisLocation is condEventD1 hysteresisLocation (HysteresisLocation-r17, 0..32768).
	CHOD1HysteresisLocation uint32 `yaml:"cho_d1_hysteresis_location"`
	// CHOD1TimeToTrigger is condEventD1 timeToTrigger as the TimeToTrigger enumeration index (0..15: ms0, ms40, ms64, ms80, ms100, ms128, ms160, ms256, ms320, ms480, ms512, ms640, ms1024, ms1280, ms2560, ms5120).
	CHOD1TimeToTrigger uint32 `yaml:"cho_d1_time_to_trigger"`
	// CHOT1Threshold is condEventT1 t1-Threshold (TS 38.331 6.3.2: "the number of UTC seconds in 10 ms units since 00:00:00 on Gregorian calendar date 1 January, 1900", 0..549755813887).
	CHOT1Threshold uint64 `yaml:"cho_t1_threshold"`
	// CHOT1Duration is condEventT1 duration (TS 38.331 6.3.2: "Each step represents 100ms", 1..6000).
	CHOT1Duration uint32 `yaml:"cho_t1_duration"`
}

// E1SetupPolicy is the content of the gNB-CU-UP E1 Setup Request
// (TS 37.483 clause 9.2.1.4) that TS 28.541 does not model. The
// gNB-CU-UP ID is the GNBCUUPFunction attribute gNBCUUPId.
type E1SetupPolicy struct {
	// GNBCUUPName is the gNB-CU-UP Name IE; empty omits the optional IE.
	GNBCUUPName string `yaml:"gnb_cuup_name" optional:"true"`
	// CNSupport is the CN Support IE (TS 37.483 clause 9.3.1.6): epc, 5gc or both.
	CNSupport string `yaml:"cn_support" o1enum:"epc,5gc,both"`
}

// UserPlanePolicyConfig is the capacity and verification policy of the
// O-CU-UP.
type UserPlanePolicyConfig struct {
	// MaxActiveUEs is the number of UE contexts the user-plane data path allocates at start, non-zero. Takes effect at the next process start: the allocation is made once when the data path initializes.
	MaxActiveUEs uint32 `yaml:"max_active_ues"`
	// CounterCheckIntervalS is the period of the gNB-CU-UP Counter Check procedure (TS 37.483 clause 8.3.4) reporting live PDCP COUNTs per bearer to the O-CU-CP, in seconds, non-zero. Applied on commit: the next period uses the committed value.
	CounterCheckIntervalS uint32 `yaml:"counter_check_interval_s"`
}
