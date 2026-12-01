// Copyright (c) 2026 MakeMyTechnology. All rights reserved.
package gnb

import (
	"errors"
	"os"
	"regexp"
)

// eth0.network parsing/writing — mirrors get_gnb_ip_address /
// set_gnb_ip_address in models/gnb_config.py.
//
// Format inside eth0.network (systemd-networkd):
//   Address=192.168.1.20/24
// We update only the IPv4 octets; mask is preserved.

var reAddressLine = regexp.MustCompile(`(?m)^(Address=)(\d+\.\d+\.\d+\.\d+)(/\d+)`)

func readETH0IP(path string) string {
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if m := reAddressLine.FindStringSubmatch(string(b)); m != nil {
		return m[2]
	}
	return ""
}

// updateETH0IP rewrites the Address= line atomically. Returns nil on
// success, an error if no Address line was found / the write failed.
func updateETH0IP(path, newIP string) error {
	if path == "" {
		return errors.New("empty eth0 path")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	src := string(b)
	updated := reAddressLine.ReplaceAllString(src, "${1}"+newIP+"${3}")
	if updated == src {
		return errors.New("no IP change in eth0 network file")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(updated), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
