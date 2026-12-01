// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testLogger struct{}

func (testLogger) Infof(string, ...any)  {}
func (testLogger) Warnf(string, ...any)  {}
func (testLogger) Errorf(string, ...any) {}

const (
	testCallbackToken = "0123456789abcdef0123456789abcdef"
	testRICIdentity   = "http://127.0.0.2:9081"
	testPolicyType    = "ORAN_QoSTarget_6.0.1"
)

func statusPath(ric, typeID, policyID string) string {
	return statusPathPrefix + "/" + url.PathEscape(ric) + "/" + url.PathEscape(typeID) + "/" + url.PathEscape(policyID)
}

func TestNotificationDestinationRoundTripsThroughTheReceiver(t *testing.T) {
	m := New(Config{RICs: []string{testRICIdentity}, StatusCallbackURL: "http://127.0.0.1:7090" + statusPathPrefix, StatusCallbackMaxBodyBytes: 256}, testLogger{})
	m.callbackToken = testCallbackToken
	dest := m.NotificationDestination(testRICIdentity, testPolicyType, "intent-x")
	u, err := url.Parse(dest)
	if err != nil {
		t.Fatal(err)
	}
	var got []PolicyStatusEvent
	var gotRIC string
	m.OnStatus(func(ric string, ev PolicyStatusEvent) { gotRIC = ric; got = append(got, ev) })
	req := httptest.NewRequest(http.MethodPost, u.RequestURI(), strings.NewReader(`{"enforceStatus":"NOT_ENFORCED","enforceReason":"OTHER_REASON"}`))
	req.Header.Set("Authorization", "Bearer "+testCallbackToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.Receiver().ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d body=%q", rec.Code, rec.Body.String())
	}
	if gotRIC != testRICIdentity || len(got) != 1 || got[0].TypeID != testPolicyType || got[0].PolicyID != "intent-x" || got[0].EnforceStatus != EnforceStatusNotEnforced || got[0].EnforceReason != "OTHER_REASON" {
		t.Fatalf("event = %s %+v", gotRIC, got)
	}
}

func TestStatusReceiverStrictRequestContract(t *testing.T) {
	m := New(Config{RICs: []string{testRICIdentity}, StatusCallbackMaxBodyBytes: 256}, testLogger{})
	m.callbackToken = testCallbackToken
	m.OnStatus(func(string, PolicyStatusEvent) {})

	validBody := `{"enforceStatus":"ENFORCED"}`
	known := statusPath(testRICIdentity, testPolicyType, "p-1")
	tests := []struct {
		name        string
		method      string
		path        string
		body        string
		token       string
		contentType string
		want        int
	}{
		{"method", http.MethodGet, known, "", "", "", http.StatusMethodNotAllowed},
		{"missing bearer", http.MethodPost, known, validBody, "", "application/json", http.StatusUnauthorized},
		{"wrong bearer", http.MethodPost, known, validBody, "wrong", "application/json", http.StatusUnauthorized},
		{"unknown RIC", http.MethodPost, statusPath("http://127.0.0.9:9081", testPolicyType, "p-1"), validBody, testCallbackToken, "application/json", http.StatusNotFound},
		{"legacy flat path", http.MethodPost, statusPathPrefix, validBody, testCallbackToken, "application/json", http.StatusNotFound},
		{"missing content type", http.MethodPost, known, validBody, testCallbackToken, "", http.StatusUnsupportedMediaType},
		{"undefined member", http.MethodPost, known, `{"enforceStatus":"ENFORCED","unexpected":true}`, testCallbackToken, "application/json", http.StatusBadRequest},
		{"reason without NOT_ENFORCED", http.MethodPost, known, `{"enforceStatus":"ENFORCED","enforceReason":"OTHER_REASON"}`, testCallbackToken, "application/json", http.StatusBadRequest},
		{"NOT_ENFORCED without reason", http.MethodPost, known, `{"enforceStatus":"NOT_ENFORCED"}`, testCallbackToken, "application/json", http.StatusBadRequest},
		{"reason outside enumeration", http.MethodPost, known, `{"enforceStatus":"NOT_ENFORCED","enforceReason":"BECAUSE"}`, testCallbackToken, "application/json", http.StatusBadRequest},
		{"trailing JSON", http.MethodPost, known, validBody + `{}`, testCallbackToken, "application/json", http.StatusBadRequest},
		{"valid", http.MethodPost, known, validBody, testCallbackToken, "application/json; charset=utf-8", http.StatusNoContent},
		{"valid NOT_ENFORCED", http.MethodPost, known, `{"enforceStatus":"NOT_ENFORCED","enforceReason":"SCOPE_NOT_APPLICABLE"}`, testCallbackToken, "application/json", http.StatusNoContent},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			if tt.token != "" {
				req.Header.Set("Authorization", "Bearer "+tt.token)
			}
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			recorder := httptest.NewRecorder()
			m.Receiver().ServeHTTP(recorder, req)
			if recorder.Code != tt.want {
				t.Fatalf("status = %d body=%q, want %d", recorder.Code, recorder.Body.String(), tt.want)
			}
		})
	}
}

func TestStatusReceiverRejectsBoundedAndChunkedOversizeBodies(t *testing.T) {
	m := New(Config{RICs: []string{testRICIdentity}, StatusCallbackMaxBodyBytes: 32}, testLogger{})
	m.callbackToken = testCallbackToken
	for _, chunked := range []bool{false, true} {
		t.Run(map[bool]string{false: "content-length", true: "chunked"}[chunked], func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, statusPath(testRICIdentity, testPolicyType, "p-1"), bytes.NewBufferString(strings.Repeat(" ", 128)+"{}"))
			req.Header.Set("Authorization", "Bearer "+testCallbackToken)
			req.Header.Set("Content-Type", "application/json")
			if chunked {
				req.ContentLength = -1
			}
			recorder := httptest.NewRecorder()
			m.Receiver().ServeHTTP(recorder, req)
			if recorder.Code != http.StatusRequestEntityTooLarge {
				t.Fatalf("status = %d body=%q, want 413", recorder.Code, recorder.Body.String())
			}
		})
	}
}

func TestDedicatedReceiverListenerHasMinimalSurfaceAndShutsDown(t *testing.T) {
	dir := t.TempDir()
	outboundTokenFile := filepath.Join(dir, "outbound.token")
	callbackTokenFile := filepath.Join(dir, "callback.token")
	if err := os.WriteFile(outboundTokenFile, []byte("outbound-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(callbackTokenFile, []byte(testCallbackToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Config{
		Enable:                          true,
		RICs:                            []string{testRICIdentity},
		HTTPTimeout:                     100 * time.Millisecond,
		BearerTokenFile:                 outboundTokenFile,
		StatusCallbackURL:               "http://127.0.0.1:1" + statusPathPrefix,
		StatusCallbackListenerMode:      "dedicated-loopback",
		StatusCallbackListenAddr:        "127.0.0.1:0",
		StatusCallbackBearerTokenFile:   callbackTokenFile,
		StatusCallbackMaxBodyBytes:      512,
		StatusCallbackReadHeaderTimeout: time.Second,
		StatusCallbackReadTimeout:       time.Second,
		StatusCallbackWriteTimeout:      time.Second,
		StatusCallbackShutdownTimeout:   time.Second,
	}, testLogger{})
	ctx, cancel := context.WithCancel(context.Background())
	if err := m.Start(ctx); err != nil {
		cancel()
		t.Fatal(err)
	}
	cancel()
	m.callbackMu.Lock()
	addr := m.callbackAddr
	m.callbackMu.Unlock()
	client := &http.Client{Timeout: time.Second}

	for _, path := range []string{"/", "/logs", "/gnb/", statusPathPrefix + "/extra", "/A1-P/v2/policytypes"} {
		resp, err := client.Get("http://" + addr + path)
		if err != nil {
			m.Stop()
			t.Fatalf("GET %s: %v", path, err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			m.Stop()
			t.Fatalf("GET %s status = %d, want 404", path, resp.StatusCode)
		}
	}

	// The A1-EI Producer resources sit on the same listener behind the
	// same credential.
	resp, err := client.Get("http://" + addr + eiAPIRoot + "/eitypes")
	if err != nil {
		m.Stop()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		m.Stop()
		t.Fatalf("unauthenticated GET /eitypes = %d, want 401", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+eiAPIRoot+"/eitypes", nil)
	req.Header.Set("Authorization", "Bearer "+testCallbackToken)
	resp, err = client.Do(req)
	if err != nil {
		m.Stop()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		m.Stop()
		t.Fatalf("GET /eitypes = %d, want 200", resp.StatusCode)
	}

	req, err = http.NewRequest(http.MethodPost, "http://"+addr+statusPath(testRICIdentity, testPolicyType, "p-1"), strings.NewReader(`{"enforceStatus":"ENFORCED"}`))
	if err != nil {
		m.Stop()
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+testCallbackToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err = client.Do(req)
	if err != nil {
		m.Stop()
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		m.Stop()
		t.Fatalf("notification status = %d, want 204", resp.StatusCode)
	}
	m.Stop()

	if _, err := client.Get("http://" + addr + statusPathPrefix); err == nil {
		t.Fatal("receiver listener still accepted a connection after Stop")
	}
}

func TestReadCallbackTokenRejectsNonExactAndUnboundedFiles(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "valid.token")
	if err := os.WriteFile(valid, []byte(testCallbackToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := readCallbackToken(valid); err != nil || got != testCallbackToken {
		t.Fatalf("valid callback token = %q, %v", got, err)
	}

	multiline := filepath.Join(dir, "multiline.token")
	if err := os.WriteFile(multiline, []byte(testCallbackToken+"\nsecond-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCallbackToken(multiline); err == nil {
		t.Fatal("multi-line callback token was accepted")
	}

	oversize := filepath.Join(dir, "oversize.token")
	if err := os.WriteFile(oversize, []byte(strings.Repeat("x", 4098)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCallbackToken(oversize); err == nil {
		t.Fatal("oversize callback token file was accepted")
	}

	link := filepath.Join(dir, "link.token")
	if err := os.Symlink(valid, link); err == nil {
		if _, err := readCallbackToken(link); err == nil {
			t.Fatal("symlink callback token was accepted")
		}
	}
}
