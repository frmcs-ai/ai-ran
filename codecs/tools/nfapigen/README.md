<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# tlv-nfapi — nFAPI TLV codec generator (Go)

Generates type-safe Go Encode/Decode code for nFAPI P5 (configuration)
messages from YAML definitions that mirror the SCF 222.10.x message
tables.

Pattern copied from `mmt-studio-core-go/codecs/tlv-3gpp-nas/nasgen`.

**Scope: P5 only.** P7 (slot-timed data-plane messages) lives in C
alongside the MAC — see `/c/src/nfapi/`.

## Layout

```
tlv-nfapi/
├── cmd/nfapigen/     CLI entry point
├── pkg/
│   ├── runtime/      byte-level TLV primitives + nFAPI common types
│   ├── schema/       YAML schema types + loader
│   └── codegen/      jennifer-based Go source emitter
├── definitions/      YAML P5 message + TLV type definitions
├── generated/        (output of `go run ./cmd/nfapigen`)
└── testdata/         known-good hex for round-trip tests
```

## Reference specs (in `/standards/nfapi/`)

- SCF 222.10.x — nFAPI spec. §3.1 defines the TLV encoding used across P5;
  §3.4 defines the P7 DL/UL PDU field tables.

## Generating the C P7 PDU codec

`definitions/p7_pdus.json` is the declarative transcription of the SCF
§3.4 PDU field tables (SSB, PDCCH+DCI, PDSCH, PRACH, PUSCH). It is the
**single place** a field layout is described — a spec revision is a
diff there, never a hand-edit of codec source.

```
go run ./cmd/nfapigen \
  -def definitions/p7_pdus.json \
  -header ../../../odu/c/include/nfapi/nfapi_pdu.h \
  -source ../../../odu/c/src/nfapi/nfapi_pdu.c
```

The emitted files carry a `GENERATED … DO NOT EDIT` banner. Byte
exactness is enforced by `odu/c/test/nfapi/test_nfapi_pdu.c`, which
compares each encoder against PDU bodies captured from a reference
gNB — regenerate, run `make -C odu/c test-c`, and the golden vectors
prove the generated code is spec-correct.

### Schema field kinds

| kind | meaning |
|---|---|
| `field` | value from a struct member (`u8`/`u16`/`u32`/`u24_of_u32`) |
| `const` | fixed value emitted on the wire, not a struct member |
| `param` | value from an encoder parameter (e.g. `prg_size`) |
| `zeros` | N zero bytes (e.g. the unused type-0 `rbBitmap`) |
| `array` | fixed-length byte array member |
| `bytes` | variable-length member, length from a bits field |
| `block` | include a shared block (beamforming, v3/v4 tails) |
| `repeat` | repeat a field group over an array member (DCI list) |
| `repeat_index` | repeat emitting the loop index (v4 stream indices) |

## Status

- `runtime` — TLV primitives (real).
- `schema` + `codegen` + `definitions` — **live**: generates the C P7
  PDU codec used by the O-DU, verified byte-exact against golden
  captures.
- P5 message generation — next (the CONFIG.request builder currently
  patches a captured template; the same schema approach replaces it).

## Aerial FAPI (cuPHY dialect) — `-kind fapi`

`definitions/fapi_aerial.json` transcribes NVIDIA cuPHY's FAPI packed
structs (from `scf_5g_fapi.h`) field-for-field. Aerial FAPI rides
**nvIPC shared memory** in host byte order, so the struct *is* the wire
format — the generator emits packed C structs (`odu/c/include/nfapi/
fapi_aerial.h`), not serialize functions.

```
go run ./cmd/nfapigen -kind fapi -def definitions/fapi_aerial.json     -header ../../../odu/c/include/nfapi/fapi_aerial.h
```

**Authoritative verification** (run when the cuBB repo is checked out):
compile the generated header alongside cuPHY's real one and assert
identical layout —

```
g++ -std=c++14 -c layout_check.cpp   # #include both headers +
                                     # static_assert sizeof/offsetof
```

`odu/c/test/nfapi/test_fapi_aerial_layout.c` bakes the cuPHY-measured
sizes/offsets in as a self-contained regression guard (so NVIDIA's
header is not pulled into this repo).


---

## FDS — the FAPI Definition Schema

RRC, F1AP and E2AP are generated from **published ASN.1**: the spec
itself is a machine-readable file, so the definitions cannot drift from
it silently. FAPI has no equivalent. SCF 222.10 ships as prose and
tables; SCF publishes no schema, no XML, no IDL. There is nothing to
compile.

So the declarative files in `definitions/` *are* the source of truth,
and that only works if they are checkable rather than merely
conventional. `schema/fds.schema.json` is what makes them checkable —
it plays the role ASN.1 plays for RRC.

```
schema/
  fds.schema.json        the definition format, as JSON Schema
  fds-exceptions.json    findings deliberately left unresolved, with the
                         reason and what would settle each one
tools/
  fds-lint.py            structure + naming + cross-file consistency
regen.sh                 regenerate every codec; --check guards drift
```

### Running it

```
make gen-nfapi      regenerate every nFAPI/FAPI codec from its definition
make check-nfapi    lint the definitions, then fail on any drift
```

`make gen-codecs` runs `gen-nfapi` alongside the ASN.1 generators.

### What the lint checks

1. **Structure** — every file validates against `fds.schema.json`.
   Files are judged against the one shape they declare (discriminated by
   their container key: `pdus`, `messages`, `tlvs`, `formats`,
   `structs`), because a bare `oneOf` failure reports only "matched no
   branch" and dumps the whole document.

2. **Naming** — names are `lower_snake_case`, and a trailing digit binds
   to its word (`csi_part1`, not `csi_part_1`). The split-ordinal report
   is advisory: some names are spec-derived and correct as written
   (`pi_2_bpsk` is pi/2-BPSK, `beta_pdcch_1_0` is beta_PDCCH,1,0).

3. **Cross-file consistency** — the same wire field must be spelled the
   same way everywhere. This is the check that matters. **117 of 330
   fields are described in more than one file**, because the definitions
   were transcribed independently from different reference
   implementations. Where two transcriptions spell a field differently,
   nothing can tell you whether they describe the same bytes — which is
   how a fork drifts unnoticed.

### The canonical-name rule

**The SCF baseline owns the canonical name. A vendor profile may alias
it for emitted code, but may not rename it.** A rename is precisely what
stops two transcriptions of one PDU from being comparable.

### Why `regen.sh --check` exists

Codecs are generated, never hand-written. Until this script existed the
generation commands lived only in README prose, so an edit to a
generated file could survive indefinitely — and one had. See
`docs/fds-step1-findings.md`.

An entry in `fds-exceptions.json` is not a waiver: the linter fails if
an exception goes **stale** (the conflict it describes no longer
exists), so the file cannot rot into a list nobody rechecks.
