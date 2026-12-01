// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// policy-driver is an example rApp that:
//
//  1. Registers with the SMO rApp Hub via HTTP.
//  2. Subscribes to the data-access service event stream (SSE).
//  3. Periodically publishes an A1 policy intent (slice-PRB-quota
//     knob) onto the rApp event bus, demonstrating how rApps push
//     day-N policy updates without needing direct A1 access.
//
// Run against a local SMO:
//
//	./bin/policy-driver \
//	  --hub http://localhost:8080 \
//	  --name policy-driver \
//	  --tick 30s \
//	  --slice-sst 1 --slice-sd 100 --ratio 60
//
// The policy intent is a JSON object the SMO Non-RT RIC consumes and
// forwards as an A1-P policy to the configured Near-RT RIC(s).
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/mmt/mmt-studio-gnb/libs/logger"
	"github.com/mmt/mmt-studio-gnb/libs/tracectx"
)

const serviceDataAccess = "data-access"

type registerReq struct {
	Name      string   `json:"name"`
	Services  []string `json:"services"`
	InboxSize int      `json:"inbox_size"`
}

type registerResp struct {
	ID uint64 `json:"id"`
}

type policyIntent struct {
	Type     string `json:"type"` // "slice-prb-quota"
	SliceSST uint8  `json:"slice_sst"`
	SliceSD  uint32 `json:"slice_sd"`
	Ratio    uint8  `json:"ratio_percent"` // 0..100
	IssuedAt string `json:"issued_at"`
	IssuedBy string `json:"issued_by"`
}

func main() {
	hubAddr := flag.String("hub", "http://localhost:8080", "SMO rApp Hub HTTP base URL")
	name := flag.String("name", "policy-driver", "rApp name")
	tick := flag.Duration("tick", 30*time.Second, "policy republish interval")
	sliceSST := flag.Uint("slice-sst", 1, "slice SST (0..255)")
	sliceSD := flag.Uint("slice-sd", 100, "slice SD (24-bit)")
	ratio := flag.Uint("ratio", 60, "PRB-quota ratio (percent)")
	flag.Parse()

	log := logger.New(logger.Config{Service: *name, Level: "INFO", Format: "text"})
	traceCtx, err := tracectx.Start(context.Background())
	if err != nil {
		log.Errorf("start trace context: %v", err)
		os.Exit(1)
	}
	ctx, cancel := context.WithCancel(traceCtx)
	defer cancel()

	log.With(tracectx.LogAttrs(ctx)...).Infof(
		"starting %s — hub=%s tick=%s slice=%d/%d ratio=%d%%",
		*name, *hubAddr, *tick, *sliceSST, *sliceSD, *ratio)

	// 1. Register.
	rappID, err := registerRApp(ctx, *hubAddr, *name)
	if err != nil {
		log.Errorf("register: %v", err)
		os.Exit(1)
	}
	log.With(tracectx.LogAttrs(ctx)...).Infof("registered rapp_id=%d", rappID)

	// 2. Tail event stream.
	go tailEvents(ctx, *hubAddr, rappID, log)

	// 3. Publish policies on a cadence.
	go publishLoop(ctx, *hubAddr, *name, *tick,
		uint8(*sliceSST), uint32(*sliceSD), uint8(*ratio), log)

	// 4. Block until ^C.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	log.Infof("shutting down")
}

func registerRApp(_ context.Context, hub, name string) (uint64, error) {
	body, _ := json.Marshal(registerReq{
		Name:      name,
		Services:  []string{serviceDataAccess},
		InboxSize: 64,
	})
	resp, err := http.Post(hub+"/rapps", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("status=%d body=%s", resp.StatusCode, string(b))
	}
	var r registerResp
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return 0, err
	}
	return r.ID, nil
}

func tailEvents(ctx context.Context, hub string, rappID uint64, log logger.Logger) {
	for ctx.Err() == nil {
		url := fmt.Sprintf("%s/rapps/%d/events", hub, rappID)
		req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
		req.Header.Set("Accept", "text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Warnf("SSE connect: %v — retry in 3s", err)
			time.Sleep(3 * time.Second)
			continue
		}
		readSSE(resp.Body, log)
		_ = resp.Body.Close()
		log.Warnf("SSE stream ended — reconnecting in 1s")
		time.Sleep(time.Second)
	}
}

func publishLoop(ctx context.Context, hub, name string, tick time.Duration,
	sst uint8, sd uint32, ratio uint8, log logger.Logger) {
	t := time.NewTicker(tick)
	defer t.Stop()
	publish := func() {
		intent := policyIntent{
			Type:     "slice-prb-quota",
			SliceSST: sst,
			SliceSD:  sd,
			Ratio:    ratio,
			IssuedAt: time.Now().UTC().Format(time.RFC3339),
			IssuedBy: name,
		}
		body, _ := json.Marshal(map[string]any{
			"service": serviceDataAccess,
			"payload": intent,
		})
		req, _ := http.NewRequestWithContext(ctx, "POST", hub+"/rapps/publish", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if err := tracectx.InjectHTTP(ctx, req.Header, tracectx.TraceFlagsSampled); err != nil {
			return fmt.Errorf("inject trace context: %w", err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			log.Warnf("publish: %v", err)
			return
		}
		_ = resp.Body.Close()
		log.With(tracectx.LogAttrs(ctx)...).Infof(
			"published policy slice=%d/%d ratio=%d%% (status=%d)",
			sst, sd, ratio, resp.StatusCode)
	}
	publish() // immediate first push
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			publish()
		}
	}
}

func readSSE(r io.Reader, log logger.Logger) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var dataBuf strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if dataBuf.Len() > 0 {
				log.Infof("event: %s", dataBuf.String())
				dataBuf.Reset()
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataBuf.WriteString(strings.TrimSpace(line[5:]))
		}
	}
}
