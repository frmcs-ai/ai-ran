// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func deletionFixture(t *testing.T) (*Manager, DeleteFileRequest) {
	t.Helper()
	m, err := NewManager(context.Background(), localManagerConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	createRecordedRun(t, m, "retained", "12347", []byte("synthetic evidence, not captured network data"))
	sessions, err := m.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	f := sessions[0].Files[0]
	return m, DeleteFileRequest{"retained", "12347", f.Stream, f.Name, f.Version}
}
func TestDeleteFileRecoverableAndScoped(t *testing.T) {
	m, q := deletionFixture(t)
	createRecordedRun(t, m, "other", "12347", []byte("other recording"))
	before, err := os.ReadFile(filepath.Join(m.cfg.ArtifactRoot, q.RunID, q.Capture))
	if err != nil {
		t.Fatal(err)
	}
	result, err := m.DeleteFile(q)
	if err != nil {
		t.Fatal(err)
	}
	if result.RecoveryID == "" || result.SHA256 == "" || result.Bytes != int64(len(before)) {
		t.Fatalf("bad receipt: %+v", result)
	}
	dir := filepath.Join(m.cfg.ArtifactRoot, q.RunID, ".deleted", result.RecoveryID)
	recovered, err := os.ReadFile(filepath.Join(dir, q.Capture))
	if err != nil || string(recovered) != string(before) {
		t.Fatal("recovery did not preserve evidence", err)
	}
	var receipt DeleteFileResult
	raw, err := os.ReadFile(filepath.Join(dir, "receipt.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &receipt); err != nil || receipt.SHA256 != result.SHA256 {
		t.Fatal("recovery metadata missing", err)
	}
	sessions, err := m.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range sessions {
		if s.RunID == q.RunID && len(s.Files) != 0 {
			t.Fatal("deleted file still visible")
		}
		if s.RunID == "other" && len(s.Files) != 1 {
			t.Fatal("other recording affected")
		}
	}
	if _, err = m.DeleteFile(q); err == nil {
		t.Fatal("repeat deletion accepted")
	}
	if _, err = m.capturePath(q.RunID, m.cfg.Streams[0], q.Capture); err == nil {
		t.Fatal("deleted file still downloadable")
	}
}

func TestDeleteFileNeverFallsBackWhenWorkerUnavailable(t *testing.T) {
	m, q := deletionFixture(t)
	m.cfg.CaptureWorkerSocket = "/missing/capture-worker.sock"
	if _, err := m.DeleteFile(q); err == nil || !strings.Contains(err.Error(), "no local fallback") {
		t.Fatal("worker failure did not fail closed", err)
	}
	if _, err := os.Stat(filepath.Join(m.cfg.ArtifactRoot, q.RunID, q.Capture)); err != nil {
		t.Fatal("local deletion occurred", err)
	}
}
func TestHistoricalDeletionDoesNotRequireDecoderPolicyMatch(t *testing.T) {
	m, q := deletionFixture(t)
	closed, err := m.readSession(q.RunID)
	if err != nil {
		t.Fatal(err)
	}
	closed.EndedAt = &closed.StartedAt
	if err = writeSession(filepath.Join(m.cfg.ArtifactRoot, q.RunID), closed, m.cfg.metadataFileMode()); err != nil {
		t.Fatal(err)
	}
	m.configDigest = strings.Repeat("0", 64)
	views, err := m.Sessions()
	if err != nil {
		t.Fatal(err)
	}
	if views[0].PolicyMatches || !views[0].Files[0].Deletable {
		t.Fatal("decode policy incorrectly controls storage deletion")
	}
	if _, err = m.DeleteFile(q); err != nil {
		t.Fatal(err)
	}
	s := CaptureSession{Status: "running", CaptureConfigSHA256: "old"}
	if storageDeleteBlock(s, "nfapi", "nfapi.pcapng", "new") == "" {
		t.Fatal("open policy mismatch allowed")
	}
}
func TestDeleteFileRejectsStaleUnsafeAndForeignRequests(t *testing.T) {
	for _, name := range []string{"stale", "foreign", "traversal", "wrong-stream", "busy", "symlink", "trash-symlink", "interrupted"} {
		t.Run(name, func(t *testing.T) {
			m, q := deletionFixture(t)
			p := filepath.Join(m.cfg.ArtifactRoot, q.RunID, q.Capture)
			switch name {
			case "stale":
				q.Version = strings.Repeat("0", 64)
			case "foreign":
				q.GNBID = "another"
			case "traversal":
				q.Capture = "../" + q.Capture
			case "wrong-stream":
				q.Stream = "missing"
			case "busy":
				m.controlMu.Lock()
				defer m.controlMu.Unlock()
			case "symlink":
				target := filepath.Join(t.TempDir(), "evidence")
				if err := os.WriteFile(target, []byte("protected"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(p); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, p); err != nil {
					t.Skip("symlink privilege unavailable")
				}
			case "trash-symlink":
				if err := os.Symlink(t.TempDir(), filepath.Join(m.cfg.ArtifactRoot, q.RunID, ".deleted")); err != nil {
					t.Skip("symlink privilege unavailable")
				}
			case "interrupted":
				s, err := m.readSession(q.RunID)
				if err != nil {
					t.Fatal(err)
				}
				s.Status = "running"
				if err = writeSession(filepath.Dir(p), s, m.cfg.metadataFileMode()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := m.DeleteFile(q); err == nil {
				t.Fatalf("accepted %s", name)
			}
			if _, err := os.Lstat(p); err != nil {
				t.Fatal("rejected operation removed source", err)
			}
		})
	}
}
func TestDeleteFileHTTPStrictBodyAndGNBScope(t *testing.T) {
	m, q := deletionFixture(t)
	body := url.Values{"run_id": {q.RunID}, "gnb_id": {q.GNBID}, "stream": {q.Stream}, "capture": {q.Capture}, "file_version": {q.Version}}
	for _, tc := range []struct {
		method, path, body, scope string
		code                      int
	}{
		{"GET", "/api/v1/delete-file", "", "", 405},
		{"POST", "/api/v1/delete-file?run_id=retained", body.Encode(), "", 400},
		{"POST", "/api/v1/delete-file", body.Encode() + "&capture=other", "", 400},
		{"POST", "/api/v1/delete-file", body.Encode(), "another", 403},
		{"POST", "/api/v1/delete-file", body.Encode(), q.GNBID, 200},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-MMT-Capture-GNB", tc.scope)
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("got %d want %d: %s", w.Code, tc.code, w.Body.String())
		}
	}
}
func TestDeleteFileActiveGenerationAndIndependentStreams(t *testing.T) {
	m := streamFixture(t)
	session, err := m.StartStreams("active", "12347", []string{"f1-c", "ng-c"})
	if err != nil {
		t.Fatal(err)
	}
	first := readyCapture(t, m, session, "f1-c")
	readyCapture(t, m, session, "ng-c")
	info, err := os.Stat(first)
	if err != nil {
		t.Fatal(err)
	}
	q := DeleteFileRequest{session.RunID, session.GNBID, "f1-c", filepath.Base(first), fileVersion(info)}
	if _, err = m.DeleteFile(q); err == nil {
		t.Fatal("deleted active file")
	}
	if _, err = m.StopStreams(session.RunID, session.GNBID, []string{"f1-c"}); err != nil {
		t.Fatal(err)
	}
	info, _ = os.Stat(first)
	q.Version = fileVersion(info)
	if _, err = m.StartStreams(session.RunID, session.GNBID, []string{"f1-c"}); err != nil {
		t.Fatal(err)
	}
	prior := m.Snapshot()
	if _, err = m.DeleteFile(q); err != nil {
		t.Fatal("closed generation deletion blocked", err)
	}
	after := m.Snapshot()
	for _, name := range []string{"f1-c", "ng-c"} {
		if capturedStream(t, *prior, name).PID != capturedStream(t, *after, name).PID {
			t.Fatal("deletion changed a running process")
		}
	}
	for _, a := range after.Artifacts {
		if a.Path == first {
			t.Fatal("deleted evidence left in active manifest")
		}
	}
}
