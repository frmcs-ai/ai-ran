// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package rapp

import (
	"context"
	"errors"
	"net"
	"sync"

	"google.golang.org/grpc"
)

// GRPCServer wraps a *grpc.Server bound to the Hub. The protobuf
// service definition lives under smo/internal/rapp/api/r1.proto (TBD);
// the host process registers the generated service via the gRPC
// Server() accessor before calling Start.
type GRPCServer struct {
	cfg Config
	hub *Hub
	log Logger

	mu  sync.Mutex
	srv *grpc.Server
	ln  net.Listener
}

// NewGRPCServer wires an unstarted server bound to a Hub.
func NewGRPCServer(cfg Config, hub *Hub, log Logger) *GRPCServer {
	return &GRPCServer{cfg: cfg, hub: hub, log: log}
}

// Server returns the underlying gRPC server so the host can register
// services before Start.
func (g *GRPCServer) Server() *grpc.Server {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.srv == nil {
		g.srv = grpc.NewServer()
	}
	return g.srv
}

// Start binds the listener and serves.
func (g *GRPCServer) Start(ctx context.Context) error {
	if g.cfg.GRPCBind == "" {
		return errors.New("rapp/grpc: GRPCBind required")
	}
	ln, err := net.Listen("tcp", g.cfg.GRPCBind)
	if err != nil {
		return err
	}
	srv := g.Server()
	g.mu.Lock()
	g.ln = ln
	g.mu.Unlock()
	go func() {
		g.log.Infof("[rapp/grpc] listening on %s", g.cfg.GRPCBind)
		if err := srv.Serve(ln); err != nil {
			g.log.Warnf("[rapp/grpc] Serve: %v", err)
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
	srv.GracefulStop()
}

// Hub returns the bound Hub for the service-registration path.
func (g *GRPCServer) Hub() *Hub { return g.hub }
