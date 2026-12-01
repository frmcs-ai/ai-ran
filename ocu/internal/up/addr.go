// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package up

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// splitHostPort parses an explicit IPv4 endpoint. It is kept in this
// platform-neutral file so config/address validation remains testable when the
// cgo user-plane implementation is unavailable.
func splitHostPort(spec string) (string, uint16, error) {
	host, portStr, err := net.SplitHostPort(spec)
	if err != nil || strings.TrimSpace(host) == "" {
		return "", 0, fmt.Errorf("explicit IPv4 host:port is required")
	}
	if ip := net.ParseIP(host); ip == nil || ip.To4() == nil {
		return "", 0, fmt.Errorf("explicit IPv4 host:port is required")
	}
	p, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil {
		return "", 0, fmt.Errorf("bad port %q", portStr)
	}
	if p == 0 || p > 65535 {
		return "", 0, fmt.Errorf("port %d out of range", p)
	}
	return host, uint16(p), nil
}

// HostAddrBytes parses an explicit "ip:port" bind spec into the raw
// transport-address bytes E1AP/F1AP tunnel IEs carry (4B IPv4 /
// 16B IPv6). Returns nil on empty/unparseable input or a wildcard
// bind (0.0.0.0 / ::), which is not a routable tunnel endpoint.
func HostAddrBytes(spec string) []byte {
	if spec == "" {
		return nil
	}
	host, _, err := splitHostPort(spec)
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || ip.IsUnspecified() {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		return v4
	}
	return ip.To16()
}
