#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract XnAP ASN.1 definitions (3GPP TS 38.423) from the spec PDF.

Reuses extract_ngap_asn1's PDF cleanup scaffolding (page-chrome
scrub, Unicode→ASCII, hyphen-wrap rejoin, prose-wrap rejoin). For
each `-- ASN1START` / `-- ASN1STOP` block we identify the module
name from the `XnAP-Xxx {` declaration and write under
codecs/api/asn1/xnap/.

Default PDF: resolved by ts_138423v prefix under specs/3gpp/
(Rel-19 v19.2.0 — the file libreoffice produced from 38423-j20.docx).
Override with --pdf or XNAP_PDF env.
"""

import argparse
import os
import re
import sys

import fitz  # pymupdf

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from extract_ngap_asn1 import (  # noqa: E402
    extract_blocks, clean_asn1, find_ts_pdf,
)

REPO_ROOT = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
DEFAULT_PDF = find_ts_pdf("ts_138423v")
DEFAULT_OUT = os.path.abspath(os.path.join(REPO_ROOT, "codecs", "api", "asn1", "xnap"))

MODULE_DECL_RE = re.compile(r"^\s*(XnAP-[A-Za-z0-9\-]+)\s*\{", re.MULTILINE)

# Spec-author/PDF-extraction quirk: in XnAP-IEs a commented-out field's
# OPTIONAL marker lands on its own line. Source intent:
#   -- cHO-EstimatedArrivalProbability CHO-Probability OPTIONAL,
# extracted as:
#   -- cHO-EstimatedArrivalProbability CHO-Probability
#   OPTIONAL,
# The bare OPTIONAL parses as code and derails the surrounding
# SEQUENCE. We prefix it with `--` here. Confined to bare
# OPTIONAL[,]? lines following a `--` line whose tail looks like a
# CamelCase TypeRef.
_BARE_OPTIONAL_RE = re.compile(r"^\s*OPTIONAL,?\s*$")
_TYPE_TAIL_RE = re.compile(r"[A-Z][A-Za-z0-9\-]+\s*$")


# Namer collision: NBIoT-UL-DL-AlignmentOffset has enumerants
# `khz-7dot5, khz0, khz7dot5, ...`. asn1go's identifier sanitiser
# strips the `-` from `khz-7dot5`, collapsing it onto the positive
# `khz7dot5` Go const → duplicate-declaration build error. We rename
# the negative value to `khzNeg7dot5` (encoding is positional, so
# the wire format is untouched).
def patch_khz_negative(text: str) -> str:
    return text.replace("khz-7dot5", "khzNeg7dot5")


def patch_dangling_optional(text: str) -> str:
    lines = text.split("\n")
    for i in range(1, len(lines)):
        if not _BARE_OPTIONAL_RE.fullmatch(lines[i]):
            continue
        prev = lines[i - 1].strip()
        if prev.startswith("--") and _TYPE_TAIL_RE.search(prev):
            lines[i] = "-- " + lines[i].lstrip()
    return "\n".join(lines)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf",
                    default=os.environ.get("XNAP_PDF") or DEFAULT_PDF,
                    help="path to 3GPP TS 38.423 PDF")
    ap.add_argument("--out", default=DEFAULT_OUT,
                    help="output directory for XnAP-*.asn files")
    args = ap.parse_args()

    if not os.path.exists(args.pdf):
        print(f"XnAP PDF not found: {args.pdf}", file=sys.stderr)
        return 1
    os.makedirs(args.out, exist_ok=True)

    blocks = list(extract_blocks(args.pdf))
    print(f"found {len(blocks)} ASN1START/STOP blocks in {args.pdf}")

    for start_pg, end_pg, raw in blocks:
        m = MODULE_DECL_RE.search(raw)
        if not m:
            print(f"[warn] block pages {start_pg}-{end_pg}: no XnAP module decl",
                  file=sys.stderr)
            continue
        mod = m.group(1)
        cleaned = clean_asn1("-- ASN1START\n" + raw + "-- ASN1STOP\n")
        cleaned = patch_dangling_optional(cleaned)
        cleaned = patch_khz_negative(cleaned)
        out_path = os.path.join(args.out, f"{mod}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod:30s}  pages {start_pg:>3}-{end_pg:>3}  "
              f"{len(cleaned):>7d} bytes  -> {out_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
