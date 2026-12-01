// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// ServerRuntimePolicy is the mandatory local resource policy shared by every
// passive SCTP protocol endpoint. The YAML keys stay flat in the owning
// protocol section so each SMO/local configuration states its complete policy.
// These capacities are deployment choices; no 3GPP value is inferred here.
type ServerRuntimePolicy struct {
	SCTPReceiveFragmentBytes int `yaml:"sctp_receive_fragment_bytes"`
	SCTPMaxMessageBytes      int `yaml:"sctp_max_message_bytes"`
	SCTPReceiveQueueEntries  int `yaml:"sctp_receive_queue_entries"`
	SCTPSendQueueEntries     int `yaml:"sctp_send_queue_entries"`
	SCTPMaxAssociations      int `yaml:"sctp_max_associations,omitempty"`
}

// ClientRuntimePolicy extends the common resource policy with the complete
// reconnect policy for an active SCTP endpoint. Zero values are invalid: the
// transport never substitutes compiled-in timing or capacity defaults.
type ClientRuntimePolicy struct {
	ServerRuntimePolicy          `yaml:",inline"`
	SCTPDialTimeout              time.Duration `yaml:"sctp_dial_timeout"`
	SCTPReconnectMin             time.Duration `yaml:"sctp_reconnect_min"`
	SCTPReconnectMax             time.Duration `yaml:"sctp_reconnect_max"`
	SCTPReconnectFactor          float64       `yaml:"sctp_reconnect_factor"`
	SCTPReconnectJitterMinFactor float64       `yaml:"sctp_reconnect_jitter_min_factor"`
	SCTPReconnectResetAfter      time.Duration `yaml:"sctp_reconnect_reset_after"`
}

func (p ServerRuntimePolicy) validateResources(owner string) error {
	if p.SCTPReceiveFragmentBytes <= 0 {
		return fmt.Errorf("%s: sctp_receive_fragment_bytes must be greater than zero", owner)
	}
	if p.SCTPMaxMessageBytes < p.SCTPReceiveFragmentBytes {
		return fmt.Errorf("%s: sctp_max_message_bytes must be at least sctp_receive_fragment_bytes", owner)
	}
	if p.SCTPReceiveQueueEntries <= 0 {
		return fmt.Errorf("%s: sctp_receive_queue_entries must be greater than zero", owner)
	}
	if p.SCTPSendQueueEntries <= 0 {
		return fmt.Errorf("%s: sctp_send_queue_entries must be greater than zero", owner)
	}
	return nil
}

// Validate rejects an incomplete passive-endpoint resource policy. The
// association ceiling is deployment capacity, not a value defined by 3GPP.
func (p ServerRuntimePolicy) Validate(owner string) error {
	if err := p.validateResources(owner); err != nil {
		return err
	}
	if p.SCTPMaxAssociations <= 0 {
		return fmt.Errorf("%s: sctp_max_associations must be greater than zero", owner)
	}
	return nil
}

// Validate rejects an incomplete active-endpoint resource/reconnect policy.
func (p ClientRuntimePolicy) Validate(owner string) error {
	if err := p.ServerRuntimePolicy.validateResources(owner); err != nil {
		return err
	}
	if p.SCTPDialTimeout <= 0 {
		return fmt.Errorf("%s: sctp_dial_timeout must be greater than zero", owner)
	}
	if p.SCTPReconnectMin <= 0 {
		return fmt.Errorf("%s: sctp_reconnect_min must be greater than zero", owner)
	}
	if p.SCTPReconnectMax < p.SCTPReconnectMin {
		return fmt.Errorf("%s: sctp_reconnect_max must be at least sctp_reconnect_min", owner)
	}
	if p.SCTPReconnectFactor <= 1 || math.IsNaN(p.SCTPReconnectFactor) || math.IsInf(p.SCTPReconnectFactor, 0) {
		return fmt.Errorf("%s: sctp_reconnect_factor must be finite and greater than one", owner)
	}
	if p.SCTPReconnectJitterMinFactor <= 0 || p.SCTPReconnectJitterMinFactor > 1 ||
		math.IsNaN(p.SCTPReconnectJitterMinFactor) || math.IsInf(p.SCTPReconnectJitterMinFactor, 0) {
		return fmt.Errorf("%s: sctp_reconnect_jitter_min_factor must be finite and in (0,1]", owner)
	}
	if p.SCTPReconnectResetAfter <= 0 {
		return fmt.Errorf("%s: sctp_reconnect_reset_after must be greater than zero", owner)
	}
	return nil
}

// ClientConfig copies the explicit YAML policy into a low-level client config.
func (p ClientRuntimePolicy) ClientConfig(cfg Config) Config {
	cfg.ReceiveFragmentBytes = p.SCTPReceiveFragmentBytes
	cfg.MaxMessageBytes = p.SCTPMaxMessageBytes
	cfg.ReceiveQueueEntries = p.SCTPReceiveQueueEntries
	cfg.SendQueueEntries = p.SCTPSendQueueEntries
	cfg.DialTimeout = p.SCTPDialTimeout
	cfg.Backoff = BackoffConfig{
		Min:             p.SCTPReconnectMin,
		Max:             p.SCTPReconnectMax,
		Factor:          p.SCTPReconnectFactor,
		JitterMinFactor: p.SCTPReconnectJitterMinFactor,
		ResetAfter:      p.SCTPReconnectResetAfter,
	}
	return cfg
}

// ServerConfig copies the explicit YAML policy into a low-level server config.
func (p ServerRuntimePolicy) ServerConfig(cfg ServerConfig) ServerConfig {
	cfg.ReceiveFragmentBytes = p.SCTPReceiveFragmentBytes
	cfg.MaxMessageBytes = p.SCTPMaxMessageBytes
	cfg.ReceiveQueueEntries = p.SCTPReceiveQueueEntries
	cfg.SendQueueEntries = p.SCTPSendQueueEntries
	cfg.MaxAssociations = p.SCTPMaxAssociations
	return cfg
}

func (c Config) validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("sctp: client name is required")
	}
	if len(c.Remote) == 0 {
		return fmt.Errorf("sctp: at least one remote endpoint is required")
	}
	for i, remote := range c.Remote {
		if strings.TrimSpace(remote) == "" {
			return fmt.Errorf("sctp: remote endpoint %d is empty", i)
		}
		if _, err := parseAddrs([]string{remote}); err != nil {
			return fmt.Errorf("sctp: remote endpoint %d: %w", i, err)
		}
	}
	if c.LocalAddr != "" {
		if _, err := parseLocalBind(c.LocalAddr); err != nil {
			return fmt.Errorf("sctp: local endpoint: %w", err)
		}
	}
	if c.Streams == 0 {
		return fmt.Errorf("sctp: configured stream count is required")
	}
	if c.PPID == 0 {
		return fmt.Errorf("sctp: configured PPID must be greater than zero")
	}
	if c.DSCP != nil {
		if _, err := DSCPTrafficClass(*c.DSCP); err != nil {
			return err
		}
	}
	return (ClientRuntimePolicy{
		ServerRuntimePolicy: ServerRuntimePolicy{
			SCTPReceiveFragmentBytes: c.ReceiveFragmentBytes,
			SCTPMaxMessageBytes:      c.MaxMessageBytes,
			SCTPReceiveQueueEntries:  c.ReceiveQueueEntries,
			SCTPSendQueueEntries:     c.SendQueueEntries,
		},
		SCTPDialTimeout:              c.DialTimeout,
		SCTPReconnectMin:             c.Backoff.Min,
		SCTPReconnectMax:             c.Backoff.Max,
		SCTPReconnectFactor:          c.Backoff.Factor,
		SCTPReconnectJitterMinFactor: c.Backoff.JitterMinFactor,
		SCTPReconnectResetAfter:      c.Backoff.ResetAfter,
	}).Validate("sctp client")
}

func (c ServerConfig) validate() error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("sctp: server name is required")
	}
	if strings.TrimSpace(c.BindAddr) == "" {
		return fmt.Errorf("sctp: server bind address is required")
	}
	if _, err := parseAddrs([]string{c.BindAddr}); err != nil {
		return fmt.Errorf("sctp: server bind address: %w", err)
	}
	if c.Streams == 0 {
		return fmt.Errorf("sctp: server configured stream count is required")
	}
	if c.PPID == 0 {
		return fmt.Errorf("sctp: server configured PPID must be greater than zero")
	}
	if c.DSCP != nil {
		if _, err := DSCPTrafficClass(*c.DSCP); err != nil {
			return fmt.Errorf("sctp: server: %w", err)
		}
	}
	return (ServerRuntimePolicy{
		SCTPReceiveFragmentBytes: c.ReceiveFragmentBytes,
		SCTPMaxMessageBytes:      c.MaxMessageBytes,
		SCTPReceiveQueueEntries:  c.ReceiveQueueEntries,
		SCTPSendQueueEntries:     c.SendQueueEntries,
		SCTPMaxAssociations:      c.MaxAssociations,
	}).Validate("sctp server")
}
