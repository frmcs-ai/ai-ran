// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

type Coordinator struct {
	domainID     string
	pollInterval time.Duration
	store        *Store
	targets      map[string]TargetExecutor
	workersMu    sync.Mutex
	workers      map[string]bool
}

func NewCoordinator(config LoadedCoordinatorConfig, store *Store, clients map[string]TargetExecutor) (*Coordinator, error) {
	if store == nil {
		return nil, errors.New("coordinator requires durable state")
	}
	targets := map[string]TargetExecutor{}
	for _, agent := range config.Config.Agents {
		client, ok := clients[agent.ID]
		if !ok || client == nil {
			return nil, fmt.Errorf("agent client %q is missing", agent.ID)
		}
		for _, targetID := range agent.TargetIDs {
			targets[targetID] = client
		}
	}
	coordinator := &Coordinator{domainID: config.Config.DomainID, pollInterval: config.Limits.Poll, store: store, targets: targets, workers: map[string]bool{}}
	for _, record := range store.Executions() {
		if !terminalState(record.Status.State) && record.Status.State != "PAUSED" {
			coordinator.startWorker(record.Request.ExecutionID)
		}
	}
	return coordinator, nil
}

func BuildAgentClients(config LoadedCoordinatorConfig) (map[string]TargetExecutor, error) {
	clients := map[string]TargetExecutor{}
	for _, item := range config.Config.Agents {
		client, err := NewAgentClient(item, config.Limits)
		if err != nil {
			return nil, fmt.Errorf("agent %s: %w", item.ID, err)
		}
		clients[item.ID] = client
	}
	return clients, nil
}

func (c *Coordinator) Dispatch(request DispatchRequest) (ExecutorStatus, error) {
	if err := c.validateRequest(request); err != nil {
		return ExecutorStatus{}, err
	}
	for _, existing := range c.store.Executions() {
		if existing.Request.ExecutionID != request.ExecutionID && !terminalState(existing.Status.State) {
			existingTargets, _ := existing.Request.Plan.TargetIDs(c.domainID)
			requestedTargets, _ := request.Plan.TargetIDs(c.domainID)
			if intersects(existingTargets, requestedTargets) {
				return ExecutorStatus{}, errors.New("a requested gNB already has an active software execution")
			}
		}
	}
	record, existed, err := c.store.Create(request)
	if err != nil {
		return ExecutorStatus{}, err
	}
	if !existed {
		c.startWorker(request.ExecutionID)
	}
	return record.Status, nil
}

func (c *Coordinator) Status(id string) (ExecutorStatus, error) {
	if !idPattern.MatchString(id) {
		return ExecutorStatus{}, errors.New("invalid execution reference")
	}
	record, ok := c.store.Execution(id)
	if !ok {
		return ExecutorStatus{}, errors.New("execution not found")
	}
	return record.Status, nil
}

func (c *Coordinator) Control(id, action string) (ExecutorStatus, error) {
	if !idPattern.MatchString(id) {
		return ExecutorStatus{}, errors.New("invalid execution reference")
	}
	switch action {
	case "pause", "resume", "promote", "rollback", "abort":
	default:
		return ExecutorStatus{}, errors.New("unsupported execution action")
	}
	record, ok := c.store.Execution(id)
	if !ok {
		return ExecutorStatus{}, errors.New("execution not found")
	}
	if terminalState(record.Status.State) {
		return ExecutorStatus{}, errors.New("execution is terminal")
	}
	if action == "resume" || action == "promote" {
		if record.Status.State != "PAUSED" || record.PausedState == "" {
			return ExecutorStatus{}, errors.New("execution is not paused")
		}
	}
	for target, reference := range record.TargetRefs {
		if executor := c.targets[target]; executor != nil {
			_, _ = executor.Control(context.Background(), reference, action)
		}
	}
	updated, err := c.store.Update(id, func(current *persistedExecution) error {
		switch action {
		case "pause":
			current.Control = "pause"
			current.PausedState = current.Status.State
			appendEvent(current, "PAUSED", "", "operator paused the deployment plan")
		case "resume", "promote":
			current.Control = ""
			state := current.PausedState
			current.PausedState = ""
			appendEvent(current, state, "", "operator requested "+action)
		case "rollback", "abort":
			current.Control = action
			appendEvent(current, "ROLLING_BACK", "", "operator requested "+action)
		}
		return nil
	})
	if err != nil {
		return ExecutorStatus{}, err
	}
	c.startWorker(id)
	return updated.Status, nil
}

func (c *Coordinator) Inventory() ([]SoftwareInventoryItem, error) {
	type result struct {
		items []SoftwareInventoryItem
		err   error
	}
	unique := map[TargetExecutor]bool{}
	for _, executor := range c.targets {
		unique[executor] = true
	}
	channel := make(chan result, len(unique))
	var group sync.WaitGroup
	for executor := range unique {
		group.Add(1)
		go func(executor TargetExecutor) {
			defer group.Done()
			items, err := executor.Inventory(context.Background())
			channel <- result{items, err}
		}(executor)
	}
	group.Wait()
	close(channel)
	items, failures := []SoftwareInventoryItem{}, []error{}
	seen := map[string]bool{}
	for result := range channel {
		if result.err != nil {
			failures = append(failures, result.err)
			continue
		}
		for _, item := range result.items {
			if item.Kind != "gnb" || item.DomainID != c.domainID || c.targets[item.ID] == nil || seen[item.ID] {
				failures = append(failures, fmt.Errorf("agent returned unexpected or duplicate inventory target %q", item.ID))
				continue
			}
			seen[item.ID] = true
			items = append(items, item)
		}
	}
	for target := range c.targets {
		if !seen[target] {
			failures = append(failures, fmt.Errorf("inventory is missing configured target %s", target))
		}
	}
	if len(failures) > 0 {
		return nil, errors.Join(failures...)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items, nil
}

func (c *Coordinator) validateRequest(request DispatchRequest) error {
	if request.SchemaVersion != DispatchSchema || !idPattern.MatchString(request.ExecutionID) {
		return errors.New("invalid dispatch schema or execution identity")
	}
	if err := request.Manifest.Validate(); err != nil {
		return err
	}
	if err := request.Plan.Validate(); err != nil {
		return err
	}
	if request.Manifest.ID != request.Plan.ManifestID {
		return errors.New("plan and manifest identities differ")
	}
	ids, err := request.Plan.TargetIDs(c.domainID)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if c.targets[id] == nil {
			return fmt.Errorf("gNB target %s is not assigned to a configured local release agent", id)
		}
	}
	if request.Plan.Rollout.CanaryCount > len(ids) {
		return errors.New("canaryCount exceeds the explicit target count")
	}
	if end, _ := time.Parse(time.RFC3339, request.Plan.Window.NotAfter); !end.After(time.Now()) {
		return errors.New("maintenance window has already ended")
	}
	return nil
}

func (c *Coordinator) startWorker(id string) {
	c.workersMu.Lock()
	if c.workers[id] {
		c.workersMu.Unlock()
		return
	}
	c.workers[id] = true
	c.workersMu.Unlock()
	go func() {
		defer func() { c.workersMu.Lock(); delete(c.workers, id); c.workersMu.Unlock() }()
		c.run(context.Background(), id)
	}()
}

func (c *Coordinator) run(ctx context.Context, id string) {
	record, ok := c.store.Execution(id)
	if !ok || terminalState(record.Status.State) || record.Status.State == "PAUSED" {
		return
	}
	if record.Control == "rollback" || record.Control == "abort" {
		c.rollbackAll(ctx, id, record.Control == "abort")
		return
	}
	start, _ := time.Parse(time.RFC3339, record.Request.Plan.Window.NotBefore)
	end, _ := time.Parse(time.RFC3339, record.Request.Plan.Window.NotAfter)
	for time.Now().Before(start) {
		current, _ := c.store.Execution(id)
		if current.Control == "rollback" || current.Control == "abort" {
			c.rollbackAll(ctx, id, current.Control == "abort")
			return
		}
		wait := time.Until(start)
		if wait > c.pollInterval {
			wait = c.pollInterval
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
	if time.Now().After(end) {
		c.finishFailed(id, "maintenance window ended before execution began")
		return
	}
	ids, _ := record.Request.Plan.TargetIDs(c.domainID)
	completed := map[string]bool{}
	for _, target := range record.CompletedTargets {
		completed[target] = true
	}
	pending := []string{}
	for _, target := range ids {
		if !completed[target] {
			pending = append(pending, target)
		}
	}
	if len(completed) == 0 {
		count := record.Request.Plan.Rollout.CanaryCount
		if count > len(pending) {
			count = len(pending)
		}
		if err := c.applyBatch(ctx, id, pending[:count], "CANARY"); err != nil {
			current, _ := c.store.Execution(id)
			if current.Control == "rollback" || current.Control == "abort" {
				c.rollbackAll(ctx, id, current.Control == "abort")
			} else {
				c.failAndRollback(ctx, id, err)
			}
			return
		}
		pending = pending[count:]
		if len(pending) > 0 && !record.Request.Plan.Rollout.AutoPromote {
			_, _ = c.store.Update(id, func(current *persistedExecution) error {
				current.PausedState = "PROGRESSING"
				appendEvent(current, "PAUSED", "", "canary passed; explicit promotion is required")
				return nil
			})
			return
		}
	}
	for len(pending) > 0 {
		current, _ := c.store.Execution(id)
		if current.Control == "pause" {
			_, _ = c.store.Update(id, func(value *persistedExecution) error {
				value.PausedState = "PROGRESSING"
				appendEvent(value, "PAUSED", "", "execution paused before the next wave")
				return nil
			})
			return
		}
		if current.Control == "rollback" || current.Control == "abort" {
			c.rollbackAll(ctx, id, current.Control == "abort")
			return
		}
		wave := current.Request.Plan.Rollout.WaveSize
		if wave > len(pending) {
			wave = len(pending)
		}
		if err := c.applyBatch(ctx, id, pending[:wave], "PROGRESSING"); err != nil {
			latest, _ := c.store.Execution(id)
			if latest.Control == "rollback" || latest.Control == "abort" {
				c.rollbackAll(ctx, id, latest.Control == "abort")
			} else {
				c.failAndRollback(ctx, id, err)
			}
			return
		}
		pending = pending[wave:]
	}
	_, _ = c.store.Update(id, func(current *persistedExecution) error {
		appendEvent(current, "COMPLETED", "", "all explicit gNB targets completed their mandatory local gates and soak")
		return nil
	})
}

func (c *Coordinator) applyBatch(ctx context.Context, id string, targets []string, state string) error {
	record, _ := c.store.Execution(id)
	_, _ = c.store.Update(id, func(current *persistedExecution) error {
		appendEvent(current, state, "", fmt.Sprintf("starting wave with %d explicit target(s)", len(targets)))
		return nil
	})
	type result struct {
		target, reference string
		status            ExecutorStatus
		err               error
	}
	results := make(chan result, len(targets))
	semaphore := make(chan struct{}, record.Request.Plan.Rollout.MaxParallel)
	var group sync.WaitGroup
	for _, target := range targets {
		group.Add(1)
		go func(target string) {
			defer group.Done()
			semaphore <- struct{}{}
			defer func() { <-semaphore }()
			request := requestForTarget(record.Request, c.domainID, target)
			status, err := c.targets[target].Dispatch(ctx, request)
			if err != nil {
				results <- result{target: target, err: err}
				return
			}
			_, _ = c.store.Update(id, func(current *persistedExecution) error {
				current.TargetRefs[target] = status.ExternalRef
				appendEvent(current, state, target, "local release agent accepted the target execution")
				return nil
			})
			status, err = waitForTerminal(ctx, c.targets[target], status.ExternalRef, c.pollInterval)
			results <- result{target: target, reference: status.ExternalRef, status: status, err: err}
		}(target)
	}
	group.Wait()
	close(results)
	failures := []error{}
	for result := range results {
		if result.err != nil {
			failures = append(failures, fmt.Errorf("target %s: %w", result.target, result.err))
			continue
		}
		if result.status.State != "COMPLETED" {
			failures = append(failures, fmt.Errorf("target %s ended in %s", result.target, result.status.State))
			continue
		}
		_, _ = c.store.Update(id, func(current *persistedExecution) error {
			if !contains(current.CompletedTargets, result.target) {
				current.CompletedTargets = append(current.CompletedTargets, result.target)
				sort.Strings(current.CompletedTargets)
			}
			appendEvent(current, state, result.target, "target gates and soak completed")
			return nil
		})
	}
	return errors.Join(failures...)
}

func (c *Coordinator) failAndRollback(ctx context.Context, id string, cause error) {
	_, _ = c.store.Update(id, func(current *persistedExecution) error {
		appendEvent(current, "ROLLING_BACK", "", cause.Error())
		current.Control = "rollback"
		return nil
	})
	c.rollbackAll(ctx, id, false)
}

func (c *Coordinator) rollbackAll(ctx context.Context, id string, abort bool) {
	record, ok := c.store.Execution(id)
	if !ok {
		return
	}
	deadline := time.Now().Add(time.Duration(record.Request.Plan.Rollback.DeadlineSeconds) * time.Second)
	rollbackCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	failures := []error{}
	for target, reference := range record.TargetRefs {
		executor := c.targets[target]
		if executor == nil {
			failures = append(failures, fmt.Errorf("target %s executor missing", target))
			continue
		}
		status, err := executor.Status(rollbackCtx, reference)
		if err == nil && status.State != "ROLLED_BACK" && status.State != "ABORTED" {
			action := "rollback"
			if abort {
				action = "abort"
			}
			status, err = executor.Control(rollbackCtx, reference, action)
		}
		if err == nil && status.State != "ROLLED_BACK" && status.State != "ABORTED" {
			status, err = waitForTerminal(rollbackCtx, executor, status.ExternalRef, c.pollInterval)
		}
		if err != nil || (status.State != "ROLLED_BACK" && status.State != "ABORTED") {
			failures = append(failures, fmt.Errorf("target %s rollback incomplete: %v (%s)", target, err, status.State))
		}
	}
	if len(failures) > 0 {
		c.finishFailed(id, errors.Join(failures...).Error())
		return
	}
	final, message := "ROLLED_BACK", "all activated targets restored their previous immutable slots"
	if abort {
		final, message = "ABORTED", "execution aborted and all activated targets restored"
	}
	_, _ = c.store.Update(id, func(current *persistedExecution) error {
		current.Control = ""
		appendEvent(current, final, "", message)
		return nil
	})
}

func (c *Coordinator) finishFailed(id, message string) {
	_, _ = c.store.Update(id, func(current *persistedExecution) error { appendEvent(current, "FAILED", "", message); return nil })
}

func requestForTarget(parent DispatchRequest, domainID, targetID string) DispatchRequest {
	hash := sha256.Sum256([]byte(parent.ExecutionID + "\x00" + targetID))
	executionID := "local-" + hex.EncodeToString(hash[:12])
	child := parent
	child.ExecutionID = executionID
	child.Plan.Targets = []Target{{Kind: "gnb", DomainID: domainID, IDs: []string{targetID}}}
	child.Plan.Rollout = RolloutPolicy{CanaryCount: 1, WaveSize: 1, MaxParallel: 1, AutoPromote: true}
	return child
}
func intersects(left, right []string) bool {
	seen := map[string]bool{}
	for _, value := range left {
		seen[value] = true
	}
	for _, value := range right {
		if seen[value] {
			return true
		}
	}
	return false
}
func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
