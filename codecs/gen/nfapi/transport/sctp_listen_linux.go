// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
//go:build linux

package transport

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"sync"
	"syscall"
	"unsafe"
)

// SCTPListener accepts one-to-one SCTP associations for the P5 server
// role (the VNF side: OAI's PNF connects to us). TCP-style SCTP
// (SOCK_STREAM + IPPROTO_SCTP) — message boundaries are still
// preserved per DATA chunk; SOCK_STREAM here selects one-to-one
// association semantics with listen/accept, matching OAI's VNF socket.
type SCTPListener struct {
	fd               int
	mu               sync.Mutex
	closed           bool
	cancelR, cancelW int
}

// ListenSCTP binds addr ("host:port") and listens for one-to-one SCTP
// associations. ppid is applied as the default send PPID on accepted
// connections.
func ListenSCTP(addr string, ppid uint32, maxAssociations int) (*SCTPListener, error) {
	if maxAssociations <= 0 {
		return nil, fmt.Errorf("sctp listen: max associations must be configured and positive")
	}
	host, port, err := parseAddr(addr)
	if err != nil {
		return nil, err
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, sctpSOL)
	if err != nil {
		return nil, fmt.Errorf("sctp socket: %w", err)
	}
	if err := enableSCTPDataIO(fd); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	if err := syscall.SetsockoptInt(fd, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("sctp reuseaddr: %w", err)
	}

	// Single-stream INIT, mirroring the dial side.
	var init [8]byte
	binary.LittleEndian.PutUint16(init[0:2], 1)
	binary.LittleEndian.PutUint16(init[2:4], 1)
	binary.LittleEndian.PutUint16(init[4:6], 3)
	binary.LittleEndian.PutUint16(init[6:8], 2)
	if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd),
		uintptr(sctpSOL), uintptr(sctpInitMsg),
		uintptr(unsafe.Pointer(&init[0])), uintptr(len(init)), 0); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("setsockopt INITMSG: %w", e)
	}

	var sa syscall.RawSockaddrInet4
	sa.Family = syscall.AF_INET
	binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:], uint16(port))
	copy(sa.Addr[:], host[:])
	if _, _, e := syscall.Syscall(syscall.SYS_BIND, uintptr(fd),
		uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa)); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("sctp bind %s: %w", addr, error(e))
	}
	if err := syscall.Listen(fd, maxAssociations); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("sctp listen: %w", err)
	}
	var pipeFDs [2]int
	if err := syscall.Pipe(pipeFDs[:]); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("sctp pipe: %w", err)
	}
	l := &SCTPListener{fd: fd, cancelR: pipeFDs[0], cancelW: pipeFDs[1]}
	_ = ppid // applied per-connection in Accept
	return l, nil
}

// Accept blocks until a PNF association arrives or ctx is cancelled.
func (l *SCTPListener) Accept(ctx context.Context, ppid uint32) (*SCTPConn, error) {
	stopRelay := make(chan struct{})
	defer close(stopRelay)
	go func() {
		select {
		case <-ctx.Done():
			_, _ = syscall.Write(l.cancelW, []byte{0})
		case <-stopRelay:
		}
	}()

	type pollfd struct {
		fd      int32
		events  int16
		revents int16
	}
	fds := [2]pollfd{
		{fd: int32(l.fd), events: 0x0001 /* POLLIN */},
		{fd: int32(l.cancelR), events: 0x0001},
	}
	for {
		_, _, errno := syscall.Syscall(syscall.SYS_POLL,
			uintptr(unsafe.Pointer(&fds[0])), 2, ^uintptr(0))
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return nil, fmt.Errorf("sctp accept poll: %w", error(errno))
		}
		break
	}
	if fds[1].revents&0x0001 != 0 {
		var b [1]byte
		_, _ = syscall.Read(l.cancelR, b[:])
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, os.ErrClosed
	}

	nfd, _, err := syscall.Accept(l.fd)
	if err != nil {
		return nil, fmt.Errorf("sctp accept: %w", err)
	}
	if err := enableSCTPDataIO(nfd); err != nil {
		syscall.Close(nfd)
		return nil, err
	}

	// Default send params with PPID on the accepted association.
	var dfl [32]byte
	binary.BigEndian.PutUint32(dfl[8:12], ppid)
	if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(nfd),
		uintptr(sctpSOL), uintptr(sctpDefaultSendParam),
		uintptr(unsafe.Pointer(&dfl[0])), uintptr(len(dfl)), 0); e != 0 {
		syscall.Close(nfd)
		return nil, fmt.Errorf("setsockopt DEFAULT_SEND_PARAM: %w", e)
	}

	var pipeFDs [2]int
	if err := syscall.Pipe(pipeFDs[:]); err != nil {
		syscall.Close(nfd)
		return nil, fmt.Errorf("sctp pipe: %w", err)
	}
	return &SCTPConn{fd: nfd, ppid: ppid, cancelR: pipeFDs[0], cancelW: pipeFDs[1]}, nil
}

// Close shuts the listener down and wakes any blocked Accept.
func (l *SCTPListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	_, _ = syscall.Write(l.cancelW, []byte{0})
	syscall.Close(l.cancelR)
	syscall.Close(l.cancelW)
	return syscall.Close(l.fd)
}
