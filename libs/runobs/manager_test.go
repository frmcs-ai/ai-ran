// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runobs

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func localManagerConfig(t *testing.T) CaptureConfig {
	t.Helper()
	dir := t.TempDir()
	dumpcap := filepath.Join(dir, "dumpcap")
	tshark := filepath.Join(dir, "tshark")
	dissector := filepath.Join(dir, "decoder.lua")
	for filename, body := range map[string]string{dumpcap: "tool", tshark: "tool", dissector: "decoder"} {
		if err := os.WriteFile(filename, []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	digest, err := fileSHA256(dissector)
	if err != nil {
		t.Fatal(err)
	}
	cfg := validCaptureConfig()
	cfg.ArtifactRoot = filepath.Join(dir, "runs")
	cfg.DumpcapPath = dumpcap
	cfg.TSharkPath = tshark
	cfg.Dissectors[0].Path = dissector
	cfg.Dissectors[0].SHA256 = digest
	return cfg
}

func TestManagerPreflightPinsToolsAndSanitizesPolicyView(t *testing.T) {
	cfg := localManagerConfig(t)
	manager, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(manager.Policy())
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, cfg.DumpcapPath) || strings.Contains(text, cfg.TSharkPath) || strings.Contains(text, cfg.Dissectors[0].Path) {
		t.Fatalf("host-local tool path leaked through public policy: %s", text)
	}
	if !strings.Contains(text, cfg.Dissectors[0].SHA256) {
		t.Fatalf("pinned decoder identity missing: %s", text)
	}

	request := httptest.NewRequest(http.MethodGet, "http://component/api/v1/status", nil)
	response := httptest.NewRecorder()
	manager.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), CaptureSessionSchemaVersion) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestManagerRejectsDissectorHashMismatch(t *testing.T) {
	cfg := localManagerConfig(t)
	cfg.Dissectors[0].SHA256 = strings.Repeat("0", 64)
	if _, err := NewManager(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("unpinned decoder accepted: %v", err)
	}
}

func TestLimitedBufferReportsConfiguredOverflow(t *testing.T) {
	buffer := limitedBuffer{limit: 4}
	if n, err := buffer.Write([]byte("123456")); err != nil || n != 6 || !buffer.exceeded || buffer.String() != "1234" {
		t.Fatalf("bounded buffer result n=%d err=%v exceeded=%v text=%q", n, err, buffer.exceeded, buffer.String())
	}
}

func TestSetStreamEndpointsShowsInThePolicyView(t *testing.T) {
	m := &Manager{cfg: CaptureConfig{Streams: []Stream{{Name: "nfapi-p7"}}}}
	if m.SetStreamEndpoints("missing", nil) {
		t.Fatal("unknown stream accepted")
	}
	if !m.SetStreamEndpoints("nfapi-p7", []Endpoint{{Layer: "MAC", Address: HostPort("127.0.0.1", 50011), Local: true}, {Layer: "PHY", Address: HostPort("127.0.0.1", 50010)}}) {
		t.Fatal("configured stream rejected")
	}
	view := m.Policy()
	if len(view.Streams) != 1 || len(view.Streams[0].Endpoints) != 2 || view.Streams[0].Endpoints[0].Address != "127.0.0.1:50011" || !view.Streams[0].Endpoints[0].Local || view.Streams[0].Endpoints[1].Layer != "PHY" {
		t.Fatalf("policy view endpoints = %+v", view.Streams[0].Endpoints)
	}
	if HostPort("", 5) != "" || HostPort("172.18.0.1", 0) != "172.18.0.1" {
		t.Fatal("HostPort empty/any-port forms")
	}
}
