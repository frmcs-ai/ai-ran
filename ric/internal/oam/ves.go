// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// VESConfig — outbound VES Event Listener client.
type VESConfig struct {
	Enable          bool          `yaml:"enable"`
	URL             string        `yaml:"url"` // e.g. "http://ves.smo:8443/eventListener/v7"
	BearerTokenFile string        `yaml:"bearer_token_file"`
	RequestTimeout  time.Duration `yaml:"request_timeout"`
}

// Validate treats VES transport values as local policy. The local authority is
// specs/oran/wg3/ric/O-RAN.WG3.O1-Interface-for-Near-RT-RIC-R003-v01.00;
// endpoint, retry, and resource bounds are deployment choices, not defaults.
func (c VESConfig) Validate() error {
	if !c.Enable {
		return nil
	}
	if c.URL == "" || c.BearerTokenFile == "" {
		return fmt.Errorf("oam/ves: url and bearer_token_file required when enabled")
	}
	if c.RequestTimeout <= 0 {
		return fmt.Errorf("oam/ves: request_timeout must be > 0")
	}
	return nil
}

// VESClient POSTs events to the configured collector. Used by FM/PM publishers
// to forward alarms and counters
// to the SMO without coupling to NETCONF.
type VESClient struct {
	cfg   VESConfig
	log   Logger
	hc    *http.Client
	token string
	sent  atomic.Uint64
	errs  atomic.Uint64
}

func NewVESClient(cfg VESConfig, log Logger) (*VESClient, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	rawToken, err := os.ReadFile(cfg.BearerTokenFile)
	if err != nil {
		return nil, fmt.Errorf("oam/ves: read bearer_token_file: %w", err)
	}
	token := strings.TrimSpace(string(rawToken))
	if token == "" {
		return nil, fmt.Errorf("oam/ves: bearer_token_file is empty")
	}
	return &VESClient{
		cfg:   cfg,
		log:   log,
		token: token,
		hc:    &http.Client{Timeout: cfg.RequestTimeout},
	}, nil
}

// Post sends one VES event. `event` is marshalled to JSON.
func (v *VESClient) Post(ctx context.Context, event any) error {
	if !v.cfg.Enable || v.cfg.URL == "" {
		return nil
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
	req.Header.Set("Authorization", "Bearer "+v.token)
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
