// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package configconsole

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/logger"
	"gopkg.in/yaml.v3"
)

// Internal operational contract: docs/live-log-control.md. This is not a
// standardized 3GPP/O-RAN management operation and changes no protocol timers.
type LogControlPolicy struct {
	RefreshInterval     time.Duration `yaml:"refresh_interval"`
	MaxOverrideDuration time.Duration `yaml:"max_override_duration"`
	MaxRequestBytes     int64         `yaml:"max_request_bytes"`
	AuditRecords        int           `yaml:"audit_records"`
	FilePageMaxEntries  int           `yaml:"file_page_max_entries"`
}

type LogEngine struct {
	Name        string
	LevelPath   string
	ModulesPath string
	Runtime     *logger.Runtime
}

func GoLogEngine(l logger.Logger) LogEngine {
	return LogEngine{Name: "go", LevelPath: "log_level", ModulesPath: "log_module_levels", Runtime: logger.RuntimeOf(l)}
}

type logControl struct {
	engines    []LogEngine
	configured map[string]logger.Policy
	process    string
	revision   uint64
	expires    time.Time
	timer      *time.Timer
	auditDir   string
	lastError  string
}

type LogEngineView struct {
	Name        string        `json:"name"`
	LevelPath   string        `json:"level_path"`
	ModulesPath string        `json:"modules_path"`
	Modules     []string      `json:"modules"`
	Configured  logger.Policy `json:"configured"`
	Effective   logger.Policy `json:"effective"`
}

type LogControlSnapshot struct {
	RefreshIntervalMS   int64           `json:"refresh_interval_ms"`
	Instance            string          `json:"instance"`
	Role                string          `json:"role"`
	Process             string          `json:"process"`
	Revision            uint64          `json:"revision"`
	ConfigRevision      uint64          `json:"config_revision"`
	ExpiresAt           time.Time       `json:"expires_at"`
	MaxOverrideDuration string          `json:"max_override_duration"`
	Engines             []LogEngineView `json:"engines"`
	Audit               []LogAudit      `json:"audit"`
	LastError           string          `json:"last_error,omitempty"`
}

type LogChangeRequest struct {
	Process        string                   `json:"process"`
	Revision       uint64                   `json:"revision"`
	ConfigRevision uint64                   `json:"config_revision"`
	Mode           string                   `json:"mode"` // temporary, persist, restore
	Duration       string                   `json:"duration"`
	Reason         string                   `json:"reason"`
	Engines        map[string]logger.Policy `json:"engines"`
}

type LogAudit struct {
	ID        string                   `json:"id"`
	At        time.Time                `json:"at"`
	Process   string                   `json:"process"`
	Revision  uint64                   `json:"revision"`
	Operator  string                   `json:"operator"`
	Reason    string                   `json:"reason"`
	Mode      string                   `json:"mode"`
	Status    string                   `json:"status"`
	Before    map[string]logger.Policy `json:"before"`
	After     map[string]logger.Policy `json:"after"`
	ExpiresAt time.Time                `json:"expires_at"`
	Error     string                   `json:"error,omitempty"`
	File      string                   `json:"file,omitempty"`
	Receipt   string                   `json:"receipt,omitempty"`
}

// AttachLogControl is called once, before exposing the management listener.
// Nil policy means explicitly unavailable, never pretend-successful control.
func (m *Manager) AttachLogControl(ctx context.Context, engines ...LogEngine) error {
	if m == nil || m.policy.LogControl == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logging != nil {
		return errors.New("log control already attached")
	}
	id, err := randomHex(16)
	if err != nil {
		return err
	}
	c := &logControl{engines: engines, configured: map[string]logger.Policy{}, process: id, auditDir: filepath.Join(m.policy.HistoryDir, "log-control")}
	if len(engines) == 0 {
		return errors.New("log control requires source engines")
	}
	for _, e := range engines {
		if e.Runtime == nil || e.Name == "" {
			return errors.New("log control source unavailable")
		}
		if _, ok := c.configured[e.Name]; ok {
			return errors.New("duplicate log engine")
		}
		for _, path := range []string{e.LevelPath, e.ModulesPath} {
			if _, ok := m.parameters[path]; !ok {
				return fmt.Errorf("log control requires allowlisted path %s", path)
			}
		}
		p, err := policyFromTree(m.desired, e)
		if err != nil {
			return err
		}
		if err := e.Runtime.Validate(p); err != nil {
			return err
		}
		// Environment/CLI differences must be made explicit in the startup
		// document before enabling persistence; never overwrite an invisible override.
		if !samePolicy(p, e.Runtime.Policy()) {
			return fmt.Errorf("%s logging startup file differs from runtime; reconcile configuration first", e.Name)
		}
		c.configured[e.Name] = p
	}
	if err := os.MkdirAll(c.auditDir, privateStateDirectoryMode); err != nil {
		return err
	}
	auditInfo, err := os.Lstat(c.auditDir)
	if err != nil || !auditInfo.IsDir() || auditInfo.Mode()&os.ModeSymlink != 0 || auditInfo.Mode().Perm()&0o077 != 0 {
		return errors.New("log-control audit directory must be an owner-only non-symlink directory")
	}
	m.logging = c
	context.AfterFunc(ctx, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if c.timer != nil {
			c.timer.Stop()
		}
	})
	return nil
}

func samePolicy(a, b logger.Policy) bool {
	// Normalize only validated policy spellings, preserving explicit inheritance.
	a.Level = strings.ToUpper(a.Level)
	b.Level = strings.ToUpper(b.Level)
	if a.Level == "WARNING" {
		a.Level = "WARN"
	}
	if b.Level == "WARNING" {
		b.Level = "WARN"
	}
	if a.Level != b.Level || len(a.Modules) != len(b.Modules) {
		return false
	}
	for k, v := range a.Modules {
		v = strings.ToUpper(v)
		if v == "WARNING" {
			v = "WARN"
		}
		if v != strings.ToUpper(b.Modules[strings.ToLower(k)]) {
			return false
		}
	}
	return true
}

func policyFromTree(tree map[string]any, e LogEngine) (logger.Policy, error) {
	l, ok := valueAt(tree, e.LevelPath)
	if !ok {
		return logger.Policy{}, fmt.Errorf("missing %s", e.LevelPath)
	}
	modules, ok := valueAt(tree, e.ModulesPath)
	if !ok {
		return logger.Policy{}, fmt.Errorf("missing %s", e.ModulesPath)
	}
	raw, err := json.Marshal(map[string]any{"level": l, "modules": modules})
	if err != nil {
		return logger.Policy{}, err
	}
	var p logger.Policy
	err = json.Unmarshal(raw, &p)
	return p, err
}

func (m *Manager) loggingOwns(path string) bool {
	if m.logging == nil {
		return false
	}
	for _, e := range m.logging.engines {
		for _, root := range []string{e.LevelPath, e.ModulesPath} {
			if path == root || strings.HasPrefix(path, root+".") || strings.HasPrefix(root, path+".") {
				return true
			}
		}
	}
	return false
}

func (m *Manager) loggingPolicies() map[string]logger.Policy {
	out := map[string]logger.Policy{}
	for _, e := range m.logging.engines {
		out[e.Name] = e.Runtime.Policy()
	}
	return out
}

func (m *Manager) LogSnapshot() (LogControlSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.logging == nil {
		return LogControlSnapshot{}, errors.New("live log control is not configured on this component")
	}
	c := m.logging
	s := LogControlSnapshot{RefreshIntervalMS: m.policy.LogControl.RefreshInterval.Milliseconds(), Instance: m.instance, Role: m.role, Process: c.process, Revision: c.revision, ConfigRevision: m.revision, ExpiresAt: c.expires, MaxOverrideDuration: m.policy.LogControl.MaxOverrideDuration.String(), Engines: []LogEngineView{}, Audit: []LogAudit{}, LastError: c.lastError}
	for _, e := range c.engines {
		s.Engines = append(s.Engines, LogEngineView{Name: e.Name, LevelPath: e.LevelPath, ModulesPath: e.ModulesPath, Modules: e.Runtime.Modules(), Configured: c.configured[e.Name], Effective: e.Runtime.Policy()})
	}
	entries, err := os.ReadDir(c.auditDir)
	if err != nil {
		s.LastError = strings.TrimSpace(s.LastError + " audit unavailable: " + err.Error())
		return s, nil
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if !strings.HasSuffix(entries[i].Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(c.auditDir, entries[i].Name()))
		if err != nil {
			s.LastError = strings.TrimSpace(s.LastError + " audit read failed: " + err.Error())
			return s, nil
		}
		var a LogAudit
		if err = json.Unmarshal(raw, &a); err != nil {
			s.LastError = strings.TrimSpace(s.LastError + " audit decode failed: " + err.Error())
			return s, nil
		}
		s.Audit = append(s.Audit, a)
		if len(s.Audit) >= m.policy.LogControl.AuditRecords {
			break
		}
	}
	return s, nil
}

func (m *Manager) ApplyLogging(token, csrf string, req LogChangeRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.authorizeLocked(token, csrf, req.ConfigRevision)
	if err != nil {
		return err
	}
	c := m.logging
	if c == nil {
		return errors.New("live log control unavailable")
	}
	if req.Process != c.process || req.Revision != c.revision {
		return errors.New("logging process/revision changed; refresh before applying")
	}
	if strings.TrimSpace(req.Reason) == "" || len(req.Reason) > m.policy.ReasonMaxBytes {
		return errors.New("change reason is empty or exceeds configured reason_max_bytes")
	}
	var expiry time.Time
	switch req.Mode {
	case "temporary":
		d, err := time.ParseDuration(req.Duration)
		if err != nil || d <= 0 || d > m.policy.LogControl.MaxOverrideDuration {
			return errors.New("temporary duration exceeds configured policy or is invalid")
		}
		expiry = m.now().Add(d)
	case "persist":
		if len(changesBetween(m.desired, l.Draft, m.parameters)) != 0 {
			return errors.New("discard or commit the pending startup draft before persisting logs")
		}
	case "restore":
		req.Engines = c.configured
	default:
		return errors.New("mode must be temporary, persist or restore")
	}
	if len(req.Engines) != len(c.engines) {
		return errors.New("complete engine policy is required")
	}
	next := cloneMap(m.desired)
	shared := map[string]string{}
	for _, e := range c.engines {
		p, ok := req.Engines[e.Name]
		if !ok {
			return fmt.Errorf("missing engine %s", e.Name)
		}
		if err := e.Runtime.Validate(p); err != nil {
			return err
		}
		if level, ok := shared[e.LevelPath]; ok && !strings.EqualFold(level, p.Level) {
			return fmt.Errorf("engines sharing %s must use the same component level", e.LevelPath)
		}
		shared[e.LevelPath] = p.Level
		if err := setValue(next, e.LevelPath, p.Level); err != nil {
			return err
		}
		modules := map[string]any{}
		for k, v := range p.Modules {
			modules[k] = v
		}
		if err := setValue(next, e.ModulesPath, modules); err != nil {
			return err
		}
	}
	raw, err := yaml.Marshal(next)
	if err != nil {
		return err
	}
	if err = m.validator(raw); err != nil {
		return fmt.Errorf("complete configuration rejected: %w", err)
	}
	canonical := next
	if m.canonicalize != nil {
		v, err := m.canonicalize(raw)
		if err != nil {
			return err
		}
		canonical, err = normalizeTyped(v)
		if err != nil {
			return err
		}
	}
	// One configuration authority: reject out-of-band writes, including those
	// made by another installation tool, before touching runtime or persistence.
	info, err := os.Lstat(m.configPath)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("startup file must remain a regular non-symlink file")
	}
	onDisk, err := os.ReadFile(m.configPath)
	if err != nil {
		return err
	}
	disk, err := normalizeYAML(onDisk)
	if err != nil {
		return err
	}
	if digestMap(disk) != digestMap(m.desired) {
		return errors.New("startup file changed outside this process; reconcile/restart before changing logging")
	}
	a, err := m.newLogAudit(l.Operator, req.Reason, req.Mode, req.Engines, expiry)
	if err != nil {
		return err
	}
	if err = m.writeLogAudit(a); err != nil {
		return fmt.Errorf("audit unavailable; policy unchanged: %w", err)
	}
	if err = m.publishLogging(req.Engines); err != nil {
		a.Status = "failed"
		a.Error = err.Error()
		auditErr := m.writeLogAudit(a)
		return errors.Join(err, auditErr)
	}
	if req.Mode == "persist" {
		record := HistoryRecord{Revision: m.revision + 1, At: m.now().UTC(), Operator: l.Operator, Reason: req.Reason, Status: "staged", DesiredDigest: digestMap(next), Changes: changesBetween(m.desired, next, m.parameters)}
		err = m.persistCommit(&record, raw)
		if err != nil && record.Status != "committed" {
			rollback := m.publishLogging(a.Before)
			a.Status = "failed"
			a.Error = errors.Join(err, rollback).Error()
			return errors.Join(err, rollback, m.writeLogAudit(a))
		}
		m.desired = next
		m.desiredCanonical = canonical
		m.revision = record.Revision
		m.history = append(m.history, record)
		l.Draft = cloneMap(next)
		for _, e := range c.engines {
			c.configured[e.Name] = e.Runtime.Policy()
			v, _ := valueAt(canonical, e.LevelPath)
			_ = setValue(m.effective, e.LevelPath, v)
			v, _ = valueAt(canonical, e.ModulesPath)
			_ = setValue(m.effective, e.ModulesPath, v)
		}
	}
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.revision++
	c.expires = expiry
	c.lastError = ""
	a.Status = "applied"
	a.Revision = c.revision
	a.After = m.loggingPolicies()
	if !expiry.IsZero() {
		revision := c.revision
		c.timer = time.AfterFunc(time.Until(expiry), func() { m.expireLogging(revision) })
	}
	err = errors.Join(err, m.writeLogAudit(a))
	if err != nil {
		c.lastError = err.Error()
	}
	return err
}

func (m *Manager) publishLogging(policies map[string]logger.Policy) error {
	before := m.loggingPolicies()
	for i, e := range m.logging.engines {
		if err := e.Runtime.Apply(policies[e.Name]); err != nil {
			var rollback error
			for _, old := range m.logging.engines[:i] {
				rollback = errors.Join(rollback, old.Runtime.Apply(before[old.Name]))
			}
			return errors.Join(err, rollback)
		}
	}
	return nil
}

func (m *Manager) expireLogging(revision uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.logging
	if c == nil || c.revision != revision || c.expires.IsZero() {
		return
	}
	a, err := m.newLogAudit("component-timer", "temporary override expired", "expiry", c.configured, time.Time{})
	if err == nil {
		err = m.writeLogAudit(a)
	}
	// Restoration must not depend on a browser, lease, or writable audit disk.
	restoreErr := m.publishLogging(c.configured)
	if restoreErr == nil {
		c.revision++
		c.expires = time.Time{}
		c.timer = nil
	}
	if a.ID != "" {
		a.Status = "expired"
		a.Revision = c.revision
		a.After = m.loggingPolicies()
		if restoreErr != nil {
			a.Status = "restore-failed"
			a.Error = restoreErr.Error()
		}
		err = errors.Join(err, m.writeLogAudit(a))
	}
	if err = errors.Join(err, restoreErr); err != nil {
		c.lastError = err.Error()
	}
}

func (m *Manager) newLogAudit(operator, reason, mode string, after map[string]logger.Policy, expiry time.Time) (LogAudit, error) {
	id, err := randomHex(12)
	if err != nil {
		return LogAudit{}, err
	}
	now := m.now().UTC()
	return LogAudit{ID: now.Format("20060102T150405.000000000") + "-" + id, At: now, Process: m.logging.process, Revision: m.logging.revision, Operator: operator, Reason: reason, Mode: mode, Status: "requested", Before: m.loggingPolicies(), After: after, ExpiresAt: expiry}, nil
}

func (m *Manager) writeLogAudit(a LogAudit) error {
	// Separate from application sinks: OFF cannot suppress the change history.
	if err := writeJSONAtomic(filepath.Join(m.logging.auditDir, a.ID+".json"), a, privateStateFileMode); err != nil {
		return err
	}
	entries, err := os.ReadDir(m.logging.auditDir)
	if err != nil {
		return err
	}
	names := []string{}
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for len(names) > m.policy.LogControl.AuditRecords {
		if err := os.Remove(filepath.Join(m.logging.auditDir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}
