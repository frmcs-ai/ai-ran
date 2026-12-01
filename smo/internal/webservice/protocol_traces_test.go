// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	"encoding/json"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestProtocolWorkspacesResolveCanonicalComponents(t *testing.T) {
	_, router, _ := componentWorkspaceHarness(t)
	for _, path := range []string{"/gnb/12347/protocols", "/gnb/12347/components/cp-1/protocols", "/gnb/12347/components/up-1/protocols", "/gnb/12347/components/du-1/protocols"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 200 {
			t.Fatal(path, w.Code, w.Body.String())
		}
		for _, marker := range []string{`data-trace-tab="messages"`, `data-trace-tab="msc"`, `data-trace-tab="captures"`, `data-trace-tab="decoders"`, `data-msc-enabled="false"`, `data-gnb="12347"`, `Protocol packet access requires authenticated HTTPS`, `Message type</th><th>Decode status`, `id="trace-expand-all"`, `id="trace-collapse-all"`, `aria-labelledby="trace-detail-title"`, `id="trace-field-status"`} {
			if !strings.Contains(w.Body.String(), marker) {
				t.Fatalf("%s missing %s: %s", path, marker, w.Body.String())
			}
		}
		for _, marker := range []string{`id="trace-protocol-note"`, `Wireshark display filter · automatic`, `id="trace-filter-suggestions"`, `Choose All protocols for a multi-protocol expression`, `Typed filters are preserved when scope changes`, `id="trace-advanced"`, `id="trace-advanced-count"`} {
			if !strings.Contains(w.Body.String(), marker) {
				t.Fatalf("%s missing visible protocol-filter guidance %s", path, marker)
			}
		}
		for _, unrelated := range []string{`placeholder="ngap || e1ap || nr-rrc"`, `placeholder="NGSetup"`, `placeholder="0x4601"`} {
			if strings.Contains(w.Body.String(), unrelated) {
				t.Fatalf("%s contains unscoped suggestion %s", path, unrelated)
			}
		}
	}
	for _, path := range []string{"/gnb/999/protocols", "/gnb/12347/components/missing/protocols", "/operations/du/du-1/protocols"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Fatal(path, w.Code)
		}
	}
}

func TestProtocolFilterCatalogIsEmbedded(t *testing.T) {
	_, router, _ := componentWorkspaceHarness(t)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/static/protocol-filters.json", nil))
	if w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body.String())
	}
	var catalog struct {
		SchemaVersion string `json:"schema_version"`
		Presets       []struct {
			ID, Label string
			Protocols []string
		} `json:"presets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &catalog); err != nil || catalog.SchemaVersion != "mmt.protocol-filter-presets/v2" {
		t.Fatal("invalid embedded protocol-filter catalog", err)
	}
	seen := map[string]bool{}
	for _, p := range catalog.Presets {
		if p.ID == "" || p.Label == "" || len(p.Protocols) == 0 || seen[p.ID] {
			t.Fatal("invalid or duplicated protocol preset", p)
		}
		seen[p.ID] = true
	}
	for _, id := range []string{"rrc", "e1ap", "ngap", "f1ap", "nfapi"} {
		if !seen[id] {
			t.Fatal("missing named protocol filter", id)
		}
	}
}

func TestMSCAuthenticationInputAndSourceExport(t *testing.T) {
	harness := newLocalConfigProxyHarness(t, "http://127.0.0.1:1234", topology.LifecycleActive, 1024, time.Second, nil)
	harness.server.cfg.ProtocolMSC = &runobs.MSCConfig{MaxMessages: 2, MaxInputBytes: 1024}
	harness.server.mscSlots = make(chan struct{}, 1)
	configureTestEvidence(harness.server)
	cases := []struct {
		name, body, origin, marker string
		authenticated              bool
		want                       int
	}{
		{"unauthenticated", `{}`, "", "1", false, 401},
		{"missing header", `{}`, "", "", true, 403},
		{"cross origin", `{}`, "https://evil.invalid", "1", true, 403},
		{"invalid field", `{"unexpected":1}`, "", "1", true, 400},
		{"trailing JSON", `{"format":"source"} {}`, "", "1", true, 400},
		{"browser authored arrows rejected", `{"format":"source","messages":[{"id":"frame-1","source":"a","destination":"b","label":"NGSetup"}]}`, "", "1", true, 400},
		{"unknown snapshot", `{"format":"source","selection":[{"snapshot_id":"unknown","packet_ids":["frame-1"]}]}`, "", "1", true, 409},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newLocalConfigProxyRequest(http.MethodPost, "https://smo.test/protocol-traces/msc", strings.NewReader(tc.body))
			r.Header.Set("X-Protocol-Trace", tc.marker)
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.authenticated {
				r.SetBasicAuth("operator", "secret")
			}
			w := httptest.NewRecorder()
			harness.handler.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatal(w.Code, w.Body.String())
			}
			if tc.want == 200 && !strings.Contains(w.Body.String(), "#packet-0 NGSetup") {
				t.Fatal(w.Body.String())
			}
		})
	}
}

func configureTestEvidence(s *Server) {
	s.cfg.ProtocolEvidence = &runobs.EvidenceConfig{FetchTimeout: time.Second, TTL: time.Minute, MaxSnapshotBytes: 1 << 18, MaxTotalBytes: 1 << 20, MaxSnapshots: 8, MaxPackets: 10, MaxConcurrent: 1}
	s.evidence = &evidenceStore{entries: map[string]evidenceEntry{}, slots: make(chan struct{}, 1), transport: newLocalConfigTransport(time.Second)}
}

func TestProtocolEvidenceOwnsMSCLabelsAndRejectsExpiredOrUnvalidatedWindows(t *testing.T) {
	validation := "fixture-validated"
	var scope, credentials string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope, credentials = r.Header.Get("X-MMT-Capture-GNB"), r.Header.Get("Authorization")
		checked := time.Now().UTC()
		_ = json.NewEncoder(w).Encode(runobs.TraceResult{SchemaVersion: runobs.TraceSchemaVersion, RunID: "one", GNBID: "12347", Stream: "f1", Capture: "f1.pcapng", PacketLimit: 10, DecoderValidation: runobs.DecoderValidation{Status: validation, Fingerprint: strings.Repeat("a", 64), TSharkSHA256: strings.Repeat("b", 64), CheckedAt: &checked, Assertions: 2, Scope: "Synthetic unit-test schema, not real-tool evidence"}, Packets: []runobs.Packet{
			{ID: "one/f1/f1.pcapng#2", Frame: "2", Epoch: "1788036000.000000002", Source: "192.0.2.1:1", Destination: "192.0.2.2:2", Summary: "untrusted-summary", Layers: json.RawMessage(`{"fixture":{"fixture.message_name":"second-from-component"}}`), Evidence: "captured", DecodeStatus: "decoded"},
			{ID: "one/f1/f1.pcapng#1", Frame: "1", Epoch: "1788036000.000000001", Source: "192.0.2.1:1", Destination: "192.0.2.2:2", Summary: "untrusted-summary", Layers: json.RawMessage(`{"fixture":{"fixture.message_name":"first-from-component"}}`), Evidence: "captured", DecodeStatus: "decoded"},
		}})
	}))
	defer upstream.Close()
	h := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleActive, 1<<18, time.Second, nil)
	configureTestEvidence(h.server)
	h.server.cfg.ProtocolMSC = &runobs.MSCConfig{MaxMessages: 10, MaxInputBytes: 16384}
	h.server.mscSlots = make(chan struct{}, 1)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := newLocalConfigProxyRequest(method, "https://smo.test"+path, strings.NewReader(body))
		r.SetBasicAuth("operator", "secret")
		r.Header.Set("X-Protocol-Trace", "1")
		r.Header.Set("X-MMT-Capture-GNB", "untrusted")
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		return w
	}
	load := func() protocolSnapshot {
		w := request("GET", "/gnb/12347/components/du-1/protocols/evidence?run_id=one&stream=f1&capture=f1.pcapng", "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var snapshot protocolSnapshot
		if err := json.Unmarshal(w.Body.Bytes(), &snapshot); err != nil {
			t.Fatal(err)
		}
		if len(snapshot.SHA256) != 64 || scope != "12347" || credentials != "" {
			t.Fatal("untrusted evidence provenance", snapshot, scope, credentials)
		}
		return snapshot
	}
	selectBody := func(snapshot protocolSnapshot) string {
		raw, err := json.Marshal(map[string]any{"format": "source", "selection": []evidenceSelection{{SnapshotID: snapshot.ID, PacketIDs: []string{snapshot.Trace.Packets[0].ID, snapshot.Trace.Packets[1].ID}}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	snapshot := load()
	if strings.Contains(snapshot.Trace.Packets[0].Summary, "untrusted-summary") || len(snapshot.Trace.Packets[0].Messages) != 1 {
		t.Fatal("message label did not come from decoded evidence")
	}
	w := request("POST", "/protocol-traces/msc", selectBody(snapshot))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "first-from-component") || strings.Index(w.Body.String(), "first-from-component") > strings.Index(w.Body.String(), "second-from-component") {
		t.Fatal(w.Code, w.Body.String())
	}
	h.server.evidence.mu.Lock()
	entry := h.server.evidence.entries[snapshot.ID]
	entry.owner = "someone-else"
	h.server.evidence.entries[snapshot.ID] = entry
	h.server.evidence.mu.Unlock()
	if w := request("POST", "/protocol-traces/msc", selectBody(snapshot)); w.Code != 409 {
		t.Fatal("cross-principal access", w.Code)
	}
	h.server.evidence.mu.Lock()
	entry.owner = "basic\x00operator"
	entry.expires = time.Now().Add(-time.Second)
	h.server.evidence.entries[snapshot.ID] = entry
	h.server.evidence.mu.Unlock()
	if w := request("POST", "/protocol-traces/msc", selectBody(snapshot)); w.Code != 409 {
		t.Fatal("expired evidence accepted", w.Code)
	}
	validation = "not-validated"
	snapshot = load()
	if w := request("POST", "/protocol-traces/msc", selectBody(snapshot)); w.Code != 409 || !strings.Contains(w.Body.String(), "fixture") {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestCaptureProxyOverwritesBrowserScope(t *testing.T) {
	var scope string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		scope = r.Header.Get("X-MMT-Capture-GNB")
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	h := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleActive, 1024, time.Second, nil)
	r := newLocalConfigProxyRequest("GET", "https://smo.test/gnb/12347/components/du-1/local-config/capture/api/v1/sessions", nil)
	r.SetBasicAuth("operator", "secret")
	r.Header.Set("X-MMT-Capture-GNB", "other")
	w := httptest.NewRecorder()
	h.handler.ServeHTTP(w, r)
	if w.Code != 200 || scope != "12347" {
		t.Fatal(w.Code, scope)
	}
	if _, status := h.server.resolveLocalConfigTarget("", "du-1"); status != 404 {
		t.Fatal("DU exposed as estate component", status)
	}
}
