// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	"github.com/flosch/pongo2/v6"
	"github.com/go-chi/chi/v5"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"net/http"
	"net/url"
	"strings"
)

func (s *Server) handleOwnLocalConfig(w http.ResponseWriter, r *http.Request) {
	if s.deps.Auth == nil || s.deps.Auth.Mode() == "none" || !auth.PrincipalFromContext(r.Context()).IsAuthenticated() || r.TLS == nil {
		http.Error(w, "authenticated HTTPS required", 403)
		return
	}
	if s.deps.LocalConfig == nil || chi.URLParam(r, "name") != s.deps.LocalConfigName {
		http.NotFound(w, r)
		return
	}
	suffix := chi.URLParam(r, "*")
	if r.URL.RawPath != "" || validateLocalConfigProxySuffix(suffix) != nil {
		http.Error(w, "invalid local configuration path", 400)
		return
	}
	if r.Method != "GET" && r.Method != "POST" {
		http.Error(w, "method not allowed", 405)
		return
	}
	if s.cfg.LocalConfigProxyMaxBodyBytes <= 0 {
		http.Error(w, "request limit unavailable", 503)
		return
	}
	sw := &localConfigStatusWriter{ResponseWriter: w, resource: "smo-local-config:" + s.deps.LocalConfigName}
	if r.Method == "POST" {
		defer s.recordLocalConfigProxyAudit(r, sw)
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = "/" + suffix
	clone.Body = http.MaxBytesReader(sw, r.Body, s.cfg.LocalConfigProxyMaxBodyBytes)
	s.deps.LocalConfig.Handler().ServeHTTP(sw, clone)
}

func (s *Server) handleLogControlWorkspace(w http.ResponseWriter, r *http.Request) {
	gnb, name := chi.URLParam(r, "id"), chi.URLParam(r, "componentID")
	var endpoint, back string
	traces := ""
	if gnb != "" {
		if _, status := s.resolveLocalConfigTarget(gnb, name); status != http.StatusOK {
			http.Error(w, "component maintenance endpoint unavailable", status)
			return
		}
		back = "/gnb/" + url.PathEscape(gnb) + "/components/" + url.PathEscape(name)
		endpoint = back + "/local-config/"
		traces = "/gnb/" + url.PathEscape(gnb) + "/trace"
	} else {
		name = chi.URLParam(r, "name")
		kind := chi.URLParam(r, "kind")
		back = "/operations/" + url.PathEscape(kind) + "/" + url.PathEscape(name)
		traces = back + "/protocols"
		switch kind {
		case "smo":
			if s.deps.LocalConfig == nil || name != s.deps.LocalConfigName {
				http.Error(w, "SMO live log control is not configured", 503)
				return
			}
			endpoint = back + "/local-config/"
		case "ric":
			if _, status := s.resolveLocalConfigTarget("", name); status != http.StatusOK {
				http.Error(w, "RIC maintenance endpoint unavailable", status)
				return
			}
			endpoint = "/operations/components/" + url.PathEscape(name) + "/local-config/"
		default:
			http.NotFound(w, r)
			return
		}
	}
	page, suffix := "Log control", "logging/"
	if strings.HasSuffix(r.URL.Path, "/log-storage") {
		page, suffix = "Clear / manage logs", "log-storage/"
	}
	s.render(w, "log_control.html", "operations", pongo2.Context{"target_name": name, "back_path": back, "traces_path": traces, "control_path": endpoint + suffix, "page_title": page})
}
