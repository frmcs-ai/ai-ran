// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

// LogRing is the shared bounded log model surfaced by the RIC's operator page.
type LogRing = logpkg.Ring
type LogEntry = logpkg.Entry

// SetLogRing binds the shared logger ring to the HTTPServer so /logs returns it.
// Optional; nil keeps the existing nil-safe behaviour (/logs → []).
func (h *HTTPServer) SetLogRing(r *LogRing) { h.logRing = r }

// handleLogsJSON content-negotiates: browsers (Accept: text/html
// or ?html=1) get a styled HTML dashboard; everyone else gets a
// JSON array (curl/jq consumers). Query defaults and bounds come from
// explicit RIC local policy. Module + level filters apply to both.
func (h *HTTPServer) handleLogsJSON(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	limit := h.cfg.LogDefaultLimit
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= h.cfg.LogMaxLimit {
			limit = n
		}
	}
	filterModule := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("module")))
	filterLevel := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))

	entries := []LogEntry{}
	moduleSet := map[string]struct{}{}
	if h.logRing != nil {
		for _, e := range h.logRing.Tail(limit, time.Time{}) {
			moduleSet[strings.ToLower(e.Module)] = struct{}{}
			if filterModule != "" && !strings.EqualFold(e.Module, filterModule) {
				continue
			}
			if filterLevel != "" && e.Level != filterLevel {
				continue
			}
			entries = append(entries, e)
		}
	}

	// Content negotiation: HTML on Accept: text/html or ?html=1.
	wantHTML := r.URL.Query().Get("html") == "1" ||
		strings.Contains(r.Header.Get("Accept"), "text/html")
	if wantHTML {
		modules := make([]string, 0, len(moduleSet))
		for m := range moduleSet {
			modules = append(modules, m)
		}
		// stable sort for the dropdown
		for i := 1; i < len(modules); i++ {
			for j := i; j > 0 && modules[j-1] > modules[j]; j-- {
				modules[j-1], modules[j] = modules[j], modules[j-1]
			}
		}
		renderLogsHTML(w, entries, limit, h.cfg.LogDefaultLimit, h.cfg.LogMaxLimit, modules, filterModule, filterLevel)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(entries)
}

// renderLogsHTML emits a Bootstrap-styled /logs page. Single
// inline template — the RIC doesn't have a Pongo2 dashboard so
// we keep the rendering self-contained here.
func renderLogsHTML(w http.ResponseWriter, entries []LogEntry, limit, defaultLimit, maxLimit int, modules []string, filterModule, filterLevel string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pageTop := `<!DOCTYPE html>
<html><head><title>Logs — Near-RT RIC</title>
<link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/bootstrap@5.3.0/dist/css/bootstrap.min.css">
<style>
body { background:#0f1419; color:#d9e3f1; }
.card-bg { background:#1a2030; border:1px solid #2c3548; border-radius:6px;
           padding:16px; margin-bottom:16px; }
.lvl-INFO  { background:#4dabf7; color:black; }
.lvl-WARN  { background:#fab005; color:black; }
.lvl-ERROR { background:#ff6b6b; color:white; }
.lvl-DEBUG { background:#6c7790; color:white; }
.badge-lvl { padding:2px 8px; border-radius:3px; font-size:11px;
             font-weight:500; font-family:monospace; }
.file-bar  { background:#1f2738; padding:8px 12px; border-radius:4px;
             font-size:13px; color:#9aaccc; }
.empty     { color:#6c7790; padding:24px; text-align:center; font-style:italic; }
table { color:#d9e3f1; }
table thead { background:#1f2738; }
table tbody tr:hover { background:#1f2738 !important; }
.form-select, .form-control { background:#1f2738; color:#d9e3f1; border:1px solid #2c3548; }
.form-select:focus, .form-control:focus { background:#1f2738; color:#d9e3f1; border-color:#4fc3f7; }
a { color:#4fc3f7; }
</style></head>
<body><div class="container-fluid py-3">
<div class="d-flex justify-content-between align-items-center mb-3">
  <h2 class="h4 mb-0">Logs — <span class="text-info">Near-RT RIC</span> (` + strconv.Itoa(len(entries)) + ` of ` + strconv.Itoa(limit) + `)</h2>
  <div class="d-flex gap-2">
    <div class="btn-group btn-group-sm">
      <a class="btn btn-outline-secondary" href="?limit=` + strconv.Itoa(defaultLimit) + `">Default (` + strconv.Itoa(defaultLimit) + `)</a>
      <a class="btn btn-outline-secondary" href="?limit=` + strconv.Itoa(maxLimit) + `">Maximum (` + strconv.Itoa(maxLimit) + `)</a>
    </div>
    <span class="small text-secondary">Clear / manage logs through this RIC's maintenance console or SMO workspace.</span>
  </div>
</div>
<div class="file-bar mb-3">
  Endpoints: <code>GET /logs</code> · <code>GET /xapps</code> · <code>GET /nodes</code> · <code>GET /conflicts</code> · <code>GET /conflicts/history</code>
</div>
<form method="GET" class="d-flex gap-2 mb-3">
  <input type="hidden" name="limit" value="` + strconv.Itoa(limit) + `">
  <select name="module" class="form-select form-select-sm" style="max-width:200px">
    <option value="">All modules</option>`
	_, _ = w.Write([]byte(pageTop))
	for _, m := range modules {
		sel := ""
		if m == filterModule {
			sel = " selected"
		}
		_, _ = w.Write([]byte(`<option value="` + htmlEscape(m) + `"` + sel + `>` + htmlEscape(m) + `</option>`))
	}
	filtersMid := `  </select>
  <select name="level" class="form-select form-select-sm" style="max-width:160px">
    <option value="">All levels</option>`
	_, _ = w.Write([]byte(filtersMid))
	for _, lvl := range []string{"DEBUG", "INFO", "WARN", "ERROR"} {
		sel := ""
		if lvl == filterLevel {
			sel = " selected"
		}
		_, _ = w.Write([]byte(`<option value="` + lvl + `"` + sel + `>` + lvl + `</option>`))
	}
	_, _ = w.Write([]byte(`</select>
  <button type="submit" class="btn btn-sm btn-primary">Filter</button>`))
	if filterModule != "" || filterLevel != "" {
		_, _ = w.Write([]byte(`  <a class="btn btn-sm btn-outline-secondary" href="?limit=` + strconv.Itoa(limit) + `">Clear filters</a>`))
	}
	_, _ = w.Write([]byte(`</form>`))
	if len(entries) == 0 {
		_, _ = w.Write([]byte(`<div class="empty">No log entries to display.</div>`))
	} else {
		_, _ = w.Write([]byte(`<table class="table table-sm table-hover">
<thead><tr><th>At</th><th>Level</th><th>Module</th><th>Message</th></tr></thead><tbody>`))
		for _, e := range entries {
			_, _ = w.Write([]byte(`<tr>
<td><code class="small">` + e.At.Format("15:04:05") + `</code></td>
<td><span class="badge-lvl lvl-` + e.Level + `">` + e.Level + `</span></td>
<td><code class="small">` + htmlEscape(e.Module) + `</code></td>
<td>` + htmlEscape(e.Message) + `</td></tr>`))
		}
		_, _ = w.Write([]byte(`</tbody></table>`))
	}
	_, _ = w.Write([]byte(`</div></body></html>`))
}

// htmlEscape — minimal escape good enough for log messages.
func htmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return s
}
