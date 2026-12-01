// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import "testing"

func TestConfigRejectsSingleF1Stream(t *testing.T) {
	cfg := Config{Enable: true, BindAddr: "127.0.0.1:38472", SCTPStreams: 1}
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted one stream; TS 38.472 clause 7 requires separate non-UE and UE stream pairs")
	}
}

func TestConfigRejectsMissingEnhancedRRCVersion(t *testing.T) {
	zero := uint8(0)
	cfg := validDSCPPolicyConfig(&zero)
	cfg.RRCVersionEnhanced = nil
	if err := cfg.Validate(); err == nil {
		t.Fatal("Validate accepted missing enhanced RRC version")
	}
}
