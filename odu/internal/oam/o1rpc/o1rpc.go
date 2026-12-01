// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package o1rpc — REST/JSON-RPC sibling to the NETCONF O1 surface.
//
// Two consumers need it:
//   - HTTP-only clients (vendor SDKs, scripts) that don't want SSH.
//   - The webservice dashboard for quick polling of FM/PM/CM state.
//
// Routes:
//
//	GET /cm                — datastore.SerializeRunning (XML body)
//	GET /pm                — pm.Collector.History
//	GET /pm/latest         — last sample only
//	GET /fm                — fm.Store.Snapshot
//	GET /healthz           — liveness
package o1rpc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/fm"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/gnb"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/odu/internal/oam/pm"
)

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Config — REST listener bind.
type Config struct {
	ListenAddr        string
	BearerTokenFile   string
	ReadHeaderTimeout time.Duration
	ReadTimeout       time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
	ShutdownTimeout   time.Duration
	// MaxHeaderBytes is local HTTP denial-of-service policy; it is not part
	// of the checked-in O1 information model.
	MaxHeaderBytes int
	// MetricsNodeIdentity labels this O-DU's exported metrics. It is local
	// deployment identity and has no code-owned fallback.
	MetricsNodeIdentity string
}

// Server is the REST/JSON-RPC sibling to the NETCONF endpoint.
type Server struct {
	cfg Config
	log Logger

	ds          *netconf.Datastore
	bearerToken string
	pm          *pm.Collector
	fm          *fm.Store
	gnb         gnb.ProductInfoSource

	// Ph 68 — /metrics + aggregated /healthz (see metrics.go).
	metrics MetricsSource
	health  healthDeps

	srvMu sync.Mutex
	srv   *http.Server
}

// New constructs an unstarted authenticated Server.
func New(cfg Config, ds *netconf.Datastore, pmC *pm.Collector, fmS *fm.Store, log Logger) (*Server, error) {
	if strings.TrimSpace(cfg.ListenAddr) == "" {
		return nil, errors.New("o1rpc: listen address is required")
	}
	if cfg.ReadHeaderTimeout <= 0 || cfg.ReadTimeout <= 0 || cfg.WriteTimeout <= 0 ||
		cfg.IdleTimeout <= 0 || cfg.ShutdownTimeout <= 0 {
		return nil, errors.New("o1rpc: all HTTP and shutdown timeouts must be greater than zero")
	}
	if cfg.MaxHeaderBytes <= 0 {
		return nil, errors.New("o1rpc: max header bytes must be greater than zero")
	}
	path := strings.TrimSpace(cfg.BearerTokenFile)
	if strings.TrimSpace(cfg.MetricsNodeIdentity) == "" {
		return nil, errors.New("o1rpc: metrics node identity is required")
	}
	if path == "" {
		return nil, errors.New("o1rpc: bearer token file is required")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("o1rpc: read bearer token file: %w", err)
	}
	token := strings.TrimSpace(string(raw))
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return nil, errors.New("o1rpc: bearer token must be a single non-whitespace value of at least 32 bytes")
	}
	return &Server{cfg: cfg, log: log, ds: ds, pm: pmC, fm: fmS, bearerToken: token}, nil
}

// SetGNBSource wires the optional GNB diagnostics source. Pass nil to
// disable the /gnb endpoints.
func (s *Server) SetGNBSource(src gnb.ProductInfoSource) {
	s.gnb = src
}

// Start binds the listener and serves in the background.
func (s *Server) Start(ctx context.Context) error {
	r := chi.NewRouter()
	r.Use(s.authenticate)
	r.Get("/healthz", s.handleHealth)
	r.Get("/metrics", s.handleMetrics)
	r.Get("/cm", s.handleCM)
	r.Get("/pm", s.handlePM)
	r.Get("/pm/latest", s.handlePMLatest)
	r.Get("/fm", s.handleFM)
	r.Get("/gnb/product-info", s.handleProductInfo)

	srv := &http.Server{
		Addr:              s.cfg.ListenAddr,
		Handler:           r,
		ReadHeaderTimeout: s.cfg.ReadHeaderTimeout,
		ReadTimeout:       s.cfg.ReadTimeout,
		WriteTimeout:      s.cfg.WriteTimeout,
		IdleTimeout:       s.cfg.IdleTimeout,
		MaxHeaderBytes:    s.cfg.MaxHeaderBytes,
	}
	ln, err := net.Listen("tcp", s.cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("o1rpc: listen %s: %w", s.cfg.ListenAddr, err)
	}
	s.srvMu.Lock()
	s.srv = srv
	s.srvMu.Unlock()
	go func() {
		s.log.Infof("[o1rpc] listening on %s", ln.Addr())
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warnf("[o1rpc] Serve: %v", err)
		}
	}()
	return nil
}

// Stop shuts down with a short grace.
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
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const prefix = "Bearer "
		header := r.Header.Get("Authorization")
		if !strings.HasPrefix(header, prefix) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		presented := strings.TrimPrefix(header, prefix)
		if subtle.ConstantTimeCompare([]byte(presented), []byte(s.bearerToken)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ───── handlers ───────────────────────────────────────────────────

func (s *Server) handleCM(w http.ResponseWriter, r *http.Request) {
	if s.ds == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	body, err := s.ds.SerializeRunning()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(body))
}

func (s *Server) handlePM(w http.ResponseWriter, r *http.Request) {
	if s.pm == nil {
		writeJSON(w, []pm.Reading{})
		return
	}
	writeJSON(w, s.pm.History())
}

func (s *Server) handlePMLatest(w http.ResponseWriter, r *http.Request) {
	if s.pm == nil {
		writeJSON(w, pm.Reading{})
		return
	}
	h := s.pm.History()
	if len(h) == 0 {
		writeJSON(w, pm.Reading{})
		return
	}
	writeJSON(w, h[len(h)-1])
}

func (s *Server) handleFM(w http.ResponseWriter, r *http.Request) {
	if s.fm == nil {
		writeJSON(w, []fm.Alarm{})
		return
	}
	writeJSON(w, s.fm.Snapshot())
}

// handleProductInfo surfaces gnb/product_info — vendor / build / EEPROM
// data. Empty source returns 204 so callers can probe cheaply.
func (s *Server) handleProductInfo(w http.ResponseWriter, r *http.Request) {
	if s.gnb == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, gnb.ProductInfoOf(s.gnb))
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
