// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

const workerPolicyHeader = "X-MMT-Capture-Policy"

func (m *Manager) useWorker() bool { return m.cfg.CaptureWorkerSocket != "" && !m.workerOwner }

// No TCP, proxy environment, arbitrary executable, interface, BPF, or output
// path is accepted from a client. Both processes pin the identical local policy.
func (m *Manager) workerRequest(action, run, gnb, status, scope string, streams []string, revision *uint64) (*CaptureSession, error) {
	body := url.Values{"run_id": {run}, "gnb_id": {gnb}, "scope": {scope}}
	if revision != nil {
		body.Set("revision", strconv.FormatUint(*revision, 10))
	}
	if action == "stop" {
		body.Set("status", status)
	}
	for _, stream := range streams {
		body.Add("stream", stream)
	}
	raw, err := m.workerExchange(action, body)
	if err != nil {
		return nil, err
	}
	var result *CaptureSession
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, fmt.Errorf("capture worker response: %w", err)
	}
	if result != nil && result.CaptureConfigSHA256 != m.configDigest {
		return nil, errors.New("capture worker returned a different capture policy")
	}
	return result, nil
}

func (m *Manager) workerExchange(action string, body url.Values) ([]byte, error) {
	ctx, cancel := context.WithTimeout(m.ctx, 2*m.cfg.StopTimeout)
	defer cancel()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", m.cfg.CaptureWorkerSocket)
	}}
	defer transport.CloseIdleConnections()
	method := http.MethodPost
	if action == "status" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://capture-worker/"+action, strings.NewReader(body.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set(workerPolicyHeader, m.configDigest)
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("worker redirects forbidden") }}
	response, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("capture worker unavailable (no local fallback): %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, m.cfg.DecodeMaxBytes+1))
	if err != nil || int64(len(raw)) > m.cfg.DecodeMaxBytes {
		return nil, errors.New("capture worker response exceeds bounds or is incomplete")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("capture worker: HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

// WorkerHandler exposes only capture lifecycle, never decoding or configuration.
// The socket directory and policy must be provisioned by the host installation.
// Serialize lifecycle operations to avoid overlapping start/stop mutations.
func (m *Manager) workerHandler() http.Handler {
	var lifecycle sync.Mutex
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(workerPolicyHeader) != m.configDigest {
			http.Error(w, "capture policy mismatch", 409)
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/status" {
			writeCaptureJSON(w, m.Snapshot())
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/delete-file" {
			m.handleDeleteFile(w, r)
			return
		}
		if r.Method != http.MethodPost || (r.URL.Path != "/start" && r.URL.Path != "/stop") {
			http.NotFound(w, r)
			return
		}
		if !lifecycle.TryLock() {
			http.Error(w, "capture lifecycle busy", 409)
			return
		}
		defer lifecycle.Unlock()
		r.Body = http.MaxBytesReader(w, r.Body, m.cfg.ControlMaxBodyBytes)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "invalid bounded request", 400)
			return
		}
		for key := range r.Form {
			if key != "run_id" && key != "gnb_id" && key != "status" && key != "scope" && key != "stream" && key != "revision" {
				http.Error(w, "unknown capture argument", 400)
				return
			}
		}
		command, err := parseCaptureControl(r, strings.TrimPrefix(r.URL.Path, "/"))
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		result, err := m.applyCaptureControl(command)
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		writeCaptureJSON(w, result)
	})
}

// ServeCaptureWorker runs as a dedicated non-root service with capture-only
// capabilities. NFs retain NoNewPrivileges and no ambient capabilities. Decode
// stays inside the unprivileged NF; the worker has no tshark or shell endpoint.
func ServeCaptureWorker(ctx context.Context, cfg CaptureConfig) error {
	if !cfg.Enabled || cfg.CaptureWorkerSocket == "" {
		return errors.New("capture worker requires enabled policy and explicit socket")
	}
	// Do not kill dumpcap before its buffers are flushed on service shutdown.
	processCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, err := NewManager(processCtx, cfg)
	if err != nil {
		return err
	}
	m.workerOwner = true
	parent, err := os.Lstat(filepath.Dir(cfg.CaptureWorkerSocket))
	if err != nil || !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 || parent.Mode().Perm()&captureWorkerParentForbiddenMode != 0 {
		return errors.New("worker socket parent must be pre-provisioned, not group-writable, and inaccessible to other users")
	}
	// Never remove a pre-existing socket: another worker may own it.
	listener, err := net.Listen("unix", cfg.CaptureWorkerSocket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = os.Chmod(cfg.CaptureWorkerSocket, captureWorkerSocketMode); err != nil {
		return err
	}
	server := &http.Server{Handler: m.workerHandler(), ReadHeaderTimeout: cfg.StopTimeout, ReadTimeout: cfg.StopTimeout, WriteTimeout: 2 * cfg.StopTimeout, IdleTimeout: cfg.StopTimeout, MaxHeaderBytes: int(cfg.ControlMaxBodyBytes)}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	select {
	case err = <-finished:
	case <-ctx.Done():
	}
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 2*cfg.StopTimeout)
	defer shutdownCancel()
	shutdownErr := server.Shutdown(shutdownCtx)
	if shutdownErr != nil {
		_ = server.Close()
	}
	if snapshot := m.Snapshot(); snapshot != nil && snapshot.EndedAt == nil {
		_, stopErr := m.Stop("aborted")
		shutdownErr = errors.Join(shutdownErr, stopErr)
	}
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, shutdownErr)
}
