// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command smo - Service Management and Orchestration. Hosts the
// Non-RT RIC, drives O1 toward managed RAN functions, O2 toward
// O-Cloud, and A1 toward Near-RT RIC.
//
// Init order:
//
//  1. Parse config (YAML + env + flags).
//  2. Start internal OAM (so subsequent boot failures get reported
//     through the same channel as steady-state alarms).
//  3. Start O2 deployment clients and the empty O1 connection manager.
//  4. Load canonical topology, validate it, and project active CU/DU/RIC
//     endpoints into O1 and unified observability.
//  5. Start A1 producer + Non-RT RIC framework toward Near-RT RICs.
//  6. Start R1 server for rApp connections.
//  7. Start NFO (drives O2dms based on Non-RT RIC + operator intent).
//  8. Block on SIGINT / SIGTERM; teardown in reverse.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/smo/internal/a1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/audit"
	"github.com/mmt/mmt-studio-gnb/smo/internal/auth"
	"github.com/mmt/mmt-studio-gnb/smo/internal/cmstore"
	"github.com/mmt/mmt-studio-gnb/smo/internal/config"
	"github.com/mmt/mmt-studio-gnb/smo/internal/intent"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfdeployment"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nfo"
	"github.com/mmt/mmt-studio-gnb/smo/internal/nonrtric"
	"github.com/mmt/mmt-studio-gnb/smo/internal/notify"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o1"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
	"github.com/mmt/mmt-studio-gnb/smo/internal/oam"
	"github.com/mmt/mmt-studio-gnb/smo/internal/observability"
	"github.com/mmt/mmt-studio-gnb/smo/internal/rapp"
	"github.com/mmt/mmt-studio-gnb/smo/internal/targets"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topology"
	"github.com/mmt/mmt-studio-gnb/smo/internal/topologyruntime"
	"github.com/mmt/mmt-studio-gnb/smo/internal/webservice"
)

var (
	buildSHA  = "dev"
	buildTime = "unknown"
)

// intentApplyFn returns the "Apply now" entry-point the dashboard
// /intent page hits when the operator clicks Apply on a target. We
// resolve the reconciler at call time so the closure works even when
// the reconciler is created later in startup.
func intentApplyFn(rec *intent.Reconciler) func(ctx context.Context, target string) error {
	if rec == nil {
		return nil
	}
	return rec.ApplyOne
}

func main() {
	if handled, err := runPasswordTool(os.Args[1:], os.Stdin, os.Stdout); handled {
		if err != nil {
			log.Fatalf("hash-password: %v", err)
		}
		return
	}
	cfgPath, err := config.ResolvePath(os.Args[1:], os.Getenv("SMO_CONFIG"))
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cfg, err := config.LoadFile(cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if err := cfg.ApplyEnv(); err != nil {
		log.Fatalf("config environment: %v", err)
	}
	parsedCfgPath := flag.String("config", cfgPath, "path to mandatory YAML config")
	cfg.ApplyFlags(flag.CommandLine)
	flag.Parse()
	if *parsedCfgPath != cfgPath {
		log.Fatalf("config path changed after YAML load: %q != %q", *parsedCfgPath, cfgPath)
	}
	if err := cfg.ValidateRuntime(); err != nil {
		log.Fatalf("config: %v", err)
	}
	// Load dashboard credentials before any runtime subsystem starts. A bad or
	// unreadable configured credential store must never leave an API listener
	// running without the intended authenticator.
	var dashboardAuth *auth.Authenticator
	if cfg.Dashboard.Enable {
		dashboardAuth, err = auth.New(auth.Config{
			Mode:       cfg.Dashboard.Auth.Mode,
			UsersFile:  cfg.Dashboard.Auth.UsersFile,
			TokensFile: cfg.Dashboard.Auth.TokensFile,
			Realm:      cfg.Dashboard.Auth.Realm,
		})
		if err != nil {
			log.Fatalf("dashboard auth: %v", err)
		}
	}
	log.Printf("smo start: build=%s @ %s, config=%s [%s]",
		buildSHA, buildTime, cfgPath, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Structured logger backed by libs/logger. The dashboard's
	// /logs page reads from a LogRing slog.Handler attached via
	// ExtraHandlers so every record lands on stderr (text or
	// JSON) AND in the ring buffer. Per-subsystem level filtering
	// follows the validated local logging policy.
	logRing, err := logpkg.NewRing(cfg.LogRingEntries)
	if err != nil {
		log.Fatalf("log ring: %v", err)
	}
	logger, logSink, err := logpkg.NewWithFile(logpkg.Config{
		Service:       "smo",
		Level:         cfg.LogLevel,
		Format:        cfg.LogFormat,
		ModuleLevels:  cfg.LogModuleLevels,
		ExtraHandlers: []slog.Handler{logRing.Handler()},
		FileLog: logpkg.FileLogConfig{
			Path:       cfg.LogFile,
			MaxBytes:   cfg.LogFileMaxBytes,
			MaxBackups: cfg.LogFileMaxBackups,
		},
	})
	if err != nil {
		log.Fatalf("logger: %v", err)
	}
	if logSink != nil {
		defer logSink.Close()
	}
	var localConsole *configconsole.Manager
	var localConsoleName string
	if cfg.Dashboard.LocalConfig.Enabled {
		localConfigPath, pathErr := filepath.Abs(cfgPath)
		if pathErr != nil {
			log.Fatalf("SMO local config path: %v", pathErr)
		}
		for _, target := range cfg.Dashboard.Observability.Targets {
			if target.Source == observability.SourceLocal && target.Scope == observability.ScopeEstate && target.Role == "smo" {
				localConsoleName = target.Name
			}
		}
		localConsole, err = configconsole.New(configconsole.Options{Policy: cfg.Dashboard.LocalConfig, ConfigPath: localConfigPath, Instance: localConsoleName, Role: "smo", Effective: cfg,
			Validator: func(raw []byte) error {
				candidate, err := config.Decode(raw)
				if err != nil {
					return err
				}
				return candidate.ValidateRuntime()
			},
			Canonicalize: func(raw []byte) (any, error) { return config.Decode(raw) },
		})
		if err != nil {
			log.Fatalf("SMO local console: %v", err)
		}
		if err := localConsole.AttachLogControl(ctx, configconsole.GoLogEngine(logger)); err != nil {
			log.Fatalf("SMO log control: %v", err)
		}
		if err := localConsole.AttachLogStorage(logRing, logSink); err != nil {
			log.Fatalf("SMO log storage: %v", err)
		}
	}
	// 2) OAM first — health + metrics + audit + trace + alarm
	//    correlator + KPI engine. The latter two are the observability
	//    sinks the VES bridge writes into and the dashboard reads.
	oamMgr := oam.New(cfg.OAM, logpkg.Module(logger, "oam"))
	if err := oamMgr.Start(ctx); err != nil {
		logger.Errorf("oam.Start: %v", err)
		return
	}
	defer oamMgr.Stop()
	corr := oam.NewAlarmCorrelator(cfg.OAM.AlarmCorrelationWindow)
	kpiEng, err := oam.NewKPIEngine(cfg.OAM.KPISeriesEntries)
	if err != nil {
		logger.Errorf("kpi engine: %v", err)
		return
	}

	// 3) O2 clients — inventory, alarms and VNF instances of the configured
	//    O-Cloud plus the VNF package catalog; the dashboard's NF deployment
	//    client is wired below.
	var o2mgr *o2.Manager
	if cfg.O2.Enable {
		m, err := o2.New(ctx, cfg.O2, logpkg.Module(logger, "o2"))
		if err != nil {
			logger.Errorf("o2.New: %v", err)
			return
		}
		if err := m.Start(ctx); err != nil {
			logger.Errorf("o2.Start: %v", err)
			return
		}
		defer m.Stop()
		o2mgr = m
		if cfg.O2.CallbackListenAddr != "" {
			receiverMux := http.NewServeMux()
			m.Callbacks().MountRoutes(receiverMux)
			receiver := &http.Server{Addr: cfg.O2.CallbackListenAddr, Handler: receiverMux, ReadHeaderTimeout: 5 * time.Second}
			go func() {
				logger.Infof("[o2] notification endpoints listening on %s (%s)", cfg.O2.CallbackListenAddr, cfg.O2.CallbackBaseURL)
				if err := receiver.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Errorf("[o2] notification receiver: %v", err)
				}
			}()
			defer receiver.Close()
		}
	}

	// 4) O1 client manager — NETCONF toward managed RAN functions
	//    + VES collector for FM/PM.
	var o1mgr *o1.Manager
	if cfg.O1.Enable {
		m, err := o1.New(cfg.O1, logpkg.Module(logger, "o1"))
		if err != nil {
			logger.Errorf("o1.New: %v", err)
			return
		}
		if err := m.Start(ctx); err != nil {
			logger.Errorf("o1.Start: %v", err)
			return
		}
		defer m.Stop()
		o1mgr = m
		// Wire the VES collector into the OAM bridge so fault and
		// measurement events arriving from NEs land in the same
		// AlarmCorrelator + KPIEngine the dashboard reads.
		if v := m.VES(); v != nil {
			v.SetConsumer(newVESBridge(corr, kpiEng, oamMgr.Audit(), logpkg.Module(logger, "ves-bridge")))
			logger.Infof("[oam] VES → AlarmCorrelator+KPIEngine bridge wired")
		}
	}

	// NETCONF notification consumer wired below after auditRec
	// exists (see "[notify] consumer wired" near line ~390).

	// 5) A1 producer + Non-RT RIC framework.
	var a1mgr *a1.Manager
	if cfg.A1.Enable {
		a1mgr = a1.New(cfg.A1, logpkg.Module(logger, "a1"))
		if err := a1mgr.Start(ctx); err != nil {
			logger.Errorf("a1.Start: %v", err)
			return
		}
		defer a1mgr.Stop()
	}

	var nrt *nonrtric.Framework
	if cfg.NonRTRIC.Enable {
		nrt = nonrtric.New(cfg.NonRTRIC, a1mgr, logpkg.Module(logger, "nonrtric"))
		if err := nrt.Start(ctx); err != nil {
			logger.Errorf("nonrtric.Start: %v", err)
			return
		}
		defer nrt.Stop()
	}

	// 6) R1 surface for rApp connections.
	var rappHub *rapp.Hub
	if cfg.RApp.Enable {
		rappHub = rapp.New(cfg.RApp, logpkg.Module(logger, "rapp"))
		if err := rappHub.Start(ctx); err != nil {
			logger.Errorf("rapp.Start: %v", err)
			return
		}
		defer rappHub.Stop()

		// 6b) Wire SMO producers into the Hub so rApps see real events
		//     from boot, not just heartbeats. Each goroutine reads from
		//     a subsystem signal and republishes via Hub helpers.
		startRAppProducers(ctx, rappHub, a1mgr, nrt, cfg.RApp, logpkg.Module(logger, "rapp-producers"))
	}

	// 7) NFO drives O2dms VNF instances only. O2 observations never
	//    bypass canonical topology to become managed O1 endpoints.
	var nfoMgr *nfo.Orchestrator
	if cfg.NFO.Enable {
		nfoMgr = nfo.New(cfg.NFO, o2mgr, logpkg.Module(logger, "nfo"))
		if err := nfoMgr.Start(ctx); err != nil {
			logger.Errorf("nfo.Start: %v", err)
			return
		}
		defer nfoMgr.Stop()
	}

	// 8) Canonical topology store plus its process-local O1 projection.
	//    The versioned topology document is the only endpoint and relationship
	//    authority; the component index contains runtime projection state only.
	targetReg := targets.New()
	var topologyStore *topology.Store
	if cfg.Dashboard.Enable {
		topologyStore = topology.NewStore(cfg.Dashboard.TopologyFile)
		if err := topologyStore.Load(); err != nil {
			logger.Errorf("topology.Load: %v", err)
			return
		}
	}

	// 9a) CM snapshot store + reconciler. Keeps a per-target cache of
	//     the latest <get-config> reply so the dashboard's drift
	//     detector and the intent reconciler don't dial the device on
	//     every page render. Always-on when the dashboard runs.
	var cmStore *cmstore.Store
	var cmRec *cmstore.Reconciler
	if cfg.Dashboard.Enable {
		cmStore = cmstore.New(cfg.Dashboard.CMStoreDir)
	}

	// 9b) Intent store + reconciler. Persists the operator's desired
	//     state per target and pushes via NETCONF EditCommit when it
	//     drifts from what's currently on the device.
	var intentStore *intent.Store
	var intentRec *intent.Reconciler
	if cfg.Dashboard.Enable {
		intentStore = intent.New(cfg.Dashboard.IntentDir)
	}

	// 10) Dashboard — SSR HTTP front-end. Bundles every subsystem so
	//     operators have one URL for inventory, intents, alarms,
	//     KPIs, logs, audit, and most importantly Targets (CM source).
	if cfg.Dashboard.Enable {
		wsCfg := webservice.Config{
			Enabled:                       true,
			ListenAddr:                    cfg.Dashboard.ListenAddr,
			TLSCertFile:                   cfg.Dashboard.TLSCertFile,
			TLSKeyFile:                    cfg.Dashboard.TLSKeyFile,
			RequestTimeout:                cfg.Dashboard.RequestTimeout,
			ShortRequestTimeout:           cfg.Dashboard.ShortRequestTimeout,
			TargetRequestTimeout:          cfg.Dashboard.TargetRequestTimeout,
			TopologyFormMaxBytes:          cfg.Dashboard.TopologyFormMaxBytes,
			TopologyDeleteFormMaxBytes:    cfg.Dashboard.TopologyDeleteFormMaxBytes,
			LocalConfigProxyMaxBodyBytes:  cfg.Dashboard.LocalConfigProxyMaxBodyBytes,
			LocalConfigProxyTargetTimeout: cfg.Dashboard.LocalConfigProxyTargetTimeout,
			ProtocolMSC:                   cfg.Dashboard.ProtocolMSC,
			ProtocolEvidence:              cfg.Dashboard.ProtocolEvidence,
			ProtocolConnections:           cfg.Dashboard.ProtocolConnections,
			ShutdownTimeout:               cfg.Dashboard.ShutdownTimeout,
			StreamHeartbeatInterval:       cfg.Dashboard.StreamHeartbeatInterval,
			StreamBufferEntries:           cfg.Dashboard.StreamBufferEntries,
			LogDefaultEntries:             cfg.Dashboard.LogDefaultEntries,
			LogMaxEntries:                 cfg.Dashboard.LogMaxEntries,
			ObservabilityRefreshInterval:  cfg.Dashboard.Observability.PollInterval,
			HTTPReadHeaderTimeout:         cfg.Dashboard.HTTPReadHeaderTimeout,
			HTTPReadTimeout:               cfg.Dashboard.HTTPReadTimeout,
			HTTPWriteTimeout:              cfg.Dashboard.HTTPWriteTimeout,
			RadioCatalog:                  cfg.Dashboard.RadioCatalog,
		}
		deps := webservice.Deps{
			LocalConfig:     localConsole,
			LocalConfigName: localConsoleName,
			ServiceName:     "smo",
			BuildSHA:        buildSHA,
			SMOID:           cfg.SMOID,
			ConfigSummary:   cfg.String(),
			Targets:         webservice.TargetsAdapter{Reg: targetReg},
		}
		deps.O1Access = cfg.O1.Access
		if cfg.O1.NotificationRecipientAddress != "" {
			registrations, registrationErr := o1registration.OpenStore(cfg.O1.RegistrationsFile)
			if registrationErr != nil {
				logger.Errorf("o1 registrations: %v", registrationErr)
				return
			}
			recipient, _ := url.Parse(cfg.O1.NotificationRecipientAddress)
			receiverMux := http.NewServeMux()
			receiverPath := recipient.Path
			if receiverPath == "" {
				receiverPath = "/"
			}
			receiverMux.Handle(receiverPath, o1registration.Receiver{Store: registrations, MaxBodyBytes: cfg.O1.RegistrationMaxBodyBytes, Log: logpkg.Module(logger, "o1-registration")})
			receiver := &http.Server{Addr: recipient.Host, Handler: receiverMux, ReadHeaderTimeout: 5 * time.Second}
			go func() {
				logger.Infof("[o1/registration] notification recipient listening on %s%s", recipient.Host, receiverPath)
				if err := receiver.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
					logger.Errorf("[o1/registration] receiver: %v", err)
				}
			}()
			defer receiver.Close()
			deps.O1Registrations = registrations
		}
		if cfg.Dashboard.NfDeploymentEnable {
			deploymentClient, deploymentErr := nfdeployment.New(o2mgr, nfdeployment.Config{RequestTimeout: cfg.Dashboard.NfDeploymentRequestTimeout})
			if deploymentErr != nil {
				logger.Errorf("nf deployment client: %v", deploymentErr)
				return
			}
			deps.NfDeployment = deploymentClient
		}
		if nrt != nil {
			deps.NonRTRIC = nrt
		}
		if a1mgr != nil {
			deps.A1 = a1mgr
		}
		if o1mgr != nil {
			deps.O1 = webservice.O1Adapter{M: o1mgr, Registry: targetReg}
		} else {
			deps.O1 = webservice.O1Adapter{Registry: targetReg}
		}
		if o2mgr != nil {
			deps.O2 = webservice.O2Adapter{M: o2mgr}
		}
		if nfoMgr != nil {
			deps.NFO = nfoMgr
		}
		if rappHub != nil {
			deps.RApp = rappHub
		}
		if oamMgr != nil {
			deps.OAM = webservice.OAMAdapter{
				Mgr:        oamMgr,
				Correlator: corr,
				KPI:        kpiEng,
				Audit:      oamMgr.Audit(),
			}
		}
		// Bind the local KPIEngine pub/sub channel to the dashboard's SSE feed.
		// This is an SMO observability interface, not a TS 28.532 MnS endpoint.
		deps.StreamingPM = kpiEng
		// Expose the structured logger ring as the /logs source.
		deps.Logs = webservice.LogsAdapter{
			TailFn:  logRing.Tail,
			ClearFn: logRing.Clear,
		}
		if logSink != nil {
			deps.LogFile = logSink
		}
		var collector *observability.Collector
		if cfg.Dashboard.Observability.Enable {
			collector, err = observability.New(
				cfg.Dashboard.Observability,
				webservice.LocalObservabilitySource{OAM: deps.OAM, Logs: deps.Logs},
				logpkg.Module(logger, "observability"),
			)
			if err != nil {
				logger.Errorf("observability.New: %v", err)
				return
			}
			collector.Start(ctx)
			deps.Observability = collector
		}

		topologyAdapter := &webservice.TopologyAdapter{
			Store: topologyStore, ProcessContext: ctx,
			Timeout: cfg.Dashboard.TargetRequestTimeout, CMCache: cmStore,
		}
		if o1mgr != nil && collector != nil {
			preflight, preflightErr := webservice.NewTopologyPreflight(webservice.TopologyPreflightConfig{
				Enabled:          true,
				DialTimeout:      cfg.O1.DialTimeout,
				ReadBufferBytes:  cfg.O1.ReadBufferBytes,
				HTTPTimeout:      cfg.Dashboard.Observability.RequestTimeout,
				ResponseMaxBytes: cfg.Dashboard.Observability.ResponseMaxBytes,
				Workers:          cfg.Dashboard.TopologyPreflightWorkers,
				MaxRedirects:     cfg.Dashboard.TopologyPreflightMaxRedirects,
			}, logpkg.Module(logger, "topology-preflight"))
			if preflightErr != nil {
				logger.Errorf("topology preflight: %v", preflightErr)
				return
			}
			deps.TopologyPreflight = preflight
			runtimeController, controllerErr := topologyruntime.NewController(
				ctx, targetReg, o1mgr, collector, cfg.Dashboard.Observability.Targets,
			)
			if controllerErr != nil {
				logger.Errorf("topology runtime: %v", controllerErr)
				return
			}
			topologyAdapter.Runtime = runtimeController
		}
		if err := topologyAdapter.ReconcileCurrent(); err != nil {
			logger.Errorf("topology initial reconcile: %v", err)
			return
		}
		go func() {
			ticker := time.NewTicker(cfg.Dashboard.TopologyReconcileInterval)
			defer ticker.Stop()
			pending := false
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := topologyAdapter.ReconcileCurrent(); err != nil {
						if !pending {
							logger.Errorf("topology runtime convergence pending: %v", err)
						}
						pending = true
						continue
					}
					if pending {
						logger.Infof("topology runtime convergence restored at revision %d", topologyAdapter.Snapshot().Revision)
						pending = false
					}
				}
			}
		}()
		deps.Topology = topologyAdapter
		if a1mgr != nil && cfg.A1.StatusCallbackListenerMode == "dashboard-auth-none" {
			deps.A1Receiver = a1mgr.Receiver()
		}

		// Start the cmstore + intent reconcilers once we know o1mgr
		// is non-nil; otherwise their fetcher/applier would no-op.
		// Wire dashboard deps so the new pages can read both stores.
		if cmStore != nil {
			deps.CM = webservice.CMStoreAdapter{Store: cmStore}
			if o1mgr != nil {
				cmRec = cmstore.NewReconciler(
					cmStore,
					webservice.CMStoreFetcher{M: o1mgr},
					webservice.RegistryLister{Reg: targetReg},
					logpkg.Module(logger, "cmstore"),
					cfg.Dashboard.CMReconcileInterval,
					cfg.Dashboard.CMRequestTimeout,
				)
				cmRec.Start(ctx)
				defer cmRec.Stop()
				deps.CMReconcile = cmRec.Tick
			}
		}
		// Audit recorder — append-only operator-action log. Hydrates
		// in-memory ring from the tail of the JSONL file at boot so
		// the dashboard list isn't empty after restart.
		var auditRec *audit.Recorder
		{
			auditRec = audit.New(
				cfg.Dashboard.AuditFile,
				cfg.Dashboard.AuditRingEntries,
				cfg.Dashboard.AuditScannerInitialBytes,
				cfg.Dashboard.AuditScannerMaxBytes,
			)
			if err := auditRec.Open(); err != nil {
				logger.Errorf("audit open %s: %v", cfg.Dashboard.AuditFile, err)
				return
			}
			logger.Infof("[audit] recording to %s (ring=%d)", cfg.Dashboard.AuditFile, cfg.Dashboard.AuditRingEntries)
			auditRec.Record(audit.Event{
				Actor: "system", Subsystem: "system", Action: "start",
				Resource: "smo", Message: "SMO started",
			})
		}

		// NETCONF notifications are routed into the configured audit log
		// and alarm correlator.
		if o1mgr != nil && auditRec != nil {
			consumer := notify.New(auditRec, corr, logpkg.Module(logger, "notify"))
			o1mgr.SetConsumer(consumer)
			logger.Infof("[notify] NETCONF notification consumer wired → audit + alarm correlator")
		}

		if intentStore != nil {
			if o1mgr != nil {
				intentRec = intent.NewReconciler(
					intentStore,
					webservice.IntentApplier{M: o1mgr},
					webservice.RegistryLister{Reg: targetReg},
					logpkg.Module(logger, "intent"),
					cfg.Dashboard.IntentReconcileInterval,
					cfg.Dashboard.IntentRequestTimeout,
				)
				intentRec.Start(ctx)
				defer intentRec.Stop()
			}
			deps.Intent = webservice.IntentAdapter{
				Store:   intentStore,
				ApplyFn: intentApplyFn(intentRec),
			}
		}

		if auditRec != nil {
			deps.Audit = auditRec
		}
		deps.Auth = dashboardAuth
		logger.Infof("[ws] auth mode=%s", dashboardAuth.Mode())

		ws, err := webservice.New(wsCfg, deps, logpkg.Module(logger, "webservice"))
		if ws != nil {
			ws.SetIntrospection(
				map[string]string{
					"audit_file":    cfg.Dashboard.AuditFile,
					"intent_dir":    cfg.Dashboard.IntentDir,
					"o2_api_root":   cfg.O2.APIRoot,
					"cm_store_dir":  cfg.Dashboard.CMStoreDir,
					"topology_file": cfg.Dashboard.TopologyFile,
				},
				map[string]time.Duration{
					"cm_reconcile_interval":         cfg.Dashboard.CMReconcileInterval,
					"intent_reconcile_interval":     cfg.Dashboard.IntentReconcileInterval,
					"local_config_proxy_timeout":    cfg.Dashboard.LocalConfigProxyTargetTimeout,
					"topology_reconcile_interval":   cfg.Dashboard.TopologyReconcileInterval,
					"nf_deployment_request_timeout": cfg.Dashboard.NfDeploymentRequestTimeout,
				},
			)
		}
		if err != nil {
			logger.Errorf("webservice.New: %v", err)
			return
		}
		if err := ws.Start(ctx); err != nil {
			logger.Errorf("webservice.Start: %v", err)
			return
		}
		defer ws.Stop()
	}

	// Keep references alive on disabled paths so the linter doesn't
	// strip the unused-but-wired symbols.
	_ = o2mgr
	_ = o1mgr
	_ = nrt
	_ = rappHub
	_ = nfoMgr
	_ = cmStore
	_ = cmRec
	_ = intentStore
	_ = intentRec

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	<-sigs
	logger.Infof("smo stop: signal received")
}
