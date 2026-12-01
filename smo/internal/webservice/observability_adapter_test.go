// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package webservice

import (
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/smo/internal/oam"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"testing"
	"time"
)

func TestLocalSMOProjectionRetainsMessageContextAndOwnsCopies(t *testing.T) {
	detail := &logpkg.MessageContext{Interface: "o1", From: "SMO", To: "managed-element", Procedure: "get-config", Stage: "queued", Outcome: "initiating-message", Stream: 0, Bytes: 17}
	adapter := LogsAdapter{TailFn: func(int, time.Time) []oam.LogEntry {
		return []oam.LogEntry{{At: time.Now(), MessageContext: detail, Interface: "o1", State: "down", Transport: "netconf", Event: "association-state"}}
	}}
	source := LocalObservabilitySource{Logs: adapter}
	snapshot := source.Snapshot(observability.Target{Name: "smo-1", Role: "smo", Scope: observability.ScopeEstate}, 1)
	if len(snapshot.Logs) != 1 || snapshot.Logs[0].MessageContext == nil || snapshot.Logs[0].Association == nil {
		t.Fatalf("projection lost context: %+v", snapshot.Logs)
	}
	snapshot.Logs[0].MessageContext.Procedure = "mutated"
	if detail.Procedure != "get-config" {
		t.Fatal("projection shared caller pointer")
	}
}
