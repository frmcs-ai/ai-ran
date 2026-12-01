// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cmstore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeFetcher struct {
	bodies map[string]string
	errs   map[string]error
}

func (f *fakeFetcher) FetchCM(_ context.Context, target string) (string, error) {
	if err := f.errs[target]; err != nil {
		return "", err
	}
	return f.bodies[target], nil
}

type fakeLister struct{ names []string }

func (l *fakeLister) TargetNames() []string { return l.names }

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Debugf(string, ...any) {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

func TestPutGetList(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	now := time.Date(2026, 6, 4, 17, 0, 0, 0, time.UTC)

	meta, err := s.Put("odu1", "<rpc-reply><data><foo/></data></rpc-reply>", now, "")
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if meta.Target != "odu1" || meta.Size == 0 || meta.SHA256 == "" {
		t.Fatalf("meta zero/empty: %+v", meta)
	}

	got, ok := s.Get("odu1")
	if !ok {
		t.Fatal("Get missed just-written snapshot")
	}
	if !strings.Contains(got.Body, "<foo/>") {
		t.Errorf("body lost: %s", got.Body)
	}

	_, _ = s.Put("ocu1", "<rpc-reply/>", now, "")
	list := s.List()
	if len(list) != 2 || list[0].Target != "ocu1" || list[1].Target != "odu1" {
		t.Errorf("List wrong: %+v", list)
	}
}

func TestReconcileTickPreservesPreviousBodyOnError(t *testing.T) {
	s := New(t.TempDir())
	fetcher := &fakeFetcher{
		bodies: map[string]string{"odu1": "<rpc-reply><data><cell/></data></rpc-reply>"},
	}
	r := NewReconciler(s, fetcher, &fakeLister{names: []string{"odu1"}}, discardLog{}, time.Second, time.Second)

	// First tick: succeeds.
	r.Tick(context.Background())
	snap, _ := s.Get("odu1")
	if !strings.Contains(snap.Body, "<cell/>") {
		t.Fatalf("first body wrong: %s", snap.Body)
	}
	if snap.LastError != "" {
		t.Errorf("unexpected LastError: %q", snap.LastError)
	}

	// Second tick: fetch errors but the body must survive, with
	// LastError populated so the dashboard can render the warning.
	fetcher.errs = map[string]error{"odu1": errors.New("connection refused")}
	r.Tick(context.Background())
	snap2, _ := s.Get("odu1")
	if !strings.Contains(snap2.Body, "<cell/>") {
		t.Errorf("body wiped on error: %s", snap2.Body)
	}
	if !strings.Contains(snap2.LastError, "connection refused") {
		t.Errorf("LastError not set: %q", snap2.LastError)
	}
}

func TestDelete(t *testing.T) {
	s := New(t.TempDir())
	_, _ = s.Put("odu1", "<rpc-reply/>", time.Now(), "")
	if _, ok := s.Get("odu1"); !ok {
		t.Fatal("setup: Put then Get missed")
	}
	if err := s.Delete("odu1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := s.Get("odu1"); ok {
		t.Error("Get returned ok after Delete")
	}
}

func TestStoreRejectsInvalidTargetPaths(t *testing.T) {
	root := t.TempDir()
	storeDir := filepath.Join(root, "cm")
	s := New(storeDir)
	outsideDir := filepath.Join(root, "outside")
	if err := os.MkdirAll(outsideDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(outsideDir, "keep")
	if err := os.WriteFile(sentinel, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	invalid := []string{
		"", ".", "..", "../outside", "du/../outside", `..\outside`,
		filepath.Join(root, "absolute"), "bad target",
	}
	for _, target := range invalid {
		t.Run(fmt.Sprintf("target_%q", target), func(t *testing.T) {
			if _, err := s.Put(target, "<rpc-reply/>", time.Now(), ""); err == nil {
				t.Fatalf("Put(%q) unexpectedly succeeded", target)
			}
			if _, ok := s.Get(target); ok {
				t.Fatalf("Get(%q) unexpectedly found a snapshot", target)
			}
			if err := s.Delete(target); err == nil {
				t.Fatalf("Delete(%q) unexpectedly succeeded", target)
			}
		})
	}
	if body, err := os.ReadFile(sentinel); err != nil || string(body) != "keep" {
		t.Fatalf("outside sentinel changed: body=%q err=%v", body, err)
	}
}

func TestListIgnoresInvalidOnDiskDirectory(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.Put("du-1", "<rpc-reply/>", time.Now(), ""); err != nil {
		t.Fatal(err)
	}
	invalidDir := filepath.Join(dir, "invalid target")
	if err := os.MkdirAll(invalidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invalidDir, "meta.json"), []byte(`{"target":"invalid target"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invalidDir, "running.xml"), []byte("<rpc-reply/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	mismatchDir := filepath.Join(dir, "mismatch")
	if err := os.MkdirAll(mismatchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatchDir, "meta.json"), []byte(`{"target":"another-valid-id"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatchDir, "running.xml"), []byte("<rpc-reply/>"), 0o600); err != nil {
		t.Fatal(err)
	}

	got := s.List()
	if len(got) != 1 || got[0].Target != "du-1" {
		t.Fatalf("List() = %+v, want only du-1", got)
	}
	if _, ok := s.Get("mismatch"); ok {
		t.Fatal("Get accepted metadata whose target does not match its directory")
	}
}

// TestPutSHAChanges sanity-checks that hashes differ across bodies
// so the dashboard's drift indicator actually changes.
func TestPutSHAChanges(t *testing.T) {
	s := New(t.TempDir())
	m1, _ := s.Put("t", "<a/>", time.Now(), "")
	m2, _ := s.Put("t", "<b/>", time.Now(), "")
	if m1.SHA256 == m2.SHA256 {
		t.Errorf("hash didn't change for different body: %s", m1.SHA256)
	}
}

// Compile-time check the Logger / Lister / Fetcher fakes still
// satisfy the interfaces. Trip-wire for future shape changes.
var (
	_ Logger  = discardLog{}
	_ Lister  = (*fakeLister)(nil)
	_ Fetcher = (*fakeFetcher)(nil)
	_         = fmt.Sprintf
)
