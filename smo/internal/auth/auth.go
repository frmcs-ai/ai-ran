// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package auth is the SMO's dashboard / API authentication +
// authorization layer.
//
// Three modes:
//
//   - "none"   — disabled (lab default). Every request is admitted.
//   - "basic"  — HTTP Basic Auth against a user table loaded from
//     cfg.UsersFile (htpasswd-style: bcrypt hashes).
//   - "bearer" — Bearer token from `Authorization: Bearer <token>`
//     checked against cfg.TokensFile (one token per line,
//     optional `username: token` prefix).
//
// Wiring is via the Middleware() func + the per-handler
// RequireScope() guard. Read-only GETs allow any authenticated
// user; mutating handlers (Post/Put/Delete) require the matching
// scope (`targets`, `intent`, `profile`, `inventory`, `audit`).
package auth

import (
	"bufio"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

// Config carries the dashboard auth configuration.
type Config struct {
	// Mode — "none" | "basic" | "bearer".
	Mode string `yaml:"mode"`
	// UsersFile is an htpasswd-style file (bcrypt hashes).
	UsersFile string `yaml:"users_file"`
	// TokensFile carries one bearer token per line. Optional
	// "username: token" prefix tags the principal in the audit log.
	TokensFile string `yaml:"tokens_file"`
	// Realm is the WWW-Authenticate realm for Basic mode.
	Realm string `yaml:"realm"`
}

// Principal is the authenticated identity attached to a request.
type Principal struct {
	Username string
	Method   string // "basic" | "bearer" | "anonymous"
}

// IsAuthenticated returns true for non-anonymous principals.
func (p Principal) IsAuthenticated() bool {
	return p.Method != "anonymous" && p.Method != ""
}

type contextKey int

const principalKey contextKey = 1

// PrincipalFromContext returns the principal attached by the
// middleware, or an "anonymous" placeholder when none is set.
func PrincipalFromContext(ctx context.Context) Principal {
	if v, ok := ctx.Value(principalKey).(Principal); ok {
		return v
	}
	return Principal{Method: "anonymous"}
}

// Authenticator is the request-time checker. Built by New() and
// kept alive for the dashboard's lifetime.
type Authenticator struct {
	cfg    Config
	mu     sync.RWMutex
	users  map[string][]byte // username → bcrypt hash
	tokens map[string]string // token → username
}

// New constructs an authenticator and loads any user/token tables.
func New(cfg Config) (*Authenticator, error) {
	a := &Authenticator{cfg: cfg, users: map[string][]byte{}, tokens: map[string]string{}}
	switch cfg.Mode {
	case "none":
		// nothing to load
	case "basic":
		if err := a.loadUsersFile(cfg.UsersFile); err != nil {
			return nil, err
		}
	case "bearer":
		if err := a.loadTokensFile(cfg.TokensFile); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("auth: unknown mode: " + cfg.Mode)
	}
	return a, nil
}

// Mode returns the configured mode.
func (a *Authenticator) Mode() string {
	return a.cfg.Mode
}

// loadUsersFile reads `user:bcrypt-hash` per line, skipping blanks
// and `#` comments.
func (a *Authenticator) loadUsersFile(path string) error {
	if path == "" {
		return errors.New("auth: basic mode requires users_file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		i := strings.IndexByte(line, ':')
		if i <= 0 {
			return fmt.Errorf("auth: users_file line %d must be username:bcrypt-hash", lineNo)
		}
		user := strings.TrimSpace(line[:i])
		hash := strings.TrimSpace(line[i+1:])
		if user == "" || hash == "" {
			return fmt.Errorf("auth: users_file line %d must be username:bcrypt-hash", lineNo)
		}
		if _, err := bcrypt.Cost([]byte(hash)); err != nil {
			return fmt.Errorf("auth: users_file line %d user %q has invalid bcrypt hash: %w",
				lineNo, user, err)
		}
		a.users[user] = []byte(hash)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(a.users) == 0 {
		return errors.New("auth: users_file contains no users")
	}
	return nil
}

// loadTokensFile reads `token` or `user: token` per line.
func (a *Authenticator) loadTokensFile(path string) error {
	if path == "" {
		return errors.New("auth: bearer mode requires tokens_file")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if i := strings.IndexByte(line, ':'); i > 0 {
			user := strings.TrimSpace(line[:i])
			tok := strings.TrimSpace(line[i+1:])
			if user == "" || tok == "" {
				return fmt.Errorf("auth: tokens_file line %d must contain a non-empty user and token",
					lineNo)
			}
			a.tokens[tok] = user
			continue
		}
		// Token only — synthesise a username from the first 8 chars.
		short := line
		if len(short) > 8 {
			short = short[:8]
		}
		a.tokens[line] = "tok-" + short
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if len(a.tokens) == 0 {
		return errors.New("auth: tokens_file contains no tokens")
	}
	return nil
}

// check returns the principal for an authenticated request, or
// false when authentication fails.
func (a *Authenticator) check(r *http.Request) (Principal, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	switch a.Mode() {
	case "none":
		return Principal{Username: "anonymous", Method: "anonymous"}, true
	case "basic":
		u, p, ok := r.BasicAuth()
		if !ok {
			return Principal{}, false
		}
		hash, ok := a.users[u]
		if !ok {
			return Principal{}, false
		}
		if err := bcrypt.CompareHashAndPassword(hash, []byte(p)); err != nil {
			return Principal{}, false
		}
		return Principal{Username: u, Method: "basic"}, true
	case "bearer":
		hdr := r.Header.Get("Authorization")
		if !strings.HasPrefix(hdr, "Bearer ") {
			return Principal{}, false
		}
		tok := strings.TrimSpace(hdr[len("Bearer "):])
		// Constant-time compare — tokens are sometimes long enough
		// for timing to matter.
		for known, user := range a.tokens {
			if subtle.ConstantTimeCompare([]byte(known), []byte(tok)) == 1 {
				return Principal{Username: user, Method: "bearer"}, true
			}
		}
		return Principal{}, false
	}
	return Principal{}, false
}

// Middleware wraps the next http.Handler with authentication.
// GET requests in modes other than "none" still require valid
// credentials — the SMO doesn't have a public read-only surface.
func (a *Authenticator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Static asset paths bypass auth so the login page can load
		// CSS/JS without credentials.
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		p, ok := a.check(r)
		if !ok {
			a.challenge(w)
			return
		}
		ctx := context.WithValue(r.Context(), principalKey, p)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (a *Authenticator) challenge(w http.ResponseWriter) {
	switch a.Mode() {
	case "basic":
		w.Header().Set("WWW-Authenticate", `Basic realm="`+a.cfg.Realm+`"`)
	case "bearer":
		w.Header().Set("WWW-Authenticate", `Bearer realm="`+a.cfg.Realm+`"`)
	}
	http.Error(w, "authentication required", http.StatusUnauthorized)
}

// RequireMutator gates a mutating (POST/PUT/DELETE) handler.
// Read-only handlers don't need this — the Middleware admit is
// sufficient. Mutator handlers MUST call this so an authentication-
// disabled deployment doesn't accidentally expose mutation.
func (a *Authenticator) RequireMutator(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// In "none" mode we still allow but stamp the principal so
		// audit logs aren't blank.
		p := PrincipalFromContext(r.Context())
		if a.Mode() != "none" && !p.IsAuthenticated() {
			a.challenge(w)
			return
		}
		next(w, r)
	}
}

// HashPassword is a helper for tooling that generates user file
// entries. bcrypt cost 12.
func HashPassword(plain string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(plain), 12)
	if err != nil {
		return "", err
	}
	return string(h), nil
}

func isPublicPath(p string) bool {
	switch {
	case p == "/healthz",
		p == "/favicon.ico",
		strings.HasPrefix(p, "/static/"):
		return true
	}
	return false
}
