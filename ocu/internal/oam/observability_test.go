// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

func TestObservabilityEndpointEmitsStrictContract(t *testing.T) {
	recorder := httptest.NewRecorder()
	(&DashServer{cfg: DashConfig{LogMaxEntries: 10}}).handleObservability(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/observability", nil))
	var doc contract.Document
	if err := json.Unmarshal(recorder.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if err := doc.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}
