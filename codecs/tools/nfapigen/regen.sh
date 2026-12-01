#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# Regenerate every nFAPI/FAPI codec from its definition file.
#
# Codecs are GENERATED, never hand-written: a spec revision or a vendor
# dialect change is a diff in definitions/, and this script turns that
# diff into code. Running it must be the ONLY way the generated files
# change.
#
#   ./regen.sh          regenerate in place
#   ./regen.sh --check   fail if regenerating would change anything
#
# --check is the drift guard. Until it existed the generation commands
# lived only in README prose, so an edit to a generated file could
# survive indefinitely -- exactly what the "no hand-written codecs" rule
# is meant to prevent.
set -euo pipefail
HERE=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$HERE/../../.." && pwd)
cd "$HERE"

# go is not always on PATH under make (a login shell puts it there, a
# non-interactive make child may not). Look in the standard location
# before giving up, so the drift guard is not silently skipped.
command -v go >/dev/null 2>&1 || PATH=$PATH:/usr/local/go/bin
command -v go >/dev/null 2>&1 || { echo "regen: go not found on PATH"; exit 127; }

CHECK=0
[ "${1:-}" = "--check" ] && CHECK=1

C_INC="$ROOT/odu/c/include/nfapi"
C_SRC="$ROOT/odu/c/src/nfapi"
GO_NFAPI="$ROOT/odu/internal/nfapi"

# kind|definition|header|source|extra-args
TARGETS=(
  "pdu|p7_pdus.json|$C_INC/nfapi_pdu.h|$C_SRC/nfapi_pdu.c"
  "decode|p7_indications.json|$C_INC/nfapi_ind.h|$C_SRC/nfapi_ind.c"
  # The baseline carries the SCF envelope layout; the oai profile
  # narrows the DL_TTI counts to u8, which is what the OAI PNF
  # actually parses. That deviation used to be prose in the
  # baseline provenance with nothing checking it.
  "msg|p7_messages.json|$C_INC/nfapi_msg_enc.h|$C_SRC/nfapi_msg_enc.c|-overlay definitions/profiles/oai.p7_messages.json"
  "dci|dci_formats.json|$C_INC/nfapi_dci.h|$C_SRC/nfapi_dci.c"
  "fapi|fapi_aerial.json|$C_INC/fapi_aerial.h|"
  "p5|p5_config.json||$GO_NFAPI/config_request_gen.go"
  # The P5 TLV primitives are package-level and both P5 files land in
  # package nfapi, so exactly one of them may carry them. Emitting
  # them twice does not compile -- which is why this file used to be
  # hand-stripped after generation despite its DO NOT EDIT banner.
  "p5|p5_pnf_config.json||$GO_NFAPI/pnf_config_request_gen.go|-helpers=false"
)

tmp=$(mktemp -d)
# A composed baseline+overlay is a build artifact. Leaving it in
# definitions/ would put a fourth kind of file next to the three
# that are sources, and someone would eventually edit it.
trap 'rm -rf "$tmp"; rm -f "$HERE"/definitions/*.merged.json' EXIT
changed=0

for t in "${TARGETS[@]}"; do
  IFS='|' read -r kind def hdr src extra <<<"$t"
  args=(-kind "$kind" -def "definitions/$def")
  # shellcheck disable=SC2206 -- extra is a flag list, not one word
  [ -n "$extra" ] && args+=($extra)
  # In --check mode emit to a scratch directory and diff, so a failing
  # check never leaves the tree half-regenerated.
  out_h="$hdr"; out_s="$src"
  if [ "$CHECK" = 1 ]; then
    [ -n "$hdr" ] && out_h="$tmp/$(basename "$hdr")"
    [ -n "$src" ] && out_s="$tmp/$(basename "$src")"
  fi
  [ -n "$out_h" ] && args+=(-header "$out_h")
  [ -n "$out_s" ] && args+=(-source "$out_s")

  go run ./cmd/nfapigen "${args[@]}" >/dev/null
  # The emitter does not format its Go output; the checked-in files are
  # gofmt-ed, so format before comparing or the diff is all whitespace.
  case "$out_s" in *.go) gofmt -w "$out_s" ;; esac

  if [ "$CHECK" = 1 ]; then
    for pair in "$hdr:$out_h" "$src:$out_s"; do
      real=${pair%%:*}; gen=${pair##*:}
      [ -z "$real" ] && continue
      if ! diff -q "$real" "$gen" >/dev/null 2>&1; then
        echo "DRIFT  $def -> $(basename "$real")"
        diff -u "$real" "$gen" | head -20 || true
        changed=1
      fi
    done
  else
    echo "  ok  $def"
  fi
done

if [ "$CHECK" = 1 ]; then
  if [ "$changed" = 1 ]; then
    echo
    echo "FAIL: generated files differ from their definitions."
    echo "      Run ./regen.sh and commit the result -- never hand-edit them."
    exit 1
  fi
  echo "no drift: every generated codec matches its definition"
fi
