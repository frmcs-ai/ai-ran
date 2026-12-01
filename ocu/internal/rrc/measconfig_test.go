// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rrc

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

func i64(v int64) *int64 { return &v }

func explicitMeasParams(arfcn int64) MeasConfigParams {
	return MeasConfigParams{
		MeasObjectID: 1, ReportConfigID: 1, MeasID: 1,
		SsbARFCN: i64(arfcn), A3Offset: i64(6), Hysteresis: i64(2),
		TimeToTrigger: i64(4), FilterCoeffRSRP: i64(4),
		ReportAmount: i64(0), MaxReportCells: 4,
	}
}

// TestBuildA3MeasConfigRoundTrip — the assembled A3 MeasConfig
// marshals and unmarshals through real UPER with its objects,
// report config, and links intact.
func TestBuildA3MeasConfigRoundTrip(t *testing.T) {
	mc, err := BuildA3MeasConfig(explicitMeasParams(632000))
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	b, err := mc.MarshalUPER()
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var back rrcgen.MeasConfig
	if err := back.UnmarshalUPER(b); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.MeasObjectToAddModList == nil || len(*back.MeasObjectToAddModList) != 1 {
		t.Fatal("meas object list missing")
	}
	mo := (*back.MeasObjectToAddModList)[0].MeasObject
	if mo.MeasObjectNR == nil || mo.MeasObjectNR.SsbFrequency == nil ||
		*mo.MeasObjectNR.SsbFrequency != 632000 {
		t.Errorf("SSB frequency lost: %+v", mo.MeasObjectNR)
	}
	if back.ReportConfigToAddModList == nil || len(*back.ReportConfigToAddModList) != 1 {
		t.Fatal("report config list missing")
	}
	rc := (*back.ReportConfigToAddModList)[0].ReportConfig
	if rc.ReportConfigNR == nil {
		t.Fatal("report config NR missing")
	}
	rt := rc.ReportConfigNR.ReportType
	if rt.Present != rrcgen.ReportConfigNRReportTypePresentEventTriggered ||
		rt.EventTriggered == nil {
		t.Fatalf("report type not eventTriggered: %+v", rt)
	}
	if rt.EventTriggered.EventId.Present != rrcgen.EventTriggerConfigEventIdPresentEventA3 ||
		rt.EventTriggered.EventId.EventA3 == nil {
		t.Fatalf("event is not A3: %+v", rt.EventTriggered.EventId)
	}
	if back.MeasIdToAddModList == nil || len(*back.MeasIdToAddModList) != 1 {
		t.Fatal("meas id list missing")
	}
	link := (*back.MeasIdToAddModList)[0]
	if link.MeasObjectId != 1 || link.ReportConfigId != 1 {
		t.Errorf("meas id link wrong: %+v", link)
	}
}

// TestReconfigurationCarriesMeasConfig — a staged MeasConfig rides
// the next RRCReconfiguration on-air, then the pending slot drains.
func TestReconfigurationCarriesMeasConfig(t *testing.T) {
	const ueID = 42
	l := New()
	l.ensureFSM(ueID) // create the UE context + book

	p := explicitMeasParams(620000)
	p.A3Offset = i64(8)
	p.TimeToTrigger = i64(5)
	mc, err := BuildA3MeasConfig(p)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	l.SetMeasConfig(ueID, mc)

	enc, err := l.encodeReconfiguration(ueID)
	if err != nil {
		t.Fatalf("encodeReconfiguration: %v", err)
	}
	rc := *unwrapDLDCCH(t, enc).RrcReconfiguration
	if rc.CriticalExtensions.Present !=
		rrcgen.RRCReconfigurationCriticalExtensionsPresentRrcReconfiguration {
		t.Fatalf("critical-extension arm = %d, want rrcReconfiguration",
			rc.CriticalExtensions.Present)
	}
	ies := rc.CriticalExtensions.RrcReconfiguration
	if ies == nil || ies.MeasConfig == nil {
		t.Fatal("RRCReconfiguration carries no MeasConfig")
	}
	if ies.MeasConfig.MeasObjectToAddModList == nil ||
		len(*ies.MeasConfig.MeasObjectToAddModList) != 1 {
		t.Error("MeasConfig lost its meas object on-air")
	}

	// Second reconfiguration: pending slot drained → no MeasConfig.
	enc2, err := l.encodeReconfiguration(ueID)
	if err != nil {
		t.Fatalf("second encodeReconfiguration: %v", err)
	}
	rc2 := *unwrapDLDCCH(t, enc2).RrcReconfiguration
	if rc2.CriticalExtensions.RrcReconfiguration != nil &&
		rc2.CriticalExtensions.RrcReconfiguration.MeasConfig != nil {
		t.Error("MeasConfig should have drained after first reconfiguration")
	}
}

func TestBuildA3MeasConfigRequiresEveryPolicyValue(t *testing.T) {
	if _, err := BuildA3MeasConfig(MeasConfigParams{}); err == nil {
		t.Fatal("builder accepted omitted measurement policy")
	}
	p := explicitMeasParams(632000)
	p.Hysteresis = i64(0)
	p.TimeToTrigger = i64(0)
	p.FilterCoeffRSRP = i64(0)
	p.A3Offset = i64(0)
	if _, err := BuildA3MeasConfig(p); err != nil {
		t.Fatalf("explicit legal zero values rejected: %v", err)
	}
}
