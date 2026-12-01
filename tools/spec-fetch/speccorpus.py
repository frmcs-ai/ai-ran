#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""The corpus, in one place: which specifications we hold and where.

quote-audit.py and verify-citations.py both need to know which
specifications the repository holds. Each carried its own list, which is
two answers to one question and the exact failure the rest of this work
keeps finding: the lists were already drifting -- verify-citations knew
about a set of unheld documents that quote-audit did not, and neither
knew about TS 23.501 although its local PDF was present.

The list is not written here either. held() inventories actual PDFs under
specs/3gpp. A download manifest can drift from those files; compliance is
therefore determined from the repository-local documents themselves.

A specification is written the way it is cited -- series and number, and
the part where there is one -- so no tool has to assume a series.
"""
import os
import re

HERE = os.path.dirname(os.path.abspath(__file__))
SPEC_ROOT = os.path.normpath(os.path.join(HERE, "..", "..", "specs", "3gpp"))

# ETSI/3GPP PDF basename, including the optional two-digit part.
_PDF = re.compile(r"^ts_1(\d\d)(\d\d\d)(\d\d)?v\d+p__.*\.pdf$", re.IGNORECASE)

# "38.101-1" -> series 38, number 101, part 1.
_SPEC = re.compile(r"^(\d\d)\.(\d\d\d)(?:-(\d+))?$")


def held(spec_root=SPEC_ROOT):
    """Every repository-local PDF specification, in citation form."""
    out = set()
    for _, _, filenames in os.walk(spec_root):
        for filename in filenames:
            match = _PDF.match(filename)
            if not match:
                continue
            series, number, part = match.groups()
            spec = "%s.%s" % (series, number)
            if part:
                spec += "-%d" % int(part)
            out.add(spec)
    if not out:
        raise RuntimeError("no local 3GPP PDFs found under %s" % spec_root)
    return tuple(sorted(out))


def textglob(spec):
    """Glob matching every extracted rendering of one specification.

    ETSI prefixes a 3GPP number with 1 and encodes a part as two digits,
    so TS 38.101-1 is ts_13810101 and TS 23.501 is ts_123501. Getting
    this wrong is not a missing file: it is a citation silently checked
    against a different document.

    Returns a glob rather than a filename because a PDF has more than
    one useful text rendering -- see the -layout and -table pair that
    make spectxt -- and the audits read every one they find.
    """
    m = _SPEC.match(spec)
    if not m:
        raise ValueError("not a specification number: %r" % (spec,))
    series, num, part = m.groups()
    return "ts_1%s%s%s*.txt" % (series, num,
                                ("%02d" % int(part)) if part else "")


def cite_alternation(specs=None):
    """Regex alternation matching any held number, longest first.

    Longest first so 38.101-1 wins over 38.101; escaped so the dot
    matches a dot rather than any character.
    """
    specs = specs if specs is not None else held()
    return "|".join(re.escape(s) for s in sorted(specs, key=len, reverse=True))


if __name__ == "__main__":
    for s in held():
        print("%-10s %s" % (s, textglob(s)))
