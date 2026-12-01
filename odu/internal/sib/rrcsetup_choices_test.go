package sib

import (
	"strings"
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func TestRRCSetupCSIAlternatePeriodsRoundTrip(t *testing.T) {
	in := referenceRRCDedicated()
	in.CSIRSSymbol = i64(7)
	in.CSIRSPeriodSlots = i64(32)
	in.CSIRSOffsetSlots = i64(31)
	in.CSIRSScramblingID = i64(321)
	in.CSIReportPeriodSlots = i64(20)
	in.CSIReportOffsetSlots = i64(19)
	in.SRPeriodSlots = i64(20)
	in.SROffsetSlots = i64(19)
	in.DedicatedSearchSpaceMonitoringSymbols = u64(0x1000)
	in.DedicatedSearchSpaceMonitoringSlots = i64(2) // TS 38.331 sl4 arm.
	in.DedicatedSearchSpaceMonitoringOffset = i64(3)

	cfg, err := RRCSetupConfigFrom(in)
	if err != nil {
		t.Fatalf("RRCSetupConfigFrom alternate profile: %v", err)
	}
	if cfg, err = cfg.WithDLDataToULACKList([]int64{6, 7, 8, 9, 10, 11, 12, 13}); err != nil { // the dl-DataToUL-ACK of the captured Msg4 the pinned bytes come from
		t.Fatal(err)
	}
	raw, err := buildSetupCellGroup(cfg)
	if err != nil {
		t.Fatalf("buildSetupCellGroup alternate profile: %v", err)
	}
	var cg rrcgen.CellGroupConfig
	if err := cg.UnmarshalUPER(raw); err != nil {
		t.Fatalf("UnmarshalUPER alternate profile: %v", err)
	}
	csi := cg.SpCellConfig.SpCellConfigDedicated.CsiMeasConfig.Setup
	nzp := csi.NzpCSIRSResourceToAddModList[0]
	if nzp.ResourceMapping.FirstOFDMSymbolInTimeDomain != 7 {
		t.Errorf("firstOFDMSymbolInTimeDomain=%d, want 7", nzp.ResourceMapping.FirstOFDMSymbolInTimeDomain)
	}
	if nzp.ScramblingID != rrcgen.ScramblingId(321) {
		t.Errorf("scramblingID=%d, want 321", nzp.ScramblingID)
	}
	if p := nzp.PeriodicityAndOffset; p == nil ||
		p.Present != rrcgen.CSIResourcePeriodicityAndOffsetPresentSlots32 ||
		p.Slots32 == nil || *p.Slots32 != 31 {
		t.Errorf("CSI resource periodicity did not round-trip as slots32/31: %+v", p)
	}
	rep := csi.CsiReportConfigToAddModList[0].ReportConfigType.Periodic
	if rep == nil ||
		rep.ReportSlotConfig.Present != rrcgen.CSIReportPeriodicityAndOffsetPresentSlots20 ||
		rep.ReportSlotConfig.Slots20 == nil || *rep.ReportSlotConfig.Slots20 != 19 {
		t.Errorf("CSI report periodicity did not round-trip as slots20/19: %+v", rep)
	}

	ul := cg.SpCellConfig.SpCellConfigDedicated.UplinkConfig.InitialUplinkBWP
	pucch := ul.PucchConfig.Setup
	srr := pucch.SchedulingRequestResourceToAddModList[0]
	if srr.SchedulingRequestID != rrcgen.SchedulingRequestId(cfg.SchedulingRequestID) {
		t.Errorf("SR resource ID mapping=%d, want configured schedulingRequestID %d", srr.SchedulingRequestID, cfg.SchedulingRequestID)
	}
	if p := srr.PeriodicityAndOffset; p == nil ||
		p.Present != rrcgen.SchedulingRequestResourceConfigPeriodicityAndOffsetPresentSl20 ||
		p.Sl20 == nil || *p.Sl20 != 19 {
		t.Errorf("SR periodicity did not round-trip as sl20/19: %+v", p)
	}

	ss, err := commonSearchSpace(4, cfg.SearchSpaceAL4Candidates,
		cfg.DedicatedSearchSpaceMonitoringSymbols,
		cfg.DedicatedSearchSpaceMonitoringSlots,
		cfg.DedicatedSearchSpaceMonitoringOffset)
	if err != nil {
		t.Fatalf("commonSearchSpace alternate profile: %v", err)
	}
	if p := ss.MonitoringSlotPeriodicityAndOffset; p == nil ||
		p.Present != rrcgen.SearchSpaceMonitoringSlotPeriodicityAndOffsetPresentSl4 ||
		p.Sl4 == nil || *p.Sl4 != 3 {
		t.Errorf("dedicated SearchSpace did not use configured sl4/3: %+v", p)
	}
}

func TestRRCSetupRejectsSchedulingRequestIDOutsideSpecRange(t *testing.T) {
	for _, bad := range []int64{-1, 8} {
		in := referenceRRCDedicated()
		in.SchedulingRequestID = i64(bad)
		if _, err := RRCSetupConfigFrom(in); err == nil || !strings.Contains(err.Error(), "scheduling_request_id") {
			t.Errorf("scheduling_request_id=%d error=%v, want named range rejection", bad, err)
		}
	}
}

func TestRRCSetupPUSCHDMRSMatchesConfiguredMappingType(t *testing.T) {
	cfg := oracleRRCSetupConfig(t)
	raw, err := buildSetupCellGroup(cfg)
	if err != nil {
		t.Fatalf("buildSetupCellGroup: %v", err)
	}
	var cg rrcgen.CellGroupConfig
	if err := cg.UnmarshalUPER(raw); err != nil {
		t.Fatalf("UnmarshalUPER(masterCellGroup, %d B): %v", len(raw), err)
	}
	ul := cg.SpCellConfig.SpCellConfigDedicated.UplinkConfig.InitialUplinkBWP
	if ul == nil || ul.PuschConfig == nil || ul.PuschConfig.Setup == nil {
		t.Fatal("no initialUplinkBWP PUSCH-Config after the round trip")
	}
	pusch := ul.PuschConfig.Setup
	a := pusch.DmrsUplinkForPUSCHMappingTypeA
	if a == nil || a.Present != rrcgen.SetupReleaseDMRSUplinkConfigPresentSetup || a.Setup == nil {
		t.Fatalf("mapping-type-A DMRS setup is absent: %+v", a)
	}
	if pusch.DmrsUplinkForPUSCHMappingTypeB != nil {
		t.Fatal("mapping-type-B DMRS setup was advertised although the configured scheduler adapter rejects mapping type B")
	}
}

func TestRRCDedicatedRejectsOutOfSpecCSIAndSearchSpaceChoices(t *testing.T) {
	checks := []struct {
		name   string
		want   string
		mutate func(*config.RRCDedicatedConfig)
	}{
		{"CSI-RS symbol", "csi_rs_symbol", func(c *config.RRCDedicatedConfig) { c.CSIRSSymbol = i64(14) }},
		{"CSI-RS scrambling ID", "csi_rs_scrambling_id", func(c *config.RRCDedicatedConfig) { c.CSIRSScramblingID = i64(1024) }},
		{"CSI-RS period choice", "csi_rs_period_slots", func(c *config.RRCDedicatedConfig) { c.CSIRSPeriodSlots = i64(6) }},
		{"CSI-RS offset", "csi_rs_offset_slots", func(c *config.RRCDedicatedConfig) { c.CSIRSOffsetSlots = i64(40) }},
		{"CSI report period choice", "csi_report_period_slots", func(c *config.RRCDedicatedConfig) { c.CSIReportPeriodSlots = i64(32) }},
		{"CSI report offset", "csi_report_offset_slots", func(c *config.RRCDedicatedConfig) { c.CSIReportOffsetSlots = i64(40) }},
		{"SR period choice", "sr_period_slots", func(c *config.RRCDedicatedConfig) { c.SRPeriodSlots = i64(3) }},
		{"SR offset", "sr_offset_slots", func(c *config.RRCDedicatedConfig) { c.SROffsetSlots = i64(40) }},
		{"SearchSpace bitmap width", "monitoringSymbolsWithinSlot", func(c *config.RRCDedicatedConfig) { c.DedicatedSearchSpaceMonitoringSymbols = u64(0x4000) }},
		{"SearchSpace period branch", "monitoringSlotPeriodicityAndOffset", func(c *config.RRCDedicatedConfig) { c.DedicatedSearchSpaceMonitoringSlots = i64(15) }},
		{"SearchSpace sl1 offset", "monitoring slot offset", func(c *config.RRCDedicatedConfig) { c.DedicatedSearchSpaceMonitoringOffset = i64(1) }},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			in := referenceRRCDedicated()
			tc.mutate(&in)
			_, err := RRCSetupConfigFrom(in)
			if err == nil {
				t.Fatal("out-of-spec value was accepted")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not name %q", err, tc.want)
			}
		})
	}
}

func TestCSIFrequencyAllocationRejectsBitmapWiderThanChoice(t *testing.T) {
	cfg := oracleRRCSetupConfig(t)
	cfg.CSIRSFreqDomainRow = 0
	cfg.CSIRSFreqDomainBitmap = 1 << 6
	if _, err := buildSetupCellGroup(cfg); err == nil {
		t.Fatal("7-bit bitmap was accepted for TS 38.331 six-bit other arm")
	}
}
