#!/usr/bin/env bash
# Black-box acceptance entry point for lighty-go.
#
# Builds bin/lighty, then runs the e2e suite (go test -tags=e2e ./e2e/...)
# which starts real `bin/lighty serve` processes on reserved loopback ports
# and drives them with real SSH/NETCONF and HTTP/RESTCONF clients.
#
# Core checks (must pass): NETCONF hello/capabilities, get-config initial
# running, edit-config merge/create/replace/delete, lock/unlock, validate,
# close-session; RESTCONF GET/POST/PUT/PATCH/DELETE, JSON/XML media types,
# depth/fields, 404/400 errors, illegal paths/types; cross-protocol read/write;
# graceful server exit cleanup.
# Best-effort checks (commit/discard-changes, get-schema, rpc/notification)
# print SKIP with a reason when unimplemented; set LIGHTY_E2E_P1=1 (or pass
# --p1) to make them fail instead of skipping.
#
# On failure the script exits non-zero and prints the failing test names.
# Usage: bash scripts/acceptance.sh [--p1] [--skip-build]
# Env: LIGHTY_BIN (default bin/lighty), LIGHTY_MODELS (default models),
#      ACCEPTANCE_SKIP_BUILD=1 (same as --skip-build).
set -euo pipefail

build=1
if [[ "${ACCEPTANCE_SKIP_BUILD:-0}" == "1" ]]; then
  build=0
fi
for arg in "$@"; do
  case "$arg" in
    --p1)
      export LIGHTY_E2E_P1=1
      ;;
    --skip-build)
      build=0
      ;;
    -h|--help)
      sed -n '2,20p' "${BASH_SOURCE[0]}"
      exit 0
      ;;
    *)
      echo "[acceptance] ERROR: unknown argument: $arg" >&2
      exit 2
      ;;
  esac
done

cd "$(dirname "${BASH_SOURCE[0]}")/.."

if [[ "$build" == "1" ]]; then
  command -v go >/dev/null 2>&1 || { echo "[acceptance] ERROR: go toolchain not found" >&2; exit 1; }
  mkdir -p bin
  if ! go build -o bin/lighty ./cmd/lighty; then
    echo "[acceptance] FAILED: go build -o bin/lighty ./cmd/lighty" >&2
    exit 1
  fi
fi

export LIGHTY_BIN="${LIGHTY_BIN:-$PWD/bin/lighty}"
if [[ ! -x "$LIGHTY_BIN" ]]; then
  echo "[acceptance] ERROR: lighty binary not found/executable at $LIGHTY_BIN" >&2
  exit 1
fi

log="$(mktemp /tmp/lighty-acceptance.XXXXXX)"
trap 'rm -f "$log"' EXIT

echo "[acceptance] running e2e suite against $LIGHTY_BIN (LIGHTY_E2E_P1=${LIGHTY_E2E_P1:-0})" >&2
set +e
go test -tags=e2e -count=1 -v ./e2e/... 2>&1 | tee "$log"
status=${PIPESTATUS[0]}
set -e

if [[ "$status" -ne 0 ]]; then
  echo "[acceptance] FAILED (exit $status). Failing checks:" >&2
  if grep -E -- '--- FAIL: ' "$log" >&2; then
    :
  else
    echo "[acceptance] FAILED: go test did not reach test execution (build or setup error; see above)" >&2
  fi
  exit "$status"
fi

echo "[acceptance] PASS: all e2e checks passed" >&2
