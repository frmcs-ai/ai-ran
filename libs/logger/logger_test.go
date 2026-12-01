// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONFormatEmitsServiceField(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{Service: "odu", Level: "INFO", Format: "json", Out: &buf})
	log.Infof("hello %s", "world")
	out := buf.String()
	if !strings.Contains(out, `"service":"odu"`) {
		t.Errorf("missing service field: %s", out)
	}
	if !strings.Contains(out, `"module":"runtime"`) {
		t.Errorf("missing explicit runtime module: %s", out)
	}
	if !strings.Contains(out, `"msg":"hello world"`) {
		t.Errorf("missing msg: %s", out)
	}
	// Must be valid JSON.
	if err := json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &map[string]any{}); err != nil {
		t.Errorf("invalid JSON: %v", err)
	}
}

func TestLevelFiltering(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{Service: "test", Level: "WARN", Format: "text", Out: &buf})
	log.Debugf("debug-line")
	log.Infof("info-line")
	log.Warnf("warn-line")
	log.Errorf("error-line")
	out := buf.String()
	if strings.Contains(out, "debug-line") || strings.Contains(out, "info-line") {
		t.Errorf("expected debug/info to be filtered out: %s", out)
	}
	if !strings.Contains(out, "warn-line") || !strings.Contains(out, "error-line") {
		t.Errorf("expected warn/error to be emitted: %s", out)
	}
}

func TestWithAttachesKV(t *testing.T) {
	var buf bytes.Buffer
	log := New(Config{Service: "ric", Level: "INFO", Format: "json", Out: &buf})
	child := log.With("module", "e2ap", "request_id", "abc-123")
	child.Infof("ev")
	out := buf.String()
	if !strings.Contains(out, `"module":"e2ap"`) {
		t.Errorf("missing module field: %s", out)
	}
	if !strings.Contains(out, `"request_id":"abc-123"`) {
		t.Errorf("missing request_id field: %s", out)
	}
}

func TestDiscardNoOps(t *testing.T) {
	log := Discard()
	log.Infof("nothing should be emitted")
	log.With("k", "v").Warnf("still nothing")
}
