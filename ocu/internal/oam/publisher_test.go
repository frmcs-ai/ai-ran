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

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

type fakeCounters struct{}

func (fakeCounters) Snapshot() map[string]uint64 {
	return map[string]uint64{"BearersActive": 5, "N3RxPackets": 1000}
}

func TestPublisher_PostsVESMeasurementShape(t *testing.T) {
	var got atomic.Pointer[map[string]any]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var ev map[string]any
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil {
			t.Errorf("decode: %v", err)
		}
		got.Store(&ev)
		w.WriteHeader(202)
	}))
	defer srv.Close()

	ves := mustVES(t, srv.URL)
	p, err := NewPublisher(fakeCounters{}, ves, 10*time.Millisecond, "ocu1-up", "cuUpMeasurement", discardLog{})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.Start(ctx)
	defer p.Stop()

	// Wait for at least one tick.
	deadline := time.Now().Add(500 * time.Millisecond)
	for got.Load() == nil && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	gotEv := got.Load()
	if gotEv == nil {
		t.Fatal("no VES event received")
	}
	event, ok := (*gotEv)["event"].(map[string]any)
	if !ok {
		t.Fatalf("event missing: %v", gotEv)
	}
	hdr, ok := event["commonEventHeader"].(map[string]any)
	if !ok || hdr["domain"] != "measurement" {
		t.Errorf("commonEventHeader bad: %v", hdr)
	}
	if hdr["sourceName"] != "ocu1-up" {
		t.Errorf("sourceName: %v", hdr["sourceName"])
	}
	mf, ok := event["measurementFields"].(map[string]any)
	if !ok {
		t.Fatalf("measurementFields missing: %v", event)
	}
	addl, ok := mf["additionalMeasurements"].([]any)
	if !ok || len(addl) != 2 {
		t.Errorf("additionalMeasurements: want 2, got %v", addl)
	}
}

func TestPublisher_StopUnblocks(t *testing.T) {
	ves := mustVES(t, "http://127.0.0.1:1")
	p, err := NewPublisher(fakeCounters{}, ves, 50*time.Millisecond, "ocu1", "t", discardLog{})
	if err != nil {
		t.Fatalf("NewPublisher: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.Start(ctx)
	done := make(chan struct{})
	go func() { p.Stop(); close(done) }()
	select {
	case <-done:
	case <-time.After(200 * time.Millisecond):
		t.Fatal("Stop did not return")
	}
}

func TestNewPublisher_RejectsMissingPolicy(t *testing.T) {
	if _, err := NewPublisher(fakeCounters{}, &VESClient{}, 0, "x", "", discardLog{}); err == nil {
		t.Fatal("NewPublisher accepted missing period/event type")
	}
}
