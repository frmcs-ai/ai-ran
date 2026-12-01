// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package a1

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	a1policy "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/policy"
)

type nopLog struct{}

func (nopLog) Infof(string, ...any)  {}
func (nopLog) Warnf(string, ...any)  {}
func (nopLog) Errorf(string, ...any) {}

const (
	testBearerToken   = "test-token"
	testCallbackToken = "test-callback-token"
	testPolicyType    = "ORAN_QoSTarget_6.0.1"
)

// testPolicy is valid against A1TD clause 7.2.1.3.1 (QoS target): a scope
// of qosId + cellId and one QoS objective.
const testPolicy = `{"scope":{"qosId":{"5qI":1},"cellId":{"plmnId":{"mcc":"001","mnc":"01"},"cId":{"ncI":12345}}},"qosObjectives":{"gfbr":1000}}`

func testServerConfig(t *testing.T, addr string) Config {
	t.Helper()
	dir := t.TempDir()
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte(testBearerToken), 0o600); err != nil {
		t.Fatal(err)
	}
	callbackTokenPath := filepath.Join(dir, "callback-token")
	if err := os.WriteFile(callbackTokenPath, []byte(testCallbackToken), 0o600); err != nil {
		t.Fatal(err)
	}
	return Config{
		Enable: true, BindAddr: addr,
		PolicyTypes:             []string{testPolicyType},
		BearerTokenFile:         tokenPath,
		CallbackBearerTokenFile: callbackTokenPath,
		StateFile:               filepath.Join(dir, "a1-state.json"),
		ReadHeaderTimeout:       time.Second,
		ReadTimeout:             2 * time.Second,
		WriteTimeout:            2 * time.Second,
		IdleTimeout:             2 * time.Second,
		ShutdownTimeout:         time.Second,
		CallbackTimeout:         time.Second,
		InitialPolicyStatus:     EnforceStatusEnforced,
	}
}

// startTestServer starts a producer on a loopback port and returns a
// generated A1-P client bound to it.
func startTestServer(t *testing.T, cfg Config) (*Server, *a1policy.ClientWithResponses) {
	t.Helper()
	srv := NewServer(cfg, nopLog{})
	if err := srv.Start(t.Context()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(srv.Stop)
	client, err := a1policy.NewClientWithResponses("http://"+cfg.BindAddr+apiRoot, a1policy.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+testBearerToken)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return srv, client
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln := httptest.NewUnstartedServer(http.NotFoundHandler())
	addr := ln.Listener.Addr().String()
	ln.Listener.Close()
	return addr
}

func TestConfigValidateRequiresA1TDPolicyTypesAndStatusPairing(t *testing.T) {
	cfg := testServerConfig(t, "127.0.0.1:0")
	cfg.PolicyTypes = []string{"ORAN_Made_Up_1.0.0"}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "policy_types") {
		t.Fatalf("expected unknown policy type rejection, got %v", err)
	}
	cfg = testServerConfig(t, "127.0.0.1:0")
	cfg.InitialPolicyStatus = EnforceStatusNotEnforced
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "enforceReason") {
		t.Fatalf("expected NOT_ENFORCED to require enforceReason, got %v", err)
	}
	cfg.InitialPolicyStatusReason = "OTHER_REASON"
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected valid, got %v", err)
	}
	cfg.InitialPolicyStatus = EnforceStatusEnforced
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected ENFORCED with a reason to be rejected")
	}
}

func TestA1PolicyManagementProcedures(t *testing.T) {
	cfg := testServerConfig(t, freeAddr(t))
	srv, client := startTestServer(t, cfg)
	ctx := t.Context()

	// 5.2.3.2 Query policy type identifiers.
	types, err := client.GetPolicytypesWithResponse(ctx)
	if err != nil || types.StatusCode() != http.StatusOK {
		t.Fatalf("GET /policytypes: %v %v", err, types.Status())
	}
	if got := *types.JSON200; len(got) != 1 || got[0] != testPolicyType {
		t.Fatalf("policy types = %v", got)
	}

	// 5.2.3.3 Query policy type: the A1TD schemas.
	pt, err := client.GetPolicytypesPolicyTypeIdWithResponse(ctx, testPolicyType)
	if err != nil || pt.StatusCode() != http.StatusOK {
		t.Fatalf("GET /policytypes/{id}: %v %v", err, pt.Status())
	}
	if pt.JSON200.PolicySchema["$id"] != "https://schemas.o-ran.org/jsonschemas/a1td/oran_qostarget_6.0.1" {
		t.Fatalf("policySchema $id = %v", pt.JSON200.PolicySchema["$id"])
	}
	if pt.JSON200.StatusSchema == nil || (*pt.JSON200.StatusSchema)["type"] != "object" {
		t.Fatalf("statusSchema = %v", pt.JSON200.StatusSchema)
	}
	unknown, _ := client.GetPolicytypesPolicyTypeIdWithResponse(ctx, "ORAN_EnergySaving_4.0.0")
	if unknown.StatusCode() != http.StatusNotFound || unknown.ApplicationproblemJSON404 == nil {
		t.Fatalf("unsupported type: %v", unknown.Status())
	}

	// 5.2.4.3 Create policy: a policy not valid against the type schema
	// is rejected (5.2.2.2).
	var invalid a1policy.PolicyObject
	_ = json.Unmarshal([]byte(`{"scope":{"qosId":{"5qI":1}},"qosObjectives":{}}`), &invalid)
	bad, err := client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p1", nil, invalid)
	if err != nil || bad.StatusCode() != http.StatusBadRequest || bad.ApplicationproblemJSON400 == nil {
		t.Fatalf("invalid policy: %v %v", err, bad.Status())
	}

	var policy a1policy.PolicyObject
	_ = json.Unmarshal([]byte(testPolicy), &policy)
	dest := "http://127.0.0.1:1/a1/status/x"
	created, err := client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p1",
		&a1policy.PutPolicytypesPolicyTypeIdPoliciesPolicyIdParams{NotificationDestination: &dest}, policy)
	if err != nil || created.StatusCode() != http.StatusCreated {
		t.Fatalf("create: %v %v %s", err, created.Status(), created.Body)
	}
	if loc := created.HTTPResponse.Header.Get("Location"); !strings.HasSuffix(loc, "/A1-P/v2/policytypes/"+testPolicyType+"/policies/p1") {
		t.Fatalf("Location = %q", loc)
	}

	// A policy identical to an existing one of the type → 409 (5.2.4.3.1).
	dup, err := client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p2", nil, policy)
	if err != nil || dup.StatusCode() != http.StatusConflict || dup.ApplicationproblemJSON409 == nil {
		t.Fatalf("identical policy: %v %v", err, dup.Status())
	}

	// The snapshot carries the notificationDestination for status notify.
	snap := srv.Snapshot()
	if len(snap) != 1 || snap[0].NotificationDestination != dest {
		t.Fatalf("snapshot = %+v", snap)
	}

	// 5.2.4.4 Update policy → 200; omitting notificationDestination
	// cancels the notifications (5.2.4.4.1).
	updated, err := client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p1", nil, policy)
	if err != nil || updated.StatusCode() != http.StatusOK {
		t.Fatalf("update: %v %v", err, updated.Status())
	}
	if snap := srv.Snapshot(); len(snap) != 1 || snap[0].NotificationDestination != "" {
		t.Fatalf("notificationDestination not cancelled: %+v", snap)
	}

	// 5.2.4.2 Query policy identifiers.
	ids, err := client.GetPolicytypesPolicyTypeIdPoliciesWithResponse(ctx, testPolicyType)
	if err != nil || ids.StatusCode() != http.StatusOK || len(*ids.JSON200) != 1 || (*ids.JSON200)[0] != "p1" {
		t.Fatalf("policy ids: %v %v", err, ids.Status())
	}

	// 5.2.4.5 Query policy.
	got, err := client.GetPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p1")
	if err != nil || got.StatusCode() != http.StatusOK || (*got.JSON200)["qosObjectives"] == nil {
		t.Fatalf("get policy: %v %v", err, got.Status())
	}

	// 5.2.4.7 Query policy status: the initial status from configuration.
	st, err := client.GetPolicytypesPolicyTypeIdPoliciesPolicyIdStatusWithResponse(ctx, testPolicyType, "p1")
	if err != nil || st.StatusCode() != http.StatusOK || (*st.JSON200)["enforceStatus"] != EnforceStatusEnforced {
		t.Fatalf("status: %v %v %v", err, st.Status(), st.JSON200)
	}
	if _, has := (*st.JSON200)["enforceReason"]; has {
		t.Fatal("enforceReason must be absent when ENFORCED")
	}

	// 5.2.4.6 Delete policy → 204, then 404.
	del, err := client.DeletePolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p1")
	if err != nil || del.StatusCode() != http.StatusNoContent {
		t.Fatalf("delete: %v %v", err, del.Status())
	}
	gone, _ := client.GetPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(ctx, testPolicyType, "p1")
	if gone.StatusCode() != http.StatusNotFound {
		t.Fatalf("after delete: %v", gone.Status())
	}

	// Without the bearer credential nothing is served.
	resp, err := http.Get("http://" + cfg.BindAddr + apiRoot + "/policytypes")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %v %v", err, resp.Status)
	}
	resp.Body.Close()
}

func TestA1PolicyStatusNotification(t *testing.T) {
	var mu sync.Mutex
	var received []map[string]any
	var auth []string
	notified := make(chan struct{}, 4)
	consumer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		received = append(received, body)
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		notified <- struct{}{}
	}))
	defer consumer.Close()

	cfg := testServerConfig(t, freeAddr(t))
	srv, client := startTestServer(t, cfg)
	var events []PolicyEvent
	srv.Subscribe(func(ev PolicyEvent) {
		mu.Lock()
		events = append(events, ev)
		mu.Unlock()
	})

	var policy a1policy.PolicyObject
	_ = json.Unmarshal([]byte(testPolicy), &policy)
	dest := consumer.URL + "/a1/status/ric/" + testPolicyType + "/p1"
	created, err := client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(t.Context(), testPolicyType, "p1",
		&a1policy.PutPolicytypesPolicyTypeIdPoliciesPolicyIdParams{NotificationDestination: &dest}, policy)
	if err != nil || created.StatusCode() != http.StatusCreated {
		t.Fatalf("create: %v %v", err, created.Status())
	}

	if err := srv.SetPolicyStatus(testPolicyType, "p1", EnforceStatusNotEnforced, "SCOPE_NOT_APPLICABLE"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-notified:
	case <-time.After(3 * time.Second):
		t.Fatal("no policy status notification")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 || received[0]["enforceStatus"] != EnforceStatusNotEnforced || received[0]["enforceReason"] != "SCOPE_NOT_APPLICABLE" {
		t.Fatalf("notification = %v", received)
	}
	if auth[0] != "Bearer "+testCallbackToken {
		t.Fatalf("callback Authorization = %q", auth[0])
	}
	if len(events) != 1 || events[0].Kind != "put" || events[0].Policy.TypeID != testPolicyType {
		t.Fatalf("events = %+v", events)
	}
	if err := srv.SetPolicyStatus(testPolicyType, "p1", EnforceStatusNotEnforced, "BECAUSE"); err == nil {
		t.Fatal("expected an enforceReason outside the A1TD enumeration to be rejected")
	}
}

func TestA1StateRoundTrip(t *testing.T) {
	cfg := testServerConfig(t, freeAddr(t))
	srv, client := startTestServer(t, cfg)
	var policy a1policy.PolicyObject
	_ = json.Unmarshal([]byte(testPolicy), &policy)
	if resp, err := client.PutPolicytypesPolicyTypeIdPoliciesPolicyIdWithResponse(t.Context(), testPolicyType, "p1", nil, policy); err != nil || resp.StatusCode() != http.StatusCreated {
		t.Fatalf("create: %v", err)
	}
	if err := srv.saveState(); err != nil {
		t.Fatal(err)
	}
	srv.Stop()

	again := NewServer(cfg, nopLog{})
	if err := again.Start(t.Context()); err != nil {
		t.Fatalf("restart: %v", err)
	}
	defer again.Stop()
	if snap := again.Snapshot(); len(snap) != 1 || snap[0].ID != "p1" || snap[0].EnforceStatus != EnforceStatusEnforced {
		t.Fatalf("restored = %+v", snap)
	}

	// A state file naming a policy type the configuration no longer
	// supports is rejected at start rather than silently dropped.
	if err := os.WriteFile(cfg.StateFile, []byte(`{"policies":[{"policyTypeId":"ORAN_EnergySaving_4.0.0","policyId":"x","policyObject":{},"enforceStatus":"ENFORCED","statusAt":"2026-01-01T00:00:00Z","updatedAt":"2026-01-01T00:00:00Z"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	again.Stop()
	if err := NewServer(cfg, nopLog{}).Start(t.Context()); err == nil || !strings.Contains(err.Error(), "policy_types") {
		t.Fatalf("expected foreign policy type in state to be rejected, got %v", err)
	}
}
