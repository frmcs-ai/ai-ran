// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !linux

package sctp

import (
	"fmt"
	"runtime"

	sctplib "github.com/ishidawataru/sctp"
)

func applyDSCPToConn(_ *sctplib.SCTPConn, dscp *uint8) error {
	if dscp == nil {
		return nil
	}
	return fmt.Errorf("sctp: accepted-association DSCP marking is unsupported on %s", runtime.GOOS)
}
