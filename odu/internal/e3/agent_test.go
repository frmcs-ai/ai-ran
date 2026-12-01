// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Closed-loop test: a real dApp client (dapps/e3client, the same
// package qosguard runs on) against a real Agent over TCP —
// setup handshake → subscription → periodic FRMCS telemetry from a
// synthetically-fed Lake → dApp control actions landing on the
// scheduler (a fake here) → AERIAL-SM descriptor + pseudo-I/Q stream. No cgo, no
// network beyond loopback.
package e3

import (
	"context"
	"testing"
	"time"

	smaerial "github.com/mmt/mmt-studio-gnb/codecs/gen/e3sm-aerial"
	smfrmcs "github.com/mmt/mmt-studio-gnb/codecs/gen/e3sm-frmcs"
	"github.com/mmt/mmt-studio-gnb/dapps/e3client"
	"github.com/mmt/mmt-studio-gnb/odu/internal/e3/accel"
)

type testLogger struct{ t *testing.T }

func (l testLogger) Infof(f string, a ...any)  { l.t.Logf("INFO  "+f, a...) }
func (l testLogger) Warnf(f string, a ...any)  { l.t.Logf("WARN  "+f, a...) }
func (l testLogger) Errorf(f string, a ...any) { l.t.Logf("ERROR "+f, a...) }

func TestAgentClosedLoop(t *testing.T) {
	log := testLogger{t}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// The scheduler the controls end in.
	cell := &fakeScheduler{}

	// Data lake fed with synthetic FAPI-boundary traffic: one UE with
	// UL backlog (BSR set, SDUs flowing).
	captureEnabled := true
	centerFrequencyHz := int64(0)
	accelCfg := accel.Config{
		Provider:             "cpu",
		SourceName:           "test-cpu-synth",
		SampleRateHz:         61_440_000,
		CenterFrequencyHz:    &centerFrequencyHz,
		BufferSamples:        8192,
		InitialEnabled:       &captureEnabled,
		InitialSamplingRatio: 1,
	}
	lake, err := NewLake(16384)
	if err != nil {
		t.Fatalf("NewLake: %v", err)
	}
	lake.MapUE(1, 0x4601)
	for i := 0; i < 20; i++ {
		lake.RecordULTB(512, uint16(i), 0x4601, []byte{0xDE, 0xAD, 0xBE, 0xEF, byte(i)})
		lake.RecordULSDU(1, 1, 200)
	}
	lake.RecordBSR(1, 1200)
	lake.RecordULGrant(1, 320)

	agent := New(Config{
		Enable:                true,
		SetupAddr:             "127.0.0.1:0",
		InboundAddr:           "127.0.0.1:0",
		OutboundAddr:          "127.0.0.1:0",
		RANIdentifier:         "MMT-ODU-TEST",
		DefaultPeriodicityMs:  20,
		LakeULTBRingBytes:     16384,
		RawPDUBufferBytes:     65536,
		Acceleration:          accelCfg,
		BroadcastWriteTimeout: 500 * time.Millisecond,
	}, log)
	agent.RegisterFunction(NewFRMCSFunction(lake, cell, log))
	provider, err := accel.New(accelCfg, lake)
	if err != nil {
		t.Fatalf("accel.New: %v", err)
	}
	agent.RegisterFunction(NewAerialFunction(provider, log))
	if err := agent.Start(ctx); err != nil {
		t.Fatalf("agent start: %v", err)
	}
	defer agent.Stop()
	setupAddr, inboundAddr, outboundAddr := agent.Addrs()

	cli, err := e3client.Dial(e3client.Config{
		SetupAddr:    setupAddr,
		InboundAddr:  inboundAddr,
		OutboundAddr: outboundAddr,
		DAppName:     "loop-test",
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cli.Close()

	if cli.DAppID() == 0 {
		t.Fatal("no dApp id allocated")
	}
	if n := len(cli.RanFunctions()); n != 2 {
		t.Fatalf("want 2 RAN functions advertised, got %d", n)
	}

	// ── FRMCS telemetry stream ────────────────────────────────────
	subID, err := cli.Subscribe(RanFunctionFRMCSMAC,
		[]int64{TelemetryMACSnapshot},
		[]int64{ControlQoSPriority, ControlPRBCeiling}, 20)
	if err != nil {
		t.Fatalf("subscribe frmcs: %v", err)
	}

	var snap smfrmcs.FRMCSMacTelemetryIndication
	deadline := time.After(3 * time.Second)
waitTelemetry:
	for {
		select {
		case ind, ok := <-cli.Indications():
			if !ok {
				t.Fatal("indication stream closed")
			}
			if ind.RanFunctionID != RanFunctionFRMCSMAC {
				continue
			}
			if err := snap.UnmarshalAPER(ind.Payload); err != nil {
				t.Fatalf("telemetry decode: %v", err)
			}
			break waitTelemetry
		case <-deadline:
			t.Fatal("no FRMCS telemetry within 3s")
		}
	}
	if snap.UlTBs != 20 || len(snap.UeList) != 1 {
		t.Fatalf("telemetry content: ulTBs=%d ues=%d", snap.UlTBs, len(snap.UeList))
	}
	ue := snap.UeList[0]
	if ue.UeId != 1 || ue.Crnti != 0x4601 || ue.UlBytes != 4000 ||
		ue.BsrBytes == nil || *ue.BsrBytes != 1200 {
		t.Fatalf("telemetry UE row: %+v", ue)
	}

	// ── Control: a DRB priority lands in the scheduler ─────────────
	qos := smfrmcs.FRMCSDAppControlData{
		ControlPayload: smfrmcs.FRMCSDAppControlPayload{
			Present: smfrmcs.FRMCSDAppControlPayloadPresentQosPriorityControl,
			QosPriorityControl: &smfrmcs.FRMCSQoSPriorityControl{
				UeId: 1, DrbId: 1, Priority: 4,
			},
		},
	}
	raw, err := qos.MarshalAPER()
	if err != nil {
		t.Fatalf("qos encode: %v", err)
	}
	if err := cli.SendControl(RanFunctionFRMCSMAC, ControlQoSPriority, raw); err != nil {
		t.Fatalf("qos control: %v", err)
	}
	if cell.ue != 1 || cell.drb != 1 || cell.prio != 4 {
		t.Fatalf("DRB priority not applied: %+v", cell)
	}

	// ── Control: PRB ceiling (extension alternative on the wire) ──
	prb := smfrmcs.FRMCSDAppControlData{
		ControlPayload: smfrmcs.FRMCSDAppControlPayload{
			Present: smfrmcs.FRMCSDAppControlPayloadPresentPrbCeilingControl,
			PrbCeilingControl: &smfrmcs.FRMCSPRBCeilingControl{
				PrbCeiling: 100,
			},
		},
	}
	if raw, err = prb.MarshalAPER(); err != nil {
		t.Fatalf("prb encode: %v", err)
	}
	if err := cli.SendControl(RanFunctionFRMCSMAC, ControlPRBCeiling, raw); err != nil {
		t.Fatalf("prb control: %v", err)
	}
	if got := cell.PRBCeiling(); got != 100 {
		t.Fatalf("PRB ceiling not applied: %d", got)
	}

	// ── AERIAL-SM: descriptor hello, then pseudo-I/Q ──────────────
	if _, err := cli.Subscribe(RanFunctionAerialL1,
		[]int64{TelemetryIQCapture}, nil, 20); err != nil {
		t.Fatalf("subscribe aerial: %v", err)
	}
	gotDescriptor, gotIQ := false, false
	deadline = time.After(3 * time.Second)
	for !(gotDescriptor && gotIQ) {
		select {
		case ind, ok := <-cli.Indications():
			if !ok {
				t.Fatal("indication stream closed")
			}
			if ind.RanFunctionID != RanFunctionAerialL1 {
				continue
			}
			var a smaerial.AerialIndicationData
			if err := a.UnmarshalAPER(ind.Payload); err != nil {
				t.Fatalf("aerial decode: %v", err)
			}
			switch a.IndicationPayload.Present {
			case smaerial.AerialIndicationPayloadPresentCaptureDescriptor:
				d := a.IndicationPayload.CaptureDescriptor
				if string(d.SourceName) != accelCfg.SourceName || d.SampleRateHz != accelCfg.SampleRateHz ||
					d.CenterFreqHz == nil || *d.CenterFreqHz != centerFrequencyHz || !d.Synthetic {
					t.Fatalf("descriptor: %+v", d)
				}
				gotDescriptor = true
			case smaerial.AerialIndicationPayloadPresentDataIndication:
				di := a.IndicationPayload.DataIndication
				if di.SampleCount == 0 || len(di.IqSamples) != int(4*di.SampleCount) {
					t.Fatalf("iq: count=%d bytes=%d", di.SampleCount, len(di.IqSamples))
				}
				gotIQ = true
			}
		case <-deadline:
			t.Fatalf("aerial stream incomplete: descriptor=%v iq=%v", gotDescriptor, gotIQ)
		}
	}

	// ── Unsubscribe + release ─────────────────────────────────────
	if err := cli.Unsubscribe(subID); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
}

// fakeScheduler records the FRMCS-SM controls that reach it.
type fakeScheduler struct {
	ue      uint32
	drb     uint8
	prio    uint8
	ceiling uint16
}

func (f *fakeScheduler) DRBPrioritySet(ue uint32, drb, prio uint8, _ time.Duration) error {
	f.ue, f.drb, f.prio = ue, drb, prio
	return nil
}

func (f *fakeScheduler) PRBCeilingSet(max uint16, _ time.Duration) error {
	f.ceiling = max
	return nil
}

func (f *fakeScheduler) PRBCeiling() uint16 { return f.ceiling }
