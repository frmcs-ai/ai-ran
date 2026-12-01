// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

//go:build linux

package sctp

import (
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"

	sctplib "github.com/ishidawataru/sctp"
)

func TestApplyDSCPToAcceptedSCTPConn(t *testing.T) {
	addr := &sctplib.SCTPAddr{
		IPAddrs: []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}},
		Port:    0,
	}
	socketCfg := sctplib.SocketConfig{InitMsg: sctplib.InitMsg{
		NumOstreams:  2,
		MaxInstreams: 2,
	}}
	ln, err := socketCfg.Listen("sctp", addr)
	if err != nil {
		if sctpCapabilityUnavailable(err) {
			t.Skipf("kernel SCTP unavailable: %v", err)
		}
		t.Fatal(err)
	}
	defer ln.Close()

	listenAddr, ok := ln.Addr().(*sctplib.SCTPAddr)
	if !ok {
		t.Fatalf("listener address type = %T, want *sctp.SCTPAddr", ln.Addr())
	}
	type acceptResult struct {
		conn *sctplib.SCTPConn
		err  error
	}
	acceptedCh := make(chan acceptResult, 1)
	go func() {
		conn, err := ln.AcceptSCTP()
		acceptedCh <- acceptResult{conn: conn, err: err}
	}()

	client, err := socketCfg.Dial("sctp", nil, listenAddr)
	if err != nil {
		if sctpCapabilityUnavailable(err) {
			t.Skipf("kernel SCTP unavailable: %v", err)
		}
		t.Fatal(err)
	}
	defer client.Close()
	accepted := <-acceptedCh
	if accepted.err != nil {
		t.Fatal(accepted.err)
	}
	defer accepted.conn.Close()

	dscp := uint8(46)
	if err := applyDSCPToConn(accepted.conn, &dscp); err != nil {
		t.Fatal(err)
	}
	raw, err := accepted.conn.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	got, err := readSocketTrafficClass(raw)
	if err != nil {
		t.Fatal(err)
	}
	want, err := DSCPTrafficClass(dscp)
	if err != nil {
		t.Fatal(err)
	}
	// DSCP is the upper six bits. Linux may retain or negotiate the lower
	// two ECN bits on an accepted association, so they are not part of the
	// DSCP assertion.
	if got&0xfc != want {
		t.Fatalf("accepted association DSCP bits = %d (traffic class %d), want %d", got&0xfc, got, want)
	}
}

func sctpCapabilityUnavailable(err error) bool {
	return errors.Is(err, syscall.EPROTONOSUPPORT) ||
		errors.Is(err, syscall.EAFNOSUPPORT) ||
		errors.Is(err, syscall.EPERM) ||
		errors.Is(err, syscall.EACCES)
}

func readSocketTrafficClass(raw syscall.RawConn) (int, error) {
	var (
		trafficClass int
		optionErr    error
	)
	if err := raw.Control(func(fd uintptr) {
		addr, err := syscall.Getsockname(int(fd))
		if err != nil {
			optionErr = err
			return
		}
		switch addr.(type) {
		case *syscall.SockaddrInet4:
			trafficClass, optionErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IP, syscall.IP_TOS)
		case *syscall.SockaddrInet6:
			trafficClass, optionErr = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_IPV6, syscall.IPV6_TCLASS)
		default:
			optionErr = fmt.Errorf("unsupported socket address family %T", addr)
		}
	}); err != nil {
		return 0, err
	}
	return trafficClass, optionErr
}
