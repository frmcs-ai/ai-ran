// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package configconsole

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/logger"
)

// Local operational contract: docs/log-storage.md. No protocol/config changes.
type logStorage struct {
	ring     *logger.Ring
	sink     *logger.FileSink
	revision uint64
}
type LogStorageRequest struct {
	Instance string `json:"instance"`
	Process  string `json:"process"`
	Revision uint64 `json:"revision"`
	Through  uint64 `json:"through"`
	Action   string `json:"action"`
	File     string `json:"file"`
	Version  string `json:"version"`
	Reason   string `json:"reason"`
	Confirm  bool   `json:"confirm"`
}
type LogStorageSnapshot struct {
	Instance    string             `json:"instance"`
	Role        string             `json:"role"`
	Process     string             `json:"process"`
	Revision    uint64             `json:"revision"`
	Through     uint64             `json:"through"`
	Entries     int                `json:"entries"`
	FileEnabled bool               `json:"file_enabled"`
	Files       logger.LogFilePage `json:"files"`
	Audit       []LogAudit         `json:"audit"`
}

// AttachLogStorage binds only the component's actual writer and ring, never a
// user-selected filesystem path. Nil manager means maintenance is disabled.
func (m *Manager) AttachLogStorage(ring *logger.Ring, sink *logger.FileSink) error {
	if m == nil || m.policy.LogControl == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logging == nil || m.logStorage != nil || ring == nil {
		return errors.New("log storage requires one attached source logger")
	}
	m.logStorage = &logStorage{ring: ring, sink: sink}
	return nil
}
func (m *Manager) LogStorageSnapshot(after string, limit int) (LogStorageSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if limit < 1 || m.policy.LogControl == nil || limit > m.policy.LogControl.FilePageMaxEntries {
		return LogStorageSnapshot{}, errors.New("file page limit exceeds configured file_page_max_entries")
	}
	if m.logStorage == nil || m.logging == nil {
		return LogStorageSnapshot{}, errors.New("source log storage unavailable")
	}
	c := m.logStorage
	files := logger.LogFilePage{Files: []logger.StoredLog{}}
	if c.sink != nil {
		var err error
		files, err = c.sink.LogFiles(after, limit)
		if err != nil {
			return LogStorageSnapshot{}, err
		}
	}
	return LogStorageSnapshot{Instance: m.instance, Role: m.role, Process: m.logging.process, Revision: c.revision, Through: c.ring.Watermark(), Entries: c.ring.Stats().Entries, Files: files, FileEnabled: c.sink != nil}, nil
}
func (m *Manager) ApplyLogStorage(token, csrf string, req LogStorageRequest) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	lease, err := m.currentLeaseLocked(token, csrf)
	if err != nil {
		return nil, err
	}
	c := m.logStorage
	if c == nil || m.logging == nil {
		return nil, errors.New("source log storage unavailable")
	}
	if !req.Confirm || req.Instance != m.instance || req.Process != m.logging.process || req.Revision != c.revision {
		return nil, errors.New("explicit confirmation and current source instance/process/revision required")
	}
	if strings.TrimSpace(req.Reason) == "" || len(req.Reason) > m.policy.ReasonMaxBytes {
		return nil, errors.New("reason is empty or exceeds configured reason_max_bytes")
	}
	if req.Through > c.ring.Watermark() {
		return nil, errors.New("invalid live buffer watermark")
	}
	if req.Action != "clear-buffer" && req.Action != "archive-current" && req.Action != "delete-file" && req.Action != "purge-file" {
		return nil, errors.New("unknown log storage action")
	}
	if req.Action == "clear-buffer" && (req.File != "" || req.Version != "") {
		return nil, errors.New("buffer clearing cannot target files")
	}
	if req.Action == "archive-current" && req.File != filepath.Base(c.sink.Path()) {
		return nil, errors.New("exact active filename required")
	}
	audit, err := m.newLogAudit(lease.Operator, req.Reason, "storage-"+req.Action, m.loggingPolicies(), time.Time{})
	if err != nil {
		return nil, err
	}
	audit.File = req.File
	if err = m.writeLogAudit(audit); err != nil {
		return nil, errors.New("audit unavailable; logs unchanged")
	}
	result := map[string]any{"action": req.Action, "instance": m.instance}
	switch req.Action {
	case "clear-buffer":
		result["cleared"] = c.ring.ClearThrough(req.Through)
	case "archive-current":
		audit.Receipt, err = c.sink.ArchiveCurrent(req.Version)
		if err == nil {
			result["cleared"] = c.ring.ClearThrough(req.Through)
		}
	case "delete-file":
		audit.Receipt, err = c.sink.DeleteLog(req.File, req.Version)
	case "purge-file":
		// Permanent: the audit record carries the only description of what
		// was removed.
		audit.Receipt, err = c.sink.PurgeLog(req.File, req.Version)
	}
	// Any attempted operation invalidates stale dialogs, including ambiguous I/O
	// failures. Audit receipts survive application-buffer/file operations.
	c.revision++
	result["revision"] = c.revision
	result["receipt"] = audit.Receipt
	audit.Status = "completed"
	if err != nil {
		audit.Status = "failed"
		audit.Error = err.Error()
	}
	if auditErr := m.writeLogAudit(audit); auditErr != nil {
		return nil, errors.Join(err, errors.New("operation attempted but final audit write failed; refresh actual state before retry"), auditErr)
	}
	return result, err
}

//go:embed log_storage.html log_storage.js
var logStorageAssets embed.FS

func (m *Manager) handleLogStorage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	switch r.URL.Path {
	case "/log-storage/", "/log-storage/log_storage.js":
		if r.Method != "GET" {
			http.Error(w, "method not allowed", 405)
			return
		}
		name := "log_storage.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasSuffix(r.URL.Path, ".js") {
			name = "log_storage.js"
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		body, err := logStorageAssets.ReadFile(name)
		if err != nil {
			http.Error(w, "asset unavailable", 500)
			return
		}
		_, _ = w.Write(body)
	case "/log-storage/state":
		if r.Method != "GET" {
			http.Error(w, "method not allowed", 405)
			return
		}
		limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
		if err != nil || limit < 1 || limit > m.policy.LogControl.FilePageMaxEntries {
			http.Error(w, "file page limit exceeds configured file_page_max_entries", 400)
			return
		}
		state, err := m.LogStorageSnapshot(r.URL.Query().Get("after"), limit)
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		logs, err := m.LogSnapshot()
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		state.Audit = []LogAudit{}
		for _, a := range logs.Audit {
			if strings.HasPrefix(a.Mode, "storage-") {
				state.Audit = append(state.Audit, a)
			}
		}
		writeJSON(w, state)
	case "/log-storage/apply":
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return
		}
		m.AuthorizedOperations(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if m.policy.LogControl == nil {
				http.Error(w, "log storage unavailable", 503)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, m.policy.LogControl.MaxRequestBytes)
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			var req LogStorageRequest
			if err := dec.Decode(&req); err != nil {
				http.Error(w, "invalid or oversized log storage request", 400)
				return
			}
			if dec.Decode(new(any)) != io.EOF {
				http.Error(w, "trailing request data", 400)
				return
			}
			result, err := m.ApplyLogStorage(cookieValue(r, leaseCookieName), r.Header.Get("X-CSRF-Token"), req)
			if err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			writeJSON(w, result)
		})).ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}
