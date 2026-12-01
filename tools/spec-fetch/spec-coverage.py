#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""spec-coverage - which constants decide behaviour with no clause behind them?

quote-audit asks whether a CITATION carries its clause. This asks the
other direction, which is the one that hides real faults: does a
constant that fixes on-air behaviour cite anything at all?

A hardcoded 16, 63 or 0x3F in the MAC is either

  - a value the specification fixes, in which case it must say so, or
  - a local policy choice, in which case it must say THAT,

and the two are indistinguishable to a reader when neither is written
down. The ones nobody labelled are where a spec value gets quietly
changed, or a policy number gets defended as "the standard says so".

Method: every #define with a numeric value, and every static const
table, in the MAC and scheduler sources. A definition counts as covered
if a TS 38.xxx citation appears within CTX lines, or if it is explicitly
labelled a local choice (POLICY/not spec/implementation choice).

    python3 tools/spec-fetch/spec-coverage.py [--list] [--max-uncovered N]
"""
import os
import re
import subprocess
import sys

# The MAC and scheduler decide on-air behaviour; the CU's PDCP, SDAP and
# GTP-U layers decide what goes into a PDU. Both are places a constant
# fixes something a peer has to agree with.
DIRS = ("odu/c/src/mac", "odu/c/src/sched",
        "odu/c/include/mac", "odu/c/include/sched",
        "ocu/c/src/pdcp", "ocu/c/src/sdap", "ocu/c/src/gtp",
        "ocu/c/include/pdcp", "ocu/c/include/gtp")
# Wide enough to cover a block comment above a run of related defines:
# a table of codepoints is documented once, not sixteen times.
CTX = 14

DEFINE = re.compile(r"^\s*#\s*define\s+([A-Za-z_]\w*)\s*(?:\([^)]*\))?\s+"
                    r"(.*\S)\s*$")
TABLE = re.compile(r"^\s*static\s+const\s+.*\[\s*\d*\s*\]\s*=")
# Any 3GPP TS, not just the 38 series: the 5QI table is TS 23.501.
CITE = re.compile(r"TS ?\d\d\.\d\d\d")
# An explicit statement that the value is ours, not the specification's.
POLICY = re.compile(r"POLICY|policy|not (?:a )?spec|implementation choice|"
                    r"local choice|our choice|arbitrary|heuristic|"
                    r"tunable|budget|stand-in|scheduler preference", re.I)
# Values that decide nothing on air.
BORING = re.compile(r"^(0|1|true|false|NULL|__\w+_H__?|\(void\)0)$", re.I)
NUMERIC = re.compile(r"\d")


def covered(lines, i):
    lo, hi = max(0, i - CTX), min(len(lines), i + 3)
    ctx = "\n".join(lines[lo:hi])
    return bool(CITE.search(ctx)), bool(POLICY.search(ctx))


def main():
    show = "--list" in sys.argv
    budget = -1
    for a in sys.argv[1:]:
        if a.startswith("--max-uncovered="):
            budget = int(a.split("=", 1)[1])
    root = subprocess.run(["git", "rev-parse", "--show-toplevel"],
                          capture_output=True, text=True).stdout.strip()
    os.chdir(root)

    cited = policy = 0
    bare = []
    for d in DIRS:
        if not os.path.isdir(d):
            continue
        for fn in sorted(os.listdir(d)):
            if not fn.endswith((".c", ".h")):
                continue
            p = os.path.join(d, fn).replace("\\", "/")
            lines = open(p, encoding="utf-8", errors="ignore").read().splitlines()
            if "GENERATED" in "\n".join(lines[:12]):
                continue
            # Collect the definitions, then group adjacent ones: a table
            # of codepoints carries one comment above the run, and
            # scoring each member separately punishes exactly the
            # documentation style that reads best.
            found = []
            for i, line in enumerate(lines):
                m = DEFINE.match(line)
                what = None
                if m and NUMERIC.search(m.group(2)) and not BORING.match(m.group(2)):
                    what = m.group(1)
                elif TABLE.match(line):
                    what = line.strip()[:52]
                if what:
                    found.append((i, what))

            groups, run = [], []
            for i, what in found:
                if run and i - run[-1][0] > 3:
                    groups.append(run)
                    run = []
                run.append((i, what))
            if run:
                groups.append(run)

            for g in groups:
                c = pol = False
                for i, _ in g:
                    a, b = covered(lines, i)
                    c, pol = c or a, pol or b
                if c:
                    cited += len(g)
                elif pol:
                    policy += len(g)
                else:
                    for i, what in g:
                        bare.append((p, i + 1, what))

    total = cited + policy + len(bare)
    if show:
        for p, ln, w in bare:
            print("  %-44s %s" % ("%s:%d" % (p, ln), w))
        print()
    print("%d behaviour constants: %d cite a clause, %d declare themselves a "
          "local choice, %d say nothing" % (total, cited, policy, len(bare)))
    print()
    print("A constant that says nothing is the one that gets changed by")
    print("someone who cannot tell whether it was theirs to change.")
    if budget >= 0 and len(bare) > budget:
        print()
        print("FAIL: %d uncovered, budget is %d." % (len(bare), budget))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
