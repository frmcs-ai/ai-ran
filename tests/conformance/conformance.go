// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Package conformance is the canonical PDU round-trip test harness for
// the mmt-studio-gnb codec stack. It exercises every protocol the repo
// generates a codec for against fixed wire vectors:
//
//   - **Decode → reencode → byte-compare** validates that our codec
//     is a faithful pre-image of the spec, not just self-consistent.
//   - **Decode → field assertions** validates that the structured
//     view contains the expected IEs at the expected codepoints.
//
// Each test case carries a tag identifying its origin (e.g.
// "asn1c-reference", "3gpp-test-vector", "wireshark-pcap"); when a
// roundtrip diverges, the tag points at the canonical source so the
// triage path is short.
//
// The harness is built as a Go package so it runs under `go test`
// without external dependencies. TTCN-3 conformance suites for F1AP /
// E2AP / NGAP can be wired in as separate processes later; this
// harness covers the same surface for CI/dev iteration where the
// TTCN toolchain is too heavyweight.
package conformance

import (
	"bytes"
	"encoding/hex"
	"fmt"
)

// Case is one round-trip test vector. Either Decoder + Encoder are
// supplied (full round-trip) or just Decoder (decode-only sanity).
type Case struct {
	// Name is the test label printed on failure.
	Name string
	// Tag identifies the wire vector's origin (asn1c, 3gpp, wireshark, ...).
	Tag string
	// Protocol — "f1ap", "e2ap", "ngap", "rrc", etc.
	Protocol string
	// PDU — "F1SetupRequest", "RICsubscriptionRequest", ...
	PDU string
	// HexBytes — the canonical wire encoding.
	HexBytes string
	// Decoder unmarshals a fresh receiver from the hex bytes; returns
	// the receiver and any error.
	Decoder func(b []byte) (any, error)
	// Encoder marshals the decoded value back to bytes. Optional —
	// when nil, only the decode is checked.
	Encoder func(v any) ([]byte, error)
	// Asserter runs structural assertions on the decoded value.
	// Optional — when nil, only the byte round-trip is enforced.
	Asserter func(v any) error
}

// Result captures the outcome of one Case.
type Result struct {
	Case      *Case
	Decoded   bool
	Encoded   bool
	Roundtrip bool
	Asserted  bool
	Err       error
}

func (r Result) String() string {
	if r.Err != nil {
		return fmt.Sprintf("FAIL [%s/%s] %s: %v", r.Case.Protocol, r.Case.PDU, r.Case.Name, r.Err)
	}
	return fmt.Sprintf("PASS [%s/%s] %s", r.Case.Protocol, r.Case.PDU, r.Case.Name)
}

// Run executes one Case and returns its Result. Roundtrip failures
// emit a unified diff of expected vs. actual bytes in the error.
func Run(c *Case) Result {
	r := Result{Case: c}
	wire, err := hex.DecodeString(c.HexBytes)
	if err != nil {
		r.Err = fmt.Errorf("decode hex: %w", err)
		return r
	}
	dec, err := c.Decoder(wire)
	if err != nil {
		r.Err = fmt.Errorf("decode: %w", err)
		return r
	}
	r.Decoded = true
	if c.Asserter != nil {
		if err := c.Asserter(dec); err != nil {
			r.Err = fmt.Errorf("assert: %w", err)
			return r
		}
		r.Asserted = true
	}
	if c.Encoder != nil {
		re, err := c.Encoder(dec)
		if err != nil {
			r.Err = fmt.Errorf("encode: %w", err)
			return r
		}
		r.Encoded = true
		if !bytes.Equal(re, wire) {
			r.Err = fmt.Errorf("roundtrip mismatch:\n  want: %s\n  got:  %s",
				hex.EncodeToString(wire), hex.EncodeToString(re))
			return r
		}
		r.Roundtrip = true
	}
	return r
}

// RunAll executes every case in `cases` and returns the per-case
// results.
func RunAll(cases []Case) []Result {
	out := make([]Result, len(cases))
	for i := range cases {
		out[i] = Run(&cases[i])
	}
	return out
}

// Summary aggregates the per-case results into a header line that
// reads cleanly in CI logs.
func Summary(results []Result) string {
	var pass, fail int
	for _, r := range results {
		if r.Err == nil {
			pass++
		} else {
			fail++
		}
	}
	return fmt.Sprintf("conformance: %d/%d passed, %d failed", pass, pass+fail, fail)
}
