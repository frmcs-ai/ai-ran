// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

package o1

import (
	"errors"
	"io"
	"strings"
)

// helloExchange does the NETCONF capability handshake (RFC 6241 §8.1):
// peer sends <hello>, client sends <hello>, then RPCs flow. We send
// the minimal capability set; richer caps land once individual
// modules need them.
func (c *Client) helloExchange() ([]string, error) {
	clientHello := `<?xml version="1.0" encoding="UTF-8"?>
<hello xmlns="urn:ietf:params:xml:ns:netconf:base:1.0">
  <capabilities>
    <capability>urn:ietf:params:netconf:base:1.0</capability>
    <capability>urn:ietf:params:netconf:capability:notification:1.0</capability>
  </capabilities>
</hello>`
	if err := c.writeFrame(clientHello); err != nil {
		return nil, err
	}

	frame, err := c.readUntilEOM()
	if err != nil {
		return nil, err
	}
	caps := extractCapabilities(frame)
	if len(caps) == 0 {
		return nil, errors.New("o1/hello: empty capability list from peer")
	}
	return caps, nil
}

// readUntilEOM reads one ]]>]]>-terminated frame off the SSH stdout.
// Used only during Hello — once the reader goroutine is running it
// owns the stdout pipe.
func (c *Client) readUntilEOM() (string, error) {
	c.mu.Lock()
	r := c.stdout
	c.mu.Unlock()
	if r == nil {
		return "", errors.New("o1/hello: no stdout")
	}
	const eom = "]]>]]>"
	var buf strings.Builder
	tmp := make([]byte, 4<<10)
	for {
		n, err := r.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
			s := buf.String()
			if i := strings.Index(s, eom); i >= 0 {
				return strings.TrimSpace(s[:i]), nil
			}
		}
		if err != nil {
			if err == io.EOF && buf.Len() > 0 {
				return strings.TrimSpace(buf.String()), nil
			}
			return "", err
		}
	}
}

// extractCapabilities lifts every <capability>…</capability> body out
// of the peer Hello. Tolerant of whitespace and minimal namespace
// fuss — full XML decode is overkill at this layer.
func extractCapabilities(frame string) []string {
	var out []string
	rest := frame
	for {
		i := strings.Index(rest, "<capability>")
		if i < 0 {
			return out
		}
		rest = rest[i+len("<capability>"):]
		j := strings.Index(rest, "</capability>")
		if j < 0 {
			return out
		}
		c := strings.TrimSpace(rest[:j])
		if c != "" {
			out = append(out, c)
		}
		rest = rest[j+len("</capability>"):]
	}
}
