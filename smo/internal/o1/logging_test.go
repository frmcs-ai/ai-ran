// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingLog struct {
	mu    sync.Mutex
	lines []string
}

func (l *recordingLog) add(level, format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, level+" "+fmt.Sprintf(format, args...))
}
func (l *recordingLog) Debugf(format string, args ...any) { l.add("DEBUG", format, args...) }
func (l *recordingLog) Infof(format string, args ...any)  { l.add("INFO", format, args...) }
func (l *recordingLog) Warnf(format string, args ...any)  { l.add("WARN", format, args...) }
func (l *recordingLog) Errorf(format string, args ...any) { l.add("ERROR", format, args...) }

func TestRPCOperationDoesNotExposePayload(t *testing.T) {
	tests := map[string]string{
		`<get-config><source><running/></source></get-config>`:                    "get-config",
		`<edit-config><config><password>secret</password></config></edit-config>`: "edit-config",
		`<commit/>`: "commit",
		`not-xml`:   "unknown",
	}
	for input, want := range tests {
		if got := rpcOperation(input); got != want {
			t.Errorf("rpcOperation(%q)=%q, want %q", input, got, want)
		}
	}
}

func TestInvalidTargetIsReportedAsError(t *testing.T) {
	log := &recordingLog{}
	manager, err := New(Config{Enable: true, RedialEvery: time.Second, DialTimeout: time.Second}, log)
	if err != nil {
		t.Fatal(err)
	}
	manager.AddTarget(context.Background(), Target{Name: "du-1"})
	log.mu.Lock()
	got := strings.Join(log.lines, "\n")
	log.mu.Unlock()
	if !strings.Contains(got, "ERROR [o1] target rejected") || !strings.Contains(got, `name="du-1"`) || !strings.Contains(got, "missing-required-identity") {
		t.Fatalf("invalid target was not actionable:\n%s", got)
	}
}

func TestReplacingTargetCancelsSupersededReconnectLoop(t *testing.T) {
	log := &recordingLog{}
	manager, err := New(Config{Enable: true, RedialEvery: time.Hour, DialTimeout: 10 * time.Millisecond}, log)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	manager.AddTarget(ctx, Target{Name: "du-1", Addr: "127.0.0.1:1", AuthMode: "password-file"})
	first := manager.Client("du-1")
	manager.AddTarget(ctx, Target{Name: "du-1", Addr: "127.0.0.1:2", AuthMode: "password-file"})
	second := manager.Client("du-1")
	if first == nil || second == nil || first == second {
		t.Fatalf("replacement clients first=%p second=%p", first, second)
	}
	if !first.closed.Load() {
		t.Fatal("superseded client was not closed")
	}
	manager.RemoveTarget("du-1")
	if !second.closed.Load() {
		t.Fatal("removed client was not closed")
	}
}
