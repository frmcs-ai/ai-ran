#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract YANG modules embedded inside O-RAN WG10 R005 spec PDFs.

R005 WG10 specs use the RFC 8407 / RFC 6087-style convention to embed
YANG inside prose: each module is wrapped in

    <CODE BEGINS> file "module-name.yang"
    module module-name {
      ...
    }
    <CODE ENDS>

The R005 TE&IV-DM spec (and others) ship 18+ modules this way. This
extractor walks every page, glues all text together, then iterates
`<CODE BEGINS>` / `<CODE ENDS>` blocks. Each block's filename is
taken from the `file "..."` directive on the BEGINS line; the body
between BEGINS and ENDS is written verbatim minus PDF page chrome
(copyright / page-num / spec-id lines).

Default input: any O1 PDF under specs/oran/o1/ that contains at
least one `<CODE BEGINS>` marker. Output: codecs/api/yang/<bundle>/
where <bundle> is derived from the spec filename (e.g. `teiv-dm`).
"""

import argparse
import glob
import os
import re
import sys

import fitz  # pymupdf

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
SPECS_DIR = os.path.abspath(os.path.join(REPO_ROOT, "specs", "oran", "o1"))
API_YANG = os.path.abspath(os.path.join(REPO_ROOT, "codecs", "api", "yang"))

CODE_BEGINS_RE = re.compile(
    r'<CODE\s+BEGINS>\s*(?:file\s+"([^"]+)")?', re.IGNORECASE
)
CODE_ENDS_RE = re.compile(r"<CODE\s+ENDS>", re.IGNORECASE)

CHROME = [
    re.compile(r"^\s*©\s*\d{4}\s+by the O-RAN ALLIANCE.*$"),
    re.compile(r"^\s*Copyright.*O-RAN.*$", re.IGNORECASE),
    re.compile(r"^\s*O-RAN\.WG\d+\.TS\.[A-Za-z0-9&\.\-\s]+\s*$"),
    re.compile(r"^\s*\d{1,3}\s*$"),  # bare page number
]


def is_chrome(line: str) -> bool:
    return any(p.match(line) for p in CHROME)


# Suggest a bundle dir name based on the spec filename, e.g.
#   "O-RAN.WG10.TS.TE&IV-DM.0-R005-v04.00.pdf" -> "teiv-dm"
def bundle_dir_for(pdf_path: str) -> str:
    name = os.path.basename(pdf_path)
    m = re.search(r"WG\d+\.TS\.([A-Za-z0-9&]+(?:-[A-Za-z0-9&]+)*)",
                  name, re.IGNORECASE)
    base = m.group(1) if m else os.path.splitext(name)[0]
    base = base.replace("&", "")
    return base.lower().rstrip(".0").rstrip(".")


def extract_blocks(pdf_path: str):
    doc = fitz.open(pdf_path)
    full = []
    for pg in doc:
        for ln in pg.get_text().split("\n"):
            if is_chrome(ln):
                continue
            full.append(ln)
    doc.close()
    text = "\n".join(full)

    idx = 0
    n = len(text)
    while idx < n:
        m = CODE_BEGINS_RE.search(text, idx)
        if not m:
            break
        fname = m.group(1) or None
        # The regex's trailing `\s*` already consumed any whitespace
        # (including a newline) after `<CODE BEGINS>` / the optional
        # `file "..."` directive — m.end() lands at the body start.
        body_start = m.end()

        e = CODE_ENDS_RE.search(text, body_start)
        if not e:
            print(f"[warn] CODE BEGINS at offset {m.start()} has no ENDS",
                  file=sys.stderr)
            break
        body_end = e.start()
        # Trim trailing whitespace on the body
        body = text[body_start:body_end].rstrip() + "\n"

        # If filename wasn't on the BEGINS line, sniff `module <name> {`
        if not fname:
            mm = re.search(r"\bmodule\s+([\w\-\.]+)\s*\{", body)
            if mm:
                fname = mm.group(1) + ".yang"

        yield (fname, body, m.start(), e.end())
        idx = e.end()


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf",
                    help="PDF to extract from (defaults to scanning all "
                         "*.pdf under specs/oran/o1/ that contain "
                         "<CODE BEGINS>)")
    ap.add_argument("--out", default=None,
                    help="output directory (defaults to "
                         "codecs/api/yang/<bundle>/)")
    args = ap.parse_args()

    pdfs = [args.pdf] if args.pdf else sorted(glob.glob(
        os.path.join(SPECS_DIR, "*.pdf")))

    overall = 0
    for pdf in pdfs:
        if not os.path.exists(pdf):
            print(f"[skip] not found: {pdf}", file=sys.stderr)
            continue
        # Peek: does this PDF have any CODE BEGINS at all?
        with fitz.open(pdf) as doc:
            quick = "".join(pg.get_text() for pg in doc)
        if "<CODE BEGINS>" not in quick and "<CODE  BEGINS>" not in quick:
            print(f"[skip] no YANG blocks in {os.path.basename(pdf)}")
            continue

        out_dir = args.out or os.path.join(API_YANG, bundle_dir_for(pdf))
        os.makedirs(out_dir, exist_ok=True)
        print(f"=== {os.path.basename(pdf)} -> {out_dir} ===")

        kept = 0
        for fname, body, *_ in extract_blocks(pdf):
            if not fname:
                print("  [warn] block has no filename / no module decl, skipping",
                      file=sys.stderr)
                continue
            path = os.path.join(out_dir, fname)
            with open(path, "w", encoding="utf-8") as f:
                f.write(body)
            print(f"  {fname:50s}  {len(body):>7d} bytes")
            kept += 1
        print(f"  -> {kept} YANG modules written")
        overall += kept

    print(f"\ntotal: {overall} YANG modules extracted")
    return 0


if __name__ == "__main__":
    sys.exit(main())
