// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Server produces the three O2 APIs of this O-Cloud at one apiRoot.
type Server struct {
	Config      Config
	Durations   Durations
	Packages    map[string]Package
	Units       UnitController
	Sender      CallbackSender
	BearerToken string
	Now         func() time.Time
	Log         func(format string, args ...any)

	store store
	// mu serializes durable mutations and the alarm evaluation; unit
	// control commands run outside it.
	mu sync.Mutex
	// running marks VNF LCM operation occurrences being executed by this
	// process so a restart can tell them from ones it must recover.
	running map[string]bool
}

// NewServer validates the wiring.
func NewServer(config Config, durations Durations, packages map[string]Package, units UnitController, sender CallbackSender, bearerToken string, log func(string, ...any)) (*Server, error) {
	if units == nil || sender == nil || !filepath.IsAbs(config.Vendor.StateDirectory) {
		return nil, errors.New("the deployment manager needs a unit controller, a callback sender and an absolute state directory")
	}
	for vnfdID, pkg := range packages {
		if pkg.VnfdID != vnfdID {
			return nil, errors.New("package registered as " + vnfdID + " declares vnfdId " + pkg.VnfdID)
		}
	}
	for _, registered := range config.VnfPackages {
		if _, ok := packages[registered.VnfdID]; !ok {
			return nil, errors.New("registered package " + registered.VnfdID + " was not loaded")
		}
	}
	return &Server{Config: config, Durations: durations, Packages: packages, Units: units, Sender: sender, BearerToken: bearerToken,
		Log: log, store: store{root: config.Vendor.StateDirectory}, running: map[string]bool{}}, nil
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

// Start publishes inventory changes since the last run, recovers VNF LCM
// operation occurrences interrupted by a restart, and runs the alarm
// monitor until ctx ends.
func (s *Server) Start(ctx context.Context) error {
	if err := s.publishInventory(ctx); err != nil {
		return err
	}
	if err := s.recoverOperations(ctx); err != nil {
		return err
	}
	if _, err := s.evaluateAlarms(ctx); err != nil {
		return err
	}
	go s.runAlarmMonitor(ctx)
	return nil
}

// ServeHTTP authenticates and routes to the API named by the path.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.BearerToken != "" && !validAuthorization(r.Header.Get("Authorization"), s.BearerToken) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="o-cloud"`)
		writeProblem(w, r, problem(http.StatusUnauthorized, "a bearer token is required"))
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	for _, a := range []api{apiInventory, apiMonitoring, apiVnflcm} {
		switch {
		case path == a.name+"/api_versions", path == a.name+"/"+a.major+"/api_versions":
			if r.Method != http.MethodGet {
				methodNotAllowed(w, r, http.MethodGet)
				return
			}
			writeJSON(w, http.StatusOK, a.versionInformation(s.Config.Vendor.APIRoot))
			return
		case path == a.name+"/"+a.major, strings.HasPrefix(path, a.name+"/"+a.major+"/"):
			rest := strings.Trim(strings.TrimPrefix(path, a.name+"/"+a.major), "/")
			var parts []string
			if rest != "" {
				parts = strings.Split(rest, "/")
			}
			for _, part := range parts {
				if part == "" {
					writeProblem(w, r, notFound("%s does not exist", r.URL.Path))
					return
				}
			}
			switch a.name {
			case apiInventory.name:
				s.serveInventory(w, r, parts)
			case apiMonitoring.name:
				s.serveMonitoring(w, r, parts)
			default:
				s.serveVnflcm(w, r, parts)
			}
			return
		}
	}
	writeProblem(w, r, notFound("%s is not an API of this O-Cloud", r.URL.Path))
}

func validAuthorization(header, token string) bool {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return false
	}
	presented := strings.TrimPrefix(header, prefix)
	return len(presented) == len(token) && subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1
}

// pkg returns the loaded package of a vnfdId.
func (s *Server) pkg(vnfdID string) (Package, bool) {
	pkg, ok := s.Packages[vnfdID]
	return pkg, ok
}
