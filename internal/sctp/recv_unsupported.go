// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !linux || 386

package sctp

import (
	"errors"

	sctplib "github.com/ishidawataru/sctp"
)

var errRecvInterrupted = errors.New("sctp: receive interrupted by close")

// The pinned library only implements SCTP sockets on Linux. Keep other targets
// buildable for configuration/unit tests; any real read already returns the
// library's unsupported-platform error.
type recvGate struct{ conn *sctplib.SCTPConn }

func newRecvGate(conn *sctplib.SCTPConn) (*recvGate, error) { return &recvGate{conn: conn}, nil }
func (*recvGate) close()                                       {}
func (*recvGate) release()                                     {}

func recvFragment(g *recvGate, payload []byte) (int, *sctplib.SndRcvInfo, bool, error) {
	n, info, err := g.conn.SCTPRead(payload)
	return n, info, true, err
}
