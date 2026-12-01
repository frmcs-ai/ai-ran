// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"io/fs"
	"net/http"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestTargetRoutesRemainReadOnlyProjection(t *testing.T) {
	router := chi.NewRouter()
	server := &Server{}
	server.installRoutes(router)

	want := map[string]bool{
		"GET /targets/{name}/cm": true,
	}
	got := make(map[string]bool)
	if err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if strings.HasPrefix(route, "/targets") {
			got[method+" "+route] = true
		}
		return nil
	}); err != nil {
		t.Fatalf("walk routes: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("target routes = %v, want only %v", got, want)
	}
	for route := range want {
		if !got[route] {
			t.Fatalf("missing read-only target route %q; got %v", route, got)
		}
	}
}

func TestTemplatesDoNotLinkRemovedTargetLifecycleRoutes(t *testing.T) {
	templates, err := fs.Sub(templateFS, "templates")
	if err != nil {
		t.Fatalf("template filesystem: %v", err)
	}
	forbidden := []string{"/bootstrap", "/reconnect", "/delete", "/edit", "/new", "/add"}
	err = fs.WalkDir(templates, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".html") {
			return nil
		}
		body, readErr := fs.ReadFile(templates, path)
		if readErr != nil {
			return readErr
		}
		for _, line := range strings.Split(string(body), "\n") {
			for _, suffix := range forbidden {
				if strings.Contains(line, "/targets/{{") && strings.Contains(line, suffix) {
					t.Errorf("%s links removed target lifecycle route: %s", path, strings.TrimSpace(line))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk templates: %v", err)
	}
}
