// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAlarmStore_RaiseClearLifecycle(t *testing.T) {
	s := NewAlarmStore()
	id := s.Raise("ocu1:e2ap", "e2-down", SeverityCritical, "ric.local:36421 unreachable")
	if id == 0 {
		t.Fatal("Raise returned 0 ID")
	}
	if got := len(s.Snapshot()); got != 1 {
		t.Errorf("snapshot=%d, want 1", got)
	}

	// Re-raise same (source, type) reuses the ID.
	id2 := s.Raise("ocu1:e2ap", "e2-down", SeverityCritical, "")
	if id2 != id {
		t.Errorf("re-raise allocated new ID: %d → %d", id, id2)
	}
	if got := len(s.Snapshot()); got != 1 {
		t.Errorf("dedup failed: snapshot=%d", got)
	}

	// Clear removes from the active set.
	s.Clear("ocu1:e2ap", "e2-down")
	if got := len(s.Snapshot()); got != 0 {
		t.Errorf("after clear: snapshot=%d", got)
	}
}

func TestAlarmStore_SubscribeDeliversRaiseAndClear(t *testing.T) {
	s := NewAlarmStore()
	ch := s.Subscribe(4)
	s.Raise("ocu1:f1ap", "f1-peer-lost", SeverityMajor, "du1 unreachable")
	s.Clear("ocu1:f1ap", "f1-peer-lost")

	var raise, clear AlarmEvent
	select {
	case raise = <-ch:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("no raise event")
	}
	select {
	case clear = <-ch:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("no clear event")
	}
	if raise.Cleared {
		t.Error("first event flagged Cleared")
	}
	if !clear.Cleared {
		t.Error("second event not flagged Cleared")
	}
	if raise.Alarm.Type != "f1-peer-lost" {
		t.Errorf("raise alarm type: %q", raise.Alarm.Type)
	}
}

func TestAlarmForwarder_PostsFaultEvent(t *testing.T) {
	var got atomic.Pointer[map[string]any]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev map[string]any
		_ = json.NewDecoder(r.Body).Decode(&ev)
		got.Store(&ev)
		w.WriteHeader(202)
	}))
	defer srv.Close()

	ves := mustVES(t, srv.URL)
	store := NewAlarmStore()
	fwd, err := NewAlarmForwarder(store, ves, "ocu1-up", 8, discardLog{})
	if err != nil {
		t.Fatalf("NewAlarmForwarder: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fwd.Start(ctx)
	defer fwd.Stop()

	store.Raise("ocu1-up:gtpu", "n3-bind-failed", SeverityMajor, "port 2152 in use")

	deadline := time.Now().Add(500 * time.Millisecond)
	for got.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	gotEv := got.Load()
	if gotEv == nil {
		t.Fatal("VES collector never received a fault event")
	}
	event, _ := (*gotEv)["event"].(map[string]any)
	hdr, _ := event["commonEventHeader"].(map[string]any)
	if hdr["domain"] != "fault" {
		t.Errorf("domain=%v, want fault", hdr["domain"])
	}
	if hdr["sourceName"] != "ocu1-up" {
		t.Errorf("sourceName=%v", hdr["sourceName"])
	}
	ff, _ := event["faultFields"].(map[string]any)
	if ff["alarmCondition"] != "n3-bind-failed" {
		t.Errorf("alarmCondition=%v", ff["alarmCondition"])
	}
	if ff["eventSeverity"] != "MAJOR" {
		t.Errorf("severity=%v", ff["eventSeverity"])
	}
}

func TestSeverity_String(t *testing.T) {
	cases := map[Severity]string{
		SeverityCleared: "CLEARED", SeverityCritical: "CRITICAL",
		SeverityMajor: "MAJOR", SeverityMinor: "MINOR",
		SeverityWarning: "WARNING", SeverityIndeterminate: "INDETERMINATE",
	}
	for k, want := range cases {
		if got := k.String(); got != want {
			t.Errorf("%d: got %q, want %q", k, got, want)
		}
	}
}
