// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package confcheck validates gNB binary configs and reconciles the
// endpoints they share. A DU that dials the wrong F1 or E2 address,
// or a CU whose F1 listener disagrees with the DU's target, otherwise
// fails silently — the SCTP dial just never completes and the fault
// surfaces only as "association never came up". This package turns
// those into explicit, pre-flight config errors.
//
// It is pure (no config-package imports) so it can be unit-tested and
// reused by both the standalone gnbcheck tool and any binary that
// wants to self-validate at startup — callers pass plain strings.
package confcheck

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Severity levels for an Issue.
const (
	SevError   = "error"
	SevWarning = "warning"
)

// Issue is one validation finding.
type Issue struct {
	Severity string
	Scope    string // where it was found, e.g. "du.f1.cu"
	Msg      string
}

func (i Issue) String() string {
	return fmt.Sprintf("[%s] %s: %s", i.Severity, i.Scope, i.Msg)
}

// Report is an ordered set of issues.
type Report []Issue

func (r Report) err(scope, format string, a ...any) Report {
	return append(r, Issue{SevError, scope, fmt.Sprintf(format, a...)})
}
func (r Report) warn(scope, format string, a ...any) Report {
	return append(r, Issue{SevWarning, scope, fmt.Sprintf(format, a...)})
}

// HasErrors reports whether any issue is an error (vs warning).
func (r Report) HasErrors() bool {
	for _, i := range r {
		if i.Severity == SevError {
			return true
		}
	}
	return false
}

// hostPort is a parsed endpoint. host=="" means a wildcard bind.
type hostPort struct {
	host string
	port int
}

func parseHostPort(addr string) (hostPort, error) {
	h, p, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return hostPort{}, fmt.Errorf("not host:port: %w", err)
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return hostPort{}, fmt.Errorf("port %q out of range 1..65535", p)
	}
	return hostPort{host: h, port: port}, nil
}

// isWildcardHost reports whether a listener host accepts connections
// on any local interface (empty, 0.0.0.0, or ::).
func isWildcardHost(h string) bool {
	return h == "" || h == "0.0.0.0" || h == "::"
}

// ValidateAddr checks that addr is a well-formed host:port. required
// controls whether an empty addr is an error or silently ok.
func ValidateAddr(scope, addr string, required bool) Report {
	var r Report
	if strings.TrimSpace(addr) == "" {
		if required {
			return r.err(scope, "address is empty but required")
		}
		return r
	}
	if _, err := parseHostPort(addr); err != nil {
		return r.err(scope, "%v (got %q)", err, addr)
	}
	return r
}

// ValidateAddrs validates a list of dial targets when the peer
// config isn't available to reconcile against — every entry must be
// a well-formed host:port, and a required list must be non-empty.
func ValidateAddrs(scope string, addrs []string, required bool) Report {
	var r Report
	if len(addrs) == 0 {
		if required {
			return r.err(scope, "no targets configured")
		}
		return r
	}
	for _, a := range addrs {
		if _, err := parseHostPort(a); err != nil {
			r = r.err(scope, "%v (got %q)", err, a)
		}
	}
	return r
}

// ReconcileDial checks that a dialer's targets can actually reach a
// listener: at least one target must share the listener's port, and
// when the listener binds a concrete host, a same-port target should
// address that host (mismatch → warning, since NAT/routing may still
// bridge them). An empty listener means the peer isn't configured to
// listen — an error, since the dialer will never connect.
func ReconcileDial(dialScope string, targets []string,
	listenScope, listenAddr string) Report {
	var r Report

	lp, err := parseHostPort(listenAddr)
	if strings.TrimSpace(listenAddr) == "" {
		return r.err(dialScope,
			"targets %v but %s has no listener configured", targets, listenScope)
	}
	if err != nil {
		return r.err(listenScope, "listener %v (got %q)", err, listenAddr)
	}
	if len(targets) == 0 {
		return r.err(dialScope, "no dial targets configured for %s listener %s",
			listenScope, listenAddr)
	}

	var samePort []hostPort
	for _, t := range targets {
		tp, perr := parseHostPort(t)
		if perr != nil {
			r = r.err(dialScope, "%v (got %q)", perr, t)
			continue
		}
		if tp.port == lp.port {
			samePort = append(samePort, tp)
		}
	}
	if len(samePort) == 0 {
		return r.err(dialScope,
			"no target matches %s listener port %d (targets %v)",
			listenScope, lp.port, targets)
	}
	// Host reconciliation only matters when the listener binds a
	// concrete address.
	if !isWildcardHost(lp.host) {
		for _, tp := range samePort {
			if tp.host == lp.host || isLoopbackPair(tp.host, lp.host) {
				return r // a target addresses the listener host exactly
			}
		}
		r = r.warn(dialScope,
			"targets reach port %d but none address %s host %q "+
				"(ok only if NAT/routing bridges them)",
			lp.port, listenScope, lp.host)
	}
	return r
}

// isLoopbackPair treats 127.0.0.1 / ::1 / localhost as mutually
// reachable so a loopback dev deployment doesn't warn.
func isLoopbackPair(a, b string) bool {
	return isLoopback(a) && isLoopback(b)
}

func isLoopback(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}
