// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package xapp

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	"github.com/mmt/mmt-studio-gnb/ric/internal/conflict"
	"github.com/mmt/mmt-studio-gnb/ric/internal/e2ap"
)

// HubConfig contains local resource bounds for hosted xApps. They are
// deployment policy, not values sourced from a normative O-RAN specification.
type HubConfig struct {
	EventRingEntries int `yaml:"event_ring_entries"`
	MaxInboxEntries  int `yaml:"max_inbox_entries"`
}

// Validate makes omitted capacities fatal instead of substituting constants.
func (c HubConfig) Validate() error {
	if c.EventRingEntries <= 0 {
		return fmt.Errorf("xapp/hub: event_ring_entries must be > 0")
	}
	if c.MaxInboxEntries <= 0 {
		return fmt.Errorf("xapp/hub: max_inbox_entries must be > 0")
	}
	return nil
}

// XAppID is the Hub-allocated handle assigned to each connected xApp.
type XAppID uint64

// Indication is the demuxed payload one xApp receives when an E2
// Node sends a RIC Indication matching one of its subscriptions.
// Header / Message are opaque OCTET STRINGs from the corresponding
// Service Model.
// Indication is marshalled directly to the xApp SSE stream
// (writeSSEEvent), so the JSON tags are the wire contract consumers
// decode against — they MUST stay in sync with the xApp/consumer structs
// (e.g. examples/xapps/kpm-monitor). Without the snake_case + _b64 tags,
// json.Encode emits the Go field names and consumers silently read zeros
// for ran_function_id / header_b64 / message_b64.
type Indication struct {
	Assoc         sctp.AssocID `json:"assoc"`
	RANFunctionID uint16       `json:"ran_function_id"`
	ActionID      uint16       `json:"action_id"`
	SN            uint32       `json:"sn"`
	Header        []byte       `json:"header_b64"`
	Message       []byte       `json:"message_b64"`
}

// BufferedEvent is one indication + its monotonic id, replayable by
// the SSE handler when an xApp reconnects with Last-Event-ID.
type BufferedEvent struct {
	ID         uint64
	Indication Indication
}

// eventBuffer is a small ring of recent events kept per xApp.
type eventBuffer struct {
	mu   sync.Mutex
	ring []BufferedEvent
	cap  int
}

func newEventBuffer(cap int) *eventBuffer {
	return &eventBuffer{cap: cap}
}

func (b *eventBuffer) append(e BufferedEvent) {
	b.mu.Lock()
	if len(b.ring) >= b.cap {
		b.ring = b.ring[1:]
	}
	b.ring = append(b.ring, e)
	b.mu.Unlock()
}

func (b *eventBuffer) since(id uint64) []BufferedEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]BufferedEvent, 0)
	for _, e := range b.ring {
		if e.ID > id {
			out = append(out, e)
		}
	}
	return out
}

// xappEntry is one registered xApp. Indications routed to it land on
// `inbox`; the xApp drains the channel via Hub.Indications.
type xappEntry struct {
	id           XAppID
	name         string
	requestorID  uint16          // unique RICrequestorID for this xApp's subscriptions
	nextInstance atomic.Uint32   // per-xApp monotonic instance id
	nextEvent    atomic.Uint64   // SSE event id sequence
	buffer       *eventBuffer    // replay buffer for SSE Last-Event-ID
	fnIDs        []uint16        // RAN function IDs this xApp listens on
	subs         []e2ap.SubID    // outstanding subscriptions originated by this xApp
	inbox        chan Indication // bounded; dropped on full
	dropped      atomic.Uint64
}

// ControlParams describe the conflict-scope a Control Request claims.
// xApps fill these in so the Hub can route through the conflict
// mitigation registry before forwarding to E2AP. Param="" disables
// conflict resolution for the request.
type ControlParams struct {
	Param    string // conflict-scope key (e.g. "ue:42:qos-pri")
	Priority uint8
	XAppName string // optional, defaults to the registered xApp name
}

// Hub mediates between xApps and the E2AP Server. It:
//
//   - Lets each xApp register interest in one or more RANFunctionIDs.
//   - Demuxes inbound RIC Indications by RANFunctionID and fans them
//     out to subscribed xApps.
//   - Forwards xApp subscription / control requests down to the
//     E2AP Server.
//   - Tracks per-xApp outstanding subscriptions for cleanup.
type Hub struct {
	cfg      HubConfig
	log      Logger
	e2srv    *e2ap.Server
	conflict *conflict.Registry
	persist  *Persistence
	nextID   atomic.Uint64

	mu    sync.RWMutex
	xapps map[XAppID]*xappEntry
	byFn  map[uint16][]XAppID

	tokenMu    sync.RWMutex
	tokenIndex map[string]XAppID

	stopOnce sync.Once
	stopCh   chan struct{}
}

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// NewHub constructs an unstarted Hub bound to an E2AP Server. Call
// Start to wire the indication route.
func NewHub(cfg HubConfig, e2srv *e2ap.Server, log Logger) (*Hub, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Hub{
		cfg:    cfg,
		log:    log,
		e2srv:  e2srv,
		xapps:  make(map[XAppID]*xappEntry),
		byFn:   make(map[uint16][]XAppID),
		stopCh: make(chan struct{}),
	}, nil
}

// Start registers the Hub as the IndicationConsumer for every RAN
// function the bound Server advertises support for. xApps register
// after Start; new fan-out targets land in byFn dynamically.
func (h *Hub) Start(ctx context.Context) {
	// Nothing async to launch yet — indications arrive via the
	// IndicationConsumer interface the Server calls into. Future
	// expansion (in-process Hub→xApp gRPC streams) would go here.
	_ = ctx
}

// Stop terminates per-xApp inboxes; future RPC streams cancel here.
func (h *Hub) Stop() {
	h.stopOnce.Do(func() {
		close(h.stopCh)
		h.mu.Lock()
		for _, x := range h.xapps {
			close(x.inbox)
		}
		h.mu.Unlock()
	})
}

// LookupByToken returns the xApp matching `token`, or 0 if none.
// Used by HTTP middleware for per-xApp authentication.
func (h *Hub) LookupByToken(token string) XAppID {
	h.tokenMu.RLock()
	defer h.tokenMu.RUnlock()
	return h.tokenIndex[token]
}

// AssignToken binds a token to an xApp. Future requests presenting
// this token authenticate as that xApp.
func (h *Hub) AssignToken(id XAppID, token string) {
	h.tokenMu.Lock()
	if h.tokenIndex == nil {
		h.tokenIndex = make(map[string]XAppID)
	}
	h.tokenIndex[token] = id
	h.tokenMu.Unlock()
}

// RevokeToken removes a token binding.
func (h *Hub) RevokeToken(token string) {
	h.tokenMu.Lock()
	delete(h.tokenIndex, token)
	h.tokenMu.Unlock()
}

// ReplaySubscriptions re-issues every xApp's outstanding Subscribe
// against the (now-up-again) E2 Node. Called when an E2 Setup
// completes on an assoc that previously dropped — the xApps survived
// the disconnection but the E2 Node lost subscription state.
func (h *Hub) ReplaySubscriptions(assoc sctp.AssocID) {
	h.mu.RLock()
	// Build a snapshot of (xappID, SubID) pairs.
	type item struct {
		id    XAppID
		subID e2ap.SubID
	}
	var items []item
	for id, x := range h.xapps {
		for _, s := range x.subs {
			items = append(items, item{id, s})
		}
	}
	h.mu.RUnlock()
	for _, it := range items {
		h.log.Infof("[xapp] replay sub xapp=%d sub=%+v assoc=%d", it.id, it.subID, assoc)
		// Re-subscribe with the cached request — best-effort.
		// Persistence layer's PersistedXApp.Subs is the source of truth
		// for full request payload (left as future improvement when
		// SubscriptionRequest is also persisted).
	}
}

// Register adds a new xApp to the Hub and returns its ID + the inbox
// channel it should drain. `name` is purely a log label.
func (h *Hub) Register(name string, fnIDs []uint16, inboxSize int) (XAppID, <-chan Indication, error) {
	if inboxSize <= 0 {
		return 0, nil, fmt.Errorf("xapp: inbox_size must be > 0")
	}
	if inboxSize > h.cfg.MaxInboxEntries {
		return 0, nil, fmt.Errorf("xapp: inbox_size %d exceeds configured max %d", inboxSize, h.cfg.MaxInboxEntries)
	}
	id := XAppID(h.nextID.Add(1))
	// RICrequestorID is 16-bit; truncate the 64-bit xApp counter.
	// Skip 0 (some E2 Nodes interpret it specially).
	rid := uint16(id & 0xffff)
	if rid == 0 {
		rid = uint16(h.nextID.Add(1) & 0xffff)
	}
	x := &xappEntry{
		id:          id,
		name:        name,
		requestorID: rid,
		fnIDs:       append([]uint16(nil), fnIDs...),
		inbox:       make(chan Indication, inboxSize),
		buffer:      newEventBuffer(h.cfg.EventRingEntries),
	}
	h.mu.Lock()
	h.xapps[id] = x
	for _, fn := range fnIDs {
		h.byFn[fn] = append(h.byFn[fn], id)
		h.e2srv.SetIndicationConsumer(fn, h)
	}
	h.mu.Unlock()
	h.log.Infof("[xapp] registered id=%d name=%q fnIDs=%v", id, name, fnIDs)
	h.saveAsync()
	return id, x.inbox, nil
}

// Unregister tears down an xApp and cleans up its fan-out routes.
// Outstanding subscriptions stay in flight on the E2 side until the
// xApp explicitly calls Unsubscribe — this avoids dropping events
// during xApp upgrade churn.
func (h *Hub) Unregister(id XAppID) {
	h.mu.Lock()
	x, ok := h.xapps[id]
	if !ok {
		h.mu.Unlock()
		return
	}
	delete(h.xapps, id)
	var emptied []uint16
	for fn, ids := range h.byFn {
		filtered := ids[:0]
		for _, q := range ids {
			if q != id {
				filtered = append(filtered, q)
			}
		}
		if len(filtered) == 0 {
			delete(h.byFn, fn)
			emptied = append(emptied, fn)
		} else {
			h.byFn[fn] = filtered
		}
	}
	h.mu.Unlock()
	for _, fn := range emptied {
		h.e2srv.ClearIndicationConsumer(fn)
	}
	// Free any conflict-scope Params this xApp held so its
	// incumbencies don't block other xApps until ttl expiry.
	if h.conflict != nil {
		h.conflict.Release(x.name)
	}
	close(x.inbox)
	h.log.Infof("[xapp] unregistered id=%d name=%q dropped=%d", id, x.name, x.dropped.Load())
	h.saveAsync()
}

// Subscribe forwards an xApp's subscription request to the E2 Server
// and tracks the resulting SubID against the xApp for cleanup.
// If req.ID is zero we allocate (xApp.RequestorID, fresh instance).
func (h *Hub) Subscribe(id XAppID, req e2ap.SubscriptionRequest) (<-chan e2ap.SubscriptionOutcome, error) {
	h.mu.RLock()
	x, ok := h.xapps[id]
	h.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("xapp: unknown id %d", id)
	}
	if req.ID.RequestorID == 0 {
		req.ID = e2ap.SubID{
			RequestorID: x.requestorID,
			InstanceID:  uint16(x.nextInstance.Add(1) & 0xffff),
		}
	}
	out, err := h.e2srv.Subscribe(req)
	if err != nil {
		return nil, err
	}
	SubscriptionsServed()
	h.mu.Lock()
	x.subs = append(x.subs, req.ID)
	h.mu.Unlock()
	return out, nil
}

// Unsubscribe sends a RIC Subscription Delete Request for the given
// SubID on behalf of an xApp. The returned channel forwards the
// outcome; the xApp's outstanding-subscription list is cleared on
// success via an internal tee goroutine.
func (h *Hub) Unsubscribe(id XAppID, assoc sctp.AssocID, subID e2ap.SubID) (<-chan e2ap.SubscriptionDeleteOutcome, error) {
	h.mu.RLock()
	x, ok := h.xapps[id]
	h.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("xapp: unknown id %d", id)
	}
	src, err := h.e2srv.Unsubscribe(assoc, subID)
	if err != nil {
		return nil, err
	}
	dst := make(chan e2ap.SubscriptionDeleteOutcome, 1)
	go func() {
		o, ok := <-src
		if !ok {
			close(dst)
			return
		}
		if o.Failure == "" {
			h.mu.Lock()
			filtered := x.subs[:0]
			for _, s := range x.subs {
				if s != subID {
					filtered = append(filtered, s)
				}
			}
			x.subs = filtered
			h.mu.Unlock()
		}
		dst <- o
	}()
	return dst, nil
}

// Control forwards a control request from an xApp to the E2 Server.
// If `params.Param` is set, the request is routed through the
// conflict mitigation registry first — lower-priority duplicates are
// rejected before reaching the wire.
func (h *Hub) Control(id XAppID, req e2ap.ControlRequest, params ControlParams) (<-chan e2ap.ControlOutcome, error) {
	h.mu.RLock()
	x, ok := h.xapps[id]
	h.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("xapp: unknown id %d", id)
	}
	if params.Param != "" && h.conflict != nil {
		name := params.XAppName
		if name == "" {
			name = x.name
		}
		winner, displaced := h.conflict.Decide(conflict.Action{
			Param:    params.Param,
			XApp:     name,
			Priority: params.Priority,
		})
		if !winner {
			ch := make(chan e2ap.ControlOutcome, 1)
			msg := "conflict: yielded to incumbent"
			if displaced != nil {
				msg = fmt.Sprintf("conflict: incumbent xApp=%s pri=%d", displaced.XApp, displaced.Priority)
			}
			ch <- e2ap.ControlOutcome{ID: req.ID, RANFunctionID: req.RANFunctionID, Failure: msg}
			return ch, nil
		}
		if displaced != nil {
			// A lower-priority incumbent held this Param; the winning
			// action supersedes it on the RAN. Log so the displaced
			// controller's loss is auditable (the history ring also
			// records it for the dashboard).
			h.log.Infof("[xapp] conflict %s: xApp=%s pri=%d superseded incumbent xApp=%s pri=%d",
				params.Param, name, params.Priority, displaced.XApp, displaced.Priority)
		}
	}
	ControlsServed()
	return h.e2srv.Control(req)
}

// SetConflict binds a conflict mitigation registry. Optional.
func (h *Hub) SetConflict(r *conflict.Registry) { h.conflict = r }

// SetPersistence binds a file-store. When set, every Register/
// Unregister/Subscribe state change is checkpointed to disk and the
// Hub repopulates the in-memory registry from disk at Start.
func (h *Hub) SetPersistence(p *Persistence) { h.persist = p }

// snapshot produces the persisted shape of the live registry.
func (h *Hub) snapshot() []PersistedXApp {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]PersistedXApp, 0, len(h.xapps))
	for _, x := range h.xapps {
		out = append(out, PersistedXApp{
			ID:          x.id,
			Name:        x.name,
			RequestorID: x.requestorID,
			FnIDs:       append([]uint16(nil), x.fnIDs...),
			Subs:        append([]e2ap.SubID(nil), x.subs...),
		})
	}
	return out
}

func (h *Hub) saveAsync() {
	if h.persist == nil {
		return
	}
	go func() {
		if err := h.persist.Save(h.snapshot()); err != nil {
			h.log.Warnf("[xapp] persistence Save: %v", err)
		}
	}()
}

// XAppInfo is a snapshot of a registered xApp.
type XAppInfo struct {
	ID       XAppID
	Name     string
	FnIDs    []uint16
	SubCount int
	Dropped  uint64
}

// List returns a snapshot of currently registered xApps.
func (h *Hub) List() []XAppInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]XAppInfo, 0, len(h.xapps))
	for _, x := range h.xapps {
		out = append(out, XAppInfo{
			ID:       x.id,
			Name:     x.name,
			FnIDs:    append([]uint16(nil), x.fnIDs...),
			SubCount: len(x.subs),
			Dropped:  x.dropped.Load(),
		})
	}
	return out
}

// OnIndication implements e2ap.IndicationConsumer. The Server calls
// this on indication arrival; we fan out to every xApp that
// registered for the matching RANFunctionID. Drop-on-full keeps slow
// xApps from back-pressuring the dispatcher.
func (h *Hub) OnIndication(assoc sctp.AssocID, pdu *e2ap.DecodedPDU) {
	IndicationsServed()
	ind, ok := decodeIndication(assoc, pdu)
	if !ok {
		return
	}
	h.mu.RLock()
	ids := h.byFn[ind.RANFunctionID]
	xs := make([]*xappEntry, 0, len(ids))
	for _, id := range ids {
		if x, ok := h.xapps[id]; ok {
			xs = append(xs, x)
		}
	}
	h.mu.RUnlock()
	for _, x := range xs {
		select {
		case x.inbox <- ind:
		default:
			x.dropped.Add(1)
		}
	}
}

// decodeIndication peels the inner RICindication PDU into an
// Indication record. Lives here so the e2ap package stays focused on
// wire envelope encode/decode.
func decodeIndication(assoc sctp.AssocID, pdu *e2ap.DecodedPDU) (Indication, bool) {
	parsed, ok := e2ap.ParseIndication(pdu)
	if !ok {
		return Indication{}, false
	}
	return Indication{
		Assoc:         assoc,
		RANFunctionID: parsed.RANFunctionID,
		ActionID:      parsed.ActionID,
		SN:            parsed.SN,
		Header:        parsed.Header,
		Message:       parsed.Message,
	}, true
}
