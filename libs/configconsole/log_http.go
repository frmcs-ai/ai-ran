// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package configconsole

import (
	"embed"
	"encoding/json"
	"io"
	"net/http"
)

//go:embed logging.html logging.js
var logControlAssets embed.FS

func (m *Manager) handleLogging(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if m.policy.LogControl == nil || m.logging == nil {
		http.Error(w, "Live log control is not configured on this component", 503)
		return
	}
	switch r.URL.Path {
	case "/logging/", "/logging/logging.js":
		if r.Method != "GET" {
			http.Error(w, "method not allowed", 405)
			return
		}
		name := "logging.html"
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if r.URL.Path == "/logging/logging.js" {
			name = "logging.js"
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		}
		body, err := logControlAssets.ReadFile(name)
		if err != nil {
			http.Error(w, "asset unavailable", 500)
			return
		}
		_, _ = w.Write(body)
	case "/logging/state":
		if r.Method != "GET" {
			http.Error(w, "method not allowed", 405)
			return
		}
		state, err := m.LogSnapshot()
		if err != nil {
			http.Error(w, err.Error(), 503)
			return
		}
		writeJSON(w, state)
	case "/logging/apply":
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return
		}
		m.AuthorizedOperations(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, m.policy.LogControl.MaxRequestBytes)
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			var req LogChangeRequest
			if err := dec.Decode(&req); err != nil {
				http.Error(w, "invalid or oversized logging request", 400)
				return
			}
			if err := dec.Decode(new(any)); err != io.EOF {
				http.Error(w, "trailing request data", 400)
				return
			}
			if err := m.ApplyLogging(cookieValue(r, leaseCookieName), r.Header.Get("X-CSRF-Token"), req); err != nil {
				http.Error(w, err.Error(), 409)
				return
			}
			state, err := m.LogSnapshot()
			if err != nil {
				http.Error(w, err.Error(), 503)
				return
			}
			writeJSON(w, state)
		})).ServeHTTP(w, r)
	default:
		http.NotFound(w, r)
	}
}
