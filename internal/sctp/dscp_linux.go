// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux

package sctp

import (
	"fmt"
	"syscall"
)

func setSocketTrafficClass(raw syscall.RawConn, trafficClass int) error {
	var optionErr error
	if err := raw.Control(func(fd uintptr) {
		addr, err := syscall.Getsockname(int(fd))
		if err != nil {
			optionErr = fmt.Errorf("read socket family: %w", err)
			return
		}
		switch addr.(type) {
		case *syscall.SockaddrInet4:
			optionErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS, trafficClass)
		case *syscall.SockaddrInet6:
			optionErr = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_TCLASS, trafficClass)
		default:
			optionErr = fmt.Errorf("unsupported socket address family %T", addr)
		}
	}); err != nil {
		return fmt.Errorf("sctp: access socket for DSCP marking: %w", err)
	}
	if optionErr != nil {
		return fmt.Errorf("sctp: apply DSCP traffic class: %w", optionErr)
	}
	return nil
}
