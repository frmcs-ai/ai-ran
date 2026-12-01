// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux && !386

package sctp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
	"time"
)

func freeLoopbackPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func loopbackServer(t *testing.T, addr string) *Server {
	t.Helper()
	srv, err := NewServer(ServerConfig{
		Name: "peer", BindAddr: addr, PPID: 42, Streams: 2,
		ReceiveFragmentBytes: 65536, MaxMessageBytes: 4194304,
		ReceiveQueueEntries: 256, SendQueueEntries: 256, MaxAssociations: 1,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Start(context.Background()); err != nil {
		if errors.Is(err, syscall.EPROTONOSUPPORT) || errors.Is(err, syscall.ESOCKTNOSUPPORT) {
			t.Skip("kernel SCTP unavailable:", err)
		}
		t.Fatal(err)
	}
	return srv
}

// The E2 client must re-establish its association after the Near-RT RIC
// restarts, and Close must return while a receive is parked. Before
// 2026-09-10 the run loop waited a second time on a done channel it had
// already consumed, so a peer-initiated close left the supervisor stuck
// forever: no reconnect, and Close hung until systemd killed the process.
func TestClientReconnectsAfterPeerRestartAndCloses(t *testing.T) {
	addr := fmt.Sprintf("127.0.0.1:%d", freeLoopbackPort(t))
	first := loopbackServer(t, addr)

	client, err := New(Config{
		Name: "e2", Remote: []string{addr}, PPID: 42, Streams: 2,
		ReceiveFragmentBytes: 65536, MaxMessageBytes: 4194304,
		ReceiveQueueEntries: 256, SendQueueEntries: 256, DialTimeout: 5 * time.Second,
		Backoff: BackoffConfig{Min: 50 * time.Millisecond, Max: time.Second, Factor: 2, JitterMinFactor: 0.5, ResetAfter: time.Minute},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ups := make(chan struct{}, 8)
	client.OnUp(func() { ups <- struct{}{} })
	client.Start(context.Background())
	select {
	case <-ups:
	case <-time.After(5 * time.Second):
		t.Fatal("client never associated with the first peer")
	}

	// Peer restart: the first server closes every association and a new
	// one listens on the same address.
	first.Close()
	second := loopbackServer(t, addr)
	defer second.Close()
	select {
	case <-ups:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not re-associate after the peer restarted")
	}

	started := time.Now()
	client.Close()
	if d := time.Since(started); d > time.Second {
		t.Fatalf("Close took %s with a live association", d)
	}
}
