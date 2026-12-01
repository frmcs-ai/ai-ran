// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
//
// Package transport — pluggable transport for nFAPI frames.
//
// P5 runs over SCTP per SCF 222.10.04 §4.2; P7 typically over UDP
// for low overhead. The Link interface hides both so the FSM / codec
// packages can be tested with in-memory pipes.
package transport

import "context"

// Link is a bidirectional message-oriented transport.
//
// Send writes one frame atomically. Recv blocks until a frame arrives
// or ctx is done.
type Link interface {
	Send(frame []byte) error
	Recv(ctx context.Context) ([]byte, error)
	Close() error
}
