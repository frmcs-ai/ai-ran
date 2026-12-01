// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestWorkerNeverFallsBackToLocalCapture(t *testing.T) {
	cfg := localManagerConfig(t)
	cfg.CaptureWorkerSocket = "/missing/worker.sock"
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.Start("capture-1", "12347"); err == nil || !strings.Contains(err.Error(), "no local fallback") {
		t.Fatalf("unexpected start: %v", err)
	}
	if _, err = os.Stat(filepath.Join(cfg.ArtifactRoot, "capture-1")); !os.IsNotExist(err) {
		t.Fatalf("local capture directory created: %v", err)
	}
	if snapshot := m.Snapshot(); snapshot.Status != "unavailable" {
		t.Fatalf("missing worker must not look healthy: %+v", snapshot)
	}
}

func TestWorkerRejectsPolicyMismatchAndDecodeRoutes(t *testing.T) {
	cfg := localManagerConfig(t)
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	m.workerOwner = true
	handler := m.workerHandler()
	for _, tc := range []struct {
		path, method, digest string
		code                 int
	}{
		{"/status", "GET", "wrong", 409}, {"/status", "GET", m.configDigest, 200},
		{"/api/v1/trace", "GET", m.configDigest, 404}, {"/decode", "POST", m.configDigest, 404},
		{"/start", "GET", m.configDigest, 404},
	} {
		req := httptest.NewRequest(tc.method, "http://worker"+tc.path, nil)
		req.Header.Set(workerPolicyHeader, tc.digest)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != tc.code {
			t.Fatalf("%s status=%d body=%s", tc.path, response.Code, response.Body.String())
		}
	}
}

func TestWorkerUnixLifecycleAndPolicyPin(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux worker deployment")
	}
	cfg := localManagerConfig(t)
	// Short socket name avoids platform Unix sockaddr limits in the Go temp tree.
	socketDir, err := os.MkdirTemp("", "capture-worker-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(socketDir)
	cfg.CaptureWorkerSocket = filepath.Join(socketDir, "capture.sock")
	cfg.StopTimeout = time.Second
	extra := cfg.Streams[0]
	extra.Name, extra.OutputName = "extra", "extra.pcapng"
	cfg.Streams = append(cfg.Streams, extra)
	// Only this test fixture executes a shell; production requests cannot supply one.
	if err = os.WriteFile(cfg.DumpcapPath, []byte("#!/bin/sh\ntrap 'exit 0' INT TERM\nwhile :; do sleep 0.1; done\n"), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- ServeCaptureWorker(ctx, cfg) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err = os.Stat(cfg.CaptureWorkerSocket); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("worker socket did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	client, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	session, err := client.StartStreams("run-1", "12347", []string{"nfapi"})
	if err != nil {
		t.Fatal(err)
	}
	if session.Status != "running" {
		t.Fatalf("start: %+v", session)
	}
	if capturedStream(t, session, "extra").Status != "idle" {
		t.Fatal("worker widened selected streams")
	}
	session, err = client.StartStreams("run-1", "12347", []string{"extra"})
	if err != nil {
		t.Fatal(err)
	}
	extraPID := capturedStream(t, session, "extra").PID
	stale := session.Revision
	session, err = client.StopStreams("run-1", "12347", []string{"nfapi"})
	if err != nil {
		t.Fatal(err)
	}
	if capturedStream(t, session, "extra").PID != extraPID || capturedStream(t, session, "extra").Status != "running" {
		t.Fatal("worker stopped unrelated stream")
	}
	// Deletion must reach the configured worker; it never falls back to the NF.
	file := capturedStream(t, session, "nfapi").OutputName
	filename := filepath.Join(cfg.ArtifactRoot, session.RunID, file)
	if err = os.WriteFile(filename, []byte("synthetic closed generation"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filename)
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := client.DeleteFile(DeleteFileRequest{session.RunID, session.GNBID, "nfapi", file, fileVersion(info)})
	if err != nil || deleted.RecoveryID == "" {
		t.Fatal("worker deletion failed", err)
	}
	if capturedStream(t, *client.Snapshot(), "extra").PID != extraPID {
		t.Fatal("deletion stopped another stream")
	}
	if _, err = client.stopSelection("run-1", "12347", "aborted", []string{"extra"}, false, &stale); err == nil || !strings.Contains(err.Error(), "revision changed") {
		t.Fatal("worker accepted stale revision")
	}
	wrong := cfg
	wrong.RotationFiles++
	other, err := NewManager(context.Background(), wrong)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = other.Start("run-2", "12347"); err == nil || !strings.Contains(err.Error(), "policy mismatch") {
		t.Fatalf("policy mismatch accepted: %v", err)
	}
	if _, err = client.stopForGNB("aborted", "another-gnb"); err == nil {
		t.Fatal("cross-gNB stop accepted")
	}
	if _, err = client.Stop("aborted"); err != nil {
		t.Fatal(err)
	}
	if snapshot := client.Snapshot(); snapshot.Status != "aborted" || snapshot.EndedAt == nil {
		t.Fatalf("snapshot: %+v", snapshot)
	}
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not stop")
	}
}

func TestWorkerSocketPolicyValidation(t *testing.T) {
	for _, socket := range []string{"relative.sock", "/run/../tmp/socket", "/run/bad\nsocket"} {
		cfg := validCaptureConfig()
		cfg.CaptureWorkerSocket = socket
		if cfg.Validate() == nil {
			t.Fatalf("accepted %q", socket)
		}
	}
	cfg := CaptureConfig{SchemaVersion: CaptureSchemaVersion, CaptureWorkerSocket: "/run/worker/socket"}
	if cfg.Validate() == nil {
		t.Fatal("disabled capture retained worker policy")
	}
}
