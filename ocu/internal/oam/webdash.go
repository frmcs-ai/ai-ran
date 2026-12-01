// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
)

//go:embed dashtemplates/*.html
var dashFS embed.FS

// DashConfig is the dashboard bind + identity.
type DashConfig struct {
	BindAddr          string
	NodeName          string // e.g. "ocu1" or "ocu1-up"
	NodeKind          string // "CU-CP" or "CU-UP"
	Role              string // explicit operational identity: o-cu-cp or o-cu-up
	BuildSHA          string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
	LogDefaultEntries int
	LogMaxEntries     int
}

// LogFileSink is the optional disk log sink the /logs page
// surfaces (file path, size, Clear button). libs/logger.FileSink
// satisfies it.
type LogFileSink interface {
	Path() string
	Size() int64
	Clear() error
}

// DashServer is the OCU vendor dashboard — lightweight HTML
// rendering of counters, alarms, association state, logs.
// Mirrors the ODU :5080 dashboard pattern at a smaller scale.
type DashServer struct {
	cfg             DashConfig
	src             CounterSource
	store           *AlarmStore
	logRing         *LogRing
	logFile         LogFileSink
	effectiveConfig any
	localConfig     *configconsole.Manager
	capture         *runobs.Manager
	ues             UESource
	bearers         BearerSource
	slices          SliceSource
	log             Logger
	tpls            map[string]*template.Template
	srv             *http.Server
}

// SliceSource is the optional surface that feeds /slices.
// Implemented by ocu/internal/sliceadm.Table.
type SliceSource interface {
	Snapshot() []slicepkg.Snapshot
}

// SetSlices binds the per-S-NSSAI snapshot source. Safe to call
// after NewDashServer; nil src clears the binding.
func (s *DashServer) SetSlices(src SliceSource) {
	s.slices = src
}

// UESource is the optional surface that feeds /ues. Implemented by
// the F1AP CU Manager (ocu/internal/f1ap.Manager.UEsSnapshot
// satisfies this).
type UESource interface {
	UEsSnapshot() []UERow
}

// BearerSource is the optional surface that feeds /bearers.
// Implemented by ocu/internal/e1ap.Manager.BearersSnapshot.
type BearerSource interface {
	BearersSnapshot() []BearerRow
}

// UERow is the dashboard-friendly projection of a CU-CP F1AP UE.
// String fields are pre-formatted so the template doesn't need
// helpers.
type UERow struct {
	CUUE  uint32
	DUUE  uint32
	State string
	Assoc uint64
}

// BearerRow is the dashboard-friendly projection of an E1AP bearer.
type BearerRow struct {
	CUCPUEID uint32
	CUUPUEID uint32
	State    string
}

// SetUEs wires the F1AP UE source so /ues renders the live table.
func (s *DashServer) SetUEs(u UESource) { s.ues = u }

// SetBearers wires the E1AP bearer source so /bearers renders.
func (s *DashServer) SetBearers(b BearerSource) { s.bearers = b }

// SetLogRing wires the in-memory log ring so /logs has content.
func (s *DashServer) SetLogRing(r *LogRing) { s.logRing = r }

// SetLogFile wires the disk log sink so /logs shows file info +
// Clear All button.
func (s *DashServer) SetLogFile(f LogFileSink) { s.logFile = f }

// SetEffectiveConfig binds the typed configuration resolved by this process.
// Start refuses to publish a dashboard without it.
func (s *DashServer) SetEffectiveConfig(cfg any) { s.effectiveConfig = cfg }

// SetLocalConfig mounts the private, lease-controlled local startup
// configuration console. It never exposes a remote hot-apply path.
func (s *DashServer) SetLocalConfig(manager *configconsole.Manager) { s.localConfig = manager }

// SetCapture mounts a component-local capture/decode agent. The maintenance
// console authorizes mutations; artifacts never move into this dashboard.
func (s *DashServer) SetCapture(manager *runobs.Manager) { s.capture = manager }

// NewDashServer wires the dashboard. CounterSource and AlarmStore
// may be nil — the corresponding pages render an "unavailable"
// placeholder instead of crashing.
//
// We pre-build one *template.Template per page (instead of
// merging every page into a single tree) because each page file
// defines a `{{define "content"}}` block — they would otherwise
// collide and the alphabetical-last one would always win. Each
// per-page template parses _layout.html + that one page's
// content block so "content" resolves correctly.
func NewDashServer(cfg DashConfig, src CounterSource, store *AlarmStore, log Logger) (*DashServer, error) {
	if cfg.BindAddr == "" || cfg.NodeName == "" || cfg.NodeKind == "" || cfg.Role == "" ||
		cfg.ReadHeaderTimeout <= 0 || cfg.ReadTimeout <= 0 ||
		cfg.WriteTimeout <= 0 || cfg.IdleTimeout <= 0 || cfg.ShutdownTimeout <= 0 ||
		cfg.LogDefaultEntries <= 0 || cfg.LogMaxEntries < cfg.LogDefaultEntries {
		return nil, fmt.Errorf("oam dashboard: identity, bind, timeouts, and log limits are required")
	}
	pages := []string{"overview", "counters", "alarms", "logs", "ues", "bearers", "slices"}
	funcs := template.FuncMap{"lower": strings.ToLower}
	tpls := make(map[string]*template.Template, len(pages))
	for _, p := range pages {
		t := template.New(p).Funcs(funcs)
		t, err := t.ParseFS(dashFS, "dashtemplates/_layout.html", "dashtemplates/"+p+".html")
		if err != nil {
			return nil, fmt.Errorf("oam dashboard parse %s: %w", p, err)
		}
		tpls[p] = t
	}
	return &DashServer{cfg: cfg, src: src, store: store, log: log, tpls: tpls}, nil
}

// Start binds the listener + serves on a goroutine.
func (s *DashServer) Start(ctx context.Context) error {
	if s.effectiveConfig == nil {
		return fmt.Errorf("oam dashboard: effective config is required")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleOverview)
	mux.HandleFunc("/counters", s.handleCounters)
	mux.HandleFunc("/alarms", s.handleAlarms)
	mux.HandleFunc("/logs", s.handleLogs)
	mux.HandleFunc("/ues", s.handleUEs)
	mux.HandleFunc("/bearers", s.handleBearers)
	mux.HandleFunc("/slices", s.handleSlices)
	mux.HandleFunc("/api/healthz", s.handleHealthz)
	mux.HandleFunc("/api/counters", s.apiCounters)
	mux.HandleFunc("/api/alarms", s.apiAlarms)
	mux.HandleFunc("/api/logs", s.apiLogs)
	mux.HandleFunc("/api/slices", s.apiSlices)
	mux.HandleFunc("/api/v1/observability", s.handleObservability)
	mux.HandleFunc("/api/v1/effective-config", s.handleEffectiveConfig)
	if s.localConfig != nil {
		if s.capture != nil {
			capture := s.localConfig.AuthorizedOperations(s.capture.Handler())
			mux.Handle("/local-config/capture", http.RedirectHandler("/local-config/capture/", http.StatusPermanentRedirect))
			mux.Handle("/local-config/capture/", http.StripPrefix("/local-config/capture", capture))
		}
		mux.Handle("/local-config", http.RedirectHandler("/local-config/", http.StatusPermanentRedirect))
		mux.Handle("/local-config/", http.StripPrefix("/local-config", s.localConfig.Handler()))
	}
	s.srv = &http.Server{
		Addr:              s.cfg.BindAddr,
		Handler:           mux,
		ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
		ReadTimeout:       s.cfg.ReadTimeout,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       s.cfg.IdleTimeout,
	}
	go func() {
		if s.log != nil {
			s.log.Infof("[oam.dash] %s listening on %s", s.cfg.NodeName, s.cfg.BindAddr)
		}
		if err := s.srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			if s.log != nil {
				s.log.Warnf("[oam.dash] %v", err)
			}
		}
	}()
	return nil
}

func (s *DashServer) handleEffectiveConfig(w http.ResponseWriter, r *http.Request) {
	effectiveconfig.ServeHTTP(w, r, s.cfg.NodeName, s.cfg.Role, s.effectiveConfig)
}

// Stop shuts down with the configured grace period.
func (s *DashServer) Stop() {
	if s.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.ShutdownTimeout)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
}

func (s *DashServer) render(w http.ResponseWriter, page string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	data["Node"] = s.cfg.NodeName
	data["Kind"] = s.cfg.NodeKind
	data["BuildSHA"] = s.cfg.BuildSHA
	data["Page"] = page
	data["At"] = time.Now().Format("15:04:05")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	t, ok := s.tpls[page]
	if !ok {
		http.NotFound(w, nil)
		return
	}
	// Execute the page template — its `{{template "_layout" .}}`
	// invokes _layout, which calls `{{template "content" .}}`. The
	// per-page Template tree ensures that content resolves to this
	// page's block, not whichever was parsed last.
	if err := t.ExecuteTemplate(w, page+".html", data); err != nil {
		if s.log != nil {
			s.log.Warnf("[oam.dash] render %s: %v", page, err)
		}
	}
}

func (s *DashServer) handleOverview(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	counterCount := 0
	alarmCount := 0
	if s.src != nil {
		counterCount = len(s.src.Snapshot())
	}
	if s.store != nil {
		alarmCount = len(s.store.Snapshot())
	}
	s.render(w, "overview", map[string]any{
		"CounterCount": counterCount,
		"AlarmCount":   alarmCount,
	})
}

func (s *DashServer) handleCounters(w http.ResponseWriter, _ *http.Request) {
	groups := groupCounters(s.src)
	s.render(w, "counters", map[string]any{"Groups": groups})
}

// counterGroup keys to display name + ordered slice of expected
// counter names. Names not in any group fall into the "Other"
// bucket so new counters appear automatically.
var counterGroups = []struct {
	Label string
	Names []string
}{
	{"RRC", []string{"RRCConnEstabAttempts", "RRCConnEstabSuccess", "RRCConnEstabFailures", "RRCConnActive"}},
	{"Handover", []string{"HOAttempts", "HOSuccess", "HOFailures", "HOCancelled"}},
	{"URLLC", []string{"URLLCBearersActive", "URLLCFlowsTotal", "URLLCPDCPDuplicationActive", "ARPPreemptionsTotal"}},
	{"Association", []string{"NGAssociationUp", "XnAssociationUp", "F1AssociationUp", "E1AssociationUp", "E2AssociationUp"}},
	{"FSM errors", []string{"F1APUeFSMErrors", "NGAPUeFSMErrors", "E1APBearerFSMErrors", "E2APSubFSMErrors", "XnAPHoFSMErrors"}},
	{"E2SM-RC", []string{"RCControlReceived", "RCControlAcked", "RCControlRejected", "RCHandoverTriggered", "RCQoSModified", "RCCHOPrepRequested"}},
	{"CHO", []string{"CHOPrepStarted", "CHOCandidatesReady", "CHOExecutionTriggered", "CHOSiblingsCancelled", "CHOExpired", "CHOErrors"}},
	{"MIoT", []string{"MIoTBearersActive", "MIoTFlowsTotal", "RedCapUEsActive"}},
	{"Slice admission", []string{"SliceUERejected", "SliceFlowsRejected", "SliceBearersRejected"}},
}

func groupCounters(src CounterSource) []map[string]any {
	if src == nil {
		return nil
	}
	snap := src.Snapshot()
	seen := make(map[string]bool, len(snap))
	out := make([]map[string]any, 0, len(counterGroups)+1)
	for _, g := range counterGroups {
		rows := make([]map[string]any, 0, len(g.Names))
		for _, name := range g.Names {
			if v, ok := snap[name]; ok {
				rows = append(rows, map[string]any{"Name": name, "Value": v})
				seen[name] = true
			}
		}
		if len(rows) == 0 {
			continue
		}
		out = append(out, map[string]any{"Label": g.Label, "Rows": rows})
	}
	// Spillover bucket — anything we haven't accounted for.
	other := make([]string, 0)
	for k := range snap {
		if !seen[k] {
			other = append(other, k)
		}
	}
	sort.Strings(other)
	if len(other) > 0 {
		rows := make([]map[string]any, 0, len(other))
		for _, k := range other {
			rows = append(rows, map[string]any{"Name": k, "Value": snap[k]})
		}
		out = append(out, map[string]any{"Label": "Other", "Rows": rows})
	}
	return out
}

func (s *DashServer) handleAlarms(w http.ResponseWriter, _ *http.Request) {
	alarms := []FMAlarm{}
	if s.store != nil {
		alarms = s.store.Snapshot()
		sort.Slice(alarms, func(i, j int) bool {
			return alarms[i].At.After(alarms[j].At)
		})
	}
	s.render(w, "alarms", map[string]any{"Alarms": alarms})
}

// API endpoints — JSON for scripts + dashboard refresh.

func (s *DashServer) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "ok",
		"node":   s.cfg.NodeName,
		"kind":   s.cfg.NodeKind,
		"build":  s.cfg.BuildSHA,
		"time":   time.Now().UTC().Format(time.RFC3339),
	})
}

func (s *DashServer) apiCounters(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.src == nil {
		_ = json.NewEncoder(w).Encode(map[string]uint64{})
		return
	}
	_ = json.NewEncoder(w).Encode(s.src.Snapshot())
}

func (s *DashServer) apiAlarms(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.store == nil {
		_ = json.NewEncoder(w).Encode([]any{})
		return
	}
	_ = json.NewEncoder(w).Encode(s.store.Snapshot())
}

func (s *DashServer) handleLogs(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.LogDefaultEntries
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= s.cfg.LogMaxEntries {
			limit = n
		}
	}
	filterModule := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("module")))
	filterLevel := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("level")))

	entries := []LogEntry{}
	moduleSet := map[string]struct{}{}
	if s.logRing != nil {
		for _, e := range s.logRing.Tail(limit, time.Time{}) {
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
	modules := make([]string, 0, len(moduleSet))
	for m := range moduleSet {
		modules = append(modules, m)
	}
	sort.Strings(modules)
	data := map[string]any{
		"Entries":      entries,
		"Limit":        limit,
		"FilterModule": filterModule,
		"FilterLevel":  filterLevel,
		"Modules":      modules,
	}
	if s.logFile != nil {
		data["FilePath"] = s.logFile.Path()
		data["FileSize"] = s.logFile.Size()
	}
	s.render(w, "logs", data)
}

func (s *DashServer) apiLogs(w http.ResponseWriter, r *http.Request) {
	limit := s.cfg.LogDefaultEntries
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= s.cfg.LogMaxEntries {
			limit = n
		}
	}
	w.Header().Set("Content-Type", "application/json")
	if s.logRing == nil {
		_ = json.NewEncoder(w).Encode([]any{})
		return
	}
	_ = json.NewEncoder(w).Encode(s.logRing.Tail(limit, time.Time{}))
}

// handleUEs renders the /ues page — F1AP CU UE table with FSM
// state.
func (s *DashServer) handleUEs(w http.ResponseWriter, _ *http.Request) {
	var ues []UERow
	if s.ues != nil {
		ues = s.ues.UEsSnapshot()
	}
	s.render(w, "ues", map[string]any{"ues": ues})
}

// handleBearers renders the /bearers page — E1AP bearer table
// with FSM state.
func (s *DashServer) handleBearers(w http.ResponseWriter, _ *http.Request) {
	var bearers []BearerRow
	if s.bearers != nil {
		bearers = s.bearers.BearersSnapshot()
	}
	s.render(w, "bearers", map[string]any{"bearers": bearers})
}

// handleSlices renders the /slices page — per-S-NSSAI snapshot
// from Orchestrator.Slices() for admission visibility.
func (s *DashServer) handleSlices(w http.ResponseWriter, _ *http.Request) {
	rows := sliceRowsFor(s.slices)
	s.render(w, "slices", map[string]any{"slices": rows})
}

// apiSlices is the JSON twin of handleSlices for xApps + scripts.
func (s *DashServer) apiSlices(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sliceRowsFor(s.slices))
}

// sliceRow is the dashboard-friendly view of one slice snapshot.
type sliceRow struct {
	Label      string `json:"label"`
	SST        uint8  `json:"sst"`
	SD         uint32 `json:"sd"`
	SDPresent  bool   `json:"sd_present"`
	UEs        int32  `json:"ues"`
	UEsMax     int32  `json:"ues_max"`
	Bearers    int32  `json:"bearers"`
	BearersMax int32  `json:"bearers_max"`
	Flows      int32  `json:"flows"`
	FlowsMax   int32  `json:"flows_max"`
	UEUtilPct  int    `json:"ue_util_pct"`
}

func sliceRowsFor(src SliceSource) []sliceRow {
	if src == nil {
		return nil
	}
	snaps := src.Snapshot()
	sort.Slice(snaps, func(i, j int) bool {
		if snaps[i].Key.SST != snaps[j].Key.SST {
			return snaps[i].Key.SST < snaps[j].Key.SST
		}
		return snaps[i].Key.SD < snaps[j].Key.SD
	})
	rows := make([]sliceRow, 0, len(snaps))
	for _, sn := range snaps {
		util := 0
		if sn.Budget.MaxUEs > 0 {
			util = int(int64(sn.UEs) * 100 / int64(sn.Budget.MaxUEs))
		}
		rows = append(rows, sliceRow{
			Label:      sliceLabel(sn.Key),
			SST:        sn.Key.SST,
			SD:         sn.Key.SD,
			SDPresent:  sn.Key.SDPresent,
			UEs:        sn.UEs,
			UEsMax:     sn.Budget.MaxUEs,
			Bearers:    sn.Bearers,
			BearersMax: sn.Budget.MaxBearers,
			Flows:      sn.Flows,
			FlowsMax:   sn.Budget.MaxFlows,
			UEUtilPct:  util,
		})
	}
	return rows
}

// sliceLabel returns a friendly per-slice tag for the dashboard:
// "eMBB", "URLLC", "MIoT", "V2X", "HMTC", "HDLLC", "GBRSS", or the SST-SD key for other
// numeric SSTs.
func sliceLabel(k slicepkg.Key) string {
	switch k.SST {
	case slicepkg.SSTEMBB:
		return "eMBB"
	case slicepkg.SSTURLLC:
		return "URLLC"
	case slicepkg.SSTMIoT:
		return "MIoT"
	case slicepkg.SSTV2X:
		return "V2X"
	case slicepkg.SSTHMTC:
		return "HMTC"
	case slicepkg.SSTHDLLC:
		return "HDLLC"
	case slicepkg.SSTGBRSS:
		return "GBRSS"
	}
	return k.String()
}
