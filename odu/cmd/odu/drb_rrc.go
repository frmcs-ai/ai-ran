// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"fmt"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

// buildDRBRLCBearer converts the DU's validated local DRB policy to the
// RLC-BearerConfig carried in CellGroupConfig. Local TS 38.331 v19.3.0
// clauses 5.3.5.6 and 6.3.2 require the UE to establish the RLC bearer from
// this configuration. The conversion is exact: a value outside the checked-in
// ASN.1 enumerations is rejected instead of rounded or replaced by a default.
func buildDRBRLCBearer(drbID, lcid uint8, schedulingRequestID int64, qos config.DRBLogicalChannelResolved, rlc config.DRBRLCResolved) (*rrcgen.RLCBearerConfig, error) {
	pbr, err := enumIndex(uint32(qos.PBRKbps), []uint32{0, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 8192, 16384, 32768, 65536})
	if err != nil {
		return nil, fmt.Errorf("prioritised bit rate: %w", err)
	}
	bucket, err := enumIndex(uint16(qos.BucketSizeDurationMS), []uint16{5, 10, 20, 50, 100, 150, 300, 500, 1000})
	if err != nil {
		return nil, fmt.Errorf("bucket size duration: %w", err)
	}
	if qos.LCID != lcid {
		return nil, fmt.Errorf("resolved LCID %d differs from bearer LCID %d", qos.LCID, lcid)
	}
	if schedulingRequestID < 0 || schedulingRequestID > 7 {
		return nil, fmt.Errorf("scheduling request ID %d is outside TS 38.331 SchedulingRequestId range 0..7", schedulingRequestID)
	}

	drb := rrcgen.DRBIdentity(drbID)
	lcg := int64(qos.LCG)
	srID := rrcgen.SchedulingRequestId(schedulingRequestID)
	bearer := &rrcgen.RLCBearerConfig{
		LogicalChannelIdentity: rrcgen.LogicalChannelIdentity(lcid),
		ServedRadioBearer: &rrcgen.RLCBearerConfigServedRadioBearer{
			Present:     rrcgen.RLCBearerConfigServedRadioBearerPresentDrbIdentity,
			DrbIdentity: &drb,
		},
		MacLogicalChannelConfig: &rrcgen.LogicalChannelConfig{
			UlSpecificParameters: &struct {
				Priority                          int64                       `aper:"valueLB:1,valueUB:16"`
				PrioritisedBitRate                int64                       `aper:"valueLB:0,valueUB:15"`
				BucketSizeDuration                int64                       `aper:"valueLB:0,valueUB:15"`
				AllowedServingCells               []rrcgen.ServCellIndex      `aper:"elemLB:0,elemUB:31,sizeLB:1,sizeUB:31,optional"`
				AllowedSCSList                    []rrcgen.SubcarrierSpacing  `aper:"sizeLB:1,sizeUB:5,optional"`
				MaxPUSCHDuration                  *int64                      `aper:"valueLB:0,valueUB:7,optional"`
				ConfiguredGrantType1Allowed       *int64                      `aper:"valueLB:0,valueUB:0,optional"`
				LogicalChannelGroup               *int64                      `aper:"valueLB:0,valueUB:7,optional"`
				SchedulingRequestID               *rrcgen.SchedulingRequestId `aper:"valueLB:0,valueUB:7,optional"`
				LogicalChannelSRMask              bool
				LogicalChannelSRDelayTimerApplied bool
			}{
				Priority:            int64(qos.Priority),
				PrioritisedBitRate:  int64(pbr),
				BucketSizeDuration:  int64(bucket),
				LogicalChannelGroup: &lcg,
				// Local TS 38.331 V19.3.0 section 6.3.2 says that, when
				// present, schedulingRequestId identifies the scheduling-request
				// configuration applicable to this logical channel. Use the same
				// configured identity as SchedulingRequestConfig and its PUCCH
				// resource; omission leaves the UE with no SR for this DRB.
				SchedulingRequestID: &srID,
			},
		},
	}

	switch rlc.Mode {
	case config.DRBRLCModeAM:
		sn, err := enumIndex(rlc.SNFieldLength, []uint8{12, 18})
		if err != nil {
			return nil, fmt.Errorf("AM SN field length: %w", err)
		}
		tReassembly, err := tReassemblyEnum(rlc.TReassemblyMS)
		if err != nil {
			return nil, err
		}
		tPoll, err := tPollRetransmitEnum(rlc.TPollRetransmitMS)
		if err != nil {
			return nil, err
		}
		tStatus, err := tStatusProhibitEnum(rlc.TStatusProhibitMS)
		if err != nil {
			return nil, err
		}
		pollPDU, err := zeroMeansInfinityEnum(rlc.PollPDU, []uint32{4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, 4096, 6144, 8192, 12288, 16384, 20480, 24576, 28672, 32768, 40960, 49152, 57344, 65536})
		if err != nil {
			return nil, fmt.Errorf("poll PDU: %w", err)
		}
		pollByte, err := zeroMeansInfinityEnum(rlc.PollByteBytes, []uint32{1000, 2000, 5000, 8000, 10000, 15000, 25000, 50000, 75000, 100000, 125000, 250000, 375000, 500000, 750000, 1000000, 1250000, 1500000, 2000000, 3000000, 4000000, 4500000, 5000000, 5500000, 6000000, 6500000, 7000000, 7500000, 8000000, 9000000, 10000000, 11000000, 12000000, 13000000, 14000000, 15000000, 16000000, 17000000, 18000000, 20000000, 25000000, 30000000, 40000000})
		if err != nil {
			return nil, fmt.Errorf("poll byte: %w", err)
		}
		maxRetx, err := enumIndex(rlc.MaxRetxThreshold, []uint32{1, 2, 3, 4, 6, 8, 16, 32})
		if err != nil {
			return nil, fmt.Errorf("maximum retransmission threshold: %w", err)
		}
		snAM := rrcgen.SNFieldLengthAM(sn)
		bearer.RlcConfig = &rrcgen.RLCConfig{
			Present: rrcgen.RLCConfigPresentAm,
			Am: &struct {
				UlAMRLC rrcgen.ULAMRLC
				DlAMRLC rrcgen.DLAMRLC
			}{
				UlAMRLC: rrcgen.ULAMRLC{
					SnFieldLength:    &snAM,
					TPollRetransmit:  rrcgen.TPollRetransmit(tPoll),
					PollPDU:          rrcgen.PollPDU(pollPDU),
					PollByte:         rrcgen.PollByte(pollByte),
					MaxRetxThreshold: int64(maxRetx),
				},
				DlAMRLC: rrcgen.DLAMRLC{
					SnFieldLength:   &snAM,
					TReassembly:     rrcgen.TReassembly(tReassembly),
					TStatusProhibit: rrcgen.TStatusProhibit(tStatus),
				},
			},
		}
	case config.DRBRLCModeUMBidirectional:
		sn, err := enumIndex(rlc.SNFieldLength, []uint8{6, 12})
		if err != nil {
			return nil, fmt.Errorf("UM SN field length: %w", err)
		}
		tReassembly, err := tReassemblyEnum(rlc.TReassemblyMS)
		if err != nil {
			return nil, err
		}
		snUM := rrcgen.SNFieldLengthUM(sn)
		bearer.RlcConfig = &rrcgen.RLCConfig{
			Present: rrcgen.RLCConfigPresentUmBiDirectional,
			UmBiDirectional: &struct {
				UlUMRLC rrcgen.ULUMRLC
				DlUMRLC rrcgen.DLUMRLC
			}{
				UlUMRLC: rrcgen.ULUMRLC{SnFieldLength: &snUM},
				DlUMRLC: rrcgen.DLUMRLC{SnFieldLength: &snUM, TReassembly: rrcgen.TReassembly(tReassembly)},
			},
		}
	default:
		return nil, fmt.Errorf("unsupported RLC mode %q", rlc.Mode)
	}
	return bearer, nil
}

func tReassemblyEnum(v uint32) (int, error) {
	if v <= 100 && v%5 == 0 {
		return int(v / 5), nil
	}
	if v >= 110 && v <= 200 && v%10 == 0 {
		return 20 + int((v-100)/10), nil
	}
	return 0, fmt.Errorf("t-Reassembly %d ms is not representable", v)
}

func tPollRetransmitEnum(v uint32) (int, error) {
	if v >= 5 && v <= 250 && v%5 == 0 {
		return int(v/5 - 1), nil
	}
	idx, err := enumIndex(v, []uint32{300, 350, 400, 450, 500, 800, 1000, 2000, 4000, 1, 2, 3, 4})
	if err != nil {
		return 0, fmt.Errorf("t-PollRetransmit %d ms is not representable", v)
	}
	return 50 + idx, nil
}

func tStatusProhibitEnum(v uint32) (int, error) {
	if v <= 250 && v%5 == 0 {
		return int(v / 5), nil
	}
	idx, err := enumIndex(v, []uint32{300, 350, 400, 450, 500, 800, 1000, 1200, 1600, 2000, 2400})
	if err != nil {
		return 0, fmt.Errorf("t-StatusProhibit %d ms is not representable", v)
	}
	return 51 + idx, nil
}

func zeroMeansInfinityEnum(v uint32, finite []uint32) (int, error) {
	if v == 0 {
		return len(finite), nil
	}
	return enumIndex(v, finite)
}

func enumIndex[T comparable](v T, values []T) (int, error) {
	for i, allowed := range values {
		if v == allowed {
			return i, nil
		}
	}
	return 0, fmt.Errorf("value %v is not representable", v)
}
