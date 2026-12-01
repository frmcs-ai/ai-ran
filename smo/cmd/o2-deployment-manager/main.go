// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// o2-deployment-manager is the O-Cloud of one gNB host. It produces the
// O2ims_InfrastructureInventory, O2ims_InfrastructureMonitoring and
// O2dms_DeploymentLifecycle Service APIs (O-RAN WG6 O2ims and the O2dms
// ETSI NFV profile, ETSI GS NFV-SOL 003 vnflcm) over VNF package artifacts
// and systemd, and hosts the signed software-release agent.
package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/mmt/mmt-studio-gnb/smo/internal/deploymentmanager"
	"github.com/mmt/mmt-studio-gnb/smo/internal/o2"
	"github.com/mmt/mmt-studio-gnb/smo/internal/softwarelifecycle"
)

func main() {
	configPath := flag.String("config", "", "absolute path to the deployment manager JSON configuration")
	flag.Parse()
	if *configPath == "" {
		log.Fatal("-config is required")
	}
	config, durations, err := deploymentmanager.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("load deployment manager configuration: %v", err)
	}
	token := ""
	if config.Vendor.AuthMode == "bearer-file" {
		token, err = o2.LoadBearerToken(config.Vendor.BearerTokenFile)
		if err != nil {
			log.Fatalf("load bearer token: %v", err)
		}
	}
	store := deploymentmanager.ArtifactStore{Directory: config.Vendor.ArtifactStoreDirectory, HTTP: o2.NewHTTPClient(durations.Read)}
	packages := map[string]deploymentmanager.Package{}
	for _, registered := range config.VnfPackages {
		dir, err := store.Materialize(context.Background(), config.Vendor.ArtifactRepositoryURL, registered.ArtifactName, registered.Vendor.ArtifactSHA256)
		if err != nil {
			log.Fatalf("package %s: %v", registered.VnfdID, err)
		}
		pkg, err := deploymentmanager.LoadPackage(dir)
		if err != nil {
			log.Fatalf("package %s: %v", registered.VnfdID, err)
		}
		if pkg.VnfdID != registered.VnfdID {
			log.Fatalf("package artifact %s declares vnfdId %q, registered as %q", registered.ArtifactName, pkg.VnfdID, registered.VnfdID)
		}
		packages[registered.VnfdID] = pkg
	}
	server, err := deploymentmanager.NewServer(config, durations, packages,
		deploymentmanager.SystemdController{Path: config.Vendor.SystemctlPath},
		deploymentmanager.HTTPCallbackSender{HTTP: deploymentmanager.NewCallbackHTTPClient(durations.Callback), BearerToken: token, Log: log.Printf},
		token, log.Printf)
	if err != nil {
		log.Fatalf("deployment manager: %v", err)
	}
	releasePolicy, err := softwarelifecycle.LoadAgentPolicy(config.Vendor.SoftwareReleasePolicyFile)
	if err != nil {
		log.Fatalf("load software release policy: %v", err)
	}
	if releasePolicy.Policy.AgentID != config.DeploymentManager.DeploymentManagerID {
		log.Fatalf("software release policy agentId %q does not match deploymentManagerId %q", releasePolicy.Policy.AgentID, config.DeploymentManager.DeploymentManagerID)
	}
	releaseStore, err := softwarelifecycle.OpenStore(releasePolicy.Policy.StateFile)
	if err != nil {
		log.Fatalf("open software release state: %v", err)
	}
	installer, err := softwarelifecycle.NewFilesystemInstaller(releasePolicy)
	if err != nil {
		log.Fatalf("initialize software release installer: %v", err)
	}
	releaseAgent, err := softwarelifecycle.NewLocalAgent(releasePolicy, releaseStore, installer)
	if err != nil {
		log.Fatalf("initialize software release agent: %v", err)
	}
	processContext, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := server.Start(processContext); err != nil {
		log.Fatalf("start deployment manager: %v", err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/software-releases/", softwarelifecycle.Handler{Executor: releaseAgent, BearerToken: token, MaxBodyBytes: config.Vendor.MaxBodyBytes})
	mux.Handle("/", server)
	httpServer := &http.Server{Addr: config.Vendor.ListenAddress, Handler: mux,
		ReadHeaderTimeout: durations.ReadHeader, ReadTimeout: durations.Read, WriteTimeout: durations.Write}
	go func() {
		<-processContext.Done()
		shutdownContext, stop := context.WithTimeout(context.Background(), durations.Shutdown)
		defer stop()
		_ = httpServer.Shutdown(shutdownContext)
	}()
	log.Printf("O-Cloud %s / deployment manager %s (%d VNF packages) at %s listening on %s",
		config.OCloud.OCloudID, config.DeploymentManager.DeploymentManagerID, len(packages), config.Vendor.APIRoot, config.Vendor.ListenAddress)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("serve deployment manager: %v", err)
	}
}
