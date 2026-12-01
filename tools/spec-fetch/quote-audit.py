#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""quote-audit - does the code carry the words of the clause it cites?

verify-citations.py proves a cited clause EXISTS. That is a weaker
statement than it looks: "TS 38.213 9.2.4" next to code says only that
someone typed a number that happens to resolve. It does not say the code
does what the clause requires, and it leaves the next reader to search a
large repository-local document to find out.

So a citation should carry the sentence it relies on. This finds the
citations that do not.

Method: for each (file, clause) citation, take the comment around it and
ask whether any run of consecutive words from that clause's text in the
specification also appears in the comment. A run long enough not to
happen by chance (default 6 words) counts as the clause being quoted;
shared jargon like "random access preamble" does not.

    python3 tools/spec-fetch/quote-audit.py [spectxt-dir] [--list]
                                            [--max-unquoted N]

Exits non-zero when more citations are unquoted than the budget allows,
so the number can only go down.
"""
import glob
import os
import re
import subprocess
import sys

# The corpus is derived, never listed here: two lists of "which specs do
# we hold" is two answers to one question, and they had already drifted.
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import speccorpus

SPECS = speccorpus.held()
textglob = speccorpus.textglob

# Both halves of the gNB. The CU was outside every gate until now: 23 of
# its citations named a clause and carried nothing, and eight of the
# specifications it cites were not even held.
SRC_ROOTS = ("odu/c", "ocu/c")
SRC_SKIP = ("odu/c/test", "ocu/c/test", "ocu/c/build")


def src_files():
    """Every C source and header under the roots, tests excluded."""
    for root in SRC_ROOTS:
        for base, dirs, files in os.walk(root):
            rel = base.replace("\\", "/")
            if any(rel == s or rel.startswith(s + "/") for s in SRC_SKIP):
                dirs[:] = []
                continue
            dirs.sort()
            for fn in sorted(files):
                if fn.endswith((".c", ".h")):
                    yield rel + "/" + fn


RUN = 6          # consecutive words that count as a quotation
CTX = 14         # comment lines around the citation to search

# Longest alternative first: "101-1" has to win over "101", or the
# part number is read as the clause.
_NUMS = speccorpus.cite_alternation(SPECS)

# A clause may follow the number directly ("TS 38.321 5.4.4"), behind a
# section sign ("TS 38.211 \u00a74.3.2"), or behind the word clause.
# Accepting only the first form made every other citation invisible.
CITE = re.compile(r"TS ?(%s)[ ,]*(?:V[0-9.]+ )?"
                  r"(?:\u00a7|clause\s+|section\s+)?\s*"
                  r"([0-9]+(?:\.[0-9]+)*)" % _NUMS)

# The same specification named with NO clause. Nothing to quote against,
# so it is reported separately instead of being skipped in silence.
BARE = re.compile(r"TS ?(%s)(?![-0-9.])" % _NUMS)


def words(s):
    return re.findall(r"[a-z]+", s.lower())


def clause_words(texts, clause):
    """Clause body words from each extraction that contains it.

    One PDF renders more than one way. Returning every reading and
    accepting a match against any of them keeps the result from
    depending on which extractor, or which of its modes, was run.
    """
    out = []
    for lines in texts:
        w = clause_text(lines, clause)
        if w:
            out.append(w)
    return out


def clause_text(lines, clause):
    """The body of one clause: from its heading to the next heading."""
    pat = re.compile(r"^(\s*)" + re.escape(clause) + r"\s+(\S.*)$")
    nxt = re.compile(r"^\s*\d+(\.\d+)*\s+[A-Z]")
    toc_words = []
    candidates = []
    for i, line in enumerate(lines):
        m = pat.match(line)
        if not m:
            continue
        title = m.group(2).strip()
        if not re.match(r"^[A-Za-z]", title):
            continue
        title_words = words(title)
        if re.search(r"\.{3,}", title):
            if not toc_words:
                toc_title = re.split(r"\.{3,}", title, maxsplit=1)[0]
                toc_words = words(toc_title)
            continue
        candidates.append((i, title_words))
    start = None
    if toc_words:
        prefix = toc_words[:min(4, len(toc_words))]
        for i, title_words in candidates:
            if title_words[:len(prefix)] == prefix:
                start = i
                break
    if start is None and candidates:
        start = candidates[0][0]
    if start is None:
        return []
    body = []
    for line in lines[start:start + 400]:
        if len(body) > 4 and nxt.match(line) and clause not in line:
            break
        body.append(line)
    return words(" ".join(body))


def quoted(comment, readings):
    """True if CTX carries a run of RUN consecutive words from ANY
    reading of the clause. `readings` is a list of word lists, one per
    extraction of the specification."""
    c = words(comment)
    if len(c) < RUN:
        return False
    have = {tuple(c[i:i + RUN]) for i in range(len(c) - RUN + 1)}
    for spec_words in readings:
        for i in range(len(spec_words) - RUN + 1):
            if tuple(spec_words[i:i + RUN]) in have:
                return True
    return False


def main():
    args = [a for a in sys.argv[1:] if not a.startswith("--")]
    d = args[0] if args else "/tmp/spectxt"
    show = "--list" in sys.argv
    budget = -1
    for a in sys.argv[1:]:
        if a.startswith("--max-unquoted="):
            budget = int(a.split("=", 1)[1])

    root = subprocess.run(["git", "rev-parse", "--show-toplevel"],
                          capture_output=True, text=True).stdout.strip()
    text = {}
    for s in SPECS:
        hits = sorted(glob.glob(os.path.join(d, textglob(s))))
        if not hits:
            sys.exit("no extracted text for TS %s in %s" % (s, d))
        # Every extraction of this specification, not the first one.
        text[s] = [open(h, encoding="utf-8", errors="ignore").read().splitlines()
                   for h in hits]

    cache, ok, missing, bare = {}, 0, [], []
    for rel in src_files():
            path = os.path.join(root, rel)
            lines = open(path, encoding="utf-8", errors="ignore").read().splitlines()
            for i, line in enumerate(lines):
                for b in BARE.finditer(line):
                    tail = line[b.end():b.end() + 24]
                    if not re.match(r"[ ,]*(?:\u00a7|clause\s+|section\s+)?"
                                    r"\s*[0-9]", tail):
                        bare.append((rel, i + 1,
                                     "TS %s" % b.group(1)))
                for m in CITE.finditer(line):
                    spec, clause = m.group(1), m.group(2)
                    if clause.startswith(("19.", "18.", "17.", "16.")) \
                            and clause.count(".") == 2:
                        continue
                    key = (spec, clause)
                    if key not in cache:
                        cache[key] = clause_words(text.get(spec, []), clause)
                    ctx = "\n".join(lines[max(0, i - CTX):i + CTX])
                    if quoted(ctx, cache[key]):
                        ok += 1
                    else:
                        missing.append((rel, i + 1,
                                        "TS %s %s" % (spec, clause)))

    if show:
        for f, ln, c in missing:
            print("  %-46s %s" % ("%s:%d" % (f, ln), c))
        print()
    if bare:
        print("%d reference(s) name a specification with no clause, so "
              "there is nothing to quote against:" % len(bare))
        for f, ln, c in bare[:12]:
            print("  %-46s %s" % ("%s:%d" % (f, ln), c))
        if len(bare) > 12:
            print("  ... and %d more" % (len(bare) - 12))
        print()
    total = ok + len(missing)
    print("%d citation(s): %d carry the clause's words, %d cite it by "
          "number only" % (total, ok, len(missing)))
    print()
    print("A number tells the next reader which document to go and read.")
    print("The sentence tells them what the code is supposed to do, which")
    print("is the part that decides whether it does.")
    if budget >= 0 and len(missing) > budget:
        print()
        print("FAIL: %d unquoted, budget is %d." % (len(missing), budget))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
