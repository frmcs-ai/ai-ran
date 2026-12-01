// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package logger

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestScopePreservesIdentityAndModuleGate(t *testing.T) {
	var out bytes.Buffer
	ring, _ := NewRing(8)
	base := New(Config{Service: "cu", Level: "INFO", Format: "json", Out: &out, ModuleLevels: map[string]string{"ngap.transport": "OFF"}, ExtraHandlers: []slog.Handler{ring.Handler()}})
	peer, calls := "192.0.2.1", 0
	log := WithScope(base, func() string { calls++; return "peer=" + peer })
	Module(log, "ngap.transport").Debugf("hidden")
	if calls != 0 {
		t.Fatal("disabled scope was evaluated")
	}
	rnti := uint16(0x4601)
	child, err := WithContext(Module(log, "ngap.setup"), EventContext{RNTI: &rnti})
	if err != nil {
		t.Fatal(err)
	}
	child.Infof("first")
	peer = "192.0.2.2"
	child.Warnf("second")
	entries := ring.Tail(2, time.Time{})
	if len(entries) != 2 || entries[0].RNTI != "0x4601" || entries[0].Module != "ngap.setup" || !strings.Contains(entries[0].Message, "192.0.2.2") || !strings.Contains(entries[1].Message, "192.0.2.1") {
		t.Fatalf("scope or identity lost: %+v", entries)
	}
}
