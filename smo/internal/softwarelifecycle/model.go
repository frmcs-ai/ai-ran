// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package softwarelifecycle implements the SMO-side release-executor contract
// and the host-local activation contract.  These types intentionally mirror
// the BSS/OSS mmt.release-manifest/v1 and mmt.deployment-plan/v1 wire schemas.
// Deployment policy is not a 3GPP protocol claim; protocol implementations
// remain governed by the specifications checked into this repository.
package softwarelifecycle

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	ReleaseManifestSchema = "mmt.release-manifest/v1"
	DeploymentPlanSchema  = "mmt.deployment-plan/v1"
	ExecutionSchema       = "mmt.deployment-execution/v1"
	InventorySchema       = "mmt.software-inventory/v1"
	DispatchSchema        = ExecutionSchema
	GateObservationSchema = "mmt.release-gate-observation/v1"
)

var (
	idPattern     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	digestPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	gnbIDPattern  = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)
)

type EvidenceRef struct {
	URI    string `json:"uri"`
	SHA256 string `json:"sha256"`
}

type SignatureRef struct {
	Kind   string `json:"kind"`
	URI    string `json:"uri"`
	SHA256 string `json:"sha256"`
}

type SpecEvidence struct {
	Document string `json:"document"`
	Version  string `json:"version"`
	RepoPath string `json:"repoPath"`
	SHA256   string `json:"sha256"`
}

type Artifact struct {
	Name           string       `json:"name"`
	Role           string       `json:"role"`
	Kind           string       `json:"kind"`
	URI            string       `json:"uri"`
	Digest         string       `json:"digest"`
	Signature      SignatureRef `json:"signature"`
	SBOM           EvidenceRef  `json:"sbom"`
	Provenance     EvidenceRef  `json:"provenance"`
	ConfigSchema   string       `json:"configSchema"`
	StateSchema    string       `json:"stateSchema"`
	SourceCommit   string       `json:"sourceCommit"`
	PatchSetSHA256 string       `json:"patchSetSHA256"`
}

type ReleaseManifest struct {
	SchemaVersion string         `json:"schemaVersion"`
	ID            string         `json:"id"`
	Version       string         `json:"version"`
	Product       string         `json:"product"`
	CreatedAt     string         `json:"createdAt"`
	CreatedBy     string         `json:"createdBy"`
	Artifacts     []Artifact     `json:"artifacts"`
	Specs         []SpecEvidence `json:"specs"`
	Notes         string         `json:"notes,omitempty"`
}

func (m ReleaseManifest) Validate() error {
	if m.SchemaVersion != ReleaseManifestSchema || !idPattern.MatchString(m.ID) ||
		!idPattern.MatchString(m.Version) || !idPattern.MatchString(m.Product) {
		return errors.New("invalid release manifest schema or identity")
	}
	if strings.TrimSpace(m.CreatedBy) == "" {
		return errors.New("createdBy is required")
	}
	if _, err := time.Parse(time.RFC3339, m.CreatedAt); err != nil {
		return errors.New("createdAt must be RFC3339")
	}
	if len(m.Artifacts) == 0 || len(m.Specs) == 0 {
		return errors.New("artifacts and local specification evidence are required")
	}
	seen := map[string]bool{}
	for index, artifact := range m.Artifacts {
		if err := artifact.Validate(); err != nil {
			return fmt.Errorf("artifacts[%d]: %w", index, err)
		}
		if seen[artifact.Name] {
			return fmt.Errorf("duplicate artifact name %q", artifact.Name)
		}
		seen[artifact.Name] = true
	}
	for index, spec := range m.Specs {
		if strings.TrimSpace(spec.Document) == "" || strings.TrimSpace(spec.Version) == "" ||
			!strings.HasPrefix(spec.RepoPath, "specs/") || path.Clean(spec.RepoPath) != spec.RepoPath ||
			strings.Contains(spec.RepoPath, `\`) || !digestPattern.MatchString(spec.SHA256) {
			return fmt.Errorf("specs[%d] must identify a checked-in specs/ path and pinned SHA-256", index)
		}
	}
	return nil
}

func (a Artifact) Validate() error {
	if !idPattern.MatchString(a.Name) || !idPattern.MatchString(a.Role) ||
		(a.Kind != "oci" && a.Kind != "archive") || !digestPattern.MatchString(a.Digest) {
		return errors.New("artifact identity, kind or digest is invalid")
	}
	parsed, err := url.Parse(a.URI)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("artifact URI must be absolute and immutable")
	}
	if a.Kind == "oci" {
		if parsed.Scheme != "oci" || !strings.HasSuffix(a.URI, "@"+a.Digest) {
			return errors.New("OCI URI must end in its immutable digest")
		}
	} else if parsed.Scheme != "https" && parsed.Scheme != "s3" {
		return errors.New("archive URI must use https:// or s3://")
	}
	if a.Signature.Kind != "cosign-bundle" && a.Signature.Kind != "cms-detached" {
		return errors.New("signature kind must be cosign-bundle or cms-detached")
	}
	for label, evidence := range map[string]EvidenceRef{
		"signature": {URI: a.Signature.URI, SHA256: a.Signature.SHA256},
		"sbom":      a.SBOM, "provenance": a.Provenance,
	} {
		if err := validateEvidence(evidence); err != nil {
			return fmt.Errorf("%s: %w", label, err)
		}
	}
	if !idPattern.MatchString(a.ConfigSchema) || !idPattern.MatchString(a.StateSchema) ||
		strings.TrimSpace(a.SourceCommit) == "" || !digestPattern.MatchString(a.PatchSetSHA256) {
		return errors.New("config/state schema, source commit and patch-set digest are required")
	}
	return nil
}

func validateEvidence(e EvidenceRef) error {
	parsed, err := url.Parse(e.URI)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		(parsed.Scheme != "https" && parsed.Scheme != "s3" && parsed.Scheme != "oci") || !digestPattern.MatchString(e.SHA256) {
		return errors.New("evidence must use a supported absolute URI and pinned SHA-256")
	}
	return nil
}

type Target struct {
	Kind     string   `json:"kind"`
	DomainID string   `json:"domainId"`
	IDs      []string `json:"ids"`
}

func (t Target) Validate() error {
	if t.Kind != "gnb" || !idPattern.MatchString(t.DomainID) || len(t.IDs) == 0 {
		return errors.New("SMO release targets must be explicit gnb targets")
	}
	seen := map[string]bool{}
	for _, id := range t.IDs {
		if !gnbIDPattern.MatchString(id) || seen[id] {
			return errors.New("gNB IDs must be unique canonical decimal identifiers")
		}
		seen[id] = true
	}
	return nil
}

type MaintenanceWindow struct {
	NotBefore string `json:"notBefore"`
	NotAfter  string `json:"notAfter"`
}
type RolloutPolicy struct {
	CanaryCount int  `json:"canaryCount"`
	WaveSize    int  `json:"waveSize"`
	MaxParallel int  `json:"maxParallel"`
	AutoPromote bool `json:"autoPromote"`
}
type GatePolicy struct {
	RequirePreflight bool     `json:"requirePreflight"`
	RequireSnapshot  bool     `json:"requireSnapshot"`
	Interfaces       []string `json:"interfaces"`
	RequireOneUE     bool     `json:"requireOneUE"`
	SoakSeconds      int      `json:"soakSeconds"`
	MaxErrorRate     float64  `json:"maxErrorRate"`
	MaxActiveFaults  int      `json:"maxActiveFaults"`
}
type RollbackPolicy struct {
	OnGateFailure   bool `json:"onGateFailure"`
	RestoreSnapshot bool `json:"restoreSnapshot"`
	DeadlineSeconds int  `json:"deadlineSeconds"`
}
type Approval struct {
	ApprovedBy string `json:"approvedBy"`
	ApprovedAt string `json:"approvedAt"`
	Reason     string `json:"reason"`
}

type DeploymentPlan struct {
	SchemaVersion string            `json:"schemaVersion"`
	ID            string            `json:"id"`
	ManifestID    string            `json:"manifestId"`
	ExecutorID    string            `json:"executorId"`
	Targets       []Target          `json:"targets"`
	Window        MaintenanceWindow `json:"window"`
	Rollout       RolloutPolicy     `json:"rollout"`
	Gates         GatePolicy        `json:"gates"`
	Rollback      RollbackPolicy    `json:"rollback"`
	ChangeRef     string            `json:"changeRef"`
	CreatedBy     string            `json:"createdBy"`
	CreatedAt     string            `json:"createdAt"`
	Approval      *Approval         `json:"approval,omitempty"`
}

func (p DeploymentPlan) Validate() error {
	if p.SchemaVersion != DeploymentPlanSchema || !idPattern.MatchString(p.ID) ||
		!idPattern.MatchString(p.ManifestID) || !idPattern.MatchString(p.ExecutorID) {
		return errors.New("invalid deployment plan schema or identity")
	}
	if p.Approval == nil || strings.TrimSpace(p.Approval.ApprovedBy) == "" ||
		strings.TrimSpace(p.CreatedBy) == "" || strings.TrimSpace(p.ChangeRef) == "" {
		return errors.New("approved deployment plan, creator and change reference are required")
	}
	start, startErr := time.Parse(time.RFC3339, p.Window.NotBefore)
	end, endErr := time.Parse(time.RFC3339, p.Window.NotAfter)
	if startErr != nil || endErr != nil || !end.After(start) {
		return errors.New("maintenance window must be a valid increasing RFC3339 interval")
	}
	if len(p.Targets) == 0 {
		return errors.New("at least one explicit target is required")
	}
	for index, target := range p.Targets {
		if err := target.Validate(); err != nil {
			return fmt.Errorf("targets[%d]: %w", index, err)
		}
	}
	if p.Rollout.CanaryCount <= 0 || p.Rollout.WaveSize <= 0 || p.Rollout.MaxParallel <= 0 ||
		!p.Gates.RequirePreflight || !p.Gates.RequireSnapshot || len(p.Gates.Interfaces) == 0 ||
		p.Gates.SoakSeconds <= 0 || p.Gates.MaxErrorRate < 0 || p.Gates.MaxErrorRate > 1 || p.Gates.MaxActiveFaults < 0 ||
		!p.Rollback.OnGateFailure || p.Rollback.DeadlineSeconds <= 0 {
		return errors.New("rollout, mandatory gates and rollback policy are incomplete")
	}
	return nil
}

func (p DeploymentPlan) TargetIDs(domainID string) ([]string, error) {
	seen := map[string]bool{}
	ids := []string{}
	for _, target := range p.Targets {
		if target.DomainID != domainID {
			return nil, fmt.Errorf("target domain %q does not match configured domain %q", target.DomainID, domainID)
		}
		for _, id := range target.IDs {
			if !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	sort.Strings(ids)
	return ids, nil
}

type DispatchRequest struct {
	SchemaVersion string          `json:"schemaVersion"`
	ExecutionID   string          `json:"executionId"`
	Manifest      ReleaseManifest `json:"manifest"`
	Plan          DeploymentPlan  `json:"plan"`
}
type ExecutionEvent struct {
	At      string `json:"at"`
	State   string `json:"state"`
	Target  string `json:"target,omitempty"`
	Message string `json:"message"`
}
type ExecutorStatus struct {
	SchemaVersion string           `json:"schemaVersion"`
	ExternalRef   string           `json:"externalRef"`
	State         string           `json:"state"`
	Events        []ExecutionEvent `json:"events"`
}
type InstalledComponent struct {
	Role    string `json:"role"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}
type SoftwareInventoryItem struct {
	Kind               string               `json:"kind"`
	DomainID           string               `json:"domainId"`
	ID                 string               `json:"id"`
	DesiredManifestID  string               `json:"desiredManifestId"`
	ObservedManifestID string               `json:"observedManifestId"`
	Health             string               `json:"health"`
	Drift              bool                 `json:"drift"`
	LastObservedAt     string               `json:"lastObservedAt"`
	Components         []InstalledComponent `json:"components"`
}
type InventoryDocument struct {
	SchemaVersion string                  `json:"schemaVersion"`
	Items         []SoftwareInventoryItem `json:"items"`
}

type GateObservation struct {
	SchemaVersion string  `json:"schemaVersion"`
	ObservedAt    string  `json:"observedAt"`
	Healthy       bool    `json:"healthy"`
	Interface     string  `json:"interface,omitempty"`
	ActiveUEs     int     `json:"activeUEs"`
	ErrorRate     float64 `json:"errorRate"`
	ActiveFaults  int     `json:"activeFaults"`
}

func validateState(state string) bool {
	switch state {
	case "VALIDATING", "STAGING", "CANARY", "SOAKING", "PROGRESSING", "PAUSED", "COMPLETED", "ROLLING_BACK", "ROLLED_BACK", "FAILED", "ABORTED":
		return true
	default:
		return false
	}
}

func terminalState(state string) bool {
	return state == "COMPLETED" || state == "ROLLED_BACK" || state == "FAILED" || state == "ABORTED"
}
