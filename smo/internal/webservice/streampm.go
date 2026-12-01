// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package webservice

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/flosch/pongo2/v6"
)

// handleStreamPM serves the SMO's local live-KPI SSE endpoint. Each KPI
// Observe call fans out as a Server-Sent Event:
//
//	event: kpi
//	data:  {"name":"…","value":42,"at":"…"}
//
// Consumers connect with `Accept: text/event-stream` and receive
// samples live. A 5 s heartbeat keeps proxies from dropping idle
// connections.
//
// The bounded channel and slow-consumer drop behavior are local backpressure
// policy. This endpoint is not the TS 28.532 Streaming Data Reporting MnS,
// whose checked-in stage-3 contract uses connection resources and WebSocket
// binary frames.
func (s *Server) handleStreamPM(w http.ResponseWriter, r *http.Request) {
	if s.deps.StreamingPM == nil {
		http.Error(w, "live KPI feed not configured", http.StatusServiceUnavailable)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported by underlying writer", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	ch, cancel, err := s.deps.StreamingPM.Subscribe(s.cfg.StreamBufferEntries)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer cancel()
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ctx, cctx := context.WithCancel(r.Context())
	defer cctx()

	hb := time.NewTicker(s.cfg.StreamHeartbeatInterval)
	defer hb.Stop()

	// Send a greeting comment so the client knows it's wired.
	_, _ = fmt.Fprint(w, ": connected to local live KPI stream\n\n")
	flusher.Flush()

	for {
		select {
		case <-ctx.Done():
			return
		case <-hb.C:
			_, _ = fmt.Fprintf(w, ": heartbeat\n\n")
			flusher.Flush()
		case ev, ok := <-ch:
			if !ok {
				return
			}
			b, err := json.Marshal(ev)
			if err != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "event: kpi\ndata: %s\n\n", b)
			flusher.Flush()
		}
	}
}

// handleStreamPMPage renders the SMO dashboard view that
// auto-connects to /pm/stream over SSE and shows live samples.
func (s *Server) handleStreamPMPage(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "pm_stream.html", "pm-stream", pongo2.Context{
		"available": s.deps.StreamingPM != nil,
	})
}
