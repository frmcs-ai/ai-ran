// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// SchedulerRadioConfig is the local part of the resolved radio profile used
// by the OAI/nFAPI scheduler adapter. It contains only deployment choices
// which have no existing RRC, SIB1, access-policy, or resolved-cell owner.
//
// Every zero-capable value is pointer-backed. The remaining gnb_radio_cfg
// members are projected from their existing owners in internal/sib so a
// deployment cannot configure two different answers to one radio fact.
type SchedulerRadioConfig struct {
	Msg4PUCCHCCEIndex          *uint8 `yaml:"msg4_pucch_cce_index"`
	Msg4PUCCHResourceIndicator *uint8 `yaml:"msg4_pucch_resource_indicator"`
	Msg4MCS                    *uint8 `yaml:"msg4_mcs"`
	Msg4TPC                    *uint8 `yaml:"msg4_tpc"`
	Msg4TimeDomainAssignment   *uint8 `yaml:"msg4_time_domain_assignment"`

	CommonPDCCHAggregationLevel     *uint8 `yaml:"common_pdcch_aggregation_level"`
	CommonPDCCHFirstCCEIndex        *uint8 `yaml:"common_pdcch_first_cce_index"`
	CommonPDCCHPowerControlOffsetSS *uint8 `yaml:"common_pdcch_power_control_offset_ss"`
	CommonDCIPayloadBits            *uint8 `yaml:"common_dci_payload_bits"`

	SIB1RBStart                  *uint16 `yaml:"sib1_rb_start"`
	SIB1MinRBSize                *uint16 `yaml:"sib1_min_rb_size"`
	SIB1MCS                      *uint8  `yaml:"sib1_mcs"`
	SIB1TimeDomainAssignment     *uint8  `yaml:"sib1_time_domain_assignment"`
	SIB1PDSCHDMRSSymbPos         *uint16 `yaml:"sib1_pdsch_dmrs_symb_pos"`
	SIB1PDSCHNumDMRSCDMGroups    *uint8  `yaml:"sib1_pdsch_num_dmrs_cdm_groups"`
	DLDataRBStart                *uint16 `yaml:"dl_data_rb_start"`
	DLDataTimeDomainAssignment   *uint8  `yaml:"dl_data_time_domain_assignment"`
	DLDataDMRSSymbPos            *uint16 `yaml:"dl_data_dmrs_symb_pos"`
	DLDataTPC                    *uint8  `yaml:"dl_data_tpc"`
	DLDataPUCCHResourceIndicator *uint8  `yaml:"dl_data_pucch_resource_indicator"`
	DLDataNumDMRSCDMGroups       *uint8  `yaml:"dl_data_num_dmrs_cdm_groups"`
	DLDataXOverhead              *uint8  `yaml:"dl_data_x_overhead"`

	RARRBStart              *uint16 `yaml:"rar_rb_start"`
	RARRBStep               *uint16 `yaml:"rar_rb_step"`
	RARMaxRBSize            *uint16 `yaml:"rar_max_rb_size"`
	RARMCS                  *uint8  `yaml:"rar_mcs"`
	RARTimeDomainAssignment *uint8  `yaml:"rar_time_domain_assignment"`
	RARTBScaling            *uint8  `yaml:"rar_tb_scaling"`

	ULDataRBStart          *uint16 `yaml:"ul_data_rb_start"`
	ULDataDMRSSymbPos      *uint16 `yaml:"ul_data_dmrs_symb_pos"`
	ULDataNumDMRSCDMGroups *uint8  `yaml:"ul_data_num_dmrs_cdm_groups"`
	ULTransformPrecoding   *uint8  `yaml:"ul_transform_precoding"`
	ULDataXOverhead        *uint8  `yaml:"ul_data_x_overhead"`
	Msg3FrequencyHopping   *uint8  `yaml:"msg3_frequency_hopping"`
	Msg3CSIRequest         *uint8  `yaml:"msg3_csi_request"`

	PUCCHCSIFreqHop      *uint8  `yaml:"pucch_csi_freq_hop"`
	PUCCHCSISecondHopPRB *uint16 `yaml:"pucch_csi_second_hop_prb" optional:"true"`

	SRSBandwidthIndex *uint8  `yaml:"srs_bandwidth_index"`
	SRSBandwidthSize  *uint16 `yaml:"srs_bandwidth_size"`
	SRSBandwidthStart *uint16 `yaml:"srs_bandwidth_start"`
	SRSSequenceNumber *uint8  `yaml:"srs_sequence_number"`
	SRSReportType     *uint8  `yaml:"srs_report_type"`
	SRSReportPRGSize  *uint16 `yaml:"srs_report_prg_size"`
}

// SchedulerRadioPolicy is the explicit local projection merged with RRC,
// SIB1, access, and resolved-cell facts by sib.RadioResourcesToUEConfig.
type SchedulerRadioPolicy map[string]int64

// ValidatePresence guards callers that retain or construct the flattened
// policy independently of SchedulerRadioConfig.ToPolicy. It also rejects
// unknown keys so a misspelt local choice cannot appear configured while
// reaching no C field.
func (p SchedulerRadioPolicy) ValidatePresence() error {
	t := reflect.TypeOf(SchedulerRadioConfig{})
	known := make(map[string]reflect.StructField, t.NumField())
	var problems []error
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		key := strings.ReplaceAll(field.Tag.Get("yaml"), "_", "-")
		known[key] = field
		if field.Tag.Get("optional") != "true" {
			if _, ok := p[key]; !ok {
				problems = append(problems, fmt.Errorf("%s is required", key))
			}
		}
	}
	hop, hopPresent := p["pucch-csi-freq-hop"]
	_, secondPresent := p["pucch-csi-second-hop-prb"]
	if hopPresent && hop == 1 && !secondPresent {
		problems = append(problems,
			fmt.Errorf("pucch-csi-second-hop-prb is required when hopping is enabled"))
	}
	if hopPresent && hop == 0 && secondPresent {
		problems = append(problems,
			fmt.Errorf("pucch-csi-second-hop-prb must be absent when hopping is disabled"))
	}
	for key := range p {
		if _, ok := known[key]; !ok {
			problems = append(problems, fmt.Errorf("%s is not a scheduler-radio policy key", key))
		}
	}
	return errors.Join(problems...)
}

func (c SchedulerRadioConfig) missing() []string {
	v := reflect.ValueOf(c)
	t := v.Type()
	var missing []string
	for i := 0; i < t.NumField(); i++ {
		if t.Field(i).Tag.Get("optional") == "true" {
			continue
		}
		if v.Field(i).IsNil() {
			missing = append(missing, t.Field(i).Tag.Get("yaml"))
		}
	}
	if c.PUCCHCSIFreqHop != nil && *c.PUCCHCSIFreqHop == 1 &&
		c.PUCCHCSISecondHopPRB == nil {
		missing = append(missing, "pucch_csi_second_hop_prb")
	}
	return missing
}

func xOverheadValid(v uint8) bool { return oneOf(v, 0, 6, 12, 18) }

func oneOf(v uint8, values ...uint8) bool {
	for _, candidate := range values {
		if v == candidate {
			return true
		}
	}
	return false
}

// Validate rejects an incomplete or out-of-range local policy. Relationships
// involving RRC/SIB1 or the resolved cell are checked by the final projection,
// where both sides of those relationships are available.
func (c SchedulerRadioConfig) Validate() error {
	var problems []error
	require := func(ok bool, format string, args ...any) {
		if !ok {
			problems = append(problems, fmt.Errorf(format, args...))
		}
	}
	if missing := c.missing(); len(missing) > 0 {
		problems = append(problems, fmt.Errorf(
			"missing required fields: %s", strings.Join(missing, ", ")))
	}
	if c.Msg4PUCCHResourceIndicator != nil {
		require(*c.Msg4PUCCHResourceIndicator <= 7,
			"msg4_pucch_resource_indicator must be in 0..7")
	}
	if c.Msg4MCS != nil {
		require(*c.Msg4MCS <= 28, "msg4_mcs must be in 0..28")
	}
	if c.Msg4TPC != nil {
		require(*c.Msg4TPC <= 3, "msg4_tpc must be in 0..3")
	}
	if c.Msg4TimeDomainAssignment != nil {
		require(*c.Msg4TimeDomainAssignment <= 15,
			"msg4_time_domain_assignment must be in 0..15")
	}
	if c.CommonPDCCHAggregationLevel != nil {
		require(oneOf(*c.CommonPDCCHAggregationLevel, 1, 2, 4, 8, 16),
			"common_pdcch_aggregation_level must be one of 1,2,4,8,16")
	}
	if c.CommonPDCCHAggregationLevel != nil && c.CommonPDCCHFirstCCEIndex != nil {
		require(uint16(*c.CommonPDCCHFirstCCEIndex)+
			uint16(*c.CommonPDCCHAggregationLevel) <= 255,
			"common_pdcch_first_cce_index plus aggregation level must not exceed 255")
	}
	if c.CommonPDCCHPowerControlOffsetSS != nil {
		require(*c.CommonPDCCHPowerControlOffsetSS <= 3,
			"common_pdcch_power_control_offset_ss must be in 0..3")
	}
	if c.CommonDCIPayloadBits != nil {
		require(*c.CommonDCIPayloadBits >= 1 && *c.CommonDCIPayloadBits <= 64,
			"common_dci_payload_bits must be in 1..64")
	}
	if c.SIB1RBStart != nil && c.SIB1MinRBSize != nil {
		require(*c.SIB1MinRBSize >= 1 &&
			uint32(*c.SIB1RBStart)+uint32(*c.SIB1MinRBSize) <= 275,
			"sib1 RB range must be non-empty and end at or before RB 275")
	}
	for _, assignment := range []struct {
		name string
		v    *uint8
	}{
		{"sib1_time_domain_assignment", c.SIB1TimeDomainAssignment},
		{"dl_data_time_domain_assignment", c.DLDataTimeDomainAssignment},
		{"rar_time_domain_assignment", c.RARTimeDomainAssignment},
	} {
		if assignment.v != nil {
			require(*assignment.v <= 15, "%s must be in 0..15", assignment.name)
		}
	}
	for _, mcs := range []struct {
		name string
		v    *uint8
	}{
		{"sib1_mcs", c.SIB1MCS}, {"rar_mcs", c.RARMCS},
	} {
		if mcs.v != nil {
			require(*mcs.v <= 28, "%s must be in 0..28", mcs.name)
		}
	}
	for _, dmrs := range []struct {
		name string
		v    *uint16
	}{
		{"sib1_pdsch_dmrs_symb_pos", c.SIB1PDSCHDMRSSymbPos},
		{"dl_data_dmrs_symb_pos", c.DLDataDMRSSymbPos},
		{"ul_data_dmrs_symb_pos", c.ULDataDMRSSymbPos},
	} {
		if dmrs.v != nil {
			require(*dmrs.v != 0 && (*dmrs.v&^uint16(0x3fff)) == 0,
				"%s must be a non-empty 14-bit mask", dmrs.name)
		}
	}
	for _, groups := range []struct {
		name string
		v    *uint8
	}{
		{"sib1_pdsch_num_dmrs_cdm_groups", c.SIB1PDSCHNumDMRSCDMGroups},
		{"dl_data_num_dmrs_cdm_groups", c.DLDataNumDMRSCDMGroups},
		{"ul_data_num_dmrs_cdm_groups", c.ULDataNumDMRSCDMGroups},
	} {
		if groups.v != nil {
			require(*groups.v >= 1 && *groups.v <= 3,
				"%s must be in 1..3", groups.name)
		}
	}
	if c.DLDataRBStart != nil {
		require(*c.DLDataRBStart < 275, "dl_data_rb_start must be in 0..274")
	}
	if c.DLDataTPC != nil {
		require(*c.DLDataTPC <= 3, "dl_data_tpc must be in 0..3")
	}
	if c.DLDataPUCCHResourceIndicator != nil {
		require(*c.DLDataPUCCHResourceIndicator <= 7,
			"dl_data_pucch_resource_indicator must be in 0..7")
	}
	// What the scheduler sizes blocks with is what the UE applies: the
	// RRCSetup signals this value in PDSCH-ServingCellConfig xOverhead
	// (ENUMERATED {xOh6, xOh12, xOh18}), and leaves it absent for 0 (TS
	// 38.331: "If the field is absent, the UE applies value xOh0").
	if c.DLDataXOverhead != nil {
		require(xOverheadValid(*c.DLDataXOverhead),
			"dl_data_x_overhead must be one of 0,6,12,18 (xOh0 absent, xOh6, xOh12, xOh18; TS 38.331)")
	}
	if c.RARRBStart != nil && c.RARRBStep != nil && c.RARMaxRBSize != nil {
		require(*c.RARRBStep >= 1 && *c.RARRBStep <= 275 &&
			uint32(*c.RARRBStart)+uint32(*c.RARRBStep) <= 275 &&
			*c.RARMaxRBSize >= *c.RARRBStep && *c.RARMaxRBSize <= 275,
			"RAR RB start/step/max must fit 275 RB with step >=1 and max >= step")
	}
	if c.RARTBScaling != nil {
		require(*c.RARTBScaling <= 2, "rar_tb_scaling must be in 0..2")
	}
	if c.ULDataRBStart != nil {
		require(*c.ULDataRBStart < 275, "ul_data_rb_start must be in 0..274")
	}
	// msg3-transformPrecoder in the SCF encoding: 0 enabled (SIB1 signals
	// it), 1 disabled (absent: "If the field is absent, the UE disables the
	// transformer precoder", TS 38.331).
	if c.ULTransformPrecoding != nil {
		require(*c.ULTransformPrecoding <= 1,
			"ul_transform_precoding must be 0 (msg3-transformPrecoder enabled) or 1 (disabled) (SCF encoding)")
	}
	if c.Msg3FrequencyHopping != nil {
		require(*c.Msg3FrequencyHopping == 0,
			"msg3_frequency_hopping=1 is not implemented by the qualified OAI-PNF scheduler adapter")
	}
	// ... and in PUSCH-ServingCellConfig xOverhead for the uplink.
	if c.ULDataXOverhead != nil {
		require(xOverheadValid(*c.ULDataXOverhead),
			"ul_data_x_overhead must be one of 0,6,12,18 (xOh0 absent, xoh6, xoh12, xoh18; TS 38.331)")
	}
	for _, bit := range []struct {
		name string
		v    *uint8
	}{
		{"msg3_frequency_hopping", c.Msg3FrequencyHopping},
		{"msg3_csi_request", c.Msg3CSIRequest},
		{"pucch_csi_freq_hop", c.PUCCHCSIFreqHop},
	} {
		if bit.v != nil {
			require(*bit.v <= 1, "%s must be in 0..1", bit.name)
		}
	}
	if c.PUCCHCSIFreqHop != nil && *c.PUCCHCSIFreqHop == 0 {
		require(c.PUCCHCSISecondHopPRB == nil,
			"pucch_csi_second_hop_prb must be omitted when hopping is disabled; it is derived from rrc_dedicated.csi_prb")
	}
	if c.PUCCHCSISecondHopPRB != nil {
		require(*c.PUCCHCSISecondHopPRB < 275,
			"pucch_csi_second_hop_prb must be in 0..274")
	}
	if c.SRSBandwidthIndex != nil {
		require(*c.SRSBandwidthIndex <= 3,
			"srs_bandwidth_index must be in 0..3")
	}
	if c.SRSBandwidthSize != nil && c.SRSBandwidthStart != nil {
		require(*c.SRSBandwidthSize >= 1 &&
			uint32(*c.SRSBandwidthStart)+uint32(*c.SRSBandwidthSize) <= 275,
			"SRS bandwidth start/size must be non-empty and end at or before RB 275")
	}
	if c.SRSSequenceNumber != nil {
		require(*c.SRSSequenceNumber <= 1,
			"srs_sequence_number must be in 0..1")
	}
	if c.SRSReportPRGSize != nil {
		require(*c.SRSReportPRGSize >= 1 && *c.SRSReportPRGSize <= 275,
			"srs_report_prg_size must be in 1..275")
	}
	return errors.Join(problems...)
}

// ToPolicy proves presence before flattening zero-capable values into the C
// bridge's key/value form.
func (c SchedulerRadioConfig) ToPolicy() (SchedulerRadioPolicy, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	out := SchedulerRadioPolicy{}
	v := reflect.ValueOf(c)
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		field := v.Field(i)
		if field.IsNil() {
			continue
		}
		key := strings.ReplaceAll(t.Field(i).Tag.Get("yaml"), "_", "-")
		out[key] = int64(field.Elem().Uint())
	}
	return out, nil
}
