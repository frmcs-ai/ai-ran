package webservice

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/protocolscope"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Explicit loopback-only browser fixture. All capture evidence is SYNTHETIC;
// no deployed component is contacted, authorized, started or reconfigured.
func TestProtocolWorkspaceBrowserFixture(t *testing.T) {
	if os.Getenv("MMT_PROTOCOL_BROWSER_FIXTURE") != "1" {
		t.Skip("opt-in synthetic browser fixture")
	}
	s, router, _ := componentWorkspaceHarness(t)
	f1 := testF1Connection()
	for i := range f1.Observations {
		f1.Observations[i].Stream = "synthetic"
		f1.Observations[i].DisplayFilter = "frame.number > 0"
	}
	e1 := protocolscope.Connection{ID: "e1-test", GNB: "12347", Interface: "E1", Endpoints: []protocolscope.Endpoint{{Component: "cp-1"}, {Component: "up-1"}}, Observations: []protocolscope.Observation{{Component: "cp-1", Stream: "synthetic", DisplayFilter: "frame.number > 0"}, {Component: "up-1", Stream: "synthetic", DisplayFilter: "frame.number > 0"}}}
	s.cfg.ProtocolConnections = protocolscope.Catalog{f1, e1}
	jar, java := os.Getenv("RUNOBS_PLANTUML_TEST_JAR"), os.Getenv("RUNOBS_JAVA_TEST_PATH")
	if jar != "" && java != "" {
		raw, err := os.ReadFile(jar)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(raw)
		s.cfg.ProtocolMSC = &runobs.MSCConfig{JarPath: jar, JavaPath: java, JarSHA256: hex.EncodeToString(digest[:]), Timeout: 20 * time.Second, MaxMessages: 20, MaxInputBytes: 16384, MaxOutputBytes: 1048576, MaxHeapMB: 128, MaxConcurrent: 1}
	}
	listener, err := net.Listen("tcp", "127.0.0.1:17093")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{}, 1)
	// Explicitly synthetic, immutable fixture frames. These bypass production
	// admission only in this opt-in UI fixture, never in Server routes.
	fixturePackets := map[string][]runobs.Packet{}
	fixtureCaptures := map[string]*runobs.CaptureSession{}
	fixtureDeleted := map[string]bool{}
	fixtureAuthorized := map[string]bool{}
	var fixtureMu sync.Mutex
	server := &http.Server{ReadHeaderTimeout: time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/__fixture__/stop" && r.Method == "POST" {
			done <- struct{}{}
			return
		}
		if r.URL.Path == "/protocol-traces/msc" {
			var input struct {
				Selection []evidenceSelection `json:"selection"`
				Format    string              `json:"format"`
			}
			if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
				http.Error(w, err.Error(), 400)
				return
			}
			messages := []runobs.MSCMessage{}
			fixtureMu.Lock()
			for _, selected := range input.Selection {
				for _, id := range selected.PacketIDs {
					for _, packet := range fixturePackets[selected.SnapshotID] {
						if packet.ID == id {
							messages = append(messages, runobs.MSCMessage{ID: selected.SnapshotID + "/" + id, Source: packet.Source, Destination: packet.Destination, Label: packet.Summary})
						}
					}
				}
			}
			fixtureMu.Unlock()
			source, svg, err := runobs.RenderMSC(r.Context(), s.cfg.ProtocolMSC, messages)
			if err != nil {
				http.Error(w, err.Error(), 422)
				return
			}
			if input.Format == "source" {
				w.Write([]byte(source))
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"svg": string(svg), "source": source, "messages": messages})
			return
		}
		if os.Getenv("MMT_PROTOCOL_DELETE_FIXTURE") == "reauthorize" && (strings.HasSuffix(r.URL.Path, "/local-config/") || strings.HasSuffix(r.URL.Path, "/local-config/lease")) {
			owner := strings.Split(r.URL.Path, "/local-config/")[0]
			if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/lease") {
				fixtureMu.Lock()
				fixtureAuthorized[owner] = true
				fixtureMu.Unlock()
				w.Write([]byte("Synthetic component authorization granted. Return to the capture dialog and recheck."))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte(`<h1>Synthetic component authorization</h1><p>Local browser fixture only; no real credential or deployed component.</p><form method="post" action="lease"><button>Grant synthetic lease</button></form>`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/local-config/api/v1/operation-token") {
			fixtureMu.Lock()
			authorized := fixtureAuthorized[strings.Split(r.URL.Path, "/local-config/")[0]]
			fixtureMu.Unlock()
			if os.Getenv("MMT_PROTOCOL_DELETE_FIXTURE") == "denied" || (os.Getenv("MMT_PROTOCOL_DELETE_FIXTURE") == "reauthorize" && !authorized) {
				http.Error(w, "active component maintenance lease required", 403)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"csrf": "synthetic-only"})
			return
		}
		if strings.Contains(r.URL.Path, "/local-config/capture/api/v1/") || strings.HasSuffix(r.URL.Path, "/protocols/evidence") {
			w.Header().Set("Content-Type", "application/json")
			owner := strings.Split(r.URL.Path, "/local-config/")[0]
			fixtureMu.Lock()
			if fixtureCaptures[owner] == nil {
				fixtureCaptures[owner] = &runobs.CaptureSession{SchemaVersion: runobs.CaptureSessionSchemaVersion, RunID: "synthetic-only", GNBID: "12347", Status: "running", Streams: []runobs.CaptureStream{{Name: "synthetic", OutputName: "synthetic.pcapng", CurrentFile: "synthetic.pcapng", Status: "running", Generation: 1}, {Name: "unrelated", OutputName: "unrelated.pcapng", CurrentFile: "unrelated.pcapng", Status: "running", Generation: 1}}}
			}
			capture := *fixtureCaptures[owner]
			capture.Streams = append([]runobs.CaptureStream(nil), capture.Streams...)
			fixtureMu.Unlock()
			switch {
			case strings.HasSuffix(r.URL.Path, "/delete-file"):
				if r.Method != "POST" || r.Header.Get("X-CSRF-Token") != "synthetic-only" {
					http.Error(w, "synthetic authorization required", 403)
					return
				}
				if err := r.ParseForm(); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				if r.FormValue("capture") != "synthetic_epoch000001_00001_20260830195518.pcapng" || r.FormValue("file_version") != strings.Repeat("b", 64) || r.FormValue("run_id") != capture.RunID || r.FormValue("gnb_id") != capture.GNBID || r.FormValue("stream") != "synthetic" {
					http.Error(w, "only the closed synthetic file may be removed", 409)
					return
				}
				fixtureMu.Lock()
				fixtureDeleted[owner] = true
				fixtureMu.Unlock()
				receipt := map[string]string{"recovery_id": "synthetic-receipt"}
				for k := range r.PostForm {
					receipt[k] = r.PostForm.Get(k)
				}
				json.NewEncoder(w).Encode(receipt)
			case strings.HasSuffix(r.URL.Path, "/start") || strings.HasSuffix(r.URL.Path, "/stop"):
				if r.Method != "POST" || r.Header.Get("X-CSRF-Token") != "synthetic-only" {
					http.Error(w, "synthetic authorization required", 403)
					return
				}
				if err := r.ParseForm(); err != nil {
					http.Error(w, err.Error(), 400)
					return
				}
				if r.FormValue("revision") != strconv.FormatUint(capture.Revision, 10) {
					http.Error(w, "synthetic revision changed", 409)
					return
				}
				if r.FormValue("run_id") != capture.RunID || r.FormValue("gnb_id") != capture.GNBID || (r.FormValue("scope") != "streams" && r.FormValue("scope") != "source") {
					http.Error(w, "explicit synthetic run/scope required", 409)
					return
				}
				for i := range capture.Streams {
					if r.FormValue("scope") == "source" || r.FormValue("stream") == capture.Streams[i].Name {
						if strings.HasSuffix(r.URL.Path, "/start") {
							capture.Streams[i].Status = "running"
							capture.Streams[i].Generation++
						} else {
							capture.Streams[i].Status = "stopped"
						}
					}
				}
				fixtureMu.Lock()
				capture.Revision++
				fixtureCaptures[owner] = &capture
				fixtureMu.Unlock()
				json.NewEncoder(w).Encode(capture)
			case strings.HasSuffix(r.URL.Path, "/sessions"):
				files := []map[string]any{
					{"stream": "synthetic", "name": "synthetic.pcapng", "bytes": 100, "modified_at": "2026-08-31T01:00:00Z", "growing": true, "deletable": false, "delete_blocked": "Active capture generation is protected", "file_version": strings.Repeat("a", 64)},
					{"stream": "synthetic", "name": "synthetic_epoch000001_00001_20260830195518.pcapng", "bytes": 1048576, "modified_at": "2026-08-30T23:00:00Z", "growing": false, "deletable": true, "file_version": strings.Repeat("b", 64)},
					{"stream": "unrelated", "name": "unrelated.pcapng", "bytes": 308, "modified_at": "2026-08-31T01:00:00Z", "growing": true, "deletable": false, "delete_blocked": "Active capture generation is protected"},
				}
				fixtureMu.Lock()
				if fixtureDeleted[owner] {
					files = append(files[:1], files[2:]...)
				}
				fixtureMu.Unlock()
				json.NewEncoder(w).Encode(map[string]any{"schema_version": runobs.TraceSchemaVersion, "active_session": capture, "policy": map[string]any{"enabled": true, "control_schema": runobs.CaptureControlSchemaVersion, "decode_max_packets": 2, "streams": []map[string]any{{"name": "synthetic", "interface": "fixture-only", "output_name": "synthetic.pcapng"}, {"name": "unrelated", "interface": "fixture-only", "output_name": "unrelated.pcapng"}}}, "sessions": []map[string]any{{"run_id": "synthetic-only", "gnb_id": "12347", "status": capture.Status, "started_at": "2026-08-30T22:00:00Z", "config_sha256": "synthetic-policy", "policy_matches": true, "streams": capture.Streams, "files": files}}})
			case strings.HasSuffix(r.URL.Path, "/protocols/evidence"):
				packets := []runobs.Packet{{ID: "synthetic/1", Frame: "1", Epoch: "1788036000.100", Source: "192.0.2.1:38412", Destination: "192.0.2.2:38412", Protocols: []string{"ngap"}, Summary: "SYNTHETIC NGSetupRequest", Bytes: "2", Evidence: "synthetic fixture, not AWS", DecodeStatus: "decoded", Identities: map[string][]string{"ngap.RAN_UE_NGAP_ID": {"16"}}, Fields: map[string][]string{"ngap.procedureCode": {"21"}}, Layers: json.RawMessage(`{"ngap":{"ngap.procedureCode":"21","ngap.procedureCode_raw":["0015",0,2,0,1]}}`), RawHex: "0015"}}
				second := packets[0]
				second.ID = "synthetic/2"
				second.Frame = "2"
				second.Epoch = "1788036001.100"
				second.Source, second.Destination = second.Destination, second.Source
				second.Summary = "SYNTHETIC NGSetupResponse"
				second.Identities = map[string][]string{"ngap.RAN_UE_NGAP_ID": {"32"}}
				packets = append(packets, second)
				parts := strings.Split(r.URL.Path, "/")
				component := parts[len(parts)-3]
				id := "synthetic-" + component
				var connection *connectionEvidence
				if cid := r.URL.Query().Get("connection_id"); cid != "" {
					for _, link := range s.cfg.ProtocolConnections {
						if link.ID == cid {
							connection = &connectionEvidence{ID: link.ID, GNB: link.GNB, Interface: link.Interface, Label: link.Label(), SHA256: link.Digest(), DisplayFilter: "frame.number > 0"}
						}
					}
				}
				if connection != nil && connection.Interface == "F1-C" {
					for i := range packets {
						packets[i].Protocols = []string{"sctp", "f1ap"}
						packets[i].Fields = map[string][]string{"f1ap.procedureCode": {"12"}, "nr-rrc.rrc_TransactionIdentifier": {"1"}}
						packets[i].Summary = "SYNTHETIC F1AP RRC transfer"
						packets[i].Layers = json.RawMessage(`{"f1ap":{"f1ap.procedureCode":"12","nr-rrc":{"nr-rrc.rrc_TransactionIdentifier":"1"}}}`)
					}
				}
				fixtureMu.Lock()
				fixturePackets[id] = packets
				fixtureMu.Unlock()
				json.NewEncoder(w).Encode(protocolSnapshot{ID: id, SHA256: strings.Repeat("0", 64), ExpiresAt: time.Now().Add(time.Minute), Component: component, Connection: connection, Trace: runobs.TraceResult{SchemaVersion: runobs.TraceSchemaVersion, RunID: "synthetic-only", GNBID: "12347", Stream: "synthetic", Capture: "synthetic.pcapng", PacketLimit: 2, Packets: packets, DecoderValidation: runobs.DecoderValidation{Status: "fixture-validated", Scope: "SYNTHETIC UI fixture, NOT actual decoder validation"}}})
			case strings.HasSuffix(r.URL.Path, "/decoders"):
				json.NewEncoder(w).Encode(map[string]any{"status": "SYNTHETIC probe only"})
			default:
				http.Error(w, "fixture does not implement capture controls", 403)
			}
			return
		}
		router.ServeHTTP(w, r)
	})}
	t.Cleanup(func() { server.Close() })
	go server.Serve(listener)
	t.Log("SYNTHETIC protocol fixture http://127.0.0.1:17093/gnb/12347/protocols")
	select {
	case <-done:
	case <-time.After(8 * time.Minute):
		t.Fatal("browser fixture timed out")
	}
}
