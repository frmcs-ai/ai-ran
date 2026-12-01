#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Apply known spec-author typo / casing fixes to extracted YANG modules.
# Re-runnable; idempotent. Each fix is documented inline with the
# offending file, line range, and reason.

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$HERE/../../../.." && pwd)"
API_YANG="$REPO_ROOT/codecs/api/yang"

# ───── O1 NRM odu-rballoc ─────────────────────────────────────────
# `o-ran-o1-odu-rballoc.yang` references `rrmpolicy3gpp:rRMPolicyMemberGrp`
# (lowercase first 'r'), but 3GPP TS 28.541 / _3gpp-nr-nrm-rrmpolicy.yang
# defines the grouping as `RRMPolicyMemberGrp` (upper R). One-character
# typo on the O-RAN side; rewrite the call site to match the definition.
f="$API_YANG/o1-data-models/o-ran-o1-odu-rballoc.yang"
if [ -f "$f" ] && grep -q "rrmpolicy3gpp:rRMPolicyMemberGrp" "$f"; then
    sed -i 's/rrmpolicy3gpp:rRMPolicyMemberGrp/rrmpolicy3gpp:RRMPolicyMemberGrp/g' "$f"
    echo "  [fix] o-ran-o1-odu-rballoc.yang: rRMPolicyMemberGrp -> RRMPolicyMemberGrp"
fi

# ───── 3GPP anydata → string for ygot ─────────────────────────────
# `_3gpp-common-fm.yang` and `_3gpp-common-subscription-control.yang`
# use YANG's `anydata` for arbitrary-payload fields (attribute values
# inside alarm records, NETCONF subtree filters). ygot cannot map
# anydata to Go (`unknown entity type for mapping to Go: ... Kind:
# anydata`); rewrite as `leaf <name> { type string; ... }` since the
# wire payload is opaque XML/JSON either way and string is the closest
# representable type in ygot's Go output.
for f in "$API_YANG/3gpp/_3gpp-common-fm.yang" \
         "$API_YANG/3gpp/_3gpp-common-subscription-control.yang"; do
    if [ -f "$f" ] && grep -qE "^\s*anydata\s" "$f"; then
        # Match: "  anydata <name> {"  or  "  anydata <name>{"
        sed -i -E 's/(^[[:space:]]*)anydata[[:space:]]+([A-Za-z_][A-Za-z0-9_-]*)[[:space:]]*\{/\1leaf \2 { type string;/' "$f"
        echo "  [fix] $(basename "$f"): anydata <name> { -> leaf <name> { type string;"
    fi
done

# ───── TE&IV-DM PDF extraction defects ────────────────────────────
# The TE&IV modules are extracted from O-RAN.WG10.TS.TE&IV-DM.0-R005-v05.00
# (PDF, specs/oran/wg10/). Two extraction artefacts break YANG parsing (goyang/ygot):
#  - o-ran-smo-teiv-cloud.yang: the SCCL description text carries the
#    word License in unescaped double quotes; every sibling module has
#    the same sentence with \"License\". Restore the escaping.
#  - o-ran-smo-teiv-rel-physical-ran.yang and o-ran-smo-teiv-cloud.yang: a
#    cardinality comment `// 1..n to 1..m` on a biDirectionalTopologyRelationship
#    statement was wrapped across a page break, leaving `1..m` as a statement
#    token on the next line. Rejoin every such comment.
f="$API_YANG/teiv-dm/o-ran-smo-teiv-cloud.yang"
if [ -f "$f" ] && grep -q '(the "License")' "$f"; then
    sed -i 's/(the "License")/(the \\"License\\")/' "$f"
    echo "  [fix] o-ran-smo-teiv-cloud.yang: escape the quoted License in the description"
fi
for f in "$API_YANG"/teiv-dm/o-ran-smo-teiv-*.yang; do
    if [ -f "$f" ] && grep -q '^1\.\.m *$' "$f"; then
        sed -i -e '/{ *\/\/ 1\.\.n to *$/{N;s/ *\n1\.\.m */ 1..m /}' "$f"
        echo "  [fix] $(basename "$f"): rejoin the page-wrapped 1..n to 1..m comment"
    fi
done
