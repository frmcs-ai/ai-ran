// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import "sync"

// PMSnapshot is the minimal contract KPM consumes — a single
// `Sample()` that returns name→value counters. oam/pm.Collector
// satisfies it via Collector.LastSample().
type PMSnapshot interface {
	Sample() map[string]uint64
}

// Source is the ready-made CounterSource implementation that wraps a
// PMSnapshot + per-UE overrides. The bridge owns one instance and
// registers it on the KPM Indicator; the PM collector publishes
// gauges into the shared sink (oam/pm.Collector → CounterSource).
type Source struct {
	pm PMSnapshot

	mu  sync.RWMutex
	ueC map[string]uint64 // optional explicit per-UE overrides
	// ueS holds full per-UE counter snapshots keyed by gNB-DU UE
	// F1AP ID (E2SM common §6.2.2.6) — the feed for UE-level KPM
	// Report Styles 3/4/5 (IndMsg Format 2/3). The DU bridge is the
	// producer: it publishes a snapshot per UE whenever the RRM /
	// MAC layer exports per-UE PM, and calls RemoveUE on UE Context
	// Release. See PerUECounterSource.
	ueS map[uint32]map[string]uint64
}

// NewSource constructs a Source backed by `pm`.
func NewSource(pm PMSnapshot) *Source {
	return &Source{
		pm:  pm,
		ueC: make(map[string]uint64),
		ueS: make(map[uint32]map[string]uint64),
	}
}

// CellCounters implements kpm.CounterSource. NR-CGI selection is a
// pass-through today — every counter the PM layer exports is
// considered cell-scoped.
func (s *Source) CellCounters(nrcgi []byte) map[string]uint64 {
	_ = nrcgi
	if s.pm == nil {
		return map[string]uint64{}
	}
	return s.pm.Sample()
}

// UECounters implements kpm.CounterSource. For now we return any
// explicit overrides keyed by the UE's stringified bytes; richer
// per-UE PM lands when the bridge exports it.
func (s *Source) UECounters(ueIDs [][]byte) map[string]uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]uint64, len(ueIDs))
	for _, id := range ueIDs {
		if v, ok := s.ueC[string(id)]; ok {
			out[string(id)] = v
		}
	}
	return out
}

// SetUECounter explicitly publishes a per-UE counter (test/diagnostic
// surface — RC handlers may inject values they want to expose).
func (s *Source) SetUECounter(ueID []byte, v uint64) {
	s.mu.Lock()
	s.ueC[string(ueID)] = v
	s.mu.Unlock()
}

// SetUESample publishes (replaces) the full counter snapshot for one
// UE, keyed by its gNB-DU UE F1AP ID. This is the plumbing point for
// UE-level KPM reporting (E2SM-KPM §8.2.1.4.2 / §8.2.1.4.3): the DU
// bridge calls it each PM granularity period per tracked UE.
// The map is copied — callers may reuse their buffer.
func (s *Source) SetUESample(ueID uint32, counters map[string]uint64) {
	cp := make(map[string]uint64, len(counters))
	for k, v := range counters {
		cp[k] = v
	}
	s.mu.Lock()
	s.ueS[ueID] = cp
	s.mu.Unlock()
}

// RemoveUE drops a UE's snapshot (UE Context Release path).
func (s *Source) RemoveUE(ueID uint32) {
	s.mu.Lock()
	delete(s.ueS, ueID)
	s.mu.Unlock()
}

// PerUECounters implements PerUECounterSource: snapshot of every
// tracked UE, UEID-ascending.
func (s *Source) PerUECounters() []UESample {
	s.mu.RLock()
	out := make([]UESample, 0, len(s.ueS))
	for id, c := range s.ueS {
		cp := make(map[string]uint64, len(c))
		for k, v := range c {
			cp[k] = v
		}
		out = append(out, UESample{UEID: id, Counters: cp})
	}
	s.mu.RUnlock()
	// insertion sort — N is small (tracked UEs per DU cell).
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j-1].UEID > out[j].UEID; j-- {
			out[j-1], out[j] = out[j], out[j-1]
		}
	}
	return out
}
