// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func validODUE2Config() Config {
	bits := uint8(24)
	id := uint16(147)
	revision := uint16(0)
	return Config{
		Enable:         true,
		RIC:            []string{"127.0.0.1:36421"},
		GlobalE2NodeID: "00101/12347/1",
		GNBIDBits:      &bits,
		SCTPStreams:    4,
		KPMHeader:      KPMHeaderConfig{SenderName: "du-1", SenderType: "O-DU", VendorName: "vendor"},
		SCTPPolicy: sctp.ClientRuntimePolicy{
			ServerRuntimePolicy: sctp.ServerRuntimePolicy{
				SCTPReceiveFragmentBytes: 65536,
				SCTPMaxMessageBytes:      4194304,
				SCTPReceiveQueueEntries:  256,
				SCTPSendQueueEntries:     256,
			},
			SCTPDialTimeout:              5 * time.Second,
			SCTPReconnectMin:             250 * time.Millisecond,
			SCTPReconnectMax:             30 * time.Second,
			SCTPReconnectJitterMinFactor: 0.5,
			SCTPReconnectFactor:          2,
			SCTPReconnectResetAfter:      60 * time.Second,
		},
		ProcedureTimeout:            5 * time.Second,
		FSMQueueEntries:             64,
		SubscriptionTimeout:         5 * time.Second,
		SubscriptionDeleteTimeout:   2 * time.Second,
		SubscriptionFSMQueueEntries: 64,
		GracefulStopWait:            2 * time.Second,
		SetupMissingTimeToWait:      5 * time.Second,
		RANFunctions: []RANFunction{{
			ServiceModel: "kpm",
			ID:           &id,
			OID:          "1.3.6.1.4.1.53148.1.2.2.2",
			Revision:     &revision,
		}},
	}
}

func TestConfigRequiresEveryE2RuntimePolicy(t *testing.T) {
	tests := []struct {
		name  string
		clear func(*Config)
	}{
		{"procedure_timeout", func(c *Config) { c.ProcedureTimeout = 0 }},
		{"fsm_queue_entries", func(c *Config) { c.FSMQueueEntries = 0 }},
		{"subscription_timeout", func(c *Config) { c.SubscriptionTimeout = 0 }},
		{"subscription_delete_timeout", func(c *Config) { c.SubscriptionDeleteTimeout = 0 }},
		{"kpm_header.sender_name", func(c *Config) { c.KPMHeader.SenderName = "" }},
		{"kpm_header.sender_type", func(c *Config) { c.KPMHeader.SenderType = "" }},
		{"kpm_header.vendor_name", func(c *Config) { c.KPMHeader.VendorName = "" }},
		{"subscription_fsm_queue_entries", func(c *Config) { c.SubscriptionFSMQueueEntries = 0 }},
		{"graceful_stop_wait", func(c *Config) { c.GracefulStopWait = 0 }},
		{"setup_missing_time_to_wait", func(c *Config) { c.SetupMissingTimeToWait = 0 }},
	}
	if err := validODUE2Config().Validate(); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validODUE2Config()
			tt.clear(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.name) {
				t.Fatalf("Validate() error = %v, want field %s", err, tt.name)
			}
		})
	}
}

func TestBackoffForMissingTimeToWaitUsesConfiguredPolicy(t *testing.T) {
	m := &Manager{cfg: Config{SetupMissingTimeToWait: 7 * time.Second}}
	if got := m.BackoffForTimeToWait(); got != 7*time.Second {
		t.Fatalf("no failure: got %s", got)
	}
	m.lastSetupFailure = &SetupFailureInfo{}
	if got := m.BackoffForTimeToWait(); got != 7*time.Second {
		t.Fatalf("missing/reserved IE: got %s", got)
	}
	m.lastSetupFailure.TimeToWaitSec = 2
	if got := m.BackoffForTimeToWait(); got != 2*time.Second {
		t.Fatalf("peer TimeToWait: got %s", got)
	}
}
