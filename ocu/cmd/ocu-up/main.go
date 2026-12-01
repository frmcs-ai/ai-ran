// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command ocu-up — O-RAN O-CU-UP. Architecture: Go control plane +
// C user-plane data path (libocuup.a). The C library owns every
// I/O surface (GTP-U F1-U and N3 sockets, PDCP, SDAP, NR-U, RoHC,
// TEID lifecycle, keepalive); this Go binary drives bring-up,
// signalling (E1AP toward CU-CP), and graceful shutdown.
//
// Init order:
//
//  1. Parse config (YAML + env + flags).
//  2. up.Init — bring up the C user-plane runtime + bind F1-U / N3
//     GTP-U sockets per config.
//  3. Dial E1AP toward CU-CP (Bearer Context lifecycle).
//  4. Block on SIGINT / SIGTERM.
package main

import (
	"context"
	"flag"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"

	"time"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/config"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2sm/kpm"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2sm/rc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/oam"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/up"
)

var (
	buildSHA  = "dev"
	buildTime = "unknown"
)

func mustAssociationLogger(base logpkg.Logger, ctx logpkg.AssociationContext) logpkg.Logger {
	child, err := logpkg.WithAssociation(base, ctx)
	if err != nil {
		log.Fatalf("association log context: %v", err)
	}
	return child
}

// Logger setup is handled by libs/logger — see main() below.
// The old inline stdLogger has been replaced so per-module level
// filtering from log_module_levels works.

func main() {
	cfg := config.Default()
	postParse := cfg.ApplyFlags(flag.CommandLine)
	cfgPath := flag.String("config", "", "path to YAML config")
	flag.Parse()
	postParse()

	if *cfgPath == "" {
		log.Fatal("config: -config is required; no compiled-in CU-UP profile exists")
	}
	loaded, err := config.LoadFile(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cfg = loaded
	cfg.ApplyEnv()
	// The RAN configuration is the O1 datastore (ocu/internal/config/
	// o1scope.go): identities from the GNBCUUPFunction, the policy
	// sections from the vendor containers. The startup document holds
	// only what the process needs before its NETCONF server exists.
	startupCfg := cfg
	if cfg.OAM.NETCONFStorePath == "" {
		log.Fatal("config: oam.netconf_store_path is required: the RAN configuration is the O1 datastore")
	}
	o1ds := netconf.NewDatastore()
	if err := o1ds.SetStorePath(cfg.OAM.NETCONFStorePath); err != nil {
		log.Fatalf("netconf: load store %s: %v", cfg.OAM.NETCONFStorePath, err)
	}
	bootstrapSource, err := config.ApplyO1Datastore(&cfg, o1ds.Running(), config.RoleCUUP)
	if err != nil {
		log.Fatalf("config: %s: %v", cfg.OAM.NETCONFStorePath, err)
	}
	if err := cfg.ValidateUP(); err != nil {
		log.Fatalf("config: %v", err)
	}
	// Every later commit is checked the same way before it is accepted.
	o1ds.SetValidator(func(dev *o1nrm.Device) error { return validateEffective(startupCfg, dev) })
	var localConfig *configconsole.Manager
	if cfg.OAM.LocalConfig.Enabled {
		absoluteConfigPath, err := filepath.Abs(*cfgPath)
		if err != nil {
			log.Fatalf("local config: resolve startup path: %v", err)
		}
		localConfig, err = configconsole.New(configconsole.Options{
			Policy: cfg.OAM.LocalConfig, ConfigPath: absoluteConfigPath,
			Instance: cfg.OAM.NodeName, Role: "o-cu-up", Effective: cfg,
			Validator: func(raw []byte) error {
				candidate, err := config.Decode(raw)
				if err != nil {
					return err
				}
				return validateEffective(candidate, o1ds.Running())
			},
			Canonicalize: func(raw []byte) (any, error) { return config.Decode(raw) },
		})
		if err != nil {
			log.Fatalf("local config: %v", err)
		}
	}

	log.Printf("ocu-up start: build=%s @ %s, config=%s o1=%s (ManagedElement %q GNBCUUPFunction %q) [%s]",
		buildSHA, buildTime, *cfgPath, cfg.OAM.NETCONFStorePath, bootstrapSource.ManagedElementID, bootstrapSource.FunctionID, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var capture *runobs.Manager
	if cfg.Diagnostics.Enabled {
		if localConfig == nil {
			log.Fatal("diagnostics: enabled capture requires the local maintenance console")
		}
		capture, err = runobs.NewManager(ctx, cfg.Diagnostics)
		if err != nil {
			log.Fatalf("diagnostics: %v", err)
		}
		// Transport endpoints of each stream from this CU-UP's effective
		// configuration: labels for the SMO's source/destination columns.
		e1Endpoints := []runobs.Endpoint{{Layer: "E1AP", Address: cfg.E1AP.LocalAddr, Local: true}}
		for _, cucp := range cfg.E1AP.CUCP {
			e1Endpoints = append(e1Endpoints, runobs.Endpoint{Layer: "E1AP", Address: cucp})
		}
		capture.SetStreamEndpoints("e1", e1Endpoints)
		capture.SetStreamEndpoints("f1-u", []runobs.Endpoint{{Layer: "GTP-U", Address: cfg.GTPU.F1UBindAddr, Local: true}, {Layer: "GTP-U"}})
		capture.SetStreamEndpoints("n3", []runobs.Endpoint{{Layer: "GTP-U", Address: cfg.GTPU.N3BindAddr, Local: true}, {Layer: "GTP-U"}})
		e2Endpoints := []runobs.Endpoint{{Layer: "E2AP", Address: cfg.E2AP.LocalAddr, Local: true}}
		for _, ric := range cfg.E2AP.RIC {
			e2Endpoints = append(e2Endpoints, runobs.Endpoint{Layer: "E2AP", Address: ric})
		}
		capture.SetStreamEndpoints("e2", e2Endpoints)
	}

	logRing, err := oam.NewLogRing(cfg.LogRingEntries)
	if err != nil {
		log.Fatalf("log ring: %v", err)
	}
	logger, logSink, err := logpkg.NewWithFile(logpkg.Config{
		Service:       "ocu-up",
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
	if err := localConfig.AttachLogControl(ctx, configconsole.GoLogEngine(logger)); err != nil {
		log.Fatalf("log control: %v", err)
	}
	if err := localConfig.AttachLogStorage(logRing, logSink); err != nil {
		log.Fatalf("log storage: %v", err)
	}

	// O1 datastore: loaded at start (the configuration above is built
	// from it); the mmtUserPlanePolicy container sizes the UE context
	// table and sets the counter-check period. The NETCONF server over
	// it starts below, once the managers are up.
	ds := o1ds
	logger.Infof("[netconf] persisting running tier to %s", cfg.OAM.NETCONFStorePath)
	upPolicy := userPlanePolicy{
		MaxActiveUEs:         cfg.UserPlane.MaxActiveUEs,
		CounterCheckInterval: time.Duration(cfg.UserPlane.CounterCheckIntervalS) * time.Second,
	}
	logger.Infof("[netconf] mmtUserPlanePolicy installed: maxActiveUes=%d counterCheckInterval=%s",
		upPolicy.MaxActiveUEs, upPolicy.CounterCheckInterval)
	// The counter-check period follows every commit; maxActiveUes is
	// consumed once by up.Init and takes effect at the next start.
	var counterCheckInterval atomic.Int64
	counterCheckInterval.Store(int64(upPolicy.CounterCheckInterval))
	ds.SetApplier(func(dev *o1nrm.Device) {
		// The validator accepted the tree; rebuild the configuration
		// from it and apply what takes effect at runtime.
		eff := startupCfg
		if _, err := config.ApplyO1Datastore(&eff, dev, config.RoleCUUP); err != nil {
			logger.Errorf("[netconf] commit: O1 datastore not applied: %v", err)
			return
		}
		interval := time.Duration(eff.UserPlane.CounterCheckIntervalS) * time.Second
		counterCheckInterval.Store(int64(interval))
		if eff.UserPlane.MaxActiveUEs != upPolicy.MaxActiveUEs {
			logger.Warnf("[netconf] commit: maxActiveUes=%d takes effect at the next process start (running with %d)",
				eff.UserPlane.MaxActiveUEs, upPolicy.MaxActiveUEs)
		}
		logger.Infof("[netconf] mmtUserPlanePolicy applied: counterCheckInterval=%s", interval)
		for _, s := range config.O1Module().Sections {
			if s.Anchor == config.AnchorGNBCUUPFunction && s.Activation == o1scope.ActivationRestart {
				logger.Infof("[netconf] %s recorded; takes effect at the next O-CU-UP start", s.Container)
			}
		}
	})

	// C user-plane runtime: rings + entity tables + worker threads +
	// GTP-U sockets (F1-U toward DU, N3 toward UPF). Must be up before
	// any E1 Bearer Context procedure lands a DRB.
	up.SetLogger(logger)
	if err := up.Init(up.Config{
		CmdRingSlots:                  cfg.Runtime.CUUPCmdRingSlots,
		EventRingSlots:                cfg.Runtime.CUUPEventRingSlots,
		DLInRingSlots:                 cfg.Runtime.CUUPDLInRingSlots,
		ULOutRingSlots:                cfg.Runtime.CUUPULOutRingSlots,
		F1URxRingSlots:                cfg.Runtime.CUUPF1URxRingSlots,
		N3RxRingSlots:                 cfg.Runtime.CUUPN3RxRingSlots,
		MaxActiveUEs:                  upPolicy.MaxActiveUEs,
		RingSlotBytes:                 cfg.Runtime.CUUPRingSlotBytes,
		MaxUserPlaneSDUBytes:          cfg.Runtime.CUUPMaxUserPlaneSDUBytes,
		TEIDTableEntries:              cfg.Runtime.CUUPTEIDTableEntries,
		TEIDAllocationAttempts:        cfg.Runtime.CUUPTEIDAllocationAttempts,
		PDCPTXSlots:                   cfg.Runtime.CUUPPDCPTXSlots,
		PDCPRXSlots:                   cfg.Runtime.CUUPPDCPRXSlots,
		PDCPControlBitmapBytes:        cfg.Runtime.CUUPPDCPControlBitmapBytes,
		PDCPCodecScratchOverheadBytes: cfg.Runtime.CUUPPDCPCodecScratchOverheadBytes,
		L2DeliveryBatch:               cfg.Runtime.CUUPL2DeliveryBatch,
		L2IdleNanoseconds:             cfg.Runtime.CUUPL2IdleNanoseconds,
		GTPUDatagramBytes:             cfg.Runtime.CUUPGTPUDatagramBytes,
		SDAPMaxDRBsPerSession:         cfg.Runtime.CUUPSDAPMaxDRBsPerSession,
		PDCPMaxEntitiesPerUE:          cfg.Runtime.CUUPPDCPMaxEntitiesPerUE,
		SDAPMaxSessionsPerUE:          cfg.Runtime.CUUPSDAPMaxSessionsPerUE,
		GTPUKeepaliveEnabled:          *cfg.GTPU.KeepaliveEnabled,
		GTPUKeepalivePollMS:           cfg.GTPU.KeepalivePollMS,
		GTPUKeepaliveEchoPeriodMS:     cfg.GTPU.KeepaliveEchoPeriodMS,
		GTPUKeepaliveMissThreshold:    cfg.GTPU.KeepaliveMissThreshold,
		GTPUKeepaliveMaxPeers:         cfg.GTPU.KeepaliveMaxPeers,
		F1UBindAddr:                   cfg.GTPU.F1UBindAddr,
		N3BindAddr:                    cfg.GTPU.N3BindAddr,
	}); err != nil {
		logger.Errorf("up.Init: %v", err)
		return
	}
	defer up.Shutdown()

	// Runtime counter feed for E2 KPM + VES PM publish. Owned by
	// main so it can be shared between BearerHandler (writer) and
	// the KPM handler (reader). Atomic counters — safe for
	// concurrent updates.
	upCounters := &up.Counters{}
	// Bind the cgo callback target so the C user-plane's
	// mmt_up_on_n3_rx / on_n3_tx / on_pdcp_* / on_gtpu_keepalive_miss
	// callbacks (declared in ocu/internal/up/include/mmt_up_counters.h)
	// land on this Counters instance.
	up.SetCgoCountersTarget(upCounters)

	// E1AP toward CU-CP — UP side carries Bearer Context Setup/Modify.
	// Register the default CU-UP handler so per-bearer lifecycle
	// reaches the C user-plane (TEID alloc/bind, PDCP+SDAP establish/
	// release) via cgo.
	var e1mgr *e1ap.Manager
	if cfg.E1AP.Enable {
		e1cfg := cfg.E1AP
		e1cfg.Role = e1ap.RoleCUUP
		e1Log := logpkg.Module(logger, "e1ap")
		ppid, streams := uint32(e1ap.PPID), e1cfg.SCTPStreams
		e1ReadyLog := mustAssociationLogger(e1Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e1", State: "connected", Transport: "sctp",
			Procedure: "GNBCUUPE1Setup", LocalEndpoint: e1cfg.LocalAddr,
			RemoteEndpoint: strings.Join(e1cfg.CUCP, ","), PeerNode: "gnb-cu-cp", PPID: &ppid, Streams: &streams,
		})
		e1DownLog := mustAssociationLogger(e1Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e1", State: "down", Transport: "sctp",
			Procedure: "GNBCUUPE1Setup", LocalEndpoint: e1cfg.LocalAddr,
			RemoteEndpoint: strings.Join(e1cfg.CUCP, ","), PeerNode: "gnb-cu-cp", PPID: &ppid, Streams: &streams,
		})
		m, err := e1ap.New(e1cfg, e1Log)
		if err != nil {
			logger.Errorf("e1ap.New: %v", err)
		} else {
			m.OnConnected(func() {
				// Local TS 37.483 v19.3.0 clause 8.2.3: E1 readiness is
				// reported after the gNB-CU-UP E1 Setup successful outcome.
				e1ReadyLog.Infof("E1 interface connected: GNBCUUPE1SetupResponse accepted; gnb_cuup_id=%d gnb_cuup_name=%s cn_support=%s setup_timeout=%s",
					e1cfg.GNBCUUPID, e1cfg.GNBCUUPName, e1cfg.CNSupport, e1cfg.SetupResponseTimeout)
			})
			m.OnDown(func() {
				e1DownLog.Warnf("E1 interface down: SCTP association lost or stopped; gnb_cuup_id=%d reconnect_min=%s reconnect_max=%s",
					e1cfg.GNBCUUPID, e1cfg.SCTPPolicy.SCTPReconnectMin, e1cfg.SCTPPolicy.SCTPReconnectMax)
			})
			bh := up.NewBearerHandler()
			bh.SetupLifecycleTimeout = e1cfg.BearerTimers.Setup
			bh.ReleaseLifecycleTimeout = e1cfg.BearerTimers.Rel
			// Wire the runtime counter feed so Bearer Context
			// Setup / Release events are observable via E2 KPM.
			bh.Counters = upCounters
			// Ph 61: advertise the local F1-U / N3 endpoints so the
			// BearerContextSetupResponse carries real per-DRB UL
			// tunnels for the CU-CP's E1→F1 DRB-setup handoff.
			bh.F1UAddr = up.HostAddrBytes(cfg.GTPU.F1UBindAddr)
			bh.F1UPeerPort = cfg.GTPU.F1UPeerPort
			bh.N3Addr = up.HostAddrBytes(cfg.GTPU.N3BindAddr)
			bh.N3PeerPort = cfg.GTPU.N3PeerPort
			bh.Log = logpkg.Module(logger, "cuup")
			m.SetCUUPHandler(bh)
			if err := m.Start(ctx); err != nil {
				logger.Errorf("e1ap.Start: %v", err)
			} else {
				defer m.Stop()
				e1mgr = m
				// Ph 63: periodic gNB-CU-UP Counter Check (TS 37.483
				// §8.3.4) — report the data path's live PDCP COUNTs
				// per bearer so the CU-CP can verify them (and fan
				// out to Xn DC peers).
				go func() {
					// Re-armed per period so a committed
					// counterCheckIntervalS takes effect at the
					// next period.
					t := time.NewTimer(time.Duration(counterCheckInterval.Load()))
					defer t.Stop()
					for {
						select {
						case <-ctx.Done():
							return
						case <-t.C:
						}
						t.Reset(time.Duration(counterCheckInterval.Load()))
						for _, ref := range bh.SnapshotBearers() {
							var drbs []e1ap.DRBCount
							for _, drb := range ref.DRBs {
								tx, rx, ok := up.PDCPCounts(ref.CUUP, drb.DRBID)
								if !ok {
									continue
								}
								drbs = append(drbs, e1ap.DRBCount{
									PDUSessionID: drb.PDUSessionID, DRBID: drb.DRBID,
									UL: rx, DL: tx,
								})
							}
							if len(drbs) == 0 {
								continue
							}
							if err := m.SendGNBCUUPCounterCheckRequestWithCounts(
								e1ap.UEID(ref.CUCP), e1ap.UEID(ref.CUUP), drbs); err != nil {
								logger.Warnf("[main] counter check cucp=%d: %v", ref.CUCP, err)
							}
						}
					}
				}()
			}
		}
	}
	_ = e1mgr

	// E2AP toward Near-RT RIC. Per O-RAN.WG3.E2GAP the O-CU-UP is
	// an E2 Node — KPI/CCC service models with UP-plane scope
	// (PDCP/GTP-U counters, DRB throughput, packet drop) report
	// from here, not from the DU or CU-CP. RAN function 147 (KPM)
	// + 3 (RC) registered; full action dispatch lands when the
	// upper layer exposes the right hooks on up.Manager.
	var e2mgr *e2ap.Manager
	if cfg.E2AP.Enable {
		e2Log := logpkg.Module(logger, "e2ap")
		ppid, streams := uint32(e2ap.PPID), cfg.E2AP.SCTPStreams
		e2ReadyLog := mustAssociationLogger(e2Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e2", State: "connected", Transport: "sctp",
			Procedure: "E2Setup", LocalEndpoint: cfg.E2AP.LocalAddr,
			RemoteEndpoint: strings.Join(cfg.E2AP.RIC, ","), PeerNode: "near-rt-ric", PPID: &ppid, Streams: &streams,
		})
		e2DownLog := mustAssociationLogger(e2Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e2", State: "down", Transport: "sctp",
			Procedure: "E2Setup", LocalEndpoint: cfg.E2AP.LocalAddr,
			RemoteEndpoint: strings.Join(cfg.E2AP.RIC, ","), PeerNode: "near-rt-ric", PPID: &ppid, Streams: &streams,
		})
		m, err := e2ap.New(cfg.E2AP, e2Log)
		if err != nil {
			log.Fatalf("e2ap.New: %v", err)
		} else {
			m.OnConnected(func() {
				e2ReadyLog.Infof("E2 interface connected: E2SetupResponse accepted; global_e2_node_id=%s ran_functions=%d procedure_timeout=%s node_role=O-CU-UP",
					cfg.E2AP.GlobalE2NodeID, len(cfg.E2AP.RANFunctions), cfg.E2AP.ProcedureTimeout)
			})
			m.OnDown(func() {
				e2DownLog.Warnf("E2 interface down: SCTP association lost or stopped; global_e2_node_id=%s reconnect_min=%s reconnect_max=%s",
					cfg.E2AP.GlobalE2NodeID, cfg.E2AP.SCTPPolicy.SCTPReconnectMin, cfg.E2AP.SCTPPolicy.SCTPReconnectMax)
			})
			// KPM handler is bound to the UP-plane counter feed so
			// observability (and the production indication loop, just
			// below) see real per-bearer / per-flow numbers.
			kpmHandler := kpm.NewHandlerWithSource(upCounters)
			m.SetServiceModelHandler(kpm.DefaultRANFunctionID, kpmHandler)
			m.SetServiceModelHandler(rc.DefaultRANFunctionID, rc.NewHandler())
			if err := m.Start(ctx); err != nil {
				log.Fatalf("e2ap.Start: %v", err)
			} else {
				defer m.Stop()
				e2mgr = m
				// Periodic E2SM-KPM Indication producer. Cadence is explicit
				// local deployment policy; E2SM-KPM message behavior is governed
				// by O-RAN.WG3.TS.E2SM-KPM-R005-v08.00. It
				// snapshots upCounters and fans one Indication per
				// (subscription, action) pair to the RIC via
				// m.SendIndication using the checked-in ASN.1 codec.
				prod, err := kpm.NewProducer(upCounters, kpmHandler, m, cfg.E2AP.KPMIndicationPeriod,
					kpm.SenderIdentity{Name: cfg.OAM.NodeName, Type: "CU-UP", Vendor: cfg.OAM.VendorName},
					logpkg.Module(logger, "e2sm-kpm"))
				if err != nil {
					log.Fatalf("kpm.NewProducer: %v", err)
				}
				prod.Start(ctx)
				defer prod.Stop()
			}
		}
	}
	_ = e2mgr

	// VES — periodic PM publish + FM alarm forwarder. The publisher
	// loop snapshots upCounters every period; the alarm store +
	// forwarder push fault events as runtime conditions change.
	alarmStore := oam.NewAlarmStore()
	if cfg.OAM.VES.Enable {
		ves, err := oam.NewVESClient(oam.VESConfig{
			Enable:      cfg.OAM.VES.Enable,
			URL:         cfg.OAM.VES.URL,
			BearerToken: cfg.OAM.VES.BearerToken,
			HTTPTimeout: cfg.OAM.VES.HTTPTimeout,
		}, logpkg.Module(logger, "oam-ves"))
		if err != nil {
			logger.Errorf("oam.NewVESClient: %v", err)
			return
		}
		period := time.Duration(cfg.OAM.VES.PublishPeriodSec) * time.Second
		pub, err := oam.NewPublisher(upCounters, ves, period, cfg.OAM.NodeName, cfg.OAM.VES.MeasurementEventType, logpkg.Module(logger, "oam-pm"))
		if err != nil {
			logger.Errorf("oam.NewPublisher: %v", err)
			return
		}
		pub.Start(ctx)
		defer pub.Stop()
		fwd, err := oam.NewAlarmForwarder(alarmStore, ves, cfg.OAM.NodeName, cfg.OAM.VES.AlarmQueueEntries, logpkg.Module(logger, "oam-fm"))
		if err != nil {
			logger.Errorf("oam.NewAlarmForwarder: %v", err)
			return
		}
		fwd.Start(ctx)
		defer fwd.Stop()
		logger.Infof("[main] VES publisher + alarm forwarder → %s", cfg.OAM.VES.URL)
	}
	_ = alarmStore // reserved for E2 / E1 / GTP-U keepalive-miss bumps as wiring lands

	// TS 28.532 PM file writer — samples upCounters each granularity
	// period into gzip measurement files.
	if cfg.OAM.PM.Enable {
		go oam.RunPMFileWriter(ctx, oam.PMConfig{
			Enable:         true,
			OutputDir:      cfg.OAM.PM.OutputDir,
			GranularitySec: cfg.OAM.PM.GranularitySec,
		}, upCounters.Snapshot, logpkg.Module(logger, "oam-pm"))
		logger.Infof("[main] PM file writer → %s", cfg.OAM.PM.OutputDir)
	}

	// Vendor HTML dashboard — lightweight pages for operations, enabled
	// independently from the NETCONF management surface.
	if cfg.OAM.DashEnable {
		dash, err := oam.NewDashServer(oam.DashConfig{
			BindAddr:          cfg.OAM.DashBindAddr,
			NodeName:          cfg.OAM.NodeName,
			NodeKind:          "CU-UP",
			Role:              "o-cu-up",
			BuildSHA:          cfg.OAM.VendorName + "/" + buildSHA,
			ReadHeaderTimeout: cfg.OAM.DashReadHeaderTimeout,
			ReadTimeout:       cfg.OAM.DashReadTimeout,
			WriteTimeout:      cfg.OAM.DashWriteTimeout,
			IdleTimeout:       cfg.OAM.DashIdleTimeout,
			ShutdownTimeout:   cfg.OAM.DashShutdownTimeout,
			LogDefaultEntries: cfg.OAM.DashLogDefaultEntries,
			LogMaxEntries:     cfg.OAM.DashLogMaxEntries,
		}, upCounters, alarmStore, logpkg.Module(logger, "oam-dash"))
		if err != nil {
			logger.Errorf("oam.NewDashServer: %v", err)
		} else {
			dash.SetEffectiveConfig(cfg)
			dash.SetLocalConfig(localConfig)
			dash.SetCapture(capture)
			dash.SetLogRing(logRing)
			if logSink != nil {
				dash.SetLogFile(logSink)
			}
			if err := dash.Start(ctx); err != nil {
				logger.Errorf("oam.dash.Start: %v", err)
			} else {
				defer dash.Stop()
			}
		}
	}

	// REST sibling for HTTP-only liveness + counter scrapes. The explicit
	// enable switch owns whether this listener starts.
	if cfg.OAM.RESTEnable {
		rest, err := oam.NewRESTServer(oam.RESTConfig{
			BindAddr:          cfg.OAM.RESTBindAddr,
			NodeName:          cfg.OAM.NodeName,
			ReadHeaderTimeout: cfg.OAM.RESTReadHeaderTimeout,
			ReadTimeout:       cfg.OAM.RESTReadTimeout,
			WriteTimeout:      cfg.OAM.RESTWriteTimeout,
			IdleTimeout:       cfg.OAM.RESTIdleTimeout,
			ShutdownTimeout:   cfg.OAM.RESTShutdownTimeout,
		}, upCounters, logpkg.Module(logger, "oam-rest"))
		if err != nil {
			logger.Errorf("oam.NewRESTServer: %v", err)
		} else if err := rest.Start(ctx); err != nil {
			logger.Errorf("oam.rest.Start: %v", err)
		} else {
			defer rest.Stop()
		}
	}

	// O1 NETCONF — publishes the O-CU-UP Managed Element so the SMO
	// can pull persisted or SMO-written CM. No canned identity/model is
	// injected at startup; commits land in cfg.OAM.NETCONFStorePath when set.
	{
		nc, err := netconf.NewServer(netconf.Config{
			Enable:                   true,
			BindAddr:                 cfg.OAM.NETCONFBindAddr,
			HostKey:                  cfg.OAM.NETCONFHostKeyPath,
			UsersFile:                cfg.OAM.NETCONFUsersFile,
			AcceptRetryDelay:         cfg.OAM.NETCONFAcceptRetryDelay,
			NotificationQueueEntries: cfg.OAM.NETCONFNotificationQueueEntries,
			StorePath:                cfg.OAM.NETCONFStorePath,
		}, ds, logpkg.Module(logger, "netconf"))
		if err != nil {
			logger.Errorf("netconf.NewServer: %v", err)
			return
		} else if err := nc.Start(ctx); err != nil {
			logger.Errorf("netconf.Start: %v", err)
			return
		} else {
			defer nc.Stop()
		}

		// O-RAN WG10 O1 registration — announce the O1 endpoint to the SMO
		// once the NETCONF listener is up.
		if cfg.OAM.Registration.Enable {
			var managedElements []string
			for id := range ds.Running().ManagedElement {
				managedElements = append(managedElements, id)
			}
			notification, err := o1registration.Build(o1registration.Identity{
				ManagedElementIDs: managedElements, NetconfBindAddr: cfg.OAM.NETCONFBindAddr, HostKeyPath: cfg.OAM.NETCONFHostKeyPath,
				Vendor:          o1registration.DashboardSurfaces(cfg.OAM.DashBindAddr, cfg.OAM.NodeName),
				SoftwareVersion: buildSHA, RestartReason: "process start",
			}, cfg.OAM.Registration, netconf.HostPublicKey)
			if err != nil {
				logger.Errorf("o1 registration: %v", err)
				return
			}
			sender, err := o1registration.NewSender(cfg.OAM.Registration, logpkg.Module(logger, "o1-registration"))
			if err != nil {
				logger.Errorf("o1 registration: %v", err)
				return
			}
			go sender.Announce(ctx, notification)
		}
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	<-sigs
	logger.Infof("ocu-up stop: signal received")
}
