// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package webservice is the SMO HTTP dashboard.
//
// SSR (Pongo2 templates + Chi router) — no separate frontend toolchain.
// Templates and CSS are embedded into the binary via embed.FS so the
// SMO ships as a single executable.
//
// Layout:
//
//	/                        — overview
//	/inventory/o-cloud       — O2dms VNF instances + O2ims resources
//	/inventory/managed       — topology-projected O1 components
//	/inventory/rics          — A1 RIC fan-out targets
//	/nonrtric/intents        — Non-RT RIC intents (CRUD)
//	/nonrtric/policies       — A1 policy status
//	/nonrtric/ei             — A1-EI Producer: offered EI types + jobs
//	/rapps                   — rApp registry
//	/nfo                     — NF Orchestrator state
//	/pm                      — PM KPI series
//	/fm                      — FM active alarms
//	/logs                    — log tail
//	/config                  — config viewer
//	/audit                   — audit trail
//	/healthz                 — liveness probe
//	/static/*                — embedded CSS/JS
package webservice

import (
	"context"
	"crypto/tls"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/libs/webui"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/protocolscope"
	"github.com/mmt/mmt-studio-gnb/smo/internal/radiocatalog"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

// Config — webservice HTTP listener.
type Config struct {
	ProtocolConnections protocolscope.Catalog
	ProtocolMSC         *runobs.MSCConfig
	ProtocolEvidence    *runobs.EvidenceConfig
	Enabled             bool
	ListenAddr          string
	// TLSCertFile + TLSKeyFile — when both set, the dashboard
	// serves over HTTPS (ListenAndServeTLS). Otherwise plain HTTP.
	TLSCertFile                   string
	TLSKeyFile                    string
	RequestTimeout                time.Duration
	ShortRequestTimeout           time.Duration
	TargetRequestTimeout          time.Duration
	TopologyFormMaxBytes          int64
	TopologyDeleteFormMaxBytes    int64
	LocalConfigProxyMaxBodyBytes  int64
	LocalConfigProxyTargetTimeout time.Duration
	ShutdownTimeout               time.Duration
	StreamHeartbeatInterval       time.Duration
	StreamBufferEntries           int
	LogDefaultEntries             int
	LogMaxEntries                 int
	ObservabilityRefreshInterval  time.Duration
	RadioCatalog                  radiocatalog.Catalog
	HTTPReadHeaderTimeout         time.Duration
	HTTPReadTimeout               time.Duration
	HTTPWriteTimeout              time.Duration
}

// Deps bundles every subsystem the dashboard reads from. Any field
// may be nil — the corresponding page renders an "unavailable" tile
// instead of crashing.
type Deps struct {
	LocalConfig       *configconsole.Manager
	LocalConfigName   string
	Targets           TargetsDep
	Topology          TopologyDep
	TopologyPreflight TopologyPreflightDep
	NfDeployment      NfDeploymentDep
	// O1Registrations are the NFs that announced their O1 endpoint; nil when
	// the receiver is not configured.
	O1Registrations O1RegistrationDep
	// O1Access is the SMO's NETCONF and vendor-surface access policy applied
	// to every registered NF.
	O1Access      o1.AccessConfig
	NonRTRIC      NonRTRICDep
	A1            A1Dep
	O1            O1Dep
	O2            O2Dep
	NFO           NFODep
	RApp          RAppDep
	OAM           OAMDep
	Logs          LogsDep
	CM            CMDep
	Intent        IntentDep
	Audit         AuditDep
	Auth          *auth.Authenticator
	StreamingPM   StreamingPMDep
	LogFile       LogFileDep
	Observability ObservabilityDep

	// CMReconcile is the entry-point the /cm "Refresh now" button
	// hits. Nil disables the button. Production binds it to
	// cmstore.Reconciler.Tick.
	CMReconcile func(context.Context)

	// A1Receiver is the A1 manager's inbound surface (policy status
	// notifications under /a1/status and the A1-EI Producer under
	// /A1-EI/v1), mounted only for the explicitly selected non-production
	// dashboard-auth-none profile. The AWS profile uses the A1-owned
	// bearer-protected loopback listener, so its public dashboard router
	// never mounts these routes.
	A1Receiver http.Handler

	// SMO process identity rendered in the page header.
	ServiceName string
	BuildSHA    string
	// SMOID is the SMO's identity (serviceOrchestrationId in the TE&IV record).
	SMOID string

	// ConfigSummary is rendered verbatim on /config. The host wires
	// whatever yaml.Marshal(cfg) produces.
	ConfigSummary string
}

// Server is the long-running HTTP front end.
type Server struct {
	cfg  Config
	deps Deps
	log  Logger

	tpl *pongo2.TemplateSet

	srvMu sync.Mutex
	srv   *http.Server

	localConfigTransport http.RoundTripper
	mscSlots             chan struct{}
	evidence             *evidenceStore
	liveLocks sync.Map // component id -> *sync.Mutex (live trace decode serialization)

	// Runtime introspection for /system pages — populated when the
	// SMO binds itself together at boot. Optional; nil/zero values
	// are rendered as "—".
	startedAt       time.Time
	configPaths     []labeledPath
	configIntervals []labeledInterval
}

// labeledPath is one row in the /system/config "Files" section.
type labeledPath struct {
	label, path string
}

// labeledInterval is one row in the /system/config "Intervals" section.
type labeledInterval struct {
	label string
	dur   time.Duration
}

// New constructs an unstarted Server. Pongo2 templates are loaded
// from the embedded FS at construction time so a startup error
// surfaces before the listener binds.
func New(cfg Config, deps Deps, log Logger) (*Server, error) {
	if deps.ServiceName == "" {
		return nil, errors.New("webservice: ServiceName is required")
	}
	if err := cfg.RadioCatalog.Validate(); err != nil {
		return nil, fmt.Errorf("webservice: radio catalog: %w", err)
	}
	if err := cfg.ProtocolMSC.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.ProtocolEvidence.Validate(); err != nil {
		return nil, err
	}
	if err := cfg.ProtocolConnections.Validate(); err != nil {
		return nil, err
	}
	if len(cfg.ProtocolConnections) > 0 && (cfg.ProtocolEvidence == nil || deps.Topology == nil) {
		return nil, errors.New("protocol_connections requires evidence configuration and canonical topology")
	}
	if cfg.ProtocolMSC != nil && cfg.ProtocolEvidence == nil {
		return nil, errors.New("protocol_msc requires protocol_evidence")
	}
	if deps.Observability != nil && cfg.ObservabilityRefreshInterval <= 0 {
		return nil, errors.New("webservice: ObservabilityRefreshInterval is required when observability is enabled")
	}
	if cfg.LogDefaultEntries <= 0 || cfg.LogMaxEntries < cfg.LogDefaultEntries {
		return nil, errors.New("webservice: explicit valid log entry limits are required")
	}
	if deps.Topology != nil && (cfg.TopologyFormMaxBytes <= 0 || cfg.TopologyDeleteFormMaxBytes <= 0) {
		return nil, errors.New("webservice: explicit positive topology form limits are required")
	}
	if deps.Topology != nil && (cfg.LocalConfigProxyMaxBodyBytes <= 0 || cfg.LocalConfigProxyTargetTimeout <= 0) {
		return nil, errors.New("webservice: explicit positive local configuration proxy limits are required")
	}
	if err := validateTLSFiles(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
		return nil, err
	}
	sub, err := fs.Sub(templateFS, "templates")
	if err != nil {
		return nil, err
	}
	loader := pongo2.NewFSLoader(sub)
	tpl := pongo2.NewSet("smo-webservice", loader)
	server := &Server{cfg: cfg, deps: deps, log: log, tpl: tpl, startedAt: time.Now()}
	if cfg.ProtocolMSC != nil {
		server.mscSlots = make(chan struct{}, cfg.ProtocolMSC.MaxConcurrent)
	}
	if cfg.ProtocolEvidence != nil {
		server.evidence = &evidenceStore{entries: make(map[string]evidenceEntry), slots: make(chan struct{}, cfg.ProtocolEvidence.MaxConcurrent), transport: newLocalConfigTransport(cfg.ProtocolEvidence.FetchTimeout)}
	}
	if deps.Topology != nil {
		server.localConfigTransport = newLocalConfigTransport(cfg.LocalConfigProxyTargetTimeout)
	}
	return server, nil
}

// SetIntrospection wires the /system/config view's "Files" and
// "Intervals" tables. Called from main.go after the SMO has resolved
// every effective path / interval so the page reflects what's
// actually running. Both args are optional — nil leaves the section
// empty.
func (s *Server) SetIntrospection(paths map[string]string, intervals map[string]time.Duration) {
	for k, v := range paths {
		s.configPaths = append(s.configPaths, labeledPath{label: k, path: v})
	}
	for k, v := range intervals {
		s.configIntervals = append(s.configIntervals, labeledInterval{label: k, dur: v})
	}
	sort.Slice(s.configPaths, func(i, j int) bool { return s.configPaths[i].label < s.configPaths[j].label })
	sort.Slice(s.configIntervals, func(i, j int) bool { return s.configIntervals[i].label < s.configIntervals[j].label })
}

// version returns the SMO build version. Today there's no compiled-in
// version string — wire one via `-ldflags` and replace this stub when
// we ship CI builds.
func (s *Server) version() string { return "dev" }
func (s *Server) build() string   { return "in-tree" }

// Start binds the listener and serves in the background.
func (s *Server) Start(ctx context.Context) error {
	if !s.cfg.Enabled {
		s.log.Infof("[ws] disabled")
		return nil
	}
	r := chi.NewRouter()
	s.installRoutes(r)
	// Wrap with authentication. When the authenticator is nil or in
	// mode "none" every request is admitted; the wrapper is still
	// useful because it stamps the principal into the context so
	// handlers can audit-log "who did it".
	var handler http.Handler = r
	if s.deps.Auth != nil {
		handler = s.deps.Auth.Middleware(r)
	}
	srv := &http.Server{
		Addr: s.cfg.ListenAddr, Handler: handler,
		ReadHeaderTimeout: s.cfg.HTTPReadHeaderTimeout,
		ReadTimeout:       s.cfg.HTTPReadTimeout,
		WriteTimeout:      s.cfg.HTTPWriteTimeout,
	}
	if s.cfg.TLSCertFile != "" {
		srv.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	s.srvMu.Lock()
	s.srv = srv
	s.srvMu.Unlock()
	go func() {
		if s.cfg.TLSCertFile != "" && s.cfg.TLSKeyFile != "" {
			s.log.Infof("[ws] listening on https://%s", s.cfg.ListenAddr)
			err := srv.ListenAndServeTLS(s.cfg.TLSCertFile, s.cfg.TLSKeyFile)
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				s.log.Warnf("[ws] ListenAndServeTLS: %v", err)
			}
			return
		}
		s.log.Infof("[ws] listening on %s", s.cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warnf("[ws] ListenAndServe: %v", err)
		}
	}()
	return nil
}

func validateTLSFiles(certFile, keyFile string) error {
	if (certFile == "") != (keyFile == "") {
		return errors.New("webservice: TLS certificate and key must be configured together")
	}
	if certFile == "" {
		return nil
	}
	if _, err := tls.LoadX509KeyPair(certFile, keyFile); err != nil {
		return fmt.Errorf("webservice: load TLS certificate/key: %w", err)
	}
	return nil
}

// Stop shuts the listener down with a short grace period.
func (s *Server) Stop() {
	s.srvMu.Lock()
	srv := s.srv
	s.srv = nil
	s.srvMu.Unlock()
	if srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

func (s *Server) installRoutes(r chi.Router) {
	r.Get("/healthz", s.handleHealth)
	r.Get("/", s.handleOverview)
	r.Get("/operations", s.handleEstateOperations)
	r.Get("/operations.json", s.handleEstateOperationsJSON)
	r.Get("/operations/smo/{name}", s.handleSMOOperationsDetail)
	r.Get("/operations/ric/{name}", s.handleRICOperationsDetail)
	r.Get("/operations/{kind}/{name}/protocols", s.handleSharedProtocols)
	r.Get("/operations/{kind}/{name}/log-control", s.handleLogControlWorkspace)
	r.Get("/operations/{kind}/{name}/log-storage", s.handleLogControlWorkspace)
	r.Handle("/operations/smo/{name}/local-config/*", http.HandlerFunc(s.handleOwnLocalConfig))
	r.Handle("/operations/components/{componentID}/local-config/*", http.HandlerFunc(s.handleLocalConfigProxy))
	r.Post("/protocol-traces/msc", s.handleProtocolMSC)
	r.Get("/operations/components/{componentID}/protocols/evidence", s.handleProtocolEvidence)

	// The A1 receiver (policy status notifications, A1-EI Producer) is
	// mounted here only for the explicit non-production dashboard-auth-none
	// profile. Production never sets this dependency; the handler itself
	// lives on a1.Manager — Deps.A1Receiver wires it up.
	if s.deps.A1Receiver != nil {
		r.Handle("/a1/status/*", s.deps.A1Receiver)
		r.Handle("/A1-EI/v1/*", s.deps.A1Receiver)
	}

	r.Route("/inventory", func(r chi.Router) {
		// Network inventory (sites / equipment / software / licenses)
		// — operator-owned asset registry, file-backed seed.
		r.Get("/", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/inventory/o-cloud", http.StatusSeeOther)
		})
		// O-Cloud / NFO views — O2ims + O2dms sourced.
		r.Get("/o-cloud", s.handleInventoryOCloud)
		r.Get("/managed", s.handleInventoryManaged)
		r.Get("/rics", s.handleInventoryRICs)
		// Topology & inventory shaped by the local O-RAN TE&IV data model.
		r.Get("/teiv", s.handleInventoryTEIV)
		r.Get("/teiv.json", s.handleInventoryTEIVJSON)
	})

	r.Route("/targets", func(r chi.Router) {
		r.Get("/{name}/cm", s.handleTargetCM)
	})

	r.Route("/nonrtric", func(r chi.Router) {
		r.Get("/intents", s.handleIntents)
		r.Post("/intents", s.handleIntentCreate)
		r.Post("/intents/{id}/delete", s.handleIntentDelete)
		r.Get("/policies", s.handlePolicies)
		r.Get("/policytypes", s.handlePolicyTypes)
		r.Get("/ei", s.handleEI)
	})

	r.Route("/rapps", func(r chi.Router) {
		r.Get("/", s.handleRApps)
		r.Post("/register", s.handleRAppRegister)
		r.Post("/publish", s.handleRAppPublish)
		r.Post("/{id}/unregister", s.handleRAppUnregister)
		r.Post("/token/{token}/revoke", s.handleRAppRevoke)
	})

	r.Route("/system", func(r chi.Router) {
		r.Get("/", s.handleSystemOverview)
		r.Get("/config", s.handleSystemConfig)
		r.Get("/audit", s.handleSystemAudit)
	})

	r.Route("/gnb", func(r chi.Router) {
		r.Get("/", s.handleGNBList)
		r.Get("/new", s.handleGNBCreateForm)
		r.Post("/", s.handleGNBCreate)
		r.Get("/{id}", s.handleGNBDetail)
		r.Get("/{id}/edit", s.handleGNBEditForm)
		r.Post("/{id}/edit", s.handleGNBEdit)
		r.Get("/{id}/delete", s.handleGNBDeleteForm)
		r.Post("/{id}/delete", s.handleGNBDelete)
		r.Post("/{id}/start", s.handleGNBStart)
		r.Post("/{id}/stop", s.handleGNBStop)
		r.Get("/{id}/operations.json", s.handleGNBOperationsJSON)
		r.Get("/{id}/logs.json", s.handleGNBLogsJSON)
		r.Get("/{id}/diagnostics", s.handleGNBDiagnostics)
		r.Get("/{id}/trace", s.handleLiveTracePage)
		r.Get("/{id}/trace/interfaces", s.handleLiveTraceInterfaces)
		r.Get("/{id}/trace/stream.sse", s.handleLiveTraceStream)
		r.Get("/{id}/trace/packet", s.handleLiveTracePacket)
		r.Post("/{id}/trace/interfaces/{componentID}/{stream}/{action}", s.handleLiveTraceControl)
		r.Get("/{id}/protocols", s.handleGNBProtocols)
		r.Get("/{id}/components/{componentID}/protocols", s.handleComponentProtocols)
		r.Get("/{id}/components/{componentID}/log-control", s.handleLogControlWorkspace)
		r.Get("/{id}/components/{componentID}/log-storage", s.handleLogControlWorkspace)
		r.Get("/{id}/components/{componentID}/protocols/evidence", s.handleProtocolEvidence)
		r.Get("/{id}/configuration", s.handleGNBConfiguration)
		r.Get("/{id}/configuration.json", s.handleGNBConfigurationJSON)
		r.Get("/{id}/components/{componentID}", s.handleGNBComponent)
		r.Get("/{id}/components/{componentID}/operations.json", s.handleGNBComponentOperationsJSON)
		r.Get("/{id}/components/{componentID}/logs.json", s.handleGNBComponentLogsJSON)
		r.Handle("/{id}/components/{componentID}/local-config/*", http.HandlerFunc(s.handleLocalConfigProxy))
		r.Get("/{id}/cells/{target}/{cellid}/edit", s.handleGNBCellEdit)
		r.Post("/{id}/cells/{target}/{cellid}/edit", s.handleGNBCellEditPost)
		r.Post("/{id}/cells/{target}/{cellid}/slices/add", s.handleGNBSliceAdd)
		r.Post("/{id}/cells/{target}/{cellid}/slices/remove", s.handleGNBSliceRemove)
	})

	r.Route("/cm", func(r chi.Router) {
		r.Get("/", s.handleCMList)
		r.Post("/refresh", s.handleCMRefresh)
	})

	r.Route("/intent", func(r chi.Router) {
		r.Get("/", s.handleIntentList)
		r.Get("/{name}", s.handleIntentEdit)
		r.Post("/{name}", s.handleIntentSave)
		r.Post("/{name}/apply", s.handleIntentApply)
		r.Post("/{name}/delete", s.handleDesiredIntentDelete)
	})

	r.Route("/nfo", func(r chi.Router) {
		r.Get("/", s.handleNFO)
		r.Post("/declare", s.handleNFODeclare)
		r.Post("/{name}/delete", s.handleNFODelete)
	})
	r.Get("/pm", s.handlePM)
	r.Get("/pm/stream", s.handleStreamPMPage)
	r.Get("/pm/stream.sse", s.handleStreamPM)
	r.Get("/fm", s.handleFM)
	r.Get("/logs", s.handleLogs)
	r.Get("/config", s.handleConfig)
	r.Get("/audit", s.handleAudit)

	r.Get("/static/field-completion.js", webui.Completion)
	r.Get("/static/protocol-suggestions.js", webui.ProtocolSuggestions)
	r.Get("/static/protocol-filters.json", webui.ProtocolFilters)
	staticSub, err := fs.Sub(staticFS, "static")
	if err == nil {
		r.Handle("/static/*", http.StripPrefix("/static/", http.FileServer(http.FS(staticSub))))
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	if s.deps.OAM != nil && !s.deps.OAM.Healthy() {
		http.Error(w, "unhealthy", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// render is the common Pongo2 dispatch path: loads `name`, merges
// `ctx` with the global header context (service + build + nav), and
// writes the result. Errors render the bare error inline so a
// template syntax issue surfaces in the browser instead of 500.
func (s *Server) render(w http.ResponseWriter, name, active string, ctx pongo2.Context) {
	tpl, err := s.tpl.FromFile(name)
	if err != nil {
		s.log.Warnf("[ws] template %s: %v", name, err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if ctx == nil {
		ctx = pongo2.Context{}
	}
	ctx["service"] = s.deps.ServiceName
	ctx["build_sha"] = s.deps.BuildSHA
	ctx["active"] = active
	ctx["nav"] = navItems
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tpl.ExecuteWriter(ctx, w); err != nil {
		s.log.Warnf("[ws] render %s: %v", name, err)
	}
}

// navItems drives the left sidebar. Grouped by domain so operators
// locate pages by mental model rather than scanning a flat list.
// The `active` key on each page template matches an item's "key" to
// highlight the current selection.
var navItems = []map[string]any{
	{"group": "Operations", "items": []map[string]string{
		{"key": "overview", "label": "Overview", "href": "/", "icon": "bi-speedometer2"},
		{"key": "operations", "label": "Estate Operations", "href": "/operations", "icon": "bi-diagram-3"},
		{"key": "gnb", "label": "gNB", "href": "/gnb/", "icon": "bi-broadcast"},
		{"key": "logs", "label": "SMO logs", "href": "/logs", "icon": "bi-journal-text"},
	}},
	{"group": "Inventory", "items": []map[string]string{
		{"key": "inventory-o-cloud", "label": "O-Cloud", "href": "/inventory/o-cloud", "icon": "bi-cloud"},
		{"key": "inventory-managed", "label": "Managed", "href": "/inventory/managed", "icon": "bi-diagram-3"},
		{"key": "inventory-rics", "label": "Near-RT RICs", "href": "/inventory/rics", "icon": "bi-cpu"},
	}},
	{"group": "Policy", "items": []map[string]string{
		{"key": "intent", "label": "Intent", "href": "/intent/", "icon": "bi-bullseye"},
		{"key": "nonrtric-intents", "label": "Intents", "href": "/nonrtric/intents", "icon": "bi-bullseye"},
		{"key": "nonrtric-policies", "label": "Policies", "href": "/nonrtric/policies", "icon": "bi-shield-check"},
		{"key": "nonrtric-policytypes", "label": "Policy Types", "href": "/nonrtric/policytypes", "icon": "bi-tags"},
		{"key": "nonrtric-ei", "label": "Enrichment", "href": "/nonrtric/ei", "icon": "bi-database"},
	}},
	{"group": "Apps", "items": []map[string]string{
		{"key": "rapps", "label": "rApps", "href": "/rapps", "icon": "bi-app-indicator"},
		{"key": "nfo", "label": "NFO", "href": "/nfo", "icon": "bi-gear-wide-connected"},
	}},
	{"group": "Observability", "items": []map[string]string{
		{"key": "pm", "label": "PM", "href": "/pm", "icon": "bi-bar-chart"},
		{"key": "fm", "label": "FM", "href": "/fm", "icon": "bi-exclamation-triangle"},
		{"key": "pm-stream", "label": "Live KPI stream", "href": "/pm/stream", "icon": "bi-activity"},
	}},
	{"group": "System", "items": []map[string]string{
		{"key": "system", "label": "System", "href": "/system/", "icon": "bi-sliders"},
		{"key": "cm", "label": "CM Cache", "href": "/cm/", "icon": "bi-archive"},
		{"key": "config", "label": "Config", "href": "/config", "icon": "bi-sliders"},
		{"key": "audit", "label": "Audit", "href": "/audit", "icon": "bi-clipboard-check"},
	}},
}
