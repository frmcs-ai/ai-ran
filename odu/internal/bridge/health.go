// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"sync"
	"sync/atomic"
	"time"
)

// Health tracks bridge / L1 liveness derived from the nFAPI heartbeat.
// Each EV_NFAPI_RX (or EV_NFAPI_HEARTBEAT in the milestone-5 catalogue)
// must touch HeartbeatNow; consumers (OAM alarm correlator, webservice
// dashboard) poll Snapshot for the most recent timing.
type Health struct {
	lastHeartbeat atomic.Int64 // unix nanos
	missed        atomic.Int64

	mu     sync.RWMutex
	timeout time.Duration
	cb     func(state HealthState)
	state  HealthState
}

// HealthState surfaces the binary up/down judgement.
type HealthState uint8

const (
	HealthUp   HealthState = 0
	HealthDown HealthState = 1
)

// NewHealth constructs a Health tracker with the given heartbeat
// timeout. A timeout of 0 disables the down-detection (only the
// counters update).
func NewHealth(timeout time.Duration) *Health {
	h := &Health{timeout: timeout, state: HealthUp}
	h.HeartbeatNow()
	return h
}

// HeartbeatNow records that an L1 heartbeat just arrived.
func (h *Health) HeartbeatNow() {
	h.lastHeartbeat.Store(time.Now().UnixNano())
}

// CheckTick is invoked by a supervisor every few hundred ms — returns
// true iff the state transitioned (so callers can fire alarms).
func (h *Health) CheckTick(now time.Time) bool {
	h.mu.RLock()
	timeout := h.timeout
	prev := h.state
	cb := h.cb
	h.mu.RUnlock()
	if timeout <= 0 {
		return false
	}
	last := h.lastHeartbeat.Load()
	if last == 0 {
		return false
	}
	desired := HealthUp
	if now.UnixNano()-last > int64(timeout) {
		desired = HealthDown
	}
	if desired == prev {
		return false
	}
	h.mu.Lock()
	if h.state != desired {
		h.state = desired
		if desired == HealthDown {
			h.missed.Add(1)
		}
	}
	h.mu.Unlock()
	if cb != nil {
		cb(desired)
	}
	return true
}

// OnStateChange registers a single callback fired on transition.
func (h *Health) OnStateChange(cb func(state HealthState)) {
	h.mu.Lock()
	h.cb = cb
	h.mu.Unlock()
}

// State returns the current up/down judgement.
func (h *Health) State() HealthState {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.state
}

// Snapshot returns the latest heartbeat timing for observability.
type HealthSnapshot struct {
	LastHeartbeat time.Time
	State         HealthState
	MissCount     int64
}

func (h *Health) Snapshot() HealthSnapshot {
	last := h.lastHeartbeat.Load()
	h.mu.RLock()
	st := h.state
	h.mu.RUnlock()
	return HealthSnapshot{
		LastHeartbeat: time.Unix(0, last),
		State:         st,
		MissCount:     h.missed.Load(),
	}
}

// PublishToCounters mirrors the Health snapshot into a bridge.Counters
// instance so PM / dashboard scrape it alongside the other gauges.
func (h *Health) PublishToCounters(c *Counters) {
	if c == nil {
		return
	}
	s := h.Snapshot()
	c.Set("bridge.l1.heartbeatAgeMs", time.Since(s.LastHeartbeat).Milliseconds())
	c.Set("bridge.l1.missCount", s.MissCount)
	if s.State == HealthUp {
		c.Set("bridge.l1.up", 1)
	} else {
		c.Set("bridge.l1.up", 0)
	}
}
