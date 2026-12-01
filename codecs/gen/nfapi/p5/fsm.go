// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p5

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// State of the VNF side of the P5 association (per SCF 222.10.04
// §3.2 state-machine diagram).
type State uint8

const (
	StateIdle             State = 0
	StateIdleParamd       State = 1 // PARAM.rsp received (PNF capabilities known)
	StateConfigured       State = 2 // CONFIG.rsp received (cell ready)
	StateRunning          State = 3 // START.rsp received (P7 live)
)

func (s State) String() string {
	switch s {
	case StateIdle:
		return "IDLE"
	case StateIdleParamd:
		return "IDLE_PARAMETERISED"
	case StateConfigured:
		return "CONFIGURED"
	case StateRunning:
		return "RUNNING"
	}
	return "?"
}

// ErrUnexpectedMsg is returned when a P5 frame arrives that the FSM
// does not accept in the current state.
var ErrUnexpectedMsg = errors.New("p5: unexpected message in state")

// ErrResponseTimeout is returned by Tick when a pending request has
// been outstanding longer than the configured response timeout.
var ErrResponseTimeout = errors.New("p5: response timeout")

// Sender abstracts the transport. The FSM only calls Send — it does
// not poll; the caller wires incoming P5 frames in via OnRecv.
type Sender interface {
	Send(frame []byte) error
}

// VNFFSM tracks a single P5 association from the VNF (gNB MAC) side.
// Concurrency: OnRecv and the action methods (StartSession, Config,
// Start, Stop) are serialised by the internal mutex.
type VNFFSM struct {
	mu    sync.Mutex
	state State
	phyID uint16
	tx    Sender
	// Accumulated capabilities / configuration reported by the PNF.
	params   []Param
	cfgReply []Param
	lastErr  *ErrorInd

	// §3.2.3.4 pending-request timer. Zero = disabled.
	responseTimeout time.Duration
	pendingMsgID    uint16    // 0 = no request pending
	pendingDeadline time.Time // valid only when pendingMsgID != 0
}

func NewVNFFSM(phyID uint16, tx Sender) *VNFFSM {
	return &VNFFSM{phyID: phyID, tx: tx, state: StateIdle}
}

// SetResponseTimeout enables the §3.2.3.4 pending-request timer. The
// caller must periodically invoke Tick (e.g. once per second) for the
// timer to fire; if it expires the pending request is cancelled and
// Tick returns ErrResponseTimeout.
func (f *VNFFSM) SetResponseTimeout(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responseTimeout = d
}

// Tick advances timers using the supplied wall-clock reference.
// Returns ErrResponseTimeout if a pending request has expired; in
// that case the FSM drops the pending tracking and the caller should
// treat the transaction as failed (retry or fail).
func (f *VNFFSM) Tick(now time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pendingMsgID == 0 || f.responseTimeout == 0 {
		return nil
	}
	if now.Before(f.pendingDeadline) {
		return nil
	}
	f.pendingMsgID = 0
	return ErrResponseTimeout
}

// PendingRequest returns the msg_id currently awaiting a response, or
// 0 if none. Useful for observability and tests.
func (f *VNFFSM) PendingRequest() uint16 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pendingMsgID
}

// armPending records a pending request and arms the response timer.
// Must be called with the mutex held.
func (f *VNFFSM) armPending(msgID uint16) {
	f.pendingMsgID = msgID
	if f.responseTimeout > 0 {
		f.pendingDeadline = time.Now().Add(f.responseTimeout)
	}
}

// State returns the current state atomically (takes the lock).
func (f *VNFFSM) State() State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

// Capabilities returns the PNF-advertised TLVs from the most recent
// PARAM.rsp (copy).
func (f *VNFFSM) Capabilities() []Param {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Param, len(f.params))
	copy(out, f.params)
	return out
}

// LastError returns the latest ERROR.ind, or nil.
func (f *VNFFSM) LastError() *ErrorInd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lastErr == nil {
		return nil
	}
	cp := *f.lastErr
	return &cp
}

// StartSession sends PARAM.req. Must be called in IDLE.
func (f *VNFFSM) StartSession() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != StateIdle {
		return fmt.Errorf("StartSession: %w (state=%s)", ErrUnexpectedMsg, f.state)
	}
	if err := f.tx.Send((&ParamReq{}).Encode(f.phyID)); err != nil {
		return err
	}
	f.armPending(MsgIDParamReq)
	return nil
}

// Configure sends CONFIG.req with the supplied TLVs. Must be called
// in IDLE_PARAMETERISED.
func (f *VNFFSM) Configure(params []Param) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != StateIdleParamd {
		return fmt.Errorf("Configure: %w (state=%s)", ErrUnexpectedMsg, f.state)
	}
	if err := f.tx.Send((&ConfigReq{Params: params}).Encode(f.phyID)); err != nil {
		return err
	}
	f.armPending(MsgIDConfigReq)
	return nil
}

// Start sends START.req. Must be called in CONFIGURED.
func (f *VNFFSM) Start() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != StateConfigured {
		return fmt.Errorf("Start: %w (state=%s)", ErrUnexpectedMsg, f.state)
	}
	if err := f.tx.Send((&StartReq{}).Encode(f.phyID)); err != nil {
		return err
	}
	f.armPending(MsgIDStartReq)
	return nil
}

// Stop sends STOP.req. Must be called in RUNNING.
func (f *VNFFSM) Stop() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.state != StateRunning {
		return fmt.Errorf("Stop: %w (state=%s)", ErrUnexpectedMsg, f.state)
	}
	if err := f.tx.Send((&StopReq{}).Encode(f.phyID)); err != nil {
		return err
	}
	f.armPending(MsgIDStopReq)
	return nil
}

// OnRecv drives state transitions from an incoming P5 frame.
func (f *VNFFSM) OnRecv(frame []byte) error {
	h, body, err := Split(frame)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch h.MsgID {
	case MsgIDParamRsp:
		if f.state != StateIdle {
			return fmt.Errorf("PARAM.rsp: %w (state=%s)", ErrUnexpectedMsg, f.state)
		}
		var m ParamRsp
		if err := m.Decode(body); err != nil {
			return err
		}
		if m.ErrorCode != 0 {
			return fmt.Errorf("PARAM.rsp error=%d", m.ErrorCode)
		}
		f.params = m.Params
		f.state = StateIdleParamd
		f.pendingMsgID = 0
		return nil

	case MsgIDConfigRsp:
		if f.state != StateIdleParamd {
			return fmt.Errorf("CONFIG.rsp: %w (state=%s)", ErrUnexpectedMsg, f.state)
		}
		var m ConfigRsp
		if err := m.Decode(body); err != nil {
			return err
		}
		if m.ErrorCode != 0 {
			return fmt.Errorf("CONFIG.rsp error=%d", m.ErrorCode)
		}
		f.cfgReply = m.Params
		f.state = StateConfigured
		f.pendingMsgID = 0
		return nil

	case MsgIDStartRsp:
		if f.state != StateConfigured {
			return fmt.Errorf("START.rsp: %w (state=%s)", ErrUnexpectedMsg, f.state)
		}
		var m StartRsp
		if err := m.Decode(body); err != nil {
			return err
		}
		if m.ErrorCode != 0 {
			return fmt.Errorf("START.rsp error=%d", m.ErrorCode)
		}
		f.state = StateRunning
		f.pendingMsgID = 0
		return nil

	case MsgIDStopRsp:
		if f.state != StateRunning {
			return fmt.Errorf("STOP.rsp: %w (state=%s)", ErrUnexpectedMsg, f.state)
		}
		var m StopRsp
		if err := m.Decode(body); err != nil {
			return err
		}
		if m.ErrorCode != 0 {
			return fmt.Errorf("STOP.rsp error=%d", m.ErrorCode)
		}
		f.state = StateConfigured
		f.pendingMsgID = 0
		return nil

	case MsgIDErrorInd:
		var m ErrorInd
		if err := m.Decode(body); err != nil {
			return err
		}
		f.lastErr = &m
		/* §3.2.3 ERROR.ind cancels any pending request so the caller
		 * can retry / fail the transaction rather than waiting for a
		 * response that will never come. */
		f.pendingMsgID = 0
		// Critical errors drop us back to IDLE for a full re-param.
		if m.ErrorCode == ErrMsgInvalidState ||
			m.ErrorCode == ErrMsgInvalidConfig {
			f.state = StateIdle
		}
		return nil
	}
	return fmt.Errorf("unhandled P5 msg_id=%#04x", h.MsgID)
}
