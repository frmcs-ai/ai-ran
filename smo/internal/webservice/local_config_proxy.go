// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

var localConfigPathSegment = regexp.MustCompile(`^[A-Za-z0-9_~-]+(?:\.[A-Za-z0-9_~-]+)*$`)

// handleLocalConfigProxy is the sole browser-to-component path for a CU/DU/RIC
// local startup editor. Every request resolves the current canonical topology;
// no target, relationship, address, or credential is cached or inferred.
func (s *Server) handleLocalConfigProxy(w http.ResponseWriter, r *http.Request) {
	statusWriter := &localConfigStatusWriter{
		ResponseWriter: w,
		resource:       "component-local-config",
	}
	w = statusWriter
	if r.Method == http.MethodPost {
		defer s.recordLocalConfigProxyAudit(r, statusWriter)
	}
	w.Header().Set("Cache-Control", "no-store")

	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	principal := auth.PrincipalFromContext(r.Context())
	if s.deps.Auth == nil || s.deps.Auth.Mode() == "none" || !principal.IsAuthenticated() {
		http.Error(w, "local configuration access requires an authenticated principal", http.StatusForbidden)
		return
	}
	if r.TLS == nil {
		http.Error(w, "local configuration access requires HTTPS", http.StatusForbidden)
		return
	}
	if s.localConfigTransport == nil || s.cfg.LocalConfigProxyMaxBodyBytes <= 0 ||
		s.cfg.LocalConfigProxyTargetTimeout <= 0 {
		http.Error(w, "local configuration proxy unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawPath != "" {
		http.Error(w, "invalid local configuration path", http.StatusBadRequest)
		return
	}
	suffix := chi.URLParam(r, "*")
	if err := validateLocalConfigProxySuffix(suffix); err != nil {
		http.Error(w, "invalid local configuration path", http.StatusBadRequest)
		return
	}
	if startupEditorPath(suffix) {
		http.Error(w, startupEditorRefusal, http.StatusForbidden)
		return
	}

	gnbID := chi.URLParam(r, "id")
	componentID := chi.URLParam(r, "componentID")
	target, status := s.resolveLocalConfigTarget(gnbID, componentID)
	if status != http.StatusOK {
		if status == http.StatusNotFound {
			http.NotFound(w, r)
		} else {
			http.Error(w, "local configuration proxy unavailable", status)
		}
		return
	}
	statusWriter.resource = "component-local-config:" + gnbID + "/" + componentID

	payload, err := readBoundedProxyBody(w, r, s.cfg.LocalConfigProxyMaxBodyBytes)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "local configuration request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "invalid local configuration request body", http.StatusBadRequest)
		}
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.LocalConfigProxyTargetTimeout)
	defer cancel()
	proxyRequest := r.Clone(ctx)
	proxyRequest.Body = io.NopCloser(bytes.NewReader(payload))
	proxyRequest.ContentLength = int64(len(payload))
	proxyRequest.GetBody = nil

	proxy := &httputil.ReverseProxy{
		Transport: s.localConfigTransport,
		Rewrite: func(request *httputil.ProxyRequest) {
			request.Out.URL = &url.URL{
				Scheme:   target.Scheme,
				Host:     target.Host,
				Path:     target.Path + suffix,
				RawQuery: request.In.URL.RawQuery,
			}
			request.Out.Host = target.Host
			request.Out.RequestURI = ""
			stripLocalConfigProxyHeaders(request.Out.Header)
			request.Out.Header.Set("X-Forwarded-Proto", "https")
			// Scope comes from validated topology, never an incoming browser header.
			request.Out.Header.Set("X-MMT-Capture-GNB", gnbID)
		},
		ErrorHandler: func(response http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(response, "component-local configuration unavailable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, proxyRequest)
}

// startupEditorRefusal is the answer to any request for a component's
// startup document editor through the SMO.
const startupEditorRefusal = "the startup document is not managed through the SMO: RAN configuration is the O1 datastore (edit-config and commit) and the startup document is installed from the NF deployment package under O2; the component's maintenance surfaces (log control, log storage, protocol capture) remain available"

// startupEditorPath reports whether a component console path is the
// startup document editor or its draft lifecycle. The SMO does not proxy
// them: O-RAN WG10 manages an NF's configuration over O1 and installs its
// day-0 configuration from the NF deployment package under O2 (OAM
// Architecture, NF deployment use case); an SMO-driven edit of the
// startup document is neither. The maintenance lease, the read-only
// status and snapshot APIs, log control, log storage and protocol
// capture are not the editor and pass through.
func startupEditorPath(suffix string) bool {
	switch strings.TrimSuffix(suffix, "/") {
	case "", "draft", "commit", "discard":
		return true
	}
	return false
}

func newLocalConfigTransport(timeout time.Duration) http.RoundTripper {
	dialer := &net.Dialer{Timeout: timeout, KeepAlive: -1}
	return &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		DisableKeepAlives:     true,
		ForceAttemptHTTP2:     false,
		TLSHandshakeTimeout:   timeout,
		ResponseHeaderTimeout: timeout,
		ExpectContinueTimeout: timeout,
	}
}

func readBoundedProxyBody(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return nil, nil
	}
	if r.ContentLength > limit {
		return nil, &http.MaxBytesError{Limit: limit}
	}
	return io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
}

func validateLocalConfigProxySuffix(suffix string) error {
	if suffix == "" {
		return nil
	}
	if strings.HasPrefix(suffix, "/") || strings.Contains(suffix, "\\") || strings.IndexByte(suffix, 0) >= 0 {
		return errors.New("invalid path")
	}
	segments := strings.Split(suffix, "/")
	for index, segment := range segments {
		if segment == "" {
			if index == len(segments)-1 {
				continue
			}
			return errors.New("empty path segment")
		}
		if segment == "." || segment == ".." || !localConfigPathSegment.MatchString(segment) {
			return errors.New("invalid path segment")
		}
	}
	return nil
}

func stripLocalConfigProxyHeaders(header http.Header) {
	for name := range header {
		lower := strings.ToLower(name)
		if lower == "authorization" || lower == "proxy-authorization" || lower == "forwarded" ||
			lower == "x-real-ip" || strings.HasPrefix(lower, "x-forwarded-") {
			header.Del(name)
		}
	}
}

// resolveLocalConfigTarget returns only a validated loopback target that the
// named active or draft gNB currently references. Invalid canonical state is a
// service failure; unknown identities and absent optional consoles are 404.
func (s *Server) resolveLocalConfigTarget(gnbID, componentID string) (*url.URL, int) {
	if s.deps.Topology == nil {
		return nil, http.StatusServiceUnavailable
	}
	document := s.deps.Topology.Snapshot()
	if err := document.Validate(); err != nil {
		return nil, http.StatusServiceUnavailable
	}
	var selected *topology.GNB
	for index := range document.GNBs {
		if document.GNBs[index].ID == gnbID {
			selected = &document.GNBs[index]
			break
		}
	}
	if gnbID != "" && (selected == nil || !gnbReferencesComponent(*selected, componentID)) {
		return nil, http.StatusNotFound
	}
	var component *topology.Component
	for index := range document.Components {
		if document.Components[index].ID == componentID {
			component = &document.Components[index]
			break
		}
	}
	if component == nil || component.LocalOperator.URL == "" {
		return nil, http.StatusNotFound
	}
	if gnbID == "" && component.Role != topology.RoleRIC {
		return nil, http.StatusNotFound
	}
	if err := topology.ValidateLocalOperatorURL(component.LocalOperator.URL); err != nil {
		return nil, http.StatusServiceUnavailable
	}
	target, err := url.Parse(component.LocalOperator.URL)
	if err != nil {
		return nil, http.StatusServiceUnavailable
	}
	return target, http.StatusOK
}

func gnbReferencesComponent(gnb topology.GNB, componentID string) bool {
	if gnb.Lifecycle != topology.LifecycleActive && gnb.Lifecycle != topology.LifecycleDraft {
		return false
	}
	if gnb.CUCPComponent == componentID {
		return true
	}
	for _, ids := range [][]string{gnb.CUUPComponents, gnb.DUComponents, gnb.RICComponents} {
		for _, id := range ids {
			if id == componentID {
				return true
			}
		}
	}
	return false
}

func localConfigProxyPath(gnbID, componentID string) string {
	return fmt.Sprintf("/gnb/%s/components/%s/local-config/",
		url.PathEscape(gnbID), url.PathEscape(componentID))
}

func (s *Server) localConfigProxyPathFor(gnbID, componentID string) (string, bool) {
	if _, status := s.resolveLocalConfigTarget(gnbID, componentID); status != http.StatusOK {
		return "", false
	}
	return localConfigProxyPath(gnbID, componentID), true
}

type localConfigStatusWriter struct {
	http.ResponseWriter
	status   int
	resource string
}

func (w *localConfigStatusWriter) WriteHeader(status int) {
	if w.status != 0 {
		return
	}
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *localConfigStatusWriter) Write(payload []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(payload)
}

func (w *localConfigStatusWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (s *Server) recordLocalConfigProxyAudit(r *http.Request, response *localConfigStatusWriter) {
	principal := auth.PrincipalFromContext(r.Context())
	actor := principal.Username
	if actor == "" {
		actor = principal.Method
	}
	statusCode := response.status
	if statusCode == 0 {
		statusCode = http.StatusOK
	}
	event := audit.Event{
		Actor:     actor,
		Subsystem: "local-config-proxy",
		Action:    "update",
		Resource:  response.resource,
		Status:    "ok",
		Message:   fmt.Sprintf("component-local configuration request completed with HTTP %d", statusCode),
	}
	if statusCode < http.StatusOK || statusCode >= http.StatusBadRequest {
		event.Status = "error"
		event.Message = ""
		event.Error = fmt.Sprintf("component-local configuration request failed with HTTP %d", statusCode)
	}
	s.audit(event)
}
