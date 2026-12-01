// SPDX-License-Identifier: Apache-2.0

//go:build !linux

package sctp

import (
	"errors"

	sctplib "github.com/ishidawataru/sctp"
)

// acceptGate is a no-op off Linux, where the library cannot listen at all;
// it keeps the server buildable for configuration/unit tests.
type acceptGate struct{}

var errAcceptGateClosed = errors.New("sctp: listener closed")

func newAcceptGate(*sctplib.SCTPListener) (*acceptGate, error) { return &acceptGate{}, nil }
func (*acceptGate) wait() error                                { return nil }
func (*acceptGate) close()                                     {}
func (*acceptGate) release()                                   {}
func retryAccept(error) bool                                   { return false }
