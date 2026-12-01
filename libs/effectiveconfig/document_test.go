// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package effectiveconfig

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBuildRedactsValuesButKeepsConfiguredPaths(t *testing.T) {
	cfg := struct {
		Radio struct {
			NumTX int `yaml:"num_tx_ant"`
		} `yaml:"radio"`
		Password  string `yaml:"password"`
		TokenFile string `yaml:"bearer_token_file"`
	}{Password: "do-not-publish", TokenFile: "/run/token"}
	cfg.Radio.NumTX = 2
	doc, err := Build("du-1", "o-du", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Config["password"]; got != RedactedValue {
		t.Fatalf("password=%v", got)
	}
	if got := doc.Config["bearer_token_file"]; got != "/run/token" {
		t.Fatalf("token file path=%v", got)
	}
	radio := doc.Config["radio"].(map[string]any)
	if got := radio["num_tx_ant"]; got != 2 {
		t.Fatalf("num_tx_ant=%v", got)
	}
	if len(doc.RedactedPaths) != 1 || doc.RedactedPaths[0] != "password" {
		t.Fatalf("redacted paths=%v", doc.RedactedPaths)
	}
}

func TestServeHTTPEmitsStrictNoStoreDocument(t *testing.T) {
	recorder := httptest.NewRecorder()
	ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil), "cu-1", "o-cu-cp", map[string]any{"gnb_id": 12347})
	if recorder.Code != http.StatusOK || recorder.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d cache=%q", recorder.Code, recorder.Header().Get("Cache-Control"))
	}
	doc, err := DecodeStrict(recorder.Body.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if doc.Instance != "cu-1" || doc.Config["gnb_id"] != float64(12347) {
		t.Fatalf("doc=%+v", doc)
	}
	var raw map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	raw["legacy_config"] = map[string]any{}
	invalid, _ := json.Marshal(raw)
	if _, err := DecodeStrict(invalid); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("unknown field accepted: %v", err)
	}
}
