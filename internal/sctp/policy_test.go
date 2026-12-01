// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import (
	"strings"
	"testing"
	"time"
)

func validClientTransportConfig() Config {
	policy := ClientRuntimePolicy{
		ServerRuntimePolicy: ServerRuntimePolicy{
			SCTPReceiveFragmentBytes: 4096,
			SCTPMaxMessageBytes:      65536,
			SCTPReceiveQueueEntries:  17,
			SCTPSendQueueEntries:     19,
		},
		SCTPDialTimeout:              7 * time.Second,
		SCTPReconnectMin:             200 * time.Millisecond,
		SCTPReconnectMax:             9 * time.Second,
		SCTPReconnectFactor:          1.75,
		SCTPReconnectJitterMinFactor: 0.4,
		SCTPReconnectResetAfter:      23 * time.Second,
	}
	return policy.ClientConfig(Config{
		Name: "test-client", Remote: []string{"127.0.0.1:38472"},
		PPID: 62, Streams: 4,
	})
}

func validServerTransportConfig() ServerConfig {
	policy := ServerRuntimePolicy{
		SCTPReceiveFragmentBytes: 8192,
		SCTPMaxMessageBytes:      131072,
		SCTPReceiveQueueEntries:  29,
		SCTPSendQueueEntries:     31,
		SCTPMaxAssociations:      7,
	}
	return policy.ServerConfig(ServerConfig{
		Name: "test-server", BindAddr: "127.0.0.1:38472",
		PPID: 62, Streams: 4,
	})
}

func TestNewRejectsEveryMissingClientRuntimePolicyField(t *testing.T) {
	tests := []struct {
		name string
		want string
		edit func(*Config)
	}{
		{"fragment", "sctp_receive_fragment_bytes", func(c *Config) { c.ReceiveFragmentBytes = 0 }},
		{"message", "sctp_max_message_bytes", func(c *Config) { c.MaxMessageBytes = c.ReceiveFragmentBytes - 1 }},
		{"receive-queue", "sctp_receive_queue_entries", func(c *Config) { c.ReceiveQueueEntries = 0 }},
		{"send-queue", "sctp_send_queue_entries", func(c *Config) { c.SendQueueEntries = 0 }},
		{"dial-timeout", "sctp_dial_timeout", func(c *Config) { c.DialTimeout = 0 }},
		{"reconnect-min", "sctp_reconnect_min", func(c *Config) { c.Backoff.Min = 0 }},
		{"reconnect-max", "sctp_reconnect_max", func(c *Config) { c.Backoff.Max = c.Backoff.Min - time.Nanosecond }},
		{"reconnect-factor", "sctp_reconnect_factor", func(c *Config) { c.Backoff.Factor = 1 }},
		{"reconnect-jitter", "sctp_reconnect_jitter_min_factor", func(c *Config) { c.Backoff.JitterMinFactor = 0 }},
		{"reconnect-reset", "sctp_reconnect_reset_after", func(c *Config) { c.Backoff.ResetAfter = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validClientTransportConfig()
			tt.edit(&cfg)
			client, err := New(cfg, nil)
			if client != nil {
				t.Fatal("New returned a client for invalid policy")
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("New error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestNewAllocatesOnlyConfiguredClientCapacities(t *testing.T) {
	cfg := validClientTransportConfig()
	client, err := New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cap(client.frames); got != cfg.ReceiveQueueEntries {
		t.Fatalf("receive queue capacity = %d, want %d", got, cfg.ReceiveQueueEntries)
	}
	if got := cap(client.send); got != cfg.SendQueueEntries {
		t.Fatalf("send queue capacity = %d, want %d", got, cfg.SendQueueEntries)
	}
	if client.cfg.DialTimeout != cfg.DialTimeout || client.cfg.Backoff != cfg.Backoff {
		t.Fatalf("client timing policy changed: got %+v/%v, want %+v/%v", client.cfg.Backoff, client.cfg.DialTimeout, cfg.Backoff, cfg.DialTimeout)
	}
}

func TestNewServerRejectsMissingRuntimePolicyBeforeAllocation(t *testing.T) {
	tests := []struct {
		name string
		want string
		edit func(*ServerConfig)
	}{
		{"fragment", "sctp_receive_fragment_bytes", func(c *ServerConfig) { c.ReceiveFragmentBytes = 0 }},
		{"message", "sctp_max_message_bytes", func(c *ServerConfig) { c.MaxMessageBytes = c.ReceiveFragmentBytes - 1 }},
		{"receive-queue", "sctp_receive_queue_entries", func(c *ServerConfig) { c.ReceiveQueueEntries = 0 }},
		{"send-queue", "sctp_send_queue_entries", func(c *ServerConfig) { c.SendQueueEntries = 0 }},
		{"associations", "sctp_max_associations", func(c *ServerConfig) { c.MaxAssociations = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := validServerTransportConfig()
			tt.edit(&cfg)
			server, err := NewServer(cfg, nil)
			if server != nil {
				t.Fatal("NewServer returned a server for invalid policy")
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("NewServer error = %v, want %q", err, tt.want)
			}
		})
	}
}

func TestNewServerUsesConfiguredReceiveCapacity(t *testing.T) {
	cfg := validServerTransportConfig()
	server, err := NewServer(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := cap(server.frames); got != cfg.ReceiveQueueEntries {
		t.Fatalf("server receive queue capacity = %d, want %d", got, cfg.ReceiveQueueEntries)
	}
	if server.cfg.SendQueueEntries != cfg.SendQueueEntries {
		t.Fatalf("per-association send capacity = %d, want %d", server.cfg.SendQueueEntries, cfg.SendQueueEntries)
	}
}
