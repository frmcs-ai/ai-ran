// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package main

import (
	"context"
	"net"
	"net/http"
	"path/filepath"

	"github.com/mmt/mmt-studio-gnb/libs/configconsole"
	"github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"github.com/mmt/mmt-studio-gnb/ric/internal/config"
)

func startLocalConsole(ctx context.Context, cfg config.Config, source string, log logger.Logger, ring *logger.Ring, sink *logger.FileSink) (func(), error) {
	if !cfg.LocalConsole.Policy.Enabled {
		return func() {}, nil
	}
	path, err := filepath.Abs(source)
	if err != nil {
		return nil, err
	}
	manager, err := configconsole.New(configconsole.Options{Policy: cfg.LocalConsole.Policy, ConfigPath: path, Instance: cfg.LocalConsole.Instance, Role: "near-rt-ric", Effective: cfg,
		Validator: func(raw []byte) error {
			candidate, err := config.Decode(raw)
			if err != nil {
				return err
			}
			return candidate.Validate()
		},
		Canonicalize: func(raw []byte) (any, error) { return config.Decode(raw) },
	})
	if err != nil {
		return nil, err
	}
	if err := manager.AttachLogControl(ctx, configconsole.GoLogEngine(log)); err != nil {
		return nil, err
	}
	if err := manager.AttachLogStorage(ring, sink); err != nil {
		return nil, err
	}
	mux := http.NewServeMux()
	mux.Handle("/local-config/", http.StripPrefix("/local-config", manager.Handler()))
	if cfg.Diagnostics.Enabled {
		capture, err := runobs.NewManager(ctx, cfg.Diagnostics)
		if err != nil {
			return nil, err
		}
		mux.Handle("/local-config/capture/", http.StripPrefix("/local-config/capture", manager.AuthorizedOperations(capture.Handler())))
	}
	listener, err := net.Listen("tcp", cfg.LocalConsole.ListenAddr)
	if err != nil {
		return nil, err
	}
	server := &http.Server{Handler: mux, ReadHeaderTimeout: cfg.LocalConsole.ReadTimeout, ReadTimeout: cfg.LocalConsole.ReadTimeout, WriteTimeout: cfg.LocalConsole.WriteTimeout, IdleTimeout: cfg.LocalConsole.ReadTimeout, MaxHeaderBytes: cfg.LocalConsole.MaxHeaderBytes}
	go func() { _ = server.Serve(listener) }()
	return func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), cfg.LocalConsole.ShutdownTimeout)
		defer cancel()
		if server.Shutdown(stopCtx) != nil {
			_ = server.Close()
		}
	}, nil
}
