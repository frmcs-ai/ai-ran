// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package webservice — Pongo2 + Chi HTTP front for live ODU state.
//
// The server is deliberately read-mostly: dashboard / PM / FM / UE
// pages render against the in-process structs the protocols and OAM
// publish. /config /cm POST forms route through CMApplier so the
// NETCONF datastore and the C data path stay the single source of
// truth.
package webservice

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/libs/webui"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/fm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/pm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/rrm"
)

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// UEs is the optional surface that feeds /ue. F1AP.UETable satisfies
// this via Snapshot() returning *f1ap.UEContext — webservice projects
// only what the template needs.
type UEs interface {
	Snapshot() []UESnapshot
}

// UESnapshot is the dashboard-friendly projection of a UE context.
type UESnapshot struct {
	UEID     uint32
	State    string
	CRNTI    uint16
	Security string
}

// CMApplier is the optional callback invoked when /cm POST mutates a
// MOC. NETCONF Datastore wraps this in its edit-config apply path.
type CMApplier interface {
	ApplyCM(moc, dn, attr string, value any) error
}

// Deps is the optional set of subsystems the webservice surfaces.
// Every field is nil-safe; missing surfaces simply render empty
// tables, never panics.
type Deps struct {
	Readiness func() (contract.Health, []contract.KPI)
	RRM       *rrm.Manager
	FM        *fm.Store
	PM        *pm.Collector
	UEs       UEs
	Applier   CMApplier

	// EffectiveConfig is the typed configuration resolved by the running O-DU.
	// The read-only API redacts secret-shaped values before serialization.
	EffectiveConfig         any
	EffectiveConfigInstance string
	EffectiveConfigRole     string
	LocalConfig             *configconsole.Manager
	Capture                 *runobs.Manager

	// ReadOnly forces every POST form into disabled mode (the
	// management.mode=external case).
	ReadOnly bool

	// LogsRing — in-memory ring buffer the /logs page tails.
	// Optional; nil shows an empty page.
	LogsRing LogsRing
	// LogFile — disk log file the /logs page surfaces.
	LogFile LogFileSink
}

// LogsRing is the narrow contract the dashboard uses to read +
// clear the in-memory log ring. ocu/internal/oam.LogRing
// satisfies it directly (same shape used by the OCU dashboard).
type LogsRing interface {
	Tail(limit int, since time.Time) []LogEntry
	Clear()
}

// LogEntry — one captured log line.
type LogEntry = logpkg.Entry

// LogFileSink — disk file sink. libs/logger.FileSink satisfies it.
type LogFileSink interface {
	Path() string
	Size() int64
	Clear() error
}

// Config — webservice HTTP listener.
type Config struct {
	Enabled           bool
	ListenAddr        string
	LogDefaultEntries int
	LogMaxEntries     int
}

// Server is the long-running HTTP front end.
type Server struct {
	cfg  Config
	deps Deps
	log  Logger

	tplSet *pongo2.TemplateSet

	srvMu sync.Mutex
	srv   *http.Server

	auth       AuthConfig
	authMu     sync.RWMutex
	csrfTokens []csrfToken
	csrfMu     sync.RWMutex
}

// New constructs an unstarted Server.
func New(cfg Config, deps Deps, log Logger) (*Server, error) {
	if cfg.Enabled && cfg.ListenAddr == "" {
		return nil, errors.New("webservice: ListenAddr is required when enabled")
	}
	if cfg.Enabled && (cfg.LogDefaultEntries <= 0 || cfg.LogMaxEntries < cfg.LogDefaultEntries) {
		return nil, errors.New("webservice: explicit valid log entry limits are required when enabled")
	}
	if cfg.Enabled && (deps.EffectiveConfig == nil ||
		strings.TrimSpace(deps.EffectiveConfigInstance) == "" ||
		strings.TrimSpace(deps.EffectiveConfigRole) == "") {
		return nil, errors.New("webservice: effective config, instance, and role are required when enabled")
	}
	loader := pongo2.MustNewLocalFileSystemLoader("")
	tpl := pongo2.NewSet("webservice", loader)
	return &Server{
		cfg:    cfg,
		deps:   deps,
		log:    log,
		tplSet: tpl,
	}, nil
}

// Start binds the listener and serves in the background.
func (s *Server) Start(ctx context.Context) error {
	if !s.cfg.Enabled {
		s.log.Infof("[ws] disabled")
		return nil
	}
	r := chi.NewRouter()
	r.Use(s.authMiddleware)
	r.Use(s.csrfMiddleware)
	s.installRoutes(r)
	srv := &http.Server{Addr: s.cfg.ListenAddr, Handler: r}
	s.srvMu.Lock()
	s.srv = srv
	s.srvMu.Unlock()
	go func() {
		s.log.Infof("[ws] listening on %s", s.cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warnf("[ws] ListenAndServe: %v", err)
		}
	}()
	return nil
}

// Stop shuts the listener down with a short grace.
func (s *Server) Stop() {
	s.srvMu.Lock()
	srv := s.srv
	s.srv = nil
	s.srvMu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

// ───── routes ─────────────────────────────────────────────────────

func (s *Server) installRoutes(r chi.Router) {
	r.Get("/healthz", s.handleHealth)
	r.Get("/static/field-completion.js", webui.Completion)
	r.Get("/", s.handleDashboard)
	r.Get("/dashboard", s.handleDashboard)
	r.Get("/pm", s.handlePM)
	r.Get("/pm.json", s.handlePMJSON)
	r.Get("/fm", s.handleFM)
	r.Get("/fm.json", s.handleFMJSON)
	r.Get("/ue", s.handleUE)
	r.Get("/config", s.handleConfigIndex)
	r.Get("/config/{moc}", s.handleConfigMOC)
	r.Get("/config/{moc}/{dn}", s.handleConfigEdit)
	r.Post("/config/{moc}/{dn}", s.handleConfigSave)
	r.Get("/cm", s.handleCMRaw)
	r.Post("/cm", s.handleCMSet)
	r.Get("/setup", s.handleSetup)
	r.Get("/logs", s.handleLogs)
	r.Get("/logs.json", s.handleLogsJSON)
	r.Get("/api/v1/observability", s.handleObservability)
	r.Get("/api/v1/effective-config", s.handleEffectiveConfig)
	if s.deps.LocalConfig != nil {
		if s.deps.Capture != nil {
			capture := s.deps.LocalConfig.AuthorizedOperations(s.deps.Capture.Handler())
			r.Handle("/local-config/capture", http.RedirectHandler("/local-config/capture/", http.StatusPermanentRedirect))
			r.Handle("/local-config/capture/*", http.StripPrefix("/local-config/capture", capture))
		}
		r.Handle("/local-config", http.RedirectHandler("/local-config/", http.StatusPermanentRedirect))
		r.Handle("/local-config/*", http.StripPrefix("/local-config", s.deps.LocalConfig.Handler()))
	}
	r.Get("/dataplane", s.handleDataplane)
}

func (s *Server) handleEffectiveConfig(w http.ResponseWriter, r *http.Request) {
	effectiveconfig.ServeHTTP(w, r, s.deps.EffectiveConfigInstance, s.deps.EffectiveConfigRole, s.deps.EffectiveConfig)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// ───── view-model helpers ─────────────────────────────────────────

type cellVM struct {
	ActiveUEs   int32
	DRBInUse    int
	DRBBudget   int
	PRBEstimate int
	PRBCeiling  int
}

func (s *Server) cellVM() cellVM {
	if s.deps.RRM == nil {
		return cellVM{}
	}
	snap := s.deps.RRM.Cell().Snapshot()
	return cellVM{
		ActiveUEs:   snap.ActiveUEs,
		DRBInUse:    snap.DRBInUse,
		DRBBudget:   snap.DRBBudget,
		PRBEstimate: snap.PRBEstimate,
		PRBCeiling:  snap.PRBCeiling,
	}
}

type alarmVM struct {
	ID              uint64 `json:"id"`
	MOC             string `json:"moc"`
	DN              string `json:"source"`
	AlarmType       string `json:"type"`
	Severity        string `json:"severity"`
	ProbableCause   uint16 `json:"probable_cause"`
	SpecificProblem string `json:"specific_problem"`
}

func (s *Server) alarmVMs() []alarmVM {
	if s.deps.FM == nil {
		return nil
	}
	snap := s.deps.FM.Snapshot()
	out := make([]alarmVM, 0, len(snap))
	for _, a := range snap {
		out = append(out, alarmVM{
			ID:              a.ID,
			MOC:             "",
			DN:              a.Source,
			AlarmType:       a.Type,
			Severity:        a.Severity.String(),
			ProbableCause:   a.ProbableCause,
			SpecificProblem: a.Specific,
		})
	}
	return out
}

type pmVM struct {
	Name      string    `json:"name"`
	MOC       string    `json:"moc"`
	DN        string    `json:"dn"`
	Value     uint64    `json:"value"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Server) pmVMs() []pmVM {
	if s.deps.PM == nil {
		return nil
	}
	hist := s.deps.PM.History()
	if len(hist) == 0 {
		return nil
	}
	latest := hist[len(hist)-1]
	out := make([]pmVM, 0, len(latest.Counters))
	for name, v := range latest.Counters {
		out = append(out, pmVM{Name: name, Value: v, UpdatedAt: latest.When})
	}
	return out
}

func (s *Server) renderInline(w http.ResponseWriter, tplName string, ctx pongo2.Context) {
	src, ok := builtinTemplates[tplName]
	if !ok {
		http.Error(w, "template missing: "+tplName, http.StatusInternalServerError)
		return
	}
	tpl, err := pongo2.FromString(src)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	out, err := tpl.Execute(ctx)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(out))
}

// ───── concrete handlers ──────────────────────────────────────────

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	s.renderInline(w, "dashboard.html", pongo2.Context{
		"cell":   s.cellVM(),
		"alarms": s.alarmVMs(),
		"pm":     s.pmVMs(),
	})
}

func (s *Server) handlePM(w http.ResponseWriter, r *http.Request) {
	s.renderInline(w, "pm.html", pongo2.Context{
		"samples": s.pmVMs(),
	})
}

func (s *Server) handlePMJSON(w http.ResponseWriter, r *http.Request) {
	jsonReply(w, s.pmVMs())
}

func (s *Server) handleFM(w http.ResponseWriter, r *http.Request) {
	s.renderInline(w, "fm.html", pongo2.Context{
		"alarms": s.alarmVMs(),
	})
}

func (s *Server) handleFMJSON(w http.ResponseWriter, r *http.Request) {
	jsonReply(w, s.alarmVMs())
}

func (s *Server) handleUE(w http.ResponseWriter, r *http.Request) {
	var ues []UESnapshot
	if s.deps.UEs != nil {
		ues = s.deps.UEs.Snapshot()
	}
	s.renderInline(w, "ue.html", pongo2.Context{"ues": ues})
}

func (s *Server) handleConfigIndex(w http.ResponseWriter, r *http.Request) {
	s.renderInline(w, "config_index.html", pongo2.Context{
		"groups":    groupedModuleList(),
		"read_only": s.deps.ReadOnly,
	})
}

func (s *Server) handleConfigMOC(w http.ResponseWriter, r *http.Request) {
	mocName := chi.URLParam(r, "moc")
	moc := findMOC(mocName)
	if moc == nil {
		http.NotFound(w, r)
		return
	}
	s.renderInline(w, "config_moc.html", pongo2.Context{
		"moc":       moc,
		"dns":       []string{}, // wired once the CM store exposes DN enumeration
		"read_only": s.deps.ReadOnly,
	})
}

func (s *Server) handleConfigEdit(w http.ResponseWriter, r *http.Request) {
	mocName := chi.URLParam(r, "moc")
	dn := chi.URLParam(r, "dn")
	moc := findMOC(mocName)
	if moc == nil {
		http.NotFound(w, r)
		return
	}
	rows := make([]FieldRow, 0, len(moc.Fields))
	for _, f := range moc.Fields {
		rows = append(rows, FieldRow{Field: f})
	}
	s.renderInline(w, "config_edit.html", pongo2.Context{
		"moc":       moc,
		"dn":        dn,
		"sections":  groupRowsBySection(rows),
		"read_only": s.deps.ReadOnly,
	})
}

func (s *Server) handleConfigSave(w http.ResponseWriter, r *http.Request) {
	if s.deps.ReadOnly || s.deps.Applier == nil {
		http.Error(w, "read-only", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form: "+err.Error(), http.StatusBadRequest)
		return
	}
	mocName := chi.URLParam(r, "moc")
	dn := chi.URLParam(r, "dn")
	moc := findMOC(mocName)
	if moc == nil {
		http.NotFound(w, r)
		return
	}
	for _, f := range moc.Fields {
		raw := r.FormValue(f.Attr)
		val, err := parseField(f, raw)
		if err != nil {
			if errors.Is(err, errSkipField) {
				continue
			}
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.deps.Applier.ApplyCM(mocName, dn, f.Attr, val); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	http.Redirect(w, r, "/config/"+mocName+"/"+dn, http.StatusSeeOther)
}

func (s *Server) handleCMRaw(w http.ResponseWriter, r *http.Request) {
	moc := r.URL.Query().Get("moc")
	dn := r.URL.Query().Get("dn")
	s.renderInline(w, "cm.html", pongo2.Context{
		"moc":  moc,
		"dn":   dn,
		"rows": []map[string]string{},
	})
}

func (s *Server) handleCMSet(w http.ResponseWriter, r *http.Request) {
	if s.deps.ReadOnly || s.deps.Applier == nil {
		http.Error(w, "read-only", http.StatusForbidden)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form: "+err.Error(), http.StatusBadRequest)
		return
	}
	moc := r.FormValue("moc")
	dn := r.FormValue("dn")
	attr := r.FormValue("attr")
	raw := r.FormValue("value")
	var val any
	if err := json.Unmarshal([]byte(raw), &val); err != nil {
		val = raw
	}
	if err := s.deps.Applier.ApplyCM(moc, dn, attr, val); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/cm?moc="+moc+"&dn="+dn, http.StatusSeeOther)
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	s.renderInline(w, "setup.html", pongo2.Context{})
}

func (s *Server) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.LogDefaultEntries
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= s.cfg.LogMaxEntries {
			limit = n
		}
	}
	filterModule := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("module")))
	filterLevel := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))
	var rows []map[string]any
	moduleSet := map[string]struct{}{}
	if s.deps.LogsRing != nil {
		for _, e := range s.deps.LogsRing.Tail(limit, time.Time{}) {
			moduleSet[strings.ToLower(e.Module)] = struct{}{}
			if filterModule != "" && !strings.EqualFold(e.Module, filterModule) {
				continue
			}
			if filterLevel != "" && e.Level != filterLevel {
				continue
			}
			rows = append(rows, map[string]any{
				"at":      e.At.Format(time.RFC3339),
				"level":   e.Level,
				"module":  e.Module,
				"message": e.Message,
			})
		}
	}
	modules := make([]string, 0, len(moduleSet))
	for m := range moduleSet {
		modules = append(modules, m)
	}
	sort.Strings(modules)
	ctx := pongo2.Context{
		"entries":      rows,
		"limit":        limit,
		"filterModule": filterModule,
		"filterLevel":  filterLevel,
		"modules":      modules,
	}
	if s.deps.LogFile != nil {
		ctx["file_path"] = s.deps.LogFile.Path()
		ctx["file_size"] = s.deps.LogFile.Size()
	}
	s.renderInline(w, "logs.html", ctx)
}

func (s *Server) handleLogsJSON(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.LogDefaultEntries
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= s.cfg.LogMaxEntries {
			limit = n
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if s.deps.LogsRing == nil {
		_ = json.NewEncoder(w).Encode([]LogEntry{})
		return
	}
	_ = json.NewEncoder(w).Encode(s.deps.LogsRing.Tail(limit, time.Time{}))
}

func (s *Server) handleDataplane(w http.ResponseWriter, r *http.Request) {
	s.renderInline(w, "dataplane.html", pongo2.Context{
		"ealRunning": false,
		"grandTotal": 0,
		"rows":       []map[string]any{},
	})
}
