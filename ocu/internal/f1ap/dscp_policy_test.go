// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func TestConfigDSCPPolicy(t *testing.T) {
	zero := uint8(0)
	cfg := validDSCPPolicyConfig(&zero)
	if err := cfg.Validate(); err != nil {
		t.Fatalf("explicit DSCP zero was rejected: %v", err)
	}

	cfg.DSCP = nil
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "dscp is required") {
		t.Fatalf("missing DSCP error = %v, want required-policy failure", err)
	}

	outOfRange := uint8(64)
	cfg = validDSCPPolicyConfig(&outOfRange)
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "dscp must be in 0..63") {
		t.Fatalf("out-of-range DSCP error = %v, want range failure", err)
	}
}

func validDSCPPolicyConfig(dscp *uint8) Config {
	return Config{
		Enable:             true,
		BindAddr:           "127.0.0.1:38472",
		RRCVersionEnhanced: []uint8{19, 3, 0},
		SCTPStreams:        2,
		SCTPPolicy: sctp.ServerRuntimePolicy{
			SCTPReceiveFragmentBytes: 65536,
			SCTPMaxMessageBytes:      4194304,
			SCTPReceiveQueueEntries:  256,
			SCTPSendQueueEntries:     256,
			SCTPMaxAssociations:      16,
		},
		DSCP:     dscp,
		UETimers: testUeTimerConfig(UeTimerConfig{}),
	}
}
