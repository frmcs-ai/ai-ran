// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package softwarelifecycle

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	CoordinatorConfigSchema = "mmt.smo-release-coordinator-config/v1"
	AgentPolicySchema       = "mmt.gnb-release-agent-policy/v1"
)

type RuntimeLimits struct {
	MaxBodyBytes      int64  `json:"maxBodyBytes"`
	ResponseMaxBytes  int64  `json:"responseMaxBytes"`
	ReadHeaderTimeout string `json:"readHeaderTimeout"`
	ReadTimeout       string `json:"readTimeout"`
	WriteTimeout      string `json:"writeTimeout"`
	ShutdownTimeout   string `json:"shutdownTimeout"`
	RequestTimeout    string `json:"requestTimeout"`
	PollInterval      string `json:"pollInterval"`
}

type ParsedLimits struct {
	MaxBodyBytes, ResponseMaxBytes                   int64
	ReadHeader, Read, Write, Shutdown, Request, Poll time.Duration
}

func (l RuntimeLimits) parse() (ParsedLimits, error) {
	out := ParsedLimits{MaxBodyBytes: l.MaxBodyBytes, ResponseMaxBytes: l.ResponseMaxBytes}
	if out.MaxBodyBytes <= 0 || out.ResponseMaxBytes <= 0 {
		return out, errors.New("body and response bounds must be positive")
	}
	for name, value := range map[string]struct {
		raw string
		dst *time.Duration
	}{
		"readHeaderTimeout": {l.ReadHeaderTimeout, &out.ReadHeader}, "readTimeout": {l.ReadTimeout, &out.Read},
		"writeTimeout": {l.WriteTimeout, &out.Write}, "shutdownTimeout": {l.ShutdownTimeout, &out.Shutdown},
		"requestTimeout": {l.RequestTimeout, &out.Request}, "pollInterval": {l.PollInterval, &out.Poll},
	} {
		parsed, err := time.ParseDuration(value.raw)
		if err != nil || parsed <= 0 {
			return out, fmt.Errorf("%s must be a positive duration", name)
		}
		*value.dst = parsed
	}
	return out, nil
}

type CoordinatorAgent struct {
	ID                string   `json:"id"`
	BaseURL           string   `json:"baseURL"`
	BearerTokenFile   string   `json:"bearerTokenFile"`
	TargetIDs         []string `json:"targetIDs"`
	AllowLoopbackHTTP bool     `json:"allowLoopbackHTTP"`
}

type CoordinatorConfig struct {
	SchemaVersion   string             `json:"schemaVersion"`
	DomainID        string             `json:"domainId"`
	ListenAddress   string             `json:"listenAddress"`
	TLSCertFile     string             `json:"tlsCertFile"`
	TLSKeyFile      string             `json:"tlsKeyFile"`
	BearerTokenFile string             `json:"bearerTokenFile"`
	StateFile       string             `json:"stateFile"`
	Limits          RuntimeLimits      `json:"limits"`
	Agents          []CoordinatorAgent `json:"agents"`
}

type LoadedCoordinatorConfig struct {
	Config      CoordinatorConfig
	Limits      ParsedLimits
	BearerToken string
}

func LoadCoordinatorConfig(filePath string) (LoadedCoordinatorConfig, error) {
	var cfg CoordinatorConfig
	if err := loadStrictJSON(filePath, &cfg); err != nil {
		return LoadedCoordinatorConfig{}, err
	}
	if cfg.SchemaVersion != CoordinatorConfigSchema || !idPattern.MatchString(cfg.DomainID) {
		return LoadedCoordinatorConfig{}, errors.New("coordinator schemaVersion and domainId are invalid")
	}
	if err := validateListen(cfg.ListenAddress, cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
		return LoadedCoordinatorConfig{}, err
	}
	if cfg.TLSCertFile != "" {
		if _, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile); err != nil {
			return LoadedCoordinatorConfig{}, fmt.Errorf("coordinator TLS certificate/key: %w", err)
		}
	}
	for name, value := range map[string]string{"bearerTokenFile": cfg.BearerTokenFile, "stateFile": cfg.StateFile} {
		if !filepath.IsAbs(value) {
			return LoadedCoordinatorConfig{}, fmt.Errorf("%s must be absolute", name)
		}
	}
	limits, err := cfg.Limits.parse()
	if err != nil {
		return LoadedCoordinatorConfig{}, err
	}
	token, err := loadToken(cfg.BearerTokenFile)
	if err != nil {
		return LoadedCoordinatorConfig{}, fmt.Errorf("coordinator bearer: %w", err)
	}
	if len(cfg.Agents) == 0 {
		return LoadedCoordinatorConfig{}, errors.New("at least one explicit local release agent is required")
	}
	seenAgents, seenTargets := map[string]bool{}, map[string]bool{}
	for index, agent := range cfg.Agents {
		if !idPattern.MatchString(agent.ID) || seenAgents[agent.ID] {
			return LoadedCoordinatorConfig{}, fmt.Errorf("agents[%d].id is invalid or duplicated", index)
		}
		seenAgents[agent.ID] = true
		if err := validateRemoteURL(agent.BaseURL, agent.AllowLoopbackHTTP); err != nil {
			return LoadedCoordinatorConfig{}, fmt.Errorf("agents[%d].baseURL: %w", index, err)
		}
		if !filepath.IsAbs(agent.BearerTokenFile) {
			return LoadedCoordinatorConfig{}, fmt.Errorf("agents[%d].bearerTokenFile must be absolute", index)
		}
		if _, err := loadToken(agent.BearerTokenFile); err != nil {
			return LoadedCoordinatorConfig{}, fmt.Errorf("agents[%d] bearer: %w", index, err)
		}
		if len(agent.TargetIDs) == 0 {
			return LoadedCoordinatorConfig{}, fmt.Errorf("agents[%d].targetIDs must be explicit", index)
		}
		for _, target := range agent.TargetIDs {
			if !gnbIDPattern.MatchString(target) || seenTargets[target] {
				return LoadedCoordinatorConfig{}, fmt.Errorf("target %q is invalid or assigned twice", target)
			}
			seenTargets[target] = true
		}
	}
	return LoadedCoordinatorConfig{Config: cfg, Limits: limits, BearerToken: token}, nil
}

type ComponentPolicy struct {
	Role                  string   `json:"role"`
	ArtifactKind          string   `json:"artifactKind"`
	ArchiveFormat         string   `json:"archiveFormat"`
	SlotsRoot             string   `json:"slotsRoot"`
	CurrentLink           string   `json:"currentLink"`
	ServiceUnit           string   `json:"serviceUnit"`
	ActivationOrder       int      `json:"activationOrder"`
	HealthMode            string   `json:"healthMode"`
	HealthURL             string   `json:"healthURL"`
	HealthBearerTokenFile string   `json:"healthBearerTokenFile,omitempty"`
	HealthTimeout         string   `json:"healthTimeout"`
	ConfigPaths           []string `json:"configPaths"`
	StatePaths            []string `json:"statePaths"`
	AcceptedConfigSchemas []string `json:"acceptedConfigSchemas"`
	AcceptedStateSchemas  []string `json:"acceptedStateSchemas"`
}

type GateProbePolicy struct {
	Interface           string             `json:"interface,omitempty"`
	URL                 string             `json:"url"`
	BearerTokenFile     string             `json:"bearerTokenFile,omitempty"`
	ActiveUEKPI         string             `json:"activeUEKPI,omitempty"`
	ErrorCounterKPIs    []string           `json:"errorCounterKPIs"`
	TrafficCounterKPIs  []string           `json:"trafficCounterKPIs"`
	RequiredMinimumKPIs map[string]float64 `json:"requiredMinimumKPIs"`
}

type AgentPolicy struct {
	SchemaVersion       string            `json:"schemaVersion"`
	AgentID             string            `json:"agentId"`
	DomainID            string            `json:"domainId"`
	TargetID            string            `json:"targetId"`
	StateFile           string            `json:"stateFile"`
	WorkRoot            string            `json:"workRoot"`
	SystemctlPath       string            `json:"systemctlPath"`
	OpenSSLPath         string            `json:"openSSLPath"`
	CosignPath          string            `json:"cosignPath"`
	AWSCLIPath          string            `json:"awsCLIPath"`
	CosignPublicKeyFile string            `json:"cosignPublicKeyFile"`
	CMSCAFile           string            `json:"cmsCAFile"`
	SpecificationRoot   string            `json:"specificationRoot"`
	AllowLoopbackHTTP   bool              `json:"allowLoopbackHTTP"`
	ProbeInterval       string            `json:"probeInterval"`
	RequestTimeout      string            `json:"requestTimeout"`
	ProbeMaxBytes       int64             `json:"probeMaxBytes"`
	Components          []ComponentPolicy `json:"components"`
	GateProbes          []GateProbePolicy `json:"gateProbes"`
	OneUEProbe          GateProbePolicy   `json:"oneUEProbe"`
}

type LoadedAgentPolicy struct {
	Policy         AgentPolicy
	ProbeInterval  time.Duration
	RequestTimeout time.Duration
}

func LoadAgentPolicy(filePath string) (LoadedAgentPolicy, error) {
	var policy AgentPolicy
	if err := loadStrictJSON(filePath, &policy); err != nil {
		return LoadedAgentPolicy{}, err
	}
	if policy.SchemaVersion != AgentPolicySchema || !idPattern.MatchString(policy.AgentID) || !idPattern.MatchString(policy.DomainID) || !gnbIDPattern.MatchString(policy.TargetID) {
		return LoadedAgentPolicy{}, errors.New("release-agent schema or identity is invalid")
	}
	for name, value := range map[string]string{"stateFile": policy.StateFile, "workRoot": policy.WorkRoot, "systemctlPath": policy.SystemctlPath, "openSSLPath": policy.OpenSSLPath, "cosignPath": policy.CosignPath, "awsCLIPath": policy.AWSCLIPath, "cosignPublicKeyFile": policy.CosignPublicKeyFile, "cmsCAFile": policy.CMSCAFile, "specificationRoot": policy.SpecificationRoot} {
		if !filepath.IsAbs(value) {
			return LoadedAgentPolicy{}, fmt.Errorf("%s must be absolute", name)
		}
	}
	probeInterval, err := time.ParseDuration(policy.ProbeInterval)
	if err != nil || probeInterval <= 0 {
		return LoadedAgentPolicy{}, errors.New("probeInterval must be positive")
	}
	requestTimeout, err := time.ParseDuration(policy.RequestTimeout)
	if err != nil || requestTimeout <= 0 {
		return LoadedAgentPolicy{}, errors.New("requestTimeout must be positive")
	}
	if policy.ProbeMaxBytes <= 0 {
		return LoadedAgentPolicy{}, errors.New("probeMaxBytes must be positive")
	}
	if len(policy.Components) == 0 || len(policy.GateProbes) == 0 {
		return LoadedAgentPolicy{}, errors.New("components and gate probes must be explicit non-empty arrays")
	}
	seenRoles, seenInterfaces := map[string]bool{}, map[string]bool{}
	for index, component := range policy.Components {
		if !idPattern.MatchString(component.Role) || seenRoles[component.Role] || component.ArtifactKind != "archive" || component.ArchiveFormat != "tar-gzip" || component.ActivationOrder <= 0 {
			return LoadedAgentPolicy{}, fmt.Errorf("components[%d] identity or package policy is invalid", index)
		}
		seenRoles[component.Role] = true
		for name, value := range map[string]string{"slotsRoot": component.SlotsRoot, "currentLink": component.CurrentLink} {
			if !filepath.IsAbs(value) {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d].%s must be absolute", index, name)
			}
		}
		if !unitPattern.MatchString(component.ServiceUnit) {
			return LoadedAgentPolicy{}, fmt.Errorf("components[%d].serviceUnit is invalid", index)
		}
		switch component.HealthMode {
		case "systemd":
			if component.HealthURL != "" || component.HealthBearerTokenFile != "" {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d] systemd health must not carry HTTP settings", index)
			}
		case "http":
			if err := validateProbeURL(component.HealthURL, policy.AllowLoopbackHTTP); err != nil {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d].healthURL: %w", index, err)
			}
		default:
			return LoadedAgentPolicy{}, fmt.Errorf("components[%d].healthMode must be systemd or http", index)
		}
		if component.HealthBearerTokenFile != "" {
			if !filepath.IsAbs(component.HealthBearerTokenFile) {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d].healthBearerTokenFile must be absolute", index)
			}
			if _, err := loadToken(component.HealthBearerTokenFile); err != nil {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d] health bearer: %w", index, err)
			}
		}
		if duration, err := time.ParseDuration(component.HealthTimeout); err != nil || duration <= 0 {
			return LoadedAgentPolicy{}, fmt.Errorf("components[%d].healthTimeout must be positive", index)
		}
		if len(component.ConfigPaths) == 0 || len(component.StatePaths) == 0 {
			return LoadedAgentPolicy{}, fmt.Errorf("components[%d] must explicitly declare protected config and state paths", index)
		}
		if len(component.AcceptedConfigSchemas) == 0 || len(component.AcceptedStateSchemas) == 0 {
			return LoadedAgentPolicy{}, fmt.Errorf("components[%d] must explicitly declare accepted config and state schemas", index)
		}
		for _, schema := range append(append([]string{}, component.AcceptedConfigSchemas...), component.AcceptedStateSchemas...) {
			if !idPattern.MatchString(schema) {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d] contains an invalid schema identifier", index)
			}
		}
		for _, protected := range append(append([]string{}, component.ConfigPaths...), component.StatePaths...) {
			if !filepath.IsAbs(protected) {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d] protected paths must be absolute", index)
			}
			if pathOverlaps(protected, component.SlotsRoot) {
				return LoadedAgentPolicy{}, fmt.Errorf("components[%d] protected paths must be outside release slots", index)
			}
		}
	}
	for index, probe := range policy.GateProbes {
		if strings.TrimSpace(probe.Interface) == "" || seenInterfaces[probe.Interface] {
			return LoadedAgentPolicy{}, fmt.Errorf("gateProbes[%d].interface is missing or duplicated", index)
		}
		seenInterfaces[probe.Interface] = true
		if err := validateGateProbe(probe, policy.AllowLoopbackHTTP); err != nil {
			return LoadedAgentPolicy{}, fmt.Errorf("gateProbes[%d]: %w", index, err)
		}
	}
	if err := validateGateProbe(policy.OneUEProbe, policy.AllowLoopbackHTTP); err != nil {
		return LoadedAgentPolicy{}, fmt.Errorf("oneUEProbe: %w", err)
	}
	if strings.TrimSpace(policy.OneUEProbe.ActiveUEKPI) == "" {
		return LoadedAgentPolicy{}, errors.New("oneUEProbe.activeUEKPI is required")
	}
	return LoadedAgentPolicy{Policy: policy, ProbeInterval: probeInterval, RequestTimeout: requestTimeout}, nil
}

func validateListen(address, cert, key string) error {
	host, port, err := net.SplitHostPort(address)
	if err != nil || net.ParseIP(host) == nil || port == "" {
		return errors.New("listenAddress must use an explicit numeric IP and port")
	}
	if (cert == "") != (key == "") {
		return errors.New("TLS certificate and key must be configured together")
	}
	if !net.ParseIP(host).IsLoopback() && cert == "" {
		return errors.New("non-loopback coordinator listeners require TLS")
	}
	for _, value := range []string{cert, key} {
		if value != "" && !filepath.IsAbs(value) {
			return errors.New("TLS file paths must be absolute")
		}
	}
	return nil
}

func validateRemoteURL(raw string, allowLoopbackHTTP bool) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return errors.New("URL must be absolute without credentials, query or fragment")
	}
	if parsed.Scheme == "https" {
		return nil
	}
	ip := net.ParseIP(parsed.Hostname())
	if parsed.Scheme != "http" || !allowLoopbackHTTP || ip == nil || !ip.IsLoopback() {
		return errors.New("HTTPS is required except for explicitly allowed numeric loopback HTTP")
	}
	return nil
}

func validateProbeURL(raw string, allowLoopbackHTTP bool) error {
	if strings.TrimSpace(raw) == "" {
		return errors.New("probe URL is required")
	}
	return validateRemoteURL(raw, allowLoopbackHTTP)
}

func validateGateProbe(probe GateProbePolicy, allowLoopbackHTTP bool) error {
	if err := validateProbeURL(probe.URL, allowLoopbackHTTP); err != nil {
		return err
	}
	if probe.BearerTokenFile != "" {
		if !filepath.IsAbs(probe.BearerTokenFile) {
			return errors.New("bearerTokenFile must be absolute")
		}
		if _, err := loadToken(probe.BearerTokenFile); err != nil {
			return err
		}
	}
	if len(probe.ErrorCounterKPIs) == 0 || len(probe.TrafficCounterKPIs) == 0 || probe.RequiredMinimumKPIs == nil {
		return errors.New("errorCounterKPIs, trafficCounterKPIs and requiredMinimumKPIs must be explicit")
	}
	return nil
}

func pathOverlaps(left, right string) bool {
	a, b := filepath.Clean(left), filepath.Clean(right)
	rel, err := filepath.Rel(a, b)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	rel, err = filepath.Rel(b, a)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func loadStrictJSON(filePath string, destination any) error {
	if !filepath.IsAbs(filePath) {
		return errors.New("configuration path must be absolute")
	}
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("configuration must be a regular non-symbolic-link file")
	}
	body, err := os.ReadFile(filePath)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values are not allowed")
		}
		return err
	}
	return nil
}

func loadToken(filePath string) (string, error) {
	if !filepath.IsAbs(filePath) {
		return "", errors.New("token path must be absolute")
	}
	info, err := os.Lstat(filePath)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("token must be a regular non-symbolic-link file")
	}
	body, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	token := strings.TrimSpace(string(body))
	if len(token) < 32 || strings.ContainsAny(token, " \t\r\n") {
		return "", errors.New("token must contain at least 32 non-whitespace characters")
	}
	return token, nil
}

var unitPattern = regexpMust(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,127}\.service$`)

func regexpMust(expression string) *regexp.Regexp { return regexp.MustCompile(expression) }
