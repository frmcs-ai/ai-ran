// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package kpm

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e2ap"
)

// IndicationSender is the narrow surface the producer uses to push
// RIC Indication PDUs. e2ap.Manager satisfies it directly.
type IndicationSender interface {
	SendIndication(ind e2ap.Indication) error
}

// Logger — minimal contract.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Producer is the periodic RIC Indication emitter for E2SM-KPM.
// It ticks every `period`, snapshots the bound CounterSource, and
// sends one Indication per active subscription action via the
// configured IndicationSender.
//
// Header + Message use the checked-in codecs/api/asn1/e2sm-kpm schema — Header
// Format 1 (collection start time + sender info) and Message
// Format 1 (per-counter MeasurementInfoItem + MeasurementRecord
// Integer). See asn1.go for the encoders. Encoding failures stop that
// emission; no non-ASN.1 fallback is put on the E2 wire.
type Producer struct {
	src     CounterSource
	handler *Handler
	sender  IndicationSender
	period  time.Duration
	log     Logger

	// SenderName / Type / Vendor are stamped into the Header Format-1 fields.
	senderName string
	senderType string
	vendorName string

	sn      atomic.Uint32 // monotonic Indication SN
	emitted atomic.Uint64

	stopOnce sync.Once
	stop     chan struct{}
}

// SenderIdentity is explicit process identity for every emitted KPM header.
type SenderIdentity struct {
	Name   string
	Type   string
	Vendor string
}

// NewProducer wires a producer. `handler` is the same KPM Handler
// registered with the e2ap.Manager via SetServiceModelHandler so
// the producer iterates over its admitted subscriptions.
func NewProducer(src CounterSource, handler *Handler, sender IndicationSender, period time.Duration, identity SenderIdentity, log Logger) (*Producer, error) {
	if period <= 0 {
		return nil, fmt.Errorf("kpm producer: indication period must be positive")
	}
	if strings.TrimSpace(identity.Name) == "" || strings.TrimSpace(identity.Type) == "" || strings.TrimSpace(identity.Vendor) == "" {
		return nil, fmt.Errorf("kpm producer: sender name, type, and vendor are required")
	}
	if src == nil || handler == nil || sender == nil {
		return nil, fmt.Errorf("kpm producer: counter source, handler, and indication sender are required")
	}
	return &Producer{
		src:        src,
		handler:    handler,
		sender:     sender,
		period:     period,
		log:        log,
		senderName: identity.Name,
		senderType: identity.Type,
		vendorName: identity.Vendor,
		stop:       make(chan struct{}),
	}, nil
}

// Start launches the producer goroutine. Returns immediately;
// teardown via Stop or ctx cancel.
func (p *Producer) Start(ctx context.Context) {
	if p == nil {
		return
	}
	go p.run(ctx)
}

// Stop signals the loop to exit. Idempotent.
func (p *Producer) Stop() {
	p.stopOnce.Do(func() { close(p.stop) })
}

// Emitted returns the cumulative count of Indications sent.
// Useful for tests + /system/audit counters.
func (p *Producer) Emitted() uint64 { return p.emitted.Load() }

func (p *Producer) run(ctx context.Context) {
	t := time.NewTicker(p.period)
	defer t.Stop()
	if p.log != nil {
		p.log.Infof("[kpm.producer] started period=%s", p.period)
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

func (p *Producer) tick(ctx context.Context) {
	snap := p.src.Snapshot()
	if snap == nil {
		return
	}
	subs := p.handler.Subscriptions()
	if len(subs) == 0 {
		return
	}
	// One Indication PDU per counter per (subscription, action).
	// Header is shared (same collection start time + sender);
	// Message Format 1 carries exactly one MeasInfoItem +
	// MeasRecord — see asn1.go for the per-counter pattern.
	header, msgs, err := p.encodePayload(snap)
	if err != nil {
		if p.log != nil {
			p.log.Warnf("[kpm.producer] ASN.1 encode: %v", err)
		}
		return
	}
	for _, sub := range subs {
		for _, a := range sub.Actions {
			for _, m := range msgs {
				ind := e2ap.Indication{
					RequestorID:   sub.RequestorID,
					InstanceID:    sub.InstanceID,
					RANFunctionID: DefaultRANFunctionID,
					ActionID:      a.ActionID,
					IndicationSN:  p.sn.Add(1),
					Type:          0, // 0 = report
					Header:        header,
					Message:       m.Encoded,
				}
				if err := p.sender.SendIndication(ind); err != nil {
					if p.log != nil {
						p.log.Warnf("[kpm.producer] SendIndication: %v", err)
					}
					continue
				}
				p.emitted.Add(1)
			}
		}
	}
}

// encodePayload returns the Header and per-counter Message payloads. It fails
// closed on ASN.1 errors; sending a private JSON shape on E2 would conceal a
// codec/configuration fault and is not supported by the checked-in ASN.1 model.
func (p *Producer) encodePayload(snap map[string]uint64) ([]byte, []NamedMessage, error) {
	at := time.Now().UTC()
	header, err := BuildHeaderASN1(at, p.senderName, p.senderType, p.vendorName)
	if err != nil {
		return nil, nil, err
	}
	msgs, err := BuildMessagesASN1(snap)
	if err != nil {
		return nil, nil, err
	}
	return header, msgs, nil
}
