#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract O-RAN E2 Service Model ASN.1 (E2SM-{KPM,RC,NI,CCC}) from a
WG3 E2SM spec PDF.

Same `-- ASN1START` / `-- ASN1STOP` extraction pattern as the NGAP
extractor. Module-name prefix is the only difference across SMs, so
this single script handles all four — pick with `--sm`.

Default PDF location is specs/oran/ — the gitignored drop folder.
Override with --pdf or E2SM_<SM>_PDF env (e.g. E2SM_KPM_PDF).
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

SMS = ("kpm", "rc", "ni", "ccc", "llc")

# Patterns relative to SPECS_DIR for auto-discovery. PDFs may have
# any vendor / version suffix; we just need the SM token in the name.
SM_PDF_PATTERNS = {
    "kpm": ["*E2SM-KPM*.pdf", "*e2sm-kpm*.pdf"],
    "rc":  ["*E2SM-RC*.pdf",  "*e2sm-rc*.pdf"],
    "ni":  ["*E2SM-NI*.pdf",  "*e2sm-ni*.pdf"],
    "ccc": ["*E2SM-CCC*.pdf", "*e2sm-ccc*.pdf"],
    "llc": ["*E2SM-LLC*.pdf", "*e2sm-llc*.pdf"],
}


def discover_pdf(sm: str) -> str | None:
    seen = []
    for pat in SM_PDF_PATTERNS[sm]:
        seen.extend(glob.glob(os.path.join(SPECS_DIR, "**", pat),
                              recursive=True))
    if not seen:
        return None
    return max(seen, key=os.path.getmtime)


def out_dir_for(sm: str) -> str:
    return os.path.abspath(os.path.join(
        REPO_ROOT, "codecs", "api", "asn1", f"e2sm-{sm}",
    ))


def module_re_for(sm: str) -> re.Pattern:
    # E2SM-KPM-IEs, E2SM-RC-IEs, etc. Some spec versions use the
    # bare "E2SM-<SM>" prefix; others nest with deeper hyphenation.
    prefix = f"E2SM-{sm.upper()}"
    return re.compile(rf"^\s*({re.escape(prefix)}-[A-Za-z0-9\-]+)\s*\{{",
                      re.MULTILINE)


def env_var_for(sm: str) -> str:
    return f"E2SM_{sm.upper()}_PDF"


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--sm", required=True, choices=SMS,
                    help="which service model to extract")
    ap.add_argument("--pdf", default=None,
                    help="path to O-RAN WG3 E2SM-<SM> spec PDF")
    ap.add_argument("--out", default=None,
                    help="output directory (defaults to codecs/api/asn1/e2sm-<sm>/)")
    args = ap.parse_args()

    pdf = args.pdf or os.environ.get(env_var_for(args.sm)) or discover_pdf(args.sm)
    out = args.out or out_dir_for(args.sm)

    if not pdf or not os.path.exists(pdf):
        print(f"E2SM-{args.sm.upper()} PDF not found. Drop it under "
              f"{SPECS_DIR}/, or set {env_var_for(args.sm)}=<path>.",
              file=sys.stderr)
        sys.exit(1)
    os.makedirs(out, exist_ok=True)

    mod_re = module_re_for(args.sm)
    blocks = list(extract_blocks(pdf))
    print(f"E2SM-{args.sm.upper()}: {len(blocks)} ASN1START/STOP blocks in {pdf}")

    for start_pg, end_pg, raw in blocks:
        m = mod_re.search(raw)
        if not m:
            print(f"[warn] block pages {start_pg}-{end_pg}: no "
                  f"E2SM-{args.sm.upper()} module decl", file=sys.stderr)
            continue
        mod = m.group(1)
        cleaned = clean_asn1("-- ASN1START\n" + raw + "-- ASN1STOP\n")
        out_path = os.path.join(out, f"{mod}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod:30s}  pages {start_pg:>3}-{end_pg:>3}  "
              f"{len(cleaned):>7d} bytes  -> {out_path}")


if __name__ == "__main__":
    main()
