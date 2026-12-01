#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract E2SM common ASN.1 definitions from the umbrella O-RAN WG3
E2SM specification (the "E2SM" PDF without an -KPM/-RC/-NI/-CCC/-LLC
suffix in the filename).

The umbrella spec defines `E2SM-CommonDataTypes` and related modules
that all the per-SM specs import. We pull them into
codecs/api/asn1/e2sm-common/ so per-SM codegen can resolve those
references via asn1go's cross-module symbol table.
"""

import argparse
import glob
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from extract_ngap_asn1 import extract_blocks, clean_asn1  # noqa: E402

REPO_ROOT = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
SPECS_DIR = os.path.abspath(os.path.join(REPO_ROOT, "specs", "oran"))
DEFAULT_OUT = os.path.abspath(os.path.join(
    REPO_ROOT, "codecs", "api", "asn1", "e2sm-common",
))

# Match any E2SM-* module declaration. The per-SM extractors handle
# their own module-prefix specifically; here we capture whatever the
# umbrella spec defines (typically E2SM-CommonDataTypes only).
MODULE_DECL_RE = re.compile(r"^\s*(E2SM-[A-Za-z0-9\-]+)\s*\{", re.MULTILINE)

# Patterns to find the umbrella spec specifically (no per-SM token).
UMBRELLA_PATTERNS = [
    "O-RAN.WG3.TS.E2SM-R*.pdf",
    "O-RAN.WG3.E2SM-R*.pdf",
]
# Exclude per-SM PDFs that would also match the loose patterns.
PER_SM_EXCLUDE = re.compile(r"E2SM-(KPM|RC|NI|CCC|LLC)", re.IGNORECASE)


def discover_pdf() -> str | None:
    seen = []
    for pat in UMBRELLA_PATTERNS:
        for p in glob.glob(os.path.join(SPECS_DIR, "**", pat),
                           recursive=True):
            if PER_SM_EXCLUDE.search(os.path.basename(p)):
                continue
            seen.append(p)
    if not seen:
        return None
    return max(seen, key=os.path.getmtime)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf",
                    default=os.environ.get("E2SM_COMMON_PDF") or discover_pdf(),
                    help="path to the umbrella O-RAN WG3 E2SM PDF")
    ap.add_argument("--out", default=DEFAULT_OUT,
                    help="output directory for E2SM-*.asn files (common defs)")
    args = ap.parse_args()

    if not args.pdf or not os.path.exists(args.pdf):
        print(f"Umbrella E2SM PDF not found under {SPECS_DIR}/. "
              f"Set E2SM_COMMON_PDF=<path> to override.", file=sys.stderr)
        sys.exit(1)
    os.makedirs(args.out, exist_ok=True)

    blocks = list(extract_blocks(args.pdf))
    print(f"E2SM (common): {len(blocks)} ASN1START/STOP blocks in {args.pdf}")

    kept = 0
    for start_pg, end_pg, raw in blocks:
        m = MODULE_DECL_RE.search(raw)
        if not m:
            continue
        mod = m.group(1)
        cleaned = clean_asn1("-- ASN1START\n" + raw + "-- ASN1STOP\n")
        out_path = os.path.join(args.out, f"{mod}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod:30s}  pages {start_pg:>3}-{end_pg:>3}  "
              f"{len(cleaned):>7d} bytes  -> {out_path}")
        kept += 1
    if kept == 0:
        print("[warn] no E2SM-* module declarations found in umbrella spec",
              file=sys.stderr)


if __name__ == "__main__":
    main()
