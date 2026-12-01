// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e2ap

import (
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
)

func validCUE2Config() Config {
	bits := uint8(24)
	id := uint16(147)
	revision := uint16(0)
	return Config{
		Enable:         true,
		RIC:            []string{"127.0.0.1:36421"},
		GlobalE2NodeID: "00101/12345",
		GNBIDBits:      &bits,
		SCTPStreams:    4,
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
		ProcedureTimeout:    5 * time.Second,
		FSMQueueEntries:     64,
		KPMIndicationPeriod: 10 * time.Second,
		RANFunctions: []RANFunction{{
			ID:       &id,
			OID:      "1.3.6.1.4.1.53148.1.2.2.2",
			Revision: &revision,
		}},
	}
}

func TestConfigRequiresCURuntimePolicy(t *testing.T) {
	if err := validCUE2Config().Validate(); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	tests := []struct {
		name  string
		clear func(*Config)
	}{
		{"gnb_id_bits", func(c *Config) { c.GNBIDBits = nil }},
		{"sctp_streams", func(c *Config) { c.SCTPStreams = 0 }},
		{"sctp_receive_fragment_bytes", func(c *Config) { c.SCTPPolicy.SCTPReceiveFragmentBytes = 0 }},
		{"procedure_timeout", func(c *Config) { c.ProcedureTimeout = 0 }},
		{"fsm_queue_entries", func(c *Config) { c.FSMQueueEntries = 0 }},
		{"kpm_indication_period", func(c *Config) { c.KPMIndicationPeriod = 0 }},
		{"ran_functions", func(c *Config) { c.RANFunctions = nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validCUE2Config()
			tt.clear(&cfg)
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tt.name) {
				t.Fatalf("Validate() error = %v, want field %s", err, tt.name)
			}
		})
	}
}

func TestConfigRequiresExplicitRANFunctionRevision(t *testing.T) {
	cfg := validCUE2Config()
	cfg.RANFunctions[0].Revision = nil
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "revision") {
		t.Fatalf("Validate() error = %v, want missing revision", err)
	}
}
