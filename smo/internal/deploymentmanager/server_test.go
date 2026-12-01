// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	lccn "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms/notification"
	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
	o2ims_monitoring "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/monitoring"
)

const testToken = "0123456789abcdef0123456789abcdef"

type harness struct {
	t      *testing.T
	server *httptest.Server
	dm     *Server
	units  *fakeUnits
	sender *fakeSender
	pkg    Package
	host   string
}

// newHarness serves the O-Cloud over a real listener with one package
// whose VNFD "bundle" has a DU (with an extra L1 unit) and a CU-CP.
func newHarness(t *testing.T) *harness {
	t.Helper()
	root := t.TempDir()
	host := filepath.Join(root, "host")
	dir := writeTestPackage(t, root, host, "bundle",
		testInstanceSpec{"o-du-1", RoleODU, 20, 10, true, []string{"oai-l1.service"}},
		testInstanceSpec{"o-cu-cp-1", RoleOCUCP, 10, 20, true, nil})
	pkg, err := LoadPackage(dir)
	if err != nil {
		t.Fatal(err)
	}
	units := newFakeUnits()
	sender := &fakeSender{}
	h := &harness{t: t, units: units, sender: sender, pkg: pkg, host: host}
	// The apiRoot must be known before the server exists: serve through an
	// indirection so the listener can be created first.
	var dm *Server
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { dm.ServeHTTP(w, r) }))
	t.Cleanup(h.server.Close)
	config := FixtureConfig(h.server.URL, filepath.Join(root, "state"), filepath.Join(root, "artifacts"), testSystemctl(t), pkg)
	durations, err := config.validate()
	if err != nil {
		t.Fatal(err)
	}
	dm, err = NewServer(config, durations, map[string]Package{pkg.VnfdID: pkg}, units, sender, testToken, t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	if err := dm.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	h.dm = dm
	return h
}

type response struct {
	code     int
	body     []byte
	location string
	version  string
}

func (h *harness) call(method, path, version, contentType string, body any, headers ...string) response {
	h.t.Helper()
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			h.t.Fatal(err)
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		h.t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+testToken)
	if version != "" {
		request.Header.Set(VersionHeader, version)
	}
	if body != nil {
		request.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	client := h.server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(request)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return response{code: res.StatusCode, body: raw, location: res.Header.Get("Location"), version: res.Header.Get(VersionHeader)}
}

func (h *harness) inv(method, path string, body any) response {
	return h.call(method, apiInventory.prefix()+path, apiInventory.version, "application/json", body)
}

func (h *harness) mon(method, path string, body any) response {
	return h.call(method, apiMonitoring.prefix()+path, apiMonitoring.version, "application/json", body)
}

func (h *harness) lcm(method, path string, body any) response {
	return h.call(method, apiVnflcm.prefix()+path, apiVnflcm.version, "application/json", body)
}

func decode[T any](t *testing.T, res response) T {
	t.Helper()
	var out T
	if err := json.Unmarshal(res.body, &out); err != nil {
		t.Fatalf("decode %s: %v", res.body, err)
	}
	return out
}

func problemOf(t *testing.T, res response) problemDetails {
	t.Helper()
	return decode[problemDetails](t, res)
}

// waitOp polls an operation occurrence until it leaves the transient
// states.
func (h *harness) waitOp(location string) vnflcm.VnfLcmOpOcc {
	h.t.Helper()
	path := strings.TrimPrefix(location, h.server.URL+apiVnflcm.prefix())
	deadline := time.Now().Add(5 * time.Second)
	for {
		res := h.lcm(http.MethodGet, path, nil)
		if res.code != 200 {
			h.t.Fatalf("GET %s → %d %s", path, res.code, res.body)
		}
		op := decode[vnflcm.VnfLcmOpOcc](h.t, res)
		if !isTransient(string(op.OperationState)) {
			return op
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("operation %s still %s", op.Id, op.OperationState)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// ───── Common provisions ──────────────────────────────────────────────

func TestVersionHeaderAndAPIVersionsFollowSOL013(t *testing.T) {
	h := newHarness(t)
	if res := h.call(http.MethodGet, apiInventory.prefix()+"/resourcePools", "", "", nil); res.code != 400 {
		t.Fatalf("missing Version → %d %s", res.code, res.body)
	}
	if res := h.call(http.MethodGet, apiInventory.prefix()+"/resourcePools", "1.0.0", "", nil); res.code != 406 {
		t.Fatalf("unsupported Version → %d %s", res.code, res.body)
	}
	if res := h.call(http.MethodGet, apiInventory.prefix()+"/resourcePools", "2.0.0;impl=etsi.org:x:1", "", nil); res.code != 200 || res.version != "2.0.0" {
		t.Fatalf("Version with impl → %d version=%q", res.code, res.version)
	}
	for _, path := range []string{"/O2ims_infrastructureInventory/api_versions", "/O2ims_infrastructureInventory/v2/api_versions", "/vnflcm/api_versions", "/O2ims_infrastructureMonitoring/api_versions"} {
		res := h.call(http.MethodGet, path, "", "", nil)
		info := decode[apiVersionInformation](t, res)
		if res.code != 200 || len(info.ApiVersions) != 1 || !strings.HasPrefix(info.UriPrefix, h.server.URL+"/") {
			t.Fatalf("%s → %d %s", path, res.code, res.body)
		}
	}
	if res := h.call(http.MethodGet, apiInventory.prefix()+"/resourcePools", "2.0.0", "", nil, "Authorization", "Bearer wrong"); res.code != 401 {
		t.Fatalf("wrong bearer → %d", res.code)
	}
	if res := h.inv(http.MethodPut, "/resourcePools", nil); res.code != 405 {
		t.Fatalf("PUT container → %d", res.code)
	}
	if p := problemOf(t, h.inv(http.MethodGet, "/nothing", nil)); p.Status != 404 || p.Detail == "" {
		t.Fatalf("problem details: %+v", p)
	}
}

// ───── O2ims_InfrastructureInventory ──────────────────────────────────

func TestInventoryServesEveryMandatoryResource(t *testing.T) {
	h := newHarness(t)
	cloud := decode[o2ims_inventory.OCloudInfo](t, h.inv(http.MethodGet, "", nil))
	if cloud.OCloudId != "test-cloud" || cloud.ServiceUri != h.server.URL {
		t.Fatalf("OCloudInfo: %+v", cloud)
	}
	types := decode[[]o2ims_inventory.ResourceTypeInfo](t, h.inv(http.MethodGet, "/resourceTypes", nil))
	if len(types) != 1 || types[0].AlarmDictionary == nil || types[0].AlarmDictionary.AlarmDictionaryId != "compute-host-alarms" {
		t.Fatalf("resourceTypes: %+v", types)
	}
	if res := h.inv(http.MethodGet, "/resourceTypes/compute-host/alarmDictionary", nil); res.code != 200 {
		t.Fatalf("alarmDictionary → %d", res.code)
	}
	if res := h.inv(http.MethodGet, "/resourceTypes/compute-host/performanceDictionary", nil); res.code != 404 {
		t.Fatalf("performanceDictionary → %d", res.code)
	}
	dictionaries := decode[[]map[string]any](t, h.inv(http.MethodGet, "/alarmDictionaries", nil))
	if len(dictionaries) != 1 || dictionaries[0]["alarmDefinition"] != nil {
		t.Fatalf("alarmDictionaries default exclude set: %v", dictionaries)
	}
	full := decode[[]map[string]any](t, h.inv(http.MethodGet, "/alarmDictionaries?all_fields", nil))
	if full[0]["alarmDefinition"] == nil {
		t.Fatalf("all_fields must include alarmDefinition: %v", full)
	}
	pools := decode[[]o2ims_inventory.ResourcePoolInfo](t, h.inv(http.MethodGet, "/resourcePools", nil))
	if len(pools) != 1 || pools[0].OCloudSiteId != "lab-site" || pools[0].GlobalLocationId != "lab" {
		t.Fatalf("resourcePools: %+v", pools)
	}
	resources := decode[[]o2ims_inventory.ResourceInfo](t, h.inv(http.MethodGet, "/resourcePools/host-pool/resources", nil))
	if len(resources) != 1 || resources[0].ResourceTypeId != "compute-host" {
		t.Fatalf("resources: %+v", resources)
	}
	if res := h.inv(http.MethodGet, "/resourcePools/host-pool/resources/host-1", nil); res.code != 200 {
		t.Fatalf("resource → %d", res.code)
	}
	if res := h.inv(http.MethodGet, "/resourcePools/other/resources", nil); res.code != 404 {
		t.Fatalf("unknown pool → %d", res.code)
	}
	managers := decode[[]o2ims_inventory.DeploymentManagerInfo](t, h.inv(http.MethodGet, "/deploymentManagers", nil))
	if len(managers) != 1 || managers[0].ServiceUri != h.server.URL || managers[0].OCloudId != "test-cloud" || len(managers[0].SupportedLocations) != 1 {
		t.Fatalf("deploymentManagers: %+v", managers)
	}
	if res := h.inv(http.MethodGet, "/deploymentManagers/host-1?fields=capabilities", nil); res.code != 400 {
		t.Fatalf("individual resource with query parameters → %d", res.code)
	}
	locations := decode[[]o2ims_inventory.LocationInfo](t, h.inv(http.MethodGet, "/locations", nil))
	if len(locations) != 1 || locations[0].OCloudSiteIds == nil || (*locations[0].OCloudSiteIds)[0] != "lab-site" {
		t.Fatalf("locations: %+v", locations)
	}
	sites := decode[[]o2ims_inventory.OCloudSiteInfo](t, h.inv(http.MethodGet, "/oCloudSites", nil))
	if len(sites) != 1 || len(sites[0].ResourcePools) != 1 {
		t.Fatalf("oCloudSites: %+v", sites)
	}
	// Attribute-based filtering (SOL 013 clause 5.2).
	if list := decode[[]any](t, h.inv(http.MethodGet, "/resourcePools?filter="+url.QueryEscape("(eq,name,'Host pool')"), nil)); len(list) != 1 {
		t.Fatalf("filter eq: %v", list)
	}
	if list := decode[[]any](t, h.inv(http.MethodGet, "/resourcePools?filter="+url.QueryEscape("(neq,name,'Host pool')"), nil)); len(list) != 0 {
		t.Fatalf("filter neq: %v", list)
	}
	if res := h.inv(http.MethodGet, "/resourcePools?filter=(eq,extensions,x)", nil); res.code != 200 {
		t.Fatalf("filter on an absent attribute must not match: %d %s", res.code, res.body)
	}
	if res := h.inv(http.MethodGet, "/resourcePools?filter=(bogus,name,x)", nil); res.code != 400 {
		t.Fatalf("bad operator → %d", res.code)
	}
	if res := h.inv(http.MethodGet, "/resourcePools?fields=name", nil); res.code != 400 {
		t.Fatalf("fields naming a non-complex attribute → %d", res.code)
	}
	if res := h.inv(http.MethodGet, "/resourcePools?all_fields&exclude_fields=extensions", nil); res.code != 400 {
		t.Fatalf("invalid selector combination → %d", res.code)
	}
}

func TestInventorySubscriptionsAndChangeNotifications(t *testing.T) {
	h := newHarness(t)
	res := h.inv(http.MethodPost, "/subscriptions", o2ims_inventory.InventorySubscriptionRequest{Callback: "http://127.0.0.1:9/inventory"})
	created := decode[o2ims_inventory.InventorySubscriptionInfo](t, res)
	if res.code != 201 || created.SubscriptionId == "" || !strings.HasSuffix(res.location, "/subscriptions/"+created.SubscriptionId) {
		t.Fatalf("create → %d %s", res.code, res.body)
	}
	if res := h.inv(http.MethodPost, "/subscriptions", o2ims_inventory.InventorySubscriptionRequest{Callback: "http://example.com/x"}); res.code != 400 {
		t.Fatalf("non-loopback plain HTTP callback → %d", res.code)
	}
	filter := "(bogus"
	if res := h.inv(http.MethodPost, "/subscriptions", o2ims_inventory.InventorySubscriptionRequest{Callback: "http://127.0.0.1:9/y", Filter: &filter}); res.code != 400 {
		t.Fatalf("invalid filter → %d", res.code)
	}
	if list := decode[[]o2ims_inventory.InventorySubscriptionInfo](t, h.inv(http.MethodGet, "/subscriptions", nil)); len(list) != 1 {
		t.Fatalf("list: %v", list)
	}
	// A restart with a changed inventory publishes the difference.
	h.dm.Config.DeploymentManager.Description = "renamed"
	if err := h.dm.publishInventory(context.Background()); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	deliveries := h.sender.deliveries()
	if len(deliveries) != 1 {
		t.Fatalf("expected one MODIFY notification, got %d", len(deliveries))
	}
	notification := deliveries[0].Body.(o2ims_inventory.InventoryEventNotification)
	if notification.NotificationEventType != o2ims_inventory.N1 || notification.PriorObjectState == nil || notification.PostObjectState == nil || !strings.HasSuffix(*notification.ObjectRef, "/deploymentManagers/host-1") {
		t.Fatalf("notification: %+v", notification)
	}
	if res := h.inv(http.MethodDelete, "/subscriptions/"+created.SubscriptionId, nil); res.code != 204 {
		t.Fatalf("delete → %d", res.code)
	}
	if res := h.inv(http.MethodGet, "/subscriptions/"+created.SubscriptionId, nil); res.code != 404 {
		t.Fatalf("deleted subscription → %d", res.code)
	}
}

// ───── O2dms_DeploymentLifecycle ──────────────────────────────────────

func (h *harness) createInstance(name string) vnflcm.VnfInstance {
	h.t.Helper()
	res := h.lcm(http.MethodPost, "/vnf_instances", vnflcm.CreateVnfRequest{VnfdId: "bundle", VnfInstanceName: &name})
	if res.code != 201 {
		h.t.Fatalf("create → %d %s", res.code, res.body)
	}
	instance := decode[vnflcm.VnfInstance](h.t, res)
	if !strings.HasSuffix(res.location, "/vnf_instances/"+instance.Id) || instance.InstantiationState != vnflcm.NOTINSTANTIATED || instance.VnfProvider != "MakeMyTechnology" {
		h.t.Fatalf("created instance: %+v location=%s", instance, res.location)
	}
	return instance
}

func (h *harness) instantiate(id string) vnflcm.VnfLcmOpOcc {
	h.t.Helper()
	res := h.lcm(http.MethodPost, "/vnf_instances/"+id+"/instantiate", vnflcm.InstantiateVnfRequest{FlavourId: "single-host"})
	if res.code != 202 || res.location == "" {
		h.t.Fatalf("instantiate → %d %s", res.code, res.body)
	}
	return h.waitOp(res.location)
}

func TestVnfLifecycleInstantiateHealTerminateDelete(t *testing.T) {
	h := newHarness(t)
	subscribe := h.lcm(http.MethodPost, "/subscriptions", vnflcm.LccnSubscriptionRequest{CallbackUri: "http://127.0.0.1:9/lccn"})
	if subscribe.code != 201 || len(h.sender.tested) != 1 {
		t.Fatalf("subscribe → %d %s (tested %v)", subscribe.code, subscribe.body, h.sender.tested)
	}
	if res := h.lcm(http.MethodPost, "/vnf_instances", vnflcm.CreateVnfRequest{VnfdId: "unknown"}); res.code != 422 {
		t.Fatalf("unknown vnfdId → %d", res.code)
	}
	instance := h.createInstance("12347")
	// Task preconditions (Table 5.4.1.2-1).
	if res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/terminate", vnflcm.TerminateVnfRequest{TerminationType: vnflcm.FORCEFUL}); res.code != 409 {
		t.Fatalf("terminate NOT_INSTANTIATED → %d", res.code)
	}
	if res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/instantiate", vnflcm.InstantiateVnfRequest{FlavourId: "other"}); res.code != 422 {
		t.Fatalf("unknown flavour → %d %s", res.code, res.body)
	}
	params := vnflcm.KeyValuePairs{"gNBId": "12347"}
	if res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/instantiate", vnflcm.InstantiateVnfRequest{FlavourId: "single-host", AdditionalParams: &params}); res.code != 422 {
		t.Fatalf("additionalParams the VNFD does not declare → %d %s", res.code, res.body)
	}
	op := h.instantiate(instance.Id)
	if op.OperationState != vnflcm.COMPLETED || op.Operation != vnflcm.INSTANTIATE || op.ResourceChanges == nil || len(*op.ResourceChanges.AffectedVnfcs) != 2 {
		t.Fatalf("instantiate op: %+v", op)
	}
	if got := strings.Join(h.units.calls, ","); got != "start o-cu-cp-1.service,start o-du-1.service,start oai-l1.service" {
		t.Fatalf("start order: %s", got)
	}
	if !regularFileExists(filepath.Join(h.host, "o-du-1", "startup.yaml")) || !regularFileExists(filepath.Join(h.host, "o-cu-cp-1", "o1-cm.json")) {
		t.Fatal("configuration was not staged")
	}
	live := decode[vnflcm.VnfInstance](t, h.lcm(http.MethodGet, "/vnf_instances/"+instance.Id, nil))
	if live.InstantiationState != vnflcm.INSTANTIATED || live.InstantiatedVnfInfo == nil || live.InstantiatedVnfInfo.VnfState != vnflcm.STARTED ||
		live.InstantiatedVnfInfo.ExtCpInfo == nil || len(*live.InstantiatedVnfInfo.ExtCpInfo) != 1 || live.InstantiatedVnfInfo.VnfcResourceInfo == nil || len(*live.InstantiatedVnfInfo.VnfcResourceInfo) != 2 {
		t.Fatalf("instantiated representation: %s", h.lcm(http.MethodGet, "/vnf_instances/"+instance.Id, nil).body)
	}
	// Default exclude set on the container (Table 5.4.2.3.2-1).
	list := decode[[]map[string]any](t, h.lcm(http.MethodGet, "/vnf_instances", nil))
	if len(list) != 1 || list[0]["instantiatedVnfInfo"] != nil {
		t.Fatalf("exclude_default: %v", list)
	}
	if list := decode[[]map[string]any](t, h.lcm(http.MethodGet, "/vnf_instances?all_fields&filter="+url.QueryEscape("(eq,vnfInstanceName,'12347')"), nil)); len(list) != 1 || list[0]["instantiatedVnfInfo"] == nil {
		t.Fatalf("all_fields+filter: %v", list)
	}
	if res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/scale", vnflcm.ScaleVnfRequest{Type: vnflcm.SCALEOUT}); res.code != 422 {
		t.Fatalf("scale without aspects → %d", res.code)
	}
	// Heal one VNFC after its unit died.
	h.units.set("oai-l1.service", false)
	vnfc := []string{"o-du-1"}
	res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/heal", HealRequest{VnfcInstanceId: &vnfc})
	if res.code != 202 {
		t.Fatalf("heal → %d %s", res.code, res.body)
	}
	if op := h.waitOp(res.location); op.OperationState != vnflcm.COMPLETED || op.Operation != vnflcm.HEAL {
		t.Fatalf("heal op: %+v", op)
	}
	if active, _ := h.units.Active(context.Background(), "oai-l1.service"); !active {
		t.Fatal("heal did not restart the unit")
	}
	// Modify information (MODIFY_INFO, PROCESSING initial state).
	description := "renamed"
	res = h.call(http.MethodPatch, apiVnflcm.prefix()+"/vnf_instances/"+instance.Id, apiVnflcm.version, "application/merge-patch+json", vnflcm.VnfInfoModificationRequest{VnfInstanceDescription: &description})
	if res.code != 202 {
		t.Fatalf("patch → %d %s", res.code, res.body)
	}
	if op := h.waitOp(res.location); op.OperationState != vnflcm.COMPLETED || op.Operation != vnflcm.MODIFYINFO || op.ChangedInfo == nil {
		t.Fatalf("modify op: %+v", op)
	}
	// Terminate then delete.
	if res := h.lcm(http.MethodDelete, "/vnf_instances/"+instance.Id, nil); res.code != 409 {
		t.Fatalf("delete INSTANTIATED → %d", res.code)
	}
	res = h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/terminate", vnflcm.TerminateVnfRequest{TerminationType: vnflcm.FORCEFUL})
	if res.code != 202 {
		t.Fatalf("terminate → %d %s", res.code, res.body)
	}
	if op := h.waitOp(res.location); op.OperationState != vnflcm.COMPLETED {
		t.Fatalf("terminate op: %+v", op)
	}
	if got := decode[vnflcm.VnfInstance](t, h.lcm(http.MethodGet, "/vnf_instances/"+instance.Id, nil)); got.InstantiationState != vnflcm.NOTINSTANTIATED || got.InstantiatedVnfInfo != nil {
		t.Fatalf("after terminate: %+v", got)
	}
	if res := h.lcm(http.MethodDelete, "/vnf_instances/"+instance.Id, nil); res.code != 204 {
		t.Fatalf("delete → %d %s", res.code, res.body)
	}
	if res := h.lcm(http.MethodGet, "/vnf_instances/"+instance.Id, nil); res.code != 404 {
		t.Fatalf("deleted instance → %d", res.code)
	}
	time.Sleep(50 * time.Millisecond)
	kinds := map[string]int{}
	for _, delivery := range h.sender.deliveries() {
		switch body := delivery.Body.(type) {
		case lccn.VnfIdentifierCreationNotification:
			kinds["creation"]++
		case lccn.VnfIdentifierDeletionNotification:
			kinds["deletion"]++
		case lccn.VnfLcmOperationOccurrenceNotification:
			kinds[string(body.NotificationStatus)+" "+string(body.OperationState)]++
		}
	}
	if kinds["creation"] != 1 || kinds["deletion"] != 1 || kinds["START PROCESSING"] < 4 || kinds["RESULT COMPLETED"] != 4 || kinds["START STARTING"] != 3 {
		t.Fatalf("notifications: %v", kinds)
	}
}

func TestOperationErrorHandlingRetryRollbackFailCancel(t *testing.T) {
	h := newHarness(t)
	instance := h.createInstance("1")
	h.units.failStart("o-du-1.service", errUnitStart)
	op := h.instantiate(instance.Id)
	if op.OperationState != vnflcm.FAILEDTEMP || op.Error == nil || !strings.Contains(op.Error.Detail, "unit refused") {
		t.Fatalf("expected FAILED_TEMP with the error, got %+v", op)
	}
	if got := decode[vnflcm.VnfInstance](t, h.lcm(http.MethodGet, "/vnf_instances/"+instance.Id, nil)); got.InstantiationState != vnflcm.NOTINSTANTIATED {
		t.Fatalf("instance after failure: %+v", got)
	}
	// Another operation is blocked while FAILED_TEMP is pending.
	if res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/instantiate", vnflcm.InstantiateVnfRequest{FlavourId: "single-host"}); res.code != 409 {
		t.Fatalf("second instantiate → %d", res.code)
	}
	if res := h.lcm(http.MethodPost, "/vnf_lcm_op_occs/"+op.Id+"/cancel", CancelRequest{CancelMode: vnflcm.CancelModeTypeGRACEFUL}); res.code != 409 {
		t.Fatalf("cancel in FAILED_TEMP → %d", res.code)
	}
	// Rollback stops what the operation started.
	if res := h.lcm(http.MethodPost, "/vnf_lcm_op_occs/"+op.Id+"/rollback", nil); res.code != 202 {
		t.Fatalf("rollback → %d %s", res.code, res.body)
	}
	rolled := h.waitOp(h.server.URL + apiVnflcm.prefix() + "/vnf_lcm_op_occs/" + op.Id)
	if rolled.OperationState != vnflcm.ROLLEDBACK {
		t.Fatalf("rollback → %+v", rolled)
	}
	if active, _ := h.units.Active(context.Background(), "o-cu-cp-1.service"); active {
		t.Fatal("rollback left the CU-CP unit running")
	}
	if res := h.lcm(http.MethodPost, "/vnf_lcm_op_occs/"+op.Id+"/retry", nil); res.code != 409 {
		t.Fatalf("retry after ROLLED_BACK → %d", res.code)
	}
	// Retry succeeds once the unit starts.
	op = h.instantiate(instance.Id)
	if op.OperationState != vnflcm.FAILEDTEMP {
		t.Fatalf("expected FAILED_TEMP, got %s", op.OperationState)
	}
	h.units.failStart("o-du-1.service", nil)
	if res := h.lcm(http.MethodPost, "/vnf_lcm_op_occs/"+op.Id+"/retry", nil); res.code != 202 {
		t.Fatalf("retry → %d %s", res.code, res.body)
	}
	if done := h.waitOp(h.server.URL + apiVnflcm.prefix() + "/vnf_lcm_op_occs/" + op.Id); done.OperationState != vnflcm.COMPLETED {
		t.Fatalf("retry → %+v", done)
	}
	// Fail marks a FAILED_TEMP occurrence terminal and answers 200 with it.
	h.units.set("oai-l1.service", false)
	h.units.failStart("oai-l1.service", errUnitStart)
	res := h.lcm(http.MethodPost, "/vnf_instances/"+instance.Id+"/heal", vnflcm.HealVnfRequest{})
	heal := h.waitOp(res.location)
	if heal.OperationState != vnflcm.FAILEDTEMP {
		t.Fatalf("heal → %+v", heal)
	}
	res = h.lcm(http.MethodPost, "/vnf_lcm_op_occs/"+heal.Id+"/fail", nil)
	if res.code != 200 || decode[vnflcm.VnfLcmOpOcc](t, res).OperationState != vnflcm.FAILED {
		t.Fatalf("fail → %d %s", res.code, res.body)
	}
	ops := decode[[]map[string]any](t, h.lcm(http.MethodGet, "/vnf_lcm_op_occs?filter=(eq,operationState,FAILED)", nil))
	if len(ops) != 1 || ops[0]["error"] != nil {
		t.Fatalf("op occ list (default exclude): %v", ops)
	}
}

func TestLccnSubscriptionsFollowSOL003(t *testing.T) {
	h := newHarness(t)
	request := vnflcm.LccnSubscriptionRequest{CallbackUri: "http://127.0.0.1:9/lccn"}
	first := h.lcm(http.MethodPost, "/subscriptions", request)
	created := decode[vnflcm.LccnSubscription](t, first)
	if first.code != 201 || created.Verbosity != vnflcm.FULL || created.UnderscoreLinks.Self.Href == "" {
		t.Fatalf("create → %d %s", first.code, first.body)
	}
	if dup := h.lcm(http.MethodPost, "/subscriptions", request); dup.code != 303 || !strings.HasSuffix(dup.location, "/subscriptions/"+created.Id) {
		t.Fatalf("duplicate → %d location=%s", dup.code, dup.location)
	}
	h.sender.testErr = errUnitStart
	if res := h.lcm(http.MethodPost, "/subscriptions", vnflcm.LccnSubscriptionRequest{CallbackUri: "http://127.0.0.1:9/other"}); res.code != 422 {
		t.Fatalf("failed endpoint test → %d", res.code)
	}
	h.sender.testErr = nil
	states := []vnflcm.LcmOperationStateType{vnflcm.COMPLETED}
	bad := vnflcm.LccnSubscriptionRequest{CallbackUri: "http://127.0.0.1:9/z", Filter: &vnflcm.LifecycleChangeNotificationsFilter{OperationStates: &states}}
	if res := h.lcm(http.MethodPost, "/subscriptions", bad); res.code != 400 {
		t.Fatalf("operationStates without notificationTypes → %d", res.code)
	}
	if list := decode[[]vnflcm.LccnSubscription](t, h.lcm(http.MethodGet, "/subscriptions?filter="+url.QueryEscape("(eq,callbackUri,'http://127.0.0.1:9/lccn')"), nil)); len(list) != 1 {
		t.Fatalf("list with filter: %v", list)
	}
	if res := h.lcm(http.MethodDelete, "/subscriptions/"+created.Id, nil); res.code != 204 {
		t.Fatalf("delete → %d", res.code)
	}
}

// ───── O2ims_InfrastructureMonitoring ─────────────────────────────────

func TestAlarmsAreRaisedAcknowledgedClearedAndPurged(t *testing.T) {
	h := newHarness(t)
	if res := h.mon(http.MethodPost, "/alarmSubscriptions", o2ims_monitoring.AlarmSubscriptionRequest{Callback: "http://127.0.0.1:9/alarms"}); res.code != 201 {
		t.Fatalf("alarm subscription → %d %s", res.code, res.body)
	}
	instance := h.createInstance("7")
	if op := h.instantiate(instance.Id); op.OperationState != vnflcm.COMPLETED {
		t.Fatalf("instantiate: %+v", op)
	}
	if list := decode[[]o2ims_monitoring.AlarmEventRecord](t, h.mon(http.MethodGet, "/alarms", nil)); len(list) != 0 {
		t.Fatalf("alarms while healthy: %v", list)
	}
	h.units.set("oai-l1.service", false)
	alarms := decode[[]o2ims_monitoring.AlarmEventRecord](t, h.mon(http.MethodGet, "/alarms", nil))
	if len(alarms) != 1 || alarms[0].ObjectId != "host-1" || alarms[0].ObjectClass != objectClassInventoryResource ||
		alarms[0].AlarmDefinitionId != fixtureAlarmDefinitionID || alarms[0].ProbableCauseId != "unit-inactive" || alarms[0].PerceivedSeverity != o2ims_monitoring.PerceivedSeverityN1 {
		t.Fatalf("raised alarm: %+v", alarms)
	}
	id := alarms[0].AlarmEventRecordId
	acknowledged := true
	patch := func(body any, headers ...string) response {
		return h.call(http.MethodPatch, apiMonitoring.prefix()+"/alarms/"+id, apiMonitoring.version, "application/merge-patch+json", body, headers...)
	}
	if res := patch(o2ims_monitoring.AlarmEventRecordModifications{}); res.code != 400 {
		t.Fatalf("empty modification → %d", res.code)
	}
	if res := patch(o2ims_monitoring.AlarmEventRecordModifications{AlarmAcknowledged: &acknowledged}, "If-Match", `"x"`); res.code != 412 {
		t.Fatalf("If-Match → %d", res.code)
	}
	if res := patch(o2ims_monitoring.AlarmEventRecordModifications{AlarmAcknowledged: &acknowledged}); res.code != 200 {
		t.Fatalf("acknowledge → %d %s", res.code, res.body)
	}
	if res := patch(o2ims_monitoring.AlarmEventRecordModifications{AlarmAcknowledged: &acknowledged}); res.code != 409 {
		t.Fatalf("acknowledge twice → %d", res.code)
	}
	record := decode[o2ims_monitoring.AlarmEventRecord](t, h.mon(http.MethodGet, "/alarms/"+id, nil))
	if !record.AlarmAcknowledged || record.AlarmAcknowledgeTime == nil {
		t.Fatalf("acknowledged record: %+v", record)
	}
	// The condition ends: the alarm clears automatically.
	h.units.set("oai-l1.service", true)
	cleared := decode[[]o2ims_monitoring.AlarmEventRecord](t, h.mon(http.MethodGet, "/alarms", nil))
	if len(cleared) != 1 || cleared[0].PerceivedSeverity != o2ims_monitoring.PerceivedSeverityN5 || cleared[0].AlarmClearedTime == nil {
		t.Fatalf("cleared record: %+v", cleared)
	}
	severity := o2ims_monitoring.N5
	if res := patch(o2ims_monitoring.AlarmEventRecordModifications{PerceivedSeverity: &severity}); res.code != 409 {
		t.Fatalf("clear an already cleared alarm → %d", res.code)
	}
	// Purge: cleared and acknowledged records within the window.
	if res := h.mon(http.MethodPost, "/alarms/purge", o2ims_monitoring.PurgeRequest{}); res.code != 400 {
		t.Fatalf("empty purge → %d", res.code)
	}
	ids := []string{id}
	res := h.mon(http.MethodPost, "/alarms/purge", o2ims_monitoring.PurgeRequest{AlarmRecordId: &ids})
	if res.code != 202 || !strings.Contains(res.location, "/taskOperations/") {
		t.Fatalf("purge → %d location=%s %s", res.code, res.location, res.body)
	}
	task := decode[o2ims_monitoring.TaskOperationInfo](t, h.call(http.MethodGet, strings.TrimPrefix(res.location, h.server.URL), apiMonitoring.version, "", nil))
	if task.OperationState != o2ims_monitoring.COMPLETED || task.Operation != o2ims_monitoring.PURGE || task.OperationParams == nil {
		t.Fatalf("task: %+v", task)
	}
	if list := decode[[]o2ims_monitoring.AlarmEventRecord](t, h.mon(http.MethodGet, "/alarms", nil)); len(list) != 0 {
		t.Fatalf("after purge: %v", list)
	}
	if tasks := decode[[]map[string]any](t, h.mon(http.MethodGet, "/taskOperations", nil)); len(tasks) != 1 {
		t.Fatalf("taskOperations: %v", tasks)
	}
	time.Sleep(50 * time.Millisecond)
	events := map[o2ims_monitoring.AlarmEventNotificationNotificationEventType]int{}
	for _, delivery := range h.sender.deliveries() {
		if body, ok := delivery.Body.(o2ims_monitoring.AlarmEventNotification); ok {
			events[body.NotificationEventType]++
			if body.GlobalCloudId != "test-cloud-global" || body.ObjectRef == nil {
				t.Fatalf("alarm notification: %+v", body)
			}
		}
	}
	if events[o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN0] != 1 || events[o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN3] != 1 || events[o2ims_monitoring.AlarmEventNotificationNotificationEventTypeN2] != 1 {
		t.Fatalf("alarm notifications: %v", events)
	}
}

func TestAlarmServiceConfigurationHonoursTheMinimum(t *testing.T) {
	h := newHarness(t)
	configuration := decode[o2ims_monitoring.AlarmServiceConfiguration](t, h.mon(http.MethodGet, "/alarmServiceConfiguration", nil))
	if configuration.RetentionPeriod != 7 {
		t.Fatalf("initial configuration: %+v", configuration)
	}
	if res := h.mon(http.MethodPut, "/alarmServiceConfiguration", o2ims_monitoring.AlarmServiceConfiguration{RetentionPeriod: 0}); res.code != 422 {
		t.Fatalf("below minimum → %d %s", res.code, res.body)
	}
	if res := h.mon(http.MethodPut, "/alarmServiceConfiguration", o2ims_monitoring.AlarmServiceConfiguration{RetentionPeriod: 30}); res.code != 200 {
		t.Fatalf("PUT → %d %s", res.code, res.body)
	}
	res := h.call(http.MethodPatch, apiMonitoring.prefix()+"/alarmServiceConfiguration", apiMonitoring.version, "application/merge-patch+json", map[string]any{"retentionPeriod": 3})
	if res.code != 200 || decode[o2ims_monitoring.AlarmServiceConfiguration](t, res).RetentionPeriod != 3 {
		t.Fatalf("PATCH → %d %s", res.code, res.body)
	}
	if res := h.call(http.MethodPatch, apiMonitoring.prefix()+"/alarmServiceConfiguration", apiMonitoring.version, "application/json", map[string]any{"retentionPeriod": 3}); res.code != 415 {
		t.Fatalf("PATCH without merge-patch content type → %d", res.code)
	}
}

func TestConfigurationParsesAndProjectsTheInventory(t *testing.T) {
	root := t.TempDir()
	config := FixtureConfig("http://127.0.0.6:7085", filepath.Join(root, "state"), filepath.Join(root, "artifacts"), testSystemctl(t), Package{VnfdID: "bundle"})
	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	parsed, durations, err := ParseConfig(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if durations.AlarmPoll != time.Hour || parsed.OCloudInfo().ServiceUri != "http://127.0.0.6:7085" {
		t.Fatalf("parsed: %+v", parsed.OCloudInfo())
	}
	config.Vendor.Alarms.ServiceUnitInactive.ProbableCauseID = "missing"
	encoded, _ = json.Marshal(config)
	if _, _, err := ParseConfig(encoded); err == nil || !strings.Contains(err.Error(), "serviceUnitInactive") {
		t.Fatalf("probable cause outside the dictionary accepted: %v", err)
	}
	config.Vendor.Alarms.ServiceUnitInactive.ProbableCauseID = "unit-inactive"
	config.Vendor.APIRoot = "http://127.0.0.6:7085/path"
	encoded, _ = json.Marshal(config)
	if _, _, err := ParseConfig(encoded); err == nil || !strings.Contains(err.Error(), "apiRoot") {
		t.Fatalf("apiRoot with a path accepted: %v", err)
	}
}
