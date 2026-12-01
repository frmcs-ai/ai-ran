// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sib

import (
	"testing"

	rrcgen "github.com/mmt/mmt-studio-gnb/codecs/gen/rrc"
)

// TestRRCSetupUCIOnPUSCHRoundTrip decodes the masterCellGroup this DU
// hands the UE and checks that PUSCH-Config carries uci-OnPUSCH with
// betaOffsets = semiStatic, every index present, and scaling: what the
// UE applies when it multiplexes its HARQ-ACK or CSI on a PUSCH (local
// TS 38.213 9.3: "the UE applies the ... values that are provided by
// betaOffsets = 'semiStatic' for DCI formats 0_0/0_1/0_3"), and what the
// scheduler's PUSCH PDUs carry in their puschUci part. With semiStatic the
// DCI 0_1 has no beta_offset indicator (TS 38.212 7.3.1.1.2), which is
// the DCI the scheduler builds.
func TestRRCSetupUCIOnPUSCHRoundTrip(t *testing.T) {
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
	if sp == nil || sp.SpCellConfigDedicated == nil || sp.SpCellConfigDedicated.UplinkConfig == nil ||
		sp.SpCellConfigDedicated.UplinkConfig.InitialUplinkBWP == nil {
		t.Fatal("no initialUplinkBWP after the round trip")
	}
	pc := sp.SpCellConfigDedicated.UplinkConfig.InitialUplinkBWP.PuschConfig
	if pc == nil || pc.Setup == nil {
		t.Fatal("no pusch-Config after the round trip")
	}
	u := pc.Setup.UciOnPUSCH
	if u == nil || u.Present != rrcgen.SetupReleaseUCIOnPUSCHPresentSetup || u.Setup == nil {
		t.Fatal("no uci-OnPUSCH setup after the round trip")
	}
	if u.Setup.Scaling != cfg.UCIOnPUSCHScaling {
		t.Errorf("uci-OnPUSCH scaling = %d, want %d", u.Setup.Scaling, cfg.UCIOnPUSCHScaling)
	}
	b := u.Setup.BetaOffsets
	if b == nil || b.Present != rrcgen.UCIOnPUSCHBetaOffsetsPresentSemiStatic || b.SemiStatic == nil {
		t.Fatal("betaOffsets is not semiStatic after the round trip")
	}
	for _, c := range []struct {
		name string
		got  *int64
		want int64
	}{
		{"betaOffsetACK-Index1", b.SemiStatic.BetaOffsetACKIndex1, cfg.BetaOffsetACKIndex1},
		{"betaOffsetACK-Index2", b.SemiStatic.BetaOffsetACKIndex2, cfg.BetaOffsetACKIndex2},
		{"betaOffsetACK-Index3", b.SemiStatic.BetaOffsetACKIndex3, cfg.BetaOffsetACKIndex3},
		{"betaOffsetCSI-Part1-Index1", b.SemiStatic.BetaOffsetCSIPart1Index1, cfg.BetaOffsetCSIPart1Index1},
		{"betaOffsetCSI-Part1-Index2", b.SemiStatic.BetaOffsetCSIPart1Index2, cfg.BetaOffsetCSIPart1Index2},
		{"betaOffsetCSI-Part2-Index1", b.SemiStatic.BetaOffsetCSIPart2Index1, cfg.BetaOffsetCSIPart2Index1},
		{"betaOffsetCSI-Part2-Index2", b.SemiStatic.BetaOffsetCSIPart2Index2, cfg.BetaOffsetCSIPart2Index2},
	} {
		if c.got == nil {
			t.Errorf("%s absent after the round trip", c.name)
		} else if *c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, *c.got, c.want)
		}
	}
	// The projection the scheduler receives carries the same values.
	rrc, broadcast, policy := deployedRadioInputs(t)
	out, err := RadioResourcesToUEConfig(rrc, broadcast, policy)
	if err != nil {
		t.Fatalf("RadioResourcesToUEConfig: %v", err)
	}
	for k, want := range map[string]int64{
		"uci-on-pusch-scaling": rrc.UCIOnPUSCHScaling, "beta-offset-ack-index1": rrc.BetaOffsetACKIndex1,
		"beta-offset-ack-index3": rrc.BetaOffsetACKIndex3, "beta-offset-csi-part1-index2": rrc.BetaOffsetCSIPart1Index2,
	} {
		if out[k] != want {
			t.Errorf("radio projection %s = %d, want %d", k, out[k], want)
		}
	}
}
