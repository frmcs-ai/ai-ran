package configconsole

import (
	"net/http"
	"os"
	"testing"
	"time"
)

// Synthetic source only. Never proxy or mutate an actual NF from this fixture.
func TestLogStorageBrowserFixture(t *testing.T) {
	if os.Getenv("MMT_LOG_STORAGE_BROWSER_FIXTURE") != "1" {
		t.Skip("opt-in synthetic browser fixture")
	}
	m, grant, log, _, _ := storageManager(t)
	m.activeLease.ExpiresAt = time.Now().Add(10 * time.Minute)
	log.Infof("Synthetic source evidence")
	req := storageRequest(t, m, "archive-current")
	if _, err := m.ApplyLogStorage(grant.Token, grant.CSRF, req); err != nil {
		t.Fatal(err)
	}
	log.Infof("Synthetic live record")
	done := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/stop", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(405)
			return
		}
		select {
		case done <- struct{}{}:
		default:
		}
	})
	mux.Handle("/local-config/", http.StripPrefix("/local-config", m.Handler()))
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: leaseCookieName, Value: grant.Token, Path: "/local-config/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.SetCookie(w, &http.Cookie{Name: csrfCookieName, Value: grant.CSRF, Path: "/local-config/", SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, "/local-config/log-storage/", 303)
	})
	server := &http.Server{Addr: "127.0.0.1:17095", Handler: mux, ReadHeaderTimeout: time.Second}
	t.Cleanup(func() { server.Close() })
	errors := make(chan error, 1)
	go func() { errors <- server.ListenAndServe() }()
	select {
	case <-done:
	case err := <-errors:
		t.Fatal(err)
	case <-time.After(8 * time.Minute):
		t.Fatal("browser fixture timed out")
	}
}
