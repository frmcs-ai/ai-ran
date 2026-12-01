// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package ni is the Near-RT RIC consumer of E2SM-NI Indications.
// Payloads decode from real E2SM-NI ASN.1 APER (IndicationHeader
// Format 1 + IndicationMessage Format 1) into typed events; the raw
// bytes stay attached for xApps that want the originals.
package ni

import (
	"encoding/binary"
	"sync"
	"time"

	nigen "github.com/mmt/mmt-studio-gnb/codecs/gen/e2sm-ni"
	"github.com/mmt/mmt-studio-gnb/internal/e2sm/countertext"
	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
)

// Event is one decoded E2SM-NI indication.
type Event struct {
	Assoc         sctp.AssocID
	RANFunctionID uint16
	ActionID      uint16

	// Typed content (zero-valued when Decoded is false).
	Decoded       bool
	InterfaceType string    // "s1"|"x2"|"ng"|"xn"|"f1"|"e1"
	Direction     string    // "incoming"|"outgoing"|"both"
	GNBDUID       uint64    // from GlobalGNBDUID when present
	Timestamp     time.Time // header timestamp when present
	Counters      map[string]uint64

	// Raw payloads, always present.
	Header  []byte
	Message []byte
}

type Sink func(Event)

type Consumer struct {
	fnID  uint16
	mu    sync.RWMutex
	sinks []Sink
}

func NewConsumer(srv *e2ap.Server, fnID uint16) *Consumer {
	c := &Consumer{fnID: fnID}
	srv.SetIndicationConsumer(fnID, c)
	return c
}

func (c *Consumer) Subscribe(s Sink) {
	c.mu.Lock()
	c.sinks = append(c.sinks, s)
	c.mu.Unlock()
}

// Decode parses APER header+message into the typed Event fields.
// Exported for tests and for xApps that receive raw payloads by
// other paths. Decoded=false with raw bytes preserved on any parse
// failure — a malformed indication must not be lost.
func Decode(header, message []byte) (Event, bool) {
	e := Event{Header: header, Message: message}

	var h nigen.E2SMNIIndicationHeader
	if err := h.UnmarshalAPER(header); err != nil ||
		h.IndicationHeaderFormat1 == nil {
		return e, false
	}
	f1 := h.IndicationHeaderFormat1
	e.InterfaceType = f1.InterfaceType.String()
	e.Direction = f1.InterfaceDirection.String()
	if f1.InterfaceID.GlobalGNBDUID != nil {
		e.GNBDUID = uint64(f1.InterfaceID.GlobalGNBDUID.GNBDUID)
	}
	if f1.Timestamp != nil && len(*f1.Timestamp) == 8 {
		ms := binary.BigEndian.Uint64(*f1.Timestamp)
		e.Timestamp = time.UnixMilli(int64(ms))
	}

	var m nigen.E2SMNIIndicationMessage
	if err := m.UnmarshalAPER(message); err != nil ||
		m.IndicationMessageFormat1 == nil {
		return e, false
	}
	e.Counters = countertext.Decode(m.IndicationMessageFormat1.InterfaceMessage)
	e.Decoded = true
	return e, true
}

func (c *Consumer) OnIndication(assoc sctp.AssocID, pdu *e2ap.DecodedPDU) {
	parsed, ok := e2ap.ParseIndication(pdu)
	if !ok {
		return
	}
	e, _ := Decode(parsed.Header, parsed.Message)
	e.Assoc = assoc
	e.RANFunctionID = parsed.RANFunctionID
	e.ActionID = parsed.ActionID

	c.mu.RLock()
	sinks := make([]Sink, len(c.sinks))
	copy(sinks, c.sinks)
	c.mu.RUnlock()
	for _, s := range sinks {
		s(e)
	}
}
