// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func streamFixture(t *testing.T) *Manager {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("Linux capture subprocess lifecycle")
	}
	cfg := localManagerConfig(t)
	cfg.Dissectors = nil // Synthetic subprocess files do not need a wire decoder.
	cfg.StopTimeout = 2 * time.Second
	cfg.Streams = []Stream{{Name: "f1-c", Interface: "fixture", CaptureFilter: "f1", OutputName: "f1-c.pcapng", SnapLength: 65535}, {Name: "ng-c", Interface: "fixture", CaptureFilter: "ng", OutputName: "ng-c.pcapng", SnapLength: 65535}, {Name: "fault", Interface: "fixture-exit", CaptureFilter: "fault", OutputName: "fault.pcapng", SnapLength: 65535}}
	// Synthetic text artifacts, not actual network capture. No packet privileges.
	script := `#!/bin/sh
out=''
iface=''
while [ "$#" -gt 0 ]; do
 case "$1" in
 -w) out="$2"; shift;;
 -i) iface="$2"; shift;;
 esac
 shift
done
exec 3>"$out"
trap 'printf "closed\n" >&3; exec 3>&-; exit 0' INT TERM
printf 'synthetic-capture\n' >&3
if [ "$iface" = fixture-exit ]; then echo 'fixture capture failure' >&2; exit 9; fi
while :; do sleep 0.02; done
`
	if err := os.WriteFile(cfg.DumpcapPath, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if s := m.Snapshot(); s != nil && s.EndedAt == nil {
			m.Stop("aborted")
		}
	})
	return m
}
func capturedStream(t *testing.T, s CaptureSession, name string) CaptureStream {
	t.Helper()
	for _, v := range s.Streams {
		if v.Name == name {
			return v
		}
	}
	t.Fatalf("missing stream %s", name)
	return CaptureStream{}
}
func awaitCapture(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !condition() {
		if time.Now().After(deadline) {
			t.Fatal("capture condition timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func readyCapture(t *testing.T, m *Manager, s CaptureSession, name string) string {
	t.Helper()
	entry := capturedStream(t, s, name)
	path := filepath.Join(m.cfg.ArtifactRoot, s.RunID, entry.OutputName)
	awaitCapture(t, func() bool { info, err := os.Stat(path); return err == nil && info.Size() > 0 })
	return path
}

func TestStreamControlIndependentEndpointsAndGeneration(t *testing.T) {
	cu, du := streamFixture(t), streamFixture(t)
	a, err := cu.StartStreams("run-1", "12347", []string{"f1-c"})
	if err != nil {
		t.Fatal(err)
	}
	first := readyCapture(t, cu, a, "f1-c")
	peer, err := du.StartStreams("run-1", "12347", []string{"f1-c"})
	if err != nil {
		t.Fatal(err)
	}
	readyCapture(t, du, peer, "f1-c")
	if capturedStream(t, a, "ng-c").Status != "idle" {
		t.Fatal("unselected stream started")
	}
	a, err = cu.StartStreams("run-1", "12347", []string{"ng-c"})
	if err != nil {
		t.Fatal(err)
	}
	readyCapture(t, cu, a, "ng-c")
	ngPID := capturedStream(t, a, "ng-c").PID
	stopped, err := cu.StopStreams("run-1", "12347", []string{"f1-c"})
	if err != nil {
		t.Fatal(err)
	}
	if capturedStream(t, stopped, "ng-c").PID != ngPID || capturedStream(t, stopped, "ng-c").Status != "running" {
		t.Fatal("stopping F1 disturbed NG")
	}
	if capturedStream(t, *du.Snapshot(), "f1-c").PID != capturedStream(t, peer, "f1-c").PID {
		t.Fatal("CU stop disturbed DU")
	}
	if capturedStream(t, stopped, "f1-c").Status != "stopped" || stopped.EndedAt != nil {
		t.Fatal("stream stop closed run")
	}
	digest, err := fileSHA256(first)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := cu.StartStreams("run-1", "12347", []string{"f1-c"})
	if err != nil {
		t.Fatal(err)
	}
	second := readyCapture(t, cu, restarted, "f1-c")
	if first == second || capturedStream(t, restarted, "f1-c").Generation != 2 {
		t.Fatal("re-enable reused capture output")
	}
	after, _ := fileSHA256(first)
	if after != digest {
		t.Fatal("re-enable changed prior evidence")
	}
	awaitCapture(t, func() bool { return captureGrowing(*cu.Snapshot(), "f1-c", filepath.Base(second)) })
	if captureGrowing(*cu.Snapshot(), "f1-c", filepath.Base(first)) || !captureGrowing(*cu.Snapshot(), "f1-c", filepath.Base(second)) {
		t.Fatal("generation growing status incorrect")
	}
	sessions, err := cu.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range sessions[0].Files {
		if file.Name == filepath.Base(first) && file.Growing {
			t.Fatal("closed generation marked growing")
		}
	}
	idle, err := cu.StopStreams("run-1", "12347", []string{"f1-c", "ng-c"})
	if err != nil {
		t.Fatal(err)
	}
	if idle.Status != "idle" || idle.EndedAt != nil || len(idle.Artifacts) != 3 {
		t.Fatalf("idle run: %+v", idle)
	}
	if _, err = cu.StartStreams("other", "12347", []string{"f1-c"}); err == nil {
		t.Fatal("replaced open run")
	}
	if _, err = cu.CloseRun("run-1", "12347", "aborted"); err != nil {
		t.Fatal(err)
	}
	if _, err = cu.StartStreams("run-1", "12347", []string{"f1-c"}); err == nil {
		t.Fatal("reused closed directory")
	}
	if _, err = cu.StartStreams("run-2", "12347", []string{"f1-c"}); err != nil {
		t.Fatal(err)
	}
	if _, err = cu.CloseRun("run-1", "12347", "aborted"); err == nil {
		t.Fatal("stale stop affected new run")
	}
}

func TestStreamControlRejectsInvalidScopeBeforeMutation(t *testing.T) {
	cfg := localManagerConfig(t)
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, names := range [][]string{nil, {"unknown"}, {"nfapi", "nfapi"}} {
		if _, err = m.StartStreams("run-1", "12347", names); err == nil {
			t.Fatalf("accepted %v", names)
		}
	}
	if m.Snapshot() != nil {
		t.Fatal("invalid selection created session")
	}
	cases := []struct {
		action, body, query, gnb string
		code                     int
	}{
		{"start", "run_id=r&gnb_id=12347", "", "", 400},
		{"start", "scope=streams&run_id=r&gnb_id=12347", "", "", 400},
		{"start", "scope=source&stream=nfapi&run_id=r&gnb_id=12347", "", "", 400},
		{"start", "scope=streams&stream=nfapi&run_id=r&run_id=other&gnb_id=12347", "", "", 400},
		{"start", "scope=streams&stream=nfapi&run_id=r&gnb_id=12347", "scope=source", "", 400},
		{"start", "scope=streams&stream=nfapi&run_id=r&gnb_id=12347&capture_filter=tcp", "", "", 400},
		{"start", "scope=streams&stream=nfapi&run_id=r&gnb_id=12347", "", "other", 403},
		{"stop", "scope=streams&stream=nfapi&run_id=r&gnb_id=12347&status=passed", "", "", 409},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("POST", "http://owner/api/v1/"+tc.action+"?"+tc.query, strings.NewReader(tc.body+"&revision=0"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-MMT-Capture-GNB", tc.gnb)
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://owner/api/v1/start", nil))
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
	if m.Snapshot() != nil {
		t.Fatal("invalid HTTP request created session")
	}
}

func TestStreamExitPersistsFailureAndKeepsOtherStreams(t *testing.T) {
	m := streamFixture(t)
	s, err := m.StartStreams("run", "12347", []string{"ng-c"})
	if err != nil {
		t.Fatal(err)
	}
	readyCapture(t, m, s, "ng-c")
	pid := capturedStream(t, s, "ng-c").PID
	_, err = m.StartStreams("run", "12347", []string{"fault"})
	if err != nil {
		t.Fatal(err)
	}
	awaitCapture(t, func() bool { return capturedStream(t, *m.Snapshot(), "fault").Status == "exited" })
	s = *m.Snapshot()
	if s.Status != "degraded" || capturedStream(t, s, "ng-c").PID != pid {
		t.Fatal("failure disturbed unrelated stream")
	}
	raw, err := os.ReadFile(filepath.Join(m.cfg.ArtifactRoot, "run", "capture-session.json"))
	if err != nil {
		t.Fatal(err)
	}
	var stored CaptureSession
	if err = json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	if capturedStream(t, stored, "fault").Status != "exited" || !strings.Contains(capturedStream(t, stored, "fault").Error, "fixture capture failure") {
		t.Fatalf("failure not persisted: %s", raw)
	}
}

func TestStreamControlBusyAndOwnerGuards(t *testing.T) {
	m := streamFixture(t)
	s, err := m.StartStreams("run", "12347", []string{"f1-c"})
	if err != nil {
		t.Fatal(err)
	}
	readyCapture(t, m, s, "f1-c")
	stale := s.Revision
	_, err = m.StartStreams("run", "12347", []string{"ng-c"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.stopSelection("run", "12347", "aborted", []string{"f1-c"}, false, &stale); err == nil || !strings.Contains(err.Error(), "revision changed") {
		t.Fatal("stale stream control accepted")
	}
	for _, tc := range []struct{ run, gnb string }{{"run", "other"}, {"stale", "12347"}} {
		if _, err = m.StopStreams(tc.run, tc.gnb, []string{"f1-c"}); err == nil {
			t.Fatal("wrong owner/run accepted")
		}
	}
	m.controlMu.Lock()
	_, err = m.StartStreams("run", "12347", []string{"ng-c"})
	m.controlMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatal("overlapping lifecycle accepted")
	}
	if capturedStream(t, *m.Snapshot(), "f1-c").PID != capturedStream(t, s, "f1-c").PID {
		t.Fatal("rejected control changed PID")
	}
}

func TestCaptureGenerationAndInterruptedState(t *testing.T) {
	cfg := localManagerConfig(t)
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(cfg.ArtifactRoot, "old")
	if err = os.Mkdir(dir, 0750); err != nil {
		t.Fatal(err)
	}
	s := CaptureSession{SchemaVersion: CaptureSessionSchemaVersion, RunID: "old", GNBID: "12347", Status: "running", CaptureConfigSHA256: m.configDigest, Streams: []CaptureStream{{Name: "nfapi", OutputName: "nfapi_epoch000002.pcapng", CurrentFile: "nfapi_epoch000002_00001.pcapng", Status: "running", PID: 999}}}
	if !captureGrowing(s, "nfapi", "nfapi_epoch000002_00001.pcapng") || captureGrowing(s, "nfapi", "nfapi_epoch000001_00001.pcapng") {
		t.Fatal("generation isolation failed")
	}
	if err = writeSession(dir, s, m.cfg.metadataFileMode()); err != nil {
		t.Fatal(err)
	}
	got, err := m.readSession("old")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "interrupted" || got.Streams[0].PID != 0 || got.Streams[0].Status != "interrupted" {
		t.Fatalf("stale live status: %+v", got)
	}
	if captureGrowing(got, "nfapi", "nfapi_epoch000002_00001.pcapng") {
		t.Fatal("interrupted file marked live")
	}
}

func TestCaptureManifestFailureDoesNotStartNewStream(t *testing.T) {
	m := streamFixture(t)
	s, err := m.StartStreams("run", "12347", []string{"ng-c"})
	if err != nil {
		t.Fatal(err)
	}
	readyCapture(t, m, s, "ng-c")
	pid := capturedStream(t, s, "ng-c").PID
	// A filesystem publication failure must be returned, not reported successful.
	temporary := filepath.Join(m.cfg.ArtifactRoot, "run", ".capture-session.json.tmp")
	if err = os.Mkdir(temporary, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = m.StartStreams("run", "12347", []string{"f1-c"})
	if err == nil {
		t.Fatal("manifest failure hidden")
	}
	current := *m.Snapshot()
	if capturedStream(t, current, "f1-c").PID != 0 || capturedStream(t, current, "ng-c").PID != pid {
		t.Fatal("persistence failure changed unrelated capture")
	}
	if err = os.Remove(temporary); err != nil {
		t.Fatal(err)
	} // Own empty test directory only.
}
