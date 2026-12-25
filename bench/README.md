# bench/

Benchmark harness for lighty-go. Owner: W8 (benchmark & e2e workstream,
docs/ARCH.md §2.2/§12.1). Entry point: `bash scripts/bench.sh` from the
repository root. Measurement definitions follow docs/ARCH.md §10; the current
task contract also requires `BENCH OK` as the final stdout line and defaults
all repetitions to 3.

## Files

- `main.go` — standalone Go benchmark orchestrator run by `scripts/bench.sh`
  (`go run ./bench/main.go`). Starts real `bin/lighty serve` processes on
  loopback ports, PUTs the seed dataset through RESTCONF, and measures the six
  METRIC values. Diagnostics go to stderr; workspace is read-only apart from
  the binaries built into `bin/` by `scripts/bench.sh`.
- `main_test.go` — orchestrator unit/integration tests with fake
  `lighty`/`loadgen` helper processes (happy path + all failure paths:
  bad/extra yang OK line, noisy/padded READY, early exit, seed PUT failure,
  loadgen exit/errors/malformed line, missing binary, usage errors).
- `loadgen/main.go` — Go load generator built to `bin/lighty-bench`:
  NETCONF-over-SSH chunked `get-config` workers and RESTCONF HTTP/1.1
  keep-alive GET workers.
- `loadgen/main_test.go` — loadgen tests: RFC 6242 framing helpers, usage
  errors, RESTCONF load against an `httptest` server (success, non-200,
  unreachable), and NETCONF load against an in-process fake SSH/NETCONF
  server (success, rpc-error counting, bad credentials).
- `harness.py` — Python implementation of the same measurement contract,
  retained for reference/self-tests (`test_harness.py`). `scripts/bench.sh`
  invokes `bench/main.go` as required by the current task specification.
- `test_harness.py` — 8-case self-test of `harness.py` with dummy binaries.
- `test_seed.py` — 4-case contract test for `data/seed.json` against
  example-system (wrapper, mandatory hostname, 32 interfaces <= model
  `max-elements 64`, unique/valid entries).
- `data/seed.json` — fixed committed dataset PUT before load measurement:
  `{"example-system:system": {"hostname": "bench-router", "dns-server": [...],
  "interface": [32 entries]}}` (~5.2 KB).
- `make test-harness` runs both Python self-tests (8 + 4 cases); `go test
  ./bench/...` runs the Go orchestrator and loadgen tests.

## Output contract

`bash scripts/bench.sh` prints only the following on stdout on success:

```
METRIC startup_ms=<float>
METRIC rss_mb=<float>
METRIC binary_mb=<float>
METRIC netconf_rps=<float>
METRIC restconf_rps=<float>
METRIC yang_parse_ms=<float>
BENCH OK
```

All `METRIC` values are raw decimal numbers without units (`*_ms`/`*_mb` two
decimals, rps rounded to integer). `startup_ms`, `rss_mb`, `yang_parse_ms` are
medians of `BENCH_REPEAT` runs (default 3); `netconf_rps` and `restconf_rps`
are medians of `BENCH_LOAD_REPEAT` runs (default 3); `binary_mb` is a single
deterministic stat. Diagnostics go to stderr. On any failure the script exits
non-zero and prints **no** `METRIC` or `BENCH OK` line.

Measurement definitions:
- `startup_ms`: wall time from `exec` of a fresh `lighty serve` process to both
  loopback listeners accepting TCP connections; each run also enforces the
  strict stdout contract (`LIGHTY READY` must be the exact first line; stdout
  before it must be empty) and graceful `SIGTERM` exit code 0.
- `rss_mb`: `/proc/<pid>/status` `VmRSS` (kB / 1024) sampled `BENCH_RSS_SETTLE`
  after `LIGHTY READY` on each startup run.
- `binary_mb`: `bin/lighty` size in MiB (`go build` default, no `-s -w`).
- `yang_parse_ms`: wall time of `bin/lighty yang validate --models <dir>` after
  one warm-up; stdout must be exactly one line matching
  `OK modules=<n> module-set-id=<64 lowercase hex>`.
- `netconf_rps`: `bin/lighty-bench --protocol netconf` opens
  `BENCH_NETCONF_WORKERS` persistent SSH sessions (password auth, subsystem
  `netconf`, server hello EOM, client hello declares base:1.0+1.1, chunked
  framing), sends `get-config` (running, no filter) synchronously with one
  outstanding request per session for `BENCH_DURATION` after warm-up; median
  of `BENCH_LOAD_REPEAT` runs. Loadgen stdout must be exactly one line
  `rps=<float> ok=<n> errors=<n> seconds=<s>` with `ok>0`, `errors==0`,
  `rps>0`, `seconds>0`; the full line is logged to stderr.
- `restconf_rps`: `bin/lighty-bench --protocol restconf`, HTTP/1.1 keep-alive
  workers with Basic auth, `GET BENCH_REST_PATH` and
  `Accept: application/yang-data+json`, counting 200 responses; same warm-up,
  duration and repeat as NETCONF.

Before load runs, `bench/data/seed.json` (or `BENCH_SEED_JSON`) is PUT to
`BENCH_SEED_PATH` with Basic auth and `Content-Type: application/yang-data+json`;
a non-2xx response fails the run with no metric lines.

## Tunables (environment; synced with main.go and loadgen)

| Variable | Default | Meaning |
|---|---|---|
| BENCH_REPEAT | 3 | repetitions for startup_ms, rss_mb, yang_parse_ms |
| BENCH_LOAD_REPEAT | 3 | repetitions for netconf_rps and restconf_rps |
| BENCH_WARMUP | 2 | loadgen warmup seconds per run |
| BENCH_DURATION | 10 | loadgen measurement seconds per run |
| BENCH_NETCONF_WORKERS | 16 | concurrent NETCONF SSH sessions |
| BENCH_RESTCONF_WORKERS | 16 | concurrent RESTCONF HTTP workers |
| BENCH_MODELS | models | directory passed to `--models` |
| BENCH_NETCONF_ADDR | 127.0.0.1:18300 | NETCONF listen address for bench runs |
| BENCH_RESTCONF_ADDR | 127.0.0.1:18181 | RESTCONF listen address for bench runs |
| BENCH_USERNAME | admin | credentials passed to serve/loadgen/seed |
| BENCH_PASSWORD | admin | credentials passed to serve/loadgen/seed |
| BENCH_SEED_JSON | bench/data/seed.json | seed dataset PUT before load runs |
| BENCH_SEED_PATH | /restconf/data/example-system:system | seed PUT target |
| BENCH_REST_PATH | /restconf/data/example-system:system | RESTCONF GET path for loadgen |
| BENCH_READY_TIMEOUT | 10 | seconds to wait for `LIGHTY READY` |
| BENCH_RSS_SETTLE | 0.25 | seconds between READY and VmRSS sample |
| BENCH_SKIP_BUILD | 0 | set 1 in scripts/bench.sh to reuse existing binaries |
| LIGHTY_BIN | bin/lighty | harness binary override (self-tests) |
| LOADGEN_BIN | bin/lighty-bench | harness loadgen override (self-tests) |

Benchmark ports differ from the CLI example (8300/8181) to avoid colliding
with a developer instance. Flags on `bench/main.go` mirror the env variables
(`--lighty-bin`, `--loadgen-bin`, `--models`, `--netconf-addr`,
`--restconf-addr`, `--repeat`, `--load-repeat`, `--warmup`, `--duration`,
`--netconf-workers`, `--restconf-workers`, `--ready-timeout`, `--rss-settle`,
`--seed-json`, `--seed-path`, `--rest-path`, `--username`, `--password`).

## loadgen contract

- NETCONF: SSH password auth (`--username`/`--password`), opens SSH channel
  `subsystem netconf` (RFC 6242 §4.1), reads the server hello (EOM framing),
  sends a client hello advertising `urn:ietf:params:netconf:base:1.0` and
  `urn:ietf:params:netconf:base:1.1` (chunked framing is then used), and sends
  `get-config` (source running, no filter) synchronously, one outstanding
  request per session. Uses `ssh.InsecureIgnoreHostKey()` (benchmark-only).
- RESTCONF: HTTP/1.1 keep-alive workers with HTTP Basic auth, `GET --path`
  with `Accept: application/yang-data+json`, counting 200 responses.
- stdout carries exactly one line:
  `rps=<float> ok=<n> errors=<n> seconds=<s>` (diagnostics to stderr).
- exits 0 only if `errors == 0` and `ok > 0`; exit 1 otherwise; exit 2 on usage
  errors. Any rpc-error, message-id mismatch, non-200 status or transport
  error is counted as an error.

## Seed contract

`data/seed.json` is a valid `example-system:system` configuration: mandatory
`hostname`, exactly 32 interfaces (the model's `list interface` allows up to
`max-elements 64`), unique names, mtu 68..9216, `type` module-qualified
(`example-system:ethernet`), `admin-state` up/down/testing.
`bench/test_seed.py` enforces this and fails before a benchmark if the model or
seed drifts.
