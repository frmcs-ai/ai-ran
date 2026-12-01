// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package targets

import (
	"context"
	"reflect"
	"testing"

	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
)

func TestUpsertGetList(t *testing.T) {
	r := New()
	if existed := r.Upsert(Target{Name: "du-1", Role: RoleODU, Addr: "10.0.0.1:830", User: "admin"}); existed {
		t.Fatal("first Upsert reported an existing target")
	}
	if existed := r.Upsert(Target{Name: "cu-1", Role: RoleOCUCP, Addr: "10.0.0.2:830"}); existed {
		t.Fatal("first Upsert reported an existing target")
	}

	list := r.List()
	if len(list) != 2 {
		t.Fatalf("List len = %d, want 2", len(list))
	}
	if list[0].Name != "cu-1" || list[1].Name != "du-1" {
		t.Fatalf("List order = [%s %s], want [cu-1 du-1]", list[0].Name, list[1].Name)
	}

	if existed := r.Upsert(Target{Name: "du-1", Role: RoleODU, Addr: "10.0.0.9:830"}); !existed {
		t.Fatal("replacement Upsert did not report an existing target")
	}
	got, ok := r.Get("du-1")
	if !ok || got.Addr != "10.0.0.9:830" {
		t.Fatalf("Get returned %+v ok=%v", got, ok)
	}
}

func TestRemove(t *testing.T) {
	r := New()
	r.Upsert(Target{Name: "x", Role: RoleODU})
	if !r.Remove("x") {
		t.Fatal("Remove returned false for existing target")
	}
	if r.Remove("x") {
		t.Fatal("Remove returned true for missing target")
	}
	if _, ok := r.Get("x"); ok {
		t.Fatal("removed target remains in registry")
	}
}

func TestMarkConnectedAndDisconnected(t *testing.T) {
	r := New()
	r.Upsert(Target{Name: "du-1", Role: RoleODU})
	r.MarkConnected("du-1", []string{"urn:ietf:params:netconf:base:1.1"})
	got, _ := r.Get("du-1")
	if !got.Connected || got.LastSeenAt.IsZero() || got.LastError != "" {
		t.Fatalf("MarkConnected produced unexpected status: %+v", got)
	}
	if !reflect.DeepEqual(got.Caps, []string{"urn:ietf:params:netconf:base:1.1"}) {
		t.Fatalf("MarkConnected capabilities = %v", got.Caps)
	}

	r.MarkDisconnected("du-1", "ssh: dial timeout")
	got, _ = r.Get("du-1")
	if got.Connected || got.LastError != "ssh: dial timeout" {
		t.Fatalf("MarkDisconnected produced unexpected status: %+v", got)
	}
}

func TestRegistryDetachesMutableSlices(t *testing.T) {
	r := New()
	input := Target{
		Name:   "du-1",
		GNBIDs: []string{"12347"},
		Caps:   []string{"base:1.1"},
	}
	r.Upsert(input)
	input.GNBIDs[0] = "mutated-input"
	input.Caps[0] = "mutated-input"

	got, ok := r.Get("du-1")
	if !ok {
		t.Fatal("Get returned missing target")
	}
	assertSlicesUnchanged(t, got, "after caller mutated Upsert input")

	got.GNBIDs[0] = "mutated-get"
	got.Caps[0] = "mutated-get"
	listed := r.List()
	listed[0].GNBIDs[0] = "mutated-list"
	listed[0].Caps[0] = "mutated-list"

	again, _ := r.Get("du-1")
	assertSlicesUnchanged(t, again, "after caller mutated Get/List results")
}

func TestMarkConnectedCopiesCapabilities(t *testing.T) {
	r := New()
	r.Upsert(Target{Name: "du-1", Role: RoleODU})
	caps := []string{"base:1.1"}
	r.MarkConnected("du-1", caps)
	caps[0] = "mutated"

	got, _ := r.Get("du-1")
	if !reflect.DeepEqual(got.Caps, []string{"base:1.1"}) {
		t.Fatalf("MarkConnected retained caller-owned capabilities: %v", got.Caps)
	}
}

func TestTopologyRuntimeBridgeLifecycle(t *testing.T) {
	ctx := context.Background()
	r := New()
	r.Upsert(Target{
		Name:          "du-1",
		Addr:          "10.0.0.1:830",
		User:          "netconf",
		AuthMode:      "password-file",
		CredentialRef: "/run/secrets/du.password",
		HostKey:       "ssh-ed25519 AAAA",
	})
	bridge := &recordingBridge{}

	updated := Target{
		Name:          "du-1",
		Addr:          "10.0.0.2:830",
		User:          "netconf",
		AuthMode:      "private-key-file",
		CredentialRef: "/run/secrets/du.key",
		HostKey:       "ssh-ed25519 BBBB",
	}
	if existed := r.UpsertAndDial(ctx, bridge, updated); !existed {
		t.Fatal("UpsertAndDial did not report replacement")
	}
	if got := bridge.added[len(bridge.added)-1]; got.Addr != updated.Addr || got.AuthMode != updated.AuthMode || got.CredentialRef != updated.CredentialRef {
		t.Fatalf("UpsertAndDial projected wrong O1 target: %+v", got)
	}

	if !r.RemoveAndDisconnect(bridge, "du-1") {
		t.Fatal("RemoveAndDisconnect returned false for existing target")
	}
	if _, ok := r.Get("du-1"); ok {
		t.Fatal("RemoveAndDisconnect left target in registry")
	}
	if !reflect.DeepEqual(bridge.removed, []string{"du-1"}) {
		t.Fatalf("bridge removals = %v, want topology removal", bridge.removed)
	}
}

func assertSlicesUnchanged(t *testing.T, got Target, stage string) {
	t.Helper()
	if !reflect.DeepEqual(got.GNBIDs, []string{"12347"}) || !reflect.DeepEqual(got.Caps, []string{"base:1.1"}) {
		t.Fatalf("%s: registry slices changed: %+v", stage, got)
	}
}

type recordingBridge struct {
	added   []o1.Target
	removed []string
}

func (b *recordingBridge) AddTarget(_ context.Context, target o1.Target) {
	b.added = append(b.added, target)
}

func (b *recordingBridge) RemoveTarget(name string) {
	b.removed = append(b.removed, name)
}
