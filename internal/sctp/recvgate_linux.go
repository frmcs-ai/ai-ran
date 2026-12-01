// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux && !386

package sctp

import (
	"errors"
	"fmt"
	"sync"
	"syscall"

	sctplib "github.com/ishidawataru/sctp"
	"golang.org/x/sys/unix"
)

// errRecvInterrupted is returned by recvFragment when the gate was closed:
// the owner is stopping and the association's state is irrelevant.
var errRecvInterrupted = errors.New("sctp: receive interrupted by close")

// recvGate makes an association's receive interruptible.
//
// The library receives with a blocking recvmsg(2) on a raw descriptor that
// is not registered with the Go poller. Closing the connection does not
// wake a thread parked there when the peer cannot complete the SCTP
// shutdown handshake: on 2026-09-10 the O-CU-UP's E2 read loop sat in
// recvmsg for over a minute after the Near-RT RIC restarted, so Client.Close
// waited on it and SIGTERM ended in a SIGKILL for every NF. The gate waits
// with poll(2) on the descriptor and a wake pipe, and receives with
// MSG_DONTWAIT so only the receive is non-blocking; sends keep the
// descriptor's blocking behaviour.
type recvGate struct {
	mu   sync.Mutex
	fd   int
	wake [2]int
}

func newRecvGate(conn *sctplib.SCTPConn) (*recvGate, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return nil, fmt.Errorf("sctp: connection descriptor: %w", err)
	}
	g := &recvGate{fd: -1, wake: [2]int{-1, -1}}
	if err := raw.Control(func(fd uintptr) { g.fd = int(fd) }); err != nil {
		return nil, fmt.Errorf("sctp: connection descriptor: %w", err)
	}
	if err := unix.Pipe2(g.wake[:], unix.O_CLOEXEC|unix.O_NONBLOCK); err != nil {
		return nil, fmt.Errorf("sctp: receive wake pipe: %w", err)
	}
	return g, nil
}

// wait blocks until the descriptor is readable (nil) or the gate was
// closed (errRecvInterrupted).
func (g *recvGate) wait() error {
	g.mu.Lock()
	fd, wake := g.fd, g.wake[0]
	g.mu.Unlock()
	if wake < 0 {
		return errRecvInterrupted
	}
	for {
		fds := []unix.PollFd{
			{Fd: int32(fd), Events: unix.POLLIN},
			{Fd: int32(wake), Events: unix.POLLIN},
		}
		if _, err := unix.Poll(fds, -1); err != nil {
			if errors.Is(err, unix.EINTR) {
				continue
			}
			return err
		}
		if fds[1].Revents != 0 {
			return errRecvInterrupted
		}
		if fds[0].Revents != 0 {
			return nil
		}
	}
}

// close wakes a receiver parked in wait; later waits return at once.
func (g *recvGate) close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.wake[1] >= 0 {
		_, _ = unix.Write(g.wake[1], []byte{1})
	}
}

// release frees the pipe once the receiver has stopped using the gate.
// A close after release is a no-op: the descriptors are gone, never reused
// through this gate.
func (g *recvGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for i, fd := range g.wake {
		if fd >= 0 {
			_ = unix.Close(fd)
			g.wake[i] = -1
		}
	}
}

// recvFragment receives one SCTP fragment through the gate.
func recvFragment(g *recvGate, payload []byte) (int, *sctplib.SndRcvInfo, bool, error) {
	oob := make([]byte, syscall.CmsgSpace(sndRcvInfoSize))
	for {
		if err := g.wait(); err != nil {
			return 0, nil, false, err
		}
		g.mu.Lock()
		fd := g.fd
		g.mu.Unlock()
		n, oobn, flags, _, err := syscall.Recvmsg(fd, payload, oob, syscall.MSG_DONTWAIT)
		if err != nil {
			if errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
				// Readiness was consumed elsewhere or the call was
				// interrupted: wait again.
				continue
			}
			return n, nil, false, err
		}
		if n == 0 && oobn == 0 {
			return 0, nil, false, errEOF
		}
		if flags&sctplib.MSG_NOTIFICATION != 0 {
			return 0, nil, false, syscall.EPROTO
		}
		info, err := parseSndRcvInfo(oob[:oobn])
		if err != nil {
			return 0, nil, false, err
		}
		return n, info, flags&syscall.MSG_EOR != 0, nil
	}
}
