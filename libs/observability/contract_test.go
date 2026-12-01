// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package observability

import (
	"testing"
	"time"
)

func TestDocumentValidate(t *testing.T) {
	d := Document{SchemaVersion: SchemaVersion, GeneratedAt: time.Now(), Health: Health{Healthy: true, Status: "healthy"}, Logs: []LogEntry{}, KPIs: []KPI{}, Faults: []Fault{}}
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	d.SchemaVersion = "v0"
	if err := d.Validate(); err == nil {
		t.Fatal("expected schema rejection")
	}
}

func TestDocumentRejectsNullSignalCollections(t *testing.T) {
	d := Document{SchemaVersion: SchemaVersion, GeneratedAt: time.Now(), Health: Health{Status: "healthy"}}
	if err := d.Validate(); err == nil {
		t.Fatal("expected nil signal collections to fail")
	}
}

func TestDocumentValidatesStructuredUELog(t *testing.T) {
	d := Document{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   time.Now(),
		Health:        Health{Healthy: true, Status: "healthy"},
		Logs: []LogEntry{{
			Sequence: 1, At: time.Now(), Level: "DEBUG", Layer: "f1ap", Module: "f1ap.ue-context",
			RunID: "run-001", GNBID: "12347", CorrelationID: "f1-setup-1",
			Entity: &Entity{UEID: "ue-1", RNTI: "0x4601", CUUEF1APID: "10", DUUEF1APID: "20"},
			Association: &Association{Event: "association-state", Interface: "f1-c", State: "connected", Transport: "sctp",
				Procedure: "F1Setup", LocalEndpoint: "10.0.1.10:38472", RemoteEndpoint: "10.0.1.20:38472", PPID: "62", Streams: "4"},
			Message: "UE context setup",
		}},
		KPIs: []KPI{}, Faults: []Fault{},
	}
	if err := d.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	d.Logs[0].Level = "TRACE"
	if err := d.Validate(); err == nil {
		t.Fatal("expected unsupported severity rejection")
	}
}

func TestDocumentRejectsIncompleteAssociationLog(t *testing.T) {
	d := Document{SchemaVersion: SchemaVersion, GeneratedAt: time.Now(), Health: Health{Status: "healthy"},
		Logs: []LogEntry{{Sequence: 1, At: time.Now(), Level: "INFO", Layer: "ngap", Module: "ngap.setup", Message: "ready",
			Association: &Association{Event: "association-state", State: "connected", Transport: "sctp"}}},
		KPIs: []KPI{}, Faults: []Fault{}}
	if err := d.Validate(); err == nil {
		t.Fatal("expected incomplete association context to fail")
	}
}
