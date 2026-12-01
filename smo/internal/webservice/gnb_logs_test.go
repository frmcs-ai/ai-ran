// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
)

func TestMessageObservationFiltersDoNotInventConnectionState(t *testing.T) {
	entry := observability.LogEntry{MessageContext: &logpkg.MessageContext{Interface: "ng", Procedure: "NGSetup", AssociationID: "7", LocalEndpoint: "192.0.2.1:38412", RemoteEndpoint: "192.0.2.2:38412"}}
	if !matchesGNBLog(entry, gnbLogFilters{Interface: "NG", Procedure: "ngsetup", AssociationID: "7", LocalEndpoint: "192.0.2.1:38412", RemoteEndpoint: "192.0.2.2:38412"}) {
		t.Fatal("message path was not filterable")
	}
	if matchesGNBLog(entry, gnbLogFilters{State: "connected"}) {
		t.Fatal("packet observation invented association health")
	}
	if matchesGNBLog(entry, gnbLogFilters{Procedure: "F1Setup"}) {
		t.Fatal("wrong procedure matched")
	}
	values := structuredLogValues(entry)
	if values["state"] != "" || values["procedure"] != "NGSetup" {
		t.Fatal(values)
	}
}

func TestGNBLogsJSONFiltersStructuredUEIdentity(t *testing.T) {
	now := time.Now().UTC()
	s := &Server{
		cfg: Config{LogDefaultEntries: 25, LogMaxEntries: 100},
		deps: Deps{Observability: observabilityStub{rows: []observability.Snapshot{
			{Name: "du", Role: "o-du", Scope: observability.ScopeGNB, Logs: []observability.LogEntry{
				{Sequence: 8, At: now, Component: "du", Role: "o-du", Level: "DEBUG", Layer: "mac", Module: "mac.scheduler", RunID: "run-1", CorrelationID: "proc-1", Entity: &contract.Entity{UEID: "ue-1", RNTI: "0x1234"}, Association: &contract.Association{Event: "association-state", Interface: "f1-c", State: "connected", Transport: "sctp", Procedure: "F1Setup", PeerNode: "gnb-cu-cp", AssociationID: "42"}, Message: "grant scheduled"},
				{Sequence: 7, At: now.Add(-time.Second), Component: "du", Role: "o-du", Level: "INFO", Layer: "f1ap", Module: "f1ap.ue-context", RunID: "run-1", Entity: &contract.Entity{UEID: "ue-2", RNTI: "0xabcd"}, Message: "context ready"},
			}},
			{Name: "ric", Role: "near-rt-ric", Scope: observability.ScopeRICDomain, Logs: []observability.LogEntry{{Sequence: 9, At: now, Message: "must not leak"}}},
		}}},
	}
	router := chi.NewRouter()
	router.Get("/gnb/{id}/logs.json", s.handleGNBLogsJSON)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/gnb/12345/logs.json?role=o-du&level=debug&layer=MAC&module=mac.scheduler&rnti=0x1234&ue_id=ue-1&run_id=run-1&interface=F1-C&state=CONNECTED&procedure=f1setup&event=association-state&transport=SCTP&peer_node=GNB-CU-CP&association_id=42&q=grant&limit=10", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("cache-control=%q", recorder.Header().Get("Cache-Control"))
	}
	var payload gnbLogsPayload
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.SchemaVersion != gnbLogsSchemaVersion || payload.GNBID != "12345" || len(payload.Entries) != 1 {
		t.Fatalf("unexpected payload: %+v", payload)
	}
	if payload.Entries[0].Entity == nil || payload.Entries[0].Entity.RNTI != "0x1234" || payload.Entries[0].Layer != "mac" || payload.Entries[0].Module != "mac.scheduler" {
		t.Fatalf("structured identity lost: %+v", payload.Entries[0])
	}
	if payload.Entries[0].Association == nil || payload.Entries[0].Association.Procedure != "F1Setup" {
		t.Fatalf("association context lost: %+v", payload.Entries[0])
	}
	if len(payload.Facets.Components) != 1 || payload.Facets.Components[0] != "du" ||
		len(payload.Facets.Layers) != 2 || payload.Facets.Layers[0] != "f1ap" || payload.Facets.Layers[1] != "mac" ||
		len(payload.Facets.ModulesByLayer["mac"]) != 1 || payload.Facets.ModulesByLayer["mac"][0] != "mac.scheduler" {
		t.Fatalf("unexpected live taxonomy facets: %+v", payload.Facets)
	}
}

func TestEveryStructuredFilterHasObservedChoicesAndExactMatching(t *testing.T) {
	entry := observability.LogEntry{Component: "cp-1", Role: "o-cu-cp", Layer: "rrc", Module: "rrc.fsm",
		RunID: "run-1", CorrelationID: "procedure-1", Message: "record",
		Entity: &contract.Entity{UEID: "ue-1", RNTI: "0x1234", CellID: "cell-1", CUUEF1APID: "0", DUUEF1APID: "2",
			RANUENGAPID: "3", PDUSessionID: "1", SRBID: "1", DRBID: "4"},
		Association: &contract.Association{Interface: "f1-c", State: "connected", Event: "association-state",
			Transport: "sctp", Procedure: "F1Setup", PeerNode: "du-1", AssociationID: "7",
			LocalEndpoint: "127.0.0.1:38472", RemoteEndpoint: "127.0.0.2:38472", PPID: "62", Streams: "2"},
	}
	s := &Server{cfg: Config{LogDefaultEntries: 10, LogMaxEntries: 100}}
	values := structuredLogValues(entry)
	if len(values) != len(logSuggestionFields) {
		t.Fatalf("field catalog and values diverged: %d vs %d", len(values), len(logSuggestionFields))
	}
	facets := s.gnbLogFacets([]observability.Snapshot{{Name: "cp-1", Role: "o-cu-cp", Scope: observability.ScopeGNB, Logs: []observability.LogEntry{entry}}}, gnbLogFilters{})
	for _, field := range logSuggestionFields {
		t.Run(field.Name, func(t *testing.T) {
			value := values[field.Name]
			if value == "" || !slices.Equal(facets.Values[field.Name], []string{value}) {
				t.Fatalf("missing choices for %s: %+v", field.Name, facets.Values)
			}
			for _, wantMatch := range []bool{true, false} {
				queryValue := value
				if !wantMatch {
					queryValue = "other"
					if field.Name == "rnti" {
						queryValue = "0xffff"
					}
				}
				filters, err := s.parseGNBLogFilters(httptest.NewRequest("GET", "/?"+url.Values{field.Name: {queryValue}}.Encode(), nil))
				if err != nil {
					t.Fatal(err)
				}
				if matchesGNBLog(entry, filters) != wantMatch {
					t.Fatalf("%s=%s matching incorrect", field.Name, queryValue)
				}
				if matchesGNBLog(observability.LogEntry{}, filters) {
					t.Fatal("missing identity matched a specified filter")
				}
			}
		})
	}
}

func TestComponentLogChoicesUseOwnedPolicyAndRenderBeforeRefresh(t *testing.T) {
	s, router, _ := componentWorkspaceHarness(t)
	stub := s.deps.Observability.(observabilityStub)
	for i := range stub.configs {
		config := &stub.configs[i]
		config.Document.Config["log_module_levels"] = map[string]any{config.Name + ".quiet": "OFF"}
		if config.Name == "du-1" {
			config.Document.Config["c_log_module_levels"] = map[string]any{"rlc": "DEBUG"}
		}
	}
	s.deps.Observability = stub
	for _, id := range []string{"cp-1", "up-1", "du-1"} {
		base := "/gnb/12347/components/" + id
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", base+"/logs.json?level=ERROR&limit=1", nil))
		var payload gnbLogsPayload
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(payload.Facets.ModulesByLayer[id], id+".quiet") ||
			!slices.Contains(payload.Facets.ModulesByLayer["f1ap"], "f1ap.setup") || len(payload.Entries) != 0 {
			t.Fatalf("configured/observed choices lost with no matching records: %+v", payload)
		}
		for _, other := range []string{"cp-1", "up-1", "du-1", "orphan-du"} {
			if other != id && len(payload.Facets.ModulesByLayer[other]) != 0 {
				t.Fatalf("foreign module leaked: %s", other)
			}
		}
		if id == "du-1" && !slices.Contains(payload.Facets.Layers, "rlc") {
			t.Fatal("C datapath policy missing")
		}
		rr = httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", base, nil))
		for _, value := range []string{id + ".quiet", "f1ap.setup", "0x1234"} {
			if !strings.Contains(rr.Body.String(), `option value="`+value+`"`) {
				t.Fatalf("initial HTML missing choice %s", value)
			}
		}
		for _, field := range logSuggestionFields {
			if !strings.Contains(rr.Body.String(), `name="`+field.Name+`"`) {
				t.Fatalf("initial HTML missing %s", field.Name)
			}
		}
	}
	// Parent role/component selection must scope choices, not just displayed rows.
	for _, query := range []string{"component=cp-1", "role=o-cu-cp"} {
		rr := httptest.NewRecorder()
		router.ServeHTTP(rr, httptest.NewRequest("GET", "/gnb/12347/logs.json?"+query, nil))
		var payload gnbLogsPayload
		if err := json.Unmarshal(rr.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(payload.Facets.Layers, "cp-1") || slices.Contains(payload.Facets.Layers, "du-1") {
			t.Fatalf("wrong scoped choices: %+v", payload.Facets)
		}
	}
}

func TestLogPolicyChoicesRejectStaleOrMismatchedConfig(t *testing.T) {
	for _, mismatch := range []string{"status", "instance", "role", "scope", "gnb"} {
		t.Run(mismatch, func(t *testing.T) {
			s, _, _ := componentWorkspaceHarness(t)
			stub := s.deps.Observability.(observabilityStub)
			for i := range stub.configs {
				config := &stub.configs[i]
				config.Document.Config["log_module_levels"] = map[string]any{"should-not-appear": "DEBUG"}
				switch mismatch {
				case "status":
					config.Status = "unreachable"
				case "instance":
					config.Document.Instance = "foreign-instance"
				case "role":
					config.Document.Role = "near-rt-ric"
				case "scope":
					config.Scope = observability.ScopeEstate
				case "gnb":
					config.GNBIDs = []string{"foreign-gnb"}
				}
			}
			s.deps.Observability = stub
			if policies := s.componentLogPolicies(); len(policies) != 0 {
				t.Fatalf("accepted %s config: %+v", mismatch, policies)
			}
		})
	}
}

func TestGNBLogsJSONRejectsInvalidFilters(t *testing.T) {
	s := &Server{cfg: Config{LogDefaultEntries: 25, LogMaxEntries: 100}}
	router := chi.NewRouter()
	router.Get("/gnb/{id}/logs.json", s.handleGNBLogsJSON)
	for _, target := range []string{
		"/gnb/12345/logs.json?level=TRACE",
		"/gnb/12345/logs.json?role=near-rt-ric",
		"/gnb/12345/logs.json?rnti=0xzzzz",
		"/gnb/12345/logs.json?limit=101",
	} {
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, target, nil))
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d body=%s", target, recorder.Code, recorder.Body.String())
		}
	}
}
