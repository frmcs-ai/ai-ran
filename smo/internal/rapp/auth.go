// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"net/http"
	"sync"
)

// AuthConfig — per-rApp bearer-token authentication.
type AuthConfig struct {
	Enable bool `yaml:"enable"`
}

// tokenStore maps token → RAppID.
type tokenStore struct {
	mu     sync.RWMutex
	tokens map[string]RAppID
}

func newTokenStore() *tokenStore {
	return &tokenStore{tokens: make(map[string]RAppID)}
}

// Assign binds a token to an rApp.
func (h *Hub) AssignToken(id RAppID, token string) {
	h.tokens.mu.Lock()
	h.tokens.tokens[token] = id
	h.tokens.mu.Unlock()
}

// Revoke removes a token binding.
func (h *Hub) RevokeToken(token string) {
	h.tokens.mu.Lock()
	delete(h.tokens.tokens, token)
	h.tokens.mu.Unlock()
}

// LookupByToken returns the rApp matching `token`, or 0.
func (h *Hub) LookupByToken(token string) RAppID {
	h.tokens.mu.RLock()
	defer h.tokens.mu.RUnlock()
	return h.tokens.tokens[token]
}

// authMiddleware wraps a handler with a constant Authorization
// Bearer check; the handler runs only when the token is known.
func (h *Hub) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !h.cfg.Auth.Enable {
			next.ServeHTTP(w, r)
			return
		}
		hdr := r.Header.Get("Authorization")
		const prefix = "Bearer "
		if len(hdr) <= len(prefix) || hdr[:len(prefix)] != prefix {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if h.LookupByToken(hdr[len(prefix):]) == 0 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
