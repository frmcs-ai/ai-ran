// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runobs

import (
	_ "embed"
	"encoding/json"
	"github.com/mmt/mmt-studio-gnb/libs/webui"
	"html/template"
	"net/http"
	"strconv"
	"strings"
)

// Handler is the component-local capture/decode surface. Authentication and
// maintenance-lease authorization are supplied by the component console that
// mounts it; this handler owns only bounded request parsing and capture state.
func (m *Manager) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/field-completion.js", webui.Completion)
	mux.HandleFunc("/protocol-suggestions.js", webui.ProtocolSuggestions)
	mux.HandleFunc("/protocol-filters.json", webui.ProtocolFilters)
	mux.HandleFunc("/", m.handleView)
	mux.HandleFunc("/control.js", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", 405)
			return
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(localCaptureControl)
	})
	mux.HandleFunc("/api/v1/status", m.handleStatus)
	mux.HandleFunc("/api/v1/start", m.handleStart)
	mux.HandleFunc("/api/v1/stop", m.handleStop)
	mux.HandleFunc("/api/v1/decode", m.handleDecode)
	mux.HandleFunc("/api/v1/sessions", m.handleSessions)
	mux.HandleFunc("/api/v1/trace", m.handleTrace)
	mux.HandleFunc("/api/v1/detail", m.handleDetail)
	mux.HandleFunc("/api/v1/artifact", m.handleArtifact)
	mux.HandleFunc("/api/v1/delete-file", m.handleDeleteFile)
	mux.HandleFunc("/api/v1/decoders", m.handleDecoders)
	return mux
}

func (m *Manager) handleView(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = captureTemplate.Execute(w, map[string]any{"Policy": m.Policy(), "Session": m.Snapshot()})
}

func (m *Manager) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeCaptureJSON(w, map[string]any{"schema_version": CaptureSessionSchemaVersion, "policy": m.Policy(), "session": m.Snapshot()})
}

func (m *Manager) handleStart(w http.ResponseWriter, r *http.Request) { m.handleControl(w, r, "start") }
func (m *Manager) handleStop(w http.ResponseWriter, r *http.Request)  { m.handleControl(w, r, "stop") }

func (m *Manager) handleDecode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !m.parseForm(w, r) {
		return
	}
	if !m.allowTraceScope(w, r, strings.TrimSpace(r.FormValue("run_id"))) {
		return
	}
	result, err := m.Decode(r.Context(), DecodeRequest{RunID: strings.TrimSpace(r.FormValue("run_id")),
		Stream: strings.TrimSpace(r.FormValue("stream")), Capture: r.FormValue("capture"), DisplayFilter: r.FormValue("display_filter")})
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeCaptureJSON(w, result)
}

func traceRequest(r *http.Request) (DecodeRequest, error) {
	q := r.URL.Query()
	start := uint64(1)
	var err error
	if q.Get("start_frame") != "" {
		start, err = strconv.ParseUint(q.Get("start_frame"), 10, 32)
	}
	var maxFrames uint64
	if err == nil && q.Get("max_frames") != "" {
		maxFrames, err = strconv.ParseUint(q.Get("max_frames"), 10, 32)
	}
	return DecodeRequest{RunID: q.Get("run_id"), Stream: q.Get("stream"), Capture: q.Get("capture"), DisplayFilter: q.Get("display_filter"), StartFrame: start, MaxFrames: maxFrames}, err
}
func (m *Manager) handleSessions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	sessions, err := m.Sessions()
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	if gnb := r.Header.Get("X-MMT-Capture-GNB"); gnb != "" {
		filtered := []SessionView{}
		for _, session := range sessions {
			if session.GNBID == gnb {
				filtered = append(filtered, session)
			}
		}
		sessions = filtered
	}
	writeCaptureJSON(w, map[string]any{"schema_version": TraceSchemaVersion, "sessions": sessions, "policy": m.Policy(), "active_session": m.Snapshot()})
}
func (m *Manager) handleTrace(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	request, err := traceRequest(r)
	if err != nil {
		http.Error(w, "invalid frame window", 400)
		return
	}
	if !m.allowTraceScope(w, r, request.RunID) {
		return
	}
	result, err := m.Trace(r.Context(), request)
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	writeCaptureJSON(w, result)
}
func (m *Manager) handleArtifact(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	request, err := traceRequest(r)
	if err != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	if !m.allowTraceScope(w, r, request.RunID) {
		return
	}
	stream, ok := m.stream(request.Stream)
	if !ok {
		http.Error(w, "unknown stream", 404)
		return
	}
	path, err := m.capturePath(request.RunID, stream, request.Capture)
	if err != nil {
		http.Error(w, err.Error(), 404)
		return
	}
	file, err := openRegular(path)
	if err != nil {
		http.Error(w, "artifact unavailable", 404)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		http.Error(w, "artifact unavailable", 404)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.tcpdump.pcap")
	w.Header().Set("Content-Disposition", "attachment; filename="+strconv.Quote(request.Capture))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, request.Capture, info.ModTime(), file)
}

func (m *Manager) parseForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, m.cfg.ControlMaxBodyBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid bounded form: "+err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeCaptureJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(value)
}

func (m *Manager) allowTraceScope(w http.ResponseWriter, r *http.Request, run string) bool {
	if gnb := r.Header.Get("X-MMT-Capture-GNB"); gnb != "" {
		session, err := m.readSession(run)
		if err != nil || session.GNBID != gnb {
			http.Error(w, "capture not found in this gNB scope", 404)
			return false
		}
	}
	return true
}

//go:embed control.js
var localCaptureControl []byte

var captureTemplate = template.Must(template.New("capture").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Local packet diagnostics</title><style>
body{margin:0;background:#0f1419;color:#d9e3f1;font:14px system-ui,sans-serif}main{max-width:1200px;margin:auto;padding:24px}.card{background:#1a2030;border:1px solid #2c3548;border-radius:7px;padding:16px;margin:12px 0}.muted{color:#8794a8}.mono,code,input,select{font-family:ui-monospace,monospace}input,select,button{background:#101722;color:#d9e3f1;border:1px solid #3b465d;border-radius:4px;padding:8px;margin:3px}button{background:#1769aa;cursor:pointer}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:10px}pre{max-height:55vh;overflow:auto;white-space:pre-wrap}.bad{color:#ff8787}.ok{color:#69db7c}</style></head><body><main>
<h1>Local packet capture and decode</h1><p class="muted">Artifacts remain on this component host. Values below come only from its validated local policy. Mutating calls require an active maintenance lease from the parent local-configuration page.</p>
<div class="card"><strong>Configured streams</strong><div class="grid">{{range .Policy.Streams}}<div><span class="mono">{{.Name}}</span><br><span class="muted">interface {{.Interface}} / {{.OutputName}}</span></div>{{else}}<span class="muted">No streams configured.</span>{{end}}</div></div>
<div class="card"><strong>Pinned dissectors</strong>{{range .Policy.Dissectors}}<div class="mono">{{.Name}} / {{.Protocol}} / {{.SHA256}}</div>{{else}}<div class="muted">Native tshark decoders only.</div>{{end}}</div>
<div class="card"><h2>Capture control</h2><p>Enable/disable one configured stream on this component. Existing files are retained; other streams and the peer component are unchanged. Display filters do not change capture BPF.</p><div class="grid"><label>Run ID<input id="run" placeholder="Unique new run or current open run"></label><label>gNB ID<input id="gnb"></label></div><p id="control-status" role="status"></p><div>{{range .Policy.Streams}}<div><strong>{{.Name}}</strong> <span data-state="{{.Name}}">unknown</span> <button type="button" data-action="start" data-stream="{{.Name}}" disabled>Enable {{.Name}}</button><button type="button" data-action="stop" data-stream="{{.Name}}" disabled>Disable {{.Name}}</button></div>{{end}}</div><details><summary>Whole-component actions</summary><p>Affects all configured streams, including other interfaces/gNBs in this source's capture policy.</p><button id="start-all" data-action="start" data-scope="source" disabled>Enable ALL configured streams</button><button id="close-run" data-action="stop" data-scope="source" disabled>Stop ALL streams and close run</button></details><button type="button" id="refresh-control">Refresh state</button></div>
<div class="card"><h2>Decode</h2><div class="grid"><label>Stream<select id="stream">{{range .Policy.Streams}}<option>{{.Name}}</option>{{end}}</select></label><label>Capture filename<input id="capture" placeholder="Explicit filename from session catalog"></label><label>Wireshark display filter<input id="filter" list="protocol-filter-suggestions" placeholder="Choose a protocol for the selected stream"></label><datalist id="protocol-filter-suggestions"></datalist></div><p id="filter-scope" class="muted">Suggestions use only this stream's configured decoders and pinned fixture fields. Tab / → accepts; ↑ / ↓ selects. Free-form tshark expressions remain available.</p><button onclick="callAPI('decode')">Decode selected artifact</button></div>
<div class="card"><h2>Result</h2><pre id="result">{{if .Session}}{{.Session}}{{else}}No capture session yet.{{end}}</pre></div>
<script src="protocol-suggestions.js"></script><script src="control.js"></script><script src="field-completion.js"></script></main></body></html>`))
