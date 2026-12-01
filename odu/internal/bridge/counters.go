// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"sync"
	"sync/atomic"
)

// Counters is the Go-side gauge/accumulator surface PM polls. The C
// data path doesn't yet export typed counters through up_api.h; until
// it does, this struct holds the gauges other Go subsystems publish
// (e.g. F1AP UE counts, RRM PRB usage, bridge ring depths) so PM can
// scrape them through one consistent CounterSource.
//
// All methods are safe for concurrent use. Counter names are identifiers in
// the local PM/E2SM-KPM measurement registry (camelCase, dot-scoped).
type Counters struct {
	mu     sync.RWMutex
	gauges map[string]*atomic.Int64
}

// NewCounters returns an empty registry.
func NewCounters() *Counters {
	return &Counters{gauges: make(map[string]*atomic.Int64)}
}

// Gauge registers (or returns existing) gauge by name.
func (c *Counters) Gauge(name string) *atomic.Int64 {
	c.mu.RLock()
	g, ok := c.gauges[name]
	c.mu.RUnlock()
	if ok {
		return g
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if g, ok := c.gauges[name]; ok {
		return g
	}
	g = &atomic.Int64{}
	c.gauges[name] = g
	return g
}

// Set replaces the gauge value.
func (c *Counters) Set(name string, v int64) { c.Gauge(name).Store(v) }

// Add adjusts the gauge.
func (c *Counters) Add(name string, delta int64) { c.Gauge(name).Add(delta) }

// Sample implements oam/pm.CounterSource. Returns a flat snapshot of
// every registered gauge.
func (c *Counters) Sample() map[string]uint64 {
	c.mu.RLock()
	out := make(map[string]uint64, len(c.gauges))
	for name, g := range c.gauges {
		v := g.Load()
		if v < 0 {
			v = 0
		}
		out[name] = uint64(v)
	}
	c.mu.RUnlock()
	return out
}

// Reset is a no-op for gauges — they always reflect the current state,
// not a delta. PM treats this as a hint, not a requirement.
func (c *Counters) Reset() {}
