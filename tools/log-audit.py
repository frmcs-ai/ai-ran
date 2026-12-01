#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""log-audit - can this code say WHY it failed?

A problem is acceptable. A problem that leaves no trace is not: a 32-UE
run once had 25 UEs fail to attach and produced no warning of any kind,
and diagnosing it took several full runs of adding one counter at a
time.

This walks the C data path and finds every place a function GIVES UP --
returns an error code, returns NULL, drops a packet, increments a drop
counter -- and reports the ones that say nothing on the way out.

Not every silent return is a defect, and the tool does not pretend
otherwise. Three kinds are excused, because logging them would bury the
lines that matter:

  argument validation   `if (!p) return -EINVAL;` on entry. A caller
                        passing NULL is a programming error caught by
                        tests, not an operational event.
  pure lookups          a find/get that returns NULL for "not present",
                        where absence is a normal answer and the CALLER
                        decides whether it matters.
  encoders sizing       `return -1` on a capacity probe.

What is never excused is a path that discards real traffic or refuses a
resource, because that is exactly the class that produced silent
failures here: a full Msg4 queue, a UE table at its ceiling, a PDU that
did not decode.

    python3 tools/log-audit.py [--root .] [--module mac] [--max-silent N]

Exits non-zero when the count of unexplained give-up paths exceeds
--max-silent, so the coverage cannot quietly rot.
"""
import argparse
import os
import re
import sys

MODULES = ["mac", "rlc", "sched", "up", "nfapi", "gtp", "common"]

# A function giving up.
GIVEUP = re.compile(
    r"^\s*(?:return\s+(-\s*E[A-Z]+|-\s*1|NULL|0)\s*;"
    r"|goto\s+(?:drop|err|fail)\w*\s*;"
    r"|continue\s*;)")

# Counters whose whole purpose is to record a discard.
DROP_COUNTER = re.compile(
    r"(drop|reject|exhaust|overflow|lost|discard|_fail)\w*\s*\+\+"
    r"|atomic_fetch_add_explicit\(\s*&\w*(drop|reject|exhaust|overflow|lost"
    r"|discard|_fail)\w*")

LOGCALL = re.compile(r"GNB_(ERROR|WARN|INFO|DEBUG)(_UE)?\s*\(")

# Entry-guard validation: a return on a line whose condition only tests
# pointers-for-NULL or an obvious bounds check, within the first few
# lines of a function.
GUARD = re.compile(
    r"if\s*\(\s*!?\w+(\s*(\|\||&&)\s*!?\w+(\s*[<>=!]=?\s*\w+)?)*\s*\)"
    r"\s*return")

FUNC = re.compile(r"^[A-Za-z_][\w \t\*]*\b(\w+)\s*\([^;]*$")


def excused(fn_name, line, depth_from_start):
    """Kinds that are noise, not silence."""
    if depth_from_start <= 6 and GUARD.search(line):
        return True
    n = fn_name.lower()
    if re.search(r"(^|_)(find|get|lookup|peek|is_|has_|name|size|width)", n):
        return True
    if "return 0;" in line and "encode" in n:
        return True
    return False


def scan(path):
    """(fn, lineno, text, kind) for every unexplained give-up."""
    out = []
    try:
        lines = open(path, encoding="utf-8", errors="ignore").read().splitlines()
    except OSError:
        return out
    fn, fn_start, brace = "", 0, 0
    # Lines carrying a log call. A give-up is explained by a log NEAR it,
    # in either direction: writing the warning after the counter it
    # describes is as clear as writing it before, and reading only
    # backwards counted the second form as silence.
    logged = [i for i, l in enumerate(lines) if LOGCALL.search(l)]
    recent_log = -99
    for i, line in enumerate(lines):
        if brace == 0:
            m = FUNC.match(line)
            if m:
                fn, fn_start = m.group(1), i
        brace += line.count("{") - line.count("}")
        if LOGCALL.search(line):
            recent_log = i
        drop = DROP_COUNTER.search(line)
        give = GIVEUP.match(line)
        if not (drop or give):
            continue
        # A log within a few lines either side, or on this line,
        # explains this exit.
        if any(abs(i - j) <= 6 for j in logged):
            continue
        if give and excused(fn, line, i - fn_start):
            continue
        out.append((fn or "?", i + 1, line.strip(),
                    "drop-counter" if drop else "silent-return"))
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", default=".")
    ap.add_argument("--module", default="")
    ap.add_argument("--max-silent", type=int, default=-1)
    ap.add_argument("--list", action="store_true")
    a = ap.parse_args()

    total_silent = total_paths = 0
    per_mod = []
    for mod in MODULES:
        if a.module and mod != a.module:
            continue
        d = os.path.join(a.root, "odu/c/src", mod)
        if not os.path.isdir(d):
            continue
        findings, logs = [], 0
        for root, _, files in os.walk(d):
            for f in sorted(files):
                if not f.endswith(".c"):
                    continue
                p = os.path.join(root, f)
                findings += [(os.path.relpath(p, a.root),) + x for x in scan(p)]
                logs += len(LOGCALL.findall(open(p, encoding="utf-8", errors="ignore").read()))
        per_mod.append((mod, len(findings), logs))
        total_silent += len(findings)
        if a.list and findings:
            print("== %s" % mod)
            for rel, fn, ln, text, kind in findings:
                print("   %-46s %-22s %s" % ("%s:%d" % (rel, ln), fn,
                                             text[:60]))
            print()

    print("%-10s %10s %10s" % ("module", "unexplained", "log calls"))
    for mod, n, logs in per_mod:
        print("%-10s %10d %10d" % (mod, n, logs))
    print()
    print("%d give-up paths say nothing about why." % total_silent)
    print()
    print("Each is a place the cell can fail and leave no trace. Argument")
    print("validation, pure lookups and encoder sizing are already")
    print("excused -- what is left discards traffic or refuses a")
    print("resource, which is the class that has produced every silent")
    print("failure in this stack so far.")
    if a.max_silent >= 0 and total_silent > a.max_silent:
        print()
        print("FAIL: %d unexplained, budget is %d." % (total_silent,
                                                       a.max_silent))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
