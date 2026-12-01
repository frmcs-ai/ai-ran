#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Extract the NGAP ASN.1 definitions (section 9.4) from TS 38.413 v19.2.0.

For each `-- ASN1START` / `-- ASN1STOP` block in the PDF:
  * strip ETSI / 3GPP page headers and footers
  * identify the module name from the "NGAP-Xxx {" declaration
  * write the cleaned ASN.1 to protocols/ngap/asn.1/NGAP-Xxx.asn
"""

import glob
import os
import re
import sys

import fitz  # pymupdf


HERE = os.path.dirname(os.path.abspath(__file__))
# Repo-wide spec layout: 3GPP TS PDFs live under <repo>/specs/3gpp/<domain>/,
# named ts_<num>v<ver>p__<Logical-Name>.pdf. Resolve recursively by the
# ts_<num>v prefix so the folder layout stays free to change.
REPO_ROOT = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
SPECS_3GPP = os.path.join(REPO_ROOT, "specs", "3gpp")


def find_ts_pdf(ts_prefix):
    """Resolve a 3GPP TS PDF by ts_<num>v prefix, newest version last."""
    hits = sorted(glob.glob(os.path.join(
        SPECS_3GPP, "**", ts_prefix + "*.pdf",
    ), recursive=True))
    return hits[-1] if hits else os.path.join(SPECS_3GPP, ts_prefix + ".pdf")


PDF_PATH = find_ts_pdf("ts_138413v")
OUT_DIR = os.path.abspath(os.path.join(
    HERE, "..", "protocols", "ngap", "asn.1",
))

# PDF page header/footer patterns (one line each).
HEADER_PATTERNS = [
    re.compile(r"^\s*ETSI\s*$"),
    re.compile(r"^\s*ETSI TS \d+ \d+ V[\d.]+ \(\d{4}-\d{2}\)\s*$"),
    re.compile(r"^\s*3GPP TS \d+\.\d+ version [\d.]+ Release \d+\s*$"),
    # 3GPP-style headers libreoffice-converted from .docx land in a
    # different shape: bare "3GPP" line, then "3GPP TS 38.423 V19.2.0
    # (2026-03)", then "(Release 19)" on its own line. None contains
    # the word "version" — match the V-prefix + dotted-version form.
    re.compile(r"^\s*3GPP\s*$"),
    re.compile(r"^\s*3GPP TS \d+\.\d+ V[\d.]+ \(\d{4}-\d{2}\)\s*$"),
    re.compile(r"^\s*\(Release \d+\)\s*$"),
    # section-number footer variations
    re.compile(r"^\s*\d+\s*$"),
    # O-RAN copyright footer line. Two known shapes:
    #   "© YYYY by the O-RAN ALLIANCE ..."         (newer specs)
    #   "Copyright   YYYY by the O-RAN Alliance ..." (older specs, e.g. NI)
    # The © is mapped to space in _UNI_TO_ASCII, so by scrub time both
    # shapes lead with whitespace or "Copyright".
    re.compile(r"^\s*\d{4}\s+by the O-?RAN.*$", re.IGNORECASE),
    re.compile(r"^\s*Copyright\s+\d{4}\s+by the O-?RAN.*$", re.IGNORECASE),
    # O-RAN spec id footer (e.g. "O-RAN.WG3.TS.E2AP-R004-v08.00" or
    # "ORAN-WG3.E2SM-NI-v01.00"). Allow lowercase (the version suffix
    # is typically "vNN.NN").
    re.compile(r"^\s*O-?RAN[-.][A-Za-z0-9.\-]+\s*$"),
]


def scrub_page_chrome(text: str) -> str:
    """Remove repeated ETSI/3GPP/O-RAN page-header cruft.

    Normalises typographic Unicode (en/em dashes, NBSP, curly quotes) to
    their ASCII equivalents BEFORE matching, so chrome lines that print
    "O‑RAN" with a Unicode hyphen still hit the ASCII patterns.
    """
    text = text.translate(_UNI_TO_ASCII)
    out = []
    for line in text.split("\n"):
        if any(p.match(line) for p in HEADER_PATTERNS):
            continue
        out.append(line)
    return "\n".join(out)


def extract_blocks(pdf_path: str):
    """Yield (start_page, end_page, raw_text) for every ASN1START..ASN1STOP block."""
    doc = fitz.open(pdf_path)
    full = ""
    # Collect page offsets so we can report which pages a block spans.
    page_offsets = [0]
    for i in range(doc.page_count):
        full += scrub_page_chrome(doc[i].get_text()) + "\n"
        page_offsets.append(len(full))

    def page_of(off):
        # binary-ish search
        for i in range(len(page_offsets) - 1):
            if page_offsets[i] <= off < page_offsets[i + 1]:
                return i + 1
        return doc.page_count

    start_re = re.compile(r"-- ASN1START")
    stop_re = re.compile(r"-- ASN1STOP")

    pos = 0
    while True:
        m_start = start_re.search(full, pos)
        if not m_start:
            return
        m_stop = stop_re.search(full, m_start.end())
        if not m_stop:
            print(f"[warn] unterminated ASN1START at offset {m_start.start()}",
                  file=sys.stderr)
            return
        raw = full[m_start.end():m_stop.start()]
        yield page_of(m_start.start()), page_of(m_stop.start()), raw
        pos = m_stop.end()


MODULE_DECL_RE = re.compile(
    r"^\s*(NGAP-[A-Za-z0-9\-]+)\s*\{", re.MULTILINE
)


_UNI_TO_ASCII = str.maketrans({
    "\u201c": '"', "\u201d": '"',  # curly double quotes
    "\u2018": "'", "\u2019": "'",  # curly single quotes
    "\u2013": "-",                  # en-dash
    "\u2014": "--",                 # em-dash
    "\u00a0": " ",                  # non-breaking space
    "\u00ad": "",                   # soft hyphen
    "\u2026": "...",                # ellipsis
    "\u00a9": " ",                  # copyright symbol \u2014 leading char on
                                    # O-RAN footer; turn into space so the
                                    # chrome regex anchors hit.
})


def ascii_normalize(text: str) -> str:
    """Convert typographic Unicode to ASCII that the ASN.1 lexer understands."""
    out = text.translate(_UNI_TO_ASCII)
    # Any remaining non-ASCII: drop and warn (shouldn't happen for NGAP).
    bad = [c for c in out if ord(c) > 0x7F]
    if bad:
        print(f"[warn] dropping {len(bad)} non-ASCII chars: {set(bad)}", file=sys.stderr)
        out = "".join(c for c in out if ord(c) <= 0x7F)
    return out


_HYPHEN_WRAP = re.compile(r"([A-Za-z0-9])-\s*$")
_IDENT_START = re.compile(r"^[A-Za-z]")

# Strong ASN.1 indicators — presence on a line definitively marks it
# as code, not comment continuation. Notably excludes `()` and `[]`,
# since prose comments routinely contain parenthetical references like
# `(3GPP TS 38.331)`.
_STRONG_ASN1 = re.compile(
    r"(::=|[{};]|\b(SEQUENCE|CHOICE|ENUMERATED|INTEGER|OCTET|BIT|"
    r"BOOLEAN|NULL|OPTIONAL|DEFAULT|IMPORTS|EXPORTS|FROM|BEGIN|END|"
    r"DEFINITIONS|CLASS|UNIQUE|WITH|SYNTAX|UNIVERSAL|APPLICATION|"
    r"PRIVATE|TRUE|FALSE)\b)"
)

# Positive prose signals: a terminal period, the abbreviation "etc.",
# or any of a small set of English stop words that appear constantly in
# the spec's prose annotations but never in ASN.1 type/value text.
_PROSE_HINT = re.compile(
    r"\.\s*$|\betc\.?\s*$"
    r"|\b(shall|may|this|the|that|whereas|otherwise|should|reported|"
    r"present|included|messages?|note|when|if|where|while)\b",
    re.IGNORECASE,
)


def rejoin_comment_wraps(lines):
    """
    O-RAN specs frequently wrap a single `--` comment across PDF lines
    without repeating the `--` on continuation lines. Patterns observed:

      (1) comma-end wrap (E2AP-IEs):
            -- Following IE … defined in F1AP, E1AP,
            XnAP, etc.

      (2) prose-paragraph wrap (E2SM-COMMON-IEs etc.):
            -- C-ifCUDUseparated: This IE shall be present …
            separated gNB, whereas from NearRT-RIC to E2 Node messages,
            this IE may not be included. More than 1 F1AP ID …

      (3) parenthetical reference wrap (E2SM-LLC):
            -- C-ifSPSList: … SPS configurations in the SPS-Config IE
            (3GPP TS 38.331) of the UE. It shall not be present otherwise.

      (4) one-word tail (E2SM-COMMON-IEs):
            -- whereas … this IE may not be included. To be reported by both MN and
            SN.

    After a `--` line, a non-blank, non-`--` line is treated as comment
    continuation when it lacks strong ASN.1 tokens (`::=`, `{};`, ASN.1
    keywords) AND carries a positive prose signal (terminal `.`, `etc.`,
    or any of a small set of English stop words). Otherwise the line is
    code and we stop wrapping.
    """
    def is_prose_continuation(line: str, prev_comment_ends_midsentence: bool) -> bool:
        s = line.strip()
        if not s or s.startswith("--"):
            return False
        if _STRONG_ASN1.search(line):
            return False
        if _PROSE_HINT.search(line):
            return True
        # Last-resort signal: previous `--` line ended mid-sentence
        # AND current line is a bare CamelCase identifier (token with
        # an internal hyphen or uppercase letter — e.g.
        # `GlobalenGNB-ID` after `… renamed`). We deliberately require
        # the hyphen/uppercase shape because single-word lines like
        # `iE-Extensions` are real ASN.1 field-name continuations.
        # If the line doesn't carry both hints, leave it as code.
        if not prev_comment_ends_midsentence:
            return False
        # Multi-token prose without any of the hint words: trust the
        # mid-sentence flag. Single bare identifiers stay code unless
        # they end with a period (caught by _PROSE_HINT above).
        return len(s.split()) >= 2

    def ends_midsentence(comment_line: str) -> bool:
        # comment_line starts with `--`. After stripping that and trailing
        # whitespace, look at the last non-space char. Sentence terminators
        # `.`, `?`, `!`, `:`, `;` and section markers (`*`) close the comment;
        # anything else (a word, comma, hyphen) suggests mid-sentence wrap.
        body = re.sub(r"^\s*--+\s*", "", comment_line).rstrip()
        if not body:
            return False
        return body[-1] not in ".!?:;*"

    out = []
    in_comment = False
    prev_midsentence = False
    for ln in lines:
        stripped = ln.lstrip()
        # Per X.680, `--` inside a string literal is just data; outside
        # one, it opens a comment that runs to EOL (or to the next `--`).
        # Detect the OUTSIDE-A-STRING position so XnAP-IEs lines like
        #   CapacityValueInfo, -- this IE …
        # arm the wrap detector even though they don't start with `--`.
        inline_idx = _inline_comment_start(ln)
        if stripped.startswith("--") or inline_idx >= 0:
            out.append(ln)
            in_comment = True
            tail = ln if stripped.startswith("--") else ln[inline_idx:]
            prev_midsentence = ends_midsentence(tail)
        elif ln.strip() == "":
            out.append(ln)
            in_comment = False
            prev_midsentence = False
        elif in_comment and is_prose_continuation(ln, prev_midsentence):
            out.append("-- " + stripped)
            # remain in_comment; treat the synthesised comment line's
            # terminator the same way for chained wraps.
            prev_midsentence = ends_midsentence("-- " + stripped)
        else:
            out.append(ln)
            in_comment = False
            prev_midsentence = False
    return out


def _inline_comment_start(line: str) -> int:
    """Return the byte index of an inline `--` outside any string
    literal, or -1 if none. We only count `--` as a comment opener
    when it isn't at the start (those cases go through the
    startswith("--") branch already)."""
    in_str = False
    i = 0
    while i < len(line) - 1:
        c = line[i]
        if c == '"':
            in_str = not in_str
            i += 1
            continue
        if not in_str and c == '-' and line[i + 1] == '-':
            # Skip leading whitespace + the leading "--…" form.
            if line[:i].strip() == "":
                return -1
            return i
        i += 1
    return -1


# Drop section-separator lines. Two shapes seen in O-RAN PDFs:
#   ________________________________________________________________
#   -- ---------------------------------------------------
# The second shape is technically a chain of empty ASN.1 comments
# (`--` opens, the next `--` closes, repeat) plus a stray trailing `-`
# at odd lengths. asn1go's lexer choked on that trailing dash before
# we started stripping the line outright.
_RULE_LINE = re.compile(r"^(?:--+\s*)?[_\-=*•·]{8,}\s*$")


def rejoin_hyphen_wraps(lines):
    """
    PyMuPDF breaks long identifiers across PDF line boundaries, leaving a
    hyphen at end-of-line and the rest on the next line:

        ... OF Aerial-UE-
        FlightInformationReportingControlItem

    ASN.1 allows hyphens inside identifiers, so rejoin those without a space.
    Only applied when the next non-blank line starts with a letter (an
    identifier continuation rather than a new declaration).
    """
    out = []
    i = 0
    while i < len(lines):
        cur = lines[i]
        m = _HYPHEN_WRAP.search(cur)
        if m and i + 1 < len(lines):
            # find next non-blank line
            j = i + 1
            while j < len(lines) and lines[j].strip() == "":
                j += 1
            if j < len(lines) and _IDENT_START.match(lines[j].lstrip()):
                # join current line (keeping the trailing '-') with next line's content
                joined = cur.rstrip() + lines[j].lstrip()
                out.append(joined)
                i = j + 1
                continue
        out.append(cur)
        i += 1
    return out


def clean_asn1(text: str) -> str:
    """
    Normalise PyMuPDF's output:
      * translate Unicode typography to ASCII
      * rejoin hyphen-wrapped identifiers split across PDF lines
      * collapse trailing whitespace on each line
      * drop stray blank lines that PyMuPDF inserts for PDF line boxes
      * preserve real blank lines between sections (keep max one)
    """
    text = ascii_normalize(text)
    lines = [ln.rstrip() for ln in text.split("\n")]
    # Drop PDF rule/separator lines (long runs of _ - = * etc.) that
    # PyMuPDF emits where the spec uses horizontal rules. They are not
    # valid ASN.1 and will break the parser if left in.
    lines = [ln for ln in lines if not _RULE_LINE.match(ln)]
    lines = rejoin_hyphen_wraps(lines)
    lines = rejoin_comment_wraps(lines)
    out = []
    prev_blank = False
    for ln in lines:
        if ln.strip() == "":
            if prev_blank:
                continue
            prev_blank = True
            out.append("")
        else:
            prev_blank = False
            out.append(ln)
    # strip leading/trailing blanks
    while out and out[0] == "":
        out.pop(0)
    while out and out[-1] == "":
        out.pop()
    return "\n".join(out) + "\n"


def main():
    if not os.path.exists(PDF_PATH):
        print(f"PDF not found: {PDF_PATH}", file=sys.stderr)
        sys.exit(1)
    os.makedirs(OUT_DIR, exist_ok=True)

    blocks = list(extract_blocks(PDF_PATH))
    print(f"found {len(blocks)} ASN1START/STOP blocks")

    for start_pg, end_pg, raw in blocks:
        m = MODULE_DECL_RE.search(raw)
        if not m:
            print(f"[warn] block pages {start_pg}-{end_pg}: no module decl, skipping",
                  file=sys.stderr)
            continue
        mod_name = m.group(1)
        wrapped = (
            "-- ASN1START\n"
            + raw
            + "-- ASN1STOP\n"
        )
        cleaned = clean_asn1(wrapped)
        out_path = os.path.join(OUT_DIR, f"{mod_name}.asn")
        with open(out_path, "w", encoding="utf-8") as f:
            f.write(cleaned)
        print(f"  {mod_name:30s}  pages {start_pg:>3}-{end_pg:>3}  {len(cleaned):>7d} bytes  -> {out_path}")


if __name__ == "__main__":
    main()
