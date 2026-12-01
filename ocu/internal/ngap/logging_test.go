// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package ngap

import (
	"io"
	"log/slog"
	"testing"
	"time"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestRANUELogCarriesNGAPIdentifier(t *testing.T) {
	ring, err := logpkg.NewRing(4)
	if err != nil {
		t.Fatal(err)
	}
	log := logpkg.New(logpkg.Config{
		Service: "test-cu-cp", Level: "DEBUG", Format: "json", Out: io.Discard,
		ExtraHandlers: []slog.Handler{ring.Handler()},
	})
	m := &Manager{log: log}
	m.ranUELog(41).Debugf("transition")
	entries := ring.Tail(1, time.Time{})
	if len(entries) != 1 {
		t.Fatalf("entries=%d", len(entries))
	}
	if entries[0].RANUENGAPID != "41" {
		t.Fatalf("unexpected NGAP context: %+v", entries[0])
	}
	if entries[0].Layer != "ngap" || entries[0].Module != "ngap.ue" {
		t.Fatalf("unexpected NGAP hierarchy: %+v", entries[0])
	}
}
