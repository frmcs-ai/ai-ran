// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"encoding/json"
	"net/http"
	"strconv"
)

// handleConflicts surfaces the live Pending() snapshot of the
// conflict registry. Empty when no registry is bound.
//
// Response shape:
//
//	{
//	  "pending": [
//	    {"param": "slice:1:prb-ratio", "actions": [
//	      {"param":"…", "xapp":"…", "priority": 10, "submitted_at":"…"},
//	      …
//	    ]},
//	    …
//	  ]
//	}
func (h *HTTPServer) handleConflicts(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "GET only", 405)
		return
	}
	type pendingEntry struct {
		Param   string `json:"param"`
		Actions []any  `json:"actions"`
	}
	out := struct {
		Pending []pendingEntry `json:"pending"`
	}{}
	if h.hub != nil && h.hub.conflict != nil {
		for param, acts := range h.hub.conflict.Pending() {
			entry := pendingEntry{Param: param, Actions: make([]any, 0, len(acts))}
			for _, a := range acts {
				entry.Actions = append(entry.Actions, map[string]any{
					"param":        a.Param,
					"xapp":         a.XApp,
					"priority":     a.Priority,
					"submitted_at": a.SubmittedAt.Format("2006-01-02T15:04:05.000000Z"),
				})
			}
			out.Pending = append(out.Pending, entry)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// handleConflictHistory returns the most-recent N conflict
// decisions. The default and cap are local policy supplied by the RIC
// configuration. The history is a bounded ring inside the conflict.Registry.
//
// Response shape: an array of HistoryEntry — see
// ric/internal/conflict/registry.go.
func (h *HTTPServer) handleConflictHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		http.Error(w, "GET only", 405)
		return
	}
	n := 0
	maxN := 0
	if h.hub != nil && h.hub.conflict != nil {
		n, maxN = h.hub.conflict.HistoryLimits()
	}
	if q := r.URL.Query().Get("n"); q != "" {
		if v, err := strconv.Atoi(q); err == nil && v > 0 {
			n = v
			if n > maxN {
				n = maxN
			}
		}
	}
	var history any = []any{}
	if h.hub != nil && h.hub.conflict != nil {
		history = h.hub.conflict.History(n)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(history)
}
