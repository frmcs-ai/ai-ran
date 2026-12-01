#!/usr/bin/env python3
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
"""
Bundle the ETSI NFV-SOL 003 VNF Lifecycle Management OpenAPI sources
(specs/etsi/openapi/SOL002-SOL003/src, ETSI Forge tag v5.1.1) into one
self-contained YAML for oapi-codegen.

The O2dms_DeploymentLifecycle Service API is profiled on this document
(O-RAN.WG6.TS.O2DMS-INTERFACE-ETSI-NFV-PROFILE-R005-v10.00 clause 5.2).

Steps, each reproducible and each recorded here rather than in a
hand-edited copy of the ETSI files:

  1. Copy the source tree into <out-dir>/src with every TAB character
     replaced by two spaces. The ETSI YAML files contain tabs inside
     block scalars, which YAML 1.2 forbids as indentation and which the
     bundler rejects. The bytes of the checked-in sources are untouched.
  2. Bundle with Redocly (`npx @redocly/cli@<pinned> bundle`), which
     resolves the cross-file $refs (components/, endpoints/, responses/,
     SOL002 General_Definitions).
  3. Post-process the bundle:
       a. rename the parameter component `Version` to `VersionHeader`:
          oapi-codegen derives one Go type name per component name and
          the schema `Version` (SOL013 ApiVersionInformation entry)
          collides with the parameter `Version` (the Version request
          header).
       b. HealVnfRequest.healingResource: the ETSI YAML declares
          `type: array` with `enum:` on the array itself and no `items`.
          ETSI GS NFV-SOL 003 V5.1.1 Table 5.5.2.9-1 declares the
          attribute as "Enum (inlined), 0..N", i.e. an array whose items
          are the enumeration. The bundle is rewritten to that shape
          (`items: {type: string, enum: [...]}`) so the generator emits
          `[]HealVnfRequestHealingResource` instead of an array-typed
          constant, which is not valid Go.

Usage:
    bundle_sol003.py <src-dir> <entry.yaml relative to src-dir>
                     -o <out.yaml> [--redocly-version 1.34.3]
"""

import argparse
import os
import shutil
import subprocess
import sys

from ruamel.yaml import YAML


def copy_tree_normalising_tabs(src: str, dst: str) -> None:
    if os.path.isdir(dst):
        shutil.rmtree(dst)
    for root, _dirs, files in os.walk(src):
        rel = os.path.relpath(root, src)
        out_root = os.path.join(dst, rel) if rel != "." else dst
        os.makedirs(out_root, exist_ok=True)
        for name in files:
            if not name.endswith((".yaml", ".yml")):
                continue
            with open(os.path.join(root, name), "rb") as fh:
                data = fh.read()
            data = data.replace(b"\t", b"  ")
            with open(os.path.join(out_root, name), "wb") as fh:
                fh.write(data)


def redocly_bundle(entry: str, out: str, version: str) -> None:
    npx = "npx.cmd" if os.name == "nt" else "npx"
    cmd = [npx, "--yes", f"@redocly/cli@{version}", "bundle", entry, "-o", out]
    subprocess.run(cmd, check=True)


def postprocess(path: str) -> None:
    yaml = YAML()
    yaml.preserve_quotes = True
    yaml.width = 4096
    with open(path, "r", encoding="utf-8") as fh:
        doc = yaml.load(fh)

    comps = doc["components"]

    # 3a. Version parameter -> VersionHeader.
    params = comps.get("parameters", {})
    if "Version" in params:
        params["VersionHeader"] = params.pop("Version")
        rename_refs(doc, "#/components/parameters/Version",
                    "#/components/parameters/VersionHeader")

    # 3b. HealVnfRequest.healingResource items.
    heal_request = comps.get("schemas", {}).get("HealVnfRequest")
    if heal_request is not None:
        heal = heal_request["properties"]["healingResource"]
        if heal.get("type") == "array" and "enum" in heal and "items" not in heal:
            heal["items"] = {"type": "string", "enum": heal.pop("enum")}

    with open(path, "w", encoding="utf-8") as fh:
        yaml.dump(doc, fh)


def rename_refs(node, old: str, new: str) -> None:
    if isinstance(node, dict):
        for k, v in node.items():
            if k == "$ref" and v == old:
                node[k] = new
            else:
                rename_refs(v, old, new)
    elif isinstance(node, list):
        for v in node:
            rename_refs(v, old, new)


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("src_dir")
    ap.add_argument("entry", help="entry YAML, relative to src_dir")
    ap.add_argument("-o", "--output", required=True)
    ap.add_argument("--redocly-version", default="1.34.3")
    args = ap.parse_args()

    out_dir = os.path.dirname(os.path.abspath(args.output))
    work = os.path.join(out_dir, "src")
    copy_tree_normalising_tabs(args.src_dir, work)
    redocly_bundle(os.path.join(work, args.entry), args.output,
                   args.redocly_version)
    postprocess(args.output)
    return 0


if __name__ == "__main__":
    sys.exit(main())
