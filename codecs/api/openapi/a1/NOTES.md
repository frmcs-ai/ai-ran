# A1 — Non-RT RIC ↔ Near-RT RIC (O-RAN WG2)

The documents in this directory are the normative OpenAPI documents of
**O-RAN.WG2.TS.A1AP-R005-v06.00, Annex A**, lifted out of the PDF under
`specs/oran/wg2/` by `codecs/tools/a1gen/extract_openapi_from_pdf.py`
(`make extract-a1`). A1AP clause A.1.0 states that the annex is the formal
definition and that machine-readable copies "may be available at a later
stage"; the O-RAN portal publishes no separate YAML for WG2, so the PDF text
is the source. The extractor removes page chrome and undoes layout line
wraps only; every other deviation is a recorded fix the tool prints
(currently one: a doubled closing quote in A.3 `EiTypeObject.description`).

| File | Annex clause | Service | API version | Generated into |
|---|---|---|---|---|
| `A1-P.yaml` | A.2 Policy management API | A1-P: Non-RT RIC = A1-P Consumer (HTTP client), Near-RT RIC = A1-P Producer (HTTP server); policy status notifications POSTed by the producer to `notificationDestination` | 2.2.3 | `codecs/gen/a1/policy` (`a1policy`: types, client, std-http server) |
| `A1-EI.yaml` | A.3 Enrichment information API | A1-EI: Non-RT RIC = A1-EI Producer (HTTP server), Near-RT RIC = A1-EI Consumer (HTTP client); job status notifications and job results POSTed by the producer to the URIs in the EI job | 1.3.1 | `codecs/gen/a1/ei` (`a1ei`: types, client, std-http server) |
| `A1-ML.yaml` | A.4 ML model management API | A1 model management | 1.0.0 | **nothing** — see below |

`make gen-a1` runs `codecs/tools/a1gen/prepare_for_codegen.py` (rewrites the
meta-schema `$ref` of `JsonSchema` to `type: object`, the `type:
EiJobDefinition` primitive misuse to a `$ref`, and integer response codes to
strings — each rewrite is printed) into the untracked `.bundled/` directory
and then oapi-codegen. The API roots are the documents' `servers` entries:
`{apiRoot}/A1-P/v2` and `{apiRoot}/A1-EI/v1`.

## A1-ML is not implemented

The A.4 document parses as YAML but is not a valid OpenAPI document as
published: query parameters carry `type` beside an empty `schema:` instead
of under it, `post:` and `callbacks:` of `/training-jobs` are indented at
path level, the `delete` of `/training-jobs/{trainingJobId}` is nested one
level too deep, `description:'…'` lacks its separator, and no path parameter
is declared. Making it usable would mean inventing its structure, so it is
kept for the record and no code is generated from it.

## Policy and EI type schemas (A1TD)

The JSON schemas of the policy types (A1TD clause 7.2), the EI type (clause
9.2), the common data types (clause 6.3) and the generic policy status
object (clause 7.1) are extracted from
`specs/oran/wg2/O-RAN.WG2.TS.A1TD-R005-v12.00.pdf` into
`codecs/api/jsonschema/a1td/` by `extract_jsonschema_from_pdf.py`; the
manifest there records the source digest and the embedding of the common
schema into each type schema's `$defs` placeholder. The Near-RT RIC serves
the schemas of the policy types it is configured to support and validates
every policy against them (A1AP clause 5.2.2.2).
