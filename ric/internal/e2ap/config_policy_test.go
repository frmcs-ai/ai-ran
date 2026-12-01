// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func validRICE2Config() Config {
	return Config{
		Enable:          true,
		BindAddr:        "127.0.0.1:36421",
		PLMNIdentityHex: "00f110",
		RICID:           1,
		PPID:            70,
		SCTPStreams:     4,
		SCTPPolicy: sctp.ServerRuntimePolicy{
			SCTPReceiveFragmentBytes: 65536,
			SCTPMaxMessageBytes:      4194304,
			SCTPReceiveQueueEntries:  256,
			SCTPSendQueueEntries:     256,
			SCTPMaxAssociations:      256,
		},
		SubscriptionTimeout:         5 * time.Second,
		SubscriptionDeleteTimeout:   2 * time.Second,
		SubscriptionFSMQueueEntries: 64,
		AcceptedRANFunctions:        []uint16{147, 3},
	}
}

func TestConfigRequiresRICRuntimePolicy(t *testing.T) {
	if err := validRICE2Config().Validate(); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	tests := []struct {
		name  string
		clear func(*Config)
	}{
		{"sctp_streams", func(c *Config) { c.SCTPStreams = 0 }},
		{"plmn_identity_hex", func(c *Config) { c.PLMNIdentityHex = "" }},
		{"ric_id", func(c *Config) { c.RICID = 1 << 20 }},
		{"ppid", func(c *Config) { c.PPID = 0 }},
		{"subscription_timeout", func(c *Config) { c.SubscriptionTimeout = 0 }},
		{"subscription_delete_timeout", func(c *Config) { c.SubscriptionDeleteTimeout = 0 }},
		{"subscription_fsm_queue_entries", func(c *Config) { c.SubscriptionFSMQueueEntries = 0 }},
		{"accepted_ran_functions", func(c *Config) { c.AcceptedRANFunctions = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validRICE2Config()
			tt.clear(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.name) {
				t.Fatalf("Validate() error = %v, want field %s", err, tt.name)
			}
		})
	}
}

func TestConfigRejectsRANFunctionOutsideGeneratedCodecRange(t *testing.T) {
	cfg := validRICE2Config()
	cfg.AcceptedRANFunctions = []uint16{maxRANFunctionID + 1}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "range 0..4095") {
		t.Fatalf("Validate() error = %v, want generated codec range", err)
	}
}
