// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"sync"
	"time"
)

// AuthConfig pins the bearer-token + CSRF posture for the dashboard.
type AuthConfig struct {
	// BearerToken — when non-empty, every request must carry
	// Authorization: Bearer <token>.
	BearerToken string
	// CSRFSecret seeds the per-session CSRF token. When non-empty,
	// POST handlers require a matching X-CSRF-Token header or
	// "_csrf" form field.
	CSRFSecret string
	// AllowReadOnlyAnonymous lets GET requests through without auth
	// (useful for read-only dashboards behind a corporate proxy).
	AllowReadOnlyAnonymous bool
}

// SetAuth installs the configured auth policy on the Server. Must be
// called before Start.
func (s *Server) SetAuth(cfg AuthConfig) {
	s.authMu.Lock()
	s.auth = cfg
	s.authMu.Unlock()
}

// authConfig snapshot.
func (s *Server) authConfig() AuthConfig {
	s.authMu.RLock()
	defer s.authMu.RUnlock()
	return s.auth
}

// authMiddleware enforces bearer-token auth.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.authConfig()
		if cfg.BearerToken == "" {
			next.ServeHTTP(w, r)
			return
		}
		if cfg.AllowReadOnlyAnonymous && r.Method == http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		hdr := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if !strings.HasPrefix(hdr, prefix) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		token := hdr[len(prefix):]
		if token == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(cfg.BearerToken)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfMiddleware enforces CSRF on every state-changing method when
// CSRFSecret is configured. Tokens are checked from X-CSRF-Token or
// the "_csrf" form field.
func (s *Server) csrfMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := s.authConfig()
		if cfg.CSRFSecret == "" {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		tok := r.Header.Get("X-CSRF-Token")
		if tok == "" {
			tok = r.FormValue("_csrf")
		}
		if !s.csrfValid(tok) {
			http.Error(w, "csrf failed", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfValid checks a presented token against the cached set. The set
// is per-process: the dashboard rotates tokens hourly via newCSRFToken.
func (s *Server) csrfValid(tok string) bool {
	if tok == "" {
		return false
	}
	s.csrfMu.RLock()
	defer s.csrfMu.RUnlock()
	for _, t := range s.csrfTokens {
		if subtle.ConstantTimeCompare([]byte(tok), []byte(t.value)) == 1 {
			return true
		}
	}
	return false
}

// IssueCSRF mints a fresh CSRF token, registers it for the rotation
// window, and returns the value to embed in dashboard forms.
func (s *Server) IssueCSRF() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	tok := hex.EncodeToString(b[:])
	s.csrfMu.Lock()
	defer s.csrfMu.Unlock()
	now := time.Now()
	// Evict tokens older than one hour.
	keep := s.csrfTokens[:0]
	for _, t := range s.csrfTokens {
		if now.Sub(t.issued) < time.Hour {
			keep = append(keep, t)
		}
	}
	keep = append(keep, csrfToken{value: tok, issued: now})
	s.csrfTokens = keep
	return tok
}

type csrfToken struct {
	value  string
	issued time.Time
}

var _ = sync.RWMutex{} // keep sync import live independent of generated fields
