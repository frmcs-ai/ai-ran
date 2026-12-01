// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Command gnb-release-coordinator is the SMO-domain release receiver. It is a
// separate process so an SMO software update cannot terminate its own
// coordinator midway through rollback or evidence collection.
package main

import (
	"context"
	"crypto/tls"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/mmt/mmt-studio-gnb/smo/internal/softwarelifecycle"
)

func main() {
	configPath := flag.String("config", "", "absolute path to the SMO release coordinator JSON configuration")
	flag.Parse()
	if *configPath == "" {
		log.Fatal("-config is required")
	}
	loaded, err := softwarelifecycle.LoadCoordinatorConfig(*configPath)
	if err != nil {
		log.Fatalf("load release coordinator configuration: %v", err)
	}
	store, err := softwarelifecycle.OpenStore(loaded.Config.StateFile)
	if err != nil {
		log.Fatalf("open release coordinator state: %v", err)
	}
	clients, err := softwarelifecycle.BuildAgentClients(loaded)
	if err != nil {
		log.Fatalf("build release agent clients: %v", err)
	}
	coordinator, err := softwarelifecycle.NewCoordinator(loaded, store, clients)
	if err != nil {
		log.Fatalf("initialize release coordinator: %v", err)
	}
	server := &http.Server{Addr: loaded.Config.ListenAddress, Handler: softwarelifecycle.Handler{Executor: coordinator, BearerToken: loaded.BearerToken, MaxBodyBytes: loaded.Limits.MaxBodyBytes}, ReadHeaderTimeout: loaded.Limits.ReadHeader, ReadTimeout: loaded.Limits.Read, WriteTimeout: loaded.Limits.Write}
	if loaded.Config.TLSCertFile != "" {
		server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13}
	}
	processContext, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	go func() {
		<-processContext.Done()
		shutdownContext, stop := context.WithTimeout(context.Background(), loaded.Limits.Shutdown)
		defer stop()
		_ = server.Shutdown(shutdownContext)
	}()
	log.Printf("SMO release coordinator domain=%s listening on %s", loaded.Config.DomainID, loaded.Config.ListenAddress)
	if loaded.Config.TLSCertFile != "" {
		err = server.ListenAndServeTLS(loaded.Config.TLSCertFile, loaded.Config.TLSKeyFile)
	} else {
		err = server.ListenAndServe()
	}
	if err != nil && err != http.ErrServerClosed {
		log.Fatalf("serve release coordinator: %v", err)
	}
}
