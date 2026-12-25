#!/usr/bin/env bash
# Minimal RESTCONF walkthrough against a running `lighty serve` instance.
#
# Usage (from the repository root, after `bin/lighty serve` is running):
#   bash examples/restconf.sh
# Environment overrides:
#   LIGHTY_RESTCONF=http://127.0.0.1:8181 LIGHTY_USER=admin LIGHTY_PASS=admin
set -euo pipefail

HOST="${LIGHTY_RESTCONF:-http://127.0.0.1:8181}"
USER="${LIGHTY_USER:-admin}"
PASS="${LIGHTY_PASS:-admin}"
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

AUTH=(-u "$USER:$PASS")
JSON=(-H "Accept: application/yang-data+json")

echo "== host-meta (no auth required)"
curl -sS "$HOST/.well-known/host-meta"
echo

echo "== PUT example-system:system from examples/data/example-system.json"
curl -sS "${AUTH[@]}" "${JSON[@]}" -o /dev/null -w 'HTTP %{http_code}\n' \
  -X PUT -H "Content-Type: application/yang-data+json" \
  --data-binary "@$ROOT/examples/data/example-system.json" \
  "$HOST/restconf/data/example-system:system"

echo "== GET example-system:system"
curl -sS "${AUTH[@]}" "${JSON[@]}" "$HOST/restconf/data/example-system:system"
echo

echo "== GET list entry interface=eth0"
curl -sS "${AUTH[@]}" "${JSON[@]}" "$HOST/restconf/data/example-system:system/interface=eth0"
echo

echo "== GET yang-library state (content=nonconfig, depth=1)"
curl -sS "${AUTH[@]}" "${JSON[@]}" \
  "$HOST/restconf/data/ietf-yang-library:yang-library?content=nonconfig&depth=1"
echo

echo "== GET netconf-state capabilities (content=nonconfig)"
curl -sS "${AUTH[@]}" "${JSON[@]}" \
  "$HOST/restconf/data/ietf-netconf-monitoring:netconf-state/capabilities?content=nonconfig"
echo

echo "== PUT example-device:devices from examples/data/example-device.json"
curl -sS "${AUTH[@]}" "${JSON[@]}" -o /dev/null -w 'HTTP %{http_code}\n' \
  -X PUT -H "Content-Type: application/yang-data+json" \
  --data-binary "@$ROOT/examples/data/example-device.json" \
  "$HOST/restconf/data/example-device:devices"

echo "== DELETE example-device:devices"
curl -sS "${AUTH[@]}" "${JSON[@]}" -o /dev/null -w 'HTTP %{http_code}\n' \
  -X DELETE "$HOST/restconf/data/example-device:devices"
