// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
)

// handleIntentList — GET /intent/ : one row per target showing
// whether intent exists, when it was last edited, whether the most
// recent reconcile applied cleanly, and a "drift" indicator (current
// hash vs last-applied hash).
func (s *Server) handleIntentList(w http.ResponseWriter, _ *http.Request) {
	var rows []map[string]any
	if s.deps.Intent != nil {
		for _, m := range s.deps.Intent.List() {
			drift := m.SHA256 != m.AppliedSHA256
			_, hasOperatorFragment := s.deps.Intent.GetFragment(m.Target, "operator-document")
			rows = append(rows, map[string]any{
				"target":            m.Target,
				"updated_at":        fmtTime(m.UpdatedAt),
				"last_apply":        fmtTime(m.LastApply),
				"last_apply_ok":     m.LastApplyOK,
				"last_error":        m.LastError,
				"size":              m.Size,
				"sha":               truncate(m.SHA256, 12),
				"applied_sha":       truncate(m.AppliedSHA256, 12),
				"drift":             drift,
				"revision":          m.Revision,
				"operator_fragment": hasOperatorFragment,
			})
		}
	}
	// Provide the set of targets the operator can add intent for
	// (registered but not yet under intent).
	var addable []string
	if s.deps.Targets != nil {
		seen := map[string]bool{}
		for _, r := range rows {
			seen[r["target"].(string)] = true
		}
		for _, t := range s.deps.Targets.List() {
			if !seen[t.Name] {
				addable = append(addable, t.Name)
			}
		}
	}
	s.render(w, "intent_list.html", "intent", pongo2.Context{
		"rows":    rows,
		"addable": addable,
	})
}

// handleIntentEdit — GET /intent/{name}: textarea pre-populated with
// the persisted intent JSON (or the seeded scaffold when none yet).
func (s *Server) handleIntentEdit(w http.ResponseWriter, r *http.Request) {
	name := chi.URLParam(r, "name")
	if s.deps.Intent == nil {
		http.Error(w, "intent store disabled", http.StatusServiceUnavailable)
		return
	}
	var (
		body     string
		meta     map[string]any
		revision uint64
	)
	if it, ok := s.deps.Intent.Get(name); ok {
		revision = it.Revision
		meta = map[string]any{
			"revision":      it.Revision,
			"fragments":     it.Fragments,
			"updated_at":    fmtTime(it.UpdatedAt),
			"sha":           truncate(it.SHA256, 12),
			"last_apply":    fmtTime(it.LastApply),
			"last_apply_ok": it.LastApplyOK,
			"last_error":    it.LastError,
			"applied_sha":   truncate(it.AppliedSHA256, 12),
			"drift":         it.SHA256 != it.AppliedSHA256,
		}
	} else {
		revision = s.deps.Intent.Revision(name)
	}
	if fragment, ok := s.deps.Intent.GetFragment(name, "operator-document"); ok {
		body = fragment.Body
	} else {
		body = intentScaffold()
	}
	s.render(w, "intent_edit.html", "intent", pongo2.Context{
		"name":            name,
		"body":            body,
		"meta":            meta,
		"intent_revision": revision,
	})
}

// handleIntentSave — POST /intent/{name}: persist the textarea body.
// Validates it's well-formed JSON before writing.
func (s *Server) handleIntentSave(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intent == nil {
		http.Error(w, "intent store disabled", http.StatusServiceUnavailable)
		return
	}
	name := chi.URLParam(r, "name")
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body := r.FormValue("body")
	if !json.Valid([]byte(body)) {
		http.Error(w, "body is not valid JSON", http.StatusBadRequest)
		return
	}
	revision, err := formIntentRevision(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if _, err := s.deps.Intent.PutFragment(name, intent.FragmentUpdate{
		Owner: "operator-document", Domain: intent.DomainOperatorDocument,
		Mode: intent.FragmentReplace,
		Body: body, ExpectedRevision: revision, Actor: "operator",
		Source: "/intent/" + name,
	}); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/intent/"+name, http.StatusSeeOther)
}

// handleIntentApply — POST /intent/{name}/apply: bypass the
// "no drift" short-circuit and push the persisted intent now.
func (s *Server) handleIntentApply(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intent == nil {
		http.Error(w, "intent store disabled", http.StatusServiceUnavailable)
		return
	}
	name := chi.URLParam(r, "name")
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()
	if err := s.deps.Intent.Apply(ctx, name); err != nil {
		http.Error(w, "apply: "+err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, "/intent/"+name, http.StatusSeeOther)
}

// handleDesiredIntentDelete removes only the operator-document fragment.
// Profile/cell/slice ownership for the same target remains intact.
func (s *Server) handleDesiredIntentDelete(w http.ResponseWriter, r *http.Request) {
	if s.deps.Intent == nil {
		http.Error(w, "intent store disabled", http.StatusServiceUnavailable)
		return
	}
	name := chi.URLParam(r, "name")
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	revision, err := formIntentRevision(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if _, err := s.deps.Intent.DeleteFragment(name, "operator-document", "operator", "/intent/"+name+"/delete", revision); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/intent/", http.StatusSeeOther)
}

// intentScaffold gives operators a starting point when they create
// fresh intent for a target: an empty Managed Element shell rooted
// at the 3GPP common-managed-element module. Keeps them inside the
// schema the NE will accept.
func intentScaffold() string {
	return `{
  "_3gpp-common-managed-element:ManagedElement": [
    {
      "id": "placeholder"
    }
  ]
}`
}
