#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract E2AP ASN.1 definitions from an O-RAN WG3 E2AP spec PDF.

For each `-- ASN1START` / `-- ASN1STOP` block: identify the module
name from the `E2AP-Xxx {` declaration and write under
codecs/api/asn1/e2ap/.

Default PDF location is specs/oran/ — the gitignored drop folder
the user populates with O-RAN spec PDFs. Override with --pdf or
E2AP_PDF env.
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
DEFAULT_OUT = os.path.abspath(os.path.join(REPO_ROOT, "codecs", "api", "asn1", "e2ap"))

MODULE_DECL_RE = re.compile(r"^\s*(E2AP-[A-Za-z0-9\-]+)\s*\{", re.MULTILINE)

# Spec bugs in O-RAN WG3 E2AP-R004 v08.00: PDU-Contents and Constants
# disagree on the spelling of a few ProtocolIE-IDs (case differences
# and a "Registratino" typo). We normalise every occurrence to the
# canonical lowercase form — which matches the dominant convention
# used elsewhere in the spec for `id-E2node*` and for the matching
# procedure types `RICloadInformation` / `RICloadConfirm` /
# `RICloadRequest`. Fixes are safe to apply across all E2AP modules
# because the wrong-form strings only ever appear at the bug sites.
E2AP_ID_FIXES = [
    ("id-RICLoadMeasurementID",    "id-RICloadMeasurementID"),    # case
    ("id-E2NodeLoadMeasurementID", "id-E2nodeLoadMeasurementID"), # case
    ("id-RegistratinoRequest-E2",  "id-RegistrationRequest-E2"),  # typo
]


def apply_id_fixes(module: str, text: str) -> str:
    for wrong, right in E2AP_ID_FIXES:
        n = text.count(wrong)
        if n:
            text = text.replace(wrong, right)
            print(f"  [fix] {module}: {wrong} -> {right} ({n}x)")
    return text


def discover_pdf() -> str | None:
    """Pick the most recent E2AP PDF dropped under specs/oran/."""
    patterns = [
        "O-RAN.WG3.E2AP*.pdf",
        "*E2AP*.pdf",
        "*e2ap*.pdf",
    ]
    seen = []
    for pat in patterns:
        seen.extend(glob.glob(os.path.join(SPECS_DIR, "**", pat),
                              recursive=True))
    if not seen:
        return None
    return max(seen, key=os.path.getmtime)


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf",
                    default=os.environ.get("E2AP_PDF") or discover_pdf(),
                    help="path to O-RAN WG3 E2AP spec PDF")
    ap.add_argument("--out", default=DEFAULT_OUT,
                    help="output directory for E2AP-*.asn files")
    args = ap.parse_args()

    if not args.pdf or not os.path.exists(args.pdf):
        print(f"E2AP PDF not found. Drop it under {SPECS_DIR}/, override with "
              f"--pdf <path> or E2AP_PDF=<path>.", file=sys.stderr)
        sys.exit(1)
    os.makedirs(args.out, exist_ok=True)

    blocks = list(extract_blocks(args.pdf))
    print(f"found {len(blocks)} ASN1START/STOP blocks in {args.pdf}")

    for start_pg, end_pg, raw in blocks:
        m = MODULE_DECL_RE.search(raw)
        if not m:
            print(f"[warn] block pages {start_pg}-{end_pg}: no E2AP module decl",
                  file=sys.stderr)
            continue
        mod = m.group(1)
        cleaned = clean_asn1("-- ASN1START\n" + raw + "-- ASN1STOP\n")
        cleaned = apply_id_fixes(mod, cleaned)
        out_path = os.path.join(args.out, f"{mod}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod:30s}  pages {start_pg:>3}-{end_pg:>3}  "
              f"{len(cleaned):>7d} bytes  -> {out_path}")


if __name__ == "__main__":
    main()
