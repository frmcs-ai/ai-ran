// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestDRBLogicalChannelPolicyPreservesExplicitZero(t *testing.T) {
	const data = `lcid_offset: 3
default_lcg: 0
default_priority: 8
non_gbr_pbr_kbps: 0
bucket_size_duration_ms: 100
five_qi_rules: []
`
	var got DRBLogicalChannelPolicy
	if err := yaml.Unmarshal([]byte(data), &got); err != nil {
		t.Fatal(err)
	}
	if got.DefaultLCG == nil || *got.DefaultLCG != 0 {
		t.Fatalf("default_lcg presence/value = %v, want explicit 0", got.DefaultLCG)
	}
	if got.NonGBRPBRKbps == nil || *got.NonGBRPBRKbps != 0 {
		t.Fatalf("non_gbr_pbr_kbps presence/value = %v, want explicit 0", got.NonGBRPBRKbps)
	}
	if got.FiveQIRules == nil || len(*got.FiveQIRules) != 0 {
		t.Fatalf("five_qi_rules = %#v, want explicit empty list", got.FiveQIRules)
	}
	if err := got.Validate(); err != nil {
		t.Fatalf("explicit-zero policy rejected: %v", err)
	}
}

func TestDRBLogicalChannelPolicyRequiresEveryKey(t *testing.T) {
	tests := []struct {
		name string
		drop func(*DRBLogicalChannelPolicy)
		want string
	}{
		{"lcid offset", func(p *DRBLogicalChannelPolicy) { p.LCIDOffset = nil }, "lcid_offset is required"},
		{"default lcg", func(p *DRBLogicalChannelPolicy) { p.DefaultLCG = nil }, "default_lcg is required"},
		{"default priority", func(p *DRBLogicalChannelPolicy) { p.DefaultPriority = nil }, "default_priority is required"},
		{"non-GBR PBR", func(p *DRBLogicalChannelPolicy) { p.NonGBRPBRKbps = nil }, "non_gbr_pbr_kbps is required"},
		{"bucket duration", func(p *DRBLogicalChannelPolicy) { p.BucketSizeDurationMS = nil }, "bucket_size_duration_ms is required"},
		{"5QI rules", func(p *DRBLogicalChannelPolicy) { p.FiveQIRules = nil }, "five_qi_rules is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validDRBLogicalChannelPolicy()
			tt.drop(&p)
			if err := p.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tt.want)
			}
		})
	}
}

func TestDRBLogicalChannelPolicyRejectsInvalidAndAmbiguousRanges(t *testing.T) {
	tests := []struct {
		name   string
		change func(*DRBLogicalChannelPolicy)
		want   string
	}{
		{"reserved lcid", func(p *DRBLogicalChannelPolicy) { p.LCIDOffset = u8ptr(2) }, "lcid_offset"},
		{"lcg", func(p *DRBLogicalChannelPolicy) { p.DefaultLCG = u8ptr(8) }, "default_lcg"},
		{"priority", func(p *DRBLogicalChannelPolicy) { p.DefaultPriority = u8ptr(0) }, "default_priority"},
		{"bucket", func(p *DRBLogicalChannelPolicy) { p.BucketSizeDurationMS = u16ptr(25) }, "bucket_size_duration_ms"},
		{"reversed", func(p *DRBLogicalChannelPolicy) {
			(*p.FiveQIRules)[0].MinFiveQI = u8ptr(10)
			(*p.FiveQIRules)[0].MaxFiveQI = u8ptr(9)
		}, "must not exceed"},
		{"overlap", func(p *DRBLogicalChannelPolicy) {
			*p.FiveQIRules = append(*p.FiveQIRules, FiveQIRangeRule{
				MinFiveQI: u8ptr(84), MaxFiveQI: u8ptr(90),
				LCG: u8ptr(1), Priority: u8ptr(1),
			})
		}, "overlaps"},
		{"missing rule field", func(p *DRBLogicalChannelPolicy) {
			(*p.FiveQIRules)[0].LCG = nil
		}, ".lcg is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := validDRBLogicalChannelPolicy()
			tt.change(&p)
			if err := p.Validate(); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want error containing %q", err, tt.want)
			}
		})
	}
}

func TestDRBLogicalChannelPolicyResolve(t *testing.T) {
	p := validDRBLogicalChannelPolicy()
	tests := []struct {
		name          string
		drbID, fiveQI uint8
		gbr           uint32
		want          DRBLogicalChannelResolved
	}{
		{
			name: "URLLC range and non-GBR PBR", drbID: 1, fiveQI: 82,
			want: DRBLogicalChannelResolved{
				LCID: 4, LCG: 1, Priority: 2, PBRKbps: 64, BucketSizeDurationMS: 100,
			},
		},
		{
			name: "default and GBR", drbID: 2, fiveQI: 9, gbr: 1234,
			want: DRBLogicalChannelResolved{
				LCID: 5, LCG: 3, Priority: 8, PBRKbps: 1234, BucketSizeDurationMS: 100,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := p.Resolve(tt.drbID, tt.fiveQI, tt.gbr)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("Resolve() = %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestDRBLogicalChannelPolicyResolveRejectsInvalidDRBMapping(t *testing.T) {
	p := validDRBLogicalChannelPolicy()
	for _, drbID := range []uint8{0, 30, 33} {
		if _, err := p.Resolve(drbID, 9, 0); err == nil {
			t.Errorf("Resolve(drbID=%d) succeeded, want error", drbID)
		}
	}
}

func validDRBLogicalChannelPolicy() DRBLogicalChannelPolicy {
	rules := []FiveQIRangeRule{
		{MinFiveQI: u8ptr(1), MaxFiveQI: u8ptr(4), LCG: u8ptr(2), Priority: u8ptr(4)},
		{MinFiveQI: u8ptr(5), MaxFiveQI: u8ptr(5), LCG: u8ptr(3), Priority: u8ptr(3)},
		{MinFiveQI: u8ptr(65), MaxFiveQI: u8ptr(67), LCG: u8ptr(2), Priority: u8ptr(4)},
		{MinFiveQI: u8ptr(82), MaxFiveQI: u8ptr(85), LCG: u8ptr(1), Priority: u8ptr(2)},
	}
	return DRBLogicalChannelPolicy{
		LCIDOffset:           u8ptr(3),
		DefaultLCG:           u8ptr(3),
		DefaultPriority:      u8ptr(8),
		NonGBRPBRKbps:        u32ptr(64),
		BucketSizeDurationMS: u16ptr(100),
		FiveQIRules:          &rules,
	}
}

func u8ptr(v uint8) *uint8    { return &v }
func u16ptr(v uint16) *uint16 { return &v }
func u32ptr(v uint32) *uint32 { return &v }

func TestBridgePHYCapabilityFalseIsPresent(t *testing.T) {
	f := false
	cfg := Config{Bridge: BridgeConfig{
		NFAPIPhySupportsSRS:        &f,
		NFAPIPhySupportsCSIRS:      &f,
		NFAPIPhySupportsPRS:        &f,
		NFAPIPhySupportsPUCCH:      &f,
		NFAPIPhySupportsUCIOnPUSCH: &f,
	}}
	err := cfg.ValidateRuntime()
	if err == nil {
		t.Fatal("incomplete fixture unexpectedly passed")
	}
	for _, key := range []string{
		"bridge.nfapi_phy_supports_srs",
		"bridge.nfapi_phy_supports_csi_rs",
		"bridge.nfapi_phy_supports_prs",
		"bridge.nfapi_phy_supports_pucch",
		"bridge.nfapi_phy_supports_uci_on_pusch",
		"bridge.nfapi_phy_supports_dfts_ofdm",
		"bridge.nfapi_phy_pusch_max_ptrs_ports",
	} {
		if strings.Contains(err.Error(), key+" is required") {
			t.Errorf("explicit false %s was treated as missing: %v", key, err)
		}
	}
}

func TestBridgeULStatsCadenceRequiresPresenceAndPreservesExplicitZero(t *testing.T) {
	cfg := Config{Bridge: BridgeConfig{ULStatsLogEveryPDUs: u64ptr(0)}}
	err := cfg.ValidateRuntime()
	if err == nil {
		t.Fatal("incomplete fixture unexpectedly passed")
	}
	const key = "bridge.ul_stats_log_every_pdus"
	if strings.Contains(err.Error(), key+" is required") {
		t.Fatalf("explicit zero was treated as missing: %v", err)
	}

	cfg.Bridge.ULStatsLogEveryPDUs = nil
	err = cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(), key+" is required") {
		t.Fatalf("ValidateRuntime() = %v, want missing %s error", err, key)
	}
}

func TestBridgeCDiagnosticCadencesRequirePresenceAndPreserveExplicitZero(t *testing.T) {
	cfg := Config{Bridge: BridgeConfig{
		OAIStatsLogPeriodFrames:  u16ptr(0),
		EmitTimingLogEveryErrors: u32ptr(0),
	}}
	err := cfg.ValidateRuntime()
	if err == nil {
		t.Fatal("incomplete fixture unexpectedly passed")
	}
	for _, key := range []string{
		"bridge.oai_stats_log_period_frames",
		"bridge.emit_timing_log_every_errors",
	} {
		if strings.Contains(err.Error(), key+" is required") {
			t.Errorf("explicit zero %s was treated as missing: %v", key, err)
		}
	}

	cfg.Bridge.OAIStatsLogPeriodFrames = nil
	err = cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(),
		"bridge.oai_stats_log_period_frames is required") {
		t.Fatalf("missing OAI stats cadence error = %v", err)
	}
	cfg.Bridge.OAIStatsLogPeriodFrames = u16ptr(1025)
	if err := cfg.ValidateRuntime(); err == nil || !strings.Contains(err.Error(),
		"bridge.oai_stats_log_period_frames must be zero or in 1..1024") {
		t.Fatalf("out-of-range OAI stats cadence error = %v", err)
	}

	cfg.Bridge.OAIStatsLogPeriodFrames = u16ptr(0)
	cfg.Bridge.EmitTimingLogEveryErrors = nil
	err = cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(),
		"bridge.emit_timing_log_every_errors is required") {
		t.Fatalf("missing timing-error cadence error = %v", err)
	}
}

func u64ptr(v uint64) *uint64 { return &v }

func TestFinalSchedulerPolicyRangesAndToPolicyKeys(t *testing.T) {
	s := SchedulerConfig{
		CellPFEWMAAlphaQ16:         u16ptr(66),
		CellPFBetaQ8:               u16ptr(256),
		SchedCandidatesPerSlot:     u8ptr(16),
		MUChanCorrMaxQ8:            u16ptr(179),
		CellPFRateProbePRBDivisor:  u8ptr(4),
		QoSPriorityWeightStep:      u8ptr(1),
		QoSPDBUrgencyDivisor:       u8ptr(4),
		QoSGBRDeficitMultiplier:    u8ptr(2),
		TACommandMinIntervalFrames: u16ptr(20),
		TAKeepaliveMarginFrames:    u16ptr(10),
	}
	want := map[string]int64{
		"cell-pf-ewma-alpha-q8":          16,
		"cell-pf-rate-probe-prb-divisor": 4,
		"qos-priority-weight-step":       1,
		"qos-pdb-urgency-divisor":        4,
		"qos-gbr-deficit-multiplier":     2,
		"ta-command-min-interval-frames": 20,
	}
	got := s.ToPolicy()
	if len(got) != len(want) {
		t.Fatalf("ToPolicy() has %d finalized keys, want %d: %#v", len(got), len(want), got)
	}
	for key, value := range want {
		if got[key] != value {
			t.Errorf("ToPolicy()[%q] = %d, want %d", key, got[key], value)
		}
	}

	tests := []struct {
		key  string
		edit func(*SchedulerConfig)
	}{
		{"cell_pf_ewma_alpha_q16", func(s *SchedulerConfig) { s.CellPFEWMAAlphaQ16 = u16ptr(0) }},
		{"cell_pf_beta_q8", func(s *SchedulerConfig) { s.CellPFBetaQ8 = u16ptr(0) }},
		{"sched_candidates_per_slot", func(s *SchedulerConfig) { s.SchedCandidatesPerSlot = u8ptr(0) }},
		{"mu_chan_corr_max_q8", func(s *SchedulerConfig) { s.MUChanCorrMaxQ8 = u16ptr(300) }},
		{"cell_pf_rate_probe_prb_divisor", func(s *SchedulerConfig) { s.CellPFRateProbePRBDivisor = u8ptr(0) }},
		{"qos_priority_weight_step", func(s *SchedulerConfig) { s.QoSPriorityWeightStep = u8ptr(65) }},
		{"qos_pdb_urgency_divisor", func(s *SchedulerConfig) { s.QoSPDBUrgencyDivisor = u8ptr(0) }},
		{"qos_gbr_deficit_multiplier", func(s *SchedulerConfig) { s.QoSGBRDeficitMultiplier = u8ptr(65) }},
		{"ta_command_min_interval_frames", func(s *SchedulerConfig) { s.TACommandMinIntervalFrames = u16ptr(0) }},
		{"ta_keepalive_margin_frames", func(s *SchedulerConfig) { s.TAKeepaliveMarginFrames = u16ptr(0) }},
	}
	for _, tt := range tests {
		t.Run(tt.key, func(t *testing.T) {
			broken := s
			broken.SRBMaxMCS = u8ptr(1)
			tt.edit(&broken)
			// The full fixture is deliberately incomplete; inspect only the
			// finalized field's independent range diagnostic.
			err := (Config{Scheduler: broken}).ValidateRuntime()
			if err == nil || !strings.Contains(err.Error(), "scheduler."+tt.key+" must") {
				t.Fatalf("ValidateRuntime() = %v, want %s range error", err, tt.key)
			}
		})
	}
}

func TestPMMeasurementIdentityIsRequired(t *testing.T) {
	cfg := Config{PM: PMConfig{MeasInfoID: " ", MeasObjectLDN: " "}}
	err := cfg.ValidateRuntime()
	if err == nil || !strings.Contains(err.Error(), "pm.meas_info_id is required") ||
		!strings.Contains(err.Error(), "pm.meas_object_ldn is required") {
		t.Fatalf("ValidateRuntime() = %v, want both PM identity errors", err)
	}
}

func TestFinalizedPolicyLeavesHaveLocalOwners(t *testing.T) {
	for _, name := range []string{
		"lcid_offset", "default_lcg", "default_priority", "non_gbr_pbr_kbps",
		"bucket_size_duration_ms", "five_qi_rules",
		"sn_field_length", "t_reassembly_ms", "t_poll_retransmit_ms",
		"t_status_prohibit_ms", "poll_pdu", "poll_byte_bytes", "max_retx_threshold",
		"nfapi_phy_supports_srs", "nfapi_phy_supports_csi_rs", "nfapi_phy_supports_prs", "nfapi_phy_supports_pucch",
		"nfapi_phy_supports_uci_on_pusch", "nfapi_phy_supports_dfts_ofdm", "nfapi_phy_pusch_max_ptrs_ports",
		"cell_pf_ewma_alpha_q16", "cell_pf_beta_q8", "sched_candidates_per_slot", "mu_chan_corr_max_q8", "cell_pf_rate_probe_prb_divisor",
		"qos_priority_weight_step", "qos_pdb_urgency_divisor", "qos_gbr_deficit_multiplier",
		"ta_command_min_interval_frames", "ta_keepalive_margin_frames",
		"meas_info_id", "meas_object_ldn", "max_frame_bytes",
		"session_notification_queue_entries", "rest_max_header_bytes", "rest_metrics_node_identity",
		"ul_stats_log_every_pdus", "oai_stats_log_period_frames", "emit_timing_log_every_errors",
	} {
		if owner, ok := OwnerOf(name); !ok || owner != OwnerLocal {
			t.Errorf("OwnerOf(%q) = %v, %v; want local, true", name, owner, ok)
		}
	}
}
