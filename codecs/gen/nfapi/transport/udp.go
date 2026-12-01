// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package transport

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
)

// UDP is a Link over UDP datagrams — suitable for P7, which is
// slot-timed and tolerant to loss (real deployments often use it).
type UDP struct {
	conn   *net.UDPConn
	peer   *net.UDPAddr
	mu     sync.Mutex
	closed bool
}

// DialUDP opens a UDP socket bound to the given local address and
// connects it to peer (so Read returns only datagrams from peer).
func DialUDP(local, peer string) (*UDP, error) {
	la, err := net.ResolveUDPAddr("udp", local)
	if err != nil {
		return nil, err
	}
	pa, err := net.ResolveUDPAddr("udp", peer)
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp", la, pa)
	if err != nil {
		return nil, err
	}
	return &UDP{conn: c, peer: pa}, nil
}

func (u *UDP) Send(frame []byte) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return os.ErrClosed
	}
	if len(frame) == 0 {
		return errors.New("udp: empty send")
	}
	n, err := u.conn.Write(frame)
	if err != nil {
		return err
	}
	if n != len(frame) {
		return errors.New("udp: short write")
	}
	return nil
}

func (u *UDP) Recv(ctx context.Context) ([]byte, error) {
	// Use a goroutine to cancel on ctx; the current implementation
	// returns when the UDP socket gets a datagram or is closed.
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			u.conn.SetReadDeadline(timeNow())
		case <-done:
		}
	}()
	buf := make([]byte, 65536)
	n, err := u.conn.Read(buf)
	close(done)
	if err != nil {
		return nil, err
	}
	return buf[:n], nil
}

func (u *UDP) Close() error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return nil
	}
	u.closed = true
	return u.conn.Close()
}
