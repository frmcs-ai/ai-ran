// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux

package l1host

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

type recLogger struct {
	mu    sync.Mutex
	lines []string
}

func (r *recLogger) add(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, strings.TrimSpace(sprintf(format, args...)))
}
func (r *recLogger) Infof(f string, a ...any)  { r.add(f, a...) }
func (r *recLogger) Warnf(f string, a ...any)  { r.add(f, a...) }
func (r *recLogger) Errorf(f string, a ...any) { r.add(f, a...) }
func (r *recLogger) Debugf(f string, a ...any) { r.add(f, a...) }
func (r *recLogger) With(kv ...any) logpkg.Logger {
	return r
}
func (r *recLogger) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines...)
}
func (r *recLogger) contains(s string) bool {
	for _, l := range r.snapshot() {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

func testConfig(t *testing.T, script string) Config {
	t.Helper()
	dir := t.TempDir()
	return Config{
		Executable:      "/bin/sh",
		Args:            []string{"-c", script},
		WorkingDir:      dir,
		Environment:     map[string]string{"L1HOST_TEST": "1"},
		RestartDelay:    20 * time.Millisecond,
		RestartLimit:    3,
		RestartInterval: 2 * time.Second,
		StopTimeout:     2 * time.Second,
		LogLineMaxBytes: 4096,
	}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestRelaysOutputStripsANSIAndStopsOnSIGTERM(t *testing.T) {
	lg := &recLogger{}
	sup, err := New(testConfig(t, `printf '\033[0m[PNF] hello %s\n' "$L1HOST_TEST"; printf 'err line\n' >&2; trap 'exit 0' TERM; while :; do sleep 0.05; done`), lg)
	if err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "relayed stdout", func() bool { return lg.contains("[l1] [PNF] hello 1") })
	waitFor(t, "relayed stderr", func() bool { return lg.contains("[l1] err line") })
	st := sup.State()
	if !st.Running || st.PID == 0 || st.Starts != 1 || st.Restarts != 0 {
		t.Fatalf("state after start = %+v", st)
	}
	started := time.Now()
	sup.Stop()
	if d := time.Since(started); d > time.Second {
		t.Fatalf("stop took %s; the child handles SIGTERM", d)
	}
	st = sup.State()
	if st.Running || st.Failed || st.LastExit != "exit status 0" {
		t.Fatalf("state after stop = %+v", st)
	}
	for _, l := range lg.snapshot() {
		if strings.Contains(l, "\x1b[") {
			t.Fatalf("ANSI sequence leaked into the log: %q", l)
		}
	}
}

func TestRestartsThenReachesLimit(t *testing.T) {
	lg := &recLogger{}
	sup, err := New(testConfig(t, `exit 11`), lg)
	if err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "failed state", func() bool { return sup.State().Failed })
	st := sup.State()
	if st.Starts != 3 || st.Restarts != 2 || st.Running || st.LastExit != "exit status 11" {
		t.Fatalf("state at limit = %+v", st)
	}
	if !lg.contains("restart limit 3 within 2s reached after 2 restarts") {
		t.Fatalf("limit not logged: %v", lg.snapshot())
	}
	sup.Stop()
}

func TestKillsAfterStopTimeout(t *testing.T) {
	lg := &recLogger{}
	// SIG_IGN survives exec, so the sleeping process itself ignores SIGTERM.
	cfg := testConfig(t, `trap '' TERM; echo IGNORING-TERM; exec sleep 30`)
	cfg.StopTimeout = 200 * time.Millisecond
	sup, err := New(cfg, lg)
	if err != nil {
		t.Fatal(err)
	}
	if err := sup.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Stop only once the shell has installed the ignore, or SIGTERM lands first.
	waitFor(t, "child ignoring TERM", func() bool { return lg.contains("[l1] IGNORING-TERM") })
	sup.Stop()
	st := sup.State()
	if st.Running || st.LastExit != "signal: killed" {
		t.Fatalf("state after forced stop = %+v", st)
	}
	if !lg.contains("did not exit within 200ms of SIGTERM; killing") {
		t.Fatalf("kill not logged: %v", lg.snapshot())
	}
}

func TestNewRejectsMissingExecutableAndDirectory(t *testing.T) {
	cfg := testConfig(t, "true")
	cfg.Executable = "/nonexistent/nr-softmodem"
	if _, err := New(cfg, &recLogger{}); err == nil || !strings.Contains(err.Error(), "executable") {
		t.Fatalf("missing executable accepted: %v", err)
	}
	cfg = testConfig(t, "true")
	cfg.WorkingDir = "/nonexistent/dir"
	if _, err := New(cfg, &recLogger{}); err == nil || !strings.Contains(err.Error(), "working_dir") {
		t.Fatalf("missing working directory accepted: %v", err)
	}
	cfg = testConfig(t, "true")
	cfg.Executable = os.TempDir()
	if _, err := New(cfg, &recLogger{}); err == nil {
		t.Fatal("directory accepted as executable")
	}
	cfg = testConfig(t, "true")
	cfg.RestartLimit = 0
	if _, err := New(cfg, &recLogger{}); err == nil {
		t.Fatal("zero restart limit accepted")
	}
}
