// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package rc is the Near-RT RIC consumer of E2SM-RC Indications and
// originator of E2SM-RC Control Requests.
//
// Indications surface RIC-decision-relevant events (UE measurement
// reports, handover triggers, QoS deviations). Control Requests
// instruct the E2 Node to take an action (handover command, QoS
// reconfiguration, traffic steering). Both flow through ric/e2ap
// using a configured RANFunctionID.
package rc

import (
	"sync"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
)

// Trigger is one decoded RC Indication. Header/Message are the raw
// E2SM-RC bytes; the full decode lives in codecs/gen/e2sm-rc and is
// peeled by xApp consumers.
type Trigger struct {
	Assoc         sctp.AssocID
	RANFunctionID uint16
	ActionID      uint16
	Header        []byte
	Message       []byte
}

// Sink is the per-Trigger callback.
type Sink func(Trigger)

// Consumer wraps the e2ap.IndicationConsumer for RC.
type Consumer struct {
	srv   *e2ap.Server
	fnID  uint16
	mu    sync.RWMutex
	sinks []Sink
}

// NewConsumer registers with the E2AP server for the given fn ID.
func NewConsumer(srv *e2ap.Server, fnID uint16) *Consumer {
	c := &Consumer{srv: srv, fnID: fnID}
	srv.SetIndicationConsumer(fnID, c)
	return c
}

func (c *Consumer) Subscribe(s Sink) {
	c.mu.Lock()
	c.sinks = append(c.sinks, s)
	c.mu.Unlock()
}

// OnIndication implements e2ap.IndicationConsumer.
func (c *Consumer) OnIndication(assoc sctp.AssocID, pdu *e2ap.DecodedPDU) {
	parsed, ok := e2ap.ParseIndication(pdu)
	if !ok {
		return
	}
	t := Trigger{
		Assoc:         assoc,
		RANFunctionID: parsed.RANFunctionID,
		ActionID:      parsed.ActionID,
		Header:        parsed.Header,
		Message:       parsed.Message,
	}
	c.mu.RLock()
	sinks := make([]Sink, len(c.sinks))
	copy(sinks, c.sinks)
	c.mu.RUnlock()
	for _, s := range sinks {
		s(t)
	}
}

// Control is a thin convenience over e2ap.Server.Control — builds the
// ControlRequest with the RC fn id and forwards.
func (c *Consumer) Control(assoc sctp.AssocID, header, message []byte, ack bool) (<-chan e2ap.ControlOutcome, error) {
	return c.srv.Control(e2ap.ControlRequest{
		Assoc:         assoc,
		RANFunctionID: c.fnID,
		Header:        header,
		Message:       message,
		AckRequest:    ack,
	})
}
