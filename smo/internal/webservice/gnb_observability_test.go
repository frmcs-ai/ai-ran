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
	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type observabilityStub struct {
	rows    []observability.Snapshot
	configs []observability.EffectiveSnapshot
}

func (s observabilityStub) Snapshots(string) []observability.Snapshot { return s.rows }
func (s observabilityStub) EffectiveConfigs(string) []observability.EffectiveSnapshot {
	return s.configs
}

type webTestLogger struct{}

func (webTestLogger) Debugf(string, ...any) {}
func (webTestLogger) Infof(string, ...any)  {}
func (webTestLogger) Warnf(string, ...any)  {}
func (webTestLogger) Errorf(string, ...any) {}

func TestGNBOperationsJSONIsNoStoreAndScopeSeparated(t *testing.T) {
	s := &Server{deps: Deps{Observability: observabilityStub{rows: []observability.Snapshot{
		{Name: "o-du", Role: "o-du", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{}, KPIs: []observability.KPI{{Name: "rrc_connected", Value: 2}}, Faults: []observability.Fault{}},
		{Name: "near-rt-ric", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, GNBIDs: []string{"12345", "12346"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{{Message: "global RIC log"}}, KPIs: []observability.KPI{}, Faults: []observability.Fault{}},
	}}}}
	router := chi.NewRouter()
	router.Get("/gnb/{id}/operations.json", s.handleGNBOperationsJSON)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/gnb/12345/operations.json", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control=%q", recorder.Header().Get("Cache-Control"))
	}
	var payload gnbOperationsPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SchemaVersion != gnbOperationsSchemaVersion || payload.GNBID != "12345" || len(payload.Components) != 1 || payload.Components[0].KPIs[0].Name != "rrc_connected" {
		t.Fatalf("unexpected component payload: %+v", payload)
	}
	if len(payload.Relationships) != 1 || payload.Relationships[0].Scope != observability.ScopeRICDomain {
		t.Fatalf("unexpected relationship payload: %+v", payload.Relationships)
	}
}

func TestGNBReadinessUsesHealthFlagNotStatusWording(t *testing.T) {
	s := &Server{deps: Deps{Observability: observabilityStub{rows: []observability.Snapshot{
		{Name: "du", Role: "o-du", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Healthy: true, Status: "ready: P5 initialized, OAI P7 timing active"},
		{Name: "cu", Role: "o-cu-cp", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Healthy: false, Status: "healthy"},
		{Name: "ric", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, GNBIDs: []string{"12345"}, Healthy: true, Status: "ready: E2 available"},
	}}}}
	ctx := s.gnbOperationsContext("12345")
	if ctx["ops_healthy"] != 1 || ctx["ops_degraded"] != 1 || ctx["ops_relationship_healthy"] != 1 {
		t.Fatalf("status wording overrode explicit health: %+v", ctx)
	}
}

func TestGNBOperationsContextAggregatesSignals(t *testing.T) {
	now := time.Now().UTC()
	s := &Server{cfg: Config{ObservabilityRefreshInterval: 5 * time.Second}, deps: Deps{Observability: observabilityStub{rows: []observability.Snapshot{
		{Name: "smo", Role: "smo", Scope: observability.ScopeEstate, GNBIDs: []string{"12345"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{{At: now, Message: "estate log"}}, Faults: []observability.Fault{{At: now, Severity: "MAJOR", Problem: "estate fault"}}},
		{Name: "du", Role: "o-du", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Status: "unreachable"},
	}}}}
	ctx := s.gnbOperationsContext("12345")
	if ctx["ops_total"] != 1 || ctx["ops_healthy"] != 0 || ctx["ops_degraded"] != 1 || ctx["ops_relationship_total"] != 1 || ctx["ops_relationship_healthy"] != 1 {
		t.Fatalf("bad summary: %+v", ctx)
	}
	if faults := ctx["ops_faults"].([]map[string]any); len(faults) != 0 {
		t.Fatalf("estate fault leaked into gNB signals: %+v", faults)
	}
	if logs := ctx["ops_logs"].([]map[string]any); len(logs) != 0 {
		t.Fatalf("estate log leaked into gNB signals: %+v", logs)
	}
	if ctx["ops_refresh_ms"] != int64(5000) {
		t.Fatalf("refresh=%v", ctx["ops_refresh_ms"])
	}
}

func TestGNBOperationsContextProjectsStructuredUEAndInterfaceEvidence(t *testing.T) {
	now := time.Date(2026, 8, 30, 12, 0, 0, 0, time.UTC)
	s := &Server{deps: Deps{Observability: observabilityStub{rows: []observability.Snapshot{
		{Name: "du-1", Role: "o-du", Scope: observability.ScopeGNB, GNBIDs: []string{"12345"}, Healthy: true, Status: "healthy", Logs: []observability.LogEntry{
			{At: now, Component: "du-1", Role: "o-du", Entity: &contract.Entity{UEID: "ue-1", RNTI: "0x1234", CellID: "cell-1", DUUEF1APID: "17", DRBID: "1"}, Message: "structured UE evidence"},
			{At: now.Add(-time.Second), Component: "du-1", Role: "o-du", Association: &contract.Association{Interface: "F1-C", State: "connected", Transport: "SCTP", Event: "setup-complete", Procedure: "F1Setup", PeerNode: "cu-cp-1", AssociationID: "42", LocalEndpoint: "10.0.0.2:38472", RemoteEndpoint: "10.0.0.1:38472"}, Message: "structured association evidence"},
		}},
		{Name: "near-rt-ric-1", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, GNBIDs: []string{"12345"}, Logs: []observability.LogEntry{
			{At: now.Add(time.Second), Component: "near-rt-ric-1", Role: "near-rt-ric", Entity: &contract.Entity{UEID: "must-not-leak", RNTI: "0xffff"}, Message: "shared scope evidence"},
		}},
	}}}}

	ctx := s.gnbOperationsContext("12345")
	ues := ctx["ops_ues"].([]map[string]any)
	ifaces := ctx["ops_interfaces"].([]map[string]any)
	if len(ues) != 1 || ues[0]["ue_id"] != "ue-1" || ues[0]["rnti"] != "0x1234" || ues[0]["components"] != "du-1" {
		t.Fatalf("unexpected structured UE projection: %+v", ues)
	}
	if len(ifaces) != 1 || ifaces[0]["component"] != "du-1" || ifaces[0]["interface"] != "F1-C" || ifaces[0]["state"] != "connected" {
		t.Fatalf("unexpected structured interface projection: %+v", ifaces)
	}
}

func TestGNBOperationsTemplateRenders(t *testing.T) {
	s, err := New(Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100}, Deps{ServiceName: "smo", BuildSHA: "test"}, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	s.render(recorder, "gnb_detail.html", "gnb", map[string]any{
		"gnb_id": "12345", "ops_refresh_ms": int64(5000),
		"ops_components": []map[string]any{}, "ops_relationships": []map[string]any{}, "contributors": []map[string]any{},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if body := recorder.Body.String(); !strings.Contains(body, "Logical gNB ownership") || !strings.Contains(body, "gNB ownership and shared services") || !strings.Contains(body, "Relationship is configuration-owned") || !strings.Contains(body, "CU/DU execution scope") {
		t.Fatalf("operations console missing from rendered page: %s", body)
	}
	body := recorder.Body.String()
	for _, want := range []string{
		`data-workspace-tab="summary"`, `data-workspace-tab="logs"`,
		`data-workspace-panel="summary"`, `data-workspace-panel="components"`,
		`data-workspace-panel="ues"`, `data-workspace-panel="interfaces"`,
		`data-workspace-panel="logs"`, `data-component-tab=""`, `data-log-role="o-du"`,
		`/static/workspace-tabs.js`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("gNB workspace tabs missing %q: %s", want, body)
		}
	}
}

func TestGNBConfigurationJSONAndTemplateRender(t *testing.T) {
	doc, err := effectiveconfig.Build("du-1", "o-du", map[string]any{
		"radio":         map[string]any{"num_tx_ant": 2, "num_rx_ant": 2},
		"operator_note": `</pre><script>alert("unsafe")</script>`,
	})
	if err != nil {
		t.Fatal(err)
	}
	stub := observabilityStub{configs: []observability.EffectiveSnapshot{{
		Name: "du-1", Role: "o-du", Status: "ready", OperatorURL: "http://127.0.0.5:5080/local-config/", Document: &doc,
	}}}
	topologyDep := &localConfigProxyTopology{
		document: localConfigProxyDocument(t, "http://127.0.0.5:5080", topology.LifecycleDraft),
	}
	topologyDep.document.GNBs[0].ID = "12345"
	s, err := New(
		Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100, ObservabilityRefreshInterval: 5 * time.Second, TopologyFormMaxBytes: 1 << 20, TopologyDeleteFormMaxBytes: 1 << 16, LocalConfigProxyMaxBodyBytes: 1 << 18, LocalConfigProxyTargetTimeout: time.Second},
		Deps{ServiceName: "smo", BuildSHA: "test", Observability: stub, Topology: topologyDep},
		webTestLogger{},
	)
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/gnb/{id}/configuration", s.handleGNBConfiguration)
	router.Get("/gnb/{id}/configuration.json", s.handleGNBConfigurationJSON)

	htmlRecorder := httptest.NewRecorder()
	router.ServeHTTP(htmlRecorder, httptest.NewRequest(http.MethodGet, "/gnb/12345/configuration", nil))
	if htmlRecorder.Code != http.StatusOK {
		t.Fatalf("html status=%d body=%s", htmlRecorder.Code, htmlRecorder.Body.String())
	}
	htmlBody := htmlRecorder.Body.String()
	if !strings.Contains(htmlBody, "CU/DU effective configuration") ||
		!strings.Contains(htmlBody, "num_tx_ant") ||
		!strings.Contains(htmlBody, "O1 CM view") ||
		!strings.Contains(htmlBody, "Filter parameter path or value") ||
		!strings.Contains(htmlBody, "installed from the NF deployment package") ||
		strings.Contains(htmlBody, "Open local startup editor") ||
		strings.Contains(htmlBody, "/gnb/12345/components/du-1/local-config/") ||
		!strings.Contains(htmlBody, `data-config-path="radio.num_tx_ant"`) {
		t.Fatalf("configuration page incomplete or offers the startup editor: %s", htmlBody)
	}
	if !strings.Contains(htmlBody, `href="/gnb/12345/configuration" class="active" aria-current="page"`) {
		t.Fatalf("configuration workspace tab is not active: %s", htmlBody)
	}
	if strings.Contains(htmlBody, "http://127.0.0.5:5080/local-config/") {
		t.Fatalf("configuration page exposed the private loopback URL: %s", htmlBody)
	}
	if strings.Contains(htmlBody, "&amp;quot;") || strings.Contains(htmlBody, "&amp;#34;") {
		t.Fatalf("configuration JSON is double-escaped: %s", htmlBody)
	}
	if strings.Contains(htmlBody, `</pre><script>alert("unsafe")</script>`) ||
		!strings.Contains(htmlBody, `\u003c/pre\u003e\u003cscript\u003ealert`) {
		t.Fatalf("configuration JSON is not safely escaped: %s", htmlBody)
	}

	jsonRecorder := httptest.NewRecorder()
	router.ServeHTTP(jsonRecorder, httptest.NewRequest(http.MethodGet, "/gnb/12345/configuration.json", nil))
	if jsonRecorder.Code != http.StatusOK || jsonRecorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("json status=%d headers=%v", jsonRecorder.Code, jsonRecorder.Header())
	}
	var rows []observability.EffectiveSnapshot
	if err := json.Unmarshal(jsonRecorder.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Document == nil || rows[0].Document.Role != "o-du" {
		t.Fatalf("unexpected configuration JSON: %+v", rows)
	}
}

func TestGNBDiagnosticsRendersFederatedLoggingAndLocalCaptureLink(t *testing.T) {
	doc, err := effectiveconfig.Build("du-1", "o-du", map[string]any{
		"log_level": "INFO", "log_format": "json", "log_file": "/var/log/gnb/odu/odu.log",
		"log_file_max_bytes": 10485760, "log_file_max_backups": 5, "log_ring_entries": 2048,
		"log_module_levels":   map[string]any{"f1ap": "DEBUG", "runtime": "INFO"},
		"c_log_module_levels": map[string]any{"nfapi": "DEBUG", "rlc": "OFF"},
		"diagnostics":         map[string]any{"enabled": true, "streams": []any{map[string]any{"name": "nfapi-p7"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	topologyDep := &localConfigProxyTopology{document: localConfigProxyDocument(t, "http://127.0.0.5:5080", topology.LifecycleDraft)}
	topologyDep.document.GNBs[0].ID = "12345"
	s, err := New(Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100,
		ObservabilityRefreshInterval: 5 * time.Second, TopologyFormMaxBytes: 1 << 20,
		TopologyDeleteFormMaxBytes: 1 << 16, LocalConfigProxyMaxBodyBytes: 1 << 18,
		LocalConfigProxyTargetTimeout: time.Second}, Deps{ServiceName: "smo", BuildSHA: "test",
		Observability: observabilityStub{configs: []observability.EffectiveSnapshot{{Name: "du-1", Role: "o-du", Status: "ready", Document: &doc}}},
		Topology:      topologyDep}, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	router.Get("/gnb/{id}/diagnostics", s.handleGNBDiagnostics)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/gnb/12345/diagnostics", nil))
	body := recorder.Body.String()
	for _, want := range []string{"Federated view", "f1ap", "DEBUG", "rlc", "OFF", "nfapi-p7",
		`href="/gnb/12345/diagnostics" data-workspace-tab="lifecycle" class="active" aria-current="page"`,
		"/gnb/12345/components/du-1/local-config/capture/", "Open live log control", "new package revision"} {
		if !strings.Contains(body, want) {
			t.Fatalf("diagnostics page missing %q: %s", want, body)
		}
	}
	if strings.Contains(body, "http://127.0.0.5:5080") {
		t.Fatalf("private component address leaked: %s", body)
	}
}
