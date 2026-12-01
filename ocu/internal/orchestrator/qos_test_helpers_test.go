// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package orchestrator

import (
	"testing"

	"github.com/mmt/mmt-studio-gnb/libs/qos"
)

func mustQoS(t testing.TB, fiveQI uint8) qos.Behavior {
	t.Helper()
	behavior, ok := qos.Lookup(fiveQI)
	if !ok {
		t.Fatalf("standardized 5QI %d is missing from the QoS table", fiveQI)
	}
	return behavior
}
