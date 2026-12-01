// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package cmstore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *recordingLogger) append(level, format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, level+" "+fmt.Sprintf(format, args...))
}

func (l *recordingLogger) Debugf(format string, args ...any) { l.append("DEBUG", format, args...) }
func (l *recordingLogger) Infof(format string, args ...any)  { l.append("INFO", format, args...) }
func (l *recordingLogger) Warnf(format string, args ...any)  { l.append("WARN", format, args...) }
func (l *recordingLogger) Errorf(format string, args ...any) { l.append("ERROR", format, args...) }

func (l *recordingLogger) text() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func TestReconcileLogsSuccessAndPreservedFailureEvidence(t *testing.T) {
	store := New(t.TempDir())
	log := &recordingLogger{}
	fetcher := &fakeFetcher{bodies: map[string]string{"du-1": "<rpc-reply/>"}}
	reconciler := NewReconciler(store, fetcher, &fakeLister{names: []string{"du-1"}}, log, time.Second, 250*time.Millisecond)

	reconciler.Tick(context.Background())
	fetcher.errs = map[string]error{"du-1": errors.New("connection refused")}
	reconciler.Tick(context.Background())

	got := log.text()
	for _, required := range []string{
		"DEBUG [cmstore] reconcile starting targets=1",
		"DEBUG [cmstore] snapshot refreshed target=du-1",
		"WARN [cmstore] get-config failed target=du-1",
		"timeout=250ms",
		"prior_snapshot_preserved=true",
		"error=connection refused",
	} {
		if !strings.Contains(got, required) {
			t.Fatalf("log missing %q:\n%s", required, got)
		}
	}
}

type concurrentFetcher struct {
	started chan string
	release chan struct{}
}

func (f *concurrentFetcher) FetchCM(ctx context.Context, target string) (string, error) {
	f.started <- target
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-f.release:
		return "<rpc-reply/>", nil
	}
}

func TestReconcileFansOutTargetsConcurrently(t *testing.T) {
	fetcher := &concurrentFetcher{started: make(chan string, 2), release: make(chan struct{})}
	reconciler := NewReconciler(New(t.TempDir()), fetcher, &fakeLister{names: []string{"cu-1", "du-1"}}, &recordingLogger{}, time.Second, time.Second)
	done := make(chan struct{})
	go func() {
		reconciler.Tick(context.Background())
		close(done)
	}()

	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case target := <-fetcher.started:
			seen[target] = true
		case <-time.After(500 * time.Millisecond):
			t.Fatal("second target did not start while first fetch remained blocked")
		}
	}
	close(fetcher.release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("concurrent reconcile did not complete")
	}
}
