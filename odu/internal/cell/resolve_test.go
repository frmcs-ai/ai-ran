// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cell

import (
	"reflect"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/odu/internal/config"
)

func pointer[T any](v T) *T { return &v }

func validConfig() config.Config {
	return config.Config{
		Radio: config.RadioConfig{
			PCI: pointer(uint16(0)), SCSCommon: pointer(uint8(1)),
			FrameDuplexType: pointer(uint8(1)),
			DLBandwidthMHz:  pointer(uint16(40)), ULBandwidthMHz: pointer(uint16(40)),
			DLFrequencyKHz: pointer(uint32(3600120)), ULFrequencyKHz: pointer(uint32(3600120)),
			DLK0: pointer(uint16(0)), ULK0: pointer(uint16(0)),
			DLGridSize: pointer(uint16(106)), ULGridSize: pointer(uint16(106)),
			NumTxAnt: pointer(uint8(2)), NumRxAnt: pointer(uint8(2)),
			SSBOffsetPointA: pointer(uint16(86)), SSBSubcarrierOff: pointer(uint8(0)),
			SSBPeriod: pointer(uint8(2)), BetaPSS: pointer(uint8(0)),
			SSBSCSKHz:           pointer(uint16(30)),
			PRACHSequenceLength: pointer(uint8(1)), PRACHSubCSpacing: pointer(uint8(1)),
			PRACHConfigIndex: pointer(uint8(85)), PRACHRootSeqIndex: pointer(uint16(0)),
			PRACHZeroCorrConf: pointer(uint8(14)), Msg1FrequencyStart: pointer(uint16(3)),
			PUCCHHoppingID:   pointer(uint16(0)),
			CORESET0BWPStart: pointer(uint16(27)),
			SSBCase:          pointer("C"),
		},
		MIB: config.MIBConfig{
			SSBSubcarrierOffset: pointer(uint8(0)),
			DMRSTypeAPosition:   pointer(uint8(0)),
			Coreset0Index:       pointer(uint8(12)),
			SearchSpace0:        pointer(uint8(0)),
		},
		SIB1: config.SIB1Config{
			OffsetToPointA: pointer(int64(86)), SubcarrierSpacing: pointer(int64(1)),
			CarrierBandwidth: pointer(int64(106)), Coreset0Index: pointer(int64(12)), Band: pointer(int64(78)),
			SearchSpace0:               pointer(int64(0)),
			PrachConfigurationIndex:    pointer(int64(85)),
			ZeroCorrelationZoneConfig:  pointer(int64(14)),
			PrachRootSequenceIndexL139: pointer(int64(0)),
			Msg1FDM:                    pointer(int64(0)), Msg1FrequencyStart: pointer(int64(3)),
			RestrictedSetConfig: pointer(int64(0)), SsbPerRACHOccasion: pointer(int64(3)),
			TotalNumberOfRAPreambles: pointer(int64(0)),
			PucchHoppingID:           pointer(int64(0)),
			TDDPeriodicity:           pointer(int64(0)), TDDPeriodicityV1530: pointer(int64(0)),
			TDDDLSlots: pointer(int64(3)), TDDDLSymbols: pointer(int64(10)),
			TDDULSlots: pointer(int64(2)), TDDULSymbols: pointer(int64(2)),
			TDDPattern2Present:          pointer(true),
			TDDPattern2Periodicity:      pointer(int64(4)),
			TDDPattern2PeriodicityV1530: pointer(int64(-1)),
			TDDPattern2DLSlots:          pointer(int64(4)), TDDPattern2DLSymbols: pointer(int64(0)),
			TDDPattern2ULSlots: pointer(int64(0)), TDDPattern2ULSymbols: pointer(int64(0)),
			SSBPeriodicity: pointer(int64(2)), SSBPositionsInBurst: pointer(uint64(0x80)),
			SSPBCHBlockPower:     pointer(int64(-25)),
			NTimingAdvanceOffset: pointer(uint32(25600)),
		},
	}
}

func TestResolveDerivesCoherentCell(t *testing.T) {
	p, err := Resolve(validConfig())
	if err != nil {
		t.Fatalf("Resolve() error = %v", err)
	}

	if p.PhysCellID != 0 || p.DLK0 != 0 || p.ULK0 != 0 {
		t.Fatalf("unexpected identity/grid offsets: %+v", p)
	}
	if p.SSBMask != [2]uint32{0x80000000, 0} {
		t.Fatalf("SSBMask = %#v, want MSB-first SSB #0", p.SSBMask)
	}
	if p.NumPRACHFdOccasions != 1 || p.NumRootSequences != 22 || p.PRACHK1 != 3 {
		t.Fatalf("unexpected PRACH derivation: FDM=%d roots=%d k1=%d",
			p.NumPRACHFdOccasions, p.NumRootSequences, p.PRACHK1)
	}
	if got := p.UnusedRootSequences; len(got) != 116 || got[0] != 22 || got[len(got)-1] != 137 {
		t.Fatalf("unused L139 roots = len %d, first/last %d/%d; want 116, 22/137",
			len(got), got[0], got[len(got)-1])
	}
	if p.CORESET0BWPStart != 27 || p.CORESET0BWPSize != 48 || p.CORESET0Index != 12 {
		t.Fatalf("unexpected CORESET#0: start=%d size=%d index=%d",
			p.CORESET0BWPStart, p.CORESET0BWPSize, p.CORESET0Index)
	}
	if p.TDDPeriod != 6 || p.SlotsPerPeriod != 10 || p.SlotsPerFrame != 20 {
		t.Fatalf("unexpected TDD dimensions: enum=%d period=%d frame=%d",
			p.TDDPeriod, p.SlotsPerPeriod, p.SlotsPerFrame)
	}
	wantDir := []uint8{SlotDL, SlotDL, SlotDL, SlotFlexible, SlotUL, SlotUL, SlotDL, SlotDL, SlotDL, SlotDL}
	if !reflect.DeepEqual(p.SlotDir, wantDir) {
		t.Fatalf("SlotDir = %v, want %v", p.SlotDir, wantDir)
	}
	if len(p.SlotConfig) != MaxSlots*SymbolsPerSlot {
		t.Fatalf("len(SlotConfig) = %d, want %d", len(p.SlotConfig), MaxSlots*SymbolsPerSlot)
	}
	wantSpecial := []uint8{
		SlotDL, SlotDL, SlotDL, SlotDL, SlotDL, SlotDL, SlotDL,
		SlotDL, SlotDL, SlotDL, SlotFlexible, SlotFlexible, SlotUL, SlotUL,
	}
	for _, slot := range []int{3, 13, 23, 73} {
		got := p.SlotConfig[slot*SymbolsPerSlot : (slot+1)*SymbolsPerSlot]
		if !reflect.DeepEqual(got, wantSpecial) {
			t.Fatalf("slot %d symbols = %v, want %v", slot, got, wantSpecial)
		}
	}
	// TS 38.213 11.1: the leading downlink symbols per slot of the period.
	if want := []uint8{14, 14, 14, 10, 0, 0, 14, 14, 14, 14}; !reflect.DeepEqual(p.SlotDLSymbols, want) {
		t.Fatalf("SlotDLSymbols = %v, want %v", p.SlotDLSymbols, want)
	}
}

func TestResolveRejectsN78RFContradictionBeforeProjection(t *testing.T) {
	cfg := validConfig()
	cfg.SIB1.Band = pointer(int64(78))
	cfg.Radio.ChannelRasterKHz = pointer(uint16(30))
	cfg.Radio.ARFCNDL = pointer(uint32(640009))
	if _, err := Resolve(cfg); err == nil || !strings.Contains(err.Error(), "n78 30 kHz raster") {
		t.Fatalf("Resolve accepted off-raster n78 RF intent: %v", err)
	}
}

func TestResolveAcceptsSupportedMu1CarrierProfiles(t *testing.T) {
	for _, tc := range []struct {
		name string
		mhz  uint16
		rbs  uint16
	}{
		{name: "OAI 40 MHz", mhz: 40, rbs: 106},
		{name: "reference 100 MHz", mhz: 100, rbs: 273},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := validConfig()
			cfg.Radio.DLBandwidthMHz = pointer(tc.mhz)
			cfg.Radio.ULBandwidthMHz = pointer(tc.mhz)
			cfg.Radio.DLGridSize = pointer(tc.rbs)
			cfg.Radio.ULGridSize = pointer(tc.rbs)
			cfg.SIB1.CarrierBandwidth = pointer(int64(tc.rbs))
			if _, err := Resolve(cfg); err != nil {
				t.Fatalf("Resolve() error = %v", err)
			}
		})
	}
}

func TestResolveRejectsMissingConflictingAndUnsupportedInputs(t *testing.T) {
	tests := []struct {
		name string
		edit func(*config.Config)
		want string
	}{
		{"missing direct", func(c *config.Config) { c.Radio.BetaPSS = nil }, "radio.beta_pss"},
		{"kSSB conflict", func(c *config.Config) { c.MIB.SSBSubcarrierOffset = pointer(uint8(1)) }, "configuration conflict"},
		{"PRACH conflict", func(c *config.Config) { c.SIB1.PrachConfigurationIndex = pointer(int64(84)) }, "configuration conflict"},
		{"SSB period conflict", func(c *config.Config) { c.SIB1.SSBPeriodicity = pointer(int64(3)) }, "configuration conflict"},
		{"CORESET index conflict", func(c *config.Config) { c.SIB1.Coreset0Index = pointer(int64(11)) }, "configuration conflict"},
		{"unsupported numerology", func(c *config.Config) { c.Radio.SCSCommon = pointer(uint8(0)) }, "slot clock is fixed at 20 slots/frame"},
		{"TDD frequency mismatch", func(c *config.Config) { c.Radio.ULFrequencyKHz = pointer(uint32(3600150)) }, "radio.dl_frequency_khz"},
		{"TDD bandwidth mismatch", func(c *config.Config) { c.Radio.ULBandwidthMHz = pointer(uint16(100)) }, "radio.dl_bandwidth_mhz"},
		{"TDD grid mismatch", func(c *config.Config) { c.Radio.ULGridSize = pointer(uint16(273)) }, "radio.dl_grid_size"},
		{"unsupported TX topology", func(c *config.Config) { c.Radio.NumTxAnt = pointer(uint8(1)) }, "qualified profile is 2x2"},
		{"unsupported RX topology", func(c *config.Config) { c.Radio.NumRxAnt = pointer(uint8(4)) }, "qualified profile is 2x2"},
		{"unsupported carrier bandwidth", func(c *config.Config) {
			c.Radio.DLBandwidthMHz = pointer(uint16(35))
			c.Radio.ULBandwidthMHz = pointer(uint16(35))
		}, "outside the supported mu=1 FR1 carrier profiles"},
		{"bandwidth grid mismatch", func(c *config.Config) {
			c.Radio.DLGridSize = pointer(uint16(273))
			c.Radio.ULGridSize = pointer(uint16(273))
			c.SIB1.CarrierBandwidth = pointer(int64(273))
		}, "40 MHz at mu=1 requires 106 RB"},
		{"long PRACH", func(c *config.Config) { c.Radio.PRACHSequenceLength = pointer(uint8(0)) }, "only the short L139"},
		{"long PRACH index row", func(c *config.Config) {
			c.Radio.PRACHConfigIndex = pointer(uint8(0))
			c.SIB1.PrachConfigurationIndex = pointer(int64(0))
		}, "long L839 PRACH format"},
		{"combined PRACH index row", func(c *config.Config) {
			c.Radio.PRACHConfigIndex = pointer(uint8(226))
			c.SIB1.PrachConfigurationIndex = pointer(int64(226))
		}, "combined A/B PRACH format"},
		{"restricted PRACH", func(c *config.Config) { c.SIB1.RestrictedSetConfig = pointer(int64(1)) }, "only unrestricted"},
		{"multiple PRACH FD occasions", func(c *config.Config) { c.SIB1.Msg1FDM = pointer(int64(1)) }, "one per-FD-occasion parameter group"},
		{"fewer than 64 PRACH preambles", func(c *config.Config) { c.SIB1.TotalNumberOfRAPreambles = pointer(int64(32)) }, "generates all 64 preambles"},
		{"empty SSB bitmap", func(c *config.Config) { c.SIB1.SSBPositionsInBurst = pointer(uint64(0)) }, "non-empty inOneGroup bitmap"},
		{"SSB case for another SCS", func(c *config.Config) { c.Radio.SSBCase = pointer("A") }, "configuration conflict"},
		{"searchSpaceZero conflict", func(c *config.Config) { c.SIB1.SearchSpace0 = pointer(int64(1)) }, "configuration conflict"},
		{"CORESET start conflict", func(c *config.Config) { c.Radio.CORESET0BWPStart = pointer(uint16(28)) }, "configuration conflict"},
		{"CORESET exceeds grid", func(c *config.Config) {
			c.Radio.SSBOffsetPointA = pointer(uint16(300))
			c.SIB1.OffsetToPointA = pointer(int64(300))
			c.Radio.CORESET0BWPStart = nil
		}, "exceeds DL grid"},
		{"msg1 frequency start too large", func(c *config.Config) {
			c.Radio.Msg1FrequencyStart = pointer(uint16(275))
			c.SIB1.Msg1FrequencyStart = pointer(int64(275))
		}, "outside the 38.331 range 0..274"},
		{"combined TDD over 10 ms", func(c *config.Config) {
			c.SIB1.TDDPeriodicity = pointer(int64(7))
			c.SIB1.TDDPeriodicityV1530 = pointer(int64(-1))
			c.SIB1.TDDDLSlots = pointer(int64(20))
			c.SIB1.TDDDLSymbols = pointer(int64(0))
			c.SIB1.TDDULSlots = pointer(int64(0))
			c.SIB1.TDDULSymbols = pointer(int64(0))
			c.SIB1.TDDPattern2Periodicity = pointer(int64(0))
			c.SIB1.TDDPattern2DLSlots = pointer(int64(1))
		}, "exceeds the current 10-ms scheduler limit"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validConfig()
			tt.edit(&cfg)
			_, err := Resolve(cfg)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Resolve() error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestNumRootSequencesL139MatchesTS38211Table63317(t *testing.T) {
	want := [16]uint8{64, 1, 2, 3, 4, 5, 6, 7, 8, 8, 10, 11, 13, 16, 22, 32}
	for zeroCorr, wantRoots := range want {
		if got := numRootSequencesL139(uint8(zeroCorr)); got != wantRoots {
			t.Fatalf("zeroCorrelationZoneConfig %d: roots=%d, want %d",
				zeroCorr, got, wantRoots)
		}
	}
}

func TestUnusedRootSequencesL139ComplementsWrappedUsedSet(t *testing.T) {
	got, err := unusedRootSequencesL139(130, 22, 1)
	if err != nil {
		t.Fatalf("unusedRootSequencesL139() error = %v", err)
	}
	if len(got) != 116 || got[0] != 14 || got[len(got)-1] != 129 {
		t.Fatalf("wrapped unused roots = len %d, first/last %d/%d; want 116, 14/129",
			len(got), got[0], got[len(got)-1])
	}

	seen := [logicalRootsL139]bool{}
	for _, root := range got {
		if root >= logicalRootsL139 {
			t.Fatalf("unused root %d is outside the L139 logical-root domain", root)
		}
		if seen[root] {
			t.Fatalf("unused root %d appears more than once", root)
		}
		seen[root] = true
	}
	for i := uint16(0); i < 22; i++ {
		used := (130 + i) % logicalRootsL139
		if seen[used] {
			t.Fatalf("used logical root %d leaked into the unused-root list", used)
		}
	}
}

func TestUnusedRootSequencesL139RejectsUnsupportedInputs(t *testing.T) {
	tests := []struct {
		name     string
		start    uint16
		used, fd uint8
	}{
		{"multiple FD occasions", 0, 22, 2},
		{"no used roots", 0, 0, 1},
		{"no unused roots", 0, 138, 1},
		{"start outside L139", 138, 1, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := unusedRootSequencesL139(tt.start, tt.used, tt.fd); err == nil {
				t.Fatal("unusedRootSequencesL139() accepted unsupported inputs")
			}
		})
	}
}

func TestResolveRejectsReservedCORESET0Row(t *testing.T) {
	cfg := validConfig()
	cfg.Radio.SSBSCSKHz = pointer(uint16(15))
	cfg.MIB.Coreset0Index = pointer(uint8(14))
	cfg.SIB1.Coreset0Index = pointer(int64(14))
	// TS 38.213 Table 13-2 ({15,30} kHz) reserves index 14.
	_, err := Resolve(cfg)
	if err == nil || !strings.Contains(err.Error(), "reserved") {
		t.Fatalf("Resolve() error = %v, want reserved-row rejection", err)
	}
}
