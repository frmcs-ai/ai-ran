// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

func (s *Server) traceSource(gnb string, c topology.Component) map[string]any {
	path := ""
	evidence := ""
	if _, status := s.resolveLocalConfigTarget(gnb, c.ID); status == http.StatusOK {
		if gnb != "" {
			path = localConfigProxyPath(gnb, c.ID)
			evidence = "/gnb/" + url.PathEscape(gnb) + "/components/" + url.PathEscape(c.ID) + "/protocols/evidence"
		} else {
			path = "/operations/components/" + url.PathEscape(c.ID) + "/local-config/"
			evidence = "/operations/components/" + url.PathEscape(c.ID) + "/protocols/evidence"
		}
	}
	workspace := gnbComponentPath(gnb, c.ID) + "/protocols"
	if c.Role == topology.RoleRIC {
		workspace = "/operations/ric/" + url.PathEscape(c.ID) + "/protocols"
	}
	return map[string]any{"name": c.ID, "role": string(c.Role), "path": path, "evidence_path": evidence, "shared": c.Role == topology.RoleRIC, "workspace": workspace}
}
func (s *Server) renderProtocols(w http.ResponseWriter, r *http.Request, title, back, gnb string, sources []map[string]any, overview bool) {
	w.Header().Set("Cache-Control", "no-store")
	connections := []map[string]any{}
	bindings := []map[string]any{}
	if s.deps.Topology != nil {
		doc := s.deps.Topology.Snapshot()
		for _, connection := range s.cfg.ProtocolConnections {
			if gnb != "" && connection.GNB != gnb {
				continue
			}
			relevant := overview
			for _, endpoint := range connection.Endpoints {
				for _, source := range sources {
					relevant = relevant || (endpoint.Component != "" && source["name"] == endpoint.Component)
				}
			}
			for _, o := range connection.Observations {
				for _, source := range sources {
					relevant = relevant || source["name"] == o.Component
				}
			}
			if !relevant {
				continue
			}
			problem := connection.UnavailableReason
			if err := connection.Resolve(doc); err != nil {
				problem = err.Error()
			}
			connections = append(connections, map[string]any{"id": connection.ID, "label": connection.Label(), "gnb": connection.GNB, "error": problem})
			if problem != "" {
				continue
			}
			for _, observation := range connection.Observations {
				for _, source := range sources {
					if source["name"] != observation.Component {
						continue
					}
					binding := map[string]any{}
					for key, value := range source {
						binding[key] = value
					}
					binding["connection"] = connection.ID
					binding["interface"] = connection.Interface
					binding["stream"] = observation.Stream
					binding["filter"] = observation.DisplayFilter
					bindings = append(bindings, binding)
				}
			}
		}
	}
	ctx := pongo2.Context{"trace_title": title, "trace_back": back, "trace_gnb": gnb, "trace_sources": sources,
		"trace_connections": connections, "trace_bindings": bindings, "trace_overview": overview,
		"trace_refresh_ms": s.cfg.ObservabilityRefreshInterval.Milliseconds(), "trace_msc_enabled": s.cfg.ProtocolMSC != nil,
		"trace_authorized": s.deps.Auth != nil && s.deps.Auth.Mode() != "none" && auth.PrincipalFromContext(r.Context()).IsAuthenticated() && r.TLS != nil}
	if s.cfg.ProtocolMSC != nil {
		ctx["trace_msc_limit"] = s.cfg.ProtocolMSC.MaxMessages
	}
	s.render(w, "protocol_traces.html", "gnb", ctx)
}
func (s *Server) handleComponentProtocols(w http.ResponseWriter, r *http.Request) {
	c, _, ok := s.resolveGNBComponent(w, r)
	if !ok {
		return
	}
	gnb := chi.URLParam(r, "id")
	s.renderProtocols(w, r, string(c.Role)+" · "+c.ID, gnbComponentPath(gnb, c.ID), gnb, []map[string]any{s.traceSource(gnb, c)}, false)
}
func (s *Server) handleGNBProtocols(w http.ResponseWriter, r *http.Request) {
	if s.deps.Topology == nil {
		http.Error(w, "canonical topology unavailable", 503)
		return
	}
	doc := s.deps.Topology.Snapshot()
	if err := doc.Validate(); err != nil {
		http.Error(w, "invalid canonical topology", 503)
		return
	}
	id := chi.URLParam(r, "id")
	var selected *topology.GNB
	for _, g := range doc.GNBs {
		if g.ID == id {
			copy := g
			selected = &copy
			break
		}
	}
	if selected == nil {
		http.NotFound(w, r)
		return
	}
	sources := []map[string]any{}
	for _, c := range doc.Components {
		if gnbReferencesComponent(*selected, c.ID) {
			scope := id
			if c.Role == topology.RoleRIC {
				scope = ""
			}
			sources = append(sources, s.traceSource(scope, c))
		}
	}
	s.renderProtocols(w, r, "gNB "+id, "/gnb/"+url.PathEscape(id), id, sources, true)
}
func (s *Server) handleSharedProtocols(w http.ResponseWriter, r *http.Request) {
	kind, name := chi.URLParam(r, "kind"), chi.URLParam(r, "name")
	scope := ""
	if kind == "ric" {
		scope = observability.ScopeRICDomain
	}
	if kind == "smo" {
		scope = observability.ScopeEstate
	}
	if scope == "" || s.deps.Observability == nil {
		http.NotFound(w, r)
		return
	}
	found := false
	for _, snapshot := range s.deps.Observability.Snapshots("") {
		if snapshot.Name == name && snapshot.Scope == scope {
			found = true
		}
	}
	if !found {
		http.NotFound(w, r)
		return
	}
	sources := []map[string]any{{"name": name, "role": kind, "path": ""}}
	if kind == "ric" && s.deps.Topology != nil {
		doc := s.deps.Topology.Snapshot()
		if err := doc.Validate(); err != nil {
			http.Error(w, "invalid topology", 503)
			return
		}
		for _, c := range doc.Components {
			if c.ID == name && c.Role == topology.RoleRIC {
				sources = []map[string]any{s.traceSource("", c)}
			}
		}
	}
	s.renderProtocols(w, r, kind+" · "+name, "/operations/"+kind+"/"+url.PathEscape(name), "", sources, false)
}
func (s *Server) handleProtocolMSC(w http.ResponseWriter, r *http.Request) {
	if !s.authorizeProtocolEvidence(w, r) {
		return
	}
	if r.Header.Get("X-Protocol-Trace") != "1" {
		http.Error(w, "same-origin trace request required", 403)
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "https://"+r.Host {
		http.Error(w, "cross-origin request denied", 403)
		return
	}
	c := s.cfg.ProtocolMSC
	if c == nil {
		http.Error(w, "private PlantUML renderer is not configured", 503)
		return
	}
	select {
	case s.mscSlots <- struct{}{}:
		defer func() { <-s.mscSlots }()
	default:
		http.Error(w, "MSC renderer busy", 429)
		return
	}
	var input struct {
		Selection []evidenceSelection `json:"selection"`
		Format    string              `json:"format"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, c.MaxInputBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		http.Error(w, "invalid bounded MSC request", 400)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		http.Error(w, "trailing MSC request data", 400)
		return
	}
	messages, err := s.selectedEvidence(r, input.Selection, c.MaxMessages)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if input.Format == "source" {
		source, err := runobs.MSCSource(messages, c.MaxMessages)
		if err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		if int64(len(source)) > c.MaxInputBytes {
			http.Error(w, "MSC source exceeds configured input limit", http.StatusRequestEntityTooLarge)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=observed-sequence.puml")
		io.Copy(w, strings.NewReader(source))
		return
	}
	if input.Format != "svg" {
		http.Error(w, "unknown MSC format", 400)
		return
	}
	source, svg, err := runobs.RenderMSC(r.Context(), c, messages)
	if err != nil {
		http.Error(w, err.Error(), 422)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"source": source, "svg": string(svg), "messages": messages, "evidence": "stored-capture-observations", "clock_alignment": "not-established"})
}
