// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package e3

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	e3ap "github.com/mmt/mmt-studio-gnb/codecs/gen/e3ap"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e3/accel"
)

// Logger is the minimal logger contract reused across packages.
type Logger interface {
	Infof(format string, args ...any)
	Warnf(format string, args ...any)
	Errorf(format string, args ...any)
}

// Config is local deployment policy for the pre-standard E3 agent. The
// checked-in corpus contains the vendored wire schema and an interoperability
// index, but no normative E3 specification; none of these values is therefore
// inferred as a standards default.
type Config struct {
	Enable        bool   `yaml:"enable"`
	SetupAddr     string `yaml:"setup_addr"`     // E3AP setup channel
	InboundAddr   string `yaml:"inbound_addr"`   // dApp→RAN control/subscription
	OutboundAddr  string `yaml:"outbound_addr"`  // RAN→dApp indication broadcast
	RANIdentifier string `yaml:"ran_identifier"` // advertised in SetupResponse

	// DefaultPeriodicityMs applies when a subscription omits its
	// periodicity (E3AP makes it OPTIONAL).
	DefaultPeriodicityMs int `yaml:"default_periodicity_ms"`

	// LakeULTBRingBytes is local retention policy for FAPI UL-TB bytes used by
	// telemetry and the CPU capture provider.
	LakeULTBRingBytes int `yaml:"lake_ul_tb_ring_bytes"`

	// RawPDUBufferBytes bounds one unframed inbound E3 PDU read. It must leave
	// room for the largest local E3AP ASN.1 payload plus enclosing fields.
	RawPDUBufferBytes int `yaml:"raw_pdu_buffer_bytes"`

	// Acceleration configures the AERIAL-SM capture source without environment
	// fallbacks or provider-specific compiled-in deployment values.
	Acceleration accel.Config `yaml:"acceleration"`

	// BroadcastWriteTimeout bounds one peer write before the agent drops that
	// peer. This is local back-pressure policy, not an E3 specification value.
	BroadcastWriteTimeout time.Duration `yaml:"broadcast_write_timeout"`
}

// TelemetryProducer builds one SM-encoded indication payload
// (E3-IndicationMessage.protocolData). ok=false skips the tick.
type TelemetryProducer interface {
	ProduceIndication(telemetryIDs []int64) (payload []byte, ok bool)
}

// HelloProducer is optionally implemented by producers that want a
// one-shot indication sent right after a subscription is accepted
// (e.g. the AERIAL-SM capture descriptor).
type HelloProducer interface {
	HelloIndication() (payload []byte, ok bool)
}

// ControlSink applies one SM-encoded control action
// (E3-DAppControlAction.actionData) to live DU state.
type ControlSink interface {
	HandleControl(controlID int64, actionData []byte) error
}

// RanFunction is one registered E3 RAN function: identity, the
// telemetry/control ID menu advertised at setup, and the SM endpoints.
type RanFunction struct {
	ID           int64
	TelemetryIDs []int64
	ControlIDs   []int64
	Definition   []byte // SM-encoded ranFunctionData
	Producer     TelemetryProducer
	Control      ControlSink
}

// Agent is the O-DU-side E3 endpoint: three listeners, the dApp
// registry, the subscription table, and the indication broadcaster.
// Mirrors the hub pattern of ric/internal/xapp and smo/internal/rapp.
type Agent struct {
	cfg Config
	log Logger

	mu        sync.Mutex
	functions map[int64]*RanFunction
	dapps     map[int64]string // dAppID → name
	subs      map[int64]*subscription
	peers     map[net.Conn]struct{} // outbound broadcast sockets
	conns     map[net.Conn]struct{} // every accepted conn, for teardown
	nextDApp  int64
	nextSub   int64
	nextMsg   int64

	setupLn, inboundLn, outboundLn net.Listener
	ctx                            context.Context
	cancel                         context.CancelFunc
	wg                             sync.WaitGroup
}

type subscription struct {
	id           int64
	dappID       int64
	fnID         int64
	telemetryIDs []int64
	controlIDs   []int64
	period       time.Duration
	cancel       context.CancelFunc
}

// New constructs an Agent; call Start to bind the listeners.
func New(cfg Config, log Logger) *Agent {
	return &Agent{
		cfg:       cfg,
		log:       log,
		functions: make(map[int64]*RanFunction),
		dapps:     make(map[int64]string),
		subs:      make(map[int64]*subscription),
		peers:     make(map[net.Conn]struct{}),
		conns:     make(map[net.Conn]struct{}),
	}
}

// RegisterFunction adds a RAN function before Start (same idiom as
// e2ap.Manager.RegisterIndicationSource / RegisterControlHandler).
func (a *Agent) RegisterFunction(fn RanFunction) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := fn
	a.functions[fn.ID] = &f
}

// Addrs reports the bound listener addresses (useful with ":0").
func (a *Agent) Addrs() (setup, inbound, outbound string) {
	return a.setupLn.Addr().String(), a.inboundLn.Addr().String(),
		a.outboundLn.Addr().String()
}

func (c Config) validateAgentPolicy() error {
	if !c.Enable {
		return fmt.Errorf("e3: disabled in config")
	}
	for name, value := range map[string]string{
		"setup_addr":    c.SetupAddr,
		"inbound_addr":  c.InboundAddr,
		"outbound_addr": c.OutboundAddr,
	} {
		value = strings.TrimSpace(value)
		host, port, err := net.SplitHostPort(value)
		if err != nil || strings.TrimSpace(host) == "" || strings.TrimSpace(port) == "" {
			return fmt.Errorf("e3: %s must be an explicit host:port", name)
		}
	}
	// Checked-in codecs/api/asn1/e3ap/E3AP.asn constrains ranIdentifier to
	// 1..64 bytes, subscription periodicity to 0..1000 ms, and opaque service-
	// model payloads to at most 32768 bytes.
	if strings.TrimSpace(c.RANIdentifier) == "" || len(c.RANIdentifier) > 64 {
		return fmt.Errorf("e3: ran_identifier must contain 1..64 bytes")
	}
	if c.DefaultPeriodicityMs < 1 || c.DefaultPeriodicityMs > 1000 {
		return fmt.Errorf("e3: default_periodicity_ms must be in 1..1000")
	}
	if c.LakeULTBRingBytes <= 0 {
		return fmt.Errorf("e3: lake_ul_tb_ring_bytes must be greater than zero")
	}
	if c.RawPDUBufferBytes <= 32768 {
		return fmt.Errorf("e3: raw_pdu_buffer_bytes must exceed the 32768-byte payload bound")
	}
	if err := c.Acceleration.Validate(); err != nil {
		return fmt.Errorf("e3: acceleration: %w", err)
	}
	if c.BroadcastWriteTimeout <= 0 {
		return fmt.Errorf("e3: broadcast_write_timeout must be greater than zero")
	}
	return nil
}

// Start binds the three channels and runs the accept loops.
func (a *Agent) Start(ctx context.Context) error {
	if err := a.cfg.validateAgentPolicy(); err != nil {
		return err
	}
	var err error
	if a.setupLn, err = net.Listen("tcp", a.cfg.SetupAddr); err != nil {
		return fmt.Errorf("e3 setup listen %s: %w", a.cfg.SetupAddr, err)
	}
	if a.inboundLn, err = net.Listen("tcp", a.cfg.InboundAddr); err != nil {
		a.setupLn.Close()
		return fmt.Errorf("e3 inbound listen %s: %w", a.cfg.InboundAddr, err)
	}
	if a.outboundLn, err = net.Listen("tcp", a.cfg.OutboundAddr); err != nil {
		a.setupLn.Close()
		a.inboundLn.Close()
		return fmt.Errorf("e3 outbound listen %s: %w", a.cfg.OutboundAddr, err)
	}
	a.ctx, a.cancel = context.WithCancel(ctx)
	a.wg.Add(3)
	go a.acceptLoop(a.setupLn, a.serveSetup)
	go a.acceptLoop(a.inboundLn, a.serveInbound)
	go a.acceptLoop(a.outboundLn, a.serveOutbound)
	a.log.Infof("[e3] agent up: setup=%s inbound=%s outbound=%s ran=%s",
		a.setupLn.Addr(), a.inboundLn.Addr(), a.outboundLn.Addr(),
		a.cfg.RANIdentifier)
	return nil
}

// Stop tears the agent down and waits for the loops.
func (a *Agent) Stop() {
	if a.cancel == nil {
		return
	}
	a.cancel()
	a.setupLn.Close()
	a.inboundLn.Close()
	a.outboundLn.Close()
	a.mu.Lock()
	for _, s := range a.subs {
		s.cancel()
	}
	for c := range a.peers {
		c.Close()
	}
	for c := range a.conns {
		c.Close()
	}
	a.mu.Unlock()
	a.wg.Wait()
}

func (a *Agent) acceptLoop(ln net.Listener, serve func(net.Conn)) {
	defer a.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return // listener closed
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
		}
		a.mu.Lock()
		a.conns[conn] = struct{}{}
		a.mu.Unlock()
		a.wg.Add(1)
		go func() {
			defer a.wg.Done()
			defer func() {
				a.mu.Lock()
				delete(a.conns, conn)
				a.mu.Unlock()
			}()
			serve(conn)
		}()
	}
}

// ─── wire helpers ──────────────────────────────────────────────────
//
// RAN→dApp: 4-byte big-endian length prefix + APER E3-PDU (libe3
// send_in_chunks / recv_with_size). dApp→RAN and the setup request:
// raw APER, one PDU per recv.

func frame(pdu []byte) []byte {
	out := make([]byte, 4+len(pdu))
	binary.BigEndian.PutUint32(out, uint32(len(pdu)))
	copy(out[4:], pdu)
	return out
}

func readRaw(conn net.Conn, maxBytes int) ([]byte, error) {
	buf := make([]byte, maxBytes)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func (a *Agent) msgID() int64 {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.nextMsg = a.nextMsg%1000 + 1 // E3-MessageID ∈ 1..1000
	return a.nextMsg
}

// ─── setup channel ─────────────────────────────────────────────────

func (a *Agent) serveSetup(conn net.Conn) {
	defer conn.Close()
	for {
		raw, err := readRaw(conn, a.cfg.RawPDUBufferBytes)
		if err != nil {
			return
		}
		var pdu e3ap.E3PDU
		if err := pdu.UnmarshalAPER(raw); err != nil {
			a.log.Warnf("[e3] setup: bad PDU: %v", err)
			return
		}
		req := pdu.Msg.SetupRequest
		if pdu.Msg.Present != e3ap.E3PDUMsgPresentSetupRequest || req == nil {
			a.log.Warnf("[e3] setup: unexpected msg (present=%d)", pdu.Msg.Present)
			continue
		}

		a.mu.Lock()
		a.nextDApp = a.nextDApp%100 + 1 // E3-DAppID ∈ 1..100
		dappID := a.nextDApp
		a.dapps[dappID] = req.DAppName
		fns := make([]e3ap.E3RanFunctionDefinition, 0, len(a.functions))
		for _, f := range a.functions {
			fns = append(fns, e3ap.E3RanFunctionDefinition{
				RanFunctionIdentifier:   f.ID,
				TelemetryIdentifierList: append([]int64(nil), f.TelemetryIDs...),
				ControlIdentifierList:   append([]int64(nil), f.ControlIDs...),
				RanFunctionData:         f.Definition,
			})
		}
		a.mu.Unlock()

		a.log.Infof("[e3] dApp %q v%s (vendor %q) registered → id=%d",
			req.DAppName, string(req.DAppVersion), req.Vendor, dappID)

		ver := e3ap.E3Version(req.E3apProtocolVersion)
		id := e3ap.E3DAppID(dappID)
		resp := e3ap.E3PDU{
			Id: e3ap.E3MessageID(a.msgID()),
			Msg: e3ap.E3PDUMsg{
				Present: e3ap.E3PDUMsgPresentSetupResponse,
				SetupResponse: &e3ap.E3SetupResponse{
					RequestId:           pdu.Id,
					ResponseCode:        e3ap.E3ResponseCode(0), // positive
					RanIdentifier:       a.cfg.RANIdentifier,
					E3apProtocolVersion: &ver,
					DAppIdentifier:      &id,
					RanFunctionList:     fns,
				},
			},
		}
		out, err := resp.MarshalAPER()
		if err != nil {
			a.log.Errorf("[e3] setup response encode: %v", err)
			return
		}
		if _, err := conn.Write(frame(out)); err != nil {
			return
		}
	}
}

// ─── inbound channel (dApp → RAN) ──────────────────────────────────

func (a *Agent) serveInbound(conn net.Conn) {
	defer conn.Close()
	for {
		raw, err := readRaw(conn, a.cfg.RawPDUBufferBytes)
		if err != nil {
			return
		}
		var pdu e3ap.E3PDU
		if err := pdu.UnmarshalAPER(raw); err != nil {
			a.log.Warnf("[e3] inbound: bad PDU: %v", err)
			continue
		}
		switch pdu.Msg.Present {
		case e3ap.E3PDUMsgPresentSubscriptionRequest:
			a.handleSubscribe(pdu.Id, pdu.Msg.SubscriptionRequest)
		case e3ap.E3PDUMsgPresentSubscriptionDelete:
			a.handleUnsubscribe(pdu.Id, pdu.Msg.SubscriptionDelete)
		case e3ap.E3PDUMsgPresentDAppControlAction:
			a.handleControl(pdu.Id, pdu.Msg.DAppControlAction)
		case e3ap.E3PDUMsgPresentXAppControlAction:
			a.handleXAppControl(pdu.Id, pdu.Msg.XAppControlAction)
		case e3ap.E3PDUMsgPresentDAppReport:
			r := pdu.Msg.DAppReport
			a.log.Infof("[e3] dApp %d report fn=%d (%d bytes)",
				int64(r.DAppIdentifier), r.RanFunctionIdentifier, len(r.ReportData))
			a.ack(pdu.Id, true)
		case e3ap.E3PDUMsgPresentReleaseMessage:
			a.handleRelease(pdu.Msg.ReleaseMessage)
		default:
			a.log.Warnf("[e3] inbound: unhandled msg (present=%d)", pdu.Msg.Present)
		}
	}
}

func (a *Agent) handleSubscribe(reqID e3ap.E3MessageID, req *e3ap.E3SubscriptionRequest) {
	if req == nil {
		return
	}
	a.mu.Lock()
	fn := a.functions[req.RanFunctionIdentifier]
	a.mu.Unlock()

	dappID := int64(req.DAppIdentifier)
	if fn == nil {
		a.log.Warnf("[e3] subscribe: unknown RAN function %d", req.RanFunctionIdentifier)
		a.sendSubscriptionResponse(reqID, dappID, 0, nil, nil, false)
		return
	}

	period := time.Duration(a.cfg.DefaultPeriodicityMs) * time.Millisecond
	if req.Periodicity != nil && *req.Periodicity > 0 {
		period = time.Duration(*req.Periodicity) * time.Millisecond
	}

	subCtx, cancel := context.WithCancel(a.ctx)
	if req.SubscriptionTime != nil && *req.SubscriptionTime > 0 {
		subCtx, cancel = context.WithTimeout(a.ctx, time.Duration(*req.SubscriptionTime)*time.Second)
	}

	a.mu.Lock()
	a.nextSub = a.nextSub%100 + 1
	sub := &subscription{
		id:           a.nextSub,
		dappID:       dappID,
		fnID:         fn.ID,
		telemetryIDs: append([]int64(nil), req.TelemetryIdentifierList...),
		controlIDs:   append([]int64(nil), req.ControlIdentifierList...),
		period:       period,
		cancel:       cancel,
	}
	a.subs[sub.id] = sub
	a.mu.Unlock()

	a.log.Infof("[e3] dApp %d subscribed fn=%d telemetry=%v control=%v period=%s → sub=%d",
		dappID, fn.ID, sub.telemetryIDs, sub.controlIDs, period, sub.id)
	a.sendSubscriptionResponse(reqID, dappID, sub.id, sub.telemetryIDs, sub.controlIDs, true)

	// One-shot hello (e.g. AERIAL-SM capture descriptor) before the
	// periodic stream starts.
	if hp, ok := fn.Producer.(HelloProducer); ok {
		if payload, ok := hp.HelloIndication(); ok {
			a.broadcastIndication(dappID, fn.ID, payload)
		}
	}

	a.wg.Add(1)
	go func() {
		defer a.wg.Done()
		defer cancel()
		t := time.NewTicker(period)
		defer t.Stop()
		for {
			select {
			case <-subCtx.Done():
				return
			case <-t.C:
			}
			if fn.Producer == nil {
				continue
			}
			payload, ok := fn.Producer.ProduceIndication(sub.telemetryIDs)
			if !ok {
				continue
			}
			a.broadcastIndication(dappID, fn.ID, payload)
		}
	}()
}

func (a *Agent) handleUnsubscribe(reqID e3ap.E3MessageID, req *e3ap.E3SubscriptionDelete) {
	if req == nil {
		return
	}
	a.mu.Lock()
	sub := a.subs[req.SubscriptionId]
	if sub != nil && sub.dappID == int64(req.DAppIdentifier) {
		delete(a.subs, req.SubscriptionId)
	} else {
		sub = nil
	}
	a.mu.Unlock()
	if sub != nil {
		sub.cancel()
		a.log.Infof("[e3] dApp %d unsubscribed sub=%d", sub.dappID, sub.id)
	}
	a.ack(reqID, sub != nil)
}

func (a *Agent) handleControl(reqID e3ap.E3MessageID, act *e3ap.E3DAppControlAction) {
	if act == nil {
		return
	}
	a.mu.Lock()
	fn := a.functions[act.RanFunctionIdentifier]
	a.mu.Unlock()
	if fn == nil || fn.Control == nil {
		a.log.Warnf("[e3] control: no sink for RAN function %d", act.RanFunctionIdentifier)
		a.ack(reqID, false)
		return
	}
	if err := fn.Control.HandleControl(act.ControlIdentifier, act.ActionData); err != nil {
		a.log.Warnf("[e3] control fn=%d id=%d: %v", fn.ID, act.ControlIdentifier, err)
		a.ack(reqID, false)
		return
	}
	a.log.Infof("[e3] dApp %d control applied fn=%d id=%d (%d bytes)",
		int64(act.DAppIdentifier), fn.ID, act.ControlIdentifier, len(act.ActionData))
	a.ack(reqID, true)
}

func (a *Agent) handleXAppControl(reqID e3ap.E3MessageID, act *e3ap.E3XAppControlAction) {
	if act == nil {
		return
	}
	// xApp→dApp coordination rides the same sink with a reserved
	// control ID 0 (the SM's XAppControlData discriminates inside).
	a.mu.Lock()
	fn := a.functions[act.RanFunctionIdentifier]
	a.mu.Unlock()
	if fn == nil || fn.Control == nil {
		a.ack(reqID, false)
		return
	}
	if err := fn.Control.HandleControl(0, act.XAppControlData); err != nil {
		a.log.Warnf("[e3] xApp control fn=%d: %v", fn.ID, err)
		a.ack(reqID, false)
		return
	}
	a.ack(reqID, true)
}

func (a *Agent) handleRelease(rel *e3ap.E3ReleaseMessage) {
	if rel == nil {
		return
	}
	dappID := int64(rel.DAppIdentifier)
	a.mu.Lock()
	name := a.dapps[dappID]
	delete(a.dapps, dappID)
	var cancels []context.CancelFunc
	for id, s := range a.subs {
		if s.dappID == dappID {
			cancels = append(cancels, s.cancel)
			delete(a.subs, id)
		}
	}
	a.mu.Unlock()
	for _, c := range cancels {
		c()
	}
	a.log.Infof("[e3] dApp %d (%q) released (%d subscriptions dropped)",
		dappID, name, len(cancels))
}

// ─── outbound channel (RAN → dApp broadcast) ───────────────────────

func (a *Agent) serveOutbound(conn net.Conn) {
	a.mu.Lock()
	a.peers[conn] = struct{}{}
	n := len(a.peers)
	a.mu.Unlock()
	a.log.Infof("[e3] indication subscriber connected (%d peers)", n)
	// Reads are not expected on this channel; block until close so
	// the peer set stays accurate.
	buf := make([]byte, 16)
	for {
		if _, err := conn.Read(buf); err != nil {
			break
		}
	}
	a.mu.Lock()
	delete(a.peers, conn)
	a.mu.Unlock()
	conn.Close()
}

// broadcast sends one framed PDU to every connected subscriber,
// dropping peers whose sends stall (libe3 SO_SNDTIMEO semantics).
func (a *Agent) broadcast(pdu e3ap.E3PDU) {
	out, err := pdu.MarshalAPER()
	if err != nil {
		a.log.Errorf("[e3] broadcast encode: %v", err)
		return
	}
	msg := frame(out)
	a.mu.Lock()
	conns := make([]net.Conn, 0, len(a.peers))
	for c := range a.peers {
		conns = append(conns, c)
	}
	a.mu.Unlock()
	for _, c := range conns {
		if err := c.SetWriteDeadline(time.Now().Add(a.cfg.BroadcastWriteTimeout)); err != nil {
			a.mu.Lock()
			delete(a.peers, c)
			a.mu.Unlock()
			_ = c.Close()
			a.log.Warnf("[e3] dropped indication subscriber: set write deadline: %v", err)
			continue
		}
		if _, err := c.Write(msg); err != nil {
			a.mu.Lock()
			delete(a.peers, c)
			a.mu.Unlock()
			c.Close()
			a.log.Warnf("[e3] dropped stalled indication subscriber: %v", err)
		}
	}
}

func (a *Agent) broadcastIndication(dappID, fnID int64, payload []byte) {
	a.broadcast(e3ap.E3PDU{
		Id: e3ap.E3MessageID(a.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentIndicationMessage,
			IndicationMessage: &e3ap.E3IndicationMessage{
				DAppIdentifier:        e3ap.E3DAppID(dappID),
				RanFunctionIdentifier: fnID,
				ProtocolData:          payload,
			},
		},
	})
}

func (a *Agent) sendSubscriptionResponse(reqID e3ap.E3MessageID, dappID, subID int64,
	telemetry, control []int64, ok bool) {
	code := int64(1) // negative
	if ok {
		code = 0
	}
	resp := &e3ap.E3SubscriptionResponse{
		RequestId:      reqID,
		DAppIdentifier: e3ap.E3DAppID(dappID),
		ResponseCode:   e3ap.E3ResponseCode(code),
	}
	if ok {
		resp.SubscriptionId = &subID
		resp.TelemetryIdentifierList = telemetry
		resp.ControlIdentifierList = control
	}
	a.broadcast(e3ap.E3PDU{
		Id: e3ap.E3MessageID(a.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present:              e3ap.E3PDUMsgPresentSubscriptionResponse,
			SubscriptionResponse: resp,
		},
	})
}

func (a *Agent) ack(reqID e3ap.E3MessageID, ok bool) {
	code := int64(1)
	if ok {
		code = 0
	}
	a.broadcast(e3ap.E3PDU{
		Id: e3ap.E3MessageID(a.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentMessageAck,
			MessageAck: &e3ap.E3MessageAck{
				RequestId:    reqID,
				ResponseCode: e3ap.E3ResponseCode(code),
			},
		},
	})
}
