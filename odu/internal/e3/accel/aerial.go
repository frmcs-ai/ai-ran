// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build aerial

package accel

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// AerialProvider attaches the NVIDIA Aerial Data Lake real-time
// capture: ACAR's Data Lake Collection App taps UL FH I/Q and FAPI
// messages in DU-Low and republishes the in-memory DB over a socket
// interface (see docs.nvidia.com/aerial, "dApp hardware and software
// architecture"). This provider is that socket's consumer.
//
// Wire assumption (the adapter point — revisit against the deployed
// ACAR version when GPU hardware is attached): a stream of records
//
//	uint32 BE payloadLen | uint16 BE sfn | uint16 BE slot |
//	uint32 BE sampleCount | sampleCount × (int16 LE I, int16 LE Q)
//
// served at the explicitly configured Data Lake address. Everything
// above this reader — Provider surface, AERIAL-SM, E3 agent, dApps —
// is already final; only this framing tracks ACAR.
type AerialProvider struct {
	conn     net.Conn
	enabled  atomic.Bool
	sampling atomic.Int64

	mu             sync.Mutex
	latest         Record
	fresh          bool
	closed         bool
	calls          int64
	descriptor     Descriptor
	maxRecordBytes uint32
}

func newAerial(cfg Config) (Provider, error) {
	conn, err := net.DialTimeout("tcp", cfg.DataLakeAddr, cfg.DialTimeout)
	if err != nil {
		return nil, fmt.Errorf("accel: aerial data lake %s: %w", cfg.DataLakeAddr, err)
	}
	p := &AerialProvider{
		conn: conn,
		descriptor: Descriptor{
			SourceName:   cfg.SourceName,
			SampleRateHz: cfg.SampleRateHz,
			CenterFreqHz: cfg.CenterFrequencyHz,
			Synthetic:    false,
		},
		maxRecordBytes: cfg.MaxRecordBytes,
	}
	p.enabled.Store(*cfg.InitialEnabled)
	p.sampling.Store(int64(cfg.InitialSamplingRatio))
	go p.readLoop()
	return p, nil
}

func (p *AerialProvider) readLoop() {
	hdr := make([]byte, 4)
	for {
		if _, err := io.ReadFull(p.conn, hdr); err != nil {
			return
		}
		n := binary.BigEndian.Uint32(hdr)
		if n < 8 || n > p.maxRecordBytes {
			return // desynced
		}
		body := make([]byte, n)
		if _, err := io.ReadFull(p.conn, body); err != nil {
			return
		}
		sfn := binary.BigEndian.Uint16(body[0:2])
		slot := binary.BigEndian.Uint16(body[2:4])
		count := int(binary.BigEndian.Uint32(body[4:8]))
		if 8+4*count > len(body) {
			continue
		}
		iq := make([]int16, 2*count)
		for i := range iq {
			iq[i] = int16(binary.LittleEndian.Uint16(body[8+2*i:]))
		}
		p.mu.Lock()
		p.latest = Record{SFN: sfn, Slot: slot,
			TimestampNs: time.Now().UnixNano(), IQ: iq}
		p.fresh = true
		p.mu.Unlock()
	}
}

// Describe advertises the live cuPHY capture.
func (p *AerialProvider) Describe() Descriptor {
	return p.descriptor
}

// Capture hands out the newest Data Lake record once.
func (p *AerialProvider) Capture(maxSamples int) (Record, bool) {
	if !p.enabled.Load() {
		return Record{}, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.fresh {
		return Record{}, false
	}
	p.calls++
	p.fresh = false
	if n := p.sampling.Load(); n > 1 && p.calls%n != 0 {
		return Record{}, false
	}
	rec := p.latest
	if maxSamples > 0 && len(rec.IQ) > 2*maxSamples {
		rec.IQ = rec.IQ[:2*maxSamples]
	}
	return rec, true
}

// SetSamplingRatio is applied upstream by ACAR config; locally we
// just thin the delivery.
func (p *AerialProvider) SetSamplingRatio(n int) error {
	if n < 1 || n > 100 {
		return fmt.Errorf("accel: sampling ratio must be in 1..100")
	}
	p.sampling.Store(int64(n))
	return nil
}

// SetEnabled gates the stream.
func (p *AerialProvider) SetEnabled(on bool) { p.enabled.Store(on) }

// Close drops the Data Lake connection.
func (p *AerialProvider) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil
	}
	p.closed = true
	return p.conn.Close()
}
