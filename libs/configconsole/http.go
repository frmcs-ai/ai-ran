// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package configconsole

import (
	"encoding/json"
	"fmt"
	"github.com/mmt/mmt-studio-gnb/libs/webui"
	"html/template"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	leaseCookieName = "mmt_local_config_lease"
	csrfCookieName  = "mmt_local_config_csrf"
)

type HTTPView struct {
	Snapshot Snapshot
	CSRF     string
}

// Handler returns the complete private maintenance console. Mount it at
// /local-config after the component's ordinary read-only dashboard routes.
func (m *Manager) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/field-completion.js", webui.Completion)
	mux.HandleFunc("/", m.handleView)
	mux.HandleFunc("/api/v1/status", m.handleStatus)
	mux.HandleFunc("/api/v1/snapshot", m.handleSnapshot)
	mux.HandleFunc("/api/v1/operation-token", m.handleOperationToken)
	mux.HandleFunc("/lease", m.handleLease)
	mux.HandleFunc("/draft", m.handleDraft)
	mux.HandleFunc("/commit", m.handleCommit)
	mux.HandleFunc("/discard", m.handleDiscard)
	mux.HandleFunc("/release", m.handleRelease)
	mux.HandleFunc("/logging/", m.handleLogging)
	mux.HandleFunc("/log-storage/", m.handleLogStorage)
	return mux
}

// Scoped lease cookies are not readable from the parent SMO page. Return only
// the CSRF value for the already authenticated, active lease on this mount.
// The HttpOnly lease token is never exposed to JavaScript.
func (m *Manager) handleOperationToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	csrf := cookieValue(r, csrfCookieName)
	m.mu.Lock()
	_, err := m.currentLeaseLocked(cookieValue(r, leaseCookieName), csrf)
	m.mu.Unlock()
	if err != nil {
		http.Error(w, "active component maintenance lease required", 403)
		return
	}
	writeJSON(w, map[string]string{"csrf": csrf})
}

// AuthorizedOperations protects a component-local operational tool mounted
// below the maintenance console. Read-only pages remain visible through the
// authenticated SMO proxy; every mutating request requires the same active
// lease token and CSRF value as startup-configuration changes.
func (m *Manager) AuthorizedOperations(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		csrf := strings.TrimSpace(r.Header.Get("X-CSRF-Token"))
		if csrf == "" {
			http.Error(w, "maintenance CSRF header is required", http.StatusForbidden)
			return
		}
		m.mu.Lock()
		_, err := m.currentLeaseLocked(cookieValue(r, leaseCookieName), csrf)
		m.mu.Unlock()
		if err != nil {
			http.Error(w, "active maintenance lease required: "+err.Error(), http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (m *Manager) handleView(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" || r.Method != http.MethodGet {
		http.NotFound(w, r)
		return
	}
	token := cookieValue(r, leaseCookieName)
	view := HTTPView{Snapshot: m.Snapshot(token), CSRF: cookieValue(r, csrfCookieName)}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := localConfigTemplate.Execute(w, view); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func (m *Manager) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	snapshot := m.Snapshot("")
	writeJSON(w, map[string]any{
		"schema_version":          snapshot.SchemaVersion,
		"instance":                snapshot.Instance,
		"role":                    snapshot.Role,
		"authority":               snapshot.Authority,
		"revision":                snapshot.Revision,
		"effective_digest_sha256": snapshot.EffectiveDigest,
		"desired_digest_sha256":   snapshot.DesiredDigest,
		"restart_required":        snapshot.RestartRequired,
		"last_apply_error":        snapshot.LastApplyError,
	})
}

func (m *Manager) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, m.Snapshot(cookieValue(r, leaseCookieName)))
}

func (m *Manager) handleLease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	duration, err := time.ParseDuration(strings.TrimSpace(r.FormValue("duration")))
	if err != nil {
		http.Error(w, "duration: "+err.Error(), http.StatusBadRequest)
		return
	}
	grant, err := m.Acquire(r.FormValue("credential"), r.FormValue("operator"), r.FormValue("reason"), duration)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	setCookie(w, r, leaseCookieName, grant.Token, grant.ExpiresAt, true)
	setCookie(w, r, csrfCookieName, grant.CSRF, grant.ExpiresAt, false)
	redirectMountRoot(w)
}

func (m *Manager) handleDraft(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	revision, err := parseRevision(r.FormValue("revision"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := m.Stage(cookieValue(r, leaseCookieName), r.FormValue("_csrf"), revision,
		r.FormValue("path"), r.FormValue("value")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Location", "./#"+r.FormValue("path"))
	w.WriteHeader(http.StatusSeeOther)
}

func (m *Manager) handleCommit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	revision, err := parseRevision(r.FormValue("revision"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := m.Commit(cookieValue(r, leaseCookieName), r.FormValue("_csrf"), revision); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	redirectMountRoot(w)
}

func (m *Manager) handleDiscard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	revision, err := parseRevision(r.FormValue("revision"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := m.Discard(cookieValue(r, leaseCookieName), r.FormValue("_csrf"), revision); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	redirectMountRoot(w)
}

func (m *Manager) handleRelease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := m.Release(cookieValue(r, leaseCookieName), r.FormValue("_csrf")); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	clearCookie(w, r, leaseCookieName, true)
	clearCookie(w, r, csrfCookieName, false)
	redirectMountRoot(w)
}

// net/http.Redirect resolves "./" against the component-visible stripped
// path and emits "/". Preserve the relative Location verbatim so a browser
// using the SMO's nested reverse-proxy path remains inside that mount.
func redirectMountRoot(w http.ResponseWriter) {
	w.Header().Set("Location", "./")
	w.WriteHeader(http.StatusSeeOther)
}

func parseRevision(raw string) (uint64, error) {
	revision, err := strconv.ParseUint(strings.TrimSpace(raw), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("revision must be an unsigned integer")
	}
	return revision, nil
}

func writeJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}

func cookieValue(r *http.Request, name string) string {
	cookie, err := r.Cookie(name)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func setCookie(w http.ResponseWriter, r *http.Request, name, value string, expires time.Time, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Expires: expires, Secure: forwardedHTTPS(r),
		HttpOnly: httpOnly, SameSite: http.SameSiteStrictMode,
	})
}

func clearCookie(w http.ResponseWriter, r *http.Request, name string, httpOnly bool) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: "", MaxAge: -1, Expires: time.Unix(1, 0),
		Secure: forwardedHTTPS(r), HttpOnly: httpOnly, SameSite: http.SameSiteStrictMode,
	})
}

// forwardedHTTPS is deliberately narrow: the component is bound to a private
// management listener, and the SMO proxy removes any client-supplied forwarding
// headers before setting this single value. A forged value can only make a
// direct-loopback cookie stricter; it cannot disable Secure on an HTTPS request.
func forwardedHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	values := r.Header.Values("X-Forwarded-Proto")
	return len(values) == 1 && values[0] == "https"
}

var localConfigTemplate = template.Must(template.New("local-config").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>{{.Snapshot.Instance}} local configuration</title>
<style>
*{box-sizing:border-box}body{margin:0;background:#0f1419;color:#d9e3f1;font:14px system-ui,sans-serif}
header{padding:14px 24px;background:#1a2030;border-bottom:1px solid #2c3548;display:flex;justify-content:space-between}
main{padding:20px 24px;max-width:1600px}.card{background:#1a2030;border:1px solid #2c3548;border-radius:7px;padding:16px;margin-bottom:16px}
.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(190px,1fr));gap:12px}.stat{background:#161c2a;padding:12px;border-radius:5px}
.label,.muted{color:#7f8da8}.value,.mono,code,input{font-family:ui-monospace,monospace}.value{margin-top:4px;font-weight:600}
.ok{color:#51cf66}.warn{color:#ffd43b}.bad{color:#ff6b6b}table{border-collapse:collapse;width:100%;font-size:12px}
th,td{padding:8px;border-bottom:1px solid #2c3548;text-align:left;vertical-align:top}th{position:sticky;top:0;background:#1f2738}
input,button{background:#101722;color:#d9e3f1;border:1px solid #3b465d;border-radius:4px;padding:7px}
input[type=text],input[type=password]{width:100%}button{cursor:pointer;background:#1769aa}.secondary{background:#343a40}
.row{display:grid;grid-template-columns:1fr 1fr 2fr 130px;gap:10px}.tag{padding:2px 6px;border-radius:3px;background:#343a40}
.scroll{max-height:65vh;overflow:auto}.break{word-break:break-all}.actions{display:flex;gap:8px;flex-wrap:wrap}
</style></head><body>
<header><strong>{{.Snapshot.Instance}} <span class="muted">{{.Snapshot.Role}}</span></strong><span class="mono">private maintenance console</span></header>
<main>
<p><a href="logging/" style="color:#70cfff">Log control — live source levels, temporary overrides and persistence</a></p>
<p><a href="log-storage/" style="color:#70cfff">Clear live buffer / manage application log files</a></p>
<div class="card"><div class="grid">
<div class="stat"><div class="label">Authority</div><div class="value">{{.Snapshot.Authority}}</div></div>
<div class="stat"><div class="label">Revision</div><div class="value">{{.Snapshot.Revision}}</div></div>
<div class="stat"><div class="label">Activation</div><div class="value {{if .Snapshot.RestartRequired}}warn{{else}}ok{{end}}">{{if .Snapshot.RestartRequired}}restart required{{else}}effective{{end}}</div></div>
<div class="stat"><div class="label">Desired digest</div><div class="value mono break">{{.Snapshot.DesiredDigest}}</div></div>
</div><p class="muted">All fields are visible. Only registry-approved paths are editable. A commit writes a complete validated startup document atomically; it never mutates the running process.</p></div>
{{if .Snapshot.LastApplyError}}<div class="card bad">{{.Snapshot.LastApplyError}}</div>{{end}}
{{if .Snapshot.DraftValidationError}}<div class="card bad"><strong>Draft is not commit-ready.</strong><br>{{.Snapshot.DraftValidationError}}<p class="muted">Continue staging the coordinated fields or discard the draft. Commit remains blocked until the complete startup configuration is valid.</p></div>{{end}}
{{if .Snapshot.Lease}}
<div class="card"><strong>Maintenance lease {{.Snapshot.Lease.ID}}</strong>
<p class="muted">Operator {{.Snapshot.Lease.Operator}} · {{.Snapshot.Lease.Reason}} · expires {{.Snapshot.Lease.ExpiresAt}}</p>
<div class="actions">
<form method="post" action="commit"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="revision" value="{{.Snapshot.Revision}}"><button>Commit complete draft</button></form>
<form method="post" action="discard"><input type="hidden" name="_csrf" value="{{.CSRF}}"><input type="hidden" name="revision" value="{{.Snapshot.Revision}}"><button class="secondary">Discard draft</button></form>
<form method="post" action="release"><input type="hidden" name="_csrf" value="{{.CSRF}}"><button class="secondary">Release lease</button></form>
</div></div>
{{else}}
<div class="card"><h2>Enter controlled maintenance</h2>
<form method="post" action="lease" class="row">
<label>Operator<input name="operator" required></label><label>Duration<input name="duration" value="15m" required></label>
<label>Reason<input name="reason" required></label><label>Credential<input type="password" name="credential" required></label>
<button style="grid-column:4">Acquire lease</button></form>
<p class="muted">The maintenance credential is deployment-managed and is never stored in browser-visible configuration.</p></div>
{{end}}
<div class="card"><div class="actions"><h2 style="margin:0">Effective · desired · draft</h2><input id="filter" list="configuration-paths" placeholder="Filter configuration paths" style="max-width:360px"></div><datalist id="configuration-paths">{{range .Snapshot.Fields}}<option value="{{.Path}}"></option>{{end}}</datalist>
<div class="scroll"><table id="fields"><thead><tr><th>Path / governance</th><th>Effective</th><th>Desired</th><th>Draft / edit</th></tr></thead><tbody>
{{range .Snapshot.Fields}}<tr id="{{.Path}}"><td class="break"><strong>{{.Path}}</strong>{{if .Parameter}}<br><span class="tag">{{.Parameter.Group}}</span> <span class="tag">{{.Parameter.Activation}}</span><br><span class="muted">{{.Parameter.Description}}<br>{{.Parameter.Reference}}</span>{{else}}<br><span class="muted">read-only / unclassified for local maintenance</span>{{end}}</td>
<td class="mono break">{{.EffectiveJSON}}</td><td class="mono break {{if .Pending}}warn{{end}}">{{.DesiredJSON}}</td>
<td class="mono break">{{if and $.Snapshot.Lease .Editable}}<form method="post" action="draft">
<input type="hidden" name="_csrf" value="{{$.CSRF}}"><input type="hidden" name="revision" value="{{$.Snapshot.Revision}}"><input type="hidden" name="path" value="{{.Path}}">
<input name="value" value="{{.DraftJSON}}" required><button>Stage</button></form>{{else}}{{if .DraftJSON}}{{.DraftJSON}}{{else}}—{{end}}{{end}}</td></tr>{{end}}
</tbody></table></div></div>
<div class="card"><h2>Configuration history</h2><table><thead><tr><th>Revision</th><th>At</th><th>Operator</th><th>Reason</th><th>Status</th><th>Changes</th></tr></thead><tbody>
{{range .Snapshot.History}}<tr><td>{{.Revision}}</td><td>{{.At}}</td><td>{{.Operator}}</td><td>{{.Reason}}</td><td>{{.Status}}</td><td>{{range .Changes}}<div class="mono break">{{.Path}}: {{.From}} → {{.To}}</div>{{end}}</td></tr>{{else}}<tr><td colspan="6" class="muted">No committed local maintenance revisions.</td></tr>{{end}}
</tbody></table></div>
</main><script>document.getElementById("filter").addEventListener("input",e=>{const q=e.target.value.toLowerCase();document.querySelectorAll("#fields tbody tr").forEach(r=>r.hidden=!r.textContent.toLowerCase().includes(q))})</script>
<script src="field-completion.js"></script></body></html>`))
