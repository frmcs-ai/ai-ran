// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Target — one managed function's O1 endpoint.
type Target struct {
	Name          string `yaml:"name"` // log label
	Addr          string `yaml:"addr"` // "host:port"
	User          string `yaml:"user"`
	AuthMode      string `yaml:"auth_mode"`      // password-file | private-key-file
	CredentialRef string `yaml:"credential_ref"` // local path; never credential material
	HostKey       string `yaml:"host_key"`       // pinned OpenSSH public key
}

// AccessConfig is the SMO's NETCONF access policy toward the NFs that
// announce themselves with notifyO1Registration. The registration carries
// the endpoint and host key; the credentials are SMO security policy.
type AccessConfig struct {
	Username       string `yaml:"username"`
	AuthMode       string `yaml:"auth_mode"` // password-file | private-key-file
	PasswordFile   string `yaml:"password_file"`
	PrivateKeyFile string `yaml:"private_key_file"`
	// NFs is the per-NF policy for the vendor surfaces an NF announces,
	// keyed by ManagedElement id. Every NF the SMO validates needs an entry;
	// nothing is derived from a default.
	NFs map[string]NFAccessConfig `yaml:"nfs"`
}

// NFAccessConfig is how the SMO authenticates to one NF's vendor surfaces.
type NFAccessConfig struct {
	// ObservabilityAuthMode / ObservabilityBearerTokenFile — the vendor
	// observability surface: none | bearer-file.
	ObservabilityAuthMode        string `yaml:"observability_auth_mode"`
	ObservabilityBearerTokenFile string `yaml:"observability_bearer_token_file"`
	// LocalConfigMaintenanceCredentialFile is the credential the SMO presents
	// to the NF's local configuration editor; set exactly when the NF
	// announces one.
	LocalConfigMaintenanceCredentialFile string `yaml:"local_config_maintenance_credential_file"`
}

// Config — O1 client config.
type Config struct {
	Enable          bool   `yaml:"enable"`
	VESCollectorURL string `yaml:"ves_collector_url"`

	// NotificationRecipientAddress is where NFs send notifyO1Registration
	// (O-RAN WG10 O1; the TS 28.622 NtfSubscriptionControl attribute name).
	// The SMO listens on its host:port and path. Empty disables the
	// receiver.
	NotificationRecipientAddress string       `yaml:"notification_recipient_address"`
	RegistrationsFile            string       `yaml:"registrations_file"`
	RegistrationMaxBodyBytes     int64        `yaml:"registration_max_body_bytes"`
	Access                       AccessConfig `yaml:"access"`

	// These are local deployment policy and mandatory when O1 is enabled.
	RedialEvery        time.Duration `yaml:"redial_every"`
	DialTimeout        time.Duration `yaml:"dial_timeout"`
	ReadBufferBytes    int           `yaml:"read_buffer_bytes"`
	VESShutdownTimeout time.Duration `yaml:"ves_shutdown_timeout"`
	VESMaxBodyBytes    int64         `yaml:"ves_max_body_bytes"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Debugf(format string, args ...any)
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// EventConsumer receives demuxed notifications from any target.
// Implementations must be non-blocking (the Manager will drop on
// back-pressure rather than stall the client goroutine).
type EventConsumer interface {
	OnNotification(target string, n Notification)
}

// Manager owns one Client per runtime Target plus the VES collector.
// The topology reconciler projects managed components through AddTarget.
type Manager struct {
	cfg Config
	log Logger

	mu       sync.RWMutex
	clients  map[string]*Client
	cancels  map[string]context.CancelFunc
	consumer EventConsumer

	ves *VESCollector

	stopOnce sync.Once
	stopCh   chan struct{}
}

// New constructs an unstarted Manager.
func New(cfg Config, log Logger) (*Manager, error) {
	return &Manager{
		cfg:     cfg,
		log:     log,
		clients: make(map[string]*Client),
		cancels: make(map[string]context.CancelFunc),
		stopCh:  make(chan struct{}),
	}, nil
}

// SetConsumer wires the notification fan-out target. Must be called
// before Start so consumers don't miss the initial subscribe.
func (m *Manager) SetConsumer(c EventConsumer) {
	m.mu.Lock()
	m.consumer = c
	m.mu.Unlock()
}

// Start brings up the VES collector. Canonical topology adds managed targets
// through AddTarget after the complete desired graph has been validated.
func (m *Manager) Start(ctx context.Context) error {
	if !m.cfg.Enable {
		m.log.Infof("[o1] disabled")
		return nil
	}
	m.log.Infof("[o1] manager starting redial_interval=%s dial_timeout=%s read_buffer_bytes=%d ves_enabled=%t",
		m.cfg.RedialEvery, m.cfg.DialTimeout, m.cfg.ReadBufferBytes, m.cfg.VESCollectorURL != "")
	if m.cfg.VESCollectorURL != "" {
		v, err := NewVESCollector(m.cfg.VESCollectorURL, m.cfg.VESShutdownTimeout, m.cfg.VESMaxBodyBytes, m.log)
		if err != nil {
			return err
		}
		if err := v.Start(ctx); err != nil {
			return err
		}
		m.ves = v
	}
	return nil
}

// Stop signals every client to disconnect and shuts the VES collector.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() {
		close(m.stopCh)
		m.mu.Lock()
		clients := m.clients
		cancels := m.cancels
		m.clients = make(map[string]*Client)
		m.cancels = make(map[string]context.CancelFunc)
		m.mu.Unlock()
		m.log.Infof("[o1] manager stopping active_targets=%d ves_enabled=%t", len(clients), m.ves != nil)
		for _, cancel := range cancels {
			cancel()
		}
		for _, c := range clients {
			c.Close()
		}
		if m.ves != nil {
			m.ves.Stop()
		}
	})
}

// AddTarget brings up (or replaces) a client for the target. It is safe to
// call after Start and is the runtime projection point for topology changes.
func (m *Manager) AddTarget(ctx context.Context, t Target) {
	if t.Name == "" || t.Addr == "" {
		m.log.Errorf("[o1] target rejected name=%q addr=%q reason=missing-required-identity", t.Name, t.Addr)
		return
	}
	m.mu.Lock()
	existing, replaced := m.clients[t.Name]
	if replaced {
		if cancel := m.cancels[t.Name]; cancel != nil {
			cancel()
		}
		existing.Close()
	}
	c := NewClient(t, m.cfg.DialTimeout, m.cfg.ReadBufferBytes, m.log)
	targetCtx, cancel := context.WithCancel(ctx)
	m.clients[t.Name] = c
	m.cancels[t.Name] = cancel
	consumer := m.consumer
	m.mu.Unlock()
	m.log.Infof("[o1] target projected name=%s addr=%s auth_mode=%s replaced=%t notifications_consumer=%t",
		t.Name, t.Addr, t.AuthMode, replaced, consumer != nil)
	go m.runTarget(targetCtx, c, consumer)
}

// RemoveTarget tears down the named client.
func (m *Manager) RemoveTarget(name string) {
	m.mu.Lock()
	c, ok := m.clients[name]
	cancel := m.cancels[name]
	delete(m.clients, name)
	delete(m.cancels, name)
	m.mu.Unlock()
	if ok {
		if cancel != nil {
			cancel()
		}
		c.Close()
		m.log.Infof("[o1] target removed name=%s addr=%s", name, c.target.Addr)
		return
	}
	m.log.Debugf("[o1] target removal ignored name=%s reason=not-projected", name)
}

// Client returns the live Client for a named target (or nil).
func (m *Manager) Client(name string) *Client {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.clients[name]
}

// VES returns the running collector (may be nil if disabled).
func (m *Manager) VES() *VESCollector { return m.ves }

// runTarget keeps one client connected with backoff. Notifications
// are pumped to the configured consumer.
func (m *Manager) runTarget(ctx context.Context, c *Client, consumer EventConsumer) {
	attempt := uint64(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		default:
		}
		attempt++
		started := time.Now()
		m.log.Debugf("[o1] NETCONF connect attempt target=%s addr=%s attempt=%d timeout=%s",
			c.target.Name, c.target.Addr, attempt, m.cfg.DialTimeout)
		if err := c.Dial(ctx); err != nil {
			m.log.Warnf("[o1] NETCONF connect failed target=%s addr=%s attempt=%d elapsed=%s retry_in=%s error=%v",
				c.target.Name, c.target.Addr, attempt, time.Since(started), m.cfg.RedialEvery, err)
		} else {
			connectedAt := time.Now()
			caps := c.Caps()
			m.log.Infof("[o1] NETCONF session ready target=%s addr=%s attempt=%d connect_latency=%s capabilities=%d candidate=%t notifications=%t",
				c.target.Name, c.target.Addr, attempt, connectedAt.Sub(started), len(caps),
				c.HasCapability(":candidate"), c.HasCapability("notification"))
			if err := c.Subscribe(ctx, consumer); err != nil && !errors.Is(err, context.Canceled) {
				m.log.Warnf("[o1] NETCONF notification stream ended target=%s addr=%s session_uptime=%s retry_in=%s error=%v",
					c.target.Name, c.target.Addr, time.Since(connectedAt), m.cfg.RedialEvery, err)
			} else {
				m.log.Debugf("[o1] NETCONF notification stream closed target=%s addr=%s session_uptime=%s",
					c.target.Name, c.target.Addr, time.Since(connectedAt))
			}
			c.Close()
		}
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-time.After(m.cfg.RedialEvery):
		}
	}
}
