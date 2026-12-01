#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# convert_docx.sh — auto-convert every *.docx under specs/ (recursive,
# 3GPP and O-RAN alike) to sibling *.pdf via headless LibreOffice.
# Idempotent: skips if a fresher .pdf already exists.
#
# Run before `make extract-asn1` when O-RAN specs land as .docx.

set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_ROOT="$(cd "$HERE/../../../.." && pwd)"
SPECS="$REPO_ROOT/specs"

if ! command -v libreoffice >/dev/null 2>&1; then
    echo "libreoffice CLI not found; install it or convert .docx to .pdf manually." >&2
    exit 1
fi

shopt -s nullglob globstar
for docx in "$SPECS"/**/*.docx; do
    pdf="${docx%.docx}.pdf"
    if [[ -f "$pdf" && "$pdf" -nt "$docx" ]]; then
        echo "skip (fresh): $(basename "$pdf")"
        continue
    fi
    echo "convert: $(basename "$docx")"
    libreoffice --headless --convert-to pdf --outdir "$(dirname "$docx")" "$docx" >/dev/null
done
