// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// Package webui owns shared, transport-independent browser interaction assets.
package webui

import (
	_ "embed"
	"net/http"
)

//go:embed field-completion.js
var completion []byte

//go:embed protocol-suggestions.js
var protocolSuggestions []byte

//go:embed protocol-filters.json
var protocolFilters []byte

func ProtocolSuggestions(w http.ResponseWriter, r *http.Request) {
	serveProtocolAsset(w, r, "text/javascript; charset=utf-8", protocolSuggestions)
}
func ProtocolFilters(w http.ResponseWriter, r *http.Request) {
	serveProtocolAsset(w, r, "application/json; charset=utf-8", protocolFilters)
}
func serveProtocolAsset(w http.ResponseWriter, r *http.Request, contentType string, body []byte) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(body)
}

// Completion serves the identical keyboard behavior from SMO and NF consoles.
// It contains no credentials, radio defaults, persistence or network requests.
func Completion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", 405)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(completion)
}
