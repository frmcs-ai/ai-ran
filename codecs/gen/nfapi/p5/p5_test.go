// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p5

import (
	"bytes"
	"testing"
	"time"
)

// ─── Codec round-trips ──────────────────────────────────────────

func TestParamReqRoundTrip(t *testing.T) {
	frame := (&ParamReq{}).Encode(1)
	h, body, err := Split(frame)
	if err != nil {
		t.Fatal(err)
	}
	if h.MsgID != MsgIDParamReq {
		t.Errorf("msg=%#x want %#x", h.MsgID, MsgIDParamReq)
	}
	if len(body) != 0 {
		t.Errorf("body len=%d want 0", len(body))
	}
}

func TestParamRspRoundTrip(t *testing.T) {
	in := ParamRsp{
		ErrorCode: 0,
		Params: []Param{
			{Tag: TagReleaseVersion, Value: []byte{0x10, 0x07}},
			{Tag: TagSubcarrierSpacing, Value: []byte{30}}, // 30 kHz
		},
	}
	frame := in.Encode(1)
	_, body, err := Split(frame)
	if err != nil {
		t.Fatal(err)
	}
	var out ParamRsp
	if err := out.Decode(body); err != nil {
		t.Fatal(err)
	}
	if out.ErrorCode != in.ErrorCode || len(out.Params) != 2 {
		t.Errorf("ParamRsp: %+v", out)
	}
	if out.Params[0].Tag != TagReleaseVersion ||
		!bytes.Equal(out.Params[0].Value, []byte{0x10, 0x07}) ||
		out.Params[1].Tag != TagSubcarrierSpacing ||
		!bytes.Equal(out.Params[1].Value, []byte{30}) {
		t.Errorf("Params mismatch: %+v", out.Params)
	}
}

func TestConfigRoundTrip(t *testing.T) {
	in := ConfigReq{
		Params: []Param{
			{Tag: TagCellID, Value: []byte{0, 0, 0, 1}},
			{Tag: TagDLBandwidth, Value: []byte{0, 100}},
		},
	}
	frame := in.Encode(1)
	_, body, err := Split(frame)
	if err != nil {
		t.Fatal(err)
	}
	var out ConfigReq
	if err := out.Decode(body); err != nil {
		t.Fatal(err)
	}
	if len(out.Params) != 2 || out.Params[0].Tag != TagCellID {
		t.Errorf("ConfigReq: %+v", out)
	}
}

func TestStartStopRoundTrip(t *testing.T) {
	for _, tt := range []struct {
		name  string
		frame []byte
		msgID uint16
	}{
		{"START.req", (&StartReq{}).Encode(1), MsgIDStartReq},
		{"START.rsp", (&StartRsp{ErrorCode: 0}).Encode(1), MsgIDStartRsp},
		{"STOP.req", (&StopReq{}).Encode(1), MsgIDStopReq},
		{"STOP.rsp", (&StopRsp{ErrorCode: 2}).Encode(1), MsgIDStopRsp},
	} {
		h, _, err := Split(tt.frame)
		if err != nil {
			t.Errorf("%s: Split: %v", tt.name, err)
			continue
		}
		if h.MsgID != tt.msgID {
			t.Errorf("%s: msg=%#x want %#x", tt.name, h.MsgID, tt.msgID)
		}
	}
}

func TestErrorIndRoundTrip(t *testing.T) {
	in := ErrorInd{
		ErrorCode: ErrMsgInvalidState, SubCode: 7,
		Params: []Param{{Tag: TagErrorCode, Value: []byte{0, 1}}},
	}
	frame := in.Encode(1)
	_, body, _ := Split(frame)
	var out ErrorInd
	if err := out.Decode(body); err != nil {
		t.Fatal(err)
	}
	if out.ErrorCode != in.ErrorCode || out.SubCode != in.SubCode ||
		len(out.Params) != 1 {
		t.Errorf("ErrorInd: %+v", out)
	}
}

// ─── FSM test harness ──────────────────────────────────────────

// pairLink is an in-memory two-way link used to test VNF ↔ PNF
// interaction. Each side records what the other sent, so tests can
// inspect the exchange.
type pairLink struct {
	toPNF chan []byte
	toVNF chan []byte
}

type vnfSender struct{ l *pairLink }

func (s vnfSender) Send(f []byte) error {
	out := make([]byte, len(f))
	copy(out, f)
	s.l.toPNF <- out
	return nil
}

type pnfSender struct{ l *pairLink }

func (s pnfSender) Send(f []byte) error {
	out := make([]byte, len(f))
	copy(out, f)
	s.l.toVNF <- out
	return nil
}

// pnfMock is a minimal PNF that responds to each request with a
// success response.
func pnfMock(t *testing.T, link *pairLink, phyID uint16, stop chan struct{}) {
	tx := pnfSender{link}
	for {
		select {
		case <-stop:
			return
		case frame := <-link.toPNF:
			h, body, err := Split(frame)
			if err != nil {
				t.Errorf("pnf: bad frame: %v", err)
				continue
			}
			switch h.MsgID {
			case MsgIDParamReq:
				_ = body
				_ = tx.Send((&ParamRsp{
					ErrorCode: 0,
					Params: []Param{
						{Tag: TagReleaseVersion, Value: []byte{0x10, 0x07}},
					},
				}).Encode(phyID))
			case MsgIDConfigReq:
				_ = tx.Send((&ConfigRsp{ErrorCode: 0}).Encode(phyID))
			case MsgIDStartReq:
				_ = tx.Send((&StartRsp{ErrorCode: 0}).Encode(phyID))
			case MsgIDStopReq:
				_ = tx.Send((&StopRsp{ErrorCode: 0}).Encode(phyID))
			}
		}
	}
}

func TestVNFFSMHappyPath(t *testing.T) {
	link := &pairLink{toPNF: make(chan []byte, 8), toVNF: make(chan []byte, 8)}
	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })
	go pnfMock(t, link, 1, stop)

	fsm := NewVNFFSM(1, vnfSender{link})
	if fsm.State() != StateIdle {
		t.Fatalf("initial state=%s", fsm.State())
	}

	if err := fsm.StartSession(); err != nil {
		t.Fatal(err)
	}
	if err := fsm.OnRecv(<-link.toVNF); err != nil {
		t.Fatal(err)
	}
	if fsm.State() != StateIdleParamd {
		t.Errorf("post-param state=%s want IDLE_PARAMETERISED", fsm.State())
	}

	if err := fsm.Configure([]Param{{Tag: TagCellID, Value: []byte{0, 0, 0, 1}}}); err != nil {
		t.Fatal(err)
	}
	if err := fsm.OnRecv(<-link.toVNF); err != nil {
		t.Fatal(err)
	}
	if fsm.State() != StateConfigured {
		t.Errorf("post-config state=%s", fsm.State())
	}

	if err := fsm.Start(); err != nil {
		t.Fatal(err)
	}
	if err := fsm.OnRecv(<-link.toVNF); err != nil {
		t.Fatal(err)
	}
	if fsm.State() != StateRunning {
		t.Errorf("post-start state=%s", fsm.State())
	}

	if err := fsm.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := fsm.OnRecv(<-link.toVNF); err != nil {
		t.Fatal(err)
	}
	if fsm.State() != StateConfigured {
		t.Errorf("post-stop state=%s", fsm.State())
	}
}

func TestVNFFSMRejectsOutOfOrder(t *testing.T) {
	link := &pairLink{toPNF: make(chan []byte, 8), toVNF: make(chan []byte, 8)}
	fsm := NewVNFFSM(1, vnfSender{link})
	// Configure before PARAM.rsp arrives.
	if err := fsm.Configure(nil); err == nil {
		t.Error("Configure in IDLE must fail")
	}
	if err := fsm.Start(); err == nil {
		t.Error("Start in IDLE must fail")
	}
	if err := fsm.Stop(); err == nil {
		t.Error("Stop in IDLE must fail")
	}
}

func TestVNFFSMErrorIndDropsToIdle(t *testing.T) {
	link := &pairLink{toPNF: make(chan []byte, 8), toVNF: make(chan []byte, 8)}
	fsm := NewVNFFSM(1, vnfSender{link})
	// Push an ErrorInd with critical code. FSM should latch it and
	// move to IDLE regardless of current state.
	err := fsm.OnRecv((&ErrorInd{ErrorCode: ErrMsgInvalidConfig}).Encode(1))
	if err != nil {
		t.Fatal(err)
	}
	if fsm.State() != StateIdle {
		t.Errorf("post-error state=%s want IDLE", fsm.State())
	}
	if fsm.LastError() == nil {
		t.Error("LastError should be set")
	}
}

// ─── Clinical audit closures (C3 / C4) ─────────────────────────

// C3 — response timeout fires when PNF stays silent.
func TestVNFFSMClinicalResponseTimeout(t *testing.T) {
	link := &pairLink{toPNF: make(chan []byte, 8), toVNF: make(chan []byte, 8)}
	fsm := NewVNFFSM(1, vnfSender{link})
	fsm.SetResponseTimeout(10 * time.Millisecond)
	if err := fsm.StartSession(); err != nil {
		t.Fatal(err)
	}
	if fsm.PendingRequest() != MsgIDParamReq {
		t.Fatalf("pending=%#x want PARAM.req", fsm.PendingRequest())
	}
	// Pre-expiry Tick must not fire.
	if err := fsm.Tick(time.Now()); err != nil {
		t.Errorf("pre-expiry Tick: %v", err)
	}
	// Post-expiry Tick fires ErrResponseTimeout and clears pending.
	if err := fsm.Tick(time.Now().Add(20 * time.Millisecond)); err != ErrResponseTimeout {
		t.Errorf("post-expiry Tick err=%v want ErrResponseTimeout", err)
	}
	if fsm.PendingRequest() != 0 {
		t.Errorf("pending not cleared after timeout: %#x", fsm.PendingRequest())
	}
}

// C4 — ERROR.ind during a pending request cancels that request.
func TestVNFFSMClinicalErrorIndCancelsPending(t *testing.T) {
	link := &pairLink{toPNF: make(chan []byte, 8), toVNF: make(chan []byte, 8)}
	fsm := NewVNFFSM(1, vnfSender{link})
	if err := fsm.StartSession(); err != nil {
		t.Fatal(err)
	}
	if fsm.PendingRequest() != MsgIDParamReq {
		t.Fatal("expected PARAM.req pending")
	}
	// Non-critical ERROR.ind — state stays, pending is cancelled.
	err := fsm.OnRecv((&ErrorInd{ErrorCode: 0xEE, SubCode: 1}).Encode(1))
	if err != nil {
		t.Fatal(err)
	}
	if fsm.PendingRequest() != 0 {
		t.Errorf("ERROR.ind must cancel pending, got pending=%#x", fsm.PendingRequest())
	}
}

// Verifies the successful path also clears pending.
func TestVNFFSMClinicalSuccessClearsPending(t *testing.T) {
	link := &pairLink{toPNF: make(chan []byte, 8), toVNF: make(chan []byte, 8)}
	fsm := NewVNFFSM(1, vnfSender{link})
	_ = fsm.StartSession()
	rsp := (&ParamRsp{ErrorCode: 0}).Encode(1)
	if err := fsm.OnRecv(rsp); err != nil {
		t.Fatal(err)
	}
	if fsm.PendingRequest() != 0 {
		t.Errorf("successful response must clear pending: %#x", fsm.PendingRequest())
	}
}
