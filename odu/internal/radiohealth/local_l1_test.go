// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package radiohealth

import (
	"strings"
	"testing"
	"time"
)

func TestLocalL1OverlaysProcessStateOnUnreadyOnly(t *testing.T) {
	ready, _ := OAI(true, true, true, 100, 5, 5*time.Second)
	h, k := LocalL1(ready, nil, LocalL1Process{Running: true})
	if !h.Healthy || h.Status != ready.Status || len(k) != 3 {
		t.Fatalf("ready overlay changed readiness: %+v %+v", h, k)
	}

	unready, kpis := OAI(true, false, false, 0, -1, 5*time.Second)
	h, k = LocalL1(unready, kpis, LocalL1Process{Failed: true, Restarts: 4, LastExit: "exit status 11"})
	if h.Healthy || !strings.HasPrefix(h.Status, "failed: local L1 process reached its restart limit after 4 restarts (last exit: exit status 11)") || len(k) != 10 {
		t.Fatalf("failed overlay: %+v %d", h, len(k))
	}
	h, _ = LocalL1(unready, kpis, LocalL1Process{})
	if h.Status != "starting: local L1 process launching" {
		t.Fatalf("launching overlay: %+v", h)
	}
	h, _ = LocalL1(unready, kpis, LocalL1Process{Restarts: 1, LastExit: "signal: killed"})
	if h.Status != "degraded: local L1 process not running (restarts: 1, last exit: signal: killed)" {
		t.Fatalf("not-running overlay: %+v", h)
	}
	h, _ = LocalL1(unready, kpis, LocalL1Process{Running: true})
	if h.Status != unready.Status {
		t.Fatalf("running process must keep the transport status: %+v", h)
	}
}
