// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func TestSnapshotDoesNotExposeRetainedMessageOrUEPointers(t *testing.T) {
	c := &Collector{snapshots: map[string]Snapshot{"cu": {Name: "cu", Logs: []LogEntry{{
		MessageContext: &logpkg.MessageContext{Procedure: "NGSetup"},
		Entity:         &contract.Entity{RNTI: "0x4601"}, Association: &contract.Association{State: "down"},
	}}}}}
	first := c.Snapshots("")
	first[0].Logs[0].MessageContext.Procedure = "modified"
	first[0].Logs[0].Entity.RNTI = "0xffff"
	first[0].Logs[0].Association.State = "connected"
	next := c.Snapshots("")[0].Logs[0]
	if next.MessageContext.Procedure != "NGSetup" || next.Entity.RNTI != "0x4601" || next.Association.State != "down" {
		t.Fatalf("mutable retained snapshot: %+v", next)
	}
}

type testLogger struct{}

func (testLogger) Infof(string, ...any) {}
func (testLogger) Warnf(string, ...any) {}

func TestConfigRequiresExplicitHTTPContract(t *testing.T) {
	cfg := Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 1024, LogEntries: 10, Targets: []Target{{Name: "du", Role: "o-du", Scope: ScopeGNB, Source: SourceHTTP}}}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "snapshot_url") {
		t.Fatalf("missing snapshot URL accepted: %v", err)
	}
}

func TestConfigRejectsEffectiveConfigEndpointOnLocalSource(t *testing.T) {
	cfg := Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 1024, LogEntries: 10, Targets: []Target{{Name: "smo", Role: "smo", Scope: ScopeEstate, Source: SourceLocal, EffectiveConfigURL: "http://127.0.0.1/config"}}}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "effective_config_url") {
		t.Fatalf("local effective-config endpoint accepted: %v", err)
	}
}

func TestConfigRejectsRelativeOperatorURL(t *testing.T) {
	cfg := Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 1024, LogEntries: 10, Targets: []Target{{
		Name: "du", Role: "o-du", Scope: ScopeGNB, Source: SourceHTTP,
		SnapshotURL: "http://127.0.0.5:5080/api/v1/observability",
		OperatorURL: "/local-config/",
	}}}
	err := cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "operator_url") {
		t.Fatalf("relative operator URL accepted: %v", err)
	}
}

func TestCollectorReadsAuthenticatedStrictDocument(t *testing.T) {
	const token = "test-observability-token"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/effective-config":
			doc, err := effectiveconfig.Build("du-1", "o-du", struct {
				Radio struct {
					NumTXAnt int    `yaml:"num_tx_ant"`
					Password string `yaml:"password"`
				} `yaml:"radio"`
			}{Radio: struct {
				NumTXAnt int    `yaml:"num_tx_ant"`
				Password string `yaml:"password"`
			}{NumTXAnt: 2, Password: "must-not-leak"}})
			if err != nil {
				t.Fatal(err)
			}
			_ = json.NewEncoder(w).Encode(doc)
			return
		case "/api/v1/observability":
		default:
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(contract.Document{
			SchemaVersion: contract.SchemaVersion,
			GeneratedAt:   time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC),
			Health:        contract.Health{Healthy: true, Status: "healthy"},
			Logs:          []contract.LogEntry{{Sequence: 1, At: time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC), Level: "WARN", Layer: "f1ap", Module: "f1ap.setup", Message: "retry"}},
			KPIs:          []contract.KPI{{Name: "prb_util", Value: 17.5}, {Name: "rrc_connected", Value: 2}},
			Faults:        []contract.Fault{{ID: "1", Severity: "WARNING", Source: "qos", Problem: "pending control conflict", At: time.Date(2026, 8, 27, 12, 0, 0, 0, time.UTC)}},
		})
	}))
	defer server.Close()

	tokenPath := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}
	target := Target{Name: "du-1", Role: "o-du", Scope: ScopeGNB, Source: SourceHTTP, GNBIDs: []string{"12345"}, SnapshotURL: server.URL + "/api/v1/observability", EffectiveConfigURL: server.URL + "/api/v1/effective-config", OperatorURL: "http://127.0.0.5:5080/local-config/", BearerTokenFile: tokenPath}
	c, err := New(Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 4096, LogEntries: 10, Targets: []Target{target}}, nil, testLogger{})
	if err != nil {
		t.Fatal(err)
	}
	c.poll(context.Background())
	snapshots := c.Snapshots("12345")
	if len(snapshots) != 1 {
		t.Fatalf("snapshots=%d, want 1", len(snapshots))
	}
	snapshot := snapshots[0]
	if !snapshot.Healthy || snapshot.Status != "healthy" || snapshot.LastError != "" {
		t.Fatalf("unexpected health: %+v", snapshot)
	}
	if len(snapshot.Logs) != 1 || snapshot.Logs[0].Component != "du-1" || snapshot.Logs[0].Level != "WARN" {
		t.Fatalf("logs not projected: %+v", snapshot.Logs)
	}
	if len(snapshot.KPIs) != 2 || snapshot.KPIs[0].Name != "prb_util" {
		t.Fatalf("KPIs not projected: %+v", snapshot.KPIs)
	}
	if len(snapshot.Faults) != 1 || snapshot.Faults[0].Problem != "pending control conflict" {
		t.Fatalf("faults not projected: %+v", snapshot.Faults)
	}
	if snapshot.EffectiveConfigStatus != "ready" || snapshot.EffectiveConfigDigest == "" {
		t.Fatalf("effective config not projected: %+v", snapshot)
	}
	configs := c.EffectiveConfigs("12345")
	if len(configs) != 1 || configs[0].Document == nil || configs[0].Document.Config["radio"] == nil {
		t.Fatalf("effective config not collected: %+v", configs)
	}
	if configs[0].OperatorURL != target.OperatorURL {
		t.Fatalf("operator URL %q, want deployment-owned %q", configs[0].OperatorURL, target.OperatorURL)
	}
	radio := configs[0].Document.Config["radio"].(map[string]any)
	if radio["num_tx_ant"] != float64(2) && radio["num_tx_ant"] != 2 {
		t.Fatalf("radio config not preserved: %+v", radio)
	}
	if radio["password"] != effectiveconfig.RedactedValue {
		t.Fatalf("secret not redacted: %+v", radio)
	}
	if got := c.Snapshots("other"); len(got) != 0 {
		t.Fatalf("gNB filter returned %+v", got)
	}
	if got := c.EffectiveConfigs("other"); len(got) != 0 {
		t.Fatalf("gNB config filter returned %+v", got)
	}
}

func TestCollectorRejectsUnknownDocumentFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"schema_version":"mmt.gnb.observability/v2","generated_at":"2026-08-27T12:00:00Z","health":{"healthy":true,"status":"healthy"},"logs":[],"kpis":[],"faults":[],"legacy_metrics":{}}`))
	}))
	defer server.Close()
	target := Target{Name: "cu", Role: "o-cu-cp", Scope: ScopeGNB, Source: SourceHTTP, SnapshotURL: server.URL}
	c, err := New(Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 1024, LogEntries: 10, Targets: []Target{target}}, nil, testLogger{})
	if err != nil {
		t.Fatal(err)
	}
	c.poll(context.Background())
	snapshot := c.Snapshots("")[0]
	if snapshot.Healthy || snapshot.Status != "invalid" || !strings.Contains(snapshot.LastError, "unknown field") {
		t.Fatalf("unexpected strict-contract result: %+v", snapshot)
	}
}

func TestConfigRequiresExplicitScope(t *testing.T) {
	cfg := Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second, ResponseMaxBytes: 1024, LogEntries: 10, Targets: []Target{{Name: "smo", Role: "smo", Source: SourceLocal}}}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "scope") {
		t.Fatalf("missing target scope accepted: %v", err)
	}
}

func TestEstateOnlyTargetIsNotImplicitlyAttachedToGNB(t *testing.T) {
	c, err := New(Config{
		Enable: true, PollInterval: time.Second, RequestTimeout: time.Second,
		ResponseMaxBytes: 1024, LogEntries: 10,
		Targets: []Target{{Name: "smo", Role: "smo", Scope: ScopeEstate, Source: SourceLocal}},
	}, nil, testLogger{})
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Snapshots(""); len(got) != 1 {
		t.Fatalf("estate snapshot count=%d, want 1", len(got))
	}
	if got := c.Snapshots("12345"); len(got) != 0 {
		t.Fatalf("estate-only target leaked into gNB scope: %+v", got)
	}
}

type emptyLocalSource struct{}

func (emptyLocalSource) Snapshot(target Target, _ int) Snapshot {
	snapshot := baseSnapshot(target)
	snapshot.Healthy, snapshot.Status = true, "healthy"
	return snapshot
}

func TestCollectorEmptySnapshotListsEncodeAsArrays(t *testing.T) {
	for _, state := range []string{"pending", "healthy", "unreachable", "invalid", "local", "unavailable"} {
		t.Run(state, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch state {
				case "unreachable":
					http.Error(w, "not ready", http.StatusServiceUnavailable)
				case "invalid":
					_, _ = w.Write([]byte(`{"unexpected":true}`))
				default:
					_ = json.NewEncoder(w).Encode(contract.Document{
						SchemaVersion: contract.SchemaVersion, GeneratedAt: time.Now().UTC(),
						Health: contract.Health{Healthy: true, Status: "healthy"},
						Logs:   []contract.LogEntry{}, KPIs: []contract.KPI{}, Faults: []contract.Fault{},
					})
				}
			}))
			defer server.Close()
			target := Target{Name: "cp-1", Role: "o-cu-cp", Scope: ScopeGNB, Source: SourceHTTP,
				GNBIDs: []string{"12347"}, SnapshotURL: server.URL}
			var local LocalSource
			wantStatus := state
			if state == "local" || state == "unavailable" {
				target = Target{Name: "smo", Role: "smo", Scope: ScopeEstate, Source: SourceLocal}
				if state == "local" {
					local, wantStatus = emptyLocalSource{}, "healthy"
				}
			}
			c, err := New(Config{Enable: true, PollInterval: time.Second, RequestTimeout: time.Second,
				ResponseMaxBytes: 4096, LogEntries: 10, Targets: []Target{target}}, local, testLogger{})
			if err != nil {
				t.Fatal(err)
			}
			if state != "pending" {
				c.poll(context.Background())
			}
			snapshots := c.Snapshots("")
			if len(snapshots) != 1 || snapshots[0].Status != wantStatus {
				t.Fatalf("expected %s snapshot, got %+v", wantStatus, snapshots)
			}
			raw, err := json.Marshal(snapshots[0])
			if err != nil {
				t.Fatal(err)
			}
			var payload map[string]json.RawMessage
			if err := json.Unmarshal(raw, &payload); err != nil {
				t.Fatal(err)
			}
			for _, field := range []string{"gnb_ids", "logs", "kpis", "faults"} {
				if value := payload[field]; len(value) == 0 || value[0] != '[' {
					t.Errorf("%s must encode as an array, got %s", field, value)
				}
			}
		})
	}
}

func TestCollectorSnapshotListsRemainDefensiveCopies(t *testing.T) {
	c := &Collector{snapshots: map[string]Snapshot{"cp-1": {
		Name: "cp-1", GNBIDs: []string{"12347"}, Logs: []LogEntry{{Message: "original"}},
		KPIs: []KPI{{Name: "original"}}, Faults: []Fault{{Problem: "original"}},
	}}}
	copy := c.Snapshots("12347")[0]
	copy.GNBIDs[0], copy.Logs[0].Message, copy.KPIs[0].Name, copy.Faults[0].Problem = "changed", "changed", "changed", "changed"
	original := c.Snapshots("")[0]
	if original.GNBIDs[0] != "12347" || original.Logs[0].Message != "original" ||
		original.KPIs[0].Name != "original" || original.Faults[0].Problem != "original" {
		t.Fatalf("snapshot list mutation changed collector state: %+v", original)
	}
}
