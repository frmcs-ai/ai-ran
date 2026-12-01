// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// RRC measurement configuration assembly (TS 38.331 §5.5). Builds a
// MeasConfig for event-A3-triggered inter-cell handover — the
// canonical mobility trigger: "neighbour becomes offset better than
// serving" (§5.5.4.4). The CU-CP attaches it to an RRCReconfiguration
// so the UE starts reporting neighbours the mobility logic can hand
// over to.
//
// Assembled from three linked lists (§5.5.2):
//   - MeasObjectNR      — what to measure (the NR SSB frequency).
//   - ReportConfigNR    — when/how to report (eventA3 + RSRP).
//   - MeasId            — binds one MeasObject to one ReportConfig.
//
// plus a QuantityConfig carrying the L3 filter coefficient.
//
// MeasObject and ReportConfig use the checked-in TS 38.331 inline
// CHOICE model and are encoded into the on-air UPER payload.
package rrc

import (
	"fmt"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// CHOTriggerEvent names the CondTriggerConfig-r16 condEventId a conditional
// handover's execution condition uses (TS 38.331 6.3.2).
type CHOTriggerEvent uint8

const (
	// CHOTriggerNone: no execution condition is sent with the candidates.
	CHOTriggerNone CHOTriggerEvent = iota
	// CHOTriggerD1: condEventD1 (TS 38.331 5.5.4.15), "Distance between UE
	// and referenceLocation1 is above threshold1 and distance between UE and
	// referenceLocation2 is below threshold2".
	CHOTriggerD1
	// CHOTriggerT1: condEventT1 (TS 38.331 5.5.4.16), "Time measured at UE
	// is within a duration from threshold".
	CHOTriggerT1
)

// CHOTriggerParams is the execution condition of a conditional handover as
// the mmtMobilityPolicy configures it: one CondTriggerConfig-r16 with
// condEventD1 or condEventT1, bound by a measId to a MeasObjectNR on the
// given SS/PBCH frequency. The units are the fields' own (TS 38.331 6.3.2):
// distances in steps of 50 m, the location hysteresis 0..32768, the T1
// threshold in 10 ms units of UTC since 1900, the duration in steps of
// 100 ms, timeToTrigger as the enumeration index.
type CHOTriggerParams struct {
	Event CHOTriggerEvent

	MeasObjectID   uint8 // 1..64
	ReportConfigID uint8 // 1..64
	MeasID         uint8 // 1..64
	SsbARFCN       int64 // absoluteFrequencySSB (ARFCN-ValueNR), 0..3279165

	// condEventD1-r17
	D1DistanceThresh1 int64  // distanceThreshFromReference1-r17, 0..65525
	D1DistanceThresh2 int64  // distanceThreshFromReference2-r17, 0..65525
	D1ReferenceLoc1   []byte // referenceLocation1-r17: the Ellipsoid-Point octets (TS 37.355)
	D1ReferenceLoc2   []byte // referenceLocation2-r17
	D1HysteresisLoc   int64  // hysteresisLocation-r17, 0..32768
	D1TimeToTrigger   int64  // timeToTrigger-r17, enumeration index 0..15

	// condEventT1-r17
	T1Threshold int64 // t1-Threshold-r17, 0..549755813887
	T1Duration  int64 // duration-r17, 1..6000
}

// Validate is the ASN.1 range of every field the event uses (TS 38.331 6.3.2
// CondTriggerConfig-r16).
func (p CHOTriggerParams) Validate() error {
	if p.Event == CHOTriggerNone {
		return nil
	}
	if p.MeasObjectID < 1 || p.MeasObjectID > 64 || p.ReportConfigID < 1 || p.ReportConfigID > 64 || p.MeasID < 1 || p.MeasID > 64 {
		return fmt.Errorf("CHO trigger: measurement object, report config and measurement IDs must be in [1,64]")
	}
	if p.SsbARFCN < 0 || p.SsbARFCN > 3279165 {
		return fmt.Errorf("CHO trigger: ssb ARFCN %d is outside [0,3279165]", p.SsbARFCN)
	}
	switch p.Event {
	case CHOTriggerD1:
		if p.D1DistanceThresh1 < 0 || p.D1DistanceThresh1 > 65525 || p.D1DistanceThresh2 < 0 || p.D1DistanceThresh2 > 65525 {
			return fmt.Errorf("CHO trigger condEventD1: distanceThreshFromReference1/2 must be in [0,65525] (steps of 50 m)")
		}
		if len(p.D1ReferenceLoc1) == 0 || len(p.D1ReferenceLoc2) == 0 {
			return fmt.Errorf("CHO trigger condEventD1: referenceLocation1 and referenceLocation2 (ReferenceLocation-r17 octets) are required")
		}
		if p.D1HysteresisLoc < 0 || p.D1HysteresisLoc > 32768 {
			return fmt.Errorf("CHO trigger condEventD1: hysteresisLocation %d is outside [0,32768]", p.D1HysteresisLoc)
		}
		if p.D1TimeToTrigger < 0 || p.D1TimeToTrigger > 15 {
			return fmt.Errorf("CHO trigger condEventD1: timeToTrigger index %d is outside [0,15]", p.D1TimeToTrigger)
		}
	case CHOTriggerT1:
		if p.T1Threshold < 0 || p.T1Threshold > 549755813887 {
			return fmt.Errorf("CHO trigger condEventT1: t1-Threshold %d is outside [0,549755813887]", p.T1Threshold)
		}
		if p.T1Duration < 1 || p.T1Duration > 6000 {
			return fmt.Errorf("CHO trigger condEventT1: duration %d is outside [1,6000] (steps of 100 ms)", p.T1Duration)
		}
	default:
		return fmt.Errorf("CHO trigger: unknown event %d", p.Event)
	}
	return nil
}

// BuildCHOTriggerMeasConfig assembles the MeasConfig that carries a
// conditional handover's execution condition (TS 38.331 5.5.2, 6.3.2): a
// MeasObjectNR on the SS/PBCH frequency, a ReportConfigNR whose reportType
// is condTriggerConfig with condEventD1 or condEventT1, and the measId that
// binds them - the measId a candidate's condExecutionCond names. It returns
// that measId.
func BuildCHOTriggerMeasConfig(p CHOTriggerParams) (*rrcgen.MeasConfig, uint8, error) {
	if p.Event == CHOTriggerNone {
		return nil, 0, fmt.Errorf("CHO trigger: no event configured")
	}
	if err := p.Validate(); err != nil {
		return nil, 0, err
	}
	ssb := rrcgen.ARFCNValueNR(p.SsbARFCN)
	measObj := rrcgen.MeasObjectNR{
		// One QuantityConfig entry is emitted by BuildA3MeasConfig; this
		// configuration carries none (the event measures no RS quantity:
		// a distance or a time), so the object names none either.
		SsbFrequency: &ssb,
	}
	moList := rrcgen.MeasObjectToAddModList{{
		MeasObjectId: rrcgen.MeasObjectId(int64(p.MeasObjectID)),
		MeasObject: rrcgen.MeasObjectToAddModMeasObject{
			Present:      rrcgen.MeasObjectToAddModMeasObjectPresentMeasObjectNR,
			MeasObjectNR: &measObj,
		},
	}}

	cond := &rrcgen.CondTriggerConfigR16{RsTypeR16: rrcgen.NRRSType_Ssb}
	switch p.Event {
	case CHOTriggerD1:
		// condEventD1-r17 (TS 38.331 6.3.2 CondTriggerConfig-r16):
		// referenceLocation1 is the serving cell's, referenceLocation2 the
		// candidate's, the thresholds in steps of 50 m.
		cond.CondEventId.Present = rrcgen.CondTriggerConfigR16CondEventIdPresentCondEventD1R17
		cond.CondEventId.CondEventD1R17 = &struct {
			DistanceThreshFromReference1R17 int64 `aper:"valueLB:0,valueUB:65525"`
			DistanceThreshFromReference2R17 int64 `aper:"valueLB:0,valueUB:65525"`
			ReferenceLocation1R17           rrcgen.ReferenceLocationR17
			ReferenceLocation2R17           rrcgen.ReferenceLocationR17
			HysteresisLocationR17           rrcgen.HysteresisLocationR17 `aper:"valueLB:0,valueUB:32768"`
			TimeToTriggerR17                rrcgen.TimeToTrigger         `aper:"valueLB:0,valueUB:15"`
		}{
			DistanceThreshFromReference1R17: p.D1DistanceThresh1,
			DistanceThreshFromReference2R17: p.D1DistanceThresh2,
			ReferenceLocation1R17:           rrcgen.ReferenceLocationR17(append([]byte(nil), p.D1ReferenceLoc1...)),
			ReferenceLocation2R17:           rrcgen.ReferenceLocationR17(append([]byte(nil), p.D1ReferenceLoc2...)),
			HysteresisLocationR17:           rrcgen.HysteresisLocationR17(p.D1HysteresisLoc),
			TimeToTriggerR17:                rrcgen.TimeToTrigger(p.D1TimeToTrigger),
		}
	case CHOTriggerT1:
		// condEventT1-r17: "Time measured at UE becomes more than configured
		// threshold t1-Threshold but is less than t1-Threshold + duration".
		cond.CondEventId.Present = rrcgen.CondTriggerConfigR16CondEventIdPresentCondEventT1R17
		cond.CondEventId.CondEventT1R17 = &struct {
			T1ThresholdR17 int64 `aper:"valueLB:0,valueUB:549755813887"`
			DurationR17    int64 `aper:"valueLB:1,valueUB:6000"`
		}{
			T1ThresholdR17: p.T1Threshold,
			DurationR17:    p.T1Duration,
		}
	}
	reportCfg := rrcgen.ReportConfigNR{
		ReportType: rrcgen.ReportConfigNRReportType{
			Present:              rrcgen.ReportConfigNRReportTypePresentCondTriggerConfigR16,
			CondTriggerConfigR16: cond,
		},
	}
	rcList := rrcgen.ReportConfigToAddModList{{
		ReportConfigId: rrcgen.ReportConfigId(int64(p.ReportConfigID)),
		ReportConfig: rrcgen.ReportConfigToAddModReportConfig{
			Present:        rrcgen.ReportConfigToAddModReportConfigPresentReportConfigNR,
			ReportConfigNR: &reportCfg,
		},
	}}
	idList := rrcgen.MeasIdToAddModList{{
		MeasId:         rrcgen.MeasId(int64(p.MeasID)),
		MeasObjectId:   rrcgen.MeasObjectId(int64(p.MeasObjectID)),
		ReportConfigId: rrcgen.ReportConfigId(int64(p.ReportConfigID)),
	}}
	return &rrcgen.MeasConfig{
		MeasObjectToAddModList:   &moList,
		ReportConfigToAddModList: &rcList,
		MeasIdToAddModList:       &idList,
	}, p.MeasID, nil
}

// MeasConfigParams parameterises the A3 handover measurement config.
// Every field is explicit deployment/SMO policy. Pointer fields preserve
// the difference between an omitted value and a configured zero, because
// zero is valid for several TS 38.331 enumerations and ranges.
type MeasConfigParams struct {
	MeasObjectID   uint8 // 1..64
	ReportConfigID uint8 // 1..64
	MeasID         uint8 // 1..64

	SsbARFCN *int64 // absoluteFrequencySSB (ARFCN-ValueNR), 0..3279165

	// A3Offset is the neighbour-vs-serving offset in 0.5 dB steps,
	// range -30..30 (i.e. -15..+15 dB).
	A3Offset *int64
	// Hysteresis in 0.5 dB steps, 0..30.
	Hysteresis *int64
	// TimeToTrigger enum index 0..15 (§6.3.2 TimeToTrigger, which
	// TS 38.331 declares ENUMERATED {ms0, ms40, ms64, ms80, ms100,
	// ms128, ms160, ms256, ms320, ms480, ms512, ms640, ms1024, ms1280,
	// ms2560, ms5120}). Index 3 is ms80 and index 4 is ms100.
	TimeToTrigger *int64
	// FilterCoefficientRSRP 0..15 (§6.3.2 FilterCoefficient,
	// ENUMERATED {fc0, fc1, fc2, fc3, fc4, ...}).
	FilterCoeffRSRP *int64
	// ReportAmount enum index into TS 38.331 reportAmount,
	// ENUMERATED {r1, r2, r4, r8, r16, r32, r64, infinity}. How many
	// reports a trigger produces is operator policy, not a clause --
	// see report_amount in config.Registry.
	ReportAmount *int64
	// MaxReportCells 1..8.
	MaxReportCells int64
}

func (p MeasConfigParams) validate() error {
	if p.MeasObjectID < 1 || p.MeasObjectID > 64 || p.ReportConfigID < 1 || p.ReportConfigID > 64 || p.MeasID < 1 || p.MeasID > 64 {
		return fmt.Errorf("measurement object, report config, and measurement IDs must be in [1,64]")
	}
	if p.SsbARFCN == nil || *p.SsbARFCN < 0 || *p.SsbARFCN > 3279165 {
		return fmt.Errorf("ssb ARFCN must be explicitly set in [0,3279165]")
	}
	if p.A3Offset == nil || *p.A3Offset < -30 || *p.A3Offset > 30 {
		return fmt.Errorf("A3 offset must be explicitly set in [-30,30]")
	}
	if p.Hysteresis == nil || *p.Hysteresis < 0 || *p.Hysteresis > 30 {
		return fmt.Errorf("hysteresis must be explicitly set in [0,30]")
	}
	if p.TimeToTrigger == nil || *p.TimeToTrigger < 0 || *p.TimeToTrigger > 15 {
		return fmt.Errorf("time-to-trigger must be explicitly set in [0,15]")
	}
	if p.FilterCoeffRSRP == nil || *p.FilterCoeffRSRP < 0 || *p.FilterCoeffRSRP > 15 {
		return fmt.Errorf("RSRP filter coefficient must be explicitly set in [0,15]")
	}
	if p.ReportAmount == nil || *p.ReportAmount < 0 || *p.ReportAmount > 7 {
		return fmt.Errorf("report amount must be explicitly set in [0,7]")
	}
	if p.MaxReportCells < 1 || p.MaxReportCells > 8 {
		return fmt.Errorf("max report cells must be in [1,8]")
	}
	return nil
}

// BuildA3MeasConfig assembles a MeasConfig for event-A3 inter-cell
// handover reporting on the given SSB frequency.
func BuildA3MeasConfig(p MeasConfigParams) (*rrcgen.MeasConfig, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}

	// ── MeasObjectNR: the NR SSB frequency to measure. ──
	ssb := rrcgen.ARFCNValueNR(*p.SsbARFCN)
	measObj := rrcgen.MeasObjectNR{
		// Index of the single QuantityConfig this builder emits below.
		// DERIVED from the list it points into, not a choice: a second
		// entry would have to change both together.
		QuantityConfigIndex: 1,
		SsbFrequency:        &ssb,
		// OffsetMO all-optional; zero value = no per-object offsets.
	}
	moList := rrcgen.MeasObjectToAddModList{{
		MeasObjectId: rrcgen.MeasObjectId(int64(p.MeasObjectID)),
		MeasObject: rrcgen.MeasObjectToAddModMeasObject{
			Present:      rrcgen.MeasObjectToAddModMeasObjectPresentMeasObjectNR,
			MeasObjectNR: &measObj,
		},
	}}

	// ── ReportConfigNR: eventA3, RSRP, periodic-after-trigger. ──
	a3off := *p.A3Offset
	eventID := rrcgen.EventTriggerConfigEventId{
		Present: rrcgen.EventTriggerConfigEventIdPresentEventA3,
	}
	eventID.EventA3 = &struct {
		A3Offset           rrcgen.MeasTriggerQuantityOffset
		ReportOnLeave      bool
		Hysteresis         rrcgen.Hysteresis    `aper:"valueLB:0,valueUB:30"`
		TimeToTrigger      rrcgen.TimeToTrigger `aper:"valueLB:0,valueUB:15"`
		UseAllowedCellList bool
	}{
		A3Offset: rrcgen.MeasTriggerQuantityOffset{
			Present: rrcgen.MeasTriggerQuantityOffsetPresentRsrp,
			Rsrp:    &a3off,
		},
		Hysteresis:    rrcgen.Hysteresis(*p.Hysteresis),
		TimeToTrigger: rrcgen.TimeToTrigger(*p.TimeToTrigger),
	}
	evt := &rrcgen.EventTriggerConfig{
		EventId:        eventID,
		RsType:         rrcgen.NRRSType_Ssb,
		ReportInterval: rrcgen.ReportInterval_Ms1024,
		// TS 38.331 reportAmount is ENUMERATED {r1, r2, r4, r8, r16,
		// r32, r64, infinity}; index 0 is r1, one report per trigger.
		ReportAmount:       *p.ReportAmount,
		ReportQuantityCell: rrcgen.MeasReportQuantity{Rsrp: true},
		MaxReportCells:     p.MaxReportCells,
	}
	reportCfg := rrcgen.ReportConfigNR{
		ReportType: rrcgen.ReportConfigNRReportType{
			Present:        rrcgen.ReportConfigNRReportTypePresentEventTriggered,
			EventTriggered: evt,
		},
	}
	rcList := rrcgen.ReportConfigToAddModList{{
		ReportConfigId: rrcgen.ReportConfigId(int64(p.ReportConfigID)),
		ReportConfig: rrcgen.ReportConfigToAddModReportConfig{
			Present:        rrcgen.ReportConfigToAddModReportConfigPresentReportConfigNR,
			ReportConfigNR: &reportCfg,
		},
	}}

	// ── MeasId: bind the object to the report config. ──
	idList := rrcgen.MeasIdToAddModList{{
		MeasId:         rrcgen.MeasId(int64(p.MeasID)),
		MeasObjectId:   rrcgen.MeasObjectId(int64(p.MeasObjectID)),
		ReportConfigId: rrcgen.ReportConfigId(int64(p.ReportConfigID)),
	}}

	// ── QuantityConfig: L3 RSRP filter coefficient. ──
	fc := rrcgen.FilterCoefficient(*p.FilterCoeffRSRP)
	qc := &rrcgen.QuantityConfig{
		QuantityConfigNRList: []rrcgen.QuantityConfigNR{{
			QuantityConfigCell: rrcgen.QuantityConfigRS{
				SsbFilterConfig: rrcgen.FilterConfig{
					FilterCoefficientRSRP: &fc,
				},
			},
		}},
	}

	return &rrcgen.MeasConfig{
		MeasObjectToAddModList:   &moList,
		ReportConfigToAddModList: &rcList,
		MeasIdToAddModList:       &idList,
		QuantityConfig:           qc,
	}, nil
}
