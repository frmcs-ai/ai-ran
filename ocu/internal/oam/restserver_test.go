// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestRESTServer_HealthAndCounters(t *testing.T) {
	s, err := NewRESTServer(
		testRESTConfig("127.0.0.1:0", "ocu1-up"),
		fakeCounters{},
		discardLog{},
	)
	if err != nil {
		t.Fatalf("NewRESTServer: %v", err)
	}
	// pick a free port
	srv := &http.Server{Addr: "127.0.0.1:0"}
	_ = srv
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Use a known fixed port (skip the :0 trick — listener happens inside Start)
	s.cfg.BindAddr = "127.0.0.1:18800"
	if err := s.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer s.Stop()
	time.Sleep(50 * time.Millisecond)

	// /healthz
	resp, err := http.Get("http://127.0.0.1:18800/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if body["status"] != "ok" {
		t.Errorf("healthz body=%v", body)
	}
	if body["node"] != "ocu1-up" {
		t.Errorf("node=%v", body["node"])
	}

	// /counters
	resp, err = http.Get("http://127.0.0.1:18800/counters")
	if err != nil {
		t.Fatalf("GET /counters: %v", err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	cs, ok := body["counters"].(map[string]any)
	if !ok || cs["BearersActive"] == nil {
		t.Errorf("counters body=%v", body)
	}

	// /
	resp, err = http.Get("http://127.0.0.1:18800/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_ = json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	routes, ok := body["routes"].([]any)
	if !ok || len(routes) < 2 {
		t.Errorf("index routes=%v", routes)
	}
}
