// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package fm

import (
	"sync"
	"time"
)

// Correlator suppresses duplicate alarms within a short window. If
// the same (Source, Type, ProbableCause) tuple is raised again before
// `WindowSeconds` elapses, the second Raise is ignored. A separate
// `EscalateSeconds` window upgrades repeated alarms by one severity
// level (warning → minor → major → critical) up to a configurable cap.
//
// The Correlator wraps an existing Store; callers swap their usage
// from store.Raise(...) to corr.Raise(...) without touching anything
// else.
type Correlator struct {
	store          *Store
	mu             sync.Mutex
	recent         map[string]time.Time
	escalateAt     map[string]int
	window         time.Duration
	escWindow      time.Duration
	escSeverityCap Severity
}

// NewCorrelator wires up a correlator with the given window and
// escalation knobs. Pass `escSeverityCap == SevCritical` for no cap.
func NewCorrelator(s *Store, window, escWindow time.Duration, cap Severity) *Correlator {
	if window <= 0 {
		return nil
	}
	if escWindow <= 0 {
		return nil
	}
	return &Correlator{
		store:          s,
		recent:         make(map[string]time.Time),
		escalateAt:     make(map[string]int),
		window:         window,
		escWindow:      escWindow,
		escSeverityCap: cap,
	}
}

// Raise dispatches to the wrapped store if the alarm is novel, or
// silently drops a duplicate. Returns the underlying store ID (0 when
// the alarm was suppressed).
func (c *Correlator) Raise(src, typ string, cause uint16, sev Severity, specific string) uint64 {
	key := correlateKey(src, typ, cause)
	c.mu.Lock()
	last, seen := c.recent[key]
	now := time.Now()
	if seen && now.Sub(last) < c.window {
		c.mu.Unlock()
		return 0
	}
	if seen && now.Sub(last) < c.escWindow {
		// Escalate by one severity step.
		c.escalateAt[key]++
		sev = clampSeverity(escalateSeverity(sev, c.escalateAt[key]), c.escSeverityCap)
	} else {
		c.escalateAt[key] = 0
	}
	c.recent[key] = now
	c.mu.Unlock()
	return c.store.Raise(src, typ, cause, sev, specific)
}

// Clear forwards to the wrapped store and drops the correlation key.
func (c *Correlator) Clear(id uint64, src, typ string, cause uint16) {
	c.store.Clear(id)
	key := correlateKey(src, typ, cause)
	c.mu.Lock()
	delete(c.recent, key)
	delete(c.escalateAt, key)
	c.mu.Unlock()
}

func correlateKey(src, typ string, cause uint16) string {
	const sep = "|"
	out := make([]byte, 0, len(src)+len(typ)+8)
	out = append(out, src...)
	out = append(out, sep...)
	out = append(out, typ...)
	out = append(out, sep...)
	out = append(out, byte(cause>>8), byte(cause))
	return string(out)
}

// escalateSeverity walks down toward Critical (0) by `steps`.
func escalateSeverity(s Severity, steps int) Severity {
	v := int(s) - steps
	if v < 0 {
		v = 0
	}
	return Severity(v)
}

func clampSeverity(s, cap Severity) Severity {
	if cap == SevCritical {
		return s
	}
	if s < cap {
		return cap
	}
	return s
}
