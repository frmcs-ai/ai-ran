// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command ocu-cp — O-RAN O-CU-CP. Brings up NGAP toward AMF, XnAP
// toward peer gNBs, E1AP toward CU-UPs, F1AP listener for DUs, and
// E2AP toward the Near-RT RIC. Full O1 NETCONF surface lands in a
// subsequent commit.
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"time"

	"log/slog"

	o1nrm "github.com/mmt/mmt-studio-gnb/codecs/gen/o1/o1-data-models"
	"github.com/mmt/mmt-studio-gnb/internal/o1scope"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/cho"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/config"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/cpcounters"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2sm/kpm"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2sm/rc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/f1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/ngap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/oam"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/orchestrator"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/rrc"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/sliceadm"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/xnap"
)

var (
	buildSHA  = "dev"
	buildTime = "unknown"

	// Phase-23: stash the rcMobilityAdapter so the later
	// orchestrator/cho wiring block can attach the CHO invoker.
	// Lives at package scope because the two construction blocks
	// are in separate scopes inside main().
	cuCpRCAdapter *rcMobilityAdapter

	// Ph 62: stash the RC handler so the orchestrator block can
	// bind itself as the Style-2 QoS controller once constructed.
	cuCpRCHandler *rc.Handler
)

func mustAssociationLogger(base logpkg.Logger, ctx logpkg.AssociationContext) logpkg.Logger {
	child, err := logpkg.WithAssociation(base, ctx)
	if err != nil {
		log.Fatalf("association log context: %v", err)
	}
	return child
}

// Logger setup is handled by libs/logger — see main() below. The
// old inline stdLogger has been replaced so per-module level
// filtering from log_module_levels works.

func main() {
	cfg := config.Default()
	postParse := cfg.ApplyFlags(flag.CommandLine)
	cfgPath := flag.String("config", "", "path to YAML config")
	flag.Parse()
	postParse()

	if *cfgPath == "" {
		log.Fatal("config: -config is required; no compiled-in CU-CP profile exists")
	}
	loaded, err := config.LoadFile(*cfgPath)
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	cfg = loaded
	cfg.ApplyEnv()
	// The RAN configuration is the O1 datastore (ocu/internal/config/
	// o1scope.go): identities from the GNBCUCPFunction, the policy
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
	bootstrapSource, err := config.ApplyO1Datastore(&cfg, o1ds.Running(), config.RoleCUCP)
	if err != nil {
		log.Fatalf("config: %s: %v", cfg.OAM.NETCONFStorePath, err)
	}
	if err := cfg.ValidateCP(); err != nil {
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
			Instance: cfg.OAM.NodeName, Role: "o-cu-cp", Effective: cfg,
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

	log.Printf("ocu-cp start: build=%s @ %s, config=%s o1=%s (ManagedElement %q GNBCUCPFunction %q) [%s]",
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
		// Transport endpoints of each stream from this CU-CP's effective
		// configuration: labels for the SMO's source/destination columns.
		ngEndpoints := []runobs.Endpoint{{Layer: "NGAP", Address: cfg.NGAP.LocalAddr, Local: true}}
		for _, amf := range cfg.NGAP.AMFs {
			ngEndpoints = append(ngEndpoints, runobs.Endpoint{Layer: "NGAP", Address: amf})
		}
		capture.SetStreamEndpoints("ng-c", ngEndpoints)
		capture.SetStreamEndpoints("f1-c", []runobs.Endpoint{{Layer: "F1AP", Address: cfg.F1AP.BindAddr, Local: true}, {Layer: "F1AP"}})
		capture.SetStreamEndpoints("e1", []runobs.Endpoint{{Layer: "E1AP", Address: cfg.E1AP.LocalAddr, Local: true}, {Layer: "E1AP"}})
		e2Endpoints := []runobs.Endpoint{{Layer: "E2AP", Address: cfg.E2AP.LocalAddr, Local: true}}
		for _, ric := range cfg.E2AP.RIC {
			e2Endpoints = append(e2Endpoints, runobs.Endpoint{Layer: "E2AP", Address: ric})
		}
		capture.SetStreamEndpoints("e2", e2Endpoints)
	}

	// Structured logger with module-aware per-subsystem level
	// filtering + rotating disk file + in-memory ring buffer for
	// the vendor dashboard's /logs page. Policy comes from the
	// validated local configuration.
	logRing, err := oam.NewLogRing(cfg.LogRingEntries)
	if err != nil {
		log.Fatalf("log ring: %v", err)
	}
	logger, logSink, err := logpkg.NewWithFile(logpkg.Config{
		Service:       "ocu-cp",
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

	// CU-CP runtime counter feed. Same shape as up.Counters on the
	// CU-UP — shared between the KPM handler (reader) and every
	// signalling manager (writer for connection lifecycle + HO
	// counters). Atomic; safe under concurrent updates.
	cpCounters := &cpcounters.Counters{}

	// FM alarm store — declared up here so OnConnected / OnDown
	// callbacks on the per-interface managers below can raise +
	// clear via it. Forwarder wires it to VES later in main when
	// VES is configured.
	alarmStore := oam.NewAlarmStore()

	// NGAP → AMF.
	var ngmgr *ngap.Manager
	if cfg.NGAP.Enable {
		ngLog := logpkg.Module(logger, "ngap")
		ppid, streams := uint32(ngap.PPID), cfg.NGAP.SCTPStreams
		ngReadyLog := mustAssociationLogger(ngLog, logpkg.AssociationContext{
			Event: "association-state", Interface: "ng", State: "connected", Transport: "sctp",
			Procedure: "NGSetup", LocalEndpoint: cfg.NGAP.LocalAddr,
			RemoteEndpoint: strings.Join(cfg.NGAP.AMFs, ","), PeerNode: "amf", PPID: &ppid, Streams: &streams,
		})
		ngDownLog := mustAssociationLogger(ngLog, logpkg.AssociationContext{
			Event: "association-state", Interface: "ng", State: "down", Transport: "sctp",
			Procedure: "NGSetup", LocalEndpoint: cfg.NGAP.LocalAddr,
			RemoteEndpoint: strings.Join(cfg.NGAP.AMFs, ","), PeerNode: "amf", PPID: &ppid, Streams: &streams,
		})
		m, err := ngap.New(cfg.NGAP, ngLog)
		if err != nil {
			logger.Errorf("ngap.New: %v", err)
		} else {
			m.OnConnected(func() {
				// Local TS 38.413 v19.3.0 clauses 8.7.1 and 9.2.6: the NG
				// interface is ready only after a successful NG Setup outcome;
				// an SCTP socket alone is not reported as NG-ready.
				ngReadyLog.Infof("NG interface connected: NGSetupResponse accepted; global_gnb_id=%s node=%s supported_tas=%d paging_drx=%d configured_amf_paths=%d setup_timeout=%s",
					cfg.NGAP.GlobalGNBID, cfg.NGAP.NodeName, len(cfg.NGAP.TALs), *cfg.NGAP.PagingDRX,
					len(cfg.NGAP.AMFs), cfg.NGAP.SetupResponseTimeout)
				cpCounters.SetAssociation("ng", true)
			})
			m.OnDown(func() {
				ngDownLog.Warnf("NG interface down: SCTP association lost or stopped; global_gnb_id=%s node=%s configured_amf_paths=%d reconnect_min=%s reconnect_max=%s",
					cfg.NGAP.GlobalGNBID, cfg.NGAP.NodeName, len(cfg.NGAP.AMFs),
					cfg.NGAP.SCTPPolicy.SCTPReconnectMin, cfg.NGAP.SCTPPolicy.SCTPReconnectMax)
				cpCounters.SetAssociation("ng", false)
			})
			m.SetFSMErrorObserver(cpCounters.OnNGAPUeFSMError)
			if err := m.Start(ctx); err != nil {
				logger.Errorf("ngap.Start: %v", err)
			} else {
				defer m.Stop()
				ngmgr = m
			}
		}
	}
	_ = ngmgr

	// XnAP → peer gNBs.
	var xnpm *xnap.PeerManager
	if cfg.XnAP.Enable {
		pm, err := xnap.NewPeerManager(cfg.XnAP, logpkg.Module(logger, "xnap"))
		if err != nil {
			logger.Errorf("xnap.NewPeerManager: %v", err)
		} else {
			for _, peer := range pm.Peers() {
				peer.OnConnected(func() { cpCounters.SetAssociation("xn", true) })
				peer.OnDown(func() { cpCounters.SetAssociation("xn", false) })
				peer.SetHOObservers(
					cpCounters.OnHOAttempt,
					cpCounters.OnHOSuccess,
					func() {
						cpCounters.OnHOFailure()
						cpCounters.OnXnAPHoFSMError()
					},
					cpCounters.OnHOCancelled,
				)
			}
			if err := pm.Start(ctx); err != nil {
				logger.Errorf("xnap.Start: %v", err)
			} else {
				defer pm.Stop()
				xnpm = pm
			}
		}
	}
	_ = xnpm

	// E1AP → CU-UPs.
	var e1mgr *e1ap.Manager
	if cfg.E1AP.Enable {
		e1Log := logpkg.Module(logger, "e1ap")
		ppid, streams := uint32(e1ap.PPID), cfg.E1AP.SCTPStreams
		e1ReadyLog := mustAssociationLogger(e1Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e1", State: "connected", Transport: "sctp",
			Procedure: "GNBCUUPE1Setup", LocalEndpoint: cfg.E1AP.LocalAddr,
			PeerNode: "gnb-cu-up", PPID: &ppid, Streams: &streams,
		})
		e1DownLog := mustAssociationLogger(e1Log, logpkg.AssociationContext{
			Event: "association-state", Interface: "e1", State: "down", Transport: "sctp",
			Procedure: "GNBCUUPE1Setup", LocalEndpoint: cfg.E1AP.LocalAddr,
			PeerNode: "gnb-cu-up", PPID: &ppid, Streams: &streams,
		})
		m, err := e1ap.New(cfg.E1AP, e1Log)
		if err != nil {
			logger.Errorf("e1ap.New: %v", err)
		} else {
			m.OnConnected(func() {
				e1ReadyLog.Infof("E1 interface connected: GNBCUUPE1SetupRequest accepted and response sent; cucp_name=%s active_cuups=%d",
					cfg.E1AP.GNBCUCPName, m.ConnectedCUUPCount())
				cpCounters.SetAssociation("e1", true)
			})
			m.OnDown(func() {
				e1DownLog.Warnf("E1 interface down: CU-UP association removed; cucp_name=%s active_cuups=%d",
					cfg.E1AP.GNBCUCPName, m.ConnectedCUUPCount())
				cpCounters.SetAssociation("e1", false)
			})
			m.SetFSMErrorObserver(cpCounters.OnE1APBearerFSMError)
			if err := m.Start(ctx); err != nil {
				logger.Errorf("e1ap.Start: %v", err)
			} else {
				defer m.Stop()
				e1mgr = m
			}
		}
	}
	_ = e1mgr

	// RRC layer (TS 38.331). Decodes UL CCCH/DCCH and drives DL via
	// the F1AP DL RRC Message Transfer originator.
	rrcLayer, err := rrc.NewWithConfig(cfg.RRC, logpkg.Module(logger, "rrc"))
	if err != nil {
		log.Fatalf("rrc config: %v", err)
	}

	// F1AP ← DUs. CU is the F1 listener; DUs dial in.
	var f1mgr *f1ap.Manager
	if cfg.F1AP.Enable {
		m, err := f1ap.New(cfg.F1AP, logpkg.Module(logger, "f1ap"))
		if err != nil {
			logger.Errorf("f1ap.New: %v", err)
		} else {
			m.SetRRC(rrcLayer)
			rrcLayer.SendDL = func(ueID uint32, srbID uint8, pdu []byte) {
				if err := m.SendDLRRCMessageTransfer(f1ap.UEID(ueID), srbID, pdu); err != nil {
					logger.Warnf("[main] f1.SendDLRRC ue=%d srb=%d: %v", ueID, srbID, err)
				}
			}
			m.OnDUConnected(func(assoc sctp.AssocID, du *f1ap.DUState) {
				ppid, streams := uint32(f1ap.PPID), cfg.F1AP.SCTPStreams
				assocLog := mustAssociationLogger(logpkg.Module(logger, "f1ap"), logpkg.AssociationContext{
					Event: "association-state", Interface: "f1-c", State: "connected", Transport: "sctp",
					Procedure: "F1Setup", LocalEndpoint: cfg.F1AP.BindAddr,
					AssociationID: strconv.FormatUint(uint64(assoc), 10), PeerNode: du.GNBDUName,
					PPID: &ppid, Streams: &streams,
				})
				assocLog.Infof("F1-C interface connected: F1SetupRequest accepted and response sent; gnb_du_id=%d gnb_du_name=%s served_cells=%d",
					du.GNBDUID, du.GNBDUName, du.ServedCells)
				cpCounters.SetAssociation("f1", true)
			})
			m.OnDUDisconnected(func(assoc sctp.AssocID) {
				ppid, streams := uint32(f1ap.PPID), cfg.F1AP.SCTPStreams
				assocLog := mustAssociationLogger(logpkg.Module(logger, "f1ap"), logpkg.AssociationContext{
					Event: "association-state", Interface: "f1-c", State: "down", Transport: "sctp",
					Procedure: "F1Setup", LocalEndpoint: cfg.F1AP.BindAddr,
					AssociationID: strconv.FormatUint(uint64(assoc), 10), PeerNode: "gnb-du",
					PPID: &ppid, Streams: &streams,
				})
				assocLog.Warnf("F1-C interface down: DU association removed; remaining_du_associations=%d", m.DUs().Count())
				cpCounters.SetAssociation("f1", false)
			})
			m.SetFSMErrorObserver(cpCounters.OnF1APUeFSMError)
			if err := m.Start(ctx); err != nil {
				logger.Errorf("f1ap.Start: %v", err)
			} else {
				defer m.Stop()
				f1mgr = m
			}
		}
	}
	_ = f1mgr

	// E2AP → Near-RT RIC.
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
				e2ReadyLog.Infof("E2 interface connected: E2SetupResponse accepted; global_e2_node_id=%s ran_functions=%d procedure_timeout=%s",
					cfg.E2AP.GlobalE2NodeID, len(cfg.E2AP.RANFunctions), cfg.E2AP.ProcedureTimeout)
			})
			m.OnDown(func() {
				e2DownLog.Warnf("E2 interface down: Near-RT RIC association lost; global_e2_node_id=%s configured_ric_paths=%d",
					cfg.E2AP.GlobalE2NodeID, len(cfg.E2AP.RIC))
			})
			kpmHandler := kpm.NewHandlerWithSource(cpCounters)
			m.SetServiceModelHandler(kpm.DefaultRANFunctionID, kpmHandler)
			// E2SM-RC (RAN Control) — CU-side handler for HO triggers,
			// slice priority changes, traffic steering. RAN function ID 3
			// per O-RAN/OSC convention.
			rcHandler := rc.NewHandler()
			// Phase-23: rcAdapter built once; CHO invoker attached
			// later when cho.Manager is constructed. The adapter is
			// nil-CHO-safe so RIC loops still see ack-success.
			rcAdapter := &rcMobilityAdapter{
				xnpm: xnpm,
				log:  logpkg.Module(logger, "rc-mobility"),
			}
			rcHandler.SetMobilityController(rcAdapter)
			rcHandler.SetCounters(rc.Counters{
				ControlReceived:        func(int64) { cpCounters.OnRCControlReceived() },
				ControlAcked:           func(int64) { cpCounters.OnRCControlAcked() },
				ControlRejected:        func(int64, string) { cpCounters.OnRCControlRejected() },
				HandoverTriggered:      cpCounters.OnRCHandoverTriggered,
				QoSModificationApplied: cpCounters.OnRCQoSModified,
				CHOPrepRequested:       cpCounters.OnRCCHOPrepRequested,
			})
			m.SetServiceModelHandler(rc.DefaultRANFunctionID, rcHandler)
			cuCpRCAdapter = rcAdapter
			cuCpRCHandler = rcHandler
			// Mark E2 association up for the per-interface state map
			// and raise/clear an FM alarm so VES gets the transition.
			m.OnConnected(func() {
				cpCounters.SetAssociation("e2", true)
				alarmStore.Clear(cfg.OAM.NodeName+":e2ap", "e2-association-down")
			})
			m.OnDown(func() {
				cpCounters.SetAssociation("e2", false)
				alarmStore.Raise(cfg.OAM.NodeName+":e2ap", "e2-association-down",
					oam.SeverityMajor, "Near-RT RIC unreachable")
			})
			if err := m.Start(ctx); err != nil {
				log.Fatalf("e2ap.Start: %v", err)
			} else {
				defer m.Stop()
				e2mgr = m
				// Periodic KPM Indication producer — cadence is explicit local
				// deployment policy; message behavior is governed by
				// O-RAN.WG3.TS.E2SM-KPM-R005-v08.00.
				// It snapshots cpCounters and fans one ASN.1 E2SM-KPM
				// Indication (Header Format 1 + Message Format 1) per
				// (subscription, action) pair.
				prod, err := kpm.NewProducer(cpCounters, kpmHandler, m, cfg.E2AP.KPMIndicationPeriod,
					kpm.SenderIdentity{Name: cfg.OAM.NodeName, Type: "CU-CP", Vendor: cfg.OAM.VendorName},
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
	// loop snapshots cpCounters every period; the alarm store +
	// forwarder push fault events as interface managers raise/clear.
	// Both share one VES client.
	var vesClient *oam.VESClient
	if cfg.OAM.VES.Enable {
		var err error
		vesClient, err = oam.NewVESClient(oam.VESConfig{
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
		pub, err := oam.NewPublisher(cpCounters, vesClient, period, cfg.OAM.NodeName, cfg.OAM.VES.MeasurementEventType, logpkg.Module(logger, "oam"))
		if err != nil {
			logger.Errorf("oam.NewPublisher: %v", err)
			return
		}
		pub.Start(ctx)
		defer pub.Stop()
		fwd, err := oam.NewAlarmForwarder(alarmStore, vesClient, cfg.OAM.NodeName, cfg.OAM.VES.AlarmQueueEntries, logpkg.Module(logger, "oam"))
		if err != nil {
			logger.Errorf("oam.NewAlarmForwarder: %v", err)
			return
		}
		fwd.Start(ctx)
		defer fwd.Stop()
		logger.Infof("[main] VES publisher + alarm forwarder → %s", cfg.OAM.VES.URL)
	}

	// TS 28.532 PM file writer — samples cpCounters each granularity
	// period into gzip measurement files.
	if cfg.OAM.PM.Enable {
		go oam.RunPMFileWriter(ctx, oam.PMConfig{
			Enable:         true,
			OutputDir:      cfg.OAM.PM.OutputDir,
			GranularitySec: cfg.OAM.PM.GranularitySec,
		}, cpCounters.Snapshot, logpkg.Module(logger, "oam-pm"))
		logger.Infof("[main] PM file writer → %s", cfg.OAM.PM.OutputDir)
	}

	// Vendor HTML dashboard — mirror of the ODU :5080 pattern.
	var dash *oam.DashServer
	if cfg.OAM.DashEnable {
		d, err := oam.NewDashServer(oam.DashConfig{
			BindAddr:          cfg.OAM.DashBindAddr,
			NodeName:          cfg.OAM.NodeName,
			NodeKind:          "CU-CP",
			Role:              "o-cu-cp",
			BuildSHA:          cfg.OAM.VendorName + "/" + buildSHA,
			ReadHeaderTimeout: cfg.OAM.DashReadHeaderTimeout,
			ReadTimeout:       cfg.OAM.DashReadTimeout,
			WriteTimeout:      cfg.OAM.DashWriteTimeout,
			IdleTimeout:       cfg.OAM.DashIdleTimeout,
			ShutdownTimeout:   cfg.OAM.DashShutdownTimeout,
			LogDefaultEntries: cfg.OAM.DashLogDefaultEntries,
			LogMaxEntries:     cfg.OAM.DashLogMaxEntries,
		}, cpCounters, alarmStore, logpkg.Module(logger, "oam-dash"))
		if err != nil {
			logger.Errorf("oam.NewDashServer: %v", err)
		} else {
			d.SetEffectiveConfig(cfg)
			d.SetLocalConfig(localConfig)
			d.SetCapture(capture)
			d.SetLogRing(logRing)
			if logSink != nil {
				d.SetLogFile(logSink)
			}
			if f1mgr != nil {
				d.SetUEs(f1UEsAdapter{m: f1mgr})
			}
			if e1mgr != nil {
				d.SetBearers(e1BearersAdapter{m: e1mgr})
			}
			if err := d.Start(ctx); err != nil {
				logger.Errorf("oam.dash.Start: %v", err)
			} else {
				defer d.Stop()
				dash = d
			}
		}
	}

	// REST sibling for HTTP-only liveness + counter scrapes.
	if cfg.OAM.RESTEnable {
		rest, err := oam.NewRESTServer(oam.RESTConfig{
			BindAddr:          cfg.OAM.RESTBindAddr,
			NodeName:          cfg.OAM.NodeName,
			ReadHeaderTimeout: cfg.OAM.RESTReadHeaderTimeout,
			ReadTimeout:       cfg.OAM.RESTReadTimeout,
			WriteTimeout:      cfg.OAM.RESTWriteTimeout,
			IdleTimeout:       cfg.OAM.RESTIdleTimeout,
			ShutdownTimeout:   cfg.OAM.RESTShutdownTimeout,
		}, cpCounters, logpkg.Module(logger, "oam"))
		if err != nil {
			logger.Errorf("oam.NewRESTServer: %v", err)
		} else if err := rest.Start(ctx); err != nil {
			logger.Errorf("oam.rest.Start: %v", err)
		} else {
			defer rest.Stop()
		}
	}

	// O1 datastore: loaded at start (the configuration above is built
	// from it). The NETCONF server over it starts below, once the
	// managers are up.
	ds := o1ds
	logger.Infof("[netconf] persisting running tier to %s", cfg.OAM.NETCONFStorePath)

	// Cross-manager orchestrator: chains NGAP → E1AP → F1AP.
	if ngmgr != nil && e1mgr != nil && f1mgr != nil {
		policy, err := orchestrator.ParseAlgorithmPolicy(cfg.Orchestrator.CipheringAlgorithmPriority, cfg.Orchestrator.IntegrityAlgorithmPriority)
		if err != nil {
			logger.Errorf("orchestrator policy: %v", err)
			return
		}
		mobility, err := mobilityPolicy(cfg.Mobility)
		if err != nil {
			logger.Errorf("orchestrator: O1 mobility policy: %v", err)
			return
		}
		upIntegrity, err := orchestrator.ParseUPProtection(cfg.Orchestrator.UPIntegrityProtection)
		if err != nil {
			logger.Errorf("orchestrator UP integrity policy: %v", err)
			return
		}
		upConfidentiality, err := orchestrator.ParseUPProtection(cfg.Orchestrator.UPConfidentialityProtection)
		if err != nil {
			logger.Errorf("orchestrator UP confidentiality policy: %v", err)
			return
		}
		globalIdentity, err := ngap.ParseGlobalGNBIdentity(cfg.NGAP.GlobalGNBID)
		if err != nil {
			logger.Errorf("orchestrator serving PLMN: %v", err)
			return
		}
		activityLevels := map[string]uint8{"drb": 0, "pdu-session": 1, "ue": 2}
		activityLevel, ok := activityLevels[cfg.Orchestrator.E1ActivityNotificationLevel]
		if !ok {
			logger.Errorf("orchestrator E1 activity notification level is invalid")
			return
		}
		orch, err := orchestrator.New(orchestrator.Config{
			AlgorithmPolicy:             policy,
			UPIntegrityProtection:       upIntegrity,
			UPConfidentialityProtection: upConfidentiality,
			ServingPLMN:                 globalIdentity.PLMN,
			ActivityNotificationLevel:   activityLevel,
			PDCPSNSizeUL:                cfg.Orchestrator.PDCPSNSizeUL,
			PDCPSNSizeDL:                cfg.Orchestrator.PDCPSNSizeDL,
			PDCPDiscardTimerMS:          cfg.Orchestrator.PDCPDiscardTimerMS,
			PDCPTReorderingMS:           cfg.Orchestrator.PDCPTReorderingMS,
			RLCMode:                     map[string]string{"am": "AM", "um-bidirectional": "UM"}[cfg.Orchestrator.RLCMode],
			PDCPDuplication:             *cfg.Orchestrator.PDCPDuplication,
			RejectUnknownSlices:         *cfg.Orchestrator.RejectUnknownSlices,
			SDAPHeaderUL:                cfg.Orchestrator.SDAPHeaderUL == "present",
			SDAPHeaderDL:                cfg.Orchestrator.SDAPHeaderDL == "present",
		}, ngmgr, e1mgr, f1mgr, logpkg.Module(logger, "orchestrator"))
		if err != nil {
			logger.Errorf("orchestrator.New: %v", err)
			return
		}
		if err := orch.SetMobilityPolicy(mobility); err != nil {
			logger.Errorf("orchestrator: O1 mobility policy: %v", err)
			return
		}
		logger.Infof("[netconf] mmtMobilityPolicy installed: choCandidateTtl=%s ranPagingCycle=%d",
			mobility.CHOCandidateTTL, mobility.RANPagingCycle)
		ds.SetApplier(func(dev *o1nrm.Device) {
			// The validator accepted the tree; rebuild the configuration
			// from it and apply what takes effect at runtime.
			eff := startupCfg
			if _, err := config.ApplyO1Datastore(&eff, dev, config.RoleCUCP); err != nil {
				logger.Errorf("[netconf] commit: O1 datastore not applied: %v", err)
				return
			}
			p, err := mobilityPolicy(eff.Mobility)
			if err != nil {
				logger.Errorf("[netconf] commit: O1 mobility policy not applied: %v", err)
				return
			}
			if err := orch.SetMobilityPolicy(p); err != nil {
				logger.Errorf("[netconf] commit: O1 mobility policy not applied: %v", err)
				return
			}
			logger.Infof("[netconf] mmtMobilityPolicy applied: choCandidateTtl=%s ranPagingCycle=%d",
				p.CHOCandidateTTL, p.RANPagingCycle)
			for _, s := range config.O1Module().Sections {
				if s.Anchor == config.AnchorGNBCUCPFunction && s.Activation == o1scope.ActivationRestart {
					logger.Infof("[netconf] %s recorded; takes effect at the next O-CU-CP start", s.Container)
				}
			}
		})
		orch.SetCounters(orchestrator.Counters{
			URLLCBearerActive:    cpCounters.OnURLLCBearerActive,
			URLLCBearerReleased:  cpCounters.OnURLLCBearerReleased,
			URLLCFlowAdmitted:    cpCounters.OnURLLCFlowAdmitted,
			MIoTBearerActive:     cpCounters.OnMIoTBearerActive,
			MIoTBearerReleased:   cpCounters.OnMIoTBearerReleased,
			MIoTFlowAdmitted:     cpCounters.OnMIoTFlowAdmitted,
			RedCapAdmitted:       cpCounters.OnRedCapUEAdmitted,
			RedCapReleased:       cpCounters.OnRedCapUEReleased,
			SliceUERejected:      cpCounters.OnSliceUERejected,
			SliceFlowsRejected:   cpCounters.OnSliceFlowsRejected,
			SliceBearersRejected: cpCounters.OnSliceBearersRejected,
			SliceGBRRejected:     cpCounters.OnSliceGBRRejected,
			PDCPDupArmed:         cpCounters.OnPDCPDuplicationArmed,
			PDCPDupCleared:       cpCounters.OnPDCPDuplicationCleared,
			ARPPreemption:        cpCounters.OnARPPreemption,
			RANPagingSent:        cpCounters.OnRANPagingSent,
		})
		// Ph 59: bind RRC up front (suspend/resume bookkeeping) and
		// route the E1 §8.3.7 DL Data Notification into the
		// orchestrator so INACTIVE UEs get real F1AP RAN paging with
		// their I-RNTI. Until this binding exists, E1 rejects the procedure.
		orch.SetRRC(rrcLayer)
		e1mgr.OnDLDataNotification(func(cucpUE uint64, n int) {
			cpCounters.OnDLDataPagingTrigger()
			orch.OnDLDataNotification(cucpUE, n)
		})
		// Ph 61: E1 BearerContextSetupResponse → F1 DRB-setup
		// handoff — forward the CU-UP's UL F1-U tunnels to the DU.
		e1mgr.OnBearerSetupComplete(orch.OnBearerSetupComplete)
		e1mgr.OnBearerModificationComplete(orch.OnE1F1TunnelBindComplete)
		// Complete NGAP only after the DU confirms the F1 bearer work.
		// This preserves the TS 38.413 per-session result semantics across
		// the asynchronous E1 and F1 procedures.
		f1mgr.OnUEContextModificationComplete(orch.OnF1BearerSetupComplete)
		// The UE's RRCReconfigurationComplete is the final radio bearer
		// gate; only then may the orchestrator release N1 and NGAP success.
		rrcLayer.OnReconfigurationComplete(orch.OnRRCReconfigurationComplete)
		// Ph 62: bind the orchestrator as the E2SM-RC Style-2 QoS
		// controller (per-bearer 5QI retarget via E1+F1).
		if cuCpRCHandler != nil {
			cuCpRCHandler.SetQoSController(orch)
		}
		// Ph 63: live PDCP COUNT bridge — cache CU-UP-reported
		// counts and drive the Xn DC counter check both ways.
		e1mgr.OnCounterCheck(orch.OnE1CounterCheck)
		if xnpm != nil {
			for _, peer := range xnpm.Peers() {
				peer.SetPDCPCountSource(orch.PDCPCountsFor)
				peer.OnCounterCheckMismatch(func(snUE uint32, drb uint8) {
					cpCounters.OnXnCounterCheckMismatch()
				})
			}
			orch.SetDCCounterCheck(func(xnUE uint32, bearers []xnap.BearerCount) {
				for _, peer := range xnpm.Peers() {
					if err := peer.SendSNodeCounterCheckRequest(xnUE, xnUE, bearers); err != nil {
						logger.Warnf("[main] Xn counter check ue=%d: %v", xnUE, err)
					}
				}
			})
		}
		// Wire decoded RRC UECapabilityInformation to the orchestrator. The
		// current projection uses only NGAP-signalled S-NSSAI; it does not
		// infer RedCap from opaque capability bytes.
		rrcLayer.SetCapabilityConsumer(orch)

		// UL NAS (Msg5 Registration Request + subsequent NAS) → NGAP.
		// The orchestrator opens the N2 UE association (Initial UE
		// Message) on the first PDU and relays the rest via Uplink NAS
		// Transport.
		rrcLayer.SetNASConsumer(orch)

		// Install the explicit local per-slice admission policy.
		for _, b := range cfg.Orchestrator.SliceBudgets {
			var sd uint32
			if b.SD != nil {
				sd = *b.SD
			}
			unlimited := make(map[string]bool, len(b.Unlimited))
			for _, dimension := range b.Unlimited {
				unlimited[strings.ToLower(strings.TrimSpace(dimension))] = true
			}
			limits := slicepkg.Budget{}
			if b.MaxUEs != nil {
				limits.MaxUEs = *b.MaxUEs
			}
			if b.MaxBearers != nil {
				limits.MaxBearers = *b.MaxBearers
			}
			if b.MaxFlows != nil {
				limits.MaxFlows = *b.MaxFlows
			}
			if b.MaxPRBs != nil {
				limits.MaxPRBs = *b.MaxPRBs
			}
			if b.MaxGBRDLKbps != nil {
				limits.MaxGBRDLKbps = *b.MaxGBRDLKbps
			}
			if b.MaxGBRULKbps != nil {
				limits.MaxGBRULKbps = *b.MaxGBRULKbps
			}
			orch.Slices().SetBudget(slicepkg.Key{SST: b.SST, SD: sd, SDPresent: b.SD != nil}, sliceadm.BudgetPolicy{
				Limits: limits, UnlimitedUEs: unlimited["ues"], UnlimitedBearers: unlimited["bearers"],
				UnlimitedFlows: unlimited["flows"], UnlimitedPRBs: unlimited["prbs"],
				UnlimitedGBRDL: unlimited["gbr_dl"], UnlimitedGBRUL: unlimited["gbr_ul"],
			})
		}
		if dash != nil {
			dash.SetSlices(orch.Slices())
		}
		// Phase-13/21/22: CHO Manager — orchestrator binds an
		// AllReady handler that delivers §5.3.5.13.3
		// RRCReconfiguration via F1AP DL RRC.
		if xnpm != nil {
			choTable := cho.NewTable()
			choMgr := cho.NewManager(choTable, &choXnAPAdapter{xnpm: xnpm},
				logpkg.Module(logger, "cho"))
			choMgr.SetCounters(cho.Counters{
				PrepStarted:        cpCounters.OnCHOPrepStarted,
				CandidateReady:     cpCounters.OnCHOCandidateReady,
				CandidateError:     cpCounters.OnCHOError,
				ExecutionTriggered: cpCounters.OnCHOExecutionTriggered,
				SiblingCancelled:   cpCounters.OnCHOSiblingCancelled,
				Expired:            cpCounters.OnCHOExpired,
			})
			orch.SetRRC(rrcLayer)
			orch.SetCHOManager(choMgr)
			// Phase-23: complete the RIC → CHO loop by attaching
			// the orchestrator as the CHO invoker on the rc
			// mobility adapter.
			if cuCpRCAdapter != nil {
				cuCpRCAdapter.cho = orch
			}
		}
		// Phase-20: per-slice VES publisher mirrors the flat
		// cpCounters publisher with per-S-NSSAI breakdowns.
		if vesClient != nil {
			period := time.Duration(cfg.OAM.VES.PublishPeriodSec) * time.Second
			sp, err := oam.NewSlicePublisher(orch.Slices(), vesClient, period,
				cfg.OAM.NodeName, cfg.OAM.VES.SliceMeasurementEventType,
				logpkg.Module(logger, "oam-slice"))
			if err != nil {
				logger.Errorf("oam.NewSlicePublisher: %v", err)
				return
			}
			sp.Start(ctx)
			defer sp.Stop()
			logger.Infof("[main] per-slice VES publisher → %s", cfg.OAM.VES.URL)
		}
	}

	// O1 NETCONF — publishes the O-CU-CP Managed Element so the SMO's
	// per-target CM viewer can read persisted or SMO-written CM. No canned
	// identity/model is injected at startup; commits are persisted to
	// cfg.OAM.NETCONFStorePath when set.
	if ds != nil {
		nc, err := netconf.NewServer(netconf.Config{
			Enable:                   true,
			BindAddr:                 cfg.OAM.NETCONFBindAddr,
			HostKey:                  cfg.OAM.NETCONFHostKeyPath,
			UsersFile:                cfg.OAM.NETCONFUsersFile,
			AcceptRetryDelay:         cfg.OAM.NETCONFAcceptRetryDelay,
			NotificationQueueEntries: cfg.OAM.NETCONFNotificationQueueEntries,
			StorePath:                cfg.OAM.NETCONFStorePath,
		}, ds, logpkg.Module(logger, "oam"))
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
	logger.Infof("ocu-cp stop: signal received")
}
