// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type LocalAgent struct {
	policy        AgentPolicy
	probeInterval time.Duration
	store         *Store
	installer     Installer
	workersMu     sync.Mutex
	workers       map[string]bool
}

func NewLocalAgent(loaded LoadedAgentPolicy, store *Store, installer Installer) (*LocalAgent, error) {
	if store == nil || installer == nil {
		return nil, errors.New("local release agent requires durable state and an installer")
	}
	agent := &LocalAgent{policy: loaded.Policy, probeInterval: loaded.ProbeInterval, store: store, installer: installer, workers: map[string]bool{}}
	for _, record := range store.Executions() {
		if !terminalState(record.Status.State) {
			agent.startWorker(record.Request.ExecutionID)
		}
	}
	return agent, nil
}

func (a *LocalAgent) Dispatch(request DispatchRequest) (ExecutorStatus, error) {
	if err := a.validateRequest(request); err != nil {
		return ExecutorStatus{}, err
	}
	for _, existing := range a.store.Executions() {
		if existing.Request.ExecutionID != request.ExecutionID && !terminalState(existing.Status.State) {
			return ExecutorStatus{}, errors.New("local agent already has an active release execution")
		}
	}
	record, existed, err := a.store.Create(request)
	if err != nil {
		return ExecutorStatus{}, err
	}
	if !existed {
		inventory := SoftwareInventoryItem{Kind: "gnb", DomainID: a.policy.DomainID, ID: a.policy.TargetID, DesiredManifestID: request.Manifest.ID, Health: "UNKNOWN", Drift: true, LastObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Components: []InstalledComponent{}}
		if previous := a.store.Inventory(); len(previous) == 1 {
			inventory.ObservedManifestID = previous[0].ObservedManifestID
			inventory.Components = previous[0].Components
		}
		inventory.Drift = inventory.DesiredManifestID != inventory.ObservedManifestID
		if err := a.store.PutInventory(inventory); err != nil {
			return ExecutorStatus{}, err
		}
	}
	a.startWorker(request.ExecutionID)
	return record.Status, nil
}

func (a *LocalAgent) Status(id string) (ExecutorStatus, error) {
	if !idPattern.MatchString(id) {
		return ExecutorStatus{}, errors.New("invalid execution reference")
	}
	record, ok := a.store.Execution(id)
	if !ok {
		return ExecutorStatus{}, errors.New("execution not found")
	}
	return record.Status, nil
}

func (a *LocalAgent) Control(id, action string) (ExecutorStatus, error) {
	if !idPattern.MatchString(id) {
		return ExecutorStatus{}, errors.New("invalid execution reference")
	}
	switch action {
	case "pause", "resume", "promote", "rollback", "abort":
	default:
		return ExecutorStatus{}, errors.New("unsupported execution action")
	}
	record, err := a.store.Update(id, func(record *persistedExecution) error {
		if terminalState(record.Status.State) && !(record.Status.State == "COMPLETED" && action == "rollback") {
			return errors.New("execution is terminal")
		}
		switch action {
		case "pause":
			record.Control = "pause"
		case "resume", "promote":
			if record.Status.State != "PAUSED" || record.PausedState == "" {
				return errors.New("execution is not paused")
			}
			record.Control = ""
			appendEvent(record, record.PausedState, a.policy.TargetID, "operator requested "+action)
			record.PausedState = ""
			return nil
		default:
			record.Control = action
		}
		appendEvent(record, record.Status.State, a.policy.TargetID, "operator requested "+action)
		return nil
	})
	if err != nil {
		return ExecutorStatus{}, err
	}
	a.startWorker(id)
	return record.Status, nil
}

func (a *LocalAgent) Inventory() ([]SoftwareInventoryItem, error) {
	items := a.store.Inventory()
	if len(items) == 0 {
		return []SoftwareInventoryItem{{Kind: "gnb", DomainID: a.policy.DomainID, ID: a.policy.TargetID, Health: "UNKNOWN", Drift: false, LastObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Components: []InstalledComponent{}}}, nil
	}
	return items, nil
}

func (a *LocalAgent) validateRequest(request DispatchRequest) error {
	if request.SchemaVersion != DispatchSchema || !idPattern.MatchString(request.ExecutionID) {
		return errors.New("invalid dispatch schema or execution identity")
	}
	if err := request.Manifest.Validate(); err != nil {
		return err
	}
	if err := request.Plan.Validate(); err != nil {
		return err
	}
	if request.Plan.ManifestID != request.Manifest.ID {
		return errors.New("plan and manifest identities differ")
	}
	ids, err := request.Plan.TargetIDs(a.policy.DomainID)
	if err != nil {
		return err
	}
	if len(ids) != 1 || ids[0] != a.policy.TargetID {
		return errors.New("local agent accepts only its explicitly configured gNB target")
	}
	return nil
}

func (a *LocalAgent) startWorker(id string) {
	a.workersMu.Lock()
	if a.workers[id] {
		a.workersMu.Unlock()
		return
	}
	a.workers[id] = true
	a.workersMu.Unlock()
	go func() {
		defer func() { a.workersMu.Lock(); delete(a.workers, id); a.workersMu.Unlock() }()
		a.run(context.Background(), id)
	}()
}

func (a *LocalAgent) run(ctx context.Context, id string) {
	record, ok := a.store.Execution(id)
	if !ok || (terminalState(record.Status.State) && !(record.Status.State == "COMPLETED" && record.Control == "rollback")) {
		return
	}
	if record.Control == "abort" || record.Control == "rollback" {
		a.rollback(ctx, id, record.Control == "abort")
		return
	}
	if record.Control == "pause" {
		_, _ = a.store.Update(id, func(current *persistedExecution) error {
			if current.Status.State != "PAUSED" {
				current.PausedState = current.Status.State
				appendEvent(current, "PAUSED", a.policy.TargetID, "execution paused before next state transition")
			}
			return nil
		})
		return
	}
	if record.Status.State == "VALIDATING" {
		if err := a.installer.Preflight(ctx, record.Request.Manifest); err != nil {
			a.fail(ctx, id, fmt.Errorf("preflight: %w", err))
			return
		}
		snapshots, err := a.installer.Snapshot(ctx, record.Request.Manifest)
		if err != nil {
			a.fail(ctx, id, fmt.Errorf("snapshot: %w", err))
			return
		}
		_, err = a.store.Update(id, func(current *persistedExecution) error {
			current.Snapshots = snapshots
			appendEvent(current, "STAGING", a.policy.TargetID, "preflight passed and protected configuration snapshot recorded")
			return nil
		})
		if err != nil {
			return
		}
		record, _ = a.store.Execution(id)
	}
	if record.Status.State == "STAGING" {
		if err := a.installer.Stage(ctx, record.Request.Manifest); err != nil {
			a.fail(ctx, id, fmt.Errorf("stage: %w", err))
			return
		}
		_, err := a.store.Update(id, func(current *persistedExecution) error {
			appendEvent(current, "PROGRESSING", a.policy.TargetID, "all assigned artifacts downloaded, digest checked, signature verified and staged")
			return nil
		})
		if err != nil {
			return
		}
		record, _ = a.store.Execution(id)
	}
	if record.Status.State == "PROGRESSING" && len(record.Installed) == 0 {
		installed, err := a.installer.Activate(ctx, record.Request.Manifest)
		if err != nil {
			a.fail(ctx, id, fmt.Errorf("activate: %w", err))
			return
		}
		_, err = a.store.Update(id, func(current *persistedExecution) error {
			current.Installed = installed
			appendEvent(current, "SOAKING", a.policy.TargetID, "atomic slot activation completed; mandatory gates are under soak")
			return nil
		})
		if err != nil {
			return
		}
		record, _ = a.store.Execution(id)
	}
	if record.Status.State == "SOAKING" || (record.Status.State == "PROGRESSING" && len(record.Installed) > 0) {
		deadline := time.Now().Add(time.Duration(record.Request.Plan.Gates.SoakSeconds) * time.Second)
		for {
			current, _ := a.store.Execution(id)
			if current.Control == "abort" || current.Control == "rollback" {
				a.rollback(ctx, id, current.Control == "abort")
				return
			}
			if current.Control == "pause" {
				_, _ = a.store.Update(id, func(value *persistedExecution) error {
					value.PausedState = value.Status.State
					appendEvent(value, "PAUSED", a.policy.TargetID, "soak paused by operator")
					return nil
				})
				return
			}
			observation, err := a.installer.Observe(ctx, record.Request.Plan.Gates)
			if err != nil || !observation.Healthy {
				if err == nil {
					err = errors.New("gate observation is unhealthy")
				}
				a.fail(ctx, id, fmt.Errorf("gate: %w", err))
				return
			}
			if !time.Now().Before(deadline) {
				break
			}
			select {
			case <-ctx.Done():
				a.fail(context.Background(), id, ctx.Err())
				return
			case <-time.After(a.probeInterval):
			}
		}
		_, err := a.store.Update(id, func(current *persistedExecution) error {
			appendEvent(current, "COMPLETED", a.policy.TargetID, "required interfaces, one-UE condition, error rate and fault threshold passed for the full soak")
			return nil
		})
		if err != nil {
			return
		}
		completed, _ := a.store.Execution(id)
		inventory := SoftwareInventoryItem{Kind: "gnb", DomainID: a.policy.DomainID, ID: a.policy.TargetID, DesiredManifestID: completed.Request.Manifest.ID, ObservedManifestID: completed.Request.Manifest.ID, Health: "HEALTHY", Drift: false, LastObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Components: append([]InstalledComponent(nil), completed.Installed...)}
		_ = a.store.PutInventory(inventory)
	}
}

func (a *LocalAgent) fail(ctx context.Context, id string, cause error) {
	record, ok := a.store.Execution(id)
	if !ok {
		return
	}
	_, _ = a.store.Update(id, func(current *persistedExecution) error {
		appendEvent(current, "ROLLING_BACK", a.policy.TargetID, cause.Error())
		return nil
	})
	if err := a.installer.Rollback(ctx, record.Request.Manifest, record.Snapshots); err != nil {
		_, _ = a.store.Update(id, func(current *persistedExecution) error {
			appendEvent(current, "FAILED", a.policy.TargetID, "automatic rollback failed: "+err.Error())
			return nil
		})
		return
	}
	_, _ = a.store.Update(id, func(current *persistedExecution) error {
		appendEvent(current, "ROLLED_BACK", a.policy.TargetID, "automatic rollback restored the previous software slots; protected configuration was not replaced")
		return nil
	})
	a.markInventoryAfterRollback(record.Request.Manifest.ID)
}

func (a *LocalAgent) rollback(ctx context.Context, id string, abort bool) {
	record, ok := a.store.Execution(id)
	if !ok {
		return
	}
	_, _ = a.store.Update(id, func(current *persistedExecution) error {
		appendEvent(current, "ROLLING_BACK", a.policy.TargetID, "operator initiated rollback")
		return nil
	})
	if err := a.installer.Rollback(ctx, record.Request.Manifest, record.Snapshots); err != nil {
		_, _ = a.store.Update(id, func(current *persistedExecution) error {
			appendEvent(current, "FAILED", a.policy.TargetID, "operator rollback failed: "+err.Error())
			return nil
		})
		return
	}
	state, message := "ROLLED_BACK", "previous software slots restored"
	if abort {
		state, message = "ABORTED", "execution aborted and previous software slots restored"
	}
	_, _ = a.store.Update(id, func(current *persistedExecution) error {
		current.Control = ""
		appendEvent(current, state, a.policy.TargetID, message)
		return nil
	})
	a.markInventoryAfterRollback(record.Request.Manifest.ID)
}

func (a *LocalAgent) markInventoryAfterRollback(desired string) {
	items := a.store.Inventory()
	observed := ""
	components := []InstalledComponent{}
	if len(items) == 1 {
		observed, components = items[0].ObservedManifestID, items[0].Components
	}
	_ = a.store.PutInventory(SoftwareInventoryItem{Kind: "gnb", DomainID: a.policy.DomainID, ID: a.policy.TargetID, DesiredManifestID: desired, ObservedManifestID: observed, Health: "HEALTHY", Drift: desired != observed, LastObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Components: components})
}
