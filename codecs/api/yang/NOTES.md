<!-- Copyright (c) 2026 MakeMyTechnology. All rights reserved. -->

# YANG / OpenAPI inputs for O1 codegen

## Current bundles

| Dir                          | Source                                              | Modules | Notes |
|------------------------------|-----------------------------------------------------|---------|-------|
| `o1-common/`                 | `O-RAN.WG10.TS.Information Model and Data Models.1-R005-v14.00.zip` (`Types Identites Features/`; local copy `specs/oran/wg10/`) | 2 | Foundational identity/type refs (byte-identical to the v13 drop) |
| `o1-data-models/`            | `O-RAN.WG10.TS.O1NRM.1-R005-v05.00.zip` (`O1 Data Models/`; local copy `specs/oran/wg10/`) | 13 | O1 NRM — v05 adds `o-ran-o1-oru`, `o-ran-o1-d2params`, `o-ran-o1-EPD2C`, `o-ran-o1-EPD2U` to the nine v04 modules; includes the 3 O-DU-specific modules `o-ran-o1-odu-nespolicy`, `o-ran-o1-odu-nespolicyrelation`, `o-ran-o1-odu-rballoc` (the last one carries the `RRMPolicyMemberGrp` casing fix from `apply_spec_fixes.sh`) |
| `teiv-dm/`                   | `O-RAN.WG10.TS.TE&IV-DM.0-R005-v05.00.pdf` (`specs/oran/wg10/`, extracted via `extract_yang_from_pdf.py`) | 7 (+2 under `examples/`) | Topology Exposure & Inventory data model, v05 (cloud relationship classes, `metadata` container, `PHYSICALAPPLIANCE_INSTALLED_AT_SITE`); the two example snippets (`classifier-module-example`, `module-rapp-module`) are kept under `examples/` so `make gen-o1-teiv-dm` compiles only the model. Two extraction defects (an unescaped quoted word in `o-ran-smo-teiv-cloud`, page-wrapped cardinality comments in `o-ran-smo-teiv-cloud` and `o-ran-smo-teiv-rel-physical-ran`) are repaired by `apply_spec_fixes.sh` |
| `ietf/`                      | Bundled with `github.com/openconfig/ygot@v0.34.0` (`demo/getting_started/yang/`) | 2 | `ietf-inet-types`, `ietf-yang-types` (RFC 6991) |

`codecs/api/openapi/o1-interface/` carries the OpenAPI counterpart:
2 YAML files (`O1_Notifications.yaml`, `O1_RegistrationNotification.yaml`)
extracted from `O-RAN.WG10.TS.O1-Interface.1-R004-v17.00.zip` (still the latest `.1` companion on the portal; zip and the v19 `.0` text are under `specs/oran/wg10/`; the only local change is the 3GPP `$ref` rewrite to `../3gpp/`). These
define the O1 notification REST surface.

## Vendored dependencies — fetched via `make fetch-yang-deps` (gitignored)

`make fetch-yang-deps` populates the closure ygot needs to compile the
WG10 O1 NRM and common bundles. Three target directories (all gitignored
as third-party spec content):

| Dir                          | Source                                                                              | Modules |
|------------------------------|-------------------------------------------------------------------------------------|---------|
| `codecs/api/yang/ietf/`      | IANA YANG registry — current revisions of `ietf-inet-types`, `ietf-yang-types`, `ietf-yang-schema-mount` | 3 |
| `codecs/api/yang/iana/`      | IANA YANG registry — `iana-hardware` (RFC 8348)                                     | 1 |
| `codecs/api/yang/3gpp/`      | 3GPP SA5 MnS forge, `Rel-19` (override with `REL_3GPP=Rel-XX`) — walked transitively from the WG10 NRM seed | ~24 |

The fetch is idempotent; `make fetch-yang-deps` also re-runs
`apply_spec_fixes.sh` so spec-author bugs and ygot incompatibilities
land in the right state for codegen.

`make fetch-3gpp-apis` is the OpenAPI counterpart — same idea, fetches
the ~114-file closure of 3GPP 5G_APIs YAMLs into
`codecs/api/openapi/3gpp/`, also gitignored.

## OpenAPI bundle pipeline (resolved)

`make gen-o1-openapi` works end-to-end and produces
`codecs/gen/o1/openapi/o1_notifications.gen.go`. The pipeline is:

1. `make fetch-3gpp-apis` (one-time, idempotent, REL-19 default — override
   with `REL=REL-XX make fetch-3gpp-apis`) — curls TS28623_ComDefs.yaml
   and its transitive `$ref` closure (~114 files, ~5 MB) under
   `codecs/api/openapi/3gpp/`, then rewrites the scheme-less
   `//forge.3gpp.org/...` refs in the O1 YAMLs to `../3gpp/...`.
2. `make gen-o1-openapi` — bundles `O1_Notifications.yaml` with
   `prance` (`codecs/tools/yanggen/scripts/bundle_openapi.py`),
   which inlines every `$ref` into one self-contained file, then
   runs `oapi-codegen -generate types,skip-prune` on it.

`O1_Notifications.yaml` is the single entry point: it `$ref`s
`O1_RegistrationNotification.yaml` itself, so one bundle covers both.

## Missing model categories (for a real O-DU O1 implementation)

The current drop covers TE&IV-DM and two foundational type modules.
A real O-DU O1 stack also needs (typically pulled from the same
O-RAN WG4/WG10 model package or OSC OAM repo):

- `o-ran-hardware` — physical inventory exposed over O1.
- `o-ran-software-management` — software upgrade.
- `o-ran-fault-management` (`o-ran-fm-*`) — alarms / notifications.
- `o-ran-performance-management` — PM counter export.
- `o-ran-supervision` — heartbeat / watchdog.
- `o-ran-file-management` — log/config retrieval.
- `o-ran-troubleshooting` — TS file collection.
- `o-ran-operations` — NACM, vendor info.
- Plus the IETF/IANA modules transitively imported.

## Spec-author fixes (`codecs/tools/yanggen/scripts/apply_spec_fixes.sh`)

Re-applied after every `make extract-o1` and `make fetch-yang-deps`:

1. `o-ran-o1-odu-rballoc.yang` — `rrmpolicy3gpp:rRMPolicyMemberGrp`
   rewritten to `RRMPolicyMemberGrp` (one-char typo on O-RAN side;
   3GPP defines the grouping with capital RR).
2. `_3gpp-common-fm.yang` and `_3gpp-common-subscription-control.yang`
   — YANG `anydata` rewritten to `leaf … { type string; … }`. ygot
   doesn't support anydata at all; we accept lossy string serialisation
   for the few opaque-payload fields (alarm record values, NETCONF
   subtree filter).

## PDF-extracted YANG has known parse artifacts

`extract_yang_from_pdf.py` salvages YANG out of TE&IV-DM via the
`<CODE BEGINS>` / `<CODE ENDS>` markers in the spec, but PyMuPDF's
text extraction loses two things YANG needs:

1. **Backslash-escaped quotes inside description strings.** Source
   YANG writes `(the \"License\");` inside a multi-line description.
   The PDF preserves only `(the "License");`, which a YANG parser
   reads as three separate token clusters instead of one string. The
   extractor doesn't try to repair this — the practical fix is to
   pull the affected modules from a non-PDF source (OSC OAM mirror).
2. **`//` line comments split across PDF lines** (e.g. a comment
   ending with `// 1..n to` wraps so its second half `1..m` lands
   without a `//` prefix and gets parsed as code).

Both classes are visible only on the TE&IV-DM bundle, which is where
the PDF embedding happens. The ZIP-sourced `o1-common/` modules are
clean.

## When the missing inputs land

1. Drop the additional `*.yang` files alongside the existing bundles
   (per-category subdirs under `codecs/api/yang/`).
2. Re-run `make gen-o1`. The Makefile rule includes every
   `codecs/api/yang/*` directory in ygot's `-path` automatically.
