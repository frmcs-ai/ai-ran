// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build !linux

package sctp

import (
	"fmt"
	"runtime"
	"syscall"
)

func setSocketTrafficClass(syscall.RawConn, int) error {
	return fmt.Errorf("sctp: DSCP socket marking is unsupported on %s", runtime.GOOS)
}
