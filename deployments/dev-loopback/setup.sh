#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# setup.sh — add the loopback aliases this deployment uses + the
# log directories the YAMLs point at. Idempotent; safe to re-run.
#
# Aliases survive only until reboot. For persistent setup, drop
# the `ip addr add` commands into a systemd unit or NetworkManager
# connection config.

set -e

# The rig invokes this script through sudo because alias/module setup needs
# privilege. Keep runtime state owned by the explicit invoking account, not by
# root; refusing a direct root invocation is safer than guessing an owner.
: "${SUDO_UID:?setup.sh must be invoked through sudo by the runtime user}"
: "${SUDO_GID:?setup.sh must be invoked through sudo by the runtime user}"
SCRIPT_DIR=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
RUNTIME_UID=$SUDO_UID
RUNTIME_GID=$SUDO_GID

IPS=(127.0.0.2 127.0.0.3 127.0.0.4 127.0.0.5)
BINS=(ric ocu-cp ocu-up odu smo)
STATE_DIRS=(
  /var/lib/gnb/ric
  /var/lib/gnb/smo
  /var/lib/gnb/ocu-cp
  /var/lib/gnb/ocu-up
  /var/lib/gnb/odu
  /var/lib/gnb/ocu-cp/captures
  /var/lib/gnb/ocu-up/captures
  /var/lib/gnb/odu/captures
)

echo "=== Loopback alias setup ==="

# 127.0.0.1 is always there. Add 127.0.0.2-5 if not present.
for ip in "${IPS[@]}"; do
  if ip addr show dev lo | grep -q "inet ${ip}/"; then
    echo "  ${ip} already on lo"
  else
    echo "  adding ${ip} to lo …"
    sudo ip addr add "${ip}/8" dev lo
  fi
done
for dir in "${STATE_DIRS[@]}"; do
  if [ ! -d "${dir}" ]; then
    echo "  creating ${dir} …"
    sudo mkdir -p "${dir}"
  fi
  chown "${RUNTIME_UID}:${RUNTIME_GID}" "${dir}"
  sudo chmod 0700 "${dir}"
done

# Seed only a versioned empty topology and only when state is absent. Runtime
# component identities, pinned host keys, and credential-file references are
# operator/deployment data; this generic setup must not invent them or replace
# revisions written through the SMO GUI.
TOPOLOGY_SOURCE="$SCRIPT_DIR/topology.json"
TOPOLOGY_DESTINATION=/var/lib/gnb/smo/topology.json
[ -r "$TOPOLOGY_SOURCE" ] || {
  echo "ERROR: topology seed is not readable: $TOPOLOGY_SOURCE" >&2
  exit 1
}
if [ ! -e "$TOPOLOGY_DESTINATION" ]; then
  echo "  initializing $TOPOLOGY_DESTINATION …"
  install -m 0600 -o "$RUNTIME_UID" -g "$RUNTIME_GID" \
    "$TOPOLOGY_SOURCE" "$TOPOLOGY_DESTINATION"
fi

# Initialize one callback bearer into separate component-owned files. Existing
# matching files are preserved; incomplete or divergent state fails closed
# instead of silently rotating one side.
command -v openssl >/dev/null 2>&1 || {
  echo "ERROR: openssl is required to initialize the A1 callback bearer" >&2
  exit 1
}
SMO_CALLBACK_TOKEN=/var/lib/gnb/smo/a1-callback.token
RIC_CALLBACK_TOKEN=/var/lib/gnb/ric/a1-callback.token
if [ -e "$SMO_CALLBACK_TOKEN" ] || [ -e "$RIC_CALLBACK_TOKEN" ]; then
  [ -f "$SMO_CALLBACK_TOKEN" ] && [ ! -L "$SMO_CALLBACK_TOKEN" ] &&
    [ -f "$RIC_CALLBACK_TOKEN" ] && [ ! -L "$RIC_CALLBACK_TOKEN" ] || {
      echo "ERROR: A1 callback bearer state is incomplete or non-regular" >&2
      exit 1
    }
  cmp -s "$SMO_CALLBACK_TOKEN" "$RIC_CALLBACK_TOKEN" || {
    echo "ERROR: SMO and RIC A1 callback bearer files differ" >&2
    exit 1
  }
else
  A1_CALLBACK_TOKEN=$(openssl rand -hex 32)
  printf '%s\n' "$A1_CALLBACK_TOKEN" > "$SMO_CALLBACK_TOKEN"
  printf '%s\n' "$A1_CALLBACK_TOKEN" > "$RIC_CALLBACK_TOKEN"
  unset A1_CALLBACK_TOKEN
fi
chown "$RUNTIME_UID:$RUNTIME_GID" "$SMO_CALLBACK_TOKEN" "$RIC_CALLBACK_TOKEN"
chmod 0600 "$SMO_CALLBACK_TOKEN" "$RIC_CALLBACK_TOKEN"

# Resolve maintenance paths from the selected component YAMLs, not role-based
# guessed paths. Credential generation is an installation action, never an NF
# startup fallback. Existing credentials are validated and retained.
python3 "$SCRIPT_DIR/provision-maintenance.py" --uid "$RUNTIME_UID" --gid "$RUNTIME_GID" \
  "$SCRIPT_DIR/ocu-cp.yaml" "$SCRIPT_DIR/ocu-up.yaml" "$SCRIPT_DIR/odu.yaml" \
  "$SCRIPT_DIR/ric.yaml" "$SCRIPT_DIR/smo.yaml"

echo
echo "=== Log directories ==="
for b in "${BINS[@]}"; do
  dir="/var/log/gnb/${b}"
  if [ -d "${dir}" ]; then
    echo "  ${dir} exists"
  else
    echo "  creating ${dir} …"
    sudo mkdir -p "${dir}"
  fi
  chown "${RUNTIME_UID}:${RUNTIME_GID}" "${dir}"
  chmod 0700 "${dir}"
done

echo
echo "=== Kernel modules ==="
if lsmod | grep -q '^sctp\b'; then
  echo "  sctp kernel module loaded"
else
  echo "  sctp kernel module NOT loaded — loading …"
  sudo modprobe sctp
fi

echo
echo "=== ss -tlnp summary (after setup; will be empty until binaries start) ==="
ss -tlnp 2>/dev/null | head -1
for ip in 127.0.0.1 "${IPS[@]}"; do
  # grep -c exits 1 for a valid zero count, which is fatal under set -e.
  # awk always reports the numeric count and preserves an empty-listener state.
  count=$(ss -tlnp 2>/dev/null |
    awk -v needle="${ip}:" 'index($0, needle) { n++ } END { print n + 0 }')
  echo "  ${ip}: ${count} listeners"
done

echo
echo "Setup OK. Start the binaries from this folder:"
echo "  /tmp/smo    -config smo.yaml"
echo "  /tmp/ric    -config ric.yaml"
echo "  /tmp/ocu-cp -config ocu-cp.yaml"
echo "  /tmp/ocu-up -config ocu-up.yaml"
echo "  /tmp/odu    -config odu.yaml"
