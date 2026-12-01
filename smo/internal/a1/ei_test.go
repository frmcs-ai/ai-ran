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

	a1ei "github.com/mmt/mmt-studio-gnb/codecs/gen/a1/ei"
)

const testEIType = "ORAN_UEGeoandVel_5.0.1"

// testJobDefinition is valid against A1TD clause 9.2.1.3.1.
const testJobDefinition = `{"scope":{"ueId":{"guRanUeId":{"globalGnbId":{"plmnId":{"mcc":"001","mnc":"01"},"gnbId":{"gnbIdLength":22,"gnbIdValue":1}},"ranUeId":"00000000000000AB"}}},"ueGeoandVelEIDescription":{"gadShape":"POINT","granularityPeriod":1000,"reportingPeriod":1000,"reportingAmount":10}}`

func eiManager(t *testing.T) (*Manager, *a1ei.ClientWithResponses) {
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
		RICs:                          []string{testRICIdentity},
		HTTPTimeout:                   2 * time.Second,
		BearerTokenFile:               outbound,
		StatusCallbackURL:             "http://127.0.0.1:7090" + statusPathPrefix,
		StatusCallbackListenerMode:    "dashboard-auth-none",
		StatusCallbackBearerTokenFile: callback,
		StatusCallbackMaxBodyBytes:    65536,
		EITypes:                       []string{testEIType},
		EIStateFile:                   filepath.Join(dir, "ei-state.json"),
	}, testLogger{})
	if err := m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Stop)
	srv := httptest.NewServer(m.Receiver())
	t.Cleanup(srv.Close)
	client, err := a1ei.NewClientWithResponses(srv.URL+eiAPIRoot, a1ei.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
		req.Header.Set("Authorization", "Bearer "+testCallbackToken)
		return nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	return m, client
}

func TestEIProducerRequiresStateFileWithTypes(t *testing.T) {
	if _, err := newEIProducer([]string{testEIType}, "", nil, testLogger{}); err == nil || !strings.Contains(err.Error(), "ei_state_file") {
		t.Fatalf("expected ei_state_file requirement, got %v", err)
	}
	if _, err := newEIProducer([]string{"ORAN_Made_Up_1.0.0"}, "x", nil, testLogger{}); err == nil {
		t.Fatal("expected unknown EI type rejection")
	}
}

func TestEnrichmentInformationProducerProcedures(t *testing.T) {
	m, client := eiManager(t)
	ctx := context.Background()

	// 5.3.3.2 / 5.3.3.3 EI types and their A1TD schemas.
	types, err := client.GetEitypesWithResponse(ctx)
	if err != nil || types.JSON200 == nil || len(*types.JSON200) != 1 || (*types.JSON200)[0] != testEIType {
		t.Fatalf("GET /eitypes: %v %v", err, types.Status())
	}
	et, err := client.GetEitypesEiTypeIdWithResponse(ctx, testEIType)
	if err != nil || et.JSON200 == nil || et.JSON200.EiJobDefinitionSchema == nil || et.JSON200.EiJobResultSchema == nil || et.JSON200.EiJobStatusSchema == nil || et.JSON200.EiJobConstraintsSchema == nil {
		t.Fatalf("GET /eitypes/{id}: %v %v", err, et.Status())
	}
	unknown, _ := client.GetEitypesEiTypeIdWithResponse(ctx, "ORAN_Other_1.0.0")
	if unknown.StatusCode() != http.StatusNotFound || unknown.ApplicationproblemJSON404 == nil {
		t.Fatalf("unknown type = %v", unknown.Status())
	}

	// 5.3.4.3 Create EI job: invalid definitions are rejected.
	var definition a1ei.EiJobDefinition
	_ = json.Unmarshal([]byte(`{"scope":{}}`), &definition)
	bad, err := client.PutEijobsEiJobIdWithResponse(ctx, "job-1", a1ei.EiJobObject{EiTypeId: testEIType, JobDefinition: definition, JobResultUri: "http://127.0.0.1:1/r"})
	if err != nil || bad.StatusCode() != http.StatusBadRequest || bad.ApplicationproblemJSON400 == nil {
		t.Fatalf("invalid definition: %v %v %s", err, bad.Status(), bad.Body)
	}
	_ = json.Unmarshal([]byte(testJobDefinition), &definition)
	notifyURI := "http://127.0.0.1:1/status"
	created, err := client.PutEijobsEiJobIdWithResponse(ctx, "job-1", a1ei.EiJobObject{EiTypeId: testEIType, JobDefinition: definition, JobResultUri: "http://127.0.0.1:1/r", JobStatusNotificationUri: &notifyURI})
	if err != nil || created.StatusCode() != http.StatusCreated || created.JSON201 == nil {
		t.Fatalf("create: %v %v %s", err, created.Status(), created.Body)
	}
	if loc := created.HTTPResponse.Header.Get("Location"); !strings.HasSuffix(loc, eiAPIRoot+"/eijobs/job-1") {
		t.Fatalf("Location = %q", loc)
	}
	updated, err := client.PutEijobsEiJobIdWithResponse(ctx, "job-1", a1ei.EiJobObject{EiTypeId: testEIType, JobDefinition: definition, JobResultUri: "http://127.0.0.1:1/r2"})
	if err != nil || updated.StatusCode() != http.StatusOK {
		t.Fatalf("update: %v %v", err, updated.Status())
	}

	// 5.3.4.2 / 5.3.4.5 / 5.3.4.7.
	jobs, err := client.GetEijobsWithResponse(ctx, &a1ei.GetEijobsParams{})
	if err != nil || jobs.JSON200 == nil || len(*jobs.JSON200) != 1 {
		t.Fatalf("GET /eijobs: %v %v", err, jobs.Status())
	}
	other := "ORAN_Other_1.0.0"
	filtered, _ := client.GetEijobsWithResponse(ctx, &a1ei.GetEijobsParams{EiTypeId: &other})
	if filtered.StatusCode() != http.StatusNotFound {
		t.Fatalf("filter by unknown type = %v", filtered.Status())
	}
	job, err := client.GetEijobsEiJobIdWithResponse(ctx, "job-1")
	if err != nil || job.JSON200 == nil || job.JSON200.JobResultUri != "http://127.0.0.1:1/r2" || job.JSON200.JobStatusNotificationUri != nil {
		t.Fatalf("GET /eijobs/{id}: %v %+v", err, job.JSON200)
	}
	st, err := client.GetEijobsEiJobIdStatusWithResponse(ctx, "job-1")
	if err != nil || st.JSON200 == nil || st.JSON200.EiJobStatus != a1ei.DISABLED {
		t.Fatalf("initial status: %v %+v", err, st.JSON200)
	}

	// 5.3.4.6 Delete.
	del, err := client.DeleteEijobsEiJobIdWithResponse(ctx, "job-1")
	if err != nil || del.StatusCode() != http.StatusNoContent {
		t.Fatalf("delete: %v %v", err, del.Status())
	}
	gone, _ := client.GetEijobsEiJobIdWithResponse(ctx, "job-1")
	if gone.StatusCode() != http.StatusNotFound {
		t.Fatalf("after delete = %v", gone.Status())
	}
	if len(m.EI().Jobs()) != 0 {
		t.Fatal("job still held")
	}
}

func TestEIJobStatusNotificationAndResultDelivery(t *testing.T) {
	var mu sync.Mutex
	var posts []string
	var auth []string
	consumer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := make([]byte, 65536)
		n, _ := r.Body.Read(buf)
		mu.Lock()
		posts = append(posts, r.URL.Path+" "+string(buf[:n]))
		auth = append(auth, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer consumer.Close()

	m, client := eiManager(t)
	ctx := context.Background()
	var definition a1ei.EiJobDefinition
	_ = json.Unmarshal([]byte(testJobDefinition), &definition)
	notifyURI := consumer.URL + "/status"
	if resp, err := client.PutEijobsEiJobIdWithResponse(ctx, "job-1", a1ei.EiJobObject{EiTypeId: testEIType, JobDefinition: definition, JobResultUri: consumer.URL + "/result", JobStatusNotificationUri: &notifyURI}); err != nil || resp.StatusCode() != http.StatusCreated {
		t.Fatalf("create: %v", err)
	}
	if err := m.EI().SetJobStatus(ctx, "job-1", a1ei.ENABLED); err != nil {
		t.Fatal(err)
	}
	if err := m.EI().SetJobStatus(ctx, "job-1", "MAYBE"); err == nil {
		t.Fatal("status outside the A1TD enumeration accepted")
	}
	if err := m.EI().DeliverResult(ctx, "job-1", json.RawMessage(`{"not":"an array"}`)); err == nil {
		t.Fatal("result outside the result schema accepted")
	}
	result := `[{"timeStamp":"2026-09-07T00:00:00Z","ueId":{"guRanUeId":{"globalGnbId":{"plmnId":{"mcc":"001","mnc":"01"},"gnbId":{"gnbIdLength":22,"gnbIdValue":1}},"ranUeId":"00000000000000AB"}},"gadShape":"POINT","geoLocation":{"lon":8.5,"lat":47.4}}]`
	if err := m.EI().DeliverResult(ctx, "job-1", json.RawMessage(result)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(posts) != 2 || !strings.HasPrefix(posts[0], `/status {"eiJobStatus":"ENABLED"}`) || !strings.HasPrefix(posts[1], "/result [") {
		t.Fatalf("posts = %q", posts)
	}
	for _, a := range auth {
		if a != "Bearer outbound-token" {
			t.Fatalf("Authorization toward the consumer = %q", a)
		}
	}
	st, _ := client.GetEijobsEiJobIdStatusWithResponse(ctx, "job-1")
	if st.JSON200 == nil || st.JSON200.EiJobStatus != a1ei.ENABLED {
		t.Fatalf("status after enable = %+v", st.JSON200)
	}

	// The jobs survive a restart through ei_state_file.
	if err := m.EI().saveState(); err != nil {
		t.Fatal(err)
	}
	again, err := newEIProducer([]string{testEIType}, m.cfg.EIStateFile, m.notify, testLogger{})
	if err != nil {
		t.Fatal(err)
	}
	if jobs := again.Jobs(); len(jobs) != 1 || jobs[0].Status != string(a1ei.ENABLED) {
		t.Fatalf("restored = %+v", jobs)
	}
}
