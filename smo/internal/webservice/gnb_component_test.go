// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// Opt-in browser fixture uses the actual templates, routes, and scripts with
// synthetic telemetry. It never connects to, or changes, a deployed component.
func TestComponentWorkspaceBrowserFixture(t *testing.T) {
	if os.Getenv("MMT_SMO_BROWSER_FIXTURE") != "1" {
		t.Skip("opt-in local browser fixture")
	}
	s, router, _ := componentWorkspaceHarness(t)
	stub := s.deps.Observability.(observabilityStub)
	for i := range stub.configs {
		stub.configs[i].Document.Config["log_module_levels"] = map[string]any{"runtime": "INFO"}
		if stub.configs[i].Name == "cp-1" {
			stub.configs[i].Document.Config["log_module_levels"] = map[string]any{"rrc.security": "DEBUG"}
		}
		if stub.configs[i].Name == "du-1" {
			stub.configs[i].Document.Config["c_log_module_levels"] = map[string]any{"rlc": "OFF"}
		}
	}
	// Distinct timestamps, severity levels and numeric IDs make header sorting
	// observable in the browser fixture without changing any production source.
	for i := range stub.rows {
		original := stub.rows[i].Logs[0]
		newer, older := original, original
		newer.Sequence, newer.At, newer.Level = 2, original.At.Add(time.Second), "DEBUG"
		newer.Message, newer.Entity = original.Component+"-debug-row", &contract.Entity{RNTI: "0x0010"}
		newer.Message += "\nSynthetic continuation: verify the full message remains accessible on one visual line."
		newer.RunID, newer.CorrelationID = "fixture-run-1", "fixture-correlation-1"
		older.Sequence, older.At, older.Level = 3, original.At.Add(-time.Second), "ERROR"
		older.Message, older.Entity = original.Component+"-error-row", &contract.Entity{RNTI: "0x0002"}
		stub.rows[i].Logs = append(stub.rows[i].Logs, newer, older)
		stub.rows[i].LastPollAt = time.Now().UTC()
		var associations []contract.Association
		if stub.rows[i].Name == "cp-1" {
			associations = []contract.Association{
				{Interface: "e1", State: "connected", PeerNode: "up-1", RemoteEndpoint: "127.0.0.3:38462"},
				{Interface: "f1-c", State: "connected", PeerNode: "du-1", RemoteEndpoint: "127.0.0.4:38472", AssociationID: "0"},
				{Interface: "ng", State: "connecting", PeerNode: "fixture-amf", RemoteEndpoint: "127.0.0.5:38412"},
				{Interface: "e2", State: "unknown", PeerNode: "fixture-ric"},
			}
		}
		if stub.rows[i].Name == "du-1" {
			associations = []contract.Association{{Interface: "nfapi-p5", State: "down", PeerNode: "fixture-pnf"}}
		}
		for j := range associations {
			associations[j].Transport, associations[j].Event = "sctp", "association-state"
			entry := original
			entry.Sequence, entry.Association = uint64(j+4), &associations[j]
			entry.Message = "Synthetic association evidence for browser verification"
			stub.rows[i].Logs = append(stub.rows[i].Logs, entry)
		}
	}
	s.deps.Observability = stub
	listener, err := net.Listen("tcp", "127.0.0.1:17091")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{}, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__fixture__/stop" && r.Method == http.MethodPost {
			done <- struct{}{}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		router.ServeHTTP(w, r)
	}), ReadHeaderTimeout: time.Second}
	t.Cleanup(func() { _ = server.Close() })
	go func() { _ = server.Serve(listener) }()
	t.Log("Synthetic CU/DU browser fixture: http://127.0.0.1:17091/gnb/12347/components/cp-1#ops-logs")
	select {
	case <-done:
	case <-time.After(4 * time.Minute):
		t.Fatal("browser fixture timed out")
	}
}

func componentWorkspaceHarness(t *testing.T) (*Server, http.Handler, *localConfigProxyTopology) {
	t.Helper()
	registry := &localConfigProxyTopology{document: localConfigProxyDocument(t, "http://127.0.0.5:5080", topology.LifecycleActive)}
	stub := observabilityStub{}
	for _, component := range registry.document.Components {
		doc, err := effectiveconfig.Build(component.ID, string(component.Role), map[string]any{
			"log_level": "INFO", "password": "never-display-secret", "owner_marker": component.ID + "-config",
			"diagnostics": map[string]any{"enabled": true, "streams": []any{map[string]any{"name": "f1-c"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		stub.configs = append(stub.configs, observability.EffectiveSnapshot{
			Name: component.ID, Role: string(component.Role), Scope: observability.ScopeGNB,
			GNBIDs: []string{"12347"}, Status: "ready", Document: &doc,
		})
		stub.rows = append(stub.rows, observability.Snapshot{
			Name: component.ID, Role: string(component.Role), Scope: observability.ScopeGNB,
			GNBIDs: []string{"12347"}, Healthy: true, Status: "healthy",
			Logs: []observability.LogEntry{{At: time.Now().UTC(), Sequence: 1, Component: component.ID,
				Role: string(component.Role), Level: "INFO", Layer: "f1ap", Module: "f1ap.setup",
				Message: component.ID + "-only-record", Entity: &contract.Entity{RNTI: "0x1234"}}},
			KPIs:   []observability.KPI{{Component: component.ID, Name: component.ID + "-metric", Value: 1}},
			Faults: []observability.Fault{},
		})
	}
	s, err := New(Config{RadioCatalog: testRadioCatalog(), LogDefaultEntries: 10, LogMaxEntries: 100,
		ObservabilityRefreshInterval: time.Second, TopologyFormMaxBytes: 1 << 20,
		TopologyDeleteFormMaxBytes: 1 << 16, LocalConfigProxyMaxBodyBytes: 1 << 18,
		LocalConfigProxyTargetTimeout: time.Second},
		Deps{ServiceName: "smo", Observability: stub, Topology: registry}, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	s.installRoutes(router)
	return s, router, registry
}

func TestLiveTailKeepsOnePrimaryRowAndClosedAdditionalFilters(t *testing.T) {
	s, router, _ := componentWorkspaceHarness(t)
	for _, id := range []string{"", "cp-1", "up-1", "du-1"} {
		t.Run(id, func(t *testing.T) {
			rr := httptest.NewRecorder()
			if id == "" {
				ctx := s.gnbOperationsContext("12347")
				ctx["gnb_id"] = "12347"
				s.render(rr, "gnb_detail.html", "gnb", ctx)
			} else {
				router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, gnbComponentPath("12347", id), nil))
			}
			body := rr.Body.String()
			heading := regexp.MustCompile(`(?s)<div class="card-header ops-log-heading"[^>]*>(.*?)</div>`).FindStringSubmatch(body)
			if len(heading) != 2 || strings.Count(body, `class="card-header ops-log-heading"`) != 1 {
				t.Fatal("expected one compact log heading")
			}
			for _, label := range []string{"<h2>", `id="ops-log-sort-status"`} {
				if !strings.Contains(heading[1], label) {
					t.Fatalf("log heading does not contain %s", label)
				}
			}
			if strings.Contains(heading[1], "Structured live tail") || strings.Count(body, `id="ops-log-sort-status"`) != 1 {
				t.Fatal("duplicate log heading or sort status")
			}
			if strings.Contains(body, "ops-log-context-col") || strings.Contains(body, `id="ops-log-context-dialog"`) {
				t.Fatal("interface/association and run/correlation columns were removed from the live tail")
			}
			if !strings.Contains(body, `data-log-sort="radio"`) || !strings.Contains(body, `id="ops-log-pause"`) {
				t.Fatal("live tail needs the SFN/Slot column and the Pause control")
			}
			logBody := regexp.MustCompile(`(?s)<tbody id="ops-log-body">(.*?)</tbody>`).FindStringSubmatch(body)
			if len(logBody) != 2 || strings.Contains(logBody[1], "<div") || strings.Contains(logBody[1], "<br") || !strings.Contains(body, "align-middle ops-log-table") {
				t.Fatal("all log cells must use single-line layout without block elements")
			}
			sourceCells := regexp.MustCompile(`<td class="ops-log-source text-nowrap">(.*?)</td>`).FindAllStringSubmatch(body, -1)
			if len(sourceCells) == 0 {
				t.Fatal("missing single-line component/layer/module cells")
			}
			for _, cell := range sourceCells {
				if strings.Contains(cell[1], "<div") || strings.Contains(cell[1], "<br") || !strings.Contains(cell[1], " / f1ap / f1ap.setup</span>") {
					t.Fatalf("source cell is not inline: %s", cell[1])
				}
			}
			for _, column := range []string{"sequence", "time", "radio", "level", "component", "entity", "message"} {
				if strings.Count(body, `data-log-sort="`+column+`"`) != 1 {
					t.Fatalf("missing/duplicate sortable header %s", column)
				}
			}
			if !strings.Contains(body, `<button class="ops-log-sort" type="button" data-log-sort="sequence" disabled>Seq <span data-log-sort-indicator aria-hidden="true">↓</span>`) ||
				!regexp.MustCompile(`<th scope="col" aria-sort="descending" title="[^"]*"><button class="ops-log-sort" type="button" data-log-sort="sequence"`).MatchString(body) ||
				!regexp.MustCompile(`<th scope="col" aria-sort="none" title="[^"]*"><button class="ops-log-sort" type="button" data-log-sort="time"`).MatchString(body) {
				t.Fatal("Seq must default to descending and Time must start unsorted")
			}
			start := strings.Index(body, "data-log-primary-filters")
			details := regexp.MustCompile(`<details\b[^>]*id="ops-log-additional-filters"[^>]*>`).FindStringIndex(body)
			if rr.Code != http.StatusOK || start < 0 || details == nil || details[0] <= start {
				t.Fatalf("missing filter layout: status=%d", rr.Code)
			}
			if strings.Contains(body[details[0]:details[1]], " open") {
				t.Fatal("additional filters must start closed")
			}
			primary := body[start:details[0]]
			if count := len(regexp.MustCompile(`<(?:input|select)\b[^>]*\bname=`).FindAllString(primary, -1)); count != 6 {
				t.Fatalf("primary controls=%d, want 6", count)
			}
			end := strings.Index(body[details[1]:], "</details>")
			if end < 0 {
				t.Fatal("unclosed additional filters")
			}
			additional := body[details[1] : details[1]+end]
			summary := regexp.MustCompile(`(?s)<summary>(.*?)</summary>`).FindStringSubmatch(additional)
			if len(summary) != 2 || !strings.Contains(summary[1], "Applies automatically · collapsed filters remain active") || strings.Contains(summary[1], "<button") {
				t.Fatal("filter note must share the summary row, without nesting the Clear button in its toggle")
			}
			if strings.Count(body, "Applies automatically · collapsed filters remain active") != 1 || !strings.Contains(body, `class="ops-filter-actions mt-3"`) {
				t.Fatal("expected one compact additional-filters action row")
			}
			for _, name := range []string{"rnti", "ue_id", "association_id", "q", "limit"} {
				if strings.Contains(primary, `name="`+name+`"`) || !strings.Contains(additional, `name="`+name+`"`) {
					t.Fatalf("%s not in additional filters", name)
				}
			}
			for _, field := range logSuggestionFields {
				if strings.Count(body, `name="`+field.Name+`"`) != 1 {
					t.Fatalf("missing or duplicate field %s", field.Name)
				}
			}
			if !strings.Contains(body[details[1]+end:], `type="reset">Clear`) {
				t.Fatal("Clear must remain accessible when collapsed")
			}
		})
	}
}

func TestComponentWorkspaceNavigationAndIsolation(t *testing.T) {
	s, router, _ := componentWorkspaceHarness(t)
	for _, id := range []string{"cp-1", "up-1", "du-1"} {
		t.Run(id, func(t *testing.T) {
			base := gnbComponentPath("12347", id)
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, base, nil))
			if rr.Code != http.StatusOK || rr.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v body=%s", rr.Code, rr.Header(), rr.Body)
			}
			body := rr.Body.String()
			for _, want := range []string{id + "-only-record", id + "-metric", id + "-config",
				`data-component-id="` + id + `"`, `data-endpoint="` + base + `/operations.json"`,
				`data-logs-endpoint="` + base + `/logs.json"`, "Open in new tab",
				base + "/local-config/", base + "/local-config/capture/", "/targets/" + id + "/cm",
				`data-workspace-tab="configuration"`, `data-workspace-tab="diagnostics"`,
				`href="` + base + `" class="active" aria-current="page"`, `data-configuration-fields`} {
				if !strings.Contains(body, want) {
					t.Errorf("component workspace missing %q", want)
				}
			}
			heading := regexp.MustCompile(`(?s)<header class="component-workspace-heading mb-3"[^>]*>(.*?)</header>`).FindStringSubmatch(body)
			if len(heading) != 2 || strings.Count(body, "<h1>") != 1 {
				t.Fatal("expected one compact component workspace heading")
			}
			for _, want := range []string{`aria-label="breadcrumb"`, `href="/gnb/"`, `href="/gnb/12347"`, `href="/gnb/12347#components"`,
				`aria-current="page">` + id, "<h1>"} {
				if !strings.Contains(heading[1], want) {
					t.Errorf("compact workspace heading missing %q", want)
				}
			}
			for _, forbidden := range []string{"never-display-secret", "http://127.0.0.5:5080", `id="ops-log-component"`, `id="ops-log-role-tabs"`, `id="ops-relationships"`} {
				if strings.Contains(body, forbidden) {
					t.Errorf("unexpected component workspace content %q", forbidden)
				}
			}
			for _, other := range []string{"cp-1", "up-1", "du-1", "orphan-du"} {
				if other != id && (strings.Contains(body, other+"-only-record") || strings.Contains(body, other+"-metric") || strings.Contains(body, other+"-config")) {
					t.Errorf("other target telemetry/config leaked: %s", other)
				}
			}
			rr = httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, base+"/operations.json", nil))
			var payload gnbOperationsPayload
			if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if len(payload.Components) != 1 || payload.Components[0].Name != id || len(payload.Relationships) != 0 {
				t.Fatalf("bad component scope: %+v", payload)
			}
		})
	}
	ctx := s.gnbOperationsContext("12347")
	ctx["gnb_id"] = "12347"
	rr := httptest.NewRecorder()
	s.render(rr, "gnb_detail.html", "gnb", ctx)
	for _, id := range []string{"cp-1", "up-1", "du-1"} {
		if !strings.Contains(rr.Body.String(), `href="/gnb/12347/components/`+id+`" data-component-tab="`+id+`"`) {
			t.Errorf("parent component tab is not a direct navigation link: %s", id)
		}
	}
}

func TestComponentLogFiltersCannotEscapeRouteScope(t *testing.T) {
	_, router, _ := componentWorkspaceHarness(t)
	base := "/gnb/12347/components/du-1/logs.json"
	for _, query := range []string{"", "?level=INFO&rnti=0x1234", "?component=du-1", "?role=o-du"} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, base+query, nil))
		var payload gnbLogsPayload
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if rr.Code != http.StatusOK || len(payload.Entries) != 1 || payload.Entries[0].Component != "du-1" ||
			len(payload.Facets.Components) != 1 || payload.Facets.Components[0] != "du-1" || payload.Filters.Component != "du-1" {
			t.Fatalf("query=%q escaped component scope: %+v", query, payload)
		}
	}
	for _, query := range []string{"?component=cp-1", "?role=o-cu-cp", "?role=near-rt-ric", "?limit=invalid"} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, base+query, nil))
		if rr.Code != http.StatusBadRequest {
			t.Errorf("query=%s status=%d, want 400", query, rr.Code)
		}
	}
}

func TestOperationsEndpointsPreserveEmptyCollectorArrays(t *testing.T) {
	s, router, _ := componentWorkspaceHarness(t)
	var targets []observability.Target
	for id, role := range map[string]string{"cp-1": "o-cu-cp", "up-1": "o-cu-up", "du-1": "o-du"} {
		targets = append(targets, observability.Target{Name: id, Role: role,
			Scope: observability.ScopeGNB, Source: observability.SourceHTTP,
			GNBIDs: []string{"12347"}, SnapshotURL: "http://127.0.0.1/unused"})
	}
	// Use the real collector's pending snapshots: a stub with [] fields misses
	// regressions where the collector's defensive copy changes [] into null.
	collector, err := observability.New(observability.Config{Enable: true,
		PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 4096,
		LogEntries: 10, Targets: targets}, nil, webTestLogger{})
	if err != nil {
		t.Fatal(err)
	}
	s.deps.Observability = collector
	for _, path := range []string{"/operations.json", "/gnb/12347/operations.json",
		"/gnb/12347/components/cp-1/operations.json", "/gnb/12347/components/up-1/operations.json",
		"/gnb/12347/components/du-1/operations.json"} {
		t.Run(path, func(t *testing.T) {
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, nil))
			var payload struct {
				Components []map[string]json.RawMessage `json:"components"`
				Targets    []map[string]json.RawMessage `json:"targets"`
			}
			if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			rows := payload.Components
			if path == "/operations.json" {
				rows = payload.Targets
			}
			if rr.Code != http.StatusOK || len(rows) == 0 {
				t.Fatalf("status=%d body=%s", rr.Code, rr.Body)
			}
			for _, component := range rows {
				for _, field := range []string{"gnb_ids", "logs", "kpis", "faults"} {
					if value := component[field]; len(value) == 0 || value[0] != '[' {
						t.Errorf("component %s %s must be an array, got %s", component["name"], field, value)
					}
				}
			}
		})
	}
}

func TestComponentWorkspaceRequiresCanonicalMembership(t *testing.T) {
	s, router, registry := componentWorkspaceHarness(t)
	for _, base := range []string{"/gnb/12347/components/orphan-du", "/gnb/99999/components/du-1", "/gnb/12347/components/smo", "/gnb/12347/components/near-rt-ric-1"} {
		for _, suffix := range []string{"", "/operations.json", "/logs.json"} {
			rr := httptest.NewRecorder()
			router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, base+suffix, nil))
			if rr.Code != http.StatusNotFound {
				t.Errorf("path=%s status=%d, want 404", base+suffix, rr.Code)
			}
		}
	}
	// A real draft member remains navigable even with no collector snapshot.
	registry.document = localConfigProxyDocument(t, "http://127.0.0.5:5080", topology.LifecycleDraft)
	s.deps.Observability = nil
	rr := httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/gnb/12347/components/du-1", nil))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "runtime health is not") {
		t.Fatalf("offline draft member missing: status=%d", rr.Code)
	}
	registry.document.SchemaVersion = "invalid"
	rr = httptest.NewRecorder()
	router.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/gnb/12347/components/du-1", nil))
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("invalid canonical topology accepted: status=%d", rr.Code)
	}
}

func TestComponentSnapshotsRejectMismatchedObservedIdentity(t *testing.T) {
	s, _, registry := componentWorkspaceHarness(t)
	component := registry.document.Components[0]
	for _, mismatch := range []string{"scope", "role", "gnb"} {
		t.Run(mismatch, func(t *testing.T) {
			row := observability.Snapshot{Name: component.ID, Scope: observability.ScopeGNB, Role: string(component.Role), GNBIDs: []string{"12347"}}
			switch mismatch {
			case "scope":
				row.Scope = observability.ScopeRICDomain
			case "role":
				row.Role = "near-rt-ric"
			case "gnb":
				row.GNBIDs = []string{"99999"}
			}
			s.deps.Observability = observabilityStub{rows: []observability.Snapshot{row}}
			if rows := s.componentSnapshots("12347", component); len(rows) != 0 {
				t.Fatalf("mismatched observation accepted: %+v", rows)
			}
		})
	}
}
