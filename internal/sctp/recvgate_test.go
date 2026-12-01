// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux && !386

package sctp

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// pairGate builds a gate over one end of a connected socket pair. The gate
// only needs a descriptor; a Unix stream socket exercises the wait and
// the receive without SCTP.
func pairGate(t *testing.T) (*recvGate, int) {
	t.Helper()
	fds, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	g := &recvGate{fd: fds[0], wake: [2]int{-1, -1}}
	if err := unix.Pipe2(g.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.release(); unix.Close(fds[0]); unix.Close(fds[1]) })
	return g, fds[1]
}

func TestRecvGateCloseInterruptsAParkedReceive(t *testing.T) {
	g, _ := pairGate(t)
	done := make(chan error, 1)
	go func() {
		_, _, _, err := recvFragment(g, make([]byte, 64))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("receive returned before close: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	g.close()
	select {
	case err := <-done:
		if !errors.Is(err, errRecvInterrupted) {
			t.Fatalf("interrupted receive returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("close did not wake the parked receive")
	}
	// After the receiver is done the pipe can go; a later close is harmless.
	g.release()
	g.close()
	if _, _, _, err := recvFragment(g, make([]byte, 64)); !errors.Is(err, errRecvInterrupted) {
		t.Fatalf("receive after release returned %v", err)
	}
}

func TestRecvGateDeliversDataAndEOF(t *testing.T) {
	g, peer := pairGate(t)
	if _, err := unix.Write(peer, []byte("frame")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	n, info, _, err := recvFragment(g, buf)
	if err != nil || n != 5 || string(buf[:n]) != "frame" || info != nil {
		t.Fatalf("n=%d info=%v err=%v", n, info, err)
	}
	if err := unix.Shutdown(peer, unix.SHUT_WR); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := recvFragment(g, buf); !errors.Is(err, errEOF) {
		t.Fatalf("peer shutdown returned %v", err)
	}
}
