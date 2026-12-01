// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runobs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const testDigest = "809acdf81c7645e3e957edcf8261c8c1859063d1eced346bc64cd6ad5addf60a"

func validCaptureConfig() CaptureConfig {
	return CaptureConfig{
		SchemaVersion: CaptureSchemaVersion, Enabled: true,
		ArtifactRoot: "/var/lib/gnb/runs", DumpcapPath: "/usr/bin/dumpcap", TSharkPath: "/usr/bin/tshark",
		RotationBytes: 104857600, RotationFiles: 8,
		StopTimeout: 10 * time.Second, DecodeTimeout: 15 * time.Second,
		DecodeMaxPackets: 2000, DecodeMaxBytes: 8388608,
		ControlMaxBodyBytes:   16384,
		DisplayFilterMaxBytes: 4096,
		ProcessOutputMaxBytes: 65536,
		Streams:               []Stream{{Name: "nfapi", Interface: "lo", CaptureFilter: "udp port 50010 or udp port 50011", OutputName: "nfapi.pcapng", SnapLength: 262144, Dissectors: []string{"nvidia-scffapi-v26-1"}}},
		Dissectors: []Dissector{{
			Name: "nvidia-scffapi-v26-1", Path: "/opt/frmcs/dissectors/scffapi_nv.lua",
			SHA256: testDigest, Protocol: "NVIDIA_FAPI",
			DecodeAs:    []DecodeAs{{Selector: "udp.port", Port: 50010, Protocol: "NVIDIA_FAPI"}, {Selector: "udp.port", Port: 50011, Protocol: "NVIDIA_FAPI"}},
			Preferences: map[string]string{"NVIDIA_FAPI.fapi_ver": "1", "NVIDIA_FAPI.parsing_mac_pdu": "1"},
		}},
	}
}

func TestLoadCaptureConfigRejectsUnknownField(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "capture.yaml")
	if err := os.WriteFile(filename, []byte("schema_version: mmt.gnb.capture/v1\nenabled: false\nlegacy_port: 9000\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadCaptureConfig(filename); err == nil || !strings.Contains(err.Error(), "field legacy_port not found") {
		t.Fatalf("unknown field accepted: %v", err)
	}
}

func TestOAIProfileIsStrictlyDecodable(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "deployments", "oai-pnf", "odu.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var document struct {
		Diagnostics CaptureConfig `yaml:"diagnostics"`
	}
	if err := yaml.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	cfg := document.Diagnostics
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	hash, err := fileSHA256(filepath.Join("..", "..", "deployments", "dissectors", "oai_l1_nfapi.lua"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Streams) != 5 || len(cfg.Dissectors) != 2 || cfg.Dissectors[0].SHA256 != hash || cfg.Dissectors[1].SHA256 != hash || cfg.Dissectors[0].Protocol != "oai_l1_p5" || cfg.Dissectors[1].Protocol != "oai_l1_p7" {
		t.Fatalf("unexpected OAI capture profile: %+v", cfg)
	}
	for _, stream := range cfg.Streams {
		if stream.Name == "nfapi-p5" && (len(stream.Dissectors) != 1 || stream.Dissectors[0] != "oai-l1-nfapi-p5" || strings.Contains(stream.CaptureFilter, "udp")) {
			t.Fatal("P5 decoder must be isolated to SCTP", stream)
		}
		if stream.Name == "nfapi-p7" && (len(stream.Dissectors) != 1 || stream.Dissectors[0] != "oai-l1-nfapi-p7" || strings.Contains(stream.CaptureFilter, "sctp")) {
			t.Fatal("P7 decoder must be isolated to UDP", stream)
		}
	}
}

func TestCaptureConfigAcceptsExplicitNVIDIAProfile(t *testing.T) {
	cfg := validCaptureConfig()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if got := cfg.Dissectors[0].DecodeAs[0].TSharkArgument(); got != "udp.port==50010,NVIDIA_FAPI" {
		t.Fatalf("decode-as=%q", got)
	}
}

func TestCaptureConfigRejectsImplicitOrUnpinnedDecoder(t *testing.T) {
	for name, mutate := range map[string]func(*CaptureConfig){
		"no stream":     func(c *CaptureConfig) { c.Streams = nil },
		"no decode-as":  func(c *CaptureConfig) { c.Dissectors[0].DecodeAs = nil },
		"bad hash":      func(c *CaptureConfig) { c.Dissectors[0].SHA256 = "latest" },
		"relative path": func(c *CaptureConfig) { c.Dissectors[0].Path = "scffapi_nv.lua" },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := validCaptureConfig()
			mutate(&cfg)
			if err := cfg.Validate(); err == nil {
				t.Fatal("invalid capture configuration accepted")
			}
		})
	}
}

func TestManifestRequiresImmutableEvidence(t *testing.T) {
	end := time.Date(2026, 8, 29, 12, 1, 0, 0, time.UTC)
	m := Manifest{
		SchemaVersion: ManifestSchemaVersion, RunID: "one-ue-001", GNBID: "12347",
		StartedAt: end.Add(-time.Minute), EndedAt: &end, Status: "passed",
		CaptureConfigSHA256: testDigest, ConfigSHA256: map[string]string{"odu": testDigest},
		Components: []Component{{Name: "odu", Role: "o-du", CommitSHA: "abc123"}},
		Artifacts:  []Artifact{{Name: "nfapi", Kind: "pcapng", Path: "/var/lib/gnb/runs/one-ue-001/nfapi.pcapng", SHA256: testDigest, SizeBytes: 42, MediaType: "application/vnd.tcpdump.pcap"}},
	}
	if err := m.Validate(); err != nil {
		t.Fatal(err)
	}
	m.Artifacts[0].Path = "nfapi.pcapng"
	if err := m.Validate(); err == nil || !strings.Contains(err.Error(), "artifacts") {
		t.Fatalf("relative evidence path accepted: %v", err)
	}
}
