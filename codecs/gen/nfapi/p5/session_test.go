// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package p5

import (
	"context"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/codecs/gen/nfapi/transport"
)

// TestEndToEndViaPipe runs a full VNF ↔ PNF P5 dialog over an in-memory
// transport.Pipe pair. A real deployment would replace the Pipe with an
// SCTPConn; the FSM is transport-agnostic.
func TestEndToEndViaPipe(t *testing.T) {
	vnfLink, pnfLink := transport.NewPair()
	t.Cleanup(func() { vnfLink.Close(); pnfLink.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	// PNF echo-bot: reads from pnfLink, responds via pnfLink.
	pnfDone := make(chan struct{})
	go func() {
		defer close(pnfDone)
		for {
			frame, err := pnfLink.Recv(ctx)
			if err != nil {
				return
			}
			h, _, err := Split(frame)
			if err != nil {
				continue
			}
			var rsp []byte
			switch h.MsgID {
			case MsgIDParamReq:
				rsp = (&ParamRsp{ErrorCode: 0,
					Params: []Param{{Tag: TagReleaseVersion, Value: []byte{0x10, 0x07}}}}).Encode(1)
			case MsgIDConfigReq:
				rsp = (&ConfigRsp{ErrorCode: 0}).Encode(1)
			case MsgIDStartReq:
				rsp = (&StartRsp{ErrorCode: 0}).Encode(1)
			case MsgIDStopReq:
				rsp = (&StopRsp{ErrorCode: 0}).Encode(1)
			}
			if rsp != nil {
				pnfLink.Send(rsp)
			}
		}
	}()

	// VNF side: FSM with Sender adapter around vnfLink.
	fsm := NewVNFFSM(1, linkSender{vnfLink})

	// Drive the handshake: send request, wait for response, feed FSM.
	step := func(action func() error, wantState State) {
		t.Helper()
		if err := action(); err != nil {
			t.Fatal(err)
		}
		frame, err := vnfLink.Recv(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := fsm.OnRecv(frame); err != nil {
			t.Fatal(err)
		}
		if fsm.State() != wantState {
			t.Fatalf("state=%s want %s", fsm.State(), wantState)
		}
	}
	step(fsm.StartSession, StateIdleParamd)
	step(func() error {
		return fsm.Configure([]Param{{Tag: TagCellID, Value: []byte{0, 0, 0, 1}}})
	}, StateConfigured)
	step(fsm.Start, StateRunning)
	step(fsm.Stop, StateConfigured)

	caps := fsm.Capabilities()
	if len(caps) != 1 || caps[0].Tag != TagReleaseVersion {
		t.Errorf("capabilities mismatch: %+v", caps)
	}
}

// linkSender adapts transport.Link to Sender.
type linkSender struct{ l transport.Link }

func (s linkSender) Send(f []byte) error { return s.l.Send(f) }
