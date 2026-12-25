# bench/

Benchmark harness for lighty-go. Entry point: `bash scripts/bench.sh` from the
repository root. The authoritative contract and measurement definitions live in
`docs/ARCH.md` §"Benchmark contract and methodology"; this file is the quick
reference.

## Files

- `loadgen/main.go` — Go load generator built to `bin/lighty-bench`
  (NETCONF-over-SSH `get-config` and RESTCONF `GET` workers). Foundation stub.
- `data/seed.json` (planned) — fixed dataset PUT to the server before load
  measurement. Required for a meaningful benchmark run.
- `harness.py` — measurement orchestration invoked by `scripts/bench.sh`.

## Output contract

`bash scripts/bench.sh` ends with these six lines, in this order, on stdout:

```
METRIC startup_ms=<float>
METRIC rss_mb=<float>
METRIC binary_mb=<float>
METRIC netconf_rps=<float>
METRIC restconf_rps=<float>
METRIC yang_parse_ms=<float>
```

Each value is the median of `BENCH_REPEAT` / `BENCH_LOAD_REPEAT` repetitions
(defaults 5 and 3). Diagnostics go to stderr. The script exits non-zero and
prints no `METRIC` lines if any measurement fails.

## Tunables (environment)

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

Benchmark ports differ from the CLI example (8300/8181) to avoid colliding
with a developer instance.

## loadgen output contract

`bin/lighty-bench` prints exactly one line to stdout:

```
rps=<float> ok=<n> errors=<n> seconds=<s>
```

and exits 0 only if `errors == 0` and `ok > 0`.
