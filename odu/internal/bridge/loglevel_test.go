// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package bridge

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestForwardCLogPreservesLayerModuleSeverityAndRNTI(t *testing.T) {
	ring, err := logpkg.NewRing(8)
	if err != nil {
		t.Fatal(err)
	}
	base := logpkg.New(logpkg.Config{
		Service:       "odu",
		Level:         "DEBUG",
		Format:        "json",
		Out:           &bytes.Buffer{},
		ExtraHandlers: []slog.Handler{ring.Handler()},
	})
	cLogMu.Lock()
	previous := cLogSink
	cLogSink = base
	cLogMu.Unlock()
	t.Cleanup(func() {
		cLogMu.Lock()
		cLogSink = previous
		cLogMu.Unlock()
	})

	forwardCLog("ERROR", "rlc", "am-lch_unconfigured",
		"ue_id=1 lcid=1 volume_bytes=72; refusing drain", 1000, 0x4601, true)

	entries := ring.Tail(1, time.Time{})
	if len(entries) != 1 {
		t.Fatalf("entries=%d, want 1", len(entries))
	}
	got := entries[0]
	if got.Level != "ERROR" || got.Layer != "rlc" || got.Module != "rlc.am-lch-unconfigured" {
		t.Fatalf("level/layer/module=%q/%q/%q", got.Level, got.Layer, got.Module)
	}
	if got.RNTI != "0x4601" {
		t.Fatalf("rnti=%q, want 0x4601", got.RNTI)
	}
	if !strings.Contains(got.Message, "lcid=1") {
		t.Fatalf("message=%q", got.Message)
	}
}

func TestNormalizeLogSite(t *testing.T) {
	if got := normalizeLogSite(" Slot_Indication / RX "); got != "slot-indication-rx" {
		t.Fatalf("normalizeLogSite=%q", got)
	}
}
