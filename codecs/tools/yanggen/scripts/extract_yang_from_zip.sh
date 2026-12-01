#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Unzip O-RAN WG10 Information Model & Data Models bundles into the
# canonical codecs/api/yang/<bundle>/ tree.
#
# The ZIP nests YANGs under "IMDM v13 Nov 2025/data-model/..." (the
# leading whitespace and version-stamped folder are spec-author
# choices). We flatten by category folder name, lower-cased and
# whitespace-collapsed.

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$HERE/../../../.." && pwd)"
SPECS="$REPO_ROOT/specs/oran/o1"
API_YANG="$REPO_ROOT/codecs/api/yang"
API_OAPI="$REPO_ROOT/codecs/api/openapi"

mkdir -p "$API_YANG" "$API_OAPI"

# Normalise a folder name into a bundle slug (lowercase, single-dash).
slug() {
    echo "$1" \
        | tr '[:upper:]' '[:lower:]' \
        | sed 's/[^a-z0-9 -]//g' \
        | sed 's/\s\+/-/g' \
        | sed 's/types-identites-features/o1-common/' \
        | sed 's/types-identities-features/o1-common/'
}

shopt -s nullglob
for zip in "$SPECS"/*.zip; do
    echo "=== $(basename "$zip") ==="
    tmp=$(mktemp -d)
    unzip -q -o "$zip" -d "$tmp"
    # Place each *.yang under api/yang/<bundle>/ and each *.yaml under
    # api/openapi/<bundle>/, where <bundle> is the slugified immediate
    # parent directory name in the zip.
    find "$tmp" -type f \( -name "*.yang" -o -name "*.yaml" \) | while read -r f; do
        parent=$(basename "$(dirname "$f")")
        bundle=$(slug "$parent")
        case "$f" in
            *.yang)  base="$API_YANG/$bundle" ;;
            *.yaml)  base="$API_OAPI/$bundle" ;;
        esac
        mkdir -p "$base"
        cp --no-preserve=mode,ownership "$f" "$base/"
        echo "  $(basename "$f")  ->  $base/"
    done
    chmod -R u+w "$tmp"
    rm -rf "$tmp"
done

echo
echo "yang tree:"
find "$API_YANG" -type f -name "*.yang" 2>/dev/null | sort
echo
echo "openapi tree:"
find "$API_OAPI" -type f -name "*.yaml" 2>/dev/null | sort
