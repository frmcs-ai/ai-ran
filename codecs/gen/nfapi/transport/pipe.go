// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package transport

import (
	"context"
	"errors"
	"sync"
)

// Pipe is an in-memory Link used for tests. NewPair returns two
// endpoints — Send on one delivers to Recv on the other.
type Pipe struct {
	in     chan []byte
	out    chan []byte
	closed chan struct{}
	once   sync.Once
}

// NewPair returns two Pipe endpoints connected to each other.
func NewPair() (a, b Link) {
	ab := make(chan []byte, 32)
	ba := make(chan []byte, 32)
	pa := &Pipe{in: ba, out: ab, closed: make(chan struct{})}
	pb := &Pipe{in: ab, out: ba, closed: make(chan struct{})}
	return pa, pb
}

var ErrPipeClosed = errors.New("transport.Pipe: closed")

func (p *Pipe) Send(frame []byte) error {
	select {
	case <-p.closed:
		return ErrPipeClosed
	default:
	}
	cp := make([]byte, len(frame))
	copy(cp, frame)
	select {
	case <-p.closed:
		return ErrPipeClosed
	case p.out <- cp:
		return nil
	}
}

func (p *Pipe) Recv(ctx context.Context) ([]byte, error) {
	select {
	case <-p.closed:
		return nil, ErrPipeClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	case b := <-p.in:
		return b, nil
	}
}

func (p *Pipe) Close() error {
	p.once.Do(func() { close(p.closed) })
	return nil
}
