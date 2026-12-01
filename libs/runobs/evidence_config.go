// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"errors"
	"time"
)

// EvidenceConfig bounds the SMO's temporary, principal-scoped decoded windows.
// It does not relocate recordings from their component hosts. Nil disables the
// evidence service; no retention, memory or transport policy is invented.
type EvidenceConfig struct {
	FetchTimeout     time.Duration `yaml:"fetch_timeout"`
	TTL              time.Duration `yaml:"ttl"`
	MaxSnapshotBytes int64         `yaml:"max_snapshot_bytes"`
	MaxTotalBytes    int64         `yaml:"max_total_bytes"`
	MaxSnapshots     int           `yaml:"max_snapshots"`
	MaxPackets       int           `yaml:"max_packets"`
	MaxConcurrent    int           `yaml:"max_concurrent"`
}

func (c *EvidenceConfig) Validate() error {
	if c == nil {
		return nil
	}
	if c.FetchTimeout <= 0 || c.TTL <= 0 || c.MaxSnapshotBytes <= 0 || c.MaxTotalBytes < c.MaxSnapshotBytes || c.MaxSnapshots <= 0 || c.MaxPackets <= 0 || c.MaxConcurrent <= 0 {
		return errors.New("protocol_evidence requires positive time, size, packet and concurrency bounds; max_total_bytes must cover max_snapshot_bytes")
	}
	return nil
}
