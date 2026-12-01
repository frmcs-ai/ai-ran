// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestRESTServer_Metrics — /metrics renders the counter snapshot in
// Prometheus exposition format with sanitized names + node label.
func TestRESTServer_Metrics(t *testing.T) {
	s, err := NewRESTServer(
		testRESTConfig("127.0.0.1:18801", "ocu1-up"),
		fakeCounters{},
		discardLog{},
	)
	if err != nil {
		t.Fatalf("NewRESTServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := s.Start(ctx); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer s.Stop()
	time.Sleep(50 * time.Millisecond)

	resp, err := http.Get("http://127.0.0.1:18801/metrics")
	if err != nil {
		t.Fatalf("GET /metrics: %v", err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); !strings.Contains(ct, "text/plain") {
		t.Errorf("content-type = %q, want text/plain", ct)
	}
	raw, _ := io.ReadAll(resp.Body)
	body := string(raw)

	// fakeCounters returns BearersActive=5, N3RxPackets=1000.
	for _, want := range []string{
		"# TYPE ocu_BearersActive gauge",
		`ocu_BearersActive{node="ocu1-up"} 5`,
		`ocu_N3RxPackets{node="ocu1-up"} 1000`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output missing %q\n---\n%s", want, body)
		}
	}
}

func TestPromSanitize(t *testing.T) {
	cases := map[string]string{
		"BearersActive":   "BearersActive",
		"F1-U.rx/packets": "F1_U_rx_packets",
		"5QI@1":           "5QI_1",
	}
	for in, want := range cases {
		if got := promSanitize(in); got != want {
			t.Errorf("promSanitize(%q) = %q, want %q", in, got, want)
		}
	}
}
