// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package fm — Fault Management. Emits alarm-record notifications
// that the NETCONF server pushes to subscribed peers (the SMO) and
// optionally forwards via the O1 REST notification surface.
//
// 3GPP TS 28.532 §11 (Alarm List interface) is the schema model;
// the YANG types from codecs/gen/o1/o1-data-models cover the
// AlarmList container.
package fm

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Severity follows ITU-T X.733.
type Severity uint8

const (
	SevCritical Severity = iota
	SevMajor
	SevMinor
	SevWarning
	SevCleared
	SevIndeterminate
)

func (s Severity) String() string {
	switch s {
	case SevCritical:
		return "critical"
	case SevMajor:
		return "major"
	case SevMinor:
		return "minor"
	case SevWarning:
		return "warning"
	case SevCleared:
		return "cleared"
	}
	return "indeterminate"
}

// Alarm is one entry in the active alarm list.
type Alarm struct {
	ID            uint64
	Source        string // DN of the alarming object
	Type          string // alarm-type-id (e.g. "communications", "equipment")
	ProbableCause uint16 // ITU X.733 standard value
	Severity      Severity
	Specific      string // free-text specific-problem
	FirstRaised   time.Time
	LastChange    time.Time
	Cleared       bool
}

// Store is the active alarm catalogue. Cleared alarms move to a
// short tombstone window so consumers polling at a different cadence
// can correlate raise/clear events.
type Store struct {
	mu     sync.RWMutex
	nextID uint64
	active map[uint64]*Alarm
	subs   []chan<- AlarmEvent
}

// AlarmEvent surfaces every state change on subscribed channels.
type AlarmEvent struct {
	Alarm     Alarm
	EventType string // "raise", "change", "clear"
}

// NewStore constructs an empty store.
func NewStore() *Store {
	return &Store{active: map[uint64]*Alarm{}}
}

// Raise (or update) an alarm. Returns the ID. If an alarm matching
// the (Source, Type, ProbableCause) tuple already exists, its
// severity and timestamps are updated; otherwise a new ID is minted.
func (s *Store) Raise(src, typ string, cause uint16, sev Severity, specific string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.active {
		if a.Source == src && a.Type == typ && a.ProbableCause == cause {
			old := *a
			a.Severity = sev
			a.Specific = specific
			a.LastChange = time.Now()
			a.Cleared = false
			s.fanout(AlarmEvent{Alarm: *a, EventType: classifyEvent(old, *a)})
			return a.ID
		}
	}
	id := atomic.AddUint64(&s.nextID, 1)
	a := &Alarm{
		ID: id, Source: src, Type: typ, ProbableCause: cause,
		Severity: sev, Specific: specific,
		FirstRaised: time.Now(), LastChange: time.Now(),
	}
	s.active[id] = a
	s.fanout(AlarmEvent{Alarm: *a, EventType: "raise"})
	return id
}

// Clear marks an alarm cleared. The entry stays in the store with
// Cleared=true; the actual removal is up to a janitor goroutine the
// caller wires later.
func (s *Store) Clear(id uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.active[id]
	if !ok {
		return
	}
	a.Cleared = true
	a.LastChange = time.Now()
	a.Severity = SevCleared
	s.fanout(AlarmEvent{Alarm: *a, EventType: "clear"})
}

// Snapshot returns a copy of currently-active alarms.
func (s *Store) Snapshot() []Alarm {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Alarm, 0, len(s.active))
	for _, a := range s.active {
		out = append(out, *a)
	}
	return out
}

// Subscribe returns a channel that receives every alarm event.
// Callers must drain promptly; the store drops events when the channel
// would block (no back-pressure into the alarm raisers).
func (s *Store) Subscribe(buf int) (<-chan AlarmEvent, error) {
	if buf < 1 {
		return nil, fmt.Errorf("fm: subscriber queue entries must be greater than zero")
	}
	ch := make(chan AlarmEvent, buf)
	s.mu.Lock()
	s.subs = append(s.subs, ch)
	s.mu.Unlock()
	return ch, nil
}

func (s *Store) fanout(ev AlarmEvent) {
	for _, ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func classifyEvent(old, new Alarm) string {
	if !old.Cleared && new.Cleared {
		return "clear"
	}
	if old.Severity != new.Severity || old.Specific != new.Specific {
		return "change"
	}
	return "change"
}
