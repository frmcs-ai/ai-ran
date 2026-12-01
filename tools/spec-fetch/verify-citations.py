#!/usr/bin/env python3
"""Resolve every 3GPP citation in the CU/DU C sources to a real clause
heading in text extracted only from the repository-local specifications.

Prerequisite: extract the matching PDFs under this repository's ``specs/``
directory to a temporary text directory. Do not add or use an external
document for a compliance result.

    for f in specs/3gpp/*/*.pdf; do
        pdftotext -layout "$f" "/tmp/spectxt/$(basename "${f%.pdf}").txt"
    done

Usage: python3 tools/spec-fetch/verify-citations.py [spectxt-dir]

Exits non-zero if any citation fails to resolve, so it can gate a build.
"""
import glob, os, re, subprocess, sys

# Every 3GPP specification the repository holds. TS 38.211 was missing,
# which meant the physical-layer citations in the MAC and scheduler --
# preamble sequences, CCE geometry, DMRS positions -- were never checked
# against anything.
# The corpus is derived, never listed here: two lists of "which specs do
# we hold" is two answers to one question, and they had already drifted.
sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import speccorpus

SPECS = speccorpus.held()
textglob = speccorpus.textglob

SRC_DIRS = ('odu/c', 'ocu/c')
SRC_SUFFIXES = ('.c', '.h')
_TS = re.compile(r'\bTS\s*(\d{2}\.\d{3}(?:-\d+)?)\b', re.IGNORECASE)
_CLAUSE = re.compile(r'^[\s,]*(?:V\d+(?:\.\d+){1,2}[\s,]*)?'
                     r'(?:(?:\xa7|clause|section)\s*)?'
                     r'(\d+(?:\.\d+)*)\b', re.IGNORECASE)


def load(d):
    out = {}
    for s in SPECS:
        hits = glob.glob(os.path.join(d, textglob(s)))
        if not hits:
            sys.exit('no extracted text for TS %s in %s' % (s, d))
        # Every extraction: a clause heading that one renderer mangles
        # another usually gets right.
        out[s] = [open(h, encoding="utf-8", errors="ignore").read().splitlines()
                  for h in sorted(hits)]
    return out

def citations(root):
    """Return every TS reference in the configured C source scope.

    Detection must not use the held-spec alternation: a reference has to be
    found before it can be classified as held or unheld. A clause is optional
    because a bare TS reference still depends on a locally held specification.
    """
    seen = set()
    for src_dir in SRC_DIRS:
        for dirpath, _, filenames in os.walk(os.path.join(root, src_dir)):
            for filename in filenames:
                if not filename.lower().endswith(SRC_SUFFIXES):
                    continue
                path = os.path.join(dirpath, filename)
                with open(path, encoding='utf-8', errors='ignore') as source:
                    for line in source:
                        for match in _TS.finditer(line):
                            tail = line[match.end():]
                            clause_match = _CLAUSE.match(tail)
                            clause = clause_match.group(1) if clause_match else None
                            seen.add((match.group(1), clause))
    return sorted(seen, key=lambda ref: (ref[0], ref[1] or ''))

def heading(lines, clause):
    pat = re.compile(r'^\s*' + re.escape(clause) + r'\s+(\S.*)$')
    toc_words = []
    found = []
    for line in lines:
        m = pat.match(line)
        if not m:
            continue
        title = m.group(1).strip()
        if not re.match(r'^[A-Za-z]', title):
            continue
        title_words = re.findall(r'[a-z]+', title.lower())
        if re.search(r'\.{3,}', title):
            if not toc_words:
                toc_title = re.split(r'\.{3,}', title, maxsplit=1)[0]
                toc_words = re.findall(r'[a-z]+', toc_title.lower())
            continue
        found.append((title, title_words))
    if toc_words:
        prefix = toc_words[:min(4, len(toc_words))]
        for title, title_words in found:
            if title_words[:len(prefix)] == prefix:
                return title[:64]
    return found[0][0][:64] if found else None

def main():
    d = sys.argv[1] if len(sys.argv) > 1 else '/tmp/spectxt'
    root = subprocess.run(['git', 'rev-parse', '--show-toplevel'],
                          capture_output=True, text=True).stdout.strip()
    text, bad, unheld = load(d), [], []
    for spec, clause in citations(root):
        label = 'TS %s%s' % (spec, (' ' + clause) if clause else '')
        if spec not in SPECS:
            unheld.append(label)
            continue
        if clause is None:
            print('  OK  TS %-9s %-12s <specification held locally>'
                  % (spec, '<no clause>'))
            continue
        t = next((h for h in (heading(x, clause) for x in text[spec]) if h),
                 None)
        if t:
            print('  OK  TS %-9s %-12s %s' % (spec, clause, t))
        else:
            bad.append('TS %s %s' % (spec, clause))
            print('  ??  TS %-9s %-12s <no clause heading found>' % (spec, clause))
    if unheld:
        print()
        for u in sorted(unheld):
            print('  --  %-22s <specification not held locally>' % u)
    print('\n%d citation(s) unresolved, %d unverifiable (spec not held)'
          % (len(bad), len(unheld)))
    if unheld:
        print('An unverifiable citation is not a passing one. Add the approved')
        print('document to the repository-local corpus, or stop relying on it.')
    return 1 if bad or unheld else 0

if __name__ == '__main__':
    sys.exit(main())
