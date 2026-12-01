<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# Protocol conformance harness

In-process round-trip suite for the codec stack. Designed to be the
fast first-line check that lives in `go test`; TTCN-3 / OAI / wireshark
pcap suites can be layered on top later.

## Running

```bash
go test ./tests/conformance/...
```

## Structure

* `conformance.go` — `Case` / `Result` types, `Run` + `RunAll` /
  `Summary` helpers. Each Case is a `(hexBytes, decoder, encoder,
  asserter)` quadruple; results carry decode / encode / roundtrip /
  assert booleans plus the first failing error.
* `conformance_test.go` — bootstrap test that seeds canonical vectors
  by encoding known-good IE values, then verifies decode + reencode
  reproduces them bit-for-bit. Structural assertions also pass through
  the harness.

## Adding external test vectors

When you have a known-good wire byte string from an external source
(asn1c reference, 3GPP test vector, wireshark pcap), add a `Case`
entry:

```go
{
    Name:     "asn1c F1SetupRequest from spec",
    Tag:      "asn1c-reference",
    Protocol: "f1ap",
    PDU:      "F1SetupRequest",
    HexBytes: "0123456789ABCDEF...",
    Decoder: func(b []byte) (any, error) {
        p := &f1apgen.F1SetupRequest{}
        return p, p.UnmarshalAPER(b)
    },
    Encoder: func(v any) ([]byte, error) {
        return v.(*f1apgen.F1SetupRequest).MarshalAPER()
    },
    Asserter: func(v any) error {
        p := v.(*f1apgen.F1SetupRequest)
        // ... check the IEs against the spec values
        return nil
    },
},
```

External vectors should live under `testdata/<protocol>/<pdu>.hex`
once the catalogue grows; the harness reads them with `os.ReadFile`
+ `strings.TrimSpace`.

## Relation to TTCN-3

The Eclipse Titan / OAI conformance suites are external programs that
drive our binaries over the wire. They're complementary to this
harness:

* **This harness** — fast, in-process, codec-only. Detects regressions
  in PDU encode/decode within seconds.
* **TTCN-3 suite** — slower, out-of-process, full protocol-stack.
  Detects regressions in protocol semantics (state machines, timers,
  error handling).

Wire the TTCN suite into a dedicated `test-conformance-ttcn` Make
target once the Titan environment is available.
