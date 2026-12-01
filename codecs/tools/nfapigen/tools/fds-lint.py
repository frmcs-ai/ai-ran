#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""fds-lint - validate the FAPI/nFAPI definition files.

FAPI has no published machine-readable schema the way RRC has ASN.1
modules, so our definitions ARE the source of truth. That only works if
they are checkable. This tool checks them three ways:

  1. STRUCTURE  - every file validates against schema/fds.schema.json.
  2. NAMING     - field names are lower_snake_case and a trailing digit
                  binds to its word (csi_part1, not csi_part_1).
  3. CONSISTENCY- the same wire field is spelled the same way in every
                  file that describes it.

(3) is the one that matters. The definitions were transcribed
independently from different reference implementations, so the same
field can appear as bit_len_csi_part_1 in one file and bit_len_csi_part2
in another. Nothing forces them to agree, and nothing can tell you
whether two transcriptions of the same PDU describe the same bytes while
their fields are spelled differently. This tool reports every such
collision so each one can be resolved deliberately -- with the reference
source as tie-breaker -- rather than silently.

Usage:
    python3 tools/fds-lint.py [--defs DIR] [--schema FILE] [--quiet]

Exit status is non-zero if any check fails, so it can gate a build.
"""
import argparse
import json
import os
import re
import sys
from collections import defaultdict

# Each file shape is identified by the container key it requires. This
# is what lets a validation failure name the shape it was judged against.
DISCRIMINATORS = {
    'pdus': 'pduFile',
    'messages': 'msgFile',
    'tlvs': 'p5File',
    'formats': 'dciFile',
    'structs': 'fapiFile',
}


def discriminate(doc):
    for key, shape in DISCRIMINATORS.items():
        if key in doc:
            return shape
    return None


NAME_RE = re.compile(r'^[a-z][a-z0-9]*(_[a-z0-9]+)*$')
# A digit group that follows an underscore AND is preceded by a word is
# an ordinal suffix that should bind to that word: _part_1 -> _part1.
SPLIT_ORDINAL_RE = re.compile(r'[a-z]_(\d+)(_|$)')

# Field-bearing containers, per file shape. Each entry maps the
# top-level key to the sub-key holding the field list.
CONTAINERS = (
    ('pdus', 'fields'),
    ('blocks', 'fields'),
    ('messages', 'fields'),
    ('formats', 'fields'),
    ('structs', 'fields'),
    ('tlvs', None),          # tlvs are themselves the named entries
)


def walk_fields(fields, path, out):
    """Collect (name, path) for every named field, recursing into
    nested field lists (if / repeat bodies)."""
    if not isinstance(fields, list):
        return
    for i, f in enumerate(fields):
        if not isinstance(f, dict):
            continue
        name = f.get('name')
        here = '%s[%d]' % (path, i)
        if name:
            out.append((name, here))
        for key in ('fields', 'members'):
            if key in f:
                walk_fields(f[key], here + '.' + key, out)


def collect(doc, fname):
    """Every named field in one definition file."""
    out = []
    for top, sub in CONTAINERS:
        node = doc.get(top)
        if node is None:
            continue
        items = node.items() if isinstance(node, dict) else enumerate(node)
        for key, item in items:
            if not isinstance(item, dict):
                continue
            label = item.get('name', key)
            base = '%s/%s:%s' % (fname, top, label)
            if sub is None:
                if item.get('name'):
                    out.append((item['name'], base))
                continue
            walk_fields(item.get(sub), base, out)
    return out


def canon(name):
    """Normalised key: what two spellings of the same field share."""
    return name.replace('_', '').lower()


def check_names(entries):
    """Style violations: casing and split ordinals."""
    bad_case, split_ord = [], []
    for name, where in entries:
        if not NAME_RE.match(name):
            bad_case.append((name, where))
        if SPLIT_ORDINAL_RE.search(name):
            split_ord.append((name, where))
    return bad_case, split_ord


def main():
    ap = argparse.ArgumentParser()
    here = os.path.dirname(os.path.abspath(__file__))
    root = os.path.dirname(here)
    ap.add_argument('--defs', default=os.path.join(root, 'definitions'))
    ap.add_argument('--schema', default=os.path.join(root, 'schema', 'fds.schema.json'))
    ap.add_argument('--exceptions',
                    default=os.path.join(root, 'schema', 'fds-exceptions.json'))
    ap.add_argument('--quiet', action='store_true')
    args = ap.parse_args()

    files = sorted(f for f in os.listdir(args.defs) if f.endswith('.json'))
    if not files:
        sys.exit('no definition files in %s' % args.defs)

    docs, failures = {}, 0
    known = {}
    if os.path.exists(args.exceptions):
        known = json.load(open(args.exceptions)).get('name_conflicts', {})

    # ---- 1. structure -------------------------------------------------
    try:
        import jsonschema
    except ImportError:
        jsonschema = None
        print('  !! jsonschema not installed - STRUCTURE check skipped')
        print('     pip install jsonschema')

    schema = json.load(open(args.schema))
    print('== structure (schema/%s)' % os.path.basename(args.schema))
    for fn in files:
        doc = json.load(open(os.path.join(args.defs, fn)))
        docs[fn] = doc
        if jsonschema is None:
            continue
        # Validate against the ONE file shape this document claims, not
        # the top-level oneOf: a oneOf failure reports only "matched no
        # branch" and dumps the whole document, which is unactionable.
        # The discriminator is the container key the shape requires.
        target = discriminate(doc)
        if target is None:
            failures += 1
            print('  FAIL %s: no shape discriminator (expected one of %s)'
                  % (fn, ', '.join(sorted(DISCRIMINATORS))))
            continue
        sub = {k: v for k, v in schema.items() if k != 'oneOf'}
        sub['$ref'] = '#/$defs/' + target
        errs = sorted(jsonschema.Draft202012Validator(sub).iter_errors(doc),
                      key=lambda e: list(e.absolute_path))
        if not errs:
            print('  OK  %-22s [%s]' % (fn, target))
            continue
        failures += 1
        print('  FAIL %s [%s] (%d)' % (fn, target, len(errs)))
        for e in errs[:6]:
            loc = '/'.join(str(p) for p in e.absolute_path) or '<root>'
            print('       %s: %s' % (loc, e.message[:110]))

    # ---- 2. naming ----------------------------------------------------
    all_entries = {fn: collect(doc, fn) for fn, doc in docs.items()}
    flat = [e for v in all_entries.values() for e in v]
    bad_case, split_ord = check_names(flat)

    print('\n== naming (%d named fields)' % len(flat))
    if not bad_case:
        print('  OK  all names are lower_snake_case')
    else:
        failures += 1
        print('  FAIL %d name(s) not lower_snake_case' % len(bad_case))
        for n, w in bad_case[:10]:
            print('       %-34s %s' % (n, w))
    if not split_ord:
        print('  OK  no split ordinals')
    else:
        print('  WARN %d name(s) split a trailing ordinal (part_1 vs part1).'
              % len(split_ord))
        print('       Advisory: some are spec-derived and correct as written'
              ' (pi_2_bpsk is pi/2-BPSK, beta_pdcch_1_0 is beta_PDCCH,1,0).')
        print('       The cross-file check below is the actionable one.')
        for n, w in split_ord[:10]:
            print('       %-34s %s' % (n, w))

    # ---- 3. cross-file consistency ------------------------------------
    by_canon = defaultdict(lambda: defaultdict(set))
    for fn, entries in all_entries.items():
        for name, _ in entries:
            by_canon[canon(name)][name].add(fn)

    conflicts = {c: sp for c, sp in by_canon.items() if len(sp) > 1}
    unresolved = {c: sp for c, sp in conflicts.items() if c not in known}
    # A recorded exception that is no longer a conflict is STALE: the
    # decision it was waiting on has been made, or the field is gone.
    # Failing on that is what stops the file becoming a list nobody
    # rechecks.
    stale = sorted(set(known) - set(conflicts))

    print('\n== cross-file consistency')
    if not unresolved:
        print('  OK  no unresolved spelling conflicts')
    else:
        failures += 1
        print('  FAIL %d field(s) spelled more than one way:' % len(unresolved))
        for c in sorted(unresolved):
            print('       %s' % c)
            for spelling, fns in sorted(unresolved[c].items()):
                print('         %-32s %s' % (spelling, ', '.join(sorted(fns))))
    for c in sorted(set(conflicts) & set(known)):
        print('  KNOWN %s: %s' % (c, ' vs '.join(sorted(conflicts[c]))))
        print('        settled by: %s' % known[c].get('resolved_by', '?')[:96])
    if stale:
        failures += 1
        print('  FAIL %d stale exception(s) -- no longer a conflict, delete '
              'the entry:' % len(stale))
        for c in stale:
            print('       %s' % c)

    # ---- summary ------------------------------------------------------
    shared = {c: sp for c, sp in by_canon.items()
              if len(set().union(*sp.values())) > 1}
    print('\n%d file(s), %d distinct fields, %d described in more than one file'
          % (len(files), len(by_canon), len(shared)))
    print('%s' % ('FAILURES: %d check(s)' % failures if failures else 'all checks passed'))
    return 1 if failures else 0


if __name__ == '__main__':
    sys.exit(main())
