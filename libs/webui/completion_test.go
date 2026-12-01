package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCompletionAsset(t *testing.T) {
	r := httptest.NewRecorder()
	Completion(r, httptest.NewRequest("GET", "/field-completion.js", nil))
	if r.Code != 200 || !strings.Contains(r.Body.String(), "ArrowRight") || r.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("completion asset unavailable")
	}
	w := httptest.NewRecorder()
	Completion(w, httptest.NewRequest("POST", "/field-completion.js", nil))
	if w.Code != 405 {
		t.Fatal(w.Code)
	}
}
