#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Generate the standardised 5QI characteristics the scheduler's QoS terms
rest on: TS 23.501 Table 5.7.4-1 "Standardized 5QI to QoS characteristics
mapping" - every row, with its Resource Type, Default Priority Level,
Packet Delay Budget and Packet Error Rate exponent.

    python3 tools/spec-fetch/gen-5qi-table.py \\
        --spec specs/3gpp/architecture/ts_123501v*.pdf --out odu/c/src/sched/gnb_qos_5qi.gen.h

The words of the table's pages are read with their positions and put to
the column whose header they are centred under (the cells are centred
under their headers); a row runs from the line of its 5QI value to the
next one's, and a cell merged over two rows (5QI 8 and 9 share their
delay budget and error rate) belongs to the row that has none of its own.
Exits non-zero unless at least 25 rows parse and the anchor rows read
what the clause holds.
"""
import argparse
import re
import sys

import fitz  # PyMuPDF

CAPTION = "Table 5.7.4-1: Standardized 5QI to QoS characteristics mapping"
HEADS = ("5QI", "Resource", "Default", "Packet", "Packet", "Default", "Default", "Example")
NAMES = ("qi", "type", "prio", "pdb", "per", "mdbv", "window", "example")
# The rows the cases rest on, as the clause holds them: a parse that reads
# them otherwise is wrong, whatever else it found.
ANCHORS = ((1, "GBR", 20, 100, 2), (2, "GBR", 40, 150, 3), (5, "Non-GBR", 10, 100, 6),
           (9, "Non-GBR", 90, 300, 6), (69, "Non-GBR", 5, 60, 6), (70, "Non-GBR", 55, 200, 6))
KIND = {"GBR": 1, "Non-GBR": 0, "Delay-critical GBR": 2}


def table_lines(pdf):
    """The table's lines, each a list of (x-centre, word), from the caption to NOTE 1."""
    doc = fitz.open(pdf)
    first = next((i for i, p in enumerate(doc) if CAPTION in p.get_text()), None)
    if first is None:
        raise SystemExit("caption not found: " + CAPTION)
    lines = []
    for pno in range(first, min(first + 6, len(doc))):
        words = doc[pno].get_text("words")   # x0, y0, x1, y1, word, block, line, wordno
        by_y = {}
        for x0, y0, x1, y1, w, b, l, n in words:
            key = round((y0 + y1) / 2 / 3)     # words of one printed line share a centre line (3 pt bins)
            by_y.setdefault(key, []).append(((x0 + x1) / 2, w))
        for key in sorted(by_y):
            lines.append(sorted(by_y[key]))
    text = ["".join(w for _, w in ln) for ln in lines]
    start = next(i for i, t in enumerate(text) if CAPTION.replace(" ", "") in t)
    end = next(i for i, t in enumerate(text) if i > start and t.startswith("NOTE1:"))
    return lines[start:end]


def parse(lines):
    hdr = next(ln for ln in lines if [w for _, w in ln][:4] == ["5QI", "Resource", "Default", "Packet"])
    centres = [x for x, w in hdr if w in HEADS]
    if len(centres) != 8:
        raise SystemExit("header columns: %r" % ([w for _, w in hdr],))

    def cells(ln):
        out = {n: [] for n in NAMES}
        for x, w in ln:
            k = min(range(8), key=lambda j: abs(centres[j] - x))
            out[NAMES[k]].append(w)
        return {n: " ".join(v) for n, v in out.items()}
    rows_c = [cells(ln) for ln in lines]
    starts = [i for i, c in enumerate(rows_c) if re.fullmatch(r"\d{1,3}", c["qi"])]
    if len(starts) < 25:
        raise SystemExit("%d 5QI values found" % len(starts))

    def find(lo, hi, col, pattern):
        return [(j, re.match(pattern, rows_c[j][col])) for j in range(lo, hi) if re.match(pattern, rows_c[j][col])]
    rows, kind = {}, "GBR"
    for k, i in enumerate(starts):
        nxt = starts[k + 1] if k + 1 < len(starts) else len(rows_c)
        prv = starts[k - 1] if k else 0
        qi = int(rows_c[i]["qi"])
        typ = " ".join(rows_c[j]["type"] for j in range(i, nxt))
        if "Non-GBR" in typ:
            kind = "Non-GBR"
        elif "Delay" in typ:
            kind = "Delay-critical GBR"
        pr = find(i, nxt, "prio", r"(\d{1,3})$")
        if len(pr) != 1:
            raise SystemExit("5QI %d: priority cells %r" % (qi, [(j, rows_c[j]["prio"]) for j, _ in pr]))

        def own_or_merged(col, pattern):
            got = find(i, nxt, col, pattern)
            if not got:
                got = find(prv, nxt, col, pattern)
            if len(got) != 1:
                raise SystemExit("5QI %d: %s cells %r" % (qi, col, [(j, rows_c[j][col]) for j, _ in got]))
            return got[0][1]
        pdb = own_or_merged("pdb", r"(\d+)\s*ms")
        per = own_or_merged("per", r"10-(\d+)")
        if qi in rows:
            raise SystemExit("5QI %d twice" % qi)
        rows[qi] = (kind, int(pr[0][1].group(1)), int(pdb.group(1)), int(per.group(1)))
    for qi, kind, prio, pdb, per in ANCHORS:
        if rows.get(qi) != (kind, prio, pdb, per):
            raise SystemExit("5QI %d parsed as %r, the clause holds %r" % (qi, rows.get(qi), (kind, prio, pdb, per)))
    return rows


def emit(rows, spec):
    out = ["/*\n * Copyright (c) 2026 MakeMyTechnology. All rights reserved.\n *\n",
           " * GENERATED by tools/spec-fetch/gen-5qi-table.py from %s. DO NOT EDIT.\n" % spec,
           " *\n * TS 23.501 Table 5.7.4-1 \"Standardized 5QI to QoS characteristics mapping\":\n",
           " * every standardised 5QI with its Resource Type (0 non-GBR, 1 GBR, 2\n",
           " * delay-critical GBR), Default Priority Level, Packet Delay Budget in ms\n",
           " * and Packet Error Rate exponent (10^-n). The table has no guaranteed flow\n",
           " * bit rate column: a GFBR is per QoS flow (F1AP).\n */\n",
           "#define GNB_5QI_TABLE_ROWS %d\n" % len(rows),
           "#define GNB_5QI_TABLE {                                       \\\n"]
    for qi in sorted(rows):
        kind, prio, pdb, per = rows[qi]
        out.append("    { %3d, %d, %3d, %4d, %d },                                \\\n" % (qi, KIND[kind], prio, pdb, per))
    out.append("}\n")
    return "".join(out)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--spec", required=True)
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    rows = parse(table_lines(a.spec))
    open(a.out, "w", encoding="utf-8", newline="\n").write(emit(rows, a.spec.replace("\\", "/").split("/")[-1]))
    print("wrote %s: %d rows" % (a.out, len(rows)))
    return 0


if __name__ == "__main__":
    sys.exit(main())
