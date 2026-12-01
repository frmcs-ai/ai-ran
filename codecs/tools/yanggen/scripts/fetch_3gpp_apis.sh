#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Fetch the transitive closure of 3GPP 5G_APIs OpenAPI YAMLs that the
# WG10 O1 notification specs depend on, from the public 3GPP forge
# (REL-19 by default).
#
# Files land under codecs/api/openapi/3gpp/. They are NOT committed
# (gitignored as third-party spec content) — re-run this script on
# a clean checkout to repopulate.

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$HERE/../../../.." && pwd)"
OUT_DIR="$REPO_ROOT/codecs/api/openapi/3gpp"
O1_DIR="$REPO_ROOT/codecs/api/openapi/o1-interface"
BRANCH="${REL:-REL-19}"
BASE="https://forge.3gpp.org/rep/all/5G_APIs/-/raw/$BRANCH"

mkdir -p "$OUT_DIR"

# Seed set — what the O1 YAMLs directly reference.
SEED=(TS28623_ComDefs.yaml)

echo "branch: $BRANCH"
echo "seed: ${SEED[*]}"
echo

for f in "${SEED[@]}"; do
    if [ -s "$OUT_DIR/$f" ]; then
        echo "  cached: $f"
    else
        if curl -sSL --max-time 15 -f "$BASE/$f" -o "$OUT_DIR/$f"; then
            printf "  ok:     %-50s %d bytes\n" "$f" "$(wc -c < "$OUT_DIR/$f")"
        else
            echo "  FAIL: $f" >&2
        fi
    fi
done

# Iterate the $ref closure. New refs surface as we walk the dependency
# graph; each round fetches the just-uncovered set. Bounded at 8 rounds
# to avoid surprises if the graph grows unexpectedly.
for round in 1 2 3 4 5 6 7 8; do
    missing=$(
        for y in "$OUT_DIR"/*.yaml; do
            grep -hE '\$ref' "$y" | grep -oE "'[^#'][^']*\.yaml" | tr -d "'"
        done | sort -u | while read -r ref; do
            [ -s "$OUT_DIR/$ref" ] || echo "$ref"
        done
    )
    if [ -z "$missing" ]; then
        echo "round $round: closure satisfied"
        break
    fi
    n=$(echo "$missing" | wc -l)
    echo "round $round: $n new refs"
    echo "$missing" | while read -r f; do
        if curl -sSL --max-time 15 -f "$BASE/$f" -o "$OUT_DIR/$f"; then
            printf "  ok:     %-50s %d bytes\n" "$f" "$(wc -c < "$OUT_DIR/$f")"
        else
            echo "  FAIL: $f" >&2
        fi
    done
done

# Rewrite the scheme-less //forge.3gpp.org $refs in the O1 YAMLs to
# relative file paths pointing at our vendored copies. Idempotent.
if ls "$O1_DIR"/*.yaml >/dev/null 2>&1; then
    echo
    echo "rewriting O1 \$refs to local 3gpp/ path:"
    for y in "$O1_DIR"/*.yaml; do
        if grep -q '//forge\.3gpp\.org/' "$y"; then
            sed -i 's|//forge\.3gpp\.org/rep/all/5G_APIs/-/raw/REL-[0-9]\+/|../3gpp/|g' "$y"
            echo "  patched: $(basename "$y")"
        fi
    done
fi

echo
echo "final: $(find "$OUT_DIR" -name '*.yaml' | wc -l) YAMLs, $(du -sh "$OUT_DIR" | cut -f1) total"
