// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"

	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
)

const (
	topologyCSRFCookieName = "smo_topology_csrf"
	topologyCSRFFormField  = "csrf_token"
	topologyCSRFBytes      = 32
)

// canManageTopology controls whether topology mutation affordances are shown.
// Mutation is deliberately unavailable in unauthenticated lab mode: a public
// dashboard may remain readable, but it must never become a topology writer.
func (s *Server) canManageTopology() bool {
	return s != nil && s.deps.Topology != nil && s.deps.Auth != nil && s.deps.Auth.Mode() != "none"
}

// requireTopologyMutator is the fail-closed guard used by every topology POST.
// Authentication middleware must already have attached the request principal.
func (s *Server) requireTopologyMutator(w http.ResponseWriter, r *http.Request) bool {
	if s == nil || s.deps.Topology == nil {
		http.Error(w, "topology management unavailable", http.StatusServiceUnavailable)
		return false
	}
	if s.deps.Auth == nil || s.deps.Auth.Mode() == "none" {
		http.Error(w, "topology mutation requires authenticated mode", http.StatusForbidden)
		return false
	}
	if !auth.PrincipalFromContext(r.Context()).IsAuthenticated() {
		http.Error(w, "topology mutation requires an authenticated principal", http.StatusForbidden)
		return false
	}
	return true
}

// issueTopologyCSRF returns the token to render into a topology form and sets
// the matching HttpOnly cookie. A well-formed existing session token is reused.
func (s *Server) issueTopologyCSRF(w http.ResponseWriter, r *http.Request) (string, error) {
	cookies := r.CookiesNamed(topologyCSRFCookieName)
	if len(cookies) > 1 {
		return "", errors.New("topology CSRF cookie is ambiguous")
	}

	token := ""
	if len(cookies) == 1 && validateTopologyCSRFToken(cookies[0].Value) == nil {
		token = cookies[0].Value
	} else {
		raw := make([]byte, topologyCSRFBytes)
		if _, err := rand.Read(raw); err != nil {
			return "", fmt.Errorf("generate topology CSRF token: %w", err)
		}
		token = base64.RawURLEncoding.EncodeToString(raw)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     topologyCSRFCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   r.TLS != nil,
		SameSite: http.SameSiteStrictMode,
	})
	return token, nil
}

// validateTopologyCSRF requires exactly one canonical cookie token and exactly
// one identical token in the POST body. Query-string values are not accepted.
func (s *Server) validateTopologyCSRF(r *http.Request) error {
	cookies := r.CookiesNamed(topologyCSRFCookieName)
	if len(cookies) != 1 {
		return errors.New("topology CSRF cookie is missing or ambiguous")
	}
	cookieToken := cookies[0].Value
	if err := validateTopologyCSRFToken(cookieToken); err != nil {
		return err
	}
	if _, present := r.URL.Query()[topologyCSRFFormField]; present {
		return errors.New("topology CSRF token must not be supplied in the query string")
	}
	if err := r.ParseForm(); err != nil {
		return fmt.Errorf("parse topology form: %w", err)
	}
	values := r.PostForm[topologyCSRFFormField]
	if len(values) != 1 {
		return errors.New("topology CSRF form token is missing or ambiguous")
	}
	formToken := values[0]
	if err := validateTopologyCSRFToken(formToken); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(cookieToken), []byte(formToken)) != 1 {
		return errors.New("topology CSRF token mismatch")
	}
	return nil
}

func validateTopologyCSRFToken(token string) error {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != topologyCSRFBytes {
		return errors.New("topology CSRF token is malformed")
	}
	if base64.RawURLEncoding.EncodeToString(raw) != token {
		return errors.New("topology CSRF token is not canonical")
	}
	return nil
}
