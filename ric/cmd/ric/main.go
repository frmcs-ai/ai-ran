// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Command ric — Near-RT RIC. Brings up the E2AP server (accepts
// associations from O-DU and O-CU-CP), the xApp API, the A1
// northbound, and the O1 NETCONF surface.
//
// Init order:
//
//  1. Parse config (YAML + env + flags).
//  2. Start E2AP SCTP listener (lets E2 Nodes connect as soon as we
//     boot — they retry on backoff).
//  3. Start xApp transport (gRPC + HTTP).
//  4. Start A1 northbound listener.
//  5. Start O1 NETCONF listener.
//  6. Block on SIGINT / SIGTERM; teardown in reverse.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"log/slog"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/o1registration"
	"github.com/mmt/mmt-studio-gnb/ric/internal/a1"
	"github.com/mmt/mmt-studio-gnb/ric/internal/config"
	"github.com/mmt/mmt-studio-gnb/ric/internal/conflict"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2sm/kpm"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2sm/ni"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2sm/rc"
	"github.com/mmt/mmt-studio-gnb/ric/internal/oam"
	"github.com/mmt/mmt-studio-gnb/ric/internal/oam/netconf"
	"github.com/mmt/mmt-studio-gnb/ric/internal/xapp"
)

var (
	buildSHA  = "dev"
	buildTime = "unknown"
)

// Logger setup is handled by libs/logger — see main(). Per-module
// filtering follows the configured log_module_levels map.

func main() {
	cfg := config.Default()
	postParse := cfg.ApplyFlags(flag.CommandLine)
	cfgPath := flag.String("config", "", "path to YAML config")
	flag.Parse()

	if *cfgPath != "" {
		loaded, err := config.LoadFile(*cfgPath)
		if err != nil {
			log.Fatalf("config: %v", err)
		}
		cfg = loaded
	}
	cfg.ApplyEnv()
	postParse()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("config: %v", err)
	}

	log.Printf("ric start: build=%s @ %s, config=%s [%s]",
		buildSHA, buildTime, *cfgPath, cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	logRing, err := logpkg.NewRing(cfg.LogRingEntries)
	if err != nil {
		log.Fatalf("log ring: %v", err)
	}
	logger, logSink, err := logpkg.NewWithFile(logpkg.Config{
		Service:       "ric",
		Level:         cfg.LogLevel,
		Format:        cfg.LogFormat,
		ModuleLevels:  cfg.LogModuleLevels,
		ExtraHandlers: []slog.Handler{logRing.Handler()},
		FileLog: logpkg.FileLogConfig{
			Path:       cfg.LogFile,
			MaxBytes:   cfg.LogMaxBytes,
			MaxBackups: cfg.LogMaxBackups,
		},
	})
	if err != nil {
		log.Fatalf("logger: %v", err)
	}
	if logSink == nil {
		log.Fatalf("logger: configured log_file unavailable: %s", cfg.LogFile)
	}
	defer logSink.Close()
	stopConsole, err := startLocalConsole(ctx, cfg, *cfgPath, logger, logRing, logSink)
	if err != nil {
		log.Fatalf("local maintenance console: %v", err)
	}
	defer stopConsole()

	var e2srv *e2ap.Server
	if cfg.E2AP.Enable {
		srv, err := e2ap.New(cfg.E2AP, logpkg.Module(logger, "e2ap"))
		if err != nil {
			log.Fatalf("e2ap.New: %v", err)
		} else if err := srv.Start(ctx); err != nil {
			log.Fatalf("e2ap.Start: %v", err)
		} else {
			defer srv.Stop()
			e2srv = srv
		}
	}

	// E2SM consumers are bound only by the explicit local service_models map.
	// O-RAN.WG3.TS.E2SM-R004-v07.00 defines service-model OIDs and names, but
	// RAN Function IDs are assigned by the E2 Node and are never package defaults.
	if e2srv != nil {
		names := make([]string, 0, len(cfg.ServiceModels))
		for name := range cfg.ServiceModels {
			names = append(names, name)
		}
		sort.Strings(names)
		bindings := make([]string, 0, len(names))
		for _, name := range names {
			id := cfg.ServiceModels[name]
			switch name {
			case "kpm":
				kpm.NewConsumer(e2srv, id)
			case "rc":
				rc.NewConsumer(e2srv, id)
			case "ni":
				ni.NewConsumer(e2srv, id)
			}
			bindings = append(bindings, name+"="+fmt.Sprint(id))
		}
		logger.Infof("[e2sm] configured consumers wired: %s", strings.Join(bindings, ","))
	}

	// xApp Hub — in-process router for E2 Indications fanned out to
	// registered xApps. Always on when E2AP is up.
	var hub *xapp.Hub
	if e2srv != nil {
		created, err := xapp.NewHub(cfg.XApp.Hub, e2srv, logpkg.Module(logger, "xapp"))
		if err != nil {
			log.Fatalf("xapp.NewHub: %v", err)
		}
		hub = created
		hub.Start(ctx)
		defer hub.Stop()
	}

	// A1 northbound — accepts policy types + per-policy CRUD from
	// the Non-RT RIC. Optional, gated on cfg.A1.Enable.
	var a1srv *a1.Server
	if cfg.A1.Enable {
		a1srv = a1.NewServer(cfg.A1, logpkg.Module(logger, "a1"))
		if err := a1srv.Start(ctx); err != nil {
			log.Fatalf("a1.Start: %v", err)
		} else {
			defer a1srv.Stop()
		}
	}

	// xApp HTTP listener — REST/SSE northbound for xApp lifecycle +
	// subscribe / control. Optional, gated on cfg.XApp.HTTP.Enable.
	if hub != nil && cfg.XApp.HTTP.Enable {
		hs := xapp.NewHTTPServer(cfg.XApp.HTTP, hub, logpkg.Module(logger, "xapp-http"))
		hs.SetLogRing(logRing)
		if a1srv != nil {
			hs.SetA1Notifier(a1NotifierAdapter{src: a1srv})
		}
		if err := hs.Start(ctx); err != nil {
			log.Fatalf("xapp/http.Start: %v", err)
		} else {
			defer hs.Stop()
		}
	}

	if hub != nil && cfg.XApp.GRPC.Enable {
		gs := xapp.NewGRPCServer(cfg.XApp.GRPC, hub, logpkg.Module(logger, "xapp-grpc"))
		if err := gs.Start(ctx); err != nil {
			log.Fatalf("xapp/grpc.Start: %v", err)
		} else {
			defer gs.Stop()
		}
	}

	// Conflict mitigation registry — Hub routes per-Control
	// requests through it for priority-based decisions. A periodic
	// Sweep ages out incumbencies whose holder went silent without
	// unregistering, so the Pending() dashboard and the resolver
	// self-heal even absent new proposals.
	var conflictReg *conflict.Registry
	if hub != nil {
		var err error
		conflictReg, err = conflict.NewRegistry(cfg.Conflict, logpkg.Module(logger, "conflict"))
		if err != nil {
			log.Fatalf("conflict.NewRegistry: %v", err)
		}
		hub.SetConflict(conflictReg)
		go func() {
			t := time.NewTicker(cfg.Conflict.SweepInterval)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
					if n := conflictReg.Sweep(); n > 0 {
						logger.Infof("[conflict] swept %d stale incumbent(s)", n)
					}
				}
			}
		}()
	}

	// O1 OAM — NETCONF/SSH server with FM/PM publishers.
	if cfg.OAM.Enabled() {
		oamSrv, err := oam.New(cfg.OAM, logpkg.Module(logger, "oam"))
		if err != nil {
			log.Fatalf("oam.New: %v", err)
		} else if err := oamSrv.Start(ctx); err != nil {
			log.Fatalf("oam.Start: %v", err)
		} else {
			defer oamSrv.Stop()
		}

		// O-RAN WG10 O1 registration — announce the O1 endpoint to the SMO
		// once the NETCONF listener is up. The RIC has no effective
		// startup-configuration contract, so only the surfaces it serves
		// are announced.
		if cfg.OAM.Registration.Enable {
			var vendor o1registration.VendorSurfaces
			if cfg.XApp.HTTP.Enable {
				vendor.ObservabilitySnapshotURL = "http://" + cfg.XApp.HTTP.BindAddr + "/api/v1/observability"
			}
			if cfg.LocalConsole.Policy.Enabled {
				vendor.LocalConfigURL = "http://" + cfg.LocalConsole.ListenAddr + "/local-config/"
			}
			notification, err := o1registration.Build(o1registration.Identity{
				ManagedElementIDs: oamSrv.ManagedElementIDs(), NetconfBindAddr: cfg.OAM.NETCONF.BindAddr, HostKeyPath: cfg.OAM.NETCONF.HostKey,
				Vendor: vendor, SoftwareVersion: buildSHA, RestartReason: "process start",
			}, cfg.OAM.Registration, netconf.HostPublicKey)
			if err != nil {
				log.Fatalf("o1 registration: %v", err)
			}
			sender, err := o1registration.NewSender(cfg.OAM.Registration, logpkg.Module(logger, "o1-registration"))
			if err != nil {
				log.Fatalf("o1 registration: %v", err)
			}
			go sender.Announce(ctx, notification)
		}
	}

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	<-sigs
	logger.Infof("ric stop: signal received")
}

// a1NotifierAdapter narrows a1.Server.Subscribe(a1.Subscriber) into
// the xapp.A1Notifier (which uses func(any) to keep ric/internal/xapp
// independent of a1's concrete event type).
type a1NotifierAdapter struct{ src *a1.Server }

func (a a1NotifierAdapter) Subscribe(fn func(any)) {
	a.src.Subscribe(func(ev a1.PolicyEvent) { fn(ev) })
}
