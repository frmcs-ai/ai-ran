// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package oam

import (
	"context"
	"fmt"
	"time"

	slicepkg "github.com/mmt/mmt-studio-gnb/libs/slice"
)

// SlicePublisher runs a periodic VES PM loop that emits one
// measurement event per configured S-NSSAI. Complementary to the
// flat Counter publisher — SMOs that care about per-slice
// utilisation get a clean per-S-NSSAI feed.
type SlicePublisher struct {
	src    SliceSource
	ves    *VESClient
	period time.Duration
	source string
	tag    string
	log    Logger
	stop   chan struct{}
}

// NewSlicePublisher wires the loop from explicit period, source name, and
// event type policy. The VES collector keys events by sourceName.
func NewSlicePublisher(src SliceSource, ves *VESClient, period time.Duration, sourceName, tag string, log Logger) (*SlicePublisher, error) {
	if src == nil || ves == nil || period <= 0 || sourceName == "" || tag == "" {
		return nil, fmt.Errorf("oam slice publisher: source, VES client, positive period, source name, and event type are required")
	}
	return &SlicePublisher{
		src:    src,
		ves:    ves,
		period: period,
		source: sourceName,
		tag:    tag,
		log:    log,
		stop:   make(chan struct{}),
	}, nil
}

// Start launches the loop.
func (p *SlicePublisher) Start(ctx context.Context) {
	if p == nil || p.src == nil || p.ves == nil {
		return
	}
	go p.run(ctx)
}

// Stop signals the loop to exit. Idempotent.
func (p *SlicePublisher) Stop() {
	select {
	case <-p.stop:
	default:
		close(p.stop)
	}
}

func (p *SlicePublisher) run(ctx context.Context) {
	t := time.NewTicker(p.period)
	defer t.Stop()
	if p.log != nil {
		p.log.Infof("[oam.slicepub] started src=%s period=%s", p.source, p.period)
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

func (p *SlicePublisher) tick(ctx context.Context) {
	if p.src == nil {
		return
	}
	snaps := p.src.Snapshot()
	if len(snaps) == 0 {
		return
	}
	for _, sn := range snaps {
		event := buildVESSliceMeasurement(p.source, p.tag, p.period, sn)
		if err := p.ves.Post(ctx, event); err != nil {
			if p.log != nil {
				p.log.Warnf("[oam.slicepub] POST sst=%d: %v", sn.Key.SST, err)
			}
		}
	}
}

// buildVESSliceMeasurement renders one VES Common Event Format
// event per slice with per-slice counts + budget as
// additionalMeasurements. SMO consumers key on (sourceName,
// reportingEntityName) + the "sliceSST" / "sliceSD" labels.
func buildVESSliceMeasurement(source, tag string, period time.Duration, sn slicepkg.Snapshot) map[string]any {
	now := time.Now().UTC()
	measurements := []map[string]any{
		{"name": "UEs", "value": sn.UEs},
		{"name": "UEsMax", "value": sn.Budget.MaxUEs},
		{"name": "Bearers", "value": sn.Bearers},
		{"name": "BearersMax", "value": sn.Budget.MaxBearers},
		{"name": "Flows", "value": sn.Flows},
		{"name": "FlowsMax", "value": sn.Budget.MaxFlows},
		{"name": "PRBsUsed", "value": sn.PRBsUsed},
		{"name": "PRBsMax", "value": sn.Budget.MaxPRBs},
		{"name": "GBRDLKbpsUsed", "value": sn.GBRDLKbpsUsed},
		{"name": "GBRDLKbpsMax", "value": sn.Budget.MaxGBRDLKbps},
		{"name": "GBRULKbpsUsed", "value": sn.GBRULKbpsUsed},
		{"name": "GBRULKbpsMax", "value": sn.Budget.MaxGBRULKbps},
	}
	return map[string]any{
		"event": map[string]any{
			"commonEventHeader": map[string]any{
				"domain":                  "measurement",
				"eventName":               tag,
				"eventId":                 tag + "-" + sn.Key.String() + "-" + now.Format("20060102T150405.000000Z"),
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
				"additionalFields": map[string]any{
					"sliceSST": sn.Key.SST,
					"sliceSD":  sn.Key.SD,
					"sliceKey": sn.Key.String(),
				},
			},
		},
	}
}
