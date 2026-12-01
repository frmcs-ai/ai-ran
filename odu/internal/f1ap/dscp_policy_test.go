// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"strings"
	"testing"
)

func TestConfigDSCPPolicy(t *testing.T) {
	cfg := validPolicyConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("explicit DSCP zero was rejected: %v", err)
	}

	cfg.DSCP = nil
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "dscp is required") {
		t.Fatalf("missing DSCP error = %v, want required-policy failure", err)
	}

	outOfRange := uint8(64)
	cfg = validPolicyConfig()
	cfg.DSCP = &outOfRange
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "dscp must be in 0..63") {
		t.Fatalf("out-of-range DSCP error = %v, want range failure", err)
	}
}
