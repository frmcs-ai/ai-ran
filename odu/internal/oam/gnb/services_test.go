// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestServicesManager_Status(t *testing.T) {
	specs := []ServiceSpec{
		{Name: "raptor2", Description: "Raptor2 gNB"},
		{Name: "timesync", Description: "Time Sync"},
	}
	stub := func(ctx context.Context, args ...string) (string, string, int, error) {
		// args == ["is-active", "<name>"]
		switch args[1] {
		case "raptor2":
			return "active\n", "", 0, nil
		case "timesync":
			return "inactive\n", "", 3, nil
		}
		return "", "", 4, errors.New("unknown")
	}
	m := NewServicesManager(specs, stub, time.Second)
	all := m.All()
	if len(all) != 2 {
		t.Fatalf("len(all) = %d, want 2", len(all))
	}
	if all[0].Status != "active" || all[1].Status != "inactive" {
		t.Errorf("statuses %+v", all)
	}
}

func TestServicesManager_RestartUnknown(t *testing.T) {
	m := NewServicesManager(
		[]ServiceSpec{{Name: "raptor2"}},
		func(ctx context.Context, args ...string) (string, string, int, error) {
			t.Fatal("runner should not be called for unknown service")
			return "", "", 0, nil
		}, time.Second)
	ok, msg := m.Restart("nginx")
	if ok {
		t.Errorf("Restart(nginx) expected ok=false")
	}
	if msg == "" {
		t.Errorf("expected diagnostic message")
	}
}

func TestServicesManager_RestartOK(t *testing.T) {
	called := false
	stub := func(ctx context.Context, args ...string) (string, string, int, error) {
		called = true
		if args[0] != "restart" || args[1] != "raptor2" {
			t.Errorf("unexpected runner args %v", args)
		}
		return "", "", 0, nil
	}
	m := NewServicesManager([]ServiceSpec{{Name: "raptor2"}}, stub, time.Second)
	ok, _ := m.Restart("raptor2")
	if !ok || !called {
		t.Errorf("restart did not fire / not ok (called=%v)", called)
	}
}

func TestServicesManager_StopFails(t *testing.T) {
	stub := func(ctx context.Context, args ...string) (string, string, int, error) {
		return "", "permission denied\n", 1, nil
	}
	m := NewServicesManager([]ServiceSpec{{Name: "raptor2"}}, stub, time.Second)
	ok, msg := m.Stop("raptor2")
	if ok {
		t.Error("expected ok=false on stderr-bearing stop failure")
	}
	if msg != "permission denied" {
		t.Errorf("msg = %q, want 'permission denied'", msg)
	}
}
