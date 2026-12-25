#!/usr/bin/env bash
# Benchmark entry point for lighty-go.
#
# Contract (docs/ARCH.md §"Benchmark contract and methodology"):
#   - Builds bin/lighty and bin/lighty-bench.
#   - Runs bench/harness.py.
#   - The run ends with exactly these METRIC lines on stdout, in this order:
#       METRIC startup_ms=<float>
#       METRIC rss_mb=<float>
#       METRIC binary_mb=<float>
#       METRIC netconf_rps=<float>
#       METRIC restconf_rps=<float>
#       METRIC yang_parse_ms=<float>
#   - Every metric is the median of multiple runs (BENCH_REPEAT=5 for
#     startup/rss/yang, BENCH_LOAD_REPEAT=3 for throughput; binary_mb is a
#     deterministic single stat); measurement definitions live in
#     bench/harness.py and docs/ARCH.md. Readiness is the exact line
#     "LIGHTY READY" (no surrounding whitespace).
#   - Diagnostics go to stderr. On failure no METRIC lines are printed and the
#     script exits non-zero.
#   - Reproducible self-tests: make test-harness (python3 bench/test_harness.py
#     8 cases + python3 bench/test_seed.py 4 cases)
#
# Tunables are documented in bench/README.md. Set BENCH_SKIP_BUILD=1 to reuse
# existing binaries.
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/.."

if [[ "${BENCH_SKIP_BUILD:-0}" != "1" ]]; then
  command -v go >/dev/null 2>&1 || { echo "[bench] ERROR: go toolchain not found" >&2; exit 1; }
  mkdir -p bin
  go build -o bin/lighty ./cmd/lighty
  go build -o bin/lighty-bench ./bench/loadgen
fi

command -v python3 >/dev/null 2>&1 || { echo "[bench] ERROR: python3 not found" >&2; exit 1; }

exec python3 bench/harness.py
