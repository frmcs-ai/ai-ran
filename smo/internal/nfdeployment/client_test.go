// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package nfdeployment

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
)

type catalogFake struct{ pkg deploymentmanager.Package }

func (c catalogFake) Packages() []deploymentmanager.Package {
	return []deploymentmanager.Package{c.pkg}
}
func (c catalogFake) Package(vnfdID string) (deploymentmanager.Package, error) {
	if vnfdID != c.pkg.VnfdID {
		return deploymentmanager.Package{}, fmt.Errorf("no VNFD %q", vnfdID)
	}
	return c.pkg, nil
}

// dmsFake is a deployment manager's O2dms holding one INSTANTIATED VNF
// instance whose units it reports through the vendor metadata; heal makes
// every unit active, and every lifecycle task ends COMPLETED.
type dmsFake struct {
	mu          sync.Mutex
	unitsActive int
	tasks       []string
	ops         []map[string]any
}

func (f *dmsFake) instance() map[string]any {
	return map[string]any{
		"id": "inst-1", "vnfdId": "pkg-1", "vnfInstanceName": "25", "vnfProvider": "mmt", "vnfProductName": "gNB",
		"vnfSoftwareVersion": "1", "vnfdVersion": "1", "instantiationState": "INSTANTIATED",
		"instantiatedVnfInfo": map[string]any{"flavourId": "single-host", "vnfState": "STARTED",
			"vnfcResourceInfo": []map[string]any{{"id": "o-du-1", "vduId": "o-du-1",
				"computeResource": map[string]any{"resourceId": "mmt-gnb-odu.service"},
				"metadata":        map[string]any{"vendor": map[string]any{"unitsActive": f.unitsActive, "unitsTotal": 1, "configuration": "installed"}}}}},
	}
}

func (f *dmsFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	path := r.URL.Path
	write := func(status int, body any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/deploymentManagers/host-1"):
		write(200, map[string]any{"deploymentManagerId": "host-1", "name": "host 1", "oCloudId": "cloud", "serviceUri": "http://" + r.Host})
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/vnflcm/v2/vnf_instances"):
		write(200, []map[string]any{f.instance()})
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/vnflcm/v2/vnf_instances/inst-1/"):
		task := strings.TrimPrefix(path, "/vnflcm/v2/vnf_instances/inst-1/")
		f.tasks = append(f.tasks, task)
		if task == "heal" {
			f.unitsActive = 1
		}
		id := fmt.Sprintf("op-%d", len(f.ops)+1)
		f.ops = append(f.ops, map[string]any{"id": id, "operationState": "COMPLETED", "operation": strings.ToUpper(task),
			"vnfInstanceId": "inst-1", "startTime": time.Now().UTC().Format(time.RFC3339), "isAutomaticInvocation": false, "isCancelPending": false})
		w.Header().Set("Location", "http://"+r.Host+"/vnflcm/v2/vnf_lcm_op_occs/"+id)
		w.WriteHeader(http.StatusAccepted)
	case r.Method == http.MethodGet && strings.HasSuffix(path, "/vnflcm/v2/vnf_lcm_op_occs"):
		write(200, f.ops)
	case r.Method == http.MethodGet && strings.Contains(path, "/vnflcm/v2/vnf_lcm_op_occs/"):
		id := path[strings.LastIndex(path, "/")+1:]
		for _, op := range f.ops {
			if op["id"] == id {
				write(200, op)
				return
			}
		}
		write(404, map[string]any{"status": 404, "detail": "no such operation"})
	default:
		write(404, map[string]any{"status": 404, "detail": "unexpected " + r.Method + " " + path})
	}
}

func newClient(t *testing.T, dms *dmsFake) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewServer(dms)
	t.Cleanup(server.Close)
	httpClient := o2.NewHTTPClient(5 * time.Second)
	pkg := deploymentmanager.Package{VnfdID: "pkg-1", FlavourID: "single-host", VnfProductName: "gNB",
		Vdus: []deploymentmanager.VDU{{VduID: "o-du-1", Role: deploymentmanager.RoleODU}}}
	client := &Client{config: Config{RequestTimeout: 5 * time.Second},
		inventory: o2.NewInventoryClient(server.URL, httpClient, "", 1<<20), catalog: catalogFake{pkg: pkg},
		dms: func(context.Context, string) (*o2.VnflcmClient, error) {
			return o2.NewVnflcmClient(server.URL, httpClient, "", 1<<20, 10*time.Millisecond), nil
		}}
	return client, server
}

// An INSTANTIATED instance whose service units are down (stopped outside
// the deployment manager) is healed by Create rather than left as it is:
// Start converges the deployment (ETSI GS NFV-SOL 003 clause 5.4.11).
func TestCreateHealsAnInstantiatedInstanceWhoseUnitsAreDown(t *testing.T) {
	dms := &dmsFake{unitsActive: 0}
	client, _ := newClient(t, dms)
	status, err := client.Create(context.Background(), "host-1", "pkg-1", "25")
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(dms.tasks, ","); got != "heal" {
		t.Fatalf("lifecycle tasks: %q, want heal", got)
	}
	if status.ObservedState != ObservedRunning || status.Operation != "HEAL" || status.OperationState != "COMPLETED" {
		t.Fatalf("status after create: %+v", status)
	}
}

// A running instance is left alone: no lifecycle task is issued.
func TestCreateLeavesARunningInstanceAlone(t *testing.T) {
	dms := &dmsFake{unitsActive: 1}
	client, _ := newClient(t, dms)
	status, err := client.Create(context.Background(), "host-1", "pkg-1", "25")
	if err != nil {
		t.Fatal(err)
	}
	if len(dms.tasks) != 0 {
		t.Fatalf("lifecycle tasks on a running instance: %v", dms.tasks)
	}
	if status.ObservedState != ObservedRunning {
		t.Fatalf("status: %+v", status)
	}
}
