// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeProducer is a minimal A1-P Producer recording what the consumer
// sent, answering as A1AP Annex A.2 defines.
type fakeProducer struct {
	t       *testing.T
	token   string
	policy  map[string]string // typeId/policyId -> body
	dest    map[string]string // typeId/policyId -> notificationDestination
	handler http.Handler
}

func newFakeProducer(t *testing.T, token string) *fakeProducer {
	f := &fakeProducer{t: t, token: token, policy: map[string]string{}, dest: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /A1-P/v2/policytypes", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`["` + testPolicyType + `"]`))
	})
	mux.HandleFunc("GET /A1-P/v2/policytypes/{typeId}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("typeId") != testPolicyType {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404,"detail":"policy type is not supported"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"policySchema":{"$id":"https://schemas.o-ran.org/jsonschemas/a1td/oran_qostarget_6.0.1","type":"object"},"statusSchema":{"type":"object"}}`))
	})
	mux.HandleFunc("PUT /A1-P/v2/policytypes/{typeId}/policies/{policyId}", func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("typeId") + "/" + r.PathValue("policyId")
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "content type", http.StatusBadRequest)
			return
		}
		var body strings.Builder
		buf := make([]byte, 4096)
		for {
			n, err := r.Body.Read(buf)
			body.Write(buf[:n])
			if err != nil {
				break
			}
		}
		if !json.Valid([]byte(body.String())) || strings.Contains(body.String(), `"reject"`) {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"title":"Bad Request","status":400,"detail":"not valid against the schema"}`))
			return
		}
		_, updating := f.policy[key]
		f.policy[key] = body.String()
		f.dest[key] = r.URL.Query().Get("notificationDestination")
		w.Header().Set("Content-Type", "application/json")
		if updating {
			w.WriteHeader(http.StatusOK)
		} else {
			w.Header().Set("Location", r.URL.Path)
			w.WriteHeader(http.StatusCreated)
		}
		_, _ = w.Write([]byte(body.String()))
	})
	mux.HandleFunc("GET /A1-P/v2/policytypes/{typeId}/policies/{policyId}/status", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := f.policy[r.PathValue("typeId")+"/"+r.PathValue("policyId")]; !ok {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"enforceStatus":"NOT_ENFORCED","enforceReason":"STATEMENT_NOT_APPLICABLE"}`))
	})
	mux.HandleFunc("DELETE /A1-P/v2/policytypes/{typeId}/policies/{policyId}", func(w http.ResponseWriter, r *http.Request) {
		key := r.PathValue("typeId") + "/" + r.PathValue("policyId")
		if _, ok := f.policy[key]; !ok {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"title":"Not Found","status":404}`))
			return
		}
		delete(f.policy, key)
		w.WriteHeader(http.StatusNoContent)
	})
	f.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	})
	return f
}

func startedManager(t *testing.T, rics ...string) *Manager {
	t.Helper()
	dir := t.TempDir()
	outbound := filepath.Join(dir, "outbound.token")
	callback := filepath.Join(dir, "callback.token")
	if err := os.WriteFile(outbound, []byte("outbound-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(callback, []byte(testCallbackToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := New(Config{
		Enable:                        true,
		RICs:                          rics,
		HTTPTimeout:                   2 * time.Second,
		BearerTokenFile:               outbound,
		StatusCallbackURL:             "http://127.0.0.1:7090" + statusPathPrefix,
		StatusCallbackListenerMode:    "dashboard-auth-none",
		StatusCallbackBearerTokenFile: callback,
		StatusCallbackMaxBodyBytes:    65536,
	}, testLogger{})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	return m
}

func TestPolicyManagementConsumerProcedures(t *testing.T) {
	producer := newFakeProducer(t, "outbound-token")
	srv := httptest.NewServer(producer.handler)
	defer srv.Close()
	m := startedManager(t, srv.URL)
	ctx := context.Background()

	types, err := m.PolicyTypes(ctx, srv.URL)
	if err != nil || len(types) != 1 || types[0] != testPolicyType {
		t.Fatalf("PolicyTypes = %v %v", types, err)
	}
	pt, err := m.PolicyType(ctx, srv.URL, testPolicyType)
	if err != nil || pt.PolicySchema["$id"] == nil {
		t.Fatalf("PolicyType = %+v %v", pt, err)
	}
	if _, err := m.PolicyType(ctx, srv.URL, "ORAN_EnergySaving_4.0.0"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unsupported type error = %v, want ErrNotFound", err)
	}

	if _, err := m.PutPolicy(ctx, srv.URL, testPolicyType, "p1", json.RawMessage(`{"reject":true}`)); err == nil {
		t.Fatal("producer 400 must surface as an error")
	} else if !strings.Contains(err.Error(), "not valid against the schema") {
		t.Fatalf("400 detail not carried: %v", err)
	}
	created, err := m.PutPolicy(ctx, srv.URL, testPolicyType, "p1", json.RawMessage(`{"scope":{"qosId":{"5qI":1}},"qosObjectives":{"gfbr":1}}`))
	if err != nil || !created {
		t.Fatalf("create = %v %v", created, err)
	}
	if dest := producer.dest[testPolicyType+"/p1"]; dest != m.NotificationDestination(srv.URL, testPolicyType, "p1") || !strings.HasPrefix(dest, "http://127.0.0.1:7090"+statusPathPrefix+"/") {
		t.Fatalf("notificationDestination = %q", dest)
	}
	created, err = m.PutPolicy(ctx, srv.URL, testPolicyType, "p1", json.RawMessage(`{"scope":{"qosId":{"5qI":1}},"qosObjectives":{"gfbr":2}}`))
	if err != nil || created {
		t.Fatalf("update = %v %v", created, err)
	}
	st, err := m.PolicyStatus(ctx, srv.URL, testPolicyType, "p1")
	if err != nil || st.EnforceStatus != EnforceStatusNotEnforced || st.EnforceReason != "STATEMENT_NOT_APPLICABLE" {
		t.Fatalf("PolicyStatus = %+v %v", st, err)
	}
	if err := m.DeletePolicy(ctx, srv.URL, testPolicyType, "p1"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeletePolicy(ctx, srv.URL, testPolicyType, "p1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("second delete = %v, want ErrNotFound", err)
	}
	if err := m.DeletePolicyAll(ctx, testPolicyType, "p1"); err != nil {
		t.Fatalf("DeletePolicyAll on an absent policy must not fail: %v", err)
	}
	if h := m.HealthSnapshot()[srv.URL]; !h.OK {
		t.Fatalf("health = %+v", h)
	}
	if _, err := m.PolicyTypes(ctx, "http://127.0.0.9:1"); err == nil {
		t.Fatal("unknown RIC must be rejected")
	}
}

func TestConsumerRequiresLoadedCredential(t *testing.T) {
	srv := httptest.NewServer(newFakeProducer(t, "outbound-token").handler)
	defer srv.Close()
	m := New(Config{RICs: []string{srv.URL}, HTTPTimeout: time.Second}, testLogger{})
	if _, err := m.PolicyTypes(context.Background(), srv.URL); err == nil || !strings.Contains(err.Error(), "credential") {
		t.Fatalf("expected credential error before Start, got %v", err)
	}
}
