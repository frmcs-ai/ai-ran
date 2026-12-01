#!/usr/bin/env python3
"""Prepare an extracted A1AP OpenAPI document for oapi-codegen.

The documents in O-RAN.WG2.TS.A1AP Annex A are written for readers as
much as for tools: two constructs in them are not resolvable by an
OpenAPI 3.0 code generator. This tool rewrites exactly those, reports
each rewrite, and writes the result next to the bundle outputs (the
directory is not tracked). The checked-in extracted document stays the
specification's text.

  1. `JsonSchema: "$ref": "#http://json-schema.org/draft-07/schema"` —
     a reference to the JSON Schema meta-schema by a fragment that no
     resolver can follow. A JSON schema is a JSON object, so the type
     becomes `type: object` (the meta-schema itself is not carried).
  2. `jobDefinition: type: EiJobDefinition` (A1-EI EiJobObject) — a
     schema name used as a primitive type. It becomes the `$ref` to the
     EiJobDefinition schema the document defines.

Response codes written as YAML integers (`200:`) are emitted as strings,
which is what the OpenAPI object model requires.

    prepare_for_codegen.py codecs/api/openapi/a1/A1-P.yaml -o .bundled/A1-P.yaml
"""

import argparse
import sys

import yaml


def rewrite(doc, name):
    changes = []
    schemas = doc.get("components", {}).get("schemas", {})
    js = schemas.get("JsonSchema")
    if isinstance(js, dict) and str(js.get("$ref", "")).startswith("#http://json-schema.org/"):
        schemas["JsonSchema"] = {"description": js.get("description", ""), "type": "object"}
        changes.append("components.schemas.JsonSchema: meta-schema $ref -> type: object")
    for sname, schema in schemas.items():
        for pname, prop in (schema.get("properties") or {}).items() if isinstance(schema, dict) else []:
            t = prop.get("type") if isinstance(prop, dict) else None
            if isinstance(t, str) and t in schemas and t not in ("object", "string", "array", "integer", "number", "boolean"):
                schemas[sname]["properties"][pname] = {"$ref": f"#/components/schemas/{t}"}
                changes.append(f"components.schemas.{sname}.properties.{pname}: type {t} -> $ref")
    for path, item in doc.get("paths", {}).items():
        for method, op in list(item.items()):
            if not isinstance(op, dict) or "responses" not in op:
                continue
            responses = op["responses"]
            if any(not isinstance(k, str) for k in responses):
                op["responses"] = {str(k): v for k, v in responses.items()}
                changes.append(f"paths.{path}.{method}.responses: integer status keys -> strings")
            for cb in (op.get("callbacks") or {}).values():
                for expr, cbitem in cb.items():
                    for cbmethod, cbop in cbitem.items():
                        if isinstance(cbop, dict) and any(not isinstance(k, str) for k in cbop.get("responses", {})):
                            cbop["responses"] = {str(k): v for k, v in cbop["responses"].items()}
                            changes.append(f"paths.{path}.{method}.callbacks.{expr}.{cbmethod}.responses: integer status keys -> strings")
    return changes


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("source")
    ap.add_argument("-o", "--output", required=True)
    args = ap.parse_args()
    doc = yaml.safe_load(open(args.source, encoding="utf-8"))
    changes = rewrite(doc, args.source)
    for change in changes:
        print(f"{args.source}: {change}")
    with open(args.output, "w", encoding="utf-8", newline="\n") as f:
        f.write(f"# Generated from {args.source} by codecs/tools/a1gen/prepare_for_codegen.py for oapi-codegen; not tracked.\n")
        yaml.safe_dump(doc, f, sort_keys=False, allow_unicode=True)
    return 0


if __name__ == "__main__":
    sys.exit(main())
