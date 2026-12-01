// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"fmt"
	"sync"
	"time"
)

// KPISeries is a per-name time series with bounded retention.
type KPISeries struct {
	Name    string
	Samples []KPISample
	Max     int
}

// KPISample — one observation.
type KPISample struct {
	At    time.Time
	Value float64
}

// KPIEngine accumulates counters and computes derived KPIs (e.g.
// success rate = success / attempts).
type KPIEngine struct {
	mu          sync.Mutex
	seriesLimit int
	series      map[string]*KPISeries
	subscribers []chan KPIEvent
}

// KPIEvent is the local live-dashboard event emitted by every Observe call.
// It is not the TS 28.532 Streaming Data Reporting MnS payload.
type KPIEvent struct {
	Name  string    `json:"name"`
	Value float64   `json:"value"`
	At    time.Time `json:"at"`
}

func NewKPIEngine(seriesLimit int) (*KPIEngine, error) {
	if seriesLimit <= 0 {
		return nil, fmt.Errorf("kpi: series entry limit must be greater than zero")
	}
	return &KPIEngine{series: make(map[string]*KPISeries), seriesLimit: seriesLimit}, nil
}

// Observe records a sample and fans the event out to subscribers.
func (e *KPIEngine) Observe(name string, value float64) {
	now := time.Now()
	e.mu.Lock()
	s, ok := e.series[name]
	if !ok {
		s = &KPISeries{Name: name, Max: e.seriesLimit}
		e.series[name] = s
	}
	if len(s.Samples) >= s.Max {
		s.Samples = s.Samples[1:]
	}
	s.Samples = append(s.Samples, KPISample{At: now, Value: value})
	subs := append([]chan KPIEvent(nil), e.subscribers...)
	e.mu.Unlock()

	ev := KPIEvent{Name: name, Value: value, At: now}
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
			// Slow-subscriber drops are explicit local backpressure policy.
			// Checked-in TS 28.532 clause 11.2 is Void and grants no
			// sampling or loss allowance.
		}
	}
}

// Subscribe returns a buffered channel of every Observe call.
// Returns the channel + an unsubscribe closer. Used by the local live-KPI
// dashboard SSE endpoint.
func (e *KPIEngine) Subscribe(buf int) (<-chan KPIEvent, func(), error) {
	if buf <= 0 {
		return nil, nil, fmt.Errorf("kpi: subscriber queue entries must be greater than zero")
	}
	ch := make(chan KPIEvent, buf)
	e.mu.Lock()
	e.subscribers = append(e.subscribers, ch)
	e.mu.Unlock()
	closer := func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		for i, c := range e.subscribers {
			if c == ch {
				e.subscribers = append(e.subscribers[:i], e.subscribers[i+1:]...)
				close(ch)
				return
			}
		}
	}
	return ch, closer, nil
}

// Rate computes (numerator/denominator) over the last `window` window.
// Returns 0 when there's no data or denominator is zero.
func (e *KPIEngine) Rate(numerator, denominator string, window time.Duration) float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := sumLast(e.series[numerator], window)
	d := sumLast(e.series[denominator], window)
	if d == 0 {
		return 0
	}
	return n / d
}

// Average computes the simple mean of `name` over the last `window`.
func (e *KPIEngine) Average(name string, window time.Duration) float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.series[name]
	if !ok || len(s.Samples) == 0 {
		return 0
	}
	cutoff := time.Now().Add(-window)
	sum := 0.0
	count := 0
	for _, sm := range s.Samples {
		if sm.At.Before(cutoff) {
			continue
		}
		sum += sm.Value
		count++
	}
	if count == 0 {
		return 0
	}
	return sum / float64(count)
}

// Snapshot returns the current series catalogue.
func (e *KPIEngine) Snapshot() []KPISeries {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]KPISeries, 0, len(e.series))
	for _, s := range e.series {
		samples := make([]KPISample, len(s.Samples))
		copy(samples, s.Samples)
		out = append(out, KPISeries{Name: s.Name, Samples: samples, Max: s.Max})
	}
	return out
}

func sumLast(s *KPISeries, window time.Duration) float64 {
	if s == nil {
		return 0
	}
	cutoff := time.Now().Add(-window)
	sum := 0.0
	for _, sm := range s.Samples {
		if sm.At.Before(cutoff) {
			continue
		}
		sum += sm.Value
	}
	return sum
}
