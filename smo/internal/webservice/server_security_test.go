// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestPublicDashboardOmitsA1CallbackWithoutExplicitDevHandler(t *testing.T) {
	server := &Server{}
	router := chi.NewRouter()
	server.installRoutes(router)
	recorder := httptest.NewRecorder()
	for _, path := range []string{"/a1/status/ric/type/policy", "/A1-EI/v1/eitypes"} {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		recorder = httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		if recorder.Code != http.StatusNotFound {
			t.Fatalf("POST %s = %d, want 404 on production public router", path, recorder.Code)
		}
	}
}

func TestValidateTLSFilesFailsClosed(t *testing.T) {
	if err := validateTLSFiles("only-cert.pem", ""); err == nil {
		t.Fatal("partial TLS configuration was accepted")
	}
	dir := t.TempDir()
	if err := validateTLSFiles(filepath.Join(dir, "missing.crt"), filepath.Join(dir, "missing.key")); err == nil {
		t.Fatal("missing TLS material was accepted")
	}
}
