// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Other system information (TS 38.331 §5.2): SIB2/3/4 (cell reselection)
// and SIB19 (NTN), built from configuration with the generated RRC codec
// and carried in SystemInformation messages that SIB1's si-SchedulingInfo
// advertises.
package sib

import (
	"fmt"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// buildSISchedulingInfo renders the resolved Rel-15 entries into SIB1's
// schedulingInfoList. Rel-17 SIB19 cannot ride SIB-Mapping and is encoded
// by attachV1700SI into schedulingInfoList2-r17.
//
// windowLength is the si-WindowLength ENUMERATED index. It used to be
// the literal 2 here, which reads like a constant and is not: TS 38.331
// declares "si-WindowLength ENUMERATED {s5, s10, s20, s40, s80, s160,
// s320, s640, s1280, s2560-v1710, s5120-v1710}", an enumeration the
// operator picks from to size the window their SI messages have to fit
// in. It comes from sib1.si_window_length.
//
// si-BroadcastStatus, by contrast, IS derived here and stays: TS 38.331
// says it "Indicates if the SI message is being broadcasted or not",
// and the DU broadcasts every SI message it schedules, so the schedule
// itself answers the question. config.Registry classifies it
// OwnerDerived for that reason.
// duBroadcastsWhatItSchedules records this DU's arrangement: every entry
// in the SI schedule is one odu/cmd/odu hands to bridge.SIBroadcast, so
// there is no scheduled-but-silent SI message for si-BroadcastStatus to
// describe. It is a fact about the code, not a value to configure.
const duBroadcastsWhatItSchedules = true

// siBroadcastStatus renders TS 38.331's si-BroadcastStatus ENUMERATED
// {broadcasting, notBroadcasting} for an SI message that is, or is not,
// being broadcast. The clause -- "Indicates if the SI message is being
// broadcasted or not" -- makes it a report of what the gNB is doing, so
// it is computed from that rather than written down beside it.
func siBroadcastStatus(broadcasting bool) int64 {
	if broadcasting {
		return 0
	}
	return 1
}

func buildSISchedulingInfo(entries []SchedInfo, windowLength int64) (*rrcgen.SISchedulingInfo, error) {
	if err := validateResolvedOtherSI(entries, windowLength); err != nil {
		return nil, fmt.Errorf("si-SchedulingInfo: %w", err)
	}
	si := &rrcgen.SISchedulingInfo{
		SiWindowLength: windowLength,
	}
	for _, e := range entries {
		family, _ := (config.SIEntry{
			SIBs: e.SIBs, PeriodicityRF: e.PeriodicityRF,
		}).Family()
		if family != config.SIListRel15 {
			continue
		}
		var mapping rrcgen.SIBMapping
		for j, t := range e.SIBs {
			info := rrcgen.SIBTypeInfo{Type: t - 2}
			if len(e.ValueTags) == len(e.SIBs) {
				info.ValueTag = i64(e.ValueTags[j])
			}
			if e.AreaScope {
				info.AreaScope = i64(0)
			}
			mapping = append(mapping, info)
		}
		periodicity, err := siPeriodicityEnum(e.PeriodicityRF)
		if err != nil {
			return nil, err
		}
		si.SchedulingInfoList = append(si.SchedulingInfoList, rrcgen.SchedulingInfo{
			SiBroadcastStatus: siBroadcastStatus(duBroadcastsWhatItSchedules),
			SiPeriodicity:     periodicity,
			SibMappingInfo:    mapping,
		})
	}
	if len(si.SchedulingInfoList) == 0 {
		return nil, fmt.Errorf("si-SchedulingInfo: no Rel-15 SIBs to schedule")
	}
	return si, nil
}

// attachV1700SI advertises Rel-17 SIB19 through
// the SIB1 nonCriticalExtension chain (v1610 → v1630 → v1700
// si-SchedulingInfo-v1700). WindowPosition is the already-derived,
// one-based position following the actual Rel-15 list.
func attachV1700SI(s *rrcgen.SIB1, entries []SchedInfo) error {
	var list []rrcgen.SchedulingInfo2R17
	for _, e := range entries {
		family, _ := (config.SIEntry{
			SIBs: e.SIBs, PeriodicityRF: e.PeriodicityRF,
		}).Family()
		if family != config.SIListRel17 {
			continue
		}
		var mapping rrcgen.SIBMappingV1700
		for _, t := range e.SIBs {
			if t != 19 {
				return fmt.Errorf("si-SchedulingInfo-v1700: SIB%d is unsupported", t)
			}
			mapping = append(mapping, rrcgen.SIBTypeInfoV1700{
				SibTypeR17: rrcgen.SIBTypeInfoV1700SibTypeR17{
					Present:  rrcgen.SIBTypeInfoV1700SibTypeR17PresentType1R17,
					Type1R17: i64(4), // clause 6.3.2: sibType15=0, sibType19=4
				},
			})
		}
		periodicity, err := siPeriodicityEnum(e.PeriodicityRF)
		if err != nil {
			return err
		}
		list = append(list, rrcgen.SchedulingInfo2R17{
			SiBroadcastStatusR17: siBroadcastStatus(duBroadcastsWhatItSchedules),
			SiWindowPositionR17:  int64(e.WindowPosition),
			SiPeriodicityR17:     periodicity,
			SibMappingInfoR17:    mapping,
		})
	}
	if len(list) == 0 {
		return nil
	}
	s.NonCriticalExtension = &rrcgen.SIB1V1610IEs{
		NonCriticalExtension: &rrcgen.SIB1V1630IEs{
			NonCriticalExtension: &rrcgen.SIB1V1700IEs{
				SiSchedulingInfoV1700: &rrcgen.SISchedulingInfoV1700{
					SchedulingInfoList2R17: list,
				},
			},
		},
	}
	return nil
}

// SIB2Config parameterises intra-frequency cell reselection.
type SIB2Config struct {
	QHyst          int64 // enum: 0=dB0,1=dB1,2=dB2,3=dB3,4=dB4,...
	ThreshServLowP int64
	CellReselPrio  int64
	QRxLevMin      int64
	SIntraSearchP  int64
	TReselection   int64
	// deriveSSB-IndexFromCell of IntraFreqCellReselectionInfo.
	DeriveSSBIndexFromCell bool
	// speedStateReselectionPars, nil omits the OPTIONAL IE.
	SpeedState *config.SIB2SpeedStateReselection
}

func BuildSIB2(c SIB2Config) *rrcgen.SIB2 {
	s := &rrcgen.SIB2{}
	s.CellReselectionInfoCommon.QHyst = c.QHyst
	if c.SpeedState != nil {
		s.CellReselectionInfoCommon.SpeedStateReselectionPars = &struct {
			MobilityStateParameters rrcgen.MobilityStateParameters
			QHystSF                 struct {
				SfMedium int64 `aper:"valueLB:0,valueUB:3"`
				SfHigh   int64 `aper:"valueLB:0,valueUB:3"`
			}
		}{
			MobilityStateParameters: rrcgen.MobilityStateParameters{
				TEvaluation:       c.SpeedState.TEvaluation,
				THystNormal:       c.SpeedState.THystNormal,
				NCellChangeMedium: c.SpeedState.NCellChangeMedium,
				NCellChangeHigh:   c.SpeedState.NCellChangeHigh,
			},
		}
		s.CellReselectionInfoCommon.SpeedStateReselectionPars.QHystSF.SfMedium = c.SpeedState.QHystSFMedium
		s.CellReselectionInfoCommon.SpeedStateReselectionPars.QHystSF.SfHigh = c.SpeedState.QHystSFHigh
	}
	s.CellReselectionServingFreqInfo.ThreshServingLowP = rrcgen.ReselectionThreshold(c.ThreshServLowP)
	s.CellReselectionServingFreqInfo.CellReselectionPriority = rrcgen.CellReselectionPriority(c.CellReselPrio)
	s.IntraFreqCellReselectionInfo.QRxLevMin = rrcgen.QRxLevMin(c.QRxLevMin)
	s.IntraFreqCellReselectionInfo.SIntraSearchP = rrcgen.ReselectionThreshold(c.SIntraSearchP)
	s.IntraFreqCellReselectionInfo.TReselectionNR = rrcgen.TReselection(c.TReselection)
	s.IntraFreqCellReselectionInfo.DeriveSSBIndexFromCell = c.DeriveSSBIndexFromCell
	return s
}

func pciRanges(in []config.PCIRange) []rrcgen.PCIRange {
	out := make([]rrcgen.PCIRange, 0, len(in))
	for _, r := range in {
		out = append(out, rrcgen.PCIRange{Start: rrcgen.PhysCellId(r.Start), Range: r.Range})
	}
	return out
}

func BuildSIB3(neigh []config.IntraFreqNeighbour, excluded []config.PCIRange) *rrcgen.SIB3 {
	s := &rrcgen.SIB3{}
	if len(neigh) > 0 {
		list := make(rrcgen.IntraFreqNeighCellList, 0, len(neigh))
		for _, n := range neigh {
			list = append(list, rrcgen.IntraFreqNeighCellInfo{
				PhysCellId:             rrcgen.PhysCellId(n.PhysCellID),
				QOffsetCell:            rrcgen.QOffsetRange(n.QOffsetCell),
				QRxLevMinOffsetCell:    n.QRxLevMinOffsetCell,
				QRxLevMinOffsetCellSUL: n.QRxLevMinOffsetCellSUL,
				QQualMinOffsetCell:     n.QQualMinOffsetCell,
			})
		}
		s.IntraFreqNeighCellList = &list
	}
	if len(excluded) > 0 {
		list := rrcgen.IntraFreqExcludedCellList(pciRanges(excluded))
		s.IntraFreqExcludedCellList = &list
	}
	return s
}

func nrBands(in []int64) *rrcgen.MultiFrequencyBandListNRSIB {
	if len(in) == 0 {
		return nil
	}
	list := make(rrcgen.MultiFrequencyBandListNRSIB, 0, len(in))
	for _, b := range in {
		band := rrcgen.FreqBandIndicatorNR(b)
		list = append(list, rrcgen.NRMultiBandInfo{FreqBandIndicatorNR: &band})
	}
	return &list
}

func scaleFactors(in *config.SpeedStateScaleFactors) *rrcgen.SpeedStateScaleFactors {
	if in == nil {
		return nil
	}
	return &rrcgen.SpeedStateScaleFactors{SfMedium: in.SFMedium, SfHigh: in.SFHigh}
}

func threshXQ(in *config.ThreshXQ) *struct {
	ThreshXHighQ rrcgen.ReselectionThresholdQ `aper:"valueLB:0,valueUB:31"`
	ThreshXLowQ  rrcgen.ReselectionThresholdQ `aper:"valueLB:0,valueUB:31"`
} {
	if in == nil {
		return nil
	}
	return &struct {
		ThreshXHighQ rrcgen.ReselectionThresholdQ `aper:"valueLB:0,valueUB:31"`
		ThreshXLowQ  rrcgen.ReselectionThresholdQ `aper:"valueLB:0,valueUB:31"`
	}{ThreshXHighQ: rrcgen.ReselectionThresholdQ(in.HighQ), ThreshXLowQ: rrcgen.ReselectionThresholdQ(in.LowQ)}
}

func optPriority(v *int64) *rrcgen.CellReselectionPriority {
	if v == nil {
		return nil
	}
	p := rrcgen.CellReselectionPriority(*v)
	return &p
}

func optSubPriority(v *int64) *rrcgen.CellReselectionSubPriority {
	if v == nil {
		return nil
	}
	p := rrcgen.CellReselectionSubPriority(*v)
	return &p
}

// BuildSIB4 renders SIB4 from the configured inter-frequency carriers;
// every OPTIONAL IE follows the configured leaf's presence.
func BuildSIB4(carriers []config.InterFreqCarrier) *rrcgen.SIB4 {
	s := &rrcgen.SIB4{}
	for _, c := range carriers {
		entry := rrcgen.InterFreqCarrierFreqInfo{
			DlCarrierFreq:              rrcgen.ARFCNValueNR(c.ARFCN),
			FrequencyBandList:          nrBands(c.FrequencyBands),
			SsbSubcarrierSpacing:       rrcgen.SubcarrierSpacing(c.SCS),
			DeriveSSBIndexFromCell:     c.DeriveSSBIndexFromCell,
			QRxLevMin:                  rrcgen.QRxLevMin(c.QRxLevMin),
			TReselectionNR:             rrcgen.TReselection(c.TReselection),
			TReselectionNRSF:           scaleFactors(c.TReselectionSF),
			ThreshXHighP:               rrcgen.ReselectionThreshold(c.ThreshXHighP),
			ThreshXLowP:                rrcgen.ReselectionThreshold(c.ThreshXLowP),
			ThreshXQ:                   threshXQ(c.ThreshXQ),
			CellReselectionPriority:    optPriority(c.CellReselectionPriority),
			CellReselectionSubPriority: optSubPriority(c.CellReselectionSubPriority),
		}
		if c.QRxLevMinSUL != nil {
			v := rrcgen.QRxLevMin(*c.QRxLevMinSUL)
			entry.QRxLevMinSUL = &v
		}
		if c.QQualMin != nil {
			v := rrcgen.QQualMin(*c.QQualMin)
			entry.QQualMin = &v
		}
		if c.PMax != nil {
			v := rrcgen.PMax(*c.PMax)
			entry.PMax = &v
		}
		if c.QOffsetFreq != nil {
			v := rrcgen.QOffsetRange(*c.QOffsetFreq)
			entry.QOffsetFreq = &v
		}
		if len(c.Neighbours) > 0 {
			list := make(rrcgen.InterFreqNeighCellList, 0, len(c.Neighbours))
			for _, n := range c.Neighbours {
				list = append(list, rrcgen.InterFreqNeighCellInfo{
					PhysCellId:             rrcgen.PhysCellId(n.PhysCellID),
					QOffsetCell:            rrcgen.QOffsetRange(n.QOffsetCell),
					QRxLevMinOffsetCell:    n.QRxLevMinOffsetCell,
					QRxLevMinOffsetCellSUL: n.QRxLevMinOffsetCellSUL,
					QQualMinOffsetCell:     n.QQualMinOffsetCell,
				})
			}
			entry.InterFreqNeighCellList = &list
		}
		if len(c.ExcludedCells) > 0 {
			list := rrcgen.InterFreqExcludedCellList(pciRanges(c.ExcludedCells))
			entry.InterFreqExcludedCellList = &list
		}
		s.InterFreqCarrierFreqList = append(s.InterFreqCarrierFreqList, entry)
	}
	return s
}

// BuildSIB5 renders SIB5 (TS 38.331): the E-UTRA carriers a UE may
// reselect to, with t-ReselectionEUTRA and its OPTIONAL scale factors.
func BuildSIB5(carriers []config.EUTRACarrier, tReselection int64, sf *config.SpeedStateScaleFactors) *rrcgen.SIB5 {
	s := &rrcgen.SIB5{
		TReselectionEUTRA:   rrcgen.TReselection(tReselection),
		TReselectionEUTRASF: scaleFactors(sf),
	}
	if len(carriers) == 0 {
		return s
	}
	list := make(rrcgen.CarrierFreqListEUTRA, 0, len(carriers))
	for _, c := range carriers {
		entry := rrcgen.CarrierFreqEUTRA{
			CarrierFreq:                rrcgen.ARFCNValueEUTRA(c.CarrierFreq),
			AllowedMeasBandwidth:       rrcgen.EUTRAAllowedMeasBandwidth(c.AllowedMeasBandwidth),
			PresenceAntennaPort1:       rrcgen.EUTRAPresenceAntennaPort1(c.PresenceAntennaPort1),
			CellReselectionPriority:    optPriority(c.CellReselectionPriority),
			CellReselectionSubPriority: optSubPriority(c.CellReselectionSubPriority),
			ThreshXHigh:                rrcgen.ReselectionThreshold(c.ThreshXHigh),
			ThreshXLow:                 rrcgen.ReselectionThreshold(c.ThreshXLow),
			QRxLevMin:                  c.QRxLevMin,
			QQualMin:                   c.QQualMin,
			PMaxEUTRA:                  c.PMaxEUTRA,
			ThreshXQ:                   threshXQ(c.ThreshXQ),
		}
		if len(c.FrequencyBands) > 0 {
			bands := make(rrcgen.EUTRAMultiBandInfoList, 0, len(c.FrequencyBands))
			for _, b := range c.FrequencyBands {
				bands = append(bands, rrcgen.EUTRAMultiBandInfo{EutraFreqBandIndicator: rrcgen.FreqBandIndicatorEUTRA(b)})
			}
			entry.EutraMultiBandInfoList = &bands
		}
		if len(c.Neighbours) > 0 {
			neigh := make(rrcgen.EUTRAFreqNeighCellList, 0, len(c.Neighbours))
			for _, n := range c.Neighbours {
				neigh = append(neigh, rrcgen.EUTRAFreqNeighCellInfo{
					PhysCellId:          rrcgen.EUTRAPhysCellId(n.PhysCellID),
					Dummy:               rrcgen.EUTRAQOffsetRange(n.QOffsetCell),
					QRxLevMinOffsetCell: n.QRxLevMinOffsetCell,
					QQualMinOffsetCell:  n.QQualMinOffsetCell,
				})
			}
			entry.EutraFreqNeighCellList = &neigh
		}
		if len(c.ExcludedCells) > 0 {
			ex := make(rrcgen.EUTRAFreqExcludedCellList, 0, len(c.ExcludedCells))
			for _, r := range c.ExcludedCells {
				ex = append(ex, rrcgen.EUTRAPhysCellIdRange{Start: rrcgen.EUTRAPhysCellId(r.Start), Range: r.Range})
			}
			entry.EutraExcludedCellList = &ex
		}
		list = append(list, entry)
	}
	s.CarrierFreqListEUTRA = &list
	return s
}

type SIB19Config struct {
	EpochSFN, EpochSubframe int64
	// ValidityDuration is the ntn-UlSyncValidityDuration-r17 index. TS
	// 38.331 declares it ENUMERATED {s5, s10, s15, s20, s25, s30, s35,
	// s40, s45, s50, s55, s60, s120, s180, s240, s900}, so the index is
	// NOT the number of seconds: 6 is s35.
	ValidityDuration int64
	// CellSpecificKoffset is INTEGER (1..1023). TS 38.331: "The unit of
	// the field K_offset is number of slots for a given subcarrier
	// spacing of 15 kHz", so a cell on another numerology has to scale
	// it -- the value is NOT in this cell's own slots.
	CellSpecificKoffset int64
	// Kmac is kmac-r17, INTEGER (1..512) in slots of 15 kHz; 0 leaves the
	// field absent (the UE assumes 0).
	Kmac int64
	// Ephemeris state vector. TS 38.331 on positionX/Y/Z: "Step of
	// 1.3 m. Actual value = field value * 1.3"; on velocityVX/VY/VZ:
	// "Step of 0.06 m/s. Actual value = field value * 0.06."
	PX, PY, PZ int64
	VX, VY, VZ int64
}

// BuildSIB19 constructs the NTN SIB with a position/velocity ephemeris.
func BuildSIB19(c SIB19Config) *rrcgen.SIB19R17 {
	koff := c.CellSpecificKoffset
	vd := c.ValidityDuration
	var kmac *int64
	if c.Kmac > 0 {
		v := c.Kmac
		kmac = &v
	}
	return &rrcgen.SIB19R17{
		NtnConfigR17: &rrcgen.NTNConfigR17{
			EpochTimeR17:                 &rrcgen.EpochTimeR17{SfnR17: c.EpochSFN, SubFrameNRR17: c.EpochSubframe},
			NtnUlSyncValidityDurationR17: &vd,
			CellSpecificKoffsetR17:       &koff,
			KmacR17:                      kmac,
			EphemerisInfoR17: &rrcgen.EphemerisInfoR17{
				Present: rrcgen.EphemerisInfoR17PresentPositionVelocityR17,
				PositionVelocityR17: &rrcgen.PositionVelocityR17{
					PositionXR17:  rrcgen.PositionStateVectorR17(c.PX),
					PositionYR17:  rrcgen.PositionStateVectorR17(c.PY),
					PositionZR17:  rrcgen.PositionStateVectorR17(c.PZ),
					VelocityVXR17: rrcgen.VelocityStateVectorR17(c.VX),
					VelocityVYR17: rrcgen.VelocityStateVectorR17(c.VY),
					VelocityVZR17: rrcgen.VelocityStateVectorR17(c.VZ),
				},
			},
		},
	}
}

// OtherSIContentFor builds the payload of one other-SI SIB from the
// deployment's other_si: block, or names the keys it does not state.
//
// Per SIB type, not for the whole block at once, because the SIBs are
// broadcast independently: a terrestrial cell scheduling SIB2/3/4 must
// not be refused for having no satellite ephemeris, and a cell
// scheduling SIB19 must not be handed one. An unsupported type fails:
// advertising a SIB with no payload would create a window the UE can
// monitor forever without receiving the requested information.
func OtherSIContentFor(t int64, c config.OtherSIConfig) (SIBContent, error) {
	if miss := c.MissingFor(t); len(miss) > 0 {
		return SIBContent{}, fmt.Errorf(
			"other SI: SIB%d is scheduled but the file states no %v", t, miss)
	}
	switch t {
	case 2:
		return SIBContent{SIB2: BuildSIB2(SIB2Config{
			QHyst:                  *c.SIB2QHyst,
			ThreshServLowP:         *c.SIB2ThreshServingLowP,
			CellReselPrio:          *c.SIB2CellReselectionPriority,
			QRxLevMin:              *c.SIB2QRxLevMin,
			SIntraSearchP:          *c.SIB2SIntraSearchP,
			TReselection:           *c.SIB2TReselectionNR,
			DeriveSSBIndexFromCell: *c.SIB2DeriveSSBIndexFromCell,
			SpeedState:             c.SIB2SpeedStateReselection,
		})}, nil
	case 3:
		return SIBContent{SIB3: BuildSIB3(*c.SIB3Neighbours, *c.SIB3ExcludedCells)}, nil
	case 4:
		return SIBContent{SIB4: BuildSIB4(*c.SIB4Carriers)}, nil
	case 5:
		return SIBContent{SIB5: BuildSIB5(*c.SIB5Carriers, *c.SIB5TReselectionEUTRA,
			c.SIB5TReselectionEUTRASF)}, nil
	case 19:
		return SIBContent{SIB19: BuildSIB19(SIB19Config{
			EpochSFN:            *c.SIB19EpochSFN,
			EpochSubframe:       *c.SIB19EpochSubframe,
			ValidityDuration:    *c.SIB19ValidityDuration,
			CellSpecificKoffset: *c.SIB19CellSpecificKoffset,
			Kmac:                optInt64(c.SIB19Kmac),
			PX:                  *c.SIB19PositionX,
			PY:                  *c.SIB19PositionY,
			PZ:                  *c.SIB19PositionZ,
			VX:                  *c.SIB19VelocityX,
			VY:                  *c.SIB19VelocityY,
			VZ:                  *c.SIB19VelocityZ,
		})}, nil
	}
	return SIBContent{}, fmt.Errorf(
		"other SI: SIB%d is unsupported; implemented payloads are SIB2, SIB3, SIB4, SIB5, and SIB19",
		t)
}

// SIBContent is one SIB destined for a SystemInformation message.
type SIBContent struct {
	// Exactly one of the pointers is set.
	SIB2  *rrcgen.SIB2
	SIB3  *rrcgen.SIB3
	SIB4  *rrcgen.SIB4
	SIB5  *rrcgen.SIB5
	SIB19 *rrcgen.SIB19R17
}

// BuildSystemInformation wraps the given SIBs into one SystemInformation
// BCCH-DL-SCH-Message (one SI message = one SI window), returning its
// UPER encoding.
func BuildSystemInformation(sibs []SIBContent) ([]byte, error) {
	if len(sibs) == 0 {
		return nil, fmt.Errorf("SystemInformation: no SIBs")
	}
	var items []rrcgen.SystemInformationIEsSibTypeAndInfoItem
	for _, s := range sibs {
		switch {
		case s.SIB2 != nil:
			items = append(items, rrcgen.SystemInformationIEsSibTypeAndInfoItem{
				Present: rrcgen.SystemInformationIEsSibTypeAndInfoItemPresentSib2, Sib2: s.SIB2})
		case s.SIB3 != nil:
			items = append(items, rrcgen.SystemInformationIEsSibTypeAndInfoItem{
				Present: rrcgen.SystemInformationIEsSibTypeAndInfoItemPresentSib3, Sib3: s.SIB3})
		case s.SIB4 != nil:
			items = append(items, rrcgen.SystemInformationIEsSibTypeAndInfoItem{
				Present: rrcgen.SystemInformationIEsSibTypeAndInfoItemPresentSib4, Sib4: s.SIB4})
		case s.SIB5 != nil:
			items = append(items, rrcgen.SystemInformationIEsSibTypeAndInfoItem{
				Present: rrcgen.SystemInformationIEsSibTypeAndInfoItemPresentSib5, Sib5: s.SIB5})
		case s.SIB19 != nil:
			items = append(items, rrcgen.SystemInformationIEsSibTypeAndInfoItem{
				Present: rrcgen.SystemInformationIEsSibTypeAndInfoItemPresentSib19V1700, Sib19V1700: s.SIB19})
		default:
			return nil, fmt.Errorf("SystemInformation: empty SIBContent")
		}
	}
	msg := rrcgen.BCCHDLSCHMessage{
		Message: rrcgen.BCCHDLSCHMessageType{
			Present: rrcgen.BCCHDLSCHMessageTypePresentC1,
			C1: &rrcgen.BCCHDLSCHMessageTypeC1{
				Present: rrcgen.BCCHDLSCHMessageTypeC1PresentSystemInformation,
				SystemInformation: &rrcgen.SystemInformation{
					CriticalExtensions: rrcgen.SystemInformationCriticalExtensions{
						Present:           rrcgen.SystemInformationCriticalExtensionsPresentSystemInformation,
						SystemInformation: &rrcgen.SystemInformationIEs{SibTypeAndInfo: items},
					},
				},
			},
		},
	}
	return msg.MarshalUPER()
}

// optInt64 is an optional configuration value: 0 when the key is absent.
func optInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
