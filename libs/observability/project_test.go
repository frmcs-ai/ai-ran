// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package observability

import (
	"testing"

	logpkg "github.com/mmt/mmt-studio-gnb/libs/logger"
)

func TestFromLoggerKeepsRadioTime(t *testing.T) {
	got := FromLogger(logpkg.Entry{SFN: "640", Slot: "8", Message: "m"})
	if got.SFN != "640" || got.Slot != "8" {
		t.Fatalf("radio time = %q/%q", got.SFN, got.Slot)
	}
	if none := FromLogger(logpkg.Entry{Message: "m"}); none.SFN != "" || none.Slot != "" {
		t.Fatal("no radio time must stay empty")
	}
}
