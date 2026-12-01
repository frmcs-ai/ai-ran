// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package f1ap

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// The dedicated CellGroupConfig must round-trip through the generated
// codec and carry exactly the PUCCH SR resource + SRS periodicity the
// scheduler allocated.
func TestBuildDedicatedCellGroup(t *testing.T) {
	cfg := DedicatedUECfg{
		SRResourceID: 1, SRPRB: 8, SRStartSym: 13, SRNSym: 1,
		SRInitialCS: 3, SROffsetSlots: 8, SRSOffsetSlots: 7,
	}
	raw, err := BuildDedicatedCellGroup(cfg)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var cg rrcgen.CellGroupConfig
	if err := cg.UnmarshalUPER(raw); err != nil {
		t.Fatalf("cell group round-trip: %v", err)
	}
	if cg.SpCellConfig == nil || cg.SpCellConfig.SpCellConfigDedicated == nil ||
		cg.SpCellConfig.SpCellConfigDedicated.UplinkConfig == nil ||
		cg.SpCellConfig.SpCellConfigDedicated.UplinkConfig.InitialUplinkBWP == nil {
		t.Fatal("uplink dedicated BWP missing")
	}
	ul := cg.SpCellConfig.SpCellConfigDedicated.UplinkConfig.InitialUplinkBWP
	if ul.PucchConfig == nil || ul.SrsConfig == nil {
		t.Fatal("pucch/srs config missing")
	}

	if ul.PucchConfig.Present != rrcgen.SetupReleasePUCCHConfigPresentSetup || ul.PucchConfig.Setup == nil {
		t.Fatal("pucch-Config SetupRelease not 'setup'")
	}
	pucch := *ul.PucchConfig.Setup
	if len(pucch.ResourceToAddModList) != 1 {
		t.Fatalf("want 1 PUCCH resource, got %d", len(pucch.ResourceToAddModList))
	}
	r := pucch.ResourceToAddModList[0]
	if int64(r.StartingPRB) != 8 || r.Format.Present != rrcgen.PUCCHResourceFormatPresentFormat0 {
		t.Fatalf("SR resource mismatch: prb=%d fmt=%d", r.StartingPRB, r.Format.Present)
	}
	f0 := r.Format.Format0
	if f0.InitialCyclicShift != 3 || f0.NrofSymbols != 1 || f0.StartingSymbolIndex != 13 {
		t.Fatalf("format0 mismatch: %+v", f0)
	}
	if len(pucch.SchedulingRequestResourceToAddModList) != 1 {
		t.Fatal("SR scheduling request missing")
	}
	srr := pucch.SchedulingRequestResourceToAddModList[0]
	if srr.PeriodicityAndOffset == nil ||
		srr.PeriodicityAndOffset.Present != rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl40 ||
		srr.PeriodicityAndOffset.Sl40 == nil || *srr.PeriodicityAndOffset.Sl40 != 8 {
		t.Fatalf("SR periodicity mismatch: %+v", srr.PeriodicityAndOffset)
	}
	if len(pucch.DlDataToULACK) != 8 || pucch.DlDataToULACK[0] != 1 || pucch.DlDataToULACK[7] != 8 {
		t.Fatalf("dl-DataToUL-ACK mismatch: %v", pucch.DlDataToULACK)
	}

	if ul.SrsConfig.Present != rrcgen.SetupReleaseSRSConfigPresentSetup || ul.SrsConfig.Setup == nil {
		t.Fatal("srs-Config SetupRelease not 'setup'")
	}
	srs := *ul.SrsConfig.Setup
	if len(srs.SrsResourceToAddModList) != 1 || len(srs.SrsResourceSetToAddModList) != 1 {
		t.Fatal("SRS resource/set missing")
	}
	sr := srs.SrsResourceToAddModList[0]
	if sr.ResourceType.Present != rrcgen.SRSResourceResourceTypePresentPeriodic ||
		sr.ResourceType.Periodic == nil ||
		sr.ResourceType.Periodic.PeriodicityAndOffsetP.Present != rrcgen.SRSPeriodicityAndOffsetPresentSl40 ||
		*sr.ResourceType.Periodic.PeriodicityAndOffsetP.Sl40 != 7 {
		t.Fatalf("SRS periodicity mismatch")
	}
}
