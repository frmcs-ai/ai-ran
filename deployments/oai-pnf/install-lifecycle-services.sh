#!/usr/bin/env bash
# Installation entry point only. Build the tools on a separate builder.
# SHA256 values must come from the reviewed delivery record, not from an
# untrusted checksum downloaded beside the executable. No source build fallback.
set -euo pipefail
die() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
[ "$#" -eq 5 ] || die "usage: $0 INSTALLER INSTALLER_SHA256 HOST_MANIFEST MANIFEST_SHA256 OPERATION"
INSTALLER=$1
INSTALLER_SHA256=$2
HOST_MANIFEST=$3
MANIFEST_SHA256=$4
OPERATION=$5
[[ "$INSTALLER" = /* && "$HOST_MANIFEST" = /* ]] || die "installer and manifest paths must be absolute"
[[ "$INSTALLER_SHA256" =~ ^[a-f0-9]{64}$ && "$MANIFEST_SHA256" =~ ^[a-f0-9]{64}$ ]] || die "explicit lower-case SHA256 pins required"
case "$OPERATION" in
  plan|apply|verify|refresh-package-index|activate-controls) ;;
  *) die "unknown operation; NF install/upgrade/downgrade belongs to the signed-release coordinator" ;;
esac
[ -f "$INSTALLER" ] && [ ! -L "$INSTALLER" ] && [ -x "$INSTALLER" ] || die "installer must be a regular executable"
command -v sha256sum >/dev/null || die "sha256sum is required on the base OS"
command -v stat >/dev/null || die "stat is required on the base OS"
check_trusted_path() {
  local path=$1 owner permissions
  while :; do
    [ ! -L "$path" ] || die "symbolic installer path is forbidden: $path"
    owner=$(stat -c '%u' -- "$path")
    permissions=$(stat -c '%a' -- "$path")
    [ "$owner" -eq 0 ] && (( (8#$permissions & 0022) == 0 )) || die "installer and ancestors must be root-owned and not group/world writable: $path"
    [ "$path" = / ] && break
    path=$(dirname -- "$path")
  done
}
check_trusted_path "$INSTALLER"
ACTUAL=$(sha256sum -- "$INSTALLER")
[ "${ACTUAL%% *}" = "$INSTALLER_SHA256" ] || die "installer does not match reviewed delivery pin"
# The bundle and this wrapper must reside in a root-owned, non-writable path
# before invoking as root; the executable is the installation trust boundary.
exec "$INSTALLER" -config "$HOST_MANIFEST" -config-sha256 "$MANIFEST_SHA256" -operation "$OPERATION"
