// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package pm — Performance Management. Periodically polls counters
// from the C data path bridge, packages them per the granularity
// period (GP), and offers them to consumers (file-based per 3GPP
// TS 28.532 §9, REST per O1 PM File Reporting MnS).
package pm

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// CounterSource is what PM polls each granularity period. The bridge
// implements this for the C-side counters; the RRM layer exposes its
// own counters via a second implementation.
type CounterSource interface {
	// Sample returns a flat map of counter-name → uint64 representing
	// the value at the moment of the call.
	Sample() map[string]uint64
	// Reset is called after each successful collection so the source
	// can clear or roll its monotonic accumulators (for delta-style
	// counters; gauges should treat this as a no-op).
	Reset()
}

// Reading is one collection at one GP boundary.
type Reading struct {
	When     time.Time
	Period   time.Duration
	Counters map[string]uint64
}

// Collector ticks at GP cadence, calls Source.Sample, ring-buffers
// the last N readings, and fans out the new reading to subscribed
// channels.
type Collector struct {
	src      CounterSource
	gp       time.Duration
	bufLen   int
	subQueue int

	mu       sync.RWMutex
	ring     []Reading
	subs     []chan<- Reading
	stopOnce sync.Once
	stopCh   chan struct{}
}

// NewCollector constructs a Collector that ticks every `gp`.
// `bufLen` is the size of the internal history ring (most recent N
// readings are queryable via History).
func NewCollector(src CounterSource, gp time.Duration, bufLen, subQueue int) (*Collector, error) {
	if src == nil {
		return nil, fmt.Errorf("pm: counter source is required")
	}
	if gp <= 0 {
		return nil, fmt.Errorf("pm: tick interval must be greater than zero")
	}
	if bufLen < 1 {
		return nil, fmt.Errorf("pm: buffer length must be greater than zero")
	}
	if subQueue < 1 {
		return nil, fmt.Errorf("pm: subscriber queue entries must be greater than zero")
	}
	return &Collector{src: src, gp: gp, bufLen: bufLen, subQueue: subQueue, stopCh: make(chan struct{})}, nil
}

// Start launches the polling goroutine. Idempotent.
func (c *Collector) Start(ctx context.Context) {
	go c.loop(ctx)
}

// Stop terminates the loop.
func (c *Collector) Stop() {
	c.stopOnce.Do(func() { close(c.stopCh) })
}

func (c *Collector) loop(ctx context.Context) {
	t := time.NewTicker(c.gp)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.stopCh:
			return
		case now := <-t.C:
			r := Reading{When: now, Period: c.gp, Counters: c.src.Sample()}
			c.src.Reset()
			c.push(r)
			c.fanout(r)
		}
	}
}

func (c *Collector) push(r Reading) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ring = append(c.ring, r)
	if len(c.ring) > c.bufLen {
		c.ring = c.ring[1:]
	}
}

func (c *Collector) fanout(r Reading) {
	c.mu.RLock()
	subs := append([]chan<- Reading(nil), c.subs...)
	c.mu.RUnlock()
	for _, ch := range subs {
		select {
		case ch <- r:
		default:
		}
	}
}

// History returns a copy of the last N readings (oldest first).
func (c *Collector) History() []Reading {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]Reading, len(c.ring))
	copy(out, c.ring)
	return out
}

// Subscribe returns a channel that receives every new Reading.
// Caller must drain promptly; events are dropped when the channel
// would block.
func (c *Collector) Subscribe() <-chan Reading {
	ch := make(chan Reading, c.subQueue)
	c.mu.Lock()
	c.subs = append(c.subs, ch)
	c.mu.Unlock()
	return ch
}
