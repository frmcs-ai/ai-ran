// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package runobs

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

type captureControl struct {
	revision                        uint64
	action, run, gnb, scope, status string
	streams                         []string
}

// Explicit scope is mandatory: an omitted stream must never mean "capture all".
// Query arguments and repeated scalar fields are rejected, not silently selected.
func parseCaptureControl(r *http.Request, action string) (captureControl, error) {
	c := captureControl{action: action}
	if r.URL.RawQuery != "" {
		return c, errors.New("capture control accepts form body arguments only")
	}
	for key, values := range r.PostForm {
		if key != "run_id" && key != "gnb_id" && key != "scope" && key != "stream" && key != "revision" && !(key == "status" && action == "stop") {
			return c, fmt.Errorf("unknown capture control field %q", key)
		}
		if key != "stream" && len(values) != 1 {
			return c, fmt.Errorf("repeated capture control field %q", key)
		}
	}
	c.run, c.gnb, c.scope, c.status = r.PostForm.Get("run_id"), r.PostForm.Get("gnb_id"), r.PostForm.Get("scope"), r.PostForm.Get("status")
	c.streams = r.PostForm["stream"]
	var err error
	c.revision, err = strconv.ParseUint(r.PostForm.Get("revision"), 10, 64)
	if err != nil {
		return c, errors.New("explicit capture revision required (0 for a new run)")
	}
	if !namePattern.MatchString(c.run) || strings.TrimSpace(c.gnb) == "" || c.gnb != strings.TrimSpace(c.gnb) {
		return c, errors.New("explicit run_id and gnb_id required")
	}
	if c.scope != "source" && c.scope != "streams" {
		return c, errors.New("explicit scope must be streams or source")
	}
	if c.scope == "source" && len(c.streams) != 0 {
		return c, errors.New("source-wide control must not contain a stream selection")
	}
	if c.scope == "streams" && len(c.streams) == 0 {
		return c, errors.New("select at least one configured stream")
	}
	if action == "stop" && c.status == "" {
		c.status = "aborted"
	}
	return c, nil
}

func (m *Manager) applyCaptureControl(c captureControl) (CaptureSession, error) {
	if c.action == "start" {
		if c.scope == "source" {
			c.streams = nil
			for _, stream := range m.cfg.Streams {
				c.streams = append(c.streams, stream.Name)
			}
		}
		return m.startStreams(c.run, c.gnb, c.streams, &c.revision)
	}
	if c.scope == "source" {
		return m.stopSelection(c.run, c.gnb, c.status, nil, true, &c.revision)
	}
	if c.status != "aborted" {
		return CaptureSession{}, errors.New("stream stop cannot declare a UE test verdict")
	}
	return m.stopSelection(c.run, c.gnb, c.status, c.streams, false, &c.revision)
}

func (m *Manager) handleControl(w http.ResponseWriter, r *http.Request, action string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	if !m.parseForm(w, r) {
		return
	}
	command, err := parseCaptureControl(r, action)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	if scope := r.Header.Get("X-MMT-Capture-GNB"); scope != "" && scope != command.gnb {
		http.Error(w, "capture scope must match the selected gNB", 403)
		return
	}
	result, err := m.applyCaptureControl(command)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	writeCaptureJSON(w, result)
}

func (m *Manager) workerSession(action, run, gnb, status, scope string, streams []string, revision *uint64) (CaptureSession, error) {
	if revision == nil {
		current := m.Snapshot()
		expected := uint64(0)
		if current != nil && current.EndedAt == nil {
			expected = current.Revision
		}
		revision = &expected
	}
	result, err := m.workerRequest(action, run, gnb, status, scope, streams, revision)
	if err != nil {
		return CaptureSession{}, err
	}
	if result == nil {
		return CaptureSession{}, errors.New("capture worker returned no session")
	}
	return *result, nil
}
