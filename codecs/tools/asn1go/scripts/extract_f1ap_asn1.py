#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract the F1AP ASN.1 definitions (section 9.4) from TS 38.473.

Reuses the shared NGAP extractor scaffolding (page-chrome scrub,
Unicode→ASCII normalisation, hyphen-wrap rejoin). For each
`-- ASN1START` / `-- ASN1STOP` block: identifies the module name
from the `F1AP-Xxx {` declaration and writes the cleaned text under
codecs/api/asn1/f1ap/.

Default spec path is the gnb-c sibling repo's 3GPP folder (the user's
canonical TS 38.473 v19.2.0 copy); override with --pdf or F1AP_PDF env.
"""

import argparse
import os
import re
import sys

import fitz  # pymupdf

# Reuse the helpers from the NGAP extractor — same PDF cleanup logic.
HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from extract_ngap_asn1 import (  # noqa: E402
    extract_blocks, clean_asn1,
)

REPO_ROOT = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
WORK_PARENT = os.path.abspath(os.path.join(REPO_ROOT, ".."))
DEFAULT_PDF = os.path.abspath(os.path.join(
    WORK_PARENT, "mmt-studio-gnb-c", "specs", "3gpp", "ts_138473v190200p.pdf",
))
DEFAULT_OUT = os.path.abspath(os.path.join(REPO_ROOT, "codecs", "api", "asn1", "f1ap"))

MODULE_DECL_RE = re.compile(r"^\s*(F1AP-[A-Za-z0-9\-]+)\s*\{", re.MULTILINE)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf", default=os.environ.get("F1AP_PDF", DEFAULT_PDF),
                    help="path to TS 38.473 PDF")
    ap.add_argument("--out", default=DEFAULT_OUT,
                    help="output directory for F1AP-*.asn files")
    args = ap.parse_args()

    if not os.path.exists(args.pdf):
        print(f"PDF not found: {args.pdf}", file=sys.stderr)
        print("Override with --pdf <path> or F1AP_PDF=<path>", file=sys.stderr)
        sys.exit(1)
    os.makedirs(args.out, exist_ok=True)

    blocks = list(extract_blocks(args.pdf))
    print(f"found {len(blocks)} ASN1START/STOP blocks")

    for start_pg, end_pg, raw in blocks:
        m = MODULE_DECL_RE.search(raw)
        if not m:
            print(f"[warn] block pages {start_pg}-{end_pg}: no F1AP module decl",
                  file=sys.stderr)
            continue
        mod = m.group(1)
        cleaned = clean_asn1("-- ASN1START\n" + raw + "-- ASN1STOP\n")
        out_path = os.path.join(args.out, f"{mod}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod:30s}  pages {start_pg:>3}-{end_pg:>3}  "
              f"{len(cleaned):>7d} bytes  -> {out_path}")


if __name__ == "__main__":
    main()
