package configconsole

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/logger"
)

func storageManager(t *testing.T) (*Manager, LeaseGrant, logger.Logger, *logger.Ring, *logger.FileSink) {
	t.Helper()
	m, grant, _ := newLoggingManager(t)
	ring, _ := logger.NewRing(10)
	l, sink, err := logger.NewWithFile(logger.Config{Service: "test", Level: "INFO", Format: "json", Out: io.Discard, ExtraHandlers: []slog.Handler{ring.Handler()}, FileLog: logger.FileLogConfig{Path: filepath.Join(t.TempDir(), "source.log"), MaxBytes: 1048576, MaxBackups: 2}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sink.Close() })
	if err = m.AttachLogStorage(ring, sink); err != nil {
		t.Fatal(err)
	}
	return m, grant, l, ring, sink
}
func storageRequest(t *testing.T, m *Manager, action string) LogStorageRequest {
	t.Helper()
	s, err := m.LogStorageSnapshot("", 100)
	if err != nil {
		t.Fatal(err)
	}
	r := LogStorageRequest{Instance: s.Instance, Process: s.Process, Revision: s.Revision, Through: s.Through, Action: action, Reason: "synthetic test", Confirm: true}
	if action == "archive-current" {
		r.File = s.Files.Active.Name
		r.Version = s.Files.Active.Version
	}
	return r
}
func TestStorageClearIsScopedAuditedAndDoesNotChangePolicy(t *testing.T) {
	m, grant, l, ring, sink := storageManager(t)
	l.Infof("before")
	req := storageRequest(t, m, "clear-buffer")
	l.Infof("after preview")
	before, _ := os.ReadFile(m.configPath)
	disk, _ := os.ReadFile(sink.Path())
	policy, _ := m.LogSnapshot()
	result, err := m.ApplyLogStorage(grant.Token, grant.CSRF, req)
	if err != nil {
		t.Fatal(err)
	}
	if result["cleared"] != 1 || len(ring.Tail(10, time.Time{})) != 1 {
		t.Fatal(result, ring.Stats())
	}
	after, _ := os.ReadFile(m.configPath)
	newDisk, _ := os.ReadFile(sink.Path())
	if !bytes.Equal(before, after) || !bytes.Equal(disk, newDisk) {
		t.Fatal("buffer clear changed files")
	}
	now, _ := m.LogSnapshot()
	if now.Revision != policy.Revision || now.Audit[0].Mode != "storage-clear-buffer" || now.Audit[0].Status != "completed" {
		t.Fatal(now)
	}
	if _, err = m.ApplyLogStorage(grant.Token, grant.CSRF, req); err == nil {
		t.Fatal("stale clear replayed")
	}
}
func TestStorageMutationRequiresLeaseCSRFAndConfirmation(t *testing.T) {
	m, grant, l, ring, _ := storageManager(t)
	l.Infof("protected")
	base := storageRequest(t, m, "clear-buffer")
	tests := []struct {
		name, token, csrf string
		change            func(*LogStorageRequest)
		status            int
	}{
		{"unauthorized", "", "", nil, 403}, {"csrf", grant.Token, "wrong", nil, 403},
		{"instance", grant.Token, grant.CSRF, func(r *LogStorageRequest) { r.Instance = "another-nf" }, 409},
		{"process", grant.Token, grant.CSRF, func(r *LogStorageRequest) { r.Process = "old-process" }, 409},
		{"confirm", grant.Token, grant.CSRF, func(r *LogStorageRequest) { r.Confirm = false }, 409},
		{"reason", grant.Token, grant.CSRF, func(r *LogStorageRequest) { r.Reason = "" }, 409},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := base
			if tc.change != nil {
				tc.change(&req)
			}
			b, _ := json.Marshal(req)
			r := httptest.NewRequest("POST", "/log-storage/apply", bytes.NewReader(b))
			r.AddCookie(&http.Cookie{Name: leaseCookieName, Value: tc.token})
			r.Header.Set("X-CSRF-Token", tc.csrf)
			w := httptest.NewRecorder()
			m.Handler().ServeHTTP(w, r)
			if w.Code != tc.status || ring.Stats().Entries != 1 {
				t.Fatal(w.Code, w.Body.String(), ring.Stats())
			}
		})
	}
}
func TestStorageArchiveDeleteAndAuditFailure(t *testing.T) {
	m, grant, l, ring, sink := storageManager(t)
	l.Infof("evidence")
	req := storageRequest(t, m, "archive-current")
	result, err := m.ApplyLogStorage(grant.Token, grant.CSRF, req)
	if err != nil || ring.Stats().Entries != 0 {
		t.Fatal(result, err)
	}
	s, _ := m.LogStorageSnapshot("", 100)
	req = storageRequest(t, m, "delete-file")
	for _, f := range s.Files.Files {
		if !f.Active {
			req.File = f.Name
			req.Version = f.Version
		}
	}
	result, err = m.ApplyLogStorage(grant.Token, grant.CSRF, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(result["receipt"].(string), "content.log")); err != nil {
		t.Fatal(err)
	}
	l.Infof("keep when audit fails")
	m.logging.auditDir = filepath.Join(sink.Path(), "invalid-child")
	req = storageRequest(t, m, "clear-buffer")
	if _, err = m.ApplyLogStorage(grant.Token, grant.CSRF, req); err == nil || ring.Stats().Entries != 1 {
		t.Fatal("audit failure did not protect records", err)
	}
}
