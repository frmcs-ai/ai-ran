// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package config — typed Near-RT RIC configuration.
//
// Precedence: CLI flags > env (RIC_*) > mandatory YAML. Default returns only
// zeros; Validate rejects every missing enabled-runtime policy.
package config

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"gopkg.in/yaml.v3"

	"github.com/mmt/mmt-studio-gnb/ric/internal/a1"
	"github.com/mmt/mmt-studio-gnb/ric/internal/conflict"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
	"github.com/mmt/mmt-studio-gnb/ric/internal/oam"
	"github.com/mmt/mmt-studio-gnb/ric/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/ric/internal/xapp"
)

// Per-protocol Configs alias the protocol-package types so cmd/ric
// doesn't need both imports for the same shape.
type (
	E2APConfig       = e2ap.Config
	XAppHTTPConfig   = xapp.HTTPConfig
	A1ListenerConfig = a1.Config
)

// Config is the root shape for the RIC binary.
type Config struct {
	// InstanceID is an opaque deployment identity used for process logging and
	// config fingerprints. E2AP GlobalRICID wire fields are configured
	// separately under e2ap; this string is never parsed into protocol octets.
	InstanceID string `yaml:"instance_id"`
	// Logging policy is entirely supplied by local configuration.
	LogLevel        string            `yaml:"log_level"`
	LogFormat       string            `yaml:"log_format"`
	LogModuleLevels map[string]string `yaml:"log_module_levels"`
	// LogFile is the required rotating log destination.
	LogFile        string               `yaml:"log_file"`
	LogMaxBytes    int64                `yaml:"log_max_bytes"`
	LogMaxBackups  int                  `yaml:"log_max_backups"`
	LogRingEntries int                  `yaml:"log_ring_entries"`
	Diagnostics    runobs.CaptureConfig `yaml:"diagnostics"`
	LocalConsole   LocalConsoleConfig   `yaml:"local_console"`

	E2AP E2APConfig `yaml:"e2ap"`
	// ServiceModels binds each implemented decoder to the exact RAN Function
	// ID advertised by the deployment. The local repository does not contain a
	// normative E2SM catalogue, so no package-level convention is substituted.
	ServiceModels map[string]uint16 `yaml:"service_models"`
	XApp          XAppConfig        `yaml:"xapp"`
	Conflict      conflict.Config   `yaml:"conflict"`
	A1            A1Config          `yaml:"a1"`
	OAM           OAMConfig         `yaml:"oam"`
}

// LocalConsoleConfig is the RIC-owned private maintenance/capture surface,
// separate from its xApp API and never an inferred public listener.
type LocalConsoleConfig struct {
	Policy          configconsole.Policy `yaml:"policy"`
	Instance        string               `yaml:"instance"`
	ListenAddr      string               `yaml:"listen_addr"`
	ReadTimeout     time.Duration        `yaml:"read_timeout"`
	WriteTimeout    time.Duration        `yaml:"write_timeout"`
	ShutdownTimeout time.Duration        `yaml:"shutdown_timeout"`
	MaxHeaderBytes  int                  `yaml:"max_header_bytes"`
}

func (c LocalConsoleConfig) Validate() error {
	if err := c.Policy.Validate(); err != nil {
		return err
	}
	if !c.Policy.Enabled {
		if c.Instance != "" || c.ListenAddr != "" || c.ReadTimeout != 0 || c.WriteTimeout != 0 || c.ShutdownTimeout != 0 || c.MaxHeaderBytes != 0 {
			return fmt.Errorf("disabled local_console must not contain dormant listener settings")
		}
		return nil
	}
	host, port, err := net.SplitHostPort(c.ListenAddr)
	n, parseErr := strconv.Atoi(port)
	if err != nil || parseErr != nil || n < 1 || n > 65535 || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
		return fmt.Errorf("local_console.listen_addr requires numeric loopback host:port")
	}
	if c.Instance == "" || c.ReadTimeout <= 0 || c.WriteTimeout <= 0 || c.ShutdownTimeout <= 0 || c.MaxHeaderBytes <= 0 {
		return fmt.Errorf("local_console requires explicit instance and positive HTTP bounds")
	}
	return nil
}

// XAppConfig — gRPC + HTTP listen addresses for hosted xApps.
type XAppConfig struct {
	Hub  xapp.HubConfig  `yaml:"hub"`
	HTTP xapp.HTTPConfig `yaml:"http"`
	GRPC xapp.GRPCConfig `yaml:"grpc"`
}

func (x XAppConfig) Validate() error {
	if err := x.HTTP.Validate(); err != nil {
		return err
	}
	if err := x.GRPC.Validate(); err != nil {
		return err
	}
	return nil
}

// A1Config — A1 northbound from Non-RT RIC.
type A1Config = a1.Config

// OAMConfig — O1 NETCONF/SSH listener.
type OAMConfig = oam.Config

// _ keeps `netconf` import used via the alias chain when callers ask
// for cfg.OAM.NETCONF.Enable / .BindAddr.
var _ = netconf.Config{}

// Default returns a Config with safe zero values.
func Default() Config { return Config{} }

// LoadFile reads `path` as YAML into a Config.
func LoadFile(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: %w", err)
	}
	return Decode(b)
}

func Decode(b []byte) (Config, error) {
	cfg := Default()
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("config: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return cfg, fmt.Errorf("config: multiple YAML documents are not allowed")
		}
		return cfg, fmt.Errorf("config: trailing document: %w", err)
	}
	return cfg, nil
}

// Validate rejects missing production policy instead of allowing package-level
// defaults to select runtime behavior after YAML parsing.
func (cfg Config) Validate() error {
	if cfg.InstanceID == "" {
		return fmt.Errorf("instance_id is required")
	}
	switch strings.ToUpper(strings.TrimSpace(cfg.LogLevel)) {
	case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
	default:
		return fmt.Errorf("log_level must be DEBUG, INFO, WARN, WARNING, ERROR, or OFF")
	}
	switch strings.ToLower(strings.TrimSpace(cfg.LogFormat)) {
	case "text", "json":
	default:
		return fmt.Errorf("log_format must be text or json")
	}
	for module, level := range cfg.LogModuleLevels {
		if strings.TrimSpace(module) == "" {
			return fmt.Errorf("log_module_levels contains an empty module name")
		}
		switch strings.ToUpper(strings.TrimSpace(level)) {
		case "DEBUG", "INFO", "WARN", "WARNING", "ERROR", "OFF":
		default:
			return fmt.Errorf("log_module_levels.%s has invalid level %q", module, level)
		}
	}
	if err := cfg.Diagnostics.Validate(); err != nil {
		return fmt.Errorf("diagnostics: %w", err)
	}
	if err := cfg.LocalConsole.Validate(); err != nil {
		return fmt.Errorf("local_console: %w", err)
	}
	if cfg.Diagnostics.Enabled && !cfg.LocalConsole.Policy.Enabled {
		return fmt.Errorf("enabled diagnostics requires the RIC local_console")
	}
	if cfg.LogFile == "" || cfg.LogMaxBytes <= 0 || cfg.LogMaxBackups <= 0 || cfg.LogRingEntries <= 0 {
		return fmt.Errorf("log_file, log_max_bytes, log_max_backups, and log_ring_entries are required")
	}
	if cfg.E2AP.Enable {
		if err := cfg.E2AP.Validate(); err != nil {
			return err
		}
		if err := cfg.XApp.Hub.Validate(); err != nil {
			return err
		}
		if err := cfg.Conflict.Validate(); err != nil {
			return err
		}
		if len(cfg.ServiceModels) == 0 {
			return fmt.Errorf("service_models is required when e2ap is enabled")
		}
		accepted := make(map[uint16]struct{}, len(cfg.E2AP.AcceptedRANFunctions))
		for _, id := range cfg.E2AP.AcceptedRANFunctions {
			accepted[id] = struct{}{}
		}
		// Only consumers backed by checked-in ASN.1 APER codecs are admitted.
		// E2SM-CCC is intentionally unavailable: its removed JSON-over-OCTET
		// fallback did not implement the local E2SM-CCC v7 schema.
		known := map[string]struct{}{"kpm": {}, "rc": {}, "ni": {}}
		ids := make(map[uint16]string, len(cfg.ServiceModels))
		for name, id := range cfg.ServiceModels {
			if _, ok := known[name]; !ok {
				return fmt.Errorf("service_models.%s is not implemented", name)
			}
			if _, ok := accepted[id]; !ok {
				return fmt.Errorf("service_models.%s=%d is not present in e2ap.accepted_ran_functions", name, id)
			}
			if prior, exists := ids[id]; exists {
				return fmt.Errorf("service_models.%s duplicates RAN Function ID %d used by %s", name, id, prior)
			}
			ids[id] = name
		}
	} else if len(cfg.ServiceModels) != 0 {
		return fmt.Errorf("service_models must be empty when e2ap is disabled")
	}
	if (cfg.XApp.HTTP.Enable || cfg.XApp.GRPC.Enable) && !cfg.E2AP.Enable {
		return fmt.Errorf("xapp listeners require e2ap.enable=true")
	}
	if err := cfg.XApp.Validate(); err != nil {
		return err
	}
	if err := cfg.A1.Validate(); err != nil {
		return err
	}
	if err := cfg.OAM.Validate(); err != nil {
		return err
	}
	return nil
}

// ApplyEnv layers env overrides on top of cfg.
func (cfg *Config) ApplyEnv() {
	if v := os.Getenv("RIC_INSTANCE_ID"); v != "" {
		cfg.InstanceID = v
	}
	if v := os.Getenv("RIC_E2AP_BIND"); v != "" {
		cfg.E2AP.BindAddr = v
	}
	if v := os.Getenv("RIC_XAPP_HTTP_BIND"); v != "" {
		cfg.XApp.HTTP.BindAddr = v
	}
	if v := os.Getenv("RIC_A1_BIND"); v != "" {
		cfg.A1.BindAddr = v
	}
	// The environment carries only the deployment-owned file reference. The
	// callback bearer value itself is read by A1 from that protected file.
	if v := os.Getenv("RIC_A1_CALLBACK_BEARER_TOKEN_FILE"); v != "" {
		cfg.A1.CallbackBearerTokenFile = v
	}
}

// ApplyFlags binds CLI flags.
func (cfg *Config) ApplyFlags(fs *flag.FlagSet) func() {
	var instanceID, e2apBind, xappHTTPBind, a1Bind string
	fs.StringVar(&instanceID, "instance-id", "", "opaque deployment instance identity")
	fs.StringVar(&e2apBind, "e2ap-bind", "",
		"E2AP SCTP bind address (ip:port)")
	fs.StringVar(&xappHTTPBind, "xapp-http-bind", "",
		"xApp HTTP/JSON bind address (ip:port)")
	fs.StringVar(&a1Bind, "a1-bind", "",
		"A1 northbound HTTP bind address (ip:port)")
	return func() {
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "instance-id":
				cfg.InstanceID = instanceID
			case "e2ap-bind":
				cfg.E2AP.BindAddr = e2apBind
			case "xapp-http-bind":
				cfg.XApp.HTTP.BindAddr = xappHTTPBind
			case "a1-bind":
				cfg.A1.BindAddr = a1Bind
			}
		})
	}
}

// String renders a one-line summary for boot logs.
func (cfg Config) String() string {
	parts := []string{"instance-id=" + cfg.InstanceID}
	if cfg.E2AP.Enable {
		parts = append(parts, "e2ap-bind="+cfg.E2AP.BindAddr)
	}
	if cfg.XApp.HTTP.Enable {
		parts = append(parts, "xapp-http="+cfg.XApp.HTTP.BindAddr)
	}
	if cfg.A1.Enable {
		parts = append(parts, "a1-bind="+cfg.A1.BindAddr)
	}
	if cfg.OAM.NETCONF.Enable {
		parts = append(parts, "netconf="+cfg.OAM.NETCONF.BindAddr)
	}
	return strings.Join(parts, " ")
}
