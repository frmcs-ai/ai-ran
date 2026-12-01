// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"fmt"
	"time"
)

// CounterSource is the read side of whatever runtime feed the
// publisher scrapes. up.Counters on the CU-UP and an RRC shadow on
// the CU-CP both implement it.
type CounterSource interface {
	Snapshot() map[string]uint64
}

// Publisher runs a periodic VES PM publish loop. Every `period` it
// snapshots the bound CounterSource and POSTs one VES domain event
// of type "measurement" to the configured collector.
//
// Used by the CU-CP and CU-UP main binaries so PM data reaches the
// SMO collector without depending on NETCONF subscriptions.
type Publisher struct {
	src    CounterSource
	ves    *VESClient
	period time.Duration
	log    Logger
	source string // VES sourceName (e.g. "ocu1" / "ocu1-up")
	tag    string // VES eventType ("measurementType")
	stop   chan struct{}
}

// NewPublisher wires the loop from explicit period, source name, and event
// type policy. The VES collector keys events by sourceName.
func NewPublisher(src CounterSource, ves *VESClient, period time.Duration, sourceName, tag string, log Logger) (*Publisher, error) {
	if src == nil || ves == nil || period <= 0 || sourceName == "" || tag == "" {
		return nil, fmt.Errorf("oam publisher: source, VES client, positive period, source name, and event type are required")
	}
	return &Publisher{
		src:    src,
		ves:    ves,
		period: period,
		log:    log,
		source: sourceName,
		tag:    tag,
		stop:   make(chan struct{}),
	}, nil
}

// Start launches the loop in a goroutine.
func (p *Publisher) Start(ctx context.Context) {
	if p == nil || p.src == nil || p.ves == nil {
		return
	}
	go p.run(ctx)
}

// Stop signals the loop to exit. Idempotent.
func (p *Publisher) Stop() {
	select {
	case <-p.stop:
		// already closed
	default:
		close(p.stop)
	}
}

func (p *Publisher) run(ctx context.Context) {
	t := time.NewTicker(p.period)
	defer t.Stop()
	if p.log != nil {
		p.log.Infof("[oam.publisher] started src=%s period=%s", p.source, p.period)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.stop:
			return
		case <-t.C:
			p.tick(ctx)
		}
	}
}

func (p *Publisher) tick(ctx context.Context) {
	snap := p.src.Snapshot()
	if snap == nil {
		return
	}
	event := buildVESMeasurement(p.source, p.tag, p.period, snap)
	if err := p.ves.Post(ctx, event); err != nil {
		if p.log != nil {
			p.log.Warnf("[oam.publisher] POST: %v", err)
		}
	}
}

// buildVESMeasurement renders a VES Common Event Format event
// (domain=measurement, version 7) carrying the counter snapshot as
// additionalMeasurements. Matches the shape the SMO's VES collector
// already accepts.
func buildVESMeasurement(source, tag string, period time.Duration, snap map[string]uint64) map[string]any {
	now := time.Now().UTC()
	measurements := make([]map[string]any, 0, len(snap))
	for k, v := range snap {
		measurements = append(measurements, map[string]any{
			"name":  k,
			"value": v,
		})
	}
	return map[string]any{
		"event": map[string]any{
			"commonEventHeader": map[string]any{
				"domain":                  "measurement",
				"eventName":               tag,
				"eventId":                 tag + "-" + now.Format("20060102T150405.000000Z"),
				"sourceName":              source,
				"reportingEntityName":     source,
				"priority":                "Normal",
				"vesEventListenerVersion": "7.2.1",
				"startEpochMicrosec":      uint64(now.UnixMicro()),
				"lastEpochMicrosec":       uint64(now.UnixMicro()),
				"version":                 "4.1",
			},
			"measurementFields": map[string]any{
				"measurementFieldsVersion": "4.0",
				"measurementInterval":      period.Seconds(),
				"additionalMeasurements":   measurements,
			},
		},
	}
}
