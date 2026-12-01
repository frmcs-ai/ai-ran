// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package accel

import (
	"strings"
	"testing"
	"time"
)

type policySource []byte

func (s policySource) RecentULTB(dst []byte) (int, uint16, uint16) {
	return copy(dst, s), 7, 11
}

func validCPUConfig() Config {
	enabled := true
	centerFrequencyHz := int64(0)
	return Config{
		Provider:             "cpu",
		SourceName:           "configured-cpu-source",
		SampleRateHz:         30_720_000,
		CenterFrequencyHz:    &centerFrequencyHz,
		BufferSamples:        3,
		InitialEnabled:       &enabled,
		InitialSamplingRatio: 1,
	}
}

func TestCPUProviderUsesConfiguredPolicy(t *testing.T) {
	cfg := validCPUConfig()
	provider, err := New(cfg, policySource{1, 2, 3, 4, 5})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	d := provider.Describe()
	if d.SourceName != cfg.SourceName || d.SampleRateHz != cfg.SampleRateHz ||
		d.CenterFreqHz == nil || *d.CenterFreqHz != 0 || !d.Synthetic {
		t.Fatalf("descriptor did not preserve config: %+v", d)
	}
	rec, ok := provider.Capture(99)
	if !ok {
		t.Fatal("configured enabled provider produced no capture")
	}
	if got := len(rec.IQ) / 2; got != cfg.BufferSamples {
		t.Fatalf("complex samples=%d, want configured buffer cap %d", got, cfg.BufferSamples)
	}
}

func TestConfigRejectsMissingAndOutOfRangePolicy(t *testing.T) {
	valid := validCPUConfig()
	cases := map[string]Config{
		"provider":       func() Config { c := valid; c.Provider = ""; return c }(),
		"source name":    func() Config { c := valid; c.SourceName = strings.Repeat("x", 65); return c }(),
		"sample rate":    func() Config { c := valid; c.SampleRateHz = 0; return c }(),
		"enabled state":  func() Config { c := valid; c.InitialEnabled = nil; return c }(),
		"sampling ratio": func() Config { c := valid; c.InitialSamplingRatio = 101; return c }(),
		"buffer samples": func() Config { c := valid; c.BufferSamples = 0; return c }(),
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if err := cfg.Validate(); err == nil {
				t.Fatal("incomplete policy was silently accepted")
			}
		})
	}
}

func TestAerialPolicyIsConditionalAndExplicit(t *testing.T) {
	enabled := false
	cfg := Config{
		Provider:             "aerial",
		SourceName:           "configured-aerial-source",
		SampleRateHz:         61_440_000,
		InitialEnabled:       &enabled,
		InitialSamplingRatio: 2,
		DataLakeAddr:         "127.0.0.1:5560",
		DialTimeout:          5 * time.Second,
		MaxRecordBytes:       1 << 20,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("explicit Aerial policy rejected: %v", err)
	}
	cfg.DataLakeAddr = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("missing Aerial data-lake address was silently accepted")
	}
}

func TestSamplingRatioRejectsOutsideLocalASNRange(t *testing.T) {
	provider, err := New(validCPUConfig(), policySource{1})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := provider.SetSamplingRatio(0); err == nil {
		t.Fatal("sampling ratio 0 accepted")
	}
	if err := provider.SetSamplingRatio(101); err == nil {
		t.Fatal("sampling ratio 101 accepted")
	}
}
