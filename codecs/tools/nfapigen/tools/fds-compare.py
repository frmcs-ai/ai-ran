#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""fds-compare - do two profiles describe the same PDU?

Eight PDUs are described twice: once in p7_pdus.json (transcribed from
OAI's packers, a wire serialisation) and once in fapi_aerial.json
(transcribed from cuPHY's header, a packed memory layout). They were
written independently, so nothing forces them to agree -- and nothing in
the repo could tell you whether they did.

This flattens both to a canonical field sequence and diffs them. The two
sources use different SHAPES for the same thing:

  - p7_pdus groups fields with `block` references;
  - fapi_aerial nests them as `struct:<name>` members, and splits a PDU
    with a variable-length middle across `<name>` and `<name>_end`.

Neither difference is a wire difference, so both are flattened away. What
survives the flattening is a real disagreement.

Usage:
    python3 tools/fds-compare.py [--verbose]

Output is the per-PDU delta: fields only one profile has, and fields
whose declared width differs. That delta is the input to the SCF
baseline plus vendor overlays -- and, once the overlays exist, it is
what the generated interop-delta document is built from.
"""
import argparse
import json
import os
import sys

# The PDUs described in both files, as (p7_pdus name, aerial base name).
SHARED = [
    ("ssb", "ssb_pdu"),
    ("pdcch", "pdcch_pdu"),
    ("pdsch", "pdsch_pdu"),
    ("prach", "prach_pdu"),
    ("pusch", "pusch_pdu"),
    ("pucch", "pucch_pdu"),
    ("srs", "srs_pdu"),
    ("tx_precoding_beamforming", "tx_precoding_beamforming"),
    ("rx_beamforming", "rx_beamforming"),
]

# Entry kinds that put no named IE on the wire.
SKIP_KINDS = set()   # param IS on the wire; its value comes from an argument


def load(defs):
    p = json.load(open(os.path.join(defs, "p7_pdus.json")))
    a = json.load(open(os.path.join(defs, "fapi_aerial.json")))
    return p, a


def p7_index(p):
    idx = {}
    for e in p.get("pdus", []):
        idx[e["name"]] = e
    for name, blk in p.get("blocks", {}).items():
        idx[name] = blk
    return idx


def flat_p7(entry, idx, depth=0, out=None):
    """(name, width) sequence for a p7_pdus PDU, blocks expanded."""
    if out is None:
        out = []
    if depth > 8:
        return out
    for f in entry.get("fields", []):
        k = f.get("kind")
        if k in SKIP_KINDS:
            continue
        if k == "block":
            ref = idx.get(f.get("block"))
            if ref:
                flat_p7(ref, idx, depth + 1, out)
            continue
        if k in ("repeat", "repeat_index", "if"):
            # The body repeats/gates but its fields are the same fields.
            flat_p7(f, idx, depth + 1, out)
            continue
        if k == "zeros":
            out.append(("<pad%d>" % f.get("len", 0), f.get("len", 0)))
            continue
        name = f.get("name")
        if not name:
            continue
        out.append((name, width_of(f)))
    return out


def width_of(f):
    t = f.get("type")
    if t == "u8":
        return 1
    if t == "u16":
        return 2
    if t in ("u32", "u24_of_u32"):
        return 4
    if f.get("len"):
        return int(f["len"])
    return 0          # bytes / octets / skip: length is dynamic


def aerial_index(a):
    return {s["name"]: s for s in a.get("structs", [])}


def flat_aerial(name, idx, depth=0, out=None):
    """(name, width) sequence for an aerial struct, nested structs
    inlined and any <name>_end continuation appended."""
    if out is None:
        out = []
    if depth > 8:
        return out
    st = idx.get(name)
    if st is None:
        return out
    for f in st.get("fields", []):
        t = f.get("type", "")
        if t.startswith("struct:") or t.startswith("flex_struct:"):
            flat_aerial(t.split(":", 1)[1], idx, depth + 1, out)
            continue
        out.append((f.get("name"), aerial_width(f)))
    if depth == 0 and (name + "_end") in idx:
        flat_aerial(name + "_end", idx, 1, out)
    return out


def aerial_width(f):
    t = f.get("type", "")
    base = {"u8": 1, "u16": 2, "i16": 2, "u32": 4}.get(t, 0)
    if f.get("len") and base:
        return base * int(f["len"])
    if t.startswith("flex_"):
        return 0
    return base


def canon(n):
    return (n or "").replace("_", "").lower()


def main():
    ap = argparse.ArgumentParser()
    here = os.path.dirname(os.path.abspath(__file__))
    root = os.path.dirname(here)
    ap.add_argument("--defs", default=os.path.join(root, "definitions"))
    ap.add_argument("--verbose", action="store_true")
    args = ap.parse_args()

    p, a = load(args.defs)
    pidx, aidx = p7_index(p), aerial_index(a)

    total_same = total_diff = 0
    print("PDU                        oai  aerial  shared  delta")
    print("-" * 72)
    deltas = {}
    for pname, aname in SHARED:
        pe = pidx.get(pname)
        if pe is None or aname not in aidx:
            print("  %-24s <missing in one profile>" % pname)
            continue
        fp = flat_p7(pe, pidx)
        fa = flat_aerial(aname, aidx)
        mp = {canon(n): (n, w) for n, w in fp}
        ma = {canon(n): (n, w) for n, w in fa}
        shared = set(mp) & set(ma)
        only_p = [mp[c][0] for c in sorted(set(mp) - set(ma))]
        only_a = [ma[c][0] for c in sorted(set(ma) - set(mp))]
        width = [(mp[c][0], mp[c][1], ma[c][1])
                 for c in sorted(shared) if mp[c][1] != ma[c][1] and
                 mp[c][1] and ma[c][1]]
        total_same += len(shared)
        total_diff += len(only_p) + len(only_a)
        deltas[pname] = (only_p, only_a, width)
        print("  %-24s %3d  %5d  %6d  -%d/+%d w%d"
              % (pname, len(fp), len(fa), len(shared),
                 len(only_p), len(only_a), len(width)))

    print()
    for pname, (only_p, only_a, width) in deltas.items():
        if not (only_p or only_a or width):
            continue
        print("== %s" % pname)
        if only_p:
            print("   oai only    : %s" % ", ".join(only_p))
        if only_a:
            print("   aerial only : %s" % ", ".join(only_a))
        for n, wp, wa in width:
            print("   WIDTH %-24s oai=%dB aerial=%dB" % (n, wp, wa))

    tot = total_same + total_diff
    print()
    print("%d field instances shared, %d differing => %.1f%% aligned"
          % (total_same, total_diff, 100.0 * total_same / tot if tot else 0))
    return 0


if __name__ == "__main__":
    sys.exit(main())
