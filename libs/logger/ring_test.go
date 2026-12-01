// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"context"
	"log/slog"
	"testing"
	"time"
)

func TestRingIsBoundedAndNewestFirst(t *testing.T) {
	ring, err := NewRing(2)
	if err != nil {
		t.Fatal(err)
	}
	h := ring.Handler()
	for _, message := range []string{"one", "two", "three"} {
		if err := h.Handle(context.Background(), slog.NewRecord(time.Now(), slog.LevelInfo, message, 0)); err != nil {
			t.Fatal(err)
		}
	}
	got := ring.Tail(10, time.Time{})
	if len(got) != 2 || got[0].Message != "three" || got[1].Message != "two" {
		t.Fatalf("Tail = %+v", got)
	}
	if got[0].Sequence != 3 || got[1].Sequence != 2 {
		t.Fatalf("sequences = %d,%d", got[0].Sequence, got[1].Sequence)
	}
	stats := ring.Stats()
	if stats.Capacity != 2 || stats.Entries != 2 || stats.Overwrites != 1 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestRingCapturesRunAndUEContext(t *testing.T) {
	ring, err := NewRing(4)
	if err != nil {
		t.Fatal(err)
	}
	base := New(Config{
		Service: "odu", Level: "DEBUG", Format: "json",
		ExtraHandlers: []slog.Handler{ring.Handler()},
	})
	rnti := uint16(0x4601)
	cuID, duID := uint32(10), uint32(20)
	log, err := WithContext(Module(base, "f1ap"), EventContext{
		RunID: "run-001", GNBID: "12347", CellID: "cell-1", UEID: "ue-1",
		RNTI: &rnti, CUUEF1APID: &cuID, DUUEF1APID: &duID,
		CorrelationID: "f1-setup-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	log.Debugf("context setup")
	got := ring.Tail(1, time.Time{})
	if len(got) != 1 {
		t.Fatalf("entries = %d", len(got))
	}
	entry := got[0]
	if entry.Service != "odu" || entry.Layer != "f1ap" || entry.Module != "f1ap" || entry.RunID != "run-001" ||
		entry.UEID != "ue-1" || entry.RNTI != "0x4601" || entry.CUUEF1APID != "10" ||
		entry.DUUEF1APID != "20" || entry.CorrelationID != "f1-setup-1" {
		t.Fatalf("entry = %+v", entry)
	}
}

func TestRingCapturesAssociationContext(t *testing.T) {
	ring, err := NewRing(4)
	if err != nil {
		t.Fatal(err)
	}
	base := New(Config{Service: "ocu-cp", Level: "DEBUG", Format: "json", ExtraHandlers: []slog.Handler{ring.Handler()}})
	ppid, streams := uint32(60), uint16(4)
	log, err := WithAssociation(Module(base, "ngap"), AssociationContext{
		Event: "association-state", Interface: "ng", State: "connected", Transport: "sctp",
		Procedure: "NGSetup", LocalEndpoint: "10.0.1.10:38412", RemoteEndpoint: "10.0.2.10:38412",
		AssociationID: "42", PeerNode: "amf", PPID: &ppid, Streams: &streams,
	})
	if err != nil {
		t.Fatal(err)
	}
	log.Infof("NG setup accepted")
	got := ring.Tail(1, time.Time{})
	if len(got) != 1 {
		t.Fatalf("entries = %d", len(got))
	}
	entry := got[0]
	if entry.Event != "association-state" || entry.Interface != "ng" || entry.State != "connected" ||
		entry.Transport != "sctp" || entry.Procedure != "NGSetup" || entry.LocalEndpoint != "10.0.1.10:38412" ||
		entry.RemoteEndpoint != "10.0.2.10:38412" || entry.AssociationID != "42" || entry.PeerNode != "amf" ||
		entry.PPID != "60" || entry.Streams != "4" {
		t.Fatalf("entry = %+v", entry)
	}
}

func TestAssociationContextRejectsIncompleteIdentity(t *testing.T) {
	base := New(Config{Service: "odu", Level: "INFO", Format: "json"})
	if _, err := WithAssociation(base, AssociationContext{Event: "association-state", State: "connected", Transport: "sctp"}); err == nil {
		t.Fatal("expected missing interface to be rejected")
	}
}
