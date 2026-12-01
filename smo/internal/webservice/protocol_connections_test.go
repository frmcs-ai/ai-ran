package webservice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/protocolscope"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

func testF1Connection() protocolscope.Connection {
	return protocolscope.Connection{ID: "f1-test", GNB: "12347", Interface: "F1-C", Endpoints: []protocolscope.Endpoint{{Component: "cp-1"}, {Component: "du-1"}}, Observations: []protocolscope.Observation{{Component: "cp-1", Stream: "f1-c", DisplayFilter: "ip.addr == 192.0.2.1 && ip.addr == 192.0.2.2 && sctp"}, {Component: "du-1", Stream: "f1-c", DisplayFilter: "ip.addr == 192.0.2.1 && ip.addr == 192.0.2.2 && sctp"}}}
}

func TestConnectionWorkspacesKeepCanonicalOwnership(t *testing.T) {
	s, router, registry := componentWorkspaceHarness(t)
	s.cfg.ProtocolConnections = protocolscope.Catalog{testF1Connection()}
	for _, tc := range []struct {
		path     string
		overview bool
		owners   []string
	}{{"/gnb/12347/protocols", true, []string{"cp-1", "du-1"}}, {"/gnb/12347/components/cp-1/protocols", false, []string{"cp-1"}}, {"/gnb/12347/components/du-1/protocols", false, []string{"du-1"}}} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", tc.path, nil))
		body := w.Body.String()
		if w.Code != 200 || !strings.Contains(body, `id="trace-connection"`) || !strings.Contains(body, `data-connection="f1-test"`) {
			t.Fatal(tc.path, w.Code, body)
		}
		for _, owner := range tc.owners {
			if !strings.Contains(body, `value="`+owner+`/f1-c"`) {
				t.Fatal("missing recording owner", owner)
			}
		}
		if !tc.overview && strings.Contains(body, `value="up-1/local"`) {
			t.Fatal("component view broadened")
		}
		if strings.Contains(body, "127.0.0.5:5080") {
			t.Fatal("private management endpoint leaked")
		}
	}
	link := testF1Connection()
	if err := link.Resolve(registry.document); err != nil {
		t.Fatal(err)
	}
	link.Interface = "F1-U"
	if link.Resolve(registry.document) == nil {
		t.Fatal("CU-CP incorrectly owns F1-U")
	}
	link = testF1Connection()
	link.Endpoints[1].Component = "orphan-du"
	if link.Resolve(registry.document) == nil {
		t.Fatal("unrelated DU bound to gNB")
	}
	link = testF1Connection()
	link.GNB = "999"
	if link.Resolve(registry.document) == nil {
		t.Fatal("unknown gNB accepted")
	}
}

func TestConnectionEvidenceEnforcesScopeAndInvalidatesRebinding(t *testing.T) {
	var forwarded url.Values
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		forwarded = r.URL.Query()
		checked := time.Now()
		json.NewEncoder(w).Encode(runobs.TraceResult{SchemaVersion: runobs.TraceSchemaVersion, RunID: "one", GNBID: "12347", Stream: "f1-c", Capture: "f1-c.pcapng", PacketLimit: 10,
			DecoderValidation: runobs.DecoderValidation{Status: "fixture-validated", Fingerprint: strings.Repeat("a", 64), TSharkSHA256: strings.Repeat("b", 64), CheckedAt: &checked, Assertions: 1, Scope: "synthetic unit test"},
			Packets:           []runobs.Packet{{ID: "one/f1-c/f1-c.pcapng#1", Frame: "1", Epoch: "1.000000001", Source: "192.0.2.1:1", Destination: "192.0.2.2:2", Summary: "observed F1", Evidence: "captured", DecodeStatus: "decoded"}}})
	}))
	defer upstream.Close()
	h := newLocalConfigProxyHarness(t, upstream.URL, topology.LifecycleActive, 1<<18, time.Second, nil)
	configureTestEvidence(h.server)
	h.server.cfg.ProtocolConnections = protocolscope.Catalog{testF1Connection()}
	h.server.cfg.ProtocolMSC = &runobs.MSCConfig{MaxMessages: 10, MaxInputBytes: 16384}
	h.server.mscSlots = make(chan struct{}, 1)
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := newLocalConfigProxyRequest(method, "https://smo.test"+path, strings.NewReader(body))
		r.SetBasicAuth("operator", "secret")
		r.Header.Set("X-Protocol-Trace", "1")
		w := httptest.NewRecorder()
		h.handler.ServeHTTP(w, r)
		return w
	}
	load := func(owner, extra string) protocolSnapshot {
		w := request("GET", "/gnb/12347/components/"+owner+"/protocols/evidence?run_id=one&stream=f1-c&capture=f1-c.pcapng"+extra, "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var snap protocolSnapshot
		if err := json.Unmarshal(w.Body.Bytes(), &snap); err != nil {
			t.Fatal(err)
		}
		return snap
	}
	path := "/gnb/12347/components/du-1/protocols/evidence?run_id=one&stream=f1-c&capture=f1-c.pcapng"
	for _, extra := range []string{"&connection_id=unknown", "&connection_id=f1-test&connection_id=f1-test", "&connection_id=f1-test&stream=other", "&connection_id=f1-test&display_filter=" + url.QueryEscape("sctp) || udp || (sctp")} {
		forwarded = nil
		w := request("GET", path+extra, "")
		if w.Code < 400 || forwarded != nil {
			t.Fatal("invalid scope reached decoder", w.Code, forwarded)
		}
	}
	du := load("du-1", "&connection_id=f1-test&display_filter="+url.QueryEscape("f1ap || sctp"))
	if du.Connection == nil || du.Connection.ID != "f1-test" || forwarded.Get("connection_id") != "" || forwarded.Get("display_filter") != "(ip.addr == 192.0.2.1 && ip.addr == 192.0.2.2 && sctp) && (f1ap || sctp)" {
		t.Fatal("scope missing from evidence/decoder", du.Connection, forwarded)
	}
	cp := load("cp-1", "&connection_id=f1-test")
	msc := func(snaps ...protocolSnapshot) *httptest.ResponseRecorder {
		choices := []evidenceSelection{}
		for _, snap := range snaps {
			choices = append(choices, evidenceSelection{SnapshotID: snap.ID, PacketIDs: []string{snap.Trace.Packets[0].ID}})
		}
		raw, _ := json.Marshal(map[string]any{"format": "source", "selection": choices})
		return request("POST", "/protocol-traces/msc", string(raw))
	}
	if w := msc(du, cp); w.Code != 200 {
		t.Fatal("distinct endpoint observations lost", w.Code, w.Body.String())
	}
	duAgain := load("du-1", "&connection_id=f1-test")
	if w := msc(du, duAgain); w.Code != 409 {
		t.Fatal("same captured frame selected twice", w.Code)
	}
	local := load("du-1", "")
	if w := msc(du, local); w.Code != 409 {
		t.Fatal("mixed attributed/unattributed scope accepted", w.Code)
	}
	h.server.cfg.ProtocolConnections[0].Observations[1].DisplayFilter = "udp"
	if w := msc(du); w.Code != 409 || !strings.Contains(w.Body.String(), "binding changed") {
		t.Fatal("stale binding accepted", w.Code, w.Body.String())
	}
}
