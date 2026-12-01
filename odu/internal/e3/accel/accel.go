// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package accel is the O-DU's L1-acceleration seam, shaped after the
// NVIDIA Aerial Data Lake / pyAerial capture pipeline: a Provider
// yields per-slot I/Q capture records the AERIAL-SM E3 service model
// streams to dApps.
//
// Two providers exist behind one interface:
//
//   - "cpu" (cpu.go, always built): reference implementation with no
//     GPU dependency. Synthesizes deterministic pseudo-I/Q from the
//     FAPI-boundary UL transport blocks in the E3 data lake — enough
//     to run the full dApp loop (subscribe → capture stream →
//     inference → control) on any host, and honest about it: the
//     capture descriptor advertises synthetic=true.
//
//   - "aerial" (aerial.go, build tag "aerial"): attaches the real
//     Aerial Data Lake UL FH capture on a cuPHY host. Same Provider
//     surface, synthetic=false; dApps do not change.
package accel

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"
)

// Config is deployment policy for the selected capture provider. Pointer
// fields retain the distinction between an omitted key and an explicitly
// configured zero/false value.
type Config struct {
	Provider             string        `yaml:"provider"`
	SourceName           string        `yaml:"source_name"`
	SampleRateHz         int64         `yaml:"sample_rate_hz"`
	CenterFrequencyHz    *int64        `yaml:"center_frequency_hz"`
	BufferSamples        int           `yaml:"buffer_samples"`
	InitialEnabled       *bool         `yaml:"initial_enabled"`
	InitialSamplingRatio int           `yaml:"initial_sampling_ratio"`
	DataLakeAddr         string        `yaml:"aerial_data_lake_addr"`
	DialTimeout          time.Duration `yaml:"aerial_dial_timeout"`
	MaxRecordBytes       uint32        `yaml:"aerial_max_record_bytes"`
}

// Validate rejects absent deployment policy. The source-name and sampling
// ratio ranges come from checked-in codecs/api/asn1/e3sm-aerial/
// E3SM-AERIAL.asn; the remaining bounds are implementation resource policy.
func (c Config) Validate() error {
	switch c.Provider {
	case "cpu", "aerial":
	default:
		return fmt.Errorf("accel: provider must be cpu or aerial")
	}
	name := strings.TrimSpace(c.SourceName)
	if name == "" || len(c.SourceName) > 64 {
		return fmt.Errorf("accel: source name must contain 1..64 bytes")
	}
	if c.SampleRateHz <= 0 {
		return fmt.Errorf("accel: sample rate must be greater than zero")
	}
	if c.InitialEnabled == nil {
		return fmt.Errorf("accel: initial enabled state must be configured")
	}
	if c.InitialSamplingRatio < 1 || c.InitialSamplingRatio > 100 {
		return fmt.Errorf("accel: initial sampling ratio must be in 1..100")
	}
	if c.Provider == "cpu" {
		if c.BufferSamples <= 0 {
			return fmt.Errorf("accel: CPU buffer samples must be greater than zero")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(c.DataLakeAddr))
	if err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
		return fmt.Errorf("accel: aerial data lake address must be an explicit host:port")
	}
	if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
		return fmt.Errorf("accel: aerial data lake port must be in 1..65535")
	}
	if c.DialTimeout <= 0 {
		return fmt.Errorf("accel: aerial dial timeout must be greater than zero")
	}
	if c.MaxRecordBytes < 8 {
		return fmt.Errorf("accel: aerial max record bytes must fit the 8-byte record header")
	}
	return nil
}

// Descriptor describes a capture pipeline (AERIAL-SM
// Aerial-CaptureDescriptor payload).
type Descriptor struct {
	SourceName   string
	SampleRateHz int64
	CenterFreqHz *int64
	Synthetic    bool
}

// Record is one capture block: int16 interleaved I,Q samples stamped
// with the (sfn, slot) they were taken at.
type Record struct {
	SFN, Slot   uint16
	TimestampNs int64
	IQ          []int16
}

// Provider is the capture contract the AERIAL-SM producer consumes.
type Provider interface {
	Describe() Descriptor
	// Capture returns the newest record, capped at maxSamples complex
	// samples. ok=false when nothing new is available this tick.
	Capture(maxSamples int) (rec Record, ok bool)
	SetSamplingRatio(n int) error // local ASN.1 range is 1..100
	SetEnabled(on bool)
	Close() error
}

// SampleSource feeds the CPU provider; *e3.Lake implements it.
type SampleSource interface {
	RecentULTB(dst []byte) (n int, sfn, slot uint16)
}

// New resolves a provider by name ("cpu" or "aerial").
func New(cfg Config, src SampleSource) (Provider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	switch cfg.Provider {
	case "cpu":
		return newCPU(cfg, src)
	case "aerial":
		return newAerial(cfg)
	default:
		return nil, fmt.Errorf("accel: unknown provider %q", cfg.Provider)
	}
}
