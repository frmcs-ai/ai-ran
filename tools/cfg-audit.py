#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""cfg-audit - which signalled fields come from configuration?

Walks the builders that produce what a UE is told -- MIB, SIB1 and other
SI, and the dedicated RRC configuration -- and classifies every field
assignment in the emitted structures as:

  CONFIG    the value comes from a config field (cfg.X / c.X / r.X)
  DEFAULT   the value is the reference default of a configurable field,
            written in a Default*Config() function -- a deployment can
            override it, so nothing is fixed here
  HARDCODE  the value is written into a builder body with no config
            field behind it: a deployment cannot change what the UE is
            told without editing Go

A HARDCODE is not automatically wrong. Some fields are structurally
fixed: a CHOICE discriminant, a length, a value the encoder requires,
or a value 3GPP defines rather than leaves open (cellGroupId is 0 for
the master cell group). It IS wrong whenever the same parameter also
reaches the PHY through CONFIG.request, because then two copies exist
and nothing forces them to agree -- which is how prach_zero_corr_conf
could reconfigure the PHY while the UE was still told the reference
value.

Anything genuinely fixed belongs in config.Registry as OwnerDerived,
which is what "-- derived" marks below.

So the output is a starting point for judgement, not a verdict. Fields
are grouped by builder and the total is reported so drift is visible run
to run.

    python3 tools/cfg-audit.py [--root .]
"""
import argparse
import os
import re
import sys

# Builders that produce signalling a UE consumes.
TARGETS = [
    ("MIB", "odu/internal/sib/mib.go"),
    ("SIB1 + RACH-ConfigCommon", "odu/internal/sib/sib1.go"),
    ("RRC dedicated", "odu/internal/sib/rrcsetup.go"),
    # The CU builds RRC IEs too, and had never been audited: a hardcoded
    # value here reaches the UE exactly as one in the DU's SIB1 does.
    ("CU measurement config", "ocu/internal/rrc/measconfig.go"),
    ("CU radio bearer config", "ocu/internal/rrc/radiobearerconfig.go"),
    ("CU conditional reconfig", "ocu/internal/rrc/condreconfig.go"),
    # SIB2/3/4/19. A UE acts on these exactly as it acts on SIB1, and
    # they were in no audit at all until 2026-08-26: the list above
    # simply never named the file.
    ("Other SI (SIB2/3/4/19)", "odu/internal/sib/sib_other.go"),
]

# A value written as a LOCAL and then placed into a message.
#
# The matchers below see `Field: <number>` only, so every value that
# reaches a builder through a local variable was invisible to this tool.
# That is not a corner case: it is how `maxLayers := int64(2)` sat in the
# RRCSetup builder telling every UE the cell would transmit two layers
# while the scheduler transmitted one. This tool reported that file
# clean throughout, and the defect was found by a UE aborting on a rig.
LOCAL = re.compile(
    r"^\s*([a-z][A-Za-z0-9_]*)\s*:=\s*"
    r"(?:[A-Za-z_][\w.]*\()?\s*(-?\d+|0x[0-9a-fA-F]+)\s*\)?\s*$")

# A local carrying a clause is a spec-fixed constant, which is what such
# a value SHOULD be. One without is a parameter with neither a
# configuration surface nor a citation -- neither of the two things a
# value in a builder is allowed to be.
CITED = re.compile(r"TS ?\d\d\.\d\d\d|§\s*\d")

# The enclosing function, so a default can be told from a hardcode.
FUNCDECL = re.compile(r'^func(?:\s+\([^)]*\))?\s+([A-Za-z0-9_]+)')
DEFAULT_FN = re.compile(r'^Default[A-Za-z0-9_]*Config$')

# `Name: <number>` anywhere on a line, for the fields that share one.
# Deliberately narrow: only a numeric literal, so a struct or slice
# value can never be mistaken for a parameter.
INLINE = re.compile(
    r'\b([A-Z][A-Za-z0-9_]*)\s*:\s*(i64\(-?\d+\)|-?\d+|0x[0-9a-fA-F]+)'
    r'\s*(?=[,}\n]|$)')

# `Field: value,` inside a composite literal.
ASSIGN = re.compile(r'^\s*([A-Z][A-Za-z0-9_]*)\s*:\s*(.+?),?\s*$')
# A value that reads from configuration rather than being written here.
CONFIG_SRC = re.compile(r'\b(cfg|c|r|rc|m|scfg)\.[A-Z]')
# Values that are structural rather than parameters.
STRUCTURAL = re.compile(
    r'^(&?[a-zA-Z_][\w.]*\{|\[\]|map\[|nil$|true$|false$|'
    r'rrcgen\.[A-Za-z0-9_]+Present[A-Za-z0-9_]*$)')


def classify(path, derived):
    """Classify every field assignment, tracking the enclosing function.

    A literal inside Default*Config() is that field's reference default,
    not a hardcode: the field exists and a deployment can set it. The
    distinction is the whole point of the tool, so it is taken from the
    enclosing `func` rather than guessed from the value.
    """
    out = []
    if not os.path.exists(path):
        return out
    in_default = False
    for n, line in enumerate(open(path, encoding="utf-8", errors="ignore"), 1):
        fn = FUNCDECL.match(line)
        if fn:
            in_default = bool(DEFAULT_FN.match(fn.group(1)))
        if "//" in line:
            line = line.split("//", 1)[0]
        seen = set()
        m = ASSIGN.match(line)
        if m:
            field, val = m.group(1), m.group(2).strip().rstrip(",")
            if val and not STRUCTURAL.match(val):
                if CONFIG_SRC.search(val):
                    out.append(("CONFIG", field, val, n))
                    seen.add(field)
                elif re.match(r'^-?\d+$|^i64\(-?\d+\)$|^0x[0-9a-fA-F]+$', val):
                    kind = "DEFAULT" if in_default else "HARDCODE"
                    out.append((kind, field, val, n))
                    seen.add(field)
        # Second pass: the fields that share the line with another.
        for im in INLINE.finditer(line):
            if im.group(1) in seen:
                continue
            seen.add(im.group(1))
            kind = "DEFAULT" if in_default else "HARDCODE"
            out.append((kind, im.group(1), im.group(2), n))
    return out


def uncited_locals(path, window=3):
    """Locals holding a bare number with no clause anywhere near them."""
    out = []
    if not os.path.exists(path):
        return out
    lines = open(path, encoding="utf-8", errors="ignore").read().splitlines()
    for i, line in enumerate(lines):
        code = line.split("//", 1)[0]
        m = LOCAL.match(code)
        if not m:
            continue
        ctx = chr(10).join(lines[max(0, i - window):i + 2])
        if CITED.search(ctx):
            continue
        out.append((m.group(1), m.group(2), i + 1))
    return out


def snake(camel):
    """RRC field name -> the registry\'s snake_case parameter name.

    The registry is written in the YAML spelling, the builders in Go, so
    the two have to be joined somewhere. Acronyms run together in Go
    (PDSCHHARQACKCodebook), so a naive per-capital split would produce
    p_d_s_c_h_...; runs of capitals are kept whole instead.
    """
    out, i = [], 0
    while i < len(camel):
        ch = camel[i]
        if ch.isupper():
            j = i
            while j < len(camel) and camel[j].isupper():
                j += 1
            # A capital run that ends mid-word belongs to the next word:
            # "CSIReport" is CSI + Report, not CSIR + eport.
            if j < len(camel) and j - i > 1:
                j -= 1
            out.append(camel[i:j].lower())
            i = j
        else:
            j = i
            while j < len(camel) and not camel[j].isupper():
                j += 1
            if out:
                out[-1] += camel[i:j].lower()
            else:
                out.append(camel[i:j].lower())
            i = j
    return "_".join(x for x in out if x)


REG_ENTRY = re.compile(
    r'\{Name:\s*"([a-z0-9_]+)",\s*Owner:\s*OwnerDerived,\s*'
    r'(?:Why:\s*")?([^"]*)')


def derived_params(root):
    """Parameter -> reason, for everything classified OwnerDerived.

    Read from the registry rather than from a list here, so a value that
    stops being derived stops being excused without anyone remembering
    to edit this tool.
    """
    # Both nodes' registries: a value derived in the CU is as excused as
    # one derived in the DU, and reading only one left the other's
    # derived parameters looking like unexplained hardcoding.
    out = {}
    # Every ownership file, not two named ones. The registry is now
    # composed from per-section files that append via init(), so a
    # fixed pair of names read only part of it -- and a parameter
    # classified OwnerDerived in one of the others looked exactly like
    # an unexplained hardcode.
    import glob as _glob
    rels = []
    for node in ("odu", "ocu"):
        rels += sorted(os.path.relpath(f, root) for f in _glob.glob(
            os.path.join(root, node, "internal", "config", "ownership*.go")))
    for rel in rels:
        p = os.path.join(root, rel)
        if not os.path.exists(p):
            continue
        txt = open(p, encoding="utf-8", errors="ignore").read()
        # Entries wrap across lines; collapse whitespace before matching.
        flat = re.sub(r"\s+", " ", txt)
        for m in REG_ENTRY.finditer(flat):
            out[m.group(1)] = m.group(2).strip()
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--root", default=".")
    ap.add_argument("--quiet", action="store_true")
    a = ap.parse_args()

    derived = derived_params(a.root)
    tot_cfg = tot_def = tot_hard = 0
    unexplained = []
    for name, rel in TARGETS:
        rows = classify(os.path.join(a.root, rel), derived)
        cfg = [x for x in rows if x[0] == "CONFIG"]
        dfl = [x for x in rows if x[0] == "DEFAULT"]
        hard = [x for x in rows if x[0] == "HARDCODE"]
        tot_cfg += len(cfg)
        tot_def += len(dfl)
        tot_hard += len(hard)
        print("== %s  (%s)" % (name, rel))
        print("   from configuration: %d" % len(cfg))
        print("   reference defaults: %d" % len(dfl))
        print("   hardcoded:          %d" % len(hard))
        for _, f, v, n in hard:
            why = derived.get(snake(f))
            if why:
                print("      %-34s = %-10s  :%-4d -- derived: %s"
                      % (f, v, n, why))
            else:
                print("      %-34s = %-10s  :%d" % (f, v, n))
                unexplained.append((rel, f, n))
        print()

    # Values that never appear as `Field: <number>` because they are
    # written into a local first. Reported separately because the
    # matchers above cannot see them at all -- counting them with the
    # rest would suggest this tool had been measuring them all along.
    locals_ = []
    for name, rel in TARGETS:
        for var, val, ln in uncited_locals(os.path.join(a.root, rel)):
            locals_.append((rel, var, val, ln))
    if locals_:
        print('== values written into a local, with no clause beside them')
        for rel, var, val, ln in locals_:
            print('   %-42s %s := %s  :%d' % (rel, var, val, ln))
        print()

    tot = tot_cfg + tot_def + tot_hard
    print("%d signalled fields: %d configurable (%d set from config, %d at "
          "their reference default), %d hardcoded"
          % (tot, tot_cfg + tot_def, tot_cfg, tot_def, tot_hard))
    print()
    if unexplained:
        print("%d hardcoded field(s) are not classified in config.Registry."
              % len(unexplained))
        print("Each is either a parameter that needs a configuration surface,")
        print("or a value 3GPP fixes -- in which case say so by adding it as")
        print("OwnerDerived. An unclassified one is neither, which is how two")
        print("copies of a parameter come to exist.")
        return 1
    if tot_def:
        print("%d parameter(s) still take their value from a REFERENCE DEFAULT"
              % tot_def)
        print("written in source code. A deployment can override each one, but a")
        print("gNB started without doing so runs on numbers nobody chose -- and")
        print("at runtime that is indistinguishable from a configured value. The")
        print("value belongs in the configuration file; the builder should refuse")
        print("to start without it.")
        return 1
    if locals_:
        print("%d value(s) are written into a local variable in a builder"
              % len(locals_))
        print("with no clause beside them. Such a value is neither of the")
        print("two things a builder may contain: it is not configuration,")
        print("because nothing can set it, and it is not a specification")
        print("constant, because nothing says so. This is the shape that")
        print("hid maxLayers := int64(2) -- a cell telling every UE it")
        print("would transmit two layers while the scheduler sent one --")
        print("through an entire test campaign, in a file this tool")
        print("reported clean.")
        return 1
    print("Every hardcoded field is classified OwnerDerived in")
    print("config.Registry: 3GPP fixes the value, so there is nothing for a")
    print("deployment to set and no second copy to disagree.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
