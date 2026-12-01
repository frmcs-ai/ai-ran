// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package auth

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var os_WriteFile = os.WriteFile

func TestNoneMode_AdmitsEverything(t *testing.T) {
	a, _ := New(Config{Mode: "none"})
	srv := wrap(a)
	r := httptest.NewRequest("POST", "/targets/", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("none mode rejected: %d", w.Code)
	}
}

func TestBasic_AdmitsValidRejectsInvalid(t *testing.T) {
	dir := t.TempDir()
	users := filepath.Join(dir, "users")
	hash, _ := HashPassword("s3cret")
	if err := writeFile(users, "alice:"+hash+"\n# comment\n"); err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Mode: "basic", UsersFile: users})
	if err != nil {
		t.Fatal(err)
	}
	srv := wrap(a)

	// no credentials → 401
	r := httptest.NewRequest("GET", "/gnb/", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("no creds: got %d, want 401", w.Code)
	}
	auth := w.Header().Get("WWW-Authenticate")
	if !strings.HasPrefix(auth, "Basic ") {
		t.Errorf("bad WWW-Authenticate: %q", auth)
	}

	// valid creds → 200
	r = httptest.NewRequest("GET", "/gnb/", nil)
	r.SetBasicAuth("alice", "s3cret")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("valid creds: got %d, want 200", w.Code)
	}

	// wrong password → 401
	r = httptest.NewRequest("GET", "/gnb/", nil)
	r.SetBasicAuth("alice", "wrong")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("wrong pw: got %d, want 401", w.Code)
	}

	// unknown user → 401
	r = httptest.NewRequest("GET", "/gnb/", nil)
	r.SetBasicAuth("eve", "anything")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("unknown user: got %d, want 401", w.Code)
	}
}

func TestBearer_AdmitsValidToken(t *testing.T) {
	dir := t.TempDir()
	tokens := filepath.Join(dir, "tokens")
	if err := writeFile(tokens, "alice: tok-12345678\n"); err != nil {
		t.Fatal(err)
	}
	a, err := New(Config{Mode: "bearer", TokensFile: tokens})
	if err != nil {
		t.Fatal(err)
	}
	srv := wrap(a)

	r := httptest.NewRequest("GET", "/gnb/", nil)
	r.Header.Set("Authorization", "Bearer tok-12345678")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("valid bearer: got %d", w.Code)
	}

	r = httptest.NewRequest("GET", "/gnb/", nil)
	r.Header.Set("Authorization", "Bearer nope")
	w = httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("invalid bearer: got %d", w.Code)
	}
}

func TestPublicPath_BypassesAuth(t *testing.T) {
	dir := t.TempDir()
	users := filepath.Join(dir, "users")
	hash, _ := HashPassword("s")
	_ = writeFile(users, "u:"+hash+"\n")
	a, _ := New(Config{Mode: "basic", UsersFile: users})
	srv := wrap(a)

	for _, path := range []string{"/healthz", "/static/css/app.css", "/favicon.ico"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code == 401 {
			t.Errorf("%s gated unexpectedly", path)
		}
	}
}

func TestRequireMutator_RejectsAnonymousInBasicMode(t *testing.T) {
	dir := t.TempDir()
	users := filepath.Join(dir, "users")
	hash, _ := HashPassword("s")
	_ = writeFile(users, "u:"+hash+"\n")
	a, _ := New(Config{Mode: "basic", UsersFile: users})

	// Build a handler tree where the inner handler is RequireMutator.
	inner := a.RequireMutator(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(200)
	})
	srv := a.Middleware(http.HandlerFunc(inner))
	r := httptest.NewRequest("POST", "/targets/", nil)
	// No credentials — Middleware returns 401, RequireMutator never
	// runs.
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Errorf("anon POST: got %d, want 401", w.Code)
	}
}

func TestHashPassword_Verifies(t *testing.T) {
	h, err := HashPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	// Round-trip via a 1-user file.
	dir := t.TempDir()
	users := filepath.Join(dir, "u")
	_ = writeFile(users, "x:"+h+"\n")
	a, _ := New(Config{Mode: "basic", UsersFile: users})
	r := httptest.NewRequest("GET", "/gnb/", nil)
	r.SetBasicAuth("x", "hunter2")
	w := httptest.NewRecorder()
	wrap(a).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Errorf("round-trip auth: got %d", w.Code)
	}
}

// wrap composes the Middleware over a 200-OK leaf handler.
func wrap(a *Authenticator) http.Handler {
	return a.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(200)
	}))
}

func writeFile(path, content string) error {
	return writeAll(path, []byte(content))
}

// kept separate so we can swap to a fake on a tiny filesystem if
// needed later
func writeAll(path string, b []byte) error {
	return os_WriteFile(path, b, 0o600)
}
