#!/usr/bin/env python3
"""Derive an endianness-aware copy of NVIDIA's SCF FAPI Wireshark dissector.

NVIDIA's scffapi_nv.lua (Aerial cuBB, GPL-2.0-only) decodes SCF FAPI 222.10
message bodies. Its displayed fields honour the dissector's endianness setting,
but the values that steer parsing (PDU counts, PDU types, lengths) are read
with hard-coded little-endian accessors, because Aerial carries FAPI over its
little-endian nvIPC transport. The OAI PNF carries the same message bodies
big-endian inside its own nFAPI framing (codecs/gen/nfapi/oaiwire, golden
frames in testdata/), so those control reads must follow the endianness the
caller selects.

This script rewrites every `<expr>:le_uint()` / `:le_int()` / `:le_uint64()`
read into `fapi_le_uint(<expr>)` etc., helpers that honour a caller-set global
`FAPI_BODY_BIG_ENDIAN` (nil/false = NVIDIA's original little-endian behaviour,
so the derived file still decodes Aerial captures unchanged). Nothing else is
modified. The derived file remains GPL-2.0-only NVIDIA code; it is produced on
the deployment host from the operator's own NVIDIA download and pinned by
SHA-256 in the DU capture policy, never vendored.

Wireshark 4.x loads every `-X lua_script` in its own environment, so a second
script cannot see NVIDIA's parser functions. The OAI profile that chains into
them (oai_l1_nfapi.lua) is therefore appended to the derived file, giving one
combined profile that registers the OAI P5/P7 protocols and decodes their
bodies with NVIDIA's parsers.

Usage: prepare-nvidia-fapi.py <scffapi_nv.lua from NVIDIA> <output .lua> [<oai_l1_nfapi.lua to append>]
"""
import hashlib
import re
import sys
from pathlib import Path

PROLOGUE = """-- Derived by mmt-studio-gnb deployments/dissectors/prepare-nvidia-fapi.py from
-- NVIDIA's scffapi_nv.lua (GPL-2.0-only, copyright NVIDIA CORPORATION & AFFILIATES).
-- Change: control-value reads honour the global FAPI_BODY_BIG_ENDIAN so the
-- SCF FAPI body parsers can be chained onto big-endian OAI nFAPI bodies
-- (oai_l1_nfapi.lua). Unset, the file behaves exactly as NVIDIA's original.
function fapi_le_uint(r) if FAPI_BODY_BIG_ENDIAN then return r:uint() else return r:le_uint() end end
function fapi_le_int(r) if FAPI_BODY_BIG_ENDIAN then return r:int() else return r:le_int() end end
function fapi_le_uint64(r) if FAPI_BODY_BIG_ENDIAN then return r:uint64() else return r:le_uint64() end end
function fapi_le_float(r) if FAPI_BODY_BIG_ENDIAN then return r:float() else return r:le_float() end end
"""

# <expr>:le_xxx()  where <expr> is an identifier chain with one optional call,
# e.g. tvbuf:range(offset,2):le_uint() or info:le_uint() or buf(0,2):le_uint().
EXPR = r"([A-Za-z_][A-Za-z0-9_\.]*(?::[A-Za-z_][A-Za-z0-9_]*)?(?:\([^()]*\))?)"
PATTERN = re.compile(EXPR + r":le_(uint64|uint|int|float)\(\)")


def main():
    if len(sys.argv) not in (3, 4):
        sys.exit(__doc__)
    source, target = Path(sys.argv[1]), Path(sys.argv[2])
    glue = Path(sys.argv[3]).read_text(encoding="utf-8") if len(sys.argv) == 4 else ""
    text = source.read_text(encoding="utf-8")
    if 'Proto("NVIDIA_FAPI"' not in text:
        sys.exit("input is not NVIDIA's SCF FAPI dissector (no NVIDIA_FAPI Proto)")
    rewritten, count = PATTERN.subn(lambda m: f"fapi_le_{m.group(2)}({m.group(1)})", text)
    # TX_DATA.request: NVIDIA reads the TLV length into a block-local `length`
    # and uses it after the block (a Lua scoping slip that only works when a
    # stray global `length` exists); keep the value in the enclosing scope.
    scoped = "        local length = fapi_le_uint(tvbuf:range(offset,default_settings.tx_data_req_tlv_length))"
    if scoped not in rewritten:
        sys.exit("TX_DATA.request TLV length read not found; NVIDIA file layout changed, review the fix-up")
    rewritten = rewritten.replace(scoped, scoped.replace("local length", "length"), 1)
    leftover = re.findall(r":le_(?:uint64|uint|int|float)\(", rewritten)
    if leftover:
        sys.exit(f"{len(leftover)} little-endian reads could not be rewritten; review the pattern")
    combined = PROLOGUE + rewritten
    if glue:
        combined += "\n-- ===== OAI nFAPI framing profile (mmt-studio-gnb deployments/dissectors/oai_l1_nfapi.lua) =====\n" + glue
    target.write_text(combined, encoding="utf-8", newline="\n")
    digest = hashlib.sha256(target.read_bytes()).hexdigest()
    print(f"{target}: {count} reads made endianness-aware; sha256 {digest}")


if __name__ == "__main__":
    main()
