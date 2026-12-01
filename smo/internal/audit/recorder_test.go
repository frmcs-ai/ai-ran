// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package audit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestRecorder(path string, ringCap int) *Recorder {
	return New(path, ringCap, 64<<10, 1<<20)
}

func TestRecord_AppendsAndAssignsIDs(t *testing.T) {
	r := newTestRecorder("", 100)
	r.Record(Event{Actor: "operator", Subsystem: "targets", Action: "create", Resource: "target:odu1"})
	r.Record(Event{Actor: "operator", Subsystem: "intent", Action: "apply", Resource: "intent:odu1"})
	list := r.List(0)
	if len(list) != 2 {
		t.Fatalf("want 2, got %d", len(list))
	}
	if list[0].Action != "apply" {
		t.Errorf("newest-first ordering broken: got %q", list[0].Action)
	}
	if list[0].ID == "" || list[1].ID == "" {
		t.Error("IDs not auto-assigned")
	}
	if list[0].At.IsZero() {
		t.Error("At not auto-stamped")
	}
	if list[0].Status != "ok" {
		t.Errorf("default status not 'ok': %q", list[0].Status)
	}
}

func TestRecorder_Persistence_Roundtrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")

	r1 := newTestRecorder(path, 100)
	if err := r1.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	r1.Record(Event{Actor: "operator", Subsystem: "profile", Action: "assign",
		Resource: "profile-assignment:odu1/NRCellDU-1",
		Message:  "FWA-Premium → odu1/NRCellDU-1"})
	r1.Record(Event{Actor: "system", Subsystem: "cmstore", Action: "fetch",
		Resource: "cm:odu1", Status: "error", Error: "stdin closed"})
	if err := r1.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// New recorder, same file. Should hydrate the ring from disk.
	r2 := newTestRecorder(path, 100)
	if err := r2.Open(); err != nil {
		t.Fatalf("open 2: %v", err)
	}
	defer r2.Close()
	list := r2.List(0)
	if len(list) != 2 {
		t.Fatalf("want 2 after rehydrate, got %d", len(list))
	}
	if list[0].Action != "fetch" {
		t.Errorf("newest-first after hydrate: got %q", list[0].Action)
	}
	if list[0].Status != "error" {
		t.Errorf("status didn't roundtrip: %q", list[0].Status)
	}
}

func TestListFiltered_BySubsystemAndStatus(t *testing.T) {
	r := newTestRecorder("", 100)
	r.Record(Event{Subsystem: "targets", Action: "create"})
	r.Record(Event{Subsystem: "intent", Action: "apply", Status: "ok"})
	r.Record(Event{Subsystem: "intent", Action: "apply", Status: "error", Error: "boom"})
	r.Record(Event{Subsystem: "profile", Action: "assign"})

	intentOnly := r.ListFiltered(Filter{Subsystem: "intent"})
	if len(intentOnly) != 2 {
		t.Errorf("intent filter: want 2, got %d", len(intentOnly))
	}
	errs := r.ListFiltered(Filter{Status: "error"})
	if len(errs) != 1 {
		t.Errorf("error filter: want 1, got %d", len(errs))
	}
	caseInsens := r.ListFiltered(Filter{Subsystem: "INTENT"})
	if len(caseInsens) != 2 {
		t.Errorf("case-insensitive filter broken: want 2, got %d", len(caseInsens))
	}
	limited := r.ListFiltered(Filter{Limit: 2})
	if len(limited) != 2 {
		t.Errorf("limit: want 2, got %d", len(limited))
	}
}

func TestListFiltered_TimeRange(t *testing.T) {
	r := newTestRecorder("", 100)
	now := time.Now()
	r.Record(Event{At: now.Add(-2 * time.Hour), Subsystem: "x", Action: "old"})
	r.Record(Event{At: now.Add(-30 * time.Minute), Subsystem: "x", Action: "recent"})
	r.Record(Event{At: now, Subsystem: "x", Action: "now"})

	since := r.ListFiltered(Filter{Since: now.Add(-1 * time.Hour)})
	if len(since) != 2 {
		t.Errorf("since filter: want 2, got %d", len(since))
	}
	until := r.ListFiltered(Filter{Until: now.Add(-1 * time.Hour)})
	if len(until) != 1 {
		t.Errorf("until filter: want 1, got %d", len(until))
	}
}

func TestRing_OverflowSlides(t *testing.T) {
	r := newTestRecorder("", 3)
	for i := 0; i < 10; i++ {
		r.Record(Event{Subsystem: "x", Resource: "r"})
	}
	list := r.List(0)
	if len(list) != 3 {
		t.Errorf("ring overflow: want 3, got %d", len(list))
	}
}

func TestRecorder_HydrateSkipsMalformedLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	mixed := strings.Join([]string{
		`{"id":"ev-1","actor":"op","subsystem":"intent","action":"apply","at":"2026-01-01T00:00:00Z"}`,
		`not json at all`,
		`{"id":"ev-2","actor":"op","subsystem":"profile","action":"assign","at":"2026-01-01T00:00:01Z"}`,
	}, "\n") + "\n"
	if err := writeFile(path, mixed); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	r := newTestRecorder(path, 100)
	if err := r.Open(); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer r.Close()
	if got := len(r.List(0)); got != 2 {
		t.Errorf("want 2 valid events past garbage line, got %d", got)
	}
}

func TestRecord_HashChain_LinksEvents(t *testing.T) {
	r := newTestRecorder("", 100)
	r.Record(Event{Subsystem: "a"})
	r.Record(Event{Subsystem: "b"})
	r.Record(Event{Subsystem: "c"})
	list := r.List(0)
	if len(list) != 3 {
		t.Fatalf("want 3 events, got %d", len(list))
	}
	// list is newest-first; reverse to chronological for chain check.
	if list[2].PrevHash != "" {
		t.Errorf("first event PrevHash=%q, want empty", list[2].PrevHash)
	}
	if list[2].Hash == "" {
		t.Errorf("first event Hash empty")
	}
	if list[1].PrevHash != list[2].Hash {
		t.Errorf("link broken: list[1].PrevHash=%q vs list[2].Hash=%q",
			list[1].PrevHash, list[2].Hash)
	}
	if list[0].PrevHash != list[1].Hash {
		t.Errorf("link broken: list[0].PrevHash=%q vs list[1].Hash=%q",
			list[0].PrevHash, list[1].Hash)
	}
}

func TestVerifyFile_DetectsTamper(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	r := newTestRecorder(path, 100)
	if err := r.Open(); err != nil {
		t.Fatal(err)
	}
	r.Record(Event{Subsystem: "intent", Action: "apply"})
	r.Record(Event{Subsystem: "profile", Action: "assign"})
	r.Record(Event{Subsystem: "targets", Action: "create"})
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(path, 64<<10, 1<<20); err != nil {
		t.Errorf("clean file should verify: %v", err)
	}

	// Tamper: mutate the middle line.
	b, _ := os.ReadFile(path)
	lines := strings.Split(string(b), "\n")
	lines[1] = strings.Replace(lines[1], "profile", "targets", 1)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyFile(path, 64<<10, 1<<20); err == nil {
		t.Error("tampered file passed verification")
	}
}

func TestRecorder_ChainSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")

	r1 := newTestRecorder(path, 100)
	_ = r1.Open()
	r1.Record(Event{Subsystem: "a"})
	r1.Record(Event{Subsystem: "b"})
	_ = r1.Close()

	r2 := newTestRecorder(path, 100)
	_ = r2.Open()
	r2.Record(Event{Subsystem: "c"})
	_ = r2.Close()

	if err := VerifyFile(path, 64<<10, 1<<20); err != nil {
		t.Errorf("chain across restart: %v", err)
	}
}

func TestSubsystemCounts(t *testing.T) {
	r := newTestRecorder("", 100)
	for i := 0; i < 3; i++ {
		r.Record(Event{Subsystem: "intent"})
	}
	for i := 0; i < 2; i++ {
		r.Record(Event{Subsystem: "profile"})
	}
	got := r.SubsystemCounts(time.Time{})
	if got["intent"] != 3 || got["profile"] != 2 {
		t.Errorf("SubsystemCounts wrong: %+v", got)
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}
