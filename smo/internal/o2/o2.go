// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o2

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	vnflcm "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/dms"
	o2ims_inventory "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/inventory"
	o2ims_monitoring "github.com/mmt/mmt-studio-gnb/codecs/gen/o2/ims/monitoring"
)

// Config is the SMO's configured O-Cloud.
type Config struct {
	Enable bool `yaml:"enable"`
	// APIRoot is the O-Cloud's {apiRoot} (ETSI GS NFV-SOL 013 clause 4.1):
	// the O2ims APIs are produced under it.
	APIRoot               string        `yaml:"api_root"`
	AuthMode              string        `yaml:"auth_mode"`
	BearerTokenFile       string        `yaml:"bearer_token_file"`
	HTTPTimeout           time.Duration `yaml:"http_timeout"`
	ResponseMaxBytes      int64         `yaml:"response_max_bytes"`
	InventorySyncInterval time.Duration `yaml:"inventory_sync_interval"`
	LCMPollInterval       time.Duration `yaml:"lcm_poll_interval"`
	// CallbackListenAddr, when set, is the listener the SMO's notification
	// endpoints are served on, and CallbackBaseURL is where the O-Cloud
	// reaches them; the Manager then subscribes to inventory changes, alarm
	// changes and VNF LCM notifications.
	CallbackListenAddr string `yaml:"callback_listen_addr"`
	CallbackBaseURL    string `yaml:"callback_base_url"`
	// The VNF package catalog.
	ArtifactRepositoryURL string       `yaml:"artifact_repository_url"`
	PackageStoreDirectory string       `yaml:"package_store_directory"`
	VnfPackages           []PackageRef `yaml:"vnf_packages"`
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Manager composes the clients of the configured O-Cloud, keeps the
// inventory, alarm and VNF instance snapshots the dashboard and the NFO
// read, and holds the package catalog.
type Manager struct {
	cfg   Config
	log   Logger
	http  *http.Client
	token string

	inventory  *InventoryClient
	monitoring *MonitoringClient
	catalog    *Catalog
	callbacks  *Callbacks

	mu        sync.RWMutex
	snapshot  Snapshot
	syncedAt  time.Time
	lastError string

	stopOnce sync.Once
	stopCh   chan struct{}
}

// Snapshot is the last successfully read state of the O-Cloud.
type Snapshot struct {
	OCloud             o2ims_inventory.OCloudInfo
	DeploymentManagers []o2ims_inventory.DeploymentManagerInfo
	ResourceTypes      []o2ims_inventory.ResourceTypeInfo
	ResourcePools      []o2ims_inventory.ResourcePoolInfo
	Resources          map[string][]o2ims_inventory.ResourceInfo
	Alarms             []o2ims_monitoring.AlarmEventRecord
	// VnfInstances holds every deployment manager's VNF instances, keyed by
	// deploymentManagerId.
	VnfInstances map[string][]vnflcm.VnfInstance
}

// New constructs the Manager. It fails when the configuration is enabled
// but incomplete; nothing is defaulted.
func New(ctx context.Context, cfg Config, log Logger) (*Manager, error) {
	if !cfg.Enable {
		return &Manager{cfg: cfg, log: log, stopCh: make(chan struct{})}, nil
	}
	if root, err := url.Parse(cfg.APIRoot); err != nil || (root.Scheme != "http" && root.Scheme != "https") || root.Host == "" || root.Path != "" {
		return nil, errors.New("o2: api_root must be an absolute HTTP(S) origin without a path")
	}
	if cfg.HTTPTimeout <= 0 || cfg.ResponseMaxBytes <= 0 || cfg.InventorySyncInterval <= 0 || cfg.LCMPollInterval <= 0 {
		return nil, errors.New("o2: http_timeout, response_max_bytes, inventory_sync_interval and lcm_poll_interval must be positive")
	}
	if (cfg.CallbackBaseURL == "") != (cfg.CallbackListenAddr == "") {
		return nil, errors.New("o2: callback_listen_addr and callback_base_url are set together")
	}
	if cfg.CallbackBaseURL != "" {
		if base, err := url.Parse(cfg.CallbackBaseURL); err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
			return nil, errors.New("o2: callback_base_url must be an absolute HTTP(S) URL")
		}
	}
	token := ""
	switch cfg.AuthMode {
	case "none":
	case "bearer-file":
		loaded, err := LoadBearerToken(cfg.BearerTokenFile)
		if err != nil {
			return nil, err
		}
		token = loaded
	default:
		return nil, fmt.Errorf("o2: auth_mode %q must be none or bearer-file", cfg.AuthMode)
	}
	httpClient := NewHTTPClient(cfg.HTTPTimeout)
	catalog, err := LoadCatalog(ctx, cfg.ArtifactRepositoryURL, cfg.PackageStoreDirectory, cfg.VnfPackages, httpClient)
	if err != nil {
		return nil, err
	}
	m := &Manager{cfg: cfg, log: log, http: httpClient, token: token, catalog: catalog, stopCh: make(chan struct{})}
	m.inventory = NewInventoryClient(cfg.APIRoot, httpClient, token, cfg.ResponseMaxBytes)
	m.monitoring = NewMonitoringClient(cfg.APIRoot, httpClient, token, cfg.ResponseMaxBytes)
	m.callbacks = NewCallbacks(log, token, cfg.ResponseMaxBytes)
	return m, nil
}

// Enabled reports whether an O-Cloud is configured.
func (m *Manager) Enabled() bool { return m.cfg.Enable }

// Inventory returns the inventory client (nil when disabled).
func (m *Manager) Inventory() *InventoryClient { return m.inventory }

// Monitoring returns the monitoring client (nil when disabled).
func (m *Manager) Monitoring() *MonitoringClient { return m.monitoring }

// Catalog returns the package catalog (nil when disabled).
func (m *Manager) Catalog() *Catalog { return m.catalog }

// Callbacks returns the notification receivers (nil when disabled).
func (m *Manager) Callbacks() *Callbacks { return m.callbacks }

// DMS resolves a deployment manager to its O2dms client through the
// DeploymentManagerInfo.serviceUri the inventory publishes.
func (m *Manager) DMS(ctx context.Context, deploymentManagerID string) (*VnflcmClient, error) {
	if m.inventory == nil {
		return nil, errors.New("o2: no O-Cloud is configured")
	}
	dm, err := m.inventory.DeploymentManager(ctx, deploymentManagerID)
	if err != nil {
		return nil, fmt.Errorf("deployment manager %s: %w", deploymentManagerID, err)
	}
	return m.dmsOf(dm), nil
}

func (m *Manager) dmsOf(dm o2ims_inventory.DeploymentManagerInfo) *VnflcmClient {
	return NewVnflcmClient(strings.TrimRight(dm.ServiceUri, "/"), m.http, m.token, m.cfg.ResponseMaxBytes, m.cfg.LCMPollInterval)
}

// Start kicks off the background sync and, when a callback base URL is
// configured, the subscriptions.
func (m *Manager) Start(ctx context.Context) error {
	if !m.cfg.Enable {
		m.log.Infof("[o2] disabled")
		return nil
	}
	m.log.Infof("[o2] start apiRoot=%s packages=%d", m.cfg.APIRoot, len(m.catalog.packages))
	go m.runSync(ctx)
	return nil
}

// Stop signals the background loop to wind down.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() { close(m.stopCh) })
}

// Snapshot returns the last synced state.
func (m *Manager) Snapshot() Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.snapshot
}

// SyncState reports when the snapshot was last refreshed and the last
// error, so the dashboard never shows an empty inventory as "healthy".
func (m *Manager) SyncState() (time.Time, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.syncedAt, m.lastError
}

// VnfInstances returns every synced VNF instance across deployment
// managers.
func (m *Manager) VnfInstances() []vnflcm.VnfInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []vnflcm.VnfInstance
	ids := make([]string, 0, len(m.snapshot.VnfInstances))
	for id := range m.snapshot.VnfInstances {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		out = append(out, m.snapshot.VnfInstances[id]...)
	}
	return out
}

func (m *Manager) runSync(ctx context.Context) {
	ticker := time.NewTicker(m.cfg.InventorySyncInterval)
	defer ticker.Stop()
	m.syncOnce(ctx)
	if m.cfg.CallbackBaseURL != "" {
		m.subscribe(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.syncOnce(ctx)
		}
	}
}

// syncOnce refreshes the whole snapshot. A failed list leaves the previous
// value of that list in place and records the error.
func (m *Manager) syncOnce(ctx context.Context) {
	var errs []string
	m.mu.RLock()
	next := m.snapshot
	m.mu.RUnlock()
	if cloud, err := m.inventory.OCloud(ctx); err != nil {
		errs = append(errs, err.Error())
	} else {
		next.OCloud = cloud
	}
	if managers, err := m.inventory.DeploymentManagers(ctx); err != nil {
		errs = append(errs, err.Error())
	} else {
		next.DeploymentManagers = managers
		instances := map[string][]vnflcm.VnfInstance{}
		for _, dm := range managers {
			list, err := m.dmsOf(dm).VnfInstances(ctx, "")
			if err != nil {
				errs = append(errs, err.Error())
				if previous, ok := next.VnfInstances[dm.DeploymentManagerId]; ok {
					instances[dm.DeploymentManagerId] = previous
				}
				continue
			}
			instances[dm.DeploymentManagerId] = list
		}
		next.VnfInstances = instances
	}
	if types, err := m.inventory.ResourceTypes(ctx); err != nil {
		errs = append(errs, err.Error())
	} else {
		next.ResourceTypes = types
	}
	if pools, err := m.inventory.ResourcePools(ctx); err != nil {
		errs = append(errs, err.Error())
	} else {
		next.ResourcePools = pools
		resources := map[string][]o2ims_inventory.ResourceInfo{}
		for _, pool := range pools {
			list, err := m.inventory.Resources(ctx, pool.ResourcePoolId)
			if err != nil {
				errs = append(errs, err.Error())
				continue
			}
			resources[pool.ResourcePoolId] = list
		}
		next.Resources = resources
	}
	if alarms, err := m.monitoring.Alarms(ctx, ""); err != nil {
		errs = append(errs, err.Error())
	} else {
		next.Alarms = alarms
	}
	m.mu.Lock()
	m.snapshot = next
	m.syncedAt = time.Now()
	m.lastError = ""
	if len(errs) > 0 {
		m.lastError = strings.Join(errs, "; ")
	}
	m.mu.Unlock()
	for _, message := range errs {
		m.log.Warnf("[o2] sync: %s", message)
	}
}

// subscribe registers the SMO's notification endpoints: one inventory
// subscription, one alarm subscription and one VNF LCM subscription per
// deployment manager, reusing subscriptions that already name the
// endpoint.
func (m *Manager) subscribe(ctx context.Context) {
	base := strings.TrimRight(m.cfg.CallbackBaseURL, "/")
	inventoryCallback := base + InventoryCallbackPath
	if existing, err := m.inventory.Subscriptions(ctx, FilterEq("callback", inventoryCallback)); err != nil {
		m.log.Warnf("[o2] inventory subscriptions: %v", err)
	} else if len(existing) == 0 {
		if _, err := m.inventory.Subscribe(ctx, o2ims_inventory.InventorySubscriptionRequest{Callback: inventoryCallback}); err != nil {
			m.log.Warnf("[o2] inventory subscription: %v", err)
		}
	}
	alarmCallback := base + AlarmCallbackPath
	if existing, err := m.monitoring.Subscriptions(ctx, FilterEq("callback", alarmCallback)); err != nil {
		m.log.Warnf("[o2] alarm subscriptions: %v", err)
	} else if len(existing) == 0 {
		if _, err := m.monitoring.Subscribe(ctx, o2ims_monitoring.AlarmSubscriptionRequest{Callback: alarmCallback}); err != nil {
			m.log.Warnf("[o2] alarm subscription: %v", err)
		}
	}
	for _, dm := range m.Snapshot().DeploymentManagers {
		if _, err := m.dmsOf(dm).Subscribe(ctx, vnflcm.LccnSubscriptionRequest{CallbackUri: base + VnflcmCallbackPath}); err != nil {
			m.log.Warnf("[o2] VNF LCM subscription at %s: %v", dm.DeploymentManagerId, err)
		}
	}
}
