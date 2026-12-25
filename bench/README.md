# bench/

Benchmark harness for lighty-go. Owner: W8 (benchmark & e2e workstream,
docs/ARCH.md §2.2/§12.1). Entry point: `bash scripts/bench.sh` from the
repository root. The authoritative contract and measurement definitions live in
`docs/ARCH.md` §10; this file is the quick reference.

## Files

- `loadgen/main.go` — Go load generator built to `bin/lighty-bench`
  (NETCONF-over-SSH `get-config` and RESTCONF `GET` workers). Foundation stub.
- `harness.py` — measurement orchestration invoked by `scripts/bench.sh`
  (implemented; see contract below).
- `test_harness.py` — reproducible self-test of `harness.py` with dummy
  binaries (8 cases: happy path, failure paths, extra stdout/READY, bad OK
  line, bad loadgen lines), runnable via `python3 bench/test_harness.py`.
- `test_seed.py` — 4-case contract test for `data/seed.json` against
  example-system (wrapper, mandatory hostname, 32 interfaces ≤ model
  `max-elements 64`, unique/valid entries).
- `data/seed.json` — fixed committed dataset PUT before load measurement:
  `{"example-system:system": {"hostname": "bench-router", "dns-server": [...],
  "interface": [32 entries]}}` (~5.2 KB). Required for a real run.
- `make test-harness` runs both Python self-tests (currently 8 + 4 cases).

## Output contract

`bash scripts/bench.sh` ends with exactly these six lines on stdout, in order
(no other stdout content):

```
METRIC startup_ms=<float>
METRIC rss_mb=<float>
METRIC binary_mb=<float>
METRIC netconf_rps=<float>
METRIC restconf_rps=<float>
METRIC yang_parse_ms=<float>
```

`startup_ms`, `rss_mb`, `yang_parse_ms` are medians of `BENCH_REPEAT` runs
(default 5); `netconf_rps` and `restconf_rps` are medians of
`BENCH_LOAD_REPEAT` runs (default 3); `binary_mb` is a deterministic single
stat. Diagnostics go to stderr. The script exits non-zero and prints **no**
`METRIC` lines if any measurement fails. Measurement definitions per metric are
in `docs/ARCH.md` §10.3 and the docstring of `harness.py`.

Readiness is matched exactly: stdout must contain the line `LIGHTY READY` with
no surrounding whitespace. `harness.py` fails immediately on **any** other
stdout line before READY (including empty lines and `" LIGHTY READY"`), so
noisy services cannot pass. It also validates:
- `yang validate` stdout is exactly one line
  `OK modules=<n> module-set-id=<64 lowercase hex>` (warm-up and every run);
- loadgen stdout is exactly one line
  `rps=<float> ok=<n> errors=<n> seconds=<s>` with `ok>0`, `errors==0`,
  `rps>0`, `seconds>0` (even if the process exits 0).

## Tunables (environment; synced with harness.py)

| Variable | Default | Meaning |
|---|---|---|
| BENCH_REPEAT | 5 | repetitions for startup_ms, rss_mb, yang_parse_ms |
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
with a developer instance.

## loadgen contract

- NETCONF: SSH password auth (`--username`/`--password`), opens SSH channel
  `subsystem netconf` (RFC 6242 §4.1), reads the server hello (EOM framing),
  sends a client hello advertising `urn:ietf:params:netconf:base:1.0` and
  `urn:ietf:params:netconf:base:1.1` (chunked framing is then used), and sends
  `get-config` (source running, no filter) synchronously, one outstanding
  request per session. Default ephemeral host key: uses
  `ssh.InsecureIgnoreHostKey()` (benchmark-only; the server accepts subsystem
  `netconf`; see docs/ARCH.md §9.1).
- RESTCONF: HTTP/1.1 keep-alive workers with HTTP Basic auth, `GET --path`
  with `Accept: application/yang-data+json`, counting 200 responses.
- stdout carries exactly one line:
  `rps=<float> ok=<n> errors=<n> seconds=<s>` (diagnostics to stderr).
- exits 0 only if `errors == 0` and `ok > 0`; exit 1 otherwise; exit 2 on usage
  errors. Harness logs this full line to stderr for auditability and rejects
  any malformed line, nonzero `errors`, or zero counters even when exit code is
  0.

## Seed contract

`data/seed.json` is a valid `example-system:system` configuration: mandatory
`hostname`, exactly 32 interfaces (the model's `list interface` allows up to
`max-elements 64`), unique names, mtu 68..9216, `type` module-qualified
(`example-system:ethernet`), `admin-state` up/down/testing. `bench/test_seed.py`
enforces this and fails before a benchmark if the model or seed drifts. The
harness PUTs the file as-is to `BENCH_SEED_PATH`; a non-2xx response fails the
run with no METRIC lines.
