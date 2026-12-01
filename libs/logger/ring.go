// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package logger

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

type Entry struct {
	MessageContext *MessageContext `json:"message_context,omitempty"`
	Sequence       uint64          `json:"sequence"`
	At             time.Time       `json:"at"`
	Service        string          `json:"service"`
	Level          string          `json:"level"`
	Layer          string          `json:"layer"`
	Module         string          `json:"module"`
	RunID          string          `json:"run_id,omitempty"`
	GNBID          string          `json:"gnb_id,omitempty"`
	CellID         string          `json:"cell_id,omitempty"`
	UEID           string          `json:"ue_id,omitempty"`
	RNTI           string          `json:"rnti,omitempty"`
	CUUEF1APID     string          `json:"cu_ue_f1ap_id,omitempty"`
	DUUEF1APID     string          `json:"du_ue_f1ap_id,omitempty"`
	RANUENGAPID    string          `json:"ran_ue_ngap_id,omitempty"`
	PDUSessionID   string          `json:"pdu_session_id,omitempty"`
	SRBID          string          `json:"srb_id,omitempty"`
	DRBID          string          `json:"drb_id,omitempty"`
	CorrelationID  string          `json:"correlation_id,omitempty"`
	Event          string          `json:"event,omitempty"`
	Interface      string          `json:"interface,omitempty"`
	State          string          `json:"state,omitempty"`
	Transport      string          `json:"transport,omitempty"`
	Procedure      string          `json:"procedure,omitempty"`
	LocalEndpoint  string          `json:"local_endpoint,omitempty"`
	RemoteEndpoint string          `json:"remote_endpoint,omitempty"`
	AssociationID  string          `json:"association_id,omitempty"`
	PeerNode       string          `json:"peer_node,omitempty"`
	PPID           string          `json:"ppid,omitempty"`
	Streams        string          `json:"streams,omitempty"`
	// SFN and Slot are the emitting NF's radio time when it has one: the
	// DU stamps the MAC's current SFN/slot (the latest SLOT.indication it
	// processed) on every record; CU records carry none.
	SFN     string `json:"sfn,omitempty"`
	Slot    string `json:"slot,omitempty"`
	Message string `json:"message"`
}

// Ring is a fixed-capacity circular buffer: buf holds at most cap entries,
// head indexes the oldest one and count how many are live, so appending an
// entry when the ring is full overwrites the oldest in O(1). (An earlier
// version shifted the whole slice on every overwrite; at 65536 entries that
// moved tens of megabytes per record and stalled the DU's L2 worker inside
// the C-to-Go log callback.)
type Ring struct {
	mu         sync.Mutex
	buf        []Entry
	head       int
	count      int
	cap        int
	next       uint64
	overwrites uint64
	// radioClock, when set, supplies the NF's current SFN/slot for records
	// that do not carry one themselves (see SetRadioClock).
	radioClock func() (sfn, slot string, ok bool)
}

// SetRadioClock installs the NF's radio-time source: every record appended
// without explicit sfn/slot attributes is stamped with what it returns while
// ok is true (the MAC knows time as SFN/slot; a CU has no such clock and
// leaves it unset).
func (r *Ring) SetRadioClock(clock func() (sfn, slot string, ok bool)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.radioClock = clock
}

// RingStats makes bounded-history loss visible to PM/SMO. Overwrites counts
// records evicted because the configured ring was full; clearing the visible
// history does not erase this process-lifetime counter.
type RingStats struct {
	Capacity   int
	Entries    int
	Overwrites uint64
}

func NewRing(capacity int) (*Ring, error) {
	if capacity <= 0 {
		return nil, fmt.Errorf("logger: ring capacity must be greater than zero")
	}
	return &Ring{cap: capacity}, nil
}

func (r *Ring) append(entry Entry) {
	entry.MessageContext = entry.MessageContext.Clone()
	r.mu.Lock()
	r.next++
	entry.Sequence = r.next
	if r.buf == nil {
		r.buf = make([]Entry, r.cap)
	}
	if r.count == r.cap {
		r.overwrites++
		r.buf[r.head] = entry
		r.head = (r.head + 1) % r.cap
	} else {
		r.buf[(r.head+r.count)%r.cap] = entry
		r.count++
	}
	r.mu.Unlock()
}

// at returns the i-th live entry, oldest first (0 <= i < count). Lock held.
func (r *Ring) at(i int) *Entry { return &r.buf[(r.head+i)%r.cap] }

// Stats returns an atomic snapshot of ring capacity, occupancy, and evictions.
func (r *Ring) Stats() RingStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return RingStats{Capacity: r.cap, Entries: r.count, Overwrites: r.overwrites}
}

// Tail returns the newest matching entries first.
func (r *Ring) Tail(limit int, since time.Time) []Entry {
	r.mu.Lock()
	defer r.mu.Unlock()
	if limit <= 0 || limit > r.count {
		limit = r.count
	}
	out := make([]Entry, 0, limit)
	for i := r.count - 1; i >= 0 && len(out) < limit; i-- {
		entry := *r.at(i)
		if !since.IsZero() && entry.At.Before(since) {
			break
		}
		entry.MessageContext = entry.MessageContext.Clone()
		out = append(out, entry)
	}
	return out
}

func (r *Ring) Clear() {
	r.mu.Lock()
	r.head, r.count = 0, 0
	r.mu.Unlock()
}

// Watermark/ ClearThrough preserve records arriving after an operator's preview.
// Sequence and overwrite counters remain process-lifetime monotonic counters.
func (r *Ring) Watermark() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.next
}

func (r *Ring) ClearThrough(sequence uint64) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	dropped := 0
	for r.count > 0 && r.at(0).Sequence <= sequence {
		r.head = (r.head + 1) % r.cap
		r.count--
		dropped++
	}
	return dropped
}

func (r *Ring) Handler() slog.Handler { return &ringHandler{ring: r} }

type ringHandler struct {
	ring  *Ring
	attrs []slog.Attr
}

func (h *ringHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *ringHandler) Handle(_ context.Context, rec slog.Record) error {
	level := strings.ToUpper(rec.Level.String())
	if i := strings.IndexAny(level, "+-"); i > 0 {
		level = level[:i]
	}
	entry := Entry{}
	apply := func(attr slog.Attr) {
		value := attr.Value.String()
		switch attr.Key {
		case AttrMessageContext:
			if detail, ok := attr.Value.Any().(MessageContext); ok {
				entry.MessageContext = &detail
			}
		case "service":
			entry.Service = value
		case "module":
			entry.Module = value
		case AttrLayer:
			entry.Layer = value
		case AttrRunID:
			entry.RunID = value
		case AttrGNBID:
			entry.GNBID = value
		case AttrCellID:
			entry.CellID = value
		case AttrUEID:
			entry.UEID = value
		case AttrRNTI:
			entry.RNTI = value
		case AttrCUUEF1APID:
			entry.CUUEF1APID = value
		case AttrDUUEF1APID:
			entry.DUUEF1APID = value
		case AttrRANUENGAPID:
			entry.RANUENGAPID = value
		case AttrPDUSessionID:
			entry.PDUSessionID = value
		case AttrSRBID:
			entry.SRBID = value
		case AttrDRBID:
			entry.DRBID = value
		case AttrCorrelationID:
			entry.CorrelationID = value
		case AttrEvent:
			entry.Event = value
		case AttrInterface:
			entry.Interface = value
		case AttrState:
			entry.State = value
		case AttrTransport:
			entry.Transport = value
		case AttrProcedure:
			entry.Procedure = value
		case AttrLocalEndpoint:
			entry.LocalEndpoint = value
		case AttrRemoteEndpoint:
			entry.RemoteEndpoint = value
		case AttrAssociationID:
			entry.AssociationID = value
		case AttrPeerNode:
			entry.PeerNode = value
		case AttrPPID:
			entry.PPID = value
		case AttrStreams:
			entry.Streams = value
		case AttrSFN:
			entry.SFN = value
		case AttrSlot:
			entry.Slot = value
		}
	}
	for _, attr := range h.attrs {
		apply(attr)
	}
	rec.Attrs(func(attr slog.Attr) bool {
		apply(attr)
		return true
	})
	at := rec.Time
	if at.IsZero() {
		at = time.Now()
	}
	entry.At = at.UTC()
	entry.Level = level
	entry.Message = rec.Message
	if entry.SFN == "" && entry.Slot == "" {
		h.ring.mu.Lock()
		clock := h.ring.radioClock
		h.ring.mu.Unlock()
		if clock != nil {
			if sfn, slot, ok := clock(); ok {
				entry.SFN, entry.Slot = sfn, slot
			}
		}
	}
	h.ring.append(entry)
	return nil
}

func (h *ringHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	cp := append([]slog.Attr(nil), h.attrs...)
	cp = append(cp, attrs...)
	return &ringHandler{ring: h.ring, attrs: cp}
}

func (h *ringHandler) WithGroup(string) slog.Handler {
	return &ringHandler{ring: h.ring, attrs: append([]slog.Attr(nil), h.attrs...)}
}
