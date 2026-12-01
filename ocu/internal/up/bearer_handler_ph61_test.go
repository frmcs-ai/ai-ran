// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/mmt/mmt-studio-gnb/ocu/internal/e1ap"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/pdcp"
	"github.com/mmt/mmt-studio-gnb/ocu/internal/sdap"
)

func configureBearerLifecycleStubs(h *BearerHandler) {
	h.SetupLifecycleTimeout = time.Second
	h.ReleaseLifecycleTimeout = time.Second
	h.UEContextSetupFn = func(uint32, time.Duration) error { return nil }
	h.UEContextReleaseFn = func(uint32, time.Duration) error { return nil }
	h.PDCPEstablishFn = func(uint32, uint8, pdcp.Config) error { return nil }
	h.PDCPReleaseFn = func(uint32, uint8) error { return nil }
	h.SDAPEstablishFn = func(uint32, sdap.Config) error { return nil }
	h.SDAPMapQFIFn = func(uint32, uint32, uint8, uint8) ([]byte, error) { return nil, nil }
	h.SDAPReleaseFn = func(uint32, uint32) error { return nil }
	h.SetTEIDQFIFn = func(uint32, uint8) error { return nil }
}

func TestBearerHandlerCreatesUEBeforePDCPAndReleasesItLast(t *testing.T) {
	h := NewBearerHandler()
	h.F1UAddr = []byte{192, 0, 2, 10}
	h.N3Addr = []byte{192, 0, 2, 11}
	h.N3PeerPort = 2152
	h.AllocTEIDFn = func(ue uint32, drb uint8) uint32 { return ue<<8 | uint32(drb+1) }
	h.BindRemoteTEIDFn = func(uint32, uint32, string, uint16) error { return nil }
	h.ReleaseTEIDFn = func(uint32) error { return nil }
	configureBearerLifecycleStubs(h)

	var events []string
	h.UEContextSetupFn = func(uint32, time.Duration) error { events = append(events, "ue-setup"); return nil }
	h.PDCPEstablishFn = func(uint32, uint8, pdcp.Config) error { events = append(events, "pdcp-setup"); return nil }
	h.PDCPReleaseFn = func(uint32, uint8) error { events = append(events, "pdcp-release"); return nil }
	h.SDAPReleaseFn = func(uint32, uint32) error { events = append(events, "sdap-release"); return nil }
	h.UEContextReleaseFn = func(uint32, time.Duration) error { events = append(events, "ue-release"); return nil }

	cuup, ok := h.OnBearerContextSetup(7, bearerSetupFixture(3))
	if !ok {
		t.Fatal("setup rejected")
	}
	if len(events) < 2 || events[0] != "ue-setup" || events[1] != "pdcp-setup" {
		t.Fatalf("setup order=%v", events)
	}
	h.OnBearerContextRelease(7, cuup)
	if got := events[len(events)-1]; got != "ue-release" {
		t.Fatalf("release order=%v; UE release must be last", events)
	}
}

func TestBearerHandlerRejectsWhenUEContextSetupFails(t *testing.T) {
	h := NewBearerHandler()
	h.F1UAddr = []byte{192, 0, 2, 10}
	h.N3Addr = []byte{192, 0, 2, 11}
	h.N3PeerPort = 2152
	configureBearerLifecycleStubs(h)
	h.UEContextSetupFn = func(uint32, time.Duration) error { return errors.New("admission denied") }
	pdcpCalled := false
	h.PDCPEstablishFn = func(uint32, uint8, pdcp.Config) error { pdcpCalled = true; return nil }

	if _, ok := h.OnBearerContextSetup(7, bearerSetupFixture(3)); ok {
		t.Fatal("setup accepted without C UE context")
	}
	if pdcpCalled {
		t.Fatal("PDCP established after UE context setup failure")
	}
}

func bearerSetupFixture(drb uint8) e1ap.BearerSetupRequest {
	return e1ap.BearerSetupRequest{DRBs: []e1ap.BearerDRBSetup{{PDUSessionID: 10, DRBID: drb, QFIs: []uint8{9}, NGULAddr: []byte{10, 0, 0, 1}, NGULTEID: 0x11223344, RLCMode: 0, PDCPSNSizeUL: 18, PDCPSNSizeDL: 18, DiscardTimerMS: 100, TReorderingMS: 100, DefaultDRB: true, SDAPHeaderUL: true, SDAPHeaderDL: true}}}
}

// TestBearerHandler_F1UTunnels allocates through a stubbed TEID
// allocator and asserts the reported tunnel set (Ph 61 E1→F1
// handoff, CU-UP side).
func TestBearerHandler_F1UTunnels(t *testing.T) {
	h := NewBearerHandler()
	h.F1UAddr = []byte{192, 168, 1, 20}
	h.N3Addr = []byte{192, 168, 2, 20}
	h.N3PeerPort = 2152
	next := uint32(0x100)
	h.AllocTEIDFn = func(ue uint32, drb uint8) uint32 {
		next++
		return next
	}
	h.BindRemoteTEIDFn = func(local, remote uint32, addr string, port uint16) error { return nil }
	h.ReleaseTEIDFn = func(uint32) error { return nil }
	configureBearerLifecycleStubs(h)

	setup := bearerSetupFixture(3)
	cuup, ok := h.OnBearerContextSetup(e1ap.UEID(7), setup)
	if !ok {
		t.Fatal("setup rejected")
	}
	tunnels := h.F1UTunnels(e1ap.UEID(7), cuup)
	if len(tunnels) != 1 {
		t.Fatalf("tunnels: got %d, want 1", len(tunnels))
	}
	tn := tunnels[0]
	if tn.PDUSessionID != 10 || tn.DRBID != 3 || len(tn.QFIs) != 1 || tn.QFIs[0] != 9 || tn.TEID != 0x102 {
		t.Errorf("F1-U tunnel wrong: %+v", tn)
	}
	if tn.NGDLTEID != 0x101 {
		t.Errorf("NG DL TEID: got %#x, want 0x101", tn.NGDLTEID)
	}
	if !bytes.Equal(tn.Addr, h.F1UAddr) || !bytes.Equal(tn.NGDLAddr, h.N3Addr) {
		t.Errorf("addresses wrong: %+v", tn)
	}

	// Without a configured F1-U address the handler reports nothing.
	h2 := NewBearerHandler()
	if _, ok := h2.OnBearerContextSetup(e1ap.UEID(8), setup); ok {
		t.Error("expected fail-closed rejection without F1-U/N3 endpoints")
	}
}

// TestHostAddrBytes pins the bind-spec parsing.
func TestHostAddrBytes(t *testing.T) {
	if got := HostAddrBytes("192.168.1.20:2152"); !bytes.Equal(got, []byte{192, 168, 1, 20}) {
		t.Errorf("ipv4 with port: got %v", got)
	}
	if got := HostAddrBytes("192.168.1.20"); got != nil {
		t.Errorf("endpoint without explicit port should be rejected, got %v", got)
	}
	if got := HostAddrBytes("0.0.0.0:2152"); got != nil {
		t.Errorf("wildcard should be nil, got %v", got)
	}
	if got := HostAddrBytes(""); got != nil {
		t.Errorf("empty should be nil, got %v", got)
	}
}
