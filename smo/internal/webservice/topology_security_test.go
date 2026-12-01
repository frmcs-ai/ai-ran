// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type topologySecurityStub struct{}

func (topologySecurityStub) Snapshot() topology.Document { return topology.Document{} }
func (topologySecurityStub) ApplyGNB(uint64, topology.GNB, []topology.Component) (topology.Document, error) {
	return topology.Document{}, nil
}
func (topologySecurityStub) DeleteGNB(uint64, string) (topology.Document, error) {
	return topology.Document{}, nil
}

func TestIssueTopologyCSRF_IssuesAndReusesCanonicalToken(t *testing.T) {
	s := &Server{}
	req := httptest.NewRequest(http.MethodGet, "http://smo.test/gnb/new", nil)
	rec := httptest.NewRecorder()
	token, err := s.issueTopologyCSRF(rec, req)
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != topologyCSRFBytes {
		t.Fatalf("token is not canonical %d-byte base64url: len=%d err=%v", topologyCSRFBytes, len(raw), err)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies=%d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != topologyCSRFCookieName || cookie.Value != token || cookie.Path != "/" {
		t.Fatalf("unexpected cookie: %#v", cookie)
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Secure {
		t.Fatalf("unexpected HTTP cookie attributes: %#v", cookie)
	}

	reuseReq := httptest.NewRequest(http.MethodGet, "https://smo.test/gnb/12347/edit", nil)
	reuseReq.AddCookie(cookie)
	reuseRec := httptest.NewRecorder()
	reused, err := s.issueTopologyCSRF(reuseRec, reuseReq)
	if err != nil {
		t.Fatalf("reuse token: %v", err)
	}
	if reused != token {
		t.Fatalf("reused token %q, want %q", reused, token)
	}
	reusedCookies := reuseRec.Result().Cookies()
	if len(reusedCookies) != 1 || !reusedCookies[0].Secure {
		t.Fatalf("HTTPS response did not set Secure cookie: %#v", reusedCookies)
	}
}

func TestValidateTopologyCSRF(t *testing.T) {
	token := base64.RawURLEncoding.EncodeToString(make([]byte, topologyCSRFBytes))
	otherRaw := make([]byte, topologyCSRFBytes)
	otherRaw[0] = 1
	other := base64.RawURLEncoding.EncodeToString(otherRaw)

	tests := []struct {
		name       string
		body       url.Values
		queryToken string
		cookies    []string
		wantErr    bool
	}{
		{name: "valid", body: url.Values{topologyCSRFFormField: {token}}, cookies: []string{token}},
		{name: "mismatch", body: url.Values{topologyCSRFFormField: {other}}, cookies: []string{token}, wantErr: true},
		{name: "missing form", body: url.Values{}, cookies: []string{token}, wantErr: true},
		{name: "missing cookie", body: url.Values{topologyCSRFFormField: {token}}, wantErr: true},
		{name: "query only", body: url.Values{}, queryToken: token, cookies: []string{token}, wantErr: true},
		{name: "body plus query", body: url.Values{topologyCSRFFormField: {token}}, queryToken: token, cookies: []string{token}, wantErr: true},
		{name: "duplicate form", body: url.Values{topologyCSRFFormField: {token, token}}, cookies: []string{token}, wantErr: true},
		{name: "duplicate cookie", body: url.Values{topologyCSRFFormField: {token}}, cookies: []string{token, token}, wantErr: true},
		{name: "whitespace is not normalized", body: url.Values{topologyCSRFFormField: {" " + token}}, cookies: []string{token}, wantErr: true},
		{name: "non canonical cookie", body: url.Values{topologyCSRFFormField: {token + "="}}, cookies: []string{token + "="}, wantErr: true},
	}

	s := &Server{}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := "http://smo.test/gnb/12347/edit"
			if tc.queryToken != "" {
				endpoint += "?" + topologyCSRFFormField + "=" + url.QueryEscape(tc.queryToken)
			}
			req := httptest.NewRequest(http.MethodPost, endpoint, strings.NewReader(tc.body.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			for _, value := range tc.cookies {
				req.AddCookie(&http.Cookie{Name: topologyCSRFCookieName, Value: value})
			}
			err := s.validateTopologyCSRF(req)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validate error=%v, wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestTopologyMutationGuardFailsClosed(t *testing.T) {
	noneAuth, err := auth.New(auth.Config{Mode: "none"})
	if err != nil {
		t.Fatalf("new none auth: %v", err)
	}
	basicAuth := newTopologyBasicAuth(t)
	store := topologySecurityStub{}

	tests := []struct {
		name       string
		server     *Server
		wantManage bool
		wantStatus int
	}{
		{name: "missing topology", server: &Server{deps: Deps{Auth: basicAuth}}, wantStatus: http.StatusServiceUnavailable},
		{name: "missing auth", server: &Server{deps: Deps{Topology: store}}, wantStatus: http.StatusForbidden},
		{name: "none auth", server: &Server{deps: Deps{Topology: store, Auth: noneAuth}}, wantStatus: http.StatusForbidden},
		{name: "basic anonymous", server: &Server{deps: Deps{Topology: store, Auth: basicAuth}}, wantManage: true, wantStatus: http.StatusForbidden},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.server.canManageTopology(); got != tc.wantManage {
				t.Fatalf("canManageTopology=%v, want %v", got, tc.wantManage)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/gnb", nil)
			if tc.server.requireTopologyMutator(rec, req) {
				t.Fatal("guard admitted request")
			}
			if rec.Code != tc.wantStatus {
				t.Fatalf("status=%d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}
}

func TestTopologyMutationGuardAdmitsAuthenticatedBasicPrincipal(t *testing.T) {
	basicAuth := newTopologyBasicAuth(t)
	s := &Server{deps: Deps{Topology: topologySecurityStub{}, Auth: basicAuth}}
	called := false
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = s.requireTopologyMutator(w, r)
		if called {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	handler := basicAuth.Middleware(inner)
	req := httptest.NewRequest(http.MethodPost, "/gnb", nil)
	req.SetBasicAuth("operator", "secret")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if !called || rec.Code != http.StatusNoContent {
		t.Fatalf("called=%v status=%d, want true/%d", called, rec.Code, http.StatusNoContent)
	}
}

func newTopologyBasicAuth(t *testing.T) *auth.Authenticator {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	path := filepath.Join(t.TempDir(), "users.htpasswd")
	if err := os.WriteFile(path, []byte("operator:"+string(hash)+"\n"), 0o600); err != nil {
		t.Fatalf("write users file: %v", err)
	}
	a, err := auth.New(auth.Config{Mode: "basic", UsersFile: path, Realm: "test"})
	if err != nil {
		t.Fatalf("new basic auth: %v", err)
	}
	return a
}

var _ TopologyDep = topologySecurityStub{}
