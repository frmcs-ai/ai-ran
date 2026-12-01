#!/usr/bin/env python3
"""Generate the PRACH configuration tables from TS 38.211.

Table 6.3.3.2-3 (FR1, unpaired spectrum) is 256 rows of (preamble
format, x, y, subframe numbers, starting symbol, PRACH slots per
subframe, time-domain occasions per slot, duration); Table 6.3.3.2-4
(FR2, unpaired spectrum) the same 256 rows with the subframe column a
slot number in 60 kHz slots ("For the purpose of slot numbering in the
tables, the following subcarrier spacing shall be assumed: 15 kHz for
FR1, 60 kHz for FR2") and the slots column "Number of PRACH slots within
a 60 kHz slot". Typing that by hand is how a single wrong row becomes a
cell where the MAC arms an occasion the PHY is not listening on -- a
silent random-access failure with no counter, the same shape as the Msg3
PRB collision. So it is generated from the specification text, the same
way the RRC codecs come from ASN.1 and the nFAPI codecs from their
definitions.

    pdftotext -layout ts_138211*.pdf /tmp/spectxt/ts_138211....txt
    python3 tools/spec-fetch/gen-prach-table.py \\
        --spec /tmp/spectxt/ts_138211v190400p__NR-PHY-Channels.txt \\
        --out  odu/c/src/mac/mac_prach_table.c

Exits non-zero unless all 256 indices of each table parse, because a
partial table is worse than none: the gap only shows up as a cell that
cannot admit UEs.
"""
import argparse
import re
import sys

# Preamble formats as they appear in the table's first column.
FORMATS = ["0", "1", "2", "3",
           "A1", "A2", "A3", "B1", "B2", "B3", "B4",
           "C0", "C2", "A1/B1", "A2/B2", "A3/B3"]

# pdftotext renders the two "-" columns as BLANKS on some rows (index 15
# is one), so the row is split into fields rather than matched
# column-by-column: a fixed-width regex silently loses those rows, and a
# table missing even one entry produces a cell that cannot admit UEs on
# that configuration index.
FMT_RE = re.compile(r"^([0-9]|A[123]|B[1234]|C[02]|A[123]/B[123])$")
# The slot-number column of the FR2 table: "9, 19, 29, 39",
# "13,14,15, 29,30,31,37,38,39" and "1,3,5,7,…,37,39" - so the tail of
# the line is parsed as (numbers with commas, spaces and ellipses)
# followed by the three or five numeric columns.
FR2_ROW = re.compile(
    r"^\s*(\d{1,3})\s+(\S+)\s+(\d+)\s+([\d,]+)\s+((?:\d+|…)(?:\s*,\s*(?:\d+|…))*)\s+"
    r"(\d+)\s+(?:(\d+|-)\s+(\d+|-)\s+)?(\d+)\s*$")


def expand(values):
    """The listed numbers, an ellipsis continuing the arithmetic progression
    of the two before it up to the number after it."""
    toks = [t.strip() for t in values.split(",")]
    out = []
    for k, t in enumerate(toks):
        if t == "…":
            if len(out) < 2 or k + 1 >= len(toks):
                raise SystemExit("ellipsis without a progression in %r" % values)
            step = out[-1] - out[-2]
            nxt = int(toks[k + 1])
            v = out[-1] + step
            while v < nxt:
                out.append(v)
                v += step
        else:
            out.append(int(t))
    if sorted(set(out)) != out:
        raise SystemExit("slot numbers not ascending: %r -> %s" % (values, out))
    return out


def parse_row(line):
    t = line.split()
    # A subframe list printed with spaces after its commas ("3, 6, 9", rows 24
    # and 83 of Table 6.3.3.2-2) is one column: the pieces are joined back.
    merged = []
    for tok in t:
        if merged and merged[-1].endswith(","):
            merged[-1] += tok
        else:
            merged.append(tok)
    t = merged
    if len(t) not in (7, 9):
        return None
    if not t[0].isdigit() or not FMT_RE.match(t[1]):
        return None
    if len(t) == 9:
        idx, fmt, x, y, sf, sym, ns, no, dur = t
    else:                       # the two n/a columns came out blank
        idx, fmt, x, y, sf, sym, dur = t
        ns = no = "-"
    if not (x.isdigit() and y.isdigit() and sym.isdigit() and dur.isdigit()):
        return None
    if not re.match(r"^[0-9](,[0-9])*$", sf):
        return None
    dash = lambda v: 0 if v == "-" else int(v)
    return int(idx), dict(
        fmt=fmt, x=int(x), y=int(y),
        sf=sum(1 << int(v) for v in sf.split(",")),
        start_sym=int(sym), n_slots=dash(ns), n_occ=dash(no), dur=int(dur))


def parse_row_fr2(line):
    m = FR2_ROW.match(line)
    if not m:
        return None
    idx, fmt, x, y, slots, sym, ns, no, dur = m.groups()
    if not FMT_RE.match(fmt):
        return None
    if not re.match(r"^[0-9](,[0-9])*$", y):
        return None
    dash = lambda v: 0 if v in (None, "-") else int(v)
    mask = 0
    for v in expand(slots):
        if v > 39:
            raise SystemExit("60 kHz slot %d outside a frame: %r" % (v, line))
        mask |= 1 << v
    # The y column lists more than one frame offset on some rows ("1,2");
    # the row struct carries one - such rows are recorded with the first
    # and flagged, and the lookup refuses them.
    ys = [int(v) for v in y.split(",")]
    return int(idx), dict(fmt=fmt, x=int(x), y=ys[0], y_multi=len(ys) > 1, sf=mask,
                          start_sym=int(sym), n_slots=dash(ns), n_occ=dash(no), dur=int(dur))


def parse(path):
    text = open(path, encoding="utf-8", errors="ignore").read().splitlines()
    try:
        start0 = next(i for i, l in enumerate(text)
                      if "Table 6.3.3.2-2:" in l and "Random access" in l)
        start = next(i for i, l in enumerate(text)
                     if i > start0 and "Table 6.3.3.2-3:" in l)
        end = next(i for i, l in enumerate(text)
                   if i > start and "Table 6.3.3.2-4:" in l)
        end2 = next(i for i, l in enumerate(text)
                    if i > end and re.match(r"^\s*6\.4\s+Physical signals", l))
    except StopIteration:
        sys.exit("could not bound Tables 6.3.3.2-2 / 6.3.3.2-3 / 6.3.3.2-4 in %s" % path)

    # Table 6.3.3.2-2, FR1 paired spectrum / supplementary uplink: the same
    # columns as 6.3.3.2-3 (subframe numbers at 15 kHz).
    rows0 = {}
    for line in text[start0:start]:
        r = parse_row(line)
        if r is None:
            continue
        idx, row = r
        if idx > 255 or row["fmt"] not in FORMATS:
            continue
        rows0[idx] = row
    rows, rows2 = {}, {}
    for line in text[start:end]:
        r = parse_row(line)
        if r is None:
            continue
        idx, row = r
        if idx > 255 or row["fmt"] not in FORMATS:
            continue
        rows[idx] = row
    for line in text[end:end2]:
        r = parse_row_fr2(line)
        if r is None:
            continue
        idx, row = r
        if idx > 255 or row["fmt"] not in FORMATS:
            continue
        rows2.setdefault(idx, row)
    return rows0, rows, rows2


def emit(rows0, rows, rows2, spec_name):
    out = []
    w = out.append
    w("/*")
    w(" * Copyright (c) 2026 MakeMyTechnology. All rights reserved.")
    w(" *")
    w(" * mac_prach_table.c - GENERATED by tools/spec-fetch/gen-prach-table.py.")
    w(" * DO NOT EDIT.")
    w(" *")
    w(" * Source: 3GPP TS 38.211 Table 6.3.3.2-2, Random access")
    w(" *         configurations for FR1 and paired spectrum / supplementary")
    w(" *         uplink, Table 6.3.3.2-3, the same for FR1 and unpaired")
    w(" *         spectrum, and Table 6.3.3.2-4, the same for FR2 and")
    w(" *         unpaired spectrum.")
    w(" * From:   %s" % spec_name)
    w(" *")
    w(" * The subframe / slot column is a BITMAP here: the FR1 table lists")
    w(" * subframe numbers (0..9) and several rows list more than one, so a")
    w(" * bitmap is the only form that does not lose rows like index 255")
    w(" * (0,1,2,3,4,5,6,7,8,9); the FR2 table lists 60 kHz slot numbers")
    w(" * (0..39), bit s = slot s.")
    w(" *")
    w(" * n_slots / n_occasions are 0 where the table prints '-', which")
    w(" * means the column does not apply to that preamble format rather")
    w(" * than that the value is zero. An FR2 row whose y column lists two")
    w(" * frame offsets carries the first with y_multi set; the lookup")
    w(" * refuses it rather than answer half of it.")
    w(" */")
    w('#include "mac/mac_prach_cfg.h"')
    w("")
    w("const struct mac_prach_cfg mac_prach_table_fr1_fdd[256] = {")
    for i in range(256):
        r = rows0[i]
        w("    /* %3d */ { MAC_PRACH_FMT_%-6s %2d, %d, 0, 0x%03xull, %2d, %d, %d, %d },"
          % (i, r["fmt"].replace("/", "_") + ",", r["x"], r["y"], r["sf"],
             r["start_sym"], r["n_slots"], r["n_occ"], r["dur"]))
    w("};")
    w("")
    w("const struct mac_prach_cfg mac_prach_table_fr1_tdd[256] = {")
    for i in range(256):
        r = rows[i]
        w("    /* %3d */ { MAC_PRACH_FMT_%-6s %2d, %d, 0, 0x%03xull, %2d, %d, %d, %d },"
          % (i, r["fmt"].replace("/", "_") + ",", r["x"], r["y"], r["sf"],
             r["start_sym"], r["n_slots"], r["n_occ"], r["dur"]))
    w("};")
    w("")
    w("const struct mac_prach_cfg mac_prach_table_fr2_tdd[256] = {")
    for i in range(256):
        r = rows2[i]
        w("    /* %3d */ { MAC_PRACH_FMT_%-6s %2d, %d, %d, 0x%010xull, %2d, %d, %d, %d },"
          % (i, r["fmt"].replace("/", "_") + ",", r["x"], r["y"], 1 if r["y_multi"] else 0, r["sf"],
             r["start_sym"], r["n_slots"], r["n_occ"], r["dur"]))
    w("};")
    w("")
    return "\n".join(out)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--spec", required=True)
    ap.add_argument("--out", required=True)
    a = ap.parse_args()

    rows0, rows, rows2 = parse(a.spec)
    for name, rr in (("6.3.3.2-2", rows0), ("6.3.3.2-3", rows), ("6.3.3.2-4", rows2)):
        missing = [i for i in range(256) if i not in rr]
        if missing:
            sys.exit("PARSE INCOMPLETE (Table %s): %d of 256 rows missing: %s"
                     % (name, len(missing), missing[:20]))

    src = emit(rows0, rows, rows2, a.spec.split("/")[-1])
    open(a.out, "w", encoding="utf-8", newline="\n").write(src)
    print("wrote %s (3 x 256 rows)" % a.out)


if __name__ == "__main__":
    main()
