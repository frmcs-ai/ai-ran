// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func TestObservabilityEndpointEmitsStrictContract(t *testing.T) {
	recorder := httptest.NewRecorder()
	(&Server{cfg: Config{LogMaxEntries: 10}}).handleObservability(recorder, httptest.NewRequest("GET", "/api/v1/observability", nil))
	var doc contract.Document
	if err := json.Unmarshal(recorder.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	if doc.Health.Healthy {
		t.Fatal("missing readiness must not report healthy")
	}
}

func TestObservabilityUsesRadioReadiness(t *testing.T) {
	for _, ready := range []bool{false, true} {
		s := &Server{deps: Deps{Readiness: func() (contract.Health, []contract.KPI) {
			return contract.Health{Healthy: ready, Status: "test radio state"}, []contract.KPI{{Name: "du.radio.ready", Value: 0}}
		}}}
		out := httptest.NewRecorder()
		s.handleObservability(out, httptest.NewRequest("GET", "/api/v1/observability", nil))
		var doc contract.Document
		if err := json.Unmarshal(out.Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Health.Healthy != ready || len(doc.KPIs) != 1 {
			t.Fatalf("%+v", doc)
		}
	}
}
