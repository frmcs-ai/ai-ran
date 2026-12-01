package runobs

import (
	"sort"
	"strings"
)

// The local console has no SMO topology. Only explicitly pinned fixture field
// namespaces and assigned dissectors may suggest protocols before decoding.
// Never infer an interface from a stream name, port, filename or prose coverage.
func fixtureProtocols(stream Stream) []string {
	seen := map[string]bool{}
	for _, fixture := range stream.ValidationFixtures {
		for field := range fixture.ExpectedFields {
			if protocol, _, ok := strings.Cut(field, "."); ok && decoderFieldPattern.MatchString(protocol) {
				seen[protocol] = true
			}
		}
	}
	result := []string{}
	for protocol := range seen {
		result = append(result, protocol)
	}
	sort.Strings(result)
	return result
}
