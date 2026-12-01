#!/usr/bin/env python3
"""Extract the normative JSON schemas from the O-RAN A1TD PDF.

O-RAN.WG2.TS.A1TD carries, as JSON text in the clauses themselves, the
common data types schema (clause 6.3), the generic policy status schema
(clause 7.1), the generic EI job status schema (clause 9.1), and per
policy type (clause 7.2.N) and per EI type (clause 9.2.N) the schemas an
A1-P / A1-EI Producer serves in its PolicyTypeObject / EiTypeObject. The
PDF is the only published form, so this tool lifts each schema out of the
page text, removes the page chrome, re-joins the JSON strings the page
layout wrapped, checks that the result parses as JSON, and writes one
file per schema named by the clause it sits in:

    <PolicyTypeId>.policy.json          (7.2.N.3.1)
    <PolicyTypeId>.status.json          (7.2.N.3.2, when the type defines its own)
    <EiTypeId>.eijobdefinition.json     (9.2.N.3.1)
    <EiTypeId>.eijobconstraints.json    (9.2.N.3.2)
    <EiTypeId>.eijobstatus.json         (9.2.N.3.3, when the type defines its own)
    <EiTypeId>.eijobresult.json         (9.2.N.3.4)
    common_<version>.json               (6.3)
    PolicyStatusObject.json             (7.1)
    EiJobStatusObject.json              (9.1)

Types whose clause says "the generic ... schema is used" get no file of
their own; the producer serves the generic schema for them.

    extract_jsonschema_from_pdf.py specs/oran/wg2/O-RAN.WG2.TS.A1TD-R005-v12.00.pdf \
        -o codecs/api/jsonschema/a1td

Only the PDF layout is undone, plus the recorded fixes in FIXES and the
restoration of the common schema each type schema embeds under "$defs"
(the document leaves that value blank as a placeholder); descriptions the
layout split across lines are re-joined with a single space. MANIFEST.json
records the source digest and every fix applied.
"""

import argparse
import hashlib
import json
import os
import re
import sys

import fitz  # pymupdf

CHROME_RE = [
    re.compile(r"^\s*©\s*\d{4}\s+by the O-RAN ALLIANCE.*$"),
    re.compile(r"^\s*O-RAN\.WG\d+\.TS\.[A-Za-z0-9&.\-]+\s*$"),
    re.compile(r"^\s*\d{1,3}\s*$"),  # bare page number
]
POLICY_TYPE_RE = re.compile(r"^PolicyTypeId:\s*(\S+)\s*$")
EI_TYPE_RE = re.compile(r"^EiTypeId:\s*(\S+)\s*$")
SCHEMA_KEY_RE = re.compile(r'^\s*"\$schema"\s*:')
CLAUSE_RE = re.compile(r"^(\d+(?:\.\d+)+)\s*$")

# Defects in the published text that stop a schema from parsing or make
# its identifier invalid. Each entry names one whole text line and its
# replacement; it is applied to the page text before the blocks are
# assembled, must apply exactly once in the document, and is recorded in
# the manifest. The list is the complete record of every deviation from
# the PDF text.
FIXES = [
    # 7.2.3.3.1 (Traffic steering preference): the "$id" line lacks the
    # separating comma, and the identifier contains a space, which RFC
    # 3986 does not allow in a URI; the other type identifiers of the
    # document are written without one.
    ('  "$id": "https://schemas.o-ran.org/jsonschemas/a1td/oran_ trafficsteeringpreference_6.0.1"',
     '  "$id": "https://schemas.o-ran.org/jsonschemas/a1td/oran_trafficsteeringpreference_6.0.1",'),
    # 7.2.8.3.1 (Load balancing): the "properties" keyword of the second
    # lbObjectives alternative lacks its opening quote.
    ('  properties": {', '  "properties": {'),
]

EI_SUFFIXES = {1: "eijobdefinition", 2: "eijobconstraints", 3: "eijobstatus", 4: "eijobresult"}
POLICY_SUFFIXES = {1: "policy", 2: "status"}


def page_lines(pdf_path):
    doc = fitz.open(pdf_path)
    for page in doc:
        for line in page.get_text().splitlines():
            yield line.rstrip()


def is_chrome(line):
    return any(r.match(line) for r in CHROME_RE)


def join_wrapped_strings(lines):
    """Join lines while a JSON string is open at the end of a line."""
    out = []
    buf = None
    for line in lines:
        buf = line if buf is None else buf + " " + line.strip()
        in_string = False
        escaped = False
        for ch in buf:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_string = not in_string
        if in_string:
            continue
        out.append(buf)
        buf = None
    if buf is not None:
        out.append(buf)
    return out


def brace_depth(line, depth):
    in_string = False
    escaped = False
    for ch in line:
        if in_string:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_string = False
        elif ch == '"':
            in_string = True
        elif ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
    return depth


def collect_blocks(lines):
    """Return [(start line, clause, [json lines])] for every "$schema" block,
    with the clause number in force where the block starts."""
    blocks = []
    clause = ""
    i = 0
    while i < len(lines):
        m = CLAUSE_RE.match(lines[i])
        if m:
            clause = m.group(1)
        if SCHEMA_KEY_RE.match(lines[i]):
            body = ["{"]  # the opening brace precedes "$schema"; restored when the layout dropped it
            depth = 1
            k = i
            while k < len(lines):
                if is_chrome(lines[k]) or lines[k].strip() == "":
                    k += 1
                    continue
                body.append(lines[k])
                depth = brace_depth(lines[k], depth)
                if depth == 0:
                    break
                k += 1
            blocks.append((i, clause, join_wrapped_strings(body)))
            i = k + 1
        else:
            i += 1
    return blocks


def type_ids(lines):
    """Map clause prefix "7.2.N" / "9.2.N" -> type identifier."""
    ids = {}
    clause = ""
    for line in lines:
        m = CLAUSE_RE.match(line)
        if m:
            clause = m.group(1)
            continue
        for regex in (POLICY_TYPE_RE, EI_TYPE_RE):
            m = regex.match(line)
            if m:
                ids[".".join(clause.split(".")[:3])] = m.group(1)
    return ids


def name_for(clause, ids, parsed):
    parts = clause.split(".")
    sid = parsed.get("$id", "")
    if "/common_" in sid:
        return "common_" + sid.rsplit("_", 1)[1]
    if parts[:2] == ["7", "1"]:
        return "PolicyStatusObject"
    if parts[:2] == ["9", "1"]:
        return "EiJobStatusObject"
    if parts[:2] == ["7", "2"] and len(parts) >= 5:
        ident = ids.get(".".join(parts[:3]))
        suffix = POLICY_SUFFIXES.get(int(parts[4]))
        return f"{ident}.{suffix}" if ident and suffix else None
    if parts[:2] == ["9", "2"] and len(parts) >= 5:
        ident = ids.get(".".join(parts[:3]))
        suffix = EI_SUFFIXES.get(int(parts[4]))
        return f"{ident}.{suffix}" if ident and suffix else None
    return None


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("pdf")
    ap.add_argument("-o", "--output-dir", required=True)
    args = ap.parse_args()
    digest = hashlib.sha256(open(args.pdf, "rb").read()).hexdigest()
    designator = os.path.basename(args.pdf).removesuffix(".pdf")

    lines = list(page_lines(args.pdf))
    # The normative schemas end where the informative annexes (policy and
    # EI examples, written with "..." placeholders) begin.
    for idx, line in enumerate(lines):
        if line.startswith("Annex A (Informative)") and idx > 1000:
            lines = lines[:idx]
            break
    fixes = []
    applied = {before: 0 for before, _ in FIXES}
    for idx, line in enumerate(lines):
        for before, after in FIXES:
            if line == before:
                lines[idx] = after
                applied[before] += 1
                fixes.append({"line": idx, "fix": before.strip(), "replacement": after.strip()})
    for before, count in applied.items():
        if count != 1:
            raise SystemExit(f"recorded fix applied {count} times, expected once: {before.strip()!r}")

    ids = type_ids(lines)
    blocks = collect_blocks(lines)
    os.makedirs(args.output_dir, exist_ok=True)
    written = []
    common = {}  # $id -> parsed common data types schema
    placeholder = re.compile(r'"(https://schemas\.o-ran\.org/jsonschemas/a1td/common_[0-9.]+)":\s*\n\s*\}')
    for start, clause, body in blocks:
        text = "\n".join(body) + "\n"
        # The type schemas end with a "$defs" placeholder naming the common
        # data types schema by its $id and leaving the value blank: the
        # document embeds that schema by reference (A1TD clause 6.3). The
        # embedded resource is restored from the common schema extracted
        # from clause 6.3 under the same $id, which is what the type
        # schemas' "$ref": "/jsonschemas/a1td/common_<v>#/$defs/..."
        # references resolve against.
        for m in placeholder.finditer(text):
            cid = m.group(1)
            if cid not in common:
                raise SystemExit(f"schema block at text line {start}: $defs placeholder for {cid} precedes the common schema")
            text = text.replace(m.group(0), f'"{cid}": {json.dumps(common[cid])}\n  }}', 1)
            fixes.append({"line": start, "embedded": cid})
        try:
            parsed = json.loads(text)
        except json.JSONDecodeError as e:
            raise SystemExit(f"schema block at text line {start} (clause {clause}): {e}\n{text[:800]}")
        if "/common_" in parsed.get("$id", "") and "$defs" in parsed:
            common[parsed["$id"]] = parsed
        name = name_for(clause, ids, parsed)
        if name is None:
            raise SystemExit(f"schema block at text line {start} (clause {clause}) has no place in the naming scheme")
        if any(w == name for w, _ in written):
            raise SystemExit(f"schema {name} appears twice (clause {clause})")
        path = os.path.join(args.output_dir, name + ".json")
        with open(path, "w", encoding="utf-8", newline="\n") as f:
            json.dump(parsed, f, indent=2, ensure_ascii=False)
            f.write("\n")
        written.append((name, parsed.get("$id", "")))
        print(f"{path}: clause {clause}, $id {parsed.get('$id', '')}")
    manifest = {
        "source": designator,
        "sha256": digest,
        "tool": "codecs/tools/a1gen/extract_jsonschema_from_pdf.py",
        "schemas": {name: schema_id for name, schema_id in written},
        "fixes": fixes,
    }
    with open(os.path.join(args.output_dir, "MANIFEST.json"), "w", encoding="utf-8", newline="\n") as f:
        json.dump(manifest, f, indent=2)
        f.write("\n")
    print(f"{len(written)} schemas")
    return 0


if __name__ == "__main__":
    sys.exit(main())
