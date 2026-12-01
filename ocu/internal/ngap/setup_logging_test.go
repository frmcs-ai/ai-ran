// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package ngap

import (
	ngapgen "github.com/mmt/mmt-studio-gnb/codecs/gen/ngap"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestSetupRequestINFOCarriesContentAndFilterableMessageContext(t *testing.T) {
	ring, _ := logpkg.NewRing(4)
	log := logpkg.New(logpkg.Config{Service: "cu", Level: "INFO", Format: "json", Out: io.Discard, ExtraHandlers: []slog.Handler{ring.Handler()}})
	drx := int64(2)
	nonUEStream := uint16(0)
	m := &Manager{log: log, cfg: Config{GlobalGNBID: "00101/12347", NodeName: "test-cu", PagingDRX: &drx, NonUEStreamID: &nonUEStream, SetupResponseTimeout: 5 * time.Second, TALs: []TAEntry{{PLMN: [3]byte{0, 0xf1, 0x10}, TAC: [3]byte{0, 0, 7}, Slice: []SNSSAI{{SST: 1}}}}}}
	m.logSetupRequest(56)
	entries := ring.Tail(1, time.Time{})
	if len(entries) != 1 {
		t.Fatal("INFO setup event missing")
	}
	e := entries[0]
	for _, want := range []string{"from=CU-CP to=AMF", "queued", "global_gnb_id=\"00101/12347\"", "node_name=\"test-cu\"", "tac=000007", "sst=1", "response_guard=5s"} {
		if !strings.Contains(e.Message, want) {
			t.Fatal(e.Message)
		}
	}
	if e.MessageContext == nil || e.MessageContext.Interface != "ng" || e.MessageContext.Procedure != "NGSetup" || e.MessageContext.Stream != 0 {
		t.Fatal("INFO event lost filterable context")
	}
	if err := e.MessageContext.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestSetupSummaryPreservesConfiguredTAAndSlicePresence(t *testing.T) {
	sd := [3]byte{0, 0, 0}
	got := setupTASummary([]TAEntry{{PLMN: [3]byte{0, 0xf1, 0x10}, TAC: [3]byte{0, 0, 7}, Slice: []SNSSAI{{SST: 1}, {SST: 2, SD: &sd}}}})
	for _, want := range []string{"plmn_bcd=00f110", "tac=000007", "sst=1,", "sst=2/sd=000000"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s: %s", want, got)
		}
	}
}

func TestSetupFailureLogsCauseWaitAndDirection(t *testing.T) {
	ring, _ := logpkg.NewRing(8)
	log := logpkg.New(logpkg.Config{Service: "cu", Level: "DEBUG", Format: "json", Out: io.Discard, ExtraHandlers: []slog.Handler{ring.Handler()}})
	causeValue := ngapgen.CauseMisc(0)
	cause := ngapgen.Cause{Present: ngapgen.CausePresentMisc, Misc: &causeValue}
	wait := ngapgen.TimeToWait(3)
	pdu := ngapgen.NGSetupFailure{ProtocolIEs: []ngapgen.NGSetupFailureIEsEntry{
		{Id: ngapgen.ProtocolIEID(ngapgen.IdCause), Value: ngapgen.NGSetupFailureIEsValue{Present: ngapgen.NGSetupFailureIEsValuePresentCause, Cause: &cause}},
		{Id: ngapgen.ProtocolIEID(ngapgen.IdTimeToWait), Value: ngapgen.NGSetupFailureIEsValue{Present: ngapgen.NGSetupFailureIEsValuePresentTimeToWait, TimeToWait: &wait}},
	}}
	body, err := pdu.MarshalAPER()
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{log: log}
	m.logSetupOutcome(0, &DecodedPDU{ProcedureCode: ProcNGSetup, Present: PresentUnsuccessfulOutcome, Body: body})
	entries := ring.Tail(1, time.Time{})
	if len(entries) != 1 {
		t.Fatal(entries)
	}
	for _, want := range []string{"from=AMF to=CU-CP", "cause=misc:", "peer_time_to_wait=v10s", "NG-service-unavailable"} {
		if !strings.Contains(entries[0].Message, want) {
			t.Fatalf("missing %s: %s", want, entries[0].Message)
		}
	}
	if entries[0].Module != "ngap.setup" || entries[0].Level != "WARN" {
		t.Fatal(entries[0])
	}
}
