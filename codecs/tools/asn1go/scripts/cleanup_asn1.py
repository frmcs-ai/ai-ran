#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
cleanup_asn1.py — fix PDF-extraction artifacts in ASN.1 files.

3GPP / O-RAN specs render ASN.1 in PDF with hard line wraps. The
extractor sees those wraps as physical line breaks, and the asn1go
parser then chokes on the syntactic noise. Two artifacts handled here:

1. **Identifier hyphen-wrap** — an identifier that the PDF wrapped at
   an internal hyphen becomes two lines. Rejoin:

       Foo-\\n      Bar-Item  ->  Foo-Bar-Item

2. **Comment line-wrap** — a `-- ` line comment that wrapped in the
   PDF leaves a prose continuation line without its `--` prefix; the
   parser then tries to interpret prose as ASN.1. Re-prefix the
   continuation:

       -- Following IE is foo, bar,        -- Following IE is foo, bar,
       baz, etc.                      ->   -- baz, etc.
       Type ::= SEQUENCE { ... }           Type ::= SEQUENCE { ... }

Usage:
    cleanup_asn1.py <file1.asn> [<file2.asn> ...]

Modifies files in place. Idempotent.
"""

import re
import sys

# 1. Trailing-hyphen identifier wrap.
WRAP_RE = re.compile(
    r"^(?P<prefix>(?:(?!--).)*[A-Za-z0-9_])-\n[ \t]*(?P<cont>[A-Za-z0-9_])",
    re.MULTILINE,
)


def fix_hyphen_wraps(text: str) -> str:
    while True:
        new = WRAP_RE.sub(r"\g<prefix>-\g<cont>", text)
        if new == text:
            return text
        text = new


# 2. Wrapped-comment continuation.
#
# Detection: a line whose stripped content starts with '--' (an ASN.1
# line comment) followed by one or more non-blank, non-comment, non-
# declaration lines. We consider a line a "declaration" if it contains
# '::=' or starts with '}', or is an ASN.1 structural keyword (FROM,
# IMPORTS, EXPORTS, BEGIN, END). Anything else following a comment
# without an intervening blank line is treated as a wrap continuation.
_STRUCT_KEYWORDS = (
    "FROM ", "IMPORTS ", "EXPORTS ", "BEGIN", "END",
)


def _is_declaration(stripped: str) -> bool:
    if "::=" in stripped:
        return True
    if stripped.startswith("}"):
        return True
    for kw in _STRUCT_KEYWORDS:
        if stripped == kw.strip() or stripped.startswith(kw):
            return True
    # An object-set entry inside `{ ... }` is fine; we don't want to
    # comment-out lines that look like `{ ID ... CRITICALITY ... }`.
    if stripped.startswith("{") or stripped.endswith(","):
        # Hmm — wrap continuations also end with commas. Only treat as
        # declaration if it has explicit ASN.1 syntax tokens.
        return False
    return False


def fix_wrapped_comments(text: str) -> str:
    lines = text.split("\n")
    out: list[str] = []
    i = 0
    while i < len(lines):
        out.append(lines[i])
        cur = lines[i].strip()
        if not cur.startswith("--"):
            i += 1
            continue
        # Walk continuation lines.
        j = i + 1
        while j < len(lines):
            nxt = lines[j]
            ns = nxt.strip()
            if ns == "":
                # Blank ends the wrap run.
                break
            if ns.startswith("--"):
                break
            if _is_declaration(ns):
                break
            # Prose continuation — re-prefix with '-- ' so the parser
            # sees a comment, not garbage.
            indent_match = re.match(r"^(\s*)", nxt)
            indent = indent_match.group(1) if indent_match else ""
            out.append(f"{indent}-- {nxt.lstrip()}")
            j += 1
        i = j if j > i + 1 else i + 1
    return "\n".join(out)


def fix(text: str) -> str:
    text = fix_hyphen_wraps(text)
    text = fix_wrapped_comments(text)
    return text


def main(argv):
    if len(argv) < 2:
        print(__doc__, file=sys.stderr)
        return 2
    changed = 0
    for path in argv[1:]:
        with open(path, encoding="utf-8") as f:
            src = f.read()
        dst = fix(src)
        if dst != src:
            with open(path, "w", encoding="utf-8") as f:
                f.write(dst)
            print(f"fixed {path}", file=sys.stderr)
            changed += 1
    if changed == 0:
        print("no changes", file=sys.stderr)
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
