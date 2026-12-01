// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

func TestSharedOperationsWorkspaceUsesExactTargetAndScope(t *testing.T) {
	now := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	doc, err := effectiveconfig.Build("ric-1", "near-rt-ric", map[string]any{"e2": map[string]any{"listen_port": 36421}})
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100, ObservabilityRefreshInterval: 5 * time.Second}, Deps{
		ServiceName: "smo", BuildSHA: "test",
		Observability: observabilityStub{
			rows: []observability.Snapshot{
				{Name: "ric-1", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, Source: observability.SourceHTTP, GNBIDs: []string{"12345", "12346"}, Healthy: true, Status: "healthy", LastPollAt: now, Logs: []observability.LogEntry{{At: now, Component: "ric-1", Role: "near-rt-ric", Level: "INFO", Layer: "e2ap", Module: "e2ap.setup", Message: "RIC-only-record"}}, KPIs: []observability.KPI{{Component: "ric-1", Name: "e2_nodes", Value: 2}}},
				{Name: "du-1", Role: "o-du", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Status: "healthy", Logs: []observability.LogEntry{{At: now, Message: "MUST-NOT-LEAK"}}},
			},
			configs: []observability.EffectiveSnapshot{{Name: "ric-1", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, Status: "ready", LastPollAt: now, Document: &doc}},
		},
	}, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/operations/ric/{name}", s.handleRICOperationsDetail)
	router.Get("/operations/smo/{name}", s.handleSMOOperationsDetail)

	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/operations/ric/ric-1", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{"Near-RT RIC domain", "RIC-only-record", "e2_nodes", "e2.listen_port", "/gnb/12345", `data-workspace-panel="configuration"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("shared workspace missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "MUST-NOT-LEAK") {
		t.Fatalf("gNB execution telemetry leaked into RIC workspace: %s", body)
	}

	wrongScope := httptest.NewRecorder()
	router.ServeHTTP(wrongScope, httptest.NewRequest(http.MethodGet, "/operations/smo/ric-1", nil))
	if wrongScope.Code != http.StatusNotFound {
		t.Fatalf("wrong scope status=%d, want 404", wrongScope.Code)
	}
	missing := httptest.NewRecorder()
	router.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/operations/ric/missing", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("missing status=%d, want 404", missing.Code)
	}
}
