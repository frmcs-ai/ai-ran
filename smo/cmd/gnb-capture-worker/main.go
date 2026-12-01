// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
// Dedicated local packet-capture owner. No public network listener.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"github.com/mmt/mmt-studio-gnb/libs/runobs"
	"gopkg.in/yaml.v3"
	"io"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	path := flag.String("config", "", "absolute capture-policy YAML file")
	action := flag.String("action", "serve", "serve, status, start, or stop; client actions require access to the configured Unix socket")
	runID := flag.String("run-id", "", "explicit capture run identity for start")
	gnbID := flag.String("gnb-id", "", "explicit gNB capture scope for start")
	flag.Parse()
	if *path == "" {
		fmt.Fprintln(os.Stderr, "-config is required")
		os.Exit(2)
	}
	if err := run(*path, *action, *runID, *gnbID); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run(path, action, runID, gnbID string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var cfg runobs.CaptureConfig
	decoder := yaml.NewDecoder(f)
	decoder.KnownFields(true)
	if err = decoder.Decode(&cfg); err != nil {
		return err
	}
	if err = decoder.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("capture policy requires exactly one YAML document")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if action == "serve" {
		return runobs.ServeCaptureWorker(ctx, cfg)
	}
	if cfg.CaptureWorkerSocket == "" {
		return fmt.Errorf("client actions require an explicit worker socket")
	}
	m, err := runobs.NewManager(ctx, cfg)
	if err != nil {
		return err
	}
	var result any
	switch action {
	case "status":
		result = m.Snapshot()
	case "start":
		result, err = m.Start(runID, gnbID)
	case "stop":
		result, err = m.Stop("aborted")
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(result)
}
