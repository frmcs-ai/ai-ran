# Protocol decoder provisioning

See [the protocol workspace guide](../../docs/protocol-traces.md) for the
private `dashboard.protocol_msc` renderer and `protocol_evidence` cache policy.
No public rendering service or automatically discovered decoder is used.

The owned `oai_l1_nfapi.lua` (the OAI L1 nFAPI dissector; an NVIDIA L1 uses
NVIDIA's own SCF FAPI dissector) decodes the OAI P5/P7 framing, the P7 checksum
and segment reassembly, and the nFAPI-layer messages (PNF management,
PARAM.response with the OAI nFAPI TLVs, START/STOP/ERROR responses,
TIMING_INFO, node sync, generic TLV lists); SCF FAPI bodies come from the
NVIDIA-derived combined profile below. Keep it on a deployment-owned read-only
path and pin its exact bytes in startup configuration. P5 and P7 have separate stream assignments. Do not assign the
NVIDIA FAPI dissector to an OAI stream merely because the ports match.

## Runtime fixture assertions

For each stream, provision small reviewed PCAP/PCAPNG fixtures on its component
host. Each file must be regular, non-symlink, and
identified by its exact SHA256. Frame numbers and assertion counts are bounded
by `decode_max_packets`; aggregate fixture-file bytes per stream must fit
`decode_max_bytes`. Values are exact tshark string arrays, including repeated
IE values and their ordering; there is no regex or best-effort match.

Add entries under the selected `diagnostics.streams[]`:

```yaml
# Shape example only: replace path, hash, frame and every assertion with reviewed
# evidence before use. This is deliberately NOT a runnable fixture or a pass.
validation_fixtures:
  - name: reviewed-setup
    path: /opt/frmcs/trace-fixtures/REVIEWED_CAPTURE.pcapng
    sha256: REPLACE_WITH_EXACT_FILE_SHA256
    frame: 1
    expected_decode_status: decoded
    expected_fields:
      frame.number: ["1"]
      REVIEWED_DISSECTOR_FIELD: ["REVIEWED_VALUE"]
```

For OAI nFAPI fixtures assert the owned decoder's actual field names from
`oai_l1_nfapi.lua` (`body_decoder`, `checksum_status`, the PNF/TLV fields);
`header-only` is only for frames whose SCF body is not decoded. Do not assert just an Ethernet/IP field and
claim application-PDU coverage. Include positive and malformed/truncated cases,
length semantics, message IDs, direction, repeated IEs and identity fields where
the fixture actually contains them. A suite containing only negative cases
cannot produce `fixture-validated`.

The GUI's **Decoder status → Check tools and validate configured fixtures**
action reads fixtures and runs the same explicit Lua, Decode-As and preference
arguments as packet decoding. The whole action shares `decode_timeout`; keep
fixture suites bounded. All configured assertions must pass. Reports expose the
assertion count, time, executable hash and profile/fixture fingerprint. Changed
tool, Lua, fixture or configuration bytes invalidate the cached result. Configure
the SMO proxy deadline longer than the component decode deadline.

The fingerprint covers the tshark executable and configured Lua/fixture bytes;
it is not an attestation of all OS shared libraries or system plugins. Provision
an immutable reviewed decoder installation without user-added plugins and rerun
validation after toolchain/package changes. No claim of standards compliance
follows from these fixture assertions. Standards checks require the relevant
local specification text and separate procedure-level evidence.

Current active templates intentionally contain empty fixture lists: reviewed
runtime recordings have not been provisioned in this continuation. Messages may
display observations as unvalidated; MSC stays blocked. Synthetic UI/unit-test
fixtures are not production validation evidence.

## nFAPI message bodies (NVIDIA SCF FAPI dissector)

`prepare-nvidia-fapi.py <scffapi_nv.lua> <out.lua> oai_l1_nfapi.lua` derives a
combined profile from NVIDIA's Aerial dissector (GPL-2.0-only; obtain it from
NVIDIA, it is not part of this repository): endianness-aware control reads, one
TX_DATA.request fix-up, and the OAI framing profile appended so its P5/P7
dissectors chain into NVIDIA's per-message body parsers. Pin the output by
SHA-256 in the DU capture policy with the SCF 10.02 preferences the OAI PNF
speaks; see docs/protocol-traces.md "nFAPI bodies". The lab does this in
deployments/wsl-lab/protocol-workspace.sh (`NVIDIA_FAPI_LUA`).
