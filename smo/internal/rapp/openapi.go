// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"encoding/json"
	"net/http"
)

// openAPISpec is a hand-written, minimal OpenAPI 3.0 description of
// the R1 HTTP/JSON adapter. Served at /openapi.json so rApp authors
// can discover the contract without reading source.
var openAPISpec = map[string]any{
	"openapi": "3.0.0",
	"info": map[string]any{
		"title":   "SMO R1 (rApp) HTTP API",
		"version": "0.1.0",
	},
	"paths": map[string]any{
		"/rapps": map[string]any{
			"get": map[string]any{
				"summary":  "List registered rApps",
				"responses": map[string]any{"200": map[string]any{"description": "OK"}},
			},
			"post": map[string]any{
				"summary":  "Register an rApp",
				"responses": map[string]any{"201": map[string]any{"description": "Created"}},
			},
		},
		"/rapps/{id}/events": map[string]any{
			"get": map[string]any{
				"summary":  "SSE event stream for a registered rApp",
				"responses": map[string]any{"200": map[string]any{"description": "OK"}},
			},
		},
		"/services": map[string]any{
			"get": map[string]any{
				"summary":  "List the R1 service categories this SMO supports",
				"responses": map[string]any{"200": map[string]any{"description": "OK"}},
			},
		},
	},
}

// handleOpenAPI serves the spec.
func (h *Hub) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(openAPISpec)
}
