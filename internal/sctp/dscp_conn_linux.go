// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux

package sctp

import (
	"fmt"

	sctplib "github.com/ishidawataru/sctp"
)

func applyDSCPToConn(conn *sctplib.SCTPConn, dscp *uint8) error {
	if dscp == nil {
		return nil
	}
	if conn == nil {
		return fmt.Errorf("sctp: apply DSCP to nil association")
	}
	trafficClass, err := DSCPTrafficClass(*dscp)
	if err != nil {
		return err
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return fmt.Errorf("sctp: access accepted association for DSCP marking: %w", err)
	}
	return setSocketTrafficClass(raw, trafficClass)
}
