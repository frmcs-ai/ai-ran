#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Generate the FR1 band facts CORESET#0 depends on, from TS 38.101-1.

TS 38.213 clause 13 chooses the CORESET#0 table by the band:

  Tables 13-1..13-4  "for frequency bands with minimum channel bandwidth
                      5 MHz or 10 MHz"
  Tables 13-5, 13-6  "for frequency bands with minimum channel bandwidth
                      40MHz or for the frequency bands defined by note 17
                      of Table 5.2-1 in [8-1, TS 38.101-1]"
  Table 13-0         3 MHz minimum channel bandwidth at 3 or 5 MHz
  Tables 13-1A, 13-4A shared spectrum channel access

so per band this emits:

  - the notes of TS 38.101-1 Table 5.2-1 ("NR operating bands in FR1")
    that decide it: note 17 ("For this band, CORESET#0 values from Table
    13-5 or Table 13-6 in [8, TS 38.213] are applied regardless of the
    minimum channel bandwidth") and note 13 ("This band is restricted to
    operation with shared spectrum channel access");
  - the smallest UE channel bandwidth Table 5.3.5-1 ("Channel bandwidths
    for each NR band") lists for the band, at any SCS: the band's minimum
    channel bandwidth.

The PDF, not a text dump: in the text the note numbers run into the band
numbers ("n10417" is n104 with note 17) and the bandwidth table is set
sideways. PyMuPDF gives each span its font size - a note is the 6-point
superscript after the 9-point band - and its position; Table 5.3.5-1's
cells are the bandwidth values themselves, placed in the column of their
band and SCS.

    python3 tools/spec-fetch/gen-band-table.py \\
        --spec specs/3gpp/rf/ts_13810101v*.pdf --out odu/internal/cell/bands.gen.go

Exits non-zero unless both tables parse and name the same bands, and the
note texts are the ones read above.
"""
import argparse
import re
import shutil
import subprocess
import sys

import fitz  # PyMuPDF

NOTE_17 = ("For this band, CORESET#0 values from Table 13-5 or Table 13-6 in [8, TS 38.213] "
           "are applied regardless of the minimum channel bandwidth.")
NOTE_13 = "This band is restricted to operation with shared spectrum channel access"
BAND = re.compile(r"^n(\d+)$")
BODY, SUPER = 9.0, 6.0


def spans(page):
    for b in page.get_text("dict")["blocks"]:
        for line in b.get("lines", []):
            for s in line["spans"]:
                t = s["text"].strip()
                if t:
                    yield t, round(s["size"], 1), s["bbox"], line["dir"]


def pages_of(doc, caption):
    """The pages from the one carrying `caption` while the table runs on."""
    first = next((i for i, p in enumerate(doc) if caption in " ".join(p.get_text().split())), None)
    if first is None:
        raise SystemExit("%s not found" % caption)
    return first


def band_notes(doc):
    """{band: set(notes)} from Table 5.2-1 and the note texts."""
    start = pages_of(doc, "Table 5.2-1: NR operating bands in FR1")
    bands, notes_text = {}, " ".join(" ".join(doc[i].get_text() for i in range(start, start + 4)).split())
    for i in range(start, start + 4):
        items = list(spans(doc[i]))
        for k, (t, size, box, _) in enumerate(items):
            m = BAND.match(t)
            if not m or size != BODY or box[0] > 120:
                continue
            notes = set()
            if k + 1 < len(items):
                nt, nsize, nbox, _ = items[k + 1]
                if nsize == SUPER and abs(nbox[1] - box[1]) < 3 and re.fullmatch(r"[\d,]+", nt):
                    notes = {int(x) for x in nt.split(",")}
            bands.setdefault(int(m.group(1)), set()).update(notes)
        if "NOTE 17" in doc[i].get_text():
            break
    for number, text in ((17, NOTE_17), (13, NOTE_13)):
        if ("NOTE %d: %s" % (number, text)) not in notes_text:
            raise SystemExit("Table 5.2-1 NOTE %d is not the text this generator reads" % number)
    if not bands:
        raise SystemExit("Table 5.2-1: no bands parsed")
    return bands


def min_bandwidths(doc):
    """{band: smallest listed UE channel bandwidth (MHz)} from Table 5.3.5-1."""
    start = pages_of(doc, "Table 5.3.5-1 Channel bandwidths for each NR band")
    out, i = {}, start
    while True:
        page = doc[i]
        items = list(spans(page))
        heads = [(box, t) for t, size, box, d in items if t == "NR Band"]
        if not heads:
            break
        band_y = heads[0][0][1]
        # The band column: 9-point "nX" labels at the header's height, each centred somewhere on its
        # band's rows; the SCS column: one row (x) per SCS, 15 / 30 / 60 kHz, in that order per band.
        labels = [(box[0], int(BAND.match(t).group(1))) for t, size, box, d in items
                  if BAND.match(t) and size == BODY and abs(box[1] - band_y) < 20]
        scs = [(box[0], int(t), box[1]) for t, size, box, d in items
               if t in ("15", "30", "60") and size == BODY and band_y - 60 < box[1] < band_y - 5]
        rows = sorted((x, v) for x, v, _ in scs)
        # The value cells run up to the SCS column.
        cells_below = min((y for _, _, y in scs), default=0) - 5
        if not labels or not rows:
            break
        groups = []
        for x, scs in rows:
            if not groups or scs <= groups[-1][-1][1]:
                groups.append([])
            groups[-1].append((x, scs))
        band_of = {}
        # A band whose last rows run onto this page carries no label here: they continue the
        # previous page's last band.
        if i > start and not any(groups[0][0][0] - 3 <= lx <= groups[0][-1][0] + 3 for lx, _ in labels):
            for x, _ in groups[0]:
                band_of[round(x)] = last_band
        for lx, band in labels:
            g = [g for g in groups if g[0][0] - 3 <= lx <= g[-1][0] + 3]
            if len(g) != 1:
                raise SystemExit("Table 5.3.5-1 page %d: n%d sits on %d row groups" % (i + 1, band, len(g)))
            for x, _ in g[0]:
                band_of[round(x)] = band
        header_x = min(box[0] for t, size, box, d in items if t == "(kHz)")
        for t, size, box, d in items:
            if size != BODY or not t.isdigit() or box[0] <= header_x + 5 or box[1] > cells_below:
                continue
            band = next((b for x, b in band_of.items() if abs(x - box[0]) < 3), None)
            if band is None:
                raise SystemExit("Table 5.3.5-1 page %d: bandwidth %s at x %.0f is in no band's row" % (i + 1, t, box[0]))
            v = int(t)
            out[band] = min(out.get(band, v), v)
        last_band = max(labels)[1]
        i += 1
    if not out:
        raise SystemExit("Table 5.3.5-1: no bandwidths parsed")
    return out


FR2_BAND = re.compile(r"^n(\d{3})$")
FR2_RANGE = re.compile(r"^(\d+) MHz\s*[–-]\s*(\d+) MHz$")


def fr2_bands(doc):
    """{band: (DL low kHz, DL high kHz, unlicensed)} from TS 38.101-2 Table 5.2-1: each row a
    band label, the uplink and the downlink range, and the duplex mode (a note digit after
    "TDD" marks the unlicensed band)."""
    cap = "Table 5.2-1: NR operating bands in FR2"
    page = doc[pages_of(doc, cap)]
    t = page.get_text()
    toks = [x.strip() for x in t[t.index(cap):].split("\n") if x.strip()]
    out, i = {}, 0
    while i + 3 < len(toks):
        b = FR2_BAND.match(toks[i])
        ul, dl = FR2_RANGE.match(toks[i + 1]), FR2_RANGE.match(toks[i + 2])
        if b and ul and dl and toks[i + 3].startswith("TDD"):
            out[int(b.group(1))] = (int(dl.group(1)) * 1000, int(dl.group(2)) * 1000, toks[i + 3] != "TDD")
            i += 4
        else:
            i += 1
    if not out:
        raise SystemExit("%s: no band rows parsed" % cap)
    return out


def fr2_ranges(doc):
    """{"FR2-1": (low kHz, high kHz), "FR2-2": ...} from TS 38.101-2 Table 5.1-1."""
    cap = "Table 5.1-1: Definition of frequency ranges"
    page = doc[pages_of(doc, cap)]
    t = page.get_text()
    toks = [x.strip() for x in t[t.index(cap):].split("\n") if x.strip()]
    out = {}
    for i, tok in enumerate(toks[:-1]):
        if tok in ("FR2-1", "FR2-2"):
            m = FR2_RANGE.match(toks[i + 1])
            if not m:
                raise SystemExit("%s: %s range %r" % (cap, tok, toks[i + 1]))
            out[tok] = (int(m.group(1)) * 1000, int(m.group(2)) * 1000)
    if set(out) != {"FR2-1", "FR2-2"}:
        raise SystemExit("%s: parsed %s" % (cap, out))
    return out


def emit_fr2(bands, ranges):
    lines = ["""
// nrBandsFR2: the FR2 operating bands of TS 38.101-2 Table 5.2-1, each
// with its downlink range and whether it is the unlicensed one (its note);
// all are TDD. fr2_1 / fr2_2 bound the frequency ranges of Table 5.1-1.
const (
	fr2_1LowKHz  = %d
	fr2_1HighKHz = %d
	fr2_2LowKHz  = %d
	fr2_2HighKHz = %d
)

var nrBandsFR2 = map[int64]nrBandFR2{
""" % (ranges["FR2-1"] + ranges["FR2-2"])]
    for band in sorted(bands):
        lo, hi, unl = bands[band]
        lines.append("\t%d: {dlLowKHz: %d, dlHighKHz: %d, unlicensed: %s},\n" % (band, lo, hi, "true" if unl else "false"))
    lines.append("}\n")
    return "".join(lines)


def emit(notes, bws):
    lines = ["""// Copyright (c) 2026 MakeMyTechnology. All rights reserved.

// Code generated by tools/spec-fetch/gen-band-table.py from TS 38.101-1
// Tables 5.2-1 and 5.3.5-1 and TS 38.101-2 Tables 5.1-1 and 5.2-1. DO NOT EDIT.

package cell

// nrBandsFR1: per FR1 band, the smallest UE channel bandwidth Table
// 5.3.5-1 lists (the band's minimum channel bandwidth), and the Table
// 5.2-1 notes TS 38.213 clause 13 chooses the CORESET#0 table by: note 17
// (Tables 13-5 / 13-6 whatever the minimum channel bandwidth) and note 13
// (shared spectrum channel access only).
var nrBandsFR1 = map[int64]nrBandFR1{
"""]
    for band in sorted(notes):
        lines.append("\t%d: {minChannelBandwidthMHz: %d, note17: %s, sharedSpectrum: %s},\n" % (
            band, bws[band], "true" if 17 in notes[band] else "false",
            "true" if 13 in notes[band] else "false"))
    lines.append("}\n")
    return "".join(lines)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--spec", required=True)
    ap.add_argument("--spec-fr2", required=True, help="TS 38.101-2 PDF")
    ap.add_argument("--out", required=True)
    a = ap.parse_args()
    doc = fitz.open(a.spec)
    doc2 = fitz.open(a.spec_fr2)
    notes, bws = band_notes(doc), min_bandwidths(doc)
    # Every band of Table 5.2-1 has its row in Table 5.3.5-1, except those
    # Table 5.2-1 itself withholds (a reserved or void band has no bandwidths).
    missing = sorted(set(notes) - set(bws))
    extra = sorted(set(bws) - set(notes))
    if extra:
        raise SystemExit("Table 5.3.5-1 names bands Table 5.2-1 does not: %s" % extra)
    for band in missing:
        del notes[band]
    open(a.out, "w", encoding="utf-8", newline="\n").write(emit(notes, bws) + emit_fr2(fr2_bands(doc2), fr2_ranges(doc2)))
    # The map's values align by key width: gofmt settles it, so the file is what gofmt keeps.
    gofmt = shutil.which("gofmt")
    if not gofmt:
        raise SystemExit("gofmt is not on PATH: the generated file must be gofmt's")
    subprocess.run([gofmt, "-w", a.out], check=True)
    print("wrote %s: %d bands (%s without a Table 5.3.5-1 row)" % (a.out, len(notes), missing or "none"))
    return 0


if __name__ == "__main__":
    sys.exit(main())
