// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package observability collects the explicitly configured operational
// surfaces of the SMO, O-CU, O-DU, and Near-RT RIC into one normalized view.
//
// The polling cadence, limits, component identities, gNB associations, URLs,
// and credentials are local deployment policy. They are deliberately not
// inferred from component roles and are not presented as 3GPP/O-RAN defaults.
package observability

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	SourceHTTP     = "http"
	SourceLocal    = "local"
	ScopeGNB       = "gnb"
	ScopeRICDomain = "ric-domain"
	ScopeEstate    = "estate"
)

var targetNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Config owns every runtime choice made by the collector.
type Config struct {
	Enable           bool          `yaml:"enable"`
	PollInterval     time.Duration `yaml:"poll_interval"`
	RequestTimeout   time.Duration `yaml:"request_timeout"`
	ResponseMaxBytes int64         `yaml:"response_max_bytes"`
	LogEntries       int           `yaml:"log_entries"`
	Targets          []Target      `yaml:"targets"`
}

// Target describes one component's operator-facing telemetry contract.
// Scope and GNBIDs are deployment-owned relationships. An empty GNBIDs list
// makes a target estate-only; it is never implicitly attached to every gNB.
type Target struct {
	Name               string   `yaml:"name"`
	Role               string   `yaml:"role"`
	Scope              string   `yaml:"scope"`
	Source             string   `yaml:"source"`
	GNBIDs             []string `yaml:"gnb_ids"`
	SnapshotURL        string   `yaml:"snapshot_url"`
	EffectiveConfigURL string   `yaml:"effective_config_url"`
	// OperatorURL is projected from canonical topology for the authenticated
	// dashboard's topology-scoped local-config proxy. The collector never
	// fetches it as an observability source.
	OperatorURL     string `yaml:"operator_url"`
	BearerTokenFile string `yaml:"bearer_token_file"`
}

// Validate rejects incomplete or ambiguous runtime policy before listeners
// start. Endpoint paths are never synthesized from Role.
func (c Config) Validate() error {
	if !c.Enable {
		return nil
	}
	errs := c.validatePolicy()
	if len(c.Targets) == 0 {
		errs = append(errs, errors.New("targets must contain at least one component"))
	}
	seen := make(map[string]struct{}, len(c.Targets))
	for i, target := range c.Targets {
		prefix := fmt.Sprintf("targets[%d]", i)
		if err := target.validate(prefix); err != nil {
			errs = append(errs, err)
		}
		if _, ok := seen[target.Name]; ok {
			errs = append(errs, fmt.Errorf("%s.name %q is duplicated", prefix, target.Name))
		}
		seen[target.Name] = struct{}{}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// ValidatePolicy validates collector runtime limits without requiring the
// desired component list. The topology registry supplies that list after the
// SMO configuration document has been decoded; there is no second target
// source or role-based endpoint synthesis.
func (c Config) ValidatePolicy() error {
	if !c.Enable {
		return nil
	}
	if errs := c.validatePolicy(); len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (c Config) validatePolicy() []error {
	var errs []error
	if c.PollInterval <= 0 {
		errs = append(errs, errors.New("poll_interval must be greater than zero"))
	}
	if c.RequestTimeout <= 0 {
		errs = append(errs, errors.New("request_timeout must be greater than zero"))
	}
	if c.ResponseMaxBytes <= 0 {
		errs = append(errs, errors.New("response_max_bytes must be greater than zero"))
	}
	if c.LogEntries <= 0 {
		errs = append(errs, errors.New("log_entries must be greater than zero"))
	}
	return errs
}

// ValidateTarget validates one dynamically reconciled topology component.
func ValidateTarget(target Target) error {
	return target.validate("target")
}

func (target Target) validate(prefix string) error {
	var errs []error
	if strings.TrimSpace(target.Name) == "" {
		errs = append(errs, fmt.Errorf("%s.name is required", prefix))
	} else if !targetNamePattern.MatchString(target.Name) {
		errs = append(errs, fmt.Errorf("%s.name must contain only letters, digits, dot, underscore, or hyphen", prefix))
	}
	if strings.TrimSpace(target.Role) == "" {
		errs = append(errs, fmt.Errorf("%s.role is required", prefix))
	}
	switch target.Scope {
	case ScopeGNB, ScopeRICDomain, ScopeEstate:
	default:
		errs = append(errs, fmt.Errorf("%s.scope must be %q, %q, or %q", prefix, ScopeGNB, ScopeRICDomain, ScopeEstate))
	}
	seenGNBIDs := make(map[string]struct{}, len(target.GNBIDs))
	for j, id := range target.GNBIDs {
		if strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) {
			errs = append(errs, fmt.Errorf("%s.gnb_ids[%d] must be a non-empty trimmed identifier", prefix, j))
			continue
		}
		if _, ok := seenGNBIDs[id]; ok {
			errs = append(errs, fmt.Errorf("%s.gnb_ids contains duplicate %q", prefix, id))
		}
		seenGNBIDs[id] = struct{}{}
	}
	switch target.Source {
	case SourceLocal:
		if target.SnapshotURL != "" || target.EffectiveConfigURL != "" || target.BearerTokenFile != "" {
			errs = append(errs, fmt.Errorf("%s local source cannot configure snapshot_url, effective_config_url, or credentials", prefix))
		}
	case SourceHTTP:
		if target.SnapshotURL == "" {
			errs = append(errs, fmt.Errorf("%s.snapshot_url is required for http source", prefix))
		}
		for name, raw := range map[string]string{
			"snapshot_url": target.SnapshotURL, "effective_config_url": target.EffectiveConfigURL,
		} {
			if raw == "" {
				continue
			}
			u, err := url.Parse(raw)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				errs = append(errs, fmt.Errorf("%s.%s must be an absolute http(s) URL", prefix, name))
			}
		}
	default:
		errs = append(errs, fmt.Errorf("%s.source must be %q or %q", prefix, SourceHTTP, SourceLocal))
	}
	if target.OperatorURL != "" {
		u, err := url.Parse(target.OperatorURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			errs = append(errs, fmt.Errorf("%s.operator_url must be an absolute http(s) URL", prefix))
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}
