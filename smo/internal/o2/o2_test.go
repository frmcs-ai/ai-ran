// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	lccn "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms/notification"
	o2ims_monitoring "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/monitoring"
)

type testLogger struct{}

func (testLogger) Infof(string, ...any)  {}
func (testLogger) Warnf(string, ...any)  {}
func (testLogger) Errorf(string, ...any) {}

func TestTransportSendsTheVersionHeaderAndDecodesProblemDetails(t *testing.T) {
	var seen http.Header
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.Header.Clone()
		switch r.URL.Path {
		case "/O2ims_infrastructureInventory/v2/deploymentManagers/host-1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deploymentManagerId":"host-1","name":"host 1","description":"d","oCloudId":"c","serviceUri":"http://127.0.0.6:7085","supportedLocations":["lab"]}`))
		case "/O2ims_infrastructureInventory/v2/deploymentManagers/missing":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"status":404,"detail":"deployment manager missing does not exist"}`))
		case "/vnflcm/v2/vnf_instances/x/instantiate":
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(409)
			_, _ = w.Write([]byte(`{"status":409,"title":"Conflict","detail":"already INSTANTIATED"}`))
		case "/vnflcm/v2/vnf_instances/y/instantiate":
			w.Header().Set("Location", "http://127.0.0.6:7085/vnflcm/v2/vnf_lcm_op_occs/op-1")
			w.WriteHeader(202)
		default:
			w.WriteHeader(500)
		}
	}))
	defer server.Close()
	inventory := NewInventoryClient(server.URL, NewHTTPClient(time.Second), "token-token-token-token-token-token-1", 1<<20)
	dm, err := inventory.DeploymentManager(context.Background(), "host-1")
	if err != nil || dm.ServiceUri != "http://127.0.0.6:7085" {
		t.Fatalf("deployment manager: %+v %v", dm, err)
	}
	if seen.Get("Version") != InventoryAPIVersion || !strings.HasPrefix(seen.Get("Authorization"), "Bearer ") {
		t.Fatalf("request headers: %v", seen)
	}
	if _, err := inventory.DeploymentManager(context.Background(), "missing"); !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "does not exist") {
		t.Fatalf("404 → %v", err)
	}
	dms := NewVnflcmClient(server.URL, NewHTTPClient(time.Second), "", 1<<20, time.Millisecond)
	_, err = dms.Instantiate(context.Background(), "x", vnflcm.InstantiateVnfRequest{FlavourId: "f"})
	var problem *ProblemError
	if !errors.As(err, &problem) || problem.Status != 409 || problem.Detail != "already INSTANTIATED" {
		t.Fatalf("409 → %v", err)
	}
	if seen.Get("Version") != VnflcmAPIVersion {
		t.Fatalf("vnflcm Version header: %q", seen.Get("Version"))
	}
	opID, err := dms.Instantiate(context.Background(), "y", vnflcm.InstantiateVnfRequest{FlavourId: "f"})
	if err != nil || opID != "op-1" {
		t.Fatalf("202 Location → %q %v", opID, err)
	}
	if _, err := dms.Instantiate(context.Background(), "a/b", vnflcm.InstantiateVnfRequest{FlavourId: "f"}); err == nil {
		t.Fatal("identifier with a slash accepted")
	}
	if got := FilterEq("vnfInstanceName", "it's"); got != "(eq,vnfInstanceName,'it''s')" {
		t.Fatalf("FilterEq: %s", got)
	}
}

func TestCallbacksAnswerTheEndpointTestAndDispatchNotifications(t *testing.T) {
	callbacks := NewCallbacks(testLogger{}, "", 1<<16)
	var alarms []o2ims_monitoring.AlarmEventNotification
	var lcm []lccn.VnfLcmOperationOccurrenceNotification
	callbacks.SetAlarmConsumer(func(n o2ims_monitoring.AlarmEventNotification) { alarms = append(alarms, n) })
	callbacks.SetLcmConsumer(func(n lccn.VnfLcmOperationOccurrenceNotification) { lcm = append(lcm, n) })
	mux := http.NewServeMux()
	callbacks.MountRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	res, err := http.Get(server.URL + VnflcmCallbackPath)
	if err != nil || res.StatusCode != 204 {
		t.Fatalf("GET endpoint test → %v %v", res, err)
	}
	post := func(path string, body any) int {
		t.Helper()
		encoded, _ := json.Marshal(body)
		res, err := http.Post(server.URL+path, "application/json", strings.NewReader(string(encoded)))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	alarm := o2ims_monitoring.AlarmEventNotification{GlobalCloudId: "g", AlarmEventRecordId: "a", ObjectTypeId: "t", ObjectId: "o", ObjectClass: "c",
		AlarmDefinitionId: "d", ProbableCauseId: "p", AlarmRaisedTime: time.Now(), NotificationEventType: o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN0}
	if code := post(AlarmCallbackPath, alarm); code != 204 || len(alarms) != 1 {
		t.Fatalf("alarm notification → %d (%d received)", code, len(alarms))
	}
	if code := post(AlarmCallbackPath, map[string]any{"globalCloudId": "g"}); code != 400 {
		t.Fatalf("incomplete alarm notification → %d", code)
	}
	notification := lccn.VnfLcmOperationOccurrenceNotification{Id: "n", NotificationType: lccn.VnfLcmOperationOccurrenceNotificationNotificationTypeVnfLcmOperationOccurrenceNotification,
		SubscriptionId: "s", TimeStamp: time.Now(), NotificationStatus: lccn.RESULT, OperationState: lccn.COMPLETED, VnfInstanceId: "v", Operation: lccn.INSTANTIATE, VnfLcmOpOccId: "op"}
	if code := post(VnflcmCallbackPath, notification); code != 204 || len(lcm) != 1 {
		t.Fatalf("lcm notification → %d (%d received)", code, len(lcm))
	}
	if code := post(VnflcmCallbackPath, map[string]any{"notificationType": "Other"}); code != 400 {
		t.Fatalf("unknown notification type → %d", code)
	}
}
