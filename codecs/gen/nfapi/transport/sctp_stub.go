// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
//go:build !linux

package transport

import (
	"context"
	"errors"
)

// ErrSCTPUnsupported is returned by every SCTP entry point on
// platforms without a kernel SCTP stack. The SCTP transport is
// Linux-only; these stubs exist so cross-platform packages that
// reference it still compile (and their non-SCTP tests run) on
// development hosts.
var ErrSCTPUnsupported = errors.New("transport: sctp unsupported on this platform")

// SCTPConn stub — see sctp_linux.go for the real implementation.
type SCTPConn struct{}

func Dial(addr string, ppid uint32) (*SCTPConn, error)       { return nil, ErrSCTPUnsupported }
func (c *SCTPConn) Send(frame []byte) error                  { return ErrSCTPUnsupported }
func (c *SCTPConn) Recv(ctx context.Context) ([]byte, error) { return nil, ErrSCTPUnsupported }
func (c *SCTPConn) Close() error                             { return nil }

// SCTPListener stub — see sctp_listen_linux.go.
type SCTPListener struct{}

func ListenSCTP(addr string, ppid uint32, maxAssociations int) (*SCTPListener, error) {
	return nil, ErrSCTPUnsupported
}
func (l *SCTPListener) Accept(ctx context.Context, ppid uint32) (*SCTPConn, error) {
	return nil, ErrSCTPUnsupported
}
func (l *SCTPListener) Close() error { return nil }
