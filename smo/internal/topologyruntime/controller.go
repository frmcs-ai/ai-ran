// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package topologyruntime adapts the canonical desired topology into the two
// runtime projections used by O1 and unified observability. It owns no desired
// state and performs no identity, endpoint, or relationship inference.
package topologyruntime

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"

	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
)

var ErrStaleRevision = errors.New("topologyruntime: stale topology revision")

// ObservabilityReconciler is the collector's atomic full-target update.
type ObservabilityReconciler interface {
	ReconcileTargets(ctx context.Context, desired []observability.Target) error
}

// Controller serializes topology revisions into live O1 and observability
// state. processContext must be the application lifecycle context, never an
// HTTP request context: O1 clients created during reconciliation outlive the
// request that submitted the topology mutation.
type Controller struct {
	mu sync.Mutex

	processContext context.Context
	registry       *targets.Registry
	bridge         targets.O1Bridge
	collector      ObservabilityReconciler
	baseLocal      []observability.Target

	hasRevision  bool
	lastRevision uint64
}

// NewController validates and defensively copies the configured local
// observability targets. Remote CU/DU/RIC targets are supplied only by Project.
func NewController(
	processContext context.Context,
	registry *targets.Registry,
	bridge targets.O1Bridge,
	collector ObservabilityReconciler,
	baseLocal []observability.Target,
) (*Controller, error) {
	if processContext == nil {
		return nil, errors.New("topologyruntime: process context is required")
	}
	if registry == nil {
		return nil, errors.New("topologyruntime: targets registry is required")
	}
	if bridge == nil {
		return nil, errors.New("topologyruntime: O1 bridge is required")
	}
	if collector == nil {
		return nil, errors.New("topologyruntime: observability reconciler is required")
	}

	base := make([]observability.Target, len(baseLocal))
	seen := make(map[string]struct{}, len(baseLocal))
	for i, target := range baseLocal {
		if target.Source != observability.SourceLocal {
			return nil, fmt.Errorf("topologyruntime: base target %q must use source %q", target.Name, observability.SourceLocal)
		}
		if err := observability.ValidateTarget(target); err != nil {
			return nil, fmt.Errorf("topologyruntime: base target %q: %w", target.Name, err)
		}
		if _, exists := seen[target.Name]; exists {
			return nil, fmt.Errorf("topologyruntime: duplicate base observability target %q", target.Name)
		}
		seen[target.Name] = struct{}{}
		base[i] = cloneObservabilityTarget(target)
	}
	sort.Slice(base, func(i, j int) bool { return base[i].Name < base[j].Name })

	return &Controller{
		processContext: processContext,
		registry:       registry,
		bridge:         bridge,
		collector:      collector,
		baseLocal:      base,
	}, nil
}

// Reconcile projects one complete canonical document. Collector validation,
// credential loading, and its atomic target replacement happen before any O1
// registry change, so a collector rejection cannot partially change O1 state.
func (c *Controller) Reconcile(ctx context.Context, document topology.Document) error {
	if ctx == nil {
		return errors.New("topologyruntime: reconcile context is required")
	}
	projection, err := Project(document)
	if err != nil {
		return err
	}
	observabilityTargets, err := mergeObservabilityTargets(c.baseLocal, projection.ObservabilityTargets)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("topologyruntime: reconcile canceled: %w", err)
	}
	if err := c.processContext.Err(); err != nil {
		return fmt.Errorf("topologyruntime: process context stopped: %w", err)
	}
	if c.hasRevision && projection.Revision < c.lastRevision {
		return fmt.Errorf("%w: got %d, last applied %d", ErrStaleRevision, projection.Revision, c.lastRevision)
	}
	if err := c.collector.ReconcileTargets(ctx, observabilityTargets); err != nil {
		return fmt.Errorf("topologyruntime: reconcile observability: %w", err)
	}

	desiredByName := make(map[string]targets.Target, len(projection.O1Targets))
	for _, target := range projection.O1Targets {
		desiredByName[target.Name] = cloneRuntimeTarget(target)
	}
	for _, current := range c.registry.List() {
		if _, keep := desiredByName[current.Name]; !keep {
			c.registry.RemoveAndDisconnect(c.bridge, current.Name)
		}
	}
	for _, desired := range projection.O1Targets {
		current, exists := c.registry.Get(desired.Name)
		switch {
		case !exists:
			c.registry.UpsertAndDial(c.processContext, c.bridge, cloneRuntimeTarget(desired))
		case !sameO1Configuration(current, desired):
			c.registry.UpsertAndDial(c.processContext, c.bridge, cloneRuntimeTarget(desired))
		case !sameTargetConfiguration(current, desired):
			updated := cloneRuntimeTarget(desired)
			updated.Connected = current.Connected
			updated.Caps = append([]string(nil), current.Caps...)
			updated.LastSeenAt = current.LastSeenAt
			updated.LastError = current.LastError
			c.registry.Upsert(updated)
		}
	}
	c.hasRevision = true
	c.lastRevision = projection.Revision
	return nil
}

func mergeObservabilityTargets(base, remote []observability.Target) ([]observability.Target, error) {
	merged := make([]observability.Target, 0, len(base)+len(remote))
	seen := make(map[string]struct{}, len(base)+len(remote))
	for _, collection := range [][]observability.Target{base, remote} {
		for _, target := range collection {
			if _, exists := seen[target.Name]; exists {
				return nil, fmt.Errorf("topologyruntime: duplicate observability target name %q", target.Name)
			}
			seen[target.Name] = struct{}{}
			merged = append(merged, cloneObservabilityTarget(target))
		}
	}
	sort.Slice(merged, func(i, j int) bool { return merged[i].Name < merged[j].Name })
	return merged, nil
}

func sameO1Configuration(left, right targets.Target) bool {
	return left.Name == right.Name &&
		left.Addr == right.Addr &&
		left.User == right.User &&
		left.AuthMode == right.AuthMode &&
		left.CredentialRef == right.CredentialRef &&
		left.HostKey == right.HostKey
}

func sameTargetConfiguration(left, right targets.Target) bool {
	return sameO1Configuration(left, right) &&
		left.Role == right.Role &&
		left.Scope == right.Scope &&
		slices.Equal(left.GNBIDs, right.GNBIDs) &&
		left.SnapshotURL == right.SnapshotURL &&
		left.EffectiveConfigURL == right.EffectiveConfigURL &&
		left.OperatorURL == right.OperatorURL &&
		left.BearerTokenFile == right.BearerTokenFile
}

func cloneRuntimeTarget(target targets.Target) targets.Target {
	target.GNBIDs = append([]string(nil), target.GNBIDs...)
	target.Caps = append([]string(nil), target.Caps...)
	return target
}

func cloneObservabilityTarget(target observability.Target) observability.Target {
	target.GNBIDs = append([]string(nil), target.GNBIDs...)
	return target
}
