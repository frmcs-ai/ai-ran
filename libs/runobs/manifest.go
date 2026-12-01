// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package runobs

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

const ManifestSchemaVersion = "mmt.gnb.run-manifest/v1"

type Manifest struct {
	SchemaVersion       string            `json:"schema_version"`
	RunID               string            `json:"run_id"`
	GNBID               string            `json:"gnb_id"`
	StartedAt           time.Time         `json:"started_at"`
	EndedAt             *time.Time        `json:"ended_at,omitempty"`
	Status              string            `json:"status"`
	CaptureConfigSHA256 string            `json:"capture_config_sha256"`
	ConfigSHA256        map[string]string `json:"config_sha256"`
	Components          []Component       `json:"components"`
	Artifacts           []Artifact        `json:"artifacts"`
	Dissectors          []Dissector       `json:"dissectors"`
}

type Component struct {
	Name      string `json:"name"`
	Role      string `json:"role"`
	CommitSHA string `json:"commit_sha"`
}

type Artifact struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Path      string `json:"path"`
	SHA256    string `json:"sha256"`
	SizeBytes int64  `json:"size_bytes"`
	MediaType string `json:"media_type"`
}

func (m Manifest) Validate() error {
	var errs []error
	if m.SchemaVersion != ManifestSchemaVersion {
		errs = append(errs, fmt.Errorf("schema_version must equal %q", ManifestSchemaVersion))
	}
	if !namePattern.MatchString(m.RunID) || strings.TrimSpace(m.GNBID) == "" || m.StartedAt.IsZero() {
		errs = append(errs, errors.New("run_id, gnb_id, and started_at are required"))
	}
	if m.Status != "running" && m.Status != "passed" && m.Status != "failed" && m.Status != "aborted" {
		errs = append(errs, errors.New("status must be running, passed, failed, or aborted"))
	}
	if m.Status == "running" && m.EndedAt != nil {
		errs = append(errs, errors.New("running manifest must not have ended_at"))
	}
	if m.Status != "running" && m.EndedAt == nil {
		errs = append(errs, errors.New("terminal manifest requires ended_at"))
	}
	if m.EndedAt != nil && m.EndedAt.Before(m.StartedAt) {
		errs = append(errs, errors.New("ended_at must not precede started_at"))
	}
	if !sha256Pattern.MatchString(m.CaptureConfigSHA256) {
		errs = append(errs, errors.New("capture_config_sha256 is required"))
	}
	if len(m.ConfigSHA256) == 0 || len(m.Components) == 0 {
		errs = append(errs, errors.New("config_sha256 and components must not be empty"))
	}
	for name, digest := range m.ConfigSHA256 {
		if !namePattern.MatchString(name) || !sha256Pattern.MatchString(digest) {
			errs = append(errs, errors.New("config_sha256 contains an invalid name or digest"))
		}
	}
	for i, component := range m.Components {
		if !namePattern.MatchString(component.Name) || strings.TrimSpace(component.Role) == "" || strings.TrimSpace(component.CommitSHA) == "" {
			errs = append(errs, fmt.Errorf("components[%d] requires name, role, and commit_sha", i))
		}
	}
	for i, artifact := range m.Artifacts {
		if !namePattern.MatchString(artifact.Name) || strings.TrimSpace(artifact.Kind) == "" || !isAbsolute(artifact.Path) || !sha256Pattern.MatchString(artifact.SHA256) || artifact.SizeBytes < 0 || strings.TrimSpace(artifact.MediaType) == "" {
			errs = append(errs, fmt.Errorf("artifacts[%d] is incomplete or invalid", i))
		}
	}
	return errors.Join(errs...)
}
