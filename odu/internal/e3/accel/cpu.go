// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package accel

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// CPUProvider is the GPU-free reference capture pipeline: it expands
// the newest UL transport-block bytes from the E3 data lake into
// deterministic pseudo-I/Q. One TB byte becomes one complex sample —
// I from the high nibble, Q from the low nibble, centered and scaled
// to a plausible int16 ADC range — so the stream is reproducible from
// the same traffic and visibly correlates with the UL payload without
// pretending to be RF.
type CPUProvider struct {
	src      SampleSource
	enabled  atomic.Bool
	sampling atomic.Int64 // deliver 1 of every n Capture calls

	mu         sync.Mutex
	calls      int64
	buf        []byte
	descriptor Descriptor
}

// newCPU wraps a SampleSource (the E3 lake) into a Provider using only
// validated deployment policy.
func newCPU(cfg Config, src SampleSource) (*CPUProvider, error) {
	if src == nil {
		return nil, fmt.Errorf("accel: CPU sample source is required")
	}
	p := &CPUProvider{
		src: src,
		buf: make([]byte, cfg.BufferSamples),
		descriptor: Descriptor{
			SourceName: cfg.SourceName, SampleRateHz: cfg.SampleRateHz,
			CenterFreqHz: cfg.CenterFrequencyHz, Synthetic: true,
		},
	}
	p.enabled.Store(*cfg.InitialEnabled)
	p.sampling.Store(int64(cfg.InitialSamplingRatio))
	return p, nil
}

// Describe advertises the synthetic pipeline.
func (p *CPUProvider) Describe() Descriptor {
	return p.descriptor
}

// Capture expands the newest TB bytes into pseudo-I/Q.
func (p *CPUProvider) Capture(maxSamples int) (Record, bool) {
	if !p.enabled.Load() || p.src == nil {
		return Record{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if n := p.sampling.Load(); n > 1 && p.calls%n != 0 {
		return Record{}, false
	}
	if maxSamples <= 0 || maxSamples > len(p.buf) {
		maxSamples = len(p.buf)
	}
	n, sfn, slot := p.src.RecentULTB(p.buf[:maxSamples])
	if n == 0 {
		return Record{}, false
	}
	iq := make([]int16, 2*n)
	for i := 0; i < n; i++ {
		b := p.buf[i]
		iq[2*i] = (int16(b>>4) - 8) << 8    // I: high nibble, centered
		iq[2*i+1] = (int16(b&0xF) - 8) << 8 // Q: low nibble, centered
	}
	return Record{
		SFN:         sfn,
		Slot:        slot,
		TimestampNs: time.Now().UnixNano(),
		IQ:          iq,
	}, true
}

// SetSamplingRatio delivers 1 of every n captures.
func (p *CPUProvider) SetSamplingRatio(n int) error {
	if n < 1 || n > 100 {
		return fmt.Errorf("accel: sampling ratio must be in 1..100")
	}
	p.sampling.Store(int64(n))
	return nil
}

// SetEnabled gates the stream.
func (p *CPUProvider) SetEnabled(on bool) { p.enabled.Store(on) }

// Close is a no-op for the CPU pipeline.
func (p *CPUProvider) Close() error { return nil }
