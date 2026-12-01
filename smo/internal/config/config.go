// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package config — typed SMO configuration.
//
// Runtime policy is supplied by one mandatory YAML document, optionally
// overlaid by environment variables and then CLI flags. Precedence is:
//
//  1. CLI flag overrides (Config.ApplyFlags).
//  2. Environment variables (SMO_*).
//  3. YAML file passed via --config / SMO_CONFIG.
//
// There is deliberately no built-in production fallback. ValidateRuntime
// rejects every missing value that can affect an enabled subsystem.
package config

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"gopkg.in/yaml.v3"

	"github.com/mmt/mmt-studio-gnb/codecs/api/jsonschema/a1td"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfo"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nonrtric"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
	"github.com/mmt/mmt-studio-gnb/smo/internal/oam"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/protocolscope"
	"github.com/mmt/mmt-studio-gnb/smo/internal/radiocatalog"
	"github.com/mmt/mmt-studio-gnb/smo/internal/rapp"
)

// Config is the root shape for the SMO binary.
type Config struct {
	// SMOID is the SMO's stable identity in O1/O2/A1 exchanges.
	SMOID             string            `yaml:"smo_id"`
	LogLevel          string            `yaml:"log_level"`
	LogFormat         string            `yaml:"log_format"`
	LogModuleLevels   map[string]string `yaml:"log_module_levels"`
	LogFile           string            `yaml:"log_file"`
	LogRingEntries    int               `yaml:"log_ring_entries"`
	LogFileMaxBytes   int64             `yaml:"log_file_max_bytes"`
	LogFileMaxBackups int               `yaml:"log_file_max_backups"`

	O1       o1.Config       `yaml:"o1"`
	O2       o2.Config       `yaml:"o2"`
	A1       a1.Config       `yaml:"a1"`
	NonRTRIC nonrtric.Config `yaml:"nonrtric"`
	RApp     rapp.Config     `yaml:"rapp"`
	NFO      nfo.Config      `yaml:"nfo"`
	OAM      oam.Config      `yaml:"oam"`

	// Dashboard — HTTP SSR front-end (Pongo2 + Chi). Enable + bind addr.
	Dashboard DashboardConfig `yaml:"dashboard"`
}

// DashboardConfig — webservice dashboard bind.
type DashboardConfig struct {
	ProtocolConnections           protocolscope.Catalog  `yaml:"protocol_connections"`
	LocalConfig                   configconsole.Policy   `yaml:"local_config"`
	ProtocolMSC                   *runobs.MSCConfig      `yaml:"protocol_msc"`
	ProtocolEvidence              *runobs.EvidenceConfig `yaml:"protocol_evidence"`
	Enable                        bool                   `yaml:"enable"`
	ListenAddr                    string                 `yaml:"listen_addr"`
	TopologyFile                  string                 `yaml:"topology_file"`
	TopologyReconcileInterval     time.Duration          `yaml:"topology_reconcile_interval"`
	TopologyPreflightWorkers      int                    `yaml:"topology_preflight_workers"`
	TopologyPreflightMaxRedirects int                    `yaml:"topology_preflight_max_redirects"`
	TopologyFormMaxBytes          int64                  `yaml:"topology_form_max_bytes"`
	TopologyDeleteFormMaxBytes    int64                  `yaml:"topology_delete_form_max_bytes"`
	NfDeploymentEnable            bool                   `yaml:"nf_deployment_enable"`
	NfDeploymentRequestTimeout    time.Duration          `yaml:"nf_deployment_request_timeout"`
	LocalConfigProxyMaxBodyBytes  int64                  `yaml:"local_config_proxy_max_body_bytes"`
	LocalConfigProxyTargetTimeout time.Duration          `yaml:"local_config_proxy_target_timeout"`
	CMStoreDir                    string                 `yaml:"cm_store_dir"`
	CMReconcileInterval           time.Duration          `yaml:"cm_reconcile_interval"`
	CMRequestTimeout              time.Duration          `yaml:"cm_request_timeout"`
	IntentDir                     string                 `yaml:"intent_dir"`
	IntentReconcileInterval       time.Duration          `yaml:"intent_reconcile_interval"`
	IntentRequestTimeout          time.Duration          `yaml:"intent_request_timeout"`
	AuditFile                     string                 `yaml:"audit_file"`
	AuditScannerInitialBytes      int                    `yaml:"audit_scanner_initial_bytes"`
	AuditScannerMaxBytes          int                    `yaml:"audit_scanner_max_bytes"`
	AuditRingEntries              int                    `yaml:"audit_ring_entries"`
	RequestTimeout                time.Duration          `yaml:"request_timeout"`
	ShortRequestTimeout           time.Duration          `yaml:"short_request_timeout"`
	TargetRequestTimeout          time.Duration          `yaml:"target_request_timeout"`
	ShutdownTimeout               time.Duration          `yaml:"shutdown_timeout"`
	HTTPReadHeaderTimeout         time.Duration          `yaml:"http_read_header_timeout"`
	HTTPReadTimeout               time.Duration          `yaml:"http_read_timeout"`
	HTTPWriteTimeout              time.Duration          `yaml:"http_write_timeout"`
	StreamHeartbeatInterval       time.Duration          `yaml:"stream_heartbeat_interval"`
	StreamBufferEntries           int                    `yaml:"stream_buffer_entries"`
	LogDefaultEntries             int                    `yaml:"log_default_entries"`
	LogMaxEntries                 int                    `yaml:"log_max_entries"`
	Auth                          AuthConfig             `yaml:"auth"`
	RadioCatalog                  radiocatalog.Catalog   `yaml:"radio_catalog"`
	TLSCertFile                   string                 `yaml:"tls_cert_file"`
	TLSKeyFile                    string                 `yaml:"tls_key_file"`
	Observability                 observability.Config   `yaml:"observability"`
}

// AuthConfig — mirror of auth.Config at the YAML layer (we keep
// them separate so the config package doesn't depend on auth).
type AuthConfig struct {
	Mode       string `yaml:"mode"`
	UsersFile  string `yaml:"users_file"`
	TokensFile string `yaml:"tokens_file"`
	Realm      string `yaml:"realm"`
}

// LoadFile reads exactly one strict YAML document. Unknown keys are rejected.
func LoadFile(path string) (Config, error) {
	var cfg Config
	if strings.TrimSpace(path) == "" {
		return cfg, errors.New("config: path is required")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	return Decode(b)
}

// Decode is shared by startup and complete-document maintenance validation.
func Decode(b []byte) (Config, error) {
	var cfg Config
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return cfg, errors.New("config: multiple YAML documents are not allowed")
		}
		return cfg, fmt.Errorf("config: trailing YAML: %w", err)
	}
	return cfg, nil
}

// ResolvePath finds the mandatory configuration path without parsing the
// remaining flags. This lets main load YAML first, then apply environment and
// finally bind CLI flags against the already-populated values.
func ResolvePath(args []string, envPath string) (string, error) {
	path := strings.TrimSpace(envPath)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-config" || arg == "--config":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return "", fmt.Errorf("%s requires a non-empty path", arg)
			}
			i++
			path = strings.TrimSpace(args[i])
		case strings.HasPrefix(arg, "-config="):
			path = strings.TrimSpace(strings.TrimPrefix(arg, "-config="))
		case strings.HasPrefix(arg, "--config="):
			path = strings.TrimSpace(strings.TrimPrefix(arg, "--config="))
		}
	}
	if path == "" {
		return "", errors.New("config path is required via -config/--config or SMO_CONFIG")
	}
	return path, nil
}

// ApplyEnv layers strict SMO_* overrides on top of YAML.
func (cfg *Config) ApplyEnv() error {
	stringsToSet := []struct {
		name string
		dst  *string
	}{
		{"SMO_ID", &cfg.SMOID},
		{"SMO_LOG_LEVEL", &cfg.LogLevel},
		{"SMO_LOG_FILE", &cfg.LogFile},
		{"SMO_VES_COLLECTOR_URL", &cfg.O1.VESCollectorURL},
		{"SMO_O2_API_ROOT", &cfg.O2.APIRoot},
		{"SMO_O2_CALLBACK_BASE_URL", &cfg.O2.CallbackBaseURL},
		{"SMO_O2_CALLBACK_LISTEN_ADDR", &cfg.O2.CallbackListenAddr},
		{"SMO_A1_STATUS_CALLBACK_URL", &cfg.A1.StatusCallbackURL},
		{"SMO_A1_STATUS_CALLBACK_LISTENER_MODE", &cfg.A1.StatusCallbackListenerMode},
		{"SMO_A1_STATUS_CALLBACK_LISTEN_ADDR", &cfg.A1.StatusCallbackListenAddr},
		{"SMO_A1_STATUS_CALLBACK_BEARER_TOKEN_FILE", &cfg.A1.StatusCallbackBearerTokenFile},
		{"SMO_A1_BEARER_TOKEN_FILE", &cfg.A1.BearerTokenFile},
		{"SMO_NONRTRIC_STATE_FILE", &cfg.NonRTRIC.StateFile},
		{"SMO_RAPP_HTTP_BIND", &cfg.RApp.HTTPBind},
		{"SMO_RAPP_GRPC_BIND", &cfg.RApp.GRPCBind},
		{"SMO_RAPP_STATE_FILE", &cfg.RApp.StateFile},
		{"SMO_OAM_HTTP_BIND", &cfg.OAM.HTTPBind},
		{"SMO_DASHBOARD_LISTEN_ADDR", &cfg.Dashboard.ListenAddr},
		{"SMO_DASHBOARD_TOPOLOGY_FILE", &cfg.Dashboard.TopologyFile},
		{"SMO_DASHBOARD_CM_STORE_DIR", &cfg.Dashboard.CMStoreDir},
		{"SMO_DASHBOARD_INTENT_DIR", &cfg.Dashboard.IntentDir},
		{"SMO_DASHBOARD_AUDIT_FILE", &cfg.Dashboard.AuditFile},
		{"SMO_DASHBOARD_AUTH_MODE", &cfg.Dashboard.Auth.Mode},
		{"SMO_DASHBOARD_AUTH_USERS_FILE", &cfg.Dashboard.Auth.UsersFile},
		{"SMO_DASHBOARD_AUTH_TOKENS_FILE", &cfg.Dashboard.Auth.TokensFile},
		{"SMO_DASHBOARD_AUTH_REALM", &cfg.Dashboard.Auth.Realm},
		{"SMO_DASHBOARD_TLS_CERT_FILE", &cfg.Dashboard.TLSCertFile},
		{"SMO_DASHBOARD_TLS_KEY_FILE", &cfg.Dashboard.TLSKeyFile},
	}
	for _, item := range stringsToSet {
		if v, ok := os.LookupEnv(item.name); ok {
			*item.dst = v
		}
	}
	boolsToSet := []struct {
		name string
		dst  *bool
	}{
		{"SMO_O1_ENABLE", &cfg.O1.Enable},
		{"SMO_O2_ENABLE", &cfg.O2.Enable},
		{"SMO_A1_ENABLE", &cfg.A1.Enable},
		{"SMO_NONRTRIC_ENABLE", &cfg.NonRTRIC.Enable},
		{"SMO_RAPP_ENABLE", &cfg.RApp.Enable},
		{"SMO_NFO_ENABLE", &cfg.NFO.Enable},
		{"SMO_OAM_ENABLE", &cfg.OAM.Enable},
		{"SMO_DASHBOARD_ENABLE", &cfg.Dashboard.Enable},
	}
	for _, item := range boolsToSet {
		if v, ok := os.LookupEnv(item.name); ok {
			parsed, err := parseBool(v)
			if err != nil {
				return fmt.Errorf("%s: %w", item.name, err)
			}
			*item.dst = parsed
		}
	}
	durationsToSet := []struct {
		name string
		dst  *time.Duration
	}{
		{"SMO_O1_REDIAL_EVERY", &cfg.O1.RedialEvery},
		{"SMO_O1_DIAL_TIMEOUT", &cfg.O1.DialTimeout},
		{"SMO_O2_HTTP_TIMEOUT", &cfg.O2.HTTPTimeout},
		{"SMO_O2_INVENTORY_SYNC_INTERVAL", &cfg.O2.InventorySyncInterval},
		{"SMO_O2_LCM_POLL_INTERVAL", &cfg.O2.LCMPollInterval},
		{"SMO_A1_HTTP_TIMEOUT", &cfg.A1.HTTPTimeout},
		{"SMO_A1_STATUS_CALLBACK_READ_HEADER_TIMEOUT", &cfg.A1.StatusCallbackReadHeaderTimeout},
		{"SMO_A1_STATUS_CALLBACK_READ_TIMEOUT", &cfg.A1.StatusCallbackReadTimeout},
		{"SMO_A1_STATUS_CALLBACK_WRITE_TIMEOUT", &cfg.A1.StatusCallbackWriteTimeout},
		{"SMO_A1_STATUS_CALLBACK_SHUTDOWN_TIMEOUT", &cfg.A1.StatusCallbackShutdownTimeout},
		{"SMO_NONRTRIC_RECONCILE_INTERVAL", &cfg.NonRTRIC.IntentReconcileEvery},
		{"SMO_NFO_RECONCILE_INTERVAL", &cfg.NFO.ReconcileEvery},
		{"SMO_OAM_SHUTDOWN_TIMEOUT", &cfg.OAM.ShutdownTimeout},
		{"SMO_DASHBOARD_REQUEST_TIMEOUT", &cfg.Dashboard.RequestTimeout},
		{"SMO_DASHBOARD_TOPOLOGY_RECONCILE_INTERVAL", &cfg.Dashboard.TopologyReconcileInterval},
		{"SMO_DASHBOARD_LOCAL_CONFIG_PROXY_TARGET_TIMEOUT", &cfg.Dashboard.LocalConfigProxyTargetTimeout},
		{"SMO_DASHBOARD_SHUTDOWN_TIMEOUT", &cfg.Dashboard.ShutdownTimeout},
	}
	for _, item := range durationsToSet {
		if v, ok := os.LookupEnv(item.name); ok {
			parsed, err := time.ParseDuration(v)
			if err != nil {
				return fmt.Errorf("%s: %w", item.name, err)
			}
			*item.dst = parsed
		}
	}
	if v := os.Getenv("SMO_A1_RICS"); v != "" {
		cfg.A1.RICs = splitList(v)
	}
	if v, ok := os.LookupEnv("SMO_LOG_RING_ENTRIES"); ok {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SMO_LOG_RING_ENTRIES: %w", err)
		}
		cfg.LogRingEntries = n
	}
	for _, item := range []struct {
		name string
		dst  *int
	}{
		{"SMO_DASHBOARD_TOPOLOGY_PREFLIGHT_WORKERS", &cfg.Dashboard.TopologyPreflightWorkers},
		{"SMO_DASHBOARD_TOPOLOGY_PREFLIGHT_MAX_REDIRECTS", &cfg.Dashboard.TopologyPreflightMaxRedirects},
	} {
		if v, ok := os.LookupEnv(item.name); ok {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("%s: %w", item.name, err)
			}
			*item.dst = n
		}
	}
	for _, item := range []struct {
		name string
		dst  *int64
	}{
		{"SMO_A1_STATUS_CALLBACK_MAX_BODY_BYTES", &cfg.A1.StatusCallbackMaxBodyBytes},
		{"SMO_DASHBOARD_TOPOLOGY_FORM_MAX_BYTES", &cfg.Dashboard.TopologyFormMaxBytes},
		{"SMO_DASHBOARD_TOPOLOGY_DELETE_FORM_MAX_BYTES", &cfg.Dashboard.TopologyDeleteFormMaxBytes},
		{"SMO_DASHBOARD_LOCAL_CONFIG_PROXY_MAX_BODY_BYTES", &cfg.Dashboard.LocalConfigProxyMaxBodyBytes},
	} {
		if v, ok := os.LookupEnv(item.name); ok {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return fmt.Errorf("%s: %w", item.name, err)
			}
			*item.dst = n
		}
	}
	return nil
}

// ApplyFlags binds CLI overrides after YAML and environment overlays.
func (cfg *Config) ApplyFlags(fs *flag.FlagSet) {
	fs.StringVar(&cfg.SMOID, "smo-id", cfg.SMOID,
		"SMO identity as <operator>/<smo-instance>")
	fs.StringVar(&cfg.LogLevel, "log-level", cfg.LogLevel,
		"global log level")
	fs.StringVar(&cfg.LogFile, "log-file", cfg.LogFile,
		"rotating log file path")
	fs.IntVar(&cfg.LogRingEntries, "log-ring-entries", cfg.LogRingEntries,
		"in-memory dashboard log entries")
	fs.BoolVar(&cfg.O1.Enable, "o1-enable", cfg.O1.Enable,
		"enable O1 client toward managed RAN functions")
	fs.StringVar(&cfg.O1.VESCollectorURL, "o1-ves-url", cfg.O1.VESCollectorURL,
		"O1 VES collector URL (http(s)://host:port/path)")
	fs.BoolVar(&cfg.O2.Enable, "o2-enable", cfg.O2.Enable,
		"enable O2 client toward O-Cloud")
	fs.StringVar(&cfg.O2.APIRoot, "o2-api-root", cfg.O2.APIRoot,
		"the O-Cloud's apiRoot (scheme://host:port) producing the O2ims APIs")
	fs.BoolVar(&cfg.A1.Enable, "a1-enable", cfg.A1.Enable,
		"enable A1 producer toward Near-RT RIC(s)")
	fs.BoolVar(&cfg.NonRTRIC.Enable, "nonrtric-enable", cfg.NonRTRIC.Enable,
		"enable Non-RT RIC framework")
	fs.BoolVar(&cfg.RApp.Enable, "rapp-enable", cfg.RApp.Enable,
		"enable R1 / rApp host surface")
	fs.StringVar(&cfg.RApp.HTTPBind, "rapp-http-bind", cfg.RApp.HTTPBind,
		"R1 HTTP/JSON bind (ip:port)")
	fs.BoolVar(&cfg.NFO.Enable, "nfo-enable", cfg.NFO.Enable,
		"enable Network Function Orchestrator")
	fs.StringVar(&cfg.OAM.HTTPBind, "oam-http-bind", cfg.OAM.HTTPBind,
		"SMO internal OAM HTTP bind (ip:port)")
	fs.BoolVar(&cfg.Dashboard.Enable, "dashboard-enable", cfg.Dashboard.Enable,
		"enable dashboard/API listener")
	fs.StringVar(&cfg.Dashboard.ListenAddr, "dashboard-listen", cfg.Dashboard.ListenAddr,
		"dashboard/API listen address")
	fs.DurationVar(&cfg.Dashboard.TopologyReconcileInterval, "dashboard-topology-reconcile-interval", cfg.Dashboard.TopologyReconcileInterval,
		"canonical topology runtime convergence retry interval")
	fs.IntVar(&cfg.Dashboard.TopologyPreflightWorkers, "dashboard-topology-preflight-workers", cfg.Dashboard.TopologyPreflightWorkers,
		"maximum concurrent component activation checks")
	fs.IntVar(&cfg.Dashboard.TopologyPreflightMaxRedirects, "dashboard-topology-preflight-max-redirects", cfg.Dashboard.TopologyPreflightMaxRedirects,
		"maximum same-host HTTP redirects during activation checks")
	fs.Int64Var(&cfg.Dashboard.TopologyFormMaxBytes, "dashboard-topology-form-max-bytes", cfg.Dashboard.TopologyFormMaxBytes,
		"maximum encoded topology create or edit form size")
	fs.Int64Var(&cfg.Dashboard.TopologyDeleteFormMaxBytes, "dashboard-topology-delete-form-max-bytes", cfg.Dashboard.TopologyDeleteFormMaxBytes,
		"maximum encoded topology delete form size")
	fs.Int64Var(&cfg.Dashboard.LocalConfigProxyMaxBodyBytes, "dashboard-local-config-proxy-max-body-bytes", cfg.Dashboard.LocalConfigProxyMaxBodyBytes,
		"maximum component-local configuration proxy request body size")
	fs.DurationVar(&cfg.Dashboard.LocalConfigProxyTargetTimeout, "dashboard-local-config-proxy-target-timeout", cfg.Dashboard.LocalConfigProxyTargetTimeout,
		"component-local configuration proxy end-to-end target timeout")
}

// ValidateRuntime aggregates every missing or contradictory operational
// setting before main creates a logger, opens a store, or binds a listener.
// Timing and capacity limits below are local deployment policy; they are not
// attributed to a 3GPP or O-RAN specification.
func (cfg Config) ValidateRuntime() error {
	var errs []error
	require := func(ok bool, name, detail string) {
		if !ok {
			errs = append(errs, fmt.Errorf("%s: %s", name, detail))
		}
	}
	positiveDuration := func(name string, value time.Duration) {
		require(value > 0, name, "must be greater than zero")
	}
	positiveInt := func(name string, value int) {
		require(value > 0, name, "must be greater than zero")
	}
	validURL := func(name, raw string, required bool) {
		if strings.TrimSpace(raw) == "" {
			require(!required, name, "is required")
			return
		}
		u, err := url.Parse(raw)
		require(err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "",
			name, "must be an absolute http(s) URL")
	}

	require(strings.TrimSpace(cfg.SMOID) != "", "smo_id", "is required")
	if err := cfg.Dashboard.LocalConfig.Validate(); err != nil {
		errs = append(errs, fmt.Errorf("dashboard.local_config: %w", err))
	}
	if cfg.Dashboard.LocalConfig.Enabled {
		require(cfg.Dashboard.Enable, "dashboard.local_config", "requires dashboard enabled")
		localSources := 0
		for _, target := range cfg.Dashboard.Observability.Targets {
			if target.Source == observability.SourceLocal && target.Scope == observability.ScopeEstate && target.Role == "smo" {
				localSources++
			}
		}
		require(localSources == 1, "dashboard.local_config", "requires exactly one configured local estate SMO target")
	}
	switch strings.ToUpper(strings.TrimSpace(cfg.LogLevel)) {
	case "DEBUG", "INFO", "WARN", "ERROR", "OFF":
	default:
		errs = append(errs, fmt.Errorf("log_level: must be DEBUG, INFO, WARN, ERROR, or OFF"))
	}
	switch strings.ToLower(strings.TrimSpace(cfg.LogFormat)) {
	case "text", "json":
	default:
		errs = append(errs, fmt.Errorf("log_format: must be text or json"))
	}
	for module, level := range cfg.LogModuleLevels {
		require(strings.TrimSpace(module) != "", "log_module_levels", "module names must not be empty")
		switch strings.ToUpper(strings.TrimSpace(level)) {
		case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
		default:
			errs = append(errs, fmt.Errorf("log_module_levels.%s: invalid level %q", module, level))
		}
	}
	require(strings.TrimSpace(cfg.LogFile) != "", "log_file", "is required")
	require(cfg.LogFileMaxBytes > 0, "log_file_max_bytes", "must be greater than zero")
	require(cfg.LogFileMaxBackups > 0 || cfg.LogFileMaxBackups == -1, "log_file_max_backups", "must be positive or -1")
	positiveInt("log_ring_entries", cfg.LogRingEntries)

	require(cfg.OAM.Enable, "oam.enable", "must be true for the SMO runtime")
	positiveInt("oam.audit_ring_entries", cfg.OAM.AuditRingEntries)
	positiveInt("oam.kpi_series_entries", cfg.OAM.KPISeriesEntries)
	positiveDuration("oam.shutdown_timeout", cfg.OAM.ShutdownTimeout)
	positiveDuration("oam.alarm_correlation_window", cfg.OAM.AlarmCorrelationWindow)
	if err := cfg.OAM.Retry.Validate(); err != nil {
		require(false, "oam.retry", err.Error())
	}

	if cfg.O1.Enable {
		positiveDuration("o1.redial_every", cfg.O1.RedialEvery)
		positiveDuration("o1.dial_timeout", cfg.O1.DialTimeout)
		positiveInt("o1.read_buffer_bytes", cfg.O1.ReadBufferBytes)
		positiveDuration("o1.ves_shutdown_timeout", cfg.O1.VESShutdownTimeout)
		require(cfg.O1.VESMaxBodyBytes > 0, "o1.ves_max_body_bytes", "must be greater than zero")
		validURL("o1.ves_collector_url", cfg.O1.VESCollectorURL, false)
		if cfg.O1.NotificationRecipientAddress != "" {
			if err := o1registration.ValidateRecipientAddress(cfg.O1.NotificationRecipientAddress); err != nil {
				errs = append(errs, fmt.Errorf("o1.notification_recipient_address: %v", err))
			}
			require(filepath.IsAbs(cfg.O1.RegistrationsFile), "o1.registrations_file", "must be an absolute path when the receiver is enabled")
			require(cfg.O1.RegistrationMaxBodyBytes > 0, "o1.registration_max_body_bytes", "must be greater than zero")
		}
		access := cfg.O1.Access
		require(strings.TrimSpace(access.Username) != "", "o1.access.username", "is required")
		switch access.AuthMode {
		case "password-file":
			require(filepath.IsAbs(access.PasswordFile) && access.PrivateKeyFile == "", "o1.access.password_file", "must be absolute and private_key_file empty for auth_mode password-file")
		case "private-key-file":
			require(filepath.IsAbs(access.PrivateKeyFile) && access.PasswordFile == "", "o1.access.private_key_file", "must be absolute and password_file empty for auth_mode private-key-file")
		default:
			errs = append(errs, fmt.Errorf("o1.access.auth_mode: must be password-file or private-key-file"))
		}
		for me, nf := range access.NFs {
			key := "o1.access.nfs." + me
			require(strings.TrimSpace(me) == me && me != "", "o1.access.nfs", "keys must be trimmed ManagedElement ids")
			switch nf.ObservabilityAuthMode {
			case "none":
				require(nf.ObservabilityBearerTokenFile == "", key+".observability_bearer_token_file", "must be empty for observability_auth_mode none")
			case "bearer-file":
				require(filepath.IsAbs(nf.ObservabilityBearerTokenFile), key+".observability_bearer_token_file", "must be absolute for observability_auth_mode bearer-file")
			default:
				errs = append(errs, fmt.Errorf("%s.observability_auth_mode: must be none or bearer-file", key))
			}
			if nf.LocalConfigMaintenanceCredentialFile != "" {
				require(filepath.IsAbs(nf.LocalConfigMaintenanceCredentialFile), key+".local_config_maintenance_credential_file", "must be an absolute path")
			}
		}
	}

	if cfg.O2.Enable {
		validURL("o2.api_root", cfg.O2.APIRoot, true)
		if root, err := url.Parse(cfg.O2.APIRoot); err == nil && (root.Path != "" || root.RawQuery != "" || root.Fragment != "") {
			errs = append(errs, fmt.Errorf("o2.api_root: must be an origin without path, query or fragment"))
		}
		positiveDuration("o2.http_timeout", cfg.O2.HTTPTimeout)
		require(cfg.O2.ResponseMaxBytes > 0, "o2.response_max_bytes", "must be greater than zero")
		positiveDuration("o2.inventory_sync_interval", cfg.O2.InventorySyncInterval)
		positiveDuration("o2.lcm_poll_interval", cfg.O2.LCMPollInterval)
		if cfg.O2.CallbackBaseURL != "" || cfg.O2.CallbackListenAddr != "" {
			validURL("o2.callback_base_url", cfg.O2.CallbackBaseURL, true)
			require(strings.TrimSpace(cfg.O2.CallbackListenAddr) != "", "o2.callback_listen_addr", "is required with o2.callback_base_url")
		}
		if repo, err := url.Parse(cfg.O2.ArtifactRepositoryURL); err != nil || (repo.Scheme != "file" && repo.Scheme != "https" && repo.Scheme != "http") || repo.RawQuery != "" || repo.Fragment != "" || repo.User != nil {
			errs = append(errs, fmt.Errorf("o2.artifact_repository_url: must be a file://, https:// or http:// URL without credentials, query or fragment"))
		}
		require(filepath.IsAbs(cfg.O2.PackageStoreDirectory), "o2.package_store_directory", "must be an absolute path")
		require(len(cfg.O2.VnfPackages) > 0, "o2.vnf_packages", "must register at least one VNF package")
		for i, pkg := range cfg.O2.VnfPackages {
			key := fmt.Sprintf("o2.vnf_packages[%d]", i)
			require(strings.TrimSpace(pkg.VnfdID) != "", key+".vnfd_id", "is required")
			require(pkg.ArtifactName != "" && !strings.ContainsAny(pkg.ArtifactName, "/\\"), key+".artifact_name", "must be a single path segment")
			require(len(pkg.ArtifactSHA256) == 64, key+".artifact_sha256", "must be a lower-case SHA-256")
		}
		switch cfg.O2.AuthMode {
		case "none":
			require(cfg.O2.BearerTokenFile == "", "o2.bearer_token_file", "must be empty for auth_mode none")
		case "bearer-file":
			require(filepath.IsAbs(cfg.O2.BearerTokenFile), "o2.bearer_token_file", "must be an absolute path for auth_mode bearer-file")
		default:
			errs = append(errs, fmt.Errorf("o2.auth_mode: must be none or bearer-file"))
		}
	}

	if cfg.A1.Enable {
		require(len(cfg.A1.RICs) > 0, "a1.rics", "at least one RIC URL is required")
		for i, ric := range cfg.A1.RICs {
			validURL(fmt.Sprintf("a1.rics[%d]", i), ric, true)
		}
		positiveDuration("a1.http_timeout", cfg.A1.HTTPTimeout)
		require(strings.TrimSpace(cfg.A1.BearerTokenFile) != "", "a1.bearer_token_file", "is required")
		validURL("a1.status_callback_url", cfg.A1.StatusCallbackURL, true)
		require(strings.TrimSpace(cfg.A1.StatusCallbackBearerTokenFile) != "",
			"a1.status_callback_bearer_token_file", "is required")
		require(cfg.A1.StatusCallbackBearerTokenFile != cfg.A1.BearerTokenFile,
			"a1.status_callback_bearer_token_file", "must differ from a1.bearer_token_file")
		require(cfg.A1.StatusCallbackBearerTokenFile != cfg.Dashboard.Auth.UsersFile &&
			cfg.A1.StatusCallbackBearerTokenFile != cfg.Dashboard.Auth.TokensFile &&
			cfg.A1.StatusCallbackBearerTokenFile != cfg.Dashboard.TLSKeyFile,
			"a1.status_callback_bearer_token_file", "must be a dedicated callback credential file")
		require(cfg.A1.StatusCallbackMaxBodyBytes > 0,
			"a1.status_callback_max_body_bytes", "must be greater than zero")
		switch cfg.A1.StatusCallbackListenerMode {
		case "dedicated-loopback":
			positiveDuration("a1.status_callback_read_header_timeout", cfg.A1.StatusCallbackReadHeaderTimeout)
			positiveDuration("a1.status_callback_read_timeout", cfg.A1.StatusCallbackReadTimeout)
			positiveDuration("a1.status_callback_write_timeout", cfg.A1.StatusCallbackWriteTimeout)
			positiveDuration("a1.status_callback_shutdown_timeout", cfg.A1.StatusCallbackShutdownTimeout)
			if err := validateDedicatedCallbackEndpoint(cfg.A1.StatusCallbackListenAddr, cfg.A1.StatusCallbackURL); err != nil {
				errs = append(errs, err)
			}
		case "dashboard-auth-none":
			require(cfg.A1.StatusCallbackListenAddr == "", "a1.status_callback_listen_addr",
				"must be empty for dashboard-auth-none mode")
			require(cfg.Dashboard.Enable, "a1.status_callback_listener_mode",
				"dashboard-auth-none requires dashboard.enable")
			require(cfg.Dashboard.Auth.Mode == "none", "a1.status_callback_listener_mode",
				"dashboard-auth-none requires dashboard.auth.mode none")
			require(cfg.A1.StatusCallbackReadHeaderTimeout == 0 && cfg.A1.StatusCallbackReadTimeout == 0 &&
				cfg.A1.StatusCallbackWriteTimeout == 0 && cfg.A1.StatusCallbackShutdownTimeout == 0,
				"a1.status_callback_timeouts", "dedicated listener timeouts must be empty for dashboard-auth-none mode")
		default:
			errs = append(errs, fmt.Errorf("a1.status_callback_listener_mode: must be explicitly dedicated-loopback or dashboard-auth-none"))
		}
		known := map[string]bool{}
		for _, id := range a1td.EITypeIDs() {
			known[id] = true
		}
		for i, id := range cfg.A1.EITypes {
			require(known[id], fmt.Sprintf("a1.ei_types[%d]", i), "must be an EI type identifier A1TD clause 9.2 defines ("+strings.Join(a1td.EITypeIDs(), ", ")+")")
		}
		if len(cfg.A1.EITypes) > 0 {
			require(filepath.IsAbs(cfg.A1.EIStateFile), "a1.ei_state_file", "must be an absolute path when a1.ei_types is not empty")
		} else {
			require(cfg.A1.EIStateFile == "", "a1.ei_state_file", "must be empty when a1.ei_types is empty")
		}
	}

	if cfg.NonRTRIC.Enable {
		require(cfg.A1.Enable, "nonrtric.enable", "requires a1.enable")
		positiveDuration("nonrtric.intent_reconcile_every", cfg.NonRTRIC.IntentReconcileEvery)
		positiveDuration("nonrtric.status_gc_interval", cfg.NonRTRIC.StatusGCInterval)
		positiveDuration("nonrtric.status_retention", cfg.NonRTRIC.StatusRetention)
		positiveInt("nonrtric.closed_loop_failure_threshold", cfg.NonRTRIC.ClosedLoopFailureThreshold)
		require(cfg.NonRTRIC.StateFile != "", "nonrtric.state_file", "is required")
	}

	if cfg.RApp.Enable {
		require(cfg.RApp.HTTPBind != "" || cfg.RApp.GRPCBind != "", "rapp",
			"at least one of http_bind or grpc_bind is required when enabled")
		require(cfg.RApp.StateFile != "", "rapp.state_file", "is required when enabled")
		positiveInt("rapp.replay_buffer", cfg.RApp.ReplayBuffer)
		positiveInt("rapp.default_inbox_entries", cfg.RApp.DefaultInboxEntries)
		positiveInt("rapp.recent_event_entries", cfg.RApp.RecentEventEntries)
		require(cfg.RApp.MaxRequestBodyBytes > 0, "rapp.max_request_body_bytes", "must be greater than zero")
		positiveDuration("rapp.http_read_header_timeout", cfg.RApp.HTTPReadHeaderTimeout)
		positiveDuration("rapp.http_read_timeout", cfg.RApp.HTTPReadTimeout)
		positiveDuration("rapp.http_write_timeout", cfg.RApp.HTTPWriteTimeout)
		positiveDuration("rapp.shutdown_timeout", cfg.RApp.ShutdownTimeout)
		positiveDuration("rapp.intent_poll_interval", cfg.RApp.IntentPollInterval)
	}

	if cfg.NFO.Enable {
		require(cfg.O2.Enable, "nfo.enable", "requires o2.enable")
		positiveDuration("nfo.reconcile_every", cfg.NFO.ReconcileEvery)
		positiveDuration("nfo.retry_initial", cfg.NFO.RetryInitial)
		positiveDuration("nfo.retry_max", cfg.NFO.RetryMax)
		require(cfg.NFO.RetryMax >= cfg.NFO.RetryInitial, "nfo.retry_max",
			"must be greater than or equal to retry_initial")
		require(cfg.NFO.RetryMultiplier >= 2, "nfo.retry_multiplier", "must be at least 2")
	}

	if cfg.Dashboard.Enable {
		require(cfg.Dashboard.ListenAddr != "", "dashboard.listen_addr", "is required")
		if err := cfg.Dashboard.RadioCatalog.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("dashboard.radio_catalog: %w", err))
		}
		for name, path := range map[string]string{
			"dashboard.topology_file": cfg.Dashboard.TopologyFile,
			"dashboard.cm_store_dir":  cfg.Dashboard.CMStoreDir,
			"dashboard.intent_dir":    cfg.Dashboard.IntentDir,
			"dashboard.audit_file":    cfg.Dashboard.AuditFile,
		} {
			require(strings.TrimSpace(path) != "", name, "is required")
		}
		positiveDuration("dashboard.cm_reconcile_interval", cfg.Dashboard.CMReconcileInterval)
		positiveDuration("dashboard.topology_reconcile_interval", cfg.Dashboard.TopologyReconcileInterval)
		positiveInt("dashboard.topology_preflight_workers", cfg.Dashboard.TopologyPreflightWorkers)
		positiveInt("dashboard.topology_preflight_max_redirects", cfg.Dashboard.TopologyPreflightMaxRedirects)
		require(cfg.Dashboard.TopologyFormMaxBytes > 0, "dashboard.topology_form_max_bytes", "must be greater than zero")
		require(cfg.Dashboard.TopologyDeleteFormMaxBytes > 0, "dashboard.topology_delete_form_max_bytes", "must be greater than zero")
		if cfg.Dashboard.NfDeploymentEnable {
			require(cfg.O2.Enable && strings.TrimSpace(cfg.O2.APIRoot) != "", "dashboard.nf_deployment_enable", "requires o2.enable with o2.api_root (the O-Cloud)")
			positiveDuration("dashboard.nf_deployment_request_timeout", cfg.Dashboard.NfDeploymentRequestTimeout)
		} else {
			require(cfg.Dashboard.NfDeploymentRequestTimeout == 0,
				"dashboard.nf_deployment", "disabled NF deployment must not carry dormant runtime settings")
		}
		require(cfg.Dashboard.LocalConfigProxyMaxBodyBytes > 0, "dashboard.local_config_proxy_max_body_bytes", "must be greater than zero")
		positiveDuration("dashboard.local_config_proxy_target_timeout", cfg.Dashboard.LocalConfigProxyTargetTimeout)
		if err := cfg.Dashboard.ProtocolMSC.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("dashboard.protocol_msc: %w", err))
		}
		if err := cfg.Dashboard.ProtocolEvidence.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("dashboard.protocol_evidence: %w", err))
		}
		if err := cfg.Dashboard.ProtocolConnections.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("dashboard.protocol_connections: %w", err))
		}
		require(len(cfg.Dashboard.ProtocolConnections) == 0 || cfg.Dashboard.ProtocolEvidence != nil, "dashboard.protocol_connections", "requires protocol_evidence")
		require(cfg.Dashboard.ProtocolMSC == nil || cfg.Dashboard.ProtocolEvidence != nil, "dashboard.protocol_msc", "requires protocol_evidence")
		positiveDuration("dashboard.cm_request_timeout", cfg.Dashboard.CMRequestTimeout)
		positiveDuration("dashboard.intent_reconcile_interval", cfg.Dashboard.IntentReconcileInterval)
		positiveDuration("dashboard.intent_request_timeout", cfg.Dashboard.IntentRequestTimeout)
		positiveDuration("dashboard.request_timeout", cfg.Dashboard.RequestTimeout)
		positiveDuration("dashboard.short_request_timeout", cfg.Dashboard.ShortRequestTimeout)
		positiveDuration("dashboard.target_request_timeout", cfg.Dashboard.TargetRequestTimeout)
		positiveDuration("dashboard.shutdown_timeout", cfg.Dashboard.ShutdownTimeout)
		positiveDuration("dashboard.stream_heartbeat_interval", cfg.Dashboard.StreamHeartbeatInterval)
		positiveDuration("dashboard.http_read_header_timeout", cfg.Dashboard.HTTPReadHeaderTimeout)
		positiveDuration("dashboard.http_read_timeout", cfg.Dashboard.HTTPReadTimeout)
		positiveDuration("dashboard.http_write_timeout", cfg.Dashboard.HTTPWriteTimeout)
		positiveInt("dashboard.stream_buffer_entries", cfg.Dashboard.StreamBufferEntries)
		positiveInt("dashboard.log_default_entries", cfg.Dashboard.LogDefaultEntries)
		require(cfg.Dashboard.LogMaxEntries >= cfg.Dashboard.LogDefaultEntries,
			"dashboard.log_max_entries", "must be at least log_default_entries")
		positiveInt("dashboard.audit_ring_entries", cfg.Dashboard.AuditRingEntries)
		positiveInt("dashboard.audit_scanner_initial_bytes", cfg.Dashboard.AuditScannerInitialBytes)
		positiveInt("dashboard.audit_scanner_max_bytes", cfg.Dashboard.AuditScannerMaxBytes)
		require(cfg.Dashboard.AuditScannerMaxBytes >= cfg.Dashboard.AuditScannerInitialBytes,
			"dashboard.audit_scanner_max_bytes", "must be at least audit_scanner_initial_bytes")
		if err := cfg.Dashboard.Observability.ValidatePolicy(); err != nil {
			errs = append(errs, fmt.Errorf("dashboard.observability: %w", err))
		}
		require((cfg.Dashboard.TLSCertFile == "") == (cfg.Dashboard.TLSKeyFile == ""),
			"dashboard.tls", "tls_cert_file and tls_key_file must be set together")
		switch cfg.Dashboard.Auth.Mode {
		case "none":
		case "basic":
			require(cfg.Dashboard.Auth.UsersFile != "", "dashboard.auth.users_file", "is required for basic mode")
			require(cfg.Dashboard.Auth.Realm != "", "dashboard.auth.realm", "is required for basic mode")
		case "bearer":
			require(cfg.Dashboard.Auth.TokensFile != "", "dashboard.auth.tokens_file", "is required for bearer mode")
		default:
			errs = append(errs, fmt.Errorf("dashboard.auth.mode: must be explicitly none, basic, or bearer"))
		}
	}
	if len(errs) != 0 {
		return fmt.Errorf("invalid runtime configuration: %w", errors.Join(errs...))
	}
	return nil
}

func validateDedicatedCallbackEndpoint(listenAddr, callbackURL string) error {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil || port == "" {
		return fmt.Errorf("a1.status_callback_listen_addr: must be an explicit numeric loopback host:port")
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("a1.status_callback_listen_addr: dedicated-loopback requires a numeric loopback address")
	}
	u, err := url.Parse(callbackURL)
	if err != nil || u.Scheme != "http" || u.Host != listenAddr || u.Path != "/a1/status" ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("a1.status_callback_url: dedicated-loopback requires exactly http://%s/a1/status", listenAddr)
	}
	return nil
}

// String renders a one-line summary for boot logs.
func (cfg Config) String() string {

	parts := []string{"smo-id=" + cfg.SMOID}
	if cfg.O1.Enable {
		parts = append(parts, "o1=on")
	}
	if cfg.O2.Enable {
		parts = append(parts, "o2-api-root="+cfg.O2.APIRoot)
	}
	if cfg.A1.Enable {
		parts = append(parts, "a1-rics="+strings.Join(cfg.A1.RICs, ","))
	}
	if cfg.NonRTRIC.Enable {
		parts = append(parts, "non-rt-ric=on")
	}
	if cfg.RApp.Enable {
		parts = append(parts, "rapp-http="+cfg.RApp.HTTPBind)
	}
	if cfg.NFO.Enable {
		parts = append(parts, "nfo=on")
	}
	if cfg.OAM.HTTPBind != "" {
		parts = append(parts, "oam="+cfg.OAM.HTTPBind)
	}
	if cfg.Dashboard.Observability.Enable {
		parts = append(parts, fmt.Sprintf("observability-targets=%d", len(cfg.Dashboard.Observability.Targets)))
	}
	return strings.Join(parts, " ")
}

// ───── helpers ────────────────────────────────────────────────────

func parseBool(v string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true, nil
	case "0", "false", "no", "off":
		return false, nil
	}
	return false, fmt.Errorf("must be one of true/false, 1/0, yes/no, or on/off")
}

func splitList(v string) []string {
	raw := strings.Split(v, ",")
	out := raw[:0]
	for _, s := range raw {
		s = strings.TrimSpace(s)
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
