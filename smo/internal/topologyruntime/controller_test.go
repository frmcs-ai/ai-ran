// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package topologyruntime

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

type contextMarker string

type bridgeAdd struct {
	ctx    context.Context
	target o1.Target
}

type recordingBridge struct {
	adds    []bridgeAdd
	removes []string
}

func (b *recordingBridge) AddTarget(ctx context.Context, target o1.Target) {
	b.adds = append(b.adds, bridgeAdd{ctx: ctx, target: target})
}

func (b *recordingBridge) RemoveTarget(name string) {
	b.removes = append(b.removes, name)
}

type recordingCollector struct {
	err      error
	attempts int
	calls    [][]observability.Target
}

func (c *recordingCollector) ReconcileTargets(_ context.Context, desired []observability.Target) error {
	c.attempts++
	if c.err != nil {
		return c.err
	}
	copyOfCall := make([]observability.Target, len(desired))
	for i, target := range desired {
		copyOfCall[i] = cloneObservabilityTarget(target)
	}
	c.calls = append(c.calls, copyOfCall)
	return nil
}

func TestControllerReconcilesFullRuntimeAndUsesProcessContext(t *testing.T) {
	processContext := context.WithValue(context.Background(), contextMarker("owner"), "process")
	requestContext := context.WithValue(context.Background(), contextMarker("owner"), "request")
	registry := targets.New()
	registry.Upsert(targets.Target{Name: "legacy", Role: targets.RoleOther, Addr: "127.0.0.1:830"})
	bridge := &recordingBridge{}
	collector := &recordingCollector{}
	base := []observability.Target{{Name: "smo", Role: "smo", Scope: observability.ScopeEstate, Source: observability.SourceLocal}}
	controller, err := NewController(processContext, registry, bridge, collector, base)
	if err != nil {
		t.Fatal(err)
	}
	// Constructor owns a defensive base copy.
	base[0].Name = "mutated-after-construction"

	document := runtimeTestDocument(t)
	if err := controller.Reconcile(requestContext, document); err != nil {
		t.Fatalf("Reconcile: %v", err)
	}
	if !reflect.DeepEqual(bridge.removes, []string{"legacy"}) {
		t.Fatalf("initial removals=%v", bridge.removes)
	}
	if len(bridge.adds) != 7 {
		t.Fatalf("O1 additions=%d, want 7", len(bridge.adds))
	}
	for _, add := range bridge.adds {
		if got := add.ctx.Value(contextMarker("owner")); got != "process" {
			t.Fatalf("O1 target %s got context owner %v", add.target.Name, got)
		}
	}
	if got := registry.List(); len(got) != 7 {
		t.Fatalf("runtime registry size=%d, want 7", len(got))
	}
	if len(collector.calls) != 1 || len(collector.calls[0]) != 8 {
		t.Fatalf("collector calls=%d first-size=%d, want 1/8", len(collector.calls), len(collector.calls[0]))
	}
	if local, ok := findObservabilityTarget(collector.calls[0], "smo"); !ok || local.Source != observability.SourceLocal {
		t.Fatalf("base local target not preserved: %+v, found=%v", local, ok)
	}

	// An identical revision preserves live status and does not redial O1.
	registry.MarkConnected("cp-1", []string{"netconf-capability"})
	addsBefore := len(bridge.adds)
	removesBefore := len(bridge.removes)
	if err := controller.Reconcile(requestContext, document); err != nil {
		t.Fatal(err)
	}
	if len(bridge.adds) != addsBefore || len(bridge.removes) != removesBefore {
		t.Fatalf("idempotent reconcile changed O1: adds=%d removes=%d", len(bridge.adds), len(bridge.removes))
	}
	connected, _ := registry.Get("cp-1")
	if !connected.Connected || len(connected.Caps) != 1 {
		t.Fatalf("live status was lost: %+v", connected)
	}

	// An observability-only edit updates registry metadata without O1 redial.
	document.Revision++
	cp := findTopologyComponentIndex(t, document, "cp-1")
	document.Components[cp].Observability.SnapshotURL = "http://127.0.0.1:19081/cp-1/observability"
	if err := controller.Reconcile(requestContext, document); err != nil {
		t.Fatal(err)
	}
	if len(bridge.adds) != addsBefore {
		t.Fatalf("observability edit redialed O1: adds=%d, want %d", len(bridge.adds), addsBefore)
	}
	updated, _ := registry.Get("cp-1")
	if updated.SnapshotURL != document.Components[cp].Observability.SnapshotURL || !updated.Connected {
		t.Fatalf("metadata/status projection=%+v", updated)
	}

	// An O1 endpoint edit replaces that one live client using process context.
	document.Revision++
	document.Components[cp].O1.Address = "127.0.0.1:831"
	if err := controller.Reconcile(requestContext, document); err != nil {
		t.Fatal(err)
	}
	if len(bridge.adds) != addsBefore+1 || bridge.adds[len(bridge.adds)-1].target.Name != "cp-1" {
		t.Fatalf("O1 edit additions=%+v", bridge.adds)
	}

	// Drafting every gNB removes every remote runtime component and disconnects
	// O1, while the configured local observability target remains.
	document.Revision++
	for i := range document.GNBs {
		document.GNBs[i].Lifecycle = topology.LifecycleDraft
		document.GNBs[i].DesiredRunState = topology.DesiredStopped
	}
	if err := controller.Reconcile(requestContext, document); err != nil {
		t.Fatal(err)
	}
	if got := registry.List(); len(got) != 0 {
		t.Fatalf("removed topology left runtime targets: %+v", got)
	}
	if len(bridge.removes) != 8 { // one legacy plus seven projected components
		t.Fatalf("disconnect count=%d, want 8: %v", len(bridge.removes), bridge.removes)
	}
	lastCollectorCall := collector.calls[len(collector.calls)-1]
	if len(lastCollectorCall) != 1 || lastCollectorCall[0].Name != "smo" {
		t.Fatalf("local base was not retained after remote removal: %+v", lastCollectorCall)
	}
}

func TestControllerRejectsBaseRemoteNameCollisionBeforeMutation(t *testing.T) {
	registry := targets.New()
	bridge := &recordingBridge{}
	collector := &recordingCollector{}
	controller, err := NewController(context.Background(), registry, bridge, collector, []observability.Target{{
		Name: "cp-1", Role: "smo", Scope: observability.ScopeEstate, Source: observability.SourceLocal,
	}})
	if err != nil {
		t.Fatal(err)
	}
	err = controller.Reconcile(context.Background(), runtimeTestDocument(t))
	if err == nil || !strings.Contains(err.Error(), "duplicate observability target") {
		t.Fatalf("collision error=%v", err)
	}
	if collector.attempts != 0 || len(bridge.adds) != 0 || len(registry.List()) != 0 {
		t.Fatalf("collision partially mutated runtime: attempts=%d adds=%d registry=%d", collector.attempts, len(bridge.adds), len(registry.List()))
	}
}

func TestControllerCollectorFailureLeavesO1RuntimeUntouched(t *testing.T) {
	registry := targets.New()
	registry.Upsert(targets.Target{Name: "existing", Role: targets.RoleODU, Addr: "127.0.0.1:830"})
	bridge := &recordingBridge{}
	collector := &recordingCollector{err: errors.New("token unreadable")}
	controller, err := NewController(context.Background(), registry, bridge, collector, runtimeBaseTargets())
	if err != nil {
		t.Fatal(err)
	}
	if err := controller.Reconcile(context.Background(), runtimeTestDocument(t)); err == nil || !strings.Contains(err.Error(), "token unreadable") {
		t.Fatalf("Reconcile error=%v", err)
	}
	if _, ok := registry.Get("existing"); !ok || len(registry.List()) != 1 {
		t.Fatalf("collector failure changed registry: %+v", registry.List())
	}
	if len(bridge.adds) != 0 || len(bridge.removes) != 0 {
		t.Fatalf("collector failure changed O1: adds=%d removes=%d", len(bridge.adds), len(bridge.removes))
	}
}

func TestControllerRejectsStaleRevision(t *testing.T) {
	collector := &recordingCollector{}
	controller, err := NewController(context.Background(), targets.New(), &recordingBridge{}, collector, runtimeBaseTargets())
	if err != nil {
		t.Fatal(err)
	}
	document := runtimeTestDocument(t)
	if err := controller.Reconcile(context.Background(), document); err != nil {
		t.Fatal(err)
	}
	document.Revision--
	if err := controller.Reconcile(context.Background(), document); !errors.Is(err, ErrStaleRevision) {
		t.Fatalf("stale revision error=%v", err)
	}
	if collector.attempts != 1 {
		t.Fatalf("stale revision reached collector %d times", collector.attempts)
	}
}

func TestNewControllerValidatesBaseTargets(t *testing.T) {
	tests := []struct {
		name string
		base []observability.Target
	}{
		{
			name: "duplicate",
			base: []observability.Target{
				{Name: "smo", Role: "smo", Scope: observability.ScopeEstate, Source: observability.SourceLocal},
				{Name: "smo", Role: "smo", Scope: observability.ScopeEstate, Source: observability.SourceLocal},
			},
		},
		{
			name: "remote source",
			base: []observability.Target{{Name: "remote", Role: "o-du", Scope: observability.ScopeGNB, Source: observability.SourceHTTP, SnapshotURL: "http://127.0.0.1/observability"}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewController(context.Background(), targets.New(), &recordingBridge{}, &recordingCollector{}, test.base); err == nil {
				t.Fatal("invalid base targets accepted")
			}
		})
	}
}

func runtimeBaseTargets() []observability.Target {
	return []observability.Target{{Name: "smo", Role: "smo", Scope: observability.ScopeEstate, Source: observability.SourceLocal}}
}

func findObservabilityTarget(all []observability.Target, name string) (observability.Target, bool) {
	for _, target := range all {
		if target.Name == name {
			return target, true
		}
	}
	return observability.Target{}, false
}

func findTopologyComponentIndex(t *testing.T, document topology.Document, id string) int {
	t.Helper()
	for i := range document.Components {
		if document.Components[i].ID == id {
			return i
		}
	}
	t.Fatalf("component %q not found", id)
	return -1
}
