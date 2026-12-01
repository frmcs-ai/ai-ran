#!/usr/bin/env bash
# Copyright (c) 2026 MakeMyTechnology. All rights reserved.
#
# teardown.sh — remove the loopback aliases added by setup.sh.
# Does NOT touch /var/log/gnb/* — those persist across runs so
# you don't lose log history.

set -e

IPS=(127.0.0.2 127.0.0.3 127.0.0.4 127.0.0.5)

echo "=== Stop any running binaries ==="
for b in smo ric ocu-cp ocu-up odu; do
  if pgrep -f "/tmp/${b}" > /dev/null; then
    echo "  killing /tmp/${b}"
    pkill -f "/tmp/${b}" || true
  fi
done

sleep 1

echo
echo "=== Remove loopback aliases ==="
for ip in "${IPS[@]}"; do
  if ip addr show dev lo | grep -q "inet ${ip}/"; then
    echo "  removing ${ip} from lo …"
    sudo ip addr del "${ip}/8" dev lo
  else
    echo "  ${ip} not on lo"
  fi
done

echo
echo "Teardown OK."
echo "(Log files under /var/log/gnb/ are preserved.)"
