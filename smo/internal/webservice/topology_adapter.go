// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topologyruntime"
)

// TopologyRuntime is the revisioned runtime convergence boundary.
type TopologyRuntime interface {
	Reconcile(context.Context, topology.Document) error
}

// TopologyCacheCleaner removes non-authoritative observations after an
// exclusive component leaves active topology.
type TopologyCacheCleaner interface {
	Delete(string) error
}

// TopologyConvergenceStatus reports whether the durable desired revision has
// reached every process-local runtime projection. It never changes desired
// topology and is safe to render in read-only operations views.
type TopologyConvergenceStatus struct {
	DesiredRevision   uint64
	ConvergedRevision uint64
	Pending           bool
	LastAttemptAt     time.Time
	LastError         string
}

// TopologyConvergenceDep is an optional read-only extension to TopologyDep.
type TopologyConvergenceDep interface {
	ConvergenceStatus() TopologyConvergenceStatus
}

// TopologyConvergencePendingError means desired state was durably committed,
// but one or more runtime projections rejected that revision. Callers must not
// present the durable commit as rolled back; the configured retry loop will
// continue convergence.
type TopologyConvergencePendingError struct {
	Revision uint64
	Err      error
}

func (e *TopologyConvergencePendingError) Error() string {
	return fmt.Sprintf("topology revision %d is durable but runtime convergence is pending: %v", e.Revision, e.Err)
}

func (e *TopologyConvergencePendingError) Unwrap() error { return e.Err }

// TopologyAdapter commits canonical state first, then converges projections.
// A convergence error never rolls the durable desired revision back.
type TopologyAdapter struct {
	Store          *topology.Store
	Runtime        TopologyRuntime
	ProcessContext context.Context
	Timeout        time.Duration
	CMCache        TopologyCacheCleaner

	operationMu   sync.Mutex
	statusMu      sync.RWMutex
	status        TopologyConvergenceStatus
	lastConverged topology.Document
}

func (a *TopologyAdapter) Snapshot() topology.Document {
	if a.Store == nil {
		return topology.EmptyDocument()
	}
	return a.Store.Snapshot()
}

func (a *TopologyAdapter) ApplyGNB(expected uint64, gnb topology.GNB, components []topology.Component) (topology.Document, error) {
	a.operationMu.Lock()
	defer a.operationMu.Unlock()
	if a.Store == nil {
		return topology.Document{}, errors.New("topology store is not configured")
	}
	before := a.Store.Snapshot()
	document, err := a.Store.ApplyGNB(expected, gnb, components)
	if err != nil {
		return topology.Document{}, err
	}
	if err := a.reconcileAndRecord(document); err != nil {
		return document, &TopologyConvergencePendingError{Revision: document.Revision, Err: err}
	}
	a.cleanRemovedCM(before, document)
	return document, nil
}

func (a *TopologyAdapter) DeleteGNB(expected uint64, id string) (topology.Document, error) {
	a.operationMu.Lock()
	defer a.operationMu.Unlock()
	if a.Store == nil {
		return topology.Document{}, errors.New("topology store is not configured")
	}
	before := a.Store.Snapshot()
	document, err := a.Store.DeleteGNB(expected, id)
	if err != nil {
		return topology.Document{}, err
	}
	if err := a.reconcileAndRecord(document); err != nil {
		return document, &TopologyConvergencePendingError{Revision: document.Revision, Err: err}
	}
	a.cleanRemovedCM(before, document)
	return document, nil
}

func (a *TopologyAdapter) ReconcileCurrent() error {
	a.operationMu.Lock()
	defer a.operationMu.Unlock()
	if a.Store == nil {
		return errors.New("topology store is not configured")
	}
	document := a.Store.Snapshot()
	a.statusMu.RLock()
	previous := a.lastConverged
	a.statusMu.RUnlock()
	if err := a.reconcileAndRecord(document); err != nil {
		return err
	}
	a.cleanRemovedCM(previous, document)
	return nil
}

func (a *TopologyAdapter) ConvergenceStatus() TopologyConvergenceStatus {
	if a == nil {
		return TopologyConvergenceStatus{}
	}
	a.statusMu.RLock()
	defer a.statusMu.RUnlock()
	return a.status
}

func (a *TopologyAdapter) reconcileAndRecord(document topology.Document) error {
	err := a.reconcile(document)
	a.statusMu.Lock()
	a.status.DesiredRevision = document.Revision
	a.status.LastAttemptAt = time.Now().UTC()
	if err != nil {
		a.status.Pending = true
		a.status.LastError = err.Error()
		a.statusMu.Unlock()
		return err
	}
	a.status.Pending = false
	a.status.ConvergedRevision = document.Revision
	a.status.LastError = ""
	a.lastConverged = document
	a.statusMu.Unlock()
	return nil
}

func (a *TopologyAdapter) reconcile(document topology.Document) error {
	active := false
	for _, gnb := range document.GNBs {
		if gnb.Lifecycle == topology.LifecycleActive {
			active = true
			break
		}
	}
	if a.Runtime == nil {
		if active {
			return errors.New("active topology requires O1 and observability runtime")
		}
		return nil
	}
	ctx := a.ProcessContext
	if ctx == nil {
		return errors.New("topology process context is not configured")
	}
	if a.Timeout <= 0 {
		return errors.New("topology reconcile timeout is not configured")
	}
	reconcileCtx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	return a.Runtime.Reconcile(reconcileCtx, document)
}

func (a *TopologyAdapter) cleanRemovedCM(before, after topology.Document) {
	if a.CMCache == nil {
		return
	}
	oldProjection, oldErr := topologyruntime.Project(before)
	newProjection, newErr := topologyruntime.Project(after)
	if oldErr != nil || newErr != nil {
		return
	}
	keep := make(map[string]struct{}, len(newProjection.O1Targets))
	for _, target := range newProjection.O1Targets {
		keep[target.Name] = struct{}{}
	}
	for _, target := range oldProjection.O1Targets {
		if _, ok := keep[target.Name]; !ok {
			_ = a.CMCache.Delete(target.Name)
		}
	}
}
