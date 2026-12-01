// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package deploymentmanager

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// testInstanceSpec describes one VDU of a test package: id, role, start
// and stop order, whether it stops with the VNF, and extra units.
type testInstanceSpec struct {
	id       string
	role     string
	start    int
	stop     int
	stopWith bool
	extra    []string
}

// writeTestPackage writes a package under root whose VDUs use the
// fixture's startup configuration and whose destinations live under host.
func writeTestPackage(t *testing.T, root, host, vnfdID string, specs ...testInstanceSpec) string {
	t.Helper()
	dir := filepath.Join(root, "packages", vnfdID)
	fixture := PackageFixture{VnfdID: vnfdID, Destinations: host}
	for _, spec := range specs {
		fixture.Vdus = append(fixture.Vdus, PackageFixtureVDU{VduID: spec.id, Role: spec.role, StartOrder: spec.start, StopOrder: spec.stop,
			StopWithVnf: spec.stopWith, ExtraUnits: spec.extra})
	}
	if _, err := WritePackageFixture(dir, fixture); err != nil {
		t.Fatal(err)
	}
	return dir
}

// fakeUnits is an in-memory UnitController.
type fakeUnits struct {
	mu       sync.Mutex
	active   map[string]bool
	startErr map[string]error
	calls    []string
}

func newFakeUnits() *fakeUnits {
	return &fakeUnits{active: map[string]bool{}, startErr: map[string]error{}}
}

func (u *fakeUnits) Start(_ context.Context, unit string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = append(u.calls, "start "+unit)
	if err := u.startErr[unit]; err != nil {
		return err
	}
	u.active[unit] = true
	return nil
}

func (u *fakeUnits) Stop(_ context.Context, unit string) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls = append(u.calls, "stop "+unit)
	u.active[unit] = false
	return nil
}

func (u *fakeUnits) Active(_ context.Context, unit string) (bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.active[unit], nil
}

func (u *fakeUnits) set(unit string, active bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.active[unit] = active
}

func (u *fakeUnits) failStart(unit string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err == nil {
		delete(u.startErr, unit)
		return
	}
	u.startErr[unit] = err
}

// sentNotification is one delivery the fake sender recorded.
type sentNotification struct {
	Callback string
	Body     any
}

// fakeSender records notifications; Test succeeds unless testErr is set.
type fakeSender struct {
	mu      sync.Mutex
	sent    []sentNotification
	testErr error
	tested  []string
}

func (s *fakeSender) Send(_ context.Context, callback string, body any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, sentNotification{Callback: callback, Body: body})
	return nil
}

func (s *fakeSender) Test(_ context.Context, callback string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tested = append(s.tested, callback)
	return s.testErr
}

func (s *fakeSender) deliveries() []sentNotification {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]sentNotification(nil), s.sent...)
}

// testSystemctl creates an executable stand-in so configuration
// validation passes.
func testSystemctl(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "systemctl")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

var errUnitStart = errors.New("unit refused to start")
