#!/usr/bin/env bash
# Apply or verify the exact local patch series carried for the pinned OAI peer.
#
# Usage:
#   apply-oai-patches.sh SOURCE_DIR EXPECTED_REVISION PATCH_DIR [--check-only]
#
# Git HEAD remains the configured upstream revision. The only permitted
# tracked working-tree changes are paths owned by the checked-in patch series.
set -euo pipefail

[ "$#" -ge 3 ] && [ "$#" -le 4 ] || {
  echo "usage: $0 SOURCE_DIR EXPECTED_REVISION PATCH_DIR [--check-only]" >&2
  exit 2
}
source_dir=$1
expected_revision=$2
patch_dir=$3
mode=${4-apply}
case "$mode" in
  apply|--check-only) ;;
  *) echo "unsupported mode: $mode" >&2; exit 2 ;;
esac
[[ "$source_dir" = /* ]] || { echo "SOURCE_DIR must be absolute" >&2; exit 1; }
[[ "$patch_dir" = /* ]] || { echo "PATCH_DIR must be absolute" >&2; exit 1; }
[[ "$expected_revision" =~ ^[0-9a-f]{40}$ ]] || {
  echo "EXPECTED_REVISION must be one exact 40-character commit" >&2
  exit 1
}
[ -d "$source_dir/.git" ] || { echo "not a Git checkout: $source_dir" >&2; exit 1; }
[ -d "$patch_dir" ] || { echo "patch directory is missing: $patch_dir" >&2; exit 1; }
actual_revision=$(git -C "$source_dir" rev-parse HEAD)
[ "$actual_revision" = "$expected_revision" ] || {
  echo "OAI revision mismatch: required $expected_revision, found $actual_revision" >&2
  exit 1
}
git -C "$source_dir" diff --cached --quiet || {
  echo "OAI checkout contains staged changes" >&2
  exit 1
}

mapfile -d '' patches < <(find "$patch_dir" -maxdepth 1 -type f -name '*.patch' -print0 | sort -z)
[ "${#patches[@]}" -gt 0 ] || { echo "patch series is empty: $patch_dir" >&2; exit 1; }
declare -A expected_path_set=()
for patch in "${patches[@]}"; do
  while IFS= read -r path; do
    [ -n "$path" ] && expected_path_set["$path"]=1
  done < <(sed -n 's|^+++ b/||p' "$patch")
done
[ "${#expected_path_set[@]}" -gt 0 ] || {
  echo "patch series contains no tracked target paths" >&2
  exit 1
}

if [ "$mode" = "apply" ]; then
  for patch in "${patches[@]}"; do
    if git -C "$source_dir" apply --reverse --check "$patch" >/dev/null 2>&1; then
      continue
    fi
    git -C "$source_dir" apply --check "$patch" >/dev/null 2>&1 || {
      echo "patch is neither applicable nor already applied: $patch" >&2
      exit 1
    }
    git -C "$source_dir" apply --whitespace=error "$patch"
  done
fi
for patch in "${patches[@]}"; do
  git -C "$source_dir" apply --reverse --check "$patch" >/dev/null 2>&1 || {
    echo "required OAI patch is not applied exactly: $patch" >&2
    exit 1
  }
done

mapfile -t expected_paths < <(printf '%s\n' "${!expected_path_set[@]}" | sort)
mapfile -t actual_paths < <(git -C "$source_dir" diff --name-only | sort)
[ "${#actual_paths[@]}" -eq "${#expected_paths[@]}" ] || {
  echo "OAI tracked changes do not match the required patch series" >&2
  printf 'expected: %s\n' "${expected_paths[*]}" >&2
  printf 'actual:   %s\n' "${actual_paths[*]}" >&2
  exit 1
}
for i in "${!expected_paths[@]}"; do
  [ "${actual_paths[$i]}" = "${expected_paths[$i]}" ] || {
    echo "OAI tracked changes do not match the required patch series" >&2
    printf 'expected: %s\n' "${expected_paths[*]}" >&2
    printf 'actual:   %s\n' "${actual_paths[*]}" >&2
    exit 1
  }
done

# Reconstruct the exact expected post-patch files from the configured upstream
# commit. Reverse-apply checks prove the required hunks exist, but alone would
# not detect an unrelated edit elsewhere in a patch-owned file.
verification_root=$(mktemp -d)
trap 'rm -rf -- "$verification_root"' EXIT
for path in "${expected_paths[@]}"; do
  mkdir -p "$verification_root/$(dirname -- "$path")"
  git -C "$source_dir" show "$expected_revision:$path" > "$verification_root/$path"
done
for patch in "${patches[@]}"; do
  git -C "$verification_root" apply --unsafe-paths --whitespace=error "$patch"
done
for path in "${expected_paths[@]}"; do
  cmp -s "$source_dir/$path" "$verification_root/$path" || {
    echo "OAI file differs from exact patch-series result: $path" >&2
    exit 1
  }
done
git -C "$source_dir" diff --check
echo "OAI patch series verified at $expected_revision"
