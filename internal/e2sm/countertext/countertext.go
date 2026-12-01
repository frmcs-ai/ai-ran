// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package countertext is the shared name=value\n counter payload
// codec used inside E2SM-NI indication messages: the E2SM-NI
// IndicationMessage Format 1 carries an opaque NIMessage OCTET
// STRING; this DU fills it with an interface-counter snapshot in a
// deterministic, diff-friendly text form, and the Near-RT RIC
// consumer parses it back. Producer (odu/internal/e2ap/sm/ni) and
// consumer (ric/internal/e2sm/ni) both import this package so the
// schema cannot drift.
package countertext

import (
	"sort"
	"strconv"
	"strings"
)

// Encode writes a deterministic name=value\n list (names sorted).
// Returns nil for an empty map.
func Encode(m map[string]uint64) []byte {
	if len(m) == 0 {
		return nil
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n)
		b.WriteByte('=')
		b.WriteString(strconv.FormatUint(m[n], 10))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// Decode parses a name=value\n list. Malformed lines are skipped —
// the payload is observability data, not control input. Returns an
// empty (non-nil) map for empty input so callers can range freely.
func Decode(body []byte) map[string]uint64 {
	out := make(map[string]uint64)
	for _, line := range strings.Split(string(body), "\n") {
		if line == "" {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		v, err := strconv.ParseUint(line[eq+1:], 10, 64)
		if err != nil {
			continue
		}
		out[line[:eq]] = v
	}
	return out
}
