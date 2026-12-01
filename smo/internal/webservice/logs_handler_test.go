// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

type logsPageStub struct{ entries []LogEntry }

func (s logsPageStub) Tail(int, time.Time) []LogEntry { return append([]LogEntry(nil), s.entries...) }
func (logsPageStub) Clear()                           {}

func TestLogsPageFiltersAndRendersStructuredIdentity(t *testing.T) {
	server, err := New(Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 50, LogMaxEntries: 100}, Deps{
		ServiceName: "smo",
		Logs: logsPageStub{entries: []LogEntry{
			{At: time.Now(), Service: "ocu-cp", Level: "INFO", Layer: "rrc", Module: "rrc.fsm", GNBID: "12347", RunID: "run-1", UEID: "ue-1", RNTI: "0x1234", CorrelationID: "rrc-setup-7", Message: "RRC setup complete"},
			{At: time.Now(), Service: "odu", Level: "DEBUG", Layer: "mac", Module: "mac.scheduler", GNBID: "12347", RunID: "run-2", RNTI: "0x9999", Message: "unrelated grant"},
		}}}, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/logs?layer=rrc&module=rrc.fsm&level=INFO&gnb_id=12347&run_id=run-1&ue=0x1234&correlation_id=rrc-setup-7&q=setup", nil)
	server.handleLogs(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, required := range []string{"ocu-cp", "rrc", "12347", "run-1", "ue-1", "0x1234", "rrc-setup-7", "RRC setup complete"} {
		if !strings.Contains(body, required) {
			t.Fatalf("structured log field %q not rendered: %s", required, body)
		}
	}
	if strings.Contains(body, "unrelated grant") {
		t.Fatalf("filter leaked unrelated log: %s", body)
	}
	if !strings.Contains(body, `id="logs-auto-filters"`) || !strings.Contains(body, `/static/logs.js`) || strings.Contains(body, `>Filter</button>`) {
		t.Fatalf("log filters must apply dynamically without a Filter button: %s", body)
	}
}

func TestObservationAgeIsExplicitForMissingAndFutureSamples(t *testing.T) {
	now := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)
	if got := formatObservationAge(time.Time{}, now); got != "never" {
		t.Fatalf("zero age=%q", got)
	}
	if got := formatObservationAge(now.Add(time.Second), now); got != "clock-ahead" {
		t.Fatalf("future age=%q", got)
	}
	if got := formatObservationAge(now.Add(-5*time.Second), now); got != "5s" {
		t.Fatalf("age=%q", got)
	}
}

func TestLoggingPolicyIncludesCollectionAndGenerationEvidence(t *testing.T) {
	doc, err := effectiveconfig.Build("du-1", "o-du", map[string]any{
		"log_level": "DEBUG", "log_module_levels": map[string]string{"mac": "DEBUG"},
	})
	if err != nil {
		t.Fatal(err)
	}
	polledAt := time.Now().UTC().Add(-3 * time.Second)
	server := &Server{
		cfg: Config{ObservabilityRefreshInterval: 5 * time.Second},
		deps: Deps{Observability: observabilityStub{configs: []observability.EffectiveSnapshot{{
			Name: "du-1", Role: "o-du", Status: "ready", LastPollAt: polledAt, Document: &doc,
		}}}},
	}
	rows := server.gnbLoggingPolicies("12347")
	if len(rows) != 1 {
		t.Fatalf("rows=%d", len(rows))
	}
	row := rows[0]
	if row["last_poll"] == "—" || row["poll_age"] == "never" || row["generated_at"] == "—" || row["digest"] == "" || row["poll_interval"] != "5s" {
		t.Fatalf("missing logging-policy evidence: %+v", row)
	}
}
