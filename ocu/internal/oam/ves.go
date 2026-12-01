// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"
)

// VESConfig — outbound VES Event Listener client.
type VESConfig struct {
	Enable      bool          `yaml:"enable"`
	URL         string        `yaml:"url"`          // e.g. "http://ves.smo:8443/eventListener/v7"
	BearerToken string        `yaml:"bearer_token"` // optional
	HTTPTimeout time.Duration `yaml:"http_timeout"`
}

// VESClient buffers VES events and POSTs them to the configured
// collector. Used by FM/PM publishers to forward alarms and counters
// to the SMO without coupling to NETCONF.
type VESClient struct {
	cfg  VESConfig
	log  Logger
	hc   *http.Client
	sent atomic.Uint64
	errs atomic.Uint64
}

func NewVESClient(cfg VESConfig, log Logger) (*VESClient, error) {
	if !cfg.Enable {
		return nil, fmt.Errorf("oam/ves: disabled in config")
	}
	if cfg.URL == "" || cfg.HTTPTimeout <= 0 {
		return nil, fmt.Errorf("oam/ves: URL and positive HTTP timeout are required")
	}
	return &VESClient{
		cfg: cfg,
		log: log,
		hc:  &http.Client{Timeout: cfg.HTTPTimeout},
	}, nil
}

// Post sends one VES event. `event` is marshalled to JSON.
func (v *VESClient) Post(ctx context.Context, event any) error {
	if v == nil || !v.cfg.Enable || v.cfg.URL == "" {
		return fmt.Errorf("oam/ves: client is not configured")
	}
	b, err := json.Marshal(event)
	if err != nil {
		v.errs.Add(1)
		return fmt.Errorf("oam/ves: marshal: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.cfg.URL, bytes.NewReader(b))
	if err != nil {
		v.errs.Add(1)
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if v.cfg.BearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+v.cfg.BearerToken)
	}
	resp, err := v.hc.Do(req)
	if err != nil {
		v.errs.Add(1)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		v.errs.Add(1)
		return fmt.Errorf("oam/ves: status %d", resp.StatusCode)
	}
	v.sent.Add(1)
	return nil
}

// Stats — observability counters.
func (v *VESClient) Stats() (sent, errs uint64) {
	return v.sent.Load(), v.errs.Load()
}
