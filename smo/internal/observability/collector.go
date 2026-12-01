// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package observability

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	contract "github.com/mmt/mmt-studio-gnb/libs/observability"
)

// Logger is the minimal logging surface used by the collector.
type Logger interface {
	Infof(string, ...any)
	Warnf(string, ...any)
}

// Collector periodically refreshes immutable component snapshots.
type Collector struct {
	cfg    Config
	client *http.Client
	local  LocalSource
	log    Logger

	mu         sync.RWMutex
	snapshots  map[string]Snapshot
	configs    map[string]EffectiveSnapshot
	tokens     map[string]string
	generation map[string]uint64
}

// New validates policy and reads configured bearer tokens before startup.
func New(cfg Config, local LocalSource, log Logger) (*Collector, error) {
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("observability: %w", err)
	}
	c := &Collector{
		cfg: cfg, local: local, log: log,
		client:     &http.Client{Timeout: cfg.RequestTimeout},
		snapshots:  make(map[string]Snapshot, len(cfg.Targets)),
		configs:    make(map[string]EffectiveSnapshot, len(cfg.Targets)),
		tokens:     make(map[string]string),
		generation: make(map[string]uint64, len(cfg.Targets)),
	}
	for _, target := range cfg.Targets {
		c.generation[target.Name] = 1
		pending := baseSnapshot(target)
		pending.Status = "pending"
		c.snapshots[target.Name] = pending
		configPending := baseEffectiveSnapshot(target)
		if target.EffectiveConfigURL == "" {
			configPending.Status = "not-configured"
		} else {
			configPending.Status = "pending"
		}
		c.configs[target.Name] = configPending
		token, err := readBearerToken(target)
		if err != nil {
			return nil, err
		}
		if token != "" {
			c.tokens[target.Name] = token
		}
	}
	return c, nil
}

// Start polls immediately, then at the configured local-policy interval.
func (c *Collector) Start(ctx context.Context) {
	if c == nil || !c.cfg.Enable {
		return
	}
	c.log.Infof("[observability] starting targets=%d interval=%s", len(c.cfg.Targets), c.cfg.PollInterval)
	go func() {
		c.poll(ctx)
		ticker := time.NewTicker(c.cfg.PollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.poll(ctx)
			}
		}
	}()
}

func (c *Collector) poll(ctx context.Context) {
	c.mu.RLock()
	targets := make([]targetPoll, 0, len(c.cfg.Targets))
	for _, target := range c.cfg.Targets {
		targets = append(targets, targetPoll{target: target, generation: c.generation[target.Name]})
	}
	c.mu.RUnlock()
	var wg sync.WaitGroup
	for _, work := range targets {
		work := work
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.pollOne(ctx, work.target, work.generation)
		}()
	}
	wg.Wait()
}

type targetPoll struct {
	target     Target
	generation uint64
}

func (c *Collector) pollOne(ctx context.Context, target Target, generation uint64) {
	var snapshot Snapshot
	if target.Source == SourceLocal {
		if c.local == nil {
			snapshot = baseSnapshot(target)
			snapshot.Status = "unavailable"
			snapshot.LastError = "local source is not wired"
			snapshot.LastPollAt = time.Now().UTC()
		} else {
			snapshot = c.local.Snapshot(target, c.cfg.LogEntries)
		}
	} else {
		snapshot = c.pollHTTP(ctx, target)
	}
	configSnapshot := c.pollEffectiveConfig(ctx, target)
	snapshot.EffectiveConfigStatus = configSnapshot.Status
	snapshot.EffectiveConfigError = configSnapshot.LastError
	if configSnapshot.Document != nil {
		snapshot.EffectiveConfigDigest = configSnapshot.Document.DigestSHA256
	}
	c.mu.Lock()
	if c.generation[target.Name] != generation {
		c.mu.Unlock()
		return
	}
	c.snapshots[target.Name] = snapshot
	c.configs[target.Name] = configSnapshot
	c.mu.Unlock()
}

// UpsertTarget reconciles one explicit topology component into the running
// collector and polls it immediately. Endpoint paths, scope, and gNB
// relationships are taken verbatim from the topology document.
func (c *Collector) UpsertTarget(ctx context.Context, target Target) error {
	if c == nil {
		return errors.New("observability collector is nil")
	}
	c.mu.RLock()
	targets := append([]Target(nil), c.cfg.Targets...)
	c.mu.RUnlock()
	found := false
	for i := range targets {
		if targets[i].Name == target.Name {
			targets[i] = target
			found = true
			break
		}
	}
	if !found {
		targets = append(targets, target)
	}
	return c.ReconcileTargets(ctx, targets)
}

// RemoveTarget stops polling a topology component and removes its cached
// observability/effective-config state.
func (c *Collector) RemoveTarget(name string) {
	if c == nil {
		return
	}
	c.mu.RLock()
	targets := append([]Target(nil), c.cfg.Targets...)
	c.mu.RUnlock()
	filtered := targets[:0]
	for _, target := range targets {
		if target.Name != name {
			filtered = append(filtered, target)
		}
	}
	_ = c.ReconcileTargets(context.Background(), filtered)
}

// ReconcileTargets atomically replaces the complete topology-owned remote
// component set. Validation and credential reads complete before live state is
// changed. Per-target generations prevent an in-flight poll of an old endpoint
// from restoring deleted state or overwriting a newer configuration.
func (c *Collector) ReconcileTargets(ctx context.Context, targets []Target) error {
	if c == nil {
		return errors.New("observability collector is nil")
	}
	c.mu.RLock()
	candidate := c.cfg
	c.mu.RUnlock()
	candidate.Targets = append([]Target(nil), targets...)
	if err := candidate.Validate(); err != nil {
		return err
	}
	preparedTokens := make(map[string]string, len(targets))
	for _, target := range targets {
		token, err := readBearerToken(target)
		if err != nil {
			return err
		}
		if token != "" {
			preparedTokens[target.Name] = token
		}
	}

	c.mu.Lock()
	old := make(map[string]Target, len(c.cfg.Targets))
	for _, target := range c.cfg.Targets {
		old[target.Name] = target
	}
	newNames := make(map[string]struct{}, len(targets))
	polls := make([]targetPoll, 0, len(targets))
	for _, target := range targets {
		newNames[target.Name] = struct{}{}
		previous, existed := old[target.Name]
		if !existed || !reflect.DeepEqual(previous, target) {
			c.generation[target.Name]++
			if c.generation[target.Name] == 0 {
				c.generation[target.Name] = 1
			}
			pending := baseSnapshot(target)
			pending.Status = "pending"
			c.snapshots[target.Name] = pending
			configPending := baseEffectiveSnapshot(target)
			if target.EffectiveConfigURL == "" {
				configPending.Status = "not-configured"
			} else {
				configPending.Status = "pending"
			}
			c.configs[target.Name] = configPending
			polls = append(polls, targetPoll{target: target, generation: c.generation[target.Name]})
		}
	}
	for name := range old {
		if _, keep := newNames[name]; keep {
			continue
		}
		c.generation[name]++
		delete(c.snapshots, name)
		delete(c.configs, name)
	}
	c.cfg.Targets = append([]Target(nil), targets...)
	c.tokens = preparedTokens
	c.mu.Unlock()

	var wg sync.WaitGroup
	for _, work := range polls {
		work := work
		wg.Add(1)
		go func() {
			defer wg.Done()
			c.pollOne(ctx, work.target, work.generation)
		}()
	}
	wg.Wait()
	return nil
}

func readBearerToken(target Target) (string, error) {
	if target.BearerTokenFile == "" {
		return "", nil
	}
	raw, err := os.ReadFile(target.BearerTokenFile)
	if err != nil {
		return "", fmt.Errorf("observability: target %s bearer token: %w", target.Name, err)
	}
	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", fmt.Errorf("observability: target %s bearer token is empty", target.Name)
	}
	return token, nil
}

func baseSnapshot(target Target) Snapshot {
	configStatus := "not-configured"
	if target.EffectiveConfigURL != "" {
		configStatus = "pending"
	}
	return Snapshot{
		Name: target.Name, Role: target.Role, Scope: target.Scope, Source: target.Source,
		GNBIDs:                append([]string(nil), target.GNBIDs...),
		EffectiveConfigStatus: configStatus,
		Status:                "unknown", Logs: []LogEntry{}, KPIs: []KPI{}, Faults: []Fault{},
	}
}

func baseEffectiveSnapshot(target Target) EffectiveSnapshot {
	return EffectiveSnapshot{
		Name:        target.Name,
		Role:        target.Role,
		Scope:       target.Scope,
		GNBIDs:      append([]string(nil), target.GNBIDs...),
		OperatorURL: target.OperatorURL,
		Status:      "unknown",
	}
}

func (c *Collector) pollEffectiveConfig(ctx context.Context, target Target) EffectiveSnapshot {
	out := baseEffectiveSnapshot(target)
	if target.EffectiveConfigURL == "" {
		out.Status = "not-configured"
		return out
	}
	out.LastPollAt = time.Now().UTC()
	body, err := c.fetch(ctx, target, target.EffectiveConfigURL)
	if err != nil {
		out.Status = "unreachable"
		out.LastError = err.Error()
		return out
	}
	doc, err := effectiveconfig.DecodeStrict(body)
	if err != nil {
		out.Status = "invalid"
		out.LastError = "strict effective-config document: " + err.Error()
		return out
	}
	if doc.Role != target.Role {
		out.Status = "invalid"
		out.LastError = fmt.Sprintf("effective-config role %q does not match target role %q", doc.Role, target.Role)
		return out
	}
	out.Status = "ready"
	out.Document = &doc
	return out
}

func (c *Collector) pollHTTP(ctx context.Context, target Target) Snapshot {
	start := time.Now()
	out := baseSnapshot(target)
	out.LastPollAt = start.UTC()
	body, err := c.fetch(ctx, target, target.SnapshotURL)
	if err != nil {
		out.Status = "unreachable"
		out.LastError = err.Error()
		out.Latency = time.Since(start)
		return out
	}
	var doc contract.Document
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&doc); err != nil {
		out.Status = "invalid"
		out.LastError = "strict observability document: " + err.Error()
		out.Latency = time.Since(start)
		return out
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		out.Status = "invalid"
		out.LastError = "strict observability document contains trailing data"
		out.Latency = time.Since(start)
		return out
	}
	if err := doc.Validate(); err != nil {
		out.Status = "invalid"
		out.LastError = "strict observability document: " + err.Error()
		out.Latency = time.Since(start)
		return out
	}
	out.Healthy = doc.Health.Healthy
	out.Status = doc.Health.Status
	logs := doc.Logs
	if len(logs) > c.cfg.LogEntries {
		logs = logs[:c.cfg.LogEntries]
	}
	for _, entry := range logs {
		var entity *contract.Entity
		if entry.Entity != nil {
			copy := *entry.Entity
			entity = &copy
		}
		var association *contract.Association
		if entry.Association != nil {
			copy := *entry.Association
			association = &copy
		}
		out.Logs = append(out.Logs, LogEntry{
			Sequence: entry.Sequence, At: entry.At, Component: target.Name, Role: target.Role,
			Level: entry.Level, Layer: entry.Layer, Module: entry.Module, RunID: entry.RunID, GNBID: entry.GNBID,
			CorrelationID: entry.CorrelationID, Entity: entity, Association: association, MessageContext: entry.MessageContext.Clone(),
			SFN: entry.SFN, Slot: entry.Slot, Message: entry.Message,
		})
	}
	for _, kpi := range doc.KPIs {
		out.KPIs = append(out.KPIs, KPI{Component: target.Name, Role: target.Role, Name: kpi.Name, Value: kpi.Value})
	}
	for _, fault := range doc.Faults {
		out.Faults = append(out.Faults, Fault{Component: target.Name, Role: target.Role, ID: fault.ID, Severity: fault.Severity, Source: fault.Source, Problem: fault.Problem, At: fault.At})
	}
	out.Latency = time.Since(start)
	return out
}

func (c *Collector) fetch(ctx context.Context, target Target, rawURL string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, c.cfg.RequestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	c.mu.RLock()
	token := c.tokens[target.Name]
	c.mu.RUnlock()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	limited := io.LimitReader(resp.Body, c.cfg.ResponseMaxBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > c.cfg.ResponseMaxBytes {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", rawURL, c.cfg.ResponseMaxBytes)
	}
	return body, nil
}

// Snapshots returns defensive copies, filtered by explicit gNB association.
// Empty id returns the estate view. Targets without GNBIDs are estate-only.
func (c *Collector) Snapshots(gnbID string) []Snapshot {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	out := make([]Snapshot, 0, len(c.snapshots))
	for _, snapshot := range c.snapshots {
		if gnbID != "" && !contains(snapshot.GNBIDs, gnbID) {
			continue
		}
		// The operations JSON contract requires lists, including when empty.
		// A nil destination would turn an empty list into null while cloning.
		// Health/status still distinguish unavailable data from a healthy empty result.
		snapshot.GNBIDs = append([]string{}, snapshot.GNBIDs...)
		snapshot.Logs = append([]LogEntry{}, snapshot.Logs...)
		for i := range snapshot.Logs {
			entry := &snapshot.Logs[i]
			entry.MessageContext = entry.MessageContext.Clone()
			if entry.Entity != nil {
				copy := *entry.Entity
				entry.Entity = &copy
			}
			if entry.Association != nil {
				copy := *entry.Association
				entry.Association = &copy
			}
		}
		snapshot.KPIs = append([]KPI{}, snapshot.KPIs...)
		snapshot.Faults = append([]Fault{}, snapshot.Faults...)
		out = append(out, snapshot)
	}
	c.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// EffectiveConfigs returns defensive copies of component-owned, redacted
// effective configuration snapshots. O1 CM remains a separate data plane.
func (c *Collector) EffectiveConfigs(gnbID string) []EffectiveSnapshot {
	if c == nil {
		return nil
	}
	c.mu.RLock()
	out := make([]EffectiveSnapshot, 0, len(c.configs))
	for _, snapshot := range c.configs {
		if gnbID != "" && !contains(snapshot.GNBIDs, gnbID) {
			continue
		}
		snapshot.GNBIDs = append([]string(nil), snapshot.GNBIDs...)
		if snapshot.Document != nil {
			doc := *snapshot.Document
			doc.RedactedPaths = append([]string(nil), doc.RedactedPaths...)
			doc.Config = cloneConfigMap(doc.Config)
			snapshot.Document = &doc
		}
		out = append(out, snapshot)
	}
	c.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func cloneConfigMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	raw, err := json.Marshal(in)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
