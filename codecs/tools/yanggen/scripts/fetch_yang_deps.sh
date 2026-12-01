#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Fetch the transitive closure of YANG dependencies needed to compile
# the WG10 O1 NRM bundle:
#   - IETF base types (ietf-inet-types, ietf-yang-types, ietf-yang-
#     schema-mount) — pulled from the IANA YANG registry.
#   - iana-hardware — IANA YANG registry.
#   - 3GPP SA5 MnS YANG modules (_3gpp-common-*, _3gpp-nr-nrm-*, etc.)
#     — pulled from forge.3gpp.org SA5 MnS, Rel-19 by default. Override
#     with `REL_3GPP=Rel-20 make fetch-yang-deps`.
#
# Output (codecs/api/yang/{ietf,iana,3gpp}/) is gitignored as third-
# party spec content. Re-run on a clean checkout to repopulate.

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$HERE/../../../.." && pwd)"
API_YANG="$REPO_ROOT/codecs/api/yang"
REL="${REL_3GPP:-Rel-19}"
SA5_BASE="https://forge.3gpp.org/rep/sa5/MnS/-/raw/$REL/yang-models"
IANA_BASE="https://www.iana.org/assignments/yang-parameters"

mkdir -p "$API_YANG"/{ietf,iana,3gpp}

fetch() {
    local url="$1" out="$2"
    if curl -sSL --max-time 15 -f "$url" -o "$out" 2>/dev/null; then
        printf "  ok: %-50s %d bytes\n" "$(basename "$out")" "$(wc -c < "$out")"
    else
        echo "  FAIL: $url" >&2
        return 1
    fi
}

echo "=== IETF base types (IANA YANG registry, current revisions) ==="
fetch "$IANA_BASE/ietf-inet-types@2025-12-22.yang"        "$API_YANG/ietf/ietf-inet-types.yang"
fetch "$IANA_BASE/ietf-yang-types@2025-12-22.yang"        "$API_YANG/ietf/ietf-yang-types.yang"
fetch "$IANA_BASE/ietf-yang-schema-mount@2019-01-14.yang" "$API_YANG/ietf/ietf-yang-schema-mount.yang"

echo
echo "=== IANA hardware (RFC 8348) ==="
fetch "$IANA_BASE/iana-hardware@2018-03-13.yang" "$API_YANG/iana/iana-hardware.yang"

echo
echo "=== 3GPP SA5 MnS YANG ($REL) — closure walk ==="
# Seed: the modules imported directly by the WG10 O1 NRM bundle.
SEED=(_3gpp-common-yang-types _3gpp-common-managed-element
      _3gpp-common-subnetwork _3gpp-common-top _3gpp-common-ep-rp
      _3gpp-common-managed-function _3gpp-nr-nrm-gnbdufunction
      _3gpp-nr-nrm-nrcelldu _3gpp-nr-nrm-rrmpolicy
      _3gpp-nr-nrm-bwp _3gpp-nr-nrm-nrsectorcarrier
      _3gpp-nr-nrm-nrfrequency _3gpp-nr-nrm-nrcellrelation)
for m in "${SEED[@]}"; do
    [ -s "$API_YANG/3gpp/$m.yang" ] && continue
    fetch "$SA5_BASE/$m.yang" "$API_YANG/3gpp/$m.yang" || true
done

for round in 1 2 3 4 5 6; do
    ALL=$(grep -hE "^[[:space:]]*import[[:space:]]+" "$API_YANG"/*/*.yang 2>/dev/null \
          | sed 's/^[[:space:]]*import[[:space:]]\+//; s/[[:space:]].*$//' | sort -u)
    PRESENT=$(find "$API_YANG" -name "*.yang" -exec basename {} .yang \; | sort -u)
    missing=$(for mod in $ALL; do echo "$PRESENT" | grep -qx "$mod" || echo "$mod"; done)
    if [ -z "$missing" ]; then
        echo "round $round: closure satisfied"
        break
    fi
    echo "round $round: $(echo "$missing" | wc -l) new imports"
    echo "$missing" | while read -r mod; do
        case "$mod" in
            _3gpp-*) fetch "$SA5_BASE/$mod.yang" "$API_YANG/3gpp/$mod.yang" || true ;;
            ietf-*|iana-*) echo "  [warn] unexpected import: $mod (would need IANA/IETF source)" ;;
            *) echo "  [warn] unknown source for: $mod" ;;
        esac
    done
done

echo
echo "tree under codecs/api/yang/:"
find "$API_YANG"/{ietf,iana,3gpp} -name "*.yang" 2>/dev/null | wc -l
echo "yangs total (incl. extracted bundles): $(find "$API_YANG" -name '*.yang' | wc -l)"

# Apply known spec-author fixes to the freshly-fetched modules so
# ygot can compile them. Idempotent.
echo
"$HERE/apply_spec_fixes.sh"
