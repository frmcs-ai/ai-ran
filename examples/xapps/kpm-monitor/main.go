// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// kpm-monitor is an example xApp that:
//
//  1. Registers with the RIC xApp Hub via HTTP.
//  2. Subscribes to KPM Indications from every connected E2 Node
//     for a chosen RAN function ID.
//  3. Tails the Indications stream (Server-Sent Events) and prints
//     a structured one-line summary per Indication.
//
// Run against a local RIC:
//
//	./bin/kpm-monitor \
//	  --hub http://localhost:7080 \
//	  --ran-fn-id 2 \
//	  --name kpm-monitor
//
// The Hub URL is whatever the RIC's xApp HTTP server is bound to
// (see ric/config.yaml > xapp_hub.http.listen_addr).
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

type registerReq struct {
	Name      string   `json:"name"`
	FnIDs     []uint16 `json:"fn_ids"`
	InboxSize int      `json:"inbox_size"`
}

type registerResp struct {
	ID uint64 `json:"id"`
}

type subscribeReq struct {
	Assoc        uint64            `json:"assoc"`
	RANFunction  uint16            `json:"ran_function_id"`
	EventTrigger []byte            `json:"event_trigger_b64"`
	Actions      []subscribeAction `json:"actions"`
}

type subscribeAction struct {
	ActionID   uint16 `json:"action_id"`
	ActionType uint8  `json:"action_type"`
	Definition []byte `json:"definition_b64"`
}

func main() {
	hubAddr := flag.String("hub", "http://localhost:7080", "RIC xApp Hub HTTP base URL")
	name := flag.String("name", "kpm-monitor", "xApp name")
	fnID := flag.Uint("ran-fn-id", 147, "RAN function ID to subscribe to (147 = E2SM-KPM, OSC convention)")
	flag.Parse()

	log := logger.New(logger.Config{Service: *name, Level: "INFO", Format: "text"})

	ctx, err := tracectx.Start(context.Background())
	if err != nil {
		log.Errorf("start trace context: %v", err)
		os.Exit(1)
	}
	log.With(tracectx.LogAttrs(ctx)...).Infof("starting %s — hub=%s fn=%d", *name, *hubAddr, *fnID)

	// 1. Register.
	xappID, err := registerXApp(ctx, *hubAddr, *name, uint16(*fnID))
	if err != nil {
		log.Errorf("register: %v", err)
		os.Exit(1)
	}
	log.With(tracectx.LogAttrs(ctx)...).Infof("registered xapp_id=%d", xappID)

	// 2. List E2 Nodes the RIC is connected to. KPM subscriptions
	// need an Assoc (one per E2 Node).
	assocs, err := listAssocs(ctx, *hubAddr)
	if err != nil {
		log.Warnf("list nodes: %v — sleeping then retrying", err)
		time.Sleep(2 * time.Second)
	}
	if len(assocs) == 0 {
		log.Warnf("no E2 Nodes connected — waiting; xApp will continue running")
	}

	// 3. Subscribe to every connected node.
	for _, assoc := range assocs {
		err := subscribe(ctx, *hubAddr, xappID, assoc, uint16(*fnID))
		if err != nil {
			log.Warnf("subscribe assoc=%d: %v", assoc, err)
			continue
		}
		log.With(tracectx.LogAttrs(ctx)...).Infof("subscribed assoc=%d fn=%d", assoc, *fnID)
	}

	// 4. Tail SSE stream.
	go tailIndications(ctx, *hubAddr, xappID, log)

	// 5. Block until ^C.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	log.Infof("shutting down")
}

func registerXApp(_ context.Context, hub, name string, fnID uint16) (uint64, error) {
	body, _ := json.Marshal(registerReq{Name: name, FnIDs: []uint16{fnID}, InboxSize: 128})
	resp, err := http.Post(hub+"/xapps", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		return 0, fmt.Errorf("register: status=%d body=%s", resp.StatusCode, string(b))
	}
	var r registerResp
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return 0, err
	}
	return r.ID, nil
}

func listAssocs(_ context.Context, hub string) ([]uint64, error) {
	resp, err := http.Get(hub + "/nodes")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var rows []struct {
		Assoc uint64 `json:"assoc"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, err
	}
	out := make([]uint64, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Assoc)
	}
	return out, nil
}

func subscribe(_ context.Context, hub string, xappID, assoc uint64, fnID uint16) error {
	body, _ := json.Marshal(subscribeReq{
		Assoc:        assoc,
		RANFunction:  fnID,
		EventTrigger: []byte{0x01, 0xF4}, // toy: 500ms reporting period
		Actions: []subscribeAction{
			{ActionID: 1, ActionType: 0 /*report*/, Definition: nil},
		},
	})
	url := fmt.Sprintf("%s/xapps/%d/subscribe", hub, xappID)
	resp, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("status=%d body=%s", resp.StatusCode, string(b))
	}
	return nil
}

func tailIndications(_ context.Context, hub string, xappID uint64, log logger.Logger) {
	for {
		url := fmt.Sprintf("%s/xapps/%d/indications", hub, xappID)
		req, _ := http.NewRequest("GET", url, nil)
		req.Header.Set("Accept", "text/event-stream")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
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

func readSSE(r io.Reader, log logger.Logger) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var dataBuf strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			// dispatch buffered event
			if dataBuf.Len() > 0 {
				printIndication(log, dataBuf.String())
				dataBuf.Reset()
			}
			continue
		}
		if strings.HasPrefix(line, "data:") {
			dataBuf.WriteString(strings.TrimSpace(line[5:]))
		}
	}
}

func printIndication(log logger.Logger, payload string) {
	var ind struct {
		Assoc         uint64 `json:"assoc"`
		RANFunctionID uint16 `json:"ran_function_id"`
		ActionID      uint16 `json:"action_id"`
		SN            uint32 `json:"sn"`
		Header        []byte `json:"header_b64"`
		Message       []byte `json:"message_b64"`
	}
	if err := json.Unmarshal([]byte(payload), &ind); err != nil {
		log.Warnf("decode indication: %v: %s", err, payload)
		return
	}
	log.Infof("indication assoc=%d fn=%d action=%d sn=%d hdr_len=%d msg_len=%d",
		ind.Assoc, ind.RANFunctionID, ind.ActionID, ind.SN, len(ind.Header), len(ind.Message))
}
