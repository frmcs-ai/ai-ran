#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
"""Generate plan_sut.h: the flat test ABI of the scheduler, declared from the
definitions in plan_sut.c. The header is what a tester in another language
binds to, so it is never written by hand -- a shim entry that exists is
declared, and one that does not, is not.

    python3 gen_abi.py <plan_sut.c> <out plan_sut.h>
"""
import re
import sys

HEAD = '''/*
 * Copyright (c) 2026 MakeMyTechnology. All rights reserved.
 *
 * plan_sut.h - the scheduler's test ABI (generated from plan_sut.c by
 * odu/c/sut/gen_abi.py; do not edit by hand).
 *
 * A flat C interface around the `plan` library for a test harness in any
 * language: every entry forwards to plan.h and decides nothing. The
 * harness loads libplan_sut.so and binds these names.
 *
 * sut_abi_version() returns SUT_ABI_VERSION: a tester built against one
 * version refuses a library that reports another, so a renamed or
 * re-typed entry is a loud failure rather than a wrong call.
 */
#ifndef GNB_PLAN_SUT_H
#define GNB_PLAN_SUT_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

'''
TAIL = '''
#ifdef __cplusplus
}
#endif

#endif /* GNB_PLAN_SUT_H */
'''


def main(src, dst):
    text = open(src, encoding="utf-8").read()
    text = re.sub(r"/\*.*?\*/", " ", text, flags=re.S)
    version = re.search(r"#define\s+SUT_ABI_VERSION\s+(\d+)", text)
    if not version:
        raise SystemExit(f"{src}: no SUT_ABI_VERSION")
    decls = []
    for m in re.finditer(r"\bSUT_API\s+([A-Za-z_][\w\s\*]*?)\b(sut_\w+)\s*\(([^)]*)\)", text):
        ret, name, args = m.group(1).strip(), m.group(2), " ".join(m.group(3).split())
        decls.append(f"{ret} {name}({args});")
    if not decls:
        raise SystemExit(f"{src}: no SUT_API entries")
    body = [f"#define SUT_ABI_VERSION {version.group(1)}u", ""]
    body += sorted(set(decls))
    open(dst, "w", encoding="utf-8", newline="\n").write(HEAD + "\n".join(body) + "\n" + TAIL)
    print(f"{len(set(decls))} entries -> {dst}")


if __name__ == "__main__":
    main(sys.argv[1], sys.argv[2])
