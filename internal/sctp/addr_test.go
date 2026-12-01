// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package sctp

import "testing"

func TestParseAddrsIPv4(t *testing.T) {
	a, err := parseAddrs([]string{"1.2.3.4:62"})
	if err != nil {
		t.Fatalf("parseAddrs: %v", err)
	}
	if a.Port != 62 {
		t.Errorf("port=%d, want 62", a.Port)
	}
	if len(a.IPAddrs) != 1 || a.IPAddrs[0].IP.String() != "1.2.3.4" {
		t.Errorf("ips=%v", a.IPAddrs)
	}
}

func TestParseAddrsIPv4MultiHomed(t *testing.T) {
	a, err := parseAddrs([]string{"1.2.3.4,5.6.7.8:62"})
	if err != nil {
		t.Fatalf("parseAddrs: %v", err)
	}
	if len(a.IPAddrs) != 2 {
		t.Errorf("want 2 IPs, got %v", a.IPAddrs)
	}
}

func TestParseAddrsIPv6(t *testing.T) {
	a, err := parseAddrs([]string{"[2001:db8::1]:62"})
	if err != nil {
		t.Fatalf("parseAddrs: %v", err)
	}
	if len(a.IPAddrs) != 1 {
		t.Errorf("want 1 IP, got %v", a.IPAddrs)
	}
}

func TestParseAddrsMultiSpecPortMismatch(t *testing.T) {
	_, err := parseAddrs([]string{"1.2.3.4:62", "5.6.7.8:63"})
	if err == nil {
		t.Fatalf("expected mismatched-port error")
	}
}

func TestParsePortStrict(t *testing.T) {
	// strconv.Atoi rejects trailing garbage where fmt.Sscanf would not.
	if _, err := parsePort("62foo"); err == nil {
		t.Fatalf("expected parse error on '62foo'")
	}
	if _, err := parsePort("0"); err == nil {
		t.Fatalf("expected range error on '0'")
	}
	if _, err := parsePort("65536"); err == nil {
		t.Fatalf("expected range error on '65536'")
	}
	if v, err := parsePort("62"); err != nil || v != 62 {
		t.Errorf("parsePort(62) = %d, %v", v, err)
	}
}
