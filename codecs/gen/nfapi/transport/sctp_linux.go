// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
//go:build linux

package transport

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"sync"
	"syscall"
	"unsafe"
)

const (
	sctpSOL              = 132
	sctpInitMsg          = 2
	sctpEvents           = 11
	sctpDefaultSendParam = 10
)

// SCTPConn is a one-to-one SCTP association suitable for P5.
// The socket is opened in SOCK_SEQPACKET mode so each Send/Recv pair
// preserves nFAPI message boundaries (SOCK_STREAM would risk two P5
// frames being read as one or vice-versa).
type SCTPConn struct {
	fd     int
	ppid   uint32
	mu     sync.Mutex
	closed bool
	// cancelPipe is used by Close / ctx-cancelling Recv to wake a
	// blocked syscall.Read. Reading the pipe's read-end alongside fd
	// via poll lets us unblock deterministically without racing on
	// SetDeadline-style tricks.
	cancelR, cancelW int
}

func enableSCTPDataIO(fd int) error {
	var events [14]byte
	events[0] = 1 // sctp_data_io_event
	if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd),
		uintptr(sctpSOL), uintptr(sctpEvents),
		uintptr(unsafe.Pointer(&events[0])), uintptr(len(events)), 0); e != 0 {
		return fmt.Errorf("setsockopt SCTP_EVENTS: %w", e)
	}
	return nil
}

// Dial connects to addr ("host:port") via SCTP with the given PPID.
func Dial(addr string, ppid uint32) (*SCTPConn, error) {
	host, port, err := parseAddr(addr)
	if err != nil {
		return nil, err
	}
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_SEQPACKET, sctpSOL)
	if err != nil {
		return nil, fmt.Errorf("sctp socket: %w", err)
	}
	if err := enableSCTPDataIO(fd); err != nil {
		syscall.Close(fd)
		return nil, err
	}

	// Send single-stream INIT (minimal viable).
	var init [8]byte
	binary.LittleEndian.PutUint16(init[0:2], 1) // sinit_num_ostreams
	binary.LittleEndian.PutUint16(init[2:4], 1) // sinit_max_instreams
	binary.LittleEndian.PutUint16(init[4:6], 3) // sinit_max_attempts
	binary.LittleEndian.PutUint16(init[6:8], 2) // sinit_max_init_timeo
	if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd),
		uintptr(sctpSOL), uintptr(sctpInitMsg),
		uintptr(unsafe.Pointer(&init[0])), uintptr(len(init)), 0); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("setsockopt INITMSG: %w", e)
	}

	// Default send params with PPID.
	var dfl [32]byte
	binary.BigEndian.PutUint32(dfl[8:12], ppid)
	if _, _, e := syscall.Syscall6(syscall.SYS_SETSOCKOPT, uintptr(fd),
		uintptr(sctpSOL), uintptr(sctpDefaultSendParam),
		uintptr(unsafe.Pointer(&dfl[0])), uintptr(len(dfl)), 0); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("setsockopt DEFAULT_SEND_PARAM: %w", e)
	}

	var sa syscall.RawSockaddrInet4
	sa.Family = syscall.AF_INET
	binary.BigEndian.PutUint16((*[2]byte)(unsafe.Pointer(&sa.Port))[:], uint16(port))
	copy(sa.Addr[:], host[:])
	if _, _, e := syscall.Syscall(syscall.SYS_CONNECT, uintptr(fd),
		uintptr(unsafe.Pointer(&sa)), unsafe.Sizeof(sa)); e != 0 {
		syscall.Close(fd)
		return nil, fmt.Errorf("sctp connect %s:%d: %w",
			net.IP(host[:]).String(), port, error(e))
	}
	var pipeFDs [2]int
	if err := syscall.Pipe(pipeFDs[:]); err != nil {
		syscall.Close(fd)
		return nil, fmt.Errorf("sctp pipe: %w", err)
	}
	return &SCTPConn{fd: fd, ppid: ppid, cancelR: pipeFDs[0], cancelW: pipeFDs[1]}, nil
}

func parseAddr(addr string) ([4]byte, int, error) {
	var ip4 [4]byte
	h, p, err := net.SplitHostPort(addr)
	if err != nil {
		return ip4, 0, fmt.Errorf("sctp: bad host %q", addr)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		return ip4, 0, fmt.Errorf("sctp: bad port %q", p)
	}
	ip := net.ParseIP(h)
	if ip == nil {
		return ip4, 0, fmt.Errorf("sctp: bad ip %q", h)
	}
	v4 := ip.To4()
	if v4 == nil {
		return ip4, 0, errors.New("sctp: IPv6 not supported by this shim")
	}
	copy(ip4[:], v4)
	return ip4, port, nil
}

func (c *SCTPConn) Send(frame []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return os.ErrClosed
	}
	if len(frame) == 0 {
		return errors.New("sctp: empty send")
	}
	n, err := syscall.Write(c.fd, frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return fmt.Errorf("sctp: short write %d/%d", n, len(frame))
	}
	return nil
}

func (c *SCTPConn) Recv(ctx context.Context) ([]byte, error) {
	/* Arm an interruption on ctx cancellation: a goroutine writes to
	 * cancelW when ctx fires, which wakes the poll() below. */
	stopRelay := make(chan struct{})
	defer close(stopRelay)
	go func() {
		select {
		case <-ctx.Done():
			_, _ = syscall.Write(c.cancelW, []byte{0})
		case <-stopRelay:
		}
	}()

	/* poll(2) on {fd, cancelR}; whichever fires first drives the
	 * outcome. */
	type pollfd struct {
		fd      int32
		events  int16
		revents int16
	}
	fds := [2]pollfd{
		{fd: int32(c.fd), events: 0x0001 /* POLLIN */},
		{fd: int32(c.cancelR), events: 0x0001},
	}
	for {
		fds[0].revents = 0
		fds[1].revents = 0
		n, _, errno := syscall.Syscall(syscall.SYS_POLL,
			uintptr(unsafe.Pointer(&fds[0])), 2, ^uintptr(0))
		if errno == syscall.EINTR {
			continue
		}
		if errno != 0 {
			return nil, fmt.Errorf("sctp poll: %w", error(errno))
		}
		_ = n
		if fds[1].revents&0x0001 != 0 {
			// Drain the cancellation byte and decide why it fired.
			var b [1]byte
			_, _ = syscall.Read(c.cancelR, b[:])
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			c.mu.Lock()
			closed := c.closed
			c.mu.Unlock()
			if closed {
				return nil, os.ErrClosed
			}
			// Spurious wake: a PREVIOUS Recv's relay goroutine lost
			// the stopRelay race after its ctx was cancelled and
			// wrote a stale byte. Nothing is actually cancelled or
			// closed — poll again.
			continue
		}
		break
	}
	buf := make([]byte, 65536)
	oob := make([]byte, syscall.CmsgSpace(32))
	nr, oobn, flags, _, err := syscall.Recvmsg(c.fd, buf, oob, 0)
	if err != nil {
		return nil, err
	}
	// A zero-byte read after poll(POLLIN) is an orderly peer shutdown,
	// not an empty SCTP user message. Propagate EOF so the P5 session
	// terminates instead of repeatedly decoding a zero-length frame.
	if nr == 0 {
		return nil, io.EOF
	}
	if flags&syscall.MSG_EOR == 0 || flags&syscall.MSG_TRUNC != 0 {
		return nil, errors.New("sctp: inbound DATA chunk is incomplete or truncated")
	}
	messages, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil {
		return nil, fmt.Errorf("sctp: parse inbound metadata: %w", err)
	}
	var inboundPPID *uint32
	for _, message := range messages {
		if message.Header.Level == sctpSOL && message.Header.Type == 1 && len(message.Data) >= 12 {
			value := binary.BigEndian.Uint32(message.Data[8:12])
			inboundPPID = &value
			break
		}
	}
	if inboundPPID == nil {
		return nil, errors.New("sctp: inbound DATA is missing sndrcv PPID metadata")
	}
	if *inboundPPID != c.ppid {
		return nil, fmt.Errorf("sctp: inbound PPID %d does not match configured PPID %d", *inboundPPID, c.ppid)
	}
	return buf[:nr], nil
}

func (c *SCTPConn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	/* Wake any blocked Recv before closing fd. */
	_, _ = syscall.Write(c.cancelW, []byte{0})
	syscall.Close(c.cancelR)
	syscall.Close(c.cancelW)
	return syscall.Close(c.fd)
}
