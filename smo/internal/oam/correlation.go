// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"sync"
	"time"
)

// AlarmRecord — what the correlator publishes to subscribers.
type AlarmRecord struct {
	Source    string    `json:"source"`
	EventType string    `json:"event_type"`
	Severity  string    `json:"severity"`
	Cause     string    `json:"cause"`
	Count     int       `json:"count"`
	FirstAt   time.Time `json:"first_at"`
	LastAt    time.Time `json:"last_at"`
}

// AlarmCorrelator suppresses duplicates: alarms with the same
// (Source, EventType, Cause) key within `window` get merged into a
// single record with an incremented Count and refreshed LastAt.
type AlarmCorrelator struct {
	window time.Duration

	mu      sync.Mutex
	records map[string]*AlarmRecord
}

// NewAlarmCorrelator constructs a correlator from the validated configured
// window; it does not substitute a duration.
func NewAlarmCorrelator(window time.Duration) *AlarmCorrelator {
	return &AlarmCorrelator{window: window, records: make(map[string]*AlarmRecord)}
}

func alarmKey(a AlarmRecord) string {
	return a.Source + "|" + a.EventType + "|" + a.Cause
}

// Ingest folds one alarm into the correlator. Returns the updated
// record so callers can decide whether to publish.
func (c *AlarmCorrelator) Ingest(a AlarmRecord) AlarmRecord {
	if a.FirstAt.IsZero() {
		a.FirstAt = time.Now()
	}
	if a.LastAt.IsZero() {
		a.LastAt = a.FirstAt
	}
	if a.Count == 0 {
		a.Count = 1
	}
	k := alarmKey(a)
	c.mu.Lock()
	defer c.mu.Unlock()
	if rec, ok := c.records[k]; ok && a.LastAt.Sub(rec.LastAt) < c.window {
		rec.Count++
		rec.LastAt = a.LastAt
		if a.Severity > rec.Severity {
			rec.Severity = a.Severity
		}
		return *rec
	}
	rec := a
	c.records[k] = &rec
	return rec
}

// Snapshot returns active correlated records.
func (c *AlarmCorrelator) Snapshot() []AlarmRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]AlarmRecord, 0, len(c.records))
	for _, r := range c.records {
		out = append(out, *r)
	}
	return out
}

// Sweep clears records older than `maxAge`.
func (c *AlarmCorrelator) Sweep(maxAge time.Duration) int {
	cutoff := time.Now().Add(-maxAge)
	c.mu.Lock()
	defer c.mu.Unlock()
	removed := 0
	for k, r := range c.records {
		if r.LastAt.Before(cutoff) {
			delete(c.records, k)
			removed++
		}
	}
	return removed
}

// Raise satisfies the notify.AlarmSink contract — wraps Ingest so
// the NETCONF notification consumer can push raise events without
// depending on the AlarmRecord shape.
func (c *AlarmCorrelator) Raise(source, typ, severity, specific string) uint64 {
	c.Ingest(AlarmRecord{
		Source:    source,
		EventType: typ,
		Severity:  severity,
		Cause:     specific,
	})
	return alarmKeyHash(source, typ)
}

// Clear removes every record matching (source, type) regardless of
// the cause-string component of the key. The notify consumer
// doesn't carry the original cause forward on a clear event.
func (c *AlarmCorrelator) Clear(source, typ string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, r := range c.records {
		if r.Source == source && r.EventType == typ {
			delete(c.records, k)
		}
	}
}

// alarmKeyHash returns a stable uint64 derived from (source, type).
// FNV-1a — cheap, no allocation.
func alarmKeyHash(source, typ string) uint64 {
	const prime = uint64(1099511628211)
	h := uint64(14695981039346656037)
	for i := 0; i < len(source); i++ {
		h ^= uint64(source[i])
		h *= prime
	}
	h ^= '|'
	h *= prime
	for i := 0; i < len(typ); i++ {
		h ^= uint64(typ[i])
		h *= prime
	}
	return h
}
