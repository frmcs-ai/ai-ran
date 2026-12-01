// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1rpc

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeMetrics map[string]uint64

func (f fakeMetrics) Sample() map[string]uint64 { return f }

type fakeAssoc bool

func (f fakeAssoc) Connected() bool { return bool(f) }

// TestHandleMetrics_PromFormat pins the Ph 68 exposition: sorted,
// sanitized, odu_-prefixed gauges.
func TestHandleMetrics_PromFormat(t *testing.T) {
	s := &Server{cfg: Config{MetricsNodeIdentity: "odu-test"}}
	s.SetMetricsSource(fakeMetrics{
		"mac.pcch.txTB":  3,
		"drb.f1u.rxGpdu": 42,
	})
	rec := httptest.NewRecorder()
	s.handleMetrics(rec, httptest.NewRequest("GET", "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, `odu_drb_f1u_rxGpdu{node="odu-test"} 42`) {
		t.Errorf("missing gauge line:\n%s", body)
	}
	if !strings.Contains(body, `odu_mac_pcch_txTB{node="odu-test"} 3`) {
		t.Errorf("missing pcch gauge:\n%s", body)
	}
	if strings.Index(body, "odu_drb") > strings.Index(body, "odu_mac") {
		t.Error("metrics not sorted")
	}
}

// TestHandleHealth_Aggregation pins the Ph 68 semantics: absent
func TestPromLabelEscape(t *testing.T) {
	got := promLabelEscape("odu\\east\"one\nline")
	want := "odu\\\\east\\\"one\\nline"
	if got != want {
		t.Fatalf("promLabelEscape = %q, want %q", got, want)
	}
}

// sources don't fail; wired-but-down does (503).
func TestHandleHealth_Aggregation(t *testing.T) {
	s := &Server{}

	// All absent → ok.
	rec := httptest.NewRecorder()
	s.handleHealth(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("absent sources: code %d, want 200", rec.Code)
	}

	// F1 up, E2 down → degraded 503.
	s.SetHealthSources(fakeAssoc(true), fakeAssoc(false), func() bool { return true })
	rec = httptest.NewRecorder()
	s.handleHealth(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 503 {
		t.Fatalf("E2 down: code %d, want 503", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body: %v", err)
	}
	if body["f1"] != "up" || body["e2"] != "down" || body["datapath"] != "up" ||
		body["status"] != "degraded" {
		t.Errorf("body wrong: %v", body)
	}

	// Everything up → 200 ok.
	s.SetHealthSources(fakeAssoc(true), fakeAssoc(true), func() bool { return true })
	rec = httptest.NewRecorder()
	s.handleHealth(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 200 {
		t.Fatalf("all up: code %d, want 200", rec.Code)
	}

	// Data path down → 503.
	s.SetHealthSources(fakeAssoc(true), fakeAssoc(true), func() bool { return false })
	rec = httptest.NewRecorder()
	s.handleHealth(rec, httptest.NewRequest("GET", "/healthz", nil))
	if rec.Code != 503 {
		t.Fatalf("dp down: code %d, want 503", rec.Code)
	}
}
