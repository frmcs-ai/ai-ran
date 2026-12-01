#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract the OpenAPI 3.0.1 schema block from the O-RAN WG3 E2SM-CCC
spec PDF.

E2SM-CCC does not use ASN.1. Section 9.4.2 ("JSON Schema Definitions")
of the spec embeds a complete OpenAPI document whose
`components.schemas` is the canonical IE catalogue. The schemas are
conveyed inside E2AP messages as an OCTET STRING with JSON encoding.

This script:
  1. Reads the spec PDF (auto-discovered under specs/oran/).
  2. Concatenates all text after stripping PDF page chrome
     (copyright lines, page numbers, spec id).
  3. Finds `"openapi"` in the concatenated text, walks back to the
     preceding `{`, then scans forward tracking brace depth to find
     the matching `}` that closes the OpenAPI document.
  4. Validates by parsing with `json.loads`.
  5. Writes the (re-serialised, indented) JSON to
     codecs/api/openapi/e2sm-ccc/E2SM-CCC.openapi.json.
"""

import argparse
import glob
import json
import os
import re
import sys

import fitz  # pymupdf

HERE = os.path.dirname(os.path.abspath(__file__))
REPO_ROOT = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
SPECS_DIR = os.path.abspath(os.path.join(REPO_ROOT, "specs", "oran"))
DEFAULT_OUT = os.path.abspath(os.path.join(
    REPO_ROOT, "codecs", "api", "openapi", "e2sm-ccc", "E2SM-CCC.openapi.json",
))

# PDF-page chrome to drop before scanning for the JSON block.
CHROME_PATTERNS = [
    re.compile(r"^\s*©\s*\d{4}\s+by the O-RAN ALLIANCE.*$"),
    re.compile(r"^\s*Copyright.*O-RAN.*$", re.IGNORECASE),
    re.compile(r"^\s*O-RAN\.WG3\.TS\.[A-Za-z0-9\.\-]+\s*$"),
    re.compile(r"^\s*\d{1,3}\s*$"),  # bare page number
]


def is_chrome(line: str) -> bool:
    return any(p.match(line) for p in CHROME_PATTERNS)


def discover_pdf() -> str | None:
    seen = []
    for pat in ("*E2SM-CCC*.pdf", "*e2sm-ccc*.pdf"):
        seen.extend(glob.glob(os.path.join(SPECS_DIR, "**", pat),
                              recursive=True))
    if not seen:
        return None
    return max(seen, key=os.path.getmtime)


def fold_in_string_newlines(s: str) -> str:
    """PyMuPDF splits long string tokens across PDF lines, leaving literal
    newlines inside JSON string literals like
        "emergency-
        wake-up-command-supported"
    which strict JSON forbids. Inside `"..."` strings we drop newlines and
    the run of whitespace following them (so the soft-wrap collapses to a
    seamless concatenation)."""
    out = []
    in_str = False
    esc = False
    i = 0
    n = len(s)
    while i < n:
        c = s[i]
        if in_str:
            if esc:
                out.append(c)
                esc = False
                i += 1
                continue
            if c == "\\":
                out.append(c)
                esc = True
                i += 1
                continue
            if c == '"':
                in_str = False
                out.append(c)
                i += 1
                continue
            if c in "\r\n":
                # Skip this newline and any leading whitespace on the next line.
                j = i + 1
                while j < n and s[j] in " \t\r\n":
                    j += 1
                i = j
                continue
            out.append(c)
            i += 1
            continue
        if c == '"':
            in_str = True
        out.append(c)
        i += 1
    return "".join(out)


def strip_trailing_commas(s: str) -> str:
    """The CCC spec leaves trailing commas inside `enum` arrays and a few
    object literals (legal in JS5, not in strict JSON). Strip them outside
    of string literals, tracking escape sequences correctly."""
    out = []
    in_str = False
    esc = False
    i = 0
    n = len(s)
    while i < n:
        c = s[i]
        if in_str:
            out.append(c)
            if esc:
                esc = False
            elif c == "\\":
                esc = True
            elif c == '"':
                in_str = False
            i += 1
            continue
        if c == '"':
            in_str = True
            out.append(c)
            i += 1
            continue
        if c == ",":
            j = i + 1
            while j < n and s[j] in " \t\n\r":
                j += 1
            if j < n and s[j] in "}]":
                i += 1  # drop the comma
                continue
        out.append(c)
        i += 1
    return "".join(out)


def carve_openapi(text: str) -> str:
    """Locate the `{ "openapi": "3.0.1" … }` block by brace-depth scan."""
    anchor = text.find('"openapi"')
    if anchor < 0:
        raise SystemExit("no `\"openapi\"` token found in spec text")
    # Walk back to the opening `{`.
    start = text.rfind("{", 0, anchor)
    if start < 0:
        raise SystemExit("no opening `{` before `\"openapi\"`")
    # Scan forward tracking depth, respecting strings.
    depth = 0
    in_str = False
    esc = False
    for i in range(start, len(text)):
        c = text[i]
        if in_str:
            if esc:
                esc = False
            elif c == "\\":
                esc = True
            elif c == '"':
                in_str = False
            continue
        if c == '"':
            in_str = True
            continue
        if c == "{":
            depth += 1
        elif c == "}":
            depth -= 1
            if depth == 0:
                return text[start:i + 1]
    raise SystemExit("ran past end of text without closing the OpenAPI block")


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf",
                    default=os.environ.get("E2SM_CCC_PDF") or discover_pdf(),
                    help="path to O-RAN WG3 E2SM-CCC spec PDF")
    ap.add_argument("--out", default=DEFAULT_OUT,
                    help="output OpenAPI JSON path")
    args = ap.parse_args()

    if not args.pdf or not os.path.exists(args.pdf):
        print(f"E2SM-CCC PDF not found. Drop it under {SPECS_DIR}/, or set "
              f"E2SM_CCC_PDF=<path>.", file=sys.stderr)
        return 1

    doc = fitz.open(args.pdf)
    buf = []
    for pg in doc:
        for ln in pg.get_text().split("\n"):
            if is_chrome(ln):
                continue
            buf.append(ln)
    doc.close()
    text = "\n".join(buf)

    block = carve_openapi(text)
    block = fold_in_string_newlines(block)
    block = strip_trailing_commas(block)
    spec = json.loads(block)  # validates

    nschemas = len(spec.get("components", {}).get("schemas", {}))
    npaths = len(spec.get("paths", {}))
    title = spec.get("info", {}).get("title", "?")
    version = spec.get("info", {}).get("version", "?")

    os.makedirs(os.path.dirname(args.out), exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as f:
        json.dump(spec, f, indent=2)
        f.write("\n")
    print(f"E2SM-CCC: title={title}  version={version}  "
          f"schemas={nschemas}  paths={npaths}")
    print(f"  -> {args.out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
