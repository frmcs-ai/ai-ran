// SPDX-License-Identifier: Apache-2.0

//go:build linux

package sctp

import (
	"errors"
	"fmt"
	"syscall"

	sctplib "github.com/ishidawataru/sctp"
	"golang.org/x/sys/unix"
)

// acceptGate makes a listener's accept interruptible.
//
// The SCTP library accepts with a plain blocking accept4(2) on a raw
// descriptor that is not registered with the Go poller, and its Close is a
// shutdown(2)+close(2) pair: neither wakes a thread parked in accept4 (the
// O-CU-CP goroutine dump of 2026-09-08 shows the accept loop still inside
// syscall.accept4 after Close, with Close waiting on the loop's WaitGroup).
// The gate switches the listening descriptor to non-blocking and waits with
// poll(2) on it and on a wake pipe; Close writes to the pipe, and the loop
// returns instead of parking in the kernel.
type acceptGate struct {
	fd   int
	wake [2]int
}

var errAcceptGateClosed = errors.New("sctp: listener closed")

func newAcceptGate(ln *sctplib.SCTPListener) (*acceptGate, error) {
	rc, err := ln.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("sctp: listener descriptor: %w", err)
	}
	g := &acceptGate{fd: -1, wake: [2]int{-1, -1}}
	if err := rc.Control(func(fd uintptr) { g.fd = int(fd) }); err != nil {
		return nil, fmt.Errorf("sctp: listener descriptor: %w", err)
	}
	if err := unix.SetNonblock(g.fd, true); err != nil {
		return nil, fmt.Errorf("sctp: listener non-blocking: %w", err)
	}
	if err := unix.Pipe2(g.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		return nil, fmt.Errorf("sctp: listener wake pipe: %w", err)
	}
	return g, nil
}

// wait blocks until the listener has a pending association (nil) or the
// gate was closed (errAcceptGateClosed).
func (g *acceptGate) wait() error {
	for {
		fds := []unix.PollFd{
			{Fd: int32(g.fd), Events: unix.POLLIN},
			{Fd: int32(g.wake[0]), Events: unix.POLLIN},
		}
		if _, err := unix.Poll(fds, -1); err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		if fds[1].Revents != 0 {
			return errAcceptGateClosed
		}
		if fds[0].Revents&(unix.POLLERR|unix.POLLHUP|unix.POLLNVAL) != 0 {
			return errAcceptGateClosed
		}
		if fds[0].Revents&unix.POLLIN != 0 {
			return nil
		}
	}
}

// retryAccept reports whether a non-blocking accept4 came back empty
// (readiness was consumed by another accept or the pending association
// went away) and the loop should wait again.
func retryAccept(err error) bool {
	return errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.ECONNABORTED)
}

// close wakes a waiting accept loop and releases the pipe.
func (g *acceptGate) close() {
	if g.wake[1] >= 0 {
		_, _ = unix.Write(g.wake[1], []byte{1})
	}
}

func (g *acceptGate) release() {
	for i, fd := range g.wake {
		if fd >= 0 {
			_ = unix.Close(fd)
			g.wake[i] = -1
		}
	}
}
