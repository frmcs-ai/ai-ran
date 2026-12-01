#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract E1AP ASN.1 definitions (3GPP TS 37.483) from the spec PDF.

Same scaffolding as extract_ngap_asn1 / extract_xnap_asn1. Module
prefix is `E1AP-Xxx`. Output: codecs/api/asn1/e1ap/.

Default PDF: resolved by ts_137483v prefix under specs/3gpp/ (Rel-19
v19.2.0 — from 37483-j20.docx via libreoffice). Override with --pdf
or E1AP_PDF env.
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
DEFAULT_PDF = find_ts_pdf("ts_137483v")
DEFAULT_OUT = os.path.abspath(os.path.join(REPO_ROOT, "codecs", "api", "asn1", "e1ap"))

MODULE_DECL_RE = re.compile(r"^\s*(E1AP-[A-Za-z0-9\-]+)\s*\{", re.MULTILINE)

# PDF-extraction artifact in TS 37.483: the IE-extension catalogue
# line `EXTENSION BCBearerContextNGU-TNLInfoatNGRAN-Request PRESENCE
# optional},` came out with the type-name and the PRESENCE keyword
# concatenated into one token `BCBearerContextNGU-TNLInfoatNGRAN-
# RequestPRESENCE`, breaking the IE-Field-Pair grammar. Re-insert the
# space so asn1go sees the canonical two tokens.
def patch_concatenated_presence(text: str) -> str:
    return text.replace(
        "BCBearerContextNGU-TNLInfoatNGRAN-RequestPRESENCE",
        "BCBearerContextNGU-TNLInfoatNGRAN-Request PRESENCE",
    )


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf",
                    default=os.environ.get("E1AP_PDF") or DEFAULT_PDF,
                    help="path to 3GPP TS 37.483 PDF")
    ap.add_argument("--out", default=DEFAULT_OUT,
                    help="output directory for E1AP-*.asn files")
    args = ap.parse_args()

    if not os.path.exists(args.pdf):
        print(f"E1AP PDF not found: {args.pdf}", file=sys.stderr)
        return 1
    os.makedirs(args.out, exist_ok=True)

    blocks = list(extract_blocks(args.pdf))
    print(f"found {len(blocks)} ASN1START/STOP blocks in {args.pdf}")

    for start_pg, end_pg, raw in blocks:
        m = MODULE_DECL_RE.search(raw)
        if not m:
            print(f"[warn] block pages {start_pg}-{end_pg}: no E1AP module decl",
                  file=sys.stderr)
            continue
        mod = m.group(1)
        cleaned = clean_asn1("-- ASN1START\n" + raw + "-- ASN1STOP\n")
        cleaned = patch_concatenated_presence(cleaned)
        out_path = os.path.join(args.out, f"{mod}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod:30s}  pages {start_pg:>3}-{end_pg:>3}  "
              f"{len(cleaned):>7d} bytes  -> {out_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
