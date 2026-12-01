// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

func TestEstateOperationsGroupsScopesAndRetainsSharedTelemetry(t *testing.T) {
	now := time.Now().UTC()
	stub := observabilityStub{rows: []observability.Snapshot{
		{Name: "smo", Role: "smo", Scope: observability.ScopeEstate, GNBIDs: []string{"12345", "12346"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{{At: now, Component: "smo", Message: "estate event"}}, KPIs: []observability.KPI{}, Faults: []observability.Fault{}},
		{Name: "ric-a", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, GNBIDs: []string{"12345", "12346"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{}, KPIs: []observability.KPI{}, Faults: []observability.Fault{}},
		{Name: "du-a", Role: "o-du", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{}, KPIs: []observability.KPI{}, Faults: []observability.Fault{}},
	}}
	s, err := New(
		Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100, ObservabilityRefreshInterval: 5 * time.Second},
		Deps{ServiceName: "smo", BuildSHA: "test", Observability: stub},
		webTestLogger{},
	)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/operations", s.handleEstateOperations)
	router.Get("/operations.json", s.handleEstateOperationsJSON)

	htmlRecorder := httptest.NewRecorder()
	router.ServeHTTP(htmlRecorder, httptest.NewRequest(http.MethodGet, "/operations", nil))
	if htmlRecorder.Code != http.StatusOK {
		t.Fatalf("html status=%d body=%s", htmlRecorder.Code, htmlRecorder.Body.String())
	}
	body := htmlRecorder.Body.String()
	for _, want := range []string{
		"SMO estate services", "Near-RT RIC domains", "gNB CU/DU targets", "estate event", "/gnb/12345",
		`data-workspace-tab="summary"`, `data-workspace-tab="logs"`,
		`data-workspace-panel="services"`, `data-workspace-panel="ric"`,
		`data-workspace-panel="gnb"`, `data-workspace-panel="logs"`,
		`/static/workspace-tabs.js`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("estate operations page missing %q: %s", want, body)
		}
	}

	jsonRecorder := httptest.NewRecorder()
	router.ServeHTTP(jsonRecorder, httptest.NewRequest(http.MethodGet, "/operations.json", nil))
	if jsonRecorder.Code != http.StatusOK || jsonRecorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("json status=%d headers=%v", jsonRecorder.Code, jsonRecorder.Header())
	}
	var payload struct {
		SchemaVersion string                   `json:"schema_version"`
		Scope         string                   `json:"scope"`
		Targets       []observability.Snapshot `json:"targets"`
	}
	if err := json.Unmarshal(jsonRecorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SchemaVersion != "mmt.estate.operations/v1" || payload.Scope != observability.ScopeEstate || len(payload.Targets) != 3 {
		t.Fatalf("unexpected estate payload: %+v", payload)
	}
}
