// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func TestBuildDRBRLCBearerAMRoundTrip(t *testing.T) {
	bearer, err := buildDRBRLCBearer(1, 4, 3, config.DRBLogicalChannelResolved{
		LCID: 4, LCG: 1, Priority: 2, PBRKbps: 64, BucketSizeDurationMS: 100,
	}, config.DRBRLCResolved{
		Mode: config.DRBRLCModeAM, SNFieldLength: 12, TReassemblyMS: 35,
		TPollRetransmitMS: 45, TStatusProhibitMS: 10, PollPDU: 64,
		PollByteBytes: 125000, MaxRetxThreshold: 8,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	raw, err := bearer.MarshalUPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got rrcgen.RLCBearerConfig
	if err := got.UnmarshalUPER(raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.LogicalChannelIdentity != 4 || got.ServedRadioBearer == nil ||
		got.ServedRadioBearer.DrbIdentity == nil || *got.ServedRadioBearer.DrbIdentity != 1 {
		t.Fatalf("bearer identity lost: %+v", got)
	}
	if got.RlcConfig == nil || got.RlcConfig.Present != rrcgen.RLCConfigPresentAm || got.RlcConfig.Am == nil {
		t.Fatalf("AM configuration lost: %+v", got.RlcConfig)
	}
	if got.RlcConfig.Am.UlAMRLC.SnFieldLength == nil || *got.RlcConfig.Am.UlAMRLC.SnFieldLength != rrcgen.SNFieldLengthAM_Size12 {
		t.Fatalf("AM SN field length lost: %+v", got.RlcConfig.Am.UlAMRLC)
	}
	if got.MacLogicalChannelConfig == nil || got.MacLogicalChannelConfig.UlSpecificParameters == nil ||
		got.MacLogicalChannelConfig.UlSpecificParameters.PrioritisedBitRate != 4 ||
		got.MacLogicalChannelConfig.UlSpecificParameters.BucketSizeDuration != 4 ||
		got.MacLogicalChannelConfig.UlSpecificParameters.SchedulingRequestID == nil ||
		*got.MacLogicalChannelConfig.UlSpecificParameters.SchedulingRequestID != 3 {
		t.Fatalf("MAC logical-channel policy lost: %+v", got.MacLogicalChannelConfig)
	}
}

func TestBuildDRBRLCBearerUMRoundTrip(t *testing.T) {
	bearer, err := buildDRBRLCBearer(2, 5, 6, config.DRBLogicalChannelResolved{
		LCID: 5, LCG: 2, Priority: 5, PBRKbps: 0, BucketSizeDurationMS: 500,
	}, config.DRBRLCResolved{
		Mode: config.DRBRLCModeUMBidirectional, SNFieldLength: 12, TReassemblyMS: 100,
	})
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	raw, err := bearer.MarshalUPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got rrcgen.RLCBearerConfig
	if err := got.UnmarshalUPER(raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got.RlcConfig == nil || got.RlcConfig.Present != rrcgen.RLCConfigPresentUmBiDirectional || got.RlcConfig.UmBiDirectional == nil {
		t.Fatalf("UM configuration lost: %+v", got.RlcConfig)
	}
}

func TestBuildDRBRLCBearerRejectsUnrepresentablePBR(t *testing.T) {
	_, err := buildDRBRLCBearer(1, 4, 0, config.DRBLogicalChannelResolved{
		LCID: 4, LCG: 1, Priority: 2, PBRKbps: 1234, BucketSizeDurationMS: 100,
	}, config.DRBRLCResolved{Mode: config.DRBRLCModeUMBidirectional, SNFieldLength: 12, TReassemblyMS: 100})
	if err == nil {
		t.Fatal("unrepresentable PBR was accepted")
	}
}

func TestBuildDRBRLCBearerRejectsSchedulingRequestIDOutsideSpecRange(t *testing.T) {
	_, err := buildDRBRLCBearer(1, 4, 8, config.DRBLogicalChannelResolved{
		LCID: 4, LCG: 1, Priority: 2, PBRKbps: 64, BucketSizeDurationMS: 100,
	}, config.DRBRLCResolved{
		Mode: config.DRBRLCModeUMBidirectional, SNFieldLength: 12, TReassemblyMS: 100,
	})
	if err == nil {
		t.Fatal("out-of-range scheduling request ID was accepted")
	}
}
