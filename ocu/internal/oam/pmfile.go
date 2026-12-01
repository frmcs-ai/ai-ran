// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"compress/gzip"
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// PMConfig — PM file generation configuration.
type PMConfig struct {
	Enable         bool   `yaml:"enable"`
	OutputDir      string `yaml:"output_dir"`
	GranularitySec int    `yaml:"granularity_sec"`
}

// PMSample is one (name, value, timestamp) row.
type PMSample struct {
	At    time.Time
	Name  string
	Value int64
}

// PMWriter accumulates samples and emits 3GPP TS 28.532 measurement
// data XML files at the configured granularity (gzip-compressed).
type PMWriter struct {
	cfg PMConfig
	log Logger

	mu       sync.Mutex
	samples  []PMSample
	periodID int
}

func NewPMWriter(cfg PMConfig, log Logger) (*PMWriter, error) {
	if !cfg.Enable {
		return nil, fmt.Errorf("oam/pm: disabled in config")
	}
	if cfg.OutputDir == "" || cfg.GranularitySec <= 0 {
		return nil, fmt.Errorf("oam/pm: output directory and positive granularity are required")
	}
	return &PMWriter{cfg: cfg, log: log}, nil
}

// Append records one sample.
func (p *PMWriter) Append(s PMSample) {
	if !p.cfg.Enable {
		return
	}
	p.mu.Lock()
	p.samples = append(p.samples, s)
	p.mu.Unlock()
}

// FlushIfDue writes a PM file if the granularity period has expired.
// Caller drives this on a periodic timer.
func (p *PMWriter) FlushIfDue() error {
	if !p.cfg.Enable {
		return nil
	}
	p.mu.Lock()
	current := time.Now().Unix() / int64(p.cfg.GranularitySec)
	if int(current) == p.periodID && len(p.samples) > 0 {
		p.mu.Unlock()
		return nil
	}
	rows := p.samples
	p.samples = nil
	p.periodID = int(current)
	p.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	return p.writeFile(rows)
}

func (p *PMWriter) writeFile(rows []PMSample) error {
	if err := os.MkdirAll(p.cfg.OutputDir, 0o755); err != nil {
		return err
	}
	now := time.Now().UTC()
	name := fmt.Sprintf("A%s.xml.gz", now.Format("20060102.1504-0700"))
	fp := filepath.Join(p.cfg.OutputDir, name)
	f, err := os.Create(fp)
	if err != nil {
		return err
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	defer gz.Close()
	type measValue struct {
		XMLName xml.Name `xml:"measValue"`
		Name    string   `xml:"measName,attr"`
		Value   int64    `xml:"measValue,attr"`
		At      string   `xml:"measAt,attr"`
	}
	type doc struct {
		XMLName xml.Name    `xml:"measCollecFile"`
		Values  []measValue `xml:"measValue"`
	}
	d := doc{}
	for _, r := range rows {
		d.Values = append(d.Values, measValue{
			Name:  r.Name,
			Value: r.Value,
			At:    r.At.UTC().Format(time.RFC3339),
		})
	}
	enc := xml.NewEncoder(gz)
	enc.Indent("", "  ")
	if err := enc.Encode(d); err != nil {
		return err
	}
	p.log.Infof("[oam/pm] wrote %s rows=%d", fp, len(rows))
	return nil
}

// pmSampleAndFlush appends one counter snapshot to the granularity
// period and flushes a PM file if the period elapsed. Shared by the
// Server pmLoop and the standalone RunPMFileWriter.
func pmSampleAndFlush(pm *PMWriter, sampler func() map[string]uint64, log Logger) {
	if pm == nil {
		return
	}
	if sampler != nil {
		now := time.Now()
		for name, v := range sampler() {
			pm.Append(PMSample{At: now, Name: name, Value: int64(v)})
		}
	}
	if err := pm.FlushIfDue(); err != nil && log != nil {
		log.Warnf("[oam/pm] flush: %v", err)
	}
}

// RunPMFileWriter drives a TS 28.532 PM file writer for callers that
// wire OAM pieces individually rather than via Server. Each tick it
// samples `sampler` into the current granularity period and flushes a
// gzip measurement file when the period elapses. Blocks until ctx is
// done; returns immediately when PM is disabled. Intended to be run in
// its own goroutine.
func RunPMFileWriter(ctx context.Context, cfg PMConfig,
	sampler func() map[string]uint64, log Logger) {
	if !cfg.Enable {
		return
	}
	pm, err := NewPMWriter(cfg, log)
	if err != nil {
		log.Warnf("[oam/pm] config: %v", err)
		return
	}
	// Tick at the explicitly configured granularity period.
	tick := time.Duration(pm.cfg.GranularitySec) * time.Second
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			pmSampleAndFlush(pm, sampler, log)
		}
	}
}
