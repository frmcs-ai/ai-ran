#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Bundle (dereference) a multi-file OpenAPI spec into a single self-
contained YAML so oapi-codegen can process it without needing
--import-mapping for every external file.

Uses `prance`'s ResolvingParser which inlines all $refs recursively,
following both file-local and cross-file references.

Usage:
    bundle_openapi.py <entrypoint.yaml> -o <out.yaml>
"""

import argparse
import os
import sys

from prance import ResolvingParser
from prance.util.resolver import RESOLVE_FILES
from ruamel.yaml import YAML


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("entrypoint",
                    help="top-level OpenAPI YAML to bundle")
    ap.add_argument("-o", "--output", required=True,
                    help="output bundled YAML path")
    args = ap.parse_args()

    if not os.path.exists(args.entrypoint):
        print(f"missing entrypoint: {args.entrypoint}", file=sys.stderr)
        return 1

    parser = ResolvingParser(
        args.entrypoint,
        backend="openapi-spec-validator",
        strict=False,                 # tolerate quirks; 3GPP YAMLs aren't OAS-clean
        resolve_types=RESOLVE_FILES,
        recursion_limit=20,
    )
    spec = parser.specification

    os.makedirs(os.path.dirname(args.output) or ".", exist_ok=True)
    yaml = YAML()
    yaml.indent(mapping=2, sequence=4, offset=2)
    yaml.width = 4096
    with open(args.output, "w", encoding="utf-8") as f:
        yaml.dump(spec, f)

    nschemas = len((spec.get("components") or {}).get("schemas", {}))
    npaths = len(spec.get("paths") or {})
    print(f"bundled {args.entrypoint}  ->  {args.output}")
    print(f"  schemas={nschemas}  paths={npaths}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
