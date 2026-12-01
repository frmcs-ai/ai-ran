// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestDecoderHashIsNotAValidationPassAndChangedToolInvalidatesPass(t *testing.T) {
	cfg := localManagerConfig(t)
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	stream := cfg.Streams[0]
	report := m.validateDecoder(context.Background(), stream)
	if report.Status != "not-validated" || report.Assertions != 0 || report.Fingerprint == "" {
		t.Fatal(report)
	}
	// Seed only the unit-test cache, to exercise invalidation without running
	// an external decoder. A production pass can only be produced by fixtures.
	report.Status = "fixture-validated"
	m.validation = map[string]DecoderValidation{stream.Name: report}
	if err := os.WriteFile(cfg.TSharkPath, []byte("changed tool"), 0700); err != nil {
		t.Fatal(err)
	}
	changed, err := m.currentValidation(stream)
	if err != nil || changed.Status != "not-validated" || changed.Fingerprint == report.Fingerprint {
		t.Fatal(changed, err)
	}
	if err := os.WriteFile(cfg.Dissectors[0].Path, []byte("changed Lua"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.currentValidation(stream); err == nil {
		t.Fatal("changed Lua accepted")
	}
}

func TestDecoderFixturesRequirePinnedBoundedAssertions(t *testing.T) {
	for name, fixture := range map[string]DecoderFixture{
		"missing hash":    {Name: "frame", Path: "/fixtures/a.pcapng", Frame: 1, ExpectedFields: map[string][]string{"frame.number": {"1"}}, ExpectedDecodeStatus: "decoded"},
		"unbounded frame": {Name: "frame", Path: "/fixtures/a.pcapng", SHA256: strings.Repeat("a", 64), Frame: 3000, ExpectedFields: map[string][]string{"frame.number": {"1"}}, ExpectedDecodeStatus: "decoded"},
		"missing fields":  {Name: "frame", Path: "/fixtures/a.pcapng", SHA256: strings.Repeat("a", 64), Frame: 1, ExpectedDecodeStatus: "decoded"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := validCaptureConfig()
			cfg.Streams[0].ValidationFixtures = []DecoderFixture{fixture}
			if err := cfg.Validate(); err == nil {
				t.Fatal("invalid fixture accepted")
			}
		})
	}
}
