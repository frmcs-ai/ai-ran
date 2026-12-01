package configconsole

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOperationTokenRequiresActiveMatchingLease(t *testing.T) {
	m, credential, now := newTestManager(t, testConfig{LogLevel: "INFO", Timer: time.Second})
	grant, err := m.Acquire(credential, "operator", "capture diagnostics", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, token, csrf string
		status            int
	}{{"no lease", "", "", 403}, {"mismatched", grant.Token, "wrong", 403}, {"active", grant.Token, grant.CSRF, 200}} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/v1/operation-token", nil)
			r.AddCookie(&http.Cookie{Name: leaseCookieName, Value: tc.token})
			r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: tc.csrf})
			w := httptest.NewRecorder()
			m.Handler().ServeHTTP(w, r)
			if w.Code != tc.status || strings.Contains(w.Body.String(), grant.Token) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
	*now = now.Add(2 * time.Minute)
	r := httptest.NewRequest("GET", "/api/v1/operation-token", nil)
	r.AddCookie(&http.Cookie{Name: leaseCookieName, Value: grant.Token})
	r.AddCookie(&http.Cookie{Name: csrfCookieName, Value: grant.CSRF})
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
}
