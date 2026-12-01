// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNormalizeTracePreservesEvidenceAndRepeatedIdentities(t *testing.T) {
	raw := json.RawMessage(`[{"_source":{"layers":{"frame":{"frame.number":"12","frame.time_epoch":"1.25","frame.len":"22","frame.protocols":"ip:sctp:ngap:data"},"frame_raw":["abcd",0,2,0,1],"ip":{"ip.src":"192.0.2.1","ip.dst":"192.0.2.2"},"sctp":{"sctp.srcport":"1","sctp.dstport":"2"},"ngap":{"ngap.RAN_UE_NGAP_ID":["10","20"],"ngap.procedureCode":"21"},"_ws.malformed":{},"_ws.expert":{"_ws.expert.message":"bad"}}}}]`)
	packets, err := normalizePackets(raw, "run", "stream", "a.pcapng")
	if err != nil {
		t.Fatal(err)
	}
	p := packets[0]
	if p.ID != "run/stream/a.pcapng#12" || p.Source != "192.0.2.1:1" || p.RawHex != "abcd" || p.Evidence != "captured" || p.DecodeStatus != "malformed" || len(p.Identities["ngap.RAN_UE_NGAP_ID"]) != 2 {
		t.Fatalf("lost evidence: %+v", p)
	}
	if packetEndpoint(map[string][]string{"ip.src": {"1.1.1.1", "2.2.2.2"}}, "src") != "" {
		t.Fatal("invented tunneled endpoint")
	}
	if _, err := normalizePackets(json.RawMessage(`[{"_source":{"layers":{}}}]`), "r", "s", "f"); err == nil {
		t.Fatal("missing frame accepted")
	}
}

func createRecordedRun(t *testing.T, m *Manager, run, gnb string, raw []byte) {
	t.Helper()
	dir := filepath.Join(m.cfg.ArtifactRoot, run)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeSession(dir, CaptureSession{SchemaVersion: CaptureSessionSchemaVersion, RunID: run, GNBID: gnb, Status: "aborted", StartedAt: time.Now().UTC(), CaptureConfigSHA256: m.configDigest}, m.cfg.metadataFileMode()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.cfg.Streams[0].OutputName), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestTraceCatalogScopesDownloadsAndFailsClosed(t *testing.T) {
	cfg := localManagerConfig(t)
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	createRecordedRun(t, m, "one", "12347", []byte("evidence"))
	createRecordedRun(t, m, "two", "999", []byte("other"))
	for _, name := range []string{"", "../nfapi.pcapng", "nfapi-other.pcapng", "..\\nfapi.pcapng"} {
		if _, err := m.capturePath("one", cfg.Streams[0], name); err == nil {
			t.Fatalf("unsafe filename %q", name)
		}
	}
	r := httptest.NewRequest("GET", "/api/v1/sessions", nil)
	r.Header.Set("X-MMT-Capture-GNB", "12347")
	w := httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), `"999"`) || !strings.Contains(w.Body.String(), `"12347"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, endpoint := range []string{"trace", "artifact"} {
		r := httptest.NewRequest("GET", "/api/v1/"+endpoint+"?run_id=two&stream=nfapi&capture=nfapi.pcapng", nil)
		r.Header.Set("X-MMT-Capture-GNB", "12347")
		w := httptest.NewRecorder()
		m.Handler().ServeHTTP(w, r)
		if w.Code != 404 {
			t.Fatalf("cross gNB %s=%d", endpoint, w.Code)
		}
	}
	m.configDigest = strings.Repeat("0", 64)
	if _, err := m.Decode(context.Background(), DecodeRequest{RunID: "one", Stream: "nfapi", Capture: "nfapi.pcapng"}); err == nil || !strings.Contains(err.Error(), "policy differs") {
		t.Fatal(err)
	}
	r = httptest.NewRequest("GET", "/api/v1/artifact?run_id=one&stream=nfapi&capture=nfapi.pcapng", nil)
	w = httptest.NewRecorder()
	m.Handler().ServeHTTP(w, r)
	if w.Code != 200 || w.Body.String() != "evidence" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Code, w.Body.String())
	}
	m.decodeMu.Lock()
	_, err = m.Decode(context.Background(), DecodeRequest{})
	m.decodeMu.Unlock()
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Fatal(err)
	}
}

func TestMSCSourceRejectsInjectionAndBounds(t *testing.T) {
	messages := []MSCMessage{{ID: "1", Source: "a\"\n!include /etc/passwd", Destination: "b", Label: "<script>\n@enduml\n!include https://evil [[x]]"}}
	source, err := MSCSource(messages, 1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(source, "\n!include") || strings.Contains(source, "<script>") || strings.Count(source, "@enduml") != 1 || !strings.Contains(source, "[[#packet-0 ") {
		t.Fatal(source)
	}
	if _, err := MSCSource(append(messages, messages[0]), 2); err == nil {
		t.Fatal("duplicate packet ID accepted")
	}
	if _, err := MSCSource(messages, 0); err == nil {
		t.Fatal("message bound ignored")
	}
	if _, _, err := RenderMSC(context.Background(), nil, messages); err == nil {
		t.Fatal("implicit renderer accepted")
	}
}

func TestMSCRealPrivateRenderer(t *testing.T) {
	java, jar := os.Getenv("RUNOBS_JAVA_TEST_PATH"), os.Getenv("RUNOBS_PLANTUML_TEST_JAR")
	if java == "" || jar == "" {
		t.Skip("set explicit RUNOBS_JAVA_TEST_PATH and RUNOBS_PLANTUML_TEST_JAR")
	}
	digest, err := fileSHA256(jar)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &MSCConfig{JavaPath: java, JarPath: jar, JarSHA256: digest, Timeout: 20 * time.Second, MaxMessages: 4, MaxInputBytes: 16384, MaxOutputBytes: 1048576, MaxHeapMB: 128, MaxConcurrent: 1}
	messages := []MSCMessage{{ID: "frame-1", Source: "192.0.2.1:38412", Destination: "192.0.2.2:38412", Label: "NGSetup captured"}}
	_, svg, err := RenderMSC(context.Background(), cfg, messages)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(svg, []byte("<svg")) || !bytes.Contains(svg, []byte("#packet-0")) {
		t.Fatal("missing private SVG packet link")
	}
	cfg.JarSHA256 = strings.Repeat("0", 64)
	if _, _, err := RenderMSC(context.Background(), cfg, messages); err == nil {
		t.Fatal("unpinned renderer accepted")
	}
}

// Real tshark integration is opt-in via an explicit executable path. Packet
// bodies are local OAI golden observations; this is not a standards verdict.
func TestTraceRealTSharkOAIHeaders(t *testing.T) {
	tool := os.Getenv("RUNOBS_TSHARK_TEST_PATH")
	if tool == "" {
		t.Skip("set RUNOBS_TSHARK_TEST_PATH for real decoder integration")
	}
	lua, err := filepath.Abs(filepath.Join("..", "..", "deployments", "dissectors", "oai_l1_nfapi.lua"))
	if err != nil {
		t.Fatal(err)
	}
	digest, err := fileSHA256(lua)
	if err != nil {
		t.Fatal(err)
	}
	cfg := validCaptureConfig()
	cfg.ArtifactRoot = t.TempDir()
	cfg.TSharkPath = tool
	cfg.DumpcapPath = tool
	cfg.DecodeMaxPackets = 1
	cfg.Streams[0].Dissectors = []string{"oai-p7"}
	cfg.Dissectors = []Dissector{{Name: "oai-p7", Path: lua, SHA256: digest, Protocol: "oai_l1_p7", DecodeAs: []DecodeAs{{Selector: "udp.port", Port: 50010, Protocol: "oai_l1_p7"}}}}
	m, err := NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "codecs", "gen", "nfapi", "oaiwire", "testdata", "p7_0082.hex"))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	createRecordedRun(t, m, "golden", "12347", udpPCAP(payload, payload))
	result, err := m.Trace(context.Background(), DecodeRequest{RunID: "golden", Stream: "nfapi", Capture: "nfapi.pcapng", StartFrame: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Packets) != 1 {
		t.Fatalf("unexpected window: %+v", result)
	}
	p := result.Packets[0]
	if p.Frame != "2" || p.DecodeStatus != "header-only" || single(p.Fields["oai_l1_p7.message_id"]) != "0x0082" || len(p.RawHex) == 0 || !strings.Contains(p.Summary, "SLOT.indication") {
		t.Fatalf("real decoder: %+v", p)
	}
	result, err = m.Trace(context.Background(), DecodeRequest{RunID: "golden", Stream: "nfapi", Capture: "nfapi.pcapng", StartFrame: 1, DisplayFilter: "oai_l1_p7.message_id == 0x81"})
	if err != nil || len(result.Packets) != 0 {
		t.Fatalf("display filter: %+v %v", result, err)
	}
	createRecordedRun(t, m, "truncated", "12347", udpPCAP(payload[:5]))
	result, err = m.Trace(context.Background(), DecodeRequest{RunID: "truncated", Stream: "nfapi", Capture: "nfapi.pcapng"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Packets) != 1 || result.Packets[0].DecodeStatus != "malformed" {
		t.Fatalf("truncation not reported: %+v", result)
	}
	// P5 uses an independently selected SCTP framing profile, not the P7 UDP
	// profile. This empty PNF_PARAM.request is the first local golden P5 frame.
	cfg.Streams[0].Dissectors = []string{"oai-p5"}
	cfg.Dissectors = []Dissector{{Name: "oai-p5", Path: lua, SHA256: digest, Protocol: "oai_l1_p5", DecodeAs: []DecodeAs{{Selector: "sctp.port", Port: 50001, Protocol: "oai_l1_p5"}}}}
	m, err = NewManager(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	p5Raw, err := os.ReadFile(filepath.Join("..", "..", "codecs", "gen", "nfapi", "oaiwire", "testdata", "p5_ladder.txt"))
	if err != nil {
		t.Fatal(err)
	}
	p5Bytes, err := hex.DecodeString(strings.Fields(string(p5Raw))[1])
	if err != nil {
		t.Fatal(err)
	}
	createRecordedRun(t, m, "p5-golden", "12347", sctpPCAP(p5Bytes))
	result, err = m.Trace(context.Background(), DecodeRequest{RunID: "p5-golden", Stream: "nfapi", Capture: "nfapi.pcapng"})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Packets) != 1 || result.Packets[0].DecodeStatus != "header-only" || !strings.Contains(result.Packets[0].Summary, "PNF_PARAM.request") {
		t.Fatalf("P5 header: %+v", result.Packets)
	}
}

func sctpPCAP(payload []byte) []byte {
	packet := make([]byte, 48+(len(payload)+3)/4*4)
	copy(packet, udpPCAP(payload)[40:60])
	packet[9] = 132
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	binary.BigEndian.PutUint16(packet[20:22], 50001)
	binary.BigEndian.PutUint16(packet[22:24], 50001)
	packet[27] = 1
	packet[33] = 3
	binary.BigEndian.PutUint16(packet[34:36], uint16(16+len(payload)))
	packet[39] = 1
	copy(packet[48:], payload)
	var out bytes.Buffer
	out.Write(udpPCAP())
	for _, v := range []uint32{100, 0, uint32(len(packet)), uint32(len(packet))} {
		_ = binary.Write(&out, binary.LittleEndian, v)
	}
	out.Write(packet)
	return out.Bytes()
}

func udpPCAP(payloads ...[]byte) []byte {
	var out bytes.Buffer
	for _, v := range []any{uint32(0xa1b2c3d4), uint16(2), uint16(4), int32(0), uint32(0), uint32(262144), uint32(101)} {
		_ = binary.Write(&out, binary.LittleEndian, v)
	}
	for i, payload := range payloads {
		packet := make([]byte, 28+len(payload))
		packet[0] = 0x45
		binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
		packet[8] = 64
		packet[9] = 17
		copy(packet[12:20], []byte{192, 0, 2, 1, 192, 0, 2, 2})
		binary.BigEndian.PutUint16(packet[20:22], 50010)
		binary.BigEndian.PutUint16(packet[22:24], 50011)
		binary.BigEndian.PutUint16(packet[24:26], uint16(len(payload)+8))
		copy(packet[28:], payload)
		for _, v := range []uint32{uint32(100 + i), 0, uint32(len(packet)), uint32(len(packet))} {
			_ = binary.Write(&out, binary.LittleEndian, v)
		}
		out.Write(packet)
	}
	return out.Bytes()
}
