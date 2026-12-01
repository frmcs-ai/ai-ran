// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TestRRCSetupCSIConfigRoundTrip decodes the masterCellGroup this DU
// hands the UE and checks the CSI measurement configuration survives
// the UPER round trip intact.
//
// The UE can only report CSI on a PUCCH resource the report config
// names for its ACTIVE uplink BWP (TS 38.331 CSI-ReportConfig →
// reportConfigType.periodic.pucch-CSI-ResourceList). An empty or
// mis-encoded list makes the UE silently skip every report occasion —
// which is exactly what the live rig showed: OAI's UE evaluated the
// occasion with the right period/offset, then found no PUCCH resource
// for BWP 0 and dropped the report.
func TestRRCSetupCSIConfigRoundTrip(t *testing.T) {
	cfg := oracleRRCSetupConfig(t)
	raw, err := buildSetupCellGroup(cfg)
	if err != nil {
		t.Fatalf("buildSetupCellGroup: %v", err)
	}
	var cg rrcgen.CellGroupConfig
	if err := cg.UnmarshalUPER(raw); err != nil {
		t.Fatalf("UnmarshalUPER(masterCellGroup, %d B): %v", len(raw), err)
	}
	sp := cg.SpCellConfig
	if sp == nil || sp.SpCellConfigDedicated == nil {
		t.Fatal("no spCellConfigDedicated")
	}
	csi := sp.SpCellConfigDedicated.CsiMeasConfig
	if csi == nil || csi.Setup == nil {
		t.Fatal("no csi-MeasConfig after the round trip")
	}
	c := csi.Setup

	if n := len(c.NzpCSIRSResourceToAddModList); n != 1 {
		t.Fatalf("nzp-CSI-RS-ResourceToAddModList = %d entries, want 1", n)
	}
	if n := len(c.NzpCSIRSResourceSetToAddModList); n != 1 {
		t.Fatalf("nzp-CSI-RS-ResourceSetToAddModList = %d entries, want 1", n)
	}
	if n := len(c.CsiResourceConfigToAddModList); n != 1 {
		t.Fatalf("csi-ResourceConfigToAddModList = %d entries, want 1", n)
	}
	if n := len(c.CsiReportConfigToAddModList); n != 1 {
		t.Fatalf("csi-ReportConfigToAddModList = %d entries, want 1", n)
	}

	// The CSI-RS resource must be exactly what the explicit RRC config
	// projects to the scheduler.
	nzp := c.NzpCSIRSResourceToAddModList[0]
	rm := nzp.ResourceMapping
	if rm.FirstOFDMSymbolInTimeDomain != cfg.CSIRSSymbol {
		t.Errorf("CSI-RS firstOFDMSymbolInTimeDomain = %d, want %d (CSI_RS_SYMBOL)",
			rm.FirstOFDMSymbolInTimeDomain, cfg.CSIRSSymbol)
	}
	if int64(nzp.ScramblingID) != cfg.CSIRSScramblingID {
		t.Errorf("CSI-RS scramblingID = %d, want configured %d", nzp.ScramblingID, cfg.CSIRSScramblingID)
	}
	if int64(rm.Density.Present) != cfg.CSIRSDensity {
		t.Errorf("CSI-RS density present = %d, want the configured %d",
			rm.Density.Present, cfg.CSIRSDensity)
	}
	// Ports and row travel together: TS 38.211 Table 7.4.1.5.3-1 puts a
	// given port count on given rows, and a resource whose row does not
	// match its ports is one the UE cannot locate.
	if rm.NrofPorts != cfg.CSIRSNrofPorts {
		t.Errorf("CSI-RS nrofPorts = %d, want the configured %d",
			rm.NrofPorts, cfg.CSIRSNrofPorts)
	}
	if rm.FrequencyDomainAllocation.Other == nil {
		t.Error("the two-port CSI-RS did not survive as the \"other\" " +
			"frequencyDomainAllocation row")
	}
	if rm.FreqBand.NrofRBs != cfg.CSIRSNrofRBs {
		t.Errorf("CSI-RS nrofRBs = %d, want %d", rm.FreqBand.NrofRBs, cfg.CSIRSNrofRBs)
	}
	if nzp.PeriodicityAndOffset == nil ||
		nzp.PeriodicityAndOffset.Present != rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots40 ||
		nzp.PeriodicityAndOffset.Slots40 == nil ||
		*nzp.PeriodicityAndOffset.Slots40 != cfg.CSIRSOffsetSlots {
		t.Errorf("CSI-RS periodicityAndOffset did not survive as slots40/%d", cfg.CSIRSOffsetSlots)
	}

	// The report must be periodic, on the configured slot, and MUST
	// carry a PUCCH resource for the active uplink BWP.
	rep := c.CsiReportConfigToAddModList[0]
	if rep.ReportQuantity.Present != rrcgen.CSIReportConfigReportQuantityPresentCriRIPMICQI {
		t.Errorf("reportQuantity present = %d, want cri-RI-PMI-CQI", rep.ReportQuantity.Present)
	}
	if rep.ReportFreqConfiguration == nil || rep.ReportFreqConfiguration.CqiFormatIndicator == nil {
		t.Fatal("reportFreqConfiguration/cqi-FormatIndicator missing — the UE reports no CQI without it")
	}
	if rep.ReportConfigType.Present != rrcgen.CSIReportConfigReportConfigTypePresentPeriodic ||
		rep.ReportConfigType.Periodic == nil {
		t.Fatal("reportConfigType is not periodic after the round trip")
	}
	per := rep.ReportConfigType.Periodic
	if per.ReportSlotConfig.Present != rrcgen.CSIReportPeriodicityAndOffsetPresentSlots40 ||
		per.ReportSlotConfig.Slots40 == nil || *per.ReportSlotConfig.Slots40 != cfg.CSIReportOffsetSlots {
		t.Errorf("reportSlotConfig did not survive as slots40/%d", cfg.CSIReportOffsetSlots)
	}
	if n := len(per.PucchCSIResourceList); n != 1 {
		t.Fatalf("pucch-CSI-ResourceList = %d entries, want 1 — an empty list makes the UE "+
			"skip every report occasion", n)
	}
	if got := per.PucchCSIResourceList[0].UplinkBandwidthPartId; got != 0 {
		t.Errorf("pucch-CSI-ResourceList[0].uplinkBandwidthPartId = %d, want 0 (the active UL BWP)", got)
	}
	if got := per.PucchCSIResourceList[0].PucchResource; got != 2 {
		t.Errorf("pucch-CSI-ResourceList[0].pucch-Resource = %d, want 2 (the format-2 resource)", got)
	}
}
