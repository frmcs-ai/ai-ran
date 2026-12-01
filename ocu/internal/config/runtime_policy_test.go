// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package config

import (
	"path/filepath"
	"testing"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

func TestCheckedInOCUProfilesProvideRuntimePolicy(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	tests := []struct {
		name     string
		path     string
		validate func(Config) error
	}{
		{"dev-cp", "deployments/dev-loopback/ocu-cp.yaml", Config.ValidateCP},
		{"dev-up", "deployments/dev-loopback/ocu-up.yaml", Config.ValidateUP},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithO1(filepath.Join(root, tt.path))
			if err != nil {
				t.Fatalf("loadWithO1: %v", err)
			}
			if err := tt.validate(cfg); err != nil {
				t.Fatalf("profile does not provide complete runtime policy: %v", err)
			}
		})
	}
}

func TestRuntimePolicyFailsClosed(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "ocu-cp.yaml")
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"log-ring", func(c *Config) { c.LogRingEntries = 0 }},
		{"global-identity", func(c *Config) { c.GlobalGNBID = "ocu1" }},
		{"global-identity-bit-length", func(c *Config) { c.GlobalGNBID = "00101/12345" }},
		{"rrc-guard-o1", func(c *Config) { c.RRCTimers.T300GuardMs = 0 }},
		{"ng-setup-paging-drx", func(c *Config) { c.NGSetup.PagingDRX = "v1024" }},
		{"ng-setup-tas", func(c *Config) { c.NGSetup.TAs = nil }},
		{"mobility-ttl", func(c *Config) { c.Mobility.CHOCandidateTTLMs = 0 }},
		{"mobility-paging-cycle", func(c *Config) { c.Mobility.RANPagingCycle = "rf512" }},
		{"o1-store", func(c *Config) { c.OAM.NETCONFStorePath = "" }},
		{"log-rotation-size", func(c *Config) { c.LogFileMaxBytes = 0 }},
		{"rrc-guard", func(c *Config) { c.RRC.T300 = 0 }},
		{"rrc-queue", func(c *Config) { c.RRC.FSMQueueEntries = 0 }},
		{"up-integrity-policy", func(c *Config) { c.Orchestrator.UPIntegrityProtection = "" }},
		{"up-confidentiality-policy", func(c *Config) { c.Orchestrator.UPConfidentialityProtection = "" }},
		{"algorithm-policy", func(c *Config) { c.Orchestrator.CipheringAlgorithmPriority = nil }},
		{"unsupported-nea1", func(c *Config) { c.Orchestrator.CipheringAlgorithmPriority = []string{"nea1"} }},
		{"unsupported-nea3", func(c *Config) { c.Orchestrator.CipheringAlgorithmPriority = []string{"nea3"} }},
		{"unsupported-nia1", func(c *Config) { c.Orchestrator.IntegrityAlgorithmPriority = []string{"nia1"} }},
		{"unsupported-nia3", func(c *Config) { c.Orchestrator.IntegrityAlgorithmPriority = []string{"nia3"} }},
		{"slice-reject-policy", func(c *Config) { c.Orchestrator.RejectUnknownSlices = nil }},
		{"ngap-streams", func(c *Config) { c.NGAP.SCTPStreams = 0 }},
		{"ngap-ue-queue", func(c *Config) { c.NGAP.UETimers.QueueEntries = 0 }},
		{"xnap-setup-timeout", func(c *Config) {
			c.XnAP.Enable = true
			c.XnAP.Peers = []xnap.PeerConfig{{Name: "peer", GNBID: 12346, Addr: "127.0.0.9:38422", Enabled: true}}
			c.XnAP.SetupResponseTimeout = 0
		}},
		{"xnap-handover-queue", func(c *Config) {
			c.XnAP.Enable = true
			c.XnAP.Peers = []xnap.PeerConfig{{Name: "peer", GNBID: 12346, Addr: "127.0.0.9:38422", Enabled: true}}
			c.XnAP.HandoverTimers.QueueEntries = 0
		}},
		{"f1ap-streams", func(c *Config) { c.F1AP.SCTPStreams = 0 }},
		{"f1ap-dscp", func(c *Config) { c.F1AP.DSCP = nil }},
		{"f1ap-rrc-version", func(c *Config) { c.F1AP.RRCVersionEnhanced = nil }},
		{"f1ap-ue-timeout", func(c *Config) { c.F1AP.UETimers.Setup = 0 }},
		{"e1ap-association-queue", func(c *Config) { c.E1AP.FSMQueueEntries = 0 }},
		{"e1ap-bearer-timeout", func(c *Config) { c.E1AP.BearerTimers.Setup = 0 }},
		{"e2-kpm-period", func(c *Config) { c.E2AP.KPMIndicationPeriod = 0 }},
		{"netconf-secrets", func(c *Config) {
			c.OAM.NETCONFEnable = true
			c.OAM.NETCONFHostKeyPath = ""
			c.OAM.NETCONFUsersFile = ""
		}},
		{"rest-timeout", func(c *Config) { c.OAM.RESTReadTimeout = 0 }},
		{"dashboard-buffer", func(c *Config) { c.OAM.DashLogMaxEntries = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithO1(path)
			if err != nil {
				t.Fatalf("loadWithO1: %v", err)
			}
			tt.mutate(&cfg)
			if err := cfg.ValidateCP(); err == nil {
				t.Fatal("ValidateCP accepted missing deployment policy")
			}
		})
	}
}

func TestUPRuntimePolicyFailsClosed(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "ocu-up.yaml")
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"cu-up-id", func(c *Config) { c.E1AP.GNBCUUPID = 0 }},
		{"cn-support", func(c *Config) { c.E1AP.CNSupport = "" }},
		{"kpm-period", func(c *Config) { c.E2AP.KPMIndicationPeriod = 0 }},
		{"cmd-ring", func(c *Config) { c.Runtime.CUUPCmdRingSlots = 0 }},
		{"event-ring", func(c *Config) { c.Runtime.CUUPEventRingSlots = 3 }},
		{"dl-in-ring", func(c *Config) { c.Runtime.CUUPDLInRingSlots = 0 }},
		{"ul-out-ring", func(c *Config) { c.Runtime.CUUPULOutRingSlots = 0 }},
		{"f1u-rx-ring", func(c *Config) { c.Runtime.CUUPF1URxRingSlots = 0 }},
		{"n3-rx-ring", func(c *Config) { c.Runtime.CUUPN3RxRingSlots = 0 }},
		{"ring-slot-bytes", func(c *Config) { c.Runtime.CUUPRingSlotBytes = 0 }},
		{"max-user-plane-sdu", func(c *Config) { c.Runtime.CUUPMaxUserPlaneSDUBytes = 0 }},
		{"pdcp-sdu-protocol-limit", func(c *Config) {
			c.Runtime.CUUPRingSlotBytes = 16_384
			c.Runtime.CUUPMaxUserPlaneSDUBytes = 9_001
		}},
		{"payload-envelope", func(c *Config) {
			c.Runtime.CUUPRingSlotBytes = 128
			c.Runtime.CUUPMaxUserPlaneSDUBytes = 113
		}},
		{"keepalive-enable", func(c *Config) { c.GTPU.KeepaliveEnabled = nil }},
		{"keepalive-poll", func(c *Config) { c.GTPU.KeepalivePollMS = 0 }},
		{"keepalive-echo-floor", func(c *Config) { c.GTPU.KeepaliveEchoPeriodMS = 59_999 }},
		{"keepalive-poll-order", func(c *Config) { c.GTPU.KeepalivePollMS = 60_001 }},
		{"keepalive-threshold", func(c *Config) { c.GTPU.KeepaliveMissThreshold = 0 }},
		{"disabled-with-values", func(c *Config) { disabled := false; c.GTPU.KeepaliveEnabled = &disabled }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithO1(path)
			if err != nil {
				t.Fatalf("loadWithO1: %v", err)
			}
			tt.mutate(&cfg)
			if err := cfg.ValidateUP(); err == nil {
				t.Fatal("ValidateUP accepted missing deployment policy")
			}
		})
	}
}

func TestUPPayloadEnvelopeExactBoundary(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "ocu-up.yaml")
	cfg, err := loadWithO1(path)
	if err != nil {
		t.Fatalf("loadWithO1: %v", err)
	}
	// 4-byte ring length prefix + 12-byte packed DL-SDU command header +
	// 112-byte deployment SDU ceiling exactly fills a 128-byte slot.
	cfg.Runtime.CUUPRingSlotBytes = 128
	cfg.Runtime.CUUPMaxUserPlaneSDUBytes = 112
	// The PDCP control bitmap may not exceed the SDU ceiling (ValidateUP).
	cfg.Runtime.CUUPPDCPControlBitmapBytes = 112
	if err := cfg.ValidateUP(); err != nil {
		t.Fatalf("exact envelope boundary rejected: %v", err)
	}
	cfg.Runtime.CUUPMaxUserPlaneSDUBytes++
	if err := cfg.ValidateUP(); err == nil {
		t.Fatal("one byte beyond the configured ring envelope was accepted")
	}
}

func TestXnAPPeerRequiresConfiguredUPTransportAddress(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "ocu-cp.yaml")
	cfg, err := loadWithO1(path)
	if err != nil {
		t.Fatalf("loadWithO1: %v", err)
	}
	cfg.XnAP.Peers = append(cfg.XnAP.Peers, xnap.PeerConfig{
		Name: "peer", GNBID: 12346, Addr: "127.0.0.9:38422", Enabled: true,
	})
	cfg.XnAP.Enable = true
	cfg.XnAP.UPTransportAddr = ""
	if err := cfg.ValidateCP(); err == nil {
		t.Fatal("ValidateCP accepted an XnAP peer without up_transport_addr")
	}
}

func TestUPRequiresExplicitGTPUPortsAndStaticPeerTEID(t *testing.T) {
	path := filepath.Join("..", "..", "..", "deployments", "dev-loopback", "ocu-up.yaml")
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"f1u-port", func(c *Config) { c.GTPU.F1UBindAddr = "127.0.0.4" }},
		{"n3-port", func(c *Config) { c.GTPU.N3BindAddr = "127.0.0.6" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := loadWithO1(path)
			if err != nil {
				t.Fatalf("loadWithO1: %v", err)
			}
			tt.mutate(&cfg)
			if err := cfg.ValidateUP(); err == nil {
				t.Fatal("ValidateUP accepted an implicit endpoint value")
			}
		})
	}
}
