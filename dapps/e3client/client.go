// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package e3client is the dApp-side E3AP endpoint (the Go analogue of
// wineslab libe3's DAppSession): setup handshake, subscriptions,
// indication stream, control actions. It speaks the same wire contract
// as odu/internal/e3 — APER E3-PDUs, raw dApp→RAN sends, 4-byte
// big-endian length-prefixed RAN→dApp frames.
//
// dApps are third-party by design, so this package deliberately lives
// outside odu/internal and depends only on the generated codecs.
package e3client

import (
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	e3ap "github.com/mmt/mmt-studio-gnb/codecs/gen/e3ap"
)

// Config addresses the RAN's three E3 channels.
type Config struct {
	SetupAddr    string // default 127.0.0.1:9990
	InboundAddr  string // dApp→RAN, default 127.0.0.1:9999
	OutboundAddr string // RAN→dApp, default 127.0.0.1:9991

	DAppName    string
	DAppVersion string
	Vendor      string

	DialTimeout time.Duration
}

// RanFunction is one entry of the RAN function menu advertised in the
// setup response.
type RanFunction struct {
	ID           int64
	TelemetryIDs []int64
	ControlIDs   []int64
	Definition   []byte
}

// Indication is one E3 indication delivered to this dApp.
type Indication struct {
	RanFunctionID int64
	Payload       []byte
}

// Client is a connected dApp session.
type Client struct {
	cfg    Config
	dappID int64
	fns    []RanFunction

	setup    net.Conn
	inbound  net.Conn // dApp→RAN (raw sends)
	outbound net.Conn // RAN→dApp (framed reads)

	mu      sync.Mutex
	nextMsg int64

	indCh  chan Indication
	subCh  chan *e3ap.E3SubscriptionResponse
	ackCh  chan *e3ap.E3MessageAck
	closed chan struct{}
}

// DAppID reports the identifier the RAN allocated at setup.
func (c *Client) DAppID() int64 { return c.dappID }

// RanFunctions reports the menu advertised in the setup response.
func (c *Client) RanFunctions() []RanFunction { return c.fns }

// Indications delivers the RAN's indication stream for this dApp.
func (c *Client) Indications() <-chan Indication { return c.indCh }

// Dial connects the three channels and runs the E3 setup handshake.
func Dial(cfg Config) (*Client, error) {
	if cfg.SetupAddr == "" {
		cfg.SetupAddr = "127.0.0.1:9990"
	}
	if cfg.InboundAddr == "" {
		cfg.InboundAddr = "127.0.0.1:9999"
	}
	if cfg.OutboundAddr == "" {
		cfg.OutboundAddr = "127.0.0.1:9991"
	}
	if cfg.DAppName == "" {
		cfg.DAppName = "mmt-dapp"
	}
	if cfg.DAppVersion == "" {
		cfg.DAppVersion = "0.1.0"
	}
	if cfg.Vendor == "" {
		cfg.Vendor = "MakeMyTechnology"
	}
	if cfg.DialTimeout <= 0 {
		cfg.DialTimeout = 5 * time.Second
	}

	c := &Client{
		cfg:    cfg,
		indCh:  make(chan Indication, 64),
		subCh:  make(chan *e3ap.E3SubscriptionResponse, 4),
		ackCh:  make(chan *e3ap.E3MessageAck, 16),
		closed: make(chan struct{}),
	}

	var err error
	// Outbound first so no broadcast (e.g. our own subscription
	// response) is lost between setup and subscribe.
	if c.outbound, err = net.DialTimeout("tcp", cfg.OutboundAddr, cfg.DialTimeout); err != nil {
		return nil, fmt.Errorf("e3client: outbound %s: %w", cfg.OutboundAddr, err)
	}
	if c.setup, err = net.DialTimeout("tcp", cfg.SetupAddr, cfg.DialTimeout); err != nil {
		c.outbound.Close()
		return nil, fmt.Errorf("e3client: setup %s: %w", cfg.SetupAddr, err)
	}
	if c.inbound, err = net.DialTimeout("tcp", cfg.InboundAddr, cfg.DialTimeout); err != nil {
		c.setup.Close()
		c.outbound.Close()
		return nil, fmt.Errorf("e3client: inbound %s: %w", cfg.InboundAddr, err)
	}
	for _, conn := range []net.Conn{c.setup, c.inbound, c.outbound} {
		if tc, ok := conn.(*net.TCPConn); ok {
			tc.SetNoDelay(true)
		}
	}

	if err := c.handshake(); err != nil {
		c.Close()
		return nil, err
	}
	go c.readLoop()
	return c, nil
}

func (c *Client) handshake() error {
	req := e3ap.E3PDU{
		Id: e3ap.E3MessageID(c.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentSetupRequest,
			SetupRequest: &e3ap.E3SetupRequest{
				E3apProtocolVersion: e3ap.E3Version("1.0.0"),
				DAppName:            c.cfg.DAppName,
				DAppVersion:         e3ap.E3Version(c.cfg.DAppVersion),
				Vendor:              c.cfg.Vendor,
			},
		},
	}
	raw, err := req.MarshalAPER()
	if err != nil {
		return fmt.Errorf("e3client: setup encode: %w", err)
	}
	if _, err := c.setup.Write(raw); err != nil { // raw: dApp→RAN
		return fmt.Errorf("e3client: setup send: %w", err)
	}
	c.setup.SetReadDeadline(time.Now().Add(c.cfg.DialTimeout))
	frame, err := readFramed(c.setup)
	if err != nil {
		return fmt.Errorf("e3client: setup response: %w", err)
	}
	c.setup.SetReadDeadline(time.Time{})
	var pdu e3ap.E3PDU
	if err := pdu.UnmarshalAPER(frame); err != nil {
		return fmt.Errorf("e3client: setup response decode: %w", err)
	}
	resp := pdu.Msg.SetupResponse
	if pdu.Msg.Present != e3ap.E3PDUMsgPresentSetupResponse || resp == nil {
		return fmt.Errorf("e3client: unexpected setup reply (present=%d)", pdu.Msg.Present)
	}
	if int64(resp.ResponseCode) != 0 {
		return fmt.Errorf("e3client: setup rejected by %s", resp.RanIdentifier)
	}
	if resp.DAppIdentifier == nil {
		return fmt.Errorf("e3client: setup response missing dApp id")
	}
	c.dappID = int64(*resp.DAppIdentifier)
	for _, fn := range resp.RanFunctionList {
		c.fns = append(c.fns, RanFunction{
			ID:           fn.RanFunctionIdentifier,
			TelemetryIDs: fn.TelemetryIdentifierList,
			ControlIDs:   fn.ControlIdentifierList,
			Definition:   fn.RanFunctionData,
		})
	}
	return nil
}

// readLoop demultiplexes the RAN→dApp broadcast stream.
func (c *Client) readLoop() {
	defer close(c.indCh)
	for {
		frame, err := readFramed(c.outbound)
		if err != nil {
			return
		}
		var pdu e3ap.E3PDU
		if err := pdu.UnmarshalAPER(frame); err != nil {
			continue
		}
		switch pdu.Msg.Present {
		case e3ap.E3PDUMsgPresentIndicationMessage:
			m := pdu.Msg.IndicationMessage
			if int64(m.DAppIdentifier) != c.dappID {
				continue // another dApp's stream (broadcast channel)
			}
			select {
			case c.indCh <- Indication{RanFunctionID: m.RanFunctionIdentifier, Payload: m.ProtocolData}:
			default: // slow consumer: drop, like a PUB/SUB socket would
			}
		case e3ap.E3PDUMsgPresentSubscriptionResponse:
			m := pdu.Msg.SubscriptionResponse
			if int64(m.DAppIdentifier) != c.dappID {
				continue
			}
			select {
			case c.subCh <- m:
			default:
			}
		case e3ap.E3PDUMsgPresentMessageAck:
			select {
			case c.ackCh <- pdu.Msg.MessageAck:
			default:
			}
		}
	}
}

// Subscribe requests a periodic telemetry stream and returns the
// subscription id.
func (c *Client) Subscribe(fnID int64, telemetryIDs, controlIDs []int64,
	periodicityMs int) (int64, error) {
	if telemetryIDs == nil {
		telemetryIDs = []int64{}
	}
	if controlIDs == nil {
		controlIDs = []int64{}
	}
	p := int64(periodicityMs)
	req := e3ap.E3PDU{
		Id: e3ap.E3MessageID(c.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentSubscriptionRequest,
			SubscriptionRequest: &e3ap.E3SubscriptionRequest{
				DAppIdentifier:          e3ap.E3DAppID(c.dappID),
				RanFunctionIdentifier:   fnID,
				TelemetryIdentifierList: telemetryIDs,
				ControlIdentifierList:   controlIDs,
				Periodicity:             &p,
			},
		},
	}
	if err := c.sendRaw(req); err != nil {
		return 0, err
	}
	select {
	case resp := <-c.subCh:
		if int64(resp.ResponseCode) != 0 || resp.SubscriptionId == nil {
			return 0, fmt.Errorf("e3client: subscription rejected")
		}
		return *resp.SubscriptionId, nil
	case <-time.After(c.cfg.DialTimeout):
		return 0, fmt.Errorf("e3client: subscription response timeout")
	}
}

// Unsubscribe deletes a subscription.
func (c *Client) Unsubscribe(subID int64) error {
	return c.sendRaw(e3ap.E3PDU{
		Id: e3ap.E3MessageID(c.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentSubscriptionDelete,
			SubscriptionDelete: &e3ap.E3SubscriptionDelete{
				DAppIdentifier: e3ap.E3DAppID(c.dappID),
				SubscriptionId: subID,
			},
		},
	})
}

// SendControl fires one dApp control action and waits for the ack.
func (c *Client) SendControl(fnID, controlID int64, actionData []byte) error {
	req := e3ap.E3PDU{
		Id: e3ap.E3MessageID(c.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentDAppControlAction,
			DAppControlAction: &e3ap.E3DAppControlAction{
				DAppIdentifier:        e3ap.E3DAppID(c.dappID),
				RanFunctionIdentifier: fnID,
				ControlIdentifier:     controlID,
				ActionData:            actionData,
			},
		},
	}
	if err := c.sendRaw(req); err != nil {
		return err
	}
	select {
	case ack := <-c.ackCh:
		if int64(ack.ResponseCode) != 0 {
			return fmt.Errorf("e3client: control rejected")
		}
		return nil
	case <-time.After(c.cfg.DialTimeout):
		return fmt.Errorf("e3client: control ack timeout")
	}
}

// SendReport uploads a dApp report (audit trail).
func (c *Client) SendReport(fnID int64, reportData []byte) error {
	return c.sendRaw(e3ap.E3PDU{
		Id: e3ap.E3MessageID(c.msgID()),
		Msg: e3ap.E3PDUMsg{
			Present: e3ap.E3PDUMsgPresentDAppReport,
			DAppReport: &e3ap.E3DAppReport{
				DAppIdentifier:        e3ap.E3DAppID(c.dappID),
				RanFunctionIdentifier: fnID,
				ReportData:            reportData,
			},
		},
	})
}

// Close releases the session (best-effort E3-ReleaseMessage first).
func (c *Client) Close() error {
	select {
	case <-c.closed:
		return nil
	default:
		close(c.closed)
	}
	if c.dappID != 0 && c.inbound != nil {
		c.sendRaw(e3ap.E3PDU{
			Id: e3ap.E3MessageID(c.msgID()),
			Msg: e3ap.E3PDUMsg{
				Present: e3ap.E3PDUMsgPresentReleaseMessage,
				ReleaseMessage: &e3ap.E3ReleaseMessage{
					DAppIdentifier: e3ap.E3DAppID(c.dappID),
				},
			},
		})
	}
	for _, conn := range []net.Conn{c.setup, c.inbound, c.outbound} {
		if conn != nil {
			conn.Close()
		}
	}
	return nil
}

func (c *Client) sendRaw(pdu e3ap.E3PDU) error {
	raw, err := pdu.MarshalAPER()
	if err != nil {
		return fmt.Errorf("e3client: encode: %w", err)
	}
	if _, err := c.inbound.Write(raw); err != nil {
		return fmt.Errorf("e3client: send: %w", err)
	}
	return nil
}

func (c *Client) msgID() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextMsg = c.nextMsg%1000 + 1
	return c.nextMsg
}

func readFramed(conn net.Conn) ([]byte, error) {
	hdr := make([]byte, 4)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr)
	if n == 0 || n > 1<<20 {
		return nil, fmt.Errorf("bad frame length %d", n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, err
	}
	return body, nil
}
