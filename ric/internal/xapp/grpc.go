// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"

	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// GRPCConfig — listener for in-cluster xApps using gRPC.
type GRPCConfig struct {
	Enable          bool          `yaml:"enable"`
	BindAddr        string        `yaml:"bind_addr"`
	TLSCertFile     string        `yaml:"tls_cert_file"`
	TLSKeyFile      string        `yaml:"tls_key_file"`
	ShutdownTimeout time.Duration `yaml:"shutdown_timeout"`
}

// Validate requires explicit TLS material and local stop policy whenever the
// listener is enabled. No credential is generated or embedded in the binary.
func (c GRPCConfig) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.BindAddr == "" {
		return errors.New("xapp/grpc: bind_addr required when enabled")
	}
	if c.TLSCertFile == "" || c.TLSKeyFile == "" {
		return errors.New("xapp/grpc: tls_cert_file and tls_key_file required when enabled")
	}
	if c.ShutdownTimeout <= 0 {
		return errors.New("xapp/grpc: shutdown_timeout must be > 0")
	}
	return nil
}

// GRPCServer wraps a *grpc.Server bound to the Hub. Currently exposes
// no methods — service registration happens via SDK-provided code.
// Production deployment generates Subscribe / Control / Indications
// streams from a .proto file under ric/internal/xapp/api/api.proto;
// the package wires the codegen'd RegisterServer call here.
type GRPCServer struct {
	cfg GRPCConfig
	hub *Hub
	log Logger

	mu  sync.Mutex
	srv *grpc.Server
	ln  net.Listener
}

func NewGRPCServer(cfg GRPCConfig, hub *Hub, log Logger) *GRPCServer {
	return &GRPCServer{cfg: cfg, hub: hub, log: log}
}

// Start binds the gRPC listener.
func (g *GRPCServer) Start(ctx context.Context) error {
	if !g.cfg.Enable {
		return errors.New("xapp/grpc: disabled in config")
	}
	if err := g.cfg.Validate(); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", g.cfg.BindAddr)
	if err != nil {
		return err
	}
	creds, err := credentials.NewServerTLSFromFile(g.cfg.TLSCertFile, g.cfg.TLSKeyFile)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("xapp/grpc: TLS credentials: %w", err)
	}
	srv := grpc.NewServer(grpc.Creds(creds))
	g.mu.Lock()
	g.srv = srv
	g.ln = ln
	g.mu.Unlock()
	go func() {
		g.log.Infof("[xapp/grpc] listening on %s", g.cfg.BindAddr)
		if err := srv.Serve(ln); err != nil {
			g.log.Warnf("[xapp/grpc] Serve: %v", err)
		}
	}()
	return nil
}

// Stop gracefully shuts the listener down.
func (g *GRPCServer) Stop() {
	g.mu.Lock()
	srv := g.srv
	g.mu.Unlock()
	if srv == nil {
		return
	}
	done := make(chan struct{})
	go func() {
		srv.GracefulStop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(g.cfg.ShutdownTimeout):
		srv.Stop()
	}
}

// Hub exposes the bound Hub so registered service implementations
// can call into it.
func (g *GRPCServer) Hub() *Hub { return g.hub }
