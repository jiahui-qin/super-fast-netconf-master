#!/usr/bin/env bash
# Benchmark entry point for lighty-go.
#
# Builds bin/lighty and the load generator bin/lighty-bench, then runs
# bench/main.go (standalone Go orchestrator). On success stdout ends with:
#   METRIC startup_ms=<float>
#   METRIC rss_mb=<float>
#   METRIC binary_mb=<float>
#   METRIC netconf_rps=<float>
#   METRIC restconf_rps=<float>
#   METRIC yang_parse_ms=<float>
#   BENCH OK
# Diagnostics go to stderr. On any failure no METRIC/BENCH OK line is printed
# and the script exits non-zero. Temporary files stay in /tmp; the workspace is
# only read except for the built binaries under bin/.
#
# Tunables (env, see bench/README.md): BENCH_REPEAT (default 3),
# BENCH_LOAD_REPEAT (default 3), BENCH_WARMUP (s), BENCH_DURATION (s),
# BENCH_NETCONF_WORKERS, BENCH_RESTCONF_WORKERS, BENCH_MODELS,
# BENCH_NETCONF_ADDR, BENCH_RESTCONF_ADDR, BENCH_USERNAME, BENCH_PASSWORD,
# BENCH_SEED_JSON, BENCH_SEED_PATH, BENCH_REST_PATH, BENCH_READY_TIMEOUT (s),
# BENCH_RSS_SETTLE (s), LIGHTY_BIN, LOADGEN_BIN.
# Set BENCH_SKIP_BUILD=1 to reuse existing binaries.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

if [[ "${BENCH_SKIP_BUILD:-0}" != "1" ]]; then
  command -v go >/dev/null 2>&1 || { echo "[bench] ERROR: go toolchain not found" >&2; exit 1; }
  mkdir -p bin
  go build -o bin/lighty ./cmd/lighty
  go build -o bin/lighty-bench ./bench/loadgen
fi

command -v go >/dev/null 2>&1 || { echo "[bench] ERROR: go toolchain not found" >&2; exit 1; }
exec go run ./bench/main.go "$@"
