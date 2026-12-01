// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package pm

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

type policyCounters struct{}

func (policyCounters) Sample() map[string]uint64 { return map[string]uint64{"x": 1} }
func (policyCounters) Reset()                    {}

func TestNewCollectorRequiresAllPolicy(t *testing.T) {
	validSource := policyCounters{}
	cases := []struct {
		name     string
		src      CounterSource
		period   time.Duration
		history  int
		subQueue int
	}{
		{name: "source", period: time.Second, history: 2, subQueue: 3},
		{name: "period", src: validSource, history: 2, subQueue: 3},
		{name: "history", src: validSource, period: time.Second, subQueue: 3},
		{name: "subscriber queue", src: validSource, period: time.Second, history: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewCollector(tc.src, tc.period, tc.history, tc.subQueue); err == nil {
				t.Fatal("incomplete PM policy was silently defaulted")
			}
		})
	}
}

func TestCollectorUsesConfiguredSubscriberQueue(t *testing.T) {
	c, err := NewCollector(policyCounters{}, time.Second, 2, 7)
	if err != nil {
		t.Fatalf("NewCollector: %v", err)
	}
	if got := cap(c.Subscribe()); got != 7 {
		t.Fatalf("subscriber queue capacity=%d, want 7", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c.Start(ctx)
	c.Stop()
}

func TestMeasurementFileUsesReadingPeriod(t *testing.T) {
	var out bytes.Buffer
	r := Reading{
		When: time.Unix(1, 0), Period: 15 * time.Second,
		Counters: map[string]uint64{"counter": 2},
	}
	if err := writeMeasFile(&out, "vendor", "DC=mmt", "odu-counters", "ManagedElement=odu1", r); err != nil {
		t.Fatalf("writeMeasFile: %v", err)
	}
	if !strings.Contains(out.String(), `duration="PT15S"`) {
		t.Fatalf("configured period missing from XML: %s", out.String())
	}
	if !strings.Contains(out.String(), `measInfoId="odu-counters"`) {
		t.Fatalf("configured measurement identity missing from XML: %s", out.String())
	}
	if !strings.Contains(out.String(), `measObjLdn="ManagedElement=odu1"`) {
		t.Fatalf("configured measurement object missing from XML: %s", out.String())
	}
}

func TestNewFileWriterRequiresExplicitIdentity(t *testing.T) {
	valid := func() FileWriterConfig {
		return FileWriterConfig{
			Dir:           t.TempDir(),
			Prefix:        "odu",
			Vendor:        "MakeMyTechnology",
			DNPrefix:      "DC=mmt",
			MeasInfoID:    "odu-counters",
			MeasObjectLDN: "ManagedElement=odu1",
		}
	}
	tests := []struct {
		name string
		edit func(*FileWriterConfig)
	}{
		{"dir", func(c *FileWriterConfig) { c.Dir = "" }},
		{"prefix", func(c *FileWriterConfig) { c.Prefix = "" }},
		{"vendor", func(c *FileWriterConfig) { c.Vendor = "" }},
		{"dn_prefix", func(c *FileWriterConfig) { c.DNPrefix = "" }},
		{"meas_info_id", func(c *FileWriterConfig) { c.MeasInfoID = "" }},
		{"meas_object_ldn", func(c *FileWriterConfig) { c.MeasObjectLDN = "" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := valid()
			tc.edit(&cfg)
			if _, err := NewFileWriter(cfg); err == nil {
				t.Fatal("NewFileWriter silently accepted missing identity")
			}
		})
	}
}

func TestNewFileWriterPreservesConfiguredIdentity(t *testing.T) {
	cfg := FileWriterConfig{
		Dir:           t.TempDir(),
		Prefix:        "odu",
		Vendor:        "MakeMyTechnology",
		DNPrefix:      "DC=mmt",
		MeasInfoID:    "configured-info",
		MeasObjectLDN: "ManagedElement=odu7",
	}
	w, err := NewFileWriter(cfg)
	if err != nil {
		t.Fatalf("NewFileWriter: %v", err)
	}
	if w.measInfoID != cfg.MeasInfoID || w.measObjectLDN != cfg.MeasObjectLDN {
		t.Fatalf("writer identity = (%q, %q), want (%q, %q)",
			w.measInfoID, w.measObjectLDN, cfg.MeasInfoID, cfg.MeasObjectLDN)
	}
}
