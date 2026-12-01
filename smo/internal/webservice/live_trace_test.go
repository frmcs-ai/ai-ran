// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

// consoleFake is a component maintenance console with the capture surface the
// Live trace page drives: lease, capture status/start/stop, release. It
// records the order of calls and the credentials each carried.
type consoleFake struct {
	t       *testing.T
	calls   []string
	session *runobs.CaptureSession
}

func (f *consoleFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f.calls = append(f.calls, r.Method+" "+r.URL.Path)
	switch r.URL.Path {
	case "/local-config/lease":
		if r.FormValue("credential") != "lab-credential" || r.FormValue("operator") != "admin" || !strings.HasPrefix(r.FormValue("reason"), "live trace") {
			http.Error(w, "bad lease request", http.StatusConflict)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "mmt_local_config_lease", Value: "lease-token", Path: "/local-config", HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: "mmt_local_config_csrf", Value: "csrf-token", Path: "/local-config"})
		w.Header().Set("Location", "./")
		w.WriteHeader(http.StatusSeeOther)
	case "/local-config/capture/api/v1/status":
		_ = json.NewEncoder(w).Encode(map[string]any{"policy": runobs.PolicyView{Streams: []runobs.StreamView{{Name: "e1", Interface: "lo", CaptureFilter: "host 127.0.0.3 and sctp port 38462"}, {Name: "f1-c", Interface: "lo"}}}, "session": f.session})
	case "/local-config/capture/api/v1/start", "/local-config/capture/api/v1/stop", "/local-config/release":
		if lease, err := r.Cookie("mmt_local_config_lease"); err != nil || lease.Value != "lease-token" || r.Header.Get("X-CSRF-Token") != "csrf-token" {
			http.Error(w, "active maintenance lease required", http.StatusForbidden)
			return
		}
		if r.URL.Path == "/local-config/release" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Header.Get("X-MMT-Capture-GNB") != r.FormValue("gnb_id") {
			http.Error(w, "scope mismatch", http.StatusForbidden)
			return
		}
		f.calls[len(f.calls)-1] += " scope=" + r.FormValue("scope") + " run=" + r.FormValue("run_id") + " rev=" + r.FormValue("revision") + " stream=" + strings.Join(r.Form["stream"], ",")
		status := "running"
		if strings.HasSuffix(r.URL.Path, "/stop") {
			status = "aborted"
		}
		f.session = &runobs.CaptureSession{SchemaVersion: runobs.CaptureSessionSchemaVersion, RunID: r.FormValue("run_id"), GNBID: r.FormValue("gnb_id"), Status: status, Revision: 7,
			Streams: []runobs.CaptureStream{{Name: "e1", Status: status, CurrentFile: "e1_epoch000001_00001.pcapng"}}}
		if status == "aborted" {
			now := time.Now()
			f.session.EndedAt = &now
		}
		_ = json.NewEncoder(w).Encode(f.session)
	default:
		http.NotFound(w, r)
	}
}

func liveTestServer(t *testing.T, console *httptest.Server) (*Server, liveComponent) {
	t.Helper()
	credential := filepath.Join(t.TempDir(), "local-config.token")
	if err := os.WriteFile(credential, []byte("lab-credential\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	component := topology.Component{ID: "o-cu-cp-1", Role: topology.RoleOCUCP, LocalOperator: topology.LocalOperatorEndpoint{URL: console.URL + "/local-config/", MaintenanceCredentialFile: credential}}
	target, err := url.Parse(component.LocalOperator.URL)
	if err != nil {
		t.Fatal(err)
	}
	server := &Server{cfg: Config{ProtocolEvidence: &runobs.EvidenceConfig{FetchTimeout: 5 * time.Second, TTL: time.Minute, MaxSnapshotBytes: 1 << 20, MaxTotalBytes: 1 << 24, MaxSnapshots: 4, MaxPackets: 100, MaxConcurrent: 1}},
		localConfigTransport: newLocalConfigTransport(5 * time.Second)}
	server.evidence = &evidenceStore{entries: map[string]evidenceEntry{}, slots: make(chan struct{}, 1), transport: server.localConfigTransport}
	return server, liveComponent{component: component, target: target}
}

// Enable takes the component's maintenance lease with the credential the
// topology names, starts exactly the selected stream in a fresh run, and
// releases the lease; the Disable of the last stream closes the run.
func TestLiveControlEnablesThroughTheComponentLease(t *testing.T) {
	console := &consoleFake{t: t}
	ts := httptest.NewServer(console)
	defer ts.Close()
	server, component := liveTestServer(t, ts)

	session, err := server.liveControl(context.Background(), component, "25", "admin", "enable", "e1")
	if err != nil {
		t.Fatal(err)
	}
	if session.Status != "running" || !strings.HasPrefix(session.RunID, "live-25-") {
		t.Fatalf("session after enable: %+v", session)
	}
	got := strings.Join(console.calls, "\n")
	want := []string{"GET /local-config/capture/api/v1/status", "POST /local-config/lease", "scope=streams run=live-25-", "rev=0 stream=e1", "POST /local-config/release"}
	for _, fragment := range want {
		if !strings.Contains(got, fragment) {
			t.Fatalf("enable calls missing %q:\n%s", fragment, got)
		}
	}
	if strings.Index(got, "POST /local-config/lease") > strings.Index(got, "capture/api/v1/start") || strings.Index(got, "capture/api/v1/start") > strings.Index(got, "POST /local-config/release") {
		t.Fatalf("lease must precede start and release must follow:\n%s", got)
	}

	console.calls = nil
	session, err = server.liveControl(context.Background(), component, "25", "admin", "disable", "e1")
	if err != nil {
		t.Fatal(err)
	}
	got = strings.Join(console.calls, "\n")
	if !strings.Contains(got, "capture/api/v1/stop scope=streams run="+session.RunID+" rev=7 stream=e1") || !strings.Contains(got, "capture/api/v1/stop scope=source run="+session.RunID+" rev=7 stream=\n") {
		t.Fatalf("disable must stop the stream and then close the run:\n%s", got)
	}
	if session.EndedAt == nil {
		t.Fatalf("run not closed: %+v", session)
	}

	rows := server.liveInterfaces(context.Background(), "25", []liveComponent{component})
	if len(rows) != 2 || rows[0].Stream != "e1" || rows[0].State != "off" || rows[0].Interface != "E1" {
		t.Fatalf("interfaces after close: %+v", rows)
	}
}

// A component whose console refuses the lease is reported, never bypassed.
func TestLiveControlReportsARefusedLease(t *testing.T) {
	console := &consoleFake{t: t}
	ts := httptest.NewServer(console)
	defer ts.Close()
	server, component := liveTestServer(t, ts)
	if err := os.WriteFile(component.component.LocalOperator.MaintenanceCredentialFile, []byte("wrong\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := server.liveControl(context.Background(), component, "25", "admin", "enable", "e1"); err == nil || !strings.Contains(err.Error(), "refused the maintenance lease") {
		t.Fatalf("expected a lease refusal, got %v", err)
	}
	for _, call := range console.calls {
		if strings.Contains(call, "capture/api/v1/start") {
			t.Fatalf("start must not be attempted without a lease: %v", console.calls)
		}
	}
}

func TestMessageFiltersSelectTheObservedMessages(t *testing.T) {
	got := messageFilters([]runobs.ProtocolMessage{
		{Protocol: "oai_l1_p5", Name: "PNF_PARAM.response", Field: "oai_l1_p5.message_name"},
		{Protocol: "f1ap", Name: "F1SetupRequest", Field: "f1ap.F1SetupRequest_element"},
		{Protocol: "f1ap", Name: "F1SetupRequest", Field: "f1ap.F1SetupRequest_element"},
		{Protocol: "sctp", Name: "DATA"},
	})
	want := []string{`oai_l1_p5.message_name == "PNF_PARAM.response"`, "f1ap.F1SetupRequest_element"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("filters = %q, want %q", got, want)
	}
}

func TestSfnSlotFromDecodedFields(t *testing.T) {
	cases := []struct {
		fields map[string][]string
		want   string
	}{
		{map[string][]string{"sfn_slot.SFN": {"68"}, "sfn_slot.Slot": {"3"}}, "68/3"},
		{map[string][]string{"oai_l1_p7.last_sfn": {"0"}, "oai_l1_p7.last_slot": {"12"}}, "0/12"},
		{map[string][]string{"oai_l1_p5.sfn": {"7"}, "oai_l1_p5.slot": {"1"}, "sfn_slot.SFN": {"9"}}, "7/1"},
		{map[string][]string{"f1ap.procedureCode": {"1"}}, ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := sfnSlot(c.fields); got != c.want {
			t.Fatalf("sfnSlot(%v) = %q, want %q", c.fields, got, c.want)
		}
	}
}

func TestEndpointNamesLabelBothSides(t *testing.T) {
	p7 := liveInterface{Component: "o-du-1", Peer: "oai-l1", Endpoints: []runobs.Endpoint{{Layer: "MAC", Address: "127.0.0.1:50011", Local: true}, {Layer: "PHY", Address: "127.0.0.1:50010"}}}
	if src, dst := endpointNames(p7, "127.0.0.1:50010", "127.0.0.1:50011"); src != "oai-l1 · PHY" || dst != "o-du-1 · MAC" {
		t.Fatalf("P7 = %q -> %q", src, dst)
	}
	// F1-C on the DU: CU-CP listener known, the DU's own port kernel-picked.
	f1 := liveInterface{Component: "o-du-1", Peer: "o-cu-cp-1", Endpoints: []runobs.Endpoint{{Layer: "F1AP", Local: true}, {Layer: "F1AP", Address: "127.0.0.3:38472"}}}
	if src, dst := endpointNames(f1, "127.0.0.5:41000", "127.0.0.3:38472"); src != "o-du-1 · F1AP" || dst != "o-cu-cp-1 · F1AP" {
		t.Fatalf("F1-C = %q -> %q", src, dst)
	}
	// NG-C: host-only local bind (port 0), AMF by ip:port.
	ng := liveInterface{Component: "o-cu-cp-1", Peer: "core-amf", Endpoints: []runobs.Endpoint{{Layer: "NGAP", Address: "172.18.0.1:0", Local: true}, {Layer: "NGAP", Address: "172.18.0.3:38412"}}}
	if src, dst := endpointNames(ng, "172.18.0.3:38412", "172.18.0.1:52001"); src != "core-amf · NGAP" || dst != "o-cu-cp-1 · NGAP" {
		t.Fatalf("NG-C = %q -> %q", src, dst)
	}
	// Two RICs configured and nothing matching: no guess.
	e2 := liveInterface{Component: "o-du-1", Endpoints: []runobs.Endpoint{{Layer: "E2AP", Local: true}, {Layer: "E2AP", Address: "127.0.0.2:36421"}, {Layer: "E2AP", Address: "127.0.0.9:36421"}}}
	if src, dst := endpointNames(e2, "10.0.0.1:1", "10.0.0.2:2"); src != "" || dst != "" {
		t.Fatalf("unmatched = %q -> %q", src, dst)
	}
	if src, dst := endpointNames(liveInterface{}, "a", "b"); src != "" || dst != "" {
		t.Fatal("no endpoints must give no names")
	}
}

func TestRadioTimesSplitMacTargetFromAirSlot(t *testing.T) {
	last := ""
	f := func(name, sfn, slot string) map[string][]string {
		return map[string][]string{"oai_l1_p7.message_name": {name}, "sfn_slot.SFN": {sfn}, "sfn_slot.Slot": {slot}}
	}
	if mac, air := radioTimes(f("DL_TTI.request", "640", "8"), &last); mac != "640/8" || air != "" {
		t.Fatalf("request before any SLOT.indication = %q/%q", mac, air)
	}
	if mac, air := radioTimes(f("SLOT.indication", "640", "5"), &last); mac != "" || air != "640/5" || last != "640/5" {
		t.Fatalf("SLOT.indication = %q/%q last=%q", mac, air, last)
	}
	if mac, air := radioTimes(f("UL_TTI.request", "640", "8"), &last); mac != "640/8" || air != "640/5" {
		t.Fatalf("request after SLOT.indication = %q/%q", mac, air)
	}
	if mac, air := radioTimes(f("CRC.indication", "640", "5"), &last); mac != "" || air != "640/5" {
		t.Fatalf("PHY indication = %q/%q", mac, air)
	}
	if mac, air := radioTimes(map[string][]string{"oai_l1_p7.last_sfn": {"1"}, "oai_l1_p7.last_slot": {"2"}, "oai_l1_p7.message_name": {"TIMING_INFO"}}, &last); mac != "" || air != "1/2" {
		t.Fatalf("TIMING_INFO = %q/%q", mac, air)
	}
	if mac, air := radioTimes(map[string][]string{"f1ap.procedureCode": {"1"}}, &last); mac != "" || air != "" {
		t.Fatalf("no radio time = %q/%q", mac, air)
	}
}
