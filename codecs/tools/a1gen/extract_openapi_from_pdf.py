#!/usr/bin/env python3
"""Extract the normative OpenAPI documents from the O-RAN A1AP PDF.

O-RAN.WG2.TS.A1AP Annex A carries the A1 OpenAPI documents as YAML text
(A.2 policy management, A.3 enrichment information, A.4 ML model
management). The PDF is the only published form, so this tool lifts the
YAML out of the page text, removes the page chrome (copyright footer,
page number, document designator) and re-joins the lines the page layout
wrapped, then checks that each document parses as YAML and carries the
expected `openapi:` and `info.version` fields before writing it.

    extract_openapi_from_pdf.py specs/oran/wg2/O-RAN.WG2.TS.A1AP-R005-v06.00.pdf \
        -o codecs/api/openapi/a1

Nothing in the documents is rewritten beyond undoing the PDF layout: the
output is the specification's own text.
"""

import argparse
import hashlib
import os
import re
import sys

import fitz  # pymupdf
import yaml

CHROME_RE = [
    re.compile(r"^\s*©\s*\d{4}\s+by the O-RAN ALLIANCE.*$"),
    re.compile(r"^\s*O-RAN\.WG\d+\.TS\.[A-Za-z0-9&.\-]+\s*$"),
    re.compile(r"^\s*\d{1,3}\s*$"),  # bare page number
]

# Annex clause heading → output file. The titles are the clause titles
# in the document; the file names follow the service names of clause 5.
DOCUMENTS = {
    "Policy management API": "A1-P.yaml",
    "Enrichment information API": "A1-EI.yaml",
    "ML model management API": "A1-ML.yaml",
}

TOP_LEVEL_RE = re.compile(r"^[A-Za-z][A-Za-z0-9_-]*:")

# Defects in the published text that stop the YAML from parsing. Each
# entry is applied verbatim and reported; the list is the complete record
# of every deviation from the PDF text.
FIXES = {
    "A1-EI.yaml": [
        # A.3 EiTypeObject.description ends with a doubled closing quote,
        # which YAML reads as an escaped quote inside the scalar.
        ("and the job constraints''", "and the job constraints'"),
    ],
}
ANNEX_CLAUSE_RE = re.compile(r"^A\.(\d+)\s*$")


def page_lines(pdf_path):
    """Yield the page text line by line, with the indentation of the
    monospace (YAML) lines taken from the glyph position rather than from
    the text layer: the layout sometimes carries leading blanks as a
    horizontal offset instead of space glyphs, which the plain text
    extraction would lose."""
    doc = fitz.open(pdf_path)
    for page in doc:
        yield None  # page boundary marker
        lines = []
        for block in page.get_text("dict")["blocks"]:
            for line in block.get("lines", []):
                spans = line.get("spans") or []
                if not spans:
                    continue
                text = "".join(span["text"] for span in spans)
                font = spans[0]["font"]
                lines.append((line["bbox"][1], line["bbox"][0], font, spans[0]["size"], text))
        lines.sort(key=lambda item: (round(item[0], 1), item[1]))
        code = [item for item in lines if "Courier" in item[2]]
        margin = min((item[1] for item in code), default=0.0)
        for _, x0, font, size, text in lines:
            if "Courier" in font:
                # Courier advance width is 0.6 em.
                offset = int(round((x0 - margin) / (0.6 * size)))
                text = " " * max(offset, 0) + text
            yield text.rstrip()


def is_chrome(line):
    return any(r.match(line) for r in CHROME_RE)


def split_documents(lines):
    """Return {title: [raw lines]} for each annex OpenAPI document."""
    docs = {}
    current = None
    pending_clause = None
    for line in lines:
        if line is None:
            continue
        m = ANNEX_CLAUSE_RE.match(line)
        if m:
            pending_clause = int(m.group(1))
            continue
        if pending_clause is not None:
            title = line.strip()
            pending_clause = None
            if title in DOCUMENTS:
                current = title
                docs[current] = []
                continue
            if current is not None and title.startswith("Annex"):
                current = None
            continue
        if line.startswith("Annex (informative)"):
            current = None
        if current is not None:
            docs[current].append(line)
    return docs


def clean(raw):
    """Drop page chrome and re-join lines the page layout wrapped."""
    out = []
    for line in raw:
        if is_chrome(line):
            continue
        stripped = line.strip()
        if stripped == "" and out and out[-1] == "":
            continue
        # A non-indented line that is not a top-level key is the tail of
        # a line the PDF wrapped: append it to the previous content line.
        if line and not line.startswith(" ") and not TOP_LEVEL_RE.match(line) and stripped != "":
            j = len(out) - 1
            while j >= 0 and out[j] == "":
                j -= 1
            if j >= 0:
                out[j] = out[j] + " " + stripped
                del out[j + 1:]
                continue
        out.append(line)
    # trim leading/trailing blank lines
    while out and out[0] == "":
        out.pop(0)
    while out and out[-1] == "":
        out.pop()
    return "\n".join(out) + "\n"


def check(name, text):
    doc = yaml.safe_load(text)
    if not isinstance(doc, dict) or "openapi" not in doc or "info" not in doc or "version" not in doc["info"]:
        raise SystemExit(f"{name}: not an OpenAPI document (openapi/info.version missing)")
    if "paths" not in doc or "components" not in doc:
        raise SystemExit(f"{name}: paths/components missing")
    return doc


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("pdf")
    ap.add_argument("-o", "--output-dir", required=True)
    args = ap.parse_args()

    digest = hashlib.sha256(open(args.pdf, "rb").read()).hexdigest()
    designator = os.path.basename(args.pdf).removesuffix(".pdf")
    docs = split_documents(page_lines(args.pdf))
    missing = [t for t in DOCUMENTS if t not in docs]
    if missing:
        raise SystemExit(f"annex documents not found: {missing}")
    os.makedirs(args.output_dir, exist_ok=True)
    for title, filename in DOCUMENTS.items():
        text = clean(docs[title])
        for before, after in FIXES.get(filename, []):
            if before not in text:
                raise SystemExit(f"{filename}: recorded fix no longer applies: {before!r}")
            text = text.replace(before, after, 1)
            print(f"{filename}: applied recorded fix {before!r} -> {after!r}")
        parsed = check(filename, text)
        header = (
            f"# {designator} Annex A: {title} (OpenAPI {parsed['openapi']}, API version {parsed['info']['version']}).\n"
            f"# Extracted verbatim from the PDF (sha256 {digest}) by codecs/tools/a1gen/extract_openapi_from_pdf.py;\n"
            f"# only page chrome and layout line wraps were removed. Do not edit.\n"
        )
        path = os.path.join(args.output_dir, filename)
        with open(path, "w", encoding="utf-8", newline="\n") as f:
            f.write(header + text)
        print(f"{path}: {title}, API {parsed['info']['version']}, {len(parsed['paths'])} paths, {len(parsed['components'].get('schemas', {}))} schemas")
    return 0


if __name__ == "__main__":
    sys.exit(main())
