// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"path/filepath"
	"strings"
	"testing"
)

func qualifiedSchedulerRadio(t *testing.T) SchedulerRadioConfig {
	t.Helper()
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	cfg, _, err := LoadDeployment(filepath.Join(root, "deployments", "dev-loopback", "odu.yaml"), shippedDatastore())
	if err != nil {
		t.Fatalf("load qualified scheduler-radio profile: %v", err)
	}
	return cfg.SchedulerRadio
}

func radioU8(v uint8) *uint8    { return &v }
func radioU16(v uint16) *uint16 { return &v }

func TestSchedulerRadioPolicyPreservesConfiguredZero(t *testing.T) {
	policy, err := qualifiedSchedulerRadio(t).ToPolicy()
	if err != nil {
		t.Fatal(err)
	}
	if len(policy) != 45 {
		t.Fatalf("policy has %d keys, want 45 required configured values", len(policy))
	}
	for _, key := range []string{
		"msg4-pucch-cce-index",
		"msg4-pucch-resource-indicator",
		"msg4-mcs",
		"dl-data-rb-start",
		"dl-data-tpc",
		"ul-data-rb-start",
		"msg3-frequency-hopping",
		"msg3-csi-request",
		"pucch-csi-freq-hop",
	} {
		value, present := policy[key]
		if !present || value != 0 {
			t.Errorf("%s = %d, present=%v; want explicit configured zero", key, value, present)
		}
	}
}

func TestSchedulerRadioPolicyRejectsMissingAndUnknownKeys(t *testing.T) {
	cfg := qualifiedSchedulerRadio(t)
	cfg.Msg4MCS = nil
	if _, err := cfg.ToPolicy(); err == nil ||
		!strings.Contains(err.Error(), "msg4_mcs") {
		t.Fatalf("missing msg4_mcs error = %v", err)
	}

	policy, err := qualifiedSchedulerRadio(t).ToPolicy()
	if err != nil {
		t.Fatal(err)
	}
	policy["srs-usage"] = 1
	if err := policy.ValidatePresence(); err == nil ||
		!strings.Contains(err.Error(), "not a scheduler-radio policy key") {
		t.Fatalf("duplicate RRC-owned key error = %v", err)
	}
}

func TestSchedulerRadioSecondHopPresenceTracksHopping(t *testing.T) {
	cfg := qualifiedSchedulerRadio(t)
	cfg.PUCCHCSIFreqHop = radioU8(1)
	if _, err := cfg.ToPolicy(); err == nil ||
		!strings.Contains(err.Error(), "pucch_csi_second_hop_prb") {
		t.Fatalf("enabled hopping without second hop error = %v", err)
	}
	cfg.PUCCHCSISecondHopPRB = radioU16(0)
	if _, err := cfg.ToPolicy(); err != nil {
		t.Fatalf("zero-valued configured second hop was rejected: %v", err)
	}
	cfg.PUCCHCSIFreqHop = radioU8(0)
	if _, err := cfg.ToPolicy(); err == nil {
		t.Fatal("disabled hopping accepted a separately configured second-hop PRB")
	}
}

func TestSchedulerRadioRejectsRangeAndCrossFieldViolations(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*SchedulerRadioConfig)
	}{
		{"unsupported DL overhead", func(c *SchedulerRadioConfig) { c.DLDataXOverhead = radioU8(1) }},
		{"zero RAR step", func(c *SchedulerRadioConfig) { c.RARRBStep = radioU16(0) }},
		{"empty SRS bandwidth", func(c *SchedulerRadioConfig) { c.SRSBandwidthSize = radioU16(0) }},
		{"empty DCI payload", func(c *SchedulerRadioConfig) { c.CommonDCIPayloadBits = radioU8(0) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := qualifiedSchedulerRadio(t)
			tc.mutate(&cfg)
			if _, err := cfg.ToPolicy(); err == nil {
				t.Fatal("invalid scheduler-radio configuration was accepted")
			}
		})
	}
}
