// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package f1ap

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/internal/sctp"
	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestUELogCarriesBothF1UEIdentifiers(t *testing.T) {
	ring, err := logpkg.NewRing(4)
	if err != nil {
		t.Fatal(err)
	}
	log := logpkg.New(logpkg.Config{
		Service: "test-cu-cp", Level: "DEBUG", Format: "json", Out: io.Discard,
		ExtraHandlers: []slog.Handler{ring.Handler()},
	})
	m := &Manager{log: log, ues: newUETable()}
	if !m.ues.Insert(&UEContext{CUUE: 17, DUUE: 29, Assoc: sctp.AssocID(3)}) {
		t.Fatal("insert UE")
	}
	m.ueLog(17).Debugf("transition")
	entries := ring.Tail(1, time.Time{})
	if len(entries) != 1 {
		t.Fatalf("entries=%d", len(entries))
	}
	if entries[0].CUUEF1APID != "17" || entries[0].DUUEF1APID != "29" {
		t.Fatalf("unexpected F1 context: %+v", entries[0])
	}
	if entries[0].Layer != "f1ap" || entries[0].Module != "f1ap.ue" {
		t.Fatalf("unexpected F1 hierarchy: %+v", entries[0])
	}
}
