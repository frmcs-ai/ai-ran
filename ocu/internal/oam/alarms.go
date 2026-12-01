// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Severity is the local alarm API's complete emitted set. No broader
// standards-conformance claim is made without the corresponding local text.
type Severity uint8

const (
	SeverityCleared       Severity = 0
	SeverityIndeterminate Severity = 1
	SeverityCritical      Severity = 2
	SeverityMajor         Severity = 3
	SeverityMinor         Severity = 4
	SeverityWarning       Severity = 5
)

func (s Severity) String() string {
	switch s {
	case SeverityCleared:
		return "CLEARED"
	case SeverityCritical:
		return "CRITICAL"
	case SeverityMajor:
		return "MAJOR"
	case SeverityMinor:
		return "MINOR"
	case SeverityWarning:
		return "WARNING"
	case SeverityIndeterminate:
		return "INDETERMINATE"
	}
	return "UNKNOWN"
}

// FMAlarm — one currently-active FM alarm record. Distinct from
// the older oam.Alarm shape (which was for the bigger oam.Server
// not currently wired) so we can keep both during the migration.
type FMAlarm struct {
	ID         uint64    `json:"id"`
	At         time.Time `json:"at"`
	Source     string    `json:"source"` // e.g. "ocu1-up:e2ap"
	Type       string    `json:"type"`   // e.g. "e2-association-down"
	Severity   Severity  `json:"severity"`
	SpecificAt string    `json:"specific,omitempty"`
	Cleared    bool      `json:"cleared,omitempty"`
	ClearedAt  time.Time `json:"cleared_at,omitempty"`
}

// AlarmStore is the FM store. Raise / Clear are dedup'd by
// (source, type) tuple so re-raising an active alarm just touches
// the timestamp instead of issuing a duplicate event.
type AlarmStore struct {
	mu     sync.Mutex
	nextID atomic.Uint64
	byKey  map[alarmKey]uint64 // (source|type) → ID
	byID   map[uint64]*FMAlarm
	subs   []chan AlarmEvent
	closed bool
}

type alarmKey struct{ source, typ string }

// AlarmEvent is delivered to subscribers when an alarm is raised
// or cleared. The forwarder reads it and POSTs a VES fault event.
type AlarmEvent struct {
	Alarm   FMAlarm
	Cleared bool // true when this event represents a Clear
}

// NewAlarmStore returns an empty store.
func NewAlarmStore() *AlarmStore {
	return &AlarmStore{
		byKey: map[alarmKey]uint64{},
		byID:  map[uint64]*FMAlarm{},
	}
}

// Raise records or refreshes an alarm. Returns the alarm ID
// (existing or newly assigned).
func (s *AlarmStore) Raise(source, typ string, sev Severity, specific string) uint64 {
	s.mu.Lock()
	k := alarmKey{source, typ}
	if id, ok := s.byKey[k]; ok {
		s.byID[id].At = time.Now()
		s.byID[id].Severity = sev
		if specific != "" {
			s.byID[id].SpecificAt = specific
		}
		ev := AlarmEvent{Alarm: *s.byID[id]}
		s.mu.Unlock()
		s.fanout(ev)
		return id
	}
	id := s.nextID.Add(1)
	a := &FMAlarm{
		ID: id, At: time.Now(),
		Source: source, Type: typ,
		Severity: sev, SpecificAt: specific,
	}
	s.byKey[k] = id
	s.byID[id] = a
	ev := AlarmEvent{Alarm: *a}
	s.mu.Unlock()
	s.fanout(ev)
	return id
}

// Clear marks the (source, type) tuple as resolved.
func (s *AlarmStore) Clear(source, typ string) {
	s.mu.Lock()
	k := alarmKey{source, typ}
	id, ok := s.byKey[k]
	if !ok {
		s.mu.Unlock()
		return
	}
	a := s.byID[id]
	a.Cleared = true
	a.ClearedAt = time.Now()
	delete(s.byKey, k)
	ev := AlarmEvent{Alarm: *a, Cleared: true}
	delete(s.byID, id)
	s.mu.Unlock()
	s.fanout(ev)
}

// Snapshot returns the current active alarms.
func (s *AlarmStore) Snapshot() []FMAlarm {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]FMAlarm, 0, len(s.byID))
	for _, a := range s.byID {
		out = append(out, *a)
	}
	return out
}

// Subscribe returns a buffered channel of every alarm transition.
// Slow consumers drop events (non-blocking publish).
func (s *AlarmStore) Subscribe(buf int) <-chan AlarmEvent {
	ch := make(chan AlarmEvent, buf)
	s.mu.Lock()
	if !s.closed {
		s.subs = append(s.subs, ch)
	}
	s.mu.Unlock()
	return ch
}

func (s *AlarmStore) fanout(ev AlarmEvent) {
	s.mu.Lock()
	subs := append([]chan AlarmEvent(nil), s.subs...)
	s.mu.Unlock()
	for _, ch := range subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// AlarmForwarder reads from an AlarmStore subscription and POSTs
// each transition as a VES "fault" domain event. Mirrors the
// odu/internal/oam/fmfwd shape but uses the OCU oam.VESClient.
type AlarmForwarder struct {
	store        *AlarmStore
	ves          *VESClient
	source       string
	log          Logger
	queueEntries int
	stopOnce     sync.Once
	stop         chan struct{}
}

// NewAlarmForwarder wires the forwarder. `source` is the VES
// sourceName (e.g. "ocu1" / "ocu1-up").
func NewAlarmForwarder(store *AlarmStore, ves *VESClient, sourceName string, queueEntries int, log Logger) (*AlarmForwarder, error) {
	if store == nil || ves == nil || sourceName == "" || queueEntries <= 0 {
		return nil, fmt.Errorf("oam alarm forwarder: store, VES client, source name, and positive queue are required")
	}
	return &AlarmForwarder{
		store:        store,
		ves:          ves,
		source:       sourceName,
		log:          log,
		queueEntries: queueEntries,
		stop:         make(chan struct{}),
	}, nil
}

// Start launches the forwarder goroutine.
func (f *AlarmForwarder) Start(ctx context.Context) {
	if f == nil || f.store == nil || f.ves == nil {
		return
	}
	ch := f.store.Subscribe(f.queueEntries)
	go f.run(ctx, ch)
}

// Stop signals shutdown. Idempotent.
func (f *AlarmForwarder) Stop() {
	f.stopOnce.Do(func() { close(f.stop) })
}

func (f *AlarmForwarder) run(ctx context.Context, ch <-chan AlarmEvent) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.stop:
			return
		case ev := <-ch:
			f.publish(ctx, ev)
		}
	}
}

func (f *AlarmForwarder) publish(ctx context.Context, ev AlarmEvent) {
	event := buildVESFault(f.source, ev)
	if err := f.ves.Post(ctx, event); err != nil {
		if f.log != nil {
			f.log.Warnf("[oam.alarmfwd] POST: %v", err)
		}
	}
}

// buildVESFault renders a VES Common Event Format domain=fault
// event from the AlarmEvent.
func buildVESFault(source string, ev AlarmEvent) map[string]any {
	now := time.Now().UTC()
	sev := ev.Alarm.Severity.String()
	if ev.Cleared {
		sev = "NORMAL"
	}
	return map[string]any{
		"event": map[string]any{
			"commonEventHeader": map[string]any{
				"domain":                  "fault",
				"eventName":               ev.Alarm.Type,
				"eventId":                 ev.Alarm.Type + "-" + now.Format("20060102T150405.000000Z"),
				"sourceName":              source,
				"reportingEntityName":     source,
				"priority":                priorityFor(ev.Alarm.Severity),
				"vesEventListenerVersion": "7.2.1",
				"startEpochMicrosec":      uint64(ev.Alarm.At.UnixMicro()),
				"lastEpochMicrosec":       uint64(now.UnixMicro()),
				"version":                 "4.1",
			},
			"faultFields": map[string]any{
				"faultFieldsVersion": "4.0",
				"alarmCondition":     ev.Alarm.Type,
				"specificProblem":    ev.Alarm.SpecificAt,
				"eventSeverity":      sev,
				"eventSourceType":    "card",
				"eventCategory":      "processingErrorAlarm",
				"alarmInterfaceA":    ev.Alarm.Source,
				"vfStatus":           vfStatusFor(ev.Cleared),
			},
		},
	}
}

func priorityFor(s Severity) string {
	switch s {
	case SeverityCritical:
		return "High"
	case SeverityMajor, SeverityMinor:
		return "Medium"
	}
	return "Normal"
}

func vfStatusFor(cleared bool) string {
	if cleared {
		return "Active"
	}
	return "Active"
}
