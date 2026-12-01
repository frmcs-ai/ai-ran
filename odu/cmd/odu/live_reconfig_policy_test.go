// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package main

import (
	"strings"
	"testing"
)

func TestLiveSMORadioWritePolicyRequiresRestart(t *testing.T) {
	err := liveSMORadioWriteError()
	if err == nil {
		t.Fatal("live radio write policy returned nil")
	}
	if err.Error() != liveSMORadioWriteErrorText {
		t.Fatalf("error = %q, want %q", err, liveSMORadioWriteErrorText)
	}
	if !strings.Contains(err.Error(), "restart") ||
		!strings.Contains(err.Error(), "no state was changed") {
		t.Fatalf("error %q does not state the fail-closed policy", err)
	}
}
