// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package configconsole

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/effectiveconfig"
	"gopkg.in/yaml.v3"
)

// Validator must strictly decode and run the same role-specific validation
// used before component startup.
type Validator func(completeYAML []byte) error

// Canonicalizer decodes a complete document to the same typed structure the
// component runs. It removes representational differences such as 60s versus
// 1m0s and omitted role-irrelevant zero fields from restart decisions.
type Canonicalizer func(completeYAML []byte) (any, error)

type Options struct {
	Policy       Policy
	ConfigPath   string
	Instance     string
	Role         string
	Effective    any
	Validator    Validator
	Canonicalize Canonicalizer
	Now          func() time.Time
}

type Manager struct {
	mu sync.RWMutex

	policy           Policy
	configPath       string
	instance         string
	role             string
	validator        Validator
	canonicalize     Canonicalizer
	now              func() time.Time
	credential       [sha256.Size]byte
	effective        map[string]any
	desired          map[string]any
	desiredCanonical map[string]any
	revision         uint64
	history          []HistoryRecord
	parameters       map[string]Parameter
	activeLease      *lease
	lastApplyErr     string
	logging          *logControl
	logStorage       *logStorage
}

type lease struct {
	ID              string
	Operator        string
	Reason          string
	ExpiresAt       time.Time
	TokenHash       [sha256.Size]byte
	CSRFHash        [sha256.Size]byte
	Draft           map[string]any
	ValidationError string
}

type LeaseGrant struct {
	ID        string    `json:"id"`
	Token     string    `json:"token"`
	CSRF      string    `json:"csrf"`
	Operator  string    `json:"operator"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expires_at"`
}

type LeaseView struct {
	ID        string    `json:"id"`
	Operator  string    `json:"operator"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expires_at"`
	CSRF      string    `json:"-"`
}

type Field struct {
	Path          string     `json:"path"`
	EffectiveJSON string     `json:"effective_json"`
	DesiredJSON   string     `json:"desired_json"`
	DraftJSON     string     `json:"draft_json,omitempty"`
	Editable      bool       `json:"editable"`
	Pending       bool       `json:"pending"`
	DraftChanged  bool       `json:"draft_changed"`
	Parameter     *Parameter `json:"parameter,omitempty"`
}

type Snapshot struct {
	SchemaVersion        string          `json:"schema_version"`
	Instance             string          `json:"instance"`
	Role                 string          `json:"role"`
	Authority            string          `json:"authority"`
	Revision             uint64          `json:"revision"`
	EffectiveDigest      string          `json:"effective_digest_sha256"`
	DesiredDigest        string          `json:"desired_digest_sha256"`
	RestartRequired      bool            `json:"restart_required"`
	LastApplyError       string          `json:"last_apply_error,omitempty"`
	DraftValidationError string          `json:"draft_validation_error,omitempty"`
	Lease                *LeaseView      `json:"lease,omitempty"`
	Fields               []Field         `json:"fields"`
	History              []HistoryRecord `json:"history"`
}

type HistoryRecord struct {
	Revision      uint64    `json:"revision"`
	At            time.Time `json:"at"`
	Operator      string    `json:"operator"`
	Reason        string    `json:"reason"`
	Status        string    `json:"status"`
	DesiredDigest string    `json:"desired_digest_sha256"`
	ConfigVersion string    `json:"config_version"`
	Error         string    `json:"error,omitempty"`
	Changes       []Change  `json:"changes"`
}

type Change struct {
	Path string `json:"path"`
	From string `json:"from"`
	To   string `json:"to"`
}

const SnapshotSchemaVersion = "mmt.gnb.local-config-console/v1"

func New(options Options) (*Manager, error) {
	if err := options.Policy.Validate(); err != nil {
		return nil, fmt.Errorf("local config console: policy: %w", err)
	}
	if !options.Policy.Enabled {
		return nil, errors.New("local config console: policy is disabled")
	}
	if strings.TrimSpace(options.ConfigPath) == "" || !filepath.IsAbs(options.ConfigPath) {
		return nil, errors.New("local config console: config path must be absolute")
	}
	configInfo, err := os.Lstat(options.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("local config console: inspect config path: %w", err)
	}
	if configInfo.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("local config console: config path must not be a symbolic link")
	}
	if strings.TrimSpace(options.Instance) == "" || strings.TrimSpace(options.Role) == "" {
		return nil, errors.New("local config console: instance and role are required")
	}
	if options.Effective == nil || options.Validator == nil {
		return nil, errors.New("local config console: effective config and validator are required")
	}
	if options.Now == nil {
		options.Now = time.Now
	}
	credentialInfo, err := os.Lstat(options.Policy.MaintenanceCredentialFile)
	if err != nil || !credentialInfo.Mode().IsRegular() || credentialInfo.Mode()&os.ModeSymlink != 0 || credentialInfo.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("local config console: maintenance credential must be an owner-only regular non-symlink file")
	}
	credentialRaw, err := os.ReadFile(options.Policy.MaintenanceCredentialFile)
	if err != nil {
		return nil, fmt.Errorf("local config console: maintenance credential: %w", err)
	}
	credentialText := strings.TrimSpace(string(credentialRaw))
	if len(credentialText) < options.Policy.MaintenanceCredentialMinBytes {
		return nil, fmt.Errorf("local config console: maintenance credential must contain at least %d bytes", options.Policy.MaintenanceCredentialMinBytes)
	}
	desiredRaw, err := os.ReadFile(options.ConfigPath)
	if err != nil {
		return nil, fmt.Errorf("local config console: desired config: %w", err)
	}
	if err := options.Validator(desiredRaw); err != nil {
		return nil, fmt.Errorf("local config console: current desired config is invalid: %w", err)
	}
	desired, err := normalizeYAML(desiredRaw)
	if err != nil {
		return nil, fmt.Errorf("local config console: normalize desired: %w", err)
	}
	desiredCanonical := desired
	if options.Canonicalize != nil {
		canonical, err := options.Canonicalize(desiredRaw)
		if err != nil {
			return nil, fmt.Errorf("local config console: canonicalize desired: %w", err)
		}
		desiredCanonical, err = normalizeTyped(canonical)
		if err != nil {
			return nil, fmt.Errorf("local config console: normalize canonical desired: %w", err)
		}
	}
	effective, err := normalizeTyped(options.Effective)
	if err != nil {
		return nil, fmt.Errorf("local config console: normalize effective: %w", err)
	}
	parameters := make(map[string]Parameter, len(options.Policy.Parameters))
	for _, parameter := range options.Policy.Parameters {
		if _, ok := valueAt(desired, parameter.Path); !ok {
			return nil, fmt.Errorf("local config console: editable path %q is absent from desired config", parameter.Path)
		}
		parameters[parameter.Path] = parameter
	}
	if err := os.MkdirAll(options.Policy.HistoryDir, privateStateDirectoryMode); err != nil {
		return nil, fmt.Errorf("local config console: history directory: %w", err)
	}
	historyInfo, err := os.Lstat(options.Policy.HistoryDir)
	if err != nil || !historyInfo.IsDir() || historyInfo.Mode()&os.ModeSymlink != 0 || historyInfo.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("local config console: history directory must be an owner-only non-symlink directory")
	}
	m := &Manager{
		policy: options.Policy, configPath: options.ConfigPath,
		instance: options.Instance, role: options.Role, validator: options.Validator,
		canonicalize: options.Canonicalize,
		now:          options.Now, credential: sha256.Sum256([]byte(credentialText)),
		effective: effective, desired: desired, desiredCanonical: desiredCanonical, parameters: parameters,
	}
	if err := m.loadHistory(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) Acquire(credential, operator, reason string, duration time.Duration) (LeaseGrant, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now().UTC()
	m.expireLeaseLocked(now)
	presentedCredential := hashText(strings.TrimSpace(credential))
	if subtle.ConstantTimeCompare(m.credential[:], presentedCredential[:]) != 1 {
		return LeaseGrant{}, errors.New("maintenance credential rejected")
	}
	operator = strings.TrimSpace(operator)
	reason = strings.TrimSpace(reason)
	if operator == "" || reason == "" {
		return LeaseGrant{}, errors.New("operator and reason are required")
	}
	if len(operator) > m.policy.PrincipalMaxBytes || len(reason) > m.policy.ReasonMaxBytes {
		return LeaseGrant{}, fmt.Errorf("operator/reason exceed configured bounds (%d/%d bytes)", m.policy.PrincipalMaxBytes, m.policy.ReasonMaxBytes)
	}
	if duration <= 0 || duration > m.policy.LeaseMaxDuration {
		return LeaseGrant{}, fmt.Errorf("lease duration must be greater than zero and no more than %s", m.policy.LeaseMaxDuration)
	}
	if m.activeLease != nil {
		return LeaseGrant{}, fmt.Errorf("maintenance lease %s is already held by %s until %s",
			m.activeLease.ID, m.activeLease.Operator, m.activeLease.ExpiresAt.Format(time.RFC3339))
	}
	token, err := randomHex(32)
	if err != nil {
		return LeaseGrant{}, err
	}
	csrf, err := randomHex(32)
	if err != nil {
		return LeaseGrant{}, err
	}
	id, err := randomHex(12)
	if err != nil {
		return LeaseGrant{}, err
	}
	expires := now.Add(duration)
	m.activeLease = &lease{
		ID: id, Operator: operator, Reason: reason, ExpiresAt: expires,
		TokenHash: sha256.Sum256([]byte(token)), CSRFHash: sha256.Sum256([]byte(csrf)),
		Draft: cloneMap(m.desired),
	}
	return LeaseGrant{ID: id, Token: token, CSRF: csrf, Operator: operator, Reason: reason, ExpiresAt: expires}, nil
}

func (m *Manager) Stage(token, csrf string, expectedRevision uint64, path, rawJSON string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.authorizeLocked(token, csrf, expectedRevision)
	if err != nil {
		return err
	}
	if _, ok := m.parameters[path]; !ok {
		return fmt.Errorf("path %q is not locally editable", path)
	}
	if m.loggingOwns(path) {
		return errors.New("logging policy is runtime-managed; use Log control")
	}
	if _, ok := valueAt(l.Draft, path); !ok {
		return fmt.Errorf("path %q is absent from the draft", path)
	}
	value, err := decodeJSONValue(rawJSON)
	if err != nil {
		return fmt.Errorf("%s: value must be valid JSON: %w", path, err)
	}
	next := cloneMap(l.Draft)
	if err := setValue(next, path, value); err != nil {
		return err
	}
	raw, err := yaml.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode complete draft: %w", err)
	}
	l.Draft = next
	l.ValidationError = ""
	if err := m.validator(raw); err != nil {
		l.ValidationError = err.Error()
	}
	return nil
}

func (m *Manager) Discard(token, csrf string, expectedRevision uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.authorizeLocked(token, csrf, expectedRevision)
	if err != nil {
		return err
	}
	l.Draft = cloneMap(m.desired)
	l.ValidationError = ""
	return nil
}

func (m *Manager) Commit(token, csrf string, expectedRevision uint64) (HistoryRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.authorizeLocked(token, csrf, expectedRevision)
	if err != nil {
		return HistoryRecord{}, err
	}
	changes := changesBetween(m.desired, l.Draft, m.parameters)
	for _, change := range changes {
		if m.loggingOwns(change.Path) {
			return HistoryRecord{}, errors.New("logging policy is runtime-managed; use Log control")
		}
	}
	if len(changes) == 0 {
		return HistoryRecord{}, errors.New("draft contains no changes")
	}
	raw, err := yaml.Marshal(l.Draft)
	if err != nil {
		return HistoryRecord{}, fmt.Errorf("encode complete draft: %w", err)
	}
	if err := m.validator(raw); err != nil {
		l.ValidationError = err.Error()
		return HistoryRecord{}, fmt.Errorf("complete draft rejected: %w", err)
	}
	l.ValidationError = ""
	desiredCanonical := l.Draft
	if m.canonicalize != nil {
		canonical, err := m.canonicalize(raw)
		if err != nil {
			l.ValidationError = err.Error()
			return HistoryRecord{}, fmt.Errorf("complete draft canonicalization rejected: %w", err)
		}
		desiredCanonical, err = normalizeTyped(canonical)
		if err != nil {
			return HistoryRecord{}, fmt.Errorf("normalize canonical draft: %w", err)
		}
	}
	nextRevision := m.revision + 1
	record := HistoryRecord{
		Revision: nextRevision, At: m.now().UTC(), Operator: l.Operator,
		Reason: l.Reason, Status: "staged", DesiredDigest: digestMap(l.Draft),
		Changes: changes,
	}
	if err := m.persistCommit(&record, raw); err != nil {
		m.lastApplyErr = err.Error()
		return HistoryRecord{}, err
	}
	m.desired = cloneMap(l.Draft)
	m.desiredCanonical = cloneMap(desiredCanonical)
	m.revision = nextRevision
	m.lastApplyErr = ""
	m.history = append(m.history, record)
	return record, nil
}

func (m *Manager) Release(token, csrf string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(csrf) == "" {
		return errors.New("maintenance CSRF token is required")
	}
	l, err := m.currentLeaseLocked(token, csrf)
	if err != nil {
		return err
	}
	if l == nil {
		return errors.New("maintenance lease is not active")
	}
	m.activeLease = nil
	return nil
}

func (m *Manager) Snapshot(token string) Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLeaseLocked(m.now().UTC())
	effectiveRedacted := m.redacted(m.effective)
	desiredRedacted := m.redacted(m.desired)
	var draftRedacted map[string]any
	var leaseView *LeaseView
	var draftValidationError string
	if l, err := m.currentLeaseLocked(token, ""); err == nil && l != nil {
		draftRedacted = m.redacted(l.Draft)
		leaseView = &LeaseView{ID: l.ID, Operator: l.Operator, Reason: l.Reason, ExpiresAt: l.ExpiresAt}
		draftValidationError = l.ValidationError
	}
	pending := changedParameterPaths(m.redacted(m.effective), m.redacted(m.desiredCanonical), m.parameters)
	fields := flattenFields(effectiveRedacted, desiredRedacted, draftRedacted, m.parameters, pending)
	for i := range fields {
		if m.loggingOwns(fields[i].Path) {
			fields[i].Editable = false
		}
	}
	history := append([]HistoryRecord(nil), m.history...)
	sort.Slice(history, func(i, j int) bool { return history[i].Revision > history[j].Revision })
	if len(history) > m.policy.HistoryRecords {
		history = history[:m.policy.HistoryRecords]
	}
	return Snapshot{
		SchemaVersion: SnapshotSchemaVersion, Instance: m.instance, Role: m.role,
		Authority: m.policy.Authority, Revision: m.revision,
		EffectiveDigest: digestMap(m.effective), DesiredDigest: digestMap(m.desired),
		RestartRequired: len(pending) != 0,
		LastApplyError:  m.lastApplyErr, DraftValidationError: draftValidationError,
		Lease: leaseView, Fields: fields, History: history,
	}
}

func (m *Manager) authorizeLocked(token, csrf string, expectedRevision uint64) (*lease, error) {
	if expectedRevision != m.revision {
		return nil, fmt.Errorf("configuration revision changed: expected %d, current %d", expectedRevision, m.revision)
	}
	if strings.TrimSpace(csrf) == "" {
		return nil, errors.New("maintenance CSRF token is required")
	}
	return m.currentLeaseLocked(token, csrf)
}

func (m *Manager) currentLeaseLocked(token, csrf string) (*lease, error) {
	m.expireLeaseLocked(m.now().UTC())
	if m.activeLease == nil {
		return nil, errors.New("maintenance lease is not active")
	}
	presentedToken := hashText(token)
	if subtle.ConstantTimeCompare(m.activeLease.TokenHash[:], presentedToken[:]) != 1 {
		return nil, errors.New("maintenance lease token rejected")
	}
	presentedCSRF := hashText(csrf)
	if csrf != "" && subtle.ConstantTimeCompare(m.activeLease.CSRFHash[:], presentedCSRF[:]) != 1 {
		return nil, errors.New("maintenance CSRF token rejected")
	}
	return m.activeLease, nil
}

func (m *Manager) expireLeaseLocked(now time.Time) {
	if m.activeLease != nil && !now.Before(m.activeLease.ExpiresAt) {
		m.activeLease = nil
	}
}

func (m *Manager) redacted(tree map[string]any) map[string]any {
	doc, err := effectiveconfig.Build(m.instance, m.role, tree)
	if err != nil {
		return map[string]any{}
	}
	return doc.Config
}

func hashText(value string) [sha256.Size]byte { return sha256.Sum256([]byte(value)) }

func randomHex(bytes int) (string, error) {
	raw := make([]byte, bytes)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("secure random: %w", err)
	}
	return hex.EncodeToString(raw), nil
}

func normalizeTyped(value any) (map[string]any, error) {
	raw, err := yaml.Marshal(value)
	if err != nil {
		return nil, err
	}
	return normalizeYAML(raw)
}

func normalizeYAML(raw []byte) (map[string]any, error) {
	var out map[string]any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		return nil, errors.New("configuration document is empty")
	}
	return out, nil
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = cloneConfigValue(value)
	}
	return out
}

// YAML normalization produces maps, slices and scalar values. A JSON round trip
// would turn integers into float64, losing uint64 precision and writing large
// timers in scientific notation. Preserve scalar types and copy containers.
func cloneConfigValue(value any) any {
	switch v := value.(type) {
	case map[string]any:
		return cloneMap(v)
	case map[any]any:
		out := make(map[any]any, len(v))
		for k, item := range v {
			out[k] = cloneConfigValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = cloneConfigValue(item)
		}
		return out
	default:
		return value
	}
}

func digestMap(in map[string]any) string {
	raw, _ := json.Marshal(in)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}

func valueAt(tree map[string]any, path string) (any, bool) {
	var current any = tree
	for _, part := range strings.Split(path, ".") {
		m, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func setValue(tree map[string]any, path string, value any) error {
	parts := strings.Split(path, ".")
	current := tree
	for _, part := range parts[:len(parts)-1] {
		next, ok := current[part].(map[string]any)
		if !ok {
			return fmt.Errorf("path %q traverses a non-object", path)
		}
		current = next
	}
	if _, ok := current[parts[len(parts)-1]]; !ok {
		return fmt.Errorf("path %q is absent", path)
	}
	current[parts[len(parts)-1]] = value
	return nil
}

func decodeJSONValue(raw string) (any, error) {
	decoder := json.NewDecoder(strings.NewReader(strings.TrimSpace(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, errors.New("trailing JSON value")
		}
		return nil, fmt.Errorf("trailing JSON data: %w", err)
	}
	return normalizeNumbers(value)
}

func normalizeNumbers(value any) (any, error) {
	switch typed := value.(type) {
	case json.Number:
		if strings.ContainsAny(string(typed), ".eE") {
			return typed.Float64()
		}
		return typed.Int64()
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			converted, err := normalizeNumbers(item)
			if err != nil {
				return nil, err
			}
			out[i] = converted
		}
		return out, nil
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			converted, err := normalizeNumbers(item)
			if err != nil {
				return nil, err
			}
			out[key] = converted
		}
		return out, nil
	default:
		return value, nil
	}
}

func jsonValue(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}

func flatten(tree map[string]any) map[string]string {
	out := make(map[string]string)
	var walk func(string, any)
	walk = func(path string, value any) {
		switch typed := value.(type) {
		case map[string]any:
			keys := make([]string, 0, len(typed))
			for key := range typed {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				next := key
				if path != "" {
					next = path + "." + key
				}
				walk(next, typed[key])
			}
		default:
			out[path] = jsonValue(value)
		}
	}
	walk("", tree)
	return out
}

// flattenWithParameters preserves the ordinary leaf view while also adding an
// exact JSON value for each allow-listed container path. This is required for
// complete map transactions such as log_module_levels: individual map keys
// are not an independently governed configuration surface.
func flattenWithParameters(tree map[string]any, parameters map[string]Parameter) map[string]string {
	out := flatten(tree)
	for path := range parameters {
		if value, ok := valueAt(tree, path); ok {
			out[path] = jsonValue(value)
		}
	}
	return out
}

func flattenFields(effective, desired, draft map[string]any, parameters map[string]Parameter, pending map[string]bool) []Field {
	effectiveFlat := flattenWithParameters(effective, parameters)
	desiredFlat := flattenWithParameters(desired, parameters)
	draftFlat := flattenWithParameters(draft, parameters)
	paths := make(map[string]struct{}, len(effectiveFlat)+len(desiredFlat))
	for path := range effectiveFlat {
		paths[path] = struct{}{}
	}
	for path := range desiredFlat {
		paths[path] = struct{}{}
	}
	ordered := make([]string, 0, len(paths))
	for path := range paths {
		ordered = append(ordered, path)
	}
	sort.Strings(ordered)
	fields := make([]Field, 0, len(ordered))
	for _, path := range ordered {
		parameter, editable := parameters[path]
		field := Field{
			Path: path, EffectiveJSON: effectiveFlat[path], DesiredJSON: desiredFlat[path],
			Editable: editable, Pending: pending[path],
		}
		if draft != nil {
			field.DraftJSON = draftFlat[path]
			field.DraftChanged = draftFlat[path] != desiredFlat[path]
		}
		if editable {
			copy := parameter
			field.Parameter = &copy
		}
		fields = append(fields, field)
	}
	return fields
}

func changedParameterPaths(before, after map[string]any, parameters map[string]Parameter) map[string]bool {
	beforeFlat := flattenWithParameters(before, parameters)
	afterFlat := flattenWithParameters(after, parameters)
	out := make(map[string]bool)
	for path := range parameters {
		if beforeFlat[path] != afterFlat[path] {
			out[path] = true
		}
	}
	return out
}

func changesBetween(before, after map[string]any, parameters map[string]Parameter) []Change {
	beforeRedacted := flattenWithParameters(before, parameters)
	afterRedacted := flattenWithParameters(after, parameters)
	changes := make([]Change, 0)
	for path := range parameters {
		if beforeRedacted[path] != afterRedacted[path] {
			changes = append(changes, Change{Path: path, From: beforeRedacted[path], To: afterRedacted[path]})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes
}
