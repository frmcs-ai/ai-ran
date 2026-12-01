// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package configconsole owns the component-local desired/effective
// configuration transaction used by the private CU/DU maintenance consoles.
// It is an internal operational surface, not a 3GPP or O-RAN protocol.
package configconsole

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	// docs/configuration-architecture.md defines component-local desired
	// configuration history and authorization evidence as owner-private state.
	// These modes are security invariants; retention and sizing remain policy.
	privateStateDirectoryMode os.FileMode = 0o700
	privateStateFileMode      os.FileMode = 0o600
)

const (
	AuthoritySMO        = "smo"
	ActivationRestart   = "restart"
	ActivationRuntime   = "runtime"
	GovernanceLocal     = "local-deployment-policy"
	GovernanceLocalSpec = "local-spec"
)

var parameterPathPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+(?:\.[A-Za-z0-9_-]+)*$`)

// Policy is explicit deployment policy for one private maintenance console.
// It deliberately contains an allow-list: a field absent from Parameters is
// visible but cannot be changed locally.
type Policy struct {
	Enabled                       bool              `yaml:"enabled"`
	Authority                     string            `yaml:"authority"`
	HistoryDir                    string            `yaml:"history_dir"`
	MaintenanceCredentialFile     string            `yaml:"maintenance_credential_file"`
	MaintenanceCredentialMinBytes int               `yaml:"maintenance_credential_min_bytes"`
	LeaseMaxDuration              time.Duration     `yaml:"lease_max_duration"`
	HistoryRecords                int               `yaml:"history_records"`
	PrincipalMaxBytes             int               `yaml:"principal_max_bytes"`
	ReasonMaxBytes                int               `yaml:"reason_max_bytes"`
	Parameters                    []Parameter       `yaml:"parameters"`
	LogControl                    *LogControlPolicy `yaml:"log_control,omitempty"`
}

// Parameter describes one locally editable complete-config path.
type Parameter struct {
	Path        string `yaml:"path" json:"path"`
	Label       string `yaml:"label" json:"label"`
	Group       string `yaml:"group" json:"group"`
	Description string `yaml:"description" json:"description"`
	Activation  string `yaml:"activation" json:"activation"`
	Governance  string `yaml:"governance" json:"governance"`
	Reference   string `yaml:"reference" json:"reference"`
}

func (p Policy) Validate() error {
	if !p.Enabled {
		return nil
	}
	var errs []error
	if p.LogControl != nil {
		if p.LogControl.MaxOverrideDuration <= 0 || p.LogControl.MaxRequestBytes <= 0 || p.LogControl.AuditRecords < 2 || p.LogControl.FilePageMaxEntries <= 0 || p.LogControl.RefreshInterval < time.Millisecond {
			errs = append(errs, errors.New("log_control requires max_override_duration > 0, max_request_bytes > 0, audit_records >= 2, file_page_max_entries > 0 and refresh_interval >= 1ms"))
		}
	}
	if p.Authority != AuthoritySMO {
		errs = append(errs, fmt.Errorf("authority must be %q", AuthoritySMO))
	}
	if !absoluteDeploymentPath(p.HistoryDir) {
		errs = append(errs, errors.New("history_dir must be an absolute path"))
	}
	if !absoluteDeploymentPath(p.MaintenanceCredentialFile) {
		errs = append(errs, errors.New("maintenance_credential_file must be an absolute path"))
	}
	if p.LeaseMaxDuration <= 0 {
		errs = append(errs, errors.New("lease_max_duration must be greater than zero"))
	}
	if p.MaintenanceCredentialMinBytes <= 0 || p.HistoryRecords <= 0 || p.PrincipalMaxBytes <= 0 || p.ReasonMaxBytes <= 0 {
		errs = append(errs, errors.New("maintenance_credential_min_bytes, history_records, principal_max_bytes, and reason_max_bytes must be greater than zero"))
	}
	if len(p.Parameters) == 0 {
		errs = append(errs, errors.New("parameters must contain at least one editable path"))
	}
	seen := make(map[string]struct{}, len(p.Parameters))
	for i, parameter := range p.Parameters {
		prefix := fmt.Sprintf("parameters[%d]", i)
		if !parameterPathPattern.MatchString(parameter.Path) {
			errs = append(errs, fmt.Errorf("%s.path must be a dot-separated configuration path", prefix))
		}
		if _, ok := seen[parameter.Path]; ok {
			errs = append(errs, fmt.Errorf("%s.path %q is duplicated", prefix, parameter.Path))
		}
		seen[parameter.Path] = struct{}{}
		if strings.TrimSpace(parameter.Label) == "" || strings.TrimSpace(parameter.Group) == "" ||
			strings.TrimSpace(parameter.Description) == "" || strings.TrimSpace(parameter.Reference) == "" {
			errs = append(errs, fmt.Errorf("%s requires label, group, description, and reference", prefix))
		}
		if parameter.Activation != ActivationRestart && !(parameter.Activation == ActivationRuntime && p.LogControl != nil && (parameter.Path == "log_level" || parameter.Path == "log_module_levels" || parameter.Path == "c_log_module_levels")) {
			errs = append(errs, fmt.Errorf("%s.activation must be %q", prefix, ActivationRestart))
		}
		if parameter.Governance != GovernanceLocal && parameter.Governance != GovernanceLocalSpec {
			errs = append(errs, fmt.Errorf("%s.governance must be %q or %q", prefix, GovernanceLocal, GovernanceLocalSpec))
		}
		if secretPath(parameter.Path) {
			errs = append(errs, fmt.Errorf("%s.path %q is secret-shaped and cannot be edited in the GUI", prefix, parameter.Path))
		}
	}
	return errors.Join(errs...)
}

// Policy documents are validated on developer and CI hosts that may differ
// from the deployment OS. Accept POSIX-rooted paths as well as paths absolute
// for the current host; Manager.New performs the actual host filesystem checks.
func absoluteDeploymentPath(path string) bool {
	path = strings.TrimSpace(path)
	return path != "" && (filepath.IsAbs(path) || strings.HasPrefix(path, "/"))
}

func secretPath(path string) bool {
	parts := strings.Split(strings.ToLower(strings.ReplaceAll(path, "-", "_")), ".")
	key := parts[len(parts)-1]
	if strings.Contains(key, "password") || strings.Contains(key, "secret") ||
		strings.Contains(key, "credential") {
		return true
	}
	if strings.Contains(key, "token") {
		return !strings.HasSuffix(key, "_file") && !strings.HasSuffix(key, "_path")
	}
	return key == "key" || strings.HasSuffix(key, "_key")
}
