// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package intent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeApplier struct {
	last   atomic.Value // string
	fail   atomic.Value // error
	pushes atomic.Int32
}

func (a *fakeApplier) EditCommit(_ context.Context, _, payload string) error {
	a.pushes.Add(1)
	a.last.Store(payload)
	if v := a.fail.Load(); v != nil {
		if err, _ := v.(error); err != nil {
			return err
		}
	}
	return nil
}

type fakeLister struct{ names []string }

func (l *fakeLister) TargetNames() []string { return l.names }

type discardLog struct{}

func (discardLog) Infof(string, ...any)  {}
func (discardLog) Warnf(string, ...any)  {}
func (discardLog) Errorf(string, ...any) {}

func TestPutGetList(t *testing.T) {
	s := New(t.TempDir())
	body := `{"k":"v"}`
	meta, err := s.Put("odu1", body)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if meta.SHA256 == "" || meta.Size == 0 {
		t.Errorf("meta zero: %+v", meta)
	}
	got, ok := s.Get("odu1")
	if !ok || got.Body != body {
		t.Errorf("Get returned %+v ok=%v", got, ok)
	}
	if l := s.List(); len(l) != 1 || l[0].Target != "odu1" {
		t.Errorf("List wrong: %+v", l)
	}
}

func TestPutRejectsInvalidJSON(t *testing.T) {
	s := New(t.TempDir())
	if _, err := s.Put("t", "not json"); err == nil {
		t.Error("expected invalid-JSON error")
	}
}

func TestReconcileSkipsWhenAlreadyApplied(t *testing.T) {
	s := New(t.TempDir())
	a := &fakeApplier{}
	r := NewReconciler(s, a, &fakeLister{names: []string{"odu1"}}, discardLog{}, time.Second, time.Second)

	_, _ = s.Put("odu1", `{"a":1}`)
	// First tick → push, succeed, mark applied.
	r.Tick(context.Background())
	if a.pushes.Load() != 1 {
		t.Fatalf("first tick pushes=%d, want 1", a.pushes.Load())
	}
	// Second tick → no drift, skip.
	r.Tick(context.Background())
	if a.pushes.Load() != 1 {
		t.Errorf("second tick re-pushed: pushes=%d", a.pushes.Load())
	}
	// Edit intent → drift → push.
	_, _ = s.Put("odu1", `{"a":2}`)
	r.Tick(context.Background())
	if a.pushes.Load() != 2 {
		t.Errorf("after edit pushes=%d, want 2", a.pushes.Load())
	}
}

func TestReconcileRecordsFailure(t *testing.T) {
	s := New(t.TempDir())
	a := &fakeApplier{}
	a.fail.Store(errors.New("netconf: edit-config failed"))
	r := NewReconciler(s, a, &fakeLister{names: []string{"odu1"}}, discardLog{}, time.Second, time.Second)

	_, _ = s.Put("odu1", `{}`)
	r.Tick(context.Background())
	got, _ := s.Get("odu1")
	if got.LastApplyOK {
		t.Error("LastApplyOK should be false after failed push")
	}
	if !strings.Contains(got.LastError, "edit-config failed") {
		t.Errorf("LastError missing: %q", got.LastError)
	}
}

func TestApplyOneForcesPushEvenIfApplied(t *testing.T) {
	s := New(t.TempDir())
	a := &fakeApplier{}
	r := NewReconciler(s, a, &fakeLister{names: []string{"odu1"}}, discardLog{}, time.Second, time.Second)
	_, _ = s.Put("odu1", `{}`)
	r.Tick(context.Background())
	// Now hash matches AppliedSHA256, but ApplyOne pushes anyway.
	if err := r.ApplyOne(context.Background(), "odu1"); err != nil {
		t.Fatal(err)
	}
	if a.pushes.Load() != 2 {
		t.Errorf("ApplyOne didn't force-push: pushes=%d", a.pushes.Load())
	}
}

func TestDelete(t *testing.T) {
	s := New(t.TempDir())
	_, _ = s.Put("t", `{}`)
	if err := s.Delete("t"); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Get("t"); ok {
		t.Error("Get returned ok after Delete")
	}
}

func TestStoreRejectsInvalidTargetPaths(t *testing.T) {
	root := t.TempDir()
	storeDir := filepath.Join(root, "intent")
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
			if _, err := s.Put(target, `{}`); err == nil {
				t.Fatalf("Put(%q) unexpectedly succeeded", target)
			}
			if _, ok := s.Get(target); ok {
				t.Fatalf("Get(%q) unexpectedly found an intent", target)
			}
			if err := s.MarkApplied(target, "sha", time.Now()); err == nil {
				t.Fatalf("MarkApplied(%q) unexpectedly succeeded", target)
			}
			if err := s.MarkFailed(target, time.Now(), "cause"); err == nil {
				t.Fatalf("MarkFailed(%q) unexpectedly succeeded", target)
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
	if _, err := s.Put("du-1", `{}`); err != nil {
		t.Fatal(err)
	}
	invalidDir := filepath.Join(dir, "invalid target")
	if err := os.MkdirAll(invalidDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invalidDir, "meta.json"), []byte(`{"target":"invalid target"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(invalidDir, "desired.json"), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	mismatchDir := filepath.Join(dir, "mismatch")
	if err := os.MkdirAll(mismatchDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatchDir, "meta.json"), []byte(`{"target":"another-valid-id"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(mismatchDir, "desired.json"), []byte(`{}`), 0o600); err != nil {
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

func TestApplyOneRejectsInvalidTarget(t *testing.T) {
	s := New(t.TempDir())
	r := NewReconciler(s, &fakeApplier{}, &fakeLister{}, discardLog{}, time.Second, time.Second)
	if err := r.ApplyOne(context.Background(), "../outside"); err == nil {
		t.Fatal("ApplyOne accepted a traversal target")
	}
}

// Compile-time interface checks.
var (
	_ Applier = (*fakeApplier)(nil)
	_ Lister  = (*fakeLister)(nil)
	_ Logger  = discardLog{}
	_         = time.Duration(0)
)
