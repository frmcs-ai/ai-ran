// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"net/http"
	"time"

	"github.com/flosch/pongo2/v6"
)

// handleCMList — GET /cm/ : one row per target, showing snapshot
// freshness, byte-size, sha prefix, and the last error if any.
func (s *Server) handleCMList(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.CM != nil {
		for _, m := range s.deps.CM.List() {
			rows = append(rows, map[string]any{
				"target":     m.Target,
				"fetched_at": fmtTime(m.FetchedAt),
				"sha":        truncate(m.SHA256, 12),
				"size":       m.Size,
				"last_error": m.LastError,
				"ok":         m.LastError == "",
			})
		}
	}
	ctx := pongo2.Context{
		"rows":     rows,
		"can_kick": s.deps.CMReconcile != nil,
	}
	s.render(w, "cm_list.html", "cm", ctx)
}

// handleCMRefresh kicks the reconciler once and redirects back.
func (s *Server) handleCMRefresh(w http.ResponseWriter, r *http.Request) {
	if s.deps.CMReconcile == nil {
		http.Error(w, "CM reconciler disabled", http.StatusServiceUnavailable)
		return
	}
	tickCtx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	s.deps.CMReconcile(tickCtx)
	http.Redirect(w, r, "/cm/", http.StatusSeeOther)
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}
